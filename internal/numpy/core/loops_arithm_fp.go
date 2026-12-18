// Translates numpy/_core/src/umath/loops_arithm_fp.dispatch.c.src of NumPy
// 2.5.5, for double (float64): DOUBLE_add, DOUBLE_subtract, DOUBLE_multiply
// and DOUBLE_divide.
//
// orochi: how this differs from NumPy:
//   - The baseline build (-Ddisable-optimization=true) has NPY_SIMD_F64 0, so
//     only the reduce branch and the scalar loop (loop_scalar) are translated.
//   - The repeat block over the kinds is written out for DOUBLE; FLOAT and the
//     complex loops come with their types. The _indexed loops (ufunc.at) come
//     with ufunc.at.
//   - The operands are addressed by byte offsets from their first element
//     (see loops.go).

package core

import (
	"unsafe"

	"github.com/i2y/orochi/internal/vm"
)

func DOUBLE_add(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	len_ := dimensions[0]
	src0, src1, dst := args[0], args[1], args[2]
	ssrc0, ssrc1, sdst := steps[0], steps[1], steps[2]
	// reduce
	if ssrc0 == 0 && ssrc0 == sdst && sameptr(src0, dst) {
		*(*float64)(src0.raw()) += DOUBLE_pairwise_sum(src1.raw(), len_, ssrc1)
		return
	}
	// loop_scalar:
	p0, p1, pd := src0.raw(), src1.raw(), dst.raw()
	var o0, o1, od npy_intp
	for ; len_ > 0; len_-- {
		a := *(*float64)(unsafe.Add(p0, o0))
		b := *(*float64)(unsafe.Add(p1, o1))
		*(*float64)(unsafe.Add(pd, od)) = a + b
		o0 += ssrc0
		o1 += ssrc1
		od += sdst
	}
}

func DOUBLE_subtract(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	len_ := dimensions[0]
	src0, src1, dst := args[0], args[1], args[2]
	ssrc0, ssrc1, sdst := steps[0], steps[1], steps[2]
	// reduce
	if ssrc0 == 0 && ssrc0 == sdst && sameptr(src0, dst) {
		acc := *(*float64)(src0.raw())
		p1 := src1.raw()
		var o1 npy_intp
		if ssrc1 == 8 {
			for ; len_ > 0; len_-- {
				acc -= *(*float64)(unsafe.Add(p1, o1))
				o1 += 8
			}
		} else {
			for ; len_ > 0; len_-- {
				acc -= *(*float64)(unsafe.Add(p1, o1))
				o1 += ssrc1
			}
		}
		*(*float64)(src0.raw()) = acc
		return
	}
	// loop_scalar:
	p0, p1, pd := src0.raw(), src1.raw(), dst.raw()
	var o0, o1, od npy_intp
	for ; len_ > 0; len_-- {
		a := *(*float64)(unsafe.Add(p0, o0))
		b := *(*float64)(unsafe.Add(p1, o1))
		*(*float64)(unsafe.Add(pd, od)) = a - b
		o0 += ssrc0
		o1 += ssrc1
		od += sdst
	}
}

func DOUBLE_multiply(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	len_ := dimensions[0]
	src0, src1, dst := args[0], args[1], args[2]
	ssrc0, ssrc1, sdst := steps[0], steps[1], steps[2]
	// reduce
	if ssrc0 == 0 && ssrc0 == sdst && sameptr(src0, dst) {
		acc := *(*float64)(src0.raw())
		p1 := src1.raw()
		var o1 npy_intp
		if ssrc1 == 8 {
			for ; len_ > 0; len_-- {
				acc *= *(*float64)(unsafe.Add(p1, o1))
				o1 += 8
			}
		} else {
			for ; len_ > 0; len_-- {
				acc *= *(*float64)(unsafe.Add(p1, o1))
				o1 += ssrc1
			}
		}
		*(*float64)(src0.raw()) = acc
		return
	}
	// loop_scalar:
	p0, p1, pd := src0.raw(), src1.raw(), dst.raw()
	var o0, o1, od npy_intp
	for ; len_ > 0; len_-- {
		a := *(*float64)(unsafe.Add(p0, o0))
		b := *(*float64)(unsafe.Add(p1, o1))
		*(*float64)(unsafe.Add(pd, od)) = a * b
		o0 += ssrc0
		o1 += ssrc1
		od += sdst
	}
}

func DOUBLE_divide(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	len_ := dimensions[0]
	src0, src1, dst := args[0], args[1], args[2]
	ssrc0, ssrc1, sdst := steps[0], steps[1], steps[2]
	// reduce
	if ssrc0 == 0 && ssrc0 == sdst && sameptr(src0, dst) {
		acc := *(*float64)(src0.raw())
		p1 := src1.raw()
		var o1 npy_intp
		if ssrc1 == 8 {
			for ; len_ > 0; len_-- {
				acc /= *(*float64)(unsafe.Add(p1, o1))
				o1 += 8
			}
		} else {
			for ; len_ > 0; len_-- {
				acc /= *(*float64)(unsafe.Add(p1, o1))
				o1 += ssrc1
			}
		}
		*(*float64)(src0.raw()) = acc
		return
	}
	// loop_scalar:
	p0, p1, pd := src0.raw(), src1.raw(), dst.raw()
	var o0, o1, od npy_intp
	for ; len_ > 0; len_-- {
		a := *(*float64)(unsafe.Add(p0, o0))
		b := *(*float64)(unsafe.Add(p1, o1))
		*(*float64)(unsafe.Add(pd, od)) = a / b
		o0 += ssrc0
		o1 += ssrc1
		od += sdst
	}
}
