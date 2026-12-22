//go:build darwin || linux

package vm

import (
	"path/filepath"
	"testing"
)

// TestFinalizeSharedStream checks that what a file object holds is written when
// the program drops it together with another one over the same raw stream or
// descriptor, which closes that and was made first.
func TestFinalizeSharedStream(t *testing.T) {
	checkSameAsCPython(t, droppedPrelude+`
import _pyio, gc, io, socket
def raw(n): open(P(n), "wb").close(); return io.FileIO(P(n), "r+")
def both(n, reader, writer, data=b"data"):
    f = raw(n); r = reader(f); w = writer(f); w.write(data)
def after(n, f, *args):
    f(n, *args); gc.collect(); gc.collect()
    with io.FileIO(P(n)) as f: return f.readall()
R, W, T, X = io.BufferedReader, io.BufferedWriter, io.TextIOWrapper, io.BufferedRandom
class Sub(W): pass
for i, args in enumerate([(R, W), (X, X), (W, W), (lambda f: T(R(f)), W), (R, lambda f: T(W(f)), "data"), (R, Sub), (X, lambda f: T(X(f)), "data"),
                          (_pyio.BufferedReader, _pyio.BufferedWriter), (_pyio.BufferedRandom, _pyio.BufferedRandom), (_pyio.BufferedReader, W), (R, _pyio.BufferedWriter),
                          (lambda f: open(f.fileno(), "rb", closefd=False), W), (lambda f: None, lambda f: open(f.fileno(), "wb", closefd=False))]):
    show("files %d" % i, lambda: after("f%d" % i, both, *args))
class Raw(io.RawIOBase):
    def __init__(self): self.out = []
    def readable(self): return True
    def writable(self): return True
    def write(self, b): out.append(bytes(b)); return len(b)
    def close(self):
        if not self.closed: out.append("close")
        super().close()
def python(reader, writer): f = Raw(); r = reader(f); w = writer(f); w.write(b"data")
for m in io, _pyio:
    out = []; python(m.BufferedReader, m.BufferedWriter); gc.collect(); gc.collect(); print(m.__name__, out)
def sock():
    pairs = [socket.socketpair()]
    def send(): a, b = pairs.pop(); w = open(a.fileno(), "wb", closefd=False); w.write(b"data"); return b
    b = send(); gc.collect(); b.settimeout(30)
    with b: return b.recv(100)
show("socket", sock)
`)
}

// TestFinalizeSharedPair checks the same for a BufferedRWPair over one raw
// stream whose reader and writer __init__ replaces, and for one that is dropped
// with a reader over its stream. CPython 3.14 loses the data.
func TestFinalizeSharedPair(t *testing.T) {
	g := newGILTest(t)
	if err := g.run(g.ts, droppedPrelude+`
import _pyio, gc, io
out = []
def raw(n): open(P(n), "wb").close(); return io.FileIO(P(n), "r+")
def after(f, m):
    kept = f(m); gc.collect(); gc.collect()
    with io.FileIO(P("a")) as f: out.append(f.readall())
def replaced(m):
    f = raw("a"); p = m.BufferedRWPair(f, f); p.write(b"data"); p.__init__(raw("b"), raw("c")); return p
def dropped(m):
    f = raw("a"); r = m.BufferedReader(f); p = m.BufferedRWPair(f, f); p.write(b"data")
for m in io, _pyio: after(replaced, m); after(dropped, m)
shutil.rmtree(D)
`); err != "" {
		t.Fatal(err)
	}
	if got, want := reprOf(t, g.ts, g.get("out")), "[b'data', b'data', b'data', b'data']"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

// TestFinalizeSharedStreamAtExit checks it for file objects that are alive at
// the exit, and that the order does not depend on which one was made first.
func TestFinalizeSharedStreamAtExit(t *testing.T) {
	const raw = "import io\nopen(PATH, 'wb').close()\nf = io.FileIO(PATH, 'r+')\n"
	for _, src := range []string{
		"w = io.BufferedWriter(f); r = io.BufferedReader(f); w.write(b'data')",
		"w = io.TextIOWrapper(io.BufferedWriter(f)); r = io.BufferedReader(f); w.write('data')",
		"w = io.BufferedRandom(f); r = io.BufferedRandom(f); w.write(b'data')",
		"w = open(f.fileno(), 'wb', closefd=False); r = io.BufferedReader(f); w.write(b'data')",
	} {
		t.Run("", func(t *testing.T) { checkFileProgram(t, nil, raw+src) })
	}
	// CPython closes r first here.
	for _, src := range []string{
		"r = io.BufferedReader(f); w = io.BufferedWriter(f); w.write(b'data')",
		"r = io.BufferedReader(f); w = open(f.fileno(), 'wb', closefd=False); w.write(b'data')",
	} {
		if _, stderr, _, got, _ := fileAfter(t, true, nil, raw+src, filepath.Join(t.TempDir(), "data.txt")); string(got) != "data" {
			t.Errorf("%s: the file has %q\n%s", src, got, stderr)
		}
	}
}
