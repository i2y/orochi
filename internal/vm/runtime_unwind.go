// What a panic of the host's Go code leaves behind in a run that goes on: orochi's
// own. The host may recover such a panic behind its Run, as net/http does for each
// handler, and use the interpreter again.
//
// The panic unwinds the goroutine to the boundary of the Run (guardRun), through the
// interpreter loop and the Go code of the built-in functions. One kind of code it does
// not go through: SQLite's, which would stay in the middle of its work, with the mutexes
// and the file locks that it has. There the panic waits until SQLite has returned
// (panic_waits). The value of the panic stays the same, and when nobody recovers it,
// Go's report shows the stack of the place where it goes on.

package vm

// waitingPanic is a panic of the host's that waits (panic_waits).
type waitingPanic struct {
	value any
	// ts is the thread state that SQLite had called, and unwinds its unwinds before.
	ts      *ThreadState
	unwinds bool
}

// panic_waits is called with r, a panic of the code that a call of SQLite has called
// with ts, by the deferred function that recovered it. A fault of the run ends the run:
// the thread ends when it wants the GIL again. A panic of the host's waits, and goes on
// where the interpreter loop gets the result of the built-in function that has called
// SQLite, or before it runs other code: until then the thread runs no Python code, as in
// a greenlet that is unwound. What goes on for every run, as in the orochi command, goes
// on at once.
func panic_waits(ts *ThreadState, r any) {
	if _, exit := r.(runExit); exit {
		return // the thread ends when it wants the GIL again
	}
	f, origin := run_fault_of(ts, r)
	switch {
	case f != nil:
		run_end_by(ts.interp.runtime, f)
	case origin == panicOfHost:
		ts.thread.panicked = &waitingPanic{value: r, ts: ts, unwinds: ts.unwinds}
		ts.unwinds = true
		_Py_set_eval_breaker_bit(ts, _PY_UNWIND_BIT)
	default:
		panic(r)
	}
}

// panic_take ends the wait of the panic that waits in the thread of ts, and returns it,
// or nil.
func panic_take(ts *ThreadState) *waitingPanic {
	p := ts.thread.panicked
	if p == nil {
		return nil
	}
	ts.thread.panicked = nil
	if p.ts.unwinds = p.unwinds; !p.unwinds {
		_Py_unset_eval_breaker_bit(p.ts, _PY_UNWIND_BIT)
	}
	return p
}

// PyThreadState_PanicGoesOn is panic_goes_on for the package of the host, which it calls
// with the exception of a call: that can be SQLite's error.
func PyThreadState_PanicGoesOn(ts *ThreadState) { panic_goes_on(ts) }

// panic_goes_on raises the panic that waits in the thread of ts again, if there is one.
// Its name tells panic_origin whose panic it is.
func panic_goes_on(ts *ThreadState) {
	if p := panic_take(ts); p != nil {
		PyErr_Clear(ts) // the error of the call
		panic(p.value)
	}
}
