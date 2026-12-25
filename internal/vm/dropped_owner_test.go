//go:build darwin || linux

package vm

import (
	"runtime"
	"slices"
	"sync/atomic"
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

// TestDroppedNotYetQueued: the program drops an object that writes to its file in its
// __del__, and asks for the size of the file. Go has found the object dead, and a thread
// has taken its entry off the registry, but Go has not come to queue its finalizer: a
// finalizer of the host is before it, which ends once the call waits, or has returned.
func TestDroppedNotYetQueued(t *testing.T) {
	g := newGILTest(t)
	fs := &g.ts.interp.fin
	run := func(src string) string { return g.run(g.ts, src) }
	if err := run(droppedPrelude + `
class Holds:
    def __init__(self): self.f = open(P("a"), "w")
    def __del__(self): self.f.write("data")
holds = Holds()
`); err != "" {
		t.Fatal(err)
	}
	started, end := make(chan struct{}), make(chan struct{})
	runtime.SetFinalizer(&struct{ p *int }{}, func(any) { close(started); <-end })
	runtime.GC()
	<-started
	defer waitGoFinalizers(time.Minute)
	if err := run("del holds"); err != "" {
		close(end)
		t.Fatal(err)
	}
	dead := comesTrue(func() bool {
		python_sweep_all_frames(g.ts)
		runtime.GC()
		return !slices.ContainsFunc(fs.registry, func(e finEntry) bool {
			o := e.wp.Value()
			return o != nil && o.ObType.TpName == "Holds"
		})
	})
	fs.compactRegistry()
	queued := fs.finalizerQueueLen()
	fs.goMax, fs.finalizersSlow = time.Hour, [2]bool{}
	var returned atomic.Bool
	waits := waitsIn("sleep", "waitGoFinalizers")
	go func() {
		defer close(end)
		for !returned.Load() && !waits() {
			time.Sleep(time.Millisecond)
		}
	}()
	err := run("size = os.path.getsize(P('a')); shutil.rmtree(D); assert size == 4, size")
	returned.Store(true)
	if !dead || queued != 0 {
		t.Fatalf("Go has found the object dead: %v, and queued %d finalizers", dead, queued)
	}
	if err != "" {
		t.Error(err)
	}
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

// TestDroppedOwnerHandsFileOn: after a look has seen two objects and the file of the
// first, the second gets the file, for itself or beside the first. The program drops it
// and reads what it has written in its __del__.
func TestDroppedOwnerHandsFileOn(t *testing.T) {
	checkSameAsCPython(t, droppedPrelude+`
import gzip, io
class Owner:
    def __init__(self, f, text): self.f = f; self.text = text
    def __del__(self):
        if self.f and not self.f.closed: self.f.write(self.text); self.f.flush()
def size(): return os.path.getsize(P("a"))
def hands(keeps, older):
    if older: b = Owner(None, "b")
    a = Owner(open(P("a"), "w"), "a"); size()
    if not older: b = Owner(None, "b")
    size(); b.f = a.f
    if not keeps: a.f = None
    return a
for keeps in False, True:
    for older in False, True:
        a = hands(keeps, older); show((keeps, older), lambda: read("a")); a = None
        show("then", lambda: read("a"))
def zips(f):
    first = gzip.GzipFile(mode="wb", fileobj=f); f.getvalue(); second = Owner(None, b"second"); f.getvalue()
    first.close(); second.f = f; return first
f = io.BytesIO(); first = zips(f); show("BytesIO", lambda: f.getvalue()[-6:])
`)
}

// TestDroppedOneOfTwoOwners: two objects have a file, of which the second got it after a
// look and after the program had made many other objects with a finalizer. The program drops
// the second one, and reads what it has written in its __del__.
func TestDroppedOneOfTwoOwners(t *testing.T) {
	checkSameAsCPython(t, droppedPrelude+`
class Plain:
    def __del__(self): pass
class Owner:
    def __init__(self, f, text): self.f = f; self.text = text
    def __del__(self):
        if self.f and not self.f.closed: self.f.write(self.text); self.f.flush()
def size(): return os.path.getsize(P("a"))
def shared(n, older, looks):
    if older: b = Owner(None, "b"); many = [Plain() for i in range(n)]
    a = Owner(open(P("a"), "w"), "a")
    if not older: b = Owner(None, "b"); many = [Plain() for i in range(n)]
    for i in range(looks): size()
    b.f = a.f; b = None; return a, many, read("a")
for n in 0, 62, 63, 64, 65, 66, 100, 1000:
    for older in False, True:
        a, many, text = shared(n, older, 1); print(n, older, text); a = None
a, many, text = shared(1000, False, 300); print("after many looks", text); a = None
`)
}

// TestDroppedManyObjects: beside many objects with a finalizer the looks for the owner of
// a file have an allowance, and find the owner that is near its file also after that is
// used up.
func TestDroppedManyObjects(t *testing.T) {
	g := newGILTest(t)
	fs := &g.ts.interp.fin
	src := droppedPrelude + `
class Plain:
    def __del__(self): pass
class Holds:
    def __init__(self, text): self.text = text; self.f = open(P("a"), "w")
    def __del__(self): self.f.write(self.text); self.f.close()
many = [Plain() for i in range(20000)]
for i in range(100):
    Holds(str(i)); got = read("a")
    assert got == str(i).encode(), (i, got)
shutil.rmtree(D)
`
	returns(t, func() {
		if err := g.run(g.ts, src); err != "" {
			t.Error(err)
		}
	})
	if limit := lookAll + lookEach*fs.noted; fs.looked > limit || fs.looked < limit-2*20200 {
		t.Errorf("the looks went through %d objects, want nearly %d", fs.looked, limit)
	}
}

// TestDroppedFileMakesNoLookWait: a look for the owner of a file waits for Go's
// finalizers when Go has found an object dead that may be an owner, and not for a file
// object.
func TestDroppedFileMakesNoLookWait(t *testing.T) {
	g := newGILTest(t)
	fs := &g.ts.interp.fin
	g.must(droppedPrelude + `
class Plain:
    def __del__(self): pass
kept, dropped, f = Plain(), Plain(), open(P("a"), "w")
f.close(); shutil.rmtree(D)
`)
	for _, name := range []string{"f", "dropped"} {
		fs.unqueued, fs.unqueuedHolder = false, false
		g.must("del " + name)
		found := comesTrue(func() bool {
			python_sweep_all_frames(g.ts)
			runtime.GC()
			fs.compactRegistry()
			return fs.unqueued
		})
		if !found || fs.unqueuedHolder != (name == "dropped") {
			t.Errorf("%s: found dead %v, a look waits %v", name, found, fs.unqueuedHolder)
		}
	}
}

// TestDroppedLookFrom: a look at few objects begins where it would, and one at many while
// the allowance lasts. After that it begins with the few before the file, or with the
// newest when there are many after it.
func TestDroppedLookFrom(t *testing.T) {
	d := &droppedState{}
	add := func(n int) {
		for range n {
			d.noted++
			d.holders = append(d.holders, holderEntry{seq: uint64(d.noted)})
		}
	}
	check := func(what string, after, near, want uint64) {
		if got := d.lookFrom(after, near); got != want {
			t.Errorf("%s: a look after %d beside a file at %d begins after %d, want %d", what, after, near, got, want)
		}
	}
	add(nearOld + nearNew)
	d.looked = 2 * lookAll
	check("few objects", 0, 1000, 0)
	add(10000 - nearOld - nearNew)
	d.looked = lookAll + lookEach*10000 - 10000
	check("the last of the allowance", 0, 9936, 0)
	d.looked++
	check("a new file", 0, 9936, 9936)
	check("an old file", 0, 5, 10000-nearNew)
	check("an old file that was looked at", 9900, 5, 9900)

	d.lookedAgain = lookAll + lookEach*10000 - nearNew
	if n, used := d.again(), d.lookedAgain; n != nearNew || used != lookAll+lookEach*10000 || d.again() != nearOld || d.lookedAgain != used {
		t.Errorf("a look goes through %d objects again and has used %d, then %d", n, used, d.lookedAgain)
	}
	d.lookedAgain, d.holders = 0, d.holders[:nearOld]
	if n := d.again(); n != nearOld || d.lookedAgain != 0 {
		t.Errorf("a look goes through %d of few objects again and has used %d", n, d.lookedAgain)
	}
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

// TestDroppedFileInVariable: a thread reads a file that the finalizer in another thread
// still has to write, and which that has in a variable only: it has taken the file out of
// the attribute, as GzipFile.close() does. The reader waits for it. The finalizer goes on
// once the reader waits, or has read too early.
func TestDroppedFileInVariable(t *testing.T) {
	g := newGILTest(t)
	g.ts.interp.fin.othersMax = time.Hour
	waits := waitsIn("sleep", "(*finalizerState).waitNeeded")
	g.def("reader_waits", func(ts *ThreadState) Value {
		save := PyEval_SaveThread(ts)
		time.Sleep(time.Millisecond)
		yes := waits()
		PyEval_RestoreThread(save)
		return PyBool_FromLong(yes)
	})
	src := droppedPrelude + `
import gc, gzip, io, threading
def meanwhile():
    begun.set()
    while threading.current_thread() is not thread and not ended.is_set() and not reader_waits(): pass
class Takes:
    def __init__(self): self.f = open(P("a"), "w")
    def __del__(self): f, self.f = self.f, None; meanwhile(); f.write("data"); f.close()
class Later(io.BufferedWriter):
    def close(self):
        if not self.closed: meanwhile()
        super().close()
def zips():
    f = Later(io.FileIO(P("a"), "w")); g = gzip.GzipFile(mode="wb", fileobj=f); g.myfileobj = f
    g.write(b"data")
def unzip():
    with gzip.open(P("a")) as f: return f.read()
def look(reads):
    begun.wait()
    try: got.append(reads())
    except Exception as e: got.append(repr(e))
    ended.set()
got = []
for drop, reads in (Takes, lambda: read("a")), (zips, unzip):
    begun, ended = threading.Event(), threading.Event()
    thread = threading.Thread(target=look, args=(reads,)); thread.start(); drop(); gc.collect(); thread.join()
shutil.rmtree(D)
assert got == [b"data", b"data"], got
`
	returns(t, func() {
		if err := g.run(g.ts, src); err != "" {
			t.Error(err)
		}
	})
}
