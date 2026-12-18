// Translates numpy/_core/src/umath/loops_comparison.dispatch.c.src of NumPy
// 2.5.5, for bool, long (int64) and double (float64): the loops of equal,
// not_equal, less, less_equal, greater and greater_equal.
//
// orochi: how this differs from NumPy:
//   - The baseline build has NPY_SIMD 0, so the simd_binary_* kernels
//     disappear and run_binary_simd_<kind>_<sfx> is BINARY_LOOP only.
//   - run_binary_simd_<kind>_<sfx> of the integer and float suffixes (u64,
//     s64, f64) is the generic run_binary_simd_<kind>[T]; the b8 versions,
//     which compare `in != 0`, are written out. The other suffixes come with
//     their types.
//   - npy_clear_floatstatus_barrier((char*)dimensions) is
//     fpstatus.ClearFloatstatusBarrier(nil): it clears the flags of the
//     thread that runs the loop, which is the thread of the ufunc's bracket.

package core

import (
	"unsafe"

	"github.com/i2y/orochi/internal/numpy/fpstatus"
	"github.com/i2y/orochi/internal/vm"
)

// cmp_sfx are the element types of run_binary_simd_<kind>[T]: u64, s64, f64.
type cmp_sfx interface{ uint64 | int64 | float64 }

func run_binary_simd_equal[T cmp_sfx](args []dataptr, dimensions []npy_intp, steps []npy_intp) {
	// BINARY_LOOP
	ip1, ip2, op1 := args[0].raw(), args[1].raw(), args[2].raw()
	is1, is2, os1 := steps[0], steps[1], steps[2]
	n := dimensions[0]
	var o1, o2, oo npy_intp
	for i := npy_intp(0); i < n; i++ {
		in1 := *(*T)(unsafe.Add(ip1, o1))
		in2 := *(*T)(unsafe.Add(ip2, o2))
		*(*npy_bool)(unsafe.Add(op1, oo)) = npy_bool_of(in1 == in2)
		o1 += is1
		o2 += is2
		oo += os1
	}
}

func run_binary_simd_equal_b8(args []dataptr, dimensions []npy_intp, steps []npy_intp) {
	// BINARY_LOOP
	ip1, ip2, op1 := args[0].raw(), args[1].raw(), args[2].raw()
	is1, is2, os1 := steps[0], steps[1], steps[2]
	n := dimensions[0]
	var o1, o2, oo npy_intp
	for i := npy_intp(0); i < n; i++ {
		in1 := npy_bool_of(*(*npy_bool)(unsafe.Add(ip1, o1)) != 0)
		in2 := npy_bool_of(*(*npy_bool)(unsafe.Add(ip2, o2)) != 0)
		*(*npy_bool)(unsafe.Add(op1, oo)) = npy_bool_of(in1 == in2)
		o1 += is1
		o2 += is2
		oo += os1
	}
}

func run_binary_simd_not_equal[T cmp_sfx](args []dataptr, dimensions []npy_intp, steps []npy_intp) {
	// BINARY_LOOP
	ip1, ip2, op1 := args[0].raw(), args[1].raw(), args[2].raw()
	is1, is2, os1 := steps[0], steps[1], steps[2]
	n := dimensions[0]
	var o1, o2, oo npy_intp
	for i := npy_intp(0); i < n; i++ {
		in1 := *(*T)(unsafe.Add(ip1, o1))
		in2 := *(*T)(unsafe.Add(ip2, o2))
		*(*npy_bool)(unsafe.Add(op1, oo)) = npy_bool_of(in1 != in2)
		o1 += is1
		o2 += is2
		oo += os1
	}
}

func run_binary_simd_not_equal_b8(args []dataptr, dimensions []npy_intp, steps []npy_intp) {
	// BINARY_LOOP
	ip1, ip2, op1 := args[0].raw(), args[1].raw(), args[2].raw()
	is1, is2, os1 := steps[0], steps[1], steps[2]
	n := dimensions[0]
	var o1, o2, oo npy_intp
	for i := npy_intp(0); i < n; i++ {
		in1 := npy_bool_of(*(*npy_bool)(unsafe.Add(ip1, o1)) != 0)
		in2 := npy_bool_of(*(*npy_bool)(unsafe.Add(ip2, o2)) != 0)
		*(*npy_bool)(unsafe.Add(op1, oo)) = npy_bool_of(in1 != in2)
		o1 += is1
		o2 += is2
		oo += os1
	}
}

func run_binary_simd_less[T cmp_sfx](args []dataptr, dimensions []npy_intp, steps []npy_intp) {
	// BINARY_LOOP
	ip1, ip2, op1 := args[0].raw(), args[1].raw(), args[2].raw()
	is1, is2, os1 := steps[0], steps[1], steps[2]
	n := dimensions[0]
	var o1, o2, oo npy_intp
	for i := npy_intp(0); i < n; i++ {
		in1 := *(*T)(unsafe.Add(ip1, o1))
		in2 := *(*T)(unsafe.Add(ip2, o2))
		*(*npy_bool)(unsafe.Add(op1, oo)) = npy_bool_of(in1 < in2)
		o1 += is1
		o2 += is2
		oo += os1
	}
}

func run_binary_simd_less_b8(args []dataptr, dimensions []npy_intp, steps []npy_intp) {
	// BINARY_LOOP
	ip1, ip2, op1 := args[0].raw(), args[1].raw(), args[2].raw()
	is1, is2, os1 := steps[0], steps[1], steps[2]
	n := dimensions[0]
	var o1, o2, oo npy_intp
	for i := npy_intp(0); i < n; i++ {
		in1 := npy_bool_of(*(*npy_bool)(unsafe.Add(ip1, o1)) != 0)
		in2 := npy_bool_of(*(*npy_bool)(unsafe.Add(ip2, o2)) != 0)
		*(*npy_bool)(unsafe.Add(op1, oo)) = npy_bool_of(in1 < in2)
		o1 += is1
		o2 += is2
		oo += os1
	}
}

func run_binary_simd_less_equal[T cmp_sfx](args []dataptr, dimensions []npy_intp, steps []npy_intp) {
	// BINARY_LOOP
	ip1, ip2, op1 := args[0].raw(), args[1].raw(), args[2].raw()
	is1, is2, os1 := steps[0], steps[1], steps[2]
	n := dimensions[0]
	var o1, o2, oo npy_intp
	for i := npy_intp(0); i < n; i++ {
		in1 := *(*T)(unsafe.Add(ip1, o1))
		in2 := *(*T)(unsafe.Add(ip2, o2))
		*(*npy_bool)(unsafe.Add(op1, oo)) = npy_bool_of(in1 <= in2)
		o1 += is1
		o2 += is2
		oo += os1
	}
}

func run_binary_simd_less_equal_b8(args []dataptr, dimensions []npy_intp, steps []npy_intp) {
	// BINARY_LOOP
	ip1, ip2, op1 := args[0].raw(), args[1].raw(), args[2].raw()
	is1, is2, os1 := steps[0], steps[1], steps[2]
	n := dimensions[0]
	var o1, o2, oo npy_intp
	for i := npy_intp(0); i < n; i++ {
		in1 := npy_bool_of(*(*npy_bool)(unsafe.Add(ip1, o1)) != 0)
		in2 := npy_bool_of(*(*npy_bool)(unsafe.Add(ip2, o2)) != 0)
		*(*npy_bool)(unsafe.Add(op1, oo)) = npy_bool_of(in1 <= in2)
		o1 += is1
		o2 += is2
		oo += os1
	}
}

/*
 * In order to reduce the size of the binary generated from this source, the
 * following rules are applied: 1) each data type implements its function
 * 'greater' as a call to the function 'less' but with the arguments swapped,
 * the same applies to the function 'greater_equal', which is implemented
 * with a call to the function 'less_equal', and 2) for the integer datatypes
 * of the same size (eg 8-bit), a single kernel of the functions 'equal' and
 * 'not_equal' is used to implement both signed and unsigned types.
 */

func LONG_greater(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	nargs := []dataptr{args[1], args[0], args[2]}
	nsteps := []npy_intp{steps[1], steps[0], steps[2]}
	run_binary_simd_less[int64](nargs, dimensions, nsteps)
}

func LONG_greater_equal(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	nargs := []dataptr{args[1], args[0], args[2]}
	nsteps := []npy_intp{steps[1], steps[0], steps[2]}
	run_binary_simd_less_equal[int64](nargs, dimensions, nsteps)
}

func LONG_less(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	run_binary_simd_less[int64](args, dimensions, steps)
}

func LONG_less_equal(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	run_binary_simd_less_equal[int64](args, dimensions, steps)
}

func LONG_equal(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	run_binary_simd_equal[uint64](args, dimensions, steps)
}

func LONG_not_equal(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	run_binary_simd_not_equal[uint64](args, dimensions, steps)
}

func BOOL_greater(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	nargs := []dataptr{args[1], args[0], args[2]}
	nsteps := []npy_intp{steps[1], steps[0], steps[2]}
	run_binary_simd_less_b8(nargs, dimensions, nsteps)
}

func BOOL_greater_equal(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	nargs := []dataptr{args[1], args[0], args[2]}
	nsteps := []npy_intp{steps[1], steps[0], steps[2]}
	run_binary_simd_less_equal_b8(nargs, dimensions, nsteps)
}

func BOOL_equal(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	run_binary_simd_equal_b8(args, dimensions, steps)
}

func BOOL_not_equal(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	run_binary_simd_not_equal_b8(args, dimensions, steps)
}

func BOOL_less(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	run_binary_simd_less_b8(args, dimensions, steps)
}

func BOOL_less_equal(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	run_binary_simd_less_equal_b8(args, dimensions, steps)
}

func DOUBLE_greater(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	nargs := []dataptr{args[1], args[0], args[2]}
	nsteps := []npy_intp{steps[1], steps[0], steps[2]}
	run_binary_simd_less[float64](nargs, dimensions, nsteps)
	fpstatus.ClearFloatstatusBarrier(nil)
}

func DOUBLE_greater_equal(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	nargs := []dataptr{args[1], args[0], args[2]}
	nsteps := []npy_intp{steps[1], steps[0], steps[2]}
	run_binary_simd_less_equal[float64](nargs, dimensions, nsteps)
	fpstatus.ClearFloatstatusBarrier(nil)
}

func DOUBLE_equal(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	run_binary_simd_equal[float64](args, dimensions, steps)
	fpstatus.ClearFloatstatusBarrier(nil)
}

func DOUBLE_not_equal(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	run_binary_simd_not_equal[float64](args, dimensions, steps)
	fpstatus.ClearFloatstatusBarrier(nil)
}

func DOUBLE_less(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	run_binary_simd_less[float64](args, dimensions, steps)
	fpstatus.ClearFloatstatusBarrier(nil)
}

func DOUBLE_less_equal(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	run_binary_simd_less_equal[float64](args, dimensions, steps)
	fpstatus.ClearFloatstatusBarrier(nil)
}
