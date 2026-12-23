// The functions of Modules/signalmodule.c of CPython 3.15.3 that the rest
// of the interpreter calls, on the systems where orochi does not build
// the _signal module (signalmodule.go builds on darwin and linux).
//
// orochi: there are no signals here: no handler is ever installed or
// tripped, so the checks find none, and PyErr_CheckSignals only runs the
// scheduled collection as CPython's does. CPython's Windows module (the
// signals of the C runtime, the SIGINT event, set_wakeup_fd's sockets) is
// not translated yet.

package vm

/* --- Include/internal/pycore_signal.h ---------------------------------- */

// Py_NSIG is NSIG of the C runtime's <signal.h>.
const Py_NSIG = 23

/* --- Modules/signalmodule.c ---------------------------------------------- */

// _PySignal_Fini clears the signals of the run of tstate: there are none.
func _PySignal_Fini(tstate *ThreadState) {}

/* Declared in pyerrors.h */
func PyErr_CheckSignals(ts *ThreadState) int {
	tstate := ts
	/* Opportunistically check if the GC is scheduled to run and run it
	   if we have a request. This is done here because native code needs
	   to call this API if is going to run for some time without executing
	   Python code to ensure signals are handled. Checking for the GC here
	   allows long running native code to clean cycles created using the C-API
	   even if it doesn't run the evaluation loop */
	if _Py_eval_breaker_bit_is_set(tstate, _PY_GC_SCHEDULED_BIT) && !tstate.unwinds {
		_Py_unset_eval_breaker_bit(tstate, _PY_GC_SCHEDULED_BIT)
		_Py_RunGC(tstate)
	}
	// orochi: see signalmodule.go.
	if tstate.unwinds {
		greenlet_unwind(tstate)
		return -1
	}
	if _Py_eval_breaker_bit_is_set(tstate, _PY_ASYNC_EXCEPTION_BIT) {
		// _PyEval_RaiseAsyncExc: the asynchronous exception that
		// PyThreadState_SetAsyncExc set is raised here too.
		_Py_unset_eval_breaker_bit(tstate, _PY_ASYNC_EXCEPTION_BIT)
		if exc := tstate.asyncExc.Swap(nil); exc != nil {
			_PyErr_SetNoneValue(tstate, *exc)
			return -1
		}
	}

	// orochi: the memory limit (memlimit.go), a step of the budget of the
	// Run of tstate (steps.go) and its cancellation (cancel.go), which the
	// code that runs long checks with the signals.
	_PyThreadState_HandleGILRequest(tstate)
	if _PyMem_HandleBit(tstate) != 0 {
		return -1
	}
	if _PyThreadState_HandleSteps(tstate, 1) != 0 {
		return -1
	}
	if tstate.cancel != nil && _PyThreadState_CheckCancel(tstate) != 0 {
		return -1
	}

	if !_Py_ThreadCanHandleSignals(tstate, tstate.interp) {
		return 0
	}

	return _PyErr_CheckSignalsTstate(tstate)
}

/* Declared in cpython/pyerrors.h */
func _PyErr_CheckSignalsTstate(tstate *ThreadState) int {
	return 0
}

// _PyErr_CheckSignals runs the Python handlers of the signals that
// arrived: there are none.
func _PyErr_CheckSignals(ts *ThreadState) int {
	return _PyErr_CheckSignalsTstate(ts)
}

// signalHandlersPending reports whether a signal has arrived whose Python
// handler the thread of tstate has not run yet: none has (_Py_RunGC in
// gcmodule.go asks it).
func signalHandlersPending(tstate *ThreadState) bool {
	return false
}

// Simulate the effect of a signal arriving. The next time PyErr_CheckSignals
// is called,  the corresponding Python signal handler will be raised.
//
// Missing signal handler for the given signal number is silently ignored.
func PyErr_SetInterruptEx(interp *Interpreter, signum int) int {
	if signum < 1 || signum >= Py_NSIG {
		return -1
	}
	return 0
}

// PyErr_SetInterrupt simulates the arrival of SIGINT in the run of interp.
func PyErr_SetInterrupt(interp *Interpreter) {
	_ = PyErr_SetInterruptEx(interp, 2) // SIGINT
}

// UseCSignalDefaults does nothing: Go's runtime ignores none of the
// signals of the Windows C library.
func UseCSignalDefaults() {}

// ExitSigint returns the status of exit_sigint (pymain.go) on Windows:
// STATUS_CONTROL_C_EXIT, which cmd.exe detects.
func ExitSigint() int { return exit_sigint() }

// _PySignal_Init initializes the signals of the run of tstate: there are
// none.
func _PySignal_Init(tstate *ThreadState, install_signal_handlers int) int {
	return 0
}

// The caller doesn't have to hold the GIL
func _PyOS_InterruptOccurred(tstate *ThreadState) int {
	return 0
}

// The caller must to hold the GIL
func PyOS_InterruptOccurred(ts *ThreadState) int {
	return _PyOS_InterruptOccurred(ts)
}

// _PyOS_IsMainThread reports (1) whether ts is the main thread of the main
// interpreter.
func _PyOS_IsMainThread(ts *ThreadState) int {
	if _Py_ThreadCanHandleSignals(ts, ts.interp) {
		return 1
	}
	return 0
}

// sighub_thread_start and sighub_thread_end tell the hub of the signals of
// a thread (signalmodule_mask.go): there is none here.
func sighub_thread_start(ts *ThreadState, ident PyThread_ident_t)   {}
func sighub_thread_end(interp *Interpreter, ident PyThread_ident_t) {}

// interp_signals is what an interpreter keeps of the signals of its run:
// nothing here.
type interp_signals struct{}

// _PyOS_SignalEvent returns the channel that a signal of the run of ts
// closes: nil here, as no signal comes (see signalmodule_unix.go).
func _PyOS_SignalEvent(ts *ThreadState) <-chan struct{} {
	return nil
}

// eintr is the interruption of a wait by the signals of a run
// (signalmodule_eintr.go): none here, as no signal comes.
type eintr struct {
	end <-chan struct{} // runtime_end.go
}

// eintr_start returns the interruption of a wait of ts: none.
func eintr_start(ts *ThreadState) eintr { return eintr{} }

// eintr_start_lock returns the interruption of a wait of the parking lot:
// none.
func eintr_start_lock(ts *ThreadState) eintr { return eintr{} }

// eintr_start_restartable returns the interruption of the wait of a call
// that C restarts when the action of the signal has SA_RESTART: none.
func eintr_start_restartable(ts *ThreadState) eintr { return eintr{} }

// fd_wait_readable is the wait of a call that reads fd until fd is
// readable, which a signal interrupts (signalmodule_eintr.go): none here,
// as no signal comes.
func fd_wait_readable(ts *ThreadState, e eintr, fd int) int { return 0 }

// interrupted reports whether a signal tripped since the wait started:
// never.
func (e eintr) interrupted() bool { return false }

// raised returns the channel that gets a token with each signal: nil, which
// never has one.
func (e eintr) raised() <-chan struct{} { return nil }

// tripped reports whether a signal waits for its handler: never.
func (e eintr) tripped() bool { return false }

// event returns the channel that the next trip closes: nil, which never
// fires.
func (e eintr) event() <-chan struct{} { return nil }
