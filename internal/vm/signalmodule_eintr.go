//go:build darwin || linux

// The interruption of the blocking calls of the thread that handles
// signals by the signals of its run: what EINTR is to CPython (see
// signalmodule_unix.go, whose hub trips the signals).
//
// In C, a signal whose handler runs on the main thread interrupts the
// system call that the thread is blocked in, which fails with EINTR (the
// handlers of CPython are installed without SA_RESTART); the ported code
// then checks the signals (PyErr_CheckSignals, Py_MakePendingCalls),
// which runs the Python handler, and fails when the handler raises, or
// calls again with the time that remains (PEP 475). Go's runtime takes
// the signals on a thread of its own and restarts the system calls, so
// orochi's waits watch the signals of the run instead:
//   - A wait of the thread that handles signals (_Py_ThreadCanHandleSignals:
//     the main thread of the run) takes the count of the run's trips
//     (_signals_runtime_state.trips) when it starts (eintr_start); where
//     the wait releases the GIL itself, before it releases it. It is
//     interrupted when the count moves: trip_signal adds one, then closes
//     the run's event (signal_event), which the waits on Go channels
//     select on.
//   - An interrupted wait reports what C's call reports on EINTR: errno
//     EINTR, or the wait's own result (Py_PARK_INTR for the semaphores of
//     the parking lot, lock.go), so that the code above it, CPython's,
//     handles the signal as in C.
//   - The waits of the other threads are not interrupted, as signals reach
//     the main thread in CPython; nor are those of a run without signals.
//     A wait whose call cannot block (a timeout of 0) needs no
//     interruption.

package vm

/* --- the interruption of a wait ---------------------------------------- */

// eintr is the interruption of a wait by the signals of a run: the run's
// signal state and its count of trips when the wait started. The zero
// value interrupts nothing: the wait of a thread that does not handle
// signals, or of a run without signals.
type eintr struct {
	state *_signals_runtime_state
	n     uint64
}

// eintr_start returns the interruption of a wait of ts that starts now:
// the zero eintr unless ts is the thread that handles the signals of its
// run.
func eintr_start(ts *ThreadState) eintr {
	if ts == nil || ts.interp == nil || !_Py_ThreadCanHandleSignals(ts, ts.interp) {
		return eintr{}
	}
	state := sighub_state(ts.interp)
	if state == nil {
		return eintr{}
	}
	return eintr{state: state, n: state.trips.Load()}
}

// interrupted reports whether a signal tripped for the run since the wait
// started.
func (e eintr) interrupted() bool {
	return e.state != nil && e.state.trips.Load() != e.n
}

// event returns the run's event, which the next trip closes (nil, which
// never fires, for the zero eintr). A wait takes it, then checks
// interrupted, then waits on it, so that no trip is missed.
func (e eintr) event() <-chan struct{} {
	if e.state == nil {
		return nil
	}
	return e.state.signal_event()
}
