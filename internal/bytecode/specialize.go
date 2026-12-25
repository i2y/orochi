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
	instrs  []Instr
	entry   []bool
	nlocals int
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
		// The form for two ints, which most comparisons before a jump have.
		// A comparison that the load of its constant runs has none: only
		// operands that are not two ints come to it.
		name: "int comparison with its jump",
		match: func(s *specializationState, pc int) bool {
			in := &s.instrs[pc]
			if _, ok := intJumpForm(in.Op); !ok || in.Flags&InstrFlagFusedBranch == 0 {
				return false
			}
			if pc == 0 || !isCompareOp(in.Op) {
				return true
			}
			before := &s.instrs[pc-1]
			_, constant := ConstFormBase(before.Op.Base())
			return !constant && !(before.Op == OpLoadConst && before.Flags&InstrFlagFusedNext != 0)
		},
		rewrite: func(s *specializationState, pc int) {
			in := &s.instrs[pc]
			in.Op, _ = intJumpForm(in.Op)
		},
		inverse: func(in *Instr) { in.Op = in.Op.Base() },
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
		// registers instead (forIterUnpacks).
		name: "for-iter unpacking fusion",
		match: func(s *specializationState, pc int) bool {
			in := &s.instrs[pc]
			if in.Op != OpForIter || in.Flags != 0 || !s.nonentry(pc+1) {
				return false
			}
			return forIterUnpacks(in, &s.instrs[pc+1], s.nlocals)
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
	{
		name: "call with the keywords of one dict",
		match: func(s *specializationState, pc int) bool {
			return s.instrs[pc].Op == OpBuildMap && s.instrs[pc].Flags == 0 && starStarCall(s.instrs[pc:]) &&
				!s.entry[pc+1] && !s.entry[pc+2] && !s.entry[pc+3]
		},
		rewrite: func(s *specializationState, pc int) {
			s.instrs[pc].Flags |= InstrFlagStarStarCall
		},
		inverse: func(in *Instr) {
			if in.Op == OpBuildMap {
				in.Flags &^= InstrFlagStarStarCall
			}
		},
	},
}

// starStarCall reports whether instrs begins with the four instructions that end a
// call f(..., **name): an empty dict, the load of the variable, the merge of it
// into the dict, and the call. The interpreter can then make the call from the
// first of them, and leave the dict out where nothing would see it.
func starStarCall(instrs []Instr) bool {
	if len(instrs) < 4 {
		return false
	}
	dict, load, merge, call := &instrs[0], &instrs[1], &instrs[2], &instrs[3]
	return dict.Op == OpBuildMap && dict.C == 0 && load.Op == OpMove && load.A != dict.A && load.B != dict.A &&
		merge.Op == OpDictMerge && merge.A == dict.A && merge.B == load.A && merge.C == call.B &&
		call.Op == OpCallEx && call.B+3 == dict.A && (load.A < call.B || load.A > dict.A)
}

// maxJoined is the most that Joined returns.
const maxJoined = 2

// Joined returns the number of the instructions after in that a form of Specialize
// runs together with it, or reads instead of their own turn.
func (in *Instr) Joined() int {
	op := in.Op.Base()
	_, constForm := ConstFormBase(op)
	switch {
	case constForm, op == OpLoadConst && in.Flags&InstrFlagFusedNext != 0:
		if in.Flags&InstrFlagFusedBranch != 0 {
			return maxJoined
		}
		return 1
	case (isCompareOp(op) || op == OpIs || op == OpIsNot) && in.Flags&InstrFlagFusedBranch != 0,
		op == OpLoadGlobal && in.Flags&InstrFlagFusedNext != 0,
		op == OpLoadMethod && in.Flags&InstrFlagFusedCall != 0,
		op == OpMove && in.Flags&InstrFlagMoveChain != 0,
		op == OpForIter && in.Flags&InstrFlagForIterUnpack != 0:
		return 1
	}
	return 0
}

// JoinsAt returns the first instruction that can run the one at pc with it.
func JoinsAt(pc int) int { return max(pc-maxJoined, 0) }

// forIterUnpacks reports whether next, the instruction after the FOR_ITER in, is
// an unpacking whose registers a step of in can fill, so that no tuple of the
// items is made, in code with nlocals registers of variables. Such a step
// writes None to the register of the iterated value before the items. So that
// register is one of the unpacking's, which leaves the same registers behind as
// the unpacking does, or it is a temporary: code of the compiler does not read
// it after the unpacking, and code from marshal finds a value there. The
// register of a variable would show the None.
func forIterUnpacks(in, next *Instr, nlocals int) bool {
	if next.Op != OpUnpackSequence || next.B != in.A {
		return false
	}
	return next.A <= in.A && in.A < next.A+next.C || int(in.A) >= nlocals
}

// hasSpecialForm reports whether a rule of specializationRules can match an
// instruction with the generic operation op, or its load is a PoolConst. Most
// instructions of a program are none of these.
func hasSpecialForm(op Op) bool {
	switch op {
	case OpLoadConst, OpLoadInt, OpLoadCommonConstant, OpIs, OpIsNot, OpLoadGlobal, OpLoadMethod, OpMove, OpForIter, OpBuildMap:
		return true
	}
	return isCompareOp(op)
}

// Specialize rewrites the generic instructions of a code object into their
// specific forms, in place and without changing their indices. entry marks
// the instructions at which control may enter other than by falling
// through; pass the code object's exception handlers. nlocals is the number of
// registers of variables, which come before the temporaries. nconsts is the
// length of the code object's constants: the rules of constants apply to
// an OpLoadInt and to an OpLoadCommonConstant of a value as to the
// OpLoadConst of an index from nconsts on, and Specialize returns the
// constants of those indices that a combined form loads, which the
// interpreter then keeps after the constants. A load that no rule combines
// stays as it is.
func Specialize(instrs []Instr, handlers []Handler, nlocals, nconsts int) (pool []PoolConst) {
	if len(instrs) == 0 {
		return nil
	}
	s := &specializationState{instrs: instrs, entry: fusionEntries(instrs, handlers), nlocals: nlocals}
	for pc := range instrs {
		// The rules look at the instructions from pc on, and those of
		// constants match at the load: it is rewritten first.
		in := &instrs[pc]
		if !hasSpecialForm(in.Op) {
			continue
		}
		p, pooled := poolConstOf(in)
		index := 0
		if pooled {
			if index = slices.Index(pool, p); index < 0 {
				index = len(pool)
			}
			in.Op, in.B = OpLoadConst, int32(nconsts+index)
		}
		for i := range specializationRules {
			if specializationRules[i].match(s, pc) {
				specializationRules[i].rewrite(s, pc)
			}
		}
		if pooled {
			if in.Op == OpLoadConst && in.Flags == 0 {
				*in = p.load(in.A)
			} else if index == len(pool) {
				pool = append(pool, p)
			}
		}
	}
	return pool
}

// GeneralizeInPlace applies the inverse of every specialization rule to
// instrs, those of a code object with nconsts constants for which
// Specialize returned pool. It is the exact inverse of Specialize for valid
// generic input.
func GeneralizeInPlace(instrs []Instr, nconsts int, pool []PoolConst) {
	for pc := range instrs {
		in := &instrs[pc]
		in.Op = in.Op.Base()
		for i := range specializationRules {
			specializationRules[i].inverse(in)
		}
		if in.Op == OpLoadConst && int(in.B) >= nconsts && int(in.B) < nconsts+len(pool) {
			*in = pool[int(in.B)-nconsts].load(in.A)
		}
	}
}

// Generalize returns the generic instructions of the specialized instrs,
// those of a code object with nconsts constants for which Specialize
// returned pool.
func Generalize(instrs []Instr, nconsts int, pool []PoolConst) []Instr {
	out := slices.Clone(instrs)
	GeneralizeInPlace(out, nconsts, pool)
	return out
}
