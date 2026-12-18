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
