// Translates numpy/_core/src/multiarray/array_coercion.c of NumPy 2.5.5:
// the discovery of the dtype and shape of nested sequences and scalars
// (PyArray_DiscoverDTypeAndShape), the mapping of Python types to DTypes,
// PyArray_Pack, and the parts of convert_datatype.c and common_dtype.c it
// needs (PyArray_PromoteTypes, PyArray_CommonDType,
// PyArray_CastDescrToDType).
//
// orochi: how this differs from NumPy:
//   - _global_pytype_to_type_dict is a Go map filled in once per process
//     (with the static types); in C it is a dict, filled in at import.
//   - The coercion cache is a Go linked list without C's free list.
//   - _array_from_array_like and PyArray_FromArrayAttr_int of ctors.c
//     are here; objects with __array_struct__, __array_interface__ or the
//     buffer protocol are not translated yet (they raise).

package core

import (
	"github.com/i2y/orochi/internal/vm"
)

// The flags of the discovery (enum _dtype_discovery_flags).
const (
	FOUND_RAGGED_ARRAY            = 1 << 0
	GAVE_SUBCLASS_WARNING         = 1 << 1
	PROMOTION_FAILED              = 1 << 2
	DISCOVER_STRINGS_AS_SEQUENCES = 1 << 3
	DISCOVER_TUPLES_AS_ELEMENTS   = 1 << 4
	MAX_DIMS_WAS_REACHED          = 1 << 5
	DESCRIPTOR_WAS_SET            = 1 << 6
	COPY_WAS_CREATED_BY__ARRAY__  = 1 << 7
)

// coercion_cache_obj caches the arrays and sequences found during the
// discovery, for PyArray_AssignFromCache.
type coercion_cache_obj struct {
	converted_obj   vm.Value
	arr_or_sequence vm.Value
	next            *coercion_cache_obj
	sequence        bool
	depth           int
}

// pytypeToDType is _global_pytype_to_type_dict: nil values stand for
// None (known non-scalars).
var pytypeToDType map[*vm.TypeObject]*PyArray_DTypeMeta

func _prime_global_pytype_to_type_dict() {
	/* Add the basic Python sequence types */
	pytypeToDType[&vm.PyList_Type] = nil
	pytypeToDType[&vm.PyTuple_Type] = nil
	/* NumPy Arrays are not handled as scalars */
	pytypeToDType[&PyArray_Type] = nil
}

// _PyArray_MapPyTypeToDType adds a mapping from pytype to DType.
func _PyArray_MapPyTypeToDType(DType *PyArray_DTypeMeta, pytype *vm.TypeObject, userdef bool) int {
	if userdef && !vm.PyType_IsSubtype(pytype, &PyGenericArrType_Type) {
		/*
		 * We expect that user dtypes (for now) will subclass some numpy
		 * scalar class to allow automatic discovery.
		 */
		if NPY_DT_is_legacy(DType) {
			/*
			 * For legacy user dtypes, discovery relied on subclassing, but
			 * arbitrary type objects are supported, so do nothing.
			 */
			return 0
		}
		panic("orochi: user DTypes must subclass np.generic")
	}
	/* Create the global dictionary if it does not exist */
	if pytypeToDType == nil {
		pytypeToDType = map[*vm.TypeObject]*PyArray_DTypeMeta{}
		_prime_global_pytype_to_type_dict()
	}
	if _, res := pytypeToDType[pytype]; res {
		panic("orochi: Can only map one python type to DType.")
	}
	pytypeToDType[pytype] = DType
	return 0
}

// npy_discover_dtype_from_pytype returns the DType of the Python scalar
// type pytype; known=false for unknown types, and a nil DType for known
// non-scalars (None in C).
func npy_discover_dtype_from_pytype(pytype *vm.TypeObject) (DType *PyArray_DTypeMeta, known bool) {
	if pytype == &PyArray_Type {
		return nil, true
	} else if pytype == &vm.PyFloat_Type {
		return &PyArray_PyFloatDType, true
	} else if pytype == &vm.PyLong_Type {
		return &PyArray_PyLongDType, true
	}
	DType, known = pytypeToDType[pytype]
	return DType, known
}

// PyArray_DiscoverDTypeFromScalarType returns the DType of the scalar type
// pytype, or nil for unknown scalars and known array-likes.
func PyArray_DiscoverDTypeFromScalarType(pytype *vm.TypeObject) *PyArray_DTypeMeta {
	DType, _ := npy_discover_dtype_from_pytype(pytype)
	return DType
}

// discover_dtype_from_pyobject finds the DType class of obj. It returns
// (nil, false) on error, and (nil, true) for None (not a known scalar).
func discover_dtype_from_pyobject(ts *vm.ThreadState, obj vm.Value, flags *int, fixed_DType *PyArray_DTypeMeta) (*PyArray_DTypeMeta, bool) {
	if fixed_DType != nil {
		/*
		 * Let the given DType handle the discovery.  This is when the
		 * scalar-type matches exactly, or the DType signals that it can
		 * handle the scalar-type.  (Even if it cannot handle here it may be
		 * asked to attempt to do so later, if no other matching DType exists.)
		 */
		if vm.Py_TYPE(obj) == fixed_DType.ScalarType ||
			NPY_DT_SLOTS(fixed_DType).IsKnownScalarType(ts, fixed_DType, vm.Py_TYPE(obj)) != 0 {
			return fixed_DType, true
		}
	}

	if DType, known := npy_discover_dtype_from_pytype(vm.Py_TYPE(obj)); known {
		return DType, true
	}
	/*
	 * At this point we have not found a clear mapping, but mainly for
	 * backward compatibility we have to make some further attempts at
	 * interpreting the input as a known scalar type.
	 */
	var legacy_descr *PyArray_Descr
	if PyArray_IsScalar(obj, &PyGenericArrType_Type) {
		legacy_descr = PyArray_DescrFromScalar(ts, obj)
		if legacy_descr == nil {
			return nil, false
		}
	} else if flags == nil {
		return nil, true
	} else if vm.PyBytes_Check(obj) {
		legacy_descr = PyArray_DescrFromType(ts, NPY_BYTE)
	} else if vm.PyUnicode_Check(obj) {
		legacy_descr = PyArray_DescrFromType(ts, NPY_UNICODE)
	} else {
		legacy_descr = _array_find_python_scalar_type(ts, obj)
	}
	if legacy_descr != nil {
		return NPY_DTYPE(legacy_descr), true
	}
	if vm.PyErr_Occurred(ts) != nil {
		return nil, false
	}
	return nil, true
}

// _array_find_python_scalar_type returns the descriptor of a subclass of
// a Python scalar type (array_coercion.c's caller in common.c).
func _array_find_python_scalar_type(ts *vm.ThreadState, op vm.Value) *PyArray_Descr {
	if vm.PyFloat_Check(op) {
		return PyArray_DescrFromType(ts, NPY_DOUBLE)
	} else if vm.PyComplex_Check(op) {
		return PyArray_DescrFromType(ts, NPY_CDOUBLE)
	} else if vm.PyLong_Check(op) {
		return NPY_DT_SLOTS(&PyArray_PyLongDType).DiscoverDescrFromPyobject(ts, &PyArray_PyLongDType, op)
	}
	return nil
}

// find_scalar_descriptor discovers the descriptor of the scalar obj from a
// known DType (or nil) and the fixed DType (or nil).
func find_scalar_descriptor(ts *vm.ThreadState, fixed_DType, DType *PyArray_DTypeMeta, obj vm.Value) *PyArray_Descr {
	var descr *PyArray_Descr
	if DType == nil && fixed_DType == nil {
		/* No known DType and no fixed one means we go to object. */
		return PyArray_DescrFromType(ts, NPY_OBJECT)
	} else if DType == nil {
		/*
		 * If no DType is known/found, give the fixed give one a second
		 * chance.  This allows for example string, to call `str(obj)` to
		 * figure out the length for arbitrary objects.
		 */
		descr = NPY_DT_SLOTS(fixed_DType).DiscoverDescrFromPyobject(ts, fixed_DType, obj)
	} else {
		descr = NPY_DT_SLOTS(DType).DiscoverDescrFromPyobject(ts, DType, obj)
	}
	if descr == nil {
		return nil
	}
	if fixed_DType == nil {
		return descr
	}
	return PyArray_CastDescrToDType(ts, descr, fixed_DType)
}

// PyArray_Pack assigns value to the item at item of descr.
func PyArray_Pack(ts *vm.ThreadState, descr *PyArray_Descr, item dataptr, value vm.Value) int {
	if descr.TypeNum == NPY_OBJECT {
		/*
		 * We always have store objects directly, casting will lose some
		 * type information. Any other dtype discards the type information.
		 * TODO: For a Categorical[object] this path may be necessary?
		 */
		return NPY_DT_SLOTS(NPY_DTYPE(descr)).Setitem(ts, descr, value, item)
	}

	/* discover_dtype_from_pyobject includes a check for is_known_scalar_type */
	DType, ok := discover_dtype_from_pyobject(ts, value, nil, NPY_DTYPE(descr))
	if !ok {
		return -1
	}
	if DType == nil && PyArray_CheckExact(value) && PyArray_NDIM(asArray(value)) == 0 {
		/*
		 * WARNING: Do NOT relax the above `PyArray_CheckExact`, unless you
		 *          read the function doc NOTE carefully and understood it.
		 *
		 * NOTE: The ndim == 0 check should probably be an error, but
		 *       unfortunately. `arr.__float__()` works for 1 element arrays
		 *       so in some contexts we need to let it handled like a scalar.
		 *       (If we manage to deprecate the above, we can do that.)
		 */
		arr := asArray(value)
		if PyArray_DESCR(arr) == descr && !PyDataType_REFCHK(descr) {
			/* light-weight fast-path for when the descrs obviously matches */
			copy(item.bytes(descr.Elsize), PyArray_DATA(arr).bytes(descr.Elsize))
			return 0 /* success (it was an array-like) */
		}
		return npy_cast_raw_scalar_item(ts, PyArray_DESCR(arr), PyArray_DATA(arr), descr, item)
	}
	if DType == NPY_DTYPE(descr) || DType == nil {
		/* We can set the element directly (or at least will try to) */
		return NPY_DT_SLOTS(NPY_DTYPE(descr)).Setitem(ts, descr, value, item)
	}
	tmp_descr := NPY_DT_SLOTS(DType).DiscoverDescrFromPyobject(ts, DType, value)
	if tmp_descr == nil {
		return -1
	}
	data := dataptr{npy_alloc_buffer(npy_intp(tmp_descr.Elsize), PyDataType_REFCHK(tmp_descr)), 0}
	if NPY_DT_SLOTS(NPY_DTYPE(tmp_descr)).Setitem(ts, tmp_descr, value, data) < 0 {
		return -1
	}
	return npy_cast_raw_scalar_item(ts, tmp_descr, data, descr, item)
}

// update_shape updates the discovered shape; it returns -1 for a ragged
// array.
func update_shape(curr_ndim int, max_ndim *int, out_shape []npy_intp, new_ndim int,
	new_shape []npy_intp, sequence bool, flags *int) int {
	success := 0 /* unsuccessful if array is ragged */
	max_dims_reached := *flags&MAX_DIMS_WAS_REACHED != 0

	if curr_ndim+new_ndim > *max_ndim {
		success = -1
		/* Only update/check as many dims as possible, max_ndim is unchanged */
		new_ndim = *max_ndim - curr_ndim
	} else if !sequence && (*max_ndim != curr_ndim+new_ndim) {
		/*
		 * Sequences do not update max_ndim, otherwise shrink and check.
		 * This is depth first, so if it is already set, `out_shape` is filled.
		 */
		*max_ndim = curr_ndim + new_ndim
		/* If a shape was already set, this is also ragged */
		if max_dims_reached {
			success = -1
		}
	}
	for i := 0; i < new_ndim; i++ {
		curr_dim := out_shape[curr_ndim+i]
		new_dim := new_shape[i]

		if !max_dims_reached {
			out_shape[curr_ndim+i] = new_dim
		} else if new_dim != curr_dim {
			/* The array is ragged, and this dimension is unusable already */
			success = -1
			if !sequence {
				/* Remove dimensions that we cannot use: */
				*max_ndim -= new_ndim - i
			} else {
				/* max_ndim is usually not updated for sequences, so set now: */
				*max_ndim = curr_ndim
			}
			break
		}
	}
	if !sequence {
		*flags |= MAX_DIMS_WAS_REACHED
	}
	return success
}

func npy_new_coercion_cache(converted_obj, arr_or_sequence vm.Value, sequence bool,
	next_ptr ***coercion_cache_obj, ndim int) int {
	cache := &coercion_cache_obj{
		converted_obj:   converted_obj,
		arr_or_sequence: arr_or_sequence,
		sequence:        sequence,
		depth:           ndim,
	}
	**next_ptr = cache
	*next_ptr = &cache.next
	return 0
}

// npy_unlink_coercion_cache unlinks current and returns the next item.
func npy_unlink_coercion_cache(current *coercion_cache_obj) *coercion_cache_obj {
	return current.next
}

// npy_free_coercion_cache frees the cache.
func npy_free_coercion_cache(next *coercion_cache_obj) {}

func handle_promotion(ts *vm.ThreadState, out_descr **PyArray_Descr, descr *PyArray_Descr,
	fixed_DType *PyArray_DTypeMeta, flags *int) int {
	if *out_descr == nil {
		*out_descr = descr
		return 0
	}
	new_descr := PyArray_PromoteTypes(ts, descr, *out_descr)
	if new_descr == nil {
		if fixed_DType != nil || vm.PyErr_ExceptionMatches(ts, vm.PyExc_FutureWarning) ||
			vm.PyErr_ExceptionMatches(ts, vm.PyExc_NotImplementedError) {
			/*
			 * If a DType is fixed, promotion must not fail. Do not catch
			 * FutureWarning (raised for string+numeric promotions). We could
			 * only catch TypeError here or even always raise the error.
			 */
			return -1
		}
		vm.PyErr_Clear(ts)
		*flags |= PROMOTION_FAILED
		/* Continue with object, since we may need the dimensionality */
		new_descr = PyArray_DescrFromType(ts, NPY_OBJECT)
		if new_descr == nil {
			return -1
		}
	}
	*out_descr = new_descr
	return 0
}

func handle_scalar(ts *vm.ThreadState, obj vm.Value, curr_dims int, max_dims *int,
	out_descr **PyArray_Descr, out_shape []npy_intp, fixed_DType *PyArray_DTypeMeta,
	flags *int, DType *PyArray_DTypeMeta) int {
	if update_shape(curr_dims, max_dims, out_shape, 0, nil, false, flags) < 0 {
		*flags |= FOUND_RAGGED_ARRAY
		return *max_dims
	}
	if *flags&DESCRIPTOR_WAS_SET != 0 {
		/* no need to do any promotion */
		return *max_dims
	}
	/* This is a scalar, so find the descriptor */
	descr := find_scalar_descriptor(ts, fixed_DType, DType, obj)
	if descr == nil {
		return -1
	}
	if handle_promotion(ts, out_descr, descr, fixed_DType, flags) < 0 {
		return -1
	}
	return *max_dims
}

func find_descriptor_from_array(ts *vm.ThreadState, arr *PyArrayObject, DType *PyArray_DTypeMeta,
	out_descr **PyArray_Descr) int {
	*out_descr = nil

	if DType == nil {
		*out_descr = PyArray_DESCR(arr)
		return 0
	}
	if NPY_DT_is_parametric(DType) && PyArray_ISOBJECT(arr) {
		return notTranslated(ts, "find_descriptor_from_array (object arrays to parametric DTypes)")
	} else if DType.TypeNum == NPY_DATETIME && PyArray_ISSTRING(arr) {
		return notTranslated(ts, "find_string_array_datetime64_type")
	}
	/*
	 * If this is not an object array figure out the dtype cast,
	 * or simply use the returned DType.
	 */
	*out_descr = PyArray_CastDescrToDType(ts, PyArray_DESCR(arr), DType)
	if *out_descr == nil {
		return -1
	}
	return 0
}

// PyArray_DiscoverDTypeAndShape_Recursive discovers the dtype and shape of
// obj at depth curr_dims; it returns the new max_dims, or -1 on error.
func PyArray_DiscoverDTypeAndShape_Recursive(ts *vm.ThreadState, obj vm.Value, curr_dims, max_dims int,
	out_descr **PyArray_Descr, out_shape []npy_intp, coercion_cache_tail_ptr ***coercion_cache_obj,
	fixed_DType *PyArray_DTypeMeta, flags *int, copyMode int) int {
	var arr *PyArrayObject

	/*
	 * The first step is to find the DType class if it was not provided,
	 * alternatively we have to find out that this is not a scalar at all
	 * (which could fail and lead us to `object` dtype).
	 */
	if *flags&DISCOVER_STRINGS_AS_SEQUENCES != 0 {
		return notTranslated(ts, "PyArray_DiscoverDTypeAndShape_Recursive (strings as sequences)")
	}

	/* The DType may be fixed or obj is a known scalar */
	DType, ok := discover_dtype_from_pyobject(ts, obj, flags, fixed_DType)
	if !ok {
		return -1
	} else if DType != nil {
		max_dims = handle_scalar(ts, obj, curr_dims, &max_dims, out_descr, out_shape, fixed_DType, flags, DType)
		return max_dims
	}

	/*
	 * At this point we expect to find either a sequence, or an array-like.
	 * Although it is still possible that this fails and we have to use
	 * `object`.
	 */
	if PyArray_Check(obj) {
		arr = asArray(obj)
	} else {
		var requested_descr *PyArray_Descr
		if *flags&DESCRIPTOR_WAS_SET != 0 {
			/* __array__ may be passed the requested descriptor if provided */
			requested_descr = *out_descr
		}
		was_copied_by__array__ := 0
		arrv := _array_from_array_like(ts, obj,
			requested_descr, false, copyMode, &was_copied_by__array__)
		if arrv.IsNULL() {
			return -1
		} else if vm.Is(arrv, vm.Py_NotImplemented) {
			arr = nil
		} else {
			arr = asArray(arrv)
		}
		if was_copied_by__array__ == 1 {
			*flags |= COPY_WAS_CREATED_BY__ARRAY__
		}
	}
	if arr != nil {
		/*
		 * This is an array object which will be added to the cache, keeps
		 * the reference to the array alive (takes ownership).
		 */
		if npy_new_coercion_cache(obj, arrayValue(arr), false, coercion_cache_tail_ptr, curr_dims) < 0 {
			return -1
		}

		if curr_dims == 0 {
			/*
			 * Special case for reverse broadcasting, ignore max_dims if this
			 * is a single array-like object; needed for PyArray_CopyObject.
			 */
			copy(out_shape, PyArray_DIMS(arr))
			max_dims = PyArray_NDIM(arr)
		} else if update_shape(curr_dims, &max_dims, out_shape, PyArray_NDIM(arr), PyArray_DIMS(arr), false, flags) < 0 {
			*flags |= FOUND_RAGGED_ARRAY
			return max_dims
		}

		if *flags&DESCRIPTOR_WAS_SET != 0 {
			return max_dims
		}
		/*
		 * For arrays we may not just need to cast the dtype to the user
		 * provided fixed_DType. If this is an object array, the elements
		 * may need to be inspected individually.
		 * Note, this finds the descriptor of the array first and only then
		 * promotes here (different associativity).
		 */
		var cast_descr *PyArray_Descr
		if find_descriptor_from_array(ts, arr, fixed_DType, &cast_descr) < 0 {
			return -1
		}
		if cast_descr == nil {
			/* object array with no elements, no need to promote/adjust. */
			return max_dims
		}
		if handle_promotion(ts, out_descr, cast_descr, fixed_DType, flags) < 0 {
			return -1
		}
		return max_dims
	}

	/*
	 * The last step is to assume the input should be handled as a sequence
	 * and to handle it recursively. That is, unless we have hit the
	 * dimension limit.
	 */
	is_sequence := vm.PySequence_Check(obj)
	if is_sequence {
		is_sequence = vm.PySequence_Size(ts, obj) >= 0
		if !is_sequence {
			/* NOTE: There may be other exceptions that should be raised */
			if vm.PyErr_ExceptionMatches(ts, vm.PyExc_RecursionError) ||
				vm.PyErr_ExceptionMatches(ts, vm.PyExc_MemoryError) {
				/*
				 * Consider these unrecoverable errors, continuing execution
				 * might crash the interpreter.
				 */
				return -1
			}
			vm.PyErr_Clear(ts)
		}
	}
	if *flags&DISCOVER_TUPLES_AS_ELEMENTS != 0 && vm.PyTuple_Check(obj) {
		is_sequence = false
	}
	if curr_dims == max_dims || !is_sequence {
		/* Clear any PySequence_Size error which would corrupts further calls */
		max_dims = handle_scalar(ts, obj, curr_dims, &max_dims, out_descr, out_shape, fixed_DType, flags, nil)
		if is_sequence {
			/* Flag as ragged or too deep array */
			*flags |= FOUND_RAGGED_ARRAY
		}
		return max_dims
	}

	/* Ensure we have a sequence */
	seq := vm.PySequence_Fast(ts, obj, "Could not convert object to sequence")
	if seq.IsNULL() {
		/*
		 * Specifically do not fail on things that look like a dictionary,
		 * instead treat them as scalar.
		 */
		if vm.PyErr_ExceptionMatches(ts, vm.PyExc_KeyError) {
			vm.PyErr_Clear(ts)
			max_dims = handle_scalar(ts, obj, curr_dims, &max_dims, out_descr, out_shape, fixed_DType, flags, nil)
			return max_dims
		}
		return -1
	}
	/* The cache takes ownership of the sequence here. */
	if npy_new_coercion_cache(obj, seq, true, coercion_cache_tail_ptr, curr_dims) < 0 {
		return -1
	}

	objects := vm.PySequence_Fast_ITEMS(seq)
	size := npy_intp(len(objects))

	if update_shape(curr_dims, &max_dims, out_shape, 1, []npy_intp{size}, true, flags) < 0 {
		/* But do update, if there this is a ragged case */
		*flags |= FOUND_RAGGED_ARRAY
		return max_dims
	}
	if size == 0 {
		/* If the sequence is empty, this must be the last dimension */
		*flags |= MAX_DIMS_WAS_REACHED
		return curr_dims + 1
	}

	/* Allow keyboard interrupts. See gh issue 18117. */
	if vm.PyErr_CheckSignals(ts) < 0 {
		return -1
	}

	/*
	 * For a sequence we need to make a copy of the final aggregate anyway.
	 * There's no need to pass explicit `copy=True`, so we switch
	 * to `copy=None` (copy if needed).
	 */
	if copyMode == 1 {
		copyMode = -1
	}

	/* Recursive call for each sequence item */
	for i := npy_intp(0); i < size; i++ {
		max_dims = PyArray_DiscoverDTypeAndShape_Recursive(ts, objects[i], curr_dims+1, max_dims,
			out_descr, out_shape, coercion_cache_tail_ptr, fixed_DType, flags, copyMode)
		if max_dims < 0 {
			return -1
		}
	}
	return max_dims
}

// PyArray_DiscoverDTypeAndShape discovers the dtype and shape of obj; it
// returns the number of dimensions, or -1 on error.
func PyArray_DiscoverDTypeAndShape(ts *vm.ThreadState, obj vm.Value, max_dims int, out_shape []npy_intp,
	coercion_cache **coercion_cache_obj, fixed_DType *PyArray_DTypeMeta, requested_descr *PyArray_Descr,
	out_descr **PyArray_Descr, copyMode int, was_copied_by__array__ *int) int {
	coercion_cache_head := coercion_cache
	flags := 0

	if requested_descr != nil {
		*out_descr = requested_descr
		flags |= DESCRIPTOR_WAS_SET
	}

	/*
	 * Call the recursive function, the setup for this may need expanding
	 * to handle caching better.
	 */

	/* Legacy discovery flags */
	if requested_descr != nil {
		if requested_descr.TypeNum == NPY_STRING && requested_descr.Type == 'c' {
			/* Character dtype variation of string (should be deprecated...) */
			flags |= DISCOVER_STRINGS_AS_SEQUENCES
		} else if requested_descr.TypeNum == NPY_VOID &&
			(!legacyDescr(requested_descr).Names.IsNULL() || legacyDescr(requested_descr).Subarray != nil) {
			/* Void is a chimera, in that it may or may not be structured... */
			flags |= DISCOVER_TUPLES_AS_ELEMENTS
		}
	}

	tail := coercion_cache
	ndim := PyArray_DiscoverDTypeAndShape_Recursive(ts, obj, 0, max_dims, out_descr, out_shape, &tail,
		fixed_DType, &flags, copyMode)
	if ndim < 0 {
		goto fail
	}

	if was_copied_by__array__ != nil && flags&COPY_WAS_CREATED_BY__ARRAY__ != 0 {
		*was_copied_by__array__ = 1
	}

	if flags&FOUND_RAGGED_ARRAY != 0 {
		/*
		 * If max-dims was reached and the dimensions reduced, this is ragged.
		 * Otherwise, we merely reached the maximum dimensions, which is
		 * slightly different. This happens for example for `[1, [2, 3]]`
		 * where the maximum dimensions is 1, but then a sequence found.
		 *
		 * In this case we need to inform the user and clean out the cache
		 * since it may be too deep.
		 */

		/* Handle reaching the maximum depth differently: */
		too_deep := ndim == max_dims

		if fixed_DType == nil || fixed_DType.TypeNum != NPY_OBJECT {
			/* Only object DType supports ragged cases unify error */
			if !too_deep {
				shape := PyArray_IntTupleFromIntp(ndim, out_shape)
				vm.PyErr_Format(ts, vm.PyExc_ValueError,
					"setting an array element with a sequence. The requested array has an inhomogeneous shape after %d dimensions. The detected shape was %R + inhomogeneous part.",
					ndim, shape)
			} else {
				vm.PyErr_Format(ts, vm.PyExc_ValueError,
					"setting an array element with a sequence. The requested array would exceed the maximum number of dimension of %d.",
					max_dims)
			}
			goto fail
		}

		/*
		 * If the array is ragged, the cache may be too deep, so clean it.
		 * The cache is left at the same depth as the array though.
		 */
		next_ptr := coercion_cache_head
		current := *coercion_cache_head /* item to check */
		for current != nil {
			if current.depth > ndim {
				/* delete "next" cache item and advanced it (unlike later) */
				current = npy_unlink_coercion_cache(current)
				continue
			}
			/* advance both prev and next, and set prev->next to new item */
			*next_ptr = current
			next_ptr = &current.next
			current = current.next
		}
		*next_ptr = nil
	}
	/* We could check here for max-ndims being reached as well */

	if requested_descr != nil {
		/* descriptor was provided, we did not accidentally change it */
	} else if *out_descr == nil {
		/*
		 * When the object contained no elements (sequence of length zero),
		 * the no descriptor may have been found. When a DType was requested
		 * we use it to define the output dtype.
		 * Otherwise, out_descr will remain NULL and the caller has to set
		 * the correct default.
		 */
		if fixed_DType != nil {
			*out_descr = NPY_DT_SLOTS(fixed_DType).DefaultDescr(ts, fixed_DType)
			if *out_descr == nil {
				goto fail
			}
		}
	}
	return ndim

fail:
	npy_free_coercion_cache(*coercion_cache_head)
	*coercion_cache_head = nil
	*out_descr = nil
	return -1
}

// PyArray_PromoteTypes returns the descriptor both type1 and type2 can be
// safely cast to (convert_datatype.c).
func PyArray_PromoteTypes(ts *vm.ThreadState, type1, type2 *PyArray_Descr) *PyArray_Descr {
	/* Fast path for identical inputs (NOTE: This path preserves metadata!) */
	if type1 == type2 &&
		/*
		 * Short-cut for legacy/builtin dtypes except void, since void has
		 * no reliable byteorder.  Note: This path preserves metadata!
		 */
		NPY_DT_is_legacy(NPY_DTYPE(type1)) &&
		PyArray_ISNBO(type1.Byteorder) && type1.TypeNum != NPY_VOID {
		return type1
	}

	common_dtype := PyArray_CommonDType(ts, NPY_DTYPE(type1), NPY_DTYPE(type2))
	if common_dtype == nil {
		return nil
	}

	if !NPY_DT_is_parametric(common_dtype) {
		/* Note that this path loses all metadata */
		return NPY_DT_SLOTS(common_dtype).DefaultDescr(ts, common_dtype)
	}
	return notTranslatedDescr(ts, "PyArray_PromoteTypes (parametric DTypes)")
}

// PyArray_CommonDType returns the common DType of dtype1 and dtype2
// (common_dtype.c).
func PyArray_CommonDType(ts *vm.ThreadState, dtype1, dtype2 *PyArray_DTypeMeta) *PyArray_DTypeMeta {
	if dtype1 == dtype2 {
		return dtype1
	}

	common_dtype := NPY_DT_SLOTS(dtype1).CommonDtype(ts, dtype1, dtype2)
	if common_dtype == notImplementedDType {
		common_dtype = NPY_DT_SLOTS(dtype2).CommonDtype(ts, dtype2, dtype1)
	}
	if common_dtype == nil {
		return nil
	}
	if common_dtype == notImplementedDType {
		vm.PyErr_Format(ts, vm.AsType(npy_state(ts).Pydata.DTypePromotionError),
			"The DTypes %S and %S do not have a common DType. For example they cannot be stored in a single array unless the dtype is `object`.",
			dtypeValue(dtype1), dtypeValue(dtype2))
		return nil
	}
	return common_dtype
}

// PyArray_CastDescrToDType returns the descriptor of given_DType that
// descr casts to (convert_datatype.c).
func PyArray_CastDescrToDType(ts *vm.ThreadState, descr *PyArray_Descr, given_DType *PyArray_DTypeMeta) *PyArray_Descr {
	if NPY_DTYPE(descr) == given_DType {
		return descr
	}
	if !NPY_DT_is_parametric(given_DType) && !NPY_DT_is_abstract(given_DType) {
		/*
		 * Don't actually do anything, the default is always the result
		 * of any cast.
		 */
		return NPY_DT_SLOTS(given_DType).DefaultDescr(ts, given_DType)
	}
	if vm.PyObject_TypeCheck(descrValue(descr), &given_DType.TypeObject) {
		return descr
	}
	return notTranslatedDescr(ts, "PyArray_CastDescrToDType (PyArray_GetCastingImpl)")
}

// npy_cast_raw_scalar_item casts one item (array_coercion.c).
func npy_cast_raw_scalar_item(ts *vm.ThreadState, from_descr *PyArray_Descr, from_item dataptr,
	to_descr *PyArray_Descr, to_item dataptr) int {
	return notTranslated(ts, "npy_cast_raw_scalar_item (PyArray_GetDTypeTransferFunction)")
}

// _array_from_array_like checks for the buffer protocol,
// __array_struct__, __array_interface__ and __array__, and converts op
// with the first it has (ctors.c). It returns the array, NotImplemented
// if op is not array-like, or NULL with an error set.
func _array_from_array_like(ts *vm.ThreadState, op vm.Value,
	requested_dtype *PyArray_Descr, writeable bool,
	copy int, was_copied_by__array__ *int) vm.Value {
	/*
	 * If op supports the PEP 3118 buffer interface.
	 * We skip bytes and unicode since they are considered scalars. Unicode
	 * would fail but bytes would be incorrectly converted to a uint8 array.
	 */
	// orochi: _array_from_buffer_3118, PyArray_FromStructInterface and
	// PyArray_FromInterface are not translated yet; they raise.
	if vm.PyObject_CheckBuffer(op) && !vm.PyBytes_Check(op) && !vm.PyUnicode_Check(op) {
		return notTranslatedValue(ts, "_array_from_buffer_3118")
	}
	for _, name := range []string{"__array_struct__", "__array_interface__"} {
		if vm.PyObject_HasAttrWithError(ts, op, vm.ValueOf(vm.PyUnicode_InternFromString(ts, name))) == 1 {
			return notTranslatedValue(ts, "_array_from_array_like ("+name+")")
		}
	}
	if vm.PyErr_Occurred(ts) != nil {
		return vm.NULL
	}

	tmp := PyArray_FromArrayAttr_int(ts, op, requested_dtype, copy, was_copied_by__array__)
	if tmp.IsNULL() {
		return vm.NULL
	}

	if !vm.Is(tmp, vm.Py_NotImplemented) {
		if writeable &&
			PyArray_FailUnlessWriteable(ts, asArray(tmp),
				"array interface object") < 0 {
			return vm.NULL
		}
		return tmp
	}

	return vm.Py_NotImplemented
}

// check_or_clear_and_warn_error_if_due_to_copy_kwarg checks whether the
// error of a call of __array__ came from passing copy=, and if so clears
// it and warns (ctors.c). It returns -1 if the error is still set (or a
// new one is), 0 if it was cleared.
func check_or_clear_and_warn_error_if_due_to_copy_kwarg(ts *vm.ThreadState, kwnames *vm.TupleObject) int {
	if kwnames == nil {
		return -1 /* didn't pass kwnames, can't possibly be the reason */
	}
	if !vm.PyErr_ExceptionMatches(ts, vm.PyExc_TypeError) {
		return -1
	}

	/*
	 * In most cases, if we fail, we assume the error was unrelated to the
	 * copy kwarg and simply restore the original one.
	 */
	exc := vm.PyErr_GetRaisedException(ts)
	str_value := vm.PyObject_Str(ts, exc)
	if str_value.IsNULL() {
		vm.PyErr_SetRaisedException(ts, exc)
		return -1
	}
	copy_kwarg_unsupported := vm.PyUnicode_Contains(ts,
		str_value, npy_state(ts).Str.array_err_msg_substr)
	if copy_kwarg_unsupported == -1 {
		vm.PyErr_SetRaisedException(ts, exc)
		return -1
	}
	if copy_kwarg_unsupported != 0 {
		/*
		 * TODO: As of now NumPy 2.0, the this warning is only triggered with
		 *       `copy=False` allowing downstream to not notice it.
		 */
		if vm.PyErr_WarnEx(ts, vm.PyExc_DeprecationWarning,
			"__array__ implementation doesn't accept a copy keyword, "+
				"so passing copy=False failed. __array__ must implement "+
				"'dtype' and 'copy' keyword arguments. "+
				"To learn more, see the migration guide "+
				"https://numpy.org/devdocs/numpy_2_0_migration_guide.html"+
				"#adapting-to-changes-in-the-copy-keyword", 1) < 0 {
			return -1
		}
		return 0
	}

	vm.PyErr_SetRaisedException(ts, exc)
	return -1
}

// PyArray_FromArrayAttr_int checks for an __array__ attribute and calls
// it when it exists (ctors.c).
//
// For copy == -1 it passes `op.__array__(copy=None)`, for copy == 0,
// `op.__array__(copy=False)`, and for copy == 1, `op.__array__(copy=True)`.
// was_copied_by__array__ is set to 1 if it can be assumed that a copy was
// made by the implementor. It returns NotImplemented if `__array__` is not
// defined or a NumPy array (or subclass), NULL on error.
func PyArray_FromArrayAttr_int(ts *vm.ThreadState, op vm.Value, descr *PyArray_Descr, copy int,
	was_copied_by__array__ *int) vm.Value {
	var array_meth vm.Value

	if PyArray_LookupSpecial_OnInstance(ts,
		op, npy_state(ts).Str.array, &array_meth) < 0 {
		return vm.NULL
	} else if array_meth.IsNULL() {
		return vm.Py_NotImplemented
	}

	if vm.PyType_Check(op) && vm.PyObject_HasAttrWithError(ts, array_meth,
		vm.ValueOf(vm.PyUnicode_InternFromString(ts, "__get__"))) == 1 {
		/*
		 * If the input is a class `array_meth` may be a property-like object.
		 * This cannot be interpreted as an array (called), but is a valid.
		 * Trying `array_meth.__call__()` on this should not be useful.
		 * (Needed due to the lookup being on the instance rather than type)
		 */
		return vm.Py_NotImplemented
	}

	var arguments []vm.Value
	var kwnames *vm.TupleObject

	if descr != nil {
		arguments = append(arguments, descrValue(descr))
	}
	nargs := len(arguments)

	/*
	 * Only if the value of `copy` isn't the default one, we try to pass it
	 * along; for backwards compatibility we then retry if it fails because the
	 * signature of the __array__ method being called does not have `copy`.
	 */
	if copy != -1 {
		kwnames = vm.ObjectOf[vm.TupleObject](npy_state(ts).Pydata.kwnames_is_copy)
		if copy == 1 {
			arguments = append(arguments, vm.Py_True)
		} else {
			arguments = append(arguments, vm.Py_False)
		}
	}

	must_copy_but_copy_kwarg_unimplemented := false
	new := vm.PyObject_Vectorcall(ts, array_meth, arguments, kwnames)
	if new.IsNULL() {
		if check_or_clear_and_warn_error_if_due_to_copy_kwarg(ts, kwnames) < 0 {
			/* Error was not cleared (or a new error set) */
			return vm.NULL
		}
		if copy == 0 {
			/* Cannot possibly avoid a copy, so error out. */
			vm.PyErr_SetString(ts, vm.PyExc_ValueError, npy_no_copy_err_msg)
			return vm.NULL
		}
		/*
		 * The error seems to have been due to passing copy.  We try to see
		 * more precisely what the message is and may try again.
		 */
		must_copy_but_copy_kwarg_unimplemented = true
		new = vm.PyObject_Vectorcall(ts, array_meth, arguments[:nargs], nil)
		if new.IsNULL() {
			return vm.NULL
		}
	}

	if !PyArray_Check(new) {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError,
			"object __array__ method not "+
				"producing an array")
		return vm.NULL
	}
	/* TODO: Remove was_copied_by__array__ argument */
	if was_copied_by__array__ != nil && copy == 1 &&
		!must_copy_but_copy_kwarg_unimplemented {
		/* We can assume that a copy was made */
		*was_copied_by__array__ = 1
	}

	return new
}

// PyArray_AdaptDescriptorToArray adapts descr (or dtype's default
// descriptor) to the array arr: a flexible requested dtype takes its size
// from arr's contents.
func PyArray_AdaptDescriptorToArray(ts *vm.ThreadState, arr *PyArrayObject, dtype *PyArray_DTypeMeta,
	descr *PyArray_Descr) *PyArray_Descr {
	/* If the requested dtype is flexible, adapt it */
	var new_descr *PyArray_Descr

	if dtype != nil && descr != nil {
		/* descr was given and no special logic, return (call not necessary) */
		return descr
	}
	if dtype == nil {
		PyArray_ExtractDTypeAndDescriptor(descr, &new_descr, &dtype)
		if new_descr != nil {
			return new_descr
		}
	}

	res := find_descriptor_from_array(ts, arr, dtype, &new_descr)
	if res < 0 {
		return nil
	}
	if new_descr == nil {
		/* This is an object array but contained no elements, use default */
		new_descr = NPY_DT_SLOTS(dtype).DefaultDescr(ts, dtype)
	}
	return new_descr
}
