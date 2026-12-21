package bytecode

import "slices"

// specializationRule is one rewrite of the loader's specialization pass.
// match examines the generic instruction sequence at pc, rewrite performs
// the rule's in-place, index-preserving rewrite, and inverse restores the
// generic instruction exactly. The rules are independent: a rule may match
// an instruction whether or not an earlier rule matched a neighbor.
type specializationRule struct {
	name    string
	match   func(*specializationState, int) bool
	rewrite func(*specializationState, int)
	inverse func(*Instr)
}

type specializationState struct {
	instrs []Instr
	entry  []bool
}

func (s *specializationState) nonentry(pc int) bool {
	return pc < len(s.instrs) && !s.entry[pc]
}

func (s *specializationState) branchOn(pc int, reg int32) bool {
	return s.nonentry(pc) && isBranchOp(s.instrs[pc].Op) && s.instrs[pc].A == reg
}

func constUse(s *specializationState, pc int) (next *Instr, compare, branch bool) {
	if !s.nonentry(pc + 1) {
		return nil, false, false
	}
	in := &s.instrs[pc]
	next = &s.instrs[pc+1]
	if next.Op != OpAdd && next.Op != OpSubtract && next.Op != OpMultiply && next.Op != OpGetItem && !isCompareOp(next.Op) {
		return nil, false, false
	}
	if next.B != in.A && next.C != in.A {
		return nil, false, false
	}
	compare = isCompareOp(next.Op)
	branch = compare && s.branchOn(pc+2, next.A)
	return next, compare, branch
}

// specializationRules is the table of the loader's rewrites. Every rule
// preserves the instruction count and positions: the instruction after a
// combined form remains present and independently executable for the slow
// path, so jump targets, exception tables, f_lasti, tracing and monitoring
// keep the generic indices.
var specializationRules = []specializationRule{
	{
		name: "constant right operand form",
		match: func(s *specializationState, pc int) bool {
			in := &s.instrs[pc]
			if in.Op != OpLoadConst || in.Flags != 0 {
				return false
			}
			next, _, _ := constUse(s, pc)
			if next == nil {
				return false
			}
			_, ok := ConstFormOf(next.Op)
			return ok && next.C == in.A && next.B != in.A && in.A >= 0 && in.A < 1<<15 && in.B >= 0 && in.B < 1<<16
		},
		rewrite: func(s *specializationState, pc int) {
			in := &s.instrs[pc]
			next, _, branch := constUse(s, pc)
			form, _ := ConstFormOf(next.Op)
			flags := uint8(0)
			if branch {
				flags = InstrFlagFusedBranch
			}
			*in = Instr{Op: form, Flags: flags, A: next.A, B: next.B, C: in.A<<16 | in.B}
		},
		inverse: func(in *Instr) {
			if _, ok := ConstFormBase(in.Op); !ok {
				return
			}
			*in = Instr{Op: OpLoadConst, A: in.C >> 16, B: in.C & 0xffff}
		},
	},
	{
		name: "constant arithmetic or comparison fusion",
		match: func(s *specializationState, pc int) bool {
			in := &s.instrs[pc]
			if in.Op != OpLoadConst || in.Flags != 0 {
				return false
			}
			next, _, _ := constUse(s, pc)
			return next != nil && next.Op != OpMultiply && next.Op != OpGetItem
		},
		rewrite: func(s *specializationState, pc int) {
			in := &s.instrs[pc]
			_, _, branch := constUse(s, pc)
			in.Flags |= InstrFlagFusedNext
			if branch {
				in.Flags |= InstrFlagFusedBranch
			}
		},
		inverse: func(in *Instr) {
			if in.Op == OpLoadConst {
				in.Flags &^= InstrFlagFusedNext | InstrFlagFusedBranch
			}
		},
	},
	{
		name: "comparison branch fusion",
		match: func(s *specializationState, pc int) bool {
			in := &s.instrs[pc]
			return (isCompareOp(in.Op) || in.Op == OpIs || in.Op == OpIsNot) && in.Flags == 0 && s.branchOn(pc+1, in.A)
		},
		rewrite: func(s *specializationState, pc int) {
			s.instrs[pc].Flags |= InstrFlagFusedBranch
		},
		inverse: func(in *Instr) {
			if isCompareOp(in.Op) || in.Op == OpIs || in.Op == OpIsNot {
				in.Flags &^= InstrFlagFusedBranch
			}
		},
	},
	{
		name: "global load null fusion",
		match: func(s *specializationState, pc int) bool {
			in := &s.instrs[pc]
			return in.Op == OpLoadGlobal && in.Flags == 0 && s.nonentry(pc+1) && s.instrs[pc+1].Op == OpLoadNull
		},
		rewrite: func(s *specializationState, pc int) {
			s.instrs[pc].Flags |= InstrFlagFusedNext
		},
		inverse: func(in *Instr) {
			if in.Op == OpLoadGlobal {
				in.Flags &^= InstrFlagFusedNext
			}
		},
	},
	{
		name: "method call fusion",
		match: func(s *specializationState, pc int) bool {
			in := &s.instrs[pc]
			return in.Op == OpLoadMethod && in.Flags == 0 && s.nonentry(pc+1) &&
				s.instrs[pc+1].Op == OpCall && s.instrs[pc+1].B == in.A
		},
		rewrite: func(s *specializationState, pc int) {
			s.instrs[pc].Flags |= InstrFlagFusedCall
		},
		inverse: func(in *Instr) {
			if in.Op == OpLoadMethod {
				in.Flags &^= InstrFlagFusedCall
			}
		},
	},
	{
		name: "move chain fusion",
		match: func(s *specializationState, pc int) bool {
			in := &s.instrs[pc]
			return in.Op == OpMove && in.Flags&InstrFlagMoveChain == 0 && s.nonentry(pc+1) && s.instrs[pc+1].Op == OpMove
		},
		rewrite: func(s *specializationState, pc int) {
			s.instrs[pc].Flags |= InstrFlagMoveChain
		},
		inverse: func(in *Instr) {
			if in.Op == OpMove {
				in.Flags &^= InstrFlagMoveChain
			}
		},
	},
	{
		// for a, b in ...: an iterator that makes a tuple of the items
		// (dict items, enumerate, zip) can write them into the unpacking's
		// registers instead. The unpacking writes over the iterated
		// value's register too, so skipping the tuple leaves the same
		// registers behind.
		name: "for-iter unpacking fusion",
		match: func(s *specializationState, pc int) bool {
			in := &s.instrs[pc]
			if in.Op != OpForIter || in.Flags != 0 || !s.nonentry(pc+1) {
				return false
			}
			next := &s.instrs[pc+1]
			return next.Op == OpUnpackSequence && next.B == in.A && next.A <= in.A && in.A < next.A+next.C
		},
		rewrite: func(s *specializationState, pc int) {
			s.instrs[pc].Flags |= InstrFlagForIterUnpack
		},
		inverse: func(in *Instr) {
			if in.Op == OpForIter {
				in.Flags &^= InstrFlagForIterUnpack
			}
		},
	},
}

// Specialize rewrites the generic instructions of a code object into their
// specific forms, in place and without changing their indices. entry marks
// the instructions at which control may enter other than by falling
// through; pass the code object's exception handlers. nconsts is the
// length of the code object's constants: the rules of constants apply to
// an OpLoadCommonConstant of a value (CommonConstantValue) as to the
// OpLoadConst of nconsts plus its index among those values, which the
// interpreter then keeps after the constants (CommonConstantPoolIndex);
// such a load that no rule combines stays an OpLoadCommonConstant. It
// reports whether a combined form loads one of those values.
func Specialize(instrs []Instr, handlers []Handler, nconsts int) (loadsCommon bool) {
	if len(instrs) == 0 {
		return false
	}
	s := &specializationState{instrs: instrs, entry: fusionEntries(instrs, handlers)}
	for pc := range instrs {
		// The rules look at the instructions from pc on, and those of
		// constants match at the load: it is rewritten first.
		in := &instrs[pc]
		common := false
		if in.Op == OpLoadCommonConstant {
			if k, ok := CommonConstantPoolIndex(in.B); ok {
				in.Op, in.B = OpLoadConst, int32(nconsts+k)
				common = true
			}
		}
		for i := range specializationRules {
			if specializationRules[i].match(s, pc) {
				specializationRules[i].rewrite(s, pc)
			}
		}
		if common {
			if in.Op == OpLoadConst && in.Flags == 0 {
				in.Op, in.B = OpLoadCommonConstant, in.B-int32(nconsts)+CommonConstantNone
			} else {
				loadsCommon = true
			}
		}
	}
	return loadsCommon
}

// GeneralizeInPlace applies the inverse of every specialization rule to
// instrs, those of a code object with nconsts constants. It is the exact
// inverse of Specialize for valid generic input.
func GeneralizeInPlace(instrs []Instr, nconsts int) {
	for pc := range instrs {
		in := &instrs[pc]
		if in.Op == OpCallPySimple || in.Op == OpCallLen || in.Op == OpCallNative {
			in.Op = OpCall
		}
		for i := range specializationRules {
			specializationRules[i].inverse(in)
		}
		if in.Op == OpLoadConst && int(in.B) >= nconsts && int(in.B) < nconsts+NumCommonConstantValues {
			in.Op, in.B = OpLoadCommonConstant, in.B-int32(nconsts)+CommonConstantNone
		}
	}
}

// Generalize returns the generic instructions of the specialized instrs,
// those of a code object with nconsts constants.
func Generalize(instrs []Instr, nconsts int) []Instr {
	out := slices.Clone(instrs)
	GeneralizeInPlace(out, nconsts)
	return out
}
