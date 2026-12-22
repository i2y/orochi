package aot

import (
	"math"
	"reflect"
	"strings"

	"github.com/i2y/orochi/internal/bytecode"
)

// This file has the rules of the operations on numbers, lists and tuples and
// of the calls: what each accepts, its types and its stops. gen_core.go has
// the emitters.

// The operations of one group, for the ops of a rule.
var (
	constOps  = []bytecode.Op{bytecode.OpLoadConst, bytecode.OpLoadInt, bytecode.OpLoadCommonConstant, bytecode.OpLoadNone}
	unaryOps  = []bytecode.Op{bytecode.OpNegative, bytecode.OpIntrinsic1, bytecode.OpInvert}
	binaryOps = []bytecode.Op{
		bytecode.OpAdd, bytecode.OpSubtract, bytecode.OpMultiply, bytecode.OpTrueDivide,
		bytecode.OpFloorDivide, bytecode.OpRemainder, bytecode.OpPower, bytecode.OpLshift,
		bytecode.OpRshift, bytecode.OpAnd, bytecode.OpOr, bytecode.OpXor,
		bytecode.OpInplaceAdd, bytecode.OpInplaceSubtract, bytecode.OpInplaceMultiply,
		bytecode.OpInplaceTrueDivide, bytecode.OpInplaceFloorDivide, bytecode.OpInplaceRemainder,
		bytecode.OpInplacePower, bytecode.OpInplaceLshift, bytecode.OpInplaceRshift,
		bytecode.OpInplaceAnd, bytecode.OpInplaceOr, bytecode.OpInplaceXor,
	}
	comparisons = []bytecode.Op{bytecode.OpLt, bytecode.OpLe, bytecode.OpGt, bytecode.OpGe, bytecode.OpEq, bytecode.OpNe}
)

func ops(list ...bytecode.Op) []bytecode.Op { return list }

var coreRules = []rule{
	{ops(bytecode.OpNop), inferNop, emitNop},
	{ops(bytecode.OpMove), inferMove, emitMove},
	{constOps, inferConst, emitConst},
	{ops(bytecode.OpLoadNull), inferLoadNull, emitNop},
	{ops(bytecode.OpCheckFast), inferCheckFast, emitCheckFast},
	{ops(bytecode.OpLoadGlobal), inferLoadGlobal, emitLoadGlobal},
	{ops(bytecode.OpLoadName), inferLoadName, nil},
	{ops(bytecode.OpLoadAttr), inferLoadAttr, nil},
	{ops(bytecode.OpLoadMethod), inferLoadMethod, emitLoadMethod},
	{unaryOps, inferUnary, emitUnary},
	{ops(bytecode.OpNot), inferNot, emitNot},
	{binaryOps, inferBinary, emitBinary},
	{comparisons, inferCompare, emitCompare},
	{ops(bytecode.OpIs, bytecode.OpIsNot), inferIs, emitIs},
	{ops(bytecode.OpJump), inferJump, emitJump},
	{ops(bytecode.OpJumpBackward), inferJumpBackward, emitJumpBackward},
	{ops(bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse), inferJumpIf, emitJumpIf},
	{ops(bytecode.OpJumpIfNone, bytecode.OpJumpIfNotNone), inferJumpIfNone, emitJumpIfNone},
	{ops(bytecode.OpGetIter), inferGetIter, emitGetIter},
	{ops(bytecode.OpForIter), inferForIter, emitForIter},
	{ops(bytecode.OpGetItem), inferGetItem, emitGetItem},
	{ops(bytecode.OpStoreItem), inferStoreItem, emitStoreItem},
	{ops(bytecode.OpUnpackSequence), inferUnpack, emitUnpack},
	{ops(bytecode.OpBuildTuple, bytecode.OpBuildList), inferBuild, emitBuild},
	{ops(bytecode.OpCall), inferCallFunc, emitCallFunc},
	{ops(bytecode.OpCall), inferCallMath, emitCallMath},
	{ops(bytecode.OpCall), inferCallBuiltin, emitCallBuiltin},
	{ops(bytecode.OpReturn), inferReturn, emitReturn},
}

func inferNop(st *state, pc int, in bytecode.Instr) (opInfo, bool) { return opInfo{}, true }

func inferMove(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	info := opInfo{Writes: []regType{{in.A, st.typ(in.B)}}}
	if v := st.in[in.B]; v.unbound {
		info.MayNull = []int32{in.A}
		if v.typ.Kind == KindNever {
			info.Writes[0].Type = Type{}
		}
	}
	return info, true
}

func inferConst(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	c, ok := loadedConst(st.a.co, in)
	if !ok {
		return st.refuse(ReasonUnsupportedOp, "assert or a builtin constant (%s)", in.Op)
	}
	switch c.Kind {
	case bytecode.ConstInt:
		info := opInfo{Writes: []regType{{in.A, TypeInt}}}
		if c.Big == nil {
			return info, true
		}
		if node := st.a.cand.def.node; node != nil && !hasIntLiteral(reflect.ValueOf(node), c.Big) {
			// The result of an operation of constants that the compiler
			// folded. The compiled code always stops here, as the operation
			// would. The code after it is typed as if it went on, so that the
			// function and its callers have their types.
			info.Stops = []StopKind{StopIntOverflow}
			return info, true
		}
	case bytecode.ConstFloat:
		return opInfo{Writes: []regType{{in.A, TypeFloat}}}, true
	case bytecode.ConstBool:
		return opInfo{Writes: []regType{{in.A, TypeBool}}}, true
	case bytecode.ConstNone:
		return opInfo{Writes: []regType{{in.A, TypeNone}}}, true
	case bytecode.ConstStr, bytecode.ConstBytes:
		return st.refuse(ReasonString, "the constant %s", constText(c))
	case bytecode.ConstTuple, bytecode.ConstFrozenset:
		return st.refuse(ReasonContainer, "the constant %s", constText(c))
	}
	return st.refuse(ReasonConst, "the constant %s is not an int in int64, a float, a bool or None", constText(c))
}

func inferLoadNull(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	if st.isLocal(in.A) {
		st.not(ReasonUnsupportedOp, "clears %s (an inlined comprehension)", st.a.regName(in.A))
		return opInfo{Writes: []regType{{in.A, Type{}}}, MayNull: []int32{in.A}}, true
	}
	return opInfo{Writes: []regType{{in.A, Type{Kind: KindNull}}}}, true
}

func inferCheckFast(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	if !st.isLocal(in.A) {
		return st.refuse(ReasonUnsupportedOp, "CheckFast of a temporary")
	}
	v := st.in[in.A]
	if !v.unbound {
		if _, ok := st.data(in.A); !ok {
			return opInfo{}, false
		}
		return opInfo{}, true
	}
	if v.typ.Kind == KindNever {
		// Unbound on every path: the compiled code always stops here.
		return opInfo{Stops: []StopKind{StopUnbound}, NoNext: true}, true
	}
	v.unbound = false
	if t, ok := v.single(); !ok || !t.Kind.IsData() {
		return st.refuse(ReasonMixedLocal, "%s holds %s where it is read", st.a.regName(in.A), st.in[in.A].describe())
	}
	return opInfo{Stops: []StopKind{StopUnbound}, NextIs: []regType{{in.A, v.typ}}}, true
}

func inferLoadGlobal(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	t, g, err := st.a.mod.resolve(st.a, pc, st.name(in.B))
	if err != nil {
		return st.refuseFor(err)
	}
	return opInfo{Writes: []regType{{in.A, t}}, Stops: []StopKind{StopGlobal}, Global: g}, true
}

// inferLoadName is inferLoadGlobal for the code of the module, whose locals
// are the globals.
func inferLoadName(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	if st.a.co != st.a.mod.code {
		return st.refuse(ReasonUnsupportedOp, "a name of a class body")
	}
	return inferLoadGlobal(st, pc, in)
}

// inferLoadAttr accepts nothing: it says why the attribute is not accepted.
func inferLoadAttr(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	attr := st.name(in.C)
	if owner, ok := st.in[in.B].single(); ok && owner.Kind == KindModule {
		return st.refuse(ReasonAttribute, "%s.%s is a nested module attribute: a.b.f(...) without an alias is not accepted; use import a.b as G and call G.f(...)", owner.Name, attr)
	}
	return st.refuse(ReasonAttribute, "an attribute")
}

// attrLoad is the attribute that a LoadMethod of math or of a module of the
// program loads: opInfo.Data.
type attrLoad struct {
	name  string
	owner string   // the key of the module of the program; empty for math
	ref   *funcRef // the module's function
}

func inferLoadMethod(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	a := st.a
	owner := st.typ(in.B)
	attr := st.name(in.C)
	if st.isLocal(in.A) || st.isLocal(in.A+1) {
		return st.refuse(ReasonUnsupportedOp, "LoadMethod into a local")
	}
	load := &attrLoad{name: attr}
	var t Type
	var stop StopKind
	switch owner.Kind {
	case KindMathModule:
		if mathFuncs[attr] == nil {
			return st.refuse(ReasonMathAttr, "math.%s is not an accepted function of math", attr)
		}
		t, stop = Type{Kind: KindMathFunc, Name: attr}, StopMathAttr
	case KindModule:
		mref := a.mod.moduleRefs[owner.Name]
		if mref == nil || mref.file == nil || mref.file.unit == nil {
			return st.refuse(ReasonModuleAttr, "%s.%s does not resolve to a function of a module of the program", owner.Name, attr)
		}
		ref, state := a.mod.prog.functionExport(mref.file, attr, map[string]bool{})
		if state != exportFunc {
			return st.refuse(ReasonModuleAttr, "%s.%s is not an accepted function of the module", owner.Name, attr)
		}
		if ref.cand == nil {
			return st.refuseFor(rejectCallee(a, pc, ref))
		}
		a.mod.funcRefs[ref.key] = ref
		t, stop = Type{Kind: KindFunc, Name: ref.key}, StopModuleAttr
		load.owner, load.ref = mref.key, ref
	default:
		return st.refuse(ReasonAttribute, "a method call on %s (.%s)", owner, attr)
	}
	return opInfo{Writes: []regType{{in.A, t}, {in.A + 1, Type{Kind: KindNull}}}, Stops: []StopKind{stop}, Data: load}, true
}

func inferUnary(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	t, ok := st.data(in.B)
	if !ok {
		return opInfo{}, false
	}
	var r Type
	var stops []StopKind
	switch {
	case in.Op == bytecode.OpInvert && t.Kind == KindInt:
		r = TypeInt
	case in.Op == bytecode.OpInvert && t.Kind == KindBool:
		return st.refuse(ReasonOperandTypes, "~ of a bool, which is deprecated and warns")
	case in.Op == bytecode.OpInvert:
		return st.refuseTypes(ReasonOperandTypes, []int32{in.B}, "~ of %s", t)
	case t.Kind == KindFloat:
		r = TypeFloat
	case t.Kind == KindInt:
		r = TypeInt
		if in.Op == bytecode.OpNegative {
			stops = []StopKind{StopIntOverflow}
		}
	case t.Kind == KindBool:
		r = TypeInt
	default:
		return st.refuseTypes(ReasonOperandTypes, []int32{in.B}, "a unary operation on %s", t)
	}
	return opInfo{Writes: []regType{{in.A, r}}, Stops: stops}, true
}

func inferNot(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	if _, ok := st.scalar(in.B); !ok {
		return opInfo{}, false
	}
	return opInfo{Writes: []regType{{in.A, TypeBool}}}, true
}

func isNum(k Kind) bool { return k == KindInt || k == KindFloat || k == KindBool }

// inplaceBase maps each accepted in-place operation to its binary one.
var inplaceBase = map[bytecode.Op]bytecode.Op{
	bytecode.OpInplaceAdd:         bytecode.OpAdd,
	bytecode.OpInplaceSubtract:    bytecode.OpSubtract,
	bytecode.OpInplaceMultiply:    bytecode.OpMultiply,
	bytecode.OpInplaceTrueDivide:  bytecode.OpTrueDivide,
	bytecode.OpInplaceFloorDivide: bytecode.OpFloorDivide,
	bytecode.OpInplaceRemainder:   bytecode.OpRemainder,
	bytecode.OpInplacePower:       bytecode.OpPower,
	bytecode.OpInplaceLshift:      bytecode.OpLshift,
	bytecode.OpInplaceRshift:      bytecode.OpRshift,
	bytecode.OpInplaceAnd:         bytecode.OpAnd,
	bytecode.OpInplaceOr:          bytecode.OpOr,
	bytecode.OpInplaceXor:         bytecode.OpXor,
}

// binaryBase returns the binary operation of an in-place one, and any other
// operation itself.
func binaryBase(op bytecode.Op) bytecode.Op {
	if b, ok := inplaceBase[op]; ok {
		return b
	}
	return op
}

// binaryType returns the type of l op r with Python's semantics, and the
// stop conditions of the compiled path.
func binaryType(op bytecode.Op, l, r Kind) (Kind, []StopKind, bool) {
	if !isNum(l) || !isNum(r) {
		return 0, nil, false
	}
	float := l == KindFloat || r == KindFloat
	switch binaryBase(op) {
	case bytecode.OpAdd, bytecode.OpSubtract, bytecode.OpMultiply:
		if float {
			return KindFloat, nil, true
		}
		return KindInt, []StopKind{StopIntOverflow}, true
	case bytecode.OpTrueDivide:
		if float {
			return KindFloat, []StopKind{StopZeroDivisor}, true
		}
		return KindFloat, []StopKind{StopZeroDivisor, StopWideDivide}, true
	case bytecode.OpFloorDivide:
		if float {
			return KindFloat, []StopKind{StopZeroDivisor}, true
		}
		return KindInt, []StopKind{StopZeroDivisor, StopIntOverflow}, true
	case bytecode.OpRemainder:
		if float {
			return KindFloat, []StopKind{StopZeroDivisor}, true
		}
		return KindInt, []StopKind{StopZeroDivisor}, true
	case bytecode.OpPower:
		if float {
			return KindFloat, []StopKind{StopFloatPow}, true
		}
		return KindInt, []StopKind{StopNegativeExponent, StopIntOverflow}, true
	case bytecode.OpLshift:
		if float {
			return 0, nil, false
		}
		return KindInt, []StopKind{StopNegativeShift, StopIntOverflow}, true
	case bytecode.OpRshift:
		if float {
			return 0, nil, false
		}
		return KindInt, []StopKind{StopNegativeShift}, true
	case bytecode.OpAnd, bytecode.OpOr, bytecode.OpXor:
		if float {
			return 0, nil, false
		}
		if l == KindBool && r == KindBool {
			return KindBool, nil, true
		}
		return KindInt, nil, true
	}
	return 0, nil, false
}

func inferBinary(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	l, ok := st.data(in.B)
	if !ok {
		return opInfo{}, false
	}
	r, ok := st.data(in.C)
	if !ok {
		return opInfo{}, false
	}
	k, stops, ok := binaryType(in.Op, l.Kind, r.Kind)
	if !ok {
		return st.refuseTypes(ReasonOperandTypes, []int32{in.B, in.C}, "%s of %s and %s", in.Op, l, r)
	}
	if st.testsNaN(in, l.Kind, r.Kind) {
		// Where the generated code tests it: before float_pow, after the
		// zero divisor of the others.
		if binaryBase(in.Op) == bytecode.OpPower {
			stops = append([]StopKind{StopNaN}, stops...)
		} else {
			stops = append(append([]StopKind(nil), stops...), StopNaN)
		}
	}
	return opInfo{Writes: []regType{{in.A, Type{Kind: k}}}, Stops: stops}, true
}

// testsNaN reports whether the compiled code of the arithmetic in, of operands
// of the kinds l and r, has a StopNaN.
func (st *state) testsNaN(in bytecode.Instr, l, r Kind) bool {
	if l != KindFloat && r != KindFloat {
		return false
	}
	switch binaryBase(in.Op) {
	case bytecode.OpMultiply, bytecode.OpTrueDivide:
		return !st.plainFactor(in.B) && !st.plainFactor(in.C)
	}
	return l == KindFloat && r == KindFloat && in.B != in.C
}

// plainFactor reports whether register r holds a constant whose product with
// a float is a NaN only when that is one, and the one that the interpreter's
// multiplication gives: not 1 and -1, of which Go makes no multiplication
// (StopNaN), not 0 and no infinity, whose product with the other is a NaN too.
func (st *state) plainFactor(r int32) bool {
	if st.a.isLocal(r) {
		return false // the instruction that wrote it may be far away
	}
	c, ok := st.constant(r)
	if !ok {
		return false
	}
	x := c.Float
	switch c.Kind {
	case bytecode.ConstFloat:
	case bytecode.ConstInt:
		if c.Big != nil {
			return false
		}
		x = float64(c.Int)
	default:
		return false
	}
	x = math.Abs(x)
	return x != 0 && x != 1 && x <= math.MaxFloat64
}

// operands returns the types of the operands B and C of a comparison.
func (st *state) operands(in bytecode.Instr) (l, r Type, ok bool) {
	if l, ok = st.data(in.B); ok {
		r, ok = st.data(in.C)
	}
	return l, r, ok
}

func inferCompare(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	l, r, ok := st.operands(in)
	if !ok {
		return opInfo{}, false
	}
	if in.Op == bytecode.OpEq || in.Op == bytecode.OpNe {
		// Not of a list or a tuple, whose comparison compares items.
		ok = l.Kind.IsScalar() && r.Kind.IsScalar()
	} else {
		ok = isNum(l.Kind) && isNum(r.Kind)
	}
	if !ok {
		return st.refuseTypes(ReasonOperandTypes, []int32{in.B, in.C}, "%s of %s and %s", in.Op, l, r)
	}
	info := opInfo{Writes: []regType{{in.A, TypeBool}}}
	if compareCountsRecursion(l.Kind, r.Kind) {
		info.Stops = []StopKind{StopCRecursion}
	}
	return info, true
}

// compareCountsRecursion reports whether the interpreter's comparison of
// operands of the kinds l and r may count the C recursion
// (StopCRecursion): a bool or None operand (PyObject_RichCompare), or an
// int and a float (float_richcompare, which compares two ints for operands
// of one exponent). Two ints or two floats compare in COMPARE_OP's own
// paths, which count nothing.
func compareCountsRecursion(l, r Kind) bool {
	switch {
	case l == KindNone || r == KindNone, l == KindBool || r == KindBool:
		return true
	case l != r:
		return true
	}
	return false
}

// inferIs accepts identities that do not depend on how values are
// represented (None is a singleton, and so are True and False), and those of
// objects of unknown type, which the interpreter's own test decides.
func inferIs(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	l, r, ok := st.operands(in)
	if !ok {
		return opInfo{}, false
	}
	if l.Kind != KindNone && r.Kind != KindNone && (l.Kind != KindBool || r.Kind != KindBool) && !l.Kind.IsAny() && !r.Kind.IsAny() {
		return st.refuse(ReasonOperandTypes, "%s of %s and %s", in.Op, l, r)
	}
	return opInfo{Writes: []regType{{in.A, TypeBool}}}, true
}

func inferJump(st *state, pc int, in bytecode.Instr) (opInfo, bool) { return opInfo{}, true }

func inferJumpBackward(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	return opInfo{Stops: []StopKind{StopPendingLocals, StopPendingBreaker}}, true
}

// inferJumpIf accepts no list or tuple, whose truth is its length's.
func inferJumpIf(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	t, ok := st.scalar(in.A)
	if t.Kind == KindNone {
		// None is false.
		return jumps(in.Op == bytecode.OpJumpIfFalse), ok
	}
	return opInfo{}, ok
}

func inferJumpIfNone(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	t, ok := st.data(in.A)
	if t.Kind.IsAny() {
		return opInfo{}, ok
	}
	return jumps((t.Kind == KindNone) == (in.Op == bytecode.OpJumpIfNone)), ok
}

// jumps is the opInfo of a conditional jump that the types decide.
func jumps(taken bool) opInfo { return opInfo{NoNext: taken, NoJump: !taken} }

func inferGetIter(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	t := st.typ(in.B)
	switch t.Kind {
	case KindRange:
		return opInfo{Writes: []regType{{in.A, Type{Kind: KindRangeIter}}}, Stops: []StopKind{StopLongRange}}, true
	case KindList:
		// list_iter, which neither fails nor counts the recursion.
		return opInfo{Writes: []regType{{in.A, typeOf(KindListIter, t.Elem, nil)}}}, true
	case KindTuple:
		return opInfo{Writes: []regType{{in.A, typeOf(KindTupleIter, t.Elem, nil)}}}, true
	}
	return st.refuseTypes(ReasonUnsupportedOp, []int32{in.B}, "iteration over %s (only for ... in range(...), a list or a tuple)", t)
}

func inferForIter(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	t := st.typ(in.B)
	// Exhaustion jumps to C without writing A.
	switch t.Kind {
	case KindRangeIter:
		return opInfo{Next: []regType{{in.A, TypeInt}}}, true
	case KindListIter, KindTupleIter:
		if !t.Elem.Kind.IsItem() {
			return st.refuse(ReasonContainer, "iteration over %s (only over int, float or bool items)", t)
		}
		return opInfo{Next: []regType{{in.A, *t.Elem}}, Stops: []StopKind{StopItemType}}, true
	}
	return st.refuse(ReasonUnsupportedOp, "iteration over %s (only for ... in range(...), a list or a tuple)", t)
}

func inferGetItem(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	seq := st.typ(in.B)
	if seq.Kind != KindList && seq.Kind != KindTuple {
		return st.refuseTypes(ReasonContainer, []int32{in.B}, "a subscript of %s (only of a list or a tuple)", seq)
	}
	index := st.typ(in.C)
	if index.Kind != KindInt {
		return st.refuseTypes(ReasonContainer, []int32{in.C}, "a subscript of %s by %s (only by an int)", seq, index)
	}
	if !seq.Elem.Kind.IsItem() {
		return st.refuse(ReasonContainer, "a subscript of %s (only of int, float or bool items)", seq)
	}
	return opInfo{Writes: []regType{{in.A, *seq.Elem}}, Stops: []StopKind{StopIndex, StopItemType}}, true
}

func inferStoreItem(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	seq := st.typ(in.A)
	if seq.Kind != KindList {
		return st.refuseTypes(ReasonContainer, []int32{in.A}, "an item assignment of %s (only of a list)", seq)
	}
	index := st.typ(in.B)
	if index.Kind != KindInt {
		return st.refuseTypes(ReasonContainer, []int32{in.B}, "an item assignment of %s by %s (only by an int)", seq, index)
	}
	if _, ok := st.data(in.C); !ok {
		return opInfo{}, false
	}
	return opInfo{Stops: []StopKind{StopIndex}}, true
}

func inferUnpack(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	seq := st.typ(in.B)
	if seq.Kind != KindList && seq.Kind != KindTuple {
		return st.refuseTypes(ReasonContainer, []int32{in.B}, "unpacking of %s (only of a list or a tuple)", seq)
	}
	if !seq.Elem.Kind.IsItem() {
		return st.refuse(ReasonContainer, "unpacking of %s (only of int, float or bool items)", seq)
	}
	info := opInfo{Stops: []StopKind{StopUnpackLength}}
	for i := int32(0); i < in.C; i++ {
		info.Writes = append(info.Writes, regType{in.A + i, *seq.Elem})
	}
	if in.C > 0 {
		info.Stops = append(info.Stops, StopItemType)
	}
	return info, true
}

func inferBuild(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	what, kind := "a tuple", KindTuple
	if in.Op == bytecode.OpBuildList {
		what, kind = "a list display", KindList
	}
	if in.C <= 0 {
		return st.refuse(ReasonContainer, "an empty %s (%s)", strings.TrimPrefix(what, "a "), in.Op)
	}
	var elem Type
	for i := int32(0); i < in.C; i++ {
		t, ok := st.data(in.B + i)
		switch {
		case !ok:
			return opInfo{}, false
		case !t.Kind.IsItem():
			return st.refuse(ReasonContainer, "%s of %s (only of int, float or bool items)", what, t)
		case i > 0 && !t.Equal(elem):
			return st.refuse(ReasonContainer, "%s of %s and %s (only of items of one type)", what, elem, t)
		}
		elem = t
	}
	return opInfo{Writes: []regType{{in.A, typeOf(kind, &elem, nil)}}}, true
}

func inferReturn(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	_, ok := st.data(in.A)
	return opInfo{}, ok
}

// callInfo is the opInfo of the Call in, whose target is call and whose
// stops are stops.
func callInfo(in bytecode.Instr, call *Call, stops []StopKind) opInfo {
	compiled := call.Kind == CallFunc || call.Kind == CallNew || call.Kind == CallMethod
	info := opInfo{Call: call, Stops: stops, Flushes: compiled}
	if !compiled {
		// CALL's check of pending work after the C function returned, whose
		// work the compiled code does.
		info.Stops = append(append([]StopKind(nil), stops...), StopPendingLocals, StopPendingBreaker)
	}
	if call.Result.Kind == KindNever {
		// The callee's compiled code never returns: on the compiled path
		// nothing follows the call (a normal return is a StopCallResult).
		info.NoNext = true
	} else {
		info.Writes = []regType{{in.A, call.Result}}
	}
	return info
}

// inferCallFunc is the rule of the call of an accepted function.
func inferCallFunc(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	if st.typ(in.B).Kind != KindFunc {
		return opInfo{}, false
	}
	callee, args, ok := st.call(in)
	if !ok {
		return opInfo{}, false
	}
	ref, ok := st.callee(callee)
	if !ok {
		return opInfo{}, false
	}
	return st.callFunc(in, callee.Name, ref, args, nil)
}

// passes reports whether an argument of type arg can be given to a parameter
// of type p: of its kind, for the callee checks the items of a list or a
// tuple that it reads, or any data where the parameter can be any object.
func passes(arg, p Type) bool {
	return arg.Kind == p.Kind || p.Kind.IsAny() && arg.Kind.IsData()
}

// inferCallMath is the rule of the call of a function of math.
func inferCallMath(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	if st.typ(in.B).Kind != KindMathFunc {
		return opInfo{}, false
	}
	callee, args, ok := st.call(in)
	if !ok {
		return opInfo{}, false
	}
	mf := mathFuncs[callee.Name]
	if len(args) != mf.NArgs {
		return st.refuse(ReasonMathAttr, "math.%s with %d arguments; accepted with %d", callee.Name, len(args), mf.NArgs)
	}
	for _, t := range args {
		if !isNum(t.Kind) {
			return st.refuse(ReasonOperandTypes, "math.%s of %s", callee.Name, t)
		}
	}
	// The cache hit and the C recursion of the call (and of int.__floor__
	// and int.__ceil__), then the function's own stop.
	stops := []StopKind{StopCallCache, StopCRecursion}
	switch {
	case mf.Stop == StopIntConversion:
		if args[0].Kind == KindFloat {
			stops = append(stops, StopIntConversion)
		}
	case mf.Stop != 0:
		stops = append(stops, mf.Stop)
	}
	return callInfo(in, &Call{Kind: CallMath, Name: callee.Name, Args: args, Result: Type{Kind: mf.Result}}, stops), true
}

// inferCallBuiltin is the rule of the call of a builtin, and the last one of
// a Call: it refuses the callees that no rule compiles.
func inferCallBuiltin(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	callee, args, ok := st.call(in)
	if !ok {
		return opInfo{}, false
	}
	if callee.Kind != KindBuiltin {
		return st.refuse(ReasonCallShape, "a call of %s", callee)
	}
	result, stops, ok := builtinType(callee.Name, args)
	if !ok {
		return st.refuse(ReasonBuiltinCall, "%s is not an accepted call of the builtin", callText(callee.Name, args))
	}
	return callInfo(in, &Call{Kind: CallBuiltin, Name: callee.Name, Args: args, Result: result}, stops), true
}

// builtinType returns the type of the call of the builtin name with
// arguments of the types args, and its stops.
func builtinType(name string, args []Type) (Type, []StopKind, bool) {
	switch name {
	case "abs":
		if len(args) != 1 {
			break
		}
		// abs is METH_O: its cache hit counts the C recursion.
		switch args[0].Kind {
		case KindInt:
			return TypeInt, []StopKind{StopCallCache, StopCRecursion, StopIntOverflow}, true
		case KindBool:
			return TypeInt, []StopKind{StopCallCache, StopCRecursion}, true
		case KindFloat:
			return TypeFloat, []StopKind{StopCallCache, StopCRecursion}, true
		}
	case "min", "max":
		if len(args) != 2 || !args[0].Equal(args[1]) || !isNum(args[0].Kind) {
			break
		}
		// min_max compares the arguments with PyObject_RichCompareBool.
		return args[0], []StopKind{StopCallCache, StopCRecursion}, true
	case "int":
		if len(args) != 1 {
			break
		}
		switch args[0].Kind {
		case KindInt, KindBool:
			return TypeInt, nil, true
		case KindFloat:
			return TypeInt, []StopKind{StopIntConversion}, true
		}
	case "float":
		if len(args) == 1 && isNum(args[0].Kind) {
			return TypeFloat, nil, true
		}
	case "bool":
		if len(args) == 1 && args[0].Kind.IsScalar() {
			return TypeBool, nil, true
		}
	case "len":
		// CALL_LEN's hit, which counts no recursion, or the first run of
		// the Call, whose generic call of builtin_len counts it once.
		if len(args) == 1 && (args[0].Kind == KindList || args[0].Kind == KindTuple) {
			return TypeInt, []StopKind{StopCallCache, StopCRecursion}, true
		}
	case "range":
		if len(args) < 1 || len(args) > 3 {
			break
		}
		for _, t := range args {
			if t.Kind != KindInt {
				return Type{}, nil, false
			}
		}
		if len(args) == 3 {
			return Type{Kind: KindRange}, []StopKind{StopRangeZeroStep}, true
		}
		return Type{Kind: KindRange}, nil, true
	}
	return Type{}, nil, false
}
