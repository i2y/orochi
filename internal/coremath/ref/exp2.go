package ref

import (
	"math"
	"math/big"
)

// Exp2 returns 2**x rounded correctly.
func Exp2(x float64) float64 {
	switch {
	case math.IsNaN(x):
		return x
	case math.IsInf(x, 1):
		return x
	case math.IsInf(x, -1):
		return 0
	case x == 0:
		return 1
	case x >= 1024:
		return math.Inf(1)
	case x < -1076:
		return 0
	}
	return round(func(prec uint) (*big.Float, bool) {
		if x == math.Trunc(x) {
			// 2**x for an integer x is exact (a subnormal power of 2 too), and the
			// only exact case: for any other x, 2**x is transcendental (Gelfond-
			// Schneider), so it is never a float64 nor a midpoint between two.
			return new(big.Float).SetMantExp(one, int(x)), true
		}
		return exp2Big(x, prec), false
	})
}

// exp2Big returns 2**x for a finite x with |x| < 2^11 to prec bits:
// exp(x log(2)), with the product at more than prec + 64 bits, so that its
// absolute error, which is the relative error of the exponential, is below
// 2^-(prec + 64).
func exp2Big(x float64, prec uint) *big.Float {
	wp := prec + 64
	y := new(big.Float).SetPrec(wp+32).Mul(new(big.Float).SetFloat64(x), ln2(wp+32))
	return expBigF(y, prec)
}

// Exp2Big returns 2**x for a finite x with |x| < 2^11 to prec bits, for the
// tests that need the exact value, such as those of the flags.
func Exp2Big(x float64, prec uint) *big.Float { return exp2Big(x, prec) }
