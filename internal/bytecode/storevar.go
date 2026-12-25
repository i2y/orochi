package bytecode

// storesResult has the operations that may write their result to a variable of
// the frame by themselves, where CPython has a STORE_FAST after them. Each
// writes the register A and no other, and only when it has succeeded: the
// variable keeps its value when the operation raises, and also while a signal
// handler or a callback runs that comes before the STORE_FAST in CPython. The end
// of a loop leaves the variable of its OpForIter alone.
var storesResult = [256]bool{
	OpNegative: true, OpPositive: true, OpInvert: true, OpNot: true,
	OpAdd: true, OpSubtract: true, OpMultiply: true, OpTrueDivide: true, OpFloorDivide: true, OpRemainder: true,
	OpPower: true, OpLshift: true, OpRshift: true, OpAnd: true, OpOr: true, OpXor: true, OpMatrixMultiply: true,
	OpInplaceAdd: true, OpInplaceSubtract: true, OpInplaceMultiply: true, OpInplaceTrueDivide: true,
	OpInplaceFloorDivide: true, OpInplaceRemainder: true, OpInplacePower: true, OpInplaceLshift: true,
	OpInplaceRshift: true, OpInplaceAnd: true, OpInplaceOr: true, OpInplaceXor: true, OpInplaceMatrixMultiply: true,
	OpLt: true, OpLe: true, OpEq: true, OpNe: true, OpGt: true, OpGe: true,
	OpIs: true, OpIsNot: true, OpIn: true, OpNotIn: true,
	OpCall: true, OpCallKw: true, OpCallEx: true,
	OpForIter: true, OpGetItem: true, OpLoadAttr: true,
}

// StoresResult reports whether in may write its result to a variable. A
// comparison with a JUMP event after it may not: the jump comes before the
// store.
func StoresResult(in *Instr) bool {
	return storesResult[in.Op] && !(in.Op >= OpLt && in.Op <= OpNotIn && in.Flags != 0)
}

// StoresVariable reports whether in writes its result to one of the nlocals
// variables of its frame by itself. It stands for two instructions of CPython's
// then, the operation and the STORE_FAST, and has two positions
// (Code.Positions). An OpMove is the STORE_FAST alone. In code that Specialize has
// changed, the operation has the store, and not the form with a constant
// (ConstFormOf) in the place of the OpLoadConst before it.
func (in *Instr) StoresVariable(nlocals int) bool {
	return uint(in.A) < uint(nlocals) && storesResult[in.Op.Base()]
}

// CountStores returns the number of the instructions that StoresVariable is
// true for.
func CountStores(instrs []Instr, nlocals int) int {
	n := 0
	for i := range instrs {
		if instrs[i].StoresVariable(nlocals) {
			n++
		}
	}
	return n
}

// StoreIndex returns the index of the store that the instruction at pc does
// (StoresVariable), in Code.Positions and wherever a store has a place of its
// own: those of the stores come after those of all the instructions.
func StoreIndex(instrs []Instr, nlocals, pc int) int {
	return len(instrs) + CountStores(instrs[:pc], nlocals)
}

// SplitStores returns the generic instructions instrs, with their positions and
// handlers, as they are when each store has an OpMove of its own again, from the
// register tmp, which nothing else uses. index has the new index of each
// instruction, and of the end; the OpMove is before that of the next one.
func SplitStores(instrs []Instr, positions []Position, handlers []Handler, nlocals int, tmp int32) (
	[]Instr, []Position, []Handler, []int32) {
	stores := CountStores(instrs, nlocals)
	n := len(instrs)
	index := make([]int32, n+1)
	at := int32(0)
	for pc := range instrs {
		index[pc] = at
		if at++; instrs[pc].StoresVariable(nlocals) {
			at++
		}
	}
	index[n] = at
	split := make([]Instr, 0, n+stores)
	places := make([]Position, 0, n+stores)
	store := n
	for pc, in := range instrs {
		for field, kind := range OperandKinds[in.Op] {
			if kind != OperandJump {
				continue
			}
			switch field {
			case 0:
				in.A = index[in.A]
			case 1:
				in.B = index[in.B]
			case 2:
				in.C = index[in.C]
			}
		}
		if in.StoresVariable(nlocals) {
			to := in.A
			in.A = tmp
			split = append(split, in, Instr{Op: OpMove, A: to, B: tmp})
			places = append(places, positions[pc], positions[store])
			store++
			continue
		}
		split = append(split, in)
		places = append(places, positions[pc])
	}
	ranges := make([]Handler, len(handlers))
	for i, h := range handlers {
		h.Start, h.End, h.Target = index[h.Start], index[h.End], index[h.Target]
		ranges[i] = h
	}
	return split, places, ranges, index
}
