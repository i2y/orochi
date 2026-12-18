// Translates the reductions of numpy/_core/src/umath/ufunc_object.c
// (ufunc.reduce: PyUFunc_GenericReduction, _parse_axis, _get_dtype,
// reducelike_promote_and_resolve, reduce_loop, try_reduce_contiguous,
// PyUFunc_Reduce) and numpy/_core/src/umath/reduction.c
// (PyUFunc_ReduceWrapper, PyArray_CopyInitialReduceValues) of NumPy
// 2.5.5, with the argument parser of numpy/_core/src/common/npy_argparse.c.
//
// orochi:
//   - accumulate and reduceat are not translated yet.
//   - where= (the masked loops) is not translated yet.

package core

import (
	"github.com/i2y/orochi/internal/numpy/fpstatus"
	"github.com/i2y/orochi/internal/vm"
)

const (
	UFUNC_REDUCE = iota
	UFUNC_ACCUMULATE
	UFUNC_REDUCEAT
)

var _reduce_type = [...]string{"reduce", "accumulate", "reduceat"}

// npy_arg_spec is an argument of npy_parse_arguments: its name (with a
// leading '|' for optional and '$' for keyword-only arguments), its
// converter (nil stores the object) and its output.
type npy_arg_spec struct {
	name      string
	converter func(ts *vm.ThreadState, obj vm.Value) bool
	output    *vm.Value
}

// npy_parse_arguments parses METH_FASTCALL arguments (npy_argparse.c).
// orochi: the keyword cache of C is the spec list itself.
func npy_parse_arguments(ts *vm.ThreadState, funcname string, args []vm.Value, len_args int,
	kwnames *vm.TupleObject, specs []npy_arg_spec) int {
	npositional, nrequired, npositional_only := 0, 0, 0
	names := make([]string, len(specs))
	for i, sp := range specs {
		name := sp.name
		if name[0] == '|' {
			name = name[1:]
		} else if name[0] != '$' {
			nrequired++
		}
		if name[0] == '$' {
			name = name[1:]
		} else {
			npositional++
		}
		if name == "" {
			npositional_only++
		}
		names[i] = name
	}

	if len_args > npositional {
		verb := "were"
		if len_args == 1 {
			verb = "was"
		}
		if npositional == nrequired {
			vm.PyErr_Format(ts, vm.PyExc_TypeError,
				"%s() takes %d positional arguments but %d %s given",
				funcname, npositional, len_args, verb)
		} else {
			vm.PyErr_Format(ts, vm.PyExc_TypeError,
				"%s() takes from %d to %d positional arguments but "+
					"%d %s given",
				funcname, nrequired, npositional, len_args, verb)
		}
		return -1
	}

	all_arguments := make([]vm.Value, len(specs))
	copy(all_arguments, args[:len_args])

	/* If there are any kwargs, first handle them */
	if kwnames != nil {
		for i, key := range kwnames.ObItem {
			value := args[i+len_args]
			keystr := vm.PyUnicode_AsUTF8(vm.ObjectOf[vm.StrObject](key))
			param_pos := -1
			for j := npositional_only; j < len(specs); j++ {
				if names[j] == keystr {
					param_pos = j
					break
				}
			}
			if param_pos < 0 {
				/* Invalid keyword argument. */
				vm.PyErr_Format(ts, vm.PyExc_TypeError,
					"%s() got an unexpected keyword argument '%S'",
					funcname, key)
				return -1
			}
			/* There could be an identical positional argument */
			if !all_arguments[param_pos].IsNULL() {
				vm.PyErr_Format(ts, vm.PyExc_TypeError,
					"argument for %s() given by name ('%S') and position "+
						"(position %d)", funcname, key, param_pos)
				return -1
			}
			all_arguments[param_pos] = value
		}
	}

	for i, sp := range specs {
		if all_arguments[i].IsNULL() {
			continue
		}
		if sp.converter == nil {
			*sp.output = all_arguments[i]
			continue
		}
		if !sp.converter(ts, all_arguments[i]) {
			return -1
		}
	}

	/* Required arguments are typically not passed as keyword arguments */
	if len_args < nrequired {
		for i := 0; i < nrequired; i++ {
			if all_arguments[i].IsNULL() {
				if i < npositional_only {
					vm.PyErr_Format(ts, vm.PyExc_TypeError,
						"%s() missing required positional argument %d",
						funcname, i)
				} else {
					vm.PyErr_Format(ts, vm.PyExc_TypeError,
						"%s() missing required argument '%s' (pos %d)",
						funcname, names[i], i)
				}
				return -1
			}
		}
	}
	return 0
}

// PyArray_PyIntAsInt converts o to a C int (conversion_utils.c).
func PyArray_PyIntAsInt(ts *vm.ThreadState, o vm.Value) int {
	long_value := PyArray_PyIntAsIntp_ErrMsg(ts, o, "an integer is required")
	if long_value < -(1<<31) || long_value > (1<<31)-1 {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError, "integer won't fit into a C int")
		return -1
	}
	return int(long_value)
}

// _parse_axis converts the 'axis' parameter into a list of axes.
func _parse_axis(ts *vm.ThreadState, axes_obj vm.Value, ndim int, axes []int) int {
	naxes := 0
	if axes_obj.IsNULL() {
		/* apply defaults */
		if ndim == 0 {
			naxes = 0
		} else {
			naxes = 1
			axes[0] = 0
		}
	} else if vm.Is(axes_obj, vm.Py_None) {
		/* Convert 'None' into all the axes */
		naxes = ndim
		for i := 0; i < naxes; i++ {
			axes[i] = i
		}
	} else if vm.PyTuple_Check(axes_obj) {
		naxes = tupSize(axes_obj)
		if naxes < 0 || naxes > NPY_MAXDIMS {
			vm.PyErr_SetString(ts, vm.PyExc_ValueError, "too many values for 'axis'")
			return -1
		}
		for i := 0; i < naxes; i++ {
			axis := PyArray_PyIntAsInt(ts, tupItem(axes_obj, i))
			if axis == -1 && vm.PyErr_Occurred(ts) != nil {
				return -1
			}
			if check_and_adjust_axis(ts, &axis, ndim) < 0 {
				return -1
			}
			axes[i] = axis
		}
	} else {
		/* Try to interpret axis as an integer */
		axis := PyArray_PyIntAsInt(ts, axes_obj)
		/* TODO: PyNumber_Index would be good to use here */
		if axis == -1 && vm.PyErr_Occurred(ts) != nil {
			return -1
		}
		/*
		 * As a special case for backwards compatibility in 'sum',
		 * 'prod', et al, also allow a reduction for scalars even
		 * though this is technically incorrect.
		 */
		if ndim == 0 && (axis == 0 || axis == -1) {
			naxes = 0
		} else if check_and_adjust_axis(ts, &axis, ndim) < 0 {
			return -1
		} else {
			axes[0] = axis
			naxes = 1
		}
	}
	return naxes
}

// _get_dtype gets the DType of a `dtype=` argument.
func _get_dtype(ts *vm.ThreadState, dtype_obj vm.Value) *PyArray_DTypeMeta {
	if vm.PyObject_TypeCheck(dtype_obj, &PyArrayDTypeMeta_Type) {
		return vm.ObjectOf[PyArray_DTypeMeta](dtype_obj)
	}
	var descr *PyArray_Descr
	if PyArray_DescrConverter(ts, dtype_obj, &descr) == 0 {
		return nil
	}
	out := NPY_DTYPE(descr)
	if !NPY_DT_is_legacy(out) {
		/* TODO: this path was unreachable when added. */
		vm.PyErr_SetString(ts, vm.PyExc_TypeError,
			"Cannot pass a new user DType instance to the `dtype` or "+
				"`signature` arguments of ufuncs. Pass the DType class "+
				"instead.")
		return nil
	} else if out.Singleton != descr {
		/* This does not warn about `metadata`, but units is important. */
		if out.Singleton == nil || PyArray_EquivTypes(ts, out.Singleton, descr) == 0 {
			vm.PyErr_SetString(ts, vm.PyExc_TypeError,
				"The `dtype` and `signature` arguments to "+
					"ufuncs only select the general DType and not details "+
					"such as the byte order or time unit. "+
					"You can avoid this error by using the scalar types "+
					"`np.float64` or the dtype string notation.")
			return nil
		}
	}
	return out
}

// ufunc_reduce is ufunc.reduce.
func ufunc_reduce(ts *vm.ThreadState, ufunc vm.Value, args []vm.Value, kwnames *vm.TupleObject) vm.Value {
	return PyUFunc_GenericReduction(ts, vm.ObjectOf[PyUFuncObject](ufunc), args, kwnames, UFUNC_REDUCE)
}

// ufunc_accumulate is ufunc.accumulate.
func ufunc_accumulate(ts *vm.ThreadState, ufunc vm.Value, args []vm.Value, kwnames *vm.TupleObject) vm.Value {
	return PyUFunc_GenericReduction(ts, vm.ObjectOf[PyUFuncObject](ufunc), args, kwnames, UFUNC_ACCUMULATE)
}

// ufunc_reduceat is ufunc.reduceat.
func ufunc_reduceat(ts *vm.ThreadState, ufunc vm.Value, args []vm.Value, kwnames *vm.TupleObject) vm.Value {
	return PyUFunc_GenericReduction(ts, vm.ObjectOf[PyUFuncObject](ufunc), args, kwnames, UFUNC_REDUCEAT)
}

// PyUFunc_GenericReduction handles reduce, reduceat, and accumulate.
func PyUFunc_GenericReduction(ts *vm.ThreadState, ufunc *PyUFuncObject,
	args []vm.Value, kwnames *vm.TupleObject, operation int) vm.Value {
	len_args := len(args)
	if kwnames != nil {
		len_args -= len(kwnames.ObItem)
	}
	axes := make([]int, NPY_MAXDIMS)
	var full_args ufunc_full_args
	var axes_obj, op vm.Value
	var mp, wheremask, ret *PyArrayObject
	signature := make([]*PyArray_DTypeMeta, 3)
	var out *PyArrayObject
	keepdims := 0
	var initial vm.Value
	var out_is_passed_by_position bool

	if ufunc.CoreEnabled != 0 {
		vm.PyErr_Format(ts, vm.PyExc_RuntimeError,
			"Reduction not defined on ufunc with signature")
		return vm.NULL
	}
	if ufunc.Nin != 2 {
		vm.PyErr_Format(ts, vm.PyExc_ValueError,
			"%s only supported for binary functions",
			_reduce_type[operation])
		return vm.NULL
	}
	if ufunc.Nout != 1 {
		vm.PyErr_Format(ts, vm.PyExc_ValueError,
			"%s only supported for functions "+
				"returning a single value",
			_reduce_type[operation])
		return vm.NULL
	}

	/*
	 * Perform argument parsing, but start by only extracting. This is
	 * just to preserve the behaviour that __array_ufunc__ did not perform
	 * any checks on arguments, and we could change this or change it for
	 * certain parameters.
	 */
	var otype_obj, out_obj, keepdims_obj, wheremask_obj vm.Value
	return_scalar := true /* scalar return is disabled for out=... */
	if operation != UFUNC_REDUCE {
		return notTranslatedValue(ts, "PyUFunc_GenericReduction ("+_reduce_type[operation]+")")
	}
	not_NoValue := func(ts *vm.ThreadState, obj vm.Value) bool {
		if vm.Is(obj, npy_state(ts).Pydata._NoValue) {
			initial = vm.NULL
		} else {
			initial = obj
		}
		return true
	}
	if npy_parse_arguments(ts, "reduce", args, len_args, kwnames, []npy_arg_spec{
		{"array", nil, &op},
		{"|axis", nil, &axes_obj},
		{"|dtype", nil, &otype_obj},
		{"|out", nil, &out_obj},
		{"|keepdims", nil, &keepdims_obj},
		{"|initial", not_NoValue, nil},
		{"|where", nil, &wheremask_obj},
	}) < 0 {
		return vm.NULL
	}
	/* Prepare input for PyUfunc_CheckOverride */
	full_args.in = vm.PyTuple_Pack(op)
	out_is_passed_by_position = len_args >= 4

	/* Normalize output for PyUFunc_CheckOverride and conversion. */
	if out_is_passed_by_position {
		/* in this branch, out is always wrapped in a tuple. */
		if vm.Is(out_obj, vm.Py_Ellipsis) {
			vm.PyErr_SetString(ts, vm.PyExc_TypeError,
				"out=... is only allowed as a keyword argument.")
			return vm.NULL
		}
		if !vm.Is(out_obj, vm.Py_None) {
			full_args.out = vm.PyTuple_Pack(out_obj)
		}
	} else if !out_obj.IsNULL() {
		if vm.Is(out_obj, vm.Py_Ellipsis) {
			out_obj = vm.NULL
			return_scalar = false
		} else if _set_full_args_out(ts, 1, out_obj, &full_args) < 0 {
			return vm.NULL
		}
		/* Ensure that out_obj is the array, not the tuple: */
		if !full_args.out.IsNULL() {
			out_obj = tupItem(full_args.out, 0)
		}
	}

	/* We now have all the information required to check for Overrides */
	var override vm.Value
	if PyUFunc_CheckOverride(ts, ufunc, _reduce_type[operation],
		full_args.in, full_args.out, wheremask_obj, &override) != 0 {
		return vm.NULL
	} else if !override.IsNULL() {
		return override
	}

	/* Finish parsing of all parameters (no matter which reduce-like) */
	if !otype_obj.IsNULL() && !vm.Is(otype_obj, vm.Py_None) {
		/* Use `_get_dtype` because `dtype` is a DType and not the instance */
		signature[0] = _get_dtype(ts, otype_obj)
		if signature[0] == nil {
			return vm.NULL
		}
	}
	if !out_obj.IsNULL() && _set_out_array(ts, out_obj, &out) < 0 {
		return vm.NULL
	}
	if !keepdims_obj.IsNULL() && PyArray_PythonPyIntFromInt(ts, keepdims_obj, &keepdims) == 0 {
		return vm.NULL
	}
	if !wheremask_obj.IsNULL() {
		return notTranslatedValue(ts, "_wheremask_converter")
	}

	/* Ensure input is an array */
	mpv := PyArray_FromAny(ts, op, nil, 0, 0, 0, vm.NULL)
	if mpv.IsNULL() {
		return vm.NULL
	}
	mp = asArray(mpv)

	ndim := PyArray_NDIM(mp)

	/* Extract the axis argument */
	naxes := _parse_axis(ts, axes_obj, ndim, axes)
	if naxes < 0 {
		return vm.NULL
	}

	ret = PyUFunc_Reduce(ts, ufunc, mp, out, naxes, axes, signature, keepdims, initial, wheremask)
	if ret == nil {
		return vm.NULL
	}

	/* Wrap and return the output */
	var wrap, wrap_type vm.Value
	if npy_find_array_wrap(ts, []vm.Value{op}, &wrap, &wrap_type) < 0 {
		return vm.NULL
	}

	/* TODO: Data is mutated, so force_wrap like a normal ufunc call does */
	return npy_apply_wrap(ts, arrayValue(ret), out_obj, wrap, wrap_type,
		PyArray_NDIM(ret) == 0 && return_scalar, false)
}

// reducelike_promote_and_resolve promotes and resolves a reduction like
// operation.
func reducelike_promote_and_resolve(ts *vm.ThreadState, ufunc *PyUFuncObject,
	arr, out *PyArrayObject,
	signature []*PyArray_DTypeMeta,
	enforce_uniform_args bool, out_descrs []*PyArray_Descr,
	casting NPY_CASTING, method string) *PyArrayMethodObject {
	/*
	 * If no dtype is specified and out is not specified, we override the
	 * integer and bool dtype used for add and multiply.
	 *
	 * TODO: The following should be handled by a promoter!
	 */
	if signature[0] == nil && out == nil {
		/*
		 * For integer types --- make sure at least a long
		 * is used for add and multiply reduction to avoid overflow
		 */
		typenum := PyArray_TYPE(arr)
		if (PyTypeNum_ISBOOL(typenum) || PyTypeNum_ISINTEGER(typenum)) &&
			(ufunc.Name == "add" || ufunc.Name == "multiply") {
			if PyTypeNum_ISBOOL(typenum) {
				typenum = NPY_INTP
			} else if PyArray_ITEMSIZE(arr) < 8 /* sizeof(npy_intp) */ {
				if PyTypeNum_ISUNSIGNED(typenum) {
					typenum = NPY_UINTP
				} else {
					typenum = NPY_INTP
				}
			}
			signature[0] = PyArray_DTypeFromTypeNum(ts, typenum)
		}
	}
	signature[2] = signature[0]

	/*
	 * Note that the `ops` is not really correct.  But legacy resolution
	 * cannot quite handle the correct ops (e.g. a NULL first item if `out`
	 * is NULL) so we pass `arr` instead in that case.
	 */
	first := arr
	if out != nil {
		first = out
	}
	ops := []*PyArrayObject{first, arr, out}

	/*
	 * TODO: If `out` is not provided, arguably `initial` could define
	 *       the first DType (and maybe also the out one), that way
	 *       `np.add.reduce([1, 2, 3], initial=3.4)` would return a float
	 *       value.  As of 1.20, it returned an integer, so that should
	 *       probably go to an error/warning first.
	 */
	operation_DTypes := []*PyArray_DTypeMeta{nil, NPY_DTYPE(PyArray_DESCR(arr)), nil}

	if out != nil {
		operation_DTypes[0] = NPY_DTYPE(PyArray_DESCR(out))
		operation_DTypes[2] = operation_DTypes[0]
	}

	ufuncimpl := promote_and_get_ufuncimpl(ts, ufunc,
		ops, signature, operation_DTypes, false, false, true)
	if ufuncimpl == nil {
		return nil
	}

	/*
	 * Find the correct descriptors for the operation.  We use unsafe casting
	 * for historic reasons: The logic ufuncs required it to cast everything to
	 * boolean.  However, we now special case the logical ufuncs, so that the
	 * casting safety could in principle be set to the default same-kind.
	 * (although this should possibly happen through a deprecation)
	 */
	if resolve_descriptors(ts, 3, ufunc, ufuncimpl,
		ops, out_descrs, signature, operation_DTypes, vm.NULL, casting) < 0 {
		return nil
	}

	/*
	 * The first operand and output should be the same array, so they should
	 * be identical.  The second argument can be different for reductions,
	 * but is checked to be identical for accumulate and reduceat.
	 * Ideally, the type-resolver ensures that all are identical, but we do
	 * not enforce this here strictly.  Otherwise correct handling of
	 * byte-order changes (or metadata) requires a lot of care; see gh-20699.
	 */
	if PyArray_EquivTypes(ts, out_descrs[0], out_descrs[2]) == 0 || (enforce_uniform_args &&
		PyArray_EquivTypes(ts, out_descrs[0], out_descrs[1]) == 0) {
		vm.PyErr_Format(ts, vm.PyExc_TypeError,
			"the resolved dtypes are not compatible with %s.%s. "+
				"Resolved (%R, %R, %R)",
			ufunc_get_name_cstr(ufunc), method,
			descrValue(out_descrs[0]), descrValue(out_descrs[1]), descrValue(out_descrs[2]))
		return nil
	}
	/*
	 * After checking that they are equivalent, we enforce the use of the out
	 * one (which the user should have defined).  (Needed by string dtype)
	 */
	out_descrs[0] = out_descrs[2]

	/* TODO: This really should _not_ be unsafe casting (same above)! */
	if validate_casting(ts, ufuncimpl, ufunc, ops, out_descrs, casting) < 0 {
		return nil
	}
	return ufuncimpl
}

// PyArray_ReduceLoopFunc is the inner loop of a reduction (reduction.h).
type PyArray_ReduceLoopFunc func(ts *vm.ThreadState, context *PyArrayMethod_Context,
	strided_loop PyArrayMethod_StridedLoop, auxdata NpyAuxData,
	iter *NpyIter, dataptrs []dataptr, strides []npy_intp,
	countptr *npy_intp, iternext NpyIter_IterNextFunc,
	needs_api bool, skip_first_count npy_intp) int

func reduce_loop(ts *vm.ThreadState, context *PyArrayMethod_Context,
	strided_loop PyArrayMethod_StridedLoop, auxdata NpyAuxData,
	iter *NpyIter, dataptrs []dataptr, strides []npy_intp,
	countptr *npy_intp, iternext NpyIter_IterNextFunc,
	needs_api bool, skip_first_count npy_intp) int {
	retval := 0
	dataptrs_copy := make([]dataptr, 4)
	strides_copy := make([]npy_intp, 4)
	count := make([]npy_intp, 1)

	var threads npyThreads
	/* Get the number of operands, to determine whether "where" is used */
	masked := NpyIter_GetNOp(iter) == 3

	if !needs_api {
		threads.beginThresholded(ts, NpyIter_GetIterSize(iter))
	}
	defer threads.end()

	if skip_first_count > 0 {
		for {
			count[0] = *countptr

			/* Skip any first-visit elements */
			if NpyIter_IsFirstVisit(iter, 0) {
				if strides[0] == 0 {
					count[0]--
					skip_first_count--
					dataptrs[1] = dataptrs[1].add(strides[1])
				} else {
					skip_first_count -= count[0]
					count[0] = 0
				}
			}
			if count[0] > 0 {
				/* Turn the two items into three for the inner loop */
				dataptrs_copy[0] = dataptrs[0]
				dataptrs_copy[1] = dataptrs[1]
				dataptrs_copy[2] = dataptrs[0]
				strides_copy[0] = strides[0]
				strides_copy[1] = strides[1]
				strides_copy[2] = strides[0]

				retval = strided_loop(ts, context, dataptrs_copy[:3], count, strides_copy[:3], auxdata)
				if retval < 0 {
					return retval
				}
			}

			/* Advance loop, and abort on error (or finish) */
			if iternext(ts, iter) == 0 {
				return retval
			}

			/* When skipping is done break and continue with faster loop */
			if skip_first_count == 0 {
				break
			}
		}
	}

	nop := 3
	if masked {
		nop = 4
	}
	for {
		/* Turn the two items into three for the inner loop */
		dataptrs_copy[0] = dataptrs[0]
		dataptrs_copy[1] = dataptrs[1]
		dataptrs_copy[2] = dataptrs[0]
		strides_copy[0] = strides[0]
		strides_copy[1] = strides[1]
		strides_copy[2] = strides[0]
		if masked {
			dataptrs_copy[3] = dataptrs[2]
			strides_copy[3] = strides[2]
		}

		count[0] = *countptr
		retval = strided_loop(ts, context, dataptrs_copy[:nop], count, strides_copy[:nop], auxdata)
		if retval < 0 {
			return retval
		}
		if iternext(ts, iter) == 0 {
			break
		}
	}
	return retval
}

// try_reduce_contiguous is a fast path that bypasses NpyIter /
// PyUFunc_ReduceWrapper for full reductions (axis=None) over a trivially
// iterable, aligned input where no casting is required. It returns 1 on
// success, 0 if a precondition is unmet and -1 on error.
func try_reduce_contiguous(ts *vm.ThreadState,
	context *PyArrayMethod_Context, arr *PyArrayObject,
	descrs []*PyArray_Descr,
	out, wheremask *PyArrayObject, initial vm.Value,
	ndim, naxes, keepdims int,
	errormask int,
	out_result **PyArrayObject) int {
	*out_result = nil

	ufuncimpl := context.Method
	if !(out == nil && wheremask == nil && initial.IsNULL() && keepdims == 0 &&
		naxes == ndim &&
		PyArray_TRIVIALLY_ITERABLE(arr) &&
		PyArray_ISALIGNED(arr) &&
		PyArray_DESCR(arr) == descrs[1] &&
		descrs[0] == descrs[1] &&
		!PyDataType_REFCHK(descrs[0]) &&
		(ndim <= 1 || ufuncimpl.Flags&NPY_METH_IS_REORDERABLE != 0)) {
		return 0
	}
	count := PyArray_SIZE(arr)
	if count == 0 {
		/* Let the slow path handle empty (it knows the proper semantics). */
		return 0
	}

	/* Allocate the 0-d result first so the loop can write into it. */
	resv := PyArray_NewFromDescr(ts, &PyArray_Type, descrs[0], 0, nil, nil, nullptr, 0, vm.NULL)
	if resv.IsNULL() {
		return -1
	}
	result := asArray(resv)
	accum := PyArray_BYTES(result)
	has_initial := 0
	if ufuncimpl.GetReductionInitial != nil {
		has_initial = ufuncimpl.GetReductionInitial(ts, context, 0 /*reduction_is_empty*/, accum)
		if has_initial < 0 {
			return -1
		}
	}

	/*
	 * For C/F-contiguous N-D arrays the stride is always elsize; for 1-D
	 * arrays we need the actual stride to handle non-contiguous slices.
	 */
	arr_stride := PyArray_TRIVIAL_PAIR_ITERATION_STRIDE(count, arr)
	src := PyArray_BYTES(arr)
	if has_initial == 0 {
		/*
		 * No identity available -- seed the accumulator with arr[0] and
		 * reduce over arr[1:].
		 */
		copy(accum.bytes(int(descrs[1].Elsize)), src.bytes(int(descrs[1].Elsize)))
		src = src.add(arr_stride)
		count -= 1
	}
	if count == 0 {
		/* Single-element input with no identity -- accum already holds arr[0]. */
		*out_result = result
		return 1
	}

	strides := []npy_intp{0, arr_stride, 0}
	var strided_loop PyArrayMethod_StridedLoop
	var auxdata NpyAuxData
	var flags NPY_ARRAYMETHOD_FLAGS
	if ufuncimpl.GetStridedLoop(ts, context, 1 /*aligned*/, 0 /*move_references*/, strides,
		&strided_loop, &auxdata, &flags) < 0 {
		return -1
	}
	needs_fperr := flags&NPY_METH_NO_FLOATINGPOINT_ERRORS == 0
	var barrier fpstatus.Barrier
	if needs_fperr {
		fpstatus.ClearFloatstatusBarrier(&barrier)
	}
	var threads npyThreads
	if flags&NPY_METH_REQUIRES_PYAPI == 0 {
		threads.beginThresholded(ts, count)
	}
	data := []dataptr{accum, src, accum}
	res := strided_loop(ts, context, data, []npy_intp{count}, strides, auxdata)
	threads.end()
	NPY_AUXDATA_FREE(auxdata)
	if res == 0 && vm.PyErr_Occurred(ts) != nil {
		res = -1
	}
	if res == 0 && needs_fperr {
		res = _check_ufunc_fperr(ts, errormask, "reduce", &barrier)
	}
	barrier.Release()
	if res < 0 {
		return -1
	}
	*out_result = result
	return 1
}

// PyUFunc_Reduce is ufunc.reduce once the arguments are parsed.
func PyUFunc_Reduce(ts *vm.ThreadState, ufunc *PyUFuncObject,
	arr, out *PyArrayObject,
	naxes int, axes []int, signature []*PyArray_DTypeMeta, keepdims int,
	initial vm.Value, wheremask *PyArrayObject) *PyArrayObject {
	var axis_flags [NPY_MAXDIMS]bool

	ufunc_name := ufunc_get_name_cstr(ufunc)
	/* These parameters come from a TLS global */
	buffersize, errormask := 0, 0

	ndim := PyArray_NDIM(arr)

	/* Create an array of flags for reduction */
	for iaxes := 0; iaxes < naxes; iaxes++ {
		axis := axes[iaxes]
		if axis_flags[axis] {
			vm.PyErr_SetString(ts, vm.PyExc_ValueError, "duplicate value in 'axis'")
			return nil
		}
		axis_flags[axis] = true
	}

	if _get_bufsize_errmask(ts, &buffersize, &errormask) < 0 {
		return nil
	}

	descrs := make([]*PyArray_Descr, 3)
	ufuncimpl := reducelike_promote_and_resolve(ts, ufunc,
		arr, out, signature, false, descrs, NPY_UNSAFE_CASTING, "reduce")
	if ufuncimpl == nil {
		return nil
	}

	context := PyArrayMethod_Context{Descriptors: descrs}
	context.Caller = vm.ValueOf(ufunc)
	context.Method = ufuncimpl

	var result *PyArrayObject

	fast_status := try_reduce_contiguous(ts,
		&context, arr, descrs, out, wheremask, initial,
		ndim, naxes, keepdims, errormask, &result)
	if fast_status < 0 {
		return nil
	}
	if fast_status == 0 {
		/* Fast path did not apply; run the full reduction. */
		result = PyUFunc_ReduceWrapper(ts, &context,
			arr, out, wheremask, axis_flags[:ndim], keepdims,
			initial, reduce_loop, npy_intp(buffersize), ufunc_name, errormask)
	}
	return result
}

/* reduction.c */

// count_axes counts the number of dimensions selected in axis_flags.
func count_axes(ndim int, axis_flags []bool) int {
	naxes := 0
	for idim := 0; idim < ndim; idim++ {
		if axis_flags[idim] {
			naxes++
		}
	}
	return naxes
}

// PyArray_CopyInitialReduceValues initializes a result array for a
// reduction operation which has no identity, copying the subarray indexed
// at zero along each reduction axis into result. It returns -1 on error,
// and otherwise the number of elements already initialized.
func PyArray_CopyInitialReduceValues(ts *vm.ThreadState,
	result, operand *PyArrayObject,
	axis_flags []bool, funcname string,
	keepdims int) npy_intp {
	var shape, strides [NPY_MAXDIMS]npy_intp
	shape_orig := PyArray_SHAPE(operand)
	strides_orig := PyArray_STRIDES(operand)
	ndim := PyArray_NDIM(operand)

	/*
	 * Copy the subarray of the first element along each reduction axis.
	 *
	 * Adjust the shape to only look at the first element along
	 * any of the reduction axes. If keepdims is False remove the axes
	 * entirely.
	 */
	idim_out := 0
	size := npy_intp(1)
	for idim := 0; idim < ndim; idim++ {
		if axis_flags[idim] {
			if shape_orig[idim] == 0 {
				vm.PyErr_Format(ts, vm.PyExc_ValueError,
					"zero-size array to reduction operation %s "+
						"which has no identity", funcname)
				return -1
			}
			if keepdims != 0 {
				shape[idim_out] = 1
				strides[idim_out] = 0
				idim_out++
			}
		} else {
			size *= shape_orig[idim]
			shape[idim_out] = shape_orig[idim]
			strides[idim_out] = strides_orig[idim]
			idim_out++
		}
	}

	descr := PyArray_DESCR(operand)
	op_view := PyArray_NewFromDescr(ts, &PyArray_Type, descr, idim_out, shape[:idim_out], strides[:idim_out],
		PyArray_DATA(operand), 0, vm.NULL)
	if op_view.IsNULL() {
		return -1
	}

	/*
	 * Copy the elements into the result to start.
	 */
	if PyArray_CopyInto(ts, result, asArray(op_view)) < 0 {
		return -1
	}

	/*
	 * If there were no reduction axes, we would already be done here.
	 * Note that if there is only a single reduction axis, in principle the
	 * iteration could be set up more efficiently here by removing that
	 * axis before setting up the iterator (simplifying the iteration since
	 * `skip_first_count` (the returned size) can be set to 0).
	 */
	return size
}

// PyUFunc_ReduceWrapper executes all the standard NumPy reduction
// function boilerplate code, just calling the appropriate inner loop
// function where necessary.
func PyUFunc_ReduceWrapper(ts *vm.ThreadState, context *PyArrayMethod_Context,
	operand, out, wheremask *PyArrayObject,
	axis_flags []bool, keepdims int,
	initial vm.Value, loop PyArray_ReduceLoopFunc,
	buffersize npy_intp, funcname string, errormask int) *PyArrayObject {
	var result *PyArrayObject
	skip_first_count := npy_intp(0)

	/* Iterator parameters */
	var iter *NpyIter
	op := make([]*PyArrayObject, 3)
	op_dtypes := make([]*PyArray_Descr, 3)
	op_flags := make([]uint32, 3)

	/* Loop auxdata (must be freed on error) */
	var auxdata NpyAuxData

	/* Set up the iterator */
	op[0] = out
	op[1] = operand
	op_dtypes[0] = context.Descriptors[0]
	op_dtypes[1] = context.Descriptors[1]

	/* Buffer to use when we need an initial value */
	var initial_buf dataptr
	have_initial_buf := false

	var barrier fpstatus.Barrier
	fail := func() *PyArrayObject {
		barrier.Release()
		NPY_AUXDATA_FREE(auxdata)
		if iter != nil {
			NpyIter_Deallocate(ts, iter)
		}
		return nil
	}

	/* More than one axis means multiple orders are possible */
	if context.Method.Flags&NPY_METH_IS_REORDERABLE == 0 &&
		count_axes(PyArray_NDIM(operand), axis_flags) > 1 {
		vm.PyErr_Format(ts, vm.PyExc_ValueError,
			"reduction operation '%s' is not reorderable, "+
				"so at most one axis may be specified",
			funcname)
		return fail()
	}

	it_flags := uint32(NPY_ITER_BUFFERED |
		NPY_ITER_EXTERNAL_LOOP |
		NPY_ITER_GROWINNER |
		NPY_ITER_ZEROSIZE_OK |
		NPY_ITER_REFS_OK |
		NPY_ITER_DELAY_BUFALLOC |
		/*
		 * stride negation (if reorderable) could currently misalign the
		 * first-visit and initial value copy logic.
		 */
		NPY_ITER_DONT_NEGATE_STRIDES |
		NPY_ITER_COPY_IF_OVERLAP)

	op_flags[0] = NPY_ITER_READWRITE |
		NPY_ITER_ALIGNED |
		NPY_ITER_ALLOCATE |
		NPY_ITER_NO_SUBTYPE
	op_flags[1] = NPY_ITER_READONLY |
		NPY_ITER_ALIGNED |
		NPY_ITER_NO_BROADCAST

	nop := 2
	if wheremask != nil {
		op[2] = wheremask
		/* wheremask is guaranteed to be NPY_BOOL, so borrow its reference */
		op_dtypes[2] = PyArray_DESCR(wheremask)
		op_flags[2] = NPY_ITER_READONLY
		nop = 3
	}

	/* Set up result array axes mapping, operand and wheremask use default */
	result_axes := make([]int, PyArray_NDIM(operand))
	op_axes := [][]int{result_axes, nil, nil}

	curr_axis := 0
	for i := 0; i < PyArray_NDIM(operand); i++ {
		if axis_flags[i] {
			if keepdims != 0 {
				result_axes[i] = NPY_ITER_REDUCTION_AXIS(curr_axis)
				curr_axis++
			} else {
				result_axes[i] = NPY_ITER_REDUCTION_AXIS(-1)
			}
		} else {
			result_axes[i] = curr_axis
			curr_axis++
		}
	}
	if out != nil {
		/* NpyIter does not raise a good error message in this common case. */
		if curr_axis != PyArray_NDIM(out) {
			if keepdims != 0 {
				vm.PyErr_Format(ts, vm.PyExc_ValueError,
					"output parameter for reduction operation %s has the "+
						"wrong number of dimensions: Found %d but expected %d "+
						"(must match the operand's when keepdims=True)",
					funcname, PyArray_NDIM(out), curr_axis)
			} else {
				vm.PyErr_Format(ts, vm.PyExc_ValueError,
					"output parameter for reduction operation %s has the "+
						"wrong number of dimensions: Found %d but expected %d",
					funcname, PyArray_NDIM(out), curr_axis)
			}
			return fail()
		}
	}

	iter = NpyIter_AdvancedNew(ts, nop, op[:nop], it_flags,
		NPY_KEEPORDER, NPY_UNSAFE_CASTING,
		op_flags[:nop],
		op_dtypes[:nop],
		PyArray_NDIM(operand), op_axes[:nop], nil, buffersize)
	if iter == nil {
		return fail()
	}

	/*
	 * Build the 2 -> 1 reduction-loop descriptor layout:
	 * [accumulator, stream, output].  The accumulator and output
	 * slots both use the iterator's realized output descriptor.
	 *
	 * `op_dtypes` must track the same descriptor for the initial-value buffer.
	 */
	iter_context := *context
	iter_descrs := NpyIter_GetDescrArray(iter)
	iter_context.Descriptors = []*PyArray_Descr{iter_descrs[0], iter_descrs[1], iter_descrs[0]}
	op_dtypes[0] = iter_descrs[0]
	context = &iter_context

	empty_iteration := NpyIter_GetIterSize(iter) == 0
	result = NpyIter_GetOperandArray(iter)[0]

	/*
	 * Get the initial value (if it exists).  If the iteration is empty
	 * then we assume the reduction is also empty.  The reason is that when
	 * the outer iteration is empty we just won't use the initial value
	 * in any case.  (`np.sum(np.zeros((0, 3)), axis=0)` is a length 3
	 * reduction but has an empty result.)
	 */
	if (initial.IsNULL() && context.Method.GetReductionInitial == nil) ||
		vm.Is(initial, vm.Py_None) {
		/* There is no initial value, or initial value was explicitly unset */
	} else {
		/* Not all functions will need initialization, but init always: */
		initial_buf = newRawBuffer(int(op_dtypes[0].Elsize))
		have_initial_buf = true
		if !initial.IsNULL() {
			/* must use user provided initial value */
			if PyArray_Pack(ts, op_dtypes[0], initial_buf, initial) < 0 {
				return fail()
			}
		} else {
			/*
			 * Fetch initial from ArrayMethod, we pretend the reduction is
			 * empty when the iteration is.  This may be wrong, but when it is,
			 * we will not need the identity as the result is also empty.
			 */
			var empty npy_bool
			if empty_iteration {
				empty = 1
			}
			has_initial := context.Method.GetReductionInitial(ts, context, empty, initial_buf)
			if has_initial < 0 {
				return fail()
			}
			if has_initial == 0 {
				/* We have no initial value available, free buffer to indicate */
				have_initial_buf = false
			}
		}
	}

	var strided_loop PyArrayMethod_StridedLoop
	var flags NPY_ARRAYMETHOD_FLAGS

	strideptr := NpyIter_GetInnerStrideArray(iter)
	if wheremask != nil {
		notTranslated(ts, "PyArrayMethod_GetMaskedStridedLoop")
		return fail()
	}
	if context.Method.GetStridedLoop(ts, context,
		1, 0, strideptr, &strided_loop, &auxdata, &flags) < 0 {
		return fail()
	}
	flags = PyArrayMethod_COMBINED_FLAGS(flags, NpyIter_GetTransferFlags(iter))

	needs_api := flags&NPY_METH_REQUIRES_PYAPI != 0
	if flags&NPY_METH_NO_FLOATINGPOINT_ERRORS == 0 {
		/* Start with the floating-point exception flags cleared */
		fpstatus.ClearFloatstatusBarrier(&barrier)
	}

	/*
	 * Initialize the result to the reduction unit if possible,
	 * otherwise copy the initial values and get a view to the rest.
	 */
	if have_initial_buf {
		/* Loop provided an identity or default value, assign to result. */
		ret := raw_array_assign_scalar(ts,
			PyArray_NDIM(result), PyArray_DIMS(result),
			PyArray_DESCR(result),
			PyArray_BYTES(result), PyArray_STRIDES(result),
			op_dtypes[0], initial_buf, NPY_UNSAFE_CASTING)
		if ret < 0 {
			return fail()
		}
	} else {
		/* Can only use where with an initial (from identity or argument) */
		if wheremask != nil {
			vm.PyErr_Format(ts, vm.PyExc_ValueError,
				"reduction operation '%s' does not have an identity, "+
					"so to use a where mask one has to specify 'initial'",
				funcname)
			return fail()
		}

		/*
		 * For 1-D skip_first_count could be optimized to 0, but no-identity
		 * reductions are not super common.
		 * (see also comment in CopyInitialReduceValues)
		 */
		skip_first_count = PyArray_CopyInitialReduceValues(ts,
			result, operand, axis_flags, funcname, keepdims)
		if skip_first_count < 0 {
			return fail()
		}
	}

	if NpyIter_Reset(ts, iter, nil) == 0 {
		return fail()
	}

	if !empty_iteration {
		iternext := NpyIter_GetIterNext(ts, iter, nil)
		if iternext == nil {
			return fail()
		}
		dataptr := NpyIter_GetDataPtrArray(iter)
		countptr := NpyIter_GetInnerLoopSizePtr(iter)

		if loop(ts, context, strided_loop, auxdata,
			iter, dataptr, strideptr, countptr, iternext,
			needs_api, skip_first_count) < 0 {
			return fail()
		}
	}

	if flags&NPY_METH_NO_FLOATINGPOINT_ERRORS == 0 {
		/* NOTE: We could check float errors even on error */
		if _check_ufunc_fperr(ts, errormask, "reduce", &barrier) < 0 {
			return fail()
		}
	}
	barrier.Release()

	if out != nil {
		result = out
	}

	NPY_AUXDATA_FREE(auxdata)
	if NpyIter_Deallocate(ts, iter) == 0 {
		return nil
	}
	return result
}
