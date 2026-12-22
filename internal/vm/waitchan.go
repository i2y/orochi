// The wait of a thread for a Go channel: orochi's own, for the event loops
// of the servers (internal/web), which Go code wakes. It releases the GIL and
// is interrupted as time.sleep is (pysleepWait in timemodule_unix.go).

package vm

import "time"

// The results of PyThread_WaitChan.
const (
	WaitReady       = iota // ready delivered
	WaitAlso               // also delivered
	WaitTimeout            // timeout delivered
	WaitInterrupted        // the caller checks the signals (PyErr_CheckSignals)
)

// PyThread_WaitChan waits, without the GIL, until one of the channels
// delivers: ready, also, or timeout, of which each may be nil. A signal of
// the run, when ts is the thread that handles the signals, the end of the
// context of the Run of ts, and finalizers that wait for an idle main thread
// interrupt the wait: then the caller calls PyErr_CheckSignals, and waits
// again when that returns 0.
func PyThread_WaitChan(ts *ThreadState, ready, also <-chan struct{}, timeout <-chan time.Time) int {
	e := eintr_start(ts)
	for {
		// The event is taken before the look at what it tells, so that
		// nothing is missed.
		ev := e.event()
		if e.interrupted() {
			return WaitInterrupted
		}
		result := WaitReady
		save := PyEval_SaveThread(ts)
		select {
		case <-ready:
		case <-also:
			result = WaitAlso
		case <-timeout:
			result = WaitTimeout
		case <-ev:
			result = WaitInterrupted
		case <-run_end_event(ts): // the thread ends below (runtime_end.go)
		}
		PyEval_RestoreThread(save)
		if result != WaitInterrupted || e.interrupted() {
			return result
		}
	}
}
