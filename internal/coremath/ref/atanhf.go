package ref

import (
	"math"
	"math/big"
)

// Atanhf returns the inverse hyperbolic tangent of x, rounded correctly to
// float32: atanh(+-0) = +-0 is the only exact case, atanh(+-1) = +-Inf
// (divide-by-zero), and atanh(x) is NaN (invalid) for |x| > 1 (Atanh). A
// subnormal x gives an inexact subnormal result.
func Atanhf(x float32) float32 {
	d := float64(x)
	switch {
	case x != x || x == 0:
		return x
	case math.Abs(d) > 1:
		return float32(math.NaN())
	case math.Abs(d) == 1:
		return float32(math.Inf(int(d)))
	}
	return round32(func(prec uint) (*big.Float, bool) { return atanhBig(d, prec), false })
}
