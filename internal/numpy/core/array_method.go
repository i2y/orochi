// Translates the structures of numpy/_core/src/multiarray/array_method.h
// and the ArrayMethod typedefs of numpy/_core/include/numpy/dtype_api.h of
// NumPy 2.5.5. The functions of array_method.c are in array_method_c.go.
//
// orochi:
//   - C's `char *const *data` of a strided loop is a []dataptr, and its
//     dimensions and strides are slices; the callbacks take the thread
//     state, as they may raise.
//   - Function pointers are Go func values; NULL is nil.

package core

import (
	"github.com/i2y/orochi/internal/vm"
)

// NPY_ARRAYMETHOD_FLAGS (dtype_api.h).
type NPY_ARRAYMETHOD_FLAGS = int

const (
	/* Flag for whether the GIL is required */
	NPY_METH_REQUIRES_PYAPI NPY_ARRAYMETHOD_FLAGS = 1 << 0
	/*
	 * Some functions cannot set floating point error flags, this flag
	 * gives us the option (not requirement) to skip floating point error
	 * setup/check. No function should set error flags and ignore them
	 * since it would interfere with chaining operations (e.g. casting).
	 */
	NPY_METH_NO_FLOATINGPOINT_ERRORS NPY_ARRAYMETHOD_FLAGS = 1 << 1
	/* Whether the method supports unaligned access (not runtime) */
	NPY_METH_SUPPORTS_UNALIGNED NPY_ARRAYMETHOD_FLAGS = 1 << 2
	/*
	 * Used for reductions to allow reordering the operation.  At this point
	 * assume that if set, it also applies to normal operations though!
	 */
	NPY_METH_IS_REORDERABLE NPY_ARRAYMETHOD_FLAGS = 1 << 3
	/*
	 * Private flag for now for *logic* functions.  The logical functions
	 * `logical_or` and `logical_and` can always cast the inputs to booleans
	 * "safely" (because that is how the cast to bool is defined).
	 */
	_NPY_METH_FORCE_CAST_INPUTS NPY_ARRAYMETHOD_FLAGS = 1 << 17

	/* All flags which can change at runtime */
	NPY_METH_RUNTIME_FLAGS = NPY_METH_REQUIRES_PYAPI | NPY_METH_NO_FLOATINGPOINT_ERRORS
)

// PyArrayMethod_MINIMAL_FLAGS are the flags kept only when both steps
// have them (array_method.h).
const PyArrayMethod_MINIMAL_FLAGS = NPY_METH_NO_FLOATINGPOINT_ERRORS

// PyArrayMethod_COMBINED_FLAGS combines the flags of two steps
// (array_method.h).
func PyArrayMethod_COMBINED_FLAGS(flags1, flags2 NPY_ARRAYMETHOD_FLAGS) NPY_ARRAYMETHOD_FLAGS {
	return (flags1|flags2)&^PyArrayMethod_MINIMAL_FLAGS | (flags1 & flags2)
}

// PyArrayMethod_Context (dtype_api.h).
type PyArrayMethod_Context struct {
	/* The caller, which is typically the original ufunc.  May be NULL */
	Caller vm.Value
	/* The method "self".  Currently an opaque object. */
	Method *PyArrayMethodObject

	/* Operand descriptors, filled in by resolve_descriptors */
	Descriptors []*PyArray_Descr
	/*
	 * Optional flag to pass information into the inner loop
	 * NPY_ARRAYMETHOD_CONTEXT_FLAGS
	 */
	Flags uint64
	/*
	 * Optional run-time parameters to pass to the loop (currently used in sorting).
	 * Fixed parameters are expected to be passed via auxdata.
	 */
	Parameters any
}

// PyArrayMethod_ResolveDescriptors (dtype_api.h).
type PyArrayMethod_ResolveDescriptors func(ts *vm.ThreadState,
	/* "method" is currently opaque (necessary e.g. to wrap Python) */
	method *PyArrayMethodObject,
	/* DTypes the method was created for */
	dtypes []*PyArray_DTypeMeta,
	/* Input descriptors (instances).  Outputs may be NULL. */
	given_descrs []*PyArray_Descr,
	/* Exact loop descriptors to use, must not hold references on error */
	loop_descrs []*PyArray_Descr,
	view_offset *npy_intp) NPY_CASTING

// PyArrayMethod_ResolveDescriptorsWithScalar (dtype_api.h).
type PyArrayMethod_ResolveDescriptorsWithScalar func(ts *vm.ThreadState,
	method *PyArrayMethodObject,
	dtypes []*PyArray_DTypeMeta,
	/* Unlike above, these can have any DType and we may allow NULL. */
	given_descrs []*PyArray_Descr,
	/*
	 * Input scalars or NULL.  Only ever passed for python scalars.
	 * WARNING: In some cases, a loop may be explicitly selected and the
	 *     value passed is not available (NULL) or does not have the
	 *     expected type.
	 */
	input_scalars []vm.Value,
	loop_descrs []*PyArray_Descr,
	view_offset *npy_intp) NPY_CASTING

// PyArrayMethod_StridedLoop (dtype_api.h).
type PyArrayMethod_StridedLoop func(ts *vm.ThreadState, context *PyArrayMethod_Context,
	data []dataptr, dimensions []npy_intp, strides []npy_intp,
	transferdata NpyAuxData) int

// PyArrayMethod_GetLoop (dtype_api.h).
type PyArrayMethod_GetLoop func(ts *vm.ThreadState,
	context *PyArrayMethod_Context,
	aligned, move_references int,
	strides []npy_intp,
	out_loop *PyArrayMethod_StridedLoop,
	out_transferdata *NpyAuxData,
	flags *NPY_ARRAYMETHOD_FLAGS) int

// PyArrayMethod_GetReductionInitial (dtype_api.h): initial points to
// memory of the descriptor's itemsize.
type PyArrayMethod_GetReductionInitial func(ts *vm.ThreadState,
	context *PyArrayMethod_Context, reduction_is_empty npy_bool,
	initial dataptr) int

// PyArrayMethod_TranslateGivenDescriptors (dtype_api.h).
type PyArrayMethod_TranslateGivenDescriptors func(ts *vm.ThreadState, nin, nout int,
	wrapped_dtypes []*PyArray_DTypeMeta,
	given_descrs []*PyArray_Descr, new_descrs []*PyArray_Descr) int

// PyArrayMethod_TranslateLoopDescriptors (dtype_api.h).
type PyArrayMethod_TranslateLoopDescriptors func(ts *vm.ThreadState, nin, nout int,
	new_dtypes []*PyArray_DTypeMeta, given_descrs []*PyArray_Descr,
	original_descrs []*PyArray_Descr, loop_descrs []*PyArray_Descr) int

// PyArrayMethod_GetTraverseLoop gets a loop that visits the items of a
// descriptor (dtype_api.h): get_clear_loop and get_fill_zero_loop.
type PyArrayMethod_GetTraverseLoop func(ts *vm.ThreadState, traverse_context any, descr *PyArray_Descr,
	aligned int, fixed_stride npy_intp, out_loop *any, out_auxdata *NpyAuxData, flags *int) int

// PyUFuncGenericFunction is the legacy inner loop of a ufunc
// (ufuncobject.h):
//
//	typedef void (*PyUFuncGenericFunction)
//	            (char **args, npy_intp const *dimensions,
//	             npy_intp const *strides, void *innerloopdata);
//
// orochi: it takes the thread state, as the loops of object arrays raise.
type PyUFuncGenericFunction func(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp,
	strides []npy_intp, innerloopdata any)

// PyArrayMethodObject is an ArrayMethod (array_method.h).
type PyArrayMethodObject struct {
	vm.Object
	Name      string
	Nin, Nout int
	/* Casting is normally "safe" for functions, but is important for casts */
	Casting NPY_CASTING
	/* default flags. The get_strided_loop function can override these */
	Flags NPY_ARRAYMETHOD_FLAGS
	/* pointer to possible data needed inside the loop (e.g., a function pointer) */
	StaticData any
	/* functions to help decide which loop to call and how to prepare for it */
	ResolveDescriptorsWithScalars PyArrayMethod_ResolveDescriptorsWithScalar
	ResolveDescriptors            PyArrayMethod_ResolveDescriptors
	GetStridedLoop                PyArrayMethod_GetLoop
	GetReductionInitial           PyArrayMethod_GetReductionInitial
	/* Typical loop functions (contiguous ones are used in current casts) */
	StridedLoop             PyArrayMethod_StridedLoop
	ContiguousLoop          PyArrayMethod_StridedLoop
	UnalignedStridedLoop    PyArrayMethod_StridedLoop
	UnalignedContiguousLoop PyArrayMethod_StridedLoop
	ContiguousIndexedLoop   PyArrayMethod_StridedLoop
	/* Chunk only used for wrapping array method defined in umath */
	WrappedMeth          *PyArrayMethodObject
	WrappedDtypes        []*PyArray_DTypeMeta
	TranslateGivenDescrs PyArrayMethod_TranslateGivenDescriptors
	TranslateLoopDescrs  PyArrayMethod_TranslateLoopDescriptors
	/* Chunk reserved for use by the legacy fallback arraymethod */
	LegacyInitial [16]byte /* initial value storage: sizeof(npy_clongdouble) */
}

// PyBoundArrayMethodObject (array_method.h): holds on to the dtypes (the
// classes), so that the ArrayMethod does not create reference cycles.
type PyBoundArrayMethodObject struct {
	vm.Object
	Dtypes []*PyArray_DTypeMeta
	Method *PyArrayMethodObject
}

/*
 * Support for masked inner-strided loops.  Masked inner-strided loops are
 * only used in the ufunc machinery.  So this special cases them.
 * In the future it probably makes sense to create an::
 *
 *     Arraymethod->get_masked_strided_loop()
 *
 * Function which this can wrap instead.
 */
type _masked_stridedloop_data struct {
	unmasked_stridedloop PyArrayMethod_StridedLoop
	unmasked_auxdata     NpyAuxData
	nargs                int
	dataptrs             []dataptr
}

// Clone is not currently used (C's clone is NULL).
func (d *_masked_stridedloop_data) Clone() NpyAuxData { return nil }

// Free is _masked_stridedloop_data_free.
func (d *_masked_stridedloop_data) Free() { NPY_AUXDATA_FREE(d.unmasked_auxdata) }

// npy_memchr (common.h) returns the position after the run of size at
// most size of bytes equal to needle (invert) or different from it (not
// invert) starting at haystack, with the given stride; the length of the
// run goes to psubloopsize.
func npy_memchr(haystack dataptr, needle byte,
	stride, size npy_intp, psubloopsize *npy_intp, invert bool) dataptr {
	p := haystack
	subloopsize := npy_intp(0)

	// orochi: C's word-at-a-time skip of the stride 1 case finds the same
	// run; this reads byte by byte.
	if !invert {
		/*
		 * this is usually the path to determine elements to process,
		 * performance less important here.
		 */
		for subloopsize < size && p.bytes(1)[0] != needle {
			subloopsize++
			p = p.add(stride)
		}
	} else {
		/* usually find elements to skip path */
		for subloopsize < size && p.bytes(1)[0] == needle {
			subloopsize++
			p = p.add(stride)
		}
	}

	*psubloopsize = subloopsize

	return p
}

/*
 * This function wraps a regular unmasked strided-loop as a
 * masked strided-loop, only calling the function for elements
 * where the mask is True.
 */
func generic_masked_strided_loop(ts *vm.ThreadState, context *PyArrayMethod_Context,
	data []dataptr, dimensions []npy_intp,
	strides []npy_intp, _auxdata NpyAuxData) int {
	auxdata := _auxdata.(*_masked_stridedloop_data)
	nargs := auxdata.nargs
	strided_loop := auxdata.unmasked_stridedloop
	strided_loop_auxdata := auxdata.unmasked_auxdata

	dataptrs := auxdata.dataptrs
	copy(dataptrs, data[:nargs])
	mask := data[nargs]
	mask_stride := strides[nargs]

	N := dimensions[0]
	/* Process the data as runs of unmasked values */
	for {
		var subloopsize npy_intp

		/* Skip masked values */
		mask = npy_memchr(mask, 0, mask_stride, N, &subloopsize, true)
		for i := 0; i < nargs; i++ {
			dataptrs[i] = dataptrs[i].add(subloopsize * strides[i])
		}
		N -= subloopsize

		/* Process unmasked values */
		mask = npy_memchr(mask, 0, mask_stride, N, &subloopsize, false)
		if subloopsize > 0 {
			res := strided_loop(ts, context,
				dataptrs, []npy_intp{subloopsize}, strides, strided_loop_auxdata)
			if res != 0 {
				return res
			}
			for i := 0; i < nargs; i++ {
				dataptrs[i] = dataptrs[i].add(subloopsize * strides[i])
			}
			N -= subloopsize
		}
		if !(N > 0) {
			break
		}
	}

	return 0
}

// PyArrayMethod_GetMaskedStridedLoop fetches a strided-loop function that
// supports a boolean mask as additional (last) operand to the
// strided-loop.  It is otherwise largely identical to the
// `get_strided_loop` method which it wraps.
// This is the core implementation for the ufunc `where=...` keyword
// argument.
//
// NOTE: This function does not support `move_references` or inner
// dimensions.
func PyArrayMethod_GetMaskedStridedLoop(ts *vm.ThreadState,
	context *PyArrayMethod_Context,
	aligned int, fixed_strides []npy_intp,
	out_loop *PyArrayMethod_StridedLoop,
	out_transferdata *NpyAuxData,
	flags *NPY_ARRAYMETHOD_FLAGS) int {
	nargs := context.Method.Nin + context.Method.Nout

	/* Add working memory for the data pointers, to modify them in-place */
	data := &_masked_stridedloop_data{nargs: nargs, dataptrs: make([]dataptr, nargs)}

	if context.Method.GetStridedLoop(ts, context,
		aligned, 0, fixed_strides,
		&data.unmasked_stridedloop, &data.unmasked_auxdata, flags) < 0 {
		return -1
	}
	*out_transferdata = data
	*out_loop = generic_masked_strided_loop
	return 0
}
