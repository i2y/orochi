package aot

import (
	"fmt"
	"slices"
	"strings"

	"github.com/i2y/orochi/internal/bytecode"
)

// This file has the operations on values of which nothing is known, or that
// can be None, where a number is expected: a parameter that no call of the
// program gives a type, an item of a list that comes from elsewhere.
//
// All of them are typed operations. A number is one Value of two words, so the
// functions of the runtime that look at the types of the operands themselves
// cost little (aotrt/quick.go). They run no Python code. Where an operand is
// something that they do not know, compiled code stops before the instruction
// (StopOperand), and the interpreter does it.
//
// Where one operand is a float, the result is a float, for an int as the other
// operand too. That one is an int says less: a float is as likely as an int in
// x * 2, so the result is any object again.

var anyRules = []rule{
	{binaryOps, inferExpected, emitExpected},
	{ops(bytecode.OpNegative, bytecode.OpLt, bytecode.OpLe, bytecode.OpGt, bytecode.OpGe, bytecode.OpIn, bytecode.OpNotIn), inferExpected, emitExpected},
	{ops(bytecode.OpGetItem, bytecode.OpStoreItem, bytecode.OpDeleteItem, bytecode.OpBinarySlice, bytecode.OpStoreSlice), inferExpected, emitExpected},
	{ops(bytecode.OpGetIter, bytecode.OpUnpackSequence, bytecode.OpListExtend, bytecode.OpSetUpdate, bytecode.OpDictUpdate), inferExpected, emitExpected},
	{ops(bytecode.OpLoadMethod, bytecode.OpCall), inferExpected, emitExpected},
	{binaryOps, inferAnyBinary, emitAnyBinary},
	{comparisons, inferAnyCompare, emitAnyCompare},
	{ops(bytecode.OpNegative), inferAnyNegative, emitAnyNegative},
	{ops(bytecode.OpNot), inferAnyNot, emitAnyNot},
	{ops(bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse), inferAnyJump, emitAnyJump},
	{ops(bytecode.OpCall), inferAnyBuiltin, emitAnyBuiltin},
	{ops(bytecode.OpGetItem), inferAnyItem, emitAnyItem},
	{ops(bytecode.OpStoreItem), inferAnyStore, emitAnyStore},
	{ops(bytecode.OpIn, bytecode.OpNotIn), inferAnyIn, emitAnyIn},
	{ops(bytecode.OpUnpackSequence), inferAnyUnpack, emitAnyUnpack},
}

// expectation is the type that is expected of the value in a register that can
// hold any object. exact says that it has to be of the type itself: otherwise
// an int is as good as the float that equals it.
type expectation struct {
	reg   int32
	typ   Type
	exact bool
}

// expected is an instruction that another rule compiles where the registers
// regs hold what is expected in them: opInfo.Data.
type expected struct {
	regs []expectation
	rule *rule
	data any  // of that rule
	room bool // the interpreter counts the recursion for an int
}

// isSequence reports whether t is a sequence whose indexes are ints.
func (t Type) isSequence() bool {
	switch t.Kind {
	case KindList, KindTuple, KindStr, KindBytes, KindByteArray:
		return true
	}
	return false
}

// notNone are the builtins that raise for None as an argument.
var notNone = map[string]bool{
	"abs": true, "all": true, "any": true, "chr": true, "divmod": true, "enumerate": true, "float": true, "int": true, "len": true, "list": true,
	"max": true, "min": true, "ord": true, "range": true, "reversed": true, "set": true, "sorted": true, "sum": true, "tuple": true, "zip": true,
}

// expectations returns what the instruction in expects in its registers. A
// value that can be None is of the other type where None raises. Of a value
// that can be any object, it is the number that the other operand of a float,
// an operand of an operation on bits, an argument of a function of math or of
// range, an index and a number of repetitions are, and the str that is added to
// another or looked for in one.
func (st *state) expectations(in bytecode.Instr) []expectation {
	var regs []expectation
	// some expects no None in r, and returns the type of the register then.
	some := func(r int32) Type {
		t := st.typ(r)
		if t.Kind == KindOptional && layouts[t.Elem.Kind].as != "" {
			t = *t.Elem
			regs = append(regs, expectation{r, t, true})
		}
		return t
	}
	// expect expects no None in r, and the type object where it can hold any.
	expect := func(r int32, object Type) {
		if t := some(r); t.Kind == KindObject && object.Kind != KindNever {
			regs = append(regs, expectation{r, object, object.Kind != KindFloat})
		}
	}
	switch op := binaryBase(in.Op); op {
	case bytecode.OpGetItem:
		if some(in.B).isSequence() {
			expect(in.C, TypeInt)
		}
	case bytecode.OpStoreItem, bytecode.OpDeleteItem:
		if some(in.A).isSequence() {
			expect(in.B, TypeInt)
		}
	case bytecode.OpNegative, bytecode.OpBinarySlice, bytecode.OpGetIter, bytecode.OpUnpackSequence, bytecode.OpLoadMethod,
		bytecode.OpListExtend, bytecode.OpSetUpdate, bytecode.OpDictUpdate:
		some(in.B)
	case bytecode.OpStoreSlice:
		some(in.A)
	case bytecode.OpIn, bytecode.OpNotIn:
		if some(in.C).Kind == KindStr {
			expect(in.B, TypeStr)
		}
	case bytecode.OpCall:
		var object Type
		switch callee := st.typ(in.B); {
		case callee.Kind == KindMathFunc:
			object = TypeFloat
		case callee.Kind != KindBuiltin || !notNone[callee.Name]:
			return nil
		case callee.Name == "range" || callee.Name == "chr":
			object = TypeInt
		}
		for i := range in.C {
			expect(in.B+2+i, object)
		}
	case bytecode.OpLshift, bytecode.OpRshift, bytecode.OpAnd, bytecode.OpOr, bytecode.OpXor:
		// Sets have &, | and ^ too. In a loop, which would stop there in each
		// turn, two objects of which nothing is known stay that.
		if shift := op == bytecode.OpLshift || op == bytecode.OpRshift; !shift && st.a.ofLoops &&
			st.typ(in.B).Kind == KindObject && st.typ(in.C).Kind == KindObject {
			return nil
		}
		if _, long := st.longResult(in); long {
			return nil // it needs no int64s
		}
		expect(in.B, TypeInt)
		expect(in.C, TypeInt)
	default:
		// Arithmetic, and the comparisons that None does not have.
		l := some(in.B)
		if op == bytecode.OpRemainder && (l.Kind == KindStr || l.Kind == KindBytes) {
			break // a format, which has one for None
		}
		r := some(in.C)
		var object Type
		switch repeats := l.isSequence() || r.isSequence(); {
		case slices.Contains(comparisons, op):
		case l.Kind == KindFloat || r.Kind == KindFloat:
			object = TypeFloat
		case repeats && op == bytecode.OpMultiply:
			object = TypeInt
		case op == bytecode.OpAdd && (l.Kind == KindStr || r.Kind == KindStr):
			object = TypeStr
		}
		if object.Kind != KindNever && l.Kind == KindObject {
			regs = append(regs, expectation{in.B, object, object.Kind != KindFloat})
		}
		if object.Kind != KindNever && r.Kind == KindObject {
			regs = append(regs, expectation{in.C, object, object.Kind != KindFloat})
		}
	}
	return regs
}

// inferExpected accepts an instruction that another rule compiles for what is
// expected in its registers.
func inferExpected(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	if st.expected {
		return opInfo{}, false // by itself
	}
	regs := st.expectations(in)
	if len(regs) == 0 {
		return opInfo{}, false
	}
	with := &st.a.space.expect
	*with = state{a: st.a, pc: pc, in: st.in, expected: true}
	var saved [4]aval
	was := saved[:0]
	for _, x := range regs {
		was = append(was, st.in[x.reg])
		st.in[x.reg] = avalOf(x.typ)
	}
	defer func() {
		for i := len(regs) - 1; i >= 0; i-- {
			st.in[regs[i].reg] = was[i]
		}
	}()
	for _, r := range rulesOf[in.Op] {
		info, ok := r.infer(with, pc, in)
		if !ok {
			continue
		}
		x := &expected{regs: regs, rule: r, data: info.Data}
		stops := []StopKind{StopOperand}
		if c := info.Call; c != nil && (c.Name == "floor" || c.Name == "ceil") {
			x.room = true
			stops = append(stops, StopCRecursion)
		}
		for _, k := range info.Stops {
			if !slices.Contains(stops, k) {
				stops = append(stops, k)
			}
		}
		info.Data, info.Stops = x, stops
		if st.mixed == nil {
			st.mixed = with.mixed
		}
		return info, true
	}
	return opInfo{}, false
}

// operand is a value that the code of an instruction has in a variable of its
// own, and not in that of the register (funcGen.expects).
type operand struct {
	typ  Type
	expr string
}

// emitExpected writes the tests of what is expected, and the instruction with
// that.
func emitExpected(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	x := info.Data.(*expected)
	expects := map[int]operand{}
	for _, n := range x.regs {
		as := "AsNumber"
		if n.exact {
			as = layouts[n.typ.Kind].as
		}
		v := fg.temp(goType(n.typ.Kind))
		fg.line("%s, %s = aotrt.%s(%s)", v, fg.scratch("ok"), as, fg.box(pc, int(n.reg)))
		fg.stopIf(StopOperand, "!ok", pc)
		expects[int(n.reg)] = operand{n.typ, v}
	}
	if x.room {
		fg.compareRoom(pc)
	}
	info.Data = x.data
	fg.expects, fg.expectsAt = expects, pc
	err := x.rule.emit(fg, pc, in, info)
	fg.expects = nil
	return err
}

// inferAnyBinary accepts the other operations on two numbers of which one can
// be any object.
func inferAnyBinary(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	l, r := st.typ(in.B).Kind, st.typ(in.C).Kind
	if l != KindObject && r != KindObject || l != KindObject && l != KindInt || r != KindObject && r != KindInt {
		return opInfo{}, false
	}
	if t, long := st.longResult(in); long && !st.a.ofLoops {
		return gives(in, t, StopOperand)
	}
	switch binaryBase(in.Op) {
	case bytecode.OpAdd, bytecode.OpSubtract, bytecode.OpMultiply, bytecode.OpFloorDivide, bytecode.OpRemainder, bytecode.OpPower:
		return gives(in, st.numberOf(in.B, in.C), StopOperand)
	case bytecode.OpTrueDivide:
		return gives(in, TypeFloat, StopOperand)
	}
	return opInfo{}, false
}

// longResult returns the type of the result of the operation in, when it is one
// of two ints of which one is seen to be outside the int64s, or can be.
func (st *state) longResult(in bytecode.Instr) (Type, bool) {
	op := binaryBase(in.Op)
	if op < bytecode.OpAdd || op > bytecode.OpXor {
		return Type{}, false
	}
	b, c := st.typ(in.B), st.typ(in.C)
	if !b.long && !c.long || !b.long && b.Kind != KindObject && !isIndex(b.Kind) || !c.long && c.Kind != KindObject && !isIndex(c.Kind) {
		return Type{}, false
	}
	switch op {
	case bytecode.OpAnd:
		for _, r := range []int32{in.B, in.C} {
			if x, ok := st.constant(r); ok && x.Kind == bytecode.ConstInt && x.Big == nil && x.Int >= 0 {
				return TypeInt, true
			}
		}
	case bytecode.OpRemainder:
		if c.Kind == KindInt {
			return TypeInt, true
		}
	case bytecode.OpTrueDivide, bytecode.OpPower, bytecode.OpMatrixMultiply:
		return Type{}, false
	}
	return typeLong, true
}

// numberOf returns the type of what an operation on the numbers in regs gives, of
// which one can be any object: any object, and an int or a float where one is
// seen to be that.
func (st *state) numberOf(regs ...int32) Type {
	return Type{Kind: KindObject, num: slices.ContainsFunc(regs, func(r int32) bool { return st.typ(r).num })}
}

func emitAnyBinary(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	v := fg.get(StopOperand, pc, "aotrt.QuickBinary(aotrt.Op%s, %s, %s)", binaryBase(in.Op), fg.box(pc, int(in.B)), fg.box(pc, int(in.C)))
	switch info.Writes[0].Type.Kind {
	case KindFloat:
		fg.line("%s, _ = aotrt.AsFloat(%s)", fg.scratch("xf"), v)
		fg.assign(int(in.A), KindFloat, "xf")
		return nil
	case KindInt:
		fg.line("%s, %s = aotrt.AsInt(%s)", fg.scratch("xi"), fg.scratch("ok"), v)
		fg.stopIf(StopOperand, "!ok", pc)
		fg.assign(int(in.A), KindInt, "xi")
		return nil
	}
	fg.assign(int(in.A), KindObject, v)
	return nil
}

// inferAnyCompare accepts the comparisons in which one operand can be any
// object: of numbers, strs and None.
func inferAnyCompare(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	l, r := st.typ(in.B), st.typ(in.C)
	eq := in.Op == bytecode.OpEq || in.Op == bytecode.OpNe
	comparable := func(t Type) (ok, any bool) {
		switch t.Kind {
		case KindObject:
			return true, true
		case KindOptional:
			return isNum(t.Elem.Kind) || t.Elem.Kind == KindStr, true
		case KindNone:
			return eq, false
		}
		return isNum(t.Kind) || t.Kind == KindStr, false
	}
	lok, lany := comparable(l)
	rok, rany := comparable(r)
	if !lok || !rok || !lany && !rany {
		return opInfo{}, false
	}
	return gives(in, TypeBool, StopCRecursion, StopOperand)
}

func emitAnyCompare(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	B, C, op := int(in.B), int(in.C), compareOps[in.Op]
	xb := fg.scratch("xb")
	number := func(r int) bool { return fg.kind(pc, r) == KindInt || fg.kind(pc, r) == KindFloat }
	fast := number(B) != number(C)
	if fast {
		// Two ints or two floats are compared here.
		known, other := B, C
		if number(C) {
			known, other = C, B
		}
		k := fg.kind(pc, known)
		x := fg.temp(goType(k))
		l, r := fg.data(pc, known), x
		if known == C {
			l, r = r, l
		}
		fg.line("if %s, %s = aotrt.%s(%s); ok {\n%s = %s %s %s\n} else {", x, fg.scratch("ok"), layouts[k].as, fg.box(pc, other), xb, l, op.goOp, r)
	}
	fg.stopIf(StopCRecursion, fmt.Sprintf("!aotrt.CompareOpRoom(ts, %s, %s)", fg.box(pc, B), fg.box(pc, C)), pc)
	fg.line("%s, %s = aotrt.CompareSafe(ts, aotrt.%s, %s, %s)", xb, fg.scratch("ok"), op.cmp, fg.box(pc, B), fg.box(pc, C))
	fg.stopIf(StopOperand, "!ok", pc)
	if fast {
		fg.line("}")
	}
	fg.assign(int(in.A), KindBool, xb)
	return nil
}

func inferAnyNegative(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	if st.typ(in.B).Kind != KindObject {
		return opInfo{}, false
	}
	return gives(in, st.numberOf(in.B), StopOperand)
}

func emitAnyNegative(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	fg.assign(int(in.A), KindObject, fg.get(StopOperand, pc, "aotrt.QuickNegative(%s)", fg.box(pc, int(in.B))))
	return nil
}

// inferAnyNot and inferAnyJump accept the truth of any object. That of an
// object whose class has no __bool__ and no __len__ is known too.
func inferAnyNot(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	if !st.typ(in.B).Kind.IsAny() {
		return opInfo{}, false
	}
	return gives(in, TypeBool, StopOperand)
}

func emitAnyNot(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	fg.assign(int(in.A), KindBool, "!"+fg.anyTruth(pc, int(in.B)))
	return nil
}

// inferAnyJump: a T | None that is true is a T.
func inferAnyJump(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	t := st.typ(in.A)
	if !t.Kind.IsAny() {
		return opInfo{}, false
	}
	info := opInfo{Stops: []StopKind{StopOperand}}
	if t.Kind == KindOptional {
		is := []regType{{in.A, *t.Elem}}
		if in.Op == bytecode.OpJumpIfTrue {
			info.TakenIs = is
		} else {
			info.NextIs = is
		}
	}
	return info, true
}

func emitAnyJump(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	A, target := int(in.A), int(in.B)
	if target == pc+1 {
		fg.anyTruth(pc, A)
		return nil
	}
	truth, isT := "", func() { fg.narrow(pc, slices.Concat(info.NextIs, info.TakenIs)) }
	switch t := fg.slot(pc, A).Type; {
	case t.Kind == KindOptional && (t.Elem.Kind.IsItem() || isSized(t.Elem.Kind)):
		v, k := fg.box(pc, A), t.Elem.Kind
		x := fg.temp(goType(k))
		fg.line("%s, %s = aotrt.%s(%s)", x, fg.scratch("ok"), layouts[k].as, v)
		fg.stopIf(StopOperand, "!ok && !aotrt.IsNone("+v+")", pc)
		fg.expects, fg.expectsAt = map[int]operand{A: {*t.Elem, x}}, pc
		truth = "ok && " + fg.truth(pc, A)
		fg.expects = nil
		isT = func() { fg.assign(A, k, x) }
	default:
		truth = fg.anyTruth(pc, A)
	}
	if in.Op == bytecode.OpJumpIfFalse {
		fg.line("if !(%s) {\n%s\n}", truth, fg.goTo(pc, target))
		isT()
		return nil
	}
	fg.line("if %s {", truth)
	isT()
	fg.line("%s\n}", fg.goTo(pc, target))
	return nil
}

// anyTruth writes the test of the truth of the object in register r and
// returns the variable of the result.
func (fg *funcGen) anyTruth(pc, r int) string {
	truth := fg.temp("bool")
	fg.line("%s, %s = aotrt.QuickTruth(%s)", truth, fg.scratch("ok"), fg.box(pc, r))
	fg.stopIf(StopOperand, "!ok", pc)
	return truth
}

// inferAnyBuiltin accepts the calls of builtins with any object where a
// number, or for len, int and float something else that they know, is expected.
func inferAnyBuiltin(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	if st.typ(in.B).Kind != KindBuiltin {
		return opInfo{}, false
	}
	callee, args, ok := st.call(in)
	if !ok {
		return opInfo{}, false
	}
	known, unknown := true, false
	for _, t := range args {
		switch callee.Name {
		case "bool":
		case "len":
			known = known && (t.Kind == KindObject || t.Kind == KindOptional && (isSized(t.Elem.Kind) || t.Elem.Kind == KindStr))
		default:
			known = known && (t.Kind == KindObject || isNum(t.Kind))
		}
		unknown = unknown || t.Kind.IsAny()
	}
	if !known || !unknown {
		return opInfo{}, false
	}
	var result Type
	stops := []StopKind{StopOperand}
	switch name := callee.Name; {
	case len(args) == 2 && (name == "min" || name == "max"):
		// min_max compares the arguments with PyObject_RichCompareBool.
		result, stops = Join(args[0], args[1]), []StopKind{StopCRecursion, StopOperand}
	case len(args) != 1:
		return opInfo{}, false
	case name == "len" || name == "int":
		result = TypeInt
	case name == "float":
		result = TypeFloat
	case name == "bool":
		result = TypeBool
	case name == "abs":
		result = TypeObject
	default:
		return opInfo{}, false
	}
	return callInfo(in, &Call{Kind: CallBuiltin, Name: callee.Name, Args: args, Result: result}, stops), true
}

func emitAnyBuiltin(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	A, arg := int(in.A), int(in.B)+2
	// quick writes the call of the function name of aotrt, whose result is of
	// the kind k.
	quick := func(k Kind, name string, args ...string) {
		x := fg.temp(goType(k))
		fg.line("%s, %s = aotrt.%s(%s)", x, fg.scratch("ok"), name, strings.Join(append(args, fg.box(pc, arg)), ", "))
		fg.stopIf(StopOperand, "!ok", pc)
		fg.assign(A, k, x)
	}
	switch name := info.Call.Name; name {
	case "len":
		// CALL_LEN has no check of the eval breaker (callLen).
		fg.isBuiltin(pc, int(in.B), "Len")
		quick(KindInt, "QuickLen")
	case "int":
		fg.builtinCall(pc, in, "Int", func() { quick(KindInt, "QuickInt", "ts") })
	case "float":
		fg.builtinCall(pc, in, "Float", func() { quick(KindFloat, "QuickFloat", "ts") })
	case "bool":
		fg.builtinCall(pc, in, "Bool", func() { fg.assign(A, KindBool, fg.anyTruth(pc, arg)) })
	case "abs":
		fg.builtinCall(pc, in, "Abs", func() { quick(KindObject, "QuickAbs") })
	default:
		builtin, op := "Min", bytecode.OpLt
		if name == "max" {
			builtin, op = "Max", bytecode.OpGt
		}
		fg.builtinCall(pc, in, builtin, func() {
			// min_max: the second argument when it compares less (greater) than
			// the first.
			fg.stopIf(StopCRecursion, fmt.Sprintf("!aotrt.MinMaxRoom(ts, %s, %s)", fg.box(pc, arg+1), fg.box(pc, arg)), pc)
			x := fg.temp("aotrt.Value")
			fg.line("%s, %s = aotrt.CompareSafe(ts, aotrt.%s, %s, %s)", fg.scratch("xb"), fg.scratch("ok"), compareOps[op].cmp, fg.box(pc, arg+1), fg.box(pc, arg))
			fg.stopIf(StopOperand, "!ok", pc)
			fg.line("%s = %s\nif xb {\n%s = %s\n}", x, fg.box(pc, arg), x, fg.box(pc, arg+1))
			fg.assign(A, info.Writes[0].Type.Kind, x)
		})
	}
	return nil
}

// inferAnyItem and the next ones accept any object as a container: it is
// expected to be one of the builtin types.
func inferAnyItem(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	if _, ok := st.data(in.C); !ok || st.typ(in.B).Kind != KindObject {
		return opInfo{}, false
	}
	return gives(in, TypeObject, StopOperand)
}

func emitAnyItem(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	fg.assign(int(in.A), KindObject, fg.get(StopOperand, pc, "aotrt.QuickItem(ts, %s, %s)", fg.box(pc, int(in.B)), fg.box(pc, int(in.C))))
	return nil
}

func inferAnyStore(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	_, key := st.data(in.B)
	_, value := st.data(in.C)
	return opInfo{Stops: []StopKind{StopOperand}}, key && value && st.typ(in.A).Kind == KindObject
}

func emitAnyStore(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	fg.do(StopOperand, pc, "aotrt.QuickStore(ts, %s, %s, %s)", fg.box(pc, int(in.A)), fg.box(pc, int(in.B)), fg.box(pc, int(in.C)))
	return nil
}

func inferAnyIn(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	if _, ok := st.data(in.B); !ok || st.typ(in.C).Kind != KindObject {
		return opInfo{}, false
	}
	return gives(in, TypeBool, StopOperand)
}

func emitAnyIn(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	found := fg.temp("bool")
	fg.line("%s, %s = aotrt.QuickHas(ts, %s, %s)", found, fg.scratch("ok"), fg.box(pc, int(in.C)), fg.box(pc, int(in.B)))
	fg.stopIf(StopOperand, "!ok", pc)
	if in.Op == bytecode.OpNotIn {
		found = "!" + found
	}
	fg.assign(int(in.A), KindBool, found)
	return nil
}

func inferAnyUnpack(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	if st.typ(in.B).Kind != KindObject {
		return opInfo{}, false
	}
	info := opInfo{Stops: []StopKind{StopOperand}}
	for i := range in.C {
		info.Writes = append(info.Writes, regType{in.A + i, TypeObject})
	}
	return info, true
}

func emitAnyUnpack(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	seq, items := fg.box(pc, int(in.B)), make([]string, in.C)
	fg.stopIf(StopOperand, fmt.Sprintf("!aotrt.QuickSeq(%s, %d)", seq, in.C), pc)
	for i := range items {
		// B can be one of the registers that are written.
		items[i] = fg.temp("aotrt.Value")
		fg.line("%s = aotrt.QuickAt(%s, %d)", items[i], seq, i)
	}
	for i, x := range items {
		fg.assign(int(in.A)+i, KindObject, x)
	}
	return nil
}
