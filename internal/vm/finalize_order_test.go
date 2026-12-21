//go:build darwin || linux

package vm

import (
	"bytes"
	"compress/gzip"
	"io"
	"path/filepath"
	"strings"
	"testing"
)

// TestFinalizeAtExitHolderFirstSameAsCPython: a file object over another is
// closed before the one under it when both are alive at the exit, whichever
// was made first, so what it still holds is written.
func TestFinalizeAtExitHolderFirstSameAsCPython(t *testing.T) {
	for _, src := range []string{
		"import bz2\nf = bz2.open(PATH, 'wb')\nf.write(b'x' * 100)",
		"import bz2\nf = bz2.open(PATH, 'wt')\nf.write('x' * 100)",
		"import lzma\nf = lzma.open(PATH, 'wb')\nf.write(b'x' * 100)",
		"import lzma\nf = lzma.open(PATH, 'wt')\nf.write('x' * 100)",
		"import gzip, io\nf = io.TextIOWrapper(gzip.GzipFile(PATH, 'wb', mtime=0))\nf.write('x' * 100)",
		// The file under it in a container, and in another object.
		`
import io
class Box: pass
class W(io.RawIOBase):
    def __init__(self, path):
        self.box = Box()
        self.box.files = [open(path, 'wb')]
    def writable(self): return True
    def write(self, b):
        self.box.files[0].write(b'<' + bytes(b) + b'>')
        return len(b)
    def close(self):
        if not self.closed:
            self.box.files[0].write(b'end')
        super().close()
        self.box.files[0].close()
f = io.TextIOWrapper(io.BufferedWriter(W(PATH)))
f.write('abc')
`,
		// A file object over one with a __del__ that was made before it.
		`
import gzip, io
class Under(io.RawIOBase):
    def __init__(self, path): self.f = open(path, 'wb')
    def writable(self): return True
    def write(self, b): return self.f.write(b)
    def __del__(self):
        self.f.write(b'end'); self.f.close()
f = io.BufferedWriter(Under(PATH))
f.write(b'abc')
`,
	} {
		t.Run("", func(t *testing.T) { checkFileProgram(t, nil, src) })
	}
}

// TestFinalizeAtExitGzipFile: a GzipFile that is alive at the exit is
// written, where CPython 3.14 clears the weak reference between it and its
// buffer first ("RuntimeError: lost gzip_file") and loses the data.
func TestFinalizeAtExitGzipFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.gz")
	for open, arg := range map[string]string{"gzip.open(PATH, 'wb')": "b'x' * 100", "gzip.open(PATH, 'wt')": "'x' * 100"} {
		out, errOut, status, data, _ := fileAfter(t, true, nil, "import gzip\ndef g(): pass\nf = "+open+
			"\nf.write("+arg+")", path)
		if status != 0 || out != "" || errOut != "" {
			t.Fatalf("%s: status %d, stdout %q, stderr %q", open, status, out, errOut)
		}
		r, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("%s: %v", open, err)
		}
		if b, err := io.ReadAll(r); err != nil || len(b) != 100 {
			t.Errorf("%s: read %d bytes, %v; want 100", open, len(b), err)
		}
	}
}

// TestFinalizeAtExitCycle: objects that refer to each other are all
// finalized, once each.
func TestFinalizeAtExitCycle(t *testing.T) {
	out, errOut, status := runOrochi(`
class A:
    def __init__(self, n): self.n = n
    def __del__(self): print('del', self.n)
a, b, c = A(1), A(2), A(3)
a.o, b.o, c.o = b, c, a
import io
class F(A, io.RawIOBase): pass
d, e = F(4), F(5)
d.o, e.o = e, d
a.o = d
e.p = a
`)
	if status != 0 || errOut != "" {
		t.Fatalf("status %d, stderr %q", status, errOut)
	}
	for _, line := range []string{"del 1\n", "del 2\n", "del 3\n", "del 4\n", "del 5\n"} {
		if strings.Count(out, line) != 1 {
			t.Errorf("%q is not once in %q", line, out)
		}
	}
}

// TestFinalizeAtExitDaemonThreadSameAsCPython: what a daemon thread holds is
// not finalized at the exit, and an exit while one reads a file does not wait
// for it, nor fail.
func TestFinalizeAtExitDaemonThreadSameAsCPython(t *testing.T) {
	const start = `
t = threading.Thread(target=f, daemon=True)
t.start()
ready.wait()
print('main done')
`
	for _, src := range []string{
		"r, w = os.pipe()\nR = os.fdopen(r, 'rb')\ndef f(): ready.set(); R.read(10)",
		"r, w = os.pipe()\ndef f():\n    R = os.fdopen(r, 'rb'); ready.set(); R.read(10)",
		"r, w = os.pipe()\ndef f():\n    R = os.fdopen(r); ready.set(); R.read(10)",
		"a, b = socket.socketpair()\ndef f():\n    R = a.makefile('rb'); ready.set(); R.readline()",
		// An object that would close the file that the thread reads.
		`
r, w = os.pipe()
class A:
    def __init__(self): self.f = os.fdopen(r, 'rb')
    def __del__(self): self.f.close()
def f():
    a = A(); ready.set(); a.f.read(5)
`,
		"def g():\n    try: ready.set(); time.sleep(100); yield 1\n    finally: print('closed')\ndef f():\n    for x in g(): pass",
		"def g():\n    try: yield 1\n    finally: print('closed')\ndef f():\n    for x in g(): ready.set(); time.sleep(100)",
		`
class A:
    def __del__(self): print('del')
class B:
    def __init__(self): self.a = [A()]
    def __del__(self): print('del B')
def f():
    b = B(); ready.set(); time.sleep(100)
`,
	} {
		t.Run("", func(t *testing.T) {
			// The sleep lets the thread reach the call that blocks.
			checkSameAsCPython(t, "import io, os, socket, threading, time\nready = threading.Event()\n"+src+
				strings.Replace(start, "ready.wait()", "ready.wait(); time.sleep(0.05)", 1))
		})
	}
}
