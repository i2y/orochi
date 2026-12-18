// Translates, of NumPy 2.5.5, NPY_cast_info and its inline functions of
// numpy/_core/src/multiarray/dtype_transfer.h, NPY_traverse_info of
// dtype_traversal.h, and of dtype_transfer.c: _cast_no_op, init_cast_info,
// _clear_cast_info_after_get_loop_failure, define_cast_for_descrs and
// PyArray_GetDTypeTransferFunction. IsUintAligned of
// numpy/_core/src/common/array_assign.c and npy_uint_alignment of
// common.h are here as well.
//
// orochi: how this differs from NumPy:
//   - A cast that define_cast_for_descrs has to wrap in a multi-step cast
//     (the resolved descriptors differ from the given ones, or the cast
//     does not support unaligned data) raises NotImplementedError: the
//     multi-step cast (_multistep_castdata,
//     _strided_to_strided_multistep_cast) is not translated yet. The casts
//     of the translated DTypes (bool, int64 and float64) never need it.
//   - PyArray_GetMaskedDTypeTransferFunction and PyArray_GetClearFunction
//     raise NotImplementedError: no translated DType has references, and
//     masked transfers are not used yet.
//   - The reference counting of NPY_cast_info_xfree, NPY_cast_info_copy
//     and init_cast_info disappears; NPY_AUXDATA_FREE is left to the
//     garbage collector. The context keeps C's link to the struct's own
//     descriptors as a slice of the array in the struct, which
//     NPY_cast_info_move and NPY_cast_info_copy re-link as C does.

package core

import (
	"github.com/i2y/orochi/internal/vm"
)

/*
 * More than for most functions, cast information needs to be stored in
 * a few places.  Most importantly, in many cases we need to chain or wrap
 * casts (e.g. structured dtypes).
 *
 * This struct provides a place to store all necessary information as
 * compact as possible.  It must be used with the inline functions below
 * to ensure correct setup and teardown.
 *
 * In general, the casting machinery currently handles the correct set up
 * of the struct.
 */
type NPY_cast_info struct {
	Func    PyArrayMethod_StridedLoop
	Auxdata NpyAuxData
	Context PyArrayMethod_Context
	/* Storage to be linked from "context" */
	Descriptors [2]*PyArray_Descr
}

func NPY_context_init(context *PyArrayMethod_Context, descr []*PyArray_Descr) {
	context.Descriptors = descr
	context.Caller = vm.NULL
	context.Flags = 0
	context.Parameters = nil
}

/*
 * Create a new cast-info struct with cast_info->context.descriptors linked.
 * Compilers should inline this to ensure the whole struct is not actually
 * copied.
 * If set up otherwise, func must be NULL'ed to indicate no-cleanup necessary.
 */
func NPY_cast_info_init(cast_info *NPY_cast_info) {
	cast_info.Func = nil /* mark as uninitialized. */
	/*
	 * Support for auxdata being unchanged, in the future, we might add
	 * a scratch space to `NPY_cast_info` and link to that instead.
	 */
	cast_info.Auxdata = nil
	NPY_context_init(&cast_info.Context, cast_info.Descriptors[:])
}

/*
 * Free's all references and data held inside the struct (not the struct).
 * First checks whether `cast_info.func == NULL`, and assume it is
 * uninitialized in that case.
 */
func NPY_cast_info_xfree(cast_info *NPY_cast_info) {
	if cast_info.Func == nil {
		return
	}
	cast_info.Auxdata = nil
	cast_info.Descriptors[0] = nil
	cast_info.Descriptors[1] = nil
	cast_info.Context.Method = nil
	cast_info.Func = nil
}

/*
 * Move the data from `original` to `cast_info`. Original is cleared
 * (its func set to NULL).
 */
func NPY_cast_info_move(cast_info, original *NPY_cast_info) {
	*cast_info = *original
	/* Fix internal pointer: */
	cast_info.Context.Descriptors = cast_info.Descriptors[:]
	/* Mark original to not be cleaned up: */
	original.Func = nil
}

/*
 * Finalize a copy (INCREF+auxdata clone). This assumes a previous `memcpy`
 * of the struct.
 * NOTE: It is acceptable to call this with the same struct if the struct
 *       has been filled by a valid memcpy from an initialized one.
 */
func NPY_cast_info_copy(cast_info, original *NPY_cast_info) int {
	cast_info.Context.Descriptors = cast_info.Descriptors[:]

	cast_info.Func = original.Func
	cast_info.Descriptors[0] = original.Descriptors[0]
	cast_info.Descriptors[1] = original.Descriptors[1]
	cast_info.Context.Caller = original.Context.Caller
	cast_info.Context.Flags = original.Context.Flags
	cast_info.Context.Method = original.Context.Method
	if original.Auxdata == nil {
		cast_info.Auxdata = nil
		return 0
	}
	cast_info.Auxdata = original.Auxdata.Clone()
	if cast_info.Auxdata == nil {
		/* No need for cleanup, everything but auxdata is initialized fine. */
		return -1
	}
	return 0
}

// PyArrayMethod_TraverseLoop (dtype_api.h).
type PyArrayMethod_TraverseLoop func(ts *vm.ThreadState, traverse_context any,
	descr *PyArray_Descr, data dataptr, size, stride npy_intp, auxdata NpyAuxData) int

// NPY_traverse_info (dtype_traversal.h).
type NPY_traverse_info struct {
	Func    PyArrayMethod_TraverseLoop
	Auxdata NpyAuxData
	Descr   *PyArray_Descr
}

func NPY_traverse_info_init(cast_info *NPY_traverse_info) {
	cast_info.Func = nil    /* mark as uninitialized. */
	cast_info.Auxdata = nil /* allow leaving auxdata untouched */
	cast_info.Descr = nil   /* mark as uninitialized. */
}

func NPY_traverse_info_xfree(traverse_info *NPY_traverse_info) {
	if traverse_info.Func == nil {
		return
	}
	traverse_info.Func = nil
	traverse_info.Auxdata = nil
	traverse_info.Descr = nil
}

// PyArray_GetClearFunction (dtype_traversal.c). orochi: not translated
// yet; no translated DType has references.
func PyArray_GetClearFunction(ts *vm.ThreadState, aligned int, stride npy_intp, dtype *PyArray_Descr,
	clear_info *NPY_traverse_info, flags *NPY_ARRAYMETHOD_FLAGS) int {
	return notTranslated(ts, "PyArray_GetClearFunction")
}

// _cast_no_op does nothing.
func _cast_no_op(ts *vm.ThreadState, context *PyArrayMethod_Context,
	args []dataptr, dimensions []npy_intp, strides []npy_intp, auxdata NpyAuxData) int {
	/* Do nothing */
	return 0
}

/*
 * Initialize most of a cast-info structure, this step does not fetch the
 * transferfunction and transferdata.
 */
func init_cast_info(ts *vm.ThreadState,
	cast_info *NPY_cast_info, casting *NPY_CASTING, view_offset *npy_intp,
	src_dtype, dst_dtype *PyArray_Descr, main_step int) int {
	meth := PyArray_GetCastingImpl(ts,
		NPY_DTYPE(src_dtype), NPY_DTYPE(dst_dtype))
	if meth.IsNULL() {
		return -1
	}
	if vm.Is(meth, vm.Py_None) {
		vm.PyErr_Format(ts, vm.PyExc_TypeError,
			"Cannot cast data from %S to %S.", descrValue(src_dtype), descrValue(dst_dtype))
		return -1
	}
	/* Initialize the context and related data */
	NPY_cast_info_init(cast_info)
	cast_info.Auxdata = nil

	cast_info.Context.Caller = vm.NULL
	cast_info.Context.Method = vm.ObjectOf[PyArrayMethodObject](meth)

	dtypes := []*PyArray_DTypeMeta{NPY_DTYPE(src_dtype), NPY_DTYPE(dst_dtype)}
	in_descr := []*PyArray_Descr{src_dtype, dst_dtype}

	*casting = cast_info.Context.Method.ResolveDescriptors(ts,
		cast_info.Context.Method, dtypes,
		in_descr, cast_info.Descriptors[:], view_offset)
	if *casting < 0 {
		if vm.PyErr_Occurred(ts) == nil {
			vm.PyErr_Format(ts, vm.PyExc_TypeError,
				"Cannot cast array data from %R to %R.", descrValue(src_dtype), descrValue(dst_dtype))
		}
		return -1
	}

	if main_step == 0 && (src_dtype != cast_info.Descriptors[0] ||
		dst_dtype != cast_info.Descriptors[1]) {
		/*
		 * We currently do not resolve recursively, but require a non
		 * main cast (within the same DType) to be done in a single step.
		 * This could be expanded at some point if the need arises.
		 */
		vm.PyErr_Format(ts, vm.PyExc_RuntimeError,
			"Required internal cast from %R to %R was not done in a single "+
				"step (a secondary cast must currently be between instances of "+
				"the same DType class and such a cast must currently return "+
				"the input descriptors unmodified).",
			descrValue(src_dtype), descrValue(dst_dtype))
		NPY_cast_info_xfree(cast_info)
		return -1
	}

	return 0
}

/*
 * When there is a failure in ArrayMethod.get_loop(...) we still have
 * to clean up references, but assume that `auxdata` and `func`
 * have undefined values.
 * NOTE: This should possibly be moved, but is only necessary here
 */
func _clear_cast_info_after_get_loop_failure(cast_info *NPY_cast_info) {
	/* As public API we could choose to clear auxdata != NULL */
	/* Set func to be non-null so that `NPY_cats_info_xfree` does not skip */
	cast_info.Func = _cast_no_op
	NPY_cast_info_xfree(cast_info)
}

/*
 * Helper for PyArray_GetDTypeTransferFunction, which fetches a single
 * transfer function from the each casting implementation (ArrayMethod)
 * May set the transfer function to NULL when the cast can be achieved using
 * a view.
 * TODO: Expand the view functionality for general offsets, not just 0:
 *       Partial casts could be skipped also for `view_offset != 0`.
 *
 * NOTE: In theory casting errors here could be slightly misleading in case
 *       of a multi-step casting scenario. It should be possible to improve
 *       this in the future.
 *
 * Note about `move_references`: Move references means stealing of
 * references.  It is useful to clear buffers immediately. No matter the
 * input all copies from a buffer must use `move_references`. Move references
 * is thus used:
 *   * For the added initial "from" cast if it was passed in
 *   * Always in the main step if a "from" cast is made (it casts from a buffer)
 *   * Always for the "to" cast, as it always cast from a buffer to the output.
 *
 * Returns -1 on failure, 0 on success
 */
func define_cast_for_descrs(ts *vm.ThreadState,
	aligned int,
	src_stride, dst_stride npy_intp,
	src_dtype, dst_dtype *PyArray_Descr,
	move_references int,
	cast_info *NPY_cast_info, out_flags *NPY_ARRAYMETHOD_FLAGS) int {
	/* `view_offset` passed to `init_cast_info` but unused for the main cast */
	view_offset := NPY_MIN_INTP
	var casting NPY_CASTING = -1
	*out_flags = PyArrayMethod_MINIMAL_FLAGS

	if init_cast_info(ts,
		cast_info, &casting, &view_offset, src_dtype, dst_dtype, 1) < 0 {
		return -1
	}

	/*
	 * Both input and output must be wrapped in case they may be unaligned
	 * and the method does not support unaligned data.
	 * NOTE: It is probable that most/all legacy loops actually do support
	 *       unaligned output, we could move the wrapping there if we wanted
	 *       to. It probably isn't speed relevant though and they should be
	 *       deleted in any case.
	 */
	must_wrap := aligned == 0 &&
		(cast_info.Context.Method.Flags&NPY_METH_SUPPORTS_UNALIGNED) == 0

	/*
	 * Wrap the input with an additional cast if necessary.
	 */
	if src_dtype != cast_info.Descriptors[0] || must_wrap {
		// orochi: the "from" cast and the multi-step cast that joins it to
		// the main one are not translated yet.
		NPY_cast_info_xfree(cast_info)
		return notTranslated(ts, "define_cast_for_descrs (a cast whose input must be wrapped: "+
			"_strided_to_strided_multistep_cast)")
	}

	/*
	 * Wrap the output with an additional cast if necessary.
	 */
	if dst_dtype != cast_info.Descriptors[1] || must_wrap {
		// orochi: see the input above.
		NPY_cast_info_xfree(cast_info)
		return notTranslated(ts, "define_cast_for_descrs (a cast whose output must be wrapped: "+
			"_strided_to_strided_multistep_cast)")
	}

	/* Fetch the main cast function (with updated values) */
	context := &cast_info.Context
	strides := []npy_intp{src_stride, dst_stride}
	var flags NPY_ARRAYMETHOD_FLAGS
	if context.Method.GetStridedLoop(ts,
		context, aligned, move_references, strides,
		&cast_info.Func, &cast_info.Auxdata, &flags) < 0 {
		_clear_cast_info_after_get_loop_failure(cast_info)
		return -1
	}

	*out_flags = PyArrayMethod_COMBINED_FLAGS(*out_flags, flags)

	/* Most of the time, there will be only one step required. */
	return 0
}

func PyArray_GetDTypeTransferFunction(ts *vm.ThreadState, aligned int,
	src_stride, dst_stride npy_intp,
	src_dtype, dst_dtype *PyArray_Descr,
	move_references int,
	cast_info *NPY_cast_info,
	out_flags *NPY_ARRAYMETHOD_FLAGS) int {
	if define_cast_for_descrs(ts, aligned,
		src_stride, dst_stride,
		src_dtype, dst_dtype, move_references,
		cast_info, out_flags) < 0 {
		return NPY_FAIL
	}

	return NPY_SUCCEED
}

// PyArray_GetMaskedDTypeTransferFunction (dtype_transfer.c). orochi: not
// translated yet.
func PyArray_GetMaskedDTypeTransferFunction(ts *vm.ThreadState, aligned int,
	src_stride, dst_stride, mask_stride npy_intp,
	src_dtype, dst_dtype, mask_dtype *PyArray_Descr,
	move_references int,
	cast_info *NPY_cast_info,
	out_flags *NPY_ARRAYMETHOD_FLAGS) int {
	notTranslated(ts, "PyArray_GetMaskedDTypeTransferFunction")
	return NPY_FAIL
}

// npy_uint_alignment returns the alignment to copy an item of itemsize
// as an unsigned integer, 0 for none (common.h).
func npy_uint_alignment(itemsize int) npy_intp {
	var alignment npy_intp = 0 /* return value of 0 means unaligned */

	switch itemsize {
	case 1:
		return 1
	case 2:
		alignment = 2 // NPY_ALIGNOF(npy_uint16)
	case 4:
		alignment = 4 // NPY_ALIGNOF(npy_uint32)
	case 8:
		alignment = 8 // NPY_ALIGNOF(npy_uint64)
	case 16:
		/*
		 * 16 byte types are copied using 2 uint64 assignments.
		 * See the strided copy function in lowlevel_strided_loops.c.
		 */
		alignment = 8 // NPY_ALIGNOF(npy_uint64)
	default:
	}

	return alignment
}

// IsUintAligned reports whether ap's data and strides are aligned for
// copying its items as unsigned integers (array_assign.c).
func IsUintAligned(ap *PyArrayObject) bool {
	return raw_array_is_aligned(PyArray_NDIM(ap), PyArray_DIMS(ap),
		PyArray_DATA(ap), PyArray_STRIDES(ap),
		npy_uint_alignment(PyArray_ITEMSIZE(ap)))
}
