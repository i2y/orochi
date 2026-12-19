package ref

import (
	"math"
	"math/big"
)

// Powf returns x**y rounded correctly to a float32, with the special cases of
// Pow (C99 Annex F, F.10.4.4), which powf.c defines as pow.c does: a signaling
// NaN gives a NaN, pow(sNaN, 0) and pow(1, sNaN) included, and a quiet NaN
// gives 1 for pow(x, +-0) and pow(+1, y).
//
// The NaNs are told apart on the float32 bits, as converting a signaling NaN
// to float64 may quiet it. Every other float32 converts exactly, and the
// special cases are those of Pow. Otherwise the result is (-1)^y |x|^y, with
// |x|^y from powApprox.
func Powf(x, y float32) float32 {
	switch {
	case x != x:
		if y == 0 && !isSignaling32(x) {
			return 1
		}
		return float32(math.NaN())
	case y != y:
		if x == 1 && !isSignaling32(y) {
			return 1
		}
		return float32(math.NaN())
	}
	xd, yd := float64(x), float64(y)
	if y == 0 || x == 1 || x == 0 || math.IsInf(xd, 0) || math.IsInf(yd, 0) || x < 0 && !isInt(yd) {
		return float32(Pow(xd, yd)) // 0, 1, an infinity or a NaN: exact
	}
	r := powPos32(math.Abs(xd), yd)
	if x < 0 && isOddInt(yd) {
		r = -r // rounding to nearest is symmetric
	}
	return r
}

// powPos32 returns x**y rounded correctly to a float32, for a float32 x > 0,
// x != 1, and a finite float32 y != 0.
//
// The results past the range of float32 come from the estimate
// t = y log2(x) of PowLog2, whose relative error is below 2^-50. For t > 129,
// x^y > 2^128.99 rounds to +inf, as it exceeds 2^128 (1 - 2^-25), the
// midpoint between the largest float32 and 2^128. For t < -151, x^y < 2^-150.99
// is below half the smallest subnormal 2^-149 and rounds to 0. In between,
// |y log2(x)| < 152, within the range of powApprox.
//
// The exact cases and midpoints: a float32 result has at most 24 significant
// bits, and a midpoint between two float32s at most 25 (an odd multiple of
// 2^-150 below 2^-126, and a 25-bit value above, up to 2^128 (1 - 2^-25)).
// powApprox returns the exact value of every result of at most 54 significant
// bits (powExact, whose argument holds for any float64 x and y, so for these
// float32s), which includes all of them. Any other result is neither a float32
// nor a midpoint, so that Ziv's strategy stops on it.
func powPos32(x, y float64) float32 {
	t := PowLog2(x, y)
	switch {
	case t > 129:
		return float32(math.Inf(1))
	case t < -151:
		return 0
	}
	return round32(func(prec uint) (*big.Float, bool) { return powApprox(x, y, prec) })
}

// isSignaling32 reports whether the float32 NaN x is a signaling NaN: its
// quiet bit, the most significant bit of the significand, is 0.
func isSignaling32(x float32) bool {
	return x != x && math.Float32bits(x)&(1<<22) == 0
}
