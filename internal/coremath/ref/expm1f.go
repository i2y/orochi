package ref

import (
	"math"
	"math/big"
)

// expm1fBig returns e**x - 1 to prec bits. Near 0 it sums the Taylor series
// of e**x - 1 without the series' 1, so cancellation never enters the
// computation. Outside that range the subtraction of 1 loses only a few bits,
// which the 64 bits of extra precision cover.
func expm1fBig(x float32, prec uint) *big.Float {
	wp := prec + 64
	xb := new(big.Float).SetPrec(wp).SetFloat64(float64(x))
	if math.Abs(float64(x)) < 0.25 {
		sum := new(big.Float).SetPrec(wp).Set(xb)
		term := new(big.Float).SetPrec(wp).Set(xb)
		for n := int64(2); ; n++ {
			term.Mul(term, xb)
			term.Quo(term, newFloat(wp, n))
			sum.Add(sum, term)
			if term.Sign() == 0 || term.MantExp(nil)-sum.MantExp(nil) < -int(wp) {
				break
			}
		}
		return sum
	}
	e := expBigF(xb, wp)
	return new(big.Float).SetPrec(wp).Sub(e, one)
}

// Expm1f returns e**x - 1 rounded correctly to float32.
func Expm1f(x float32) float32 {
	switch {
	case math.IsNaN(float64(x)):
		return x
	case math.IsInf(float64(x), 1):
		return x
	case math.IsInf(float64(x), -1):
		return -1
	case x > 89:
		return float32(math.Inf(1))
	case x < -30:
		return -1
	}
	// x = 0 is the only exact result. If e**x - 1 were a nonzero rational
	// number, a float32 or a midpoint being rational, e**x would be rational
	// too, while it is transcendental for the nonzero rational x by the
	// theorem of Lindemann and Weierstrass.
	return round32(func(prec uint) (*big.Float, bool) {
		if x == 0 {
			return new(big.Float).SetFloat64(float64(x)), true // +-0
		}
		return expm1fBig(x, prec), false
	})
}

// Expm1fBig returns e**x - 1 for a finite x in the range of this reference to
// prec bits, for the tests that need the exact value, such as those of the
// flags.
func Expm1fBig(x float32, prec uint) *big.Float { return expm1fBig(x, prec) }
