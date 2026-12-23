package bytecode

import (
	"fmt"
	"strings"
	"testing"
)

// TestCellMoves checks which cells are put back where an exception comes before
// an instruction that puts them away or back.
func TestCellMoves(t *testing.T) {
	// r0 and r2 have cells, r1 has none; the temporary registers are r3 to r6.
	kinds := []byte{0x26, 0x26, 0x20, 0x20}
	kinds[0] |= localCell
	kinds[2] |= localCell
	instrs := []Instr{
		{Op: OpMove, A: 4, B: 3}, // 0
		{Op: OpMove, A: 5, B: 0}, // 1: put away r0,
		{Op: OpLoadNull, A: 0},   // 2
		{Op: OpMakeCell, A: 0},   // 3
		{Op: OpMove, A: 6, B: 1}, // 4: r1
		{Op: OpLoadNull, A: 1},   // 5
		{Op: OpMove, A: 7, B: 2}, // 6: and r2
		{Op: OpLoadNull, A: 2},   // 7
		{Op: OpBuildList, A: 8},  // 8
		{Op: OpMove, A: 2, B: 7}, // 9: and back
		{Op: OpMove, A: 1, B: 6}, // 10
		{Op: OpMove, A: 0, B: 5}, // 11
		{Op: OpMove, A: 8, B: 0}, // 12
		{Op: OpReturn, A: 8},     // 13
		{Op: OpLoadNull, A: 0},   // 14: not after its Move
		{Op: OpMove, A: 5, B: 0}, // 15
		{Op: OpReturn, A: 5},     // 16
		{Op: OpJump, A: 10},      // 17: to the instructions that put them back
		{Op: OpJump, A: 12},      // 18
	}
	want := []string{"", "", "", "0<5", "0<5", "0<5", "0<5", "0<5", "", "2<7 0<5", "0<5", "0<5", "", "", "", "", "", "0<5", ""}
	for pc := range instrs {
		var got []string
		CellMoves(instrs, kinds, pc, func(to, from int32) { got = append(got, fmt.Sprintf("%d<%d", to, from)) })
		if s := strings.Join(got, " "); s != want[pc] {
			t.Errorf("before %d: %q, want %q", pc, s, want[pc])
		}
	}
	co := &Code{NRegs: 5, Instrs: instrs, LocalsPlusKinds: kinds, LocalsPlusNames: make([]string, 4)}
	live := LiveInRegisters(co, 4)
	for pc, want := range []bool{false, false, true, true, true, true, true, true, true, true, true, true, false} {
		if got := liveAt(live, pc, 5); got != want {
			t.Errorf("the register of the cell that is put away is live at %d: %v, want %v", pc, got, want)
		}
	}
	// Without the instructions that put them back, the registers are read only
	// where an exception comes.
	co.Instrs = append(append([]Instr{}, instrs[:9]...), Instr{Op: OpReturn, A: 8})
	live = LiveInRegisters(co, 4)
	for pc, want := range []bool{false, false, true, true, true, true, true, true, false, false} {
		if got := liveAt(live, pc, 5); got != want {
			t.Errorf("without the moves back: live at %d: %v, want %v", pc, got, want)
		}
	}
}
