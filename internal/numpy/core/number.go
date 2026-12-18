// Translates part of numpy/_core/src/multiarray/number.c of NumPy 2.5.5
// (the ufuncs behind the operators of ndarray and the operators +, -, *,
// / and their in-place forms), the comparisons of array_richcompare
// (arrayobject.c), and binop_override.h, PyArray_GetPriority
// (multiarraymodule.c) and PyArray_LookupSpecial(_OnInstance)
// (get_attr_string.h).
//
// orochi:
//   - n_ops is per interpreter (npy_interp_state.n_ops): each interpreter
//     makes its own ufuncs.
//   - try_binary_elide is that of a build without temporary elision
//     (temp_elide.c without HAVE_BACKTRACE): it never elides.
//   - BINOP_IS_FORWARD compares the slot functions by their code
//     pointers; a type has its number methods always (no NULL
//     tp_as_number).
//   - The other number slots of ndarray are not set yet.

package core

import (
	"reflect"

	"github.com/i2y/orochi/internal/vm"
)

// NumericOps holds the ufuncs of the operators (number.h).
type NumericOps struct {
	add, subtract, multiply, divide, remainder, divmod, power, square,
	reciprocal, _ones_like, sqrt, cbrt, negative, positive, absolute,
	invert, left_shift, right_shift, bitwise_and, bitwise_or, bitwise_xor,
	less, less_equal, equal, not_equal, greater, greater_equal,
	floor_divide, true_divide, logical_or, logical_and, floor, ceil,
	maximum, minimum, rint, conjugate, matmul, clip, real, imag vm.Value
}

func n_ops(ts *vm.ThreadState) *NumericOps { return &npy_state(ts).n_ops }

// _PyArray_SetNumericOps sets the ufuncs of the operators from dict.
// Those not present are not changed.
func _PyArray_SetNumericOps(ts *vm.ThreadState, dict vm.Value) int {
	ops := n_ops(ts)
	for _, e := range []struct {
		name string
		op   *vm.Value
	}{
		{"add", &ops.add}, {"subtract", &ops.subtract}, {"multiply", &ops.multiply},
		{"divide", &ops.divide}, {"remainder", &ops.remainder}, {"divmod", &ops.divmod},
		{"power", &ops.power}, {"square", &ops.square}, {"reciprocal", &ops.reciprocal},
		{"_ones_like", &ops._ones_like}, {"sqrt", &ops.sqrt}, {"cbrt", &ops.cbrt},
		{"negative", &ops.negative}, {"positive", &ops.positive}, {"absolute", &ops.absolute},
		{"invert", &ops.invert}, {"left_shift", &ops.left_shift}, {"right_shift", &ops.right_shift},
		{"bitwise_and", &ops.bitwise_and}, {"bitwise_or", &ops.bitwise_or},
		{"bitwise_xor", &ops.bitwise_xor}, {"less", &ops.less}, {"less_equal", &ops.less_equal},
		{"equal", &ops.equal}, {"not_equal", &ops.not_equal}, {"greater", &ops.greater},
		{"greater_equal", &ops.greater_equal}, {"floor_divide", &ops.floor_divide},
		{"true_divide", &ops.true_divide}, {"logical_or", &ops.logical_or},
		{"logical_and", &ops.logical_and}, {"floor", &ops.floor}, {"ceil", &ops.ceil},
		{"maximum", &ops.maximum}, {"minimum", &ops.minimum}, {"rint", &ops.rint},
		{"conjugate", &ops.conjugate}, {"matmul", &ops.matmul}, {"clip", &ops.clip},
		{"real", &ops.real}, {"imag", &ops.imag},
	} {
		var temp vm.Value
		res := vm.PyDict_GetItemStringRef(ts, dict, e.name, &temp)
		if res == -1 {
			return -1
		} else if res == 1 {
			if !vm.PyCallable_Check(temp) {
				return -1
			}
			*e.op = temp
		}
	}

	// initialize static globals needed for matmul
	i := vm.PyLong_FromLong
	pd := &npy_state(ts).Pydata
	pd.axes_1d_obj_kwargs = vm.PyDict_New()
	if vm.PyDict_SetItemString(ts, pd.axes_1d_obj_kwargs, "axes", vm.PyList_Pack(
		vm.PyTuple_Pack(i(-1)), vm.PyTuple_Pack(i(-2), i(-1)), vm.PyTuple_Pack(i(-1)))) < 0 {
		return -1
	}

	pd.axes_2d_obj_kwargs = vm.PyDict_New()
	if vm.PyDict_SetItemString(ts, pd.axes_2d_obj_kwargs, "axes", vm.PyList_Pack(
		vm.PyTuple_Pack(i(-2), i(-1)), vm.PyTuple_Pack(i(-2), i(-1)), vm.PyTuple_Pack(i(-2), i(-1)))) < 0 {
		return -1
	}

	return 0
}

// PyArray_LookupSpecial looks a special attribute up on the type of obj.
func PyArray_LookupSpecial(ts *vm.ThreadState, obj, name_unicode vm.Value, res *vm.Value) int {
	tp := vm.Py_TYPE(obj)
	/* We do not need to check for special attributes on trivial types */
	if _is_basic_python_type(tp) {
		*res = vm.NULL
		return 0
	}
	return vm.PyObject_GetOptionalAttr(ts, vm.TypeValue(tp), name_unicode, res)
}

// PyArray_LookupSpecial_OnInstance looks a special attribute up on the
// instance (incorrect special method lookup rules, kept for backwards
// compatibility).
func PyArray_LookupSpecial_OnInstance(ts *vm.ThreadState, obj, name_unicode vm.Value, res *vm.Value) int {
	tp := vm.Py_TYPE(obj)
	/* We do not need to check for special attributes on trivial types */
	if _is_basic_python_type(tp) {
		*res = vm.NULL
		return 0
	}
	return vm.PyObject_GetOptionalAttr(ts, obj, name_unicode, res)
}

// PyArray_GetPriority gets the priority of obj, or default_.
func PyArray_GetPriority(ts *vm.ThreadState, obj vm.Value, default_ float64) float64 {
	priority := float64(NPY_PRIORITY)

	if PyArray_CheckExact(obj) {
		return priority
	} else if PyArray_CheckAnyScalarExact(obj) {
		return NPY_SCALAR_PRIORITY
	}

	var ret vm.Value
	if PyArray_LookupSpecial_OnInstance(ts, obj, npy_state(ts).Str.array_priority, &ret) < 0 {
		/* TODO[gh-14801]: propagate crashes during attribute access? */
		vm.PyErr_Clear(ts)
		return default_
	} else if ret.IsNULL() {
		return default_
	}

	priority = vm.PyFloat_AsDouble(ts, ret)
	if priority == -1 && vm.PyErr_Occurred(ts) != nil {
		/* TODO[gh-14801]: propagate crashes for bad priority? */
		vm.PyErr_Clear(ts)
		return default_
	}
	return priority
}

// binop_should_defer reports whether self.__binop__(other) should return
// NotImplemented so that other's reflected method runs (binop_override.h).
func binop_should_defer(ts *vm.ThreadState, self, other vm.Value, inplace bool) bool {
	/*
	 * attribute check is expensive for scalar operations, avoid if possible
	 */
	if other.IsNULL() ||
		self.IsNULL() ||
		vm.Py_TYPE(self) == vm.Py_TYPE(other) ||
		PyArray_CheckExact(other) ||
		PyArray_CheckAnyScalarExact(other) {
		return false
	}
	/*
	 * Classes with __array_ufunc__ are living in the future, and only need to
	 * check whether __array_ufunc__ equals None.
	 */
	var attr vm.Value
	if PyArray_LookupSpecial(ts, other, npy_state(ts).Str.array_ufunc, &attr) < 0 {
		vm.PyErr_Clear(ts) /* TODO[gh-14801]: propagate crashes during attribute access? */
	} else if !attr.IsNULL() {
		return !inplace && vm.Is(attr, vm.Py_None)
	}

	/*
	 * Otherwise, we need to check for the legacy __array_priority__. But if
	 * other.__class__ is a subtype of self.__class__, then it's already had
	 * a chance to run, so no need to defer to it.
	 */
	if vm.PyType_IsSubtype(vm.Py_TYPE(other), vm.Py_TYPE(self)) {
		return false
	}
	self_prio := PyArray_GetPriority(ts, self, NPY_SCALAR_PRIORITY)
	other_prio := PyArray_GetPriority(ts, other, NPY_SCALAR_PRIORITY)
	return self_prio < other_prio
}

// sameSlot reports whether the slot function slot is test_func.
func sameSlot(slot, test_func any) bool {
	v := reflect.ValueOf(slot)
	if !v.IsValid() || v.IsNil() {
		return false
	}
	return v.Pointer() == reflect.ValueOf(test_func).Pointer()
}

// BINOP_GIVE_UP_IF_NEEDED: whether m1's forward binop gives way to m2.
func binop_give_up_if_needed(ts *vm.ThreadState, m1, m2 vm.Value, slot, test_func any) bool {
	return !sameSlot(slot, test_func) && binop_should_defer(ts, m1, m2, false)
}

// INPLACE_GIVE_UP_IF_NEEDED.
func inplace_give_up_if_needed(ts *vm.ThreadState, m1, m2 vm.Value, slot, test_func any) bool {
	return !sameSlot(slot, test_func) && binop_should_defer(ts, m1, m2, true)
}

func PyArray_GenericBinaryFunction(ts *vm.ThreadState, m1, m2, op vm.Value) vm.Value {
	return vm.PyObject_CallFunctionObjArgs(ts, op, m1, m2)
}

func PyArray_GenericInplaceBinaryFunction(ts *vm.ThreadState, m1, m2, op vm.Value) vm.Value {
	return vm.PyObject_CallFunctionObjArgs(ts, op, m1, m2, m1)
}

// try_binary_elide: see the header.
func try_binary_elide(m1, m2 vm.Value) bool { return false }

func array_add(ts *vm.ThreadState, m1, m2 vm.Value) vm.Value {
	if binop_give_up_if_needed(ts, m1, m2, vm.Py_TYPE(m2).NbAdd, array_add) {
		return vm.Py_NotImplemented
	}
	if try_binary_elide(m1, m2) {
		return vm.NULL
	}
	return PyArray_GenericBinaryFunction(ts, m1, m2, n_ops(ts).add)
}

func array_subtract(ts *vm.ThreadState, m1, m2 vm.Value) vm.Value {
	if binop_give_up_if_needed(ts, m1, m2, vm.Py_TYPE(m2).NbSubtract, array_subtract) {
		return vm.Py_NotImplemented
	}
	if try_binary_elide(m1, m2) {
		return vm.NULL
	}
	return PyArray_GenericBinaryFunction(ts, m1, m2, n_ops(ts).subtract)
}

func array_multiply(ts *vm.ThreadState, m1, m2 vm.Value) vm.Value {
	if binop_give_up_if_needed(ts, m1, m2, vm.Py_TYPE(m2).NbMultiply, array_multiply) {
		return vm.Py_NotImplemented
	}
	if try_binary_elide(m1, m2) {
		return vm.NULL
	}
	return PyArray_GenericBinaryFunction(ts, m1, m2, n_ops(ts).multiply)
}

func array_true_divide(ts *vm.ThreadState, m1, m2 vm.Value) vm.Value {
	if binop_give_up_if_needed(ts, m1, m2, vm.Py_TYPE(m2).NbTrueDivide, array_true_divide) {
		return vm.Py_NotImplemented
	}
	return PyArray_GenericBinaryFunction(ts, m1, m2, n_ops(ts).true_divide)
}

func array_inplace_add(ts *vm.ThreadState, m1, m2 vm.Value) vm.Value {
	if inplace_give_up_if_needed(ts, m1, m2, vm.Py_TYPE(m2).NbInplaceAdd, array_inplace_add) {
		return vm.Py_NotImplemented
	}
	return PyArray_GenericInplaceBinaryFunction(ts, m1, m2, n_ops(ts).add)
}

func array_inplace_subtract(ts *vm.ThreadState, m1, m2 vm.Value) vm.Value {
	if inplace_give_up_if_needed(ts, m1, m2, vm.Py_TYPE(m2).NbInplaceSubtract, array_inplace_subtract) {
		return vm.Py_NotImplemented
	}
	return PyArray_GenericInplaceBinaryFunction(ts, m1, m2, n_ops(ts).subtract)
}

func array_inplace_multiply(ts *vm.ThreadState, m1, m2 vm.Value) vm.Value {
	if inplace_give_up_if_needed(ts, m1, m2, vm.Py_TYPE(m2).NbInplaceMultiply, array_inplace_multiply) {
		return vm.Py_NotImplemented
	}
	return PyArray_GenericInplaceBinaryFunction(ts, m1, m2, n_ops(ts).multiply)
}

func array_inplace_true_divide(ts *vm.ThreadState, m1, m2 vm.Value) vm.Value {
	if inplace_give_up_if_needed(ts, m1, m2, vm.Py_TYPE(m2).NbInplaceTrueDivide, array_inplace_true_divide) {
		return vm.Py_NotImplemented
	}
	return PyArray_GenericInplaceBinaryFunction(ts, m1, m2, n_ops(ts).true_divide)
}

// array_richcompare is ndarray's tp_richcompare (arrayobject.c).
func array_richcompare(ts *vm.ThreadState, obj_self, other vm.Value, cmp_op int) vm.Value {
	self := asArray(obj_self)
	var result vm.Value
	var op vm.Value

	switch cmp_op {
	case vm.Py_LT:
		op = n_ops(ts).less
	case vm.Py_LE:
		op = n_ops(ts).less_equal
	case vm.Py_EQ:
		op = n_ops(ts).equal
	case vm.Py_NE:
		op = n_ops(ts).not_equal
	case vm.Py_GT:
		op = n_ops(ts).greater
	case vm.Py_GE:
		op = n_ops(ts).greater_equal
	default:
		return vm.Py_NotImplemented
	}
	if binop_should_defer(ts, obj_self, other, false) {
		return vm.Py_NotImplemented
	}
	if (cmp_op == vm.Py_EQ || cmp_op == vm.Py_NE) && PyArray_TYPE(self) == NPY_VOID {
		return notTranslatedValue(ts, "_void_compare")
	}
	result = PyArray_GenericBinaryFunction(ts, obj_self, other, op)

	/*
	 * At this point `self` can take control of the operation by converting
	 * `other` to an array (it would have a chance to take control).
	 * If we are not in `==` and `!=`, this is an error and we hope that
	 * the existing error makes sense and derives from `TypeError` (which
	 * python would raise for `NotImplemented`) when it should.
	 *
	 * However, if the issue is no matching loop for the given dtypes and
	 * we are inside == and !=, then returning an array of True or False
	 * makes sense (following Python behavior for `==` and `!=`).
	 * Effectively: Both *dtypes* told us that they cannot be compared.
	 */
	if result.IsNULL() &&
		(cmp_op == vm.Py_EQ || cmp_op == vm.Py_NE) &&
		vm.PyErr_ExceptionMatches(ts, vm.AsType(npy_state(ts).Pydata._UFuncNoLoopError)) {
		vm.PyErr_Clear(ts)
		return notTranslatedValue(ts, "array_richcompare (comparison of dtypes without a loop)")
	}
	return result
}

// The remaining slots of array_as_number.

// orochi: temporary elision (can_elide_temp_unary, try_binary_elide) needs
// reference counts, which Go's memory does not have; it never elides.
func can_elide_temp_unary(m1 *PyArrayObject) bool { return false }

func PyArray_GenericUnaryFunction(ts *vm.ThreadState, m1 *PyArrayObject, op vm.Value) vm.Value {
	return vm.PyObject_CallFunctionObjArgs(ts, op, arrayValue(m1))
}

func PyArray_GenericInplaceUnaryFunction(ts *vm.ThreadState, m1 *PyArrayObject, op vm.Value) vm.Value {
	return vm.PyObject_CallFunctionObjArgs(ts, op, arrayValue(m1), arrayValue(m1))
}

func array_remainder(ts *vm.ThreadState, m1, m2 vm.Value) vm.Value {
	if binop_give_up_if_needed(ts, m1, m2, vm.Py_TYPE(m2).NbRemainder, array_remainder) {
		return vm.Py_NotImplemented
	}
	return PyArray_GenericBinaryFunction(ts, m1, m2, n_ops(ts).remainder)
}

func array_divmod(ts *vm.ThreadState, m1, m2 vm.Value) vm.Value {
	if binop_give_up_if_needed(ts, m1, m2, vm.Py_TYPE(m2).NbDivmod, array_divmod) {
		return vm.Py_NotImplemented
	}
	return PyArray_GenericBinaryFunction(ts, m1, m2, n_ops(ts).divmod)
}

func array_matrix_multiply(ts *vm.ThreadState, m1, m2 vm.Value) vm.Value {
	if binop_give_up_if_needed(ts, m1, m2, vm.Py_TYPE(m2).NbMatrixMultiply, array_matrix_multiply) {
		return vm.Py_NotImplemented
	}
	return PyArray_GenericBinaryFunction(ts, m1, m2, n_ops(ts).matmul)
}

func array_inplace_matrix_multiply(ts *vm.ThreadState, selfv, other vm.Value) vm.Value {
	if inplace_give_up_if_needed(ts, selfv, other,
		vm.Py_TYPE(other).NbInplaceMatrixMultiply, array_inplace_matrix_multiply) {
		return vm.Py_NotImplemented
	}
	self := asArray(selfv)

	args := vm.ObjectOf[vm.TupleObject](vm.PyTuple_Pack(selfv, other, selfv))
	var kwargs vm.Value

	/*
	 * Unlike `matmul(a, b, out=a)` we ensure that the result is not broadcast
	 * if the result without `out` would have less dimensions than `a`.
	 * Since the signature of matmul is '(n?,k),(k,m?)->(n?,m?)' this is the
	 * case exactly when the second operand has both core dimensions.
	 *
	 * The error here will be confusing, but for now, we enforce this by
	 * passing the correct `axes=`.
	 */
	if PyArray_NDIM(self) == 1 {
		kwargs = npy_state(ts).Pydata.axes_1d_obj_kwargs
	} else {
		kwargs = npy_state(ts).Pydata.axes_2d_obj_kwargs
	}
	res := vm.PyObject_Call(ts, n_ops(ts).matmul, args, vm.ObjectOf[vm.DictObject](kwargs))

	if res.IsNULL() {
		/*
		 * AxisError should indicate that the axes argument didn't work out
		 * which should mean the second operand not being 2 dimensional.
		 */
		if vm.PyErr_ExceptionMatches(ts, vm.AsType(npy_state(ts).Pydata.AxisError)) {
			vm.PyErr_SetString(ts, vm.PyExc_ValueError,
				"inplace matrix multiplication requires the first operand to "+
					"have at least one and the second at least two dimensions.")
		}
	}

	return res
}

func fast_scalar_power(ts *vm.ThreadState, o1, o2 vm.Value, inplace bool, result *vm.Value) int {
	var fastop vm.Value

	if vm.PyLong_CheckExact(o2) {
		exp, overflow := vm.PyLong_AsLongAndOverflow(o2)
		if overflow != 0 {
			return -1
		}

		if exp == -1 {
			fastop = n_ops(ts).reciprocal
		} else if exp == 2 {
			fastop = n_ops(ts).square
		} else {
			return 1
		}
	} else if vm.PyFloat_CheckExact(o2) {
		exp := vm.PyFloat_AsDouble(ts, o2)
		if exp == 0.5 {
			fastop = n_ops(ts).sqrt
		} else {
			return 1
		}
	} else {
		return 1
	}

	a1 := asArray(o1)
	if PyArray_ISOBJECT(a1) {
		return 1
	}
	if !vm.Is(fastop, n_ops(ts).square) && !PyTypeNum_ISFLOAT(PyArray_TYPE(a1)) && !PyTypeNum_ISCOMPLEX(PyArray_TYPE(a1)) {
		// we special-case squaring for any array type
		// gh-29388
		return 1
	}

	if inplace || can_elide_temp_unary(a1) {
		*result = PyArray_GenericInplaceUnaryFunction(ts, a1, fastop)
	} else {
		*result = PyArray_GenericUnaryFunction(ts, a1, fastop)
	}

	return 0
}

func array_power(ts *vm.ThreadState, a1, o2, modulo vm.Value) vm.Value {
	var value vm.Value

	if !vm.Is(modulo, vm.Py_None) {
		/* modular exponentiation is not implemented (gh-8804) */
		return vm.Py_NotImplemented
	}

	if binop_give_up_if_needed(ts, a1, o2, vm.Py_TYPE(o2).NbPower, array_power) {
		return vm.Py_NotImplemented
	}
	if fast_scalar_power(ts, a1, o2, false, &value) != 0 {
		value = PyArray_GenericBinaryFunction(ts, a1, o2, n_ops(ts).power)
	}
	return value
}

func array_positive(ts *vm.ThreadState, m1v vm.Value) vm.Value {
	m1 := asArray(m1v)
	if can_elide_temp_unary(m1) {
		return PyArray_GenericInplaceUnaryFunction(ts, m1, n_ops(ts).positive)
	}
	return PyArray_GenericUnaryFunction(ts, m1, n_ops(ts).positive)
}

func array_negative(ts *vm.ThreadState, m1v vm.Value) vm.Value {
	m1 := asArray(m1v)
	if can_elide_temp_unary(m1) {
		return PyArray_GenericInplaceUnaryFunction(ts, m1, n_ops(ts).negative)
	}
	return PyArray_GenericUnaryFunction(ts, m1, n_ops(ts).negative)
}

func array_absolute(ts *vm.ThreadState, m1v vm.Value) vm.Value {
	m1 := asArray(m1v)
	if can_elide_temp_unary(m1) && !PyTypeNum_ISCOMPLEX(PyArray_TYPE(m1)) {
		return PyArray_GenericInplaceUnaryFunction(ts, m1, n_ops(ts).absolute)
	}
	return PyArray_GenericUnaryFunction(ts, m1, n_ops(ts).absolute)
}

func array_invert(ts *vm.ThreadState, m1v vm.Value) vm.Value {
	m1 := asArray(m1v)
	if can_elide_temp_unary(m1) {
		return PyArray_GenericInplaceUnaryFunction(ts, m1, n_ops(ts).invert)
	}
	return PyArray_GenericUnaryFunction(ts, m1, n_ops(ts).invert)
}

func array_left_shift(ts *vm.ThreadState, m1, m2 vm.Value) vm.Value {
	if binop_give_up_if_needed(ts, m1, m2, vm.Py_TYPE(m2).NbLshift, array_left_shift) {
		return vm.Py_NotImplemented
	}
	if try_binary_elide(m1, m2) {
		return vm.NULL
	}
	return PyArray_GenericBinaryFunction(ts, m1, m2, n_ops(ts).left_shift)
}

func array_right_shift(ts *vm.ThreadState, m1, m2 vm.Value) vm.Value {
	if binop_give_up_if_needed(ts, m1, m2, vm.Py_TYPE(m2).NbRshift, array_right_shift) {
		return vm.Py_NotImplemented
	}
	if try_binary_elide(m1, m2) {
		return vm.NULL
	}
	return PyArray_GenericBinaryFunction(ts, m1, m2, n_ops(ts).right_shift)
}

func array_bitwise_and(ts *vm.ThreadState, m1, m2 vm.Value) vm.Value {
	if binop_give_up_if_needed(ts, m1, m2, vm.Py_TYPE(m2).NbAnd, array_bitwise_and) {
		return vm.Py_NotImplemented
	}
	if try_binary_elide(m1, m2) {
		return vm.NULL
	}
	return PyArray_GenericBinaryFunction(ts, m1, m2, n_ops(ts).bitwise_and)
}

func array_bitwise_or(ts *vm.ThreadState, m1, m2 vm.Value) vm.Value {
	if binop_give_up_if_needed(ts, m1, m2, vm.Py_TYPE(m2).NbOr, array_bitwise_or) {
		return vm.Py_NotImplemented
	}
	if try_binary_elide(m1, m2) {
		return vm.NULL
	}
	return PyArray_GenericBinaryFunction(ts, m1, m2, n_ops(ts).bitwise_or)
}

func array_bitwise_xor(ts *vm.ThreadState, m1, m2 vm.Value) vm.Value {
	if binop_give_up_if_needed(ts, m1, m2, vm.Py_TYPE(m2).NbXor, array_bitwise_xor) {
		return vm.Py_NotImplemented
	}
	if try_binary_elide(m1, m2) {
		return vm.NULL
	}
	return PyArray_GenericBinaryFunction(ts, m1, m2, n_ops(ts).bitwise_xor)
}

func array_inplace_remainder(ts *vm.ThreadState, m1, m2 vm.Value) vm.Value {
	if inplace_give_up_if_needed(ts, m1, m2, vm.Py_TYPE(m2).NbInplaceRemainder, array_inplace_remainder) {
		return vm.Py_NotImplemented
	}
	return PyArray_GenericInplaceBinaryFunction(ts, m1, m2, n_ops(ts).remainder)
}

func array_inplace_power(ts *vm.ThreadState, a1, o2, modulo vm.Value) vm.Value {
	/* modulo is ignored! */
	var value vm.Value

	if inplace_give_up_if_needed(ts, a1, o2, vm.Py_TYPE(o2).NbInplacePower, array_inplace_power) {
		return vm.Py_NotImplemented
	}

	if fast_scalar_power(ts, a1, o2, true, &value) != 0 {
		value = PyArray_GenericInplaceBinaryFunction(ts, a1, o2, n_ops(ts).power)
	}
	return value
}

func array_inplace_left_shift(ts *vm.ThreadState, m1, m2 vm.Value) vm.Value {
	if inplace_give_up_if_needed(ts, m1, m2, vm.Py_TYPE(m2).NbInplaceLshift, array_inplace_left_shift) {
		return vm.Py_NotImplemented
	}
	return PyArray_GenericInplaceBinaryFunction(ts, m1, m2, n_ops(ts).left_shift)
}

func array_inplace_right_shift(ts *vm.ThreadState, m1, m2 vm.Value) vm.Value {
	if inplace_give_up_if_needed(ts, m1, m2, vm.Py_TYPE(m2).NbInplaceRshift, array_inplace_right_shift) {
		return vm.Py_NotImplemented
	}
	return PyArray_GenericInplaceBinaryFunction(ts, m1, m2, n_ops(ts).right_shift)
}

func array_inplace_bitwise_and(ts *vm.ThreadState, m1, m2 vm.Value) vm.Value {
	if inplace_give_up_if_needed(ts, m1, m2, vm.Py_TYPE(m2).NbInplaceAnd, array_inplace_bitwise_and) {
		return vm.Py_NotImplemented
	}
	return PyArray_GenericInplaceBinaryFunction(ts, m1, m2, n_ops(ts).bitwise_and)
}

func array_inplace_bitwise_or(ts *vm.ThreadState, m1, m2 vm.Value) vm.Value {
	if inplace_give_up_if_needed(ts, m1, m2, vm.Py_TYPE(m2).NbInplaceOr, array_inplace_bitwise_or) {
		return vm.Py_NotImplemented
	}
	return PyArray_GenericInplaceBinaryFunction(ts, m1, m2, n_ops(ts).bitwise_or)
}

func array_inplace_bitwise_xor(ts *vm.ThreadState, m1, m2 vm.Value) vm.Value {
	if inplace_give_up_if_needed(ts, m1, m2, vm.Py_TYPE(m2).NbInplaceXor, array_inplace_bitwise_xor) {
		return vm.Py_NotImplemented
	}
	return PyArray_GenericInplaceBinaryFunction(ts, m1, m2, n_ops(ts).bitwise_xor)
}

func array_floor_divide(ts *vm.ThreadState, m1, m2 vm.Value) vm.Value {
	if binop_give_up_if_needed(ts, m1, m2, vm.Py_TYPE(m2).NbFloorDivide, array_floor_divide) {
		return vm.Py_NotImplemented
	}
	if try_binary_elide(m1, m2) {
		return vm.NULL
	}
	return PyArray_GenericBinaryFunction(ts, m1, m2, n_ops(ts).floor_divide)
}

func array_inplace_floor_divide(ts *vm.ThreadState, m1, m2 vm.Value) vm.Value {
	if inplace_give_up_if_needed(ts, m1, m2, vm.Py_TYPE(m2).NbInplaceFloorDivide, array_inplace_floor_divide) {
		return vm.Py_NotImplemented
	}
	return PyArray_GenericInplaceBinaryFunction(ts, m1, m2, n_ops(ts).floor_divide)
}

func _array_nonzero(ts *vm.ThreadState, mpv vm.Value) int {
	mp := asArray(mpv)

	n := PyArray_SIZE(mp)
	if n == 1 {
		if vm.Py_EnterRecursiveCall(ts, " while converting array to bool") != 0 {
			return -1
		}
		res := 0
		if PyDataType_GetArrFuncs(PyArray_DESCR(mp)).Nonzero(ts, PyArray_DATA(mp), mp) {
			res = 1
		}
		/* nonzero has no way to indicate an error, but one can occur */
		if vm.PyErr_Occurred(ts) != nil {
			res = -1
		}
		vm.Py_LeaveRecursiveCall(ts)
		return res
	} else if n == 0 {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError,
			"The truth value of an empty array is ambiguous. "+
				"Use `array.size > 0` to check that an array is not empty.")
		return -1
	} else {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError,
			"The truth value of an array "+
				"with more than one element is ambiguous. "+
				"Use a.any() or a.all()")
		return -1
	}
}

// check_is_convertible_to_scalar (common.c).
func check_is_convertible_to_scalar(ts *vm.ThreadState, v *PyArrayObject) int {
	if PyArray_NDIM(v) == 0 {
		return 0
	}

	vm.PyErr_SetString(ts, vm.PyExc_TypeError,
		"only 0-dimensional arrays can be converted to Python scalars")
	return -1
}

// array_scalar_forward converts the array to a scalar if allowed, and
// applies the builtin function to it. The where argument is passed onto
// Py_EnterRecursiveCall when the array contains python objects.
func array_scalar_forward(ts *vm.ThreadState, v *PyArrayObject,
	builtin_func func(*vm.ThreadState, vm.Value) vm.Value,
	where string) vm.Value {
	if check_is_convertible_to_scalar(ts, v) < 0 {
		return vm.NULL
	}

	scalar := PyArray_GETITEM(ts, v, PyArray_DATA(v))
	if scalar.IsNULL() {
		return vm.NULL
	}

	/* Need to guard against recursion if our array holds references */
	if PyDataType_REFCHK(PyArray_DESCR(v)) {
		if vm.Py_EnterRecursiveCall(ts, where) != 0 {
			return vm.NULL
		}
		res := builtin_func(ts, scalar)
		vm.Py_LeaveRecursiveCall(ts)
		return res
	}
	return builtin_func(ts, scalar)
}

func array_float(ts *vm.ThreadState, v vm.Value) vm.Value {
	return array_scalar_forward(ts, asArray(v), vm.PyNumber_Float, " in ndarray.__float__")
}

func array_int(ts *vm.ThreadState, v vm.Value) vm.Value {
	return array_scalar_forward(ts, asArray(v), vm.PyNumber_Long, " in ndarray.__int__")
}

func array_index(ts *vm.ThreadState, vv vm.Value) vm.Value {
	v := asArray(vv)
	if !PyArray_ISINTEGER(v) || PyArray_NDIM(v) != 0 {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError,
			"only integer scalar arrays can be converted to a scalar index")
		return vm.NULL
	}
	return PyArray_GETITEM(ts, v, PyArray_DATA(v))
}
