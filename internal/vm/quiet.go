// Exact-type "quiet" fast paths (DESIGN.md, Values and objects). These
// functions dispatch only when the outer objects are exact built-in types,
// whose slots cannot be overridden. They call the same slot implementation
// that the full protocol would reach; every other operand combination is
// left to that protocol.

package vm

import (
	"math"
	"unsafe"

	"github.com/i2y/orochi/internal/bytecode"
)

// quietFloatArith performs the allocation-free exact float operations. It
// is small enough to inline into the eval loop, unlike quietBinaryOp,
// whose full type matrix is a slow-path dispatcher.
func quietFloatArith(op bytecode.Op, lhs, rhs Value) (Value, bool) {
	if lhs.O != floatObject || rhs.O != floatObject {
		return NULL, false
	}
	base := op
	if op >= bytecode.OpInplaceAdd {
		base = op - (bytecode.OpInplaceAdd - bytecode.OpAdd)
	}
	a, b := lhs.inlineFloat(), rhs.inlineFloat()
	switch base {
	case bytecode.OpAdd:
		return MakeFloat(a + b), true
	case bytecode.OpSubtract:
		return MakeFloat(a - b), true
	case bytecode.OpMultiply:
		return MakeFloat(a * b), true
	}
	return NULL, false
}

// quietBinaryOp performs op for exact built-in operand types. handled is
// false when the operands are not an exact-type combination this fast path
// covers; a NULL result with handled true is an error to propagate.
func quietBinaryOp(ts *ThreadState, op bytecode.Op, lhs, rhs Value) (res Value, handled bool) {
	base := op
	if op >= bytecode.OpInplaceAdd {
		base = op - (bytecode.OpInplaceAdd - bytecode.OpAdd)
	}

	if tp := Py_TYPE(lhs); tp != &PyLong_Type && tp != &PyFloat_Type {
		return quietSequenceOp(ts, base, op, lhs, rhs)
	}
	lhsInt := PyLong_CheckExact(lhs)
	rhsInt := PyLong_CheckExact(rhs)
	if lhsInt && rhsInt {
		switch base {
		case bytecode.OpAdd:
			return _PyLong_Add(ts, lhs, rhs), true
		case bytecode.OpSubtract:
			return _PyLong_Subtract(ts, lhs, rhs), true
		case bytecode.OpMultiply:
			return _PyLong_Multiply(ts, lhs, rhs), true
		case bytecode.OpTrueDivide:
			return long_true_divide(ts, lhs, rhs), true
		case bytecode.OpFloorDivide:
			return long_div(ts, lhs, rhs), true
		case bytecode.OpRemainder:
			return long_mod(ts, lhs, rhs), true
		case bytecode.OpPower:
			return long_pow(ts, lhs, rhs, Py_None), true
		case bytecode.OpLshift:
			return long_lshift(ts, lhs, rhs), true
		case bytecode.OpRshift:
			return long_rshift(ts, lhs, rhs), true
		case bytecode.OpAnd:
			return long_and(ts, lhs, rhs), true
		case bytecode.OpOr:
			return long_or(ts, lhs, rhs), true
		case bytecode.OpXor:
			return long_xor(ts, lhs, rhs), true
		}
		return NULL, false
	}

	lhsFloat := PyFloat_CheckExact(lhs)
	rhsFloat := PyFloat_CheckExact(rhs)
	if lhsFloat && rhsFloat {
		a, b := lhs.inlineFloat(), rhs.inlineFloat()
		switch base {
		case bytecode.OpAdd:
			return MakeFloat(a + b), true
		case bytecode.OpSubtract:
			return MakeFloat(a - b), true
		case bytecode.OpMultiply:
			return MakeFloat(a * b), true
		case bytecode.OpTrueDivide:
			return float_div(ts, lhs, rhs), true
		case bytecode.OpFloorDivide:
			return float_floor_div(ts, lhs, rhs), true
		case bytecode.OpRemainder:
			return float_rem(ts, lhs, rhs), true
		case bytecode.OpPower:
			return float_pow(ts, lhs, rhs, Py_None), true
		}
		return NULL, false
	}
	if (lhsFloat && rhsInt) || (lhsInt && rhsFloat) {
		// Exact int/float arithmetic reaches float's slot after int returns
		// NotImplemented. Calling that slot directly preserves its overflow
		// and division errors without the protocol dispatch.
		switch base {
		case bytecode.OpAdd:
			return float_add(ts, lhs, rhs), true
		case bytecode.OpSubtract:
			return float_sub(ts, lhs, rhs), true
		case bytecode.OpMultiply:
			return float_mul(ts, lhs, rhs), true
		case bytecode.OpTrueDivide:
			return float_div(ts, lhs, rhs), true
		case bytecode.OpFloorDivide:
			return float_floor_div(ts, lhs, rhs), true
		case bytecode.OpRemainder:
			return float_rem(ts, lhs, rhs), true
		case bytecode.OpPower:
			return float_pow(ts, lhs, rhs, Py_None), true
		}
		return NULL, false
	}

	return NULL, false
}

// quietSequenceOp is quietBinaryOp for a left operand that is neither an int
// nor a float: base is the operation op without its being in place.
func quietSequenceOp(ts *ThreadState, base, op bytecode.Op, lhs, rhs Value) (res Value, handled bool) {
	switch base {
	case bytecode.OpAdd:
		if PyUnicode_CheckExact(lhs) && PyUnicode_CheckExact(rhs) {
			return PyUnicode_Concat(ts, lhs, rhs), true
		}
		if PyList_CheckExact(lhs) && PyList_CheckExact(rhs) {
			if op >= bytecode.OpInplaceAdd {
				return list_inplace_concat(ts, lhs, rhs), true
			}
			return list_concat(ts, lhs, rhs), true
		}
		if PyTuple_CheckExact(lhs) && PyTuple_CheckExact(rhs) {
			return tuple_concat(ts, lhs, rhs), true
		}
		if PyBytes_CheckExact(lhs) && PyBytes_CheckExact(rhs) {
			return bytes_concat(ts, lhs, rhs), true
		}
	case bytecode.OpMultiply:
		// int's nb_multiply comes first in the protocol and returns
		// NotImplemented.
		if n := int(rhs.N); rhs.isSmallInt() {
			switch Py_TYPE(lhs) {
			case &PyUnicode_Type:
				return unicode_repeat(ts, lhs, n), true
			case &PyBytes_Type:
				return bytes_repeat(ts, lhs, n), true
			case &PyList_Type:
				if op == base {
					return list_repeat(ts, lhs, n), true
				}
			}
		}
	case bytecode.OpRemainder:
		// binary_op1 calls the slot of the right operand first when its type
		// is a proper subtype of the left operand's and has another slot (a
		// str subclass that defines __mod__ or __rmod__). Any other right
		// operand reaches unicode_mod first, which never returns
		// NotImplemented for a str, so the slot of the right operand is not
		// tried. A str subclass takes the full protocol.
		if PyUnicode_CheckExact(lhs) && (PyUnicode_CheckExact(rhs) || !PyUnicode_Check(rhs)) {
			return unicode_mod(ts, lhs, rhs), true
		}
	}
	return NULL, false
}

// quietRichCompare performs a comparison of exact built-in operand types.
func quietRichCompare(ts *ThreadState, lhs, rhs Value, op int) (res Value, handled bool) {
	switch tp := Py_TYPE(lhs); {
	case tp == Py_TYPE(rhs):
		switch tp {
		case &PyUnicode_Type:
			return PyUnicode_RichCompare(ts, lhs, rhs, op), true
		case &PyBytes_Type:
			return bytes_richcompare(ts, lhs, rhs, op), true
		case &PyTuple_Type:
			return tuple_richcompare(ts, lhs, rhs, op), true
		case &PyList_Type:
			return list_richcompare(ts, lhs, rhs, op), true
		case &PyLong_Type:
			return long_richcompare(ts, lhs, rhs, op), true
		case &PyFloat_Type:
			return float_richcompare(ts, lhs, rhs, op), true
		}
	case tp == &PyFloat_Type && PyLong_CheckExact(rhs):
		return float_richcompare(ts, lhs, rhs, op), true
	case tp == &PyLong_Type && PyFloat_CheckExact(rhs):
		return float_richcompare(ts, rhs, lhs, reversedRichCompareOp(op)), true
	}
	if PyAnyDict_CheckExact(lhs) && PyAnyDict_CheckExact(rhs) && (op == Py_EQ || op == Py_NE) {
		return dict_richcompare(ts, lhs, rhs, op), true
	}
	return NULL, false
}

// reversedRichCompareOp reverses the operands of op.
func reversedRichCompareOp(op int) int {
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

// smallSliceKey decodes a slice whose parts are None or inline ints.
// ok is false for every other shape, which the ordinary subscript path
// handles (including the errors for a zero step and non-index objects).
func smallSliceKey(key Value) (start, stop, step int, ok bool) {
	if !Py_IS_TYPE(key, &PySlice_Type) {
		return 0, 0, 0, false
	}
	s := asSlice(key)
	step = 1
	if !Is(s.step, Py_None) {
		if !s.step.isSmallInt() {
			return 0, 0, 0, false
		}
		step = int(s.step.smallInt())
		if step == 0 {
			return 0, 0, 0, false
		}
		if step < -math.MaxInt {
			step = -math.MaxInt
		}
	}
	if Is(s.start, Py_None) {
		if step < 0 {
			start = math.MaxInt
		}
	} else {
		if !s.start.isSmallInt() {
			return 0, 0, 0, false
		}
		start = int(s.start.smallInt())
	}
	if Is(s.stop, Py_None) {
		if step < 0 {
			stop = math.MinInt
		} else {
			stop = math.MaxInt
		}
	} else {
		if !s.stop.isSmallInt() {
			return 0, 0, 0, false
		}
		stop = int(s.stop.smallInt())
	}
	return start, stop, step, true
}

// quietGetItem performs container[key] for an exact built-in container.
func quietGetItem(ts *ThreadState, container, key Value) (res Value, handled bool) {
	tp := Py_TYPE(container)
	if (tp == &PyUnicode_Type || tp == &PyBytes_Type || tp == &PyTuple_Type) && Py_TYPE(key) == &PySlice_Type {
		// A slice of constants without a step.
		slice := cast[PySliceObject](key.O)
		if Is(slice.step, Py_None) {
			if start, stop, ok := smallSliceBounds(slice.start, slice.stop); ok {
				return binarySlice(container, start, stop), true
			}
		}
	}
	switch tp {
	case &PyList_Type:
		lst := asList(container)
		if key.isSmallInt() {
			i := int(key.smallInt())
			if i < 0 {
				i += len(lst.ObItem)
			}
			if uint(i) < uint(len(lst.ObItem)) {
				return lst.ObItem[i], true
			}
		} else if start, stop, step, ok := smallSliceKey(key); ok {
			return list_slice_wrap(ts, lst, start, stop, step), true
		}
		return list_subscript(ts, container, key), true
	case &PyTuple_Type:
		if key.isSmallInt() {
			tup := asTuple(container)
			i := int(key.smallInt())
			if i < 0 {
				i += len(tup.ObItem)
			}
			if uint(i) < uint(len(tup.ObItem)) {
				return tup.ObItem[i], true
			}
		}
		return tuple_subscript(ts, container, key), true
	case &PyUnicode_Type:
		return unicode_subscript(ts, container, key), true
	case &PyBytes_Type:
		return bytes_subscript(ts, container, key), true
	case &PyByteArray_Type:
		return bytearray_subscript(ts, container, key), true
	case &PyDict_Type, &PyFrozenDict_Type:
		return dict_subscript(ts, container, key), true
	}
	return NULL, false
}

// quietSetItem performs container[key] = value (value NULL: deletion) for
// an exact mutable built-in container. The result is 0 or -1 as in the
// full protocol; handled is false only for an unsupported container.
func quietSetItem(ts *ThreadState, container, key, value Value) (res int, handled bool) {
	switch Py_TYPE(container) {
	case &PyList_Type:
		if key.isSmallInt() {
			lst := asList(container)
			i := int(key.smallInt())
			if i < 0 {
				i += len(lst.ObItem)
			}
			if uint(i) < uint(len(lst.ObItem)) {
				if value.IsNULL() {
					// list_ass_item_lock_held's deletion: list_resize
					// shrinks the allocation as 3.15's does.
					copy(lst.ObItem[i:], lst.ObItem[i+1:])
					last := len(lst.ObItem) - 1
					if allocated := lst.allocated; last >= allocated>>1 || allocated <= LIST_SMALL_ALLOCATED {
						// list_resize's fast path, inline: the
						// allocation stays.
						lst.ObItem[last] = NULL
						lst.ObItem = lst.ObItem[:last]
						return 0, true
					}
					list_resize(ts, lst, last)
					return 0, true
				}
				lst.ObItem[i] = value
				return 0, true
			}
		}
		return list_ass_subscript(ts, container, key, value), true
	case &PyByteArray_Type:
		return bytearray_ass_subscript(ts, container, key, value), true
	case &PyDict_Type:
		return dict_ass_sub(ts, container, key, value), true
	}
	return 0, false
}

// quietKeyBudget is how many items of tuples quietEqual compares for two keys:
// enough for records that are keys, and too few to be felt where nothing
// looks at the eval breaker.
const quietKeyBudget = 64

// quietEqual is PyObject_RichCompareBool(a, b, Py_EQ) as far as it runs no
// Python code and cannot fail. The result is 0 when they differ and negative
// when only the full comparison can tell. When they are equal it is what is
// left of budget, which must be positive: each item of a tuple takes one.
func quietEqual(a, b Value, budget int) int {
	if a.O == b.O {
		if a.N == b.N {
			return budget
		}
		if a.O == floatObject && a.inlineFloat() == b.inlineFloat() {
			return budget // 0.0 and -0.0
		}
		return 0
	}
	at, bt := a.O.ObType, b.O.ObType
	if at == &PyUnicode_Type && bt == &PyUnicode_Type {
		if unicode_eq((*StrObject)(unsafe.Pointer(a.O)), (*StrObject)(unsafe.Pointer(b.O))) {
			return budget
		}
		return 0
	}
	if slotIs(&at.TpRichcompare, tuple_richcompare) && slotIs(&bt.TpRichcompare, tuple_richcompare) {
		return quietTupleEqual(asTuple(a), asTuple(b), budget)
	}
	if quietDistinct(at) && quietComparable(bt) || quietDistinct(bt) && quietComparable(at) || at == &PyBool_Type && bt == &PyBool_Type {
		return 0
	}
	return -1
}

// skipUnequal returns how many items at the start of items are certain to be
// unequal to v, when v is an int held in a value, an exact str, or an object that
// equals only itself. The item after them is equal, or one that only the full
// comparison can tell.
func skipUnequal(items []Value, v Value) int {
	if v.O == smallIntObject || PyUnicode_CheckExact(v) {
		return skipUnequalQuick(items, v)
	}
	if !comparesIdentity(v.O.ObType) {
		return 0
	}
	var known *TypeObject
	for i := range items {
		o := items[i].O
		if o == v.O {
			return i
		}
		if t := o.ObType; t != known {
			if !comparesIdentity(t) && !quietComparable(t) {
				return i
			}
			known = t
		}
	}
	return len(items)
}

// comparesIdentity reports whether an object of type t equals only itself, as
// long as the other object does not say something else.
func comparesIdentity(t *TypeObject) bool {
	return slotIs(&t.TpRichcompare, object_richcompare)
}

func skipUnequalQuick(items []Value, v Value) int {
	if v.O == smallIntObject {
		for i := range items {
			o := items[i].O
			if o == smallIntObject && items[i].N != v.N || o.ObType == &PyUnicode_Type {
				continue
			}
			return i
		}
		return len(items)
	}
	s := (*StrObject)(unsafe.Pointer(v.O))
	n := len(s.data)
	for i := range items {
		o := items[i].O
		if o == smallIntObject {
			continue
		}
		if o.ObType != &PyUnicode_Type {
			return i
		}
		// The last characters tell more names apart than the first.
		t := (*StrObject)(unsafe.Pointer(o))
		if t == s || len(t.data) == n && t.kind == s.kind && (n == 0 || t.data[n-1] == s.data[n-1] && t.data == s.data) {
			return i
		}
	}
	return len(items)
}

// quietTupleEqual is quietEqual for two tuples: tuple_richcompare compares the
// items first and the lengths after them.
func quietTupleEqual(v, w *TupleObject, budget int) int {
	a, b := v.ObItem, w.ObItem
	for i := 0; i < len(a) && i < len(b); i++ {
		if budget--; budget <= 0 {
			return -1
		}
		if Is(a[i], b[i]) {
			continue
		}
		if budget = quietEqual(a[i], b[i], budget); budget <= 0 {
			return budget
		}
	}
	if len(a) != len(b) {
		return 0
	}
	return budget
}

// quietDistinct reports whether an object of the exact type t equals no object
// of another type that quietComparable takes.
func quietDistinct(t *TypeObject) bool { return t == &PyUnicode_Type || t == &_PyNone_Type }

// quietComparable reports whether t is a type whose == runs no Python code with
// a str or None.
func quietComparable(t *TypeObject) bool {
	return t == &PyUnicode_Type || t == &_PyNone_Type || t == &PyLong_Type || t == &PyFloat_Type || t == &PyBool_Type || t == &PyTuple_Type
}

// quietContains performs item in container for an exact built-in container.
func quietContains(ts *ThreadState, item, container Value) (res int, handled bool) {
	switch Py_TYPE(container) {
	case &PyList_Type:
		return list_contains(ts, container, item), true
	case &PyTuple_Type:
		return tuple_contains(ts, container, item), true
	case &PyUnicode_Type:
		return PyUnicode_Contains(ts, container, item), true
	case &PyDict_Type, &PyFrozenDict_Type:
		return PyDict_Contains(ts, container, item), true
	case &PySet_Type, &PyFrozenSet_Type:
		return _PySet_Contains(ts, asSet(container), item), true
	case &PyBytes_Type:
		return bytes_contains(ts, container, item), true
	}
	return 0, false
}

// quietIterNext performs one next() step of an exact built-in iterator.
// The bodies mirror the iterators' tp_iternext slots; exact static types
// cannot have those slots overridden.
func quietIterNext(ts *ThreadState, iter Value) (next Value, handled bool) {
	switch Py_TYPE(iter) {
	case &PyListIter_Type:
		it := cast[_PyListIterObject](iter.O)
		index := it.itIndex
		if index < 0 {
			return NULL, true
		}
		if !valid_index(index, len(it.itSeq.ObItem)) {
			it.itIndex = -1
			it.itSeq = nil
			return NULL, true
		}
		it.itIndex = index + 1
		return PyList_GET_ITEM(it.itSeq, index), true
	case &PyTupleIter_Type:
		it := cast[_PyTupleIterObject](iter.O)
		seq := it.itSeq
		if seq == nil {
			return NULL, true
		}
		index := it.itIndex
		if index >= PyTuple_GET_SIZE(seq) {
			it.itSeq = nil
			return NULL, true
		}
		it.itIndex = index + 1
		return PyTuple_GET_ITEM(seq, index), true
	case &PyRangeIter_Type:
		it := cast[_PyRangeIterObject](iter.O)
		if it.len <= 0 {
			return NULL, true
		}
		result := it.start
		it.start = result + it.step
		it.len--
		return PyLong_FromLong(result), true
	}
	return NULL, false
}

// quietLength performs len(v) for an exact built-in container or str.
func quietLength(ts *ThreadState, v Value) (int, bool) {
	switch Py_TYPE(v) {
	case &PyList_Type:
		return PyList_GET_SIZE(asList(v)), true
	case &PyTuple_Type:
		return PyTuple_GET_SIZE(asTuple(v)), true
	case &PyUnicode_Type:
		return PyUnicode_GET_LENGTH(asStr(v)), true
	case &PyDict_Type:
		return asDict(v).maUsed, true
	}
	return 0, false
}
