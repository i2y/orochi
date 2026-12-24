package vm

// Tests of ceval_gil.go and pystate_threads.go: thread states of an
// interpreter run Python code on goroutines of their own and hand the GIL
// over; pending calls, asynchronous exceptions, thread states shutting
// down, the switch interval and the recursion limit of every thread state.

import (
	"bytes"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// gilTest is an interpreter for the tests of the GIL, whose main thread
// state holds the GIL, and the globals that the tests' code runs in.
type gilTest struct {
	t       *testing.T
	ts      *ThreadState
	globals Value
	stderr  bytes.Buffer
}

func newGILTest(t *testing.T) *gilTest {
	t.Helper()
	g := &gilTest{t: t}
	var config PyConfig
	PyConfig_InitIsolatedConfig(&config)
	config.Stdin = strings.NewReader("")
	config.Stdout = &bytes.Buffer{}
	config.Stderr = &g.stderr
	config.WriteBytecode = 0
	ts, status := Py_InitializeFromConfig(&config)
	if _PyStatus_EXCEPTION(status) {
		t.Fatalf("start-up: %s: %s", status.Func, status.ErrMsg)
	}
	g.ts = ts
	g.globals = PyDict_New()
	if PyDict_SetItemString(ts, g.globals, "__builtins__", PyEval_GetBuiltins(ts)) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	if !_PyThreadState_IsAttached(ts) || ts.interp.ceval.gil.lastHolder.Load() != ts {
		t.Fatal("the main thread state does not hold the GIL after the start-up")
	}
	t.Cleanup(func() {
		Py_FinalizeEx(ts)
		for p := _PyThreadState_RemoveExcept(ts); p != nil; p = p.next {
			_PyThreadState_SetShuttingDown(p)
		}
	})
	return g
}

// run runs src in the test's globals with ts, which holds the GIL, and
// returns the exception it raised, formatted, or "".
func (g *gilTest) run(ts *ThreadState, src string) string {
	if PyRun_StringFlags(ts, []byte(src), Py_file_input, g.globals, g.globals, nil).IsNULL() {
		return formatExceptionForPanic(ts)
	}
	return ""
}

// get returns the global name.
func (g *gilTest) get(name string) Value {
	var v Value
	if PyDict_GetItemStringRef(g.ts, g.globals, name, &v) <= 0 {
		g.t.Fatalf("no global %s", name)
	}
	return v
}

// startThread runs fn on a new goroutine with a new thread state of the
// interpreter, attached as thread_run attaches it, and returns a channel
// that is closed once the thread state is deleted.
func (g *gilTest) startThread(fn func(ts *ThreadState)) (*ThreadState, chan struct{}) {
	tstate := _PyThreadState_New(g.ts.interp, _PyThreadState_WHENCE_THREADING)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_PyThreadState_Bind(tstate)
		PyEval_AcquireThread(tstate)
		fn(tstate)
		PyThreadState_Clear(tstate)
		_PyThreadState_DeleteCurrent(tstate)
	}()
	return tstate, done
}

// wait waits, with the GIL released, until done is closed.
func (g *gilTest) wait(done chan struct{}) {
	g.t.Helper()
	save := PyEval_SaveThread(g.ts)
	defer PyEval_RestoreThread(save)
	select {
	case <-done:
	case <-time.After(time.Minute):
		g.t.Fatal("the thread did not end")
	}
}

// TestGILHandOver runs two thread states whose loops wait for each other:
// each can only go on once the other dropped the GIL at its request.
func TestGILHandOver(t *testing.T) {
	g := newGILTest(t)
	_PyEval_SetSwitchInterval(g.ts, 1000)
	if got := _PyEval_GetSwitchInterval(g.ts); got != 1000 {
		t.Fatalf("switch interval = %d", got)
	}
	if e := g.run(g.ts, "import time\nend = time.monotonic() + 60\nstate = {'n': 0, 'last': None, 'log': []}\n"); e != "" {
		t.Fatal(e)
	}
	const loop = `
i = 0
while state['n'] < 20 and (i % 100_000 or time.monotonic() < end):
    if state['last'] != tag:
        state['last'] = tag
        state['n'] += 1
        state['log'].append(tag)
    i += 1
`
	gil := g.ts.interp.ceval.gil
	switches := gil.switchNumber
	var threadErr string
	_, done := g.startThread(func(ts *ThreadState) {
		threadErr = g.run(ts, "tag = 'b'\n"+strings.ReplaceAll(loop, "tag", "'b'"))
	})
	if e := g.run(g.ts, strings.ReplaceAll(loop, "tag", "'a'")); e != "" {
		t.Fatal(e)
	}
	g.wait(done)
	if threadErr != "" {
		t.Fatal(threadErr)
	}
	if n := PyLong_AsLong(g.ts, PyDict_GetItemString(g.ts, g.get("state"), "n")); n < 20 {
		t.Fatalf("the threads took turns %d times, want 20", n)
	}
	if gil.switchNumber-switches < 19 {
		t.Fatalf("%d GIL switches", gil.switchNumber-switches)
	}
	if g.ts.interp.threads.head != g.ts || g.ts.next != nil {
		t.Fatal("the thread state of the thread is still in the interpreter")
	}
	if !_PyThreadState_IsAttached(g.ts) || gil.lastHolder.Load() != g.ts {
		t.Fatal("the main thread state does not hold the GIL")
	}
}

// TestGILLine: a thread that waits for the GIL goes to the end of the line when its
// wait times out for the first time, and then keeps its place, however often its
// waits time out and in whatever order.
func TestGILLine(t *testing.T) {
	g := newGILTest(t)
	gil := g.ts.interp.ceval.gil
	poll := func(what string, ok func() bool) {
		t.Helper()
		for start := time.Now(); ; time.Sleep(50 * time.Microsecond) {
			gil.mutex.Lock()
			comes := ok()
			gil.mutex.Unlock()
			if comes {
				return
			}
			if time.Since(start) > time.Minute {
				t.Fatal(what)
			}
		}
	}
	waiters := func() []*condWaiter {
		gil.cond.mu.Lock()
		defer gil.cond.mu.Unlock()
		return slices.Clone(gil.cond.waiters)
	}
	// again waits until n threads wait, in other waits than those of before.
	again := func(n int, before []*condWaiter) {
		t.Helper()
		poll("the threads do not wait again", func() bool {
			now := waiters()
			return len(now) == n && !slices.ContainsFunc(now, func(w *condWaiter) bool { return slices.Contains(before, w) })
		})
	}
	const threads = 3
	for range 30 {
		_PyEval_SetSwitchInterval(g.ts, 20)
		var order []int // the GIL guards it
		var done []chan struct{}
		places := gil.nextPlace()
		for i := range threads {
			_, d := g.startThread(func(*ThreadState) { order = append(order, i) })
			done = append(done, d)
			// It has a place when it comes, and one when its wait has timed out.
			poll("the thread does not come", func() bool { return gil.places == places+2*uint64(i+1) })
		}
		for range 3 {
			again(threads, waiters())
		}
		// Now they wait once more, for good.
		gil.mutex.Lock()
		_PyEval_SetSwitchInterval(g.ts, uint64(time.Hour/time.Microsecond))
		before := waiters()
		gil.mutex.Unlock()
		again(threads, before)
		if n := gil.places - places; n != 2*threads {
			t.Fatalf("%d places for %d threads", n, threads)
		}
		all := make(chan struct{})
		go func() {
			defer close(all)
			for _, d := range done {
				<-d
			}
		}()
		g.wait(all) // gives the GIL up once
		if !slices.IsSorted(order) {
			t.Fatalf("the threads got the GIL in the order %v", order)
		}
	}
	if gil.waiting != 0 {
		t.Errorf("%d threads wait", gil.waiting)
	}
}

// TestGILLetsLineGoFirst: with one processor, a thread that takes the GIL again right
// after it has given it up lets one go first that has waited for a switch interval.
func TestGILLetsLineGoFirst(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	g := newGILTest(t)
	gil := g.ts.interp.ceval.gil
	_PyEval_SetSwitchInterval(g.ts, uint64(time.Hour/time.Microsecond))
	for i := range 100 {
		var got bool // the GIL guards it
		_, done := g.startThread(func(*ThreadState) { got = true })
		for waits := false; !waits; {
			time.Sleep(10 * time.Microsecond)
			gil.mutex.Lock()
			if waits = gil.waiting == 1; waits && i%2 == 0 {
				gil.since -= PyTime_t(2 * time.Hour)
			}
			gil.mutex.Unlock()
		}
		PyEval_RestoreThread(PyEval_SaveThread(g.ts))
		if i%2 == 0 && !got {
			t.Fatal("the thread that has waited for two hours did not get the GIL")
		}
		g.wait(done)
	}
}

// TestGILLineStands: the line for the GIL goes first after a switch interval in which it
// has not moved, but not sooner than after the default one.
func TestGILLineStands(t *testing.T) {
	const ms = PyTime_t(time.Millisecond)
	for _, c := range []struct {
		interval uint64 // in microseconds
		after    PyTime_t
		want     bool
	}{
		{DEFAULT_INTERVAL, 4 * ms, false}, {DEFAULT_INTERVAL, 6 * ms, true},
		{1, 4 * ms, false}, {1, 6 * ms, true},
		{50000, 49 * ms, false}, {50000, 51 * ms, true},
	} {
		gil := &_gil_runtime_state{since: 1000 * ms}
		gil.interval.Store(c.interval)
		if got := gil.lineStands(gil.since + c.after); got != c.want {
			t.Errorf("an interval of %d us, after %d ms: %v", c.interval, c.after/ms, got)
		}
	}
}

// TestGILOneProcessor: with one processor, a thread gets the GIL beside two others
// that compute.
func TestGILOneProcessor(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	g := newGILTest(t)
	gil := g.ts.interp.ceval.gil
	const most = 20
	var from uint64              // the number of the switches when the wait began
	var passed, stop atomic.Bool // the threads end with either
	over := PyModule_FromDef(g.ts, &PyModuleDef{MName: "over", MMethods: []PyMethodDef{{MlName: "over", MlMeth: func(*ThreadState, Value, []Value) Value {
		gil.mutex.Lock()
		if gil.switchNumber-from > most {
			passed.Store(true)
		}
		gil.mutex.Unlock()
		return PyBool_FromLong(passed.Load() || stop.Load())
	}, MlFlags: METH_FASTCALL}}})
	if PyDict_SetItemString(g.ts, g.globals, "host", over) < 0 {
		t.Fatal(formatExceptionForPanic(g.ts))
	}
	var done []chan struct{}
	for range 2 {
		_, d := g.startThread(func(ts *ThreadState) { g.run(ts, "while not host.over(): pass") })
		done = append(done, d)
	}
	for range 20 {
		save := PyEval_SaveThread(g.ts)
		for gil.lastHolder.Load() == save && !passed.Load() { // until another one has the GIL
			runtime.Gosched()
		}
		gil.mutex.Lock()
		from = gil.switchNumber
		gil.mutex.Unlock()
		PyEval_RestoreThread(save)
	}
	stop.Store(true)
	for _, d := range done {
		g.wait(d)
	}
	if passed.Load() {
		t.Errorf("a thread that waits for the GIL was passed over more than %d times", most)
	}
}

// TestGILSaveThread checks that a thread state that released the GIL
// (Py_BEGIN_ALLOW_THREADS) lets another one run, and gets it back.
func TestGILSaveThread(t *testing.T) {
	g := newGILTest(t)
	if e := g.run(g.ts, "out = []\n"); e != "" {
		t.Fatal(e)
	}
	ran := make(chan struct{})
	tstate, done := g.startThread(func(ts *ThreadState) {
		if e := g.run(ts, "out.append(1)\n"); e != "" {
			t.Error(e)
		}
		close(ran)
	})
	save := PyEval_SaveThread(g.ts)
	if save != g.ts || _PyThreadState_IsAttached(g.ts) {
		t.Fatal("PyEval_SaveThread left the thread state attached")
	}
	<-ran
	PyEval_RestoreThread(save)
	g.wait(done)
	if tstate.status.finalized != true || tstate.status.cleared != true {
		t.Fatal("the thread state was not cleared and deleted")
	}
	if e := g.run(g.ts, "assert out == [1], out\n"); e != "" {
		t.Fatal(e)
	}
}

// TestPendingCalls adds pending calls from goroutines that are not
// Python threads: those for the main thread run in the main thread at its
// next check of the eval breaker, and their exceptions are raised there;
// the others run in the thread that holds the GIL.
func TestPendingCalls(t *testing.T) {
	g := newGILTest(t)
	interp := g.ts.interp
	if e := g.run(g.ts, "flag = False\n"); e != "" {
		t.Fatal(e)
	}
	var calledBy *ThreadState
	go func() {
		time.Sleep(10 * time.Millisecond)
		r := Py_AddPendingCall(interp, func(ts *ThreadState, arg any) int {
			calledBy = ts
			return PyDict_SetItemString(ts, arg.(Value), "flag", Py_True)
		}, g.globals)
		if r != 0 {
			t.Errorf("Py_AddPendingCall = %d", r)
		}
	}()
	if e := g.run(g.ts, "while not flag:\n    pass\n"); e != "" {
		t.Fatal(e)
	}
	if calledBy != g.ts {
		t.Fatal("the pending call did not run in the main thread")
	}

	// A pending call that fails raises its exception in the code running.
	// The code adds it from its try statement, by calling arm: added before,
	// it would run at the first check of the eval breaker, at the start of
	// the code, and its exception would not be caught, in CPython too.
	arm := &PyMethodDef{MlName: "arm", MlFlags: METH_NOARGS, MlMeth: methNoargs(func(ts *ThreadState, self Value) Value {
		go func() {
			time.Sleep(10 * time.Millisecond)
			Py_AddPendingCall(interp, func(ts *ThreadState, arg any) int {
				PyErr_SetString(ts, PyExc_KeyboardInterrupt, "from a pending call")
				return -1
			}, nil)
		}()
		return Py_None
	})}
	if PyDict_SetItemString(g.ts, g.globals, "arm", PyCFunction_NewEx(arm, NULL, NULL)) < 0 {
		t.Fatal(formatExceptionForPanic(g.ts))
	}
	src := "try:\n    arm()\n    while True:\n        pass\nexcept KeyboardInterrupt as e:\n    caught = str(e)\n"
	if e := g.run(g.ts, src); e != "" {
		t.Fatal(e)
	}
	if s := PyUnicode_AsUTF8(asStr(g.get("caught"))); s != "from a pending call" {
		t.Fatalf("caught %q", s)
	}

	// Py_MakePendingCalls runs them at once.
	n := 0
	for i := 0; i < 3; i++ {
		if Py_AddPendingCall(interp, func(ts *ThreadState, arg any) int { n++; return 0 }, nil) != 0 {
			t.Fatal("Py_AddPendingCall failed")
		}
	}
	if Py_MakePendingCalls(g.ts) != 0 || n != 3 {
		t.Fatalf("Py_MakePendingCalls ran %d calls", n)
	}

	// A call for any thread runs in the thread that holds the GIL; one for
	// the main thread waits for it.
	if e := g.run(g.ts, "flag = False\n"); e != "" {
		t.Fatal(e)
	}
	mainOnly := false
	started := make(chan struct{})
	tstate, done := g.startThread(func(ts *ThreadState) {
		close(started)
		if e := g.run(ts, "while not flag:\n    pass\n"); e != "" {
			t.Error(e)
		}
	})
	save := PyEval_SaveThread(g.ts)
	<-started
	if Py_AddPendingCall(interp, func(ts *ThreadState, arg any) int { mainOnly = true; return 0 }, nil) != 0 {
		t.Fatal("Py_AddPendingCall failed")
	}
	calledBy = nil
	r := _PyEval_AddPendingCall(interp, func(ts *ThreadState, arg any) int {
		calledBy = ts
		return PyDict_SetItemString(ts, arg.(Value), "flag", Py_True)
	}, g.globals, 0)
	if r != _Py_ADD_PENDING_SUCCESS {
		t.Fatalf("_PyEval_AddPendingCall = %d", r)
	}
	<-done
	PyEval_RestoreThread(save)
	if calledBy != tstate {
		t.Fatal("the pending call for any thread did not run in the thread")
	}
	if mainOnly {
		t.Fatal("the pending call for the main thread ran in another thread")
	}
	if Py_MakePendingCalls(g.ts) != 0 || !mainOnly {
		t.Fatal("the pending call for the main thread did not run in it")
	}
}

// TestAsyncExc raises an exception in a thread that loops, from another
// thread (PyThreadState_SetAsyncExc).
func TestAsyncExc(t *testing.T) {
	g := newGILTest(t)
	if e := g.run(g.ts, "class Stop(Exception):\n    pass\nstarted = False\ncaught = None\n"); e != "" {
		t.Fatal(e)
	}
	// The callbacks of importlib for the locks of the modules that the start
	// imported run when a collection finds these: here, and not in the thread's
	// loop, as an exception that comes in a callback is reported and dropped.
	if e := g.run(g.ts, "import gc\ngc.collect()\n"); e != "" {
		t.Fatal(e)
	}
	tstate, done := g.startThread(func(ts *ThreadState) {
		src := "started = True\ntry:\n    while True:\n        pass\nexcept Stop as e:\n    caught = e\n"
		if e := g.run(ts, src); e != "" {
			t.Error(e)
		}
	})
	if e := g.run(g.ts, "while not started:\n    pass\n"); e != "" {
		t.Fatal(e)
	}
	stop := g.get("Stop")
	if n := PyThreadState_SetAsyncExc(g.ts, 1<<60, stop); n != 0 {
		t.Fatalf("SetAsyncExc of no thread = %d", n)
	}
	if n := PyThreadState_SetAsyncExc(g.ts, tstate.threadId, stop); n != 1 {
		t.Fatalf("SetAsyncExc = %d", n)
	}
	g.wait(done)
	if caught := g.get("caught"); !PyObject_TypeCheck(caught, asType(stop)) {
		t.Fatalf("the thread caught %s", formatExceptionForPanic(g.ts))
	}
}

// TestThreadStateShuttingDown checks that a thread state marked as
// shutting down never takes the GIL: its thread ends (PyThread_hang_thread)
// when it tries.
func TestThreadStateShuttingDown(t *testing.T) {
	g := newGILTest(t)
	tstate := _PyThreadState_New(g.ts.interp, _PyThreadState_WHENCE_THREADING)
	_PyThreadState_SetShuttingDown(tstate)
	if !_PyThreadState_MustExit(tstate) {
		t.Fatal("_PyThreadState_MustExit of a thread state shutting down is false")
	}
	ended := make(chan bool)
	go func() {
		returned := false
		defer func() { ended <- returned }()
		_PyThreadState_Bind(tstate)
		PyEval_AcquireThread(tstate)
		returned = true
	}()
	if <-ended {
		t.Fatal("PyEval_AcquireThread returned for a thread state shutting down")
	}
	if !_PyThreadState_IsAttached(g.ts) || g.ts.interp.ceval.gil.lastHolder.Load() != g.ts {
		t.Fatal("the main thread state lost the GIL")
	}
	PyThreadState_Clear(tstate)
	PyThreadState_Delete(tstate)

	// A thread waiting for the GIL when it is marked ends at its next
	// timed wait.
	waiter := _PyThreadState_New(g.ts.interp, _PyThreadState_WHENCE_THREADING)
	go func() {
		returned := false
		defer func() { ended <- returned }()
		_PyThreadState_Bind(waiter)
		PyEval_AcquireThread(waiter)
		returned = true
	}()
	if gil := g.ts.interp.ceval.gil; !comesTrue(func() bool { return gil.coming.Load() != 0 }) {
		t.Fatal("the thread does not wait for the GIL")
	}
	_PyThreadState_SetShuttingDown(waiter)
	select {
	case returned := <-ended:
		if returned {
			t.Fatal("PyEval_AcquireThread returned for a thread state shutting down")
		}
	case <-time.After(time.Minute):
		t.Fatal("the waiting thread did not end")
	}
	if _PyEval_ThreadsInitialized(g.ts) == 0 {
		t.Fatal("the GIL is not initialized")
	}
	PyThreadState_Clear(waiter)
	PyThreadState_Delete(waiter)
}

// TestThreadStatesList checks the list of thread states: identifiers,
// Py_SetRecursionLimit for each of them, and the reports of their frames
// and exceptions.
func TestThreadStatesList(t *testing.T) {
	g := newGILTest(t)
	interp := g.ts.interp
	a := PyThreadState_New(interp)
	b := _PyThreadState_New(interp, _PyThreadState_WHENCE_THREADING)
	_PyThreadState_Bind(b)
	if interp.threads.head != b || b.next != a || a.next != g.ts || g.ts.prev != a {
		t.Fatal("the thread states are not listed newest first")
	}
	if a.threadId == 0 || b.threadId == 0 || a.threadId == b.threadId || a.threadId == g.ts.threadId {
		t.Fatalf("thread identifiers %d, %d, %d", g.ts.threadId, a.threadId, b.threadId)
	}
	native := map[uint64]bool{uint64(os.Getpid()): true} // the first thread's
	for _, ts := range []*ThreadState{a, b} {
		id := PyThread_get_thread_native_id(ts)
		if id != native_thread_id(ts.threadId) || native[id] {
			t.Errorf("the native identifier of thread %d is %d", ts.threadId, id)
		}
		native[id] = true
	}
	if !_Py_IsMainThread(g.ts) || _Py_IsMainThread(a) {
		t.Fatal("_Py_IsMainThread")
	}
	if a.id <= g.ts.id || b.id <= a.id {
		t.Fatalf("unique ids %d, %d, %d", g.ts.id, a.id, b.id)
	}
	Py_SetRecursionLimit(g.ts, 345)
	for _, ts := range []*ThreadState{g.ts, a, b} {
		if ts.pyRecursionRemaining != 345 {
			t.Fatalf("recursion remaining %d", ts.pyRecursionRemaining)
		}
	}
	frames := _PyThread_CurrentFrames(g.ts)
	excs := _PyThread_CurrentExceptions(g.ts)
	if frames.IsNULL() || excs.IsNULL() {
		t.Fatal(formatExceptionForPanic(g.ts))
	}
	if n := PyDict_GET_SIZE(asDict(excs)); n != 3 {
		t.Fatalf("%d exceptions reported, want 3", n)
	}
	PyThreadState_Clear(a)
	PyThreadState_Delete(a)
	PyThreadState_Clear(b)
	PyThreadState_Delete(b)
	if interp.threads.head != g.ts || g.ts.next != nil || g.ts.prev != nil {
		t.Fatal("deleted thread states are still listed")
	}
}

// TestEvalBreakerChecks checks that pending calls run where C checks the
// eval breaker (_CHECK_PERIODIC): at the RESUME that starts a frame or
// follows a plain yield, after a CALL C does not inline and after
// CALL_FUNCTION_EX; not after CALL_KW, not after the call of a generator
// function (whose RETURN_GENERATOR comes before its RESUME), not where
// a yield from resumes (RESUME_AFTER_YIELD_FROM, JUMP_BACKWARD_NO_INTERRUPT),
// and not after CALL_LEN, the hit of a call of len after its first run,
// whether it takes the length itself (of a tuple) or calls the type's
// length (of a set), but at the JUMP_BACKWARD of the loop.
func TestEvalBreakerChecks(t *testing.T) {
	g := newGILTest(t)
	interp := g.ts.interp
	interrupt := func(ts *ThreadState, arg any) int {
		PyErr_SetString(ts, PyExc_KeyboardInterrupt, "pending")
		return -1
	}
	addPending := func(ts *ThreadState) {
		if Py_AddPendingCall(interp, interrupt, nil) != 0 {
			t.Error("Py_AddPendingCall failed")
		}
	}
	builtins := []*PyMethodDef{
		{MlName: "add_pending", MlFlags: METH_NOARGS,
			MlMeth: methNoargs(func(ts *ThreadState, self Value) Value { addPending(ts); return Py_None })},
		{MlName: "add_pending_kw", MlFlags: METH_FASTCALL | METH_KEYWORDS,
			MlMeth: methFastcallKw(func(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
				addPending(ts)
				return Py_None
			})},
	}
	for _, ml := range builtins {
		if PyDict_SetItemString(g.ts, g.globals, ml.MlName, PyCFunction_NewEx(ml, NULL, NULL)) < 0 {
			t.Fatal(formatExceptionForPanic(g.ts))
		}
	}

	// The RESUME that starts the module's code.
	addPending(g.ts)
	if e := g.run(g.ts, "started = True\n"); e != "KeyboardInterrupt: pending" {
		t.Fatalf("the start of the code: %q", e)
	}
	PyErr_Clear(g.ts)

	src := `def f():
    return 1

def gen():
    yield 1

def inner():
    yield 1
    yield 2

def outer():
    yield from inner()

def where(e):
    tb = e.__traceback__
    while tb.tb_next is not None:
        tb = tb.tb_next
    return tb.tb_frame.f_code.co_name, tb.tb_lineno

done = []
step = None
try:
    add_pending()
    step = "call"
except KeyboardInterrupt as e:
    done.append((step, where(e)))
try:
    add_pending_kw(x=1)
    step = "call_kw"
    len(())
    step = "len"
except KeyboardInterrupt as e:
    done.append((step, where(e)))
try:
    add_pending_kw(x=1)
    step = "before f"
    f()
    step = "f"
except KeyboardInterrupt as e:
    done.append((step, where(e)))
try:
    add_pending_kw(x=1)
    gen()
    step = "gen"
    len(*[()])
    step = "call_ex"
except KeyboardInterrupt as e:
    done.append((step, where(e)))
o = outer()
next(o)
try:
    add_pending_kw(x=1)
    step = "before next"
    next(o)
    step = "next"
except KeyboardInterrupt as e:
    done.append((step, where(e)))
s = {1}
try:
    for i in range(2):
        if i:
            add_pending_kw(x=1)
        step = i
        len(())
        step = "len %d" % i
        len(s)
        step = "len of a set %d" % i
except KeyboardInterrupt as e:
    done.append((step, where(e)))
`
	if e := g.run(g.ts, src); e != "" {
		t.Fatal(e)
	}
	got := PyUnicode_AsUTF8(asStr(PyObject_Repr(g.ts, g.get("done"))))
	want := "[(None, ('<module>', 23)), ('call_kw', ('<module>', 30)), ('before f', ('f', 1)), " +
		"('gen', ('<module>', 45)), ('before next', ('inner', 8)), ('len of a set 1', ('<module>', 67))]"
	if got != want {
		t.Fatalf("done = %s\nwant   %s", got, want)
	}
}

// TestEvalBreakerBitsDistinct checks that every event of _Py_HandlePending
// has a bit of its own: a bit that two events share asks for both, as the
// frame sweep of each Go collection did when it shared the bit of a
// stop-the-world request, which detached every thread and attached it
// again.
func TestEvalBreakerBitsDistinct(t *testing.T) {
	bits := map[string]uint64{
		"_PY_GIL_DROP_REQUEST_BIT":         _PY_GIL_DROP_REQUEST_BIT,
		"_PY_SIGNALS_PENDING_BIT":          _PY_SIGNALS_PENDING_BIT,
		"_PY_CALLS_TO_DO_BIT":              _PY_CALLS_TO_DO_BIT,
		"_PY_ASYNC_EXCEPTION_BIT":          _PY_ASYNC_EXCEPTION_BIT,
		"_PY_GC_SCHEDULED_BIT":             _PY_GC_SCHEDULED_BIT,
		"_PY_EVAL_PLEASE_STOP_BIT":         _PY_EVAL_PLEASE_STOP_BIT,
		"_PY_EVAL_EXPLICIT_MERGE_BIT":      _PY_EVAL_EXPLICIT_MERGE_BIT,
		"_PY_EVAL_JIT_INVALIDATE_COLD_BIT": _PY_EVAL_JIT_INVALIDATE_COLD_BIT,
		"_PY_FRAME_SWEEP_BIT":              _PY_FRAME_SWEEP_BIT,
		"_PY_CANCEL_BIT":                   _PY_CANCEL_BIT,
		"_PY_MEMORY_BIT":                   _PY_MEMORY_BIT,
		"_PY_STEPS_BIT":                    _PY_STEPS_BIT,
		"_PY_GIL_YIELD_BIT":                _PY_GIL_YIELD_BIT,
		"_PY_MONITORING_ACTIVE_BIT":        _PY_MONITORING_ACTIVE_BIT,
	}
	seen := map[uint64]string{}
	for name, bit := range bits {
		if bit == 0 || bit&(bit-1) != 0 {
			t.Errorf("%s = %#x is not a single bit", name, bit)
		}
		if other, ok := seen[bit]; ok {
			t.Errorf("%s and %s are both %#x", name, other, bit)
		}
		seen[bit] = name
	}
}
