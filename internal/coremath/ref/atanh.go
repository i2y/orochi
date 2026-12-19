package ref

import (
	"math"
	"math/big"
)

// Atanh returns the inverse hyperbolic tangent of x, rounded correctly. The
// special cases are those of C99 Annex F: atanh(+-0) = +-0, atanh(+-1) = +-Inf
// (divide-by-zero), and atanh(x) is NaN (invalid) for |x| > 1, including +-Inf.
//
// The result is exact only for x = +-0: for any other x with |x| < 1, (1 +
// x) / (1 - x) is a positive rational other than 1, and atanh(x) is half its
// logarithm, which is transcendental (Hermite-Lindemann), so it is neither a
// float64 nor a midpoint between two. A subnormal x gives an inexact subnormal
// result, x + x^3/3 ..., which round rounds as a subnormal.
func Atanh(x float64) float64 {
	switch {
	case math.IsNaN(x), x == 0:
		return x
	case math.Abs(x) > 1:
		return math.NaN()
	case math.Abs(x) == 1:
		return math.Inf(int(x))
	}
	return round(func(prec uint) (*big.Float, bool) { return atanhBig(x, prec), false })
}

// AtanhBig returns atanh(x) for an x with 0 < |x| < 1 to prec bits, for the
// tests that need the exact value.
func AtanhBig(x float64, prec uint) *big.Float { return atanhBig(x, prec) }

// atanhBig returns atanh(x) with a relative error below 2^-prec, also for tiny
// x: atanh(x) = sign(x) log1p(2|x| / (1 - |x|)) / 2. The subtraction 1 - |x|
// is exact when |x| is not tiny (and a relative error of 2^-wp otherwise, with
// no cancellation).
func atanhBig(x float64, prec uint) *big.Float {
	wp := prec + 96
	ax := new(big.Float).SetPrec(wp).SetFloat64(math.Abs(x))
	d := new(big.Float).SetPrec(wp).Sub(one, ax)
	y := new(big.Float).SetPrec(wp).Quo(ax, d)
	y.SetMantExp(y, 1)
	r := log1pBigF(y, prec+32)
	r.SetMantExp(r, -1)
	if x < 0 {
		r.Neg(r)
	}
	return r
}
