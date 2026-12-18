// Translates the structures of numpy/_core/src/multiarray/array_method.h
// of NumPy 2.5.5 that the DTypes refer to. The ArrayMethod objects
// themselves (array_method.c) are translated with the ufuncs.

package core

import (
	"github.com/i2y/orochi/internal/vm"
)

// PyArrayMethod_GetTraverseLoop gets a loop that visits the items of a
// descriptor (dtype_api.h): get_clear_loop and get_fill_zero_loop.
type PyArrayMethod_GetTraverseLoop func(ts *vm.ThreadState, traverse_context any, descr *PyArray_Descr,
	aligned int, fixed_stride npy_intp, out_loop *any, out_auxdata *NpyAuxData, flags *int) int

// PyArrayMethodObject is an ArrayMethod (array_method.h).
type PyArrayMethodObject struct {
	vm.Object
	/* Name of the ArrayMethod */
	Name string
	Nin  int
	Nout int
	/* Casting is normally "safe" for functions, but is important for casts */
	Casting NPY_CASTING
	/* default flags. The get_strided_loop function can override these */
	Flags int
}
