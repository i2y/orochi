package ref

import (
	"math"
	"math/big"
)

// hyperbolicMax is where sinh and cosh overflow for sure: both are about
// e^|x| / 2, which is 2^1024 at 710.4758...
const hyperbolicMax = 711

// Sinh returns the hyperbolic sine of x rounded correctly.
func Sinh(x float64) float64 {
	switch {
	case math.IsNaN(x) || math.IsInf(x, 0):
		return x
	case x == 0:
		// sinh(+-0) = +-0 is the only exact case: for any other rational x,
		// sinh(x) is transcendental (if it were algebraic, e^x would be a root of
		// a quadratic equation with algebraic coefficients, so algebraic, and by
		// the Lindemann-Weierstrass theorem x would be 0). So it is never a
		// float64 nor a midpoint between two floats: round never needs exact.
		return x
	case math.Abs(x) > hyperbolicMax:
		return math.Copysign(math.Inf(1), x)
	}
	return round(func(prec uint) (*big.Float, bool) { return sinhBig(x, prec), false })
}

// Cosh returns the hyperbolic cosine of x rounded correctly.
func Cosh(x float64) float64 {
	switch {
	case math.IsNaN(x):
		return x
	case math.IsInf(x, 0):
		return math.Inf(1)
	case x == 0:
		// cosh(+-0) = 1 is the only exact case, for the reason of sinh's: cosh(x) =
		// 1 would give e^x = 1, so x = 0, and a rational cosh(x) gives an algebraic
		// e^x, so x = 0 by Lindemann-Weierstrass.
		return 1
	case math.Abs(x) > hyperbolicMax:
		return math.Inf(1)
	}
	return round(func(prec uint) (*big.Float, bool) { return coshBig(x, prec), false })
}

// Tanh returns the hyperbolic tangent of x rounded correctly.
func Tanh(x float64) float64 {
	switch {
	case math.IsNaN(x):
		return x
	case math.IsInf(x, 0):
		return math.Copysign(1, x)
	case x == 0:
		// tanh(+-0) = +-0 is the only exact case: tanh(x) = (e^2x - 1) / (e^2x + 1),
		// so a rational tanh(x) = r gives e^2x = (1 + r) / (1 - r), algebraic, and
		// x = 0 by Lindemann-Weierstrass. Elsewhere it is neither a float64 nor a
		// midpoint, and it tends to +-1 without reaching it.
		return x
	case math.Abs(x) >= 22:
		// 1 - tanh(22) = 2 e^-44 / (1 + e^-44) < 2^-62: it rounds to 1, as the
		// midpoint below 1 is at 2^-54.
		return math.Copysign(1, x)
	}
	return round(func(prec uint) (*big.Float, bool) { return tanhBig(x, prec), false })
}

// sinhCoshSeries returns sinh(x) = x + x^3/3! + ... and cosh(x) = 1 + x^2/2! + ...
// for |x| < 1 to prec + 64 bits: the terms of both have the sign of x^n, so
// nothing cancels; the sums are relative to their own sizes, also near 0.
func sinhCoshSeries(x float64, prec uint) (sinh, cosh *big.Float) {
	wp := prec + 64
	xp := new(big.Float).SetPrec(wp).SetFloat64(x)
	x2 := new(big.Float).SetPrec(wp).Mul(xp, xp)
	sinh = new(big.Float).SetPrec(wp).Set(xp)
	cosh = newFloat(wp, 1)
	ts := new(big.Float).SetPrec(wp).Set(xp) // x^(2n+1) / (2n+1)!
	tc := newFloat(wp, 1)                    // x^(2n) / (2n)!
	for n := int64(1); ; n++ {
		tc.Mul(tc, x2)
		tc.Quo(tc, newFloat(wp, (2*n-1)*(2*n)))
		ts.Mul(ts, x2)
		ts.Quo(ts, newFloat(wp, (2*n)*(2*n+1)))
		sinh.Add(sinh, ts)
		cosh.Add(cosh, tc)
		if ts.Sign() == 0 || ts.MantExp(nil)-sinh.MantExp(nil) < -int(wp) && tc.MantExp(nil)-cosh.MantExp(nil) < -int(wp) {
			break
		}
	}
	return sinh, cosh
}

// expPair returns e^|x| and e^-|x| to wp bits, for a finite x with |x| < 2^11.
func expPair(x float64, wp uint) (e, inv *big.Float) {
	e = expBigF(new(big.Float).SetFloat64(math.Abs(x)), wp)
	inv = new(big.Float).SetPrec(wp).Quo(one, e)
	return e, inv
}

// sinhBig returns sinh(x) for a finite x != 0 to prec bits: the series for
// |x| < 1, and (e^|x| - e^-|x|) / 2 otherwise, where e^-|x| is at most e^-2
// of e^|x|, so the subtraction loses less than a bit; the 64 guard bits cover
// it.
func sinhBig(x float64, prec uint) *big.Float {
	var r *big.Float
	if math.Abs(x) < 1 {
		r, _ = sinhCoshSeries(x, prec)
		return r
	}
	wp := prec + 64
	e, inv := expPair(x, wp)
	r = new(big.Float).SetPrec(wp).Sub(e, inv)
	r.SetMantExp(r, -1)
	if x < 0 {
		r.Neg(r)
	}
	return r
}

// coshBig returns cosh(x) for a finite x != 0 to prec bits: (e^|x| + e^-|x|) / 2,
// a sum of positive numbers.
func coshBig(x float64, prec uint) *big.Float {
	wp := prec + 64
	if math.Abs(x) < 1 {
		_, c := sinhCoshSeries(x, prec)
		return c
	}
	e, inv := expPair(x, wp)
	r := new(big.Float).SetPrec(wp).Add(e, inv)
	return r.SetMantExp(r, -1)
}

// tanhBig returns tanh(x) for a finite x != 0 with |x| < 22 to prec bits:
// sinh(x) / cosh(x) from the series for |x| < 1, and (e^2|x| - 1) / (e^2|x| + 1)
// otherwise, whose numerator loses less than a bit to the subtraction.
func tanhBig(x float64, prec uint) *big.Float {
	wp := prec + 64
	if math.Abs(x) < 1 {
		s, c := sinhCoshSeries(x, prec)
		return s.Quo(s, c)
	}
	e := expBigF(new(big.Float).SetFloat64(2*math.Abs(x)), wp)
	num := new(big.Float).SetPrec(wp).Sub(e, one)
	den := new(big.Float).SetPrec(wp).Add(e, one)
	r := num.Quo(num, den)
	if x < 0 {
		r.Neg(r)
	}
	return r
}

// SinhBig, CoshBig and TanhBig return the functions for a finite x != 0 (and
// |x| < 711, or 22 for tanh) to prec bits, for the tests that need the exact
// value, such as those of the flags.
func SinhBig(x float64, prec uint) *big.Float { return sinhBig(x, prec) }
func CoshBig(x float64, prec uint) *big.Float { return coshBig(x, prec) }
func TanhBig(x float64, prec uint) *big.Float { return tanhBig(x, prec) }
