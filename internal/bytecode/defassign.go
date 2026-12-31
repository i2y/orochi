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
// Whoever runs an instruction has to read all of the first before it writes one of
// the second: CompactRegisters puts a result where an operand was that nothing
// else needs.
func regEffectsOf(co *Code, in Instr) regEffects {
	r, w := appendRegEffects(nil, nil, co, in)
	return regEffects{read: r, write: w}
}

// appendRegEffects appends the registers of regEffectsOf to r and w, so that
// a caller can reuse its slices.
func appendRegEffects(r, w []int32, co *Code, in Instr) ([]int32, []int32) {
	in.Op = in.Op.Base()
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
		w = append(w, in.A)
	case OpCall, OpCallKw:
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
	case OpBuildTuple, OpBuildList, OpBuildSet, OpBuildString:
		r = addRun(r, in.B, in.C)
		w = append(w, in.A)
	case OpBuildSlice:
		r = addRun(r, in.B, max(in.C, 2))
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
	in, scratch                                 []uint64
	reached, pending                            []bool
	cover, queue, block, leaders, reads, writes []int32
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

// AppendRegEffects appends to read and write the registers of RegEffects, so
// that a caller can give it buffers of its own.
func AppendRegEffects(read, write []int32, in Instr) ([]int32, []int32) {
	return appendRegEffects(read, write, nil, in)
}

// ControlFlow is controlFlow: the target of the jump ins, or -1, and whether
// the next instruction may follow it.
func ControlFlow(ins *Instr) (target int, fall bool) { return controlFlow(ins) }

// controlFlow returns where ins may continue other than into the next
// instruction: the target of a jump, or -1, and whether the next instruction
// follows it.
func controlFlow(ins *Instr) (target int, fall bool) {
	switch ins.Op.Base() {
	case OpJump, OpJumpBackward:
		return int(ins.A), false
	case OpJumpIfTrue, OpJumpIfFalse, OpJumpIfNone, OpJumpIfNotNone:
		return int(ins.B), true
	case OpForIter, OpSend:
		return int(ins.C), true
	case OpReturn, OpRaise, OpReraise:
		return -1, false
	}
	return -1, true
}

// UnsetForHandler returns the register that has no value of its own when an
// exception goes from the instruction at pc to its handler, or -1.
//
// The interpreter passes a value through a chain of generators in one go. When
// it goes down, each of them is at its SEND, and only the last one gets the value
// in A: an exception from there comes to the others with A as their yield has left
// it. When it comes up, none of those on the way gets it in A of its SEND, which
// the YIELD_VALUE after that would yield, so throw() at that YIELD_VALUE does not
// find it either. The value of an async for goes from INTRINSIC_ASYNC_GEN_WRAP
// past the YIELD_VALUE after it in the same way (YieldsWrapped). What the compiler
// makes reads none of them in a handler.
func UnsetForHandler(instrs []Instr, pc int) int32 {
	switch in := &instrs[pc]; in.Op {
	case OpSend:
		return in.A
	case OpYield:
		if YieldsWrapped(instrs, pc) || pc > 0 && instrs[pc-1].Op == OpSend && instrs[pc-1].A == in.B {
			return in.B
		}
	}
	return -1
}

// IntrinsicAsyncGenWrap is the C of an OpIntrinsic1 that wraps the value that an
// async generator yields (INTRINSIC_ASYNC_GEN_WRAP).
const IntrinsicAsyncGenWrap = 4

// YieldsWrapped reports whether the instruction at pc is the YIELD_VALUE of an
// async generator with the INTRINSIC_ASYNC_GEN_WRAP before it. As the
// interpreter runs both as one, the register B that is between them has no value
// of its own afterwards, unless it is A too.
func YieldsWrapped(instrs []Instr, pc int) bool {
	if pc == 0 || instrs[pc].Op != OpYield {
		return false
	}
	wrap := &instrs[pc-1]
	return wrap.Op == OpIntrinsic1 && wrap.C == IntrinsicAsyncGenWrap && wrap.A == instrs[pc].B
}

// validateDefiniteAssignment checks that every temporary register read on a
// normal or exceptional path was written earlier on that path. Localsplus are
// deliberately exempt: Python locals may be unbound and OpCheckFast/OpLoadDeref
// implement those runtime errors.
//
// An exception can come before any instruction, not only out of one that can
// raise: a trace function or the callback of a tool raises before the
// instruction runs (monitoringBeforeInstruction of internal/vm). So the path
// to the handler starts from the registers as they are before the instruction,
// and the handler's own registers are written on this path only. PushExcInfo
// is the exception to the rule: the vm writes its register A when it does not
// run (monitoringNotRun). And the instructions that put cells away and back read
// the registers of CellMoves too.
//
// The registers known to be written are a bit set, narrowed to the
// intersection over the paths that reach a point. The analysis keeps one only
// at the start of each basic block, a block's leader (the first instruction,
// a jump or handler target, or the instruction after one that jumps or
// ends), and carries one state through the instructions of a block, so its
// memory is the blocks times the registers, not the instructions times the
// registers: a dict display of 64Ki items is a single block of 128Ki
// instructions.
func validateDefiniteAssignment(co *Code) error {
	n := len(co.Instrs)
	if n == 0 {
		return nil
	}
	locals := len(co.LocalsPlusNames)
	total := locals + co.NRegs
	words := (total + 63) / 64
	m := defAssignMemories.Get().(*defAssignMemory)
	defer m.release()
	// The handler that covers each instruction (validate checked that the
	// ranges do not overlap).
	cover := resize(m.cover, n)
	m.cover = cover
	for i := range cover {
		cover[i] = -1
	}
	for i, h := range co.Handlers {
		for pc := h.Start; pc < h.End; pc++ {
			cover[pc] = int32(i)
		}
	}
	// The blocks. block[pc] is the number of the block that begins at pc, or
	// -1; leaders[b] is the first instruction of block b.
	block := resize(m.block, n)
	m.block = block
	for i := range block {
		block[i] = -1
	}
	leaders := m.leaders[:0]
	lead := func(pc int) {
		if pc >= 0 && pc < n && block[pc] < 0 {
			block[pc] = int32(len(leaders))
			leaders = append(leaders, int32(pc))
		}
	}
	lead(0)
	for pc := range co.Instrs {
		target, fall := controlFlow(&co.Instrs[pc])
		if target >= 0 || !fall {
			lead(target)
			lead(pc + 1)
		}
	}
	for _, h := range co.Handlers {
		lead(int(h.Target))
	}
	m.leaders = leaders
	nb := len(leaders)
	// The state on entry of each block, words words from b*words, written
	// when a path first reaches it, and whether one did. The entry of the
	// first is empty.
	in := resize(m.in, nb*words)
	clear(in[:words])
	reached := resize(m.reached, nb)
	clear(reached)
	pending := resize(m.pending, nb)
	clear(pending)
	scratch := resize(m.scratch, 2*words)
	m.in, m.reached, m.pending, m.scratch = in, reached, pending, scratch
	scratch, raised := scratch[:words], scratch[words:]
	isTemp := func(r int32) bool { return int(r) >= locals }
	reads, writes := m.reads[:0], m.writes[:0]
	cells := HasCellVars(co.LocalsPlusKinds)
	reached[0], pending[0] = true, true
	queue := append(m.queue[:0], 0)
	defer func() { m.queue, m.reads, m.writes = queue, reads, writes }()
	// flow narrows the entry of the block at pc to what a path with state
	// reaches it with, and queues the block if that changed.
	flow := func(pc int, state []uint64) {
		b := block[pc]
		qin := in[int(b)*words : int(b+1)*words]
		changed := false
		if !reached[b] {
			reached[b] = true
			copy(qin, state)
			changed = true
		} else {
			// If the intersection lost bits, the block needs the narrower input.
			changed = intersectInto(qin, state)
		}
		if changed && !pending[b] {
			pending[b] = true
			queue = append(queue, b)
		}
	}
	// raise is flow for an exception that goes to handler h, for which the vm
	// writes the exception and optionally lasti.
	raise := func(h int32, state []uint64, saved int32) {
		to := &co.Handlers[h]
		copy(raised, state)
		setBit(raised, to.Reg)
		if to.Lasti {
			setBit(raised, to.Reg+1)
		}
		if saved >= 0 {
			setBit(raised, saved)
		}
		flow(int(to.Target), raised)
	}
	for head := 0; head < len(queue); head++ {
		b := queue[head]
		pending[b] = false
		state := scratch
		copy(state, in[int(b)*words:int(b+1)*words])
		handler := int32(-1) // the one that has the state of this block
		for pc := int(leaders[b]); pc < n; pc++ {
			ins := &co.Instrs[pc]
			// A block only adds registers to the state, so the handler of
			// several of its instructions needs the state of the first one.
			if h := cover[pc]; h != handler {
				if handler = h; h >= 0 {
					saved := int32(-1)
					if ins.Op == OpPushExcInfo {
						saved = ins.A
					}
					raise(h, state, saved)
				}
			}
			reads, writes = appendRegEffects(reads[:0], writes[:0], co, *ins)
			if cells && MovesCells(ins.Op) {
				CellMoves(co.Instrs, co.LocalsPlusKinds, pc, func(_, from int32) { reads = append(reads, from) })
			}
			for _, r := range reads {
				if r < 0 || int(r) >= total {
					return fmt.Errorf("bytecode: instruction %d (%s): register r%d out of range", pc, ins.Op, r)
				}
				if isTemp(r) && !hasBit(state, r) {
					return fmt.Errorf("bytecode: instruction %d (%s): temporary register r%d read before assignment", pc, ins.Op, r)
				}
			}
			if handler >= 0 {
				if r := UnsetForHandler(co.Instrs, pc); r >= 0 && hasBit(state, r) {
					clearBit(state, r)
					raise(handler, state, -1)
					setBit(state, r)
				}
			}
			for _, r := range writes {
				if r < 0 || int(r) >= total {
					return fmt.Errorf("bytecode: instruction %d (%s): register r%d out of range", pc, ins.Op, r)
				}
				setBit(state, r)
			}
			// The other successors: a jump's target and the next instruction.
			target, fall := controlFlow(ins)
			if target >= 0 && target < n {
				flow(target, state)
			}
			if YieldsWrapped(co.Instrs, pc) && ins.A != ins.B {
				clearBit(state, ins.B)
				handler = -1 // the handler needs this state too
			}
			if !fall || pc+1 >= n {
				break
			}
			if block[pc+1] >= 0 {
				flow(pc+1, state)
				break
			}
		}
	}
	return nil
}
