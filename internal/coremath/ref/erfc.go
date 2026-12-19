package ref

import (
	"math"
	"math/big"
)

// Erfc returns the complementary error function of x rounded correctly.
//
// Only erfc(+-0) = 1 is exact (and erfc(+Inf) = 0, erfc(-Inf) = 2): for any
// other finite x, erfc(x) = 1 - erf(x) is not known to be a float or a
// midpoint between two floats, and no binary64 x makes it one (as for Erf:
// CORE-MATH's exhaustive search finds none, and round panics rather than
// answer wrongly). The results that round to 2 (x <= -6) or to 0 (x > 28) are
// not exact either: 0 < 2 - erfc(x) = erfc(-x) < 2^-55 for x <= -6, below 2^-53,
// the half gap under 2, so erfc(x) is between 2 - 2^-53 and 2 and not a
// midpoint; and 0 < erfc(x) < 2^-1130 for x > 28, below half the smallest
// subnormal.
//
// For x < 0, erfc(x) = 1 + erf(-x): the terms are positive and nothing
// cancels. For x > 0, erfc(x) = 1 - erf(x) cancels: erfc(x) is about
// e^(-x^2)/(x sqrt(pi)), so erf(x) is computed with prec + 64 + ceil(x^2
// log2(e)) + 32 bits, which makes its absolute error (at most 2^-P times
// erf(x) < 1) smaller than 2^-prec times erfc(x). (The lower bound erfc(x) >
// 2 e^(-x^2) / (sqrt(pi) (x + sqrt(x^2 + 2))), formula 7.1.13 of Abramowitz and
// Stegun, is larger than e^(-x^2) / (2x + 2), whose logarithm is above
// -x^2 log2(e) - 6 for x <= 28, so the 32 spare bits cover it.) The cost is
// the series with x^2 log2(e) more bits, a few thousand terms of about 2000
// bits for x near 28. It is preferred to a continued fraction for large x
// because its error bound above is simple and it is the code of erf.
func Erfc(x float64) float64 {
	switch {
	case math.IsNaN(x):
		return x
	case x == 0:
		return 1 // exactly
	case x >= 28: // also +Inf
		return 0
	case x <= -erfRoundsToOne: // also -Inf
		return 2
	}
	xb := new(big.Float).SetFloat64(x)
	return round(func(prec uint) (*big.Float, bool) { return erfcBig(xb, prec), false })
}

// ErfcBig returns erfc(x) for a finite x with -6.5 <= x <= 30 and x != 0 to prec
// bits, for the tests that need the exact value, such as those of the flags.
func ErfcBig(x float64, prec uint) *big.Float {
	return erfcBig(new(big.Float).SetFloat64(x), prec)
}

// erfcBig returns erfc(x) for -6.5 <= x <= 30 and x != 0.
func erfcBig(x *big.Float, prec uint) *big.Float {
	if x.Sign() < 0 {
		wp := prec + 8
		a := new(big.Float).Abs(x)
		r := erfBig(a, wp)
		return r.Add(r, one) // 1 + erf(|x|), exact up to the precision of r
	}
	xf, _ := x.Float64()
	p := prec + 64 + uint(math.Ceil(xf*xf*math.Log2E)) + 32
	r := erfBig(x, p)
	// 1 - erf(x) with the precision of erf(x) plus the bits that cancel
	d := new(big.Float).SetPrec(p+64).Sub(one, r)
	return d
}
