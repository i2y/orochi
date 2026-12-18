// Translates numpy/_core/src/multiarray/array_assign_scalar.c of NumPy
// 2.5.5 (raw_array_assign_scalar).

package core

import (
	"github.com/i2y/orochi/internal/vm"
)

// raw_array_assign_scalar assigns the scalar at src_data, of the type
// src_dtype, to the raw array of the type dst_dtype at dst_data.
func raw_array_assign_scalar(ts *vm.ThreadState, ndim int, shape []npy_intp,
	dst_dtype *PyArray_Descr, dst_data dataptr, dst_strides []npy_intp,
	src_dtype *PyArray_Descr, src_data dataptr, casting NPY_CASTING) int {
	return notTranslated(ts, "raw_array_assign_scalar (PyArray_GetDTypeTransferFunction)")
}
