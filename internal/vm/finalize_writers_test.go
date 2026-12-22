//go:build darwin || linux

package vm

import (
	"path/filepath"
	"strings"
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

// TestFinalizeOverItself drops file objects that lead back to themselves, in a
// collection and at the exit. The look for the streams under a BufferedRWPair
// over itself never ended, and the process did.
func TestFinalizeOverItself(t *testing.T) {
	stdout, stderr := runOrochiInChild(t, 0, `
import _pyio, gc, gzip, io, sys
def again(o, *args, **kwargs):
    try: o.__init__(*args, **kwargs)
    except (ValueError, OSError, RecursionError) as e: print(type(o).__name__, type(e).__name__)
    return o
def pair(m): return m.BufferedRWPair(io.BytesIO(), io.BytesIO())
def both(): p = pair(io); return again(p, p, p)
def reader(): p = pair(io); return again(p, p, io.BytesIO())
def writer(): p = pair(io); return again(p, io.BytesIO(), p)
def under(): p = pair(io); return again(p, io.BufferedReader(p), io.BufferedWriter(p))
def text(): p = pair(io); t = io.TextIOWrapper(p); return again(p, t, t)
def buffered(c): b = c(io.BytesIO()); return again(b, b)
def zipped(): g = gzip.GzipFile(fileobj=io.BytesIO(), mode='wb'); return again(g, fileobj=g, mode='wb')
class Raw(io.RawIOBase):
    def __init__(self): self.raw = self._raw = self._fp = self.buffer = self
    def readable(self): return True
    writable = readable
def pypair(): p = pair(_pyio); p.reader = p.writer = p; return p
def pybuffered(c): b = c(_pyio.BytesIO()); b._raw = b; return b
def pytext(): t = _pyio.TextIOWrapper(_pyio.BytesIO()); t._buffer = t; return t
def pytwo(): p = pair(_pyio); p.reader = p.writer = _pyio.BufferedReader(_pyio.BytesIO()); p.reader._raw = p; return p
def data():
    w = io.BufferedWriter(io.BytesIO()); w.write(b'a'); return w
makes = [both, reader, writer, under, text, lambda: buffered(io.BufferedReader), lambda: buffered(io.BufferedWriter), lambda: buffered(io.TextIOWrapper),
         zipped, Raw, lambda: io.BufferedReader(Raw()), lambda: io.TextIOWrapper(io.BufferedRWPair(Raw(), Raw())),
         pypair, lambda: pybuffered(_pyio.BufferedReader), lambda: pybuffered(_pyio.BufferedWriter), pytext, pytwo]
sys.unraisablehook = lambda u: None
for make in makes:
    make(), data(); gc.collect(); gc.collect()
kept = [[make(), data()] for make in makes]
print('end')
`)
	if !strings.HasSuffix(stdout, "end\n") {
		t.Errorf("got:\n%s%.2000s", stdout, stderr)
	}
}
