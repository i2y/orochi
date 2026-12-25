package bytecode

import "testing"

// TestStoresResult checks which operations may store their result by themselves.
// The compiler has no program for the comparison with a JUMP event: the store
// after a chained comparison is the target of a jump as well.
func TestStoresResult(t *testing.T) {
	for _, tc := range []struct {
		in   Instr
		want bool
	}{
		{Instr{Op: OpAdd}, true},
		{Instr{Op: OpCall}, true},
		{Instr{Op: OpLt}, true},
		{Instr{Op: OpNotIn}, true},
		{Instr{Op: OpLt, Flags: InstrFlagJumpAfter}, false},
		{Instr{Op: OpNotIn, Flags: InstrFlagJumpAfter}, false},
		{Instr{Op: OpMove}, false},
		{Instr{Op: OpYield}, false},
		{Instr{Op: OpLoadMethod}, false},
	} {
		if got := StoresResult(&tc.in); got != tc.want {
			t.Errorf("%v: %v, want %v", tc.in, got, tc.want)
		}
	}
	// The variables are the registers below nlocals.
	for a, want := range map[int32]bool{-1: false, 0: true, 2: true, 3: false} {
		if in := (Instr{Op: OpAdd, A: a}); in.StoresVariable(3) != want {
			t.Errorf("register %d of 3 variables: %v, want %v", a, !want, want)
		}
	}
}
