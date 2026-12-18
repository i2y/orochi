// Translates numpy/_core/src/umath/loops_autovec.dispatch.c.src of NumPy
// 2.5.5, for long (int64): LONG_add, LONG_subtract and LONG_multiply, with
// the macros BINARY_REDUCE_LOOP_FAST and BINARY_LOOP_FAST of
// fast_loop_macros.h written out.
//
// orochi: how this differs from NumPy:
//   - The repeat blocks are written out for LONG and the kinds add,
//     subtract and multiply; the other types and kinds come later.
//   - BINARY_LOOP_FAST's branches that exist only to let the C compiler
//     vectorize (the in-place BASE_BINARY_LOOP_INP and BASE_BINARY_LOOP_S_INP,
//     and BINARY_REDUCE_LOOP_FAST_INNER's contiguous branch) do the same as
//     their neighbours here and are merged into them; the contiguous, the
//     two scalar and the general cases stay. Go's int64 arithmetic wraps as
//     C's does on the supported platforms.
//   - The scalar operand of the scalar cases is read only when n > 0: C
//     reads it before the loop, and with n == 0 its pointer may be at the end
//     of the buffer, which Go cannot address (the ufunc machinery does not
//     call a loop with n == 0).

package core

import (
	"unsafe"

	"github.com/i2y/orochi/internal/vm"
)

func LONG_add(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	if IS_BINARY_REDUCE(args, dimensions, steps) {
		// BINARY_REDUCE_LOOP_FAST(npy_long, io1 += in2)
		iop1 := args[0].raw()
		io1 := *(*int64)(iop1)
		ip2, is2, n := args[1].raw(), steps[1], dimensions[0]
		var o2 npy_intp
		for i := npy_intp(0); i < n; i++ {
			in2 := *(*int64)(unsafe.Add(ip2, o2))
			io1 += in2
			o2 += is2
		}
		*(*int64)(iop1) = io1
	} else {
		// BINARY_LOOP_FAST(npy_long, npy_long, *out = in1 + in2)
		n := dimensions[0]
		if n == 0 {
			return
		}
		if IS_BINARY_CONT(steps, 8, 8) {
			ip1 := unsafe.Slice((*int64)(args[0].raw()), n)
			ip2 := unsafe.Slice((*int64)(args[1].raw()), n)
			op1 := unsafe.Slice((*int64)(args[2].raw()), n)
			for i := range op1 {
				op1[i] = ip1[i] + ip2[i]
			}
		} else if IS_BINARY_CONT_S1(steps, 8, 8) {
			in1 := *(*int64)(args[0].raw())
			ip2 := unsafe.Slice((*int64)(args[1].raw()), n)
			op1 := unsafe.Slice((*int64)(args[2].raw()), n)
			for i := range op1 {
				op1[i] = in1 + ip2[i]
			}
		} else if IS_BINARY_CONT_S2(steps, 8, 8) {
			in2 := *(*int64)(args[1].raw())
			ip1 := unsafe.Slice((*int64)(args[0].raw()), n)
			op1 := unsafe.Slice((*int64)(args[2].raw()), n)
			for i := range op1 {
				op1[i] = ip1[i] + in2
			}
		} else {
			// BASE_BINARY_LOOP
			ip1, ip2, op1 := args[0].raw(), args[1].raw(), args[2].raw()
			is1, is2, os1 := steps[0], steps[1], steps[2]
			var o1, o2, oo npy_intp
			for i := npy_intp(0); i < n; i++ {
				in1 := *(*int64)(unsafe.Add(ip1, o1))
				in2 := *(*int64)(unsafe.Add(ip2, o2))
				*(*int64)(unsafe.Add(op1, oo)) = in1 + in2
				o1 += is1
				o2 += is2
				oo += os1
			}
		}
	}
}

func LONG_subtract(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	if IS_BINARY_REDUCE(args, dimensions, steps) {
		// BINARY_REDUCE_LOOP_FAST(npy_long, io1 -= in2)
		iop1 := args[0].raw()
		io1 := *(*int64)(iop1)
		ip2, is2, n := args[1].raw(), steps[1], dimensions[0]
		var o2 npy_intp
		for i := npy_intp(0); i < n; i++ {
			in2 := *(*int64)(unsafe.Add(ip2, o2))
			io1 -= in2
			o2 += is2
		}
		*(*int64)(iop1) = io1
	} else {
		// BINARY_LOOP_FAST(npy_long, npy_long, *out = in1 - in2)
		n := dimensions[0]
		if n == 0 {
			return
		}
		if IS_BINARY_CONT(steps, 8, 8) {
			ip1 := unsafe.Slice((*int64)(args[0].raw()), n)
			ip2 := unsafe.Slice((*int64)(args[1].raw()), n)
			op1 := unsafe.Slice((*int64)(args[2].raw()), n)
			for i := range op1 {
				op1[i] = ip1[i] - ip2[i]
			}
		} else if IS_BINARY_CONT_S1(steps, 8, 8) {
			in1 := *(*int64)(args[0].raw())
			ip2 := unsafe.Slice((*int64)(args[1].raw()), n)
			op1 := unsafe.Slice((*int64)(args[2].raw()), n)
			for i := range op1 {
				op1[i] = in1 - ip2[i]
			}
		} else if IS_BINARY_CONT_S2(steps, 8, 8) {
			in2 := *(*int64)(args[1].raw())
			ip1 := unsafe.Slice((*int64)(args[0].raw()), n)
			op1 := unsafe.Slice((*int64)(args[2].raw()), n)
			for i := range op1 {
				op1[i] = ip1[i] - in2
			}
		} else {
			// BASE_BINARY_LOOP
			ip1, ip2, op1 := args[0].raw(), args[1].raw(), args[2].raw()
			is1, is2, os1 := steps[0], steps[1], steps[2]
			var o1, o2, oo npy_intp
			for i := npy_intp(0); i < n; i++ {
				in1 := *(*int64)(unsafe.Add(ip1, o1))
				in2 := *(*int64)(unsafe.Add(ip2, o2))
				*(*int64)(unsafe.Add(op1, oo)) = in1 - in2
				o1 += is1
				o2 += is2
				oo += os1
			}
		}
	}
}

func LONG_multiply(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	if IS_BINARY_REDUCE(args, dimensions, steps) {
		// BINARY_REDUCE_LOOP_FAST(npy_long, io1 *= in2)
		iop1 := args[0].raw()
		io1 := *(*int64)(iop1)
		ip2, is2, n := args[1].raw(), steps[1], dimensions[0]
		var o2 npy_intp
		for i := npy_intp(0); i < n; i++ {
			in2 := *(*int64)(unsafe.Add(ip2, o2))
			io1 *= in2
			o2 += is2
		}
		*(*int64)(iop1) = io1
	} else {
		// BINARY_LOOP_FAST(npy_long, npy_long, *out = in1 * in2)
		n := dimensions[0]
		if n == 0 {
			return
		}
		if IS_BINARY_CONT(steps, 8, 8) {
			ip1 := unsafe.Slice((*int64)(args[0].raw()), n)
			ip2 := unsafe.Slice((*int64)(args[1].raw()), n)
			op1 := unsafe.Slice((*int64)(args[2].raw()), n)
			for i := range op1 {
				op1[i] = ip1[i] * ip2[i]
			}
		} else if IS_BINARY_CONT_S1(steps, 8, 8) {
			in1 := *(*int64)(args[0].raw())
			ip2 := unsafe.Slice((*int64)(args[1].raw()), n)
			op1 := unsafe.Slice((*int64)(args[2].raw()), n)
			for i := range op1 {
				op1[i] = in1 * ip2[i]
			}
		} else if IS_BINARY_CONT_S2(steps, 8, 8) {
			in2 := *(*int64)(args[1].raw())
			ip1 := unsafe.Slice((*int64)(args[0].raw()), n)
			op1 := unsafe.Slice((*int64)(args[2].raw()), n)
			for i := range op1 {
				op1[i] = ip1[i] * in2
			}
		} else {
			// BASE_BINARY_LOOP
			ip1, ip2, op1 := args[0].raw(), args[1].raw(), args[2].raw()
			is1, is2, os1 := steps[0], steps[1], steps[2]
			var o1, o2, oo npy_intp
			for i := npy_intp(0); i < n; i++ {
				in1 := *(*int64)(unsafe.Add(ip1, o1))
				in2 := *(*int64)(unsafe.Add(ip2, o2))
				*(*int64)(unsafe.Add(op1, oo)) = in1 * in2
				o1 += is1
				o2 += is2
				oo += os1
			}
		}
	}
}
