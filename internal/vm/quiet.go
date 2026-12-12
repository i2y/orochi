// Exact-type "quiet" fast paths (DESIGN.md, Values and objects). These
// functions dispatch only when the outer objects are exact built-in types,
// whose slots cannot be overridden. They call the same slot implementation
// that the full protocol would reach; every other operand combination is
// left to that protocol.

package vm

import (
	"math"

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

// quietFloatCompare compares two exact floats.
func quietFloatCompare(lhs, rhs Value, op int) (Value, bool) {
	if lhs.O != floatObject || rhs.O != floatObject {
		return NULL, false
	}
	a, b := lhs.inlineFloat(), rhs.inlineFloat()
	switch op {
	case Py_LT:
		return PyBool_FromLong(a < b), true
	case Py_LE:
		return PyBool_FromLong(a <= b), true
	case Py_EQ:
		return PyBool_FromLong(a == b), true
	case Py_NE:
		return PyBool_FromLong(a != b), true
	case Py_GT:
		return PyBool_FromLong(a > b), true
	}
	return PyBool_FromLong(a >= b), true
}

// quietBinaryOp performs op for exact built-in operand types. handled is
// false when the operands are not an exact-type combination this fast path
// covers; a NULL result with handled true is an error to propagate.
func quietBinaryOp(ts *ThreadState, op bytecode.Op, lhs, rhs Value) (res Value, handled bool) {
	base := op
	if op >= bytecode.OpInplaceAdd {
		base = op - (bytecode.OpInplaceAdd - bytecode.OpAdd)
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
	if PyLong_CheckExact(lhs) && PyLong_CheckExact(rhs) {
		return long_richcompare(ts, lhs, rhs, op), true
	}
	if PyFloat_CheckExact(lhs) {
		if PyFloat_CheckExact(rhs) || PyLong_CheckExact(rhs) {
			return float_richcompare(ts, lhs, rhs, op), true
		}
	} else if PyLong_CheckExact(lhs) && PyFloat_CheckExact(rhs) {
		return float_richcompare(ts, rhs, lhs, reversedRichCompareOp(op)), true
	}
	if PyUnicode_CheckExact(lhs) && PyUnicode_CheckExact(rhs) {
		return PyUnicode_RichCompare(ts, lhs, rhs, op), true
	}
	if PyList_CheckExact(lhs) && PyList_CheckExact(rhs) {
		return list_richcompare(ts, lhs, rhs, op), true
	}
	if PyTuple_CheckExact(lhs) && PyTuple_CheckExact(rhs) {
		return tuple_richcompare(ts, lhs, rhs, op), true
	}
	if PyDict_CheckExact(lhs) && PyDict_CheckExact(rhs) && (op == Py_EQ || op == Py_NE) {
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
	switch Py_TYPE(container) {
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
	case &PyDict_Type:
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
					copy(lst.ObItem[i:], lst.ObItem[i+1:])
					last := len(lst.ObItem) - 1
					lst.ObItem[last] = NULL
					lst.ObItem = lst.ObItem[:last]
					return 0, true
				}
				lst.ObItem[i] = value
				return 0, true
			}
		}
		return list_ass_subscript(ts, container, key, value), true
	case &PyDict_Type:
		return dict_ass_sub(ts, container, key, value), true
	}
	return 0, false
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
	case &PyDict_Type:
		return PyDict_Contains(ts, container, item), true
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
