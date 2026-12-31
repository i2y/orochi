package asgi

import (
	"testing"

	"github.com/i2y/orochi/internal/vm"
)

// TestHandOversInVain: after hand-overs in vain, more and more calls of a function go
// without one, also when its thread was busy with others, and fewer after those that end.
func TestHandOversInVain(t *testing.T) {
	for _, result := range []int{vm.HandOverWaits, vm.HandOverIdles, vm.HandOverRuns, vm.HandOverNone} {
		var h handOvers
		const f, other = 0x1000, 0x1010
		skipped := func() (n int) {
			for !h.tries(f) {
				n++
			}
			return n
		}
		for i, want := range []int{0, 1, 3, 7, 15, 31, 63, 63} {
			if got := skipped(); got != want {
				t.Errorf("result %d: after %d calls in vain %d are skipped, want %d", result, i, got, want)
			}
			h.ended(f, result, 0)
		}
		if !h.tries(other) {
			t.Errorf("result %d: the calls of another function are skipped", result)
		}
		for range 20 {
			h.ended(f, vm.HandOverEnded, 0)
		}
		skipped()
		if h.ended(f, result, 0); skipped() != 1 {
			t.Errorf("result %d: the calls in vain are never forgotten", result)
		}
	}
}
