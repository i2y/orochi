package aot

import (
	"math"

	"github.com/i2y/orochi/internal/bytecode"
)

// This file has the rules of the operations on lists, tuples, dicts and sets:
// what each accepts, its types and its stops. gen_cont.go has the emitters,
// methods.go the calls of the methods.
//
// All of them are typed operations (opTyped): the functions of aotrt/cont.go
// that they call run no Python code and raise nothing, and the code stops
// before the instruction where these functions leave it to the interpreter.
// A container is of exactly its type, for its kind is proven; its items are
// what they are, and each one that the code reads is tested (StopItemType),
// unless its type is one that any object can have.

var containerRules = []rule{
	{constOps, inferContainerConst, emitContainerConst},
	{ops(bytecode.OpBuildTuple, bytecode.OpBuildList), inferBuild, emitBuild},
	{ops(bytecode.OpBuildMap), inferBuildMap, emitBuildMap},
	{ops(bytecode.OpBuildSet), inferBuildSet, emitBuildSet},
	{ops(bytecode.OpListExtend, bytecode.OpSetUpdate, bytecode.OpDictUpdate), inferExtend, emitExtend},
	{ops(bytecode.OpGetItem), inferGetItem, emitGetItem},
	{ops(bytecode.OpStoreItem), inferStoreItem, emitStoreItem},
	{ops(bytecode.OpDeleteItem), inferDeleteItem, emitDeleteItem},
	{ops(bytecode.OpListAppend, bytecode.OpSetAdd, bytecode.OpMapAdd), inferAppend, emitAppend},
	{ops(bytecode.OpBinarySlice), inferSlice, emitSlice},
	{ops(bytecode.OpStoreSlice), inferStoreSlice, emitStoreSlice},
	{ops(bytecode.OpUnpackSequence), inferUnpack, emitUnpack},
	{ops(bytecode.OpIn, bytecode.OpNotIn), inferIn, emitIn},
	{ops(bytecode.OpNot), inferSizedNot, emitNot},
	{ops(bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse), inferSizedJump, emitJumpIf},
	{comparisons, inferContainerCompare, emitContainerCompare},
	{binaryOps, inferContainerBinary, emitContainerBinary},
}

// isSized reports whether the values of kind k are true when they are not
// empty.
func isSized(k Kind) bool {
	switch k {
	case KindList, KindTuple, KindDict, KindSet, KindDeque, KindBytes, KindByteArray:
		return true
	}
	return false
}

// canBeKey reports whether a value of kind k can be the key of a dict or an
// item of a set. The hash of a list, a dict, a set, a deque or a bytearray
// raises.
func canBeKey(k Kind) bool {
	return k.IsData() && k != KindList && k != KindDict && k != KindSet && k != KindDeque && k != KindByteArray
}

// itemStops are stops and the test of an item of the type t, if it has one.
func itemStops(t Type, stops ...StopKind) []StopKind {
	if !t.Kind.IsAny() {
		stops = append(stops, StopItemType)
	}
	return stops
}

// index returns the constant int that the register r holds, when the code
// just loaded one.
func (st *state) index(r int32) (int64, bool) {
	c, ok := st.constant(r)
	return c.Int, ok && c.Kind == bytecode.ConstInt && c.Big == nil
}

// Constants and displays.

// inferContainerConst accepts the constants that are objects: compiled code
// loads the one of the code object.
func inferContainerConst(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	if in.Op != bytecode.OpLoadConst {
		return opInfo{}, false
	}
	switch c := st.a.co.Consts[in.B]; c.Kind {
	case bytecode.ConstTuple, bytecode.ConstFrozenset, bytecode.ConstSlice:
		return opInfo{Writes: []regType{{in.A, constType(c)}}}, true
	}
	return opInfo{}, false
}

func inferBuild(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	items := make([]Type, in.C)
	for i := range items {
		t, ok := st.data(in.B + int32(i))
		if !ok {
			return opInfo{}, false
		}
		items[i] = t
	}
	t := TupleOfItems(items...)
	if in.Op == bytecode.OpBuildTuple {
		return opInfo{Writes: []regType{{in.A, t}}}, true
	}
	t, learns := st.made(KindList, Type{}, *t.Elem)
	return opInfo{Writes: []regType{{in.A, t}}, Learns: learns}, true
}

func inferBuildMap(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	var key, elem Type
	for i := range in.C {
		k, ok := st.data(in.B + 2*i)
		if !ok {
			return opInfo{}, false
		}
		v, ok := st.data(in.B + 2*i + 1)
		if !ok {
			return opInfo{}, false
		}
		if !canBeKey(k.Kind) {
			return st.refuse(ReasonOperandTypes, "a dict display with a key of %s", k)
		}
		key, elem = Join(key, k), Join(elem, v)
	}
	t, learns := st.made(KindDict, key, elem)
	return opInfo{Writes: []regType{{in.A, t}}, Stops: []StopKind{StopKey}, Learns: learns}, true
}

func inferBuildSet(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	var elem Type
	for i := range in.C {
		t, ok := st.data(in.B + i)
		if !ok {
			return opInfo{}, false
		}
		if !canBeKey(t.Kind) {
			return st.refuse(ReasonOperandTypes, "a set display with an item of %s", t)
		}
		elem = Join(elem, t)
	}
	t, learns := st.made(KindSet, Type{}, elem)
	return opInfo{Writes: []regType{{in.A, t}}, Stops: []StopKind{StopKey}, Learns: learns}, true
}

// inferExtend accepts the instructions that add the items of a constant, or
// of [*a, *b], to the container that a display makes.
func inferExtend(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	c, from := st.typ(in.A), st.typ(in.B)
	switch in.Op {
	case bytecode.OpListExtend:
		if c.Kind == KindList && (from.Kind == KindList || from.Kind == KindTuple) {
			return opInfo{Stops: []StopKind{StopContainer}, Learns: []learned{{Into: c, Elem: *from.Elem}}}, true
		}
	case bytecode.OpSetUpdate:
		if elem, ok := st.setItems(in.B, from); ok && c.Kind == KindSet {
			return opInfo{Stops: []StopKind{StopKey}, Learns: []learned{{Into: c, Elem: elem}}}, true
		}
	case bytecode.OpDictUpdate:
		if c.Kind == KindDict && from.Kind == KindDict {
			return opInfo{Stops: []StopKind{StopKey}, Learns: []learned{{Into: c, Key: *from.Key, Elem: *from.Elem}}}, true
		}
	}
	return st.refuseTypes(ReasonContainer, []int32{in.B}, "a display with the items of %s", from)
}

// setItems returns the type of the items that register r, of the type t, adds
// to a set, when it is a list, a tuple, a set or a constant frozenset.
func (st *state) setItems(r int32, t Type) (Type, bool) {
	switch t.Kind {
	case KindList, KindTuple, KindSet:
		return *t.Elem, true
	}
	if c, ok := st.constant(r); ok && c.Kind == bytecode.ConstFrozenset {
		return itemsType(c), true
	}
	return Type{}, false
}

// itemsType is the join of the types of the items of the constant c.
func itemsType(c bytecode.Const) Type {
	var t Type
	for _, x := range c.Items {
		t = Join(t, constType(x))
	}
	return t
}

// Items.

func inferGetItem(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	c, k := st.typ(in.B), st.typ(in.C)
	switch c.Kind {
	case KindList, KindTuple:
		if s, ok := st.constSlice(in.C); ok {
			return st.sliced(in.A, c, s)
		}
		if k.Kind == KindSlice {
			return st.sliced(in.A, c, nil)
		}
		if k.Kind != KindInt && k.Kind != KindBool {
			return st.refuseTypes(ReasonContainer, []int32{in.C}, "a subscript of %s by %s (only by an int)", c, k)
		}
		elem := *c.Elem
		if i, ok := st.index(in.C); ok && c.Items != nil {
			if i < 0 {
				i += int64(len(c.Items))
			}
			if i >= 0 && i < int64(len(c.Items)) {
				elem = c.Items[i]
			}
		}
		t, ok := st.item(c, elem)
		if !ok {
			return notYet, true
		}
		return opInfo{Writes: []regType{{in.A, t}}, Stops: itemStops(t, StopIndex)}, true
	case KindDict:
		if !canBeKey(k.Kind) {
			return st.refuseTypes(ReasonContainer, []int32{in.C}, "a subscript of %s by %s", c, k)
		}
		t, ok := st.item(c, *c.Elem)
		if !ok {
			return notYet, true
		}
		return opInfo{Writes: []regType{{in.A, t}}, Stops: itemStops(t, StopKey)}, true
	case KindDeque:
		if k.Kind != KindInt && k.Kind != KindBool {
			return st.refuseTypes(ReasonContainer, []int32{in.C}, "a subscript of %s by %s (only by an int)", c, k)
		}
		t, ok := st.item(c, *c.Elem)
		if !ok {
			return notYet, true
		}
		return opInfo{Writes: []regType{{in.A, t}}, Stops: itemStops(t, StopIndex)}, true
	}
	return st.refuseTypes(ReasonContainer, []int32{in.B}, "a subscript of %s (only of a list, a tuple, a dict or a deque)", c)
}

func inferStoreItem(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	c, k := st.typ(in.A), st.typ(in.B)
	v, ok := st.data(in.C)
	if !ok {
		return opInfo{}, false
	}
	switch c.Kind {
	case KindList:
		if s, ok := st.constSlice(in.B); ok {
			return st.storeSlice(c, v, s)
		}
		if k.Kind == KindSlice {
			return st.storeSlice(c, v, nil)
		}
		if k.Kind != KindInt && k.Kind != KindBool {
			return st.refuseTypes(ReasonContainer, []int32{in.B}, "an item assignment of %s by %s (only by an int)", c, k)
		}
		return opInfo{Stops: []StopKind{StopIndex}, Learns: []learned{{Into: c, Elem: v}}}, true
	case KindDict:
		if !canBeKey(k.Kind) {
			return st.refuseTypes(ReasonContainer, []int32{in.B}, "an item assignment of %s by %s", c, k)
		}
		return opInfo{Stops: []StopKind{StopKey}, Learns: []learned{{Into: c, Key: k, Elem: v}}}, true
	case KindDeque:
		if k.Kind != KindInt && k.Kind != KindBool {
			return st.refuseTypes(ReasonContainer, []int32{in.B}, "an item assignment of %s by %s (only by an int)", c, k)
		}
		return opInfo{Stops: []StopKind{StopIndex}, Learns: []learned{{Into: c, Elem: v}}}, true
	}
	return st.refuseTypes(ReasonContainer, []int32{in.A}, "an item assignment of %s (only of a list, a dict or a deque)", c)
}

func inferDeleteItem(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	c, k := st.typ(in.A), st.typ(in.B)
	switch {
	case c.Kind == KindList && (k.Kind == KindInt || k.Kind == KindBool):
		return opInfo{Stops: []StopKind{StopIndex}}, true
	case c.Kind == KindList && k.Kind == KindSlice:
		return opInfo{Stops: []StopKind{StopContainer}}, true
	case c.Kind == KindList:
		if s, ok := st.constSlice(in.B); ok && s.step == 1 {
			return opInfo{Stops: []StopKind{StopContainer}, Data: s}, true
		}
	case c.Kind == KindDict && canBeKey(k.Kind):
		return opInfo{Stops: []StopKind{StopKey}}, true
	}
	return st.refuseTypes(ReasonContainer, []int32{in.A, in.B}, "an item deletion of %s by %s", c, k)
}

func inferUnpack(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	c := st.typ(in.B)
	if c.Kind != KindList && c.Kind != KindTuple {
		return st.refuseTypes(ReasonContainer, []int32{in.B}, "unpacking of %s (only of a list or a tuple)", c)
	}
	info := opInfo{Stops: []StopKind{StopUnpackLength}}
	tested := false
	for i := range in.C {
		elem := *c.Elem
		if len(c.Items) == int(in.C) {
			elem = c.Items[i]
		}
		t, ok := st.item(c, elem)
		if !ok {
			return notYet, true
		}
		tested = tested || !t.Kind.IsAny()
		info.Writes = append(info.Writes, regType{in.A + i, t})
	}
	if tested {
		info.Stops = append(info.Stops, StopItemType)
	}
	return info, true
}

// inferAppend accepts what a display with a starred item, and the loop of a
// comprehension, do to their result.
func inferAppend(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	c := st.typ(in.A)
	item, ok := st.data(in.B)
	if !ok {
		return opInfo{}, false
	}
	switch {
	case in.Op == bytecode.OpListAppend && c.Kind == KindList:
		return opInfo{Stops: []StopKind{StopContainer}, Learns: []learned{{Into: c, Elem: item}}}, true
	case in.Op == bytecode.OpSetAdd && c.Kind == KindSet && canBeKey(item.Kind):
		return opInfo{Stops: []StopKind{StopKey}, Learns: []learned{{Into: c, Elem: item}}}, true
	case in.Op == bytecode.OpMapAdd && c.Kind == KindDict && canBeKey(item.Kind):
		if v, ok := st.data(in.C); ok {
			return opInfo{Stops: []StopKind{StopKey}, Learns: []learned{{Into: c, Key: item, Elem: v}}}, true
		}
	}
	return st.refuse(ReasonContainer, "a display or a comprehension that adds %s to %s", item, c)
}

// Slices.

// slice are the bounds of a constant slice, as aotrt.ListSlice takes them.
type slice struct{ start, stop, step int64 }

// constSlice returns the bounds of the constant slice of ints that register r
// holds, when the code just loaded one.
func (st *state) constSlice(r int32) (*slice, bool) {
	c, ok := st.constant(r)
	if !ok || c.Kind != bytecode.ConstSlice || len(c.Items) != 3 {
		return nil, false
	}
	s := &slice{0, math.MaxInt64, 1}
	bounds := [3]*int64{&s.start, &s.stop, &s.step}
	// The step first, which decides what a bound that is left out is.
	for _, i := range [3]int{2, 0, 1} {
		switch x := c.Items[i]; {
		case x.Kind == bytecode.ConstNone:
		case x.Kind == bytecode.ConstInt && x.Big == nil && (i != 2 || x.Int != 0):
			*bounds[i] = x.Int
		default:
			return nil, false
		}
		if i == 2 && s.step < 0 {
			s.start, s.stop = math.MaxInt64, math.MinInt64
		}
	}
	return s, true
}

// sliced is the opInfo of A = c[s] of a list or a tuple. s is nil for bounds
// in registers.
func (st *state) sliced(A int32, c Type, s *slice) (opInfo, bool) {
	t := TupleOf(*c.Elem)
	var learns []learned
	if c.Kind == KindList {
		t, learns = st.remade(c)
	}
	info := opInfo{Writes: []regType{{A, t}}, Stops: []StopKind{StopContainer}, Learns: learns}
	if s != nil {
		info.Data = s
	}
	return info, true
}

// storeSlice is the opInfo of c[s] = v of a list. s is nil for bounds in
// registers.
func (st *state) storeSlice(c, v Type, s *slice) (opInfo, bool) {
	if v.Kind != KindList && v.Kind != KindTuple {
		return st.refuse(ReasonContainer, "a slice assignment of %s (only of a list or a tuple)", v)
	}
	info := opInfo{Stops: []StopKind{StopContainer}, Learns: []learned{{Into: c, Elem: *v.Elem}}}
	if s != nil {
		info.Data = s
	}
	return info, true
}

// bounds reports whether the n registers from r on hold bounds that compiled
// code knows: ints or None.
func (st *state) bounds(r, n int32) bool {
	for r := r; n > 0; r, n = r+1, n-1 {
		if k := st.typ(r).Kind; k != KindInt && k != KindBool && k != KindNone {
			st.refuseTypes(ReasonContainer, []int32{r}, "a slice with the bound %s", st.typ(r))
			return false
		}
	}
	return true
}

func inferSlice(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	c := st.typ(in.B)
	if c.Kind != KindList && c.Kind != KindTuple {
		return st.refuseTypes(ReasonContainer, []int32{in.B}, "a slice of %s", c)
	}
	if !st.bounds(in.C, 2) {
		return opInfo{}, false
	}
	return st.sliced(in.A, c, nil)
}

func inferStoreSlice(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	c := st.typ(in.A)
	if c.Kind != KindList {
		return st.refuseTypes(ReasonContainer, []int32{in.A}, "a slice assignment to %s", c)
	}
	v, ok := st.data(in.C)
	if !ok || !st.bounds(in.B, 2) {
		return opInfo{}, false
	}
	return st.storeSlice(c, v, nil)
}

// Tests.

// inferIn accepts x in c for the containers whose items compiled code can
// compare with x.
func inferIn(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	x, ok := st.data(in.B)
	if !ok {
		return opInfo{}, false
	}
	c := st.typ(in.C)
	info := opInfo{Writes: []regType{{in.A, TypeBool}}}
	switch {
	case c.Kind == KindList || c.Kind == KindTuple:
		if k, ok := st.constant(in.C); ok && x.Kind == KindInt && allInts(k) {
			// An int is in it when it is one of the ints.
			info.Data = k.Items
			return info, true
		}
		info.Stops = []StopKind{StopContainer}
		return info, true
	case (c.Kind == KindDict || c.Kind == KindSet) && canBeKey(x.Kind):
		info.Stops = []StopKind{StopKey}
		return info, true
	}
	if k, ok := st.constant(in.C); ok && k.Kind == bytecode.ConstFrozenset && canBeKey(x.Kind) {
		info.Stops = []StopKind{StopKey}
		return info, true
	}
	return st.refuseTypes(ReasonContainer, []int32{in.C}, "in or not in of %s and %s", x, c)
}

// allInts reports whether c is a constant tuple of a few ints.
func allInts(c bytecode.Const) bool {
	if c.Kind != bytecode.ConstTuple || len(c.Items) == 0 || len(c.Items) > 8 {
		return false
	}
	for _, x := range c.Items {
		if x.Kind != bytecode.ConstInt || x.Big != nil {
			return false
		}
	}
	return true
}

func inferSizedNot(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	return opInfo{Writes: []regType{{in.A, TypeBool}}}, isSized(st.typ(in.B).Kind)
}

func inferSizedJump(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	return opInfo{}, isSized(st.typ(in.A).Kind)
}

// inferContainerCompare accepts the comparisons of two lists or two tuples,
// and the equality of one with a value of another type.
func inferContainerCompare(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	l, r := st.typ(in.B), st.typ(in.C)
	if eq := in.Op == bytecode.OpEq || in.Op == bytecode.OpNe; eq && l.Kind == KindDeque && r.Kind == KindDeque {
		return opInfo{Writes: []regType{{in.A, TypeBool}}, Stops: []StopKind{StopContainer}}, true
	}
	comparable := func(k Kind) bool { return k == KindList || k == KindTuple }
	if !comparable(l.Kind) && !comparable(r.Kind) {
		return opInfo{}, false
	}
	switch eq := in.Op == bytecode.OpEq || in.Op == bytecode.OpNe; {
	case l.Kind == r.Kind:
	case eq && (comparable(l.Kind) || l.Kind.IsScalar()) && (comparable(r.Kind) || r.Kind.IsScalar()):
	default:
		return opInfo{}, false
	}
	return opInfo{Writes: []regType{{in.A, TypeBool}}, Stops: []StopKind{StopContainer}}, true
}

// inferContainerBinary accepts the concatenation and the repetition of lists
// and tuples, in place too.
func inferContainerBinary(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	l, r := st.typ(in.B), st.typ(in.C)
	info := opInfo{Stops: []StopKind{StopContainer}}
	result := func(t Type, learns ...learned) (opInfo, bool) {
		info.Writes, info.Learns = []regType{{in.A, t}}, learns
		return info, true
	}
	isInt := func(t Type) bool { return t.Kind == KindInt || t.Kind == KindBool }
	switch in.Op {
	case bytecode.OpAdd:
		if l.Kind == r.Kind && (l.Kind == KindList || l.Kind == KindTuple) {
			if l.Kind == KindTuple {
				if l.Items != nil && r.Items != nil {
					return result(TupleOfItems(append(append([]Type(nil), l.Items...), r.Items...)...))
				}
				return result(TupleOf(Join(*l.Elem, *r.Elem)))
			}
			t, learns := st.made(KindList, Type{}, Join(*l.Elem, *r.Elem))
			return result(t, learns...)
		}
	case bytecode.OpInplaceAdd:
		switch {
		case l.Kind == KindList && (r.Kind == KindList || r.Kind == KindTuple):
			return result(l, learned{Into: l, Elem: *r.Elem})
		case l.Kind == KindTuple && r.Kind == KindTuple:
			return result(TupleOf(Join(*l.Elem, *r.Elem)))
		}
	case bytecode.OpMultiply, bytecode.OpInplaceMultiply:
		if isInt(l) && in.Op == bytecode.OpMultiply {
			l, r = r, l
		}
		if !isInt(r) {
			break
		}
		switch {
		case l.Kind == KindList && in.Op == bytecode.OpInplaceMultiply:
			return result(l)
		case l.Kind == KindList:
			t, learns := st.remade(l)
			return result(t, learns...)
		case l.Kind == KindTuple:
			return result(TupleOf(*l.Elem))
		}
	}
	return opInfo{}, false
}
