// Translated from CPython 3.15.3 Python/flowgraph.c: the folding of
// constants (fold_tuple_of_constants, fold_constant_seq_into_load_const,
// optimize_lists_and_sets, fold_const_binop, fold_const_unaryop) and the
// cases of optimize_basic_block that use it.
//
// orochi: C looks at the LOAD_CONSTs that leave the operands of an
// instruction on the stack; here they are those that write the
// instruction's operand registers. The registers of an operand are
// temporaries that only the instruction reads, but for those of an
// augmented assignment, which its store reads again (operandsReadAgain).
//
// orochi: C evaluates the operations with the objects of the interpreter.
// The compiler also runs without one (compileall in goroutines, compiled
// programs), so evalConstBinop and evalConstUnaryop work on the constants.
// They leave the few operations unfolded that need the C library's complex
// functions or special cases (complex powers but by a small integer, complex
// numbers with an infinite or NaN part); those run when the code does, with
// the same result.

package compiler

import (
	"math"
	"math/big"
	"slices"
	"strings"

	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/coremath"
	"github.com/i2y/orochi/internal/gutf8"
)

// operandsReadAgain, in the flags of an OpGetItem the codegen emits, says
// that a later instruction reads its operands too (the COPYs of
// codegen_augassign). The passes clear it before the code is assembled.
const operandsReadAgain = 0x80

const minConstSequenceSize = 3 // MIN_CONST_SEQUENCE_SIZE

// constFolder is the state of the pass over one code unit.
type constFolder struct {
	instrs    []bytecode.Instr
	positions []bytecode.Position
	leader    []bool
	consts    *constTable
	// loaded says of an instruction that the codegen made it load a
	// constant, so that basicblock_optimize_load_const, which runs first,
	// has done the TO_BOOL that follows it.
	loaded []bool
}

// getConstValue is get_const_value of an instruction that loads a constant
// into a temporary; ok is false for any other (loads_const).
func (f *constFolder) getConstValue(pc int) (c bytecode.Const, ok bool) {
	in := &f.instrs[pc]
	if in.A < tempRegBase || in.A >= cellRegBase {
		return c, false
	}
	switch in.Op {
	case bytecode.OpLoadConst:
		return f.consts.order[in.B], true
	case bytecode.OpLoadInt:
		return bytecode.Const{Kind: bytecode.ConstInt, Int: int64(in.B)}, true
	case bytecode.OpLoadNone:
		return bytecode.Const{Kind: bytecode.ConstNone}, true
	}
	return c, false
}

// loadsConst is loads_const.
func loadsConst(op bytecode.Op) bool {
	return op == bytecode.OpLoadConst || op == bytecode.OpLoadInt || op == bytecode.OpLoadNone || op == bytecode.OpLoadCommonConstant
}

// getConstLoadingInstrs is get_const_loading_instrs: the instructions
// before the one at pc, NOPs aside, that load constants into regs, in
// order, or nil.
func (f *constFolder) getConstLoadingInstrs(pc int, regs ...int32) []int {
	instrs := make([]int, len(regs))
	size := len(regs)
	for size > 0 {
		if f.leader[pc] {
			return nil
		}
		pc--
		if f.instrs[pc].Op == bytecode.OpNop {
			continue
		}
		if _, ok := f.getConstValue(pc); !ok || f.instrs[pc].A != regs[size-1] {
			return nil
		}
		size--
		instrs[size] = pc
	}
	return instrs
}

// nopOut is nop_out.
func (f *constFolder) nopOut(instrs ...int) {
	for _, pc := range instrs {
		f.instrs[pc] = bytecode.Instr{Op: bytecode.OpNop}
		f.positions[pc] = posOf(noLocation)
	}
}

// makeLoadConst is instr_make_load_const: the instruction at pc loads
// newconst into its first operand.
func (f *constFolder) makeLoadConst(pc int, newconst bytecode.Const) {
	in := &f.instrs[pc]
	if v, ok := smallInt(newconst); ok {
		*in = bytecode.Instr{Op: bytecode.OpLoadInt, A: in.A, B: v}
		return
	}
	if newconst.Kind == bytecode.ConstNone {
		*in = bytecode.Instr{Op: bytecode.OpLoadNone, A: in.A}
		return
	}
	// orochi: makeLoadCommonConsts makes the other common constants of
	// their OpLoadConst later, and those that nothing else loads leave the
	// constants (removeUnusedConsts).
	*in = bytecode.Instr{Op: bytecode.OpLoadConst, A: in.A, B: int32(f.consts.add(newconst))}
}

// smallInt is the test of maybe_instr_make_load_smallint: whether c is an
// int that LOAD_SMALL_INT loads.
func smallInt(c bytecode.Const) (int32, bool) {
	if c.Kind == bytecode.ConstInt && c.Big == nil && 0 <= c.Int && c.Int <= 255 {
		return int32(c.Int), true
	}
	return 0, false
}

func regRun(base, n int32) []int32 {
	regs := make([]int32, n)
	for i := range regs {
		regs[i] = base + int32(i)
	}
	return regs
}

func (f *constFolder) constTuple(instrs []int) bytecode.Const {
	items := make([]bytecode.Const, len(instrs))
	for i, pc := range instrs {
		items[i], _ = f.getConstValue(pc)
	}
	return bytecode.Const{Kind: bytecode.ConstTuple, Items: items}
}

// foldTupleOfConstants is fold_tuple_of_constants.
func (f *constFolder) foldTupleOfConstants(pc int) {
	in := f.instrs[pc]
	if in.C > _PY_STACK_USE_GUIDELINE {
		return
	}
	instrs := f.getConstLoadingInstrs(pc, regRun(in.B, in.C)...)
	if instrs == nil {
		return /* not a const sequence */
	}
	newconst := f.constTuple(instrs)
	f.nopOut(instrs...)
	f.makeLoadConst(pc, newconst)
}

// containsOrIter reports whether the instruction after pc is GET_ITER or
// CONTAINS_OP of the register reg.
func (f *constFolder) containsOrIter(pc int, reg int32) bool {
	if pc+1 >= len(f.instrs) || f.leader[pc+1] {
		return false
	}
	switch next := &f.instrs[pc+1]; next.Op {
	case bytecode.OpGetIter:
		return next.B == reg
	case bytecode.OpIn, bytecode.OpNotIn:
		return next.C == reg && next.B != reg
	}
	return false
}

// foldConstantSeqIntoLoadConst is fold_constant_seq_into_load_const: the
// instruction at pc is INTRINSIC_LIST_TO_TUPLE or the last LIST_APPEND or
// SET_ADD of a display of more than _PY_STACK_USE_GUIDELINE elements.
func (f *constFolder) foldConstantSeqIntoLoadConst(pc int) {
	target := f.instrs[pc]
	expectedAppend := target.Op == bytecode.OpIntrinsic1
	appendOp, buildOp := bytecode.OpListAppend, bytecode.OpBuildList
	if target.Op == bytecode.OpSetAdd {
		appendOp, buildOp = bytecode.OpSetAdd, bytecode.OpBuildSet
	}
	seq := target.A
	if expectedAppend {
		if target.B != seq {
			return
		}
	}
	var loads []int
	expectAppend := expectedAppend
	valueReg := target.B // of the append whose load comes next
	for pos := pc; !f.leader[pos]; {
		pos--
		in := f.instrs[pos]
		if in.Op == bytecode.OpNop {
			continue
		}
		if in.Op == buildOp && in.C == 0 && in.A == seq {
			if !expectAppend {
				return /* Not a sequence start. */
			}
			/* Sequence start, we are done. */
			slices.Reverse(loads)
			newconst := f.constTuple(loads)
			if buildOp == bytecode.OpBuildSet {
				newconst = frozensetConst(newconst.Items)
			}
			for p := pos; p < pc; p++ {
				if f.instrs[p].Op != bytecode.OpNop {
					f.nopOut(p)
				}
			}
			f.makeLoadConst(pc, newconst)
			return
		}
		if expectAppend {
			if in.Op != appendOp || in.A != seq {
				return
			}
			valueReg = in.B
		} else {
			if _, ok := f.getConstValue(pos); !ok || in.A != valueReg {
				return
			}
			loads = append(loads, pos)
		}
		expectAppend = !expectAppend
	}
	/* Did not find sequence start. */
}

// frozensetConst is PyFrozenSet_New of the constants items. orochi: items
// that are the same constant count once; those that are only equal (0 and
// 0.0) are left to the set that the constant's object is made of.
func frozensetConst(items []bytecode.Const) bytecode.Const {
	seen := make(map[string]bool, len(items))
	out := make([]bytecode.Const, 0, len(items))
	for _, it := range items {
		if key := constKey(it); !seen[key] {
			seen[key] = true
			out = append(out, it)
		}
	}
	return bytecode.Const{Kind: bytecode.ConstFrozenset, Items: out}
}

// optimizeListsAndSets is optimize_lists_and_sets.
func (f *constFolder) optimizeListsAndSets(pc int) {
	in := f.instrs[pc]
	containsOrIter := f.containsOrIter(pc, in.A)
	seqSize := int(in.C)
	if seqSize > _PY_STACK_USE_GUIDELINE || seqSize < minConstSequenceSize && !containsOrIter {
		return
	}
	instrs := f.getConstLoadingInstrs(pc, regRun(in.B, in.C)...)
	if instrs == nil { /* not a const sequence */
		if containsOrIter && in.Op == bytecode.OpBuildList {
			/* iterate over a tuple instead of list */
			f.instrs[pc].Op = bytecode.OpBuildTuple
		}
		return
	}
	constResult := f.constTuple(instrs)
	if in.Op == bytecode.OpBuildSet {
		constResult = frozensetConst(constResult.Items)
	}
	index := int32(f.consts.add(constResult))
	f.nopOut(instrs...)
	if containsOrIter {
		f.instrs[pc] = bytecode.Instr{Op: bytecode.OpLoadConst, A: in.A, B: index}
		return
	}
	extend := bytecode.OpListExtend
	if in.Op == bytecode.OpBuildSet {
		extend = bytecode.OpSetUpdate
	}
	f.positions[pc-2] = f.positions[pc]
	f.instrs[pc-2] = bytecode.Instr{Op: in.Op, A: in.A, B: in.A}
	f.instrs[pc-1] = bytecode.Instr{Op: bytecode.OpLoadConst, A: in.B, B: index}
	f.instrs[pc] = bytecode.Instr{Op: extend, A: in.A, B: in.B}
}

// foldConstBinop is fold_const_binop.
func (f *constFolder) foldConstBinop(pc int) {
	in := f.instrs[pc]
	if in.B == in.C || in.Flags&operandsReadAgain != 0 {
		return
	}
	operands := f.getConstLoadingInstrs(pc, in.B, in.C)
	if operands == nil {
		return /* not a const sequence */
	}
	lhs, _ := f.getConstValue(operands[0])
	rhs, _ := f.getConstValue(operands[1])
	newconst, ok := evalConstBinop(lhs, in.Op, rhs)
	if !ok {
		return
	}
	f.nopOut(operands...)
	f.makeLoadConst(pc, newconst)
}

// foldConstUnaryop is fold_const_unaryop.
func (f *constFolder) foldConstUnaryop(pc int) {
	in := f.instrs[pc]
	operand := f.getConstLoadingInstrs(pc, in.B)
	if operand == nil {
		return /* not a const */
	}
	if in.Op == bytecode.OpNot && !f.loaded[operand[0]] {
		return // UNARY_NOT follows a TO_BOOL
	}
	v, _ := f.getConstValue(operand[0])
	newconst, ok := evalConstUnaryop(v, in.Op)
	if !ok {
		return
	}
	f.nopOut(operand...)
	f.makeLoadConst(pc, newconst)
	f.loaded[pc] = in.Op == bytecode.OpNot // a bool needs no TO_BOOL
}

// foldConstants is optimize_basic_block of each block, for the cases that
// fold constants and the UNARY_NOT of a comparison. The rest of it threads
// jumps and removes SWAPs. orochi: jumps are not threaded yet, and registers
// need no SWAP.
func foldConstants(instrs []bytecode.Instr, positions []bytecode.Position, handlers []bytecode.Handler, consts *constTable) {
	f := &constFolder{instrs: instrs, positions: positions, leader: blockLeaders(instrs, handlers), consts: consts,
		loaded: make([]bool, len(instrs))}
	// basicblock_optimize_load_const makes the LOAD_SMALL_INTs first, so
	// that the constants they load are not kept.
	for pc := range instrs {
		in := &instrs[pc]
		f.loaded[pc] = loadsConst(in.Op)
		if in.Op == bytecode.OpLoadConst && int(in.B) < len(consts.order) {
			if v, ok := smallInt(consts.order[in.B]); ok {
				in.Op, in.B = bytecode.OpLoadInt, v
			}
		}
	}
	for pc := range instrs {
		in := &instrs[pc]
		switch in.Op {
		case bytecode.OpBuildTuple:
			f.foldTupleOfConstants(pc)
		case bytecode.OpBuildList, bytecode.OpBuildSet:
			f.optimizeListsAndSets(pc)
		case bytecode.OpIn, bytecode.OpNotIn, bytecode.OpIs, bytecode.OpIsNot,
			bytecode.OpLt, bytecode.OpLe, bytecode.OpEq, bytecode.OpNe, bytecode.OpGt, bytecode.OpGe:
			f.comparisonNot(pc)
		case bytecode.OpNot, bytecode.OpInvert, bytecode.OpNegative:
			f.foldConstUnaryop(pc)
		case bytecode.OpIntrinsic1:
			switch in.C {
			case INTRINSIC_UNARY_POSITIVE:
				f.foldConstUnaryop(pc)
			case INTRINSIC_LIST_TO_TUPLE:
				f.foldConstantSeqIntoLoadConst(pc)
				if in.Op == bytecode.OpIntrinsic1 && in.A == in.B && f.containsOrIter(pc, in.A) &&
					instrs[pc+1].Op == bytecode.OpGetIter {
					*in = bytecode.Instr{Op: bytecode.OpNop}
				}
			}
		case bytecode.OpListAppend, bytecode.OpSetAdd:
			if f.containsOrIter(pc, in.A) {
				f.foldConstantSeqIntoLoadConst(pc)
			}
		case bytecode.OpGetItem, bytecode.OpAdd, bytecode.OpSubtract, bytecode.OpMultiply, bytecode.OpTrueDivide,
			bytecode.OpFloorDivide, bytecode.OpRemainder, bytecode.OpPower, bytecode.OpLshift, bytecode.OpRshift,
			bytecode.OpAnd, bytecode.OpOr, bytecode.OpXor:
			f.foldConstBinop(pc)
			if in.Op == bytecode.OpGetItem {
				in.Flags &^= operandsReadAgain
			}
		}
	}
}

// comparisonNot is what optimize_basic_block does of a comparison before
// the TO_BOOL and UNARY_NOT of a "not": CONTAINS_OP and IS_OP are inverted
// where the UNARY_NOT was, and COMPARE_OP, which makes a bool, moves to
// where the TO_BOOL was. An error of the comparison then has the location
// of the "not".
func (f *constFolder) comparisonNot(pc int) {
	in := f.instrs[pc]
	if pc+1 >= len(f.instrs) || f.leader[pc+1] {
		return
	}
	next := &f.instrs[pc+1]
	if next.Op != bytecode.OpNot || next.B != in.A || in.A < tempRegBase || in.A >= cellRegBase {
		return
	}
	switch in.Op {
	case bytecode.OpIn:
		in.Op = bytecode.OpNotIn
	case bytecode.OpNotIn:
		in.Op = bytecode.OpIn
	case bytecode.OpIs:
		in.Op = bytecode.OpIsNot
	case bytecode.OpIsNot:
		in.Op = bytecode.OpIs
	default:
		f.positions[pc] = f.positions[pc+1]
		return
	}
	in.A = next.A
	*next = in
	f.instrs[pc] = bytecode.Instr{Op: bytecode.OpNop}
}

/* The evaluation of constant operations */

const (
	maxIntSize        = 128  /* bits */
	maxCollectionSize = 256  /* items */
	maxStrSize        = 4096 /* characters */
	maxTotalItems     = 1024 /* including nested collections */
)

func isIntConst(c bytecode.Const) bool { // PyLong_Check
	return c.Kind == bytecode.ConstInt || c.Kind == bytecode.ConstBool
}

func bigOfConst(c bytecode.Const) *big.Int {
	if c.Kind == bytecode.ConstBool {
		return big.NewInt(int64(boolInt(c.Bool)))
	}
	if c.Big != nil {
		return c.Big
	}
	return big.NewInt(c.Int)
}

func intConst(x *big.Int) bytecode.Const {
	if x.IsInt64() {
		return bytecode.Const{Kind: bytecode.ConstInt, Int: x.Int64()}
	}
	return bytecode.Const{Kind: bytecode.ConstInt, Big: x}
}

func boolConst(b bool) bytecode.Const { return bytecode.Const{Kind: bytecode.ConstBool, Bool: b} }

func floatConst(x float64) bytecode.Const {
	return bytecode.Const{Kind: bytecode.ConstFloat, Float: x}
}

// constFoldingCheckComplexity is const_folding_check_complexity.
func constFoldingCheckComplexity(c bytecode.Const, limit int) int {
	if c.Kind == bytecode.ConstTuple {
		limit -= len(c.Items)
		for i := 0; limit >= 0 && i < len(c.Items); i++ {
			limit = constFoldingCheckComplexity(c.Items[i], limit)
		}
	}
	return limit
}

// constLen is the length of a str, bytes or tuple.
func constLen(c bytecode.Const) int {
	switch c.Kind {
	case bytecode.ConstStr:
		return gutf8.RuneCountInString(c.Str)
	case bytecode.ConstBytes:
		return len(c.Str)
	}
	return len(c.Items)
}

func isSequenceConst(c bytecode.Const) bool {
	return c.Kind == bytecode.ConstStr || c.Kind == bytecode.ConstBytes || c.Kind == bytecode.ConstTuple
}

// evalConstBinop is eval_const_binop; ok is false where C has an exception
// or does not fold.
func evalConstBinop(left bytecode.Const, op bytecode.Op, right bytecode.Const) (c bytecode.Const, ok bool) {
	switch {
	case op == bytecode.OpGetItem:
		return constGetItem(left, right)
	case isIntConst(left) && isIntConst(right):
		return constIntBinop(left, op, right)
	case left.Kind == bytecode.ConstComplex || right.Kind == bytecode.ConstComplex:
		return constComplexBinop(left, op, right)
	case left.Kind == bytecode.ConstFloat || right.Kind == bytecode.ConstFloat:
		v, ok1 := constAsDouble(left)
		w, ok2 := constAsDouble(right)
		if !ok1 || !ok2 {
			return c, false
		}
		return constFloatBinop(v, op, w)
	case op == bytecode.OpAdd && isSequenceConst(left) && left.Kind == right.Kind:
		if left.Kind == bytecode.ConstTuple {
			return bytecode.Const{Kind: bytecode.ConstTuple, Items: slices.Concat(left.Items, right.Items)}, true
		}
		return bytecode.Const{Kind: left.Kind, Str: left.Str + right.Str}, true
	case op == bytecode.OpMultiply && isIntConst(left) && isSequenceConst(right):
		return constRepeat(right, left)
	case op == bytecode.OpMultiply && isIntConst(right) && isSequenceConst(left):
		return constRepeat(left, right)
	}
	return c, false
}

// constRepeat is const_folding_safe_multiply of a sequence and an int.
func constRepeat(seq, count bytecode.Const) (c bytecode.Const, ok bool) {
	size := constLen(seq)
	if size == 0 {
		// An empty sequence times an int that is no Py_ssize_t is an
		// OverflowError.
		return seq, bigOfConst(count).IsInt64()
	}
	n := bigOfConst(count)
	limit := maxStrSize
	if seq.Kind == bytecode.ConstTuple {
		limit = maxCollectionSize
	}
	if n.Sign() < 0 || n.Cmp(big.NewInt(int64(limit/size))) > 0 {
		return c, false
	}
	times := int(n.Int64())
	if seq.Kind != bytecode.ConstTuple {
		return bytecode.Const{Kind: seq.Kind, Str: strings.Repeat(seq.Str, times)}, true
	}
	if times != 0 && constFoldingCheckComplexity(seq, maxTotalItems/times) < 0 {
		return c, false
	}
	return bytecode.Const{Kind: bytecode.ConstTuple, Items: slices.Repeat(seq.Items, times)}, true
}

func constIntBinop(left bytecode.Const, op bytecode.Op, right bytecode.Const) (c bytecode.Const, ok bool) {
	v, w := bigOfConst(left), bigOfConst(right)
	r := new(big.Int)
	switch op {
	case bytecode.OpAdd:
		r.Add(v, w)
	case bytecode.OpSubtract:
		r.Sub(v, w)
	case bytecode.OpMultiply: // const_folding_safe_multiply
		if v.Sign() != 0 && w.Sign() != 0 && v.BitLen()+w.BitLen() > maxIntSize {
			return c, false
		}
		r.Mul(v, w)
	case bytecode.OpTrueDivide:
		if w.Sign() == 0 {
			return c, false
		}
		x, _ := new(big.Rat).SetFrac(v, w).Float64()
		if math.IsInf(x, 0) {
			return c, false // OverflowError
		}
		if v.Sign() == 0 && w.Sign() < 0 || x == 0 && v.Sign()*w.Sign() < 0 {
			x = math.Copysign(0, -1)
		}
		return floatConst(x), true
	case bytecode.OpFloorDivide, bytecode.OpRemainder: // l_divmod
		if w.Sign() == 0 {
			return c, false
		}
		mod := new(big.Int)
		r.QuoRem(v, w, mod)
		if mod.Sign()*w.Sign() < 0 {
			mod.Add(mod, w)
			r.Sub(r, big.NewInt(1))
		}
		if op == bytecode.OpRemainder {
			r = mod
		}
	case bytecode.OpPower: // const_folding_safe_power
		if v.Sign() != 0 && w.Sign() > 0 &&
			(!w.IsInt64() || int64(v.BitLen()) > maxIntSize/w.Int64()) {
			return c, false
		}
		if w.Sign() < 0 { // long_pow: the result is a float
			x, ok1 := constAsDouble(left)
			y, ok2 := constAsDouble(right)
			if !ok1 || !ok2 {
				return c, false
			}
			return constFloatBinop(x, op, y)
		}
		if v.Sign() == 0 {
			r.SetInt64(int64(boolInt(w.Sign() == 0)))
		} else {
			r.Exp(v, w, nil)
		}
	case bytecode.OpLshift: // const_folding_safe_lshift
		if w.Sign() < 0 {
			return c, false
		}
		if v.Sign() != 0 {
			if w.Cmp(big.NewInt(maxIntSize)) > 0 || v.BitLen() > maxIntSize-int(w.Int64()) {
				return c, false
			}
			r.Lsh(v, uint(w.Int64()))
		}
	case bytecode.OpRshift:
		switch {
		case w.Sign() < 0:
			return c, false
		case w.Cmp(big.NewInt(int64(v.BitLen()))) > 0:
			if v.Sign() < 0 {
				r.SetInt64(-1)
			}
		default:
			r.Rsh(v, uint(w.Int64()))
		}
	case bytecode.OpAnd:
		r.And(v, w)
	case bytecode.OpOr:
		r.Or(v, w)
	case bytecode.OpXor:
		r.Xor(v, w)
	default:
		return c, false
	}
	if left.Kind == bytecode.ConstBool && right.Kind == bytecode.ConstBool &&
		(op == bytecode.OpAnd || op == bytecode.OpOr || op == bytecode.OpXor) {
		return boolConst(r.Sign() != 0), true // bool_and, bool_or, bool_xor
	}
	return intConst(r), true
}

// constAsDouble is CONVERT_TO_DOUBLE of a float or an int.
func constAsDouble(c bytecode.Const) (float64, bool) {
	if c.Kind == bytecode.ConstFloat {
		return c.Float, true
	}
	if !isIntConst(c) {
		return 0, false
	}
	x, _ := new(big.Float).SetInt(bigOfConst(c)).Float64()
	return x, !math.IsInf(x, 0) // OverflowError
}

func constFloatBinop(v float64, op bytecode.Op, w float64) (c bytecode.Const, ok bool) {
	switch op {
	case bytecode.OpAdd:
		return floatConst(v + w), true
	case bytecode.OpSubtract:
		return floatConst(v - w), true
	case bytecode.OpMultiply:
		return floatConst(v * w), true
	case bytecode.OpTrueDivide:
		if w == 0 {
			return c, false
		}
		return floatConst(v / w), true
	case bytecode.OpFloorDivide, bytecode.OpRemainder:
		if w == 0 {
			return c, false
		}
		floordiv, mod := floatDivMod(v, w)
		if op == bytecode.OpRemainder {
			return floatConst(mod), true
		}
		return floatConst(floordiv), true
	case bytecode.OpPower:
		return constFloatPow(v, w)
	}
	return c, false
}

// floatDivMod is floatobject.c's _float_div_mod.
func floatDivMod(vx, wx float64) (floordiv, mod float64) {
	mod = math.Mod(vx, wx)
	div := (vx - mod) / wx
	if mod != 0 {
		// ensure the remainder has the same sign as the denominator
		if (wx < 0) != (mod < 0) {
			mod += wx
			div -= 1.0
		}
	} else {
		mod = math.Copysign(0.0, wx)
	}
	// snap quotient to nearest integral value
	if div != 0 {
		floordiv = math.Floor(div)
		if div-floordiv > 0.5 {
			floordiv += 1.0
		}
	} else {
		// div is zero - get the same sign as the true quotient
		floordiv = math.Copysign(0.0, vx/wx)
	}
	return floordiv, mod
}

// constFloatPow is float_pow.
func constFloatPow(iv, iw float64) (c bytecode.Const, ok bool) {
	if iw == 0 { /* v**0 is 1, even 0**0 */
		return floatConst(1), true
	}
	if math.IsNaN(iv) { /* nan**w = nan, unless w == 0 */
		return floatConst(iv), true
	}
	if math.IsNaN(iw) { /* v**nan = nan, unless v == 1; 1**nan = 1 */
		if iv == 1 {
			return floatConst(1), true
		}
		return floatConst(iw), true
	}
	if math.IsInf(iw, 0) {
		/* v**inf is: 0.0 if abs(v) < 1; 1.0 if abs(v) == 1; inf if
		 * abs(v) > 1 (including case v infinite)
		 *
		 * v**-inf is: inf if abs(v) < 1; 1.0 if abs(v) == 1; 0.0 if
		 * abs(v) > 1 (including case v infinite)
		 */
		iv = math.Abs(iv)
		if iv == 1 {
			return floatConst(1), true
		} else if (iw > 0) == (iv > 1) {
			return floatConst(math.Abs(iw)), true /* return inf */
		}
		return floatConst(0), true
	}
	odd := math.Mod(math.Abs(iw), 2) == 1
	if math.IsInf(iv, 0) {
		/* (+-inf)**w is: inf for w positive, 0 for w negative; in
		 * both cases, we need to add the appropriate sign if w is
		 * an odd integer.
		 */
		switch {
		case iw > 0 && odd:
			return floatConst(iv), true
		case iw > 0:
			return floatConst(math.Abs(iv)), true
		case odd:
			return floatConst(math.Copysign(0, iv)), true
		}
		return floatConst(0), true
	}
	if iv == 0 {
		switch {
		case iw < 0: // ZeroDivisionError
			return c, false
		case odd:
			return floatConst(iv), true
		}
		return floatConst(0), true
	}
	negateResult := false
	if iv < 0 {
		if iw != math.Floor(iw) {
			// Negative numbers raised to fractional powers become complex.
			return c, false
		}
		iv = -iv
		negateResult = odd
	}
	ix := 1.0
	if iv != 1 {
		ix = coremath.Pow(iv, iw)
		if math.IsInf(ix, 0) { // OverflowError
			return c, false
		}
	}
	if negateResult {
		ix = -ix
	}
	return floatConst(ix), true
}

func constComplexBinop(left bytecode.Const, op bytecode.Op, right bytecode.Const) (c bytecode.Const, ok bool) {
	finite := func(x float64) bool { return !math.IsInf(x, 0) && !math.IsNaN(x) }
	parts := func(x bytecode.Const) (re, im float64, isComplex, ok bool) {
		if x.Kind == bytecode.ConstComplex {
			return x.Float, x.Imag, true, finite(x.Float) && finite(x.Imag)
		}
		re, ok = constAsDouble(x)
		return re, 0, false, ok && finite(re)
	}
	ar, ai, ac, ok1 := parts(left)
	br, bi, bc, ok2 := parts(right)
	if !ok1 || !ok2 {
		return c, false
	}
	var r, i float64
	switch op {
	case bytecode.OpAdd:
		r, i = ar+br, ai+bi
		if !ac { // _Py_rc_sum
			i = bi
		} else if !bc { // _Py_cr_sum
			i = ai
		}
	case bytecode.OpSubtract:
		r, i = ar-br, ai-bi
		if !ac { // _Py_rc_diff
			i = -bi
		} else if !bc { // _Py_cr_diff
			i = ai
		}
	case bytecode.OpMultiply:
		switch {
		case !ac: // _Py_rc_prod
			r, i = br*ar, bi*ar
		case !bc: // _Py_cr_prod
			r, i = ar*br, ai*br
		default: // _Py_c_prod
			p, q, s, t := float64(ar*br), float64(ai*bi), float64(ar*bi), float64(ai*br)
			r, i = p-q, s+t
		}
	case bytecode.OpTrueDivide:
		switch {
		case br == 0 && bi == 0: // ZeroDivisionError
			return c, false
		case !bc: // _Py_cr_quot
			r, i = ar/br, ai/br
		case math.Abs(br) >= math.Abs(bi):
			ratio := bi / br
			denom := br + bi*ratio
			if ac { // _Py_c_quot
				r, i = (ar+ai*ratio)/denom, (ai-ar*ratio)/denom
			} else { // _Py_rc_quot
				r, i = ar/denom, (-ar*ratio)/denom
			}
		default:
			ratio := br / bi
			denom := br*ratio + bi
			if ac {
				r, i = (ar*ratio+ai)/denom, (ai*ratio-ar)/denom
			} else {
				r, i = (ar*ratio)/denom, (-ar)/denom
			}
		}
	case bytecode.OpPower:
		// complex_pow: c_powi, for a small integer exponent
		if bi != 0 || br != math.Floor(br) || math.Abs(br) > 100 {
			return c, false
		}
		x := bytecode.Const{Kind: bytecode.ConstComplex, Float: ar, Imag: ai}
		p := bytecode.Const{Kind: bytecode.ConstComplex, Float: 1}
		for n, mask := int(math.Abs(br)), 1; n >= mask; mask <<= 1 { // c_powu
			ok = true
			if n&mask != 0 {
				p, ok = constComplexBinop(p, bytecode.OpMultiply, x)
			}
			if ok && n >= mask<<1 {
				x, ok = constComplexBinop(x, bytecode.OpMultiply, x)
			}
			if !ok {
				return c, false
			}
		}
		if br <= 0 {
			p, ok = constComplexBinop(bytecode.Const{Kind: bytecode.ConstComplex, Float: 1}, bytecode.OpTrueDivide, p)
			if !ok {
				return c, false
			}
		}
		if !finite(p.Float) || !finite(p.Imag) { // OverflowError
			return c, false
		}
		return p, true
	default:
		return c, false
	}
	if math.IsNaN(r) || math.IsNaN(i) {
		return c, false
	}
	return bytecode.Const{Kind: bytecode.ConstComplex, Float: r, Imag: i}, true
}

// constGetItem is PyObject_GetItem of a str, bytes or tuple with an int or
// a slice.
func constGetItem(seq, index bytecode.Const) (c bytecode.Const, ok bool) {
	if !isSequenceConst(seq) {
		return c, false
	}
	size := constLen(seq)
	if isIntConst(index) {
		i := bigOfConst(index)
		if i.Sign() < 0 {
			i = new(big.Int).Add(i, big.NewInt(int64(size)))
		}
		if i.Sign() < 0 || i.Cmp(big.NewInt(int64(size))) >= 0 {
			return c, false // IndexError
		}
		n := int(i.Int64())
		switch seq.Kind {
		case bytecode.ConstTuple:
			return seq.Items[n], true
		case bytecode.ConstBytes:
			return bytecode.Const{Kind: bytecode.ConstInt, Int: int64(seq.Str[n])}, true
		}
		return bytecode.Const{Kind: bytecode.ConstStr, Str: codePoints(seq.Str)[n]}, true
	}
	if index.Kind != bytecode.ConstSlice || len(index.Items) != 3 {
		return c, false
	}
	start, step, slicelength, ok := constSliceIndices(index.Items, size)
	if !ok {
		return c, false
	}
	c.Kind = seq.Kind
	switch seq.Kind {
	case bytecode.ConstTuple:
		c.Items = make([]bytecode.Const, slicelength)
		for i := range c.Items {
			c.Items[i] = seq.Items[start+i*step]
		}
	case bytecode.ConstBytes:
		b := make([]byte, slicelength)
		for i := range b {
			b[i] = seq.Str[start+i*step]
		}
		c.Str = string(b)
	default:
		runes := codePoints(seq.Str)
		var b strings.Builder
		for i := range slicelength {
			b.WriteString(runes[start+i*step])
		}
		c.Str = b.String()
	}
	return c, true
}

// codePoints returns the characters of s.
func codePoints(s string) []string {
	var out []string
	for len(s) != 0 {
		_, n := gutf8.DecodeRuneInString(s)
		out = append(out, s[:n])
		s = s[n:]
	}
	return out
}

// constSliceIndices is PySlice_Unpack and PySlice_AdjustIndices of the
// start, stop and step of a slice, for a sequence of length items.
func constSliceIndices(items []bytecode.Const, length int) (start, step, slicelength int, ok bool) {
	// _PyEval_SliceIndex clips an int that is no Py_ssize_t.
	index := func(c bytecode.Const) (int, bool) {
		if !isIntConst(c) {
			return 0, false
		}
		x := bigOfConst(c)
		if x.IsInt64() {
			return int(x.Int64()), true
		}
		if x.Sign() < 0 {
			return math.MinInt, true
		}
		return math.MaxInt, true
	}
	step = 1
	if items[2].Kind != bytecode.ConstNone {
		if step, ok = index(items[2]); !ok || step == 0 {
			return 0, 0, 0, false
		}
		step = max(step, -math.MaxInt)
	}
	lower, upper := 0, length
	if step < 0 {
		lower, upper = -1, length-1
	}
	bound := func(c bytecode.Const, none int) (int, bool) {
		if c.Kind == bytecode.ConstNone {
			return none, true
		}
		i, ok := index(c)
		if i < 0 {
			i = max(i+length, lower)
		}
		return min(i, upper), ok
	}
	first, last := lower, upper
	if step < 0 {
		first, last = upper, lower
	}
	start, ok1 := bound(items[0], first)
	stop, ok2 := bound(items[1], last)
	if !ok1 || !ok2 {
		return 0, 0, 0, false
	}
	if step < 0 {
		if stop < start {
			slicelength = (start-stop-1)/(-step) + 1
		}
	} else if start < stop {
		slicelength = (stop-start-1)/step + 1
	}
	return start, step, slicelength, true
}

// evalConstUnaryop is eval_const_unaryop.
func evalConstUnaryop(operand bytecode.Const, op bytecode.Op) (c bytecode.Const, ok bool) {
	switch op {
	case bytecode.OpNot:
		truth, ok := constTruth(operand)
		return boolConst(!truth), ok
	case bytecode.OpInvert:
		// XXX: This should be removed once the ~bool depreciation expires.
		if operand.Kind != bytecode.ConstInt {
			return c, false
		}
		return intConst(new(big.Int).Not(bigOfConst(operand))), true
	case bytecode.OpNegative:
		switch {
		case isIntConst(operand):
			return intConst(new(big.Int).Neg(bigOfConst(operand))), true
		case operand.Kind == bytecode.ConstFloat:
			return floatConst(-operand.Float), true
		case operand.Kind == bytecode.ConstComplex:
			return bytecode.Const{Kind: bytecode.ConstComplex, Float: -operand.Float, Imag: -operand.Imag}, true
		}
	case bytecode.OpIntrinsic1: // INTRINSIC_UNARY_POSITIVE
		switch {
		case isIntConst(operand):
			return intConst(bigOfConst(operand)), true
		case operand.Kind == bytecode.ConstFloat, operand.Kind == bytecode.ConstComplex:
			return operand, true
		}
	}
	return c, false
}
