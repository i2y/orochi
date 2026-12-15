package bytecode

import (
	"fmt"
	"sync"
)

type regEffects struct {
	read, write []int32
}

func addRun(xs []int32, base, n int32) []int32 {
	for i := int32(0); i < n; i++ {
		xs = append(xs, base+i)
	}
	return xs
}

// regEffectsOf returns the registers each instruction reads before it writes
// and the registers it writes on normal completion. It follows ceval_loop.go.
func regEffectsOf(co *Code, in Instr) regEffects {
	r, w := appendRegEffects(nil, nil, co, in)
	return regEffects{read: r, write: w}
}

// appendRegEffects appends the registers of regEffectsOf to r and w, so that
// a caller can reuse its slices.
func appendRegEffects(r, w []int32, co *Code, in Instr) ([]int32, []int32) {
	switch in.Op {
	case OpMove:
		r = append(r, in.B)
		w = append(w, in.A)
	case OpLoadConst, OpLoadInt, OpLoadNone, OpLoadNull, OpLoadCommonConstant, OpLoadLocals, OpLoadBuildClass:
		w = append(w, in.A)
	case OpCheckFast:
		r = append(r, in.A)
	case OpDeleteFast:
		r = append(r, in.A)
		w = append(w, in.A)
	case OpLoadDeref:
		r = append(r, in.B)
		w = append(w, in.A)
	case OpStoreDeref:
		r = append(r, in.A, in.B)
	case OpDeleteDeref:
		r = append(r, in.A)
	case OpLoadFromDictOrDeref:
		r = append(r, in.B, in.C)
		w = append(w, in.A)
	case OpMakeCell:
		r = append(r, in.A)
		w = append(w, in.A)
	case OpLoadName:
		w = append(w, in.A)
	case OpStoreName:
		r = append(r, in.A)
	case OpLoadGlobal:
		w = append(w, in.A)
	case OpStoreGlobal:
		r = append(r, in.A)
	case OpLoadFromDictOrGlobals:
		r = append(r, in.B)
		w = append(w, in.A)
	case OpLoadAttr:
		r = append(r, in.B)
		w = append(w, in.A)
	case OpLoadMethod:
		r = append(r, in.B)
		w = append(w, in.A, in.A+1)
	case OpStoreAttr:
		r = append(r, in.A, in.C)
	case OpDeleteAttr:
		r = append(r, in.A)
	case OpLoadSuperAttr:
		// super and the class and object of both forms of super(): the
		// specialized lookup reads them without the call of super
		r = addRun(r, in.B, 3)
		w = append(w, in.A)
		if in.Flags&1 != 0 {
			w = append(w, in.A+1)
		}
	case OpLoadSpecial:
		r = append(r, in.B)
		w = append(w, in.A, in.A+1)
	case OpGetItem:
		r = append(r, in.B, in.C)
		w = append(w, in.A)
	case OpStoreItem:
		r = append(r, in.A, in.B, in.C)
	case OpBinarySlice:
		r = append(r, in.B)
		r = addRun(r, in.C, 2)
		w = append(w, in.A)
	case OpStoreSlice:
		r = append(r, in.A, in.C)
		r = addRun(r, in.B, 2)
	case OpDeleteItem:
		r = append(r, in.A, in.B)
	case OpNegative, OpPositive, OpInvert, OpNot, OpToBool:
		r = append(r, in.B)
		w = append(w, in.A)
	case OpAddConst, OpSubtractConst, OpMultiplyConst, OpGetItemConst, OpLtConst, OpLeConst, OpEqConst, OpNeConst, OpGtConst, OpGeConst:
		r = append(r, in.B)
		w = append(w, in.C>>16, in.A)
	case OpAdd, OpSubtract, OpMultiply, OpTrueDivide, OpFloorDivide, OpRemainder, OpPower,
		OpLshift, OpRshift, OpAnd, OpOr, OpXor, OpMatrixMultiply,
		OpInplaceAdd, OpInplaceSubtract, OpInplaceMultiply, OpInplaceTrueDivide,
		OpInplaceFloorDivide, OpInplaceRemainder, OpInplacePower, OpInplaceLshift,
		OpInplaceRshift, OpInplaceAnd, OpInplaceOr, OpInplaceXor, OpInplaceMatrixMultiply,
		OpLt, OpLe, OpEq, OpNe, OpGt, OpGe, OpIs, OpIsNot, OpIn, OpNotIn:
		r = append(r, in.B, in.C)
		w = append(w, in.A)
	case OpJump, OpJumpBackward:
	case OpJumpIfTrue, OpJumpIfFalse, OpJumpIfNone, OpJumpIfNotNone:
		r = append(r, in.A)
	case OpGetIter, OpGetYieldFromIter, OpGetAIter, OpGetANext, OpGetAwaitable:
		r = append(r, in.B)
		w = append(w, in.A)
	case OpForIter:
		r = append(r, in.B)
		w = append(w, in.A)
	case OpEndAsyncFor:
		r = append(r, in.A, in.B)
	case OpCall, OpCallKw, OpCallPySimple, OpCallLen, OpCallNative:
		r = addRun(r, in.B, in.C+2)
		if in.Op == OpCallKw {
			r = append(r, in.B+in.C+2)
		}
		w = append(w, in.A)
	case OpCallEx:
		r = addRun(r, in.B, 4)
		w = append(w, in.A)
	case OpMakeFunction:
		n := int32(0)
		for _, bit := range []uint8{1, 2, 4, 8, 16} {
			if in.Flags&bit != 0 {
				n++
			}
		}
		if in.C >= 0 {
			r = addRun(r, in.C, n)
		}
		w = append(w, in.A)
	case OpIntrinsic1:
		r = append(r, in.B)
		w = append(w, in.A)
	case OpIntrinsic2:
		r = append(r, in.B, in.B+1)
		w = append(w, in.A)
	case OpBuildTuple, OpBuildList, OpBuildSet, OpBuildString, OpBuildSlice:
		r = addRun(r, in.B, in.C)
		w = append(w, in.A)
	case OpBuildMap:
		r = addRun(r, in.B, 2*in.C)
		w = append(w, in.A)
	case OpBuildInterpolation:
		// The value, the expression's text and, with Flags&1, the format
		// spec, as the loop reads them.
		r = addRun(r, in.B, 2+int32(in.Flags&1))
		w = append(w, in.A)
	case OpBuildTemplate:
		r = append(r, in.B, in.C)
		w = append(w, in.A)
	case OpListAppend, OpSetAdd, OpListExtend, OpSetUpdate, OpDictUpdate:
		r = append(r, in.A, in.B)
	case OpMapAdd:
		r = append(r, in.A, in.B, in.C)
	case OpDictMerge:
		r = append(r, in.A, in.B, in.C)
	case OpConvertValue, OpFormatSimple:
		r = append(r, in.B)
		w = append(w, in.A)
	case OpFormatWithSpec:
		r = append(r, in.B, in.C)
		w = append(w, in.A)
	case OpUnpackSequence:
		r = append(r, in.B)
		w = addRun(w, in.A, in.C)
	case OpUnpackEx:
		r = append(r, in.B)
		w = addRun(w, in.A, int32(in.C&0xff)+1+int32(in.C>>8))
	case OpReturn, OpRaise, OpReraise:
		if in.A >= 0 {
			r = append(r, in.A)
		}
		if in.Op != OpReturn && in.B >= 0 {
			r = append(r, in.B)
		}
	case OpYield:
		r = append(r, in.B)
		if in.C >= 0 {
			r = append(r, in.C)
		}
		w = append(w, in.A)
	case OpSend:
		r = append(r, in.A, in.B)
		w = append(w, in.A)
	case OpCleanupThrow:
		r = append(r, in.B)
		w = append(w, in.A)
	case OpPushExcInfo:
		r = append(r, in.B)
		w = append(w, in.A)
	case OpPopExcept:
		r = append(r, in.A)
	case OpCheckExcMatch:
		r = append(r, in.B, in.C)
		w = append(w, in.A)
	case OpCheckEgMatch:
		r = append(r, in.B, in.C)
		w = append(w, in.A, in.A+1)
	case OpWithExceptStart:
		r = append(r, in.B, in.B+1, in.C)
		w = append(w, in.A)
	case OpImportName:
		r = append(r, in.C, in.C+1)
		w = append(w, in.A)
	case OpImportFrom:
		r = append(r, in.B)
		w = append(w, in.A)
	case OpMatchClass:
		r = addRun(r, in.B, 3)
		w = append(w, in.A)
	case OpMatchMapping, OpMatchSequence, OpGetLen:
		r = append(r, in.B)
		w = append(w, in.A)
	case OpMatchKeys:
		r = append(r, in.B, in.C)
		w = append(w, in.A)
	}
	return r, w
}

// RegEffects returns the registers in reads before it writes and the
// registers it writes on normal completion. It is the compiler's copy of
// the validator's operand model; exceptional-handler writes are described
// by Handler, not by the instructions in the protected range.
func RegEffects(co *Code, in Instr) (read, write []int32) {
	return appendRegEffects(nil, nil, co, in)
}

func bitset(n int) []uint64            { return make([]uint64, (n+63)/64) }
func hasBit(bs []uint64, r int32) bool { return bs[uint(r)/64]&(1<<(uint(r)%64)) != 0 }
func setBit(bs []uint64, r int32)      { bs[uint(r)/64] |= 1 << (uint(r) % 64) }
func copyBits(bs []uint64) []uint64    { out := append([]uint64(nil), bs...); return out }
func unionInto(dst, src []uint64) bool {
	ch := false
	for i := range dst {
		if dst[i]|src[i] != dst[i] {
			dst[i] |= src[i]
			ch = true
		}
	}
	return ch
}
func intersectInto(dst, src []uint64) bool {
	changed := false
	for i := range dst {
		v := dst[i] & src[i]
		if v != dst[i] {
			dst[i] = v
			changed = true
		}
	}
	return changed
}

// defAssignMemory holds the slices of validateDefiniteAssignment, whose
// memory the next validation reuses.
type defAssignMemory struct {
	in, scratch                            []uint64
	reached                                []bool
	cover, entryNext, queue, reads, writes []int32
}

// defAssignMemories holds the memory of the validations that ended.
var defAssignMemories = sync.Pool{New: func() any { return new(defAssignMemory) }}

// release puts m back into defAssignMemories, unless it is large.
func (m *defAssignMemory) release() {
	if cap(m.in) <= 1<<16 && cap(m.cover) <= 1<<17 && cap(m.queue) <= 1<<17 {
		defAssignMemories.Put(m)
	}
}

// resize returns s with the length n, in its memory when it is large
// enough. The items are what they were.
func resize[T any](s []T, n int) []T {
	if cap(s) < n {
		return make([]T, n)
	}
	return s[:n]
}

// validateDefiniteAssignment checks that every temporary register read on a
// normal or exceptional path was written earlier on that path. Localsplus are
// deliberately exempt: Python locals may be unbound and OpCheckFast/OpLoadDeref
// implement those runtime errors.
func validateDefiniteAssignment(co *Code) error {
	n := len(co.Instrs)
	locals := len(co.LocalsPlusNames)
	total := locals + co.NRegs
	words := (total + 63) / 64
	m := defAssignMemories.Get().(*defAssignMemory)
	defer m.release()
	// The state on entry of each instruction, words words from pc*words,
	// written when a path first reaches it, and whether one did.
	in := resize(m.in, n*words)
	clear(in[:words])
	reached := resize(m.reached, n)
	clear(reached)
	scratch := resize(m.scratch, words)
	m.in, m.reached, m.scratch = in, reached, scratch
	// The handler that covers each instruction (validate checked that the
	// ranges do not overlap), and the handlers whose target each instruction
	// is, chained through entryNext.
	cover := resize(m.cover, 2*n)
	m.cover = cover
	entry := cover[n:]
	cover = cover[:n]
	for i := range cover {
		cover[i], entry[i] = -1, -1
	}
	entryNext := resize(m.entryNext, len(co.Handlers))
	m.entryNext = entryNext
	for i, h := range co.Handlers {
		for pc := h.Start; pc < h.End; pc++ {
			cover[pc] = int32(i)
		}
		entryNext[i] = entry[h.Target]
		entry[h.Target] = int32(i)
	}
	isTemp := func(r int32) bool { return int(r) >= locals && int(r) < total }
	reads, writes := m.reads[:0], m.writes[:0]
	reached[0] = true
	queue := append(m.queue[:0], 0)
	defer func() { m.queue, m.reads, m.writes = queue, reads, writes }()
	for head := 0; head < len(queue); head++ {
		pc := int(queue[head])
		state := scratch
		copy(state, in[pc*words:(pc+1)*words])
		// At a handler target the vm first writes the exception and optionally lasti.
		for i := entry[pc]; i >= 0; i = entryNext[i] {
			h := &co.Handlers[i]
			setBit(state, h.Reg)
			if h.Lasti {
				setBit(state, h.Reg+1)
			}
		}
		reads, writes = appendRegEffects(reads[:0], writes[:0], co, co.Instrs[pc])
		for _, r := range reads {
			if isTemp(r) && !hasBit(state, r) {
				return fmt.Errorf("bytecode: instruction %d (%s): temporary register r%d read before assignment", pc, co.Instrs[pc].Op, r)
			}
		}
		for _, r := range writes {
			if int(r) >= 0 && int(r) < total {
				setBit(state, r)
			}
		}
		ins := &co.Instrs[pc]
		// The successors: a jump's target, the next instruction, and the
		// handler.
		var succ [3]int
		k := 0
		target := -1
		fall := true
		switch ins.Op {
		case OpJump, OpJumpBackward:
			target = int(ins.A)
			fall = false
		case OpJumpIfTrue, OpJumpIfFalse, OpJumpIfNone, OpJumpIfNotNone:
			target = int(ins.B)
		case OpForIter:
			target = int(ins.C)
		case OpSend:
			target = int(ins.C)
		case OpReturn, OpRaise, OpReraise:
			fall = false
		}
		if target >= 0 && target < n {
			succ[k], k = target, k+1
		}
		if fall && pc+1 < n {
			succ[k], k = pc+1, k+1
		}
		// An exception at any covered instruction may enter its handler. This
		// conservative edge is exactly the path validate must account for.
		if h := cover[pc]; h >= 0 {
			succ[k], k = int(co.Handlers[h].Target), k+1
		}
		for _, q := range succ[:k] {
			if q >= n {
				continue
			}
			qin := in[q*words : (q+1)*words]
			if !reached[q] {
				reached[q] = true
				copy(qin, state)
				queue = append(queue, int32(q))
			} else if intersectInto(qin, state) {
				// If the intersection lost bits, successors need the narrower input.
				queue = append(queue, int32(q))
			}
		}
	}
	return nil
}
