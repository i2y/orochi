package ref

import (
	"math"
	"math/big"
)

// Logf returns log(x) rounded correctly to float32.
func Logf(x float32) float32 {
	switch {
	case math.IsNaN(float64(x)):
		return x
	case math.IsInf(float64(x), 1):
		return x
	case x == 0:
		return float32(math.Inf(-1))
	case x < 0:
		return float32(math.NaN())
	}
	// x = 1 is the only exact result. If log(x) were a nonzero rational
	// number, a float32 or a midpoint being rational, x = e**log(x) would be
	// transcendental by the theorem of Lindemann and Weierstrass, while every
	// finite float32 is rational.
	return round32(func(prec uint) (*big.Float, bool) {
		xb := new(big.Float).SetFloat64(float64(x))
		return logBig(xb, prec), x == 1
	})
}

// LogfBig returns log(x) for a finite x > 0 to prec bits, for the tests that
// need the exact value, such as those of the flags.
func LogfBig(x float32, prec uint) *big.Float {
	return logBig(new(big.Float).SetFloat64(float64(x)), prec)
}
