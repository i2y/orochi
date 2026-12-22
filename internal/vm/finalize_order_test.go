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

// TestFinalizeAtExitSysSameAsCPython: a finalizer that runs at the exit finds
// sys.argv, sys.path, sys.meta_path and the like None and sys.stdout and
// sys.stderr the streams of the start-up, so it cannot import a module that
// is not loaded.
func TestFinalizeAtExitSysSameAsCPython(t *testing.T) {
	const class = `
import sys
class O:
    def __init__(self, name): self.name = name
    def __del__(self):
        print(self.name, sys.argv, sys.path, sys.meta_path, sys.path_hooks, sys.path_importer_cache)
        print(self.name, sys.stdout is sys.__stdout__, sys.stderr is sys.__stderr__, sys.last_exc, sys.ps1)
        try: import colorsys
        except ImportError as e: print(self.name, e)
        print(self.name, G)
G = 'global'
`
	for _, src := range []string{
		"a = O('module')",
		"a = O('cycle'); a.me = a",
		"def f(x=O('default')): pass",
		"class K: attr = O('class attribute')",
		"import io; sys.stdout = io.StringIO(); a = O('stdout')",
		"import io; sys.stderr = open('/dev/null', 'w'); a = O('stderr')",
		"sys.ps1 = sys.last_exc = 'x'; a = O('last_exc')",
		// An object of a module that the program imported.
		"import types; m = sys.modules['m'] = types.ModuleType('m'); m.a = O('other module'); del m",
		// sys.stdout has the last reference to the object that it is.
		`
class W:
    def write(self, s): sys.__stdout__.write(s.upper())
    def flush(self): sys.__stdout__.flush()
    def __del__(self): sys.__stdout__.write('w closed\n')
sys.stdout = W()
a = O('replaced')
print('main')
`,
		// The warning about a file is made after sys.meta_path is gone.
		"import warnings; warnings.simplefilter('always'); f = open('/dev/null')",
	} {
		t.Run("", func(t *testing.T) { checkSameAsCPython(t, class+src) })
	}
	t.Run("subinterpreter", func(t *testing.T) {
		checkSameAsCPython(t, "import _interpreters\nid = _interpreters.create('legacy')\n_interpreters.exec(id, '''"+
			class+"sys.stdout = None\na = O('sub')\n''')\n_interpreters.destroy(id)\nprint('main')")
	})
}

// TestFinalizeAtExitLoadedModules: a finalizer that runs at the exit can
// import a module that is loaded, which CPython's can only when its object
// dies before the modules are removed.
func TestFinalizeAtExitLoadedModules(t *testing.T) {
	out, errOut, status := runOrochi(`
import json
class O:
    def __del__(self):
        import json as j
        from json import dumps
        print(j is json, dumps([1]))
o = O()
`)
	if out != "True [1]\n" || errOut != "" || status != 0 {
		t.Errorf("stdout %q, stderr %q, status %d", out, errOut, status)
	}
}

// TestFinalizeAtExitPrintAfterStdout: what a finalizer prints is written
// when the program put a file over the buffer of sys.stdout in sys.stdout,
// which closes that buffer (CPython raises ValueError in the finalizer: it
// is closed by then).
func TestFinalizeAtExitPrintAfterStdout(t *testing.T) {
	out, errOut, status := runOrochi(`
import io, sys
sys.stdout = io.TextIOWrapper(sys.stdout.buffer, encoding='utf-8')
class O:
    def __del__(self): print('from __del__')
o = O()
print('main')
`)
	if out != "main\nfrom __del__\n" || errOut != "" || status != 0 {
		t.Errorf("stdout %q, stderr %q, status %d", out, errOut, status)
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
