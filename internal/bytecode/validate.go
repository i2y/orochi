package bytecode

import (
	"fmt"
	"slices"
)

// Validate checks a generic code object: operand kinds and ranges, jump
// targets, positions, the exception table, and the absence of the loader's
// specific forms and fusion certificates.
// fusionEntries marks the instructions at which control may enter other
// than by falling through. An instruction after one that does not fall
// through is not marked merely for that: control cannot enter it by
// fall-through either, so it is not an entry unless it is a jump or
// exception-table target.
func fusionEntries(instrs []Instr, handlers []Handler) []bool {
	entry := make([]bool, len(instrs))
	mark := func(pc int32) {
		if pc >= 0 && int(pc) < len(instrs) {
			entry[pc] = true
		}
	}
	if len(instrs) != 0 {
		entry[0] = true
	}
	for _, in := range instrs {
		if in.Op >= opCount || !jumps[in.Op] {
			continue
		}
		for field, kind := range OperandKinds[in.Op] {
			if kind != OperandJump {
				continue
			}
			switch field {
			case 0:
				mark(in.A)
			case 1:
				mark(in.B)
			case 2:
				mark(in.C)
			}
		}
	}
	for _, h := range handlers {
		mark(h.Start)
		mark(h.End)
		mark(h.Target)
	}
	return entry
}

// jumps says which operations have an operand that is an instruction index.
var jumps = func() (jumps [opCount]bool) {
	for op, kinds := range &OperandKinds {
		jumps[op] = slices.Contains(kinds[:], OperandJump)
	}
	return jumps
}()

func isCompareOp(op Op) bool { return op >= OpLt && op <= OpGe }

func isBranchOp(op Op) bool { return op == OpJumpIfTrue || op == OpJumpIfFalse }

// validateFusionFlags checks the operation-specific shape certificates of
// InstrFlagFusedNext, InstrFlagFusedBranch and the flags that share their
// bits on other operations. The eval loop relies on
// them to skip both control-flow-entry tests and operand-shape tests.
func validateFusionFlags(co *Code) error {
	entry := fusionEntries(co.Instrs, co.Handlers)
	n := len(co.Instrs)
	for pc, in := range co.Instrs {
		if in.Op.RunsNext() && in.Flags&InstrFlagFusedBranch == 0 {
			return fmt.Errorf("bytecode: instruction %d (%s): no jump to run", pc, in.Op)
		}
		in.Op = in.Op.Base()
		switch in.Op {
		case OpLoadConst, OpLoadGlobal,
			OpLt, OpLe, OpEq, OpNe, OpGt, OpGe, OpIs, OpIsNot, OpMove, OpLoadMethod, OpForIter, OpBuildMap:
		default:
			// The same low bits mean other things on other operations
			// (the moves of inlined comprehensions, LOAD_SUPER_ATTR's
			// form, and so on); they are fusion certificates only here.
			continue
		}
		flags := in.Flags
		if flags&(InstrFlagFusedNext|InstrFlagFusedBranch|InstrFlagFusedCall) == 0 {
			continue
		}
		bad := func(what string) error {
			return fmt.Errorf("bytecode: instruction %d (%s): bad fusion flag: %s", pc, in.Op, what)
		}
		nextFusible := func() (*Instr, bool) {
			if pc+1 >= n || entry[pc+1] {
				return nil, false
			}
			return &co.Instrs[pc+1], true
		}
		switch in.Op {
		case OpLoadConst:
			next, ok := nextFusible()
			if flags&InstrFlagFusedNext != 0 {
				if !ok || !((next.Op == OpAdd || next.Op == OpSubtract || isCompareOp(next.Op)) && (next.B == in.A || next.C == in.A)) {
					return bad("next is not arithmetic or a comparison using the constant")
				}
			}
			if flags&InstrFlagFusedBranch != 0 {
				if flags&InstrFlagFusedNext == 0 || !ok || !isCompareOp(next.Op) || pc+2 >= n || entry[pc+2] {
					return bad("there is no fusible comparison before the branch")
				}
				branch := &co.Instrs[pc+2]
				if !isBranchOp(branch.Op) || branch.A != next.A {
					return bad("the branch does not test the comparison")
				}
			}
		case OpLoadGlobal:
			if flags&InstrFlagFusedBranch != 0 {
				return bad("a global load has no comparison branch")
			}
			if flags&InstrFlagFusedNext != 0 {
				next, ok := nextFusible()
				if !ok || next.Op != OpLoadNull {
					return bad("next is not a null load")
				}
			}
		case OpLt, OpLe, OpEq, OpNe, OpGt, OpGe, OpIs, OpIsNot:
			if flags&InstrFlagFusedNext != 0 {
				return bad("a comparison has no fusible next arithmetic operation")
			}
			if flags&InstrFlagFusedBranch != 0 {
				next, ok := nextFusible()
				if !ok || !isBranchOp(next.Op) || next.A != in.A {
					return bad("next is not a branch on the comparison")
				}
			}
		case OpLoadMethod:
			if flags&(InstrFlagFusedNext|InstrFlagFusedBranch) != 0 {
				return bad("a method load has no arithmetic or branch fusion")
			}
			if flags&InstrFlagFusedCall != 0 {
				next, ok := nextFusible()
				if !ok || next.Op != OpCall || next.B != in.A {
					return bad("next is not the positional call of the method")
				}
			}
		case OpMove:
			// Flag 1 is the compiler's mark of an inlined-comprehension
			// move, not a fusion certificate. Flag 2 is the chain.
			if flags&InstrFlagFusedNext != 0 && in.Flags&1 == 0 {
				return bad("a move has no fusible next operation")
			}
			if flags&InstrFlagMoveChain != 0 {
				next, ok := nextFusible()
				if !ok || next.Op != OpMove {
					return bad("next is not a move")
				}
			}
		case OpForIter:
			if flags != InstrFlagForIterUnpack {
				return bad("an iteration has only the unpacking fusion")
			}
			next, ok := nextFusible()
			if !ok || !forIterUnpacks(&in, next, len(co.LocalsPlusNames)) {
				return bad("next is not an unpacking of the iterated value, over its register or out of a temporary")
			}
		case OpBuildMap:
			if flags != InstrFlagStarStarCall || !starStarCall(co.Instrs[pc:]) || entry[pc+1] || entry[pc+2] || entry[pc+3] {
				return bad("no call with the keywords of one dict follows")
			}
		default:
			return bad("the operation has no such fusion")
		}
	}
	return nil
}

func Validate(co *Code) error {
	return validate(co, false, 0)
}

// ValidateSpecialized checks the output of the specialization pass: the
// structural invariants of Validate, plus the shapes that the specific
// instructions and their fusion flags certify. pool is what Specialize
// returned. Marshal input is generic and must use Validate, never this
// assertion.
func ValidateSpecialized(co *Code, pool []PoolConst) error {
	if err := validate(co, true, len(pool)); err != nil {
		return err
	}
	if err := validateConstForms(co, len(pool)); err != nil {
		return err
	}
	return validateFusionFlags(co)
}

func validate(co *Code, specialized bool, npool int) error {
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
	if stores := CountStores(co.Instrs, len(co.LocalsPlusNames)); len(co.Positions) != len(co.Instrs)+stores {
		return fmt.Errorf("bytecode: %d instructions with %d stores but %d positions", len(co.Instrs), stores, len(co.Positions))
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
		if specialized {
			in.Op = in.Op.Base()
		}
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
				limit := len(co.Consts)
				if specialized && in.Op == OpLoadConst {
					limit += npool // Specialize
				}
				if op.v < 0 || int(op.v) >= limit {
					return fmt.Errorf("bytecode: instruction %d: %s constant %d outside [0,%d)", pc, op.name, op.v, limit)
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
	if !specialized {
		if err := validateGeneric(co); err != nil {
			return err
		}
	}
	return validateDefiniteAssignment(co)
}

// validateGeneric rejects the load-time specialized forms and their flags
// in a generic code object. A pyc holds only generic instructions: the
// specialization pass makes the specific forms after validation.
func validateGeneric(co *Code) error {
	for pc, in := range co.Instrs {
		if _, ok := ConstFormBase(in.Op); ok {
			return fmt.Errorf("bytecode: instruction %d (%s): specific operation in generic code", pc, in.Op)
		}
		bad := uint8(0)
		switch in.Op {
		case OpLoadConst, OpLoadGlobal,
			OpLt, OpLe, OpEq, OpNe, OpGt, OpGe, OpIs, OpIsNot:
			bad = in.Flags & (InstrFlagFusedNext | InstrFlagFusedBranch)
		case OpLoadMethod:
			bad = in.Flags & InstrFlagFusedCall
		case OpMove:
			bad = in.Flags & InstrFlagMoveChain
		}
		if bad != 0 {
			return fmt.Errorf("bytecode: instruction %d (%s): fusion flags 0x%02x in generic code", pc, in.Op, bad)
		}
	}
	return nil
}

// validateConstForms checks that each constant-operand form (OpAddConst and
// the rest) is followed by the instruction it stands for, which the eval
// loop either skips or runs in its place, and that its packed operand names
// a register and a constant.
func validateConstForms(co *Code, npool int) error {
	var entry []bool
	n := len(co.Instrs)
	for pc, in := range co.Instrs {
		base, ok := ConstFormBase(in.Op.Base())
		if !ok {
			continue
		}
		if entry == nil {
			entry = fusionEntries(co.Instrs, co.Handlers)
		}
		bad := func(msg string) error {
			return fmt.Errorf("bytecode: %s: instruction %d (%s): %s", co.Name, pc, in.Op, msg)
		}
		reg := in.C >> 16
		if in.C < 0 || int(reg) >= len(co.LocalsPlusNames)+co.NRegs || int(in.C&0xffff) >= len(co.Consts)+npool {
			return bad("the constant operand is out of range")
		}
		if pc+1 >= n || entry[pc+1] {
			return bad("the next instruction is a control-flow entry")
		}
		if next := co.Instrs[pc+1]; next.Op != base || next.A != in.A || next.B != in.B || next.C != reg || in.B == reg {
			return bad("the next instruction is not the operation the form stands for")
		}
		if in.Flags&^InstrFlagFusedBranch != 0 {
			return bad("the flags are not a branch certificate")
		}
		if in.Flags&InstrFlagFusedBranch != 0 {
			if !isCompareOp(base) || pc+2 >= n || entry[pc+2] {
				return bad("there is no fusible branch after the comparison")
			}
			if branch := co.Instrs[pc+2]; !isBranchOp(branch.Op) || branch.A != in.A {
				return bad("the branch does not test the comparison")
			}
		}
	}
	return nil
}
