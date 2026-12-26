// Translates Objects/abstract.c of CPython 3.15.3: the abstract object
// interface (the number, sequence, mapping and iterator protocols,
// isinstance and issubclass).
//
// orochi: the buffer protocol of abstract.c (PyObject_CheckBuffer,
// PyObject_GetBuffer, PyBuffer_*, ...) is in buffer.go.

package vm

import (
	"math"
	"unsafe"
)

// type_error raises TypeError with msg, which names the type of obj.
func type_error(ts *ThreadState, msg string, obj Value) Value {
	PyErr_Format(ts, PyExc_TypeError, msg, Py_TYPE(obj).TpName)
	return NULL
}

// null_error raises SystemError for a NULL argument, unless an exception
// is set.
func null_error(ts *ThreadState) Value {
	if PyErr_Occurred(ts) == nil {
		PyErr_SetString(ts, PyExc_SystemError, "null argument to internal routine")
	}
	return NULL
}

// Operations on any object

// PyObject_Type returns the type of o.
func PyObject_Type(ts *ThreadState, o Value) Value {
	if o.IsNULL() {
		return null_error(ts)
	}
	return typeValue(Py_TYPE(o))
}

// PyObject_Size returns len(o), or -1 with an exception set.
func PyObject_Size(ts *ThreadState, o Value) int {
	if o.IsNULL() {
		null_error(ts)
		return -1
	}
	if f := Py_TYPE(o).SqLength; f != nil {
		return f(ts, o)
	}
	return PyMapping_Size(ts, o)
}

// PyObject_Length is PyObject_Size.
func PyObject_Length(ts *ThreadState, o Value) int { return PyObject_Size(ts, o) }

// _PyObject_HasLen reports whether o has a length.
func _PyObject_HasLen(o Value) bool {
	t := Py_TYPE(o)
	return t.SqLength != nil || t.MpLength != nil
}

// PyObject_LengthHint returns a non-negative value from o.__len__() or
// o.__length_hint__(). If those methods aren't found the defaultvalue is
// returned. If one of the calls fails with an exception other than
// TypeError this function returns -1.
func PyObject_LengthHint(ts *ThreadState, o Value, defaultvalue int) int {
	if _PyObject_HasLen(o) {
		res := PyObject_Length(ts, o)
		if res < 0 {
			if !PyErr_ExceptionMatches(ts, PyExc_TypeError) {
				return -1
			}
			PyErr_Clear(ts)
		} else {
			return res
		}
	}
	var hint, self Value
	if found := lookupSpecialUnbound(ts, _Py_ID.__length_hint__, o, &hint, &self); found <= 0 {
		if found < 0 || PyErr_Occurred(ts) != nil {
			return -1
		}
		return defaultvalue
	}
	result := callSpecialMethod(ts, hint, self, NULL)
	if result.IsNULL() {
		if PyErr_ExceptionMatches(ts, PyExc_TypeError) {
			PyErr_Clear(ts)
			return defaultvalue
		}
		return -1
	} else if Is(result, Py_NotImplemented) {
		return defaultvalue
	}
	if !PyLong_Check(result) {
		PyErr_Format(ts, PyExc_TypeError, "%T.__length_hint__() must return an int, not %T",
			o, result)
		return -1
	}
	res := PyLong_AsSsize_t(ts, result)
	if res < 0 && PyErr_Occurred(ts) != nil {
		return -1
	}
	if res < 0 {
		PyErr_Format(ts, PyExc_ValueError, "%T.__length_hint__() must return a non-negative int", o)
		return -1
	}
	return res
}

// PyObject_GetItem returns o[key].
func PyObject_GetItem(ts *ThreadState, o, key Value) Value {
	if o.IsNULL() || key.IsNULL() {
		return null_error(ts)
	}
	t := Py_TYPE(o)
	if f := t.MpSubscript; f != nil {
		return f(ts, o, key)
	}
	if t.SqItem != nil {
		if _PyIndex_Check(key) {
			keyValue := PyNumber_AsSsize_t(ts, key, PyExc_IndexError)
			if keyValue == -1 && PyErr_Occurred(ts) != nil {
				return NULL
			}
			return PySequence_GetItem(ts, o, keyValue)
		}
		return type_error(ts, "sequence index must be integer, not '%.200s'", key)
	}
	if PyType_Check(o) {
		// Special case type[int], but disallow other types so str[int] fails
		if asType(o) == &PyType_Type {
			return Py_GenericAlias(ts, o, key)
		}

		var meth Value
		if PyObject_GetOptionalAttr(ts, o, _Py_ID.__class_getitem__.value(), &meth) < 0 {
			return NULL
		}
		if !meth.IsNULL() && !Is(meth, Py_None) {
			return PyObject_CallOneArg(ts, meth, key)
		}
		return PyErr_Format(ts, PyExc_TypeError, "type '%.200s' is not subscriptable", asType(o).TpName)
	}
	return type_error(ts, "'%.200s' object is not subscriptable", o)
}

// PyMapping_GetOptionalItem looks up obj[key]: it returns 1 and sets
// *result when obj has the key, 0 and sets *result to NULL when it has not
// (KeyError), and -1 with an exception set on any other error.
func PyMapping_GetOptionalItem(ts *ThreadState, obj, key Value, result *Value) int {
	if PyAnyDict_CheckExact(obj) {
		return PyDict_GetItemRef(ts, obj, key, result)
	}
	*result = PyObject_GetItem(ts, obj, key)
	if !result.IsNULL() {
		return 1
	}
	if !PyErr_ExceptionMatches(ts, PyExc_KeyError) {
		return -1
	}
	PyErr_Clear(ts)
	return 0
}

// PyObject_SetItem does o[key] = value.
func PyObject_SetItem(ts *ThreadState, o, key, value Value) int {
	if o.IsNULL() || key.IsNULL() || value.IsNULL() {
		null_error(ts)
		return -1
	}
	t := Py_TYPE(o)
	if f := t.MpAssSubscript; f != nil {
		return f(ts, o, key, value)
	}
	if hasSequenceMethods(t) {
		if _PyIndex_Check(key) {
			keyValue := PyNumber_AsSsize_t(ts, key, PyExc_IndexError)
			if keyValue == -1 && PyErr_Occurred(ts) != nil {
				return -1
			}
			return PySequence_SetItem(ts, o, keyValue, value)
		} else if t.SqAssItem != nil {
			type_error(ts, "sequence index must be integer, not '%.200s'", key)
			return -1
		}
	}
	type_error(ts, "'%.200s' object does not support item assignment", o)
	return -1
}

// PyObject_DelItem does del o[key].
func PyObject_DelItem(ts *ThreadState, o, key Value) int {
	if o.IsNULL() || key.IsNULL() {
		null_error(ts)
		return -1
	}
	t := Py_TYPE(o)
	if f := t.MpAssSubscript; f != nil {
		return f(ts, o, key, NULL)
	}
	if hasSequenceMethods(t) {
		if _PyIndex_Check(key) {
			keyValue := PyNumber_AsSsize_t(ts, key, PyExc_IndexError)
			if keyValue == -1 && PyErr_Occurred(ts) != nil {
				return -1
			}
			return PySequence_DelItem(ts, o, keyValue)
		} else if t.SqAssItem != nil {
			type_error(ts, "sequence index must be integer, not '%.200s'", key)
			return -1
		}
	}
	type_error(ts, "'%.200s' object does not support item deletion", o)
	return -1
}

// PyObject_DelItemString does del o[key].
func PyObject_DelItemString(ts *ThreadState, o Value, key string) int {
	okey := PyUnicode_FromString(key)
	if okey.IsNULL() {
		return -1
	}
	return PyObject_DelItem(ts, o, okey)
}

// hasSequenceMethods reports whether t has any slot of the sequence suite:
// whether C's tp_as_sequence is set. orochi: every type here has the
// suite; a static type has it in C when any of its slots is filled (one that
// lacks it gets its base's, which this also answers), and a heap type
// always (type_new_alloc, type_from_slots_or_spec), so a static type that
// stands for one too (specSlots).
func hasSequenceMethods(t *TypeObject) bool {
	if t.TpFlags&Py_TPFLAGS_HEAPTYPE != 0 || t.specSlots {
		return true
	}
	s := &t.PySequenceMethods
	return s.SqLength != nil || s.SqConcat != nil || s.SqRepeat != nil || s.SqItem != nil ||
		s.SqAssItem != nil || s.SqContains != nil || s.SqInplaceConcat != nil || s.SqInplaceRepeat != nil
}

// PyObject_Format returns format(obj, format_spec).
func PyObject_Format(ts *ThreadState, obj, formatSpec Value) Value {
	if !formatSpec.IsNULL() && !PyUnicode_Check(formatSpec) {
		return PyErr_Format(ts, PyExc_SystemError, "Format specifier must be a string, not %.200s",
			Py_TYPE(formatSpec).TpName)
	}
	// Fast path for common types.
	if formatSpec.IsNULL() || PyUnicode_GET_LENGTH(asStr(formatSpec)) == 0 {
		if PyUnicode_CheckExact(obj) {
			return obj
		}
		if PyLong_CheckExact(obj) {
			return PyObject_Str(ts, obj)
		}
	}
	// If no format_spec is provided, use an empty string
	if formatSpec.IsNULL() {
		formatSpec = unicode_empty.value()
	} else if s := asStr(formatSpec); s.ascii && len(s.data) != 0 {
		// orochi: the __format__ of these types is known.
		if PyLong_CheckExact(obj) || PyFloat_CheckExact(obj) || PyUnicode_CheckExact(obj) {
			if r := formatShort(obj, s.data); !r.IsNULL() {
				return r
			}
		}
	}
	// Find the (unbound!) __format__ method
	var meth, self Value
	if lookupSpecialUnbound(ts, _Py_ID.__format__, obj, &meth, &self) <= 0 {
		if PyErr_Occurred(ts) == nil {
			PyErr_Format(ts, PyExc_TypeError, "Type %.100s doesn't define __format__", Py_TYPE(obj).TpName)
		}
		return NULL
	}
	// And call it.
	result := callSpecialMethod(ts, meth, self, formatSpec)
	if !result.IsNULL() && !PyUnicode_Check(result) {
		return PyErr_Format(ts, PyExc_TypeError, "%T.__format__() must return a str, not %T",
			obj, result)
	}
	return result
}

// Operations on numbers

// PyNumber_Check reports whether o is a number.
func PyNumber_Check(o Value) bool {
	if o.IsNULL() {
		return false
	}
	t := Py_TYPE(o)
	return t.NbIndex != nil || t.NbInt != nil || t.NbFloat != nil || PyComplex_Check(o)
}

// Binary operators

// binary_op1 calls the binary slot at op_slot of v's or w's type. Order
// operations are tried until either a valid result or error:
// w.op(v,w)[*], v.op(v,w), w.op(v,w)
//
// [*] only when Py_TYPE(v) != Py_TYPE(w) && Py_TYPE(w) is a subclass of
// Py_TYPE(v)
func binary_op1(ts *ThreadState, v, w Value, opSlot uintptr) Value {
	tv, tw := Py_TYPE(v), Py_TYPE(w)
	slotv := suiteSlotAt(tv, opSlot)
	var slotw unsafe.Pointer
	if tw != tv {
		slotw = suiteSlotAt(tw, opSlot)
		if slotw == slotv {
			slotw = nil
		}
	}
	if slotv != nil {
		if slotw != nil && PyType_IsSubtype(tw, tv) {
			x := asFunc[binaryfunc](slotw)(ts, v, w)
			if !Is(x, Py_NotImplemented) {
				return x
			}
			slotw = nil
		}
		x := asFunc[binaryfunc](slotv)(ts, v, w)
		if !Is(x, Py_NotImplemented) {
			return x
		}
	}
	if slotw != nil {
		x := asFunc[binaryfunc](slotw)(ts, v, w)
		if !Is(x, Py_NotImplemented) {
			return x
		}
	}
	return Py_NotImplemented
}

// binop_type_error raises the TypeError of an operator whose operands do
// not support it.
func binop_type_error(ts *ThreadState, v, w Value, opName string) Value {
	return PyErr_Format(ts, PyExc_TypeError, "unsupported operand type(s) for %.100s: '%.100s' and '%.100s'",
		opName, Py_TYPE(v).TpName, Py_TYPE(w).TpName)
}

// binary_op calls the binary slot at op_slot, raising TypeError when
// neither operand supports it.
func binary_op(ts *ThreadState, v, w Value, opSlot uintptr, opName string) Value {
	result := binary_op1(ts, v, w, opSlot)
	if Is(result, Py_NotImplemented) {
		return binop_type_error(ts, v, w, opName)
	}
	return result
}

// ternary_op calls the ternary slot at op_slot. Order operations are tried
// until either a valid result or error: v.op(v,w,z), w.op(v,w,z),
// z.op(v,w,z)
func ternary_op(ts *ThreadState, v, w, z Value, opSlot uintptr, opName string) Value {
	tv, tw := Py_TYPE(v), Py_TYPE(w)
	slotv := suiteSlotAt(tv, opSlot)
	var slotw unsafe.Pointer
	if tw != tv {
		slotw = suiteSlotAt(tw, opSlot)
		if slotw == slotv {
			slotw = nil
		}
	}
	if slotv != nil {
		if slotw != nil && PyType_IsSubtype(tw, tv) {
			x := asFunc[ternaryfunc](slotw)(ts, v, w, z)
			if !Is(x, Py_NotImplemented) {
				return x
			}
			slotw = nil
		}
		x := asFunc[ternaryfunc](slotv)(ts, v, w, z)
		if !Is(x, Py_NotImplemented) {
			return x
		}
	}
	if slotw != nil {
		x := asFunc[ternaryfunc](slotw)(ts, v, w, z)
		if !Is(x, Py_NotImplemented) {
			return x
		}
	}
	slotz := suiteSlotAt(Py_TYPE(z), opSlot)
	if slotz == slotv || slotz == slotw {
		slotz = nil
	}
	if slotz != nil {
		x := asFunc[ternaryfunc](slotz)(ts, v, w, z)
		if !Is(x, Py_NotImplemented) {
			return x
		}
	}
	if Is(z, Py_None) {
		return PyErr_Format(ts, PyExc_TypeError, "unsupported operand type(s) for %.100s: '%.100s' and '%.100s'",
			opName, Py_TYPE(v).TpName, Py_TYPE(w).TpName)
	}
	return PyErr_Format(ts, PyExc_TypeError, "unsupported operand type(s) for %.100s: '%.100s', '%.100s', '%.100s'",
		opName, Py_TYPE(v).TpName, Py_TYPE(w).TpName, Py_TYPE(z).TpName)
}

// PyNumber_Or returns v | w.
func PyNumber_Or(ts *ThreadState, v, w Value) Value { return binary_op(ts, v, w, offNbOr, "|") }

// PyNumber_Xor returns v ^ w.
func PyNumber_Xor(ts *ThreadState, v, w Value) Value { return binary_op(ts, v, w, offNbXor, "^") }

// PyNumber_And returns v & w.
func PyNumber_And(ts *ThreadState, v, w Value) Value { return binary_op(ts, v, w, offNbAnd, "&") }

// PyNumber_Lshift returns v << w.
func PyNumber_Lshift(ts *ThreadState, v, w Value) Value {
	return binary_op(ts, v, w, offNbLshift, "<<")
}

// PyNumber_Rshift returns v >> w.
func PyNumber_Rshift(ts *ThreadState, v, w Value) Value {
	return binary_op(ts, v, w, offNbRshift, ">>")
}

// PyNumber_Subtract returns v - w.
func PyNumber_Subtract(ts *ThreadState, v, w Value) Value {
	return binary_op(ts, v, w, offNbSubtract, "-")
}

// PyNumber_Divmod returns divmod(v, w).
func PyNumber_Divmod(ts *ThreadState, v, w Value) Value {
	return binary_op(ts, v, w, offNbDivmod, "divmod()")
}

// PyNumber_Add returns v + w.
func PyNumber_Add(ts *ThreadState, v, w Value) Value {
	result := binary_op1(ts, v, w, offNbAdd)
	if !Is(result, Py_NotImplemented) {
		return result
	}
	if f := Py_TYPE(v).SqConcat; f != nil {
		return f(ts, v, w)
	}
	return binop_type_error(ts, v, w, "+")
}

// sequence_repeat calls repeatfunc with seq and the index n.
func sequence_repeat(ts *ThreadState, repeatfunc ssizeargfunc, seq, n Value) Value {
	if !_PyIndex_Check(n) {
		return type_error(ts, "can't multiply sequence by non-int of type '%.200s'", n)
	}
	count := PyNumber_AsSsize_t(ts, n, PyExc_OverflowError)
	if count == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return repeatfunc(ts, seq, count)
}

// PyNumber_Multiply returns v * w.
func PyNumber_Multiply(ts *ThreadState, v, w Value) Value {
	result := binary_op1(ts, v, w, offNbMultiply)
	if Is(result, Py_NotImplemented) {
		if f := Py_TYPE(v).SqRepeat; f != nil {
			return sequence_repeat(ts, f, v, w)
		} else if f := Py_TYPE(w).SqRepeat; f != nil {
			return sequence_repeat(ts, f, w, v)
		}
		result = binop_type_error(ts, v, w, "*")
	}
	return result
}

// PyNumber_MatrixMultiply returns v @ w.
func PyNumber_MatrixMultiply(ts *ThreadState, v, w Value) Value {
	return binary_op(ts, v, w, offNbMatrixMultiply, "@")
}

// PyNumber_FloorDivide returns v // w.
func PyNumber_FloorDivide(ts *ThreadState, v, w Value) Value {
	return binary_op(ts, v, w, offNbFloorDivide, "//")
}

// PyNumber_TrueDivide returns v / w.
func PyNumber_TrueDivide(ts *ThreadState, v, w Value) Value {
	return binary_op(ts, v, w, offNbTrueDivide, "/")
}

// PyNumber_Remainder returns v % w.
func PyNumber_Remainder(ts *ThreadState, v, w Value) Value {
	return binary_op(ts, v, w, offNbRemainder, "%")
}

// PyNumber_Power returns pow(v, w, z).
func PyNumber_Power(ts *ThreadState, v, w, z Value) Value {
	return ternary_op(ts, v, w, z, offNbPower, "** or pow()")
}

// _PyNumber_PowerNoMod returns lhs ** rhs.
func _PyNumber_PowerNoMod(ts *ThreadState, lhs, rhs Value) Value {
	return PyNumber_Power(ts, lhs, rhs, Py_None)
}

// Binary in-place operators

// The in-place operators are defined to fall back to the 'normal', non
// in-place operations, if the in-place methods are not in place.
//
//   - If the left hand object has the appropriate struct members, and they
//     are filled, call the appropriate function and return the result. No
//     coercion is done on the arguments; the left-hand object is the one
//     the operation is performed on, and it's up to the function to deal
//     with the right-hand object.
//
//   - Otherwise, in-place modification is not supported. Handle it exactly
//     as a non in-place operation of the same kind.

// binary_iop1 tries the in-place slot of v, then the binary operation.
func binary_iop1(ts *ThreadState, v, w Value, iopSlot, opSlot uintptr) Value {
	if slot := suiteSlotAt(Py_TYPE(v), iopSlot); slot != nil {
		x := asFunc[binaryfunc](slot)(ts, v, w)
		if !Is(x, Py_NotImplemented) {
			return x
		}
	}
	return binary_op1(ts, v, w, opSlot)
}

// binary_iop is binary_iop1 raising TypeError when nothing supports it.
func binary_iop(ts *ThreadState, v, w Value, iopSlot, opSlot uintptr, opName string) Value {
	result := binary_iop1(ts, v, w, iopSlot, opSlot)
	if Is(result, Py_NotImplemented) {
		return binop_type_error(ts, v, w, opName)
	}
	return result
}

// ternary_iop tries the in-place ternary slot of v, then the ternary
// operation.
func ternary_iop(ts *ThreadState, v, w, z Value, iopSlot, opSlot uintptr, opName string) Value {
	if slot := suiteSlotAt(Py_TYPE(v), iopSlot); slot != nil {
		x := asFunc[ternaryfunc](slot)(ts, v, w, z)
		if !Is(x, Py_NotImplemented) {
			return x
		}
	}
	return ternary_op(ts, v, w, z, opSlot, opName)
}

// PyNumber_InPlaceOr does v |= w.
func PyNumber_InPlaceOr(ts *ThreadState, v, w Value) Value {
	return binary_iop(ts, v, w, offNbInplaceOr, offNbOr, "|=")
}

// PyNumber_InPlaceXor does v ^= w.
func PyNumber_InPlaceXor(ts *ThreadState, v, w Value) Value {
	return binary_iop(ts, v, w, offNbInplaceXor, offNbXor, "^=")
}

// PyNumber_InPlaceAnd does v &= w.
func PyNumber_InPlaceAnd(ts *ThreadState, v, w Value) Value {
	return binary_iop(ts, v, w, offNbInplaceAnd, offNbAnd, "&=")
}

// PyNumber_InPlaceLshift does v <<= w.
func PyNumber_InPlaceLshift(ts *ThreadState, v, w Value) Value {
	return binary_iop(ts, v, w, offNbInplaceLshift, offNbLshift, "<<=")
}

// PyNumber_InPlaceRshift does v >>= w.
func PyNumber_InPlaceRshift(ts *ThreadState, v, w Value) Value {
	return binary_iop(ts, v, w, offNbInplaceRshift, offNbRshift, ">>=")
}

// PyNumber_InPlaceSubtract does v -= w.
func PyNumber_InPlaceSubtract(ts *ThreadState, v, w Value) Value {
	return binary_iop(ts, v, w, offNbInplaceSubtract, offNbSubtract, "-=")
}

// PyNumber_InPlaceMatrixMultiply does v @= w.
func PyNumber_InPlaceMatrixMultiply(ts *ThreadState, v, w Value) Value {
	return binary_iop(ts, v, w, offNbInplaceMatrixMultiply, offNbMatrixMultiply, "@=")
}

// PyNumber_InPlaceFloorDivide does v //= w.
func PyNumber_InPlaceFloorDivide(ts *ThreadState, v, w Value) Value {
	return binary_iop(ts, v, w, offNbInplaceFloorDivide, offNbFloorDivide, "//=")
}

// PyNumber_InPlaceTrueDivide does v /= w.
func PyNumber_InPlaceTrueDivide(ts *ThreadState, v, w Value) Value {
	return binary_iop(ts, v, w, offNbInplaceTrueDivide, offNbTrueDivide, "/=")
}

// PyNumber_InPlaceRemainder does v %= w.
func PyNumber_InPlaceRemainder(ts *ThreadState, v, w Value) Value {
	return binary_iop(ts, v, w, offNbInplaceRemainder, offNbRemainder, "%=")
}

// PyNumber_InPlaceAdd does v += w.
func PyNumber_InPlaceAdd(ts *ThreadState, v, w Value) Value {
	result := binary_iop1(ts, v, w, offNbInplaceAdd, offNbAdd)
	if Is(result, Py_NotImplemented) {
		t := Py_TYPE(v)
		if hasSequenceMethods(t) {
			f := t.SqInplaceConcat
			if f == nil {
				f = t.SqConcat
			}
			if f != nil {
				return f(ts, v, w)
			}
		}
		result = binop_type_error(ts, v, w, "+=")
	}
	return result
}

// PyNumber_InPlaceMultiply does v *= w.
func PyNumber_InPlaceMultiply(ts *ThreadState, v, w Value) Value {
	result := binary_iop1(ts, v, w, offNbInplaceMultiply, offNbMultiply)
	if Is(result, Py_NotImplemented) {
		tv, tw := Py_TYPE(v), Py_TYPE(w)
		if hasSequenceMethods(tv) {
			f := tv.SqInplaceRepeat
			if f == nil {
				f = tv.SqRepeat
			}
			if f != nil {
				return sequence_repeat(ts, f, v, w)
			}
		}
		if hasSequenceMethods(tw) {
			// Note that the right hand operand should not be mutated in
			// this case so sq_inplace_repeat is not used.
			if f := tw.SqRepeat; f != nil {
				return sequence_repeat(ts, f, w, v)
			}
		}
		result = binop_type_error(ts, v, w, "*=")
	}
	return result
}

// PyNumber_InPlacePower does v **= w (with modulus z).
func PyNumber_InPlacePower(ts *ThreadState, v, w, z Value) Value {
	return ternary_iop(ts, v, w, z, offNbInplacePower, offNbPower, "**=")
}

// _PyNumber_InPlacePowerNoMod does lhs **= rhs.
func _PyNumber_InPlacePowerNoMod(ts *ThreadState, lhs, rhs Value) Value {
	return PyNumber_InPlacePower(ts, lhs, rhs, Py_None)
}

// Unary operators and functions

// unaryOp calls the unary slot op of the type of o, which is not NULL.
func unaryOp(ts *ThreadState, o Value, op unaryfunc, descr string) Value {
	if op != nil {
		return op(ts, o)
	}
	return type_error(ts, "bad operand type for "+descr+": '%.200s'", o)
}

// orochi: C's checks of o for NULL are in the testcapi build only: only a C
// function passes it, and with them the evaluation loop does not inline
// these functions.

// PyNumber_Negative returns -o.
func PyNumber_Negative(ts *ThreadState, o Value) Value {
	if testcapiBuild && o.IsNULL() {
		return null_error(ts)
	}
	return unaryOp(ts, o, Py_TYPE(o).NbNegative, "unary -")
}

// PyNumber_Positive returns +o.
func PyNumber_Positive(ts *ThreadState, o Value) Value {
	if testcapiBuild && o.IsNULL() {
		return null_error(ts)
	}
	return unaryOp(ts, o, Py_TYPE(o).NbPositive, "unary +")
}

// PyNumber_Invert returns ~o.
func PyNumber_Invert(ts *ThreadState, o Value) Value {
	if testcapiBuild && o.IsNULL() {
		return null_error(ts)
	}
	return unaryOp(ts, o, Py_TYPE(o).NbInvert, "unary ~")
}

// PyNumber_Absolute returns abs(o).
func PyNumber_Absolute(ts *ThreadState, o Value) Value {
	if testcapiBuild && o.IsNULL() {
		return null_error(ts)
	}
	return unaryOp(ts, o, Py_TYPE(o).NbAbsolute, "abs()")
}

// _PyIndex_Check reports whether obj has __index__.
func _PyIndex_Check(obj Value) bool { return Py_TYPE(obj).NbIndex != nil }

// PyIndex_Check reports whether obj has __index__.
func PyIndex_Check(obj Value) bool { return _PyIndex_Check(obj) }

// _PyNumber_Index returns a Python int from the object item. Can return
// an instance of int subclass. Raise TypeError if the result is not an int
// or if the object cannot be interpreted as an index.
func _PyNumber_Index(ts *ThreadState, item Value) Value {
	if item.IsNULL() {
		return null_error(ts)
	}
	if PyLong_Check(item) {
		return item
	}
	if !_PyIndex_Check(item) {
		return PyErr_Format(ts, PyExc_TypeError, "'%.200s' object cannot be interpreted as an integer",
			Py_TYPE(item).TpName)
	}
	result := Py_TYPE(item).NbIndex(ts, item)
	if result.IsNULL() || PyLong_CheckExact(result) {
		return result
	}
	if !PyLong_Check(result) {
		return PyErr_Format(ts, PyExc_TypeError, "%T.__index__() must return an int, not %T",
			item, result)
	}
	// Issue #17576: warn if 'result' not of exact type int.
	if PyErr_WarnFormat(ts, PyExc_DeprecationWarning, 1,
		"%T.__index__() must return an int, not %T.  "+
			"The ability to return an instance of a strict subclass of int "+
			"is deprecated, and may be removed in a future version of Python.",
		item, result) != 0 {
		return NULL
	}
	return result
}

// PyNumber_Index returns an exact Python int from the object item. Raise
// TypeError if the result is not an int or if the object cannot be
// interpreted as an index.
func PyNumber_Index(ts *ThreadState, item Value) Value {
	result := _PyNumber_Index(ts, item)
	if !result.IsNULL() && !PyLong_CheckExact(result) {
		result = _PyLong_Copy(result)
	}
	return result
}

// PyNumber_AsSsize_t returns item as an index. On overflow it raises err,
// or clips to the int range when err is nil.
func PyNumber_AsSsize_t(ts *ThreadState, item Value, err *TypeObject) int {
	if item.isSmallInt() {
		return int(item.smallInt())
	}
	value := _PyNumber_Index(ts, item)
	if value.IsNULL() {
		return -1
	}
	// We're done if PyLong_AsSsize_t() returns without error.
	result := PyLong_AsSsize_t(ts, value)
	if result != -1 {
		return result
	}
	runerr := PyErr_Occurred(ts)
	if runerr == nil {
		return result
	}
	// Error handling code -- only manage OverflowError differently
	if !PyErr_GivenExceptionMatches(ts, typeValue(runerr), typeValue(PyExc_OverflowError)) {
		return result
	}
	PyErr_Clear(ts)
	// If no error-handling desired then the default clipping is
	// sufficient.
	if err == nil {
		// Whether or not it is less than or equal to zero is determined
		// by the sign of ob_size
		if _PyLong_IsNegative(value) {
			return math.MinInt
		}
		return math.MaxInt
	}
	// Otherwise replace the error with caller's error object.
	PyErr_Format(ts, err, "cannot fit '%.200s' into an index-sized integer", Py_TYPE(item).TpName)
	return result
}

// PyNumber_Long returns int(o).
func PyNumber_Long(ts *ThreadState, o Value) Value {
	if o.IsNULL() {
		return null_error(ts)
	}
	if PyLong_CheckExact(o) {
		return o
	}
	t := Py_TYPE(o)
	if t.NbInt != nil { // This should include subclasses of int
		// Convert using the nb_int slot, which should return something
		// of exact type int.
		result := t.NbInt(ts, o)
		if result.IsNULL() || PyLong_CheckExact(result) {
			return result
		}
		if !PyLong_Check(result) {
			return PyErr_Format(ts, PyExc_TypeError, "%T.__int__() must return an int, not %T",
				o, result)
		}
		// Issue #17576: warn if 'result' not of exact type int.
		if PyErr_WarnFormat(ts, PyExc_DeprecationWarning, 1,
			"%T.__int__() must return an int, not %T.  "+
				"The ability to return an instance of a strict subclass of int "+
				"is deprecated, and may be removed in a future version of Python.",
			o, result) != 0 {
			return NULL
		}
		return _PyLong_Copy(result)
	}
	if t.NbIndex != nil {
		return PyNumber_Index(ts, o)
	}
	if PyUnicode_Check(o) {
		// The below check is done in PyLong_FromUnicodeObject().
		return PyLong_FromUnicodeObject(ts, o, 10)
	}
	if PyBytes_Check(o) {
		// need to do extra error checking that PyLong_FromString() doesn't
		// do. In particular int('9\x005') must raise an exception, not
		// truncate at the null.
		return _PyLong_FromBytes(ts, asBytes(o).obSval, 10)
	}

	if PyByteArray_Check(o) {
		// orochi: a copy of the bytes, where C points into them.
		return _PyLong_FromBytes(ts, string(PyByteArray_AS_STRING(o)), 10)
	}

	var view Py_buffer
	if PyObject_GetBuffer(ts, o, &view, PyBUF_SIMPLE) == 0 {
		var bytes Value

		/* Copy to NUL-terminated buffer. */
		bytes = bytesCopy(view.Buf[:view.Len]) // PyBytes_FromStringAndSize(view.buf, view.len)
		result := _PyLong_FromBytes(ts, PyBytes_AS_STRING(bytes), 10)
		PyBuffer_Release(ts, &view)
		return result
	}

	return type_error(ts, "int() argument must be a string, a bytes-like object "+
		"or a real number, not '%.200s'", o)
}

// PyNumber_Float returns float(o).
func PyNumber_Float(ts *ThreadState, o Value) Value {
	if o.IsNULL() {
		return null_error(ts)
	}
	if PyFloat_CheckExact(o) {
		return o
	}
	t := Py_TYPE(o)
	if f := t.NbFloat; f != nil { // This should include subclasses of float
		res := f(ts, o)
		if res.IsNULL() || PyFloat_CheckExact(res) {
			return res
		}
		if !PyFloat_Check(res) {
			return PyErr_Format(ts, PyExc_TypeError, "%T.__float__() must return a float, not %T",
				o, res)
		}
		// Issue #26983: warn if 'res' not of exact type float.
		if PyErr_WarnFormat(ts, PyExc_DeprecationWarning, 1,
			"%T.__float__() must return a float, not %T.  "+
				"The ability to return an instance of a strict subclass of float "+
				"is deprecated, and may be removed in a future version of Python.",
			o, res) != 0 {
			return NULL
		}
		return PyFloat_FromDouble(PyFloat_AS_DOUBLE(res))
	}
	if t.NbIndex != nil {
		res := _PyNumber_Index(ts, o)
		if res.IsNULL() {
			return NULL
		}
		val := PyLong_AsDouble(ts, res)
		if val == -1.0 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		return PyFloat_FromDouble(val)
	}
	// A float subclass with nb_float == NULL
	if PyFloat_Check(o) {
		return PyFloat_FromDouble(PyFloat_AS_DOUBLE(o))
	}
	return PyFloat_FromString(ts, o)
}

// Operations on sequences

// PyNumber_ToBase returns n, an integer by __index__, in base 2, 8, 10 or
// 16, with the prefix of the base: bin(), oct() and hex().
func PyNumber_ToBase(ts *ThreadState, n Value, base int) Value {
	if !(base == 2 || base == 8 || base == 10 || base == 16) {
		PyErr_SetString(ts, PyExc_SystemError,
			"PyNumber_ToBase: base must be 2, 8, 10 or 16")
		return NULL
	}
	index := _PyNumber_Index(ts, n)
	if index.IsNULL() {
		return NULL
	}
	return _PyLong_Format(ts, index, base)
}

/* Operations on sequences */

// PySequence_Check reports whether s is a sequence.
func PySequence_Check(s Value) bool {
	if PyDict_Check(s) {
		return false
	}
	return Py_TYPE(s).SqItem != nil
}

// PySequence_Size returns len(s) for a sequence s.
func PySequence_Size(ts *ThreadState, s Value) int {
	if s.IsNULL() {
		null_error(ts)
		return -1
	}
	t := Py_TYPE(s)
	if f := t.SqLength; f != nil {
		return f(ts, s)
	}
	if t.MpLength != nil {
		type_error(ts, "%.200s is not a sequence", s)
		return -1
	}
	type_error(ts, "object of type '%.200s' has no len()", s)
	return -1
}

// PySequence_Length is PySequence_Size.
func PySequence_Length(ts *ThreadState, s Value) int { return PySequence_Size(ts, s) }

// PySequence_Concat returns s + o for sequences.
func PySequence_Concat(ts *ThreadState, s, o Value) Value {
	if s.IsNULL() || o.IsNULL() {
		return null_error(ts)
	}
	if f := Py_TYPE(s).SqConcat; f != nil {
		return f(ts, s, o)
	}
	// Instances of user classes defining an __add__() method only have an
	// nb_add slot, not an sq_concat slot. So we fall back to nb_add if
	// both arguments appear to be sequences.
	if PySequence_Check(s) && PySequence_Check(o) {
		result := binary_op1(ts, s, o, offNbAdd)
		if !Is(result, Py_NotImplemented) {
			return result
		}
	}
	return type_error(ts, "'%.200s' object can't be concatenated", s)
}

// PySequence_Repeat returns o * count for a sequence o.
func PySequence_Repeat(ts *ThreadState, o Value, count int) Value {
	if o.IsNULL() {
		return null_error(ts)
	}
	if f := Py_TYPE(o).SqRepeat; f != nil {
		return f(ts, o, count)
	}
	// Instances of user classes defining a __mul__() method only have an
	// nb_multiply slot, not an sq_repeat slot. so we fall back to
	// nb_multiply if o appears to be a sequence.
	if PySequence_Check(o) {
		n := MakeInt(int64(count))
		result := binary_op1(ts, o, n, offNbMultiply)
		if !Is(result, Py_NotImplemented) {
			return result
		}
	}
	return type_error(ts, "'%.200s' object can't be repeated", o)
}

// PySequence_InPlaceConcat does s += o for sequences.
func PySequence_InPlaceConcat(ts *ThreadState, s, o Value) Value {
	if s.IsNULL() || o.IsNULL() {
		return null_error(ts)
	}
	t := Py_TYPE(s)
	if f := t.SqInplaceConcat; f != nil {
		return f(ts, s, o)
	}
	if f := t.SqConcat; f != nil {
		return f(ts, s, o)
	}
	if PySequence_Check(s) && PySequence_Check(o) {
		result := binary_iop1(ts, s, o, offNbInplaceAdd, offNbAdd)
		if !Is(result, Py_NotImplemented) {
			return result
		}
	}
	return type_error(ts, "'%.200s' object can't be concatenated", s)
}

// PySequence_InPlaceRepeat does o *= count for a sequence o.
func PySequence_InPlaceRepeat(ts *ThreadState, o Value, count int) Value {
	if o.IsNULL() {
		return null_error(ts)
	}
	t := Py_TYPE(o)
	if f := t.SqInplaceRepeat; f != nil {
		return f(ts, o, count)
	}
	if f := t.SqRepeat; f != nil {
		return f(ts, o, count)
	}
	if PySequence_Check(o) {
		n := MakeInt(int64(count))
		result := binary_iop1(ts, o, n, offNbInplaceMultiply, offNbMultiply)
		if !Is(result, Py_NotImplemented) {
			return result
		}
	}
	return type_error(ts, "'%.200s' object can't be repeated", o)
}

// PySequence_GetItem returns s[i].
func PySequence_GetItem(ts *ThreadState, s Value, i int) Value {
	if s.IsNULL() {
		return null_error(ts)
	}
	t := Py_TYPE(s)
	if f := t.SqItem; f != nil {
		if i < 0 {
			if length := t.SqLength; length != nil {
				l := length(ts, s)
				if l < 0 {
					return NULL
				}
				i += l
			}
		}
		return f(ts, s, i)
	}
	if t.MpSubscript != nil {
		return type_error(ts, "%.200s is not a sequence", s)
	}
	return type_error(ts, "'%.200s' object does not support indexing", s)
}

// PySequence_GetSlice returns s[i1:i2].
func PySequence_GetSlice(ts *ThreadState, s Value, i1, i2 int) Value {
	if s.IsNULL() {
		return null_error(ts)
	}
	if f := Py_TYPE(s).MpSubscript; f != nil {
		slice := _PySlice_FromIndices(i1, i2)
		return f(ts, s, slice)
	}
	return type_error(ts, "'%.200s' object is unsliceable", s)
}

// PySequence_SetItem does s[i] = o.
func PySequence_SetItem(ts *ThreadState, s Value, i int, o Value) int {
	if s.IsNULL() {
		null_error(ts)
		return -1
	}
	t := Py_TYPE(s)
	if f := t.SqAssItem; f != nil {
		if i < 0 {
			if length := t.SqLength; length != nil {
				l := length(ts, s)
				if l < 0 {
					return -1
				}
				i += l
			}
		}
		return f(ts, s, i, o)
	}
	if t.MpAssSubscript != nil {
		type_error(ts, "%.200s is not a sequence", s)
		return -1
	}
	type_error(ts, "'%.200s' object does not support item assignment", s)
	return -1
}

// PySequence_DelItem does del s[i].
func PySequence_DelItem(ts *ThreadState, s Value, i int) int {
	if s.IsNULL() {
		null_error(ts)
		return -1
	}
	t := Py_TYPE(s)
	if f := t.SqAssItem; f != nil {
		if i < 0 {
			if length := t.SqLength; length != nil {
				l := length(ts, s)
				if l < 0 {
					return -1
				}
				i += l
			}
		}
		return f(ts, s, i, NULL)
	}
	if t.MpAssSubscript != nil {
		type_error(ts, "%.200s is not a sequence", s)
		return -1
	}
	type_error(ts, "'%.200s' object doesn't support item deletion", s)
	return -1
}

// PySequence_SetSlice does s[i1:i2] = o.
func PySequence_SetSlice(ts *ThreadState, s Value, i1, i2 int, o Value) int {
	if s.IsNULL() {
		null_error(ts)
		return -1
	}
	if f := Py_TYPE(s).MpAssSubscript; f != nil {
		slice := _PySlice_FromIndices(i1, i2)
		return f(ts, s, slice, o)
	}
	type_error(ts, "'%.200s' object doesn't support slice assignment", s)
	return -1
}

// PySequence_DelSlice does del s[i1:i2].
func PySequence_DelSlice(ts *ThreadState, s Value, i1, i2 int) int {
	if s.IsNULL() {
		null_error(ts)
		return -1
	}
	if f := Py_TYPE(s).MpAssSubscript; f != nil {
		slice := _PySlice_FromIndices(i1, i2)
		return f(ts, s, slice, NULL)
	}
	type_error(ts, "'%.200s' object doesn't support slice deletion", s)
	return -1
}

// PySequence_Tuple returns tuple(v).
func PySequence_Tuple(ts *ThreadState, v Value) Value {
	if v.IsNULL() {
		return null_error(ts)
	}
	// Special-case the common tuple and list cases, for efficiency.
	if PyTuple_CheckExact(v) {
		// Note that we can't know whether it's safe to return a tuple
		// *subclass* instance as-is, hence the restriction to exact tuples
		// here. In contrast, lists always make a copy, so there's no need
		// for exactness below.
		return v
	}
	if PyList_CheckExact(v) {
		return PyList_AsTuple(ts, v)
	}
	if PyUnicode_CheckExact(v) && asStr(v).data != "" { // orochi: without an iterator
		if largeRefused(ts, PyUnicode_GET_LENGTH(asStr(v))*sizeofValue) {
			return NULL
		}
		items := make([]Value, PyUnicode_GET_LENGTH(asStr(v)))
		if strChars(ts, asStr(v), items) < len(items) {
			return NULL
		}
		return tupleFromSlice(items).value()
	}
	if b, ok := exactBytes(v); ok && len(b) != 0 { // orochi: without an iterator
		items := make([]Value, len(b))
		for i, c := range b {
			items[i] = MakeInt(int64(c))
		}
		return tupleFromSlice(items).value()
	}
	// Get iterator.
	it := PyObject_GetIter(ts, v)
	if it.IsNULL() {
		return NULL
	}
	var items []Value
	for {
		item := PyIter_Next(ts, it)
		if item.IsNULL() {
			if PyErr_Occurred(ts) != nil {
				return NULL
			}
			break
		}
		items = append(items, item)
	}
	return tupleFromSlice(items).value()
}

// PySequence_List returns list(v).
func PySequence_List(ts *ThreadState, v Value) Value {
	if v.IsNULL() {
		return null_error(ts)
	}
	result := PyList_New(0)
	if _list_extend(ts, result, v) < 0 {
		return NULL
	}
	return result.value()
}

// PySequence_Fast returns v when it is a list or a tuple, else list(v),
// raising TypeError with the message m when v is not iterable.
func PySequence_Fast(ts *ThreadState, v Value, m string) Value {
	if v.IsNULL() {
		return null_error(ts)
	}
	if PyList_CheckExact(v) || PyTuple_CheckExact(v) {
		return v
	}
	if exactDeque(v) != nil || PyUnicode_CheckExact(v) {
		return PySequence_List(ts, v) // orochi: without an iterator
	}
	it := PyObject_GetIter(ts, v)
	if it.IsNULL() {
		if PyErr_ExceptionMatches(ts, PyExc_TypeError) {
			PyErr_SetString(ts, PyExc_TypeError, m)
		}
		return NULL
	}
	return PySequence_List(ts, it)
}

// PySequence_Fast_ITEMS returns the items of a list or a tuple that
// PySequence_Fast returned.
func PySequence_Fast_ITEMS(v Value) []Value {
	if PyList_Check(v) {
		return asList(v).ObItem
	}
	return asTuple(v).ObItem
}

// The operations of _PySequence_IterSearch.
const (
	PY_ITERSEARCH_COUNT    = 1
	PY_ITERSEARCH_INDEX    = 2
	PY_ITERSEARCH_CONTAINS = 3
)

// _PySequence_IterSearch iterates over seq. Result depends on the
// operation:
//
//	PY_ITERSEARCH_COUNT:  -1 if error, else # of times obj appears in seq.
//	PY_ITERSEARCH_INDEX:  0-based index of first occurrence of obj in seq;
//	  set ValueError and return -1 if none found; also return -1 on error.
//	PY_ITERSEARCH_CONTAINS:  return 1 if obj in seq, else 0; -1 on error.
func _PySequence_IterSearch(ts *ThreadState, seq, obj Value, operation int) int {
	if seq.IsNULL() || obj.IsNULL() {
		null_error(ts)
		return -1
	}
	it := PyObject_GetIter(ts, seq)
	if it.IsNULL() {
		if PyErr_ExceptionMatches(ts, PyExc_TypeError) {
			if operation == PY_ITERSEARCH_CONTAINS {
				type_error(ts, "argument of type '%.200s' is not a container or iterable", seq)
			} else {
				type_error(ts, "argument of type '%.200s' is not iterable", seq)
			}
		}
		return -1
	}
	n := 0
	wrapped := false // for PY_ITERSEARCH_INDEX, true iff n wrapped around
	for {
		item := PyIter_Next(ts, it)
		if item.IsNULL() {
			if PyErr_Occurred(ts) != nil {
				return -1
			}
			break
		}
		var cmp int
		if item.isInlineFloat() && Py_TYPE(it) == &_PyMemoryIter_Type {
			// orochi: every item of a memoryview is a new object.
			cmp = richCompareNewItem(ts, item, obj)
		} else {
			cmp = PyObject_RichCompareBool(ts, item, obj, Py_EQ)
		}
		if cmp < 0 {
			return -1
		}
		if cmp > 0 {
			switch operation {
			case PY_ITERSEARCH_COUNT:
				if n == math.MaxInt {
					PyErr_SetString(ts, PyExc_OverflowError, "count exceeds C integer size")
					return -1
				}
				n++
			case PY_ITERSEARCH_INDEX:
				if wrapped {
					PyErr_SetString(ts, PyExc_OverflowError, "index exceeds C integer size")
					return -1
				}
				return n
			case PY_ITERSEARCH_CONTAINS:
				return 1
			default:
				panic("unreachable")
			}
		}
		if operation == PY_ITERSEARCH_INDEX {
			if n == math.MaxInt {
				wrapped = true
			}
			n++
		}
	}
	if operation != PY_ITERSEARCH_INDEX {
		return n
	}
	PyErr_SetString(ts, PyExc_ValueError, "sequence.index(x): x not in sequence")
	return -1
}

// PySequence_Count returns the number of times o appears in s.
func PySequence_Count(ts *ThreadState, s, o Value) int {
	return _PySequence_IterSearch(ts, s, o, PY_ITERSEARCH_COUNT)
}

// PySequence_Contains returns -1 if error; 1 if ob in seq; 0 if ob not in
// seq. Use sq_contains if possible, else defer to _PySequence_IterSearch().
func PySequence_Contains(ts *ThreadState, seq, ob Value) int {
	if f := Py_TYPE(seq).SqContains; f != nil {
		return f(ts, seq, ob)
	}
	return _PySequence_IterSearch(ts, seq, ob, PY_ITERSEARCH_CONTAINS)
}

// PySequence_In is PySequence_Contains.
func PySequence_In(ts *ThreadState, w, v Value) int { return PySequence_Contains(ts, w, v) }

// PySequence_Index returns the index of the first o in s.
func PySequence_Index(ts *ThreadState, s, o Value) int {
	return _PySequence_IterSearch(ts, s, o, PY_ITERSEARCH_INDEX)
}

// Operations on mappings

// PyMapping_Check reports whether o is a mapping.
func PyMapping_Check(o Value) bool {
	return !o.IsNULL() && Py_TYPE(o).MpSubscript != nil
}

// PyMapping_Size returns len(o) for a mapping o.
func PyMapping_Size(ts *ThreadState, o Value) int {
	if o.IsNULL() {
		null_error(ts)
		return -1
	}
	t := Py_TYPE(o)
	if f := t.MpLength; f != nil {
		return f(ts, o)
	}
	if t.SqLength != nil {
		type_error(ts, "%.200s is not a mapping", o)
		return -1
	}
	// PyMapping_Size() can be called from PyObject_Size().
	type_error(ts, "object of type '%.200s' has no len()", o)
	return -1
}

// PyMapping_Length is PyMapping_Size.
func PyMapping_Length(ts *ThreadState, o Value) int { return PyMapping_Size(ts, o) }

// PyMapping_GetItemString returns o[key].
func PyMapping_GetItemString(ts *ThreadState, o Value, key string) Value {
	return PyObject_GetItem(ts, o, PyUnicode_FromString(key))
}

// PyMapping_GetOptionalItemString is PyMapping_GetOptionalItem with a
// string key.
func PyMapping_GetOptionalItemString(ts *ThreadState, obj Value, key string, result *Value) int {
	return PyMapping_GetOptionalItem(ts, obj, PyUnicode_FromString(key), result)
}

// PyMapping_SetItemString does o[key] = value.
func PyMapping_SetItemString(ts *ThreadState, o Value, key string, value Value) int {
	return PyObject_SetItem(ts, o, PyUnicode_FromString(key), value)
}

// PyMapping_HasKeyWithError reports whether obj has key: 1 or 0, or -1 with
// an exception set.
func PyMapping_HasKeyWithError(ts *ThreadState, obj, key Value) int {
	var res Value
	return PyMapping_GetOptionalItem(ts, obj, key, &res)
}

// PyMapping_HasKeyStringWithError is PyMapping_HasKeyWithError with a
// string key.
func PyMapping_HasKeyStringWithError(ts *ThreadState, obj Value, key string) int {
	var res Value
	return PyMapping_GetOptionalItemString(ts, obj, key, &res)
}

// method_output_as_list calls o.meth() and returns its output as a list.
// This function is quite similar to PySequence_Fast(), but specialized to
// be a helper for PyMapping_Keys(), PyMapping_Items() and
// PyMapping_Values().
func method_output_as_list(ts *ThreadState, o Value, meth *StrObject) Value {
	methOutput := PyObject_CallMethodNoArgs(ts, o, meth.value())
	if methOutput.IsNULL() || PyList_CheckExact(methOutput) {
		return methOutput
	}
	it := PyObject_GetIter(ts, methOutput)
	if it.IsNULL() {
		if PyErr_ExceptionMatches(ts, PyExc_TypeError) {
			PyErr_Format(ts, PyExc_TypeError, "%T.%U() must return an iterable, not %T",
				o, meth.value(), methOutput)
		}
		return NULL
	}
	return PySequence_List(ts, it)
}

// PyMapping_Keys returns list(o.keys()).
func PyMapping_Keys(ts *ThreadState, o Value) Value {
	if o.IsNULL() {
		return null_error(ts)
	}
	if PyAnyDict_CheckExact(o) {
		return PyDict_Keys(ts, o)
	}
	return method_output_as_list(ts, o, _Py_ID.keys)
}

// PyMapping_Items returns list(o.items()).
func PyMapping_Items(ts *ThreadState, o Value) Value {
	if o.IsNULL() {
		return null_error(ts)
	}
	if PyAnyDict_CheckExact(o) {
		return PyDict_Items(ts, o)
	}
	return method_output_as_list(ts, o, _Py_ID.items)
}

// PyMapping_Values returns list(o.values()).
func PyMapping_Values(ts *ThreadState, o Value) Value {
	if o.IsNULL() {
		return null_error(ts)
	}
	if PyAnyDict_CheckExact(o) {
		return PyDict_Values(ts, o)
	}
	return method_output_as_list(ts, o, _Py_ID.values)
}

// isinstance(), issubclass()

// abstract_get_bases returns cls.__bases__ when it is a tuple. It returns
// NULL with no exception set when the attribute is missing or not a tuple,
// and NULL with the exception set on any other error; callers test
// PyErr_Occurred() to tell them apart.
func abstract_get_bases(ts *ThreadState, cls Value) Value {
	var bases Value
	PyObject_GetOptionalAttr(ts, cls, _Py_ID.__bases__.value(), &bases)
	if !bases.IsNULL() && !PyTuple_Check(bases) {
		return NULL
	}
	return bases
}

// abstract_issubclass reports whether derived is cls or one of its bases
// (through __bases__).
func abstract_issubclass(ts *ThreadState, derived, cls Value) int {
	var bases Value
	var n int
	for rounds := 1; ; rounds++ {
		if Is(derived, cls) {
			return 1
		}
		// orochi: the __bases__ of an object that is not a type can lead back
		// to the object, and C goes round for good.
		if rounds&1023 == 0 && _PyIter_CheckBounds(ts, 1024) != 0 {
			return -1
		}
		bases = abstract_get_bases(ts, derived)
		if bases.IsNULL() {
			if PyErr_Occurred(ts) != nil {
				return -1
			}
			return 0
		}
		n = len(asTuple(bases).ObItem)
		if n == 0 {
			return 0
		}
		// Avoid recursivity in the single inheritance case
		if n == 1 {
			derived = asTuple(bases).ObItem[0]
			continue
		}
		break
	}
	if _Py_CheckVisit(ts) || _Py_EnterRecursiveCallTstate(ts, " in __issubclass__") != 0 {
		return -1
	}
	r := 0
	for i := 0; i < n; i++ {
		r = abstract_issubclass(ts, asTuple(bases).ObItem[i], cls)
		if r != 0 {
			break
		}
	}
	_Py_LeaveRecursiveCall(ts)
	return r
}

// check_class reports (with -1) whether cls has a __bases__ tuple, raising
// TypeError with error when it has not and nothing else was raised.
func check_class(ts *ThreadState, cls Value, error string) int {
	bases := abstract_get_bases(ts, cls)
	if bases.IsNULL() {
		// Do not mask errors.
		if PyErr_Occurred(ts) == nil {
			PyErr_SetString(ts, PyExc_TypeError, error)
		}
		return 0
	}
	return -1
}

// object_isinstance is isinstance(inst, cls) without __instancecheck__.
func object_isinstance(ts *ThreadState, inst, cls Value) int {
	var icls Value
	var retval int
	if PyType_Check(cls) {
		retval = b2i(PyObject_TypeCheck(inst, asType(cls)))
		if retval == 0 && !classIsType(ts, inst) {
			retval = PyObject_GetOptionalAttr(ts, inst, _Py_ID.__class__.value(), &icls)
			if !icls.IsNULL() {
				if !Is(icls, typeValue(Py_TYPE(inst))) && PyType_Check(icls) {
					retval = b2i(PyType_IsSubtype(asType(icls), asType(cls)))
				} else {
					retval = 0
				}
			}
		}
	} else {
		if check_class(ts, cls, "isinstance() arg 2 must be a type, a tuple of types, or a union") == 0 {
			return -1
		}
		retval = PyObject_GetOptionalAttr(ts, inst, _Py_ID.__class__.value(), &icls)
		if !icls.IsNULL() {
			retval = abstract_issubclass(ts, icls, cls)
		}
	}
	return retval
}

// classIsType reports whether inst.__class__ is known to be the type of inst
// without asking: inst has the attribute lookup of object or of type, which
// find the __class__ of object, a data descriptor. False means not known.
func classIsType(ts *ThreadState, inst Value) bool {
	tp := Py_TYPE(inst)
	if v := tp.TpVersionTag; v != 0 && v == tp.plainClassVersion {
		return true
	}
	if !isFunc(tp.TpGetattro, PyObject_GenericGetAttr) && !isFunc(tp.TpGetattro, type_getattro) || !_PyType_IsReady(tp) {
		return false
	}
	descr, version := _PyType_LookupAndVersion(ts, tp, _Py_ID.__class__)
	if descr.IsNULL() || Py_TYPE(descr) != &PyGetSetDescr_Type ||
		!isFunc(cast[PyGetSetDescrObject](descr.O).dGetset.Get, object_get_class) {
		return false
	}
	if tp.TpFlags&Py_TPFLAGS_HEAPTYPE != 0 {
		// The static types belong to all interpreters.
		tp.plainClassVersion = version // of before the lookup, which can modify tp
	}
	return true
}

// object_recursive_isinstance is isinstance(inst, cls).
func object_recursive_isinstance(ts *ThreadState, inst, cls Value) int {
	// Quick test for an exact match
	if Is(typeValue(Py_TYPE(inst)), cls) {
		return 1
	}
	// We know what type's __instancecheck__ does.
	if PyType_CheckExact(cls) {
		return object_isinstance(ts, inst, cls)
	}
	meta := Py_TYPE(cls)
	if v := meta.TpVersionTag; v != 0 && v == meta.plainCheckVersion {
		return object_isinstance(ts, inst, cls)
	}
	if _PyUnion_Check(cls) {
		cls = _Py_union_args(cls)
	}

	if PyTuple_Check(cls) {
		// Not a general sequence -- that opens up the road to recursion
		// and stack overflow.
		if _Py_CheckVisit(ts) || _Py_EnterRecursiveCallTstate(ts, " in __instancecheck__") != 0 {
			return -1
		}
		r := 0
		plain := false // classIsType(inst), asked for once
		for _, item := range asTuple(cls).ObItem {
			switch {
			case !PyType_CheckExact(item):
				// What this calls can change the type of inst.
				plain = false
				r = object_recursive_isinstance(ts, inst, item)
			case PyObject_TypeCheck(inst, asType(item)):
				r = 1
			case plain:
				continue
			case classIsType(ts, inst):
				plain = true
				continue
			default:
				r = object_isinstance(ts, inst, item)
			}
			if r != 0 {
				// either found it, or got an error
				break
			}
		}
		_Py_LeaveRecursiveCallTstate(ts)
		return r
	}
	// orochi: _PyObject_LookupSpecialMethod in place of
	// _PyObject_LookupSpecial (see callSpecialCheck).
	var checker, self Value
	version := meta.TpVersionTag
	switch _PyObject_LookupSpecialMethod(ts, _Py_ID.__instancecheck__, cls, &checker, &self) {
	case 1:
		if isMethodOfType(checker, "__instancecheck__") && PyType_Check(cls) && !self.IsNULL() {
			if meta.TpFlags&Py_TPFLAGS_HEAPTYPE != 0 {
				meta.plainCheckVersion = version // of before the lookup, which can modify meta
			}
			return object_isinstance(ts, inst, cls)
		}
		if _Py_EnterRecursiveCallTstate(ts, " in __instancecheck__") != 0 {
			return -1
		}
		res := callSpecialCheck(ts, checker, self, inst)
		_Py_LeaveRecursiveCallTstate(ts)
		if res.IsNULL() {
			return -1
		}
		return PyObject_IsTrue(ts, res)
	case -1:
		return -1
	}
	// cls has no __instancecheck__() method
	return object_isinstance(ts, inst, cls)
}

// isMethodOfType reports whether checker is the method name of type itself,
// which a metaclass without its own inherits: what it does is known, as for a
// class whose type is type.
func isMethodOfType(checker Value, name string) bool {
	if !Py_IS_TYPE(checker, &PyMethodDescr_Type) {
		return false
	}
	descr := cast[PyMethodDescrObject](checker.O)
	return descr.dType == &PyType_Type && descr.dMethod.MlName == name
}

// callSpecialCheck calls the __instancecheck__ or __subclasscheck__ that
// _PyObject_LookupSpecialMethod found on the type of cls (self is cls, or
// NULL when the checker is already bound) with arg. orochi: CPython binds
// the checker with _PyObject_LookupSpecial and calls the bound method; a
// method descriptor (a Python function, as ABCMeta's checkers are) is
// called with cls first instead, which Py_TPFLAGS_METHOD_DESCRIPTOR
// promises is the same call, without the temporary bound method that
// CPython takes from a free list and Go would allocate. An error from
// __get__ still propagates, as with _PyObject_LookupSpecial.
func callSpecialCheck(ts *ThreadState, checker, self, arg Value) Value {
	if self.IsNULL() {
		return PyObject_CallOneArg(ts, checker, arg)
	}
	if res := cachedSpecialCheck(ts, checker, self, arg); !res.IsNULL() {
		return res
	}
	return vectorcall_unbound(ts, 1, checker, []Value{self, arg})
}

// PyObject_IsInstance returns isinstance(inst, cls): 1 or 0, or -1 with an
// exception set.
func PyObject_IsInstance(ts *ThreadState, inst, cls Value) int {
	return object_recursive_isinstance(ts, inst, cls)
}

// recursive_issubclass is issubclass(derived, cls) without
// __subclasscheck__.
func recursive_issubclass(ts *ThreadState, derived, cls Value) int {
	if PyType_Check(cls) && PyType_Check(derived) {
		// Fast path (non-recursive)
		return b2i(PyType_IsSubtype(asType(derived), asType(cls)))
	}
	if check_class(ts, derived, "issubclass() arg 1 must be a class") == 0 {
		return -1
	}
	if !_PyUnion_Check(cls) && check_class(ts, cls, "issubclass() arg 2 must be a class, a tuple of classes, or a union") == 0 {
		return -1
	}
	return abstract_issubclass(ts, derived, cls)
}

// object_issubclass is issubclass(derived, cls).
func object_issubclass(ts *ThreadState, derived, cls Value) int {
	// We know what type's __subclasscheck__ does.
	if PyType_CheckExact(cls) {
		// Quick test for an exact match
		if Is(derived, cls) {
			return 1
		}
		return recursive_issubclass(ts, derived, cls)
	}

	if _PyUnion_Check(cls) {
		cls = _Py_union_args(cls)
	}

	if PyTuple_Check(cls) {
		if _Py_CheckVisit(ts) || _Py_EnterRecursiveCallTstate(ts, " in __subclasscheck__") != 0 {
			return -1
		}
		r := 0
		for _, item := range asTuple(cls).ObItem {
			r = object_issubclass(ts, derived, item)
			if r != 0 {
				// either found it, or got an error
				break
			}
		}
		_Py_LeaveRecursiveCallTstate(ts)
		return r
	}
	// orochi: _PyObject_LookupSpecialMethod in place of
	// _PyObject_LookupSpecial (see callSpecialCheck).
	var checker, self Value
	switch _PyObject_LookupSpecialMethod(ts, _Py_ID.__subclasscheck__, cls, &checker, &self) {
	case 1:
		if isMethodOfType(checker, "__subclasscheck__") && PyType_Check(cls) && !self.IsNULL() {
			return recursive_issubclass(ts, derived, cls)
		}
		ok := -1
		if _Py_EnterRecursiveCallTstate(ts, " in __subclasscheck__") != 0 {
			return ok
		}
		res := callSpecialCheck(ts, checker, self, derived)
		_Py_LeaveRecursiveCallTstate(ts)
		if !res.IsNULL() {
			ok = PyObject_IsTrue(ts, res)
		}
		return ok
	case -1:
		return -1
	}
	// Can be reached when infinite recursion happens.
	return recursive_issubclass(ts, derived, cls)
}

// PyObject_IsSubclass returns issubclass(derived, cls): 1 or 0, or -1 with
// an exception set.
func PyObject_IsSubclass(ts *ThreadState, derived, cls Value) int {
	return object_issubclass(ts, derived, cls)
}

// _PyObject_RealIsInstance is type.__instancecheck__.
func _PyObject_RealIsInstance(ts *ThreadState, inst, cls Value) int {
	return object_isinstance(ts, inst, cls)
}

// _PyObject_RealIsSubclass is type.__subclasscheck__.
func _PyObject_RealIsSubclass(ts *ThreadState, derived, cls Value) int {
	return recursive_issubclass(ts, derived, cls)
}

// Iterators

// PyObject_GetIter returns iter(o).
func PyObject_GetIter(ts *ThreadState, o Value) Value {
	t := Py_TYPE(o)
	f := t.TpIter
	if f == nil {
		if PySequence_Check(o) {
			return PySeqIter_New(ts, o)
		}
		return type_error(ts, "'%.200s' object is not iterable", o)
	}
	res := f(ts, o)
	if !res.IsNULL() && !PyIter_Check(res) {
		return PyErr_Format(ts, PyExc_TypeError, "%T.__iter__() must return an iterator, not %T",
			o, res)
	}
	return res
}

// PyObject_GetAIter returns aiter(o).
func PyObject_GetAIter(ts *ThreadState, o Value) Value {
	t := Py_TYPE(o)
	if t.AmAiter == nil {
		return type_error(ts, "'%.200s' object is not an async iterable", o)
	}
	it := t.AmAiter(ts, o)
	if !it.IsNULL() && !PyAIter_Check(it) {
		return PyErr_Format(ts, PyExc_TypeError, "%T.__aiter__() must return an async iterator, not %T",
			o, it)
	}
	return it
}

// PyIter_Check reports whether obj is an iterator.
func PyIter_Check(obj Value) bool {
	tp := Py_TYPE(obj)
	return tp.TpIternext != nil && !isFunc(tp.TpIternext, _PyObject_NextNotImplemented)
}

// PyAIter_Check reports whether obj is an asynchronous iterator.
func PyAIter_Check(obj Value) bool {
	tp := Py_TYPE(obj)
	return tp.AmAnext != nil && !isFunc(tp.AmAnext, unaryfunc(_PyObject_NextNotImplemented))
}

// iternext calls the tp_iternext of iter. orochi: the check of
// PyIter_NextItem is made here, so that PyIter_NextItem is small enough to
// inline.
func iternext(ts *ThreadState, iter Value, item *Value) int {
	tp_iternext := Py_TYPE(iter).TpIternext
	if tp_iternext == nil {
		*item = NULL
		PyErr_Format(ts, PyExc_TypeError, "expected an iterator, got '%T'", iter)
		return -1
	}
	*item = tp_iternext(ts, iter)
	if !item.IsNULL() {
		return 1
	}
	// When the iterator is exhausted it must return NULL; a StopIteration
	// exception may or may not be set.
	if PyErr_Occurred(ts) == nil {
		return 0
	}
	if PyErr_ExceptionMatches(ts, PyExc_StopIteration) {
		PyErr_Clear(ts)
		return 0
	}
	// Error case: an exception (different than StopIteration) is set.
	return -1
}

// PyIter_NextItem returns 1 and sets 'item' to the next item of 'iter' on
// success. Return 0 and set 'item' to NULL when there are no remaining
// values. Return -1, set 'item' to NULL and set an exception on error.
func PyIter_NextItem(ts *ThreadState, iter Value, item *Value) int {
	return iternext(ts, iter, item)
}

// PyIter_Next returns the next item. If an error occurs, return NULL.
// PyErr_Occurred() will be true. If the iteration terminates normally,
// return NULL and clear the PyExc_StopIteration exception (if it was set).
// PyErr_Occurred() will be false. Else return the next object.
// PyErr_Occurred() will be false.
func PyIter_Next(ts *ThreadState, iter Value) Value {
	// orochi: the next item of the most usual iterators.
	if rest, index := iterRest(iter); len(rest) != 0 {
		*index++
		return rest[0]
	}
	var item Value
	iternext(ts, iter, &item)
	return item
}

// iterRest returns the items that the iterator of an exact list or tuple still
// has, now that nothing else runs, and where it counts those that it has given.
// It returns none for another iterator.
func iterRest(iter Value) (rest []Value, index *int) {
	switch Py_TYPE(iter) {
	case &PyListIter_Type:
		it := cast[_PyListIterObject](iter.O)
		if it.itSeq != nil && uint(it.itIndex) < uint(len(it.itSeq.ObItem)) {
			return it.itSeq.ObItem[it.itIndex:], &it.itIndex
		}
	case &PyTupleIter_Type:
		it := cast[_PyTupleIterObject](iter.O)
		if it.itSeq != nil && uint(it.itIndex) < uint(len(it.itSeq.ObItem)) {
			return it.itSeq.ObItem[it.itIndex:], &it.itIndex
		}
	}
	return nil, nil
}

// PyIter_Send sends arg into iter.
func PyIter_Send(ts *ThreadState, iter, arg Value, result *Value) PySendResult {
	if f := Py_TYPE(iter).AmSend; f != nil {
		return f(ts, iter, arg, result)
	}
	if Is(arg, Py_None) && PyIter_Check(iter) {
		*result = Py_TYPE(iter).TpIternext(ts, iter)
	} else {
		*result = PyObject_CallMethodOneArg(ts, iter, _Py_ID.send.value(), arg)
	}
	if !result.IsNULL() {
		return PYGEN_NEXT
	}
	if _PyGen_FetchStopIterationValue(ts, result) == 0 {
		return PYGEN_RETURN
	}
	return PYGEN_ERROR
}

// b2i converts a bool to the int C returns.
func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}
