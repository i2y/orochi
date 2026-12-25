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
