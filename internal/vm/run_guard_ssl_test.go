//go:build (darwin || linux) && !orochi_nosqlite && !orochi_nossl

package vm

import (
	"net"
	"testing"
)

// TestTLSWorkerMistake makes a mistake in an operation that the worker of a TLS
// connection runs: the thread that waits for it is told.
func TestTLSWorkerMistake(t *testing.T) {
	ts := newGuardedThreadState(t)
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
