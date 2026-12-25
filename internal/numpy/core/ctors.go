// Translates numpy/_core/src/multiarray/ctors.c of NumPy 2.5.5 (with
// PyArray_UpdateFlags of flagsobject.c and the alignment checks of
// common.h): the creation of arrays (PyArray_NewFromDescr_int and its
// wrappers), the conversion of Python objects to arrays
// (PyArray_FromAny_int, PyArray_FromArray, PyArray_AssignFromCache),
// np.empty and np.zeros, and the copy of an array of the same dtype.
//
// orochi: how this differs from NumPy:
//   - Subarray dtypes and copies that cast between dtypes are not
//     translated yet.
//   - PyArray_CopyInto copies between arrays of equivalent dtypes with the
//     dtype's copyswapn; C goes through the dtype transfer functions, which
//     are not translated yet (other dtypes raise "not translated yet").

package core

import (
	"github.com/i2y/orochi/internal/numpy/fpstatus"
	"github.com/i2y/orochi/internal/vm"
)

// _array_fill_strides fills in the strides of a new array and sets its
// contiguity flags.
func _array_fill_strides(strides, dims []npy_intp, nd int, itemsize npy_intp, inflag int, objflags *int) {
	not_cf_contig := false
	nod := false /* A dim != 1 was found */

	/* Check if new array is both F- and C-contiguous */
	for i := 0; i < nd; i++ {
		if dims[i] != 1 {
			if nod {
				not_cf_contig = true
				break
			}
			nod = true
		}
	}

	/* Only make Fortran strides if not contiguous as well */
	if inflag&(NPY_ARRAY_F_CONTIGUOUS|NPY_ARRAY_C_CONTIGUOUS) == NPY_ARRAY_F_CONTIGUOUS {
		for i := 0; i < nd; i++ {
			strides[i] = itemsize
			if dims[i] != 0 {
				itemsize *= dims[i]
			} else {
				not_cf_contig = false
			}
		}
		if not_cf_contig {
			*objflags = (*objflags | NPY_ARRAY_F_CONTIGUOUS) &^ NPY_ARRAY_C_CONTIGUOUS
		} else {
			*objflags |= NPY_ARRAY_F_CONTIGUOUS | NPY_ARRAY_C_CONTIGUOUS
		}
	} else {
		for i := nd - 1; i >= 0; i-- {
			strides[i] = itemsize
			if dims[i] != 0 {
				itemsize *= dims[i]
			} else {
				not_cf_contig = false
			}
		}
		if not_cf_contig {
			*objflags = (*objflags | NPY_ARRAY_C_CONTIGUOUS) &^ NPY_ARRAY_F_CONTIGUOUS
		} else {
			*objflags |= NPY_ARRAY_C_CONTIGUOUS | NPY_ARRAY_F_CONTIGUOUS
		}
	}
}

// PyArray_UpdateFlags updates the flags of flagmask of ret (flagsobject.c).
func PyArray_UpdateFlags(ret *PyArrayObject, flagmask int) {
	/* Always update both, as its not trivial to guess one from the other */
	if flagmask&(NPY_ARRAY_F_CONTIGUOUS|NPY_ARRAY_C_CONTIGUOUS) != 0 {
		_UpdateContiguousFlags(ret)
	}
	if flagmask&NPY_ARRAY_ALIGNED != 0 {
		if IsAligned(ret) {
			PyArray_ENABLEFLAGS(ret, NPY_ARRAY_ALIGNED)
		} else {
			PyArray_CLEARFLAGS(ret, NPY_ARRAY_ALIGNED)
		}
	}
	/*
	 * This is not checked by default WRITEABLE is not
	 * part of UPDATE_ALL
	 */
	if flagmask&NPY_ARRAY_WRITEABLE != 0 {
		panic("orochi: not translated yet: _IsWriteable")
	}
}

func _UpdateContiguousFlags(ap *PyArrayObject) {
	is_c_contig := true

	sd := PyArray_ITEMSIZE(ap)
	for i := PyArray_NDIM(ap) - 1; i >= 0; i-- {
		dim := PyArray_DIMS(ap)[i]
		/* contiguous by definition */
		if dim == 0 {
			PyArray_ENABLEFLAGS(ap, NPY_ARRAY_C_CONTIGUOUS)
			PyArray_ENABLEFLAGS(ap, NPY_ARRAY_F_CONTIGUOUS)
			return
		}
		if dim != 1 {
			if PyArray_STRIDES(ap)[i] != sd {
				is_c_contig = false
			}
			sd *= dim
		}
	}
	if is_c_contig {
		PyArray_ENABLEFLAGS(ap, NPY_ARRAY_C_CONTIGUOUS)
	} else {
		PyArray_CLEARFLAGS(ap, NPY_ARRAY_C_CONTIGUOUS)
	}

	/* check if fortran contiguous */
	sd = PyArray_ITEMSIZE(ap)
	for i := 0; i < PyArray_NDIM(ap); i++ {
		dim := PyArray_DIMS(ap)[i]
		if dim != 1 {
			if PyArray_STRIDES(ap)[i] != sd {
				PyArray_CLEARFLAGS(ap, NPY_ARRAY_F_CONTIGUOUS)
				return
			}
			sd *= dim
		}
	}
	PyArray_ENABLEFLAGS(ap, NPY_ARRAY_F_CONTIGUOUS)
}

// raw_array_is_aligned reports whether the data and strides are aligned
// to alignment (array_assign.c).
func raw_array_is_aligned(ndim int, shape []npy_intp, data dataptr, strides []npy_intp, alignment npy_intp) bool {
	/*
	 * The code below expects the following:
	 *  * that alignment is a power of two, as required by the C standard.
	 *  * that casting from pointer to uintp gives a sensible representation
	 *    we can use bitwise operations on (perhaps *not* req. by C std,
	 *    but assumed by glibc so it should be fine)
	 *  * that casting stride from intp to uintp (to avoid dependence on the
	 *    signed int representation) preserves remainder wrt alignment, so
	 *    stride%a is the same as ((unsigned intp)stride)%a. Req. by C std.
	 *
	 *  The code checks whether the lowest log2(alignment) bits of `data`
	 *  and all `strides` are 0, as this implies that
	 *  (data + n*stride)%alignment == 0 for all integers n.
	 */
	if alignment > 1 {
		align_check := data.addr()
		for i := 0; i < ndim; i++ {
			if shape[i] > 1 {
				/* if shape[i] == 1, the stride is never used */
				align_check |= uintptr(strides[i])
			} else if shape[i] == 0 {
				/* an array with zero elements is always aligned */
				return true
			}
		}
		return align_check&uintptr(alignment-1) == 0
	} else if alignment == 1 {
		return true
	}
	/* always return false for alignment == 0, which means cannot-be-aligned */
	return false
}

// IsAligned reports whether ap's data is aligned to its dtype's alignment.
func IsAligned(ap *PyArrayObject) bool {
	return raw_array_is_aligned(PyArray_NDIM(ap), PyArray_DIMS(ap), PyArray_DATA(ap), PyArray_STRIDES(ap),
		PyArray_DESCR(ap).Alignment)
}

// PyArray_NewFromDescr_int creates an array of subtype with descr, nd
// dims, the strides (or nil for new strides) and the data (NULL for new
// data).
func PyArray_NewFromDescr_int(ts *vm.ThreadState, subtype *vm.TypeObject, descr *PyArray_Descr, nd int,
	dims, strides []npy_intp, data dataptr, flags int, obj, base vm.Value, cflags int) vm.Value {
	if descr == nil {
		return vm.NULL
	}
	if nd > NPY_MAXDIMS || nd < 0 {
		return vm.PyErr_Format(ts, vm.PyExc_ValueError, "number of dimensions must be within [0, %d]", NPY_MAXDIMS)
	}

	/* finalize the descriptor if the DType defines a finalization function */
	finalize := NPY_DT_SLOTS(NPY_DTYPE(descr)).FinalizeDescr
	if finalize != nil && data.isNULL() {
		descr = finalize(ts, descr)
		if descr == nil {
			return vm.NULL
		}
	}

	nbytes := descr.Elsize
	/*
	 * Unless explicitly asked not to, we do replace dtypes in some cases.
	 * This mainly means that we never create arrays with a subarray dtype
	 * (unless for internal use when requested).  And neither do we create
	 * S0/U0 arrays in most cases (unless data == NULL so this is probably
	 * a view where growing the dtype would be presumable wrong).
	 */
	if cflags&_NPY_ARRAY_ENSURE_DTYPE_IDENTITY == 0 {
		if PyDataType_HASSUBARRAY(descr) {
			return notTranslatedValue(ts, "_get_subarray_base_and_dimensions")
		}
		/* Check datatype element size */
		if PyDataType_ISUNSIZED(descr) {
			if !PyDataType_ISFLEXIBLE(descr) && NPY_DT_is_legacy(NPY_DTYPE(descr)) {
				vm.PyErr_SetString(ts, vm.PyExc_TypeError, "Empty data-type")
				return vm.NULL
			} else if PyDataType_ISSTRING(descr) && cflags&_NPY_ARRAY_ALLOW_EMPTY_STRING == 0 && data.isNULL() {
				return notTranslatedValue(ts, "PyArray_NewFromDescr_int (S0 and U0)")
			}
		}
	}

	fav := vm.PyType_GenericAlloc(ts, subtype, 0)
	if fav.IsNULL() {
		return vm.NULL
	}
	fa := asArray(fav)
	fa.BufferInfo = nil
	fa.Nd = nd
	fa.Dimensions = nil
	fa.Data = nullptr
	fa.MemHandler = vm.NULL
	if data.isNULL() {
		fa.Flags = NPY_ARRAY_DEFAULT
		if flags != 0 {
			fa.Flags |= NPY_ARRAY_F_CONTIGUOUS
			if nd > 1 {
				fa.Flags &^= NPY_ARRAY_C_CONTIGUOUS
			}
			flags = NPY_ARRAY_F_CONTIGUOUS
		}
	} else {
		fa.Flags = flags &^ NPY_ARRAY_WRITEBACKIFCOPY
	}
	fa.Descr = descr
	fa.Base = vm.NULL

	if nd > 0 {
		fa.Dimensions = npy_alloc_cache_dim(2 * nd)
		fa.Strides = fa.Dimensions[nd:]
		fa.Dimensions = fa.Dimensions[:nd:nd]

		/*
		 * Copy dimensions, check them, and find total array size `nbytes`
		 */
		is_zero := false
		for i := 0; i < nd; i++ {
			fa.Dimensions[i] = dims[i]

			if fa.Dimensions[i] == 0 {
				/*
				 * Continue calculating the max size "as if" this were 1
				 * to get the proper overflow error
				 */
				is_zero = true
				continue
			}

			if fa.Dimensions[i] < 0 {
				vm.PyErr_SetString(ts, vm.PyExc_ValueError, "negative dimensions are not allowed")
				return vm.NULL
			}

			/*
			 * Care needs to be taken to avoid integer overflow when multiplying
			 * the dimensions together to get the total size of the array.
			 */
			if npy_mul_sizes_with_overflow(&nbytes, nbytes, fa.Dimensions[i]) {
				vm.PyErr_SetString(ts, vm.PyExc_ValueError,
					"array is too big; `arr.size * arr.dtype.itemsize` is larger than the maximum possible size.")
				return vm.NULL
			}
		}
		if is_zero {
			nbytes = 0
		}

		/* Fill the strides (or copy them if they were passed in) */
		if strides == nil {
			/* fill the strides and set the contiguity flags */
			_array_fill_strides(fa.Strides, dims, nd, descr.Elsize, flags, &fa.Flags)
		} else {
			/* User to provided strides (user is responsible for correctness) */
			copy(fa.Strides, strides[:nd])
			/* Since the strides were passed in must update contiguity */
			PyArray_UpdateFlags(fa, NPY_ARRAY_C_CONTIGUOUS|NPY_ARRAY_F_CONTIGUOUS)
		}
	} else {
		fa.Dimensions = nil
		fa.Strides = nil
		fa.Flags |= NPY_ARRAY_C_CONTIGUOUS | NPY_ARRAY_F_CONTIGUOUS
	}

	if data.isNULL() {
		/* This closely follows PyArray_ZeroContiguousBuffer. We can't use
		 *  that because here we need to allocate after checking if there is
		 *  custom zeroing logic and that function accepts an already-allocated
		 *  array
		 */
		if NPY_DT_SLOTS(NPY_DTYPE(descr)).GetFillZeroLoop != nil {
			return notTranslatedValue(ts, "PyArray_NewFromDescr_int (get_fill_zero_loop)")
		}

		/* Store the handler in case the default is modified */
		fa.MemHandler = PyDataMem_GetHandler(ts)
		if fa.MemHandler.IsNULL() {
			return vm.NULL
		}
		/*
		 * Allocate something even for zero-space arrays
		 * e.g. shape=(0,) -- otherwise buffer exposure
		 * (a.data) doesn't work as it should.
		 */
		if nbytes == 0 {
			nbytes = 1
			/* Make sure all the strides are 0 */
			for i := 0; i < nd; i++ {
				fa.Strides[i] = 0
			}
		}

		// orochi: Go's memory is zeroed, so use_calloc changes nothing.
		data = PyDataMem_UserNEW(nbytes, descr)
		/*
		 * Set fa->data and NPY_ARRAY_OWNDATA immediately after allocation so
		 * that the fail path (Py_DECREF(fa) -> dealloc) frees the buffer if
		 * the fill-zero loop below raises an error.
		 */
		fa.Data = data
		fa.Flags |= NPY_ARRAY_OWNDATA
	} else {
		/* The handlers should never be called in this case */
		fa.MemHandler = vm.NULL
		/*
		 * If data is passed in, this object won't own it.
		 */
		fa.Flags &^= NPY_ARRAY_OWNDATA
		fa.Data = data
	}

	/*
	 * Always update the aligned flag.  Not owned data or input strides may
	 * not be aligned. Also on some platforms (debian sparc) malloc does not
	 * provide enough alignment for long double types.
	 */
	PyArray_UpdateFlags(fa, NPY_ARRAY_ALIGNED)

	/* Set the base object. It's important to do it here so that
	 * __array_finalize__ below receives it
	 */
	if !base.IsNULL() {
		if PyArray_SetBaseObject(ts, fa, base) < 0 {
			return vm.NULL
		}
	}

	/*
	 * call the __array_finalize__ method if a subtype was requested.
	 * If obj is NULL use Py_None for the Python callback.
	 * For speed, we skip if __array_finalize__ is inherited from ndarray
	 * (since that function does nothing), or, for backward compatibility,
	 * if it is None.
	 */
	if subtype != &PyArray_Type {
		fn := vm.PyObject_GetAttr(ts, vm.TypeValue(subtype), npy_state(ts).Str.array_finalize)
		if fn.IsNULL() {
			return vm.NULL
		} else if vm.Is(fn, npy_state(ts).Pydata.ndarray_array_finalize) {
		} else {
			if vm.PyCapsule_CheckExact(fn) {
				/* A C-function is stored here */
				// orochi: no Go code stores a PyArray_FinalizeFunc yet.
				return notTranslatedValue(ts, "PyArray_NewFromDescr_int (__array_finalize__ capsules)")
			} else {
				if obj.IsNULL() {
					obj = vm.Py_None
				}
				res := vm.PyObject_CallFunctionObjArgs(ts, fn, fav, obj)
				if res.IsNULL() {
					return vm.NULL
				}
			}
		}
	}
	return fav
}

// npy_mul_sizes_with_overflow sets *r to a*b and reports an overflow
// (npy_extint128.h / templ_common.h).
func npy_mul_sizes_with_overflow(r *npy_intp, a, b npy_intp) bool {
	/* move to shift to avoid div-by-zero */
	const half_sz = npy_intp(1) << 31 // ((npy_intp)1 << ((sizeof(a) * 8 - 1 ) / 2))
	*r = a * b
	/*
	 * avoid expensive division on common no overflow case
	 */
	if (a|b) >= half_sz && a != 0 && int64(b) > int64(npy_intp(1<<63-1))/int64(a) {
		return true
	}
	return false
}

// PyArray_NewFromDescr creates an array (see PyArray_NewFromDescr_int).
func PyArray_NewFromDescr(ts *vm.ThreadState, subtype *vm.TypeObject, descr *PyArray_Descr, nd int,
	dims, strides []npy_intp, data dataptr, flags int, obj vm.Value) vm.Value {
	if descr == nil {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError, "descr is NULL in PyArray_NewFromDescr")
		return vm.NULL
	}
	return PyArray_NewFromDescrAndBase(ts, subtype, descr, nd, dims, strides, data, flags, obj, vm.NULL)
}

// PyArray_NewFromDescrAndBase creates an array with the base object base.
func PyArray_NewFromDescrAndBase(ts *vm.ThreadState, subtype *vm.TypeObject, descr *PyArray_Descr, nd int,
	dims, strides []npy_intp, data dataptr, flags int, obj, base vm.Value) vm.Value {
	return PyArray_NewFromDescr_int(ts, subtype, descr, nd, dims, strides, data, flags, obj, base, 0)
}

// PyArray_SetBaseObject sets the base object of arr (arrayobject.c).
func PyArray_SetBaseObject(ts *vm.ThreadState, arr *PyArrayObject, obj vm.Value) int {
	if obj.IsNULL() {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError, "Cannot set the NumPy array 'base' dependency to NULL after initialization")
		return -1
	}
	/*
	 * Allow the base to be set only once. Once the object which
	 * owns the data is set, it doesn't make sense to change it.
	 */
	if !PyArray_BASE(arr).IsNULL() {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError, "Cannot set the NumPy array 'base' dependency more than once")
		return -1
	}

	/*
	 * Don't allow infinite chains of views, always set the base
	 * to the first owner of the data.
	 * That is, either the first object which isn't an array,
	 * or the first object which owns its own data.
	 */
	for PyArray_Check(obj) && obj.O != arrayValue(arr).O {
		obj_arr := asArray(obj)

		/* If this array owns its own data, stop collapsing */
		if PyArray_CHKFLAGS(obj_arr, NPY_ARRAY_OWNDATA) {
			break
		}

		tmp := PyArray_BASE(obj_arr)
		/* If there's no base, stop collapsing */
		if tmp.IsNULL() {
			break
		}
		/* Stop the collapse new base when the would not be of the same
		 * type (i.e. different subclass).
		 */
		if vm.Py_TYPE(tmp) != vm.Py_TYPE(arrayValue(arr)) {
			break
		}
		obj = tmp
	}

	/* Disallow circular references */
	if obj.O == arrayValue(arr).O {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError, "Cannot create a circular NumPy array 'base' dependency")
		return -1
	}

	arr.Base = obj
	return 0
}

// PyArray_AssignFromCache_Recursive fills self from the cache.
func PyArray_AssignFromCache_Recursive(ts *vm.ThreadState, self *PyArrayObject, ndim int, cache **coercion_cache_obj) int {
	/* Consume first cache element by extracting information and freeing it */
	obj := (*cache).arr_or_sequence
	is_sequence := (*cache).sequence
	depth := (*cache).depth
	*cache = npy_unlink_coercion_cache(*cache)

	/* The element is either a sequence or an array */
	if !is_sequence {
		/* Straight forward array assignment */
		if PyArray_CopyInto(ts, self, asArray(obj)) < 0 {
			return -1
		}
		return 0
	}
	orig_length := PyArray_DIMS(self)[0]
	for i := npy_intp(0); i < orig_length; i++ {
		items := vm.PySequence_Fast_ITEMS(obj)
		length := npy_intp(len(items))
		if length != orig_length {
			vm.PyErr_SetString(ts, vm.PyExc_RuntimeError,
				"Inconsistent object during array creation? Content of sequences changed (length inconsistent).")
			return -1
		}
		item_pyvalue := items[i]

		if ndim == depth+1 {
			/*
			 * Straight forward assignment of elements.  Note that it is
			 * possible for such an element to be a 0-D array or array-like.
			 * `PyArray_Pack` supports arrays as well as we want: We
			 * support exact NumPy arrays, but at this point ignore others.
			 * (Please see the `PyArray_Pack` function comment if this
			 * rightly confuses you.)
			 */
			item := PyArray_BYTES(self).add(i * PyArray_STRIDES(self)[0])
			if PyArray_Pack(ts, PyArray_DESCR(self), item, item_pyvalue) < 0 {
				return -1
			}
			/* If this was an array(-like) we still need to unlike int: */
			if *cache != nil && vm.Is((*cache).converted_obj, item_pyvalue) {
				*cache = npy_unlink_coercion_cache(*cache)
			}
		} else {
			view := array_item_asarray(ts, self, i)
			if view.IsNULL() {
				return -1
			}
			if PyArray_AssignFromCache_Recursive(ts, asArray(view), ndim, cache) < 0 {
				return -1
			}
		}
	}
	return 0
}

// PyArray_AssignFromCache fills self from the cache, consuming it.
func PyArray_AssignFromCache(ts *vm.ThreadState, self *PyArrayObject, cache *coercion_cache_obj) int {
	ndim := PyArray_NDIM(self)
	if PyArray_AssignFromCache_Recursive(ts, self, ndim, &cache) < 0 {
		/* free the remaining cache. */
		npy_free_coercion_cache(cache)
		return -1
	}

	/*
	 * Sanity check, this is the initial call, and when it returns, the
	 * cache has to be fully consumed, otherwise something is wrong.
	 * NOTE: May be nicer to put into a recursion helper.
	 */
	if cache != nil {
		vm.PyErr_SetString(ts, vm.PyExc_RuntimeError,
			"Inconsistent object during array creation? Content of sequences changed (cache not consumed).")
		npy_free_coercion_cache(cache)
		return -1
	}
	return 0
}

const npy_no_copy_err_msg = "Unable to avoid copy while creating an array as requested.\n" +
	"If using `np.array(obj, copy=False)` replace it with `np.asarray(obj)` to allow a copy when needed (no behavior change in NumPy 1.x).\n" +
	"For more details, see https://numpy.org/devdocs/numpy_2_0_migration_guide.html#adapting-to-changes-in-the-copy-keyword."

// PyArray_FromAny_int converts op to an array of in_descr (or of the
// DType in_DType, or discovered).
func PyArray_FromAny_int(ts *vm.ThreadState, op vm.Value, in_descr *PyArray_Descr, in_DType *PyArray_DTypeMeta,
	min_depth, max_depth, flags int, was_scalar *bool) vm.Value {
	/*
	 * This is the main code to make a NumPy array from a Python
	 * Object.  It is called from many different places.
	 */

	/*
	 * Fast path: op is already an ndarray with no dtype, flags, or depth
	 * constraints.  Avoids DiscoverDTypeAndShape + PyArray_CanCastArrayTo.
	 */
	if in_descr == nil && in_DType == nil && flags == 0 && min_depth == 0 && PyArray_Check(op) {
		*was_scalar = false
		return op
	}

	var dtype *PyArray_Descr
	var cache *coercion_cache_obj
	var dims [NPY_MAXDIMS]npy_intp

	// Default is copy = None
	copyMode := -1
	was_copied_by__array__ := 0

	if flags&NPY_ARRAY_ENSURENOCOPY != 0 {
		copyMode = 0
	} else if flags&NPY_ARRAY_ENSURECOPY != 0 {
		copyMode = 1
	}

	ndim := PyArray_DiscoverDTypeAndShape(ts, op, max_depth, dims[:], &cache, in_DType, in_descr, &dtype,
		copyMode, &was_copied_by__array__)
	if ndim < 0 {
		return vm.NULL
	}

	/* If the cache is NULL, then the object is considered a scalar */
	*was_scalar = cache == nil

	if dtype == nil {
		dtype = PyArray_DescrFromType(ts, NPY_DEFAULT_TYPE)
	}

	if min_depth != 0 && ndim < min_depth {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError, "object of too small depth for desired array")
		return vm.NULL
	}
	if ndim > max_depth {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError, "object too deep for desired array")
		return vm.NULL
	}

	/* Got the correct parameters, but the cache may already hold the result */
	if cache != nil && !cache.sequence {
		/*
		 * There is only a single array-like and it was converted, it
		 * may still have the incorrect type, but that is handled below.
		 */
		arr := asArray(cache.arr_or_sequence)
		/* we may need to cast or assert flags (e.g. copy) */
		if was_copied_by__array__ == 1 {
			flags = flags &^ NPY_ARRAY_ENSURECOPY
		}
		return PyArray_FromArray(ts, arr, dtype, flags)
	} else if cache == nil && PyArray_IsScalar(op, &vm.PyBaseObject_Type) && isVoidScalar(op) {
		return notTranslatedValue(ts, "PyArray_FromAny_int (void scalars)")
	}

	/*
	 * If we got this far, we definitely have to create a copy, since we are
	 * converting either from a scalar (cache == NULL) or a (nested) sequence.
	 */
	if flags&NPY_ARRAY_ENSURENOCOPY != 0 {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError, npy_no_copy_err_msg)
		return vm.NULL
	}

	if cache == nil && in_descr != nil && PyTypeNum_ISSIGNED(dtype.TypeNum) && PyArray_IsScalar(op, &PyGenericArrType_Type) {
		return notTranslatedValue(ts, "PyArray_FromScalar")
	}

	/* There was no array (or array-like) passed in directly. */
	if flags&NPY_ARRAY_WRITEBACKIFCOPY != 0 {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError, "WRITEBACKIFCOPY used for non-array input.")
		return vm.NULL
	}

	/* Create a new array and copy the data */
	retv := PyArray_NewFromDescr(ts, &PyArray_Type, dtype, ndim, dims[:ndim], nil, nullptr,
		flags&NPY_ARRAY_F_CONTIGUOUS, vm.NULL)
	if retv.IsNULL() {
		return vm.NULL
	}
	ret := asArray(retv)
	if ndim == PyArray_NDIM(ret) {
		/*
		 * Appending of dimensions did not occur, so use the actual dtype
		 * below. This is relevant for S0 or U0 which can be replaced with
		 * S1 or U1, although that should likely change.
		 */
		dtype = PyArray_DESCR(ret)
	}

	if cache == nil {
		/* This is a single item. Set it directly. */
		if PyArray_Pack(ts, dtype, PyArray_BYTES(ret), op) < 0 {
			return vm.NULL
		}
		return retv
	}

	/* Decrease the number of dimensions to the detected ones */
	out_ndim := PyArray_NDIM(ret)
	out_descr := PyArray_DESCR(ret)
	if out_ndim != ndim {
		ret.Nd = ndim
		ret.Descr = dtype
	}

	succeed := PyArray_AssignFromCache(ts, ret, cache)

	ret.Nd = out_ndim
	ret.Descr = out_descr
	if succeed < 0 {
		return vm.NULL
	}
	return retv
}

// isVoidScalar reports whether op is a np.void scalar (not translated
// yet, so never).
func isVoidScalar(op vm.Value) bool { return false }

// PyArray_CheckFromAny_int is PyArray_FromAny_int with the checks of the
// requirement flags.
func PyArray_CheckFromAny_int(ts *vm.ThreadState, op vm.Value, in_descr *PyArray_Descr, in_DType *PyArray_DTypeMeta,
	min_depth, max_depth, requires int, context vm.Value) vm.Value {
	if requires&NPY_ARRAY_NOTSWAPPED != 0 {
		if in_descr == nil && PyArray_Check(op) {
			in_descr = PyArray_DESCR(asArray(op))
		}
		if in_descr != nil && !PyArray_ISNBO(in_descr.Byteorder) {
			in_descr = PyArray_DescrNewByteorder(ts, in_descr, NPY_NATIVE)
			if in_descr == nil {
				return vm.NULL
			}
		}
	}

	var was_scalar bool
	obj := PyArray_FromAny_int(ts, op, in_descr, in_DType, min_depth, max_depth, requires, &was_scalar)
	if obj.IsNULL() {
		return vm.NULL
	}

	if requires&NPY_ARRAY_ELEMENTSTRIDES != 0 && !PyArray_ElementStrides(obj) {
		return notTranslatedValue(ts, "PyArray_CheckFromAny_int (NPY_ARRAY_ELEMENTSTRIDES)")
	}
	return obj
}

// PyArray_ElementStrides reports whether all strides of obj are multiples
// of the itemsize.
func PyArray_ElementStrides(obj vm.Value) bool {
	if !PyArray_Check(obj) {
		return false
	}
	arr := asArray(obj)
	itemsize := PyArray_ITEMSIZE(arr)
	for i := 0; i < PyArray_NDIM(arr); i++ {
		if PyArray_STRIDES(arr)[i]%itemsize != 0 {
			return false
		}
	}
	return true
}

// PyArray_FromArray returns arr as an array of newtype with the
// requirement flags, copying when needed.
func PyArray_FromArray(ts *vm.ThreadState, arr *PyArrayObject, newtype *PyArray_Descr, flags int) vm.Value {
	oldtype := PyArray_DESCR(arr)
	if newtype == nil {
		/*
		 * Check if object is of array with Null newtype.
		 * If so return it directly instead of checking for casting.
		 */
		if flags == 0 {
			return arrayValue(arr)
		}
		newtype = oldtype
	} else if PyDataType_ISUNSIZED(newtype) {
		return notTranslatedValue(ts, "PyArray_FromArray (unsized dtypes)")
	}

	casting := NPY_SAFE_CASTING
	if flags&NPY_ARRAY_SAME_KIND_CASTING != 0 {
		casting = NPY_SAME_KIND_CASTING
	}

	/* If the casting if forced, use the 'unsafe' casting rule */
	if flags&NPY_ARRAY_FORCECAST != 0 {
		casting = NPY_UNSAFE_CASTING
	}

	/* Raise an error if the casting rule isn't followed */
	if !PyArray_CanCastArrayTo(ts, arr, newtype, casting) {
		vm.PyErr_Clear(ts)
		npy_set_invalid_cast_error(ts,
			PyArray_DESCR(arr), newtype, casting, PyArray_NDIM(arr) == 0)
		return vm.NULL
	}

	arrflags := PyArray_FLAGS(arr)

	copyNeeded := /* If a guaranteed copy was requested */
		flags&NPY_ARRAY_ENSURECOPY != 0 ||
			/* If C contiguous was requested, and arr is not */
			(flags&NPY_ARRAY_C_CONTIGUOUS != 0 && arrflags&NPY_ARRAY_C_CONTIGUOUS == 0) ||
			/* If an aligned array was requested, and arr is not */
			(flags&NPY_ARRAY_ALIGNED != 0 && arrflags&NPY_ARRAY_ALIGNED == 0) ||
			/* If a Fortran contiguous array was requested, and arr is not */
			(flags&NPY_ARRAY_F_CONTIGUOUS != 0 && arrflags&NPY_ARRAY_F_CONTIGUOUS == 0) ||
			/* If a writeable array was requested, and arr is not */
			(flags&NPY_ARRAY_WRITEABLE != 0 && arrflags&NPY_ARRAY_WRITEABLE == 0)

	if !copyNeeded {
		var view_offset npy_intp
		is_safe := PyArray_SafeCast(ts, oldtype, newtype, &view_offset, NPY_NO_CASTING, true)
		copyNeeded = !(is_safe != 0 && view_offset != NPY_MIN_INTP)
	}

	if copyNeeded {
		if flags&NPY_ARRAY_ENSURENOCOPY != 0 {
			vm.PyErr_SetString(ts, vm.PyExc_ValueError, npy_no_copy_err_msg)
			return vm.NULL
		}

		order := NPY_KEEPORDER
		subok := true

		/* Set the order for the copy being made based on the flags */
		if flags&NPY_ARRAY_F_CONTIGUOUS != 0 {
			order = NPY_FORTRANORDER
		} else if flags&NPY_ARRAY_C_CONTIGUOUS != 0 {
			order = NPY_CORDER
		}

		if flags&NPY_ARRAY_ENSUREARRAY != 0 {
			subok = false
		}
		retv := PyArray_NewLikeArray(ts, arr, order, newtype, subok)
		if retv.IsNULL() {
			return vm.NULL
		}
		ret := asArray(retv)

		actual_ndim := PyArray_NDIM(ret)
		actual_dtype := PyArray_DESCR(ret)
		if actual_ndim != PyArray_NDIM(arr) {
			ret.Nd = PyArray_NDIM(arr)
			ret.Descr = newtype
		}

		success := PyArray_CopyInto(ts, ret, arr)

		ret.Nd = actual_ndim
		ret.Descr = actual_dtype

		if success < 0 {
			return vm.NULL
		}

		if flags&NPY_ARRAY_WRITEBACKIFCOPY != 0 {
			if PyArray_SetWritebackIfCopyBase(ts, ret, arr) < 0 {
				return vm.NULL
			}
		}
		return retv
	}
	/*
	 * If no copy then take an appropriate view if necessary, or
	 * just return a reference to ret itself.
	 */
	needview := flags&NPY_ARRAY_ENSUREARRAY != 0 && !PyArray_CheckExact(arrayValue(arr))
	if needview {
		var subtype *vm.TypeObject

		if flags&NPY_ARRAY_ENSUREARRAY != 0 {
			subtype = &PyArray_Type
		}
		return PyArray_View(ts, arr, nil, subtype)
	}
	return arrayValue(arr)
}

// PyArray_NewLikeArray returns a new array of the shape of prototype.
func PyArray_NewLikeArray(ts *vm.ThreadState, prototype *PyArrayObject, order NPY_ORDER, descr *PyArray_Descr, subok bool) vm.Value {
	return PyArray_NewLikeArrayWithShape(ts, prototype, order, descr, nil, -1, PyArray_DIMS(prototype), subok)
}

// PyArray_NewLikeArrayWithShape returns a new array like prototype with
// the given shape (ndim -1 for prototype's).
func PyArray_NewLikeArrayWithShape(ts *vm.ThreadState, prototype *PyArrayObject, order NPY_ORDER,
	descr *PyArray_Descr, dtype *PyArray_DTypeMeta, ndim int, dims []npy_intp, subok bool) vm.Value {
	if ndim == -1 {
		ndim = PyArray_NDIM(prototype)
		dims = PyArray_DIMS(prototype)
	} else if order == NPY_KEEPORDER && PyArray_NDIM(prototype) != ndim {
		order = NPY_CORDER
	}

	if descr == nil && dtype == nil {
		/* If no override data type, use the one from the prototype */
		descr = PyArray_DESCR(prototype)
	} else if descr == nil {
		return notTranslatedValue(ts, "_infer_descr_from_dtype")
	}

	/* Handle ANYORDER and simple KEEPORDER cases */
	switch order {
	case NPY_ANYORDER:
		if PyArray_ISFORTRAN(prototype) {
			order = NPY_FORTRANORDER
		} else {
			order = NPY_CORDER
		}
	case NPY_KEEPORDER:
		if PyArray_IS_C_CONTIGUOUS(prototype) || ndim <= 1 {
			order = NPY_CORDER
		} else if PyArray_IS_F_CONTIGUOUS(prototype) {
			order = NPY_FORTRANORDER
		}
	}

	// subok ? Py_TYPE(prototype) : &PyArray_Type, and
	// subok ? (PyObject *)prototype : NULL
	subtype, subobj := &PyArray_Type, vm.NULL
	if subok {
		subtype, subobj = vm.Py_TYPE(arrayValue(prototype)), arrayValue(prototype)
	}

	/* If it's not KEEPORDER, this is simple */
	if order != NPY_KEEPORDER {
		f := 0
		if order == NPY_FORTRANORDER {
			f = 1
		}
		return PyArray_NewFromDescr(ts, subtype, descr, ndim, dims, nil, nullptr, f, subobj)
	}
	/* KEEPORDER needs some analysis of the strides */
	var strides [NPY_MAXDIMS]npy_intp
	var strideperm [NPY_MAXDIMS]npy_stride_sort_item

	PyArray_CreateSortedStridePerm(ndim,
		PyArray_STRIDES(prototype),
		strideperm[:])

	/* Build the new strides */
	stride := npy_intp(descr.Elsize)
	if stride == 0 && PyDataType_ISSTRING(descr) {
		/* Special case for dtype=str or dtype=bytes. */
		if descr.TypeNum == NPY_STRING {
			/* dtype is bytes */
			stride = 1
		} else {
			/* dtype is str (type_num is NPY_UNICODE) */
			stride = 4
		}
	}
	for idim := ndim - 1; idim >= 0; idim-- {
		i_perm := strideperm[idim].perm
		strides[i_perm] = stride
		stride *= dims[i_perm]
	}

	/* Finally, allocate the array */
	return PyArray_NewFromDescr(ts, subtype, descr, ndim, dims, strides[:ndim], nullptr, 0, subobj)
}

// PyArray_CopyInto copies an array into another, allowing for overlapping
// data and broadcasting src to dst's shape, with unsafe casting.
func PyArray_CopyInto(ts *vm.ThreadState, dst, src *PyArrayObject) int {
	return PyArray_AssignArray(ts, dst, src, nil, NPY_UNSAFE_CASTING)
}

// broadcast_strides computes the strides of the array of shape
// strides_shape broadcast to ndim dims shape (array_assign.c).
func broadcast_strides(ts *vm.ThreadState, ndim int, shape []npy_intp, strides_ndim int, strides_shape []npy_intp,
	strides []npy_intp, strides_name string, out_strides []npy_intp) int {
	idim_start := ndim - strides_ndim

	/* Can't broadcast to fewer dimensions */
	if idim_start < 0 {
		goto broadcast_error
	}

	/*
	 * Process from the end to the start, so that 'strides' and 'out_strides'
	 * can point to the same memory.
	 */
	for idim := ndim - 1; idim >= idim_start; idim-- {
		strides_shape_value := strides_shape[idim-idim_start]
		/* If it doesn't have dimension one, it must match */
		if strides_shape_value == 1 {
			out_strides[idim] = 0
		} else if strides_shape_value != shape[idim] {
			goto broadcast_error
		} else {
			out_strides[idim] = strides[idim-idim_start]
		}
	}

	/* New dimensions get a zero stride */
	for idim := 0; idim < idim_start; idim++ {
		out_strides[idim] = 0
	}
	return 0

broadcast_error:
	{
		shape1 := convert_shape_to_string(strides_ndim, strides_shape, "")
		shape2 := convert_shape_to_string(ndim, shape, "")
		vm.PyErr_Format(ts, vm.PyExc_ValueError, "could not broadcast %s from shape %S into shape %S",
			strides_name, shape1, shape2)
		return -1
	}
}

// convert_shape_to_string returns the shape as a string such as "(2,3)"
// with the ending appended (common.c).
func convert_shape_to_string(n int, vals []npy_intp, ending string) vm.Value {
	/*
	 * Negative dimension indicates "newaxis", which can
	 * be discarded for printing if it's a leading dimension.
	 * Find the first non-"newaxis" dimension.
	 */
	i := 0
	for i < n && vals[i] < 0 {
		i++
	}
	if i == n {
		return vm.PyUnicode_FromString("()" + ending)
	}
	s := "(" + itoa(int(vals[i]))
	for i++; i < n; i++ {
		if vals[i] < 0 {
			s += ",newaxis"
		} else {
			s += "," + itoa(int(vals[i]))
		}
	}
	if n == 1 {
		s += ",)"
	} else {
		s += ")"
	}
	return vm.PyUnicode_FromString(s + ending)
}

// PyArray_FailUnlessWriteable raises unless obj is writeable
// (arrayobject.c).
func PyArray_FailUnlessWriteable(ts *vm.ThreadState, obj *PyArrayObject, name string) int {
	if !PyArray_ISWRITEABLE(obj) {
		vm.PyErr_Format(ts, vm.PyExc_ValueError, "%s is read-only", name)
		return -1
	}
	return 0
}

// PyArray_Zeros_int returns a new array of zeros.
func PyArray_Zeros_int(ts *vm.ThreadState, nd int, dims []npy_intp, descr *PyArray_Descr, dtype *PyArray_DTypeMeta, is_f_order int) vm.Value {
	if descr == nil {
		descr = _infer_descr_from_dtype(ts, dtype)
		if descr == nil {
			return vm.NULL
		}
	}
	return PyArray_NewFromDescr_int(ts, &PyArray_Type, descr, nd, dims, nil, nullptr, is_f_order, vm.NULL, vm.NULL,
		_NPY_ARRAY_ZEROED)
}

// PyArray_Empty_int returns a new uninitialized array.
func PyArray_Empty_int(ts *vm.ThreadState, nd int, dims []npy_intp, descr *PyArray_Descr, dtype *PyArray_DTypeMeta, is_f_order int) vm.Value {
	if descr == nil {
		descr = _infer_descr_from_dtype(ts, dtype)
		if descr == nil {
			return vm.NULL
		}
	}
	ret := PyArray_NewFromDescr(ts, &PyArray_Type, descr, nd, dims, nil, nullptr, is_f_order, vm.NULL)
	if ret.IsNULL() {
		return vm.NULL
	}
	/* Logic shared by `empty`, `empty_like`, and `ndarray.__new__` */
	if PyDataType_REFCHK(PyArray_DESCR(asArray(ret))) {
		return notTranslatedValue(ts, "PyArray_SetObjectsToNone")
	}
	return ret
}

// _infer_descr_from_dtype returns the default descriptor of dtype (or of
// the default type).
func _infer_descr_from_dtype(ts *vm.ThreadState, dtype *PyArray_DTypeMeta) *PyArray_Descr {
	if dtype == nil {
		return PyArray_DescrFromType(ts, NPY_DEFAULT_TYPE)
	}
	if dtype.Singleton != nil {
		return dtype.Singleton
	}
	return NPY_DT_SLOTS(dtype).DefaultDescr(ts, dtype)
}

// PyArray_IntTupleFromIntp returns the tuple of the len values of vals.
func PyArray_IntTupleFromIntp(len int, vals []npy_intp) vm.Value {
	items := make([]vm.Value, len)
	for i := 0; i < len; i++ {
		items[i] = vm.PyLong_FromSsize_t(vals[i])
	}
	return vm.PyTuple_Pack(items...)
}

// PyArray_FromAny makes an array from any object op, with the descriptor
// newtype (or nil).
func PyArray_FromAny(ts *vm.ThreadState, op vm.Value, newtype *PyArray_Descr, min_depth, max_depth, flags int, context vm.Value) vm.Value {
	if !context.IsNULL() {
		vm.PyErr_SetString(ts, vm.PyExc_RuntimeError, "'context' must be NULL")
		return vm.NULL
	}

	var dt_info npy_dtype_info
	PyArray_ExtractDTypeAndDescriptor(newtype, &dt_info.descr, &dt_info.dtype)

	/*
	 * The internal implementation treats 0 as actually wanting a zero-dimensional
	 * array, but the API for this function has typically treated it as
	 * "anything is fine", so convert here.
	 * TODO: should we use another value as a placeholder instead?
	 */
	if max_depth == 0 || max_depth > NPY_MAXDIMS {
		max_depth = NPY_MAXDIMS
	}

	var was_scalar bool
	return PyArray_FromAny_int(ts, op, dt_info.descr, dt_info.dtype,
		min_depth, max_depth, flags, &was_scalar)
}

/*
 * Copies an array into another, allowing for overlapping data and
 * broadcasting src to dst's shape, as the order the elements are
 * visited in C order traversal of both arrays (order 'C'), F order
 * (order 'F'), or the closest to the memory layout of the arrays
 * (order 'A' or 'K').
 *
 * orochi: C's comment of PyArray_CopyAsFlat; the iteration is C's, with
 * two unbuffered iterators.
 */
func PyArray_CopyAsFlat(ts *vm.ThreadState, dst, src *PyArrayObject, order NPY_ORDER) int {
	if PyArray_FailUnlessWriteable(ts, dst, "destination array") < 0 {
		return -1
	}

	/*
	 * If the shapes match and a particular order is forced
	 * for both, use the more efficient CopyInto
	 */
	if order != NPY_ANYORDER && order != NPY_KEEPORDER &&
		PyArray_NDIM(dst) == PyArray_NDIM(src) &&
		PyArray_CompareLists(PyArray_DIMS(dst), PyArray_DIMS(src),
			PyArray_NDIM(dst)) {
		return PyArray_CopyInto(ts, dst, src)
	}

	dst_size := PyArray_SIZE(dst)
	src_size := PyArray_SIZE(src)
	if dst_size != src_size {
		vm.PyErr_Format(ts, vm.PyExc_ValueError,
			"cannot copy from array of size %zd into an array "+
				"of size %zd", src_size, dst_size)
		return -1
	}

	/* Zero-sized arrays require nothing be done */
	if dst_size == 0 {
		return 0
	}

	baseflags := uint32(NPY_ITER_EXTERNAL_LOOP |
		NPY_ITER_DONT_NEGATE_STRIDES |
		NPY_ITER_REFS_OK)

	/*
	 * This copy is based on matching C-order traversals of src and dst.
	 * By using two iterators, we can find maximal sub-chunks that
	 * can be processed at once.
	 */
	dst_iter := NpyIter_New(ts, dst, NPY_ITER_WRITEONLY|baseflags,
		order,
		NPY_NO_CASTING,
		nil)
	if dst_iter == nil {
		return -1
	}
	src_iter := NpyIter_New(ts, src, NPY_ITER_READONLY|baseflags,
		order,
		NPY_NO_CASTING,
		nil)
	if src_iter == nil {
		NpyIter_Deallocate(ts, dst_iter)
		return -1
	}

	/* Get all the values needed for the inner loop */
	dst_iternext := NpyIter_GetIterNext(ts, dst_iter, nil)
	dst_dataptr := NpyIter_GetDataPtrArray(dst_iter)
	/* The inner stride is also the fixed stride for the whole iteration. */
	dst_stride := NpyIter_GetInnerStrideArray(dst_iter)[0]
	dst_countptr := NpyIter_GetInnerLoopSizePtr(dst_iter)

	src_iternext := NpyIter_GetIterNext(ts, src_iter, nil)
	src_dataptr := NpyIter_GetDataPtrArray(src_iter)
	/* The inner stride is also the fixed stride for the whole iteration. */
	src_stride := NpyIter_GetInnerStrideArray(src_iter)[0]
	src_countptr := NpyIter_GetInnerLoopSizePtr(src_iter)

	if dst_iternext == nil || src_iternext == nil {
		NpyIter_Deallocate(ts, dst_iter)
		NpyIter_Deallocate(ts, src_iter)
		return -1
	}

	var cast_info NPY_cast_info
	var flags NPY_ARRAYMETHOD_FLAGS
	aligned := 0
	if IsUintAligned(src) && IsAligned(src) &&
		IsUintAligned(dst) && IsAligned(dst) {
		aligned = 1
	}
	if PyArray_GetDTypeTransferFunction(ts,
		aligned,
		src_stride, dst_stride,
		PyArray_DESCR(src), PyArray_DESCR(dst),
		0,
		&cast_info, &flags) != NPY_SUCCEED {
		NpyIter_Deallocate(ts, dst_iter)
		NpyIter_Deallocate(ts, src_iter)
		return -1
	}
	/* No need to worry about API use in unbuffered iterator */
	needs_api := (flags & NPY_METH_REQUIRES_PYAPI) != 0
	var barrier fpstatus.Barrier
	defer barrier.Release()
	if flags&NPY_METH_NO_FLOATINGPOINT_ERRORS == 0 {
		fpstatus.ClearFloatstatusBarrier(&barrier)
	}
	var threads npyThreads
	if !needs_api {
		threads.begin(ts)
	}

	dst_count := *dst_countptr
	src_count := *src_countptr
	args := []dataptr{src_dataptr[0], dst_dataptr[0]}
	strides := []npy_intp{src_stride, dst_stride}

	res := 0
	for {
		/* Transfer the biggest amount that fits both */
		count := src_count
		if dst_count < count {
			count = dst_count
		}
		if cast_info.Func(ts, &cast_info.Context,
			args, []npy_intp{count}, strides, cast_info.Auxdata) < 0 {
			break
		}

		/* If we exhausted the dst block, refresh it */
		if dst_count == count {
			res = dst_iternext(ts, dst_iter)
			if res == 0 {
				break
			}
			dst_count = *dst_countptr
			args[1] = dst_dataptr[0]
		} else {
			dst_count -= count
			args[1] = args[1].add(count * dst_stride)
		}

		/* If we exhausted the src block, refresh it */
		if src_count == count {
			res = src_iternext(ts, src_iter)
			if res == 0 {
				break
			}
			src_count = *src_countptr
			args[0] = src_dataptr[0]
		} else {
			src_count -= count
			args[0] = args[0].add(count * src_stride)
		}
	}

	threads.end()

	NPY_cast_info_xfree(&cast_info)
	if NpyIter_Deallocate(ts, dst_iter) != NPY_SUCCEED {
		res = -1
	}
	if NpyIter_Deallocate(ts, src_iter) != NPY_SUCCEED {
		res = -1
	}

	if res == 0 && flags&NPY_METH_NO_FLOATINGPOINT_ERRORS == 0 {
		fpes := fpstatus.GetFloatstatusBarrier(&barrier)
		if fpes != 0 && PyUFunc_GiveFloatingpointErrors(ts, "cast", fpes) < 0 {
			return -1
		}
	}
	barrier.Release()

	return res
}

/*
 * Copies an array into another, allowing for overlapping data and
 * broadcasting src to dst's shape, as the order the elements are
 * visited in C order traversal of both arrays.
 */
func PyArray_CopyAnyInto(ts *vm.ThreadState, dst, src *PyArrayObject) int {
	return PyArray_CopyAsFlat(ts, dst, src, NPY_CORDER)
}
