// Translates the cast-safety part of numpy/_core/src/multiarray/
// convert_datatype.c and PyArray_PromoteDTypeSequence of common_dtype.c of
// NumPy 2.5.5: the casting implementations between the translated numeric
// DTypes, their resolve_descriptors, and PyArray_ResultType.
//
// orochi:
//   - PyArray_InitializeNumericCasts registers the casts between the
//     translated DTypes (bool, int64, float64) only, with the strided
//     loops of PyArray_GetStridedNumericCastFn
//     (lowlevel_strided_loops_c.go).

package core

import (
	"github.com/i2y/orochi/internal/vm"
)

// NPY_DT_CALL_ensure_canonical and NPY_DT_CALL_default_descr
// (dtypemeta.h).
func NPY_DT_CALL_ensure_canonical(ts *vm.ThreadState, descr *PyArray_Descr) *PyArray_Descr {
	return NPY_DT_SLOTS(NPY_DTYPE(descr)).EnsureCanonical(ts, descr)
}

func NPY_DT_CALL_default_descr(ts *vm.ThreadState, dtype *PyArray_DTypeMeta) *PyArray_Descr {
	return NPY_DT_SLOTS(dtype).DefaultDescr(ts, dtype)
}

// NPY_DT_CALL_common_dtype (dtypemeta.h).
func NPY_DT_CALL_common_dtype(ts *vm.ThreadState, dtype1, dtype2 *PyArray_DTypeMeta) *PyArray_DTypeMeta {
	return NPY_DT_SLOTS(dtype1).CommonDtype(ts, dtype1, dtype2)
}

// PyArray_MinCastSafety finds the minimal cast safety level given two
// cast-levels as input.
func PyArray_MinCastSafety(casting1, casting2 NPY_CASTING) NPY_CASTING {
	if casting1 < 0 || casting2 < 0 {
		return -1
	}
	both_same_casting := casting1 & casting2 & NPY_SAME_VALUE_CASTING_FLAG
	casting1 &^= NPY_SAME_VALUE_CASTING_FLAG
	casting2 &^= NPY_SAME_VALUE_CASTING_FLAG
	/* larger casting values are less safe */
	if casting1 > casting2 {
		return casting1 | both_same_casting
	}
	return casting2 | both_same_casting
}

// PyArray_GetCastingImpl fetches the casting implementation from one
// DType to another: a PyArrayMethodObject, None, or NULL on error.
func PyArray_GetCastingImpl(ts *vm.ThreadState, from, to *PyArray_DTypeMeta) vm.Value {
	var res vm.Value
	if from == to {
		if NPY_DT_SLOTS(from).WithinDtypeCastingimpl != nil {
			res = vm.ValueOf(NPY_DT_SLOTS(from).WithinDtypeCastingimpl)
		}
	} else if r, ok := NPY_DT_SLOTS(from).Castingimpls[to]; ok {
		res = r
	}
	if !res.IsNULL() {
		return res
	}
	return ensure_castingimpl_exists(ts, from, to)
}

func ensure_castingimpl_exists(ts *vm.ThreadState, from, to *PyArray_DTypeMeta) vm.Value {
	if r, ok := NPY_DT_SLOTS(from).Castingimpls[to]; ok {
		return r
	}
	res := create_casting_impl(ts, from, to)
	if res.IsNULL() {
		return vm.NULL
	}
	if NPY_DT_SLOTS(from).Castingimpls == nil {
		NPY_DT_SLOTS(from).Castingimpls = map[*PyArray_DTypeMeta]vm.Value{}
	}
	NPY_DT_SLOTS(from).Castingimpls[to] = res
	if from == to && vm.Is(res, vm.Py_None) {
		vm.PyErr_Format(ts, vm.PyExc_RuntimeError,
			"Internal NumPy error, within-DType cast missing for %S!", dtypeValue(from))
		return vm.NULL
	}
	return res
}

// create_casting_impl creates a cast that was not registered.
// orochi: the legacy casts of user DTypes and the casts to and from
// object, strings and void are not translated; the casts of the
// abstract DTypes do not exist (None), as in C.
func create_casting_impl(ts *vm.ThreadState, from, to *PyArray_DTypeMeta) vm.Value {
	if NPY_DT_is_abstract(from) || NPY_DT_is_abstract(to) {
		return vm.Py_None
	}
	if translatedLegacyDType(from) && translatedLegacyDType(to) {
		/* All casts between the translated DTypes are registered. */
		return vm.Py_None
	}
	return notTranslatedValue(ts, "create_casting_impl")
}

// _get_cast_safety_from_castingimpl returns the safety of the cast
// castingimpl implements from from to to (which may be NULL).
func _get_cast_safety_from_castingimpl(ts *vm.ThreadState, castingimpl *PyArrayMethodObject,
	dtypes []*PyArray_DTypeMeta, from, to *PyArray_Descr, view_offset *npy_intp) NPY_CASTING {
	descrs := []*PyArray_Descr{from, to}
	out_descrs := make([]*PyArray_Descr, 2)

	*view_offset = NPY_MIN_INTP
	casting := castingimpl.ResolveDescriptors(ts,
		castingimpl, dtypes, descrs, out_descrs, view_offset)
	if casting < 0 {
		return -1
	}
	/* The returned descriptors may not match, requiring a second check */
	if out_descrs[0] != descrs[0] {
		from_offset := NPY_MIN_INTP
		from_casting := PyArray_GetCastInfo(ts, descrs[0], out_descrs[0], nil, &from_offset)
		casting = PyArray_MinCastSafety(casting, from_casting)
		if from_offset != *view_offset {
			/* `view_offset` differs: The multi-step cast cannot be a view. */
			*view_offset = NPY_MIN_INTP
		}
		if casting < 0 {
			return casting
		}
	}
	if descrs[1] != nil && out_descrs[1] != descrs[1] {
		from_offset := NPY_MIN_INTP
		from_casting := PyArray_GetCastInfo(ts, descrs[1], out_descrs[1], nil, &from_offset)
		casting = PyArray_MinCastSafety(casting, from_casting)
		if from_offset != *view_offset {
			/* `view_offset` differs: The multi-step cast cannot be a view. */
			*view_offset = NPY_MIN_INTP
		}
	}
	return casting
}

// PyArray_GetCastInfo returns the cast safety from from to to (or to
// to_dtype when to is NULL), or -1 on error or if the cast is not
// possible.
func PyArray_GetCastInfo(ts *vm.ThreadState, from, to *PyArray_Descr, to_dtype *PyArray_DTypeMeta,
	view_offset *npy_intp) NPY_CASTING {
	if to != nil {
		to_dtype = NPY_DTYPE(to)
	}
	meth := PyArray_GetCastingImpl(ts, NPY_DTYPE(from), to_dtype)
	if meth.IsNULL() {
		return -1
	}
	if vm.Is(meth, vm.Py_None) {
		return -1
	}

	castingimpl := vm.ObjectOf[PyArrayMethodObject](meth)
	dtypes := []*PyArray_DTypeMeta{NPY_DTYPE(from), to_dtype}
	return _get_cast_safety_from_castingimpl(ts, castingimpl, dtypes, from, to, view_offset)
}

// PyArray_CheckCastSafety checks whether a cast is safe enough: 1 if it
// is, 0 if not, -1 on error.
func PyArray_CheckCastSafety(ts *vm.ThreadState, casting NPY_CASTING,
	from, to *PyArray_Descr, to_dtype *PyArray_DTypeMeta) int {
	if to != nil {
		to_dtype = NPY_DTYPE(to)
	}
	meth := PyArray_GetCastingImpl(ts, NPY_DTYPE(from), to_dtype)
	if meth.IsNULL() {
		return -1
	}
	if vm.Is(meth, vm.Py_None) {
		return -1
	}
	castingimpl := vm.ObjectOf[PyArrayMethodObject](meth)

	if PyArray_MinCastSafety(castingimpl.Casting, casting) == casting {
		return 1
	}

	dtypes := []*PyArray_DTypeMeta{NPY_DTYPE(from), to_dtype}
	var view_offset npy_intp
	safety := _get_cast_safety_from_castingimpl(ts, castingimpl, dtypes, from, to, &view_offset)
	if safety < 0 {
		return -1
	}
	if PyArray_MinCastSafety(safety, casting) == casting {
		return 1
	}
	return 0
}

// PyArray_SafeCast checks whether a cast is safe enough with
// minimum_safety: 1 if it is, 0 if not, -1 on error.
func PyArray_SafeCast(ts *vm.ThreadState, type1, type2 *PyArray_Descr,
	view_offset *npy_intp, minimum_safety NPY_CASTING, ignore_error bool) npy_intp {
	if type1 == type2 {
		*view_offset = 0
		return 1
	}

	safety := PyArray_GetCastInfo(ts, type1, type2, nil, view_offset)
	if safety < 0 {
		if ignore_error {
			vm.PyErr_Clear(ts)
			return 0
		}
		return -1
	}
	if PyArray_MinCastSafety(safety, minimum_safety) == minimum_safety {
		return 1
	}
	return 0
}

// dtype_kind_to_ordering orders the kinds for same-kind casting.
func dtype_kind_to_ordering(kind byte) int {
	switch kind {
	/* Boolean kind */
	case 'b':
		return 0
	/* Unsigned int kind */
	case 'u':
		return 1
	/* Signed int kind */
	case 'i':
		return 2
	/* Float kind */
	case 'f':
		return 4
	/* Complex kind */
	case 'c':
		return 5
	/* String kind */
	case 'S', 'a':
		return 6
	/* Unicode kind */
	case 'U':
		return 7
	/* Void kind */
	case 'V':
		return 8
	/* Object kind */
	case 'O':
		return 9
	/* Anything else */
	default:
		return -1
	}
}

// PyArray_CanCastTypeTo reports whether from can be cast to to under
// casting.
func PyArray_CanCastTypeTo(ts *vm.ThreadState, from, to *PyArray_Descr, casting NPY_CASTING) bool {
	to_dtype := NPY_DTYPE(to)

	/*
	 * NOTE: This code supports U and S, this is identical to the code
	 *       in `ctors.c` which does not allow these dtypes to be attached
	 *       to an array. Unlike the code for `np.array(..., dtype=)`
	 *       which uses `PyArray_ExtractDTypeAndDescriptor` it rejects "m8"
	 *       as a flexible dtype instance representing a DType.
	 */
	if PyDataType_ISUNSIZED(to) && PyDataType_SUBARRAY(to) == nil {
		to = nil /* consider mainly S0 and U0 as S and U */
	}

	is_valid := PyArray_CheckCastSafety(ts, casting, from, to, to_dtype)
	/* Clear any errors and consider this unsafe (should likely be changed) */
	if is_valid < 0 {
		vm.PyErr_Clear(ts)
		return false
	}
	return is_valid != 0
}

// can_cast_pyscalar_scalar_to: the casting check of a Python scalar
// (flags says which) to the legacy descriptor to.
func can_cast_pyscalar_scalar_to(ts *vm.ThreadState, flags int, to *PyArray_Descr, casting NPY_CASTING) bool {
	/*
	 * This function only works reliably for legacy (NumPy dtypes).
	 * If we end up here for a non-legacy DType, it is a bug.
	 */

	/*
	 * Quickly check for the typical numeric cases, where the casting rules
	 * can be hardcoded fairly easily.
	 */
	if PyDataType_ISCOMPLEX(to) {
		return true
	} else if PyDataType_ISFLOAT(to) {
		if flags&NPY_ARRAY_WAS_PYTHON_COMPLEX != 0 {
			return casting == NPY_UNSAFE_CASTING || casting&NPY_SAME_VALUE_CASTING_FLAG > 0
		}
		return true
	} else if PyDataType_ISINTEGER(to) {
		if flags&NPY_ARRAY_WAS_PYTHON_INT == 0 {
			return casting == NPY_UNSAFE_CASTING || casting&NPY_SAME_VALUE_CASTING_FLAG > 0
		}
		return true
	}

	/*
	 * For all other cases we need to make a bit of a dance to find the cast
	 * safety.  We do so by finding the descriptor for the "scalar" (without
	 * a value; for parametric user dtypes a value may be needed eventually).
	 */
	var from_DType *PyArray_DTypeMeta
	var default_dtype *PyArray_Descr
	if flags&NPY_ARRAY_WAS_PYTHON_INT != 0 {
		default_dtype = PyArray_DescrFromType(ts, NPY_INTP)
		from_DType = &PyArray_PyLongDType
	} else if flags&NPY_ARRAY_WAS_PYTHON_FLOAT != 0 {
		default_dtype = PyArray_DescrFromType(ts, NPY_FLOAT64)
		from_DType = &PyArray_PyFloatDType
	} else {
		default_dtype = PyArray_DescrFromType(ts, NPY_COMPLEX128)
		from_DType = &PyArray_PyComplexDType
	}
	if default_dtype == nil {
		// orochi: complex128 is not translated yet.
		notTranslated(ts, "can_cast_pyscalar_scalar_to (complex)")
		vm.PyErr_Clear(ts)
		return false
	}

	from := npy_find_descr_for_scalar(ts,
		vm.NULL, default_dtype, from_DType, NPY_DTYPE(to))

	return PyArray_CanCastTypeTo(ts, from, to, casting)
}

// PyArray_CanCastArrayTo reports whether arr can be cast to to under
// casting.
func PyArray_CanCastArrayTo(ts *vm.ThreadState, arr *PyArrayObject, to *PyArray_Descr, casting NPY_CASTING) bool {
	from := PyArray_DESCR(arr)
	to_dtype := NPY_DTYPE(to)

	/* NOTE, TODO: The same logic as `PyArray_CanCastTypeTo`: */
	if PyDataType_ISUNSIZED(to) && PyDataType_SUBARRAY(to) == nil {
		to = nil
	}

	/*
	 * If it's a scalar, check the value.  (This only currently matters for
	 * numeric types and for `to == NULL` it can't be numeric.)
	 */
	if PyArray_FLAGS(arr)&NPY_ARRAY_WAS_PYTHON_LITERAL != 0 && to != nil {
		return can_cast_pyscalar_scalar_to(ts,
			PyArray_FLAGS(arr)&NPY_ARRAY_WAS_PYTHON_LITERAL, to,
			casting)
	}

	/* Otherwise, use the standard rules (same as `PyArray_CanCastTypeTo`) */
	is_valid := PyArray_CheckCastSafety(ts, casting, from, to, to_dtype)
	/* Clear any errors and consider this unsafe (should likely be changed) */
	if is_valid < 0 {
		vm.PyErr_Clear(ts)
		return false
	}
	return is_valid != 0
}

// npy_casting_to_string names a casting level.
func npy_casting_to_string(casting NPY_CASTING) string {
	switch casting {
	case NPY_NO_CASTING:
		return "'no'"
	case NPY_EQUIV_CASTING:
		return "'equiv'"
	case NPY_SAFE_CASTING:
		return "'safe'"
	case NPY_SAME_KIND_CASTING:
		return "'same_kind'"
	case NPY_UNSAFE_CASTING:
		return "'unsafe'"
	case NPY_SAME_VALUE_CASTING:
		return "'same_value'"
	default:
		return "<unknown>"
	}
}

// dtype_kind_to_simplified_ordering is dtype_kind_to_ordering with the
// kinds the min_scalar_type logic distinguishes.
func dtype_kind_to_simplified_ordering(kind byte) int {
	switch kind {
	/* Boolean kind */
	case 'b':
		return 0
	/* Unsigned int kind */
	case 'u', 'i':
		/* Signed int kind */
		return 1
	/* Float kind */
	case 'f':
		/* Complex kind */
		return 2
	case 'c':
		return 2
	/* Anything else */
	default:
		return 3
	}
}

// should_use_min_scalar: whether the legacy min_scalar_type logic
// would have applied.
func should_use_min_scalar(narrs int, arr []*PyArrayObject, ndtypes int, dtypes []*PyArray_Descr) bool {
	use_min_scalar := false

	if narrs > 0 {
		max_scalar_kind := -1
		max_array_kind := -1

		all_scalars := ndtypes <= 0

		/* Compute the maximum "kinds" and whether everything is scalar */
		for i := 0; i < narrs; i++ {
			if !NPY_DT_is_legacy(NPY_DTYPE(PyArray_DESCR(arr[i]))) {
				return false
			}
			if PyArray_NDIM(arr[i]) == 0 {
				kind := dtype_kind_to_simplified_ordering(PyArray_DESCR(arr[i]).Kind)
				if kind > max_scalar_kind {
					max_scalar_kind = kind
				}
			} else {
				kind := dtype_kind_to_simplified_ordering(PyArray_DESCR(arr[i]).Kind)
				if kind > max_array_kind {
					max_array_kind = kind
				}
				all_scalars = false
			}
		}
		/*
		 * If the max scalar kind is bigger than the max array kind,
		 * finish computing the max array kind
		 */
		for i := 0; i < ndtypes; i++ {
			if !NPY_DT_is_legacy(NPY_DTYPE(dtypes[i])) {
				return false
			}
			kind := dtype_kind_to_simplified_ordering(dtypes[i].Kind)
			if kind > max_array_kind {
				max_array_kind = kind
			}
		}

		/* Indicate whether to use the min_scalar_type function */
		if !all_scalars && max_array_kind >= max_scalar_kind {
			use_min_scalar = true
		}
	}
	return use_min_scalar
}

// PyArray_ResultType produces the result type of a bunch of inputs,
// using the same rules as `np.result_type`.
func PyArray_ResultType(ts *vm.ThreadState, arrs []*PyArrayObject, descrs []*PyArray_Descr) *PyArray_Descr {
	narrs, ndtypes := len(arrs), len(descrs)
	var result *PyArray_Descr

	if narrs+ndtypes <= 1 {
		/* If the input is a single value, skip promotion. */
		if narrs == 1 {
			result = PyArray_DTYPE(arrs[0])
		} else if ndtypes == 1 {
			result = descrs[0]
		} else {
			vm.PyErr_SetString(ts, vm.PyExc_TypeError,
				"no arrays or types available to calculate result type")
			return nil
		}
		return NPY_DT_CALL_ensure_canonical(ts, result)
	}

	all_DTypes := make([]*PyArray_DTypeMeta, narrs+ndtypes)
	all_descriptors := make([]*PyArray_Descr, narrs+ndtypes)

	/* Copy all dtypes into a single array defining non-value-based behaviour */
	for i := 0; i < ndtypes; i++ {
		all_DTypes[i] = NPY_DTYPE(descrs[i])
		all_descriptors[i] = descrs[i]
	}

	for i, i_all := 0, ndtypes; i < narrs; i, i_all = i+1, i_all+1 {
		/*
		 * If the original was a Python scalar/literal, we use only the
		 * corresponding abstract DType (and no descriptor) below.
		 * Otherwise, we propagate the descriptor as well.
		 */
		all_descriptors[i_all] = nil /* no descriptor for py-scalars */
		if PyArray_FLAGS(arrs[i])&NPY_ARRAY_WAS_PYTHON_INT != 0 {
			/* This could even be an object dtype here for large ints */
			all_DTypes[i_all] = &PyArray_PyLongDType
		} else if PyArray_FLAGS(arrs[i])&NPY_ARRAY_WAS_PYTHON_FLOAT != 0 {
			all_DTypes[i_all] = &PyArray_PyFloatDType
		} else if PyArray_FLAGS(arrs[i])&NPY_ARRAY_WAS_PYTHON_COMPLEX != 0 {
			all_DTypes[i_all] = &PyArray_PyComplexDType
		} else {
			all_descriptors[i_all] = PyArray_DTYPE(arrs[i])
			all_DTypes[i_all] = NPY_DTYPE(all_descriptors[i_all])
		}
	}

	common_dtype := PyArray_PromoteDTypeSequence(ts, all_DTypes)
	if common_dtype == nil {
		return nil
	}

	if NPY_DT_is_abstract(common_dtype) {
		/* (ab)use default descriptor to define a default */
		tmp_descr := NPY_DT_CALL_default_descr(ts, common_dtype)
		if tmp_descr == nil {
			return nil
		}
		common_dtype = NPY_DTYPE(tmp_descr)
	}

	/*
	 * NOTE: Code duplicates `PyArray_CastToDTypeAndPromoteDescriptors`, but
	 *       supports special handling of the abstract values.
	 */
	if NPY_DT_is_parametric(common_dtype) {
		for i := 0; i < ndtypes+narrs; i++ {
			if all_descriptors[i] == nil {
				continue /* originally a python scalar/literal */
			}
			curr := PyArray_CastDescrToDType(ts, all_descriptors[i], common_dtype)
			if curr == nil {
				return nil
			}
			if result == nil {
				result = curr
				continue
			}
			result = NPY_DT_SLOTS(common_dtype).CommonInstance(ts, result, curr)
			if result == nil {
				return nil
			}
		}
	}
	if result == nil {
		/*
		 * If the DType is not parametric, or all were weak scalars,
		 * a result may not yet be set.
		 */
		result = NPY_DT_CALL_default_descr(ts, common_dtype)
	}
	return result
}

// reduce_dtypes_to_most_knowledgeable (common_dtype.c).
func reduce_dtypes_to_most_knowledgeable(ts *vm.ThreadState, dtypes []*PyArray_DTypeMeta) *PyArray_DTypeMeta {
	length := len(dtypes)
	half := length / 2
	var res *PyArray_DTypeMeta

	for low := 0; low < half; low++ {
		high := length - 1 - low
		if dtypes[high] == dtypes[low] {
			/* Fast path for identical dtypes: do not call common_dtype */
			res = dtypes[low]
		} else {
			res = NPY_DT_CALL_common_dtype(ts, dtypes[low], dtypes[high])
			if res == nil {
				return nil
			}
		}

		if res == notImplementedDType {
			/* guess at other being more "knowledgeable" */
			dtypes[low], dtypes[high] = dtypes[high], dtypes[low]
		} else if res == dtypes[low] {
			/* `dtypes[high]` cannot influence result: clear */
			dtypes[high] = nil
		}
	}

	if length == 2 {
		return res
	}
	return reduce_dtypes_to_most_knowledgeable(ts, dtypes[:length-half])
}

// PyArray_PromoteDTypeSequence promotes a sequence of DTypes to a common
// one (common_dtype.c).
func PyArray_PromoteDTypeSequence(ts *vm.ThreadState, dtypes_in []*PyArray_DTypeMeta) *PyArray_DTypeMeta {
	length := len(dtypes_in)
	if length == 1 {
		return dtypes_in[0]
	}
	var result *PyArray_DTypeMeta

	/* Copy dtypes so that we can reorder them (only allocate when many) */
	dtypes := make([]*PyArray_DTypeMeta, length)
	copy(dtypes, dtypes_in)

	/*
	 * `result` is the last promotion result, which can usually be reused if
	 * it is not NotImplemneted.
	 * The passed in dtypes are partially sorted (and cleared, when clearly
	 * not relevant anymore).
	 * `dtypes[0]` will be the most knowledgeable (highest category) which
	 * we consider the "main_dtype" here.
	 */
	result = reduce_dtypes_to_most_knowledgeable(ts, dtypes)
	if result == nil {
		return nil
	}
	main_dtype := dtypes[0]

	reduce_start := 1
	if result == notImplementedDType {
		result = nil
	} else {
		/* (new) first value is already taken care of in `result` */
		reduce_start = 2
	}
	/*
	 * At this point, we have only looked at every DType at most once.
	 * The `main_dtype` must know all others (or it will be a failure) and
	 * all dtypes returned by its `common_dtype` must be guaranteed to succeed
	 * promotion with one another.
	 * It is the job of the "main DType" to ensure that at this point order
	 * is irrelevant.
	 * If this turns out to be a limitation, this "reduction" will have to
	 * become a non-associative "pairwise" one.
	 */
	var prev *PyArray_DTypeMeta
	for i := reduce_start; i < length; i++ {
		if dtypes[i] == nil || dtypes[i] == prev {
			continue
		}
		/*
		 * "Promote" the current dtype with the main one (which should be
		 * a higher category). We assume that the result is not in a lower
		 * category.
		 */
		promotion := NPY_DT_CALL_common_dtype(ts, main_dtype, dtypes[i])
		if promotion == nil {
			return nil
		} else if promotion == notImplementedDType {
			items := make([]vm.Value, length)
			for l := 0; l < length; l++ {
				items[l] = dtypeValue(dtypes_in[l])
			}
			vm.PyErr_Format(ts, vm.AsType(npy_state(ts).Pydata.DTypePromotionError),
				"The DType %S could not be promoted by %S. This means that "+
					"no common DType exists for the given inputs. "+
					"For example they cannot be stored in a single array unless "+
					"the dtype is `object`. The full list of DTypes is: %S",
				dtypeValue(dtypes[i]), dtypeValue(main_dtype), vm.PyTuple_Pack(items...))
			return nil
		}
		if result == nil {
			result = promotion
			continue
		}

		/*
		 * The above promoted, now "reduce" with the current result; note that
		 * in the typical cases we expect this step to be a no-op.
		 */
		result = PyArray_CommonDType(ts, result, promotion)
		if result == nil {
			return nil
		}
		prev = dtypes[i] /* in case of a sequence of identical dtypes */
	}
	return result
}

// PyArray_AddCastingImplementation adds a cast to its DType.
func PyArray_AddCastingImplementation(ts *vm.ThreadState, meth *PyBoundArrayMethodObject) int {
	if meth.Method.Nin != 1 || meth.Method.Nout != 1 {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError,
			"A cast must have one input and one output.")
		return -1
	}
	if meth.Dtypes[0] == meth.Dtypes[1] {
		/*
		 * The method casting between instances of the same dtype is special,
		 * since it is common, it is stored explicitly (currently) and must
		 * obey additional constraints to ensure convenient casting.
		 */
		if meth.Method.Flags&NPY_METH_SUPPORTS_UNALIGNED == 0 {
			vm.PyErr_Format(ts, vm.PyExc_TypeError,
				"A cast where input and output DType (class) are identical "+
					"must currently support unaligned data. (method: %s)",
				meth.Method.Name)
			return -1
		}
		if NPY_DT_SLOTS(meth.Dtypes[0]).WithinDtypeCastingimpl != nil {
			vm.PyErr_Format(ts, vm.PyExc_RuntimeError,
				"A cast was already added for %S -> %S. (method: %s)",
				dtypeValue(meth.Dtypes[0]), dtypeValue(meth.Dtypes[1]), meth.Method.Name)
			return -1
		}
		NPY_DT_SLOTS(meth.Dtypes[0]).WithinDtypeCastingimpl = meth.Method
		return 0
	}
	slots := NPY_DT_SLOTS(meth.Dtypes[0])
	if _, ok := slots.Castingimpls[meth.Dtypes[1]]; ok {
		vm.PyErr_Format(ts, vm.PyExc_RuntimeError,
			"A cast was already added for %S -> %S. (method: %s)",
			dtypeValue(meth.Dtypes[0]), dtypeValue(meth.Dtypes[1]), meth.Method.Name)
		return -1
	}
	if slots.Castingimpls == nil {
		slots.Castingimpls = map[*PyArray_DTypeMeta]vm.Value{}
	}
	slots.Castingimpls[meth.Dtypes[1]] = vm.ValueOf(meth.Method)
	return 0
}

// PyArray_AddCastingImplementation_FromSpec adds a new casting
// implementation using a PyArrayMethod_Spec.
func PyArray_AddCastingImplementation_FromSpec(ts *vm.ThreadState, spec *PyArrayMethod_Spec, private int) int {
	/* Create a bound method, unbind and store it */
	meth := PyArrayMethod_FromSpec_int(ts, spec, private)
	if meth == nil {
		return -1
	}
	meth.Method.Flags |= _NPY_METH_IS_CAST
	return PyArray_AddCastingImplementation(ts, meth)
}

func legacy_same_dtype_resolve_descriptors(ts *vm.ThreadState,
	self *PyArrayMethodObject,
	dtypes []*PyArray_DTypeMeta,
	given_descrs []*PyArray_Descr,
	loop_descrs []*PyArray_Descr,
	view_offset *npy_intp) NPY_CASTING {
	loop_descrs[0] = given_descrs[0]

	if given_descrs[1] == nil {
		loop_descrs[1] = NPY_DT_CALL_ensure_canonical(ts, loop_descrs[0])
		if loop_descrs[1] == nil {
			loop_descrs[0] = nil
			return -1
		}
	} else {
		loop_descrs[1] = given_descrs[1]
	}

	/*
	 * Legacy dtypes (except datetime) only have byte-order and elsize as
	 * storage parameters.
	 */
	if PyDataType_ISNOTSWAPPED(loop_descrs[0]) == PyDataType_ISNOTSWAPPED(loop_descrs[1]) {
		*view_offset = 0
		return NPY_NO_CASTING | NPY_SAME_VALUE_CASTING_FLAG
	}
	return NPY_EQUIV_CASTING | NPY_SAME_VALUE_CASTING_FLAG
}

// simple_cast_resolve_descriptors is the simple dtype resolver for
// casting between two different (non-parametric) (legacy) dtypes.
func simple_cast_resolve_descriptors(ts *vm.ThreadState,
	self *PyArrayMethodObject,
	dtypes []*PyArray_DTypeMeta,
	given_descrs []*PyArray_Descr,
	loop_descrs []*PyArray_Descr,
	view_offset *npy_intp) NPY_CASTING {
	loop_descrs[0] = NPY_DT_CALL_ensure_canonical(ts, given_descrs[0])
	if loop_descrs[0] == nil {
		return -1
	}

	if given_descrs[1] != nil {
		loop_descrs[1] = NPY_DT_CALL_ensure_canonical(ts, given_descrs[1])
		if loop_descrs[1] == nil {
			loop_descrs[0] = nil
			return -1
		}
	} else {
		loop_descrs[1] = NPY_DT_CALL_default_descr(ts, dtypes[1])
	}

	if self.Casting != NPY_NO_CASTING {
		return self.Casting
	}
	if PyDataType_ISNOTSWAPPED(loop_descrs[0]) == PyDataType_ISNOTSWAPPED(loop_descrs[1]) {
		*view_offset = 0
		return NPY_NO_CASTING
	}
	return NPY_EQUIV_CASTING
}

// get_byteswap_loop gets the loop of a cast within one kind and size.
// orochi: the byte-swapping copies (PyArray_GetStridedCopySwapFn and
// PyArray_GetStridedCopySwapPairFn of lowlevel_strided_loops.c.src) are
// not translated yet.
func get_byteswap_loop(ts *vm.ThreadState,
	context *PyArrayMethod_Context,
	aligned, move_references int, strides []npy_intp,
	out_loop *PyArrayMethod_StridedLoop, out_transferdata *NpyAuxData,
	flags *NPY_ARRAYMETHOD_FLAGS) int {
	descrs := context.Descriptors

	itemsize := descrs[0].Elsize
	*flags = NPY_METH_NO_FLOATINGPOINT_ERRORS
	*out_transferdata = nil
	if descrs[0].Kind == 'c' {
		/*
		 * TODO: we have an issue with complex, since the below loops
		 *       use the itemsize, the complex alignment would be too small.
		 *       Using aligned = 0, might cause slow downs in some cases.
		 */
		aligned = 0
	}

	if PyDataType_ISNOTSWAPPED(descrs[0]) ==
		PyDataType_ISNOTSWAPPED(descrs[1]) {
		*out_loop = PyArray_GetStridedCopyFn(
			aligned, strides[0], strides[1], itemsize)
	} else if !PyTypeNum_ISCOMPLEX(descrs[0].TypeNum) {
		return notTranslated(ts, "get_byteswap_loop (PyArray_GetStridedCopySwapFn)")
	} else {
		return notTranslated(ts, "get_byteswap_loop (PyArray_GetStridedCopySwapPairFn)")
	}
	if *out_loop == nil {
		return -1
	}
	return 0
}

// _npy_can_cast_safely_table (scalartypes.c.src, generated by
// _init_can_cast_safely_table) for the translated type numbers.
func _npy_can_cast_safely(from, to int) bool {
	if from == to {
		return true
	}
	switch from {
	case NPY_BOOL:
		/* Bool can cast to anything except NPY_DATETIME/TIMEDELTA */
		return to != NPY_DATETIME && to != NPY_TIMEDELTA
	case NPY_LONG:
		/* signed 64-bit integers cast safely to doubles and larger floats */
		return to == NPY_DOUBLE || to == NPY_LONGLONG
	case NPY_DOUBLE:
		return false
	}
	return false
}

func add_numeric_cast(ts *vm.ThreadState, from, to *PyArray_DTypeMeta) int {
	dtypes := []*PyArray_DTypeMeta{from, to}
	spec := PyArrayMethod_Spec{
		Name:   "numeric_cast",
		Nin:    1,
		Nout:   1,
		Flags:  NPY_METH_SUPPORTS_UNALIGNED,
		Dtypes: dtypes,
	}

	from_itemsize := from.Singleton.Elsize
	to_itemsize := to.Singleton.Elsize

	slots := []PyType_Slot{
		{NPY_METH_resolve_descriptors, PyArrayMethod_ResolveDescriptors(simple_cast_resolve_descriptors)},
		/* Fetch the optimized loops (2<<10 is a non-contiguous stride) */
		{NPY_METH_strided_loop, PyArray_GetStridedNumericCastFn(
			1, 2<<10, 2<<10, from.TypeNum, to.TypeNum)},
		{NPY_METH_contiguous_loop, PyArray_GetStridedNumericCastFn(
			1, from_itemsize, to_itemsize, from.TypeNum, to.TypeNum)},
		{NPY_METH_unaligned_strided_loop, PyArray_GetStridedNumericCastFn(
			0, 2<<10, 2<<10, from.TypeNum, to.TypeNum)},
		{NPY_METH_unaligned_contiguous_loop, PyArray_GetStridedNumericCastFn(
			0, from_itemsize, to_itemsize, from.TypeNum, to.TypeNum)},
	}

	/* Find the correct casting level, and special case no-cast */
	if dtypes[0].Singleton.Kind == dtypes[1].Singleton.Kind && from_itemsize == to_itemsize {
		spec.Casting = NPY_EQUIV_CASTING
		spec.Casting |= NPY_SAME_VALUE_CASTING_FLAG

		/* When there is no casting (equivalent C-types) use byteswap loops */
		slots = []PyType_Slot{
			{NPY_METH_resolve_descriptors, PyArrayMethod_ResolveDescriptors(legacy_same_dtype_resolve_descriptors)},
			{NPY_METH_get_loop, PyArrayMethod_GetLoop(get_byteswap_loop)},
		}
		spec.Name = "numeric_copy_or_byteswap"
		spec.Flags |= NPY_METH_NO_FLOATINGPOINT_ERRORS
	} else if _npy_can_cast_safely(from.TypeNum, to.TypeNum) {
		spec.Casting = NPY_SAFE_CASTING
		spec.Casting |= NPY_SAME_VALUE_CASTING_FLAG
	} else {
		if dtype_kind_to_ordering(dtypes[0].Singleton.Kind) <= dtype_kind_to_ordering(dtypes[1].Singleton.Kind) {
			spec.Casting = NPY_SAME_KIND_CASTING
		} else {
			spec.Casting = NPY_UNSAFE_CASTING
		}
		spec.Casting |= NPY_SAME_VALUE_CASTING_FLAG
	}
	spec.Slots = slots

	/* Create a bound method, unbind and store it */
	return PyArray_AddCastingImplementation_FromSpec(ts, &spec, 1)
}

// PyArray_InitializeNumericCasts registers the castingimpl for all casts
// between numeric types. orochi: between the translated ones.
func PyArray_InitializeNumericCasts(ts *vm.ThreadState) int {
	for from := 0; from < NPY_NTYPES_LEGACY; from++ {
		if !PyTypeNum_ISNUMBER(from) && from != NPY_BOOL {
			continue
		}
		if _builtin_descrs[from] == nil {
			continue // orochi: not translated yet
		}
		from_dt := PyArray_DTypeFromTypeNum(ts, from)

		for to := 0; to < NPY_NTYPES_LEGACY; to++ {
			if !PyTypeNum_ISNUMBER(to) && to != NPY_BOOL {
				continue
			}
			if _builtin_descrs[to] == nil {
				continue // orochi: not translated yet
			}
			to_dt := PyArray_DTypeFromTypeNum(ts, to)
			if add_numeric_cast(ts, from_dt, to_dt) < 0 {
				return -1
			}
		}
	}
	return 0
}

// NPY_DEFAULT_ASSIGN_CASTING is the casting rule of assignments
// (ndarraytypes.h).
const NPY_DEFAULT_ASSIGN_CASTING = NPY_SAME_KIND_CASTING

// PyArray_CastToType returns a new array of arr's shape with the type
// dtype, holding arr's values.
func PyArray_CastToType(ts *vm.ThreadState, arr *PyArrayObject, dtype *PyArray_Descr, is_f_order bool) *PyArrayObject {
	if dtype == nil {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError, "dtype is NULL in PyArray_CastToType")
		return nil
	}

	dtype = PyArray_AdaptDescriptorToArray(ts, arr, nil, dtype)
	if dtype == nil {
		return nil
	}

	fortran := 0
	if is_f_order {
		fortran = 1
	}
	out := PyArray_NewFromDescr(ts, vm.Py_TYPE(arrayValue(arr)), dtype,
		PyArray_NDIM(arr), PyArray_DIMS(arr), nil, nullptr, fortran, arrayValue(arr))
	if out.IsNULL() {
		return nil
	}

	if PyArray_CopyInto(ts, vm.ObjectOf[PyArrayObject](out), arr) < 0 {
		return nil
	}
	return vm.ObjectOf[PyArrayObject](out)
}
