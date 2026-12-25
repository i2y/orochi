// Translates the parts of NumPy 2.5.5's numpy/_core/src/multiarray that
// make the type numpy.ndarray for the slice: arrayobject.c (the type),
// getset.c (shape, strides, ndim, size, itemsize, nbytes, dtype, base, T),
// methods.c (tolist, item, copy, reshape, transpose, astype),
// convert.c (PyArray_ToList, PyArray_NewCopy, PyArray_View), shape.c
// (reshape and transpose) and conversion_utils.c (the order, shape and
// axis converters).
//
// orochi: how this differs from NumPy: repr and str call
// numpy._core.arrayprint, which needs numpy's Python namespace; they and
// the methods not listed above are not translated yet.

package core

import (
	"github.com/i2y/orochi/internal/vm"
)

// PyArray_Type is numpy.ndarray.
var PyArray_Type vm.TypeObject

/* getset.c */

func array_ndim_get(ts *vm.ThreadState, self vm.Value, _ any) vm.Value {
	return vm.PyLong_FromLong(int64(PyArray_NDIM(asArray(self))))
}

func array_shape_get(ts *vm.ThreadState, self vm.Value, _ any) vm.Value {
	a := asArray(self)
	return PyArray_IntTupleFromIntp(PyArray_NDIM(a), PyArray_DIMS(a))
}

func array_strides_get(ts *vm.ThreadState, self vm.Value, _ any) vm.Value {
	a := asArray(self)
	return PyArray_IntTupleFromIntp(PyArray_NDIM(a), PyArray_STRIDES(a))
}

func array_size_get(ts *vm.ThreadState, self vm.Value, _ any) vm.Value {
	return vm.PyLong_FromSsize_t(PyArray_SIZE(asArray(self)))
}

func array_itemsize_get(ts *vm.ThreadState, self vm.Value, _ any) vm.Value {
	return vm.PyLong_FromSsize_t(PyArray_ITEMSIZE(asArray(self)))
}

func array_nbytes_get(ts *vm.ThreadState, self vm.Value, _ any) vm.Value {
	return vm.PyLong_FromSsize_t(PyArray_NBYTES(asArray(self)))
}

func array_descr_get(ts *vm.ThreadState, self vm.Value, _ any) vm.Value {
	return descrValue(PyArray_DESCR(asArray(self)))
}

func array_base_get(ts *vm.ThreadState, self vm.Value, _ any) vm.Value {
	b := PyArray_BASE(asArray(self))
	if b.IsNULL() {
		return vm.Py_None
	}
	return b
}

func array_transpose_get(ts *vm.ThreadState, self vm.Value, _ any) vm.Value {
	return PyArray_Transpose(ts, asArray(self), nil)
}

/* convert.c */

func recursive_tolist(ts *vm.ThreadState, self *PyArrayObject, ptr dataptr, startdim int) vm.Value {
	/* Base case */
	if startdim >= PyArray_NDIM(self) {
		return PyArray_GETITEM(ts, self, ptr)
	}

	n := PyArray_DIM(self, startdim)
	stride := PyArray_STRIDE(self, startdim)

	ret := vm.PyList_New(n)
	for i := 0; i < n; i++ {
		item := recursive_tolist(ts, self, ptr, startdim+1)
		if item.IsNULL() {
			return vm.NULL
		}
		vm.PyList_SET_ITEM(ret, i, item)
		ptr = ptr.add(stride)
	}
	return vm.ValueOf(ret)
}

// PyArray_ToList returns the array as nested lists.
func PyArray_ToList(ts *vm.ThreadState, self *PyArrayObject) vm.Value {
	return recursive_tolist(ts, self, PyArray_DATA(self), 0)
}

// PyArray_NewCopy returns a copy of obj in the given order.
func PyArray_NewCopy(ts *vm.ThreadState, obj *PyArrayObject, order NPY_ORDER) vm.Value {
	ret := PyArray_NewLikeArray(ts, obj, order, nil, true)
	if ret.IsNULL() {
		return vm.NULL
	}
	if PyArray_AssignArray(ts, asArray(ret), obj, nil, NPY_UNSAFE_CASTING) < 0 {
		return vm.NULL
	}
	return ret
}

// PyArray_View returns a view of self (with the dtype and type given, or
// self's).
func PyArray_View(ts *vm.ThreadState, self *PyArrayObject, typ *PyArray_Descr, pytype *vm.TypeObject) vm.Value {
	subtype := pytype
	if subtype == nil {
		subtype = vm.Py_TYPE(arrayValue(self))
	}
	flags := PyArray_FLAGS(self)
	if typ != nil {
		return notTranslatedValue(ts, "PyArray_View (with a dtype)")
	}
	/* No dtype change. */
	return PyArray_NewFromDescr_int(ts, subtype, PyArray_DESCR(self), PyArray_NDIM(self), PyArray_DIMS(self),
		PyArray_STRIDES(self), PyArray_DATA(self), flags, arrayValue(self), arrayValue(self),
		_NPY_ARRAY_ENSURE_DTYPE_IDENTITY)
}

/* shape.c */

// PyArray_Transpose returns the view of ap with its axes permuted (or
// reversed when permute is nil).
func PyArray_Transpose(ts *vm.ThreadState, ap *PyArrayObject, permute *PyArray_Dims) vm.Value {
	var permutation, reverse_permutation [NPY_MAXDIMS]int
	var n int

	if permute == nil {
		n = PyArray_NDIM(ap)
		for i := 0; i < n; i++ {
			permutation[i] = n - 1 - i
		}
	} else {
		n = permute.Len
		axes := permute.Ptr
		if n != PyArray_NDIM(ap) {
			vm.PyErr_SetString(ts, vm.PyExc_ValueError, "axes don't match array")
			return vm.NULL
		}
		for i := 0; i < n; i++ {
			reverse_permutation[i] = -1
		}
		for i := 0; i < n; i++ {
			axis := axes[i]
			if check_and_adjust_axis(ts, &axis, PyArray_NDIM(ap)) < 0 {
				return vm.NULL
			}
			if reverse_permutation[axis] != -1 {
				vm.PyErr_SetString(ts, vm.PyExc_ValueError, "repeated axis in transpose")
				return vm.NULL
			}
			reverse_permutation[axis] = i
			permutation[i] = axis
		}
	}

	flags := PyArray_FLAGS(ap)

	/*
	 * this allocates memory for dimensions and strides (but fills them
	 * incorrectly), sets up descr, and points data at PyArray_DATA(ap).
	 */
	retv := PyArray_NewFromDescrAndBase(ts, vm.Py_TYPE(arrayValue(ap)), PyArray_DESCR(ap), n, PyArray_DIMS(ap),
		nil, PyArray_DATA(ap), flags, arrayValue(ap), arrayValue(ap))
	if retv.IsNULL() {
		return vm.NULL
	}
	ret := asArray(retv)

	/* fix the dimensions and strides of the return-array */
	for i := 0; i < n; i++ {
		PyArray_DIMS(ret)[i] = PyArray_DIMS(ap)[permutation[i]]
		PyArray_STRIDES(ret)[i] = PyArray_STRIDES(ap)[permutation[i]]
	}
	PyArray_UpdateFlags(ret, NPY_ARRAY_C_CONTIGUOUS|NPY_ARRAY_F_CONTIGUOUS|NPY_ARRAY_ALIGNED)
	return retv
}

// check_and_adjust_axis checks axis against ndim and makes it
// non-negative (common.h).
func check_and_adjust_axis(ts *vm.ThreadState, axis *int, ndim int) int {
	/* Check that index is valid, taking into account negative indices */
	if *axis < -ndim || *axis >= ndim {
		/* Invoke the AxisError constructor */
		exc := vm.PyObject_CallFunctionObjArgs(ts, npy_state(ts).Pydata.AxisError,
			vm.PyLong_FromLong(int64(*axis)), vm.PyLong_FromLong(int64(ndim)), vm.Py_None)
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

func _reshape_with_copy_arg(ts *vm.ThreadState, array *PyArrayObject, newdims *PyArray_Dims, order NPY_ORDER,
	copyMode NPY_COPYMODE) vm.Value {
	dimensions := newdims.Ptr
	ndim := newdims.Len
	var strides []npy_intp
	var newstrides [NPY_MAXDIMS]npy_intp

	if order == NPY_ANYORDER {
		if PyArray_ISFORTRAN(array) {
			order = NPY_FORTRANORDER
		} else {
			order = NPY_CORDER
		}
	} else if order == NPY_KEEPORDER {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError, "order 'K' is not permitted for reshaping")
		return vm.NULL
	}
	/*  Quick check to make sure anything actually needs to be done */
	if ndim == PyArray_NDIM(array) && copyMode != NPY_COPY_ALWAYS {
		same := true
		for i := 0; same && i < ndim; i++ {
			if PyArray_DIM(array, i) != dimensions[i] {
				same = false
			}
		}
		if same {
			return PyArray_View(ts, array, nil, nil)
		}
	}

	/*
	 * fix any -1 dimensions and check new-dimensions against old size
	 */
	if _fix_unknown_dimension(ts, newdims, array) < 0 {
		return vm.NULL
	}
	/*
	 * Memory order doesn't depend on a copy/no-copy context.
	 * 'order' argument is always honored.
	 */
	if copyMode == NPY_COPY_ALWAYS {
		newcopy := PyArray_NewCopy(ts, array, order)
		if newcopy.IsNULL() {
			return vm.NULL
		}
		array = asArray(newcopy)
	} else {
		/*
		 * sometimes we have to create a new copy of the array
		 * in order to get the right orientation and
		 * because we can't just reuse the buffer with the
		 * data in the order it is in.
		 */
		if (order == NPY_CORDER && !PyArray_IS_C_CONTIGUOUS(array)) ||
			(order == NPY_FORTRANORDER && !PyArray_IS_F_CONTIGUOUS(array)) {
			if _attempt_nocopy_reshape(array, ndim, dimensions, newstrides[:], order == NPY_FORTRANORDER) {
				/* no need to copy the array after all */
				strides = newstrides[:ndim]
			} else if copyMode == NPY_COPY_NEVER {
				vm.PyErr_SetString(ts, vm.PyExc_ValueError, "Unable to avoid creating a copy while reshaping.")
				return vm.NULL
			} else {
				newcopy := PyArray_NewCopy(ts, array, order)
				if newcopy.IsNULL() {
					return vm.NULL
				}
				array = asArray(newcopy)
			}
		}
	}
	/* We always have to interpret the contiguous buffer correctly */

	/* Make sure the flags argument is set. */
	flags := PyArray_FLAGS(array)
	if ndim > 1 {
		if order == NPY_FORTRANORDER {
			flags &^= NPY_ARRAY_C_CONTIGUOUS
			flags |= NPY_ARRAY_F_CONTIGUOUS
		} else {
			flags &^= NPY_ARRAY_F_CONTIGUOUS
			flags |= NPY_ARRAY_C_CONTIGUOUS
		}
	}

	return PyArray_NewFromDescr_int(ts, vm.Py_TYPE(arrayValue(array)), PyArray_DESCR(array), ndim, dimensions,
		strides, PyArray_DATA(array), flags, arrayValue(array), arrayValue(array), _NPY_ARRAY_ENSURE_DTYPE_IDENTITY)
}

func _attempt_nocopy_reshape(self *PyArrayObject, newnd int, newdims []npy_intp, newstrides []npy_intp, is_f_order bool) bool {
	var olddims, oldstrides [NPY_MAXDIMS]npy_intp

	oldnd := 0
	/*
	 * Remove axes with dimension 1 from the old array. They have no effect
	 * but would need special cases since their strides do not matter.
	 */
	for oi := 0; oi < PyArray_NDIM(self); oi++ {
		if PyArray_DIMS(self)[oi] != 1 {
			olddims[oldnd] = PyArray_DIMS(self)[oi]
			oldstrides[oldnd] = PyArray_STRIDES(self)[oi]
			oldnd++
		}
	}

	/* oi to oj and ni to nj give the axis ranges currently worked with */
	oi, oj, ni, nj := 0, 1, 0, 1
	for ni < newnd && oi < oldnd {
		np := newdims[ni]
		op := olddims[oi]

		for np != op {
			if np < op {
				/* Misses trailing 1s, these are handled later */
				np *= newdims[nj]
				nj++
			} else {
				op *= olddims[oj]
				oj++
			}
		}

		/* Check whether the original axes can be combined */
		for ok := oi; ok < oj-1; ok++ {
			if is_f_order {
				if oldstrides[ok+1] != olddims[ok]*oldstrides[ok] {
					/* not contiguous enough */
					return false
				}
			} else {
				/* C order */
				if oldstrides[ok] != olddims[ok+1]*oldstrides[ok+1] {
					/* not contiguous enough */
					return false
				}
			}
		}

		/* Calculate new strides for all axes currently worked with */
		if is_f_order {
			newstrides[ni] = oldstrides[oi]
			for nk := ni + 1; nk < nj; nk++ {
				newstrides[nk] = newstrides[nk-1] * newdims[nk-1]
			}
		} else {
			/* C order */
			newstrides[nj-1] = oldstrides[oj-1]
			for nk := nj - 1; nk > ni; nk-- {
				newstrides[nk-1] = newstrides[nk] * newdims[nk]
			}
		}
		ni = nj
		nj++
		oi = oj
		oj++
	}

	/*
	 * Set strides corresponding to trailing 1s of the new shape.
	 */
	var last_stride npy_intp
	if ni >= 1 {
		last_stride = newstrides[ni-1]
	} else {
		last_stride = PyArray_ITEMSIZE(self)
	}
	if is_f_order {
		last_stride *= newdims[ni-1]
	}
	for nk := ni; nk < newnd; nk++ {
		newstrides[nk] = last_stride
	}
	return true
}

func raise_reshape_size_mismatch(ts *vm.ThreadState, newshape *PyArray_Dims, arr *PyArrayObject) {
	tmp := convert_shape_to_string(newshape.Len, newshape.Ptr, "")
	vm.PyErr_Format(ts, vm.PyExc_ValueError, "cannot reshape array of size %zd into shape %S", PyArray_SIZE(arr), tmp)
}

func _fix_unknown_dimension(ts *vm.ThreadState, newshape *PyArray_Dims, arr *PyArrayObject) int {
	s_original := PyArray_SIZE(arr)
	dimensions := newshape.Ptr
	n := newshape.Len
	s_known := npy_intp(1)
	i_unknown := -1

	for i := 0; i < n; i++ {
		if dimensions[i] < 0 {
			if i_unknown == -1 {
				i_unknown = i
			} else {
				vm.PyErr_SetString(ts, vm.PyExc_ValueError, "can only specify one unknown dimension")
				return -1
			}
		} else if npy_mul_sizes_with_overflow(&s_known, s_known, dimensions[i]) {
			raise_reshape_size_mismatch(ts, newshape, arr)
			return -1
		}
	}

	if i_unknown >= 0 {
		if s_known == 0 || s_original%s_known != 0 {
			raise_reshape_size_mismatch(ts, newshape, arr)
			return -1
		}
		dimensions[i_unknown] = s_original / s_known
	} else {
		if s_original != s_known {
			raise_reshape_size_mismatch(ts, newshape, arr)
			return -1
		}
	}
	return 0
}

/* conversion_utils.c */

func dimension_from_scalar(ts *vm.ThreadState, ob vm.Value) npy_intp {
	value := PyArray_PyIntAsIntp(ts, ob)
	if error_converting(ts, int64(value)) {
		if vm.PyErr_ExceptionMatches(ts, vm.PyExc_OverflowError) {
			vm.PyErr_SetString(ts, vm.PyExc_ValueError, "Maximum allowed dimension exceeded")
		}
		return -1
	}
	return value
}

// PyArray_IntpConverter converts a shape (a sequence of integers or an
// integer).
func PyArray_IntpConverter(ts *vm.ThreadState, obj vm.Value, seq *PyArray_Dims) int {
	seq.Ptr = nil
	seq.Len = 0

	if vm.Is(obj, vm.Py_None) {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError, "Use () not None as shape arguments")
		return NPY_FAIL
	}

	seq_obj := vm.NULL
	/*
	 * If obj is a scalar we skip all the useless computations and jump to
	 * dimension_from_scalar as soon as possible.
	 */
	if !vm.PyLong_CheckExact(obj) && vm.PySequence_Check(obj) {
		seq_obj = vm.PySequence_Fast(ts, obj, "expected a sequence of integers or a single integer.")
		if seq_obj.IsNULL() {
			/* continue attempting to parse as a single integer. */
			vm.PyErr_Clear(ts)
		}
	}

	if seq_obj.IsNULL() {
		/*
		 * obj *might* be a scalar (if dimension_from_scalar does not fail, at
		 * the moment no check have been performed to verify this hypothesis).
		 */
		seq.Ptr = npy_alloc_cache_dim(1)
		seq.Len = 1
		seq.Ptr[0] = dimension_from_scalar(ts, obj)
		if error_converting(ts, int64(seq.Ptr[0])) {
			/*
			 * If the error occurred is a type error (cannot convert the
			 * value to an integer) communicate that we expected a sequence
			 * or an integer from the user.
			 */
			if vm.PyErr_ExceptionMatches(ts, vm.PyExc_TypeError) {
				vm.PyErr_Format(ts, vm.PyExc_TypeError,
					"expected a sequence of integers or a single integer, got '%.100R'", obj)
			}
			seq.Ptr = nil
			return NPY_FAIL
		}
		return NPY_SUCCEED
	}
	/*
	 * `obj` is a sequence converted to the `PySequence_Fast` in `seq_obj`
	 */
	items := vm.PySequence_Fast_ITEMS(seq_obj)
	length := len(items)
	if length > NPY_MAXDIMS {
		vm.PyErr_Format(ts, vm.PyExc_ValueError,
			"maximum supported dimension for an ndarray is currently %d, found %d", NPY_MAXDIMS, length)
		return NPY_FAIL
	}
	seq.Ptr = npy_alloc_cache_dim(length)
	seq.Len = length
	for i := 0; i < length; i++ {
		seq.Ptr[i] = dimension_from_scalar(ts, items[i])
		if error_converting(ts, int64(seq.Ptr[i])) {
			seq.Ptr = nil
			return NPY_FAIL
		}
	}
	return NPY_SUCCEED
}

// string_converter_helper converts a str (or bytes) argument with
// str_func.
func string_converter_helper(ts *vm.ThreadState, object vm.Value, str_func func(string) bool, name, message string) int {
	/* allow bytes for compatibility */
	var str_object vm.Value
	if vm.PyBytes_Check(object) {
		str_object = vm.PyUnicode_FromEncodedObject(ts, object, vm.CString{}, vm.CString{})
		if str_object.IsNULL() {
			vm.PyErr_Format(ts, vm.PyExc_ValueError, "%s %s (got %R)", name, message, object)
			return NPY_FAIL
		}
	} else if vm.PyUnicode_Check(object) {
		str_object = object
	} else {
		vm.PyErr_Format(ts, vm.PyExc_TypeError, "%s must be str, not %s", name, vm.Py_TYPE(object).TpName)
		return NPY_FAIL
	}

	if !str_func(vm.PyUnicode_AsUTF8(vm.ObjectOf[vm.StrObject](str_object))) {
		/* str_func returns -1 without an exception if the value is wrong */
		if vm.PyErr_Occurred(ts) == nil {
			vm.PyErr_Format(ts, vm.PyExc_ValueError, "%s %s (got %R)", name, message, object)
		}
		return NPY_FAIL
	}
	return NPY_SUCCEED
}

// PyArray_OrderConverter converts an order argument ('C', 'F', 'A', 'K').
func PyArray_OrderConverter(ts *vm.ThreadState, object vm.Value, val *NPY_ORDER) int {
	/* Leave the desired default from the caller for Py_None */
	if vm.Is(object, vm.Py_None) {
		return NPY_SUCCEED
	}
	return string_converter_helper(ts, object, func(str string) bool {
		if len(str) != 1 {
			return false
		}
		switch str[0] {
		case 'C', 'c':
			*val = NPY_CORDER
		case 'F', 'f':
			*val = NPY_FORTRANORDER
		case 'A', 'a':
			*val = NPY_ANYORDER
		case 'K', 'k':
			*val = NPY_KEEPORDER
		default:
			return false
		}
		return true
	}, "order", "must be one of 'C', 'F', 'A', or 'K'")
}

/* methods.c */

func array_tolist(ts *vm.ThreadState, self vm.Value) vm.Value {
	return PyArray_ToList(ts, asArray(self))
}

func array_toscalar(ts *vm.ThreadState, selfv vm.Value, args *vm.TupleObject) vm.Value {
	self := asArray(selfv)
	var multi_index [NPY_MAXDIMS]npy_intp
	items := args.ObItem
	n := len(items)
	ndim := PyArray_NDIM(self)

	/* If there is a tuple as a single argument, treat it as the argument */
	if n == 1 && vm.PyTuple_Check(items[0]) {
		items = vm.ObjectOf[vm.TupleObject](items[0]).ObItem
		n = len(items)
	}

	if n == 0 {
		if PyArray_SIZE(self) == 1 {
			for idim := 0; idim < ndim; idim++ {
				multi_index[idim] = 0
			}
		} else {
			vm.PyErr_SetString(ts, vm.PyExc_ValueError, "can only convert an array of size 1 to a Python scalar")
			return vm.NULL
		}
	} else if n == 1 && ndim != 1 {
		/* Special case of C-order flat indexing... :| */
		shape := PyArray_SHAPE(self)
		size := PyArray_SIZE(self)

		value := PyArray_PyIntAsIntp(ts, items[0])
		if error_converting(ts, int64(value)) {
			return vm.NULL
		}

		if check_and_adjust_index(ts, &value, size, -1) < 0 {
			return vm.NULL
		}

		/* Convert the flat index into a multi-index */
		for idim := ndim - 1; idim >= 0; idim-- {
			multi_index[idim] = value % shape[idim]
			value /= shape[idim]
		}
	} else if n == ndim {
		/* A multi-index tuple */
		for idim := 0; idim < ndim; idim++ {
			value := PyArray_PyIntAsIntp(ts, items[idim])
			if error_converting(ts, int64(value)) {
				return vm.NULL
			}
			multi_index[idim] = value
		}
	} else {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError, "incorrect number of indices for array")
		return vm.NULL
	}

	return PyArray_MultiIndexGetItem(ts, self, multi_index[:ndim])
}

// PyArray_MultiIndexGetItem returns the item at multi_index as a Python
// object (item_selection.c).
func PyArray_MultiIndexGetItem(ts *vm.ThreadState, self *PyArrayObject, multi_index []npy_intp) vm.Value {
	ndim := PyArray_NDIM(self)
	data := PyArray_BYTES(self)
	shape := PyArray_SHAPE(self)
	strides := PyArray_STRIDES(self)

	/* Get the data pointer */
	for idim := 0; idim < ndim; idim++ {
		shapevalue := shape[idim]
		ind := multi_index[idim]

		if check_and_adjust_index(ts, &ind, shapevalue, idim) < 0 {
			return vm.NULL
		}
		data = data.add(ind * strides[idim])
	}

	return PyArray_GETITEM(ts, self, data)
}

func array_copy(ts *vm.ThreadState, self vm.Value, args *vm.TupleObject, kwds *vm.DictObject) vm.Value {
	order := NPY_CORDER
	var orderObj vm.Value
	if !vm.PyArg_ParseTupleAndKeywords(ts, args, kwds, "|O:copy", []string{"order"}, &orderObj) {
		return vm.NULL
	}
	if !orderObj.IsNULL() && PyArray_OrderConverter(ts, orderObj, &order) == NPY_FAIL {
		return vm.NULL
	}
	return PyArray_NewCopy(ts, asArray(self), order)
}

func array_reshape(ts *vm.ThreadState, selfv vm.Value, args *vm.TupleObject, kwds *vm.DictObject) vm.Value {
	self := asArray(selfv)
	var newshape PyArray_Dims
	order := NPY_CORDER
	copyMode := NPY_COPY_IF_NEEDED
	n := len(args.ObItem)

	if kwds != nil {
		var orderObj, copyObj vm.Value
		empty := vm.ObjectOf[vm.TupleObject](vm.PyTuple_Pack())
		if !vm.PyArg_ParseTupleAndKeywords(ts, empty, kwds, "|$OO:reshape", []string{"order", "copy"}, &orderObj, &copyObj) {
			return vm.NULL
		}
		if !orderObj.IsNULL() && PyArray_OrderConverter(ts, orderObj, &order) == NPY_FAIL {
			return vm.NULL
		}
		if !copyObj.IsNULL() {
			return notTranslatedValue(ts, "PyArray_CopyConverter")
		}
	}

	if n <= 1 {
		if n != 0 && vm.Is(args.ObItem[0], vm.Py_None) {
			return PyArray_View(ts, self, nil, nil)
		}
		if n == 0 {
			return vm.PyErr_Format(ts, vm.PyExc_TypeError, "reshape() takes exactly 1 argument (0 given)")
		}
		if PyArray_IntpConverter(ts, args.ObItem[0], &newshape) == NPY_FAIL {
			return vm.NULL
		}
	} else {
		if PyArray_IntpConverter(ts, vm.ValueOf(args), &newshape) == NPY_FAIL {
			if vm.PyErr_Occurred(ts) == nil {
				vm.PyErr_SetString(ts, vm.PyExc_TypeError, "invalid shape")
			}
			return vm.NULL
		}
	}
	return _reshape_with_copy_arg(ts, self, &newshape, order, copyMode)
}

func array_transpose(ts *vm.ThreadState, selfv vm.Value, args *vm.TupleObject) vm.Value {
	self := asArray(selfv)
	shape := vm.Py_None
	n := len(args.ObItem)
	var permute PyArray_Dims

	if n > 1 {
		shape = vm.ValueOf(args)
	} else if n == 1 {
		shape = args.ObItem[0]
	}

	if vm.Is(shape, vm.Py_None) {
		return PyArray_Transpose(ts, self, nil)
	}
	if PyArray_IntpConverter(ts, shape, &permute) == NPY_FAIL {
		return vm.NULL
	}
	return PyArray_Transpose(ts, self, &permute)
}

func array_astype(ts *vm.ThreadState, selfv vm.Value, args *vm.TupleObject, kwds *vm.DictObject) vm.Value {
	self := asArray(selfv)
	var dtypeObj, orderObj, castingObj, subokObj, copyObj vm.Value
	if !vm.PyArg_ParseTupleAndKeywords(ts, args, kwds, "O|OOOO:astype",
		[]string{"dtype", "order", "casting", "subok", "copy"}, &dtypeObj, &orderObj, &castingObj, &subokObj, &copyObj) {
		return vm.NULL
	}
	if !orderObj.IsNULL() || !castingObj.IsNULL() || !subokObj.IsNULL() || !copyObj.IsNULL() {
		return notTranslatedValue(ts, "array_astype (order, casting, subok and copy)")
	}
	var dtype *PyArray_Descr
	if PyArray_DescrConverter(ts, dtypeObj, &dtype) == NPY_FAIL {
		return vm.NULL
	}
	eq := PyArray_EquivTypes(ts, dtype, PyArray_DESCR(self))
	if eq < 0 {
		return vm.NULL
	}
	if eq == 0 {
		return notTranslatedValue(ts, "array_astype (casts)")
	}
	/* forcecopy=1 (the default copy=True) */
	retv := PyArray_NewLikeArray(ts, self, NPY_KEEPORDER, dtype, true)
	if retv.IsNULL() {
		return vm.NULL
	}
	if PyArray_CopyInto(ts, asArray(retv), self) < 0 {
		return vm.NULL
	}
	return retv
}

func array_repr(ts *vm.ThreadState, self vm.Value) vm.Value {
	return notTranslatedValue(ts, "array_repr (numpy._core.arrayprint)")
}

func array_new(ts *vm.ThreadState, subtype *vm.TypeObject, args *vm.TupleObject, kwds *vm.DictObject) vm.Value {
	return notTranslatedValue(ts, "array_new")
}

var array_slots = vm.TypeSlots{
	PyNumberMethods: vm.PyNumberMethods{
		NbAdd:               array_add,
		NbSubtract:          array_subtract,
		NbMultiply:          array_multiply,
		NbTrueDivide:        array_true_divide,
		NbInplaceAdd:        array_inplace_add,
		NbInplaceSubtract:   array_inplace_subtract,
		NbInplaceMultiply:   array_inplace_multiply,
		NbInplaceTrueDivide: array_inplace_true_divide,

		NbRemainder:             array_remainder,
		NbDivmod:                array_divmod,
		NbPower:                 array_power,
		NbNegative:              array_negative,
		NbPositive:              array_positive,
		NbAbsolute:              array_absolute,
		NbBool:                  _array_nonzero,
		NbInvert:                array_invert,
		NbLshift:                array_left_shift,
		NbRshift:                array_right_shift,
		NbAnd:                   array_bitwise_and,
		NbXor:                   array_bitwise_xor,
		NbOr:                    array_bitwise_or,
		NbInt:                   array_int,
		NbFloat:                 array_float,
		NbInplaceRemainder:      array_inplace_remainder,
		NbInplacePower:          array_inplace_power,
		NbInplaceLshift:         array_inplace_left_shift,
		NbInplaceRshift:         array_inplace_right_shift,
		NbInplaceAnd:            array_inplace_bitwise_and,
		NbInplaceXor:            array_inplace_bitwise_xor,
		NbInplaceOr:             array_inplace_bitwise_or,
		NbFloorDivide:           array_floor_divide,
		NbInplaceFloorDivide:    array_inplace_floor_divide,
		NbIndex:                 array_index,
		NbMatrixMultiply:        array_matrix_multiply,
		NbInplaceMatrixMultiply: array_inplace_matrix_multiply,
	},
	PySequenceMethods: vm.PySequenceMethods{
		SqLength:   array_length,
		SqConcat:   array_concat, /* sq_concat for operator.concat */
		SqItem:     array_item,
		SqAssItem:  array_assign_item,
		SqContains: array_contains,
	},
	PyMappingMethods: vm.PyMappingMethods{
		MpLength:       array_length,
		MpSubscript:    array_subscript,
		MpAssSubscript: array_assign_subscript,
	},
}

// initArrayType fills in numpy.ndarray.
func initArrayType() {
	PyArray_Type = vm.TypeObject{
		TpName:        "numpy.ndarray",
		TpBasicsize:   arrayObjectSize,
		TpRepr:        array_repr,
		TpStr:         array_repr,
		TpHash:        vm.PyObject_HashNotImplemented,
		TpFlags:       vm.Py_TPFLAGS_DEFAULT | vm.Py_TPFLAGS_BASETYPE | vm.Py_TPFLAGS_SEQUENCE,
		TpRichcompare: array_richcompare,
		TypeSlots:     &array_slots,
		TpMethods: []vm.PyMethodDef{
			{MlName: "tolist", MlMeth: vm.MethNoargs(array_tolist), MlFlags: vm.METH_NOARGS},
			{MlName: "item", MlMeth: vm.MethVarargs(array_toscalar), MlFlags: vm.METH_VARARGS},
			{MlName: "copy", MlMeth: vm.MethVarargsKw(array_copy), MlFlags: vm.METH_VARARGS | vm.METH_KEYWORDS},
			{MlName: "__array_ufunc__", MlMeth: vm.MethVarargsKw(array_ufunc), MlFlags: vm.METH_VARARGS | vm.METH_KEYWORDS},
			{MlName: "reshape", MlMeth: vm.MethVarargsKw(array_reshape), MlFlags: vm.METH_VARARGS | vm.METH_KEYWORDS},
			{MlName: "transpose", MlMeth: vm.MethVarargs(array_transpose), MlFlags: vm.METH_VARARGS},
			{MlName: "astype", MlMeth: vm.MethVarargsKw(array_astype), MlFlags: vm.METH_VARARGS | vm.METH_KEYWORDS},
			{MlName: "view", MlMeth: vm.MethFastcallKw(array_view), MlFlags: vm.METH_FASTCALL | vm.METH_KEYWORDS},
			{MlName: "setflags", MlMeth: vm.MethVarargsKw(array_setflags), MlFlags: vm.METH_VARARGS | vm.METH_KEYWORDS},
			{MlName: "__array_finalize__", MlMeth: vm.MethO(array_finalizearray), MlFlags: vm.METH_O},
			{MlName: "__array_wrap__", MlMeth: vm.MethVarargs(array_wraparray), MlFlags: vm.METH_VARARGS},
			{MlName: "ravel", MlMeth: vm.MethFastcallKw(array_ravel), MlFlags: vm.METH_FASTCALL | vm.METH_KEYWORDS},
			{MlName: "flatten", MlMeth: vm.MethFastcallKw(array_flatten), MlFlags: vm.METH_FASTCALL | vm.METH_KEYWORDS},
			{MlName: "fill", MlMeth: vm.MethVarargs(array_fill), MlFlags: vm.METH_VARARGS},
			{MlName: "squeeze", MlMeth: vm.MethFastcallKw(array_squeeze), MlFlags: vm.METH_FASTCALL | vm.METH_KEYWORDS},
			{MlName: "swapaxes", MlMeth: vm.MethVarargs(array_swapaxes), MlFlags: vm.METH_VARARGS},
			{MlName: "__array__", MlMeth: vm.MethVarargsKw(array_getarray), MlFlags: vm.METH_VARARGS | vm.METH_KEYWORDS},
			{MlName: "__copy__", MlMeth: vm.MethVarargs(array_copy_keeporder), MlFlags: vm.METH_VARARGS},
			{MlName: "__deepcopy__", MlMeth: vm.MethVarargs(array_deepcopy), MlFlags: vm.METH_VARARGS},
		},
		TpGetset: []vm.PyGetSetDef{
			{Name: "ndim", Get: array_ndim_get},
			{Name: "flags", Get: array_flags_get},
			{Name: "shape", Get: array_shape_get},
			{Name: "strides", Get: array_strides_get},
			{Name: "size", Get: array_size_get},
			{Name: "itemsize", Get: array_itemsize_get},
			{Name: "nbytes", Get: array_nbytes_get},
			{Name: "base", Get: array_base_get},
			{Name: "dtype", Get: array_descr_get},
			{Name: "T", Get: array_transpose_get},
		},
		TpNew: array_new,
	}
	vm.SetLayout(&PyArray_Type, vm.LayoutOfWeak[PyArrayObject](0, func(a *PyArrayObject) **vm.WeakrefList { return &a.weakreflist }))
	vm.RegisterStaticType(&PyArray_Type)
}

// arrayObjectSize is sizeof(PyArrayObject_fields) on 64-bit builds
// (ndarray.__basicsize__ of the oracle).
const arrayObjectSize = 96

func casting_parser_full(str string, casting *NPY_CASTING, can_use_same_value bool) bool {
	if len(str) < 2 {
		return false
	}
	var c byte
	if len(str) > 2 {
		c = str[2]
	}
	switch c {
	case 0:
		if str == "no" {
			*casting = NPY_NO_CASTING
			return true
		}
	case 'u':
		if str == "equiv" {
			*casting = NPY_EQUIV_CASTING
			return true
		}
	case 'f':
		if str == "safe" {
			*casting = NPY_SAFE_CASTING
			return true
		}
	case 'm':
		if str == "same_kind" {
			*casting = NPY_SAME_KIND_CASTING
			return true
		}
		if can_use_same_value && str == "same_value" {
			*casting = NPY_SAME_VALUE_CASTING
			return true
		}
	case 's':
		if str == "unsafe" {
			*casting = NPY_UNSAFE_CASTING
			return true
		}
	}
	return false
}

// PyArray_CastingConverter converts any Python object, obj, to an
// NPY_CASTING enum (conversion_utils.c).
func PyArray_CastingConverter(ts *vm.ThreadState, obj vm.Value, casting *NPY_CASTING) int {
	return string_converter_helper(ts, obj, func(str string) bool {
		return casting_parser_full(str, casting, false)
	}, "casting", "must be one of 'no', 'equiv', 'safe', "+
		"'same_kind', 'unsafe'")
}

// NPY_ARRAY_WARN_ON_WRITE is a private array flag (arrayobject.h).
const NPY_ARRAY_WARN_ON_WRITE = 1 << 31

/*NUMPY_API
 *
 * Precondition: 'arr' is a copy of 'base' (though possibly with different
 * strides, ordering, etc.). This function sets the WRITEBACKIFCOPY flag and the
 * ->base pointer on 'arr', call PyArray_ResolveWritebackIfCopy to copy any
 * changes back to 'base' before deallocating the array.
 *
 * Steals a reference to 'base'.
 *
 * Returns 0 on success, -1 on failure.
 */
func PyArray_SetWritebackIfCopyBase(ts *vm.ThreadState, arr, base *PyArrayObject) int {
	if base == nil {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError,
			"Cannot WRITEBACKIFCOPY to NULL array")
		return -1
	}
	if !PyArray_BASE(arr).IsNULL() {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError,
			"Cannot set array with existing base to WRITEBACKIFCOPY")
		return -1
	}
	if PyArray_FailUnlessWriteable(ts, base, "WRITEBACKIFCOPY base") < 0 {
		return -1
	}

	/*
	 * Any writes to 'arr' will magically turn into writes to 'base', so we
	 * should warn if necessary.
	 */
	if PyArray_FLAGS(base)&NPY_ARRAY_WARN_ON_WRITE != 0 {
		PyArray_ENABLEFLAGS(arr, NPY_ARRAY_WARN_ON_WRITE)
	}

	/*
	 * Unlike PyArray_SetBaseObject, we do not compress the chain of base
	 * references.
	 */
	arr.Base = arrayValue(base)
	PyArray_ENABLEFLAGS(arr, NPY_ARRAY_WRITEBACKIFCOPY)
	PyArray_CLEARFLAGS(base, NPY_ARRAY_WRITEABLE)

	return 0
}

/*NUMPY_API
 *
 * If WRITEBACKIFCOPY and self has data, reset the base WRITEABLE flag,
 * copy the local data to base, release the local data, and set flags
 * appropriately. Return 0 if not relevant, 1 if success, < 0 on failure
 */
func PyArray_ResolveWritebackIfCopy(ts *vm.ThreadState, self *PyArrayObject) int {
	if self != nil && !self.Base.IsNULL() {
		if self.Flags&NPY_ARRAY_WRITEBACKIFCOPY != 0 {
			/*
			 * WRITEBACKIFCOPY means that fa->base's data
			 * should be updated with the contents
			 * of self.
			 * fa->base->flags is not WRITEABLE to protect the relationship
			 * unlock it.
			 */
			base := asArray(self.Base)
			PyArray_ENABLEFLAGS(base, NPY_ARRAY_WRITEABLE)
			PyArray_CLEARFLAGS(self, NPY_ARRAY_WRITEBACKIFCOPY)
			retval := PyArray_CopyAnyInto(ts, base, self)
			self.Base = vm.NULL
			if retval < 0 {
				/* this should never happen, how did the two copies of data
				 * get out of sync?
				 */
				return retval
			}
			return 1
		}
	}
	return 0
}

/*NUMPY_API
 *
 * If WRITEBACKIFCOPY and self has data, reset the base WRITEABLE flag,
 * and release the reference to the base, without copying the data back.
 */
func PyArray_DiscardWritebackIfCopy(arr *PyArrayObject) {
	if arr != nil && !arr.Base.IsNULL() {
		if arr.Flags&NPY_ARRAY_WRITEBACKIFCOPY != 0 {
			PyArray_ENABLEFLAGS(asArray(arr.Base), NPY_ARRAY_WRITEABLE)
			arr.Base = vm.NULL
			PyArray_CLEARFLAGS(arr, NPY_ARRAY_WRITEBACKIFCOPY)
		}
	}
}
