package ref

import (
	"math"
	"math/big"
)

// Acos returns the arccosine of x rounded correctly.
//
// For -1 < x <= 1, acos(x) = 2 atan(sqrt((1 - x) / (1 + x))): 1 - x and 1 + x
// are exact in 1200 bits, so the quotient has no cancellation even near 1,
// where acos(x) is small, and the argument of atan is 1 - x with a relative
// error of 2^-wp.
//
// Only acos(1) = +0 is exact: for any other x, acos(x) is transcendental (as
// atan(x) in Atan; acos(0) = pi/2 and acos(-1) = pi too) and so is not a float
// or a midpoint between floats.
func Acos(x float64) float64 {
	switch {
	case math.IsNaN(x):
		return x
	case math.IsInf(x, 0), math.Abs(x) > 1:
		return math.NaN() // invalid
	case x == 1:
		return 0 // exactly
	case x == -1:
		return piMul(1, 0)
	}
	xb := new(big.Float).SetFloat64(x)
	return round(func(prec uint) (*big.Float, bool) { return acosBig(xb, prec), false })
}

// acosBig returns acos(x) for -1 < x < 1.
func acosBig(x *big.Float, prec uint) *big.Float {
	wp := prec + 16
	om := new(big.Float).SetPrec(1200).Sub(one, x) // exact
	op := new(big.Float).SetPrec(1200).Add(one, x) // exact
	q := new(big.Float).SetPrec(wp).Quo(om, op)
	s := new(big.Float).SetPrec(wp).Sqrt(q)
	r := atanBig(s, wp)
	return r.SetMantExp(r, 1)
}

// AcosBig returns acos(x) for a finite x with |x| < 1 to prec bits, for the
// tests that need the exact value, such as those of the flags.
func AcosBig(x float64, prec uint) *big.Float {
	return acosBig(new(big.Float).SetFloat64(x), prec)
}
