package ref

import (
	"math"
	"math/big"
)

// Expf returns e**x rounded correctly to float32.
func Expf(x float32) float32 {
	switch {
	case math.IsNaN(float64(x)):
		return x
	case math.IsInf(float64(x), 1):
		return x
	case math.IsInf(float64(x), -1):
		return 0
	case x > 89:
		return float32(math.Inf(1))
	case x < -104:
		return 0
	}
	// x = 0 is the only exact result: for a nonzero float32 x, a finite
	// nonzero algebraic number, e**x is transcendental by the theorem of
	// Lindemann and Weierstrass, so it is neither a rational float32 nor a
	// rational midpoint between two float32s.
	return round32(func(prec uint) (*big.Float, bool) {
		return expBig(float64(x), prec), x == 0
	})
}

// ExpfBig returns e**x for a finite x whose result is in the exponent range of
// float32, to prec bits, for the tests that need the exact value, such as
// those of the flags.
func ExpfBig(x float32, prec uint) *big.Float { return expBig(float64(x), prec) }
