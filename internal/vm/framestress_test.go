//go:build framestress

package vm

import (
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
)

// TestFramestressDetectsPartiallyWrittenPoison checks the stress harness's
// own invariant: a swept slot can have poison in O and a stale scalar in N,
// because the sweep intentionally writes only the pointer field.
func TestFramestressDetectsPartiallyWrittenPoison(t *testing.T) {
	ts := newTestThreadState(t)
	co := &PyCodeObject{
		coFramesize: 3,
		code: []bytecode.Instr{
			{Op: bytecode.OpAdd, A: 0, B: 1, C: 2},
		},
	}
	regs := make([]Value, 3)
	regs[1] = framestressPoisonValue()
	regs[1].N = 123
	if !framestressCheckReads(ts, co, co.code, regs, 0) {
		t.Fatal("poison with a stale scalar was not detected")
	}
}
