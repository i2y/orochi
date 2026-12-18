// Translates numpy/_core/src/common/npy_extint128.h of NumPy 2.5.5: 64-bit
// arithmetic with overflow checks and the 128-bit integers that the memory
// overlap solver (mem_overlap.go) uses.
//
// orochi: C's safe_add, safe_sub and safe_mul use the compilers'
// __builtin_*_overflow, which return the wrapped result and flag the
// overflow; the Go functions do the same with wrapping arithmetic.

package core

import "math/bits"

type npy_extint128_t struct {
	sign   int8
	lo, hi uint64
}

/* Integer addition with overflow checking */
func safe_add(a, b int64, overflow_flag *bool) int64 {
	result := a + b
	if (a >= 0) == (b >= 0) && (result >= 0) != (a >= 0) {
		*overflow_flag = true
	}
	return result
}

/* Integer subtraction with overflow checking */
func safe_sub(a, b int64, overflow_flag *bool) int64 {
	result := a - b
	if (a >= 0) != (b >= 0) && (result >= 0) != (a >= 0) {
		*overflow_flag = true
	}
	return result
}

/* Integer multiplication with overflow checking */
func safe_mul(a, b int64, overflow_flag *bool) int64 {
	hi, lo := bits.Mul64(uint64(a), uint64(b))
	// The signed 128-bit product is (hi, lo) corrected for the signs.
	if a < 0 {
		hi -= uint64(b)
	}
	if b < 0 {
		hi -= uint64(a)
	}
	result := int64(lo)
	if (result < 0 && hi != ^uint64(0)) || (result >= 0 && hi != 0) {
		*overflow_flag = true
	}
	return result
}

/* Long integer init */
func to_128(x int64) npy_extint128_t {
	var result npy_extint128_t
	if x >= 0 {
		result.sign = 1
		result.lo = uint64(x)
	} else {
		result.sign = -1
		result.lo = uint64(-(x + 1)) + 1
	}
	result.hi = 0
	return result
}

func to_64(x npy_extint128_t, overflow *bool) int64 {
	if x.hi != 0 ||
		(x.sign > 0 && x.lo > uint64(1<<63-1)) ||
		(x.sign < 0 && x.lo != 0 && x.lo-1 > uint64(1<<63-1)) {
		*overflow = true
	}
	return int64(x.lo) * int64(x.sign)
}

/* Long integer multiply */
func mul_64_64(a, b int64) npy_extint128_t {
	var z npy_extint128_t
	x := to_128(a)
	y := to_128(b)

	x1 := x.lo & 0xffffffff
	x2 := x.lo >> 32
	y1 := y.lo & 0xffffffff
	y2 := y.lo >> 32

	r1 := x1 * y2
	r2 := x2 * y1

	z.sign = x.sign * y.sign
	z.hi = x2*y2 + (r1 >> 32) + (r2 >> 32)
	z.lo = x1 * y1

	/* Add with carry */
	prev := z.lo
	z.lo += r1 << 32
	if z.lo < prev {
		z.hi++
	}

	prev = z.lo
	z.lo += r2 << 32
	if z.lo < prev {
		z.hi++
	}

	return z
}

/* Long integer add */
func add_128(x, y npy_extint128_t, overflow *bool) npy_extint128_t {
	var z npy_extint128_t

	if x.sign == y.sign {
		z.sign = x.sign
		z.hi = x.hi + y.hi
		if z.hi < x.hi {
			*overflow = true
		}
		z.lo = x.lo + y.lo
		if z.lo < x.lo {
			if z.hi == ^uint64(0) {
				*overflow = true
			}
			z.hi++
		}
	} else if x.hi > y.hi || (x.hi == y.hi && x.lo >= y.lo) {
		z.sign = x.sign
		z.hi = x.hi - y.hi
		z.lo = x.lo
		z.lo -= y.lo
		if z.lo > x.lo {
			z.hi--
		}
	} else {
		z.sign = y.sign
		z.hi = y.hi - x.hi
		z.lo = y.lo
		z.lo -= x.lo
		if z.lo > y.lo {
			z.hi--
		}
	}

	return z
}

/* Long integer negation */
func neg_128(x npy_extint128_t) npy_extint128_t {
	z := x
	z.sign *= -1
	return z
}

func sub_128(x, y npy_extint128_t, overflow *bool) npy_extint128_t {
	return add_128(x, neg_128(y), overflow)
}

func shl_128(v npy_extint128_t) npy_extint128_t {
	z := v
	z.hi <<= 1
	z.hi |= (z.lo & (uint64(1) << 63)) >> 63
	z.lo <<= 1
	return z
}

func shr_128(v npy_extint128_t) npy_extint128_t {
	z := v
	z.lo >>= 1
	z.lo |= (z.hi & 0x1) << 63
	z.hi >>= 1
	return z
}

func gt_128(a, b npy_extint128_t) bool {
	if a.sign > 0 && b.sign > 0 {
		return (a.hi > b.hi) || (a.hi == b.hi && a.lo > b.lo)
	} else if a.sign < 0 && b.sign < 0 {
		return (a.hi < b.hi) || (a.hi == b.hi && a.lo < b.lo)
	} else if a.sign > 0 && b.sign < 0 {
		return a.hi != 0 || a.lo != 0 || b.hi != 0 || b.lo != 0
	}
	return false
}

/* Long integer divide */
func divmod_128_64(x npy_extint128_t, b int64, mod *int64) npy_extint128_t {
	var remainder, pointer, result, divisor npy_extint128_t
	overflow := false

	if b <= 1 || x.hi == 0 {
		result.sign = x.sign
		result.lo = x.lo / uint64(b)
		result.hi = x.hi / uint64(b)
		*mod = int64(x.sign) * int64(x.lo%uint64(b))
		return result
	}

	/* Long division, not the most efficient choice */
	remainder = x
	remainder.sign = 1

	divisor.sign = 1
	divisor.hi = 0
	divisor.lo = uint64(b)

	result.sign = 1
	result.lo = 0
	result.hi = 0

	pointer.sign = 1
	pointer.lo = 1
	pointer.hi = 0

	for divisor.hi&(uint64(1)<<63) == 0 &&
		gt_128(remainder, divisor) {
		divisor = shl_128(divisor)
		pointer = shl_128(pointer)
	}

	for pointer.lo != 0 || pointer.hi != 0 {
		if !gt_128(divisor, remainder) {
			remainder = sub_128(remainder, divisor, &overflow)
			result = add_128(result, pointer, &overflow)
		}
		divisor = shr_128(divisor)
		pointer = shr_128(pointer)
	}

	/* Fix signs and return; cannot overflow */
	result.sign = x.sign
	*mod = int64(x.sign) * int64(remainder.lo)

	return result
}

/* Divide and round down (positive divisor; no overflows) */
func floordiv_128_64(a npy_extint128_t, b int64) npy_extint128_t {
	var remainder int64
	overflow := false
	result := divmod_128_64(a, b, &remainder)
	if a.sign < 0 && remainder != 0 {
		result = sub_128(result, to_128(1), &overflow)
	}
	return result
}

/* Divide and round up (positive divisor; no overflows) */
func ceildiv_128_64(a npy_extint128_t, b int64) npy_extint128_t {
	var remainder int64
	overflow := false
	result := divmod_128_64(a, b, &remainder)
	if a.sign > 0 && remainder != 0 {
		result = add_128(result, to_128(1), &overflow)
	}
	return result
}
