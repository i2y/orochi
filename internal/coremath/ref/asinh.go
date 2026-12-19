package ref

import (
	"math"
	"math/big"
)

// Asinh returns the inverse hyperbolic sine of x, rounded correctly. The
// special cases are those of C99 Annex F: asinh(+-0) = +-0, asinh(+-Inf) =
// +-Inf.
//
// The result is exact only for x = +-0: for any other finite x, x + sqrt(x^2 +
// 1) is an algebraic number other than 1, and its logarithm asinh(|x|) is
// transcendental (Hermite-Lindemann: if log(a) were algebraic and nonzero, a
// = e^log(a) would be transcendental), so asinh(x) is neither a float64 nor a
// midpoint between two. A subnormal x gives an inexact subnormal result, x -
// x^3/6 ..., which round rounds as a subnormal.
func Asinh(x float64) float64 {
	switch {
	case math.IsNaN(x), math.IsInf(x, 0), x == 0:
		return x
	}
	return round(func(prec uint) (*big.Float, bool) { return asinhBig(x, prec), false })
}

// AsinhBig returns asinh(x) for a finite x other than 0 to prec bits, for the
// tests that need the exact value.
func AsinhBig(x float64, prec uint) *big.Float { return asinhBig(x, prec) }

// asinhBig returns asinh(x) with a relative error below 2^-prec, also for tiny
// x: asinh(x) = sign(x) log1p(y) with y = |x| + x^2 / (1 + sqrt(1 + x^2)), a sum
// of positive terms (no cancellation), and log1pBigF has no cancellation
// either.
func asinhBig(x float64, prec uint) *big.Float {
	wp := prec + 96
	ax := new(big.Float).SetPrec(wp).SetFloat64(math.Abs(x))
	x2 := new(big.Float).SetPrec(wp).Mul(ax, ax)
	d := new(big.Float).SetPrec(wp).Add(x2, one)
	d.Sqrt(d)
	d.Add(d, one)
	y := new(big.Float).SetPrec(wp).Quo(x2, d)
	y.Add(y, ax)
	r := log1pBigF(y, prec+32)
	if x < 0 {
		r.Neg(r)
	}
	return r
}
