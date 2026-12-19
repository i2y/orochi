package ref

import (
	"math"
	"math/big"
)

// Tanhf returns the hyperbolic tangent of x, rounded correctly to float32.
// tanh(+-0) = +-0 is the only exact case (Tanh). For |x| >= 22, tanh differs
// from +-1 by less than 2^-62, which is far below float32's half-ulp of 2^-25
// under 1, so the result is +-1 (and so it is from about 9).
func Tanhf(x float32) float32 {
	d := float64(x)
	switch {
	case x != x || x == 0:
		return x
	case math.Abs(d) >= 22:
		return float32(math.Copysign(1, d))
	}
	return round32(func(prec uint) (*big.Float, bool) { return tanhBig(d, prec), false })
}
