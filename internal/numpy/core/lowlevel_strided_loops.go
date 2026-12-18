// Translates the trivial-iteration helpers of
// numpy/_core/src/common/lowlevel_strided_loops.h of NumPy 2.5.5.

package core

const (
	PyArray_TRIVIALLY_ITERABLE_OP_NOREAD = 0
	PyArray_TRIVIALLY_ITERABLE_OP_READ   = 1
)

func PyArray_TRIVIALLY_ITERABLE(arr *PyArrayObject) bool {
	return PyArray_NDIM(arr) <= 1 ||
		PyArray_CHKFLAGS(arr, NPY_ARRAY_C_CONTIGUOUS) ||
		PyArray_CHKFLAGS(arr, NPY_ARRAY_F_CONTIGUOUS)
}

func PyArray_TRIVIAL_PAIR_ITERATION_STRIDE(size npy_intp, arr *PyArrayObject) npy_intp {
	if size == 1 {
		return 0
	}
	if PyArray_NDIM(arr) == 1 {
		return PyArray_STRIDE(arr, 0)
	}
	return PyArray_ITEMSIZE(arr)
}

// PyArray_EQUIVALENTLY_ITERABLE_OVERLAP_OK reports whether arr1 and arr2
// can be iterated together element by element although they may overlap.
func PyArray_EQUIVALENTLY_ITERABLE_OVERLAP_OK(arr1, arr2 *PyArrayObject, arr1_read, arr2_read int) bool {
	arr1_ahead, arr2_ahead := false, false

	if arr1_read != 0 && arr2_read != 0 {
		return true
	}

	size1 := PyArray_SIZE(arr1)
	stride1 := PyArray_TRIVIAL_PAIR_ITERATION_STRIDE(size1, arr1)

	/*
	 * arr1 == arr2 is common for in-place operations, so we fast-path it here.
	 * TODO: The stride1 != 0 check rejects broadcast arrays.  This may affect
	 *       self-overlapping arrays, but seems only necessary due to
	 *       `try_trivial_single_output_loop` not rejecting broadcast outputs.
	 */
	if arr1 == arr2 && stride1 != 0 {
		return true
	}

	if solve_may_share_memory(arr1, arr2, 1) == 0 {
		return true
	}

	/*
	 * Arrays overlapping in memory may be equivalently iterable if input
	 * arrays stride ahead faster than output arrays.
	 */
	size2 := PyArray_SIZE(arr2)
	stride2 := PyArray_TRIVIAL_PAIR_ITERATION_STRIDE(size2, arr2)

	/*
	 * Arrays with zero stride are never "ahead" since the element is reused
	 * (at this point we know the array extents overlap).
	 */
	b1, b2 := PyArray_BYTES(arr1).addr(), PyArray_BYTES(arr2).addr()
	if stride1 > 0 {
		arr1_ahead = stride1 >= stride2 && b1 >= b2
	} else if stride1 < 0 {
		arr1_ahead = stride1 <= stride2 && b1 <= b2
	}

	if stride2 > 0 {
		arr2_ahead = stride2 >= stride1 && b2 >= b1
	} else if stride2 < 0 {
		arr2_ahead = stride2 <= stride1 && b2 <= b1
	}

	return (arr1_read == 0 || arr1_ahead) && (arr2_read == 0 || arr2_ahead)
}
