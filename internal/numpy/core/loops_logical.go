// Translates numpy/_core/src/umath/loops_logical.dispatch.cpp of NumPy
// 2.5.5: BOOL_logical_and and BOOL_logical_or (the loops of multiply and add
// for bool, see generate_umath.py's cfunc_alias).
//
// orochi: how this differs from NumPy:
//   - The baseline build has NPY_HWY 0, so the run_*_simd_logical_BOOL
//     helpers return 0 and disappear, and the reduce takes the libc branch.
//   - The C++ template over Op (BinaryLogicalTraits) is written out for
//     logical_and and logical_or; memchr is bytes.IndexByte and memcmp
//     against the zero block is bytes.Equal.
//   - logical_not and absolute come with their ufuncs.

package core

import (
	"bytes"
	"unsafe"

	"github.com/i2y/orochi/internal/vm"
)

// zero is BOOL_binary_reduce_wrapper's static block of zeros (never written).
var zero [4096]npy_bool

// BOOL_binary_func_wrapper<logical_and_t>
func BOOL_binary_func_wrapper_logical_and(args []dataptr, dimensions []npy_intp, steps []npy_intp) {
	ip1, ip2, op1 := args[0].raw(), args[1].raw(), args[2].raw()
	is1, is2, os1 := steps[0], steps[1], steps[2]
	n := dimensions[0]
	var o1, o2, oo npy_intp
	for i := npy_intp(0); i < n; i++ {
		in1 := *(*npy_bool)(unsafe.Add(ip1, o1))
		in2 := *(*npy_bool)(unsafe.Add(ip2, o2))
		*(*npy_bool)(unsafe.Add(op1, oo)) = npy_bool_of(in1 != 0 && in2 != 0)
		o1 += is1
		o2 += is2
		oo += os1
	}
}

// BOOL_binary_reduce_wrapper<logical_and_t>
func BOOL_binary_reduce_wrapper_logical_and(args []dataptr, dimensions []npy_intp, steps []npy_intp) {
	iop1 := args[0].raw()
	io1 := *(*npy_bool)(iop1)
	ip2 := args[1].raw()
	is2 := steps[1]
	n := dimensions[0]
	var i npy_intp
	/* for now only use libc on 32-bit/non-x86 */
	if steps[1] == 1 {
		op := (*npy_bool)(args[0].raw())
		in := unsafe.Slice((*npy_bool)(ip2), n)
		/* np.all(), search for a zero (false) */
		if *op != 0 {
			*op = npy_bool_of(bytes.IndexByte(in, 0) < 0)
		}
		return
	}

	var o2 npy_intp
	for i = 0; i < n; i++ {
		in2 := *(*npy_bool)(unsafe.Add(ip2, o2))
		io1 = npy_bool_of(io1 != 0 && in2 != 0)
		if (true && io1 == 0) || (!true && io1 != 0) {
			break
		}
		o2 += is2
	}
	*(*npy_bool)(iop1) = io1
}

// BOOL_logical_op_wrapper<logical_and_t>
func BOOL_logical_op_wrapper_logical_and(args []dataptr, dimensions []npy_intp, steps []npy_intp) {
	if IS_BINARY_REDUCE(args, dimensions, steps) {
		BOOL_binary_reduce_wrapper_logical_and(args, dimensions, steps)
	} else {
		BOOL_binary_func_wrapper_logical_and(args, dimensions, steps)
	}
}

func BOOL_logical_and(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	BOOL_logical_op_wrapper_logical_and(args, dimensions, steps)
}

// BOOL_binary_func_wrapper<logical_or_t>
func BOOL_binary_func_wrapper_logical_or(args []dataptr, dimensions []npy_intp, steps []npy_intp) {
	ip1, ip2, op1 := args[0].raw(), args[1].raw(), args[2].raw()
	is1, is2, os1 := steps[0], steps[1], steps[2]
	n := dimensions[0]
	var o1, o2, oo npy_intp
	for i := npy_intp(0); i < n; i++ {
		in1 := *(*npy_bool)(unsafe.Add(ip1, o1))
		in2 := *(*npy_bool)(unsafe.Add(ip2, o2))
		*(*npy_bool)(unsafe.Add(op1, oo)) = npy_bool_of(in1 != 0 || in2 != 0)
		o1 += is1
		o2 += is2
		oo += os1
	}
}

// BOOL_binary_reduce_wrapper<logical_or_t>
func BOOL_binary_reduce_wrapper_logical_or(args []dataptr, dimensions []npy_intp, steps []npy_intp) {
	iop1 := args[0].raw()
	io1 := *(*npy_bool)(iop1)
	ip2 := args[1].raw()
	is2 := steps[1]
	n := dimensions[0]
	var i npy_intp
	/* for now only use libc on 32-bit/non-x86 */
	if steps[1] == 1 {
		op := (*npy_bool)(args[0].raw())
		in := unsafe.Slice((*npy_bool)(ip2), n)
		/*
		 * np.any(), search for a non-zero (true) via comparing against
		 * zero blocks, memcmp is faster than memchr on SSE4 machines
		 * with glibc >= 2.12 and memchr can only check for equal 1
		 */
		for i = 0; *op == 0 && i < n-(n%npy_intp(len(zero))); i += npy_intp(len(zero)) {
			*op = npy_bool_of(!bytes.Equal(in[i:i+npy_intp(len(zero))], zero[:]))
		}
		if *op == 0 && n-i > 0 {
			*op = npy_bool_of(!bytes.Equal(in[i:n], zero[:n-i]))
		}
		return
	}

	var o2 npy_intp
	for i = 0; i < n; i++ {
		in2 := *(*npy_bool)(unsafe.Add(ip2, o2))
		io1 = npy_bool_of(io1 != 0 || in2 != 0)
		if (false && io1 == 0) || (!false && io1 != 0) {
			break
		}
		o2 += is2
	}
	*(*npy_bool)(iop1) = io1
}

// BOOL_logical_op_wrapper<logical_or_t>
func BOOL_logical_op_wrapper_logical_or(args []dataptr, dimensions []npy_intp, steps []npy_intp) {
	if IS_BINARY_REDUCE(args, dimensions, steps) {
		BOOL_binary_reduce_wrapper_logical_or(args, dimensions, steps)
	} else {
		BOOL_binary_func_wrapper_logical_or(args, dimensions, steps)
	}
}

func BOOL_logical_or(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	BOOL_logical_op_wrapper_logical_or(args, dimensions, steps)
}

// npy_bool_of is C's conversion of a bool to npy_bool (0 or 1).
func npy_bool_of(b bool) npy_bool {
	if b {
		return 1
	}
	return 0
}
