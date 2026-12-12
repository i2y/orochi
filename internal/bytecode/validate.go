package bytecode

import "fmt"

// Validate checks the structural invariants of a code object: operand kinds
// and ranges, jump targets, positions and the exception table.
func Validate(co *Code) error {
	if co == nil {
		return fmt.Errorf("bytecode: nil code")
	}
	nregs := len(co.LocalsPlusNames) + co.NRegs
	if len(co.LocalsPlusKinds) != len(co.LocalsPlusNames) {
		return fmt.Errorf("bytecode: %d localsplus names but %d kinds", len(co.LocalsPlusNames), len(co.LocalsPlusKinds))
	}
	if co.NRegs < 0 {
		return fmt.Errorf("bytecode: negative register count %d", co.NRegs)
	}
	if len(co.Positions) != len(co.Instrs) {
		return fmt.Errorf("bytecode: %d instructions but %d positions", len(co.Instrs), len(co.Positions))
	}
	checkReg := func(pc int, what string, r int32, optional bool) error {
		if r == -1 && optional {
			return nil
		}
		if r < 0 || int(r) >= nregs {
			return fmt.Errorf("bytecode: instruction %d: %s register r%d outside [0,%d)", pc, what, r, nregs)
		}
		return nil
	}
	for pc, in := range co.Instrs {
		if in.Op >= opCount {
			return fmt.Errorf("bytecode: instruction %d: unknown operation %d", pc, in.Op)
		}
		kinds := OperandKinds[in.Op]
		ops := []struct {
			name string
			kind OperandKind
			v    int32
		}{{"A", kinds[0], in.A}, {"B", kinds[1], in.B}, {"C", kinds[2], in.C}}
		for _, op := range ops {
			switch op.kind {
			case OperandReg:
				if err := checkReg(pc, op.name, op.v, false); err != nil {
					return err
				}
			case OperandRegOpt:
				if err := checkReg(pc, op.name, op.v, true); err != nil {
					return err
				}
			case OperandConst:
				if op.v < 0 || int(op.v) >= len(co.Consts) {
					return fmt.Errorf("bytecode: instruction %d: %s constant %d outside [0,%d)", pc, op.name, op.v, len(co.Consts))
				}
			case OperandName:
				if op.v < 0 || int(op.v) >= len(co.Names) {
					return fmt.Errorf("bytecode: instruction %d: %s name %d outside [0,%d)", pc, op.name, op.v, len(co.Names))
				}
			case OperandJump:
				if op.v < 0 || int(op.v) >= len(co.Instrs) {
					return fmt.Errorf("bytecode: instruction %d: %s jump target %d outside [0,%d)", pc, op.name, op.v, len(co.Instrs))
				}
			}
		}
		// Runs of registers begin at a valid register; validate their end when
		// the count is explicit in C.
		var runStart, count int32 = -1, 0
		switch in.Op {
		case OpCall, OpCallKw:
			runStart, count = in.B, in.C+2
		case OpBuildTuple, OpBuildList, OpBuildSet, OpBuildString, OpBuildSlice:
			runStart, count = in.B, in.C
		case OpBuildMap:
			runStart, count = in.B, 2*in.C
		case OpUnpackSequence:
			runStart, count = in.A, in.C
		case OpBinarySlice:
			runStart, count = in.C, 2
		case OpStoreSlice:
			runStart, count = in.B, 2
		}
		if runStart >= 0 && count > 0 {
			if count < 0 || int64(runStart)+int64(count) > int64(nregs) {
				return fmt.Errorf("bytecode: instruction %d: register run r%d..r%d outside [0,%d)", pc, runStart, runStart+count-1, nregs)
			}
		}
	}
	lastEnd := int32(0)
	for i, h := range co.Handlers {
		if h.Start < 0 || h.End < h.Start || int(h.End) > len(co.Instrs) {
			return fmt.Errorf("bytecode: handler %d: invalid range [%d,%d) of %d instructions", i, h.Start, h.End, len(co.Instrs))
		}
		if h.Start == h.End {
			return fmt.Errorf("bytecode: handler %d: empty range", i)
		}
		if h.Target < 0 || int(h.Target) >= len(co.Instrs) {
			return fmt.Errorf("bytecode: handler %d: target %d outside [0,%d)", i, h.Target, len(co.Instrs))
		}
		if h.Start < lastEnd {
			return fmt.Errorf("bytecode: handler %d: range [%d,%d) overlaps an earlier range", i, h.Start, h.End)
		}
		lastEnd = h.End
		if err := checkReg(-1, fmt.Sprintf("handler %d", i), h.Reg, false); err != nil {
			return err
		}
		if h.Lasti {
			if err := checkReg(-1, fmt.Sprintf("handler %d lasti", i), h.Reg+1, false); err != nil {
				return err
			}
		}
	}
	if err := validateDefiniteAssignment(co); err != nil {
		return err
	}
	return nil
}
