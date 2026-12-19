package ref

import (
	"math"
	"math/big"
)

// Expm1 returns e**x - 1 rounded correctly.
func Expm1(x float64) float64 {
	switch {
	case math.IsNaN(x):
		return x
	case math.IsInf(x, 1):
		return x
	case math.IsInf(x, -1):
		return -1
	case x == 0:
		return x // +-0 exactly
	case x > 710:
		return math.Inf(1)
	case x < -60:
		// e**x < 2^-86: -1 + e**x is within a quarter of an ulp of -1.
		return -1
	}
	// For x != 0 the value is transcendental (Lindemann-Weierstrass), so it is
	// never a float64 nor a midpoint between two: round never needs exact.
	return round(func(prec uint) (*big.Float, bool) { return expm1Big(x, prec), false })
}

// expm1Big returns e**x - 1 for a finite x != 0 with |x| < 2^12 to prec bits.
// For |x| < 1 it sums the Taylor series x + x^2/2 + x^3/6 + ..., without its
// 1, so that nothing cancels near 0 (the terms of a negative x alternate, but
// their sum is at least a third of the sum of their magnitudes). Otherwise it
// subtracts 1 from e**x, which is at most e/(e-1) < 1.6 times the magnitude of
// the result, losing less than a bit; the 64 guard bits cover both.
func expm1Big(x float64, prec uint) *big.Float {
	wp := prec + 64
	xb := new(big.Float).SetFloat64(x)
	if math.Abs(x) >= 1 {
		e := expBigF(xb, wp)
		return new(big.Float).SetPrec(wp).Sub(e, one)
	}
	xp := new(big.Float).SetPrec(wp).Set(xb)
	sum := new(big.Float).SetPrec(wp).Set(xp)
	term := new(big.Float).SetPrec(wp).Set(xp)
	for n := int64(2); ; n++ {
		term.Mul(term, xp)
		term.Quo(term, newFloat(wp, n))
		sum.Add(sum, term)
		if term.Sign() == 0 || term.MantExp(nil)-sum.MantExp(nil) < -int(wp) {
			break
		}
	}
	return sum
}

// Expm1Big returns e**x - 1 for a finite x != 0 with |x| < 2^12 to prec bits,
// for the tests that need the exact value, such as those of the flags.
func Expm1Big(x float64, prec uint) *big.Float { return expm1Big(x, prec) }
