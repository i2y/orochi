package ref

import (
	"math"
	"math/big"
)

// Asinhf returns the inverse hyperbolic sine of x, rounded correctly to
// float32. asinh(+-0) = +-0 and asinh(+-Inf) = +-Inf are the exact cases
// (Asinh), and a subnormal x gives an inexact subnormal result.
func Asinhf(x float32) float32 {
	d := float64(x)
	if x != x || math.IsInf(d, 0) || x == 0 {
		return x
	}
	return round32(func(prec uint) (*big.Float, bool) { return asinhBig(d, prec), false })
}
