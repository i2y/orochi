// Translates numpy/_core/src/multiarray/sequence.c of NumPy 2.5.5: the
// sequence protocol of ndarray (array_length, array_item and
// array_assign_item are shared with the mapping protocol, in mapping.go),
// and what array_contains needs: PyArray_Any and PyArray_All
// (calculation.c), PyArray_GenericReduceFunction (number.c),
// PyArray_CheckAxis, PyArray_EnsureArray and PyArray_EnsureAnyArray
// (ctors.c), PyArray_Ravel and PyArray_Flatten (shape.c).

package core

import "github.com/i2y/orochi/internal/vm"

// array_contains is sq_contains: equivalent to (self == el).any().
func array_contains(ts *vm.ThreadState, selfv, el vm.Value) int {
	res := PyArray_EnsureAnyArray(ts, vm.PyObject_RichCompare(ts, selfv, el, vm.Py_EQ))
	if res.IsNULL() {
		return -1
	}
	any := PyArray_Any(ts, asArray(res), NPY_RAVEL_AXIS, nil)
	if any.IsNULL() {
		return -1
	}
	return vm.PyObject_IsTrue(ts, any)
}

// array_concat raises a TypeError, when trying to concat NDArrays.
func array_concat(ts *vm.ThreadState, self, other vm.Value) vm.Value {
	vm.PyErr_SetString(ts, vm.PyExc_TypeError,
		"Concatenation operation is not implemented for NumPy arrays, "+
			"use np.concatenate() instead. Please do not rely on this error; "+
			"it may not be given on all Python implementations.")
	return vm.NULL
}

// PyArray_Any is logical_or.reduce along axis.
func PyArray_Any(ts *vm.ThreadState, self *PyArrayObject, axis int, out *PyArrayObject) vm.Value {
	arr := PyArray_CheckAxis(ts, self, &axis, 0)
	if arr.IsNULL() {
		return vm.NULL
	}
	return PyArray_GenericReduceFunction(ts, asArray(arr),
		n_ops(ts).logical_or, axis, NPY_BOOL, out)
}

// PyArray_All is logical_and.reduce along axis.
func PyArray_All(ts *vm.ThreadState, self *PyArrayObject, axis int, out *PyArrayObject) vm.Value {
	arr := PyArray_CheckAxis(ts, self, &axis, 0)
	if arr.IsNULL() {
		return vm.NULL
	}
	return PyArray_GenericReduceFunction(ts, asArray(arr),
		n_ops(ts).logical_and, axis, NPY_BOOL, out)
}

// _get_keywords builds the keywords dtype= and out= of the generic
// reduce functions (number.c).
func _get_keywords(ts *vm.ThreadState, rtype int, out *PyArrayObject) vm.Value {
	var kwds vm.Value
	if rtype != NPY_NOTYPE || out != nil {
		kwds = vm.PyDict_New()
		if rtype != NPY_NOTYPE {
			descr := PyArray_DescrFromType(ts, rtype)
			if descr != nil {
				vm.PyDict_SetItemString(ts, kwds, "dtype", vm.ValueOf(descr))
			}
		}
		if out != nil {
			vm.PyDict_SetItemString(ts, kwds, "out", arrayValue(out))
		}
	}
	return kwds
}

// PyArray_GenericReduceFunction calls op.reduce(m1, axis, dtype=rtype,
// out=out) (number.c).
func PyArray_GenericReduceFunction(ts *vm.ThreadState, m1 *PyArrayObject, op vm.Value, axis int,
	rtype int, out *PyArrayObject) vm.Value {
	args := vm.PyTuple_Pack(arrayValue(m1), vm.PyLong_FromLong(int64(axis)))
	kwds := _get_keywords(ts, rtype, out)
	meth := vm.PyObject_GetAttrString(ts, op, "reduce")
	var ret vm.Value
	if !meth.IsNULL() && vm.PyCallable_Check(meth) {
		var kw *vm.DictObject
		if !kwds.IsNULL() {
			kw = vm.ObjectOf[vm.DictObject](kwds)
		}
		ret = vm.PyObject_Call(ts, meth, vm.ObjectOf[vm.TupleObject](args), kw)
	}
	return ret
}

// PyArray_CheckAxis checks the axis argument of a function: a ravelled
// array for NPY_RAVEL_AXIS (or a 0-d array), with *axis adjusted
// (ctors.c).
func PyArray_CheckAxis(ts *vm.ThreadState, arr *PyArrayObject, axis *int, flags int) vm.Value {
	var temp1, temp2 vm.Value
	n := PyArray_NDIM(arr)

	if *axis == NPY_RAVEL_AXIS || n == 0 {
		if n != 1 {
			temp1 = PyArray_Ravel(ts, arr, NPY_CORDER)
			if temp1.IsNULL() {
				*axis = 0
				return vm.NULL
			}
			if *axis == NPY_RAVEL_AXIS {
				*axis = PyArray_NDIM(asArray(temp1)) - 1
			}
		} else {
			temp1 = arrayValue(arr)
			*axis = 0
		}
		if flags == 0 && *axis == 0 {
			return temp1
		}
	} else {
		temp1 = arrayValue(arr)
	}
	if flags != 0 {
		// PyArray_CheckFromAny with no descr
		temp2 = PyArray_CheckFromAny_int(ts, temp1, nil, nil, 0, 0, flags, vm.NULL)
		if temp2.IsNULL() {
			return vm.NULL
		}
	} else {
		temp2 = temp1
	}
	n = PyArray_NDIM(asArray(temp2))
	if check_and_adjust_axis(ts, axis, n) < 0 {
		return vm.NULL
	}
	return temp2
}

// PyArray_EnsureArray returns op as an exact ndarray (ctors.c).
func PyArray_EnsureArray(ts *vm.ThreadState, op vm.Value) vm.Value {
	if op.IsNULL() || PyArray_CheckExact(op) {
		return op
	} else if PyArray_Check(op) {
		return PyArray_View(ts, asArray(op), nil, &PyArray_Type)
	} else if PyArray_IsScalar(op, &PyGenericArrType_Type) {
		return PyArray_FromScalar(ts, op, nil)
	}
	return PyArray_FromAny(ts, op, nil, 0, 0, NPY_ARRAY_ENSUREARRAY, vm.NULL)
}

// PyArray_EnsureAnyArray returns op if it is an ndarray (or a subclass),
// else PyArray_EnsureArray(op) (ctors.c).
func PyArray_EnsureAnyArray(ts *vm.ThreadState, op vm.Value) vm.Value {
	if !op.IsNULL() && PyArray_Check(op) {
		return op
	}
	return PyArray_EnsureArray(ts, op)
}

// PyArray_Ravel returns a contiguous 1-d view of arr if it can, else a
// flattened copy (shape.c).
func PyArray_Ravel(ts *vm.ThreadState, arr *PyArrayObject, order NPY_ORDER) vm.Value {
	val := []npy_intp{-1}
	newdim := PyArray_Dims{Ptr: val, Len: 1}

	if order == NPY_KEEPORDER {
		/* This handles some corner cases, such as 0-d arrays as well */
		if PyArray_IS_C_CONTIGUOUS(arr) {
			order = NPY_CORDER
		} else if PyArray_IS_F_CONTIGUOUS(arr) {
			order = NPY_FORTRANORDER
		}
	} else if order == NPY_ANYORDER {
		if PyArray_ISFORTRAN(arr) {
			order = NPY_FORTRANORDER
		} else {
			order = NPY_CORDER
		}
	}

	if order == NPY_CORDER && PyArray_IS_C_CONTIGUOUS(arr) {
		return PyArray_Newshape(ts, arr, &newdim, NPY_CORDER)
	} else if order == NPY_FORTRANORDER && PyArray_IS_F_CONTIGUOUS(arr) {
		return PyArray_Newshape(ts, arr, &newdim, NPY_FORTRANORDER)
	} else if order == NPY_KEEPORDER {
		/* For KEEPORDER, check if we can make a flattened view */
		var strideperm [NPY_MAXDIMS]npy_stride_sort_item
		ndim := PyArray_NDIM(arr)

		PyArray_CreateSortedStridePerm(PyArray_NDIM(arr),
			PyArray_STRIDES(arr), strideperm[:])

		/* The output array must be contiguous, so the first stride is fixed */
		stride := PyArray_ITEMSIZE(arr)

		i := ndim - 1
		for ; i >= 0; i-- {
			if PyArray_DIM(arr, int(strideperm[i].perm)) == 1 {
				/* A size one dimension does not matter */
				continue
			}
			if strideperm[i].stride != stride {
				break
			}
			stride *= PyArray_DIM(arr, int(strideperm[i].perm))
		}

		/* If all the strides matched a contiguous layout, return a view */
		if i < 0 {
			stride = PyArray_ITEMSIZE(arr)
			val[0] = PyArray_SIZE(arr)

			return PyArray_NewFromDescrAndBase(ts,
				vm.Py_TYPE(arrayValue(arr)), PyArray_DESCR(arr),
				1, val, []npy_intp{stride}, PyArray_BYTES(arr),
				PyArray_FLAGS(arr), arrayValue(arr), arrayValue(arr))
		}
	}

	return PyArray_Flatten(ts, arr, order)
}

// PyArray_Flatten returns a flattened copy of a (shape.c).
func PyArray_Flatten(ts *vm.ThreadState, a *PyArrayObject, order NPY_ORDER) vm.Value {
	if order == NPY_ANYORDER {
		if PyArray_ISFORTRAN(a) {
			order = NPY_FORTRANORDER
		} else {
			order = NPY_CORDER
		}
	}

	size := PyArray_SIZE(a)
	ret := PyArray_NewFromDescr(ts, vm.Py_TYPE(arrayValue(a)),
		PyArray_DESCR(a),
		1, []npy_intp{size},
		nil,
		dataptr{},
		0, arrayValue(a))
	if ret.IsNULL() {
		return vm.NULL
	}

	if PyArray_CopyAsFlat(ts, asArray(ret), a, order) < 0 {
		return vm.NULL
	}
	return ret
}
