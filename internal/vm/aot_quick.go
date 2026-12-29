package vm

import (
	"math"

	"github.com/i2y/orochi/internal/bytecode"
)

// The operations of compiled code on values of unknown type that run no
// Python code and raise nothing: frameless code may use them. Each reports
// ok false, with nothing done, for the values that it does not cover, where
// the caller makes the generic operation or stops. A result is the
// interpreter's, bit for bit.
//
// orochi: none of this is CPython's.

// AOTQuickBinary is a op b for two ints of a few words, two floats, or an int
// of one word and a float. The in-place operations are the others: ints and
// floats are immutable. ok is false for two NaNs (see aot.go), where the
// interpreter raises, and for the quotient of ints past 2**53.
func AOTQuickBinary(op bytecode.Op, a, b Value) (r Value, ok bool) {
	if op >= bytecode.OpInplaceAdd {
		op -= bytecode.OpInplaceAdd - bytecode.OpAdd
	}
	var x, y float64
	switch {
	case a.O == smallIntObject && b.O == smallIntObject:
		if r, ok := aotQuickInt(op, int64(a.N), int64(b.N)); ok {
			return r, true
		}
		return aotQuickLong(op, a, b)
	case a.O == floatObject && b.O == floatObject:
		x, y = a.inlineFloat(), b.inlineFloat()
		if x != x && y != y {
			return NULL, false
		}
	case a.O == floatObject && b.O == smallIntObject:
		x, y = a.inlineFloat(), float64(int64(b.N))
	case a.O == smallIntObject && b.O == floatObject:
		x, y = float64(int64(a.N)), b.inlineFloat()
	case aotIsInt(a) && aotIsInt(b):
		return aotQuickLong(op, a, b)
	default:
		return NULL, false
	}
	switch op {
	case bytecode.OpAdd:
		return MakeFloat(x + y), true
	case bytecode.OpSubtract:
		return MakeFloat(x - y), true
	case bytecode.OpMultiply:
		return MakeFloat(x * y), true
	case bytecode.OpTrueDivide:
		if y == 0 {
			return NULL, false
		}
		return MakeFloat(x / y), true
	case bytecode.OpFloorDivide:
		q, ok := AOTFloatFloorDiv(x, y)
		return MakeFloat(q), ok
	case bytecode.OpRemainder:
		m, ok := AOTFloatRem(x, y)
		return MakeFloat(m), ok
	case bytecode.OpPower:
		p, ok := AOTFloatPow(x, y)
		return MakeFloat(p), ok
	}
	return NULL, false
}

// aotIsInt reports whether v is an exact int.
func aotIsInt(v Value) bool { return v.O != nil && v.O.ObType == &PyLong_Type || v.O == smallIntObject }

// aotQuickLong is AOTQuickBinary for ints of which one, or the result, does not
// fit in an int64.
func aotQuickLong(op bytecode.Op, a, b Value) (r Value, ok bool) {
	switch op {
	case bytecode.OpAdd, bytecode.OpSubtract:
		if longIsFew(a) && longIsFew(b) {
			return longSum(a, b, op == bytecode.OpSubtract), true
		}
	case bytecode.OpMultiply:
		return longProduct(a, b)
	case bytecode.OpFloorDivide:
		ok = !_PyLong_IsZero(b) && longDivmod(a, b, &r, nil)
	case bytecode.OpRemainder:
		ok = !_PyLong_IsZero(b) && longDivmod(a, b, nil, &r)
	case bytecode.OpLshift:
		if n := int64(b.N); b.O == smallIntObject && n >= 0 && !_PyLong_IsZero(a) {
			return longShiftLeft(a, n)
		}
	case bytecode.OpRshift:
		if n := int64(b.N); b.O == smallIntObject && n >= 0 {
			return longShiftRight(a, n)
		}
	case bytecode.OpAnd:
		return longBits('&', a, b)
	case bytecode.OpOr:
		return longBits('|', a, b)
	case bytecode.OpXor:
		return longBits('^', a, b)
	}
	return r, ok
}

// aotQuickInt is AOTQuickBinary for the ints a and b.
func aotQuickInt(op bytecode.Op, a, b int64) (Value, bool) {
	switch op {
	case bytecode.OpAdd:
		s := a + b
		return MakeInt(s), (a^s)&(b^s) >= 0
	case bytecode.OpSubtract:
		d := a - b
		return MakeInt(d), (a^b)&(a^d) >= 0
	case bytecode.OpMultiply:
		p, ok := mulInt64(a, b)
		return MakeInt(p), ok
	case bytecode.OpTrueDivide:
		const exact = 1 << 53
		if b == 0 || a < -exact || a > exact || b < -exact || b > exact {
			return NULL, false
		}
		return MakeFloat(float64(a) / float64(b)), true
	case bytecode.OpFloorDivide:
		if b == 0 || b == -1 {
			return MakeInt(-a), b == -1 && a != math.MinInt64
		}
		q := a / b
		if m := a - q*b; m != 0 && (m < 0) != (b < 0) {
			q--
		}
		return MakeInt(q), true
	case bytecode.OpRemainder:
		if b == 0 {
			return NULL, false
		}
		m := a % b
		if m != 0 && (m < 0) != (b < 0) {
			m += b
		}
		return MakeInt(m), true
	case bytecode.OpPower:
		if b < 0 {
			p, ok := AOTFloatPow(float64(a), float64(b))
			return MakeFloat(p), ok
		}
		p, ok := AOTPowInt(a, b)
		return MakeInt(p), ok
	case bytecode.OpLshift:
		if b < 0 || b > 63 || a<<uint(b)>>uint(b) != a {
			return MakeInt(0), a == 0 && b >= 0
		}
		return MakeInt(a << uint(b)), true
	case bytecode.OpRshift:
		if b < 0 {
			return NULL, false
		}
		return MakeInt(a >> min(uint64(b), 63)), true
	case bytecode.OpAnd:
		return MakeInt(a & b), true
	case bytecode.OpOr:
		return MakeInt(a | b), true
	case bytecode.OpXor:
		return MakeInt(a ^ b), true
	}
	return NULL, false
}

// AOTQuickCompare is the comparison op (Py_LT, ...) of two ints, two floats,
// an int of at most 53 bits and a float, or, for Py_EQ and Py_NE, two strs.
func AOTQuickCompare(op int, a, b Value) (r, ok bool) {
	var x, y float64
	switch {
	case a.O == smallIntObject && b.O == smallIntObject:
		return aotOrdered(op, int64(a.N), int64(b.N)), true
	case a.O == floatObject && b.O == floatObject:
		x, y = a.inlineFloat(), b.inlineFloat()
	case a.O == floatObject && b.O == smallIntObject && aotExact53(int64(b.N)):
		x, y = a.inlineFloat(), float64(int64(b.N))
	case a.O == smallIntObject && b.O == floatObject && aotExact53(int64(a.N)):
		x, y = float64(int64(a.N)), b.inlineFloat()
	case (op == Py_EQ || op == Py_NE) && a.O != nil && b.O != nil && a.O.ObType == &PyUnicode_Type && b.O.ObType == &PyUnicode_Type:
		return unicode_eq(asStr(a), asStr(b)) == (op == Py_EQ), true
	case aotIsInt(a) && aotIsInt(b):
		return aotOrdered(op, int64(long_compare(a, b)), 0), true
	default:
		return false, false
	}
	return aotOrdered(op, x, y), true
}

// aotExact53 reports whether float64(i) is i.
func aotExact53(i int64) bool { return i >= -1<<53 && i <= 1<<53 }

// aotOrdered is the comparison op of two ints or two floats.
func aotOrdered[T int64 | float64](op int, a, b T) bool {
	switch op {
	case Py_LT:
		return a < b
	case Py_LE:
		return a <= b
	case Py_EQ:
		return a == b
	case Py_NE:
		return a != b
	case Py_GT:
		return a > b
	}
	return a >= b
}

// AOTAsNumber returns the float that v is, or the one that equals the int v,
// and whether v is one of these: an int of at most 53 bits. An operation of a
// float and such an int is that of two floats.
func AOTAsNumber(v Value) (float64, bool) {
	if v.O == floatObject {
		return math.Float64frombits(v.N), true
	}
	i := int64(v.N)
	return float64(i), v.O == smallIntObject && i >= -1<<53 && i <= 1<<53
}

// AOTQuickNegative is -v for an int and a float.
func AOTQuickNegative(v Value) (Value, bool) {
	switch v.O {
	case floatObject:
		return MakeFloat(-v.inlineFloat()), true
	case smallIntObject:
		return MakeInt(-int64(v.N)), int64(v.N) != math.MinInt64
	}
	return NULL, false
}

// AOTQuickAbs is abs(v) for an int and a float.
func AOTQuickAbs(v Value) (Value, bool) {
	switch {
	case v.O == floatObject:
		return MakeFloat(math.Abs(v.inlineFloat())), true
	case v.O == smallIntObject && int64(v.N) >= 0:
		return v, true
	}
	return AOTQuickNegative(v)
}

// AOTQuickInt is int(v) for an int, a bool, a float and a str, where the result
// fits in an int64.
func AOTQuickInt(ts *ThreadState, v Value) (int64, bool) {
	switch v.O {
	case smallIntObject:
		return int64(v.N), true
	case floatObject:
		return AOTFloatToInt(v.inlineFloat())
	case Py_True.O, Py_False.O:
		return int64(b2i(v.O == Py_True.O)), true
	}
	if _, ok := AOTAsStr(v); !ok {
		return 0, false
	}
	return AOTStrInt(ts, v)
}

// AOTQuickFloat is float(v) for a float, an int, a bool and a str.
func AOTQuickFloat(ts *ThreadState, v Value) (float64, bool) {
	switch v.O {
	case floatObject:
		return v.inlineFloat(), true
	case smallIntObject:
		return float64(int64(v.N)), true
	case Py_True.O, Py_False.O:
		return float64(b2i(v.O == Py_True.O)), true
	}
	if _, ok := AOTAsStr(v); !ok {
		return 0, false
	}
	return AOTStrFloat(ts, v)
}

// AOTQuickTruth is bool(v) for a bool, None, an int, a float, a str, an exact
// list, tuple, dict or set, and an object whose class has no __bool__ and no
// __len__, which is true.
func AOTQuickTruth(v Value) (r, ok bool) {
	switch v.O {
	case Py_True.O:
		return true, true
	case Py_False.O, Py_None.O:
		return false, true
	case smallIntObject:
		return v.N != 0, true
	case floatObject:
		return v.inlineFloat() != 0, true
	}
	n, ok := AOTQuickLen(v)
	if !ok && v.O != nil {
		tp := v.O.ObType
		none := !tp.hasTruth()
		return none, none
	}
	return n != 0, ok
}

// AOTQuickLen is len(v) for a str and for an exact list, tuple, dict, set,
// frozenset or deque.
func AOTQuickLen(v Value) (n int64, ok bool) {
	if v.O == nil || v.O == smallIntObject || v.O == floatObject {
		return 0, false
	}
	switch v.O.ObType {
	case &PyList_Type:
		return int64(len(asList(v).ObItem)), true
	case &PyTuple_Type:
		return int64(len(asTuple(v).ObItem)), true
	case &PyUnicode_Type:
		return int64(PyUnicode_GET_LENGTH(asStr(v))), true
	case &PyDict_Type:
		return int64(asDict(v).maUsed), true
	case &PySet_Type, &PyFrozenSet_Type:
		return int64(asSet(v).used), true
	case &deque_type:
		return AOTDequeLen(v), true
	}
	return 0, false
}

// The iterators of loops. An iterator object can be shared with other code,
// so compiled code that holds its fields in variables writes them back into
// the same object.

// AOTRangeIter is a new range_iterator whose next item is start, followed by
// length-1 more, step apart.
func AOTRangeIter(start, step, length int64) Value { return fast_range_iter(start, 0, step, length) }

// AOTRangeIterFields returns the fields of the range_iterator v.
func AOTRangeIterFields(v Value) (start, step, length int64, ok bool) {
	if v.O == nil || v.O.ObType != &PyRangeIter_Type {
		return 0, 0, 0, false
	}
	it := cast[_PyRangeIterObject](v.O)
	return it.start, it.step, max(it.len, 0), true
}

// AOTSetRangeIterFields sets the fields of the range_iterator v that a loop
// changes.
func AOTSetRangeIterFields(v Value, start, length int64) {
	it := cast[_PyRangeIterObject](v.O)
	it.start, it.len = start, length
}

// AOTListIter is a new list_iterator of the exact list seq whose next item
// is at index; index -1 is the exhausted iterator, whose list ForIter has
// dropped.
func AOTListIter(seq Value, index int64) Value {
	it := &_PyListIterObject{Object: Object{ObType: &PyListIter_Type}}
	if index < 0 {
		it.itIndex = -1
	} else {
		it.itIndex = int(index)
		it.itSeq = asList(seq)
	}
	return valueOf(it)
}

// AOTListIterFields returns the fields of the list_iterator v of an exact
// list: the list and the index of the next item, or NULL and -1 when it is
// exhausted.
func AOTListIterFields(v Value) (seq Value, index int64, ok bool) {
	if v.O == nil || v.O.ObType != &PyListIter_Type {
		return NULL, 0, false
	}
	it := cast[_PyListIterObject](v.O)
	if it.itSeq == nil {
		return NULL, -1, true
	}
	if it.itIndex < 0 || it.itSeq.ObType != &PyList_Type {
		// __setstate__(-1) ends an iterator that keeps its list, and that
		// another __setstate__ can bring back.
		return NULL, 0, false
	}
	return it.itSeq.value(), int64(it.itIndex), true
}

// AOTSetListIterIndex sets the index of the next item of the list_iterator
// v; -1 exhausts it.
func AOTSetListIterIndex(v Value, index int64) {
	it := cast[_PyListIterObject](v.O)
	if index < 0 {
		it.itIndex = -1
		it.itSeq = nil
		return
	}
	it.itIndex = int(index)
}

// AOTTupleIter is AOTListIter for the exact tuple seq. The exhausted form,
// index -1, has no tuple and the index at which ForIter found it exhausted:
// the tuple's length.
func AOTTupleIter(seq Value, index int64) Value {
	t := asTuple(seq)
	it := &_PyTupleIterObject{Object: Object{ObType: &PyTupleIter_Type}}
	if index < 0 {
		it.itIndex = len(t.ObItem)
	} else {
		it.itIndex = int(index)
		it.itSeq = t
	}
	return valueOf(it)
}

// AOTTupleIterFields is AOTListIterFields for a tuple_iterator of an exact
// tuple.
func AOTTupleIterFields(v Value) (seq Value, index int64, ok bool) {
	if v.O == nil || v.O.ObType != &PyTupleIter_Type {
		return NULL, 0, false
	}
	it := cast[_PyTupleIterObject](v.O)
	if it.itSeq == nil {
		return NULL, -1, true
	}
	if it.itSeq.ObType != &PyTuple_Type {
		return NULL, 0, false
	}
	return it.itSeq.value(), int64(it.itIndex), true
}

// AOTSetTupleIterIndex is AOTSetListIterIndex for a tuple_iterator.
func AOTSetTupleIterIndex(v Value, index int64) {
	it := cast[_PyTupleIterObject](v.O)
	if index < 0 {
		if it.itSeq != nil {
			it.itIndex = len(it.itSeq.ObItem)
		}
		it.itSeq = nil
		return
	}
	it.itIndex = int(index)
}

// AOTAsStr returns v and whether v is an exact str.
func AOTAsStr(v Value) (Value, bool) { return v, v.O != nil && v.O.ObType == &PyUnicode_Type }

// AOTAsDict returns v and whether v is an exact dict.
func AOTAsDict(v Value) (Value, bool) { return v, v.O != nil && v.O.ObType == &PyDict_Type }

// AOTAsSet returns v and whether v is an exact set.
func AOTAsSet(v Value) (Value, bool) { return v, v.O != nil && v.O.ObType == &PySet_Type }

// AOTQuickItem is o[k] of an exact list, tuple, str or array with an int as the
// index, and of a dict.
func AOTQuickItem(ts *ThreadState, o, k Value) (Value, bool) {
	if o.O == nil {
		return NULL, false
	}
	tp := o.O.ObType
	if tp == &PyDict_Type {
		v, found, _ := AOTDictFind(ts, o, k)
		return v, found
	}
	if tp.TpFlags&Py_TPFLAGS_DICT_SUBCLASS != 0 {
		return aotSubdictItem(ts, o, k)
	}
	if k.O != smallIntObject {
		return NULL, false
	}
	switch tp {
	case &PyList_Type:
		return AOTListItem(o, int64(k.N))
	case &PyTuple_Type:
		return AOTTupleItem(o, int64(k.N))
	case &PyUnicode_Type:
		return AOTStrItem(ts, o, int64(k.N))
	case &Arraytype:
		if i, ok := aotArrayIndex(o, k); ok {
			return aotDone(ts, getarrayitem(ts, o, i)) // it raises for an item that is no character
		}
	}
	return NULL, false
}

// aotSubdictItem is o[k] of an instance of a subclass of dict that reads its
// items as dict does: of one that is there, and of a defaultdict one that a
// builtin type makes.
func aotSubdictItem(ts *ThreadState, o, k Value) (Value, bool) {
	tp := o.O.ObType
	if !slotIs(&tp.MpSubscript, dict_subscript) {
		return NULL, false
	}
	v, found, ok := AOTDictFind(ts, o, k)
	if found || !ok || tp != &defdict_type {
		return v, found
	}
	switch factory := defdictobject_CAST(o).defaultFactory; factory.O {
	case &PyLong_Type.Object:
		v = MakeInt(0)
	case &PyList_Type.Object:
		v = PyList_New(0).value()
	case &PyDict_Type.Object, &PySet_Type.Object, &PyFloat_Type.Object, &PyUnicode_Type.Object:
		if v, ok = aotDone(ts, _PyObject_CallNoArgs(ts, factory)); !ok {
			return NULL, false
		}
	default:
		return NULL, false
	}
	return v, AOTDictStore(ts, o, k, v)
}

// aotArrayIndex returns the index of the item of the array o that the int k
// is the subscript of; ok is false when it has none.
func aotArrayIndex(o, k Value) (i int, ok bool) {
	n := int64(cast[arrayobject](o.O).ob_size)
	x := int64(k.N)
	if x < 0 {
		x += n
	}
	return int(x), x >= 0 && x < n
}

// aotArrayStore is the array o[k] = v for an item that is a C double or an int,
// and a value that fits.
func aotArrayStore(o, k, v Value) bool {
	i, ok := aotArrayIndex(o, k)
	if !ok {
		return false
	}
	a := cast[arrayobject](o.O)
	if f, ok := AOTAsFloat(v); ok {
		if a.ob_descr.typecode != "d" {
			return false
		}
		array_items[float64](a.ob_item)[i] = f
		return true
	}
	if v.O != smallIntObject {
		return false
	}
	x := int64(v.N)
	switch a.ob_descr.typecode {
	case "i":
		if x != int64(int32(x)) {
			return false
		}
		array_items[int32](a.ob_item)[i] = int32(x)
	case "l", "q":
		if a.ob_descr.itemsize != 8 {
			return false // the long of Windows
		}
		array_items[int64](a.ob_item)[i] = x
	default:
		return false
	}
	return true
}

// AOTQuickStore is o[k] = v of an exact list or array with an int as the index,
// and of a dict, or an instance of a subclass that stores its items as dict does.
func AOTQuickStore(ts *ThreadState, o, k, v Value) bool {
	switch {
	case o.O == nil:
	case o.O.ObType == &PyDict_Type:
		return AOTDictStore(ts, o, k, v)
	case o.O.ObType == &PyList_Type && k.O == smallIntObject:
		return AOTListSetItem(o, int64(k.N), v)
	case o.O.ObType == &Arraytype && k.O == smallIntObject:
		return aotArrayStore(o, k, v)
	case o.O.ObType.TpFlags&Py_TPFLAGS_DICT_SUBCLASS != 0 && slotIs(&o.O.ObType.MpAssSubscript, dict_ass_sub):
		return AOTDictStore(ts, o, k, v)
	}
	return false
}

// AOTQuickHas is x in o of an exact list, tuple, dict, set and frozenset, and of
// two strs.
func AOTQuickHas(ts *ThreadState, o, x Value) (r, ok bool) {
	if o.O == nil {
		return false, false
	}
	switch o.O.ObType {
	case &PyList_Type, &PyTuple_Type:
		return AOTSeqHas(ts, o, x)
	case &PyDict_Type:
		_, r, ok = AOTDictFind(ts, o, x)
		return r, ok
	case &PySet_Type, &PyFrozenSet_Type:
		return AOTSetHas(ts, o, x)
	case &PyUnicode_Type:
		if _, ok := AOTAsStr(x); ok {
			return AOTStrHas(ts, o, x), true
		}
	}
	return false, false
}

// AOTQuickSeq reports whether o is an exact list or tuple of n items, and
// AOTQuickAt is the item i of such an o.
func AOTQuickSeq(o Value, n int) bool {
	switch {
	case o.O == nil:
	case o.O.ObType == &PyTuple_Type:
		return len(asTuple(o).ObItem) == n
	case o.O.ObType == &PyList_Type:
		return len(asList(o).ObItem) == n
	}
	return false
}

func AOTQuickAt(o Value, i int) Value {
	if o.O.ObType == &PyTuple_Type {
		return asTuple(o).ObItem[i]
	}
	return asList(o).ObItem[i]
}
