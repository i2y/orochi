// Translates numpy/_core/src/umath/legacy_array_method.c of NumPy 2.5.5:
// the ArrayMethods that wrap the legacy inner loops of ufuncs.
//
// orochi: the free list of loop data is not translated (Go allocates).

package core

import (
	"github.com/i2y/orochi/internal/vm"
)

type legacy_array_method_auxdata struct {
	/* The legacy loop and additional user data: */
	loop      PyUFuncGenericFunction
	user_data any
	/* Whether to check for PyErr_Occurred(), must require GIL if used */
	pyerr_check bool
}

func (d *legacy_array_method_auxdata) Free()             {}
func (d *legacy_array_method_auxdata) Clone() NpyAuxData { return nil }

func get_new_loop_data(loop PyUFuncGenericFunction, user_data any, pyerr_check bool) NpyAuxData {
	return &legacy_array_method_auxdata{loop: loop, user_data: user_data, pyerr_check: pyerr_check}
}

// generic_wrapped_legacy_loop is a thin wrapper around the legacy loop
// signature.
func generic_wrapped_legacy_loop(ts *vm.ThreadState, context *PyArrayMethod_Context,
	data []dataptr, dimensions []npy_intp, strides []npy_intp, auxdata NpyAuxData) int {
	ldata := auxdata.(*legacy_array_method_auxdata)

	ldata.loop(ts, data, dimensions, strides, ldata.user_data)
	if ldata.pyerr_check && vm.PyErr_Occurred(ts) != nil {
		return -1
	}
	return 0
}

// wrapped_legacy_resolve_descriptors signals that the old type-resolution
// function must be used to resolve the descriptors.
func wrapped_legacy_resolve_descriptors(ts *vm.ThreadState,
	self *PyArrayMethodObject, dtypes []*PyArray_DTypeMeta,
	given_descrs []*PyArray_Descr, loop_descrs []*PyArray_Descr,
	view_offset *npy_intp) NPY_CASTING {
	vm.PyErr_SetString(ts, vm.PyExc_RuntimeError,
		"cannot use legacy wrapping ArrayMethod without calling the ufunc "+
			"itself.  If this error is hit, the solution will be to port the "+
			"legacy ufunc loop implementation to the new API.")
	return -1
}

// simple_legacy_resolve_descriptors is much the same as the default type
// resolver, but tries a bit harder to preserve metadata.
func simple_legacy_resolve_descriptors(ts *vm.ThreadState,
	method *PyArrayMethodObject, dtypes []*PyArray_DTypeMeta,
	given_descrs []*PyArray_Descr, output_descrs []*PyArray_Descr,
	view_offset *npy_intp) NPY_CASTING {
	i := 0
	nin := method.Nin
	nout := method.Nout

	if nin == 2 && nout == 1 && given_descrs[2] != nil && dtypes[0] == dtypes[2] {
		/*
		 * Could be a reduction, which requires `descr[0] is descr[2]`
		 * (identity) at least currently. This is because `op[0] is op[2]`.
		 * (If the output descriptor is not passed, the below works.)
		 */
		output_descrs[2] = NPY_DT_CALL_ensure_canonical(ts, given_descrs[2])
		if output_descrs[2] == nil {
			return -1
		}
		output_descrs[0] = output_descrs[2]
		if dtypes[1] == dtypes[2] {
			/* Same for the second one (accumulation is stricter) */
			output_descrs[1] = output_descrs[2]
		} else {
			output_descrs[1] = NPY_DT_CALL_ensure_canonical(ts, given_descrs[1])
			if output_descrs[1] == nil {
				i = 2
				goto fail
			}
		}
		return NPY_NO_CASTING
	}

	for ; i < nin+nout; i++ {
		if given_descrs[i] != nil {
			output_descrs[i] = NPY_DT_CALL_ensure_canonical(ts, given_descrs[i])
		} else if dtypes[i] == dtypes[0] && i > 0 {
			/* Preserve metadata from the first operand if same dtype */
			output_descrs[i] = output_descrs[0]
		} else {
			output_descrs[i] = NPY_DT_CALL_default_descr(ts, dtypes[i])
		}
		if output_descrs[i] == nil {
			goto fail
		}
	}

	return NPY_NO_CASTING

fail:
	for ; i >= 0; i-- {
		output_descrs[i] = nil
	}
	return -1
}

// get_wrapped_legacy_ufunc_loop grabs the legacy inner-loop.
func get_wrapped_legacy_ufunc_loop(ts *vm.ThreadState, context *PyArrayMethod_Context,
	aligned, move_references int, strides []npy_intp,
	out_loop *PyArrayMethod_StridedLoop, out_transferdata *NpyAuxData,
	flags *NPY_ARRAYMETHOD_FLAGS) int {
	if context.Caller.IsNULL() || !vm.PyObject_TypeCheck(context.Caller, &PyUFunc_Type) {
		vm.PyErr_Format(ts, vm.PyExc_RuntimeError,
			"cannot call %s without its ufunc as caller context.",
			context.Method.Name)
		return -1
	}

	ufunc := vm.ObjectOf[PyUFuncObject](context.Caller)
	var user_data any
	needs_api := 0
	var loop PyUFuncGenericFunction

	/* Note that `needs_api` is not reliable (it was in fact unused normally) */
	if PyUFunc_DefaultLegacyInnerLoopSelector(ts, ufunc,
		context.Descriptors, &loop, &user_data, &needs_api) < 0 {
		return -1
	}
	*flags = context.Method.Flags & NPY_METH_RUNTIME_FLAGS
	if needs_api != 0 {
		*flags |= NPY_METH_REQUIRES_PYAPI
	}

	*out_loop = generic_wrapped_legacy_loop
	*out_transferdata = get_new_loop_data(loop, user_data, *flags&NPY_METH_REQUIRES_PYAPI != 0)
	return 0
}

// copy_cached_initial copies the cached initial value.
func copy_cached_initial(ts *vm.ThreadState, context *PyArrayMethod_Context,
	reduction_is_empty npy_bool, initial dataptr) int {
	n := context.Descriptors[0].Elsize
	copy(initial.bytes(n), context.Method.LegacyInitial[:n])
	return 1
}

// get_initial_from_ufunc is the default get_reduction_initial, which
// looks up the identity from the calling ufunc.
func get_initial_from_ufunc(ts *vm.ThreadState, context *PyArrayMethod_Context,
	reduction_is_empty npy_bool, initial dataptr) int {
	if context.Caller.IsNULL() || !vm.PyObject_TypeCheck(context.Caller, &PyUFunc_Type) {
		/* Impossible in NumPy 1.24;  guard in case it becomes possible. */
		vm.PyErr_SetString(ts, vm.PyExc_ValueError,
			"getting initial failed because it can only done for legacy "+
				"ufunc loops when the ufunc is provided.")
		return -1
	}
	var reorderable npy_bool
	identity_obj := PyUFunc_GetDefaultIdentity(ts, vm.ObjectOf[PyUFuncObject](context.Caller), &reorderable)
	if identity_obj.IsNULL() {
		return -1
	}
	if vm.Is(identity_obj, vm.Py_None) {
		/* UFunc has no identity (should not happen) */
		return 0
	}
	if PyTypeNum_ISUNSIGNED(context.Descriptors[1].TypeNum) && vm.PyLong_CheckExact(identity_obj) {
		/*
		 * This is a bit of a hack until we have truly loop specific
		 * identities.  Python -1 cannot be cast to unsigned so convert
		 * it to a NumPy scalar, but we use -1 for bitwise functions to
		 * signal all 1s.
		 */
		identity_obj = vm.PyObject_CallFunctionObjArgs(ts, vm.TypeValue(&PyLongArrType_Type), identity_obj)
		if identity_obj.IsNULL() {
			return -1
		}
	} else if context.Descriptors[0].TypeNum == NPY_OBJECT && reduction_is_empty == 0 {
		/* Allows `sum([object()])` to work, but use 0 when empty. */
		return 0
	}

	res := PyArray_Pack(ts, context.Descriptors[0], initial, identity_obj)
	if res < 0 {
		return -1
	}

	/* Reduction can use the initial value */
	return 1
}

// PyArray_NewLegacyWrappingArrayMethod gets the unbound ArrayMethod which
// wraps the instances of the ufunc.
func PyArray_NewLegacyWrappingArrayMethod(ts *vm.ThreadState, ufunc *PyUFuncObject,
	signature []*PyArray_DTypeMeta) *PyArrayMethodObject {
	name := ufunc.Name
	if name == "" {
		name = "<unknown>"
	}
	method_name := "legacy_ufunc_wrapper_for_" + name
	if len(method_name) > 99 {
		method_name = method_name[:99]
	}

	/*
	 * Assume that we require the Python API when any of the (legacy) dtypes
	 * flags it.
	 */
	any_output_flexible := false
	var flags NPY_ARRAYMETHOD_FLAGS = 0
	if ufunc.Nargs == 3 &&
		signature[0].TypeNum == NPY_BOOL &&
		signature[1].TypeNum == NPY_BOOL &&
		signature[2].TypeNum == NPY_BOOL && (ufunc.Name == "logical_or" ||
		ufunc.Name == "logical_and" ||
		ufunc.Name == "logical_xor") {
		/*
		 * This is a logical ufunc, and the `??->?` loop`. It is always OK
		 * to cast any input to bool, because that cast is defined by
		 * truthiness.
		 */
		flags = _NPY_METH_FORCE_CAST_INPUTS
	}

	var get_reduction_initial PyArrayMethod_GetReductionInitial
	if ufunc.Nin == 2 && ufunc.Nout == 1 {
		var reorderable npy_bool = NPY_FALSE
		identity_obj := PyUFunc_GetDefaultIdentity(ts, ufunc, &reorderable)
		if identity_obj.IsNULL() {
			return nil
		}
		if reorderable != 0 {
			flags |= NPY_METH_IS_REORDERABLE
		}
		if !vm.Is(identity_obj, vm.Py_None) {
			get_reduction_initial = get_initial_from_ufunc
		}
	}
	for i := 0; i < ufunc.Nin+ufunc.Nout; i++ {
		if signature[i].Singleton.Flags&(NPY_ITEM_REFCOUNT|NPY_ITEM_IS_POINTER|NPY_NEEDS_PYAPI) != 0 {
			flags |= NPY_METH_REQUIRES_PYAPI
		}
		if NPY_DT_is_parametric(signature[i]) {
			any_output_flexible = true
		}
	}

	/*
	 * Set NPY_METH_NO_FLOATINGPOINT_ERRORS for non-object loops of ufuncs
	 * that are known to never raise floating point errors (e.g. comparisons,
	 * logical operations, abs, neg, copysign, etc.).
	 */
	if ufunc.UfuncFlags&UFUNC_NO_FLOATINGPOINT_ERRORS != 0 && flags&NPY_METH_REQUIRES_PYAPI == 0 {
		flags |= NPY_METH_NO_FLOATINGPOINT_ERRORS
	}

	var resolve PyArrayMethod_ResolveDescriptors = simple_legacy_resolve_descriptors
	if any_output_flexible {
		/* We cannot use the default descriptor resolver. */
		resolve = wrapped_legacy_resolve_descriptors
	}
	slots := []PyType_Slot{
		{NPY_METH_get_loop, PyArrayMethod_GetLoop(get_wrapped_legacy_ufunc_loop)},
		{NPY_METH_resolve_descriptors, resolve},
		{NPY_METH_get_reduction_initial, get_reduction_initial},
	}

	spec := PyArrayMethod_Spec{
		Name:    method_name,
		Nin:     ufunc.Nin,
		Nout:    ufunc.Nout,
		Casting: NPY_NO_CASTING,
		Flags:   flags,
		Dtypes:  signature,
		Slots:   slots,
	}

	bound_res := PyArrayMethod_FromSpec_int(ts, &spec, 1)
	if bound_res == nil {
		return nil
	}
	res := bound_res.Method

	// set cached initial value for numeric reductions to avoid creating
	// a python int in every reduction
	if PyTypeNum_ISNUMBER(bound_res.Dtypes[0].TypeNum) && ufunc.Nin == 2 && ufunc.Nout == 1 {
		descrs := make([]*PyArray_Descr, 3)
		for i := 0; i < 3; i++ {
			// only dealing with numeric legacy dtypes so this should always be
			// valid
			descrs[i] = bound_res.Dtypes[i].Singleton
		}
		context := PyArrayMethod_Context{Descriptors: descrs}
		context.Caller = vm.ValueOf(ufunc)
		context.Method = bound_res.Method

		initial := newLegacyInitialBuffer(context.Method)
		ret := get_initial_from_ufunc(ts, &context, 0, initial)
		if ret < 0 {
			return nil
		}
		copy(context.Method.LegacyInitial[:], initial.bytes(len(context.Method.LegacyInitial)))
		// only use the cached initial value if it's valid
		if ret > 0 {
			context.Method.GetReductionInitial = copy_cached_initial
		}
	}

	return res
}

// newLegacyInitialBuffer returns memory for PyArrayMethodObject's
// legacy_initial. orochi: array memory is a dataptr, so the initial value
// is packed into a buffer and copied into the method.
func newLegacyInitialBuffer(meth *PyArrayMethodObject) dataptr {
	return dataptr{buf: &npyBuffer{b: make([]byte, len(meth.LegacyInitial))}}
}
