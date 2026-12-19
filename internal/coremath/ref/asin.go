package ref

import (
	"math"
	"math/big"
)

// Asin returns the arcsine of x rounded correctly.
//
// For |x| < 1, asin(x) = atan(x / sqrt((1 - x)(1 + x))), where 1 - x and 1 + x
// are exact in 1200 bits (x has at most 1075 bits below 1) and so is their
// product in 2400, so that the only roundings are those of the square root,
// the quotient and atan, each to the working precision, with no cancellation
// (the argument of atan is as large as 2^26 near 1, where atan is pi/2 - 1/q
// and its relative error is that of pi/2).
//
// Only +-0 is exact: for any other x, asin(x) is transcendental (as atan(x) in
// Atan) and so is not a float or a midpoint between floats; asin(+-1) = +-pi/2
// is rounded.
func Asin(x float64) float64 {
	switch {
	case math.IsNaN(x), x == 0:
		return x // asin(+-0) = +-0, exactly
	case math.IsInf(x, 0), math.Abs(x) > 1:
		return math.NaN() // invalid
	case math.Abs(x) == 1:
		return math.Copysign(piMul(1, -1), x)
	}
	xb := new(big.Float).SetFloat64(x)
	return round(func(prec uint) (*big.Float, bool) { return asinBig(xb, prec), false })
}

// asinBig returns asin(x) for |x| < 1 and x != 0.
func asinBig(x *big.Float, prec uint) *big.Float {
	wp := prec + 16
	om := new(big.Float).SetPrec(1200).Sub(one, x) // exact
	op := new(big.Float).SetPrec(1200).Add(one, x) // exact
	p := new(big.Float).SetPrec(2400).Mul(om, op)  // exact
	s := new(big.Float).SetPrec(wp).Sqrt(p)
	q := new(big.Float).SetPrec(wp).Quo(x, s)
	return atanBig(q, wp)
}

// AsinBig returns asin(x) for a finite x with 0 < |x| < 1 to prec bits, for the
// tests that need the exact value, such as those of the flags.
func AsinBig(x float64, prec uint) *big.Float {
	return asinBig(new(big.Float).SetFloat64(x), prec)
}
