//go:build darwin || linux

package vm

import (
	"runtime"
	"testing"
	"time"
)

// compacts gives the test's program the function compacts, which drops the entries of the
// dead objects from the registry, as a thread does at a safe point after a collection.
func (g *gilTest) compacts() {
	g.def("compacts", func(ts *ThreadState) Value {
		ts.interp.fin.compactRegistry()
		return Py_None
	})
}

// TestDroppedOutsideRegistry: a thread reads what two dropped objects still have to write,
// which wait in the queue, after the registry and the list of the databases have
// dropped their entries. The finalizer that another thread runs meanwhile keeps the
// others in the queue.
func TestDroppedOutsideRegistry(t *testing.T) {
	g := newGILTest(t)
	g.goCollects()
	g.compacts()
	src := droppedPrelude + `
import dbm.dumb, gc, shelve, threading, weakref
got, refs = [], []
class Holds:
    def __init__(self): self.f = open(P("a"), "w")
    def __del__(self): self.f.write("data"); self.f.close()
def drop():
    holds = Holds(); shelf = shelve.Shelf(dbm.dumb.open(P("db")), writeback=True)
    shelf["key"] = []; shelf["key"].append(1); refs.extend([weakref.ref(holds), weakref.ref(shelf)])
def look():
    got.append(read("a"))
    with shelve.Shelf(dbm.dumb.open(P("db"))) as shelf: got.append(shelf.get("key"))
class Outer:
    def __del__(self):
        drop()
        while any(ref() is not None for ref in refs): collected()
        open(P("b"), "w").close() # a look for databases, which can run no finalizer here
        compacts()
        thread = threading.Thread(target=look); thread.start(); thread.join()
Outer(); gc.collect(); shutil.rmtree(D)
assert got == [b"data", [1]], got
`
	returns(t, func() {
		if err := g.run(g.ts, src); err != "" {
			t.Error(err)
		}
	})
}

// TestDroppedOutsideRegistryBigHeap is TestDroppedFinalizersNeedEachOther after the
// registry has dropped the entries, in a process with so big a heap that a reader writes
// what a file object holds without a collection. The finalizer of the object that has
// the file still has to run, in the thread that reads, as the other one waits for it.
func TestDroppedOutsideRegistryBigHeap(t *testing.T) {
	g := newGILTest(t)
	g.ts.interp.fin.othersMax = time.Hour
	g.goCollects()
	g.compacts()
	heap := make([]byte, bigGoHeap+bigGoHeap/4)
	defer runtime.KeepAlive(heap)
	g.def("heap_is_big", func(*ThreadState) Value { return PyBool_FromLong(goHeapIsBig()) })
	src := droppedPrelude + `
import gc, threading, weakref
class Holds:
    def __init__(self, name, other): self.f = open(P(name), "w"); self.f.write("data"); self.other = other
    def __del__(self):
        if not threads:
            while refs[self.other]() is not None: collected()
            assert heap_is_big()
            compacts(); thread = threading.Thread(target=look, args=(self.other,)); threads.append(thread); thread.start()
        both.wait(); read(self.other); looked.append(self.other)
def look(name):
    read(name)
    if not looked: both.abort() # the other finalizer has not run, and would wait for good
def drop():
    a = Holds("a", "b"); b = Holds("b", "a"); refs.update(a=weakref.ref(a), b=weakref.ref(b))
both, looked, refs, threads = threading.Barrier(2), [], {}, []
drop(); gc.collect(); threads[0].join(); gc.collect(); shutil.rmtree(D)
assert sorted(looked) == ["a", "b"], looked
`
	returns(t, func() {
		if err := g.run(g.ts, src); err != "" {
			t.Error(err)
		}
	})
}

// TestDroppedOwnerFarFromFile: the object that has to write to a file is found also when
// the program has made many others between the two, before the file or after it, and when
// it got the file after another call had looked for its owner.
func TestDroppedOwnerFarFromFile(t *testing.T) {
	checkSameAsCPython(t, droppedPrelude+`
import gzip, io
class Plain:
    def __del__(self): pass
class Holds:
    def __init__(self, n):
        self.data = ""; self.many = [Plain() for i in range(n)]; self.f = open(P("a"), "w")
    def __del__(self): self.f.write(self.data); self.f.close()
def drop(n): Holds(n).data = "data"
for n in 0, 62, 63, 64, 65, 3000: drop(n); show(n, lambda: read("a"))
def give(looks):
    holds = Holds(0); many = [Plain() for i in range(100)]
    f = open(P("b"), "w")
    if looks: os.path.getsize(P("b"))
    holds.f = f; holds.data = "data"
for looks in False, True: give(looks); show("given", lambda: read("b"))
holds = Holds(100); holds.data = "data"; show("kept", lambda: read("a"))
holds = None; show("dropped", lambda: read("a"))
def zips(f):
    g = gzip.GzipFile(mode="wb", fileobj=f); many = [Plain() for i in range(3000)]; g.write(b"data")
f = open(P("c"), "wb"); zips(f); f.flush(); show("newer", lambda: gzip.decompress(read("c")))
f = io.BytesIO(); zips(f); show("BytesIO", lambda: gzip.decompress(f.getvalue()))
`)
}

// TestDroppedBeforeGenerator: a file is read that a dropped object has to write, after
// a collection has registered a generator that is older than the file.
func TestDroppedBeforeGenerator(t *testing.T) {
	checkSameAsCPython(t, droppedPrelude+`
import gc
class Holds:
    def __init__(self, f): self.f = f
    def __del__(self): self.f.write("data"); self.f.close()
def waits():
    try: yield
    finally: pass
old = waits(); next(old)
holds = Holds(open(P("a"), "w")); gc.collect(); holds = None
show("a", lambda: read("a"))
`)
}
