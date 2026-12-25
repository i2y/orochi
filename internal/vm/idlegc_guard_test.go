//go:build (darwin || linux) && !orochi_nosqlite

package vm

import (
	"testing"
	"time"
)

type mistakenWaker struct{ idleWaker }

func (mistakenWaker) handler_waits() bool { mistake(); return false }

// idleCollectorOf gives the interpreter of ts a collector that only the test calls.
func idleCollectorOf(ts *ThreadState, wake idleWaker) *idleCollector {
	gil := ts.interp.ceval.gil
	c := &idleCollector{tstate: ts, wake: wake, timer: time.AfterFunc(time.Hour, func() {})}
	MUTEX_LOCK(&gil.mutex)
	defer MUTEX_UNLOCK(&gil.mutex)
	gil.idle = c
	return c
}

// TestIdleMistake makes a mistake in the timer of an idle run, with the mutex of the
// GIL held: it ends the run, and Close does not wait for the mutex.
func TestIdleMistake(t *testing.T) {
	ts := guardedRun(t)
	c := idleCollectorOf(ts, mistakenWaker{})
	PyEval_SaveThread(ts)
	c.tick(ts.interp.ceval.gil)
	checkMistake(t, ts)
	returns(t, func() { PyRuntime_CloseEnded(ts) })
}

// TestIdleStopEndsWithRun: the end of an interpreter waits for the finalizers that the
// timer runs, but not when its run has ended.
func TestIdleStopEndsWithRun(t *testing.T) {
	ts := guardedRun(t)
	c := idleCollectorOf(ts, nil)
	c.closing = make(chan struct{})
	PyEval_SaveThread(ts)
	done := endedRun(ts, idle_stop)
	if !comesTrue(waitsIn("select", "idle_stop")) {
		t.Fatal("idle_stop does not wait")
	}
	run_guard(ts.interp.runtime, mistake)
	if _, ok := within(t, "idle_stop", done).(runExit); !ok {
		t.Error("the thread went on")
	}
}
