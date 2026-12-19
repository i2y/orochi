package ref

import (
	"math"
	"math/big"
)

// log1pfBig returns log(1 + x) to prec bits. A float32 x is an integer
// multiple of 2**-149, so 512 bits more than the working precision make the
// addition 1 + x exact before logBig is called; this is essential near 0,
// where rounding 1 + x first would lose every significant bit of the answer.
func log1pfBig(x float32, prec uint) *big.Float {
	ep := prec + 512
	xb := new(big.Float).SetPrec(ep).SetFloat64(float64(x))
	y := new(big.Float).SetPrec(ep).Add(newFloat(ep, 1), xb)
	return logBig(y, prec)
}

// Log1pf returns log(1 + x) rounded correctly to float32.
func Log1pf(x float32) float32 {
	switch {
	case math.IsNaN(float64(x)):
		return x
	case math.IsInf(float64(x), 1):
		return x
	case x == -1:
		return float32(math.Inf(-1))
	case x < -1:
		return float32(math.NaN())
	}
	// x = 0 is the only exact result. If log(1+x) were a nonzero rational
	// number, a float32 or a midpoint being rational, 1+x would be
	// transcendental by the theorem of Lindemann and Weierstrass, while it is
	// rational for every finite float32 x.
	return round32(func(prec uint) (*big.Float, bool) {
		if x == 0 {
			return new(big.Float).SetFloat64(float64(x)), true // +-0
		}
		return log1pfBig(x, prec), false
	})
}

// Log1pfBig returns log(1+x) for a finite x > -1 to prec bits, for the tests
// that need the exact value, such as those of the flags.
func Log1pfBig(x float32, prec uint) *big.Float { return log1pfBig(x, prec) }
