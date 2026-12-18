// Translates numpy/_core/src/multiarray/array_assign_scalar.c of NumPy
// 2.5.5 (raw_array_assign_scalar), with the raw array iteration of
// dtype_transfer.c (PyArray_PrepareOneRawArrayIter) and shape.c
// (PyArray_CreateSortedStridePerm), and npy_is_aligned (common.h).

package core

import (
	"sort"

	"github.com/i2y/orochi/internal/numpy/fpstatus"
	"github.com/i2y/orochi/internal/vm"
)

// NPY_SAME_VALUE_CONTEXT_FLAG is a flag of PyArrayMethod_Context
// (dtype_api.h).
const NPY_SAME_VALUE_CONTEXT_FLAG = 1

// npy_is_aligned reports whether p is aligned to alignment (a power of
// two; 0 is allowed and returns false). orochi: on the address of p.
func npy_is_aligned(p dataptr, alignment npy_intp) bool {
	return p.addr()&uintptr(alignment-1) == 0
}

// npy_stride_sort_item is an axis and its stride (ndarraytypes.h).
type npy_stride_sort_item struct {
	perm, stride npy_intp
}

// PyArray_CreateSortedStridePerm sorts the axes by the absolute value of
// their strides, largest first, stably.
func PyArray_CreateSortedStridePerm(ndim int, strides []npy_intp, out_strideperm []npy_stride_sort_item) {
	/* Set up the strideperm values */
	for i := 0; i < ndim; i++ {
		out_strideperm[i].perm = npy_intp(i)
		out_strideperm[i].stride = strides[i]
	}

	/* Sort them */
	items := out_strideperm[:ndim]
	sort.Slice(items, func(x, y int) bool {
		astride, bstride := items[x].stride, items[y].stride
		/* Sort the absolute value of the strides */
		if astride < 0 {
			astride = -astride
		}
		if bstride < 0 {
			bstride = -bstride
		}
		if astride == bstride {
			/* Make the qsort stable by next comparing the perm order. */
			return items[x].perm < items[y].perm
		}
		return astride > bstride
	})
}

// PyArray_PrepareOneRawArrayIter prepares a raw array for iteration:
// sorts its axes by stride, makes the strides positive and coalesces the
// axes where possible.
func PyArray_PrepareOneRawArrayIter(ndim int, shape []npy_intp,
	data dataptr, strides []npy_intp,
	out_ndim *int, out_shape []npy_intp,
	out_data *dataptr, out_strides []npy_intp) int {
	var strideperm [NPY_MAXDIMS]npy_stride_sort_item

	/* Special case 0 and 1 dimensions */
	if ndim == 0 {
		*out_ndim = 1
		*out_data = data
		out_shape[0] = 1
		out_strides[0] = 0
		return 0
	} else if ndim == 1 {
		stride_entry, shape_entry := strides[0], shape[0]
		*out_ndim = 1
		out_shape[0] = shape[0]
		/* Always make a positive stride */
		if stride_entry >= 0 {
			*out_data = data
			out_strides[0] = stride_entry
		} else {
			*out_data = data.add(stride_entry * (shape_entry - 1))
			out_strides[0] = -stride_entry
		}
		return 0
	}

	/* Sort the axes based on the destination strides */
	PyArray_CreateSortedStridePerm(ndim, strides, strideperm[:])
	for i := 0; i < ndim; i++ {
		iperm := strideperm[ndim-i-1].perm
		out_shape[i] = shape[iperm]
		out_strides[i] = strides[iperm]
	}

	/* Reverse any negative strides */
	for i := 0; i < ndim; i++ {
		stride_entry, shape_entry := out_strides[i], out_shape[i]

		if stride_entry < 0 {
			data = data.add(stride_entry * (shape_entry - 1))
			out_strides[i] = -stride_entry
		}
		/* Detect 0-size arrays here */
		if shape_entry == 0 {
			*out_ndim = 1
			*out_data = data
			out_shape[0] = 0
			out_strides[0] = 0
			return 0
		}
	}

	/* Coalesce any dimensions where possible */
	i := 0
	for j := 1; j < ndim; j++ {
		if out_shape[i] == 1 {
			/* Drop axis i */
			out_shape[i] = out_shape[j]
			out_strides[i] = out_strides[j]
		} else if out_shape[j] == 1 {
			/* Drop axis j */
		} else if out_strides[i]*out_shape[i] == out_strides[j] {
			/* Coalesce axes i and j */
			out_shape[i] *= out_shape[j]
		} else {
			/* Can't coalesce, go to next i */
			i++
			out_shape[i] = out_shape[j]
			out_strides[i] = out_strides[j]
		}
	}
	ndim = i + 1

	*out_data = data
	*out_ndim = ndim
	return 0
}

// raw_array_assign_scalar assigns the scalar at src_data, of the type
// src_dtype, to every element of the raw array of the type dst_dtype at
// dst_data.
func raw_array_assign_scalar(ts *vm.ThreadState, ndim int, shape []npy_intp,
	dst_dtype *PyArray_Descr, dst_data dataptr, dst_strides []npy_intp,
	src_dtype *PyArray_Descr, src_data dataptr, casting NPY_CASTING) int {
	var shape_it, dst_strides_it, coord [NPY_MAXDIMS]npy_intp

	/* Check both uint and true alignment */
	// orochi: the parentheses of the last test are C's (the second
	// npy_is_aligned is the alignment argument of the first).
	srcAlign := npy_intp(0)
	if npy_uint_alignment(int(src_dtype.Elsize)) != 0 && npy_is_aligned(src_data, npy_intp(src_dtype.Alignment)) {
		srcAlign = 1
	}
	aligned := raw_array_is_aligned(ndim, shape, dst_data, dst_strides,
		npy_uint_alignment(int(dst_dtype.Elsize))) &&
		raw_array_is_aligned(ndim, shape, dst_data, dst_strides,
			npy_intp(dst_dtype.Alignment)) &&
		npy_is_aligned(src_data, srcAlign)

	/* Use raw iteration with no heap allocation */
	if PyArray_PrepareOneRawArrayIter(
		ndim, shape,
		dst_data, dst_strides,
		&ndim, shape_it[:],
		&dst_data, dst_strides_it[:]) < 0 {
		return -1
	}

	/* Get the function to do the casting */
	var cast_info NPY_cast_info
	var flags NPY_ARRAYMETHOD_FLAGS
	alignedInt := 0
	if aligned {
		alignedInt = 1
	}
	if PyArray_GetDTypeTransferFunction(ts, alignedInt,
		0, dst_strides_it[0],
		src_dtype, dst_dtype,
		0,
		&cast_info, &flags) != NPY_SUCCEED {
		return -1
	}

	var barrier fpstatus.Barrier
	if flags&NPY_METH_NO_FLOATINGPOINT_ERRORS == 0 {
		fpstatus.ClearFloatstatusBarrier(&barrier)
	}
	var threads npyThreads
	if flags&NPY_METH_REQUIRES_PYAPI == 0 {
		nitems := npy_intp(1)
		for i := 0; i < ndim; i++ {
			nitems *= shape_it[i]
		}
		threads.beginThresholded(ts, nitems)
	}

	if casting&NPY_SAME_VALUE_CASTING_FLAG > 0 {
		cast_info.Context.Flags |= NPY_SAME_VALUE_CONTEXT_FLAG
	}

	strides := []npy_intp{0, dst_strides_it[0]}

	/* NPY_RAW_ITER_START */
	for i := 0; i < ndim; i++ {
		coord[i] = 0
	}
	for {
		/* Process the innermost dimension */
		args := []dataptr{src_data, dst_data}
		result := cast_info.Func(ts, &cast_info.Context,
			args, shape_it[:1], strides, cast_info.Auxdata)
		if result < 0 {
			threads.end()
			barrier.Release()
			NPY_cast_info_xfree(&cast_info)
			return -1
		}
		/* NPY_RAW_ITER_ONE_NEXT */
		idim := 1
		for ; idim < ndim; idim++ {
			coord[idim]++
			if coord[idim] == shape_it[idim] {
				coord[idim] = 0
				dst_data = dst_data.add(-(shape_it[idim] - 1) * dst_strides_it[idim])
			} else {
				dst_data = dst_data.add(dst_strides_it[idim])
				break
			}
		}
		if idim >= ndim {
			break
		}
	}

	threads.end()
	NPY_cast_info_xfree(&cast_info)

	if flags&NPY_METH_NO_FLOATINGPOINT_ERRORS == 0 {
		fpes := fpstatus.GetFloatstatusBarrier(&barrier)
		if fpes != 0 && PyUFunc_GiveFloatingpointErrors(ts, "cast", fpes) < 0 {
			return -1
		}
	}
	barrier.Release()
	return 0
}
