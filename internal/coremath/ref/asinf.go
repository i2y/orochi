package ref

import (
	"math"
	"math/big"
)

// Asinf returns the arcsine of x rounded correctly to float32. asin(+-0) = +-0
// is exact, |x| > 1 and the infinities are invalid (NaN), asin(+-1) = +-pi/2
// rounded. No other float32 gives an exact result or a midpoint (see Asin), so
// round32 never needs exact.
func Asinf(x float32) float32 {
	switch {
	case x != x, x == 0:
		return x
	case math.IsInf(float64(x), 0), math.Abs(float64(x)) > 1:
		return float32(math.NaN())
	case math.Abs(float64(x)) == 1:
		return float32(math.Copysign(float64(piMul32(1, -1)), float64(x)))
	}
	return round32(func(prec uint) (*big.Float, bool) { return AsinBig(float64(x), prec), false })
}

// piMul32 returns pi * num * 2^shift rounded correctly to float32.
func piMul32(num int64, shift int) float32 {
	return round32(func(prec uint) (*big.Float, bool) { return piMulBig(num, shift, prec), false })
}
