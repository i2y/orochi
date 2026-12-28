package aot

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/i2y/orochi/internal/bytecode"
)

// This file has the emitters of infer_cont.go: the operations on lists,
// tuples, dicts and sets.

// typeMethod returns the Go expression of the Value of a KindMethod.
func (fg *funcGen) typeMethod(t Type) string {
	typ, name, _ := strings.Cut(t.Name, ".")
	return fmt.Sprintf("aotrt.MethodOf(ts, %q, %q)", typ, name)
}

// boxes returns the Go expressions of the Values of the n registers from r
// on, each after a comma: the arguments that follow others.
func (fg *funcGen) boxes(pc int, r, n int32) string {
	var b strings.Builder
	for i := range n {
		b.WriteString(", " + fg.box(pc, int(r+i)))
	}
	return b.String()
}

// do writes the call of a function of aotrt whose result is whether it did
// its work, and the stop where it did not.
func (fg *funcGen) do(stop StopKind, pc int, format string, args ...any) {
	fg.stopIf(stop, "!"+fmt.Sprintf(format, args...), pc)
}

// get is do for a function that returns a Value too. It returns the variable
// of the Value, which holds until the next instruction.
func (fg *funcGen) get(stop StopKind, pc int, format string, args ...any) string {
	v := fg.temp("aotrt.Value")
	fg.line("%s, %s = "+format, append([]any{v, fg.scratch("ok")}, args...)...)
	fg.stopIf(stop, "!ok", pc)
	return v
}

// lenOf returns the Go expression of the length of the container in register
// r.
func (fg *funcGen) lenOf(pc, r int) string {
	name := map[Kind]string{KindList: "ListLen", KindTuple: "TupleLen", KindDict: "DictLen", KindSet: "SetLen", KindDeque: "DequeLen", KindStr: "StrLen", KindBytes: "BytesLen", KindByteArray: "ByteArrayLen"}[fg.kind(pc, r)]
	if name == "" {
		panic(fmt.Sprintf("aot: the length of %s at %d", fg.kind(pc, r), pc))
	}
	return "aotrt." + name + "(" + fg.data(pc, r) + ")"
}

func emitContainerConst(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	fg.assign(int(in.A), info.Writes[0].Type.Kind, fg.constant(int(in.B)))
	return nil
}

func emitBuild(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	name := "BuildTuple"
	if in.Op == bytecode.OpBuildList {
		name = "BuildList"
	}
	fg.assign(int(in.A), info.Writes[0].Type.Kind, fmt.Sprintf("aotrt.%s(%s)", name, strings.TrimPrefix(fg.boxes(pc, in.B, in.C), ", ")))
	return nil
}

func emitBuildMap(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	fg.assign(int(in.A), KindDict, fg.get(StopKey, pc, "aotrt.DictOf(ts%s)", fg.boxes(pc, in.B, 2*in.C)))
	return nil
}

func emitBuildSet(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	fg.assign(int(in.A), KindSet, fg.get(StopKey, pc, "aotrt.SetOf(ts%s)", fg.boxes(pc, in.B, in.C)))
	return nil
}

func emitExtend(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	name := map[bytecode.Op]string{bytecode.OpListExtend: "ListExtend", bytecode.OpSetUpdate: "SetUpdate", bytecode.OpDictUpdate: "DictUpdate"}[in.Op]
	fg.do(info.Stops[0], pc, "aotrt.%s(ts, %s, %s)", name, fg.data(pc, int(in.A)), fg.box(pc, int(in.B)))
	return nil
}

func emitGetItem(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	A, B, C := int(in.A), int(in.B), int(in.C)
	if s, ok := info.Data.(*slice); ok {
		return fg.slice(pc, A, B, strconv.FormatInt(s.start, 10), strconv.FormatInt(s.stop, 10), strconv.FormatInt(s.step, 10))
	}
	if fg.kind(pc, C) == KindSlice {
		return fg.slice(pc, A, B, fg.partVar(C, KindSlice, "lo"), fg.partVar(C, KindSlice, "hi"), fg.partVar(C, KindSlice, "st"))
	}
	t := info.Writes[0].Type
	var v string
	switch k := fg.kind(pc, B); k {
	case KindDict:
		v = fg.dictItem(pc, fg.data(pc, B), fg.box(pc, C))
	case KindDeque:
		v = fg.get(StopIndex, pc, "aotrt.DequeItem(%s, %s)", fg.data(pc, B), fg.intOf(pc, C))
	default:
		v = fg.item(pc, k, B, C)
	}
	fg.assign(A, t.Kind, fg.unbox(StopItemType, pc, t, v))
	return nil
}

// item writes the read of the item that the int in register C is the index of,
// of the list or tuple in register B, a stop where there is none, and returns the
// variable of its Value.
func (fg *funcGen) item(pc int, k Kind, B, C int) string {
	v := fg.temp("aotrt.Value")
	items, i := fg.itemAt(pc, k, B, C)
	fg.line("%s = %s[%s]", v, items, i)
	return v
}

// itemAt writes the test that the list or tuple in register B, of kind k, has the
// item that the int in register C is the index of, and returns the variables of
// its items and of the place among them.
func (fg *funcGen) itemAt(pc int, k Kind, B, C int) (items, i string) {
	items, i = fg.temp("[]aotrt.Value"), fg.temp("int64")
	index, x := fg.intOf(pc, C), fg.rangeOf(pc, C)
	fg.line("%s = aotrt.%sItems(%s)", items, seqName(k), fg.data(pc, B))
	switch {
	case x.lo >= 0:
		fg.line("%s = %s", i, index)
	case x.hi < 0:
		fg.line("%s = int64(len(%s)) + %s", i, items, index)
	default:
		fg.line("%s = aotrt.Index(%s, len(%s))", i, index, items)
	}
	fg.stopIf(StopIndex, fmt.Sprintf("uint64(%s) >= uint64(len(%s))", i, items), pc)
	return items, i
}

// dictItem writes the lookup of the Value key in the dict d, a stop where d
// does not have it, and returns the variable of its value.
func (fg *funcGen) dictItem(pc int, d, key string) string {
	v, found := fg.temp("aotrt.Value"), fg.temp("bool")
	fg.line("%s, %s, _ = aotrt.DictFind(ts, %s, %s)", v, found, d, key)
	fg.stopIf(StopKey, "!"+found, pc)
	return v
}

func emitStoreItem(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	A, B, C := int(in.A), int(in.B), int(in.C)
	if s, ok := info.Data.(*slice); ok {
		if s.step != 1 {
			fg.do(StopContainer, pc, "aotrt.ListSetSteps(ts, %s, %d, %d, %d, %s)", fg.data(pc, A), s.start, s.stop, s.step, fg.data(pc, C))
			return nil
		}
		fg.do(StopContainer, pc, "aotrt.ListSetSlice(ts, %s, %d, %d, %s)", fg.data(pc, A), s.start, s.stop, fg.data(pc, C))
		return nil
	}
	if fg.kind(pc, B) == KindSlice {
		fg.do(StopContainer, pc, "aotrt.ListSetSteps(ts, %s, %s, %s, %s, %s)", fg.data(pc, A),
			fg.partVar(B, KindSlice, "lo"), fg.partVar(B, KindSlice, "hi"), fg.partVar(B, KindSlice, "st"), fg.data(pc, C))
		return nil
	}
	if fg.kind(pc, A) == KindDict {
		fg.do(StopKey, pc, "aotrt.DictStore(ts, %s, %s, %s)", fg.data(pc, A), fg.box(pc, B), fg.box(pc, C))
		return nil
	}
	if fg.kind(pc, A) == KindDeque {
		fg.do(StopIndex, pc, "aotrt.DequeSetItem(%s, %s, %s)", fg.data(pc, A), fg.intOf(pc, B), fg.box(pc, C))
		return nil
	}
	items, i := fg.itemAt(pc, KindList, A, B)
	fg.line("%s[%s] = %s", items, i, fg.box(pc, C))
	return nil
}

func emitDeleteItem(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	A, B := int(in.A), int(in.B)
	if s, ok := info.Data.(*slice); ok {
		fg.do(StopContainer, pc, "aotrt.ListDelSlice(ts, %s, %d, %d)", fg.data(pc, A), s.start, s.stop)
		return nil
	}
	if fg.kind(pc, B) == KindSlice {
		fg.do(StopContainer, pc, "aotrt.ListDelSlice(ts, %s, %s, %s)", fg.data(pc, A), fg.partVar(B, KindSlice, "lo"), fg.partVar(B, KindSlice, "hi"))
		return nil
	}
	if fg.kind(pc, A) == KindDict {
		fg.do(StopKey, pc, "aotrt.DictDelete(ts, %s, %s)", fg.data(pc, A), fg.box(pc, B))
		return nil
	}
	fg.do(StopIndex, pc, "aotrt.ListDelete(ts, %s, %s)", fg.data(pc, A), fg.intOf(pc, B))
	return nil
}

// emitUnpack tests the length and each item before it writes the targets,
// since the sequence may be in one of them.
func emitUnpack(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	A, B, C := int(in.A), int(in.B), int(in.C)
	k := fg.kind(pc, B)
	seq := fg.data(pc, B)
	fg.stopIf(StopUnpackLength, fmt.Sprintf("aotrt.%sLen(%s) != %d", seqName(k), seq, C), pc)
	xs := make([]string, C)
	for i := range xs {
		t := info.Writes[i].Type
		v := fmt.Sprintf("aotrt.%sAt(%s, %d)", seqName(k), seq, i)
		if t.Kind.IsAny() {
			x := fg.temp("aotrt.Value")
			fg.line("%s = %s", x, v)
			v = x
		}
		xs[i] = fg.unbox(StopItemType, pc, t, v)
	}
	for i, x := range xs {
		fg.assign(A+i, info.Writes[i].Type.Kind, x)
	}
	return nil
}

func emitAppend(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	c, x := fg.data(pc, int(in.A)), fg.box(pc, int(in.B))
	switch in.Op {
	case bytecode.OpListAppend:
		fg.do(StopContainer, pc, "aotrt.ListPush(ts, %s, %s)", c, x)
	case bytecode.OpSetAdd:
		fg.do(StopKey, pc, "aotrt.SetPut(ts, %s, %s)", c, x)
	default:
		fg.do(StopKey, pc, "aotrt.DictStore(ts, %s, %s, %s)", c, x, fg.box(pc, int(in.C)))
	}
	return nil
}

// slice writes A = B[lo:hi:step] of a list or a tuple.
func (fg *funcGen) slice(pc, A, B int, lo, hi, step string) error {
	k := fg.kind(pc, B)
	fg.assign(A, k, fg.get(StopContainer, pc, "aotrt.%sSlice(ts, %s, %s, %s, %s)", seqName(k), fg.data(pc, B), lo, hi, step))
	return nil
}

// bounds returns the Go expressions of the bounds of a slice in the registers
// r and r+1.
func (fg *funcGen) bounds(pc, r int) (lo, hi string) {
	lo, hi = "0", "math.MaxInt64"
	if fg.kind(pc, r) != KindNone {
		lo = fg.intOf(pc, r)
	}
	if fg.kind(pc, r+1) != KindNone {
		return lo, fg.intOf(pc, r+1)
	}
	fg.g.useMath = true
	return lo, hi
}

func emitSlice(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	lo, hi := fg.bounds(pc, int(in.C))
	return fg.slice(pc, int(in.A), int(in.B), lo, hi, "1")
}

func emitStoreSlice(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	lo, hi := fg.bounds(pc, int(in.B))
	fg.do(StopContainer, pc, "aotrt.ListSetSlice(ts, %s, %s, %s, %s)", fg.data(pc, int(in.A)), lo, hi, fg.data(pc, int(in.C)))
	return nil
}

func emitIn(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	B, C := int(in.B), int(in.C)
	not := in.Op == bytecode.OpNotIn
	if ints, ok := info.Data.([]bytecode.Const); ok {
		x := fg.data(pc, B)
		tests := make([]string, len(ints))
		for i, c := range ints {
			tests[i] = fmt.Sprintf("%s == %d", x, c.Int)
		}
		e := strings.Join(tests, " || ")
		if not {
			e = "!(" + e + ")"
		}
		fg.assign(int(in.A), KindBool, e)
		return nil
	}
	found := fg.temp("bool")
	switch fg.kind(pc, C) {
	case KindList, KindTuple:
		fg.line("%s, %s = aotrt.SeqHas(ts, %s, %s)", found, fg.scratch("ok"), fg.data(pc, C), fg.box(pc, B))
	case KindDict:
		fg.line("_, %s, %s = aotrt.DictFind(ts, %s, %s)", found, fg.scratch("ok"), fg.data(pc, C), fg.box(pc, B))
	default:
		// A set, or a constant frozenset.
		fg.line("%s, %s = aotrt.SetHas(ts, %s, %s)", found, fg.scratch("ok"), fg.data(pc, C), fg.box(pc, B))
	}
	fg.stopIf(info.Stops[0], "!ok", pc)
	if not {
		found = "!" + found
	}
	fg.assign(int(in.A), KindBool, found)
	return nil
}

func emitContainerCompare(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	r := fg.temp("bool")
	if fg.kind(pc, int(in.B)) == KindDeque {
		fg.line("%s, %s = aotrt.DequeEqual(%s, %s)", r, fg.scratch("ok"), fg.data(pc, int(in.B)), fg.data(pc, int(in.C)))
		fg.stopIf(StopContainer, "!ok", pc)
		if in.Op == bytecode.OpNe {
			r = "!" + r
		}
		fg.assign(int(in.A), KindBool, r)
		return nil
	}
	fg.line("%s, %s = aotrt.CompareSafe(ts, aotrt.%s, %s, %s)", r, fg.scratch("ok"), compareOps[in.Op].cmp, fg.box(pc, int(in.B)), fg.box(pc, int(in.C)))
	fg.stopIf(StopContainer, "!ok", pc)
	fg.assign(int(in.A), KindBool, r)
	return nil
}

func emitContainerBinary(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	A, B, C := int(in.A), int(in.B), int(in.C)
	k := info.Writes[0].Type.Kind
	inPlace := in.Op != binaryBase(in.Op) && k == KindList
	if binaryBase(in.Op) == bytecode.OpAdd {
		if inPlace {
			fg.do(StopContainer, pc, "aotrt.ListExtend(ts, %s, %s)", fg.data(pc, B), fg.data(pc, C))
			fg.assign(A, k, fg.data(pc, B))
			return nil
		}
		fg.assign(A, k, fg.get(StopContainer, pc, "aotrt.%sConcat(ts, %s, %s)", seqName(k), fg.data(pc, B), fg.data(pc, C)))
		return nil
	}
	if fg.kind(pc, B) != k {
		B, C = C, B
	}
	if inPlace {
		fg.do(StopContainer, pc, "aotrt.ListRepeatInPlace(ts, %s, %s)", fg.data(pc, B), fg.intOf(pc, C))
		fg.assign(A, k, fg.data(pc, B))
		return nil
	}
	fg.assign(A, k, fg.get(StopContainer, pc, "aotrt.%sRepeat(ts, %s, %s)", seqName(k), fg.data(pc, B), fg.intOf(pc, C)))
	return nil
}
