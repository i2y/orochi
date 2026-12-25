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
	// first is C's *name: 0 at the end of the string.
	first := func(name string) byte {
		if name == "" {
			return 0
		}
		return name[0]
	}
	for i, sp := range specs {
		name := sp.name
		if first(name) == '|' {
			name = name[1:]
		} else if first(name) != '$' {
			nrequired++
		}
		if first(name) == '$' {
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
	not_NoValue := func(ts *vm.ThreadState, obj vm.Value) bool {
		if vm.Is(obj, npy_state(ts).Pydata._NoValue) {
			initial = vm.NULL
		} else {
			initial = obj
		}
		return true
	}
	var indices_obj vm.Value
	var indices *PyArrayObject
	if operation == UFUNC_REDUCEAT {
		if npy_parse_arguments(ts, "reduceat", args, len_args, kwnames, []npy_arg_spec{
			{"array", nil, &op},
			{"indices", nil, &indices_obj},
			{"|axis", nil, &axes_obj},
			{"|dtype", nil, &otype_obj},
			{"|out", nil, &out_obj},
		}) < 0 {
			return vm.NULL
		}
		/* Prepare inputs for PyUfunc_CheckOverride */
		full_args.in = vm.PyTuple_Pack(op, indices_obj)
		out_is_passed_by_position = len_args >= 5
	} else if operation == UFUNC_ACCUMULATE {
		if npy_parse_arguments(ts, "accumulate", args, len_args, kwnames, []npy_arg_spec{
			{"array", nil, &op},
			{"|axis", nil, &axes_obj},
			{"|dtype", nil, &otype_obj},
			{"|out", nil, &out_obj},
		}) < 0 {
			return vm.NULL
		}
		/* Prepare input for PyUfunc_CheckOverride */
		full_args.in = vm.PyTuple_Pack(op)
		out_is_passed_by_position = len_args >= 4
	} else {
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
	}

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
		full_args.in, full_args.out, wheremask_obj,
		args, len_args, kwnames, &override) != 0 {
		return vm.NULL
	} else if !override.IsNULL() {
		return override
	}

	/* Finish parsing of all parameters (no matter which reduce-like) */
	if !indices_obj.IsNULL() {
		indtype := PyArray_DescrFromType(ts, NPY_INTP)

		indv := PyArray_FromAny(ts, indices_obj,
			indtype, 1, 1, NPY_ARRAY_CARRAY, vm.NULL)
		if indv.IsNULL() {
			return vm.NULL
		}
		indices = asArray(indv)
	}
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
	if !wheremask_obj.IsNULL() && _wheremask_converter(ts, wheremask_obj, &wheremask) == 0 {
		return vm.NULL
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

	switch operation {
	case UFUNC_REDUCE:
		ret = PyUFunc_Reduce(ts, ufunc, mp, out, naxes, axes, signature, keepdims, initial, wheremask)
	case UFUNC_ACCUMULATE:
		if ndim == 0 {
			vm.PyErr_SetString(ts, vm.PyExc_TypeError, "cannot accumulate on a scalar")
			return vm.NULL
		}
		if naxes != 1 {
			vm.PyErr_SetString(ts, vm.PyExc_ValueError,
				"accumulate does not allow multiple axes")
			return vm.NULL
		}
		ret = PyUFunc_Accumulate(ts, ufunc, mp, out, axes[0], signature)
	case UFUNC_REDUCEAT:
		if ndim == 0 {
			vm.PyErr_SetString(ts, vm.PyExc_TypeError, "cannot reduceat on a scalar")
			return vm.NULL
		}
		if naxes != 1 {
			vm.PyErr_SetString(ts, vm.PyExc_ValueError,
				"reduceat does not allow multiple axes")
			return vm.NULL
		}
		ret = PyUFunc_Reduceat(ts, ufunc, mp, indices, out, axes[0], signature)
	}
	if ret == nil {
		return vm.NULL
	}

	/* Wrap and return the output */
	var wrap, wrap_type vm.Value
	if npy_find_array_wrap(ts, []vm.Value{op}, &wrap, &wrap_type) < 0 {
		return vm.NULL
	}

	/* TODO: Data is mutated, so force_wrap like a normal ufunc call does */
	return npy_apply_wrap(ts, arrayValue(ret), out_obj, wrap, wrap_type, nil,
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
	defer barrier.Release()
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
	defer barrier.Release()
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
		if PyArrayMethod_GetMaskedStridedLoop(ts, context,
			1, strideptr, &strided_loop, &auxdata, &flags) < 0 {
			return fail()
		}
	} else {
		if context.Method.GetStridedLoop(ts, context,
			1, 0, strideptr, &strided_loop, &auxdata, &flags) < 0 {
			return fail()
		}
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

// PyUFunc_Accumulate is ufunc.accumulate on the array arr along axis.
func PyUFunc_Accumulate(ts *vm.ThreadState, ufunc *PyUFuncObject, arr, out *PyArrayObject,
	axis int, signature []*PyArray_DTypeMeta) *PyArrayObject {
	var op [2]*PyArrayObject
	var op_axes_arrays [2][NPY_MAXDIMS]int
	op_axes := [][]int{op_axes_arrays[0][:], op_axes_arrays[1][:]}
	var op_flags [2]uint32
	var ndim int
	var need_outer_iterator bool
	res := 0
	var copy_info NPY_cast_info
	NPY_cast_info_init(&copy_info)

	var strided_loop PyArrayMethod_StridedLoop
	var auxdata NpyAuxData
	var iter *NpyIter
	var barrier fpstatus.Barrier
	defer barrier.Release()
	var threads npyThreads

	/* These parameters come from a TLS global */
	var buffersize, errormask int

	if _get_bufsize_errmask(ts, &buffersize, &errormask) < 0 {
		return nil
	}

	descrs := make([]*PyArray_Descr, 3)
	ufuncimpl := reducelike_promote_and_resolve(ts, ufunc,
		arr, out, signature, true, descrs, NPY_UNSAFE_CASTING,
		"accumulate")
	if ufuncimpl == nil {
		return nil
	}

	/*
	 * The below code assumes that all descriptors are interchangeable, we
	 * allow them to not be strictly identical (but they typically should be)
	 */

	var context PyArrayMethod_Context
	NPY_context_init(&context, descrs)
	context.Caller = vm.ValueOf(ufunc)
	context.Method = ufuncimpl

	ndim = PyArray_NDIM(arr)

	/* Set up the op_axes for the outer loop */
	for idim := 0; idim < ndim; idim++ {
		op_axes_arrays[0][idim] = idim
		op_axes_arrays[1][idim] = idim
	}

	/* The per-operand flags for the outer loop */
	op_flags[0] = NPY_ITER_READWRITE |
		NPY_ITER_NO_BROADCAST |
		NPY_ITER_ALLOCATE |
		NPY_ITER_NO_SUBTYPE
	op_flags[1] = NPY_ITER_READONLY

	op[0] = out
	op[1] = arr

	need_outer_iterator = ndim > 1
	/* We can't buffer, so must do UPDATEIFCOPY */
	if !PyArray_ISALIGNED(arr) || (out != nil && !PyArray_ISALIGNED(out)) ||
		PyArray_EquivTypes(ts, descrs[1], PyArray_DESCR(arr)) == 0 ||
		(out != nil &&
			PyArray_EquivTypes(ts, descrs[0], PyArray_DESCR(out)) == 0) {
		need_outer_iterator = true
	} else if out != nil && solve_may_share_memory(out, arr, NPY_MAY_SHARE_BOUNDS) != 0 {
		/* If input and output overlap in memory, use iterator to figure it out */
		need_outer_iterator = true
	}

	fail := func() *PyArrayObject {
		threads.end()
		barrier.Release()
		NPY_AUXDATA_FREE(auxdata)
		NPY_cast_info_xfree(&copy_info)
		NpyIter_Deallocate(ts, iter)
		return nil
	}

	if need_outer_iterator {
		ndim_iter := 0
		flags := uint32(NPY_ITER_ZEROSIZE_OK |
			NPY_ITER_REFS_OK |
			NPY_ITER_COPY_IF_OVERLAP)

		/*
		 * The way accumulate is set up, we can't do buffering,
		 * so make a copy instead when necessary.
		 */
		ndim_iter = ndim
		flags |= NPY_ITER_MULTI_INDEX
		/*
		 * Add some more flags.
		 *
		 * The accumulation outer loop is 'elementwise' over the array, so turn
		 * on NPY_ITER_OVERLAP_ASSUME_ELEMENTWISE. That is, in-place
		 * accumulate(x, out=x) is safe to do without temporary copies.
		 */
		op_flags[0] |= NPY_ITER_UPDATEIFCOPY | NPY_ITER_ALIGNED | NPY_ITER_OVERLAP_ASSUME_ELEMENTWISE
		op_flags[1] |= NPY_ITER_COPY | NPY_ITER_ALIGNED | NPY_ITER_OVERLAP_ASSUME_ELEMENTWISE

		iter = NpyIter_AdvancedNew(ts, 2, op[:], flags,
			NPY_KEEPORDER, NPY_UNSAFE_CASTING,
			op_flags[:], descrs[:2],
			ndim_iter, op_axes, nil, 0)
		if iter == nil {
			return fail()
		}

		/* In case COPY or UPDATEIFCOPY occurred */
		op[0] = NpyIter_GetOperandArray(iter)[0]
		op[1] = NpyIter_GetOperandArray(iter)[1]

		if NpyIter_RemoveAxis(ts, iter, axis) != NPY_SUCCEED {
			return fail()
		}
		if NpyIter_RemoveMultiIndex(ts, iter) != NPY_SUCCEED {
			return fail()
		}
	}

	/* Get the output from the iterator if it was allocated */
	if out == nil {
		if iter != nil {
			out = NpyIter_GetOperandArray(iter)[0]
			op[0] = out
		} else {
			dtype := descrs[0]
			outv := PyArray_NewFromDescr_int(ts,
				&PyArray_Type, dtype,
				ndim, PyArray_DIMS(op[1]), nil, dataptr{},
				0, vm.NULL, vm.NULL, _NPY_ARRAY_ENSURE_DTYPE_IDENTITY)
			if outv.IsNULL() {
				return fail()
			}
			out = asArray(outv)
			op[0] = out
		}
	}

	if PyArray_NDIM(op[0]) != PyArray_NDIM(op[1]) ||
		!PyArray_CompareLists(PyArray_DIMS(op[0]),
			PyArray_DIMS(op[1]),
			PyArray_NDIM(op[0])) {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError,
			"provided out is the wrong size "+
				"for the accumulation.")
		return fail()
	}

	/* The loop descriptors borrow from the final iterator/array operands. */
	loop_descrs := []*PyArray_Descr{descrs[0], descrs[1], descrs[2]}
	if NPY_DT_SLOTS(NPY_DTYPE(descrs[0])).FinalizeDescr != nil {
		loop_descrs[0] = PyArray_DESCR(op[0])
		loop_descrs[2] = PyArray_DESCR(op[0])
	}
	if NPY_DT_SLOTS(NPY_DTYPE(descrs[1])).FinalizeDescr != nil {
		loop_descrs[1] = PyArray_DESCR(op[1])
	}
	context.Descriptors = loop_descrs

	fixed_strides := make([]npy_intp, 3)
	if need_outer_iterator {
		NpyIter_GetInnerFixedStrideArray(iter, fixed_strides)
	} else {
		fixed_strides[0] = PyArray_STRIDES(op[0])[axis]
		fixed_strides[1] = PyArray_STRIDES(op[1])[axis]
	}
	// First argument is also passed as output (e.g. see dataptr below).
	fixed_strides[2] = fixed_strides[0]

	var flags NPY_ARRAYMETHOD_FLAGS
	if ufuncimpl.GetStridedLoop(ts, &context,
		1, 0, fixed_strides, &strided_loop, &auxdata, &flags) < 0 {
		return fail()
	}

	/* Set up function to copy the first element if it has references */
	if PyDataType_REFCHK(loop_descrs[2]) {
		var copy_flags NPY_ARRAYMETHOD_FLAGS
		/* Setup guarantees aligned here. */
		if PyArray_GetDTypeTransferFunction(ts,
			1, 0, 0, loop_descrs[1], loop_descrs[2], 0, &copy_info,
			&copy_flags) == NPY_FAIL {
			return fail()
		}
		flags = PyArrayMethod_COMBINED_FLAGS(flags, copy_flags)
	}

	if iter != nil {
		flags = PyArrayMethod_COMBINED_FLAGS(flags, NPY_ARRAYMETHOD_FLAGS(NpyIter_GetTransferFlags(iter)))
	}

	needs_api := flags&NPY_METH_REQUIRES_PYAPI != 0
	if flags&NPY_METH_NO_FLOATINGPOINT_ERRORS == 0 {
		/* Start with the floating-point exception flags cleared */
		fpstatus.ClearFloatstatusBarrier(&barrier)
	}

	/*
	 * If the reduction axis has size zero, either return the reduction
	 * unit for UFUNC_REDUCE, or return the zero-sized output array
	 * for UFUNC_ACCUMULATE.
	 */
	if PyArray_DIM(op[1], axis) == 0 {
		goto finish
	} else if PyArray_SIZE(op[0]) == 0 {
		goto finish
	}

	if iter != nil && NpyIter_GetIterSize(iter) != 0 {
		var dataptr_copy [3]dataptr
		var stride_copy [3]npy_intp
		var count_m1, stride0, stride1 npy_intp

		itemsize := int(loop_descrs[0].Elsize)

		/* Get the variables needed for the loop */
		iternext := NpyIter_GetIterNext(ts, iter, nil)
		if iternext == nil {
			return fail()
		}
		dataptr := NpyIter_GetDataPtrArray(iter)

		/* Execute the loop with just the outer iterator */
		count_m1 = PyArray_DIM(op[1], axis) - 1
		stride0, stride1 = 0, PyArray_STRIDE(op[1], axis)

		stride0 = PyArray_STRIDE(op[0], axis)

		stride_copy[0] = stride0
		stride_copy[1] = stride1
		stride_copy[2] = stride0

		if !needs_api {
			threads.beginThresholded(ts, NpyIter_GetIterSize(iter))
		}

		for {
			dataptr_copy[0] = dataptr[0]
			dataptr_copy[1] = dataptr[1]
			dataptr_copy[2] = dataptr[0]

			/*
			 * Copy the first element to start the reduction.
			 *
			 * Output (dataptr[0]) and input (dataptr[1]) may point to
			 * the same memory, e.g. np.add.accumulate(a, out=a).
			 */
			if copy_info.Func != nil {
				if copy_info.Func(ts, &copy_info.Context,
					dataptr_copy[1:], []npy_intp{1},
					stride_copy[1:], copy_info.Auxdata) < 0 {
					return fail()
				}
			} else {
				copy(dataptr_copy[2].bytes(itemsize), dataptr_copy[1].bytes(itemsize))
			}

			if count_m1 > 0 {
				/* Turn the two items into three for the inner loop */
				dataptr_copy[1] = dataptr_copy[1].add(stride1)
				dataptr_copy[2] = dataptr_copy[2].add(stride0)
				res = strided_loop(ts, &context,
					dataptr_copy[:], []npy_intp{count_m1}, stride_copy[:], auxdata)
			}
			if !(res == 0 && iternext(ts, iter) != 0) {
				break
			}
		}

		threads.end()
	} else if iter == nil {
		var dataptr_copy [3]dataptr

		itemsize := int(loop_descrs[0].Elsize)

		/* Execute the loop with no iterators */
		count := PyArray_DIM(op[1], axis)
		stride0, stride1 := npy_intp(0), PyArray_STRIDE(op[1], axis)

		stride0 = PyArray_STRIDE(op[0], axis)

		/* Turn the two items into three for the inner loop */
		dataptr_copy[0] = PyArray_BYTES(op[0])
		dataptr_copy[1] = PyArray_BYTES(op[1])
		dataptr_copy[2] = PyArray_BYTES(op[0])

		/*
		 * Copy the first element to start the reduction.
		 *
		 * Output (dataptr[0]) and input (dataptr[1]) may point to the
		 * same memory, e.g. np.add.accumulate(a, out=a).
		 */
		if copy_info.Func != nil {
			strides := []npy_intp{npy_intp(itemsize), npy_intp(itemsize)}
			if copy_info.Func(ts, &copy_info.Context,
				dataptr_copy[1:], []npy_intp{1},
				strides, copy_info.Auxdata) < 0 {
				return fail()
			}
		} else {
			copy(dataptr_copy[2].bytes(itemsize), dataptr_copy[1].bytes(itemsize))
		}

		if count > 1 {
			count--
			dataptr_copy[1] = dataptr_copy[1].add(stride1)
			dataptr_copy[2] = dataptr_copy[2].add(stride0)

			if !needs_api {
				threads.beginThresholded(ts, count)
			}

			res = strided_loop(ts, &context,
				dataptr_copy[:], []npy_intp{count}, fixed_strides, auxdata)

			threads.end()
		}
	}

finish:
	NPY_AUXDATA_FREE(auxdata)
	NPY_cast_info_xfree(&copy_info)

	if NpyIter_Deallocate(ts, iter) == 0 {
		res = -1
	}

	if res == 0 && flags&NPY_METH_NO_FLOATINGPOINT_ERRORS == 0 {
		/* NOTE: We could check float errors even when `res < 0` */
		res = _check_ufunc_fperr(ts, errormask, "accumulate", &barrier)
	}
	barrier.Release()

	if res < 0 {
		return nil
	}
	return out
}

// PyUFunc_Reduceat is ufunc.reduceat on the array arr along axis, at the
// indices ind (a validated one-dimensional intp array).
//
// This code handles reduceat, the reduction over the slices between the
// indices, like accumulate it cannot buffer.
func PyUFunc_Reduceat(ts *vm.ThreadState, ufunc *PyUFuncObject, arr, ind, out *PyArrayObject,
	axis int, signature []*PyArray_DTypeMeta) *PyArrayObject {
	var op [3]*PyArrayObject
	var op_axes_arrays [3][NPY_MAXDIMS]int
	op_axes := [][]int{op_axes_arrays[0][:], op_axes_arrays[1][:],
		op_axes_arrays[2][:]}
	var op_flags [3]uint32
	var ndim int
	need_outer_iterator := false

	res := 0

	var iter *NpyIter

	var strided_loop PyArrayMethod_StridedLoop
	var auxdata NpyAuxData
	var barrier fpstatus.Barrier
	defer barrier.Release()
	var threads npyThreads

	/* The reduceat indices - ind must be validated outside this call */
	var i, ind_size, red_axis_size npy_intp

	ufunc_name := ufunc_get_name_cstr(ufunc)
	opname := "reduceat"

	/* These parameters come from a TLS global */
	var buffersize, errormask int

	reduceat_data := PyArray_BYTES(ind)
	// orochi: reduceat_ind[i] reads the intp at index i of the C
	// contiguous ind.
	reduceat_ind := func(i npy_intp) npy_intp {
		return npy_intp(int64(loadUint64(reduceat_data.add(i * 8))))
	}
	ind_size = PyArray_DIM(ind, 0)
	red_axis_size = PyArray_DIM(arr, axis)

	/* Check for out-of-bounds values in indices array */
	for i = 0; i < ind_size; i++ {
		if reduceat_ind(i) < 0 || reduceat_ind(i) >= red_axis_size {
			vm.PyErr_Format(ts, vm.PyExc_IndexError,
				"index %d out-of-bounds in %s.%s [0, %d)",
				reduceat_ind(i), ufunc_name, opname, red_axis_size)
			return nil
		}
	}

	if _get_bufsize_errmask(ts, &buffersize, &errormask) < 0 {
		return nil
	}

	descrs := make([]*PyArray_Descr, 3)
	ufuncimpl := reducelike_promote_and_resolve(ts, ufunc,
		arr, out, signature, true, descrs, NPY_UNSAFE_CASTING,
		"reduceat")
	if ufuncimpl == nil {
		return nil
	}

	fail := func() *PyArrayObject {
		threads.end()
		barrier.Release()
		NPY_AUXDATA_FREE(auxdata)
		NpyIter_Deallocate(ts, iter)
		return nil
	}

	/*
	 * The below code assumes that all descriptors are interchangeable, we
	 * allow them to not be strictly identical (but they typically should be)
	 */

	if PyDataType_REFCHK(descrs[2]) && descrs[2].TypeNum != NPY_OBJECT {
		/* This can be removed, but the initial element copy needs fixing */
		vm.PyErr_SetString(ts, vm.PyExc_TypeError,
			"reduceat currently only supports `object` dtype with "+
				"references")
		return fail()
	}

	var context PyArrayMethod_Context
	NPY_context_init(&context, descrs)
	context.Caller = vm.ValueOf(ufunc)
	context.Method = ufuncimpl

	ndim = PyArray_NDIM(arr)

	/* Set up the op_axes for the outer loop */
	for idim := 0; idim < ndim; idim++ {
		/* Use the i-th iteration dimension to match up ind */
		if idim == axis {
			op_axes_arrays[0][idim] = axis
			op_axes_arrays[1][idim] = -1
			op_axes_arrays[2][idim] = 0
		} else {
			op_axes_arrays[0][idim] = idim
			op_axes_arrays[1][idim] = idim
			op_axes_arrays[2][idim] = -1
		}
	}

	op[0] = out
	op[1] = arr
	op[2] = ind

	if out != nil || ndim > 1 || !PyArray_ISALIGNED(arr) ||
		PyArray_EquivTypes(ts, descrs[0], PyArray_DESCR(arr)) == 0 {
		need_outer_iterator = true
	}

	if need_outer_iterator {
		op_dtypes := []*PyArray_Descr{descrs[0], descrs[1], nil}

		flags := uint32(NPY_ITER_ZEROSIZE_OK |
			NPY_ITER_REFS_OK |
			NPY_ITER_MULTI_INDEX |
			NPY_ITER_COPY_IF_OVERLAP)

		/*
		 * The way reduceat is set up, we can't do buffering,
		 * so make a copy instead when necessary using
		 * the UPDATEIFCOPY flag
		 */

		/* The per-operand flags for the outer loop */
		op_flags[0] = NPY_ITER_READWRITE |
			NPY_ITER_NO_BROADCAST |
			NPY_ITER_ALLOCATE |
			NPY_ITER_NO_SUBTYPE |
			NPY_ITER_UPDATEIFCOPY |
			NPY_ITER_ALIGNED
		op_flags[1] = NPY_ITER_READONLY |
			NPY_ITER_COPY |
			NPY_ITER_ALIGNED
		op_flags[2] = NPY_ITER_READONLY

		op_dtypes[1] = op_dtypes[0]

		iter = NpyIter_AdvancedNew(ts, 3, op[:], flags,
			NPY_KEEPORDER, NPY_UNSAFE_CASTING,
			op_flags[:], op_dtypes,
			ndim, op_axes, nil, 0)
		if iter == nil {
			return fail()
		}

		/* Remove the inner loop axis from the outer iterator */
		if NpyIter_RemoveAxis(ts, iter, axis) != NPY_SUCCEED {
			return fail()
		}
		if NpyIter_RemoveMultiIndex(ts, iter) != NPY_SUCCEED {
			return fail()
		}

		/* In case COPY or UPDATEIFCOPY occurred */
		op[0] = NpyIter_GetOperandArray(iter)[0]
		op[1] = NpyIter_GetOperandArray(iter)[1]
		op[2] = NpyIter_GetOperandArray(iter)[2]

		if out == nil {
			out = op[0]
		}
	} else {
		/*
		 * Allocate the output for when there's no outer iterator, we always
		 * use the outer_iteration path when `out` is passed.
		 */
		outv := PyArray_NewFromDescr(ts,
			&PyArray_Type, descrs[0],
			1, []npy_intp{ind_size}, nil, dataptr{},
			0, vm.NULL)
		if outv.IsNULL() {
			return fail()
		}
		out = asArray(outv)
		op[0] = out
	}

	fixed_strides := make([]npy_intp, 3)
	if need_outer_iterator {
		NpyIter_GetInnerFixedStrideArray(iter, fixed_strides)
	} else {
		fixed_strides[1] = PyArray_STRIDES(op[1])[axis]
	}
	/* The reduce axis does not advance here in the strided-loop */
	fixed_strides[0] = 0
	fixed_strides[2] = 0

	var flags NPY_ARRAYMETHOD_FLAGS
	if ufuncimpl.GetStridedLoop(ts, &context,
		1, 0, fixed_strides, &strided_loop, &auxdata, &flags) < 0 {
		return fail()
	}
	if iter != nil {
		flags = PyArrayMethod_COMBINED_FLAGS(flags, NPY_ARRAYMETHOD_FLAGS(NpyIter_GetTransferFlags(iter)))
	}

	needs_api := flags&NPY_METH_REQUIRES_PYAPI != 0
	if flags&NPY_METH_NO_FLOATINGPOINT_ERRORS == 0 {
		/* Start with the floating-point exception flags cleared */
		fpstatus.ClearFloatstatusBarrier(&barrier)
	}

	// copyFirst copies the first element to start the reduction.
	// Output (dataptr[0]) and input (dataptr[1]) may point to the same
	// memory, e.g. np.add.reduceat(a, np.arange(len(a)), out=a).
	copyFirst := func(dst, src dataptr, itemsize int) {
		if descrs[2].TypeNum == NPY_OBJECT {
			// orochi: no reference counts to adjust.
			*dst.obj(0) = *src.obj(0)
		} else {
			copy(dst.bytes(itemsize), src.bytes(itemsize))
		}
	}

	/*
	 * If the output has zero elements, return now.
	 */
	if PyArray_SIZE(op[0]) == 0 {
		goto finish
	}

	if iter != nil && NpyIter_GetIterSize(iter) != 0 {
		var dataptr_copy [3]dataptr
		var stride_copy [3]npy_intp

		var count_m1 npy_intp
		var stride0, stride1 npy_intp
		stride0_ind := PyArray_STRIDE(op[0], axis)

		itemsize := int(descrs[0].Elsize)

		/* Get the variables needed for the loop */
		iternext := NpyIter_GetIterNext(ts, iter, nil)
		if iternext == nil {
			return fail()
		}
		dataptr := NpyIter_GetDataPtrArray(iter)

		/* Execute the loop with just the outer iterator */
		count_m1 = PyArray_DIM(op[1], axis) - 1
		stride0 = 0
		stride1 = PyArray_STRIDE(op[1], axis)

		stride_copy[0] = stride0
		stride_copy[1] = stride1
		stride_copy[2] = stride0

		if !needs_api {
			threads.beginThresholded(ts, NpyIter_GetIterSize(iter))
		}

		for {
			for i = 0; i < ind_size; i++ {
				start := reduceat_ind(i)
				var end npy_intp
				if i == ind_size-1 {
					end = count_m1 + 1
				} else {
					end = reduceat_ind(i + 1)
				}
				count := end - start

				dataptr_copy[0] = dataptr[0].add(stride0_ind * i)
				dataptr_copy[1] = dataptr[1].add(stride1 * start)
				dataptr_copy[2] = dataptr[0].add(stride0_ind * i)

				copyFirst(dataptr_copy[0], dataptr_copy[1], itemsize)

				if count > 1 {
					/* Inner loop like REDUCE */
					count--
					dataptr_copy[1] = dataptr_copy[1].add(stride1)
					res = strided_loop(ts, &context,
						dataptr_copy[:], []npy_intp{count}, stride_copy[:], auxdata)
				}
			}
			if !(res == 0 && iternext(ts, iter) != 0) {
				break
			}
		}

		threads.end()
	} else if iter == nil {
		var dataptr_copy [3]dataptr

		itemsize := int(descrs[0].Elsize)

		stride0_ind := PyArray_STRIDE(op[0], axis)
		stride1 := PyArray_STRIDE(op[1], axis)

		if !needs_api {
			threads.begin(ts)
		}

		for i = 0; i < ind_size; i++ {
			start := reduceat_ind(i)
			var end npy_intp
			if i == ind_size-1 {
				end = PyArray_DIM(arr, axis)
			} else {
				end = reduceat_ind(i + 1)
			}
			count := end - start

			dataptr_copy[0] = PyArray_BYTES(op[0]).add(stride0_ind * i)
			dataptr_copy[1] = PyArray_BYTES(op[1]).add(stride1 * start)
			dataptr_copy[2] = PyArray_BYTES(op[0]).add(stride0_ind * i)

			copyFirst(dataptr_copy[0], dataptr_copy[1], itemsize)

			if count > 1 {
				/* Inner loop like REDUCE */
				count--
				dataptr_copy[1] = dataptr_copy[1].add(stride1)
				res = strided_loop(ts, &context,
					dataptr_copy[:], []npy_intp{count}, fixed_strides, auxdata)
				if res != 0 {
					break
				}
			}
		}

		threads.end()
	}

finish:
	NPY_AUXDATA_FREE(auxdata)

	if NpyIter_Deallocate(ts, iter) == 0 {
		res = -1
	}

	if res == 0 && flags&NPY_METH_NO_FLOATINGPOINT_ERRORS == 0 {
		/* NOTE: We could check float errors even when `res < 0` */
		res = _check_ufunc_fperr(ts, errormask, "reduceat", &barrier)
	}
	barrier.Release()

	if res < 0 {
		return nil
	}
	return out
}
