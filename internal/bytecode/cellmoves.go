package bytecode

// An inlined comprehension borrows the registers of its variables from the
// function around it. Where one of them is the register of a cell there, as a
// closure captures a variable of the same name, the compiler puts the cells away
// before the comprehension,
//
//	Move t0, r0; LoadNull r0; Move t1, r1; LoadNull r1; MakeCell r1
//
// and back after it, and once more in the handler that clears up after it:
//
//	Move r1, t1; Move r0, t0
//
// None of these instructions raises, so the handlers around the comprehension
// take it that the registers have their cells. But the callback of a tool or a
// trace function can raise before any instruction: the vm then puts the cells back
// in place of the instruction that does not run (monitoringNotRun of internal/vm).
// The registers that it reads and writes for this are part of the liveness, the
// definite assignment and the verification of marshal data.

// localCell is CO_FAST_CELL of internal/vm.
const localCell = 0x40

// MovesCells reports whether op is one of the instructions before which cells
// may have to be put back (CellMoves).
func MovesCells(op Op) bool {
	return op == OpMove || op == OpLoadNull || op == OpMakeCell || op == OpJump
}

// HasCellVars reports whether variables with these kinds have a cell of the code
// itself.
func HasCellVars(kinds []byte) bool {
	for _, k := range kinds {
		if k&localCell != 0 {
			return true
		}
	}
	return false
}

// CellMoves calls move for each register to that gets the value of from when an
// exception comes before the instruction at pc, in the order in which the vm
// moves them: the cells that the instructions before it have put away, the last one
// first, and those that it and the instructions after it put back, or the ones at
// its target when it is a jump. It returns the number of instructions it looks at.
func CellMoves(instrs []Instr, kinds []byte, pc int, move func(to, from int32)) (steps int) {
	if !MovesCells(instrs[pc].Op) {
		return 0
	}
	local := func(r int32) bool { return r >= 0 && int(r) < len(kinds) }
	cell := func(r int32) bool { return local(r) && kinds[r]&localCell != 0 }
	// away reports whether the instruction at i puts away the local that the
	// instruction after it clears.
	away := func(i int) bool {
		return i >= 0 && instrs[i].Op == OpMove && !local(instrs[i].A) && local(instrs[i].B) &&
			instrs[i+1].Op == OpLoadNull && instrs[i+1].A == instrs[i].B
	}
	i := pc - 1
	if instrs[pc].Op == OpJump {
		i, pc = -1, int(instrs[pc].A)
	} else if away(i) {
		i-- // the register still has the cell
	}
	for i >= 1 {
		if instrs[i].Op == OpMakeCell {
			i--
		}
		if !away(i - 1) {
			break
		}
		if r := instrs[i].A; cell(r) {
			move(r, instrs[i-1].A)
		}
		i -= 2
		steps += 2
	}
	for i := pc; i < len(instrs) && instrs[i].Op == OpMove && local(instrs[i].A) && !local(instrs[i].B); i++ {
		if cell(instrs[i].A) {
			move(instrs[i].A, instrs[i].B)
		}
		steps++
	}
	return steps
}
