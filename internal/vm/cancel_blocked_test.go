package vm

import "testing"

type neverUnblocked struct{ t *testing.T }

func (n neverUnblocked) unblock() { n.t.Error("a call was interrupted") }

// TestCancelBlocksNone: a cancellation that is over (unblockNone) keeps no call that
// begins later, nor one that a greenlet comes back to, as nobody has to say that such
// a call has ended.
func TestCancelBlocksNone(t *testing.T) {
	ts := &ThreadState{interp: &Interpreter{runtime: new(_PyRuntimeState)}}
	c := &ThreadCancel{ts: ts, home: ts}
	ts.cancel = c
	waits := c.block(cancelNone, false, neverUnblocked{t})
	taken := cancel_takeBlocked(ts)
	c.block(cancelNone, false, neverUnblocked{t}) // never ends
	c.unblockNone()
	kept := func() bool {
		c.blockMu.Lock()
		defer c.blockMu.Unlock()
		return c.blocked != nil
	}
	if kept() {
		t.Error("the cancellation keeps the call that was under way")
	}
	later := c.block(cancelNone, true, neverUnblocked{t})
	if kept() {
		t.Error("the cancellation keeps a call that began later")
	}
	if later.end() {
		t.Error("a call that began later was interrupted")
	}
	cancel_giveBlocked(ts, taken)
	if kept() {
		t.Error("the cancellation keeps the call of a greenlet")
	}
	if taken != waits || waits.end() {
		t.Error("the call of the greenlet is another one, or was interrupted")
	}
}
