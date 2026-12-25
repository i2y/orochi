//go:build (darwin || linux) && !orochi_nosqlite

package vm

import (
	"sync"
	"testing"
)

// TestRunGuardTwo makes mistakes in several threads of a run at once, with and without
// the GIL, and on a goroutine of orochi's own: the first one is the run's, and all of
// them end.
func TestRunGuardTwo(t *testing.T) {
	for range 20 {
		ts := newTestThreadState(t)
		endsOnFault(ts.interp)
		PyEval_SaveThread(ts)
		const threads = 4
		var ready sync.WaitGroup
		ready.Add(threads)
		var ends []<-chan any
		for i := range threads {
			ends = append(ends, endedRun(ts, func(ts *ThreadState) {
				save := PyEval_SaveThread(ts)
				ready.Done()
				ready.Wait()
				if i == 0 {
					PyEval_RestoreThread(save)
				}
				mistake()
			}))
		}
		ready.Wait()
		run_guard(ts.interp.runtime, mistake)
		for _, end := range ends {
			if r := within(t, "a thread", end); r == nil {
				t.Error("a thread went on")
			}
		}
		checkMistake(t, ts)
		if run_holds_gil(ts.interp.runtime) {
			t.Error("a thread has the GIL")
		}
		returns(t, func() { PyRuntime_CloseEnded(ts) })
	}
}
