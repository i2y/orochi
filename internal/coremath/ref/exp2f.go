package ref

import (
	"math"
	"math/big"
)

// exp2fInteger returns 2**n exactly, for use when x is an integer in the
// range where big.Float's exponent represents it.
func exp2fInteger(n int64, prec uint) *big.Float {
	return new(big.Float).SetPrec(prec).SetMantExp(newFloat(prec, 1), int(n))
}

// exp2fBig returns 2**x to prec bits.
func exp2fBig(x float32, prec uint) *big.Float {
	xf := float64(x)
	if math.Trunc(xf) == xf {
		return exp2fInteger(int64(xf), prec)
	}
	wp := prec + 64
	xl := new(big.Float).SetPrec(wp+32).Mul(new(big.Float).SetPrec(wp+32).SetFloat64(xf), ln2(wp+32))
	return expBigF(xl, prec)
}

// Exp2f returns 2**x rounded correctly to float32.
func Exp2f(x float32) float32 {
	switch {
	case math.IsNaN(float64(x)):
		return x
	case math.IsInf(float64(x), 1):
		return x
	case math.IsInf(float64(x), -1):
		return 0
	case x > 130:
		return float32(math.Inf(1))
	case x < -160:
		return 0
	}
	// Every finite float32 is rational. For an integer x, 2**x is exact;
	// it may still round to zero or infinity outside the range. For a
	// non-integer rational x = p/q, 2**x is the q-th root of a power of 2,
	// hence irrational: it is neither a rational float32 nor a rational
	// midpoint between two float32s.
	return round32(func(prec uint) (*big.Float, bool) {
		xf := float64(x)
		return exp2fBig(x, prec), math.Trunc(xf) == xf
	})
}

// Exp2fBig returns 2**x for a finite x whose exponent is in big.Float's
// range, to prec bits, for the tests that need the exact value, such as
// those of the flags.
func Exp2fBig(x float32, prec uint) *big.Float { return exp2fBig(x, prec) }
