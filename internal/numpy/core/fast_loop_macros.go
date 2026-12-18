// Translates the loop macros of numpy/_core/src/umath/fast_loop_macros.h
// of NumPy 2.5.5 that the loops of loops_more.go use: UNARY_LOOP,
// BINARY_LOOP (and BINARY_LOOP_SLIDING), BINARY_LOOP_TWO_OUT and
// BINARY_REDUCE_LOOP, as generic functions that take the loop body.
//
// orochi: how this differs from NumPy:
//   - The body is a function value, called once per element; the C macros
//     paste it into the loop. The results are the same; the loops of
//     loops_arithm_fp.go and loops_autovec.go, which are the hot ones, keep
//     their macros written out.
//   - UNARY_LOOP_FAST and BINARY_LOOP_FAST are UNARY_LOOP and BINARY_LOOP:
//     their other branches only let the C compiler vectorize and compute
//     the same values (see loops_autovec.go).
//   - The loops return at once when n == 0, since the operands' pointers may
//     then be at the end of their buffers, which Go cannot address (see
//     loops.go).

package core

import (
	"unsafe"
)

// UNARY_LOOP { *(TO *)op1 = f(*(TI *)ip1); }
func UNARY_LOOP[TI, TO any](args []dataptr, dimensions, steps []npy_intp, f func(TI) TO) {
	n := dimensions[0]
	if n == 0 {
		return
	}
	ip1, op1 := args[0].raw(), args[1].raw()
	is1, os1 := steps[0], steps[1]
	var o1, oo npy_intp
	for i := npy_intp(0); i < n; i++ {
		in := *(*TI)(unsafe.Add(ip1, o1))
		*(*TO)(unsafe.Add(op1, oo)) = f(in)
		o1 += is1
		oo += os1
	}
}

// BINARY_LOOP { *(TO *)op1 = f(*(T1 *)ip1, *(T2 *)ip2); }
func BINARY_LOOP[T1, T2, TO any](args []dataptr, dimensions, steps []npy_intp, f func(T1, T2) TO) {
	n := dimensions[0]
	if n == 0 {
		return
	}
	ip1, ip2, op1 := args[0].raw(), args[1].raw(), args[2].raw()
	is1, is2, os1 := steps[0], steps[1], steps[2]
	var o1, o2, oo npy_intp
	for i := npy_intp(0); i < n; i++ {
		in1 := *(*T1)(unsafe.Add(ip1, o1))
		in2 := *(*T2)(unsafe.Add(ip2, o2))
		*(*TO)(unsafe.Add(op1, oo)) = f(in1, in2)
		o1 += is1
		o2 += is2
		oo += os1
	}
}

// BINARY_LOOP_TWO_OUT { *(TO1 *)op1, *(TO2 *)op2 = f(*(T1 *)ip1, *(T2 *)ip2); }
func BINARY_LOOP_TWO_OUT[T1, T2, TO1, TO2 any](args []dataptr, dimensions, steps []npy_intp,
	f func(T1, T2) (TO1, TO2)) {
	n := dimensions[0]
	if n == 0 {
		return
	}
	ip1, ip2, op1, op2 := args[0].raw(), args[1].raw(), args[2].raw(), args[3].raw()
	is1, is2, os1, os2 := steps[0], steps[1], steps[2], steps[3]
	var o1, o2, oo1, oo2 npy_intp
	for i := npy_intp(0); i < n; i++ {
		in1 := *(*T1)(unsafe.Add(ip1, o1))
		in2 := *(*T2)(unsafe.Add(ip2, o2))
		r1, r2 := f(in1, in2)
		*(*TO1)(unsafe.Add(op1, oo1)) = r1
		*(*TO2)(unsafe.Add(op2, oo2)) = r2
		o1 += is1
		o2 += is2
		oo1 += os1
		oo2 += os2
	}
}

// BINARY_REDUCE_LOOP(T) { io1 = f(io1, *(T *)ip2); } *(T *)iop1 = io1;
func BINARY_REDUCE_LOOP[T any](args []dataptr, dimensions, steps []npy_intp, f func(T, T) T) {
	iop1 := args[0].raw()
	io1 := *(*T)(iop1)
	n := dimensions[0]
	if n > 0 {
		ip2, is2 := args[1].raw(), steps[1]
		var o2 npy_intp
		for i := npy_intp(0); i < n; i++ {
			io1 = f(io1, *(*T)(unsafe.Add(ip2, o2)))
			o2 += is2
		}
	}
	*(*T)(iop1) = io1
}
