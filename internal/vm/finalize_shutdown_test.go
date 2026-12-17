package vm

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestShutdownCollectionsSkipped: the collections of the interpreter's
// finalization run Go's collector only when it can find something whose
// finalizer, weak reference callback or release then runs. In a program
// that leaves none of them, two Go collections run: those of the two
// collections of finalize_modules, before which the standard streams are
// alive. After the second, which finalizes the streams, no round collects
// again for what their finalizers released, and the collection of
// finalize_interp_clear runs none. (Py_FinalizeEx's first collection is a
// manual one, as gc.collect(), and is not counted.)
func TestShutdownCollectionsSkipped(t *testing.T) {
	before := shutdownGoCollections.Load()
	var stdout, stderr strings.Builder
	status := Py_BytesMain([]string{"orochi", "-I", "-S", "-c", "pass"}, strings.NewReader(""), &stdout, &stderr)
	if status != 0 || stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf("status %d, stdout %q, stderr %q", status, stdout.String(), stderr.String())
	}
	if n := shutdownGoCollections.Load() - before; n != 2 {
		t.Errorf("the finalization ran Go's collector %d times, want 2", n)
	}
}

// entryArmed reports whether obj has an entry of ts's registry that is
// armed (finEntry.armed); it fails the test when obj has no entry.
func entryArmed(t *testing.T, ts *ThreadState, obj Value) bool {
	t.Helper()
	fs := &ts.interp.fin
	found := false
	for i := range fs.registry {
		if fs.registry[i].wp.Value() != obj.O {
			continue
		}
		found = true
		if fs.registry[i].armed() {
			return true
		}
	}
	if !found {
		t.Fatalf("%s has no entry in the registry", reprOf(t, ts, obj))
	}
	return false
}

// TestShutdownCollectionArmedObjects: an object with a finalizer is armed
// until it is finalized; a file, until it is closed; a generator that has
// something to finalize, until it finishes.
func TestShutdownCollectionArmedObjects(t *testing.T) {
	g := newGILTest(t)
	path := filepath.Join(t.TempDir(), "data.txt")
	if err := g.run(g.ts, `
import gc
class A:
    def __del__(self): pass
a = A()
def gen():
    try:
        yield 1
    finally:
        pass
it = gen()
next(it)
f = open(`+"'"+path+"'"+`, "w")
`); err != "" {
		t.Fatal(err)
	}
	f := g.get("f")
	var buffer, raw Value
	if err := g.run(g.ts, "buffer, raw = f.buffer, f.buffer.raw"); err != "" {
		t.Fatal(err)
	}
	buffer, raw = g.get("buffer"), g.get("raw")
	for _, name := range []string{"a", "it", "f", "buffer", "raw"} {
		if !entryArmed(t, g.ts, g.get(name)) {
			t.Errorf("%s is not armed", name)
		}
	}
	if err := g.run(g.ts, `
f.close()
for _ in it: pass
a.__del__ = None
`); err != "" {
		t.Fatal(err)
	}
	for name, v := range map[string]Value{"f": f, "buffer": buffer, "raw": raw, "it": g.get("it")} {
		if entryArmed(t, g.ts, v) {
			t.Errorf("%s is armed after it was closed or finished", name)
		}
	}
	if !entryArmed(t, g.ts, g.get("a")) {
		t.Error("a is not armed before it is finalized")
	}
	finalizeObject(g.ts, g.get("a"))
	if entryArmed(t, g.ts, g.get("a")) {
		t.Error("a is armed after it was finalized")
	}
}

// TestShutdownCollectionCallbackLists: a list of weak references counts
// among those whose callbacks a collection can run from the first weak
// reference with a callback to its referent until Go collects the
// referent; a weak reference without a callback, or to a static type,
// which is never collected, does not count.
func TestShutdownCollectionCallbackLists(t *testing.T) {
	g := newGILTest(t)
	gcs := &g.ts.interp.gc
	if err := g.run(g.ts, `
import gc, weakref
log = []
class C: pass
c = C()
for _ in range(3): gc.collect()
`); err != "" {
		t.Fatal(err)
	}
	n0 := gcs.callbackLists.Load()
	if err := g.run(g.ts, "r1 = weakref.ref(c)\nr2 = weakref.ref(int, log.append)"); err != "" {
		t.Fatal(err)
	}
	if n := gcs.callbackLists.Load(); n != n0 {
		t.Errorf("after a weak reference without a callback and one to int: %d lists, want %d", n, n0)
	}
	if err := g.run(g.ts, "r3 = weakref.ref(c, log.append)\nr4 = weakref.ref(c, log.append)"); err != "" {
		t.Fatal(err)
	}
	if n := gcs.callbackLists.Load(); n != n0+1 {
		t.Errorf("after two weak references with callbacks to one object: %d lists, want %d", n, n0+1)
	}
	if err := g.run(g.ts, "del c\nfor _ in range(3): gc.collect()\nn = len(log)"); err != "" {
		t.Fatal(err)
	}
	if got := reprOf(t, g.ts, g.get("n")); got != "2" {
		t.Errorf("%s callbacks ran, want 2", got)
	}
	if n := gcs.callbackLists.Load(); n != n0 {
		t.Errorf("after the referent was collected: %d lists, want %d", n, n0)
	}
}

// TestShutdownCollectionReleases: a SQLite connection's release of its
// handle counts until Go collects the connection.
func TestShutdownCollectionReleases(t *testing.T) {
	g := newGILTest(t)
	fs := &g.ts.interp.fin
	if err := g.run(g.ts, "import gc, sqlite3\nfor _ in range(3): gc.collect()"); err != "" {
		t.Fatal(err)
	}
	n0 := fs.releases.Load()
	if err := g.run(g.ts, "con = sqlite3.connect(':memory:')\ncon.execute('select 1').fetchall()"); err != "" {
		t.Fatal(err)
	}
	if n := fs.releases.Load(); n <= n0 {
		t.Errorf("with a connection: %d releases, want more than %d", n, n0)
	}
	if err := g.run(g.ts, "del con\nfor _ in range(3): gc.collect()"); err != "" {
		t.Fatal(err)
	}
	if n := fs.releases.Load(); n != n0 {
		t.Errorf("after the connection was collected: %d releases, want %d", n, n0)
	}
}

// TestAsyncGenRegisteredWhenHooksInited: an async generator is registered
// for finalization when its hooks are initialized, at its first __anext__,
// asend, athrow or aclose; before, it has not started and has no finalizer
// hook, and finalizing it would do nothing.
func TestAsyncGenRegisteredWhenHooksInited(t *testing.T) {
	g := newGILTest(t)
	if err := g.run(g.ts, `
async def agen():
    yield 1
ag = agen()
`); err != "" {
		t.Fatal(err)
	}
	ag := g.get("ag")
	registered := func() bool {
		for _, e := range g.ts.interp.fin.registry {
			if e.wp.Value() == ag.O {
				return true
			}
		}
		return false
	}
	if registered() {
		t.Error("an async generator that was never iterated is registered")
	}
	if err := g.run(g.ts, "nx = ag.__anext__()"); err != "" {
		t.Fatal(err)
	}
	if !registered() {
		t.Error("an async generator is not registered after its first __anext__()")
	}
	if !entryArmed(t, g.ts, ag) {
		t.Error("an async generator whose hooks are initialized is not armed")
	}
}
