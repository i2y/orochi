// Translates, of NumPy 2.5.5, module functions of
// numpy/_core/src/multiarray/multiarraymodule.c: array_asarray,
// array_asanyarray, array_ascontiguousarray, array_asfortranarray,
// array_empty_like, array_copyto, array_can_cast_safely,
// array_promote_types and array_result_type, with PyArray_Converter, PyArray_OptionalIntpConverter and
// PyArray_DeviceConverterOptional of conversion_utils.c and
// PyArray_CheckFromAny of ctors.c.
//
// orochi: how this differs from NumPy:
//   - like= other than None (array_implement_c_array_function_creation)
//     is not translated yet.
//   - npy_parse_arguments takes no converters here: each argument is
//     converted after the parse, in the order of the C converters.

package core

import (
	"github.com/i2y/orochi/internal/vm"
)

// NPY_DEVICE (ndarraytypes.h).
type NPY_DEVICE int

const NPY_DEVICE_CPU NPY_DEVICE = 0

func PyArray_DeviceConverterOptional(ts *vm.ThreadState, object vm.Value, device *NPY_DEVICE) int {
	if vm.Is(object, vm.Py_None) {
		return NPY_SUCCEED
	}

	if vm.PyUnicode_Check(object) &&
		vm.PyUnicode_Compare(ts, object, npy_state(ts).Str.cpu) == 0 {
		*device = NPY_DEVICE_CPU
		return NPY_SUCCEED
	}

	vm.PyErr_Format(ts, vm.PyExc_ValueError,
		"Device not understood. Only \"cpu\" is allowed, "+
			"but received: %S", object)
	return NPY_FAIL
}

/*NUMPY_API
 *
 * Useful to pass as converter function for O& processing in PyArgs_ParseTuple.
 *
 * This conversion function can be used with the "O&" argument for
 * PyArg_ParseTuple.  It will immediately return an object of array type
 * or will convert to a NPY_ARRAY_CARRAY any other object.
 */
func PyArray_Converter(ts *vm.ThreadState, object vm.Value, address **PyArrayObject) int {
	if PyArray_Check(object) {
		*address = asArray(object)
		return NPY_SUCCEED
	} else {
		// PyArray_FROM_OF(object, NPY_ARRAY_CARRAY)
		r := PyArray_CheckFromAny(ts, object, nil, 0, 0, NPY_ARRAY_CARRAY, vm.NULL)
		if r.IsNULL() {
			return NPY_FAIL
		}
		*address = asArray(r)
		return NPY_SUCCEED
	}
}

/*
 * Like PyArray_IntpConverter, but leaves `seq` untouched if `None` is passed
 * rather than treating `None` as `()`.
 */
func PyArray_OptionalIntpConverter(ts *vm.ThreadState, obj vm.Value, seq *PyArray_Dims) int {
	if vm.Is(obj, vm.Py_None) {
		return NPY_SUCCEED
	}

	return PyArray_IntpConverter(ts, obj, seq)
}

// array_asarray_impl is array_asarray and array_asanyarray, which differ
// in their name and subok.
func array_asarray_impl(ts *vm.ThreadState, name string, subok bool,
	args []vm.Value, kwnames *vm.TupleObject) vm.Value {
	var op vm.Value
	copy := NPY_COPY_IF_NEEDED
	var dt_info npy_dtype_info
	order := NPY_KEEPORDER
	device := NPY_DEVICE_CPU
	like := vm.Py_None
	len_args := fastcall_nargs(args, kwnames)

	if len_args != 1 || kwnames != nil {
		var dtype_obj, order_obj, device_obj, copy_obj, like_obj vm.Value
		if npy_parse_arguments(ts, name, args, len_args, kwnames, []npy_arg_spec{
			{"a", nil, &op},
			{"|dtype", nil, &dtype_obj},
			{"|order", nil, &order_obj},
			{"$device", nil, &device_obj},
			{"$copy", nil, &copy_obj},
			{"$like", nil, &like_obj},
		}) < 0 {
			return vm.NULL
		}
		if !dtype_obj.IsNULL() && PyArray_DTypeOrDescrConverterOptional(ts, dtype_obj, &dt_info) == NPY_FAIL {
			return vm.NULL
		}
		if !order_obj.IsNULL() && PyArray_OrderConverter(ts, order_obj, &order) == NPY_FAIL {
			return vm.NULL
		}
		if !device_obj.IsNULL() && PyArray_DeviceConverterOptional(ts, device_obj, &device) == NPY_FAIL {
			return vm.NULL
		}
		if !copy_obj.IsNULL() && PyArray_CopyConverter(ts, copy_obj, &copy) == NPY_FAIL {
			return vm.NULL
		}
		if !like_obj.IsNULL() {
			like = like_obj
		}
		if !vm.Is(like, vm.Py_None) {
			return notTranslatedValue(ts, "array_implement_c_array_function_creation")
		}
	} else {
		op = args[0]
	}

	return _array_fromobject_generic(ts,
		op, dt_info.descr, dt_info.dtype, copy, order, subok, 0, NPY_MAXDIMS)
}

func array_asarray(ts *vm.ThreadState, _ vm.Value, args []vm.Value, kwnames *vm.TupleObject) vm.Value {
	return array_asarray_impl(ts, "asarray", false, args, kwnames)
}

func array_asanyarray(ts *vm.ThreadState, _ vm.Value, args []vm.Value, kwnames *vm.TupleObject) vm.Value {
	return array_asarray_impl(ts, "asanyarray", true, args, kwnames)
}

// array_ascontig_impl is array_ascontiguousarray and
// array_asfortranarray, which differ in their name and order.
func array_ascontig_impl(ts *vm.ThreadState, name string, order NPY_ORDER,
	args []vm.Value, kwnames *vm.TupleObject) vm.Value {
	var op vm.Value
	var dt_info npy_dtype_info
	like := vm.Py_None
	len_args := fastcall_nargs(args, kwnames)

	if len_args != 1 || kwnames != nil {
		var dtype_obj, like_obj vm.Value
		if npy_parse_arguments(ts, name, args, len_args, kwnames, []npy_arg_spec{
			{"a", nil, &op},
			{"|dtype", nil, &dtype_obj},
			{"$like", nil, &like_obj},
		}) < 0 {
			return vm.NULL
		}
		if !dtype_obj.IsNULL() && PyArray_DTypeOrDescrConverterOptional(ts, dtype_obj, &dt_info) == NPY_FAIL {
			return vm.NULL
		}
		if !like_obj.IsNULL() {
			like = like_obj
		}
		if !vm.Is(like, vm.Py_None) {
			return notTranslatedValue(ts, "array_implement_c_array_function_creation")
		}
	} else {
		op = args[0]
	}

	return _array_fromobject_generic(ts,
		op, dt_info.descr, dt_info.dtype, NPY_COPY_IF_NEEDED, order, false,
		1, NPY_MAXDIMS)
}

func array_ascontiguousarray(ts *vm.ThreadState, _ vm.Value, args []vm.Value, kwnames *vm.TupleObject) vm.Value {
	return array_ascontig_impl(ts, "ascontiguousarray", NPY_CORDER, args, kwnames)
}

func array_asfortranarray(ts *vm.ThreadState, _ vm.Value, args []vm.Value, kwnames *vm.TupleObject) vm.Value {
	return array_ascontig_impl(ts, "asfortranarray", NPY_FORTRANORDER, args, kwnames)
}

func array_empty_like(ts *vm.ThreadState, _ vm.Value, args []vm.Value, kwnames *vm.TupleObject) vm.Value {
	var prototype *PyArrayObject
	var dt_info npy_dtype_info
	order := NPY_KEEPORDER
	subok := 1
	/* -1 is a special value meaning "not specified" */
	shape := PyArray_Dims{Ptr: nil, Len: -1}
	device := NPY_DEVICE_CPU

	var prototype_obj, dtype_obj, order_obj, subok_obj, shape_obj, device_obj vm.Value
	if npy_parse_arguments(ts, "empty_like", args, fastcall_nargs(args, kwnames), kwnames, []npy_arg_spec{
		{"prototype", nil, &prototype_obj},
		{"|dtype", nil, &dtype_obj},
		{"|order", nil, &order_obj},
		{"|subok", nil, &subok_obj},
		{"|shape", nil, &shape_obj},
		{"$device", nil, &device_obj},
	}) < 0 {
		return vm.NULL
	}
	if PyArray_Converter(ts, prototype_obj, &prototype) == NPY_FAIL {
		return vm.NULL
	}
	if !dtype_obj.IsNULL() && PyArray_DTypeOrDescrConverterOptional(ts, dtype_obj, &dt_info) == NPY_FAIL {
		return vm.NULL
	}
	if !order_obj.IsNULL() && PyArray_OrderConverter(ts, order_obj, &order) == NPY_FAIL {
		return vm.NULL
	}
	if !subok_obj.IsNULL() && PyArray_PythonPyIntFromInt(ts, subok_obj, &subok) == NPY_FAIL {
		return vm.NULL
	}
	if !shape_obj.IsNULL() && PyArray_OptionalIntpConverter(ts, shape_obj, &shape) == NPY_FAIL {
		return vm.NULL
	}
	if !device_obj.IsNULL() && PyArray_DeviceConverterOptional(ts, device_obj, &device) == NPY_FAIL {
		return vm.NULL
	}
	return PyArray_NewLikeArrayWithShape(ts,
		prototype, order, dt_info.descr, dt_info.dtype,
		shape.Len, shape.Ptr, subok != 0)
}

func array_copyto(ts *vm.ThreadState, _ vm.Value, args []vm.Value, kwnames *vm.TupleObject) vm.Value {
	var dst_obj, src_obj, wheremask_in, casting_obj vm.Value
	var src, wheremask *PyArrayObject
	casting := NPY_SAME_KIND_CASTING

	if npy_parse_arguments(ts, "copyto", args, fastcall_nargs(args, kwnames), kwnames, []npy_arg_spec{
		{"dst", nil, &dst_obj},
		{"src", nil, &src_obj},
		{"|casting", nil, &casting_obj},
		{"|where", nil, &wheremask_in},
	}) < 0 {
		return vm.NULL
	}
	if !casting_obj.IsNULL() && PyArray_CastingConverter(ts, casting_obj, &casting) == NPY_FAIL {
		return vm.NULL
	}

	if !PyArray_Check(dst_obj) {
		return vm.PyErr_Format(ts, vm.PyExc_TypeError,
			"copyto() argument 1 must be a numpy.ndarray, not %s",
			vm.Py_TYPE(dst_obj).TpName)
	}
	dst := asArray(dst_obj)

	srcv := PyArray_FromAny(ts, src_obj, nil, 0, 0, 0, vm.NULL)
	if srcv.IsNULL() {
		return vm.NULL
	}
	src = asArray(srcv)
	DType := NPY_DTYPE(PyArray_DESCR(src))
	if npy_mark_tmp_array_if_pyscalar(src_obj, src, &DType) {
		/* The user passed a Python scalar */
		var descr *PyArray_Descr
		dst_DType := NPY_DTYPE(PyArray_DESCR(dst))
		is_npy_nan := vm.PyFloat_Check(src_obj) && npy_isnan(vm.PyFloat_AsDouble(ts, src_obj))
		if !is_npy_nan && dst_DType.TypeNum == NPY_TIMEDELTA {
			descr = PyArray_DESCR(dst)
		} else {
			descr = npy_find_descr_for_scalar(ts, src_obj, PyArray_DESCR(src), DType,
				dst_DType)
		}
		if descr == nil {
			return vm.NULL
		}
		res := npy_update_operand_for_scalar(ts, &src, src_obj, descr, casting)
		if res < 0 {
			return vm.NULL
		}
	}

	if !wheremask_in.IsNULL() {
		/* Get the boolean where mask */
		descr := PyArray_DescrFromType(ts, NPY_BOOL)
		if descr == nil {
			return vm.NULL
		}
		w := PyArray_FromAny(ts, wheremask_in,
			descr, 0, 0, 0, vm.NULL)
		if w.IsNULL() {
			return vm.NULL
		}
		wheremask = asArray(w)
	}

	if PyArray_AssignArray(ts, dst, src, wheremask, casting) < 0 {
		return vm.NULL
	}

	return vm.Py_None
}

func array_promote_types(ts *vm.ThreadState, _ vm.Value, args []vm.Value) vm.Value {
	var d1, d2 *PyArray_Descr
	var d1_obj, d2_obj vm.Value

	// orochi: npy_parse_arguments of ufunc_reduce.go does not take
	// positional-only ("") arguments yet; its checks are written out.
	if len(args) > 2 {
		return vm.PyErr_Format(ts, vm.PyExc_TypeError,
			"%s() takes %d positional arguments but %d %s given",
			"promote_types", 2, len(args), "were")
	}
	if len(args) < 2 {
		return vm.PyErr_Format(ts, vm.PyExc_TypeError,
			"%s() missing required positional argument %d",
			"promote_types", len(args))
	}
	d1_obj, d2_obj = args[0], args[1]
	if PyArray_DescrConverter2(ts, d1_obj, &d1) == NPY_FAIL ||
		PyArray_DescrConverter2(ts, d2_obj, &d2) == NPY_FAIL {
		return vm.NULL
	}

	if d1 == nil || d2 == nil {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError,
			"did not understand one of the types")
		return vm.NULL
	}

	ret := PyArray_PromoteTypes(ts, d1, d2)
	if ret == nil {
		return vm.NULL
	}
	return descrValue(ret)
}

// fastcall_nargs is the number of positional arguments of a METH_FASTCALL |
// METH_KEYWORDS call, whose args also hold the values of kwnames
// (C's len_args).
func fastcall_nargs(args []vm.Value, kwnames *vm.TupleObject) int {
	if kwnames == nil {
		return len(args)
	}
	return len(args) - len(kwnames.ObItem)
}

/*NUMPY_API
 * steals reference to descr -- accepts NULL
 *
 * (ctors.c)
 */
func PyArray_CheckFromAny(ts *vm.ThreadState, op vm.Value, descr *PyArray_Descr, min_depth,
	max_depth, requirements int, context vm.Value) vm.Value {
	if !context.IsNULL() {
		vm.PyErr_SetString(ts, vm.PyExc_RuntimeError, "'context' must be NULL")
		return vm.NULL
	}

	var dt_info npy_dtype_info

	PyArray_ExtractDTypeAndDescriptor(
		descr, &dt_info.descr, &dt_info.dtype)

	/* See comment in PyArray_FromAny for rationale */
	if max_depth == 0 || max_depth > NPY_MAXDIMS {
		max_depth = NPY_MAXDIMS
	}

	return PyArray_CheckFromAny_int(ts,
		op, dt_info.descr, dt_info.dtype, min_depth, max_depth, requirements, vm.NULL)
}

func array_can_cast_safely(ts *vm.ThreadState, _ vm.Value, args []vm.Value, kwnames *vm.TupleObject) vm.Value {
	var from_obj, to_obj, casting_obj vm.Value
	var d1, d2 *PyArray_Descr
	var ret bool
	casting := NPY_SAFE_CASTING

	if npy_parse_arguments(ts, "can_cast", args, fastcall_nargs(args, kwnames), kwnames, []npy_arg_spec{
		{"from_", nil, &from_obj},
		{"to", nil, &to_obj},
		{"|casting", nil, &casting_obj},
	}) < 0 {
		return vm.NULL
	}
	if PyArray_DescrConverter2(ts, to_obj, &d2) == 0 {
		return vm.NULL
	}
	if !casting_obj.IsNULL() && PyArray_CastingConverter(ts, casting_obj, &casting) == 0 {
		return vm.NULL
	}
	if d2 == nil {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError,
			"did not understand one of the types; 'None' not accepted")
		return vm.NULL
	}

	/* If the first parameter is an object or scalar, use CanCastArrayTo */
	if PyArray_Check(from_obj) {
		ret = PyArray_CanCastArrayTo(ts, asArray(from_obj), d2, casting)
	} else if PyArray_IsScalar(from_obj, &PyGenericArrType_Type) {
		/*
		 * TODO: `PyArray_IsScalar` should not be required for new dtypes.
		 *       weak-promotion branch is in practice identical to dtype one.
		 */
		descr := vm.PyObject_GetAttr(ts, from_obj, npy_state(ts).Str.dtype)
		if descr.IsNULL() {
			return vm.NULL
		}
		if !PyArray_DescrCheck(descr) {
			vm.PyErr_SetString(ts, vm.PyExc_TypeError,
				"numpy_scalar.dtype did not return a dtype instance.")
			return vm.NULL
		}
		ret = PyArray_CanCastTypeTo(ts, asDescr(descr), d2, casting)
	} else if PyArray_IsPythonNumber(from_obj) {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError,
			"can_cast() does not support Python ints, floats, and "+
				"complex because the result used to depend on the value.\n"+
				"This change was part of adopting NEP 50, we may "+
				"explicitly allow them again in the future.")
		return vm.NULL
	} else {
		/* Otherwise use CanCastTypeTo */
		if PyArray_DescrConverter2(ts, from_obj, &d1) == 0 || d1 == nil {
			vm.PyErr_SetString(ts, vm.PyExc_TypeError,
				"did not understand one of the types; 'None' not accepted")
			return vm.NULL
		}
		ret = PyArray_CanCastTypeTo(ts, d1, d2, casting)
	}

	return vm.PyBool_FromLong(ret)
}

func array_result_type(ts *vm.ThreadState, _ vm.Value, args []vm.Value) vm.Value {
	len_ := len(args)

	if len_ == 0 {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError,
			"at least one array or dtype is required")
		return vm.NULL
	}

	arr := make([]*PyArrayObject, 0, len_)
	dtypes := make([]*PyArray_Descr, 0, len_)

	var previous_obj vm.Value

	for i := 0; i < len_; i++ {
		obj := args[i]
		if vm.Is(obj, previous_obj) {
			continue
		}

		if PyArray_Check(obj) {
			arr = append(arr, asArray(obj))
		} else if PyArray_IsScalar(obj, &PyGenericArrType_Type) ||
			PyArray_IsPythonNumber(obj) {
			// PyArray_FROM_O(obj)
			a := PyArray_FromAny(ts, obj, nil, 0, 0, 0, vm.NULL)
			if a.IsNULL() {
				return vm.NULL
			}
			/*
			 * Mark array if it was a python scalar (we do not need the actual
			 * DType here yet, this is figured out inside ResultType.
			 */
			npy_mark_tmp_array_if_pyscalar(obj, asArray(a), nil)
			arr = append(arr, asArray(a))
		} else {
			var d *PyArray_Descr
			if PyArray_DescrConverter(ts, obj, &d) == 0 {
				return vm.NULL
			}
			dtypes = append(dtypes, d)
		}
	}

	ret := PyArray_ResultType(ts, arr, dtypes)
	if ret == nil {
		return vm.NULL
	}
	return descrValue(ret)
}
