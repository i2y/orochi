//go:build (darwin || linux) && !orochi_nosqlite

package vm

import (
	"net"
	"runtime"
	"testing"
	"unsafe"
	"weak"
)

// TestRunGuardOf makes mistakes in a clean-up function of Go: that of an interpreter
// that is there ends its run, and one that is gone has none.
func TestRunGuardOf(t *testing.T) {
	ts := newTestThreadState(t)
	endsOnFault(ts.interp)
	var gone weak.Pointer[Interpreter]
	reported(t, func() { run_guard_of(gone, mistake) })
	if PyInterpreterState_HasEnded(ts.interp) {
		t.Fatal("a mistake of an interpreter that is gone ends another")
	}
	called := make(chan int, 1)
	func() {
		p := new([64]byte)
		runtime.AddCleanup(p, guarded_cleanup(ts, func(n int) {
			called <- n
			mistake()
		}), 7)
	}()
	if !comesTrue(func() bool { runtime.GC(); return PyInterpreterState_HasEnded(ts.interp) }) {
		t.Fatal("the run does not end")
	}
	if n := <-called; n != 7 {
		t.Errorf("the function gets %d", n)
	}
	checkMistake(t, ts)
}

// TestWeakrefListMistake: the clean-up function of an object that has weak references
// with callbacks makes a mistake.
func TestWeakrefListMistake(t *testing.T) {
	ts := newTestThreadState(t)
	endsOnFault(ts.interp)
	list := &weakrefList{interp: interpreterWeakPointer(ts.interp)}
	list.hasCallbacks.Store(true)
	head := ts.interp.threads.head
	ts.interp.threads.head = &ThreadState{next: head} // it has no interpreter
	defer func() { ts.interp.threads.head = head }()
	weakrefListCleanup(list)
	if len(ts.interp.gc.weakrefPending) != 1 {
		t.Error("the list is not queued")
	}
}

// TestTLSWorkerMistake makes a mistake in an operation that the worker of a TLS
// connection runs: the thread that waits for it is told.
func TestTLSWorkerMistake(t *testing.T) {
	ts := newTestThreadState(t)
	endsOnFault(ts.interp)
	var slot sslOpSlot
	op, _ := slot.getOrStart(ts, sslOpRead, false, func() func() sslOpResult {
		return func() sslOpResult { mistake(); return sslOpResult{} }
	})
	within(t, "the operation", slot.doneChan(op))
	if r := slot.collect(op); r.err != net.ErrClosed {
		t.Errorf("the result is %+v", r)
	}
	checkMistake(t, ts)
}

// codeRun is endedRun with the program src, in which here() calls f and module is a
// module, or NULL.
func codeRun(ts *ThreadState, src string, module Value, f func(ts *ThreadState)) <-chan any {
	here := PyCFunction_NewEx(&PyMethodDef{MlName: "here", MlFlags: METH_NOARGS, MlMeth: methNoargs(func(ts *ThreadState, _ Value) Value {
		f(ts)
		return Py_None
	})}, NULL, NULL)
	return endedRun(ts, func(ts *ThreadState) {
		globals := PyDict_New()
		PyDict_SetItemString(ts, globals, "here", here)
		if !module.IsNULL() {
			PyDict_SetItemString(ts, globals, "module", module)
		}
		if PyRun_StringFlags(ts, []byte(src), Py_file_input, globals, globals, nil).IsNULL() {
			panic(formatExceptionForPanic(ts))
		}
	})
}

// TestThreadEndMistake makes a mistake in the last steps of a thread of the program:
// what waits for the end of the thread is told all the same.
func TestThreadEndMistake(t *testing.T) {
	ts := newInitializedThreadState(t)
	endsOnFault(ts.interp)
	PyEval_SaveThread(ts)
	handles := make(chan *ThreadHandle, 1)
	done := codeRun(ts, `
import _thread
_thread.start_joinable_thread(here, daemon=False).join()
while True:
    pass
`, NULL, func(ts *ThreadState) {
		state := get_thread_state(PyImport_ImportModule(ts, "_thread"))
		HEAD_LOCK(ts.interp)
		defer HEAD_UNLOCK(ts.interp)
		node := state.shutdown_handles.next
		handle := llist_data[ThreadHandle](node, unsafe.Offsetof(ThreadHandle{}.shutdown_node))
		llist_remove(node)
		node.next, node.prev = node, nil
		handles <- handle
	})
	handle := within(t, "the thread", handles)
	if r := within(t, "the run", done); r != (runExit{}) {
		t.Errorf("the run went on: %v", r)
	}
	if !comesTrue(func() bool { return _PyEvent_IsSet(&handle.thread_is_exiting) }) {
		t.Error("the thread that ended is not told to be at its end")
	}
	if f := PyInterpreterState_Fault(ts.interp); f == nil {
		t.Error("the run has no fault")
	}
}

// TestGreenletEndMistake makes a mistake at the end of the goroutine of a greenlet: the
// thread, which waits for the greenlet in another goroutine, ends.
func TestGreenletEndMistake(t *testing.T) {
	ts := newInitializedThreadState(t)
	module := PyInit__greenlet(ts)
	if module.IsNULL() {
		t.Fatal(formatExceptionForPanic(ts))
	}
	endsOnFault(ts.interp)
	PyEval_SaveThread(ts)
	done := codeRun(ts, `
module.greenlet(here).switch()
while True:
    pass
`, module, func(ts *ThreadState) { PyThreadState_GreenletHost(ts).Ended = mistake })
	if r := within(t, "the run", done); r != (runExit{}) {
		t.Errorf("the run went on: %v", r)
	}
	checkMistake(t, ts)
}

// TestWaitsEndWithRun ends a run while its threads, whose Runs have no context that can
// end, are in waits of Go: they end with it.
func TestWaitsEndWithRun(t *testing.T) {
	for _, wait := range []struct{ src, in string }{
		{"import _signal; _signal.pause()", "pause"},
		{"import _signal; _signal.sigwait([_signal.SIGUSR1])", "signal_wait"},
	} {
		ts := newInitializedThreadState(t)
		endsOnFault(ts.interp)
		PyEval_SaveThread(ts)
		done := codeRun(ts, wait.src, NULL, nil)
		if !comesTrue(func() bool { return len(done) != 0 || waitsIn("select", wait.in)() }) || len(done) != 0 {
			t.Fatalf("%s: the thread does not wait", wait.src)
		}
		run_guard(ts.interp.runtime, mistake)
		if _, ok := within(t, wait.src, done).(runExit); !ok {
			t.Errorf("%s: the thread went on", wait.src)
		}
	}
}
