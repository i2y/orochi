package vm

import (
	"slices"
	"testing"
)

// TestCancelWaitToken checks the token of the waits for a lock of a
// cancelled thread outside the handlers of the interrupt and after the
// grace: the wait after a raise is interrupted at once, a wait that follows
// an interrupted one (an internal lock that waits again) waits, and the wait
// after that is interrupted at once, so that neither a loop that waits again
// spins nor a wait after it blocks. The other waits, whose callers check the
// signals, are all interrupted at once.
func TestCancelWaitToken(t *testing.T) {
	ts := newTestThreadState(t)
	c := &ThreadCancel{ts: ts, home: ts}
	ts.cancel = c
	defer func() { ts.cancel = nil }()
	waits := func(n int) []bool {
		var got []bool
		for range n {
			c, _, pre := cancel_wait(ts)
			if pre != (c.stage.Load() != cancelNone) {
				t.Fatalf("stage %d: a wait is interrupted at once: %v", c.stage.Load(), pre)
			}
			got = append(got, pre && c.take_armed())
		}
		return got
	}
	if got := waits(3); slices.Contains(got, true) {
		t.Fatalf("waits before the cancellation: interrupted at once %v", got)
	}
	for _, stage := range []uint32{cancelSoft, cancelHard} {
		c.stage.Store(stage)
		c.armed.Store(true) // a raise
		if got, want := waits(5), []bool{true, false, true, false, true}; !slices.Equal(got, want) {
			t.Fatalf("stage %d: waits interrupted at once %v, want %v", stage, got, want)
		}
		c.armed.Store(true) // a raise
		if got, want := waits(2), []bool{true, false}; !slices.Equal(got, want) {
			t.Fatalf("stage %d after a raise: waits interrupted at once %v, want %v", stage, got, want)
		}
	}
}
