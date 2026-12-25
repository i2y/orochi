//go:build darwin || linux

package vm

import (
	"testing"
	"time"
)

// handlerWaits is the state of the signals of a run whose handler waits, so that the
// idle collector closes what it finds itself.
type handlerWaits struct{}

func (handlerWaits) signal_wake() bool   { return false }
func (handlerWaits) handler_waits() bool { return true }

// TestIdleOpenedLooksSoon: in a run with signals, in which the collections have found
// nothing for long, a socket that the program opens and drops is closed soon.
func TestIdleOpenedLooksSoon(t *testing.T) {
	g := newGILTest(t)
	g.must(`
import socket
def drop():
    a, b = socket.socketpair()
    return b
`)
	idle_start(g.ts, handlerWaits{})
	defer idle_stop(g.ts)
	gil := g.ts.interp.ceval.gil
	c := gil.idle
	c.next, c.backoff = time.Now().Add(time.Hour), time.Hour // the GIL was not released yet
	g.def("collector_sleeps", func(ts *ThreadState) Value {
		save := PyEval_SaveThread(ts)
		defer PyEval_RestoreThread(save)
		return PyBool_FromLong(comesTrue(func() bool {
			MUTEX_LOCK(&gil.mutex)
			defer MUTEX_UNLOCK(&gil.mutex)
			return c.sleeps
		}))
	})
	returns(t, func() { g.must("assert collector_sleeps(); b = drop(); assert b.recv(1) == b''; b.close()") })
}
