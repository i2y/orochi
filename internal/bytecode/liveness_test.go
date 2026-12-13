package bytecode

import "testing"

func liveAt(in [][]uint64, pc int, r int32) bool {
	return in[pc][uint(r)/64]&(1<<(uint(r)%64)) != 0
}

// TestLiveInRegistersProtectedWrite checks that a write in an instruction of
// a try body ends the old value's life on the path that leaves the
// instruction normally, while a handler that reads the register keeps the old
// value live up to the write. The register compactor's analysis, which keeps
// the old value live on every path, is the contrast.
func TestLiveInRegistersProtectedWrite(t *testing.T) {
	// 0: r0 = None  1: r2 = bool(r0)  2: goto 0, in a try body (0-2) whose
	// handler (3) returns the exception, r1.
	loop := func(handlerReads int32) *Code {
		return &Code{
			NRegs: 3,
			Instrs: []Instr{
				{Op: OpLoadNone, A: 0},
				{Op: OpToBool, A: 2, B: 0},
				{Op: OpJump, A: 0},
				{Op: OpReturn, A: handlerReads},
			},
			Handlers: []Handler{{Start: 0, End: 3, Target: 3, Reg: 1}},
		}
	}

	co := loop(1)
	exact := LiveInRegisters(co, 0)
	for pc, want := range []bool{false, true, false} {
		if got := liveAt(exact, pc, 0); got != want {
			t.Errorf("exact: r0 live before %d: %v, want %v", pc, got, want)
		}
	}
	compact, _ := compactLiveness(co, 0)
	for pc, want := range []bool{true, true, true} {
		if got := liveAt(compact, pc, 0); got != want {
			t.Errorf("compactor: r0 live before %d: %v, want %v", pc, got, want)
		}
	}

	// A handler that reads r0 sees its old value when the instruction that
	// writes it raises first: r0 is live all through the body.
	co = loop(0)
	exact = LiveInRegisters(co, 0)
	for pc := 0; pc < 3; pc++ {
		if !liveAt(exact, pc, 0) {
			t.Errorf("handler reads r0: not live before %d", pc)
		}
	}
}

// TestLiveInRegistersHandlerEntryWrite checks that the exception register
// does not keep its old temporary alive into a handler: the exceptional edge
// itself writes that register before the handler's first instruction.
func TestLiveInRegistersHandlerEntryWrite(t *testing.T) {
	co := &Code{
		NRegs: 3,
		Instrs: []Instr{
			{Op: OpLoadNone, A: 1}, // 0: r1 has a temporary value
			{Op: OpNop},            // 1: protected; may raise
			{Op: OpLoadNone, A: 0},
			{Op: OpReturn, A: 0},
			{Op: OpToBool, A: 2, B: 1}, // 4: the handler reads the exception
			{Op: OpReturn, A: 2},
		},
		Handlers: []Handler{{Start: 1, End: 2, Target: 4, Reg: 1}},
	}
	exact := LiveInRegisters(co, 0)
	if liveAt(exact, 1, 1) {
		t.Errorf("r1's old value is live into the handler that overwrites it")
	}
}
