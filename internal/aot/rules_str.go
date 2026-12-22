package aot

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/gutf8"
)

// This file has the operations on strs: constants, len, subscripts and slices,
// + and *, the comparisons, in, iteration, truth, chr, f-strings, %, str, repr
// and the conversions to numbers. ord is in ord.go.
//
// All of them are typed operations. A KindStr is an exact str, whose
// operations are the interpreter's own functions of the characters: they run no
// Python code, and the functions of aotrt/str.go stop where they would raise.
// The interpreter counts the recursion of C code for the equality of a str and
// a value of another type, and where it formats a value. A result is the object
// that the interpreter's is, so that `is` has its answer too.

var strRules = []rule{
	{ops(bytecode.OpLoadConst, bytecode.OpLoadCommonConstant), inferStrConst, emitStrConst},
	{ops(bytecode.OpGetItem), inferStrItem, emitStrItem},
	{ops(bytecode.OpBuildSlice), inferSliceOf, emitSliceOf},
	{ops(bytecode.OpBinarySlice), inferStrSlice, emitStrSlice},
	{ops(bytecode.OpAdd, bytecode.OpInplaceAdd), inferStrConcat, emitStrConcat},
	{ops(bytecode.OpMultiply, bytecode.OpInplaceMultiply), inferStrRepeat, emitStrRepeat},
	{comparisons, inferStrCompare, emitStrCompare},
	{ops(bytecode.OpIs, bytecode.OpIsNot), inferStrIs, emitStrIs},
	{ops(bytecode.OpIn, bytecode.OpNotIn), inferStrIn, emitStrIn},
	{ops(bytecode.OpNot), inferStrNot, emitStrNot},
	{ops(bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse), inferStrJump, emitStrJump},
	{ops(bytecode.OpGetIter), inferStrIter, emitStrIter},
	{ops(bytecode.OpForIter), inferStrNext, emitStrNext},
	{ops(bytecode.OpCall), inferStrBuiltin, emitStrBuiltin},
	{ops(bytecode.OpFormatSimple), inferFormat, emitFormat},
	{ops(bytecode.OpFormatWithSpec), inferFormatSpec, emitFormatSpec},
	{ops(bytecode.OpConvertValue), inferConvert, emitConvert},
	{ops(bytecode.OpBuildString), inferBuildStr, emitBuildStr},
	{ops(bytecode.OpRemainder, bytecode.OpInplaceRemainder), inferPercent, emitPercent},
}

// gives is the opInfo of an instruction that writes a value of type t to its
// register A.
func gives(in bytecode.Instr, t Type, stops ...StopKind) (opInfo, bool) {
	return opInfo{Writes: []regType{{in.A, t}}, Stops: stops}, true
}

// isIndex reports whether a value of kind k is an int that indexes: an int or
// a bool.
func isIndex(k Kind) bool { return k == KindInt || k == KindBool }

// strConstant returns the constant str that the register r holds, when the
// code just loaded one.
func (st *state) strConstant(r int32) (string, bool) {
	c, ok := st.constant(r)
	return c.Str, ok && c.Kind == bytecode.ConstStr
}

// latin1 returns the characters of s, a constant, as the interpreter holds
// them, one byte each; ok is false when one is past U+00FF.
func latin1(s string) (string, bool) {
	b := make([]byte, 0, len(s))
	for i := 0; i < len(s); {
		r, n := gutf8.DecodeRuneInString(s[i:])
		if r > 0xff {
			return "", false
		}
		b = append(b, byte(r))
		i += n
	}
	return string(b), true
}

// maxLiteral is the length of the longest constant that a comparison has in
// the machine code.
const maxLiteral = 32

// Constants.

func inferStrConst(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	switch c, _ := loadedConst(st.a.co, in); c.Kind {
	case bytecode.ConstStr:
		return gives(in, TypeStr)
	case bytecode.ConstSlice:
		// The subscript reads the constant itself (strSlice).
		return gives(in, TypeObject)
	}
	return opInfo{}, false
}

func emitStrConst(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	e := "aotrt.StrEmpty()"
	if in.Op == bytecode.OpLoadConst {
		e = fg.loopConst(pc, int(in.B))
	}
	fg.assign(int(in.A), info.Writes[0].Type.Kind, e)
	return nil
}

// loopConst returns the Go expression of the Value of the constant i of the
// code, which the instruction pc loads. In a loop it is a variable that the
// function's entry loads.
func (fg *funcGen) loopConst(pc, i int) string {
	load := fg.constant(i)
	if !fg.inLoop(pc) {
		return load
	}
	name := "k" + strconv.Itoa(i)
	if _, ok := fg.vars[name]; !ok {
		fmt.Fprintf(&fg.head, "%s = %s\n", name, load)
	}
	return fg.use(name, "aotrt.Value")
}

// inLoop reports whether the instruction pc is between a jump back and its
// target.
func (fg *funcGen) inLoop(pc int) bool {
	for q := pc; q < len(fg.co.Instrs); q++ {
		if in := fg.co.Instrs[q]; fg.reach[q] && in.Op == bytecode.OpJumpBackward && int(in.A) <= pc {
			return true
		}
	}
	return false
}

// Subscripts and slices.

func inferStrItem(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	if st.typ(in.B).Kind != KindStr {
		return opInfo{}, false
	}
	if s, ok := st.strSlice(in.C); ok {
		info, _ := gives(in, TypeStr, StopStr)
		info.Data = s
		return info, true
	}
	index := st.typ(in.C)
	if index.Kind == KindSlice {
		return gives(in, TypeStr, StopStr)
	}
	if !isIndex(index.Kind) {
		return st.refuseTypes(ReasonOperandTypes, []int32{in.C}, "a subscript of a str by %s (only by an int)", index)
	}
	return gives(in, TypeStr, StopIndex)
}

func emitStrItem(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	A, B, C := int(in.A), int(in.B), int(in.C)
	if s, ok := info.Data.(*strSlice); ok {
		fg.strResult(pc, int(in.A), "aotrt.StrSlice(ts, %s, %d, %d, %d)", fg.data(pc, B), s.start, s.stop, s.step)
		return nil
	}
	if fg.kind(pc, C) == KindSlice {
		fg.strResult(pc, int(in.A), "aotrt.StrSlice(ts, %s, %s, %s, %s)", fg.data(pc, B),
			fg.partVar(C, KindSlice, "lo"), fg.partVar(C, KindSlice, "hi"), fg.partVar(C, KindSlice, "st"))
		return nil
	}
	v := fg.temp("aotrt.Value")
	fg.line("%s, %s = aotrt.StrItem(ts, %s, %s)", v, fg.scratch("ok"), fg.data(pc, B), fg.intOf(pc, C))
	fg.stopIf(StopIndex, "!ok", pc)
	fg.assign(A, KindStr, v)
	return nil
}

// strSlice are the start, stop and step of a constant slice, as aotrt.StrSlice
// takes them.
type strSlice struct{ start, stop, step int64 }

// strSlice returns the constant slice that the register r holds, when the code
// just loaded one.
func (st *state) strSlice(r int32) (*strSlice, bool) {
	c, ok := st.constant(r)
	if !ok || c.Kind != bytecode.ConstSlice || len(c.Items) != 3 {
		return nil, false
	}
	part := func(i int, none int64) int64 {
		switch x := c.Items[i]; {
		case x.Kind == bytecode.ConstNone:
			return none
		case x.Kind == bytecode.ConstInt && x.Big == nil:
			return x.Int
		}
		ok = false
		return none
	}
	s := &strSlice{step: part(2, 1)}
	if s.step < 0 {
		s.start, s.stop = part(0, math.MaxInt64), part(1, math.MinInt64)
	} else {
		s.start, s.stop = part(0, 0), part(1, math.MaxInt64)
	}
	return s, ok
}

// inferSliceOf accepts the slice of ints and None that the next instruction
// takes of a str, a bytes, a bytearray, a list or a tuple, or that it stores
// into a list, or, without a step, deletes.
func inferSliceOf(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	next := st.a.co.Instrs[pc+1]
	of, by, ok := int32(-1), int32(-1), false
	switch next.Op {
	case bytecode.OpGetItem:
		of, by = next.B, next.C
		k := st.typ(of).Kind
		ok = k == KindStr || k == KindList || k == KindTuple || isBytes(k)
	case bytecode.OpStoreItem, bytecode.OpDeleteItem:
		of, by = next.A, next.B
		ok = (in.C == 2 || next.Op == bytecode.OpStoreItem) && st.typ(of).Kind == KindList
	}
	if !ok || by != in.A || of == in.A || st.isLocal(in.A) {
		return st.refuse(ReasonContainer, "a slice (%s)", in.Op)
	}
	for r := in.B; r < in.B+in.C; r++ {
		if t := st.typ(r); !isIndex(t.Kind) && t.Kind != KindNone {
			return st.refuseTypes(ReasonOperandTypes, []int32{r}, "a slice with %s", t)
		}
	}
	return gives(in, Type{Kind: KindSlice})
}

func emitSliceOf(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	part := func(i int, none string) string {
		if r := int(in.B) + i; i < int(in.C) && fg.kind(pc, r) != KindNone {
			return fg.intOf(pc, r)
		}
		return none
	}
	name := func(suffix string) string { return fg.declare(tempName(int(in.A), KindSlice, suffix), "int64") }
	step := part(2, "1")
	fg.line("%s, %s, %s = %s, %s, %s", name("lo"), name("hi"), name("st"),
		part(0, "aotrt.SliceStart("+step+")"), part(1, "aotrt.SliceStop("+step+")"), step)
	return nil
}

func inferStrSlice(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	if st.typ(in.B).Kind != KindStr {
		return opInfo{}, false
	}
	for r := in.C; r < in.C+2; r++ {
		if t := st.typ(r); !isIndex(t.Kind) && t.Kind != KindNone {
			return st.refuseTypes(ReasonOperandTypes, []int32{r}, "a slice of a str with the bound %s", t)
		}
	}
	return gives(in, TypeStr)
}

func emitStrSlice(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	start, stop := fg.bounds(pc, int(in.C))
	fg.assign(int(in.A), KindStr, fmt.Sprintf("aotrt.StrSub(%s, %s, %s)", fg.data(pc, int(in.B)), start, stop))
	return nil
}

// Concatenation and repetition. The in-place forms are the same, since a str
// has none of its own.

func inferStrConcat(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	if st.typ(in.B).Kind != KindStr || st.typ(in.C).Kind != KindStr {
		return opInfo{}, false
	}
	return gives(in, TypeStr, StopStr)
}

func emitStrConcat(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	fg.strResult(pc, int(in.A), "aotrt.StrConcat(ts, %s, %s)", fg.data(pc, int(in.B)), fg.data(pc, int(in.C)))
	return nil
}

// strResult writes the register A = the result of a function of aotrt that
// returns a str and whether it made one, and the stop where it did not.
func (fg *funcGen) strResult(pc, A int, call string, args ...any) {
	v := fg.temp("aotrt.Value")
	fg.line("%s, %s = "+call, append([]any{v, fg.scratch("ok")}, args...)...)
	fg.stopIf(StopStr, "!ok", pc)
	fg.assign(A, KindStr, v)
}

func inferStrRepeat(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	l, r := st.typ(in.B).Kind, st.typ(in.C).Kind
	if !(l == KindStr && isIndex(r) || isIndex(l) && r == KindStr) {
		return opInfo{}, false
	}
	return gives(in, TypeStr, StopStr)
}

func emitStrRepeat(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	s, n := int(in.B), int(in.C)
	if fg.kind(pc, s) != KindStr {
		s, n = n, s
	}
	fg.strResult(pc, int(in.A), "aotrt.StrRepeat(ts, %s, %s)", fg.data(pc, s), fg.intOf(pc, n))
	return nil
}

// Comparisons.

func inferStrCompare(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	l, r := st.typ(in.B), st.typ(in.C)
	switch eq := in.Op == bytecode.OpEq || in.Op == bytecode.OpNe; {
	case l.Kind == KindStr && r.Kind == KindStr:
		info, _ := gives(in, TypeBool)
		if s, ok := st.strConstant(in.C); ok && eq {
			// The bytes of the constant, for the emitter.
			if s, ok := latin1(s); ok && len(s) <= maxLiteral {
				info.Data = s
			}
		}
		if c, ok := st.charOrder(in); ok && !eq {
			info.Data = c
		}
		return info, true
	case eq && (l.Kind == KindStr && otherType(r.Kind) || r.Kind == KindStr && otherType(l.Kind)):
		// Neither type compares itself with the other one: the values are
		// not equal (PyObject_RichCompare, which counts the recursion).
		return gives(in, TypeBool, StopCRecursion)
	}
	return opInfo{}, false
}

// otherType reports whether a value of kind k is of a builtin type that a
// program cannot change, and no str. With the option -b the comparison of a str
// and a bytes is a warning, so these are not among them.
func otherType(k Kind) bool { return k.IsData() && !k.IsAny() && k != KindStr && !isBytes(k) }

func emitStrCompare(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	A, B, C := int(in.A), int(in.B), int(in.C)
	not := ""
	if in.Op == bytecode.OpNe {
		not = "!"
	}
	l, r := fg.kind(pc, B), fg.kind(pc, C)
	s, isConst := info.Data.(string)
	switch {
	case l != r:
		fg.compareRoom(pc)
		fg.assign(A, KindBool, strconv.FormatBool(in.Op == bytecode.OpNe))
	case isConst:
		fg.assign(A, KindBool, fmt.Sprintf("%saotrt.StrIs(%s, %s)", not, fg.data(pc, B), strconv.QuoteToASCII(s)))
	case in.Op == bytecode.OpEq || in.Op == bytecode.OpNe:
		fg.assign(A, KindBool, fmt.Sprintf("%saotrt.StrEq(%s, %s)", not, fg.data(pc, B), fg.data(pc, C)))
	default:
		op := compareOps[in.Op].goOp
		if c, ok := info.Data.(charOrder); ok {
			if c.flip {
				op = compareOps[compareOps[in.Op].reflected].goOp
			}
			fg.compareChar(pc, A, c.r, op, c.char)
			return nil
		}
		fg.assign(A, KindBool, fmt.Sprintf("aotrt.StrCompare(%s, %s) %s 0", fg.data(pc, B), fg.data(pc, C), op))
	}
	return nil
}

// charOrder is what a comparison of the order of the str in the register r and
// a constant of one Latin-1 character needs.
type charOrder struct {
	r    int
	char byte
	// flip says that the constant is the left operand.
	flip bool
}

// charOrder returns the charOrder of the comparison in, if it is one.
func (st *state) charOrder(in bytecode.Instr) (charOrder, bool) {
	for i, r := range [2]int32{in.C, in.B} {
		if s, ok := st.strConstant(r); ok {
			if s, ok := latin1(s); ok && len(s) == 1 {
				return charOrder{int([2]int32{in.B, in.C}[i]), s[0], i == 1}, true
			}
		}
	}
	return charOrder{}, false
}

// compareChar writes A = r op c. The first character decides unless it is c:
// the str is then c itself or greater.
func (fg *funcGen) compareChar(pc, A, r int, op string, c byte) {
	s := fg.data(pc, r)
	switch op {
	case "<", ">=":
		fg.assign(A, KindBool, fmt.Sprintf("aotrt.StrFirst(%s) %s %d", s, op, c))
	default:
		x := fg.temp("int32")
		fg.line("%s = aotrt.StrFirst(%s)", x, s)
		one := map[string]string{"<=": "==", ">": "!="}[op]
		fg.assign(A, KindBool, fmt.Sprintf("%s %s %d || %s == %d && aotrt.StrLen(%s) %s 1", x, op[:1], c, x, c, s, one))
	}
}

// inferStrIs accepts the identity of two strs, whose objects are the
// interpreter's.
func inferStrIs(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	if st.typ(in.B).Kind != KindStr || st.typ(in.C).Kind != KindStr {
		return opInfo{}, false
	}
	return gives(in, TypeBool)
}

func emitStrIs(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	not := ""
	if in.Op == bytecode.OpIsNot {
		not = "!"
	}
	fg.assign(int(in.A), KindBool, fmt.Sprintf("%saotrt.Is(%s, %s)", not, fg.data(pc, int(in.B)), fg.data(pc, int(in.C))))
	return nil
}

func inferStrIn(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	sub, s := st.typ(in.B), st.typ(in.C)
	if sub.Kind != KindStr || s.Kind != KindStr {
		return opInfo{}, false
	}
	info, _ := gives(in, TypeBool)
	if c, ok := st.strConstant(in.C); ok {
		if bits, ok := asciiBits(c); ok {
			info.Data = bits
		}
	}
	return info, true
}

// asciiBits returns the set of the characters of s, one bit for each, when all
// are ASCII.
func asciiBits(s string) (bits [2]uint64, ok bool) {
	for i := range len(s) {
		if s[i] >= 0x80 {
			return bits, false
		}
		bits[s[i]/64] |= 1 << (s[i] % 64)
	}
	return bits, true
}

func emitStrIn(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	not := ""
	if in.Op == bytecode.OpNotIn {
		not = "!"
	}
	s, sub := fg.data(pc, int(in.C)), fg.data(pc, int(in.B))
	if bits, ok := info.Data.([2]uint64); ok {
		fg.assign(int(in.A), KindBool, fmt.Sprintf("%saotrt.StrHasByte(ts, %s, %s, %#x, %#x)", not, s, sub, bits[0], bits[1]))
		return nil
	}
	fg.assign(int(in.A), KindBool, fmt.Sprintf("%saotrt.StrHas(ts, %s, %s)", not, s, sub))
	return nil
}

// Truth.

func inferStrNot(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	if st.typ(in.B).Kind != KindStr {
		return opInfo{}, false
	}
	return gives(in, TypeBool)
}

func emitStrNot(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	fg.assign(int(in.A), KindBool, "!aotrt.StrTruth("+fg.data(pc, int(in.B))+")")
	return nil
}

func inferStrJump(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	return opInfo{}, st.typ(in.A).Kind == KindStr
}

func emitStrJump(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	if int(in.B) == pc+1 {
		return nil
	}
	not := ""
	if in.Op == bytecode.OpJumpIfFalse {
		not = "!"
	}
	fg.line("if %saotrt.StrTruth(%s) {\n%s\n}", not, fg.data(pc, int(in.A)), fg.goTo(pc, int(in.B)))
	return nil
}

// Iteration.

func inferStrIter(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	if st.typ(in.B).Kind != KindStr {
		return opInfo{}, false
	}
	return gives(in, Type{Kind: KindStrIter})
}

func emitStrIter(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	s := fg.data(pc, int(in.B))
	fg.line("%s, %s = %s, 0", fg.declare(tempName(int(in.A), KindStrIter, "sq"), "aotrt.Value"), fg.declare(tempName(int(in.A), KindStrIter, "ix"), "int64"), s)
	return nil
}

func inferStrNext(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	if st.typ(in.B).Kind != KindStrIter {
		return opInfo{}, false
	}
	return opInfo{Next: []regType{{in.A, TypeStr}}}, true
}

func emitStrNext(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	s, index := fg.partVar(int(in.B), KindStrIter, "sq"), fg.partVar(int(in.B), KindStrIter, "ix")
	fg.line("%s, %s = aotrt.StrNext(ts, %s, %s)", fg.scratch("v"), fg.scratch("ok"), s, index)
	fg.line("if !ok {\n%s = -1\n%s\n}", index, fg.goTo(pc, int(in.C)))
	fg.line("%s++", index)
	fg.assign(int(in.A), KindStr, "v")
	return nil
}

// Builtins.

func inferStrBuiltin(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	callee := st.typ(in.B)
	if callee.Kind != KindBuiltin || in.C < 1 || in.C > 2 {
		return opInfo{}, false
	}
	arg := st.typ(in.B + 2)
	name := callee.Name
	var result Type
	var stops []StopKind
	switch {
	case in.C == 2:
		switch second := st.typ(in.B + 3).Kind; {
		case name == "int" && arg.Kind == KindStr && isIndex(second):
			result, stops = TypeInt, []StopKind{StopStr}
		case name == "format" && hasText(arg.Kind) && second == KindStr:
			result, stops = TypeStr, []StopKind{StopCRecursion, StopStr}
		default:
			return opInfo{}, false
		}
	case name == "chr" && isIndex(arg.Kind):
		result, stops = TypeStr, []StopKind{StopBuiltinError}
	case name == "len" && arg.Kind == KindStr:
		result = TypeInt
	case name == "bool" && arg.Kind == KindStr:
		result = TypeBool
	case name == "int" && arg.Kind == KindStr:
		result, stops = TypeInt, []StopKind{StopStr}
	case name == "float" && arg.Kind == KindStr:
		result, stops = TypeFloat, []StopKind{StopStr}
	case (name == "str" || name == "format") && hasText(arg.Kind):
		result, stops = TypeStr, []StopKind{StopCRecursion, StopStr}
	case (name == "repr" || name == "ascii") && hasText(arg.Kind):
		result, stops = TypeStr, []StopKind{StopCRecursion, StopStr}
	default:
		// No refusal: the rules after this one look at the call.
		return opInfo{}, false
	}
	_, args, ok := st.call(in)
	if !ok {
		return opInfo{}, false
	}
	return callInfo(in, &Call{Kind: CallBuiltin, Name: name, Args: args, Result: result}, stops), true
}

func emitStrBuiltin(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	A, arg := int(in.A), int(in.B)+2
	switch name := info.Call.Name; name {
	case "chr":
		fg.builtinCall(pc, in, "Chr", func() {
			v := fg.temp("aotrt.Value")
			fg.line("%s, %s = aotrt.Chr(ts, %s)", v, fg.scratch("ok"), fg.intOf(pc, arg))
			fg.stopIf(StopBuiltinError, "!ok", pc)
			fg.assign(A, KindStr, v)
		})
	case "len":
		fg.callLen(pc, in, arg)
	case "bool":
		fg.builtinCall(pc, in, "Bool", func() { fg.assign(A, KindBool, "aotrt.StrTruth("+fg.data(pc, arg)+")") })
	case "int":
		fg.builtinCall(pc, in, "Int", func() {
			call := fmt.Sprintf("aotrt.StrInt(ts, %s)", fg.data(pc, arg))
			if in.C == 2 {
				call = fmt.Sprintf("aotrt.StrIntBase(ts, %s, %s)", fg.data(pc, arg), fg.intOf(pc, arg+1))
			}
			fg.line("%s, %s = %s", fg.scratch("xi"), fg.scratch("ok"), call)
			fg.stopIf(StopStr, "!ok", pc)
			fg.assign(A, KindInt, "xi")
		})
	case "format":
		fg.builtinCall(pc, in, "Format", func() {
			fg.room(pc)
			if in.C == 1 {
				fg.textOf(pc, A, arg, "")
				return
			}
			fg.strResult(pc, A, "aotrt.FormatSpec(ts, %s, %s)", fg.box(pc, arg), fg.data(pc, arg+1))
		})
	case "float":
		fg.builtinCall(pc, in, "Float", func() {
			fg.line("%s, %s = aotrt.StrFloat(ts, %s)", fg.scratch("xf"), fg.scratch("ok"), fg.data(pc, arg))
			fg.stopIf(StopStr, "!ok", pc)
			fg.assign(A, KindFloat, "xf")
		})
	case "str":
		fg.builtinCall(pc, in, "Str", func() {
			fg.room(pc)
			fg.textOf(pc, A, arg, "")
		})
	case "repr":
		fg.builtinCall(pc, in, "Repr", func() {
			fg.room(pc)
			fg.textOf(pc, A, arg, "StrRepr")
		})
	case "ascii":
		fg.builtinCall(pc, in, "Ascii", func() {
			fg.room(pc)
			fg.textOf(pc, A, arg, "StrASCII")
		})
	default:
		return fmt.Errorf("the builtin %s", name)
	}
	return nil
}

// Formatting: f-strings, str, repr, ascii and %, and the conversions of strs
// to numbers. The values are ints, floats, bools, strs and None.

// hasText reports whether a value of kind k has a str that aotrt makes.
func hasText(k Kind) bool { return k.IsScalar() || k == KindStr }

// room writes the stop before an instruction whose calls count the recursion
// of C code in the interpreter.
func (fg *funcGen) room(pc int) { fg.stopIf(StopCRecursion, "!aotrt.StrRoom(ts)", pc) }

// inferFormat accepts format(x) of an f-string. The digits of an int that the
// f-string takes next are not made to a str of their own (KindIntStr).
func inferFormat(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	switch t := st.typ(in.B); {
	case t.Kind == KindInt && st.isBuilt(pc, in.A):
		return gives(in, Type{Kind: KindIntStr})
	case t.Kind == KindInt || t.Kind == KindStr:
		return gives(in, TypeStr)
	case t.Kind == KindFloat:
		return gives(in, TypeStr, StopCRecursion, StopStr)
	case hasText(t.Kind):
		return gives(in, TypeStr, StopCRecursion)
	default:
		return st.refuseTypes(ReasonString, []int32{in.B}, "an f-string with %s", t)
	}
}

// isBuilt reports whether the BuildString of an f-string is the instruction
// that reads the register r, which the instruction pc writes.
func (st *state) isBuilt(pc int, r int32) bool {
	if st.isLocal(r) {
		return false
	}
	for _, in := range st.a.co.Instrs[pc+1:] {
		reads, writes := bytecode.RegEffects(st.a.co, in)
		if containsReg(reads, r) {
			return in.Op == bytecode.OpBuildString
		}
		if containsReg(writes, r) {
			return false
		}
	}
	return false
}

func emitFormat(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	A, B := int(in.A), int(in.B)
	if info.Writes[0].Type.Kind == KindIntStr {
		fg.assign(A, KindIntStr, fg.data(pc, B))
		return nil
	}
	if k := fg.kind(pc, B); k != KindInt && k != KindStr {
		fg.room(pc)
	}
	fg.textOf(pc, A, B, "")
	return nil
}

// textOf writes A = str(B). A str is itself, or what the function convert of
// aotrt makes of it.
func (fg *funcGen) textOf(pc, A, B int, convert string) {
	call := ""
	switch fg.kind(pc, B) {
	case KindInt:
		fg.assign(A, KindStr, "aotrt.IntStr("+fg.data(pc, B)+")")
		return
	case KindBool:
		fg.assign(A, KindStr, "aotrt.BoolStr("+fg.data(pc, B)+")")
		return
	case KindNone:
		fg.assign(A, KindStr, "aotrt.NoneStr()")
		return
	case KindFloat:
		call = "FloatStr"
	case KindStr:
		if convert == "" {
			fg.assign(A, KindStr, fg.data(pc, B))
			return
		}
		call = convert
	}
	fg.strResult(pc, A, "aotrt.%s(ts, %s)", call, fg.data(pc, B))
}

// The conversions of ConvertValue (its C).
var conversions = [...]string{1: "", 2: "StrRepr", 3: "StrASCII"}

func inferConvert(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	if t := st.typ(in.B); !hasText(t.Kind) {
		return st.refuseTypes(ReasonString, []int32{in.B}, "an f-string with %s", t)
	}
	return gives(in, TypeStr, StopCRecursion, StopStr)
}

func emitConvert(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	fg.room(pc)
	fg.textOf(pc, int(in.A), int(in.B), conversions[in.C])
	return nil
}

func inferFormatSpec(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	t, spec := st.typ(in.B), st.typ(in.C)
	if !hasText(t.Kind) || spec.Kind != KindStr {
		return st.refuseTypes(ReasonString, []int32{in.B, in.C}, "an f-string with %s and the format %s", t, spec)
	}
	return gives(in, TypeStr, StopCRecursion, StopStr)
}

func emitFormatSpec(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	fg.room(pc)
	fg.strResult(pc, int(in.A), "aotrt.FormatSpec(ts, %s, %s)", fg.box(pc, int(in.B)), fg.data(pc, int(in.C)))
	return nil
}

func inferBuildStr(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	for r := in.B; r < in.B+in.C; r++ {
		if t := st.typ(r); t.Kind != KindStr && t.Kind != KindIntStr {
			return st.refuseTypes(ReasonString, []int32{r}, "an f-string with %s", t)
		}
	}
	return gives(in, TypeStr, StopStr)
}

func emitBuildStr(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	items := make([]string, in.C)
	for i := range items {
		r := int(in.B) + i
		if items[i] = fg.data(pc, r); fg.kind(pc, r) == KindIntStr {
			items[i] = "aotrt.Int(" + items[i] + ")"
		}
	}
	fg.strResult(pc, int(in.A), "aotrt.StrBuild(ts, []aotrt.Value{%s})", strings.Join(items, ", "))
	return nil
}

// inferPercent accepts format % x of a str. The types of the items of a tuple
// are expected ones, which the function of aotrt tests.
func inferPercent(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	if st.typ(in.B).Kind != KindStr {
		return opInfo{}, false
	}
	t := st.typ(in.C)
	texts := []Type{t}
	if t.Kind == KindTuple {
		if texts = t.Items; texts == nil {
			texts = []Type{*t.Elem}
		}
	}
	for _, x := range texts {
		if !hasText(x.Kind) {
			return st.refuseTypes(ReasonString, []int32{in.C}, "%% of a str and %s", t)
		}
	}
	return gives(in, TypeStr, StopCRecursion, StopStr)
}

func emitPercent(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	fg.room(pc)
	fg.strResult(pc, int(in.A), "aotrt.StrPercent(ts, %s, %s)", fg.data(pc, int(in.B)), fg.box(pc, int(in.C)))
	return nil
}
