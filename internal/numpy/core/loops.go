// Translates, of NumPy 2.5.5, the parts of numpy/_core/src/umath/loops.c.src,
// loops.h.src, loops_utils.h.src and fast_loop_macros.h that the legacy inner
// loops of bool, long (int64) and double (float64) in loops_arithm_fp.go,
// loops_autovec.go, loops_logical.go and loops_comparison.go use: the loop
// macros (IS_BINARY_REDUCE, IS_BINARY_CONT, ... and abs_ptrdiff),
// nomemoverlap and is_mem_overlap, and DOUBLE_pairwise_sum.
//
// orochi: how this differs from NumPy:
//   - The loops' macros (BINARY_LOOP, BINARY_LOOP_FAST, BINARY_REDUCE_LOOP_FAST,
//     ...) are written out in each loop, as the expanded C reads; the
//     predicates (IS_BINARY_REDUCE and the others) are functions of args and
//     steps, since a Go function cannot see its caller's variables.
//   - A loop takes each operand's address once (dataptr.raw) and reaches the
//     elements by a byte offset that it advances, never by a pointer: C
//     advances its pointers one step past the last element, and Go forbids a
//     pointer outside the allocation (internal/numpy/DESIGN.md, "Array
//     memory").
//   - The template's repeat blocks are written out for the types translated so
//     far: DOUBLE_pairwise_sum only.
//   - NPY_PREFETCH disappears: Go has no prefetch instruction for user code,
//     and the hint does not change any result.

package core

import (
	"math"
	"unsafe"
)

/*
 * largest simd vector size in bytes numpy supports
 * it is currently an extremely large value as it is only used for memory
 * overlap checks
 */
// orochi: NPY_SIMD is 0 in the baseline build (-Ddisable-optimization=true).
const AUTOVEC_OVERLAP_SIZE = 1024

// abs_ptrdiff is fast_loop_macros.h's abs_ptrdiff.
func abs_ptrdiff(a, b dataptr) npy_uintp {
	pa, pb := a.addr(), b.addr()
	if pa > pb {
		return npy_uintp(pa - pb)
	}
	return npy_uintp(pb - pa)
}

// sameptr is C's `a == b` of two char *.
func sameptr(a, b dataptr) bool { return a.buf == b.buf && a.off == b.off }

/*
 * Make sure dimensions is non-zero with an assert, to allow subsequent code
 * to ignore problems of accessing invalid memory
 */
func IS_BINARY_REDUCE(args []dataptr, dimensions, steps []npy_intp) bool {
	return sameptr(args[0], args[2]) &&
		(steps[0] == steps[2]) &&
		(steps[0] == 0)
}

/* input contiguous (for binary reduces only) */
func IS_BINARY_REDUCE_INPUT_CONT(steps []npy_intp, sizeof_tin npy_intp) bool {
	return steps[1] == sizeof_tin
}

/* binary loop input and output contiguous */
func IS_BINARY_CONT(steps []npy_intp, sizeof_tin, sizeof_tout npy_intp) bool {
	return steps[0] == sizeof_tin &&
		steps[1] == sizeof_tin &&
		steps[2] == sizeof_tout
}

/* binary loop input and output contiguous with first scalar */
func IS_BINARY_CONT_S1(steps []npy_intp, sizeof_tin, sizeof_tout npy_intp) bool {
	return steps[0] == 0 &&
		steps[1] == sizeof_tin &&
		steps[2] == sizeof_tout
}

/* binary loop input and output contiguous with second scalar */
func IS_BINARY_CONT_S2(steps []npy_intp, sizeof_tin, sizeof_tout npy_intp) bool {
	return steps[0] == sizeof_tin &&
		steps[1] == 0 &&
		steps[2] == sizeof_tout
}

/*
 * nomemoverlap - returns false if two strided arrays have an overlapping
 * region in memory.
 */
func nomemoverlap(ip dataptr, ip_step npy_intp, op dataptr, op_step npy_intp, len_ npy_intp) bool {
	// Calculate inclusive ranges for offsets of items in arrays.
	// The end pointer points to address of the last item.
	ip_offset := ip_step * (len_ - 1)
	op_offset := op_step * (len_ - 1)
	// orochi: the addresses are integers (dataptr.addr), never pointers.
	var ip_start, ip_end, op_start, op_end uintptr
	if ip_step < 0 {
		ip_start = ip.addr() + uintptr(ip_offset)
		ip_end = ip.addr()
	} else {
		ip_start = ip.addr()
		ip_end = ip.addr() + uintptr(ip_offset)
	}
	if op_step < 0 {
		op_start = op.addr() + uintptr(op_offset)
		op_end = op.addr()
	} else {
		op_start = op.addr()
		op_end = op.addr() + uintptr(op_offset)
	}
	return (ip_start == op_start && op_end == ip_end) ||
		(ip_start > op_end) || (op_start > ip_end)
}

// returns true if two strided arrays have an overlapping region in memory
// same as `nomemoverlap()` but requires array length and step sizes
func is_mem_overlap(src dataptr, src_step npy_intp, dst dataptr, dst_step npy_intp, len_ npy_intp) bool {
	return !(nomemoverlap(src, src_step, dst, dst_step, len_))
}

/*
 * cutoff blocksize for pairwise summation
 * decreasing it decreases errors slightly as more pairs are summed but
 * also lowers performance, as the inner loop is unrolled eight times it is
 * effectively 16
 */
const PW_BLOCKSIZE = 128

/*
 * Pairwise summation, rounding error O(lg n) instead of O(n).
 * The recursion depth is O(lg n) as well.
 * when updating also update similar complex floats summation
 */
// orochi: a is the address of the first element (C's char *a), which the
// caller takes from a dataptr; the eight accumulators r[0..7] are the
// variables r0..r7, so that they stay in registers.
func DOUBLE_pairwise_sum(a unsafe.Pointer, n npy_intp, stride npy_intp) float64 {
	if n < 8 {
		var i npy_intp
		/*
		 * Start with -0 to preserve -0 values.  The reason is that summing
		 * only -0 should return -0, but `0 + -0 == 0` while `-0 + -0 == -0`.
		 */
		res := math.Copysign(0, -1)

		for i = 0; i < n; i++ {
			res += *(*float64)(unsafe.Add(a, i*stride))
		}
		return res
	} else if n <= PW_BLOCKSIZE {
		var i npy_intp
		var res float64

		/*
		 * sum a block with 8 accumulators
		 * 8 times unroll reduces blocksize to 16 and allows vectorization with
		 * avx without changing summation ordering
		 */
		r0 := *(*float64)(unsafe.Add(a, 0*stride))
		r1 := *(*float64)(unsafe.Add(a, 1*stride))
		r2 := *(*float64)(unsafe.Add(a, 2*stride))
		r3 := *(*float64)(unsafe.Add(a, 3*stride))
		r4 := *(*float64)(unsafe.Add(a, 4*stride))
		r5 := *(*float64)(unsafe.Add(a, 5*stride))
		r6 := *(*float64)(unsafe.Add(a, 6*stride))
		r7 := *(*float64)(unsafe.Add(a, 7*stride))

		for i = 8; i < n-(n%8); i += 8 {
			/* small blocksizes seems to mess with hardware prefetch */
			p := unsafe.Add(a, i*stride)
			r0 += *(*float64)(p)
			r1 += *(*float64)(unsafe.Add(p, 1*stride))
			r2 += *(*float64)(unsafe.Add(p, 2*stride))
			r3 += *(*float64)(unsafe.Add(p, 3*stride))
			r4 += *(*float64)(unsafe.Add(p, 4*stride))
			r5 += *(*float64)(unsafe.Add(p, 5*stride))
			r6 += *(*float64)(unsafe.Add(p, 6*stride))
			r7 += *(*float64)(unsafe.Add(p, 7*stride))
		}

		/* accumulate now to avoid stack spills for single peel loop */
		res = ((r0 + r1) + (r2 + r3)) +
			((r4 + r5) + (r6 + r7))

		/* do non multiple of 8 rest */
		for ; i < n; i++ {
			res += *(*float64)(unsafe.Add(a, i*stride))
		}
		return res
	} else {
		/* divide by two but avoid non-multiples of unroll factor */
		n2 := n / 2

		n2 -= n2 % 8
		return DOUBLE_pairwise_sum(a, n2, stride) +
			DOUBLE_pairwise_sum(unsafe.Add(a, n2*stride), n-n2, stride)
	}
}
