package vm

import (
	"math"
	"runtime"
	"runtime/debug"
	"strconv"
	"testing"
	"time"
)

// newWeakrefGCTest is newWaitTest for a program that is orochi's own, with a
// budget for a burst. settle() in the program waits until no collection of
// weakrefgc.go runs, collections() counts them and alive() the objects with
// callbacks that Go has not collected.
func newWeakrefGCTest(t *testing.T, burst time.Duration) *gilTest {
	gcPace.Lock()
	started := gcPace.started
	gcPace.started = true
	gcPace.Unlock()
	oldBurst := weakrefGCBurst
	weakrefGC.mu.Lock()
	weakrefGCBurst, weakrefGC.budget = burst, collectBudget{}
	weakrefGC.mu.Unlock()
	t.Cleanup(func() {
		for weakrefGC.running.Load() {
			time.Sleep(time.Millisecond)
		}
		weakrefGC.mu.Lock()
		weakrefGCBurst, weakrefGC.budget = oldBurst, collectBudget{}
		weakrefGC.mu.Unlock()
		gcPace.Lock()
		gcPace.started = started
		gcPace.Unlock()
	})
	g := newWaitTest(t, nil)
	first := weakrefGC.collections.Load()
	for name, f := range map[string]func(ts *ThreadState) Value{
		"settle": func(ts *ThreadState) Value {
			for weakrefGC.running.Load() {
				time.Sleep(100 * time.Microsecond)
			}
			return Py_None
		},
		"collections": func(ts *ThreadState) Value { return PyLong_FromLong(weakrefGC.collections.Load() - first) },
		"alive":       func(ts *ThreadState) Value { return PyLong_FromLong(ts.interp.gc.callbackLists.Load()) },
	} {
		def := &PyMethodDef{MlName: name, MlFlags: METH_NOARGS, MlMeth: methNoargs(func(ts *ThreadState, self Value) Value { return f(ts) })}
		if PyDict_SetItemString(g.ts, g.globals, name, PyCFunction_NewEx(def, NULL, NULL)) < 0 {
			t.Fatal(formatExceptionForPanic(g.ts))
		}
	}
	return g
}

// checkTrue runs src, which sets ok and the values that a failure shows.
func (g *gilTest) checkTrue(src string) {
	g.t.Helper()
	g.must(src)
	if values := reprOf(g.t, g.ts, g.get("values")); !Is(g.get("ok"), Py_True) {
		g.t.Errorf("got %s", values)
	} else {
		g.t.Logf("got %s", values)
	}
}

// TestWeakrefGCDropped: of the objects with callbacks that a program makes and
// drops only a few are there at any time.
func TestWeakrefGCDropped(t *testing.T) {
	g := newWeakrefGCTest(t, time.Hour)
	g.checkTrue(`
states, most, before = {}, 0, alive()
def callback(ref): del states[ref]
def make(): states[weakref.ref(C(), callback)] = 1
for i in range(10000):
    make()
    settle()
    most = max(most, len(states), alive() - before)
values = most, collections()
ok = most <= 600 and 15 <= collections() <= 45
`)
}

// TestWeakrefGCKept: a program that keeps its objects has a collection each time
// that their number has doubled.
func TestWeakrefGCKept(t *testing.T) {
	g := newWeakrefGCTest(t, time.Hour)
	g.checkTrue(`
kept = weakref.WeakValueDictionary()
objects = []
for i in range(100000):
    o = C()
    objects.append(o)
    kept[i] = o
    settle()
values = len(kept), collections()
ok = len(kept) == 100000 and 5 <= collections() <= 12
`)
}

// TestWeakrefGCBudget: the collections of a large heap take a share of the time,
// and the program goes on while they run.
func TestWeakrefGCBudget(t *testing.T) {
	g := newWeakrefGCTest(t, time.Hour)
	g.def("running", func(*ThreadState) Value { return PyBool_FromLong(weakrefGC.running.Load()) })
	g.must("big = [[i] for i in range(6000000)]")
	runtime.GC()
	if !goHeapIsBig() {
		t.Fatal("the heap is not big")
	}
	g.must(`
refs = [None] * 1000
def callback(ref): pass
def make(ok):
    # until ok() is true
    end = time.monotonic() + 60
    while time.monotonic() < end:
        for i in range(1000):
            refs[i] = weakref.ref(C(), callback)
            if ok(): return True
    return False
`)
	g.checkTrue("ok = make(running)\nsettle()\nvalues = collections()")

	share := weakrefGCShare
	defer func() { weakrefGCShare = share }()
	budget := func(left, passed, share time.Duration) {
		weakrefGC.mu.Lock()
		defer weakrefGC.mu.Unlock()
		weakrefGC.budget = collectBudget{left: left, at: time.Now().Add(-passed)}
		weakrefGCBurst, weakrefGCShare = time.Nanosecond, share
	}
	// What is left allows one that takes more, and no time that passes counts.
	budget(time.Nanosecond, 0, math.MaxInt64)
	g.checkTrue(`
before = collections()
ok = make(lambda: collections() > before)
settle()
for _ in range(100): make(lambda i=iter(range(999)): next(i, None) is None)
settle()
values = before, collections()
ok = ok and collections() == before + 1
`)
	weakrefGC.mu.Lock()
	left := weakrefGC.budget.left
	weakrefGC.mu.Unlock()
	if left >= 0 {
		t.Errorf("%v are left after a collection", left)
	}
	// An hour later there is another one.
	budget(left, time.Hour, share)
	g.checkTrue(`
before = collections()
ok = make(lambda: collections() > before)
settle()
values = before, collections()
`)
}

// TestWeakrefGCEmbedded: the collections of an embedding program come out of the
// budget of the idle ones, which allows a few, whatever the number of the
// processors is: Go marks in another way when there are three or fewer.
func TestWeakrefGCEmbedded(t *testing.T) {
	procs := runtime.GOMAXPROCS(0)
	defer runtime.GOMAXPROCS(procs)
	for _, n := range []int{1, 2, 3, max(procs, 4)} {
		runtime.GOMAXPROCS(n)
		t.Run(strconv.Itoa(n), testWeakrefGCEmbedded)
	}
}

func testWeakrefGCEmbedded(t *testing.T) {
	g := newWeakrefGCTest(t, time.Hour)
	gcPace.Lock()
	gcPace.started = false // newWeakrefGCTest puts it back
	gcPace.Unlock()
	reset := func() {
		idleBudget.mu.Lock()
		idleBudget.collectBudget = collectBudget{}
		idleBudget.mu.Unlock()
	}
	reset()
	defer reset()
	g.must("kept = [[i] for i in range(300000)]") // a collection takes some ms
	g.checkTrue(`
def callback(ref): pass
refs = [None] * 1000
def make():
    for i in range(1000): refs[i] = weakref.ref(C(), callback)
for i in range(60):
    make()
    settle()
values = collections()
ok = 1 <= collections() <= 12
`)
}

// TestWeakrefGCQuiet: callbacks of which the program sees nothing, and weak
// references without one, cause no collection, nor does a program with GOGC=off.
func TestWeakrefGCQuiet(t *testing.T) {
	g := newWeakrefGCTest(t, time.Hour)
	g.checkTrue(`
import _weakref
s, d, r = weakref.WeakSet(), weakref.WeakKeyDictionary(), []
for i in range(3000):
    o = C()
    s.add(o)
    d[o] = i
    r.append(_weakref.ref(o))
settle()
values = collections()
ok = collections() == 0
`)
	g.checkTrue(`
from asyncio.selector_events import _SelectorSocketTransport as Transport
transports = weakref.WeakValueDictionary()
for i in range(3000):
    transports[i] = t = Transport.__new__(Transport)
    t._sock = None
values = collections()
ok = collections() == 0
`)
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	g.checkTrue(`
def callback(ref): pass
for i in range(3000): r.append(weakref.ref(C(), callback))
values = collections()
ok = collections() == 0
`)
}
