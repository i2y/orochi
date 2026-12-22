package aot

import (
	"fmt"
	"maps"

	"github.com/i2y/orochi/internal/bytecode"
)

// This file has the operations on bytes and bytearrays: constants, subscripts
// and slices, storing a byte, + and *, the comparisons, in, iteration, the
// constructors and the methods. Their length and their truth are with those of the containers
// (isSized).
//
// They are typed operations as those on strs are (rules_str.go): the values are
// exact bytes and bytearrays, and the functions of aotrt/bytes.go stop where the
// interpreter raises, looks for the memoryviews of a bytearray that changes
// its size, or lets other threads run. A comparison with a value of any other
// type is not compiled: with the option -b the interpreter warns there.

var bytesRules = []rule{
	{ops(bytecode.OpLoadConst), inferBytesConst, emitStrConst},
	{ops(bytecode.OpGetItem), inferBytesItem, emitBytesItem},
	{ops(bytecode.OpBinarySlice), inferBytesSlice, emitBytesSlice},
	{ops(bytecode.OpStoreItem), inferBytesStore, emitBytesStore},
	{ops(bytecode.OpAdd, bytecode.OpInplaceAdd), inferBytesConcat, emitBytesConcat},
	{ops(bytecode.OpMultiply, bytecode.OpInplaceMultiply), inferBytesRepeat, emitBytesRepeat},
	{comparisons, inferBytesCompare, emitBytesCompare},
	{ops(bytecode.OpIs, bytecode.OpIsNot), inferBytesIs, emitStrIs},
	{ops(bytecode.OpIn, bytecode.OpNotIn), inferBytesIn, emitBytesIn},
	{ops(bytecode.OpGetIter), inferBytesIter, emitBytesIter},
	{ops(bytecode.OpForIter), inferBytesNext, emitBytesNext},
	{ops(bytecode.OpCall), inferBytesBuiltin, emitBytesBuiltin},
}

// isBytes reports whether k is KindBytes or KindByteArray.
func isBytes(k Kind) bool { return k == KindBytes || k == KindByteArray }

// bytesResult writes the register A = the result of a function of aotrt that
// returns a value of the type t and whether it made one, and the stop where it
// did not.
func (fg *funcGen) bytesResult(pc, A int, t Type, call string, args ...any) {
	v := fg.temp("aotrt.Value")
	fg.line("%s, %s = "+call, append([]any{v, fg.scratch("ok")}, args...)...)
	fg.stopIf(StopStr, "!ok", pc)
	fg.assign(A, t.Kind, v)
}

func inferBytesConst(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	if c, _ := loadedConst(st.a.co, in); c.Kind != bytecode.ConstBytes {
		return opInfo{}, false
	}
	return gives(in, TypeBytes)
}

// Subscripts and slices.

func inferBytesItem(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	t := st.typ(in.B)
	if !isBytes(t.Kind) {
		return opInfo{}, false
	}
	if s, ok := st.strSlice(in.C); ok {
		info, _ := gives(in, t, StopStr)
		info.Data = s
		return info, true
	}
	switch index := st.typ(in.C); {
	case index.Kind == KindSlice:
		return gives(in, t, StopStr)
	case isIndex(index.Kind):
		return gives(in, TypeInt, StopIndex)
	default:
		return st.refuseTypes(ReasonOperandTypes, []int32{in.C}, "a subscript of a %s by %s (only by an int)", t, index)
	}
}

func emitBytesItem(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	A, B, C := int(in.A), int(in.B), int(in.C)
	t := info.Writes[0].Type
	if s, ok := info.Data.(*strSlice); ok {
		fg.bytesResult(pc, A, t, "aotrt.BytesSlice(ts, %s, %d, %d, %d)", fg.data(pc, B), s.start, s.stop, s.step)
		return nil
	}
	if fg.kind(pc, C) == KindSlice {
		fg.bytesResult(pc, A, t, "aotrt.BytesSlice(ts, %s, %s, %s, %s)", fg.data(pc, B),
			fg.partVar(C, KindSlice, "lo"), fg.partVar(C, KindSlice, "hi"), fg.partVar(C, KindSlice, "st"))
		return nil
	}
	i := fg.temp("int64")
	fg.line("%s, %s = aotrt.%sItem(%s, %s)", i, fg.scratch("ok"), seqName(fg.kind(pc, B)), fg.data(pc, B), fg.intOf(pc, C))
	fg.stopIf(StopIndex, "!ok", pc)
	fg.assign(A, KindInt, i)
	return nil
}

func inferBytesSlice(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	t := st.typ(in.B)
	if !isBytes(t.Kind) {
		return opInfo{}, false
	}
	for r := in.C; r < in.C+2; r++ {
		if b := st.typ(r); !isIndex(b.Kind) && b.Kind != KindNone {
			return st.refuseTypes(ReasonOperandTypes, []int32{r}, "a slice of a %s with the bound %s", t, b)
		}
	}
	return gives(in, t, StopStr)
}

func emitBytesSlice(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	start, stop := fg.bounds(pc, int(in.C))
	fg.bytesResult(pc, int(in.A), info.Writes[0].Type, "aotrt.BytesSlice(ts, %s, %s, %s, 1)", fg.data(pc, int(in.B)), start, stop)
	return nil
}

func inferBytesStore(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	if st.typ(in.A).Kind != KindByteArray {
		return opInfo{}, false
	}
	if i, x := st.typ(in.B), st.typ(in.C); !isIndex(i.Kind) || !isIndex(x.Kind) {
		return st.refuseTypes(ReasonOperandTypes, []int32{in.B, in.C}, "storing %s at %s in a bytearray", x, i)
	}
	return opInfo{Stops: []StopKind{StopIndex}}, true
}

func emitBytesStore(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	fg.stopIf(StopIndex, fmt.Sprintf("!aotrt.ByteArrayStore(%s, %s, %s)", fg.data(pc, int(in.A)), fg.intOf(pc, int(in.B)), fg.intOf(pc, int(in.C))), pc)
	return nil
}

// Concatenation and repetition. bytearray += extends the bytearray itself, and
// bytearray *= is left to the interpreter.

func inferBytesConcat(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	l, r := st.typ(in.B), st.typ(in.C)
	if !isBytes(l.Kind) || !isBytes(r.Kind) {
		return opInfo{}, false
	}
	return gives(in, l, StopStr)
}

func emitBytesConcat(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	A, l, r := int(in.A), fg.data(pc, int(in.B)), fg.data(pc, int(in.C))
	if in.Op == bytecode.OpInplaceAdd && fg.kind(pc, int(in.B)) == KindByteArray {
		fg.stopIf(StopStr, fmt.Sprintf("!aotrt.ByteArrayExtend(ts, %s, %s)", l, r), pc)
		fg.assign(A, KindByteArray, l)
		return nil
	}
	fg.bytesResult(pc, A, info.Writes[0].Type, "aotrt.BytesConcat(ts, %s, %s)", l, r)
	return nil
}

func inferBytesRepeat(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	l, r := st.typ(in.B), st.typ(in.C)
	switch {
	case isBytes(l.Kind) && isIndex(r.Kind) && !(in.Op == bytecode.OpInplaceMultiply && l.Kind == KindByteArray):
		return gives(in, l, StopStr)
	case isIndex(l.Kind) && isBytes(r.Kind):
		return gives(in, r, StopStr)
	}
	return opInfo{}, false
}

func emitBytesRepeat(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	b, n := int(in.B), int(in.C)
	if !isBytes(fg.kind(pc, b)) {
		b, n = n, b
	}
	fg.bytesResult(pc, int(in.A), info.Writes[0].Type, "aotrt.BytesRepeat(ts, %s, %s)", fg.data(pc, b), fg.intOf(pc, n))
	return nil
}

// Comparisons.

func inferBytesCompare(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	l, r := st.typ(in.B), st.typ(in.C)
	switch {
	case isBytes(l.Kind) && isBytes(r.Kind):
		return gives(in, TypeBool)
	case isBytes(l.Kind) || isBytes(r.Kind):
		return st.refuseTypes(ReasonOperandTypes, []int32{in.B, in.C}, "a comparison of %s and %s", l, r)
	}
	return opInfo{}, false
}

func emitBytesCompare(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	l, r := fg.data(pc, int(in.B)), fg.data(pc, int(in.C))
	e := fmt.Sprintf("aotrt.BytesCompare(%s, %s) %s 0", l, r, compareOps[in.Op].goOp)
	switch in.Op {
	case bytecode.OpEq:
		e = fmt.Sprintf("aotrt.BytesEq(%s, %s)", l, r)
	case bytecode.OpNe:
		e = fmt.Sprintf("!aotrt.BytesEq(%s, %s)", l, r)
	}
	fg.assign(int(in.A), KindBool, e)
	return nil
}

func inferBytesIs(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	if !isBytes(st.typ(in.B).Kind) || !isBytes(st.typ(in.C).Kind) {
		return opInfo{}, false
	}
	return gives(in, TypeBool)
}

func inferBytesIn(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	x, b := st.typ(in.B), st.typ(in.C)
	switch {
	case !isBytes(b.Kind):
		return opInfo{}, false
	case isBytes(x.Kind):
		return gives(in, TypeBool)
	case isIndex(x.Kind):
		return gives(in, TypeBool, StopStr)
	}
	return st.refuseTypes(ReasonContainer, []int32{in.B}, "in or not in of %s and %s", x, b)
}

func emitBytesIn(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	not := ""
	if in.Op == bytecode.OpNotIn {
		not = "!"
	}
	x, b := int(in.B), fg.data(pc, int(in.C))
	if isBytes(fg.kind(pc, x)) {
		fg.assign(int(in.A), KindBool, fmt.Sprintf("%saotrt.BytesHas(%s, %s)", not, b, fg.data(pc, x)))
		return nil
	}
	has := fg.temp("bool")
	fg.line("%s, %s = aotrt.BytesHasInt(%s, %s)", has, fg.scratch("ok"), b, fg.intOf(pc, x))
	fg.stopIf(StopStr, "!ok", pc)
	fg.assign(int(in.A), KindBool, not+has)
	return nil
}

// Iteration. The Elem of the type of the iterator is the type of what it
// iterates over: a bytearray can change its length between the steps.

func inferBytesIter(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	t := st.typ(in.B)
	if !isBytes(t.Kind) {
		return opInfo{}, false
	}
	return gives(in, Type{Kind: KindBytesIter, Elem: &t})
}

func emitBytesIter(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	b := fg.data(pc, int(in.B))
	fg.line("%s, %s = %s, 0", fg.declare(tempName(int(in.A), KindBytesIter, "sq"), "aotrt.Value"), fg.declare(tempName(int(in.A), KindBytesIter, "ix"), "int64"), b)
	return nil
}

func inferBytesNext(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	t := st.typ(in.B)
	if t.Kind != KindBytesIter {
		return opInfo{}, false
	}
	return opInfo{Next: []regType{{in.A, TypeInt}}, Data: t.Elem.Kind}, true
}

func emitBytesNext(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	b, index := fg.partVar(int(in.B), KindBytesIter, "sq"), fg.partVar(int(in.B), KindBytesIter, "ix")
	k, _ := info.Data.(Kind)
	fg.line("%s, %s = aotrt.%sNext(%s, %s)", fg.scratch("xi"), fg.scratch("ok"), seqName(k), b, index)
	fg.line("if !ok {\n%s = -1\n%s\n}", index, fg.goTo(pc, int(in.C)))
	fg.line("%s++", index)
	fg.assign(int(in.A), KindInt, "xi")
	return nil
}

// Builtins.

func inferBytesBuiltin(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	callee := st.typ(in.B)
	if callee.Kind != KindBuiltin || in.C > 1 {
		return opInfo{}, false
	}
	// No refusal: the rules after this one look at the call.
	var result Type
	switch callee.Name {
	case "bytes":
		result = TypeBytes
	case "bytearray":
		result = TypeByteArray
	default:
		return opInfo{}, false
	}
	if in.C == 1 {
		switch st.typ(in.B + 2).Kind {
		case KindInt, KindBool, KindBytes, KindByteArray, KindList, KindTuple:
		default:
			return opInfo{}, false
		}
	}
	_, args, ok := st.call(in)
	if !ok {
		return opInfo{}, false
	}
	return callInfo(in, &Call{Kind: CallBuiltin, Name: callee.Name, Args: args, Result: result}, []StopKind{StopStr}), true
}

func emitBytesBuiltin(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	A, arg := int(in.A), "aotrt.Int(0)" // no argument is as many bytes
	if in.C == 1 {
		arg = fg.box(pc, int(in.B)+2)
	}
	switch name := info.Call.Name; name {
	case "bytes":
		fg.builtinCall(pc, in, "Bytes", func() { fg.bytesResult(pc, A, TypeBytes, "aotrt.BytesOf(ts, %s)", arg) })
	case "bytearray":
		fg.builtinCall(pc, in, "Bytearray", func() {
			fg.bytesResult(pc, A, TypeByteArray, "aotrt.ByteArrayOf(ts, %s)", arg)
		})
	default:
		return fmt.Errorf("the builtin %s", name)
	}
	return nil
}

// The methods (methods.go has how they are called).

func init() {
	methodOwners[KindBytes] = "bytes"
	methodOwners[KindByteArray] = "bytearray"
	for _, owner := range []string{"bytes.", "bytearray."} {
		maps.Copy(methods, map[string]*method{
			owner + "find":       searches(KindBytes, "BytesFind", TypeInt),
			owner + "rfind":      searches(KindBytes, "BytesFindLast", TypeInt),
			owner + "index":      searches(KindBytes, "BytesFind", TypeInt, StopStr),
			owner + "rindex":     searches(KindBytes, "BytesFindLast", TypeInt, StopStr),
			owner + "count":      searches(KindBytes, "BytesCount", TypeInt),
			owner + "startswith": searches(KindBytes, "BytesStarts", TypeBool),
			owner + "endswith":   searches(KindBytes, "BytesEnds", TypeBool),
			owner + "decode":     encodes(TypeStr, "BytesDecode"),
		})
	}
	maps.Copy(methodKeywords, map[string][]string{
		"bytes.split":      {"sep", "maxsplit"},
		"bytes.rsplit":     {"sep", "maxsplit"},
		"bytes.splitlines": {"keepends"},
		"bytes.replace":    {"", "", "count"},
		"bytes.decode":     {"encoding", "errors"},
		"bytearray.decode": {"encoding", "errors"},
	})
	maps.Copy(methods, map[string]*method{
		"bytes.upper":        strOf("BytesUpper"),
		"bytes.lower":        strOf("BytesLower"),
		"bytes.strip":        strStrip("BytesStrip(ts, %s, %s)"),
		"bytes.lstrip":       strStrip("BytesStripLeft(ts, %s, %s)"),
		"bytes.rstrip":       strStrip("BytesStripRight(ts, %s, %s)"),
		"bytes.removeprefix": strCut("BytesRemovePrefix"),
		"bytes.removesuffix": strCut("BytesRemoveSuffix"),
		"bytes.split":        strSplit("BytesSplit"),
		"bytes.rsplit":       strSplit("BytesSplitRight"),
		"bytes.partition":    strParts("BytesPartition"),
		"bytes.rpartition":   strParts("BytesPartitionRight"),
		"bytes.splitlines":   strLines("BytesSplitLines"),
		"bytes.replace":      strReplace("BytesReplace"),
		"bytes.hex": {
			func(st *state, c *methodCall) (opInfo, bool) {
				if len(c.args) != 0 {
					return opInfo{}, false
				}
				return c.returns(TypeStr, StopStr)
			},
			func(fg *funcGen, pc int, c *methodCall, self string) string {
				return fg.get(StopStr, pc, "aotrt.BytesHex(ts, %s)", self)
			},
		},
		"bytes.join": {
			func(st *state, c *methodCall) (opInfo, bool) {
				if !c.kinds(KindList) && !c.kinds(KindTuple) {
					return opInfo{}, false
				}
				return c.returns(TypeBytes, StopStr)
			},
			func(fg *funcGen, pc int, c *methodCall, self string) string {
				return fg.get(StopStr, pc, "aotrt.BytesJoin(ts, %s, %s)", self, c.data(fg, pc, 0))
			},
		},
		"bytearray.append": {
			func(st *state, c *methodCall) (opInfo, bool) {
				if !c.has(1, KindInt) {
					return opInfo{}, false
				}
				return c.returns(TypeNone, StopStr)
			},
			func(fg *funcGen, pc int, c *methodCall, self string) string {
				fg.do(StopStr, pc, "aotrt.ByteArrayAppend(ts, %s, %s)", self, c.intOr(fg, pc, 0, ""))
				return ""
			},
		},
		"bytearray.extend": {
			func(st *state, c *methodCall) (opInfo, bool) {
				if !c.kinds(KindBytes) && !c.kinds(KindByteArray) {
					return opInfo{}, false
				}
				return c.returns(TypeNone, StopStr)
			},
			func(fg *funcGen, pc int, c *methodCall, self string) string {
				fg.do(StopStr, pc, "aotrt.ByteArrayExtend(ts, %s, %s)", self, c.data(fg, pc, 0))
				return ""
			},
		},
		"bytearray.pop": {
			func(st *state, c *methodCall) (opInfo, bool) {
				if !c.has(0, KindInt) {
					return opInfo{}, false
				}
				return c.returns(TypeInt, StopIndex, StopStr)
			},
			func(fg *funcGen, pc int, c *methodCall, self string) string {
				// The byte first: nothing stops after the bytearray has changed.
				i, index := fg.temp("int64"), c.intOr(fg, pc, 0, "-1")
				fg.line("%s, %s = aotrt.ByteArrayItem(%s, %s)", i, fg.scratch("ok"), self, index)
				fg.stopIf(StopIndex, "!ok", pc)
				fg.do(StopStr, pc, "aotrt.ByteArrayPop(ts, %s, %s)", self, index)
				return i
			},
		},
		"bytearray.clear": {
			func(st *state, c *methodCall) (opInfo, bool) {
				if len(c.args) != 0 {
					return opInfo{}, false
				}
				return c.returns(TypeNone, StopStr)
			},
			func(fg *funcGen, pc int, c *methodCall, self string) string {
				fg.do(StopStr, pc, "aotrt.ByteArrayClear(ts, %s)", self)
				return ""
			},
		},
	})
}
