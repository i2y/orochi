package coremath

import "math"

// Fmaf is C's fmaf (__builtin_fmaf of the C files): x*y + z with one rounding
// to float32, and the flags that the hardware's fused multiply-add raises (overflow, underflow and
// invalid). Go has no float32 fused multiply-add, and the float64 one gives a
// double rounding, so it does as follows: x*y is exact in float64 (48 bits),
// the sum is exact as a pair (s, e) of float64s (two-sum), s is made odd when
// e is not zero (rounding to odd), and then float32(s) rounds once, correctly,
// since float64 has more than two bits more than float32. The conversion
// raises the flags of the float32 result, as the instruction does: overflow, and
// underflow when the result is tiny and inexact.
//
// It is for finite x, y and z: an infinity or a NaN goes through the
// operations of float64, whose results are those of float32 (a NaN is NaN, an
// invalid operation is invalid).
func Fmaf(x, y, z float32) float32 {
	p := float64(float64(x) * float64(y)) // exact
	s := p + float64(z)
	if math.IsInf(s, 0) || math.IsNaN(s) {
		return float32(s)
	}
	bb := s - p
	e := (p - (s - bb)) + (float64(z) - bb) // s + e = p + z exactly
	if e != 0 {
		if b := math.Float64bits(s); b&1 == 0 {
			if (e > 0) == (s > 0) {
				b++ // away from zero
			} else {
				b-- // toward zero
			}
			s = math.Float64frombits(b)
		}
	}
	return float32(s)
}
