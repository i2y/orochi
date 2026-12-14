package bytecode

import "fmt"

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
	var r, w []int32
	binary := func() { r = append(r, in.B, in.C); w = append(w, in.A) }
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
		binary()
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
		binary()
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
		binary()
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
		binary()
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
	return regEffects{read: r, write: w}
}

// RegEffects returns the registers in reads before it writes and the
// registers it writes on normal completion. It is the compiler's copy of
// the validator's operand model; exceptional-handler writes are described
// by Handler, not by the instructions in the protected range.
func RegEffects(co *Code, in Instr) (read, write []int32) {
	ef := regEffectsOf(co, in)
	return ef.read, ef.write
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

// validateDefiniteAssignment checks that every temporary register read on a
// normal or exceptional path was written earlier on that path. Localsplus are
// deliberately exempt: Python locals may be unbound and OpCheckFast/OpLoadDeref
// implement those runtime errors.
func validateDefiniteAssignment(co *Code) error {
	n := len(co.Instrs)
	locals := len(co.LocalsPlusNames)
	total := locals + co.NRegs
	in := make([][]uint64, n)
	reached := make([]bool, n)
	words := (total + 63) / 64
	backing := make([]uint64, n*words)
	for i := range in {
		in[i] = backing[i*words : (i+1)*words]
	}
	scratch := make([]uint64, words)
	effects := make([]regEffects, n)
	for i := range effects {
		effects[i] = regEffectsOf(co, co.Instrs[i])
	}
	type item struct{ pc int }
	reached[0] = true
	queue := []int{0}
	entryWrites := make(map[int][]int32)
	for _, h := range co.Handlers {
		entryWrites[int(h.Target)] = append(entryWrites[int(h.Target)], h.Reg)
		if h.Lasti {
			entryWrites[int(h.Target)] = append(entryWrites[int(h.Target)], h.Reg+1)
		}
	}
	isTemp := func(r int32) bool { return int(r) >= locals && int(r) < total }
	transfer := func(pc int, state []uint64) ([]uint64, error) {
		// At a handler target the vm first writes the exception and optionally lasti.
		for _, r := range entryWrites[pc] {
			setBit(state, r)
		}
		ef := effects[pc]
		for _, r := range ef.read {
			if isTemp(r) && !hasBit(state, r) {
				return nil, fmt.Errorf("bytecode: instruction %d (%s): temporary register r%d read before assignment", pc, co.Instrs[pc].Op, r)
			}
		}
		for _, r := range ef.write {
			if int(r) >= 0 && int(r) < total {
				setBit(state, r)
			}
		}
		return state, nil
	}
	for len(queue) != 0 {
		pc := queue[0]
		queue = queue[1:]
		copy(scratch, in[pc])
		state, err := transfer(pc, scratch)
		if err != nil {
			return err
		}
		ins := &co.Instrs[pc]
		var succ []int
		add := func(x int) {
			if x >= 0 && x < n {
				succ = append(succ, x)
			}
		}
		fall := true
		switch ins.Op {
		case OpJump, OpJumpBackward:
			add(int(ins.A))
			fall = false
		case OpJumpIfTrue, OpJumpIfFalse, OpJumpIfNone, OpJumpIfNotNone:
			add(int(ins.B))
		case OpForIter:
			add(int(ins.C))
		case OpSend:
			add(int(ins.C))
		case OpReturn, OpRaise, OpReraise:
			fall = false
		}
		if fall {
			add(pc + 1)
		}
		// An exception at any covered instruction may enter its handler. This
		// conservative edge is exactly the path validate must account for.
		for _, h := range co.Handlers {
			if int(h.Start) <= pc && pc < int(h.End) {
				succ = append(succ, int(h.Target))
			}
		}
		for _, q := range succ {
			if q >= n {
				continue
			}
			if !reached[q] {
				reached[q] = true
				copy(in[q], state)
				queue = append(queue, q)
			} else if intersectInto(in[q], state) {
				// If the intersection lost bits, successors need the narrower input.
				queue = append(queue, q)
			}
		}
	}
	return nil
}
