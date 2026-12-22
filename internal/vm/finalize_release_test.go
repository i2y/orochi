package vm

import (
	"testing"
	"time"
)

// TestReprDoesNotPinObjectSameAsCPython: taking the repr of an object does
// not keep it alive (Py_ReprLeave left the object in the unused slot of the
// repr stack, so a file whose repr had been taken was never collected and
// finalized).
func TestReprDoesNotPinObjectSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import gc, weakref
class C: pass
def f():
    c = C()
    repr(c)
    return weakref.ref(c)
wr = f()
gc.collect()
print(wr() is None)
class R:
    def __repr__(self): return "R" + repr([self])
def g():
    r = R()
    try:
        repr(r)
    except RecursionError:
        pass
    return weakref.ref(r)
class L(list): pass
def h():
    l = L()
    l.append(l)
    repr(l)
    return weakref.ref(l)
wr = g()
gc.collect()
print(wr() is None)
wr = h()
gc.collect()
print(wr() is None)
`)
}

// TestReleasesInPythonAreNotNative: a release that runs Python code waits for a
// safe point of a thread, and does not run where only native ones may: in a call
// of a file, whose lock the thread has, or on the thread of an idle run. Those are
// the __release_buffer__ of a class, and the end of a statement of sqlite3 with a
// window function that has rows left, which calls its finalize. A file and a socket
// are closed there, but the ResourceWarning about them is shown later.
func TestReleasesInPythonAreNotNative(t *testing.T) {
	const prelude = `
import os, socket, sqlite3, struct, warnings
warnings.simplefilter("always")
warnings.showwarning = lambda *args, **kwargs: ran.append(str(args[0]))
ran = []
class Buffer:
    def __buffer__(self, flags): return memoryview(bytes(4))
    def __release_buffer__(self, view): ran.append("buffer")
class Window:
    def step(self, x): pass
    def inverse(self, x): pass
    def value(self): return 0
    def finalize(self): ran.append("window"); return 0
db = sqlite3.connect(":memory:")
db.execute("create table t(x)"); db.execute("insert into t values (zeroblob(4))")
def buffer(): next(struct.iter_unpack("2s", Buffer()))
def window(): db.execute("select w(1) over (order by y) from (select 1 y union all select 2)").fetchone()
def cursor(): db.execute("select 1 union all select 2").fetchone()
def blob(): db.blobopen("t", "x", 1)
def file(): open(os.devnull)
def sock(): socket.socket()
`
	for _, c := range []struct {
		name           string
		native, python bool
	}{
		{"cursor", true, false}, {"blob", true, false}, {"buffer", false, true}, {"window", false, true},
		{"file", true, true}, {"sock", true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			g := newGILTest(t)
			src := prelude
			if c.name == "window" {
				src += "db.create_window_function('w', 1, Window)\n"
			}
			if err := g.run(g.ts, src+"import gc; gc.collect()\n"+c.name+"()\n"); err != "" {
				t.Fatal(err)
			}
			fs := &g.ts.interp.fin
			for deadline := time.Now().Add(60 * time.Second); fs.finalizerQueueLen() == 0; {
				if time.Now().After(deadline) {
					t.Fatal("the collector has not found the object")
				}
				python_sweep_all_frames(g.ts)
				collectGoGarbage()
			}
			for i := range fs.queue {
				if q := &fs.queue[i]; q.action != nil && q.dropPython() {
					t.Error("a cancelled Run drops the release")
				}
			}
			ran := func() int { return PyList_GET_SIZE(asList(g.get("ran"))) }
			if n := fs.runQueueNative(g.ts); (n != 0) != c.native || ran() != 0 {
				t.Errorf("%d native releases, %d in Python", n, ran())
			}
			runPendingFinalizers(g.ts)
			if (ran() != 0) != c.python {
				t.Errorf("%d releases in Python", ran())
			}
		})
	}
}

// TestFileCallWithoutStderr: a call of a file that the idle run has woken looks
// whether a thread is using sys.stderr, which the program may have deleted.
func TestFileCallWithoutStderr(t *testing.T) {
	g := newGILTest(t)
	if err := g.run(g.ts, "import sys; del sys.stderr"); err != "" {
		t.Fatal(err)
	}
	fs := &g.ts.interp.fin
	fs.idleWake.Store(true)
	fs.runInFileCall(g.ts)
	if fs.idleWake.Load() {
		t.Error("the call has not looked")
	}
}
