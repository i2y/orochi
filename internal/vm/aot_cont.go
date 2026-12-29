package vm

import (
	"math"
	"strings"
	"unsafe"
)

// The operations of compiled code on exact lists and tuples, and the
// comparisons and hashes that they, dicts and sets need. They run no Python
// code, and they raise nothing: where the interpreter would do one of the
// two, or finds no memory, they report ok false with nothing done, and
// compiled code leaves the instruction to the interpreter. So frameless code
// may use all of them.
//
// They do not look at the eval breaker either, as the methods of the
// interpreter do where a list of thousands of items grows: another thread
// must not run inside of an operation, and compiled code looks at it at the
// back edge of a loop and at each call.
//
// orochi: none of this is CPython's.

// aotDone returns v, the result of a function that raises for want of memory
// alone, and whether there is one; there is no exception after it.
func aotDone(ts *ThreadState, v Value) (Value, bool) {
	if v.IsNULL() {
		PyErr_Clear(ts)
		return NULL, false
	}
	return v, true
}

// aotDid is aotDone for a function whose result is 0, or -1 when it raised.
func aotDid(ts *ThreadState, r int) bool {
	if r < 0 {
		PyErr_Clear(ts)
		return false
	}
	return true
}

// aotClass is what kind of value compiled code can compare and hash without
// running Python code. Of the builtin types the exact ones alone count: a
// subclass can have methods of its own.
type aotClass uint8

const (
	aotOther  aotClass = iota // none of these
	aotNumber                 // an int, a float or a bool
	aotNone
	aotStr
	aotBytes
	aotTuple
	aotList
	aotFrozenset
	aotPlain // an object of a class that leaves == and hash to object: its identity
)

// aotClassOf returns the class of v, or aotOther where aotClassOfRest says which
// it is. Go inlines it only as long as it is no larger than this, and it is asked
// for each value that is compared.
func aotClassOf(v Value) aotClass {
	switch v.O {
	case nil:
		return aotOther
	case smallIntObject, floatObject, Py_True.O, Py_False.O:
		return aotNumber
	case Py_None.O:
		return aotNone
	}
	switch v.O.ObType {
	case &PyUnicode_Type:
		return aotStr
	case &PyLong_Type:
		return aotNumber
	case &PyTuple_Type:
		return aotTuple
	case &PyList_Type:
		return aotList
	case &PyBytes_Type:
		return aotBytes
	}
	return aotOther
}

// aotClassOfRest returns the class of a v for which aotClassOf is aotOther:
// aotFrozenset, aotPlain or, for any other value, aotOther.
func aotClassOfRest(v Value) aotClass {
	if v.O == nil {
		return aotOther
	}
	tp := v.O.ObType
	switch {
	case tp == &PyFrozenSet_Type:
		return aotFrozenset
	case slotIs(&tp.TpRichcompare, object_richcompare) && slotIs(&tp.TpHash, PyObject_GenericHash):
		return aotPlain
	}
	return aotOther
}

// aotMaxDepth is how deep the tuples and lists are nested that compiled code
// compares and hashes. The interpreter does the others, and those that hold
// themselves.
const aotMaxDepth = 8

// aotItems returns the items of an exact list or tuple.
func aotItems(v Value) []Value {
	if v.O.ObType == &PyTuple_Type {
		return asTuple(v).ObItem
	}
	return asList(v).ObItem
}

// AOTSame is what an operation on a container finds for two items or keys
// (PyObject_RichCompareBool with Py_EQ): whether they are one object or
// equal. ok is false when the comparison can run Python code or raise.
func AOTSame(ts *ThreadState, a, b Value) (eq, ok bool) {
	if Is(a, b) {
		return true, true
	}
	if a.O == smallIntObject && b.O == smallIntObject {
		return false, true
	}
	return aotCompare(ts, Py_EQ, a, b, 0)
}

// AOTCompareSafe is the comparison op (Py_LT, ...) of a and b, where ok is
// false when it can run Python code or raise: when one of them is no exact
// int, float, bool, None, str, bytes, no object that is equal to itself only,
// and no tuple or list of these.
func AOTCompareSafe(ts *ThreadState, op int, a, b Value) (r, ok bool) {
	return aotCompare(ts, op, a, b, 0)
}

// aotCompare is AOTCompareSafe for values that are items of depth containers
// in one another.
func aotCompare(ts *ThreadState, op int, a, b Value, depth int) (r, ok bool) {
	ca, cb := aotClassOf(a), aotClassOf(b)
	if ca == aotOther || cb == aotOther {
		return aotCompareRest(ts, op, a, b, ca, cb)
	}
	if ca != cb {
		// Two values that do not know each other are not equal. With the
		// option -b, bytes and a str or an int are a warning.
		if op != Py_EQ && op != Py_NE || (ca == aotBytes || cb == aotBytes) && _Py_GetConfig(ts).BytesWarning != 0 {
			return false, false
		}
		return op == Py_NE, true
	}
	switch ca {
	case aotNumber:
		return aotCompareNumbers(op, a, b)
	case aotNone:
		return op == Py_EQ, op == Py_EQ || op == Py_NE
	case aotStr:
		x, y := asStr(a), asStr(b)
		if op == Py_EQ || op == Py_NE {
			return unicode_eq(x, y) == (op == Py_EQ), true
		}
		return aotOrdered(op, int64(unicode_compare(x, y)), 0), true
	case aotBytes:
		return aotOrdered(op, int64(strings.Compare(asBytes(a).obSval, asBytes(b).obSval)), 0), true
	}
	return aotCompareItems(ts, op, a, b, depth)
}

// aotCompareRest is aotCompare for the classes ca and cb of aotClassOf, one of
// which is aotOther. An object of these is equal to itself only, but for a
// frozenset.
func aotCompareRest(ts *ThreadState, op int, a, b Value, ca, cb aotClass) (r, ok bool) {
	if ca == aotOther {
		ca = aotClassOfRest(a)
	}
	if cb == aotOther {
		cb = aotClassOfRest(b)
	}
	same := Is(a, b)
	switch {
	case ca == aotOther || cb == aotOther || op != Py_EQ && op != Py_NE:
		return false, false
	case (ca == aotBytes || cb == aotBytes) && _Py_GetConfig(ts).BytesWarning != 0:
		return false, false
	case ca == aotFrozenset && cb == aotFrozenset && !same && asSet(a).used == asSet(b).used:
		return false, false // their items are compared, with their methods
	}
	return same == (op == Py_EQ), true
}

// aotCompareNumbers is aotCompare for ints, floats and bools.
func aotCompareNumbers(op int, a, b Value) (r, ok bool) {
	if a.O == Py_True.O || a.O == Py_False.O {
		a = MakeInt(int64(b2i(a.O == Py_True.O)))
	}
	if b.O == Py_True.O || b.O == Py_False.O {
		b = MakeInt(int64(b2i(b.O == Py_True.O)))
	}
	if r, ok := AOTQuickCompare(op, a, b); ok {
		return r, ok
	}
	switch {
	case a.O != floatObject && b.O != floatObject:
		return aotOrdered(op, int64(long_compare(a, b)), 0), true
	case a.O == floatObject:
		return aotCompareFloatLong(op, a.inlineFloat(), b), true
	}
	return aotCompareFloatLong(aotReflected(op), b.inlineFloat(), a), true
}

// aotReflected is the op with which b op a is a op b.
func aotReflected(op int) int {
	switch op {
	case Py_LT:
		return Py_GT
	case Py_LE:
		return Py_GE
	case Py_GT:
		return Py_LT
	case Py_GE:
		return Py_LE
	}
	return op
}

// aotCompareFloatLong is x op i for a float and an int that no float64 may
// hold.
func aotCompareFloatLong(op int, x float64, i Value) bool {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return aotOrdered(op, x, 0)
	}
	// The floor of a float is an int, and x is above it when it has more.
	f := math.Floor(x)
	c := long_compare(PyLong_FromDouble(nil, f), i)
	if c == 0 && x > f {
		c = 1
	}
	return aotOrdered(op, int64(c), 0)
}

// aotCompareItems is aotCompare for two tuples or two lists: the comparison
// of the first items that differ, or of the lengths (tuple_richcompare,
// list_richcompare_impl).
func aotCompareItems(ts *ThreadState, op int, a, b Value, depth int) (r, ok bool) {
	// Each level counts in the recursion of the interpreter. A comparison
	// of nested containers can take as long as one likes, so it stops when
	// the thread is to be interrupted.
	if depth == aotMaxDepth || ts.cRecursionRemaining <= 2*aotMaxDepth+2 || ts.visitsLook.Load() {
		return false, false
	}
	x, y := aotItems(a), aotItems(b)
	if len(x) != len(y) && (op == Py_EQ || op == Py_NE) && a.O.ObType == &PyList_Type {
		return op == Py_NE, true
	}
	for i := 0; i < len(x) && i < len(y); i++ {
		if Is(x[i], y[i]) {
			continue
		}
		eq, ok := aotCompare(ts, Py_EQ, x[i], y[i], depth+1)
		if !ok {
			return false, false
		}
		if !eq {
			if op == Py_EQ || op == Py_NE {
				return op == Py_NE, true
			}
			return aotCompare(ts, op, x[i], y[i], depth+1)
		}
	}
	return aotOrdered(op, int64(len(x)), int64(len(y))), true
}

// aotHash is hash(key). ok is false when it can run Python code or raise. Most
// keys are strs whose hash is cached: Go inlines the test for these.
func aotHash(ts *ThreadState, key Value) (hash Py_hash_t, ok bool) {
	if key.O != nil && key.O.ObType == &PyUnicode_Type && (*StrObject)(unsafe.Pointer(key.O)).hash != -1 {
		return (*StrObject)(unsafe.Pointer(key.O)).hash, true
	}
	return aotHashSlow(ts, key)
}

// aotHashSlow is aotHash past a str whose hash is cached.
func aotHashSlow(ts *ThreadState, key Value) (hash Py_hash_t, ok bool) {
	switch aotClassOf(key) {
	case aotTuple:
		if hash = flatTupleHash(asTuple(key)); hash != -1 {
			return hash, true
		}
		if !aotHashable(ts, asTuple(key).ObItem, 1) {
			return 0, false
		}
	case aotOther:
		if aotClassOfRest(key) == aotOther {
			return 0, false
		}
	case aotList:
		return 0, false
	}
	hash = setHashFast(ts, key)
	if hash == -1 {
		PyErr_Clear(ts)
		return 0, false
	}
	return hash, true
}

// aotHashable reports whether items, at the given depth of tuples, have
// hashes that aotHash knows.
func aotHashable(ts *ThreadState, items []Value, depth int) bool {
	if depth == aotMaxDepth || ts.cRecursionRemaining <= 2*aotMaxDepth+2 || ts.visitsLook.Load() {
		return false
	}
	for _, v := range items {
		switch aotClassOf(v) {
		case aotTuple:
			if asTuple(v).obHash == -1 && !aotHashable(ts, asTuple(v).ObItem, depth+1) {
				return false
			}
		case aotOther:
			if aotClassOfRest(v) == aotOther {
				return false
			}
		case aotList:
			return false
		}
	}
	return true
}

// Lists.

// AOTListPush is v.append(x) of the list v.
func AOTListPush(ts *ThreadState, v, x Value) bool {
	l := asList(v)
	if n := len(l.ObItem); n < l.allocated {
		l.ObItem = l.ObItem[:n+1]
		l.ObItem[n] = x
		return true
	}
	return aotDid(ts, _PyList_AppendTakeRefListResize(ts, l, x))
}

// aotShrinkFails reports whether list_resize to n items, fewer than now, can
// fail: when it moves the items to a smaller array that is large all the
// same, and there is a limit of the memory. The interpreter does that.
func aotShrinkFails(l *ListObject, n int) bool {
	return l.allocated > LIST_SMALL_ALLOCATED && n < l.allocated>>1 && n >= memLargeAlloc/(2*sizeofValue) && memLimit.Load() != noMemoryLimit
}

// AOTListPop removes item index of the list v, as v.pop(index) does after
// it read the item. ok is false for an index out of range.
func AOTListPop(ts *ThreadState, v Value, index int64) bool {
	l := asList(v)
	n := len(l.ObItem)
	i := int(index)
	if i < 0 {
		i += n
	}
	if uint(i) >= uint(n) || aotShrinkFails(l, n-1) {
		return false
	}
	if n == 1 {
		list_clear(l)
		return true
	}
	if i < n-1 {
		copy(l.ObItem[i:], l.ObItem[i+1:])
	}
	list_resize(ts, l, n-1)
	return true
}

// AOTListDelete is del v[index] of the list v.
func AOTListDelete(ts *ThreadState, v Value, index int64) bool {
	l := asList(v)
	n := len(l.ObItem)
	i := int(index)
	if i < 0 {
		i += n
	}
	if uint(i) >= uint(n) || aotShrinkFails(l, n-1) {
		return false
	}
	copy(l.ObItem[i:], l.ObItem[i+1:])
	list_resize(ts, l, n-1)
	return true
}

// AOTListInsert is v.insert(index, x) of the list v.
func AOTListInsert(ts *ThreadState, v Value, index int64, x Value) bool {
	return aotDid(ts, ins1(ts, asList(v), int(index), x))
}

// AOTListExtend is v.extend(seq), and v += seq, of the list v and an exact
// list or tuple.
func AOTListExtend(ts *ThreadState, v, seq Value) bool {
	l := asList(v)
	if Is(v, seq) {
		return aotDid(ts, list_inplace_repeat_lock_held(ts, l, 2))
	}
	if len(l.ObItem) >= growthCheckSize && uint32(ts.evalBreakerBits.Load())&(_PY_CANCEL_BIT|_PY_MEMORY_BIT|_PY_STEPS_BIT|_PY_GIL_YIELD_BIT) != 0 {
		// list_extend_fast looks at the breaker.
		return false
	}
	return aotDid(ts, list_extend_fast(ts, l, seq))
}

// AOTListClear is v.clear() of the list v.
func AOTListClear(v Value) { list_clear(asList(v)) }

// AOTListReverse is v.reverse() of the list v.
func AOTListReverse(v Value) {
	items := asList(v).ObItem
	reverse_slice(items, 0, len(items))
}

// AOTListSlice is v[start:stop:step] of the list v. A bound that is not
// there is the one that PySlice_Unpack puts in its place (AOTSliceStart and
// AOTSliceStop). ok is false for a step of 0.
func AOTListSlice(ts *ThreadState, v Value, start, stop, step int64) (Value, bool) {
	if step == 0 {
		return NULL, false
	}
	step = max(step, -math.MaxInt64) // as PySlice_Unpack does
	return aotDone(ts, list_slice_wrap(ts, asList(v), int(start), int(stop), int(step)))
}

// AOTListSetSlice is v[start:stop] = seq of the list v and an exact list or
// tuple.
func AOTListSetSlice(ts *ThreadState, v Value, start, stop int64, seq Value) bool {
	l := asList(v)
	lo, hi := int(start), int(stop)
	adjust_slice_indexes(l, &lo, &hi, 1)
	if aotShrinkFails(l, len(l.ObItem)-(hi-lo)+len(aotItems(seq))) {
		return false
	}
	return aotDid(ts, list_ass_slice(ts, l, lo, hi, seq))
}

// AOTListSetSteps is v[start:stop:step] = seq of the list v and an exact list
// or tuple. The interpreter raises where seq is not as long as the slice.
func AOTListSetSteps(ts *ThreadState, v Value, start, stop, step int64, seq Value) bool {
	if step == 1 {
		return AOTListSetSlice(ts, v, start, stop, seq)
	}
	l, items := asList(v), aotItems(seq)
	if step == 0 || !aotDid(ts, container_check_growth(ts, len(l.ObItem))) {
		return false
	}
	step = max(step, -math.MaxInt64) // as PySlice_Unpack does
	lo, hi := int(start), int(stop)
	if adjust_slice_indexes(l, &lo, &hi, int(step)) != len(items) {
		return false
	}
	if Is(v, seq) {
		// v[::-1] = v
		c := list_slice_lock_held(ts, l, 0, len(items))
		if c.IsNULL() {
			return aotDid(ts, -1)
		}
		items = asList(c).ObItem
	}
	for i, x := range items {
		l.ObItem[lo+i*int(step)] = x
	}
	return true
}

// AOTListDelSlice is del v[start:stop] of the list v.
func AOTListDelSlice(ts *ThreadState, v Value, start, stop int64) bool {
	l := asList(v)
	lo, hi := int(start), int(stop)
	adjust_slice_indexes(l, &lo, &hi, 1)
	if aotShrinkFails(l, len(l.ObItem)-(hi-lo)) {
		return false
	}
	return aotDid(ts, list_ass_slice_lock_held(ts, l, lo, hi, NULL))
}

// AOTListConcat is a + b of two lists.
func AOTListConcat(ts *ThreadState, a, b Value) (Value, bool) {
	return aotDone(ts, list_concat_lock_held(ts, asList(a), asList(b)))
}

// AOTListRepeat is v * n of the list v.
func AOTListRepeat(ts *ThreadState, v Value, n int64) (Value, bool) {
	return aotDone(ts, list_repeat_lock_held(ts, asList(v), int(n)))
}

// AOTListRepeatInPlace is v *= n of the list v.
func AOTListRepeatInPlace(ts *ThreadState, v Value, n int64) bool {
	return aotDid(ts, list_inplace_repeat_lock_held(ts, asList(v), int(n)))
}

// AOTListRemove is v.remove(x) of the list v; ok is false when x is not in
// it.
func AOTListRemove(ts *ThreadState, v, x Value) bool {
	i, ok := AOTSeqIndex(ts, v, x)
	return ok && AOTListDelSlice(ts, v, i, i+1)
}

// AOTListSort is v.sort(reverse=reverse) of the list v. ok is false when a
// comparison of its items can run Python code or raise.
func AOTListSort(ts *ThreadState, v Value, reverse bool) bool {
	l := asList(v)
	if !aotSortable(ts, l.ObItem) {
		return false
	}
	// The sort can fail for want of memory alone, and it leaves the list
	// with the same items then, as the sort of the interpreter that follows
	// does when it fails.
	_, ok := aotDone(ts, list_sort_impl(ts, l, NULL, b2i(reverse)))
	return ok
}

// AOTSorted is sorted(seq, reverse=reverse) of an iterable (aot_iter.go) that
// is no iterator.
func AOTSorted(ts *ThreadState, seq Value, reverse bool) (Value, bool) {
	if t := seq.O.ObType; (t == &PyList_Type || t == &PyTuple_Type) && !aotSortable(ts, aotItems(seq)) || aotIsIter(seq) {
		return NULL, false
	}
	v, ok := AOTListOf(ts, seq)
	if !ok || !AOTListSort(ts, v, reverse) {
		return NULL, false
	}
	return v, true
}

// aotSortable reports whether the comparisons of items with < run no Python
// code and raise nothing: when all are numbers, all are strs, all are bytes,
// or all are tuples of one length whose items are so, column by column.
func aotSortable(ts *ThreadState, items []Value) bool {
	if len(items) < 2 {
		return true
	}
	// The comparisons count in the recursion.
	if ts.cRecursionRemaining <= 8 || ts.visitsLook.Load() {
		return false
	}
	class := aotClassOf(items[0])
	if class == aotNumber || class == aotStr || class == aotBytes {
		for _, v := range items[1:] {
			if aotClassOf(v) != class {
				return false
			}
		}
		return true
	}
	if class != aotTuple {
		return false
	}
	first := asTuple(items[0]).ObItem
	var classes [aotMaxDepth]aotClass
	if len(first) > len(classes) {
		return false
	}
	for i, x := range first {
		classes[i] = aotClassOf(x)
		if c := classes[i]; c != aotNumber && c != aotStr && c != aotBytes {
			return false
		}
	}
	for _, v := range items[1:] {
		if aotClassOf(v) != aotTuple {
			return false
		}
		t := asTuple(v).ObItem
		if len(t) != len(first) {
			return false
		}
		for i, x := range t {
			if aotClassOf(x) != classes[i] {
				return false
			}
		}
	}
	return true
}

// Tuples.

// AOTTupleSlice is v[start:stop:step] of the tuple v, with the bounds of
// AOTListSlice.
func AOTTupleSlice(ts *ThreadState, v Value, start, stop, step int64) (Value, bool) {
	if step == 0 {
		return NULL, false
	}
	step = max(step, -math.MaxInt64)
	src := asTuple(v).ObItem
	lo, hi := int(start), int(stop)
	n := PySlice_AdjustIndices(len(src), &lo, &hi, int(step))
	switch {
	case n <= 0:
		return tuple_get_empty().value(), true
	case step == 1 && n == len(src):
		return v, true
	}
	t := tuple_alloc(ts, n)
	if t == nil {
		return aotDone(ts, NULL)
	}
	if step == 1 {
		copy(t.ObItem, src[lo:hi])
		return t.value(), true
	}
	for i := range t.ObItem {
		t.ObItem[i] = src[lo]
		lo += int(step)
	}
	return t.value(), true
}

// AOTTupleConcat is a + b of two tuples.
func AOTTupleConcat(ts *ThreadState, a, b Value) (Value, bool) {
	return aotDone(ts, tuple_concat(ts, a, b))
}

// AOTTupleRepeat is v * n of the tuple v.
func AOTTupleRepeat(ts *ThreadState, v Value, n int64) (Value, bool) {
	return aotDone(ts, tuple_repeat(ts, v, int(n)))
}

// Lists and tuples.

// AOTSeqHas is x in seq of an exact list or tuple. ok is false when a
// comparison before the one that finds x can run Python code or raise.
func AOTSeqHas(ts *ThreadState, seq, x Value) (r, ok bool) {
	i, ok := aotFind(ts, aotItems(seq), x)
	return i >= 0, ok
}

// AOTSeqIndex is seq.index(x) of an exact list or tuple; ok is false when x
// is not in it too.
func AOTSeqIndex(ts *ThreadState, seq, x Value) (index int64, ok bool) {
	i, ok := aotFind(ts, aotItems(seq), x)
	return int64(i), ok && i >= 0
}

// aotFind returns the index of the first of items that is x, or -1.
func aotFind(ts *ThreadState, items []Value, x Value) (index int, ok bool) {
	for i := 0; i < len(items); i++ {
		if i += skipUnequal(items[i:], x); i == len(items) {
			break
		}
		v := items[i]
		eq, ok := AOTSame(ts, v, x)
		if !ok || !aotEqualRoom(ts, v, x) {
			return 0, false
		}
		if eq {
			return i, true
		}
	}
	return -1, true
}

// AOTSeqCount is seq.count(x) of an exact list or tuple.
func AOTSeqCount(ts *ThreadState, seq, x Value) (n int64, ok bool) {
	items := aotItems(seq)
	for i := 0; i < len(items); i++ {
		if i += skipUnequal(items[i:], x); i == len(items) {
			break
		}
		v := items[i]
		eq, ok := AOTSame(ts, v, x)
		if !ok || !aotEqualRoom(ts, v, x) {
			return 0, false
		}
		if eq {
			n++
		}
	}
	return n, true
}

// AOTMethodOf returns the method of a list, tuple, dict, set or deque, which the
// interpreter's LoadMethod finds: the item of the dict of the type, which
// nothing changes.
func AOTMethodOf(ts *ThreadState, typ, name string) Value {
	t := map[string]*TypeObject{"list": &PyList_Type, "tuple": &PyTuple_Type, "dict": &PyDict_Type, "set": &PySet_Type, "deque": &deque_type,
		"str": &PyUnicode_Type, "bytes": &PyBytes_Type, "bytearray": &PyByteArray_Type}[typ]
	return _PyType_Lookup(ts, t, PyUnicode_InternFromString(ts, name))
}
