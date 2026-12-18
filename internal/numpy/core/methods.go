// Translates, of NumPy 2.5.5, ndarray methods of
// numpy/_core/src/multiarray/methods.c (array_ravel, array_flatten,
// array_fill, array_squeeze, array_swapaxes, array_getarray,
// array_copy_keeporder, array_deepcopy, array_view, array_setflags,
// array_finalizearray, array_wraparray) with the functions they call:
// PyArray_Squeeze, PyArray_SqueezeSelected, PyArray_SwapAxes and
// PyArray_RemoveAxesInPlace of shape.c, PyArray_FillWithScalar of
// convert.c, PyArray_ConvertMultiAxis and PyArray_OptionalBoolConverter of
// conversion_utils.c, _IsWriteable of common.c and
// check_and_adjust_axis_msg of common.h.
//
// orochi: how this differs from NumPy:
//   - array_deepcopy's deep copy of the objects of an object array is not
//     translated yet (there is no object dtype).
//   - PyArray_FillWithScalar's workspace is a new buffer of the item size.
//   - PyArray_RemoveAxesInPlace also shortens the dimensions and strides
//     slices to the new ndim.

package core

import (
	"github.com/i2y/orochi/internal/vm"
)

func array_ravel(ts *vm.ThreadState, selfv vm.Value, args []vm.Value, kwnames *vm.TupleObject) vm.Value {
	order := NPY_CORDER
	var order_obj vm.Value

	if npy_parse_arguments(ts, "ravel", args, fastcall_nargs(args, kwnames), kwnames, []npy_arg_spec{
		{"|order", nil, &order_obj},
	}) < 0 {
		return vm.NULL
	}
	if !order_obj.IsNULL() && PyArray_OrderConverter(ts, order_obj, &order) == NPY_FAIL {
		return vm.NULL
	}
	return PyArray_Ravel(ts, asArray(selfv), order)
}

func array_flatten(ts *vm.ThreadState, selfv vm.Value, args []vm.Value, kwnames *vm.TupleObject) vm.Value {
	order := NPY_CORDER
	var order_obj vm.Value

	if npy_parse_arguments(ts, "flatten", args, fastcall_nargs(args, kwnames), kwnames, []npy_arg_spec{
		{"|order", nil, &order_obj},
	}) < 0 {
		return vm.NULL
	}
	if !order_obj.IsNULL() && PyArray_OrderConverter(ts, order_obj, &order) == NPY_FAIL {
		return vm.NULL
	}
	return PyArray_Flatten(ts, asArray(selfv), order)
}

func array_fill(ts *vm.ThreadState, selfv vm.Value, args *vm.TupleObject) vm.Value {
	var obj vm.Value
	if !vm.PyArg_ParseTuple(ts, args, "O:fill", &obj) {
		return vm.NULL
	}
	if PyArray_FillWithScalar(ts, asArray(selfv), obj) < 0 {
		return vm.NULL
	}
	return vm.Py_None
}

func array_squeeze(ts *vm.ThreadState, selfv vm.Value, args []vm.Value, kwnames *vm.TupleObject) vm.Value {
	self := asArray(selfv)
	var axis_in vm.Value
	var axis_flags [NPY_MAXDIMS]npy_bool

	if npy_parse_arguments(ts, "squeeze", args, fastcall_nargs(args, kwnames), kwnames, []npy_arg_spec{
		{"|axis", nil, &axis_in},
	}) < 0 {
		return vm.NULL
	}

	if axis_in.IsNULL() || vm.Is(axis_in, vm.Py_None) {
		return PyArray_Squeeze(ts, self)
	} else {
		if PyArray_ConvertMultiAxis(ts, axis_in, PyArray_NDIM(self),
			axis_flags[:]) != NPY_SUCCEED {
			return vm.NULL
		}

		return PyArray_SqueezeSelected(ts, self, axis_flags[:])
	}
}

func array_swapaxes(ts *vm.ThreadState, selfv vm.Value, args *vm.TupleObject) vm.Value {
	var axis1, axis2 int

	if !vm.PyArg_ParseTuple(ts, args, "ii:swapaxes", &axis1, &axis2) {
		return vm.NULL
	}
	return PyArray_SwapAxes(ts, asArray(selfv), axis1, axis2)
}

func array_getarray(ts *vm.ThreadState, selfv vm.Value, args *vm.TupleObject, kwds *vm.DictObject) vm.Value {
	self := asArray(selfv)
	var newtype *PyArray_Descr
	copy := NPY_COPY_IF_NEEDED
	var newtype_obj, copy_obj vm.Value

	if !vm.PyArg_ParseTupleAndKeywords(ts, args, kwds, "|O$O:__array__",
		[]string{"dtype", "copy"}, &newtype_obj, &copy_obj) {
		return vm.NULL
	}
	if !newtype_obj.IsNULL() && PyArray_DescrConverter2(ts, newtype_obj, &newtype) == NPY_FAIL {
		return vm.NULL
	}
	if !copy_obj.IsNULL() && PyArray_CopyConverter(ts, copy_obj, &copy) == NPY_FAIL {
		return vm.NULL
	}

	if newtype == nil {
		newtype = PyArray_DESCR(self)
	}

	/* convert to PyArray_Type */
	if !PyArray_CheckExact(selfv) {
		newv := PyArray_NewFromDescrAndBase(ts,
			&PyArray_Type,
			PyArray_DESCR(self),
			PyArray_NDIM(self),
			PyArray_DIMS(self),
			PyArray_STRIDES(self),
			PyArray_DATA(self),
			PyArray_FLAGS(self),
			vm.NULL,
			selfv,
		)
		if newv.IsNULL() {
			return vm.NULL
		}
		self = asArray(newv)
	}

	if copy == NPY_COPY_ALWAYS {
		return arrayValueOrNULL(PyArray_CastToType(ts, self, newtype, false))
	} else { // copy == NPY_COPY_IF_NEEDED || copy == NPY_COPY_NEVER
		eq := PyArray_EquivTypes(ts, PyArray_DESCR(self), newtype)
		if eq < 0 {
			return vm.NULL
		}
		if eq != 0 {
			return arrayValue(self)
		}
		if copy == NPY_COPY_IF_NEEDED {
			return arrayValueOrNULL(PyArray_CastToType(ts, self, newtype, false))
		} else { // copy == NPY_COPY_NEVER
			vm.PyErr_SetString(ts, vm.PyExc_ValueError, npy_no_copy_err_msg)
			return vm.NULL
		}
	}
}

// arrayValueOrNULL is the PyObject * of arr, or NULL.
func arrayValueOrNULL(arr *PyArrayObject) vm.Value {
	if arr == nil {
		return vm.NULL
	}
	return arrayValue(arr)
}

func array_copy_keeporder(ts *vm.ThreadState, selfv vm.Value, args *vm.TupleObject) vm.Value {
	if !vm.PyArg_ParseTuple(ts, args, ":__copy__") {
		return vm.NULL
	}
	return PyArray_NewCopy(ts, asArray(selfv), NPY_KEEPORDER)
}

func array_deepcopy(ts *vm.ThreadState, selfv vm.Value, args *vm.TupleObject) vm.Value {
	self := asArray(selfv)
	var visit vm.Value

	if !vm.PyArg_ParseTuple(ts, args, "O:__deepcopy__", &visit) {
		return vm.NULL
	}
	copied_array := PyArray_NewCopy(ts, self, NPY_KEEPORDER)
	if copied_array.IsNULL() {
		return vm.NULL
	}

	if !PyDataType_REFCHK(PyArray_DESCR(self)) {
		return copied_array
	}

	/* If the array contains objects, need to deepcopy them as well */
	return notTranslatedValue(ts, "array_deepcopy (object arrays)")
}

/*
 * Precondition: 'arr' has a valid shape and strides.
 *
 * Removes the axes flagged as True from the array,
 * modifying it in place. If an axis flagged for removal
 * has a shape entry bigger than one, this effectively selects
 * index zero for that axis.
 *
 * WARNING: If an axis flagged for removal has a shape equal to zero,
 *          the array will point to invalid memory. The caller must
 *          validate this!
 *          If an axis flagged for removal has a shape larger than one,
 *          the aligned flag (and in the future the contiguous flags),
 *          may need explicit update.
 *
 * For example, this can be used to remove the reduction axes
 * from a reduction result once its computation is complete.
 */
func PyArray_RemoveAxesInPlace(arr *PyArrayObject, flags []npy_bool) {
	shape, strides := arr.Dimensions, arr.Strides
	ndim, idim_out := arr.Nd, 0

	/* Compress the dimensions and strides */
	for idim := 0; idim < ndim; idim++ {
		if flags[idim] == 0 {
			shape[idim_out] = shape[idim]
			strides[idim_out] = strides[idim]
			idim_out++
		}
	}

	/* The final number of dimensions */
	arr.Nd = idim_out
	arr.Dimensions = shape[:idim_out]
	arr.Strides = strides[:idim_out]

	/* NOTE: This is only necessary if a dimension with size != 1 was removed */
	PyArray_UpdateFlags(arr, NPY_ARRAY_C_CONTIGUOUS|NPY_ARRAY_F_CONTIGUOUS)
}

/*NUMPY_API
 *
 * return a new view of the array object with all of its unit-length
 * dimensions squeezed out if needed, otherwise
 * return the same array.
 */
func PyArray_Squeeze(ts *vm.ThreadState, self *PyArrayObject) vm.Value {
	var unit_dims [NPY_MAXDIMS]npy_bool

	ndim := PyArray_NDIM(self)
	shape := PyArray_SHAPE(self)

	any_ones := false
	for idim := 0; idim < ndim; idim++ {
		if shape[idim] == 1 {
			unit_dims[idim] = 1
			any_ones = true
		} else {
			unit_dims[idim] = 0
		}
	}

	/* If there were no ones to squeeze out, return the same array */
	if !any_ones {
		return arrayValue(self)
	}

	retv := PyArray_View(ts, self, nil, &PyArray_Type)
	if retv.IsNULL() {
		return vm.NULL
	}
	ret := asArray(retv)

	PyArray_RemoveAxesInPlace(ret, unit_dims[:])

	/*
	 * If self isn't not a base class ndarray, call its
	 * __array_wrap__ method
	 */
	if !PyArray_CheckExact(arrayValue(self)) {
		return npy_apply_wrap_simple(ts, self, ret)
	}

	return retv
}

/*
 * Just like PyArray_Squeeze, but allows the caller to select
 * a subset of the size-one dimensions to squeeze out.
 */
func PyArray_SqueezeSelected(ts *vm.ThreadState, self *PyArrayObject, axis_flags []npy_bool) vm.Value {
	ndim := PyArray_NDIM(self)
	shape := PyArray_SHAPE(self)

	/* Verify that the axes requested are all of size one */
	any_ones := false
	for idim := 0; idim < ndim; idim++ {
		if axis_flags[idim] != 0 {
			if shape[idim] == 1 {
				any_ones = true
			} else {
				vm.PyErr_SetString(ts, vm.PyExc_ValueError,
					"cannot select an axis to squeeze out "+
						"which has size not equal to one")
				return vm.NULL
			}
		}
	}

	/* If there were no axes to squeeze out, return the same array */
	if !any_ones {
		return arrayValue(self)
	}

	retv := PyArray_View(ts, self, nil, &PyArray_Type)
	if retv.IsNULL() {
		return vm.NULL
	}
	ret := asArray(retv)

	PyArray_RemoveAxesInPlace(ret, axis_flags)

	/*
	 * If self isn't not a base class ndarray, call its
	 * __array_wrap__ method
	 */
	if !PyArray_CheckExact(arrayValue(self)) {
		return npy_apply_wrap_simple(ts, self, ret)
	}

	return retv
}

/*NUMPY_API
 * SwapAxes
 */
func PyArray_SwapAxes(ts *vm.ThreadState, ap *PyArrayObject, a1, a2 int) vm.Value {
	var dims [NPY_MAXDIMS]npy_intp
	n := PyArray_NDIM(ap)

	if check_and_adjust_axis_msg(ts, &a1, n, npy_state(ts).Str.axis1) < 0 {
		return vm.NULL
	}
	if check_and_adjust_axis_msg(ts, &a2, n, npy_state(ts).Str.axis2) < 0 {
		return vm.NULL
	}

	for i := 0; i < n; i++ {
		dims[i] = npy_intp(i)
	}
	dims[a1] = npy_intp(a2)
	dims[a2] = npy_intp(a1)

	new_axes := PyArray_Dims{Ptr: dims[:n], Len: n}

	return PyArray_Transpose(ts, ap, &new_axes)
}

/*
 * Returns -1 and sets an exception if *axis is an invalid axis for
 * an array of dimension ndim, otherwise adjusts it in place to be
 * 0 <= *axis < ndim, and returns 0.
 *
 * msg_prefix: borrowed reference, a string to prepend to the message
 */
func check_and_adjust_axis_msg(ts *vm.ThreadState, axis *int, ndim int, msg_prefix vm.Value) int {
	/* Check that index is valid, taking into account negative indices */
	if *axis < -ndim || *axis >= ndim {
		if msg_prefix.IsNULL() {
			msg_prefix = vm.Py_None
		}
		/* Invoke the AxisError constructor */
		exc := vm.PyObject_CallFunctionObjArgs(ts, npy_state(ts).Pydata.AxisError,
			vm.PyLong_FromLong(int64(*axis)), vm.PyLong_FromLong(int64(ndim)), msg_prefix)
		if exc.IsNULL() {
			return -1
		}
		vm.PyErr_SetObject(ts, vm.Py_TYPE(exc), exc)
		return -1
	}
	/* adjust negative indices */
	if *axis < 0 {
		*axis += ndim
	}
	return 0
}

/*NUMPY_API
 * PyArray_ConvertMultiAxis
 *
 * Converts an axis parameter into an ndim-length C-array of
 * boolean flags, True for each axis specified.
 *
 * If obj is None or NULL, everything is set to True. If obj is a tuple,
 * each axis within the tuple is set to True. If obj is an integer,
 * just that axis is set to True.
 */
func PyArray_ConvertMultiAxis(ts *vm.ThreadState, axis_in vm.Value, ndim int, out_axis_flags []npy_bool) int {
	/* None means all of the axes */
	if axis_in.IsNULL() || vm.Is(axis_in, vm.Py_None) {
		for i := 0; i < ndim; i++ {
			out_axis_flags[i] = 1
		}
		return NPY_SUCCEED
	} else if vm.PyTuple_Check(axis_in) {
		/* A tuple of which axes */
		for i := 0; i < ndim; i++ {
			out_axis_flags[i] = 0
		}

		items := vm.ObjectOf[vm.TupleObject](axis_in).ObItem
		for _, tmp := range items {
			axis := int(PyArray_PyIntAsIntp_ErrMsg(ts, tmp,
				"integers are required for the axis tuple elements"))
			if error_converting(ts, int64(axis)) {
				return NPY_FAIL
			}
			if check_and_adjust_axis(ts, &axis, ndim) < 0 {
				return NPY_FAIL
			}
			if out_axis_flags[axis] != 0 {
				vm.PyErr_SetString(ts, vm.PyExc_ValueError,
					"duplicate value in 'axis'")
				return NPY_FAIL
			}
			out_axis_flags[axis] = 1
		}

		return NPY_SUCCEED
	} else {
		/* Try to interpret axis as an integer */
		for i := 0; i < ndim; i++ {
			out_axis_flags[i] = 0
		}

		axis := int(PyArray_PyIntAsIntp_ErrMsg(ts, axis_in,
			"an integer is required for the axis"))

		if error_converting(ts, int64(axis)) {
			return NPY_FAIL
		}
		/*
		 * Special case letting axis={-1,0} slip through for scalars,
		 * for backwards compatibility reasons.
		 */
		if ndim == 0 && (axis == 0 || axis == -1) {
			return NPY_SUCCEED
		}

		if check_and_adjust_axis(ts, &axis, ndim) < 0 {
			return NPY_FAIL
		}

		out_axis_flags[axis] = 1

		return NPY_SUCCEED
	}
}

/*NUMPY_API
 * Fill an array with a scalar value.
 */
func PyArray_FillWithScalar(ts *vm.ThreadState, arr *PyArrayObject, obj vm.Value) int {
	if PyArray_FailUnlessWriteable(ts, arr, "assignment destination") < 0 {
		return -1
	}

	descr := PyArray_DESCR(arr)

	/*
	 * If we knew that the output array has at least one element, we would
	 * not actually need a helping buffer, we always null it, just in case.
	 */
	value := dataptr{npy_alloc_buffer(npy_intp(descr.Elsize), PyDataType_REFCHK(descr)), 0}

	if PyArray_Pack(ts, descr, value, obj) < 0 {
		return -1
	}

	/*
	 * There is no cast anymore, the above already coerced using scalar
	 * coercion rules
	 */
	retcode := raw_array_assign_scalar(ts,
		PyArray_NDIM(arr), PyArray_DIMS(arr), descr,
		PyArray_BYTES(arr), PyArray_STRIDES(arr),
		descr, value, NPY_UNSAFE_CASTING)

	return retcode
}

func array_view(ts *vm.ThreadState, selfv vm.Value, args []vm.Value, kwnames *vm.TupleObject) vm.Value {
	self := asArray(selfv)
	var out_dtype, out_type vm.Value
	var dtype *PyArray_Descr

	if npy_parse_arguments(ts, "view", args, fastcall_nargs(args, kwnames), kwnames, []npy_arg_spec{
		{"|dtype", nil, &out_dtype},
		{"|type", nil, &out_type},
	}) < 0 {
		return vm.NULL
	}

	/* If user specified a positional argument, guess whether it
	   represents a type or a dtype for backward compatibility. */
	if !out_dtype.IsNULL() {
		/* type specified? */
		if vm.PyType_Check(out_dtype) &&
			vm.PyType_IsSubtype(vm.ObjectOf[vm.TypeObject](out_dtype),
				&PyArray_Type) {
			if !out_type.IsNULL() {
				vm.PyErr_SetString(ts, vm.PyExc_ValueError,
					"Cannot specify output type twice.")
				return vm.NULL
			}
			out_type = out_dtype
			out_dtype = vm.NULL
		}
	}

	if !out_type.IsNULL() && (!vm.PyType_Check(out_type) ||
		!vm.PyType_IsSubtype(vm.ObjectOf[vm.TypeObject](out_type),
			&PyArray_Type)) {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError,
			"Type must be a sub-type of ndarray type")
		return vm.NULL
	}

	if !out_dtype.IsNULL() &&
		PyArray_DescrConverter(ts, out_dtype, &dtype) == NPY_FAIL {
		return vm.NULL
	}

	var pytype *vm.TypeObject
	if !out_type.IsNULL() {
		pytype = vm.ObjectOf[vm.TypeObject](out_type)
	}
	return PyArray_View(ts, self, dtype, pytype)
}

func array_setflags(ts *vm.ThreadState, selfv vm.Value, args *vm.TupleObject, kwds *vm.DictObject) vm.Value {
	self := asArray(selfv)
	kwlist := []string{"write", "align", "uic"}
	write_flag := vm.Py_None
	align_flag := vm.Py_None
	uic := vm.Py_None
	flagback := PyArray_FLAGS(self)

	fa := self

	if !vm.PyArg_ParseTupleAndKeywords(ts, args, kwds, "|OOO:setflags", kwlist,
		&write_flag,
		&align_flag,
		&uic) {
		return vm.NULL
	}

	if !vm.Is(align_flag, vm.Py_None) {
		isnot := vm.PyObject_Not(ts, align_flag)
		if isnot == -1 {
			return vm.NULL
		}
		if isnot != 0 {
			PyArray_CLEARFLAGS(self, NPY_ARRAY_ALIGNED)
		} else if IsAligned(self) {
			PyArray_ENABLEFLAGS(self, NPY_ARRAY_ALIGNED)
		} else {
			vm.PyErr_SetString(ts, vm.PyExc_ValueError,
				"cannot set aligned flag of mis-"+
					"aligned array to True")
			return vm.NULL
		}
	}

	if !vm.Is(uic, vm.Py_None) {
		istrue := vm.PyObject_IsTrue(ts, uic)
		if istrue == -1 {
			return vm.NULL
		}
		if istrue != 0 {
			fa.Flags = flagback
			vm.PyErr_SetString(ts, vm.PyExc_ValueError,
				"cannot set WRITEBACKIFCOPY "+
					"flag to True")
			return vm.NULL
		} else {
			PyArray_CLEARFLAGS(self, NPY_ARRAY_WRITEBACKIFCOPY)
			fa.Base = vm.NULL
		}
	}

	if !vm.Is(write_flag, vm.Py_None) {
		istrue := vm.PyObject_IsTrue(ts, write_flag)
		if istrue == -1 {
			return vm.NULL
		} else if istrue == 1 {
			if _IsWriteable(ts, self) {
				/*
				 * _IsWritable (and PyArray_UpdateFlags) allows flipping this,
				 * although the C-Api user who created the array may have
				 * chosen to make it non-writable for a good reason, so
				 * deprecate.
				 */
				if PyArray_BASE(self).IsNULL() &&
					!PyArray_CHKFLAGS(self, NPY_ARRAY_OWNDATA) &&
					!PyArray_CHKFLAGS(self, NPY_ARRAY_WRITEABLE) {
					vm.PyErr_SetString(ts, vm.PyExc_ValueError,
						"Cannot make a non-writeable array writeable "+
							"for arrays with a base that do not own their data.")
					return vm.NULL
				}
				PyArray_ENABLEFLAGS(self, NPY_ARRAY_WRITEABLE)
				PyArray_CLEARFLAGS(self, NPY_ARRAY_WARN_ON_WRITE)
			} else {
				fa.Flags = flagback
				vm.PyErr_SetString(ts, vm.PyExc_ValueError,
					"cannot set WRITEABLE "+
						"flag to True of this "+
						"array")
				return vm.NULL
			}
		} else {
			PyArray_CLEARFLAGS(self, NPY_ARRAY_WRITEABLE)
			PyArray_CLEARFLAGS(self, NPY_ARRAY_WARN_ON_WRITE)
		}
	}
	return vm.Py_None
}

func array_finalizearray(ts *vm.ThreadState, self, obj vm.Value) vm.Value {
	return vm.Py_None
}

// _IsWriteable reports whether the WRITEABLE flag of ap may be set
// (common.c).
func _IsWriteable(ts *vm.ThreadState, ap *PyArrayObject) bool {
	base := PyArray_BASE(ap)
	var view vm.Py_buffer

	/*
	 * C-data wrapping arrays may not own their data while not having a base;
	 * WRITEBACKIFCOPY arrays have a base, but do own their data.
	 */
	if base.IsNULL() || PyArray_CHKFLAGS(ap, NPY_ARRAY_OWNDATA) {
		/*
		 * This is somewhat unsafe for directly wrapped non-writable C-arrays,
		 * which do not know whether the memory area is writable or not and
		 * do not own their data (but have no base).
		 * It would be better if this returned PyArray_ISWRITEABLE(ap).
		 * Since it is hard to deprecate, this is deprecated only on the Python
		 * side, but not on in PyArray_UpdateFlags.
		 */
		return true
	}

	/*
	 * Get to the final base object.
	 * If it is a writeable array, then return True if we can
	 * find an array object or a writeable buffer object as
	 * the final base object.
	 */
	for PyArray_Check(base) {
		ap = asArray(base)
		base = PyArray_BASE(ap)

		if PyArray_ISWRITEABLE(ap) {
			/*
			 * If any base is writeable, it must be OK to switch, note that
			 * bases are typically collapsed to always point to the most
			 * general one.
			 */
			return true
		}

		if base.IsNULL() || PyArray_CHKFLAGS(ap, NPY_ARRAY_OWNDATA) {
			/* there is no further base to test the writeable flag for */
			return false
		}
	}

	if vm.PyObject_GetBuffer(ts, base, &view, vm.PyBUF_WRITABLE|vm.PyBUF_SIMPLE) < 0 {
		vm.PyErr_Clear(ts)
		return false
	}
	vm.PyBuffer_Release(ts, &view)
	return true
}

// PyArray_OptionalBoolConverter (conversion_utils.c).
func PyArray_OptionalBoolConverter(ts *vm.ThreadState, object vm.Value, addr any) int {
	val := addr.(*int)
	/* Leave the desired default from the caller for Py_None */
	if vm.Is(object, vm.Py_None) {
		return NPY_SUCCEED
	}
	bool_val := vm.PyObject_IsTrue(ts, object)
	if bool_val == -1 {
		return NPY_FAIL
	}
	if bool_val != 0 {
		*val = 1
	} else {
		*val = 0
	}
	return NPY_SUCCEED
}

func array_wraparray(ts *vm.ThreadState, selfv vm.Value, args *vm.TupleObject) vm.Value {
	self := asArray(selfv)
	var arrv vm.Value
	var UNUSED vm.Value /* for the context argument */
	return_scalar := 0

	if !vm.PyArg_ParseTuple(ts, args, "O!|OO&:__array_wrap__",
		&PyArray_Type, &arrv, &UNUSED,
		PyArray_OptionalBoolConverter, &return_scalar) {
		return vm.NULL
	}
	arr := asArray(arrv)

	if return_scalar != 0 && vm.Py_TYPE(selfv) == &PyArray_Type && PyArray_NDIM(arr) == 0 {
		/* Strict scalar return here (but go via PyArray_Return anyway) */
		return PyArray_Return(ts, arr)
	}

	/*
	 * Return an array, but should ensure it has the type of self
	 */
	if vm.Py_TYPE(selfv) != vm.Py_TYPE(arrv) {
		dtype := PyArray_DESCR(arr)
		return PyArray_NewFromDescrAndBase(ts,
			vm.Py_TYPE(selfv),
			dtype,
			PyArray_NDIM(arr),
			PyArray_DIMS(arr),
			PyArray_STRIDES(arr), PyArray_DATA(arr),
			PyArray_FLAGS(arr), selfv, arrv)
	}
	/*
	 * E.g. when called from Python, the type may already be correct.
	 * Typical ufunc paths previously got here through __array_prepare__.
	 */
	_ = self
	return arrv
}
