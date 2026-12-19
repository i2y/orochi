package ref

import (
	"math"
	"math/big"
)

// erfRoundsToOne is the magnitude from which erf rounds to +-1, erfc rounds
// to 0 (for positive x) or to 2 (for negative x), whatever the tie rule:
// erfc(6) = 2.15e-17 < 2^-54, the half gap below 1, and also below 2^-53, the
// half gap below 2.
const erfRoundsToOne = 6

// Erf returns the error function of x rounded correctly.
//
// Only +-0 is exact. For x != 0 finite, erf(x) is not known to be a float or a
// midpoint between two floats, and no binary64 x makes it one (CORE-MATH's
// exhaustive search of the hard cases finds none, and round panics rather than
// answer wrongly if one were found); proving it would need the
// transcendence of erf(x) for algebraic x, which is not available. For
// |x| >= 6 the result is +-1 and certainly not exact: 0 < 1 - |erf(x)| =
// erfc(|x|) <= erfc(6) < 2^-55, so erf(x) is strictly between 1 - 2^-54, the
// midpoint under 1, and 1: it is not a float or a midpoint, and it rounds to
// 1.
func Erf(x float64) float64 {
	switch {
	case math.IsNaN(x), x == 0:
		return x // erf(+-0) = +-0, exactly
	case math.Abs(x) >= erfRoundsToOne:
		return math.Copysign(1, x) // also +-Inf
	}
	xb := new(big.Float).SetFloat64(math.Abs(x))
	r := round(func(prec uint) (*big.Float, bool) { return erfBig(xb, prec), false })
	return math.Copysign(r, x)
}

// ErfBig returns erf(x) for a finite x with 0 < |x| <= 6.5 to prec bits, for the
// tests that need the exact value, such as those of the flags (erf is odd).
func ErfBig(x float64, prec uint) *big.Float {
	r := erfBig(new(big.Float).SetFloat64(math.Abs(x)), prec)
	if x < 0 {
		r.Neg(r)
	}
	return r
}

// erfBig returns erf(x) for a finite x > 0 with a relative error below
// 2^-prec, the series with positive terms
//
//	erf(x) = 2/sqrt(pi) e^(-x^2) sum_{n>=0} 2^n x^(2n+1) / (1*3*5*...*(2n+1)).
//
// The terms and the sum are positive, so each operation has a relative error of
// 2^-wp at most, and so have e^(-x^2) (expBigF) and sqrt(pi) (piBig); the sum
// of n terms has a relative error below n 2^-wp, and n is at most a few
// thousand for x <= 30 (the terms decrease once n > x^2), which the 64 guard
// bits cover. There is no cancellation, but for erfc, whose caller asks for
// more precision (erfcBig).
func erfBig(x *big.Float, prec uint) *big.Float {
	wp := prec + 64
	x2 := new(big.Float).SetPrec(max(wp, 2*x.Prec())).Mul(x, x) // exact
	e := expBigF(new(big.Float).Neg(x2), wp)
	t2 := new(big.Float).SetPrec(wp).Mul(x2, newFloat(wp, 2)) // 2 x^2
	term := new(big.Float).SetPrec(wp).Set(x)
	sum := new(big.Float).SetPrec(wp).Set(x)
	for n := int64(1); ; n++ {
		term.Mul(term, t2)
		term.Quo(term, newFloat(wp, 2*n+1))
		sum.Add(sum, term)
		if term.MantExp(nil)-sum.MantExp(nil) < -int(wp) {
			break
		}
	}
	sqrtPi := new(big.Float).SetPrec(wp).Sqrt(piBig(wp))
	sum.Mul(sum, e)
	sum.Mul(sum, newFloat(wp, 2))
	return sum.Quo(sum, sqrtPi)
}
