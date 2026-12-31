package vm

import "testing"

// handOverTest has a thread of Python code that runs functions, and the functions
// of the wait for it:
//
//	hand(f)     gives f to the thread and waits; it returns how the wait has ended
//	without(n)  lets go of the GIL n times for a moment
//	outside()   waits without the GIL, and does not say that this takes time,
//	            until let() is called
type handOverTest struct {
	*attrTest
	h   GILHandOver
	let chan struct{}
}

var handOverResults = [...]string{HandOverEnded: "ended", HandOverWaits: "waits", HandOverIdles: "idles", HandOverRuns: "runs", HandOverNone: "none"}

func newHandOverTest(t *testing.T) *handOverTest {
	a := &handOverTest{attrTest: newAttrTest(t), let: make(chan struct{})}
	noargs := func(name string, f func(ts *ThreadState) Value) {
		ml := &PyMethodDef{MlName: name, MlFlags: METH_NOARGS, MlMeth: methNoargs(func(ts *ThreadState, _ Value) Value { return f(ts) })}
		if PyDict_SetItemString(a.ts, a.globals, name, PyCFunction_NewEx(ml, NULL, NULL)) < 0 {
			t.Fatal(formatExceptionForPanic(a.ts))
		}
	}
	noargs("begin", func(ts *ThreadState) Value { a.h.Begin(ts); return Py_None })
	noargs("end", func(ts *ThreadState) Value { a.h.End(ts); return Py_None })
	noargs("wait", func(ts *ThreadState) Value {
		r, took := a.h.Wait(ts)
		if took < 0 || (took == 0) != (r == HandOverNone) && r != HandOverNone {
			t.Errorf("the wait has ended with %q after %v", handOverResults[r], took)
		}
		return PyUnicode_FromString(handOverResults[r])
	})
	noargs("moment", func(ts *ThreadState) Value { PyEval_RestoreThread(PyEval_SaveThread(ts)); return Py_None })
	noargs("outside", func(ts *ThreadState) Value {
		save := PyEval_SaveThread(ts)
		<-a.let
		PyEval_RestoreThread(save)
		return Py_None
	})
	noargs("let", func(ts *ThreadState) Value {
		save := PyEval_SaveThread(ts) // the thread may need the GIL before it comes to outside
		a.let <- struct{}{}
		PyEval_RestoreThread(save)
		return Py_None
	})
	a.run(`
import queue, sys, threading, time
tasks = queue.SimpleQueue()

def work():
    while (f := tasks.get()) is not None:
        begin()
        try:
            f()
        finally:
            end()

def hand(f):
    tasks.put(f)
    return wait()

def without(n):
    for i in range(n):
        moment()

def until(want, f, after=lambda: None):
    """Hand f over until the wait ends so. A slow machine can take longer to begin f
    than the wait lasts, or stop its thread."""
    while (got := hand(f)) != want:
        assert got in ("none", "idles", "waits"), got
        after()
    after()

worker = threading.Thread(target=work)
worker.start()
`)
	return a
}

func (a *handOverTest) end() {
	a.t.Helper()
	a.run("tasks.put(None)\nworker.join()")
	gil := a.ts.interp.ceval.gil
	if n := gil.coming.Load(); n != 0 || gil.handOver != nil || a.h.runner != nil || a.h.owner != nil {
		a.t.Errorf("after the hand-overs %d threads come, and the wait %v is there", n, gil.handOver)
	}
	if a.ts.gilWaited != 0 || a.ts.waitsLong {
		a.t.Error("the thread still has the marks of a wait")
	}
}

// TestHandOver: the thread that has handed the GIL over comes back when the
// function has ended, and also while it goes on. Each part would hang otherwise.
func TestHandOver(t *testing.T) {
	a := newHandOverTest(t)
	defer a.end()
	a.run(`
assert wait() == "none"  # no thread comes

done = []
until("ended", lambda: done.append(1), lambda: None)
until("ended", lambda: without(5))

# The functions go on until this thread has told them to end.
lock = threading.Lock()
lock.acquire()
until("waits", lock.acquire, lock.release)
gate = threading.Event()
def passes():
    gate.wait()
    gate.clear()
    reached.put(1)
reached = queue.SimpleQueue()
until("waits", passes, lambda: (gate.set(), reached.get()))
until("waits", lambda: time.sleep(0.001))
until("idles", outside, let)

def computes():
    while running:
        pass
    ended.put(1)
ended = queue.SimpleQueue()
running = True
while (got := hand(computes)) != "runs":
    assert got == "none", got
    running = False
    ended.get()
    running = True
assert ended.empty()
running = False
ended.get()
until("ended", int)
`)
}

// TestHandOverErrors: an exception, a function that never says that it has begun,
// one that has begun without being asked, and a second wait beside the first.
func TestHandOverErrors(t *testing.T) {
	a := newHandOverTest(t)
	defer a.end()
	a.run(`
begin()
end()
silent = queue.SimpleQueue()
def other():
    while (f := silent.get()) is not None:
        f()
thread = threading.Thread(target=other)
thread.start()
silent.put(int)
assert wait() == "none"
seen = []
def second():
    seen.append(wait())
    end()  # of nobody
silent.put(second)
wait()
while not seen:
    time.sleep(0)
assert seen == ["none"]

# One waits while the other does: only the first gets anything.
def both():
    silent.put(int)
    seen.append(wait())
    lock.acquire()
lock = threading.Lock()
lock.acquire()
until("waits", both, lock.release)
assert set(seen) == {"none"}, seen
silent.put(None)
thread.join()
`)
}

// TestHandOverFor: the thread waits in Go, and gets the word once the GIL is free.
func TestHandOverFor(t *testing.T) {
	a := newHandOverTest(t)
	defer a.end()
	turn := make(chan struct{}, 1)
	var runner *ThreadState
	var given Value
	add := func(name string, ml *PyMethodDef) {
		ml.MlName = name
		if PyDict_SetItemString(a.ts, a.globals, name, PyCFunction_NewEx(ml, NULL, NULL)) < 0 {
			t.Fatal(formatExceptionForPanic(a.ts))
		}
	}
	add("turn", &PyMethodDef{MlFlags: METH_NOARGS, MlMeth: methNoargs(func(ts *ThreadState, _ Value) Value {
		runner = ts
		for given.IsNULL() {
			PyThread_WaitChan(ts, turn, nil, nil)
		}
		f := given
		given = NULL
		return f
	})})
	add("hand_for", &PyMethodDef{MlFlags: METH_O, MlMeth: methO(func(ts *ThreadState, _, f Value) Value {
		given = f
		r, _ := a.h.WaitFor(ts, runner, turn)
		return PyUnicode_FromString(handOverResults[r])
	})})
	add("never", &PyMethodDef{MlFlags: METH_NOARGS, MlMeth: methNoargs(func(ts *ThreadState, _ Value) Value {
		r, _ := a.h.WaitFor(ts, runner, make(chan struct{}, 1)) // a word that goes astray
		return PyUnicode_FromString(handOverResults[r])
	})})
	a.run(`
def work():
    ready.set()
    while (f := turn()) is not None:
        try:
            f()
        finally:
            end()
        idle.put(1)
ready, idle = threading.Event(), queue.SimpleQueue()
other = threading.Thread(target=work)
other.start()
ready.wait()
while hand_for(int) == "none":  # the thread may not have come to its turn
    idle.get()
idle.get()

def until_for(want, f, after=lambda: None):
    while (got := hand_for(f)) != want:
        assert got in ("none", "idles", "waits"), got
        after()
        idle.get()
    after()
    idle.get()

done = []
until_for("ended", lambda: done.append(1))
assert done and set(done) == {1}
for i in range(100):
    hand_for(lambda: done.append(i))
    idle.get()
assert done[-100:] == list(range(100)), done
lock = threading.Lock()
lock.acquire()
until_for("waits", lock.acquire, lock.release)
until_for("ended", lambda: without(5))
until_for("idles", outside, let)
assert never() == "none"
hand_for(None)
other.join()
`)
}

// TestHandOverBesideThreads: results and the counts of the GIL are right while
// other threads compute, wait and give functions to threads, with short switch
// intervals.
func TestHandOverBesideThreads(t *testing.T) {
	a := newHandOverTest(t)
	defer a.end()
	a.run(`
def busy():
    while running:
        for i in range(100):
            pass

def moves():
    q = queue.SimpleQueue()
    while running:
        q.put(1)
        q.get()
        time.sleep(0)
        without(2)

running = True
threads = [threading.Thread(target=f) for f in (busy, moves, moves)]
interval = sys.getswitchinterval()
results = queue.SimpleQueue()
lock = threading.Lock()
functions = (lambda: None, lambda: without(3), lambda: time.sleep(1e-5), lambda: sum(range(2000)), lambda: lock.acquire(timeout=1e-5) and lock.release())
def numbered(i):
    def f():
        functions[i % len(functions)]()
        results.put(i)
    return f
try:
    for t in threads:
        t.start()
    for seconds in 1e-6, 1e-4, interval:
        sys.setswitchinterval(seconds)
        for i in range(150):
            hand(numbered(i))
        assert [results.get() for i in range(150)] == list(range(150))
finally:
    running = False
    sys.setswitchinterval(interval)
    for t in threads:
        t.join()
`)
}

// TestHandOverWakes: which releases of the GIL end the wait at once.
func TestHandOverWakes(t *testing.T) {
	var gil _gil_runtime_state
	owner, runner, other := new(ThreadState), new(ThreadState), new(ThreadState)
	h := &GILHandOver{owner: owner, wake: make(chan struct{}, 1)}
	check := func(what string, ts *ThreadState, want bool) {
		t.Helper()
		h.released(ts, &gil)
		h.released(ts, &gil) // which must not block
		got := false
		select {
		case <-h.wake:
			got = true
		default:
		}
		if got != want {
			t.Errorf("%s: woken: %v", what, got)
		}
	}
	gil.coming.Store(1)
	check("the owner itself", owner, false)
	check("a thread while the one that begins comes", other, false)
	gil.coming.Store(0)
	check("the last thread that came", other, true)
	h.runner = runner
	check("another thread", other, false)
	check("a thread that has ended", nil, false)
	check("the function, for a moment", runner, false)
	if h.freed == 0 {
		t.Error("the time of the release is missing")
	}
	h.taken(other)
	if h.freed == 0 {
		t.Error("another thread has taken the GIL for the runner")
	}
	if h.taken(runner); h.freed != 0 || h.free <= 0 {
		t.Error("the runner has the GIL, and counts as one without")
	}
	free := h.free
	if h.taken(runner); h.free != free {
		t.Error("the time without the GIL counts twice")
	}
	h.released(runner, &gil)
	if h.wants(other); h.freed == 0 {
		t.Error("another thread wants the GIL for the runner")
	}
	if h.wants(runner); h.freed != 0 || h.free <= free {
		t.Error("the runner wants the GIL, and counts as one that does something without")
	}
	runner.waitsLong = true
	check("the function, for a lock", runner, true)
	runner.waitsLong, h.ended = false, true
	check("the thread after the function", runner, true)
}

// TestHandOverPendingCall: a pending call, as that of a signal, which comes while the
// function runs, is made by the main thread after the wait.
func TestHandOverPendingCall(t *testing.T) {
	a := newHandOverTest(t)
	defer a.end()
	ask := &PyMethodDef{MlName: "ask", MlFlags: METH_NOARGS, MlMeth: methNoargs(func(ts *ThreadState, _ Value) Value {
		if Py_AddPendingCall(ts.interp, func(ts *ThreadState, _ any) int {
			PyErr_SetString(ts, PyExc_KeyboardInterrupt, "asked")
			return -1
		}, nil) != 0 {
			t.Error("Py_AddPendingCall failed")
		}
		return Py_None
	})}
	if PyDict_SetItemString(a.ts, a.globals, "ask", PyCFunction_NewEx(ask, NULL, NULL)) < 0 {
		t.Fatal(formatExceptionForPanic(a.ts))
	}
	a.run(`
got = None
try:
    hand(ask)
    while True:
        time.sleep(0)
except KeyboardInterrupt as exc:
    got = str(exc)
assert got == "asked", got
until("ended", int)
`)
}

// TestCalleeKey: the ways in which a loop's libraries wrap a function lead to it.
func TestCalleeKey(t *testing.T) {
	a := newAttrTest(t)
	a.run(`
import contextvars
from functools import partial
def view(x): pass
def other(x): pass
class Handler:
    def handler(self, *args): pass
    def view(self): pass
    def __call__(self): pass
h = Handler()
run = contextvars.copy_context().run
same = [(view, (1,)), (partial(view, 1), ()), (partial(partial(view), x=1), ()), (run, (view, 1)), (partial(run, view, 1), ()),
        (partial(h.handler, None, (None, None, None), run, partial(view, 1)), ()), (partial(h.handler, run), (view,))]
others = [(other, ()), (run, ()), (len, ()), (h, ()), (h.view, ()), (int, ()), (partial(int), ())]
deep = view
for i in range(1000):
    deep = partial(deep, partial(view))
wrong = [(None, None), (deep, ()), (partial(h.handler, h.handler), (h.handler,)), (view, None)]
`)
	keys := func(list string) (keys []uintptr) {
		for _, v := range asList(a.eval(list)).ObItem {
			pair := asTuple(v).ObItem
			keys = append(keys, CalleeKey(pair[0], pair[1]))
		}
		return
	}
	same, others := keys("same"), keys("others")
	for i, k := range same {
		if k != same[0] {
			t.Errorf("same[%d] is another function", i)
		}
	}
	for i, k := range others {
		if k == same[0] || k == 0 {
			t.Errorf("others[%d]: %x", i, k)
		}
	}
	if others[5] != others[6] {
		t.Error("partial(int) is not int")
	}
	keys("wrong") // ends
}
