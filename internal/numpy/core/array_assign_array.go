// Translates numpy/_core/src/multiarray/array_assign_array.c of NumPy
// 2.5.5 (copycast_isaligned, raw_array_assign_array, PyArray_AssignArray),
// with arrays_overlap of numpy/_core/src/common/array_assign.c and
// PyArray_PrepareTwoRawArrayIter and PyArray_CastRawArrays of
// dtype_transfer.c.
//
// orochi: how this differs from NumPy:
//   - raw_array_wheremasked_assign_array (an assignment with where=) is not
//     translated yet and raises NotImplementedError.
//   - The NPY_RAW_ITER_START / NPY_RAW_ITER_TWO_NEXT macros are written
//     out, as in raw_array_assign_scalar (array_assign_scalar.go).
//   - C compares the data pointers of the 1-D overlap check; here they are
//     compared when both point into the same buffer, the only case where C's
//     comparison means anything.

package core

import (
	"github.com/i2y/orochi/internal/numpy/fpstatus"
	"github.com/i2y/orochi/internal/vm"
)

// NPY_ALIGNED_CASTING_FLAG is internal to array_assign_array.c.
const NPY_ALIGNED_CASTING_FLAG = 1

/*
 * Check that array data is both uint-aligned and true-aligned for all array
 * elements, as required by the copy/casting code in lowlevel_strided_loops.c
 */
func copycast_isaligned(ndim int, shape []npy_intp,
	dtype *PyArray_Descr, data dataptr, strides []npy_intp) bool {
	var aligned bool
	var big_aln, small_aln npy_intp

	uint_aln := npy_uint_alignment(int(dtype.Elsize))
	true_aln := npy_intp(dtype.Alignment)

	/* uint alignment can be 0, meaning not uint alignable */
	if uint_aln == 0 {
		return false
	}

	/*
	 * As an optimization, it is unnecessary to check the alignment to the
	 * smaller of (uint_aln, true_aln) if the data is aligned to the bigger of
	 * the two and the big is a multiple of the small aln. We check the bigger
	 * one first and only check the smaller if necessary.
	 */
	if true_aln >= uint_aln {
		big_aln = true_aln
		small_aln = uint_aln
	} else {
		big_aln = uint_aln
		small_aln = true_aln
	}

	aligned = raw_array_is_aligned(ndim, shape, data, strides, big_aln)
	if aligned && big_aln%small_aln != 0 {
		aligned = raw_array_is_aligned(ndim, shape, data, strides, small_aln)
	}
	return aligned
}

/*
 * Assigns the array from 'src' to 'dst'. The strides must already have
 * been broadcast.
 *
 * Returns 0 on success, -1 on failure.
 */
func raw_array_assign_array(ts *vm.ThreadState, ndim int, shape []npy_intp,
	dst_dtype *PyArray_Descr, dst_data dataptr, dst_strides []npy_intp,
	src_dtype *PyArray_Descr, src_data dataptr, src_strides []npy_intp,
	flags int) int {
	var shape_it, dst_strides_it, src_strides_it, coord [NPY_MAXDIMS]npy_intp

	aligned := 0
	if flags&NPY_ALIGNED_CASTING_FLAG != 0 {
		aligned = 1
	}
	same_value_cast := (flags & int(NPY_SAME_VALUE_CASTING_FLAG)) != 0

	/* Use raw iteration with no heap allocation */
	if PyArray_PrepareTwoRawArrayIter(
		ndim, shape,
		dst_data, dst_strides,
		src_data, src_strides,
		&ndim, shape_it[:],
		&dst_data, dst_strides_it[:],
		&src_data, src_strides_it[:]) < 0 {
		return -1
	}

	/*
	 * Overlap check for the 1D case. Higher dimensional arrays and
	 * opposite strides cause a temporary copy before getting here.
	 */
	if ndim == 1 && src_data.buf == dst_data.buf && src_data.off < dst_data.off &&
		src_data.off+shape_it[0]*src_strides_it[0] > dst_data.off {
		src_data = src_data.add((shape_it[0] - 1) * src_strides_it[0])
		dst_data = dst_data.add((shape_it[0] - 1) * dst_strides_it[0])
		src_strides_it[0] = -src_strides_it[0]
		dst_strides_it[0] = -dst_strides_it[0]
	}

	/* Get the function to do the casting */
	var cast_info NPY_cast_info
	var method_flags NPY_ARRAYMETHOD_FLAGS
	if PyArray_GetDTypeTransferFunction(ts, aligned,
		src_strides_it[0], dst_strides_it[0],
		src_dtype, dst_dtype,
		0,
		&cast_info, &method_flags) != NPY_SUCCEED {
		return -1
	}

	var barrier fpstatus.Barrier
	defer barrier.Release()
	if method_flags&NPY_METH_NO_FLOATINGPOINT_ERRORS == 0 {
		fpstatus.ClearFloatstatusBarrier(&barrier)
	}
	if same_value_cast {
		cast_info.Context.Flags |= NPY_SAME_VALUE_CONTEXT_FLAG
	}

	/* Ensure number of elements exceeds threshold for threading */
	var threads npyThreads
	if method_flags&NPY_METH_REQUIRES_PYAPI == 0 {
		nitems := npy_intp(1)
		for i := 0; i < ndim; i++ {
			nitems *= shape_it[i]
		}
		threads.beginThresholded(ts, nitems)
	}

	strides := []npy_intp{src_strides_it[0], dst_strides_it[0]}

	/* NPY_RAW_ITER_START */
	for idim := 0; idim < ndim; idim++ {
		coord[idim] = 0
	}
	for {
		/* Process the innermost dimension */
		args := []dataptr{src_data, dst_data}
		result := cast_info.Func(ts, &cast_info.Context,
			args, shape_it[:1], strides,
			cast_info.Auxdata)
		if result < 0 {
			threads.end()
			barrier.Release()
			NPY_cast_info_xfree(&cast_info)
			return -1
		}
		/* NPY_RAW_ITER_TWO_NEXT */
		idim := 1
		for ; idim < ndim; idim++ {
			coord[idim]++
			if coord[idim] == shape_it[idim] {
				coord[idim] = 0
				dst_data = dst_data.add(-(shape_it[idim] - 1) * dst_strides_it[idim])
				src_data = src_data.add(-(shape_it[idim] - 1) * src_strides_it[idim])
			} else {
				dst_data = dst_data.add(dst_strides_it[idim])
				src_data = src_data.add(src_strides_it[idim])
				break
			}
		}
		if idim >= ndim {
			break
		}
	}

	threads.end()

	NPY_cast_info_xfree(&cast_info)

	if method_flags&NPY_METH_NO_FLOATINGPOINT_ERRORS == 0 {
		fpes := fpstatus.GetFloatstatusBarrier(&barrier)
		if fpes != 0 && PyUFunc_GiveFloatingpointErrors(ts, "cast", fpes) < 0 {
			return -1
		}
	}
	barrier.Release()

	return 0
}

/*
 * An array assignment function for copying arrays, broadcasting 'src' into
 * 'dst'. This function makes a temporary copy of 'src' if 'src' and
 * 'dst' overlap, to be able to handle views of the same data with
 * different strides.
 *
 * dst: The destination array.
 * src: The source array.
 * wheremask: If non-NULL, a boolean mask specifying where to copy.
 * casting: An exception is raised if the copy violates this
 *          casting rule.
 *
 * Returns 0 on success, -1 on failure.
 */
func PyArray_AssignArray(ts *vm.ThreadState, dst, src *PyArrayObject,
	wheremask *PyArrayObject,
	casting NPY_CASTING) int {
	src_strides := make([]npy_intp, NPY_MAXDIMS)

	/* Use array_assign_scalar if 'src' NDIM is 0 */
	if PyArray_NDIM(src) == 0 {
		return PyArray_AssignRawScalar(ts,
			dst, PyArray_DESCR(src), PyArray_DATA(src),
			wheremask, casting)
	}

	/*
	 * Performance fix for expressions like "a[1000:6000] += x".  In this
	 * case, first an in-place add is done, followed by an assignment,
	 * equivalently expressed like this:
	 *
	 *   tmp = a[1000:6000]   # Calls array_subscript in mapping.c
	 *   np.add(tmp, x, tmp)
	 *   a[1000:6000] = tmp   # Calls array_assign_subscript in mapping.c
	 *
	 * In the assignment the underlying data type, shape, strides, and
	 * data pointers are identical, but src != dst because they are separately
	 * generated slices.  By detecting this and skipping the redundant
	 * copy of values to themselves, we potentially give a big speed boost.
	 *
	 * Note that we don't call EquivTypes, because usually the exact same
	 * dtype object will appear, and we don't want to slow things down
	 * with a complicated comparison.  The comparisons are ordered to
	 * try and reject this with as little work as possible.
	 */
	if PyArray_DATA(src) == PyArray_DATA(dst) &&
		PyArray_DESCR(src) == PyArray_DESCR(dst) &&
		PyArray_NDIM(src) == PyArray_NDIM(dst) &&
		PyArray_CompareLists(PyArray_DIMS(src),
			PyArray_DIMS(dst),
			PyArray_NDIM(src)) &&
		PyArray_CompareLists(PyArray_STRIDES(src),
			PyArray_STRIDES(dst),
			PyArray_NDIM(src)) {
		/*printf("Redundant copy operation detected\n");*/
		return 0
	}

	if PyArray_FailUnlessWriteable(ts, dst, "assignment destination") < 0 {
		return -1
	}

	/* Check the casting rule */
	if !PyArray_CanCastTypeTo(ts, PyArray_DESCR(src),
		PyArray_DESCR(dst), casting) {
		npy_set_invalid_cast_error(ts,
			PyArray_DESCR(src), PyArray_DESCR(dst), casting, false)
		return -1
	}

	/*
	 * When ndim is 1 and the strides point in the same direction,
	 * the lower-level inner loop handles copying
	 * of overlapping data. For bigger ndim and opposite-strided 1D
	 * data, we make a temporary copy of 'src' if 'src' and 'dst' overlap.'
	 */
	if ((PyArray_NDIM(dst) == 1 && PyArray_NDIM(src) >= 1 &&
		PyArray_STRIDES(dst)[0]*
			PyArray_STRIDES(src)[PyArray_NDIM(src)-1] < 0) ||
		PyArray_NDIM(dst) > 1 || PyDataType_HASFIELDS(PyArray_DESCR(dst))) &&
		arrays_overlap(src, dst) {
		/*
		 * Allocate a temporary copy array.
		 */
		tmp := asArrayOrNil(PyArray_NewLikeArray(ts, dst,
			NPY_KEEPORDER, nil, false))
		if tmp == nil {
			return -1
		}

		if PyArray_AssignArray(ts, tmp, src, nil, NPY_UNSAFE_CASTING) < 0 {
			return -1
		}

		src = tmp
	}

	/* Broadcast 'src' to 'dst' for raw iteration */
	if PyArray_NDIM(src) > PyArray_NDIM(dst) {
		ndim_tmp := PyArray_NDIM(src)
		src_shape_tmp := PyArray_DIMS(src)
		src_strides_tmp := PyArray_STRIDES(src)
		/*
		 * As a special case for backwards compatibility, strip
		 * away unit dimensions from the left of 'src'
		 */
		for ndim_tmp > PyArray_NDIM(dst) && src_shape_tmp[0] == 1 {
			ndim_tmp--
			src_shape_tmp = src_shape_tmp[1:]
			src_strides_tmp = src_strides_tmp[1:]
		}

		if broadcast_strides(ts, PyArray_NDIM(dst), PyArray_DIMS(dst),
			ndim_tmp, src_shape_tmp,
			src_strides_tmp, "input array",
			src_strides) < 0 {
			return -1
		}
	} else {
		if broadcast_strides(ts, PyArray_NDIM(dst), PyArray_DIMS(dst),
			PyArray_NDIM(src), PyArray_DIMS(src),
			PyArray_STRIDES(src), "input array",
			src_strides) < 0 {
			return -1
		}
	}

	/* optimization: scalar boolean mask */
	if wheremask != nil &&
		PyArray_NDIM(wheremask) == 0 &&
		PyArray_DESCR(wheremask).TypeNum == NPY_BOOL {
		value := *(*npy_bool)(PyArray_DATA(wheremask).raw())
		if value != 0 {
			/* where=True is the same as no where at all */
			wheremask = nil
		} else {
			/* where=False copies nothing */
			return 0
		}
	}

	flags := int(NPY_SAME_VALUE_CASTING_FLAG & casting)
	if copycast_isaligned(PyArray_NDIM(dst), PyArray_DIMS(dst), PyArray_DESCR(dst),
		PyArray_DATA(dst), PyArray_STRIDES(dst)) &&
		copycast_isaligned(PyArray_NDIM(dst), PyArray_DIMS(dst), PyArray_DESCR(src),
			PyArray_DATA(src), src_strides) {
		/* NPY_ALIGNED_CASTING_FLAG is internal to this file */
		flags |= NPY_ALIGNED_CASTING_FLAG
	}

	if wheremask == nil {
		/* A straightforward value assignment */
		/* Do the assignment with raw array iteration */
		if raw_array_assign_array(ts, PyArray_NDIM(dst), PyArray_DIMS(dst),
			PyArray_DESCR(dst), PyArray_DATA(dst), PyArray_STRIDES(dst),
			PyArray_DESCR(src), PyArray_DATA(src), src_strides, flags) < 0 {
			return -1
		}
	} else {
		// orochi: raw_array_wheremasked_assign_array is not translated yet.
		return notTranslated(ts, "raw_array_wheremasked_assign_array")
	}

	return 0
}

/* Returns 1 if the arrays have overlapping data, 0 otherwise */
func arrays_overlap(arr1, arr2 *PyArrayObject) bool {
	result := solve_may_share_memory(arr1, arr2, NPY_MAY_SHARE_BOUNDS)
	if result == MEM_OVERLAP_NO {
		return false
	}
	return true
}

/*
 * The same as PyArray_PrepareOneRawArrayIter, but for two
 * operands instead of one. Any broadcasting of the two operands
 * should have already been done before calling this function,
 * as the ndim and shape is only specified once for both operands.
 *
 * Only the strides of the first operand are used to reorder
 * the dimensions, no attempt to consider all the strides together
 * is made, as is done in the NpyIter object.
 *
 * You can use this together with NPY_RAW_ITER_START and
 * NPY_RAW_ITER_TWO_NEXT to handle the looping boilerplate of everything
 * but the innermost loop (which is for idim == 0).
 *
 * Returns 0 on success, -1 on failure.
 */
func PyArray_PrepareTwoRawArrayIter(ndim int, shape []npy_intp,
	dataA dataptr, stridesA []npy_intp,
	dataB dataptr, stridesB []npy_intp,
	out_ndim *int, out_shape []npy_intp,
	out_dataA *dataptr, out_stridesA []npy_intp,
	out_dataB *dataptr, out_stridesB []npy_intp) int {
	var strideperm [NPY_MAXDIMS]npy_stride_sort_item
	var i, j int

	/* Special case 0 and 1 dimensions */
	if ndim == 0 {
		*out_ndim = 1
		*out_dataA = dataA
		*out_dataB = dataB
		out_shape[0] = 1
		out_stridesA[0] = 0
		out_stridesB[0] = 0
		return 0
	} else if ndim == 1 {
		stride_entryA, stride_entryB := stridesA[0], stridesB[0]
		shape_entry := shape[0]
		*out_ndim = 1
		out_shape[0] = shape[0]
		/* Always make a positive stride for the first operand */
		if stride_entryA >= 0 {
			*out_dataA = dataA
			*out_dataB = dataB
			out_stridesA[0] = stride_entryA
			out_stridesB[0] = stride_entryB
		} else {
			*out_dataA = dataA.add(stride_entryA * (shape_entry - 1))
			*out_dataB = dataB.add(stride_entryB * (shape_entry - 1))
			out_stridesA[0] = -stride_entryA
			out_stridesB[0] = -stride_entryB
		}
		return 0
	}

	/* Sort the axes based on the destination strides */
	PyArray_CreateSortedStridePerm(ndim, stridesA, strideperm[:])
	for i = 0; i < ndim; i++ {
		iperm := strideperm[ndim-i-1].perm
		out_shape[i] = shape[iperm]
		out_stridesA[i] = stridesA[iperm]
		out_stridesB[i] = stridesB[iperm]
	}

	/* Reverse any negative strides of operand A */
	for i = 0; i < ndim; i++ {
		stride_entryA := out_stridesA[i]
		stride_entryB := out_stridesB[i]
		shape_entry := out_shape[i]

		if stride_entryA < 0 {
			dataA = dataA.add(stride_entryA * (shape_entry - 1))
			dataB = dataB.add(stride_entryB * (shape_entry - 1))
			out_stridesA[i] = -stride_entryA
			out_stridesB[i] = -stride_entryB
		}
		/* Detect 0-size arrays here */
		if shape_entry == 0 {
			*out_ndim = 1
			*out_dataA = dataA
			*out_dataB = dataB
			out_shape[0] = 0
			out_stridesA[0] = 0
			out_stridesB[0] = 0
			return 0
		}
	}

	/* Coalesce any dimensions where possible */
	i = 0
	for j = 1; j < ndim; j++ {
		if out_shape[i] == 1 {
			/* Drop axis i */
			out_shape[i] = out_shape[j]
			out_stridesA[i] = out_stridesA[j]
			out_stridesB[i] = out_stridesB[j]
		} else if out_shape[j] == 1 {
			/* Drop axis j */
		} else if out_stridesA[i]*out_shape[i] == out_stridesA[j] &&
			out_stridesB[i]*out_shape[i] == out_stridesB[j] {
			/* Coalesce axes i and j */
			out_shape[i] *= out_shape[j]
		} else {
			/* Can't coalesce, go to next i */
			i++
			out_shape[i] = out_shape[j]
			out_stridesA[i] = out_stridesA[j]
			out_stridesB[i] = out_stridesB[j]
		}
	}
	ndim = i + 1

	*out_dataA = dataA
	*out_dataB = dataB
	*out_ndim = ndim
	return 0
}

// PyArray_CastRawArrays casts count items of src_dtype at src to
// dst_dtype at dst (dtype_transfer.c).
func PyArray_CastRawArrays(ts *vm.ThreadState, count npy_intp,
	src, dst dataptr,
	src_stride, dst_stride npy_intp,
	src_dtype, dst_dtype *PyArray_Descr,
	move_references int) int {
	/* Make sure the copy is reasonable */
	if dst_stride == 0 && count > 1 {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError,
			"NumPy CastRawArrays cannot do a reduction")
		return NPY_FAIL
	} else if count == 0 {
		return NPY_SUCCEED
	}

	/* Check data alignment, both uint and true */
	counts := []npy_intp{count}
	dst_strides := []npy_intp{dst_stride}
	src_strides := []npy_intp{src_stride}
	aligned := 0
	if raw_array_is_aligned(1, counts, dst, dst_strides,
		npy_uint_alignment(int(dst_dtype.Elsize))) &&
		raw_array_is_aligned(1, counts, dst, dst_strides,
			npy_intp(dst_dtype.Alignment)) &&
		raw_array_is_aligned(1, counts, src, src_strides,
			npy_uint_alignment(int(src_dtype.Elsize))) &&
		raw_array_is_aligned(1, counts, src, src_strides,
			npy_intp(src_dtype.Alignment)) {
		aligned = 1
	}

	/* Get the function to do the casting */
	var cast_info NPY_cast_info
	var flags NPY_ARRAYMETHOD_FLAGS
	if PyArray_GetDTypeTransferFunction(ts, aligned,
		src_stride, dst_stride,
		src_dtype, dst_dtype,
		move_references,
		&cast_info,
		&flags) != NPY_SUCCEED {
		return NPY_FAIL
	}

	var barrier fpstatus.Barrier
	defer barrier.Release()
	if flags&NPY_METH_NO_FLOATINGPOINT_ERRORS == 0 {
		fpstatus.ClearFloatstatusBarrier(&barrier)
	}

	/* Cast */
	args := []dataptr{src, dst}
	strides := []npy_intp{src_stride, dst_stride}
	result := cast_info.Func(ts, &cast_info.Context, args, counts, strides, cast_info.Auxdata)

	/* Cleanup */
	NPY_cast_info_xfree(&cast_info)

	if result < 0 {
		barrier.Release()
		return NPY_FAIL
	}
	if flags&NPY_METH_REQUIRES_PYAPI != 0 && vm.PyErr_Occurred(ts) != nil {
		barrier.Release()
		return NPY_FAIL
	}
	if flags&NPY_METH_NO_FLOATINGPOINT_ERRORS == 0 {
		fpes := fpstatus.GetFloatstatusBarrier(&barrier)
		if fpes != 0 && PyUFunc_GiveFloatingpointErrors(ts, "cast", fpes) < 0 {
			return NPY_FAIL
		}
	}
	barrier.Release()
	return NPY_SUCCEED
}

// npy_set_invalid_cast_error sets the TypeError of a cast that the
// casting rule does not allow (convert_datatype.c).
func npy_set_invalid_cast_error(ts *vm.ThreadState,
	src_dtype, dst_dtype *PyArray_Descr,
	casting NPY_CASTING, scalar bool) {
	var msg string

	if !scalar {
		msg = "Cannot cast array data from %R to %R according to the rule %s"
	} else {
		msg = "Cannot cast scalar from %R to %R according to the rule %s"
	}
	vm.PyErr_Format(ts, vm.PyExc_TypeError,
		msg, descrValue(src_dtype), descrValue(dst_dtype), npy_casting_to_string(casting))
}
