package ref

import (
	"math"
	"math/big"
)

// Atanf returns the arctangent of x rounded correctly to float32. atan(+-0) =
// +-0 is exact, atan(+-inf) = +-pi/2 rounded. No other float32 gives an exact
// result or a midpoint (see Atan), so round32 never needs exact.
func Atanf(x float32) float32 {
	switch {
	case x != x, x == 0:
		return x
	case math.IsInf(float64(x), 0):
		return float32(math.Copysign(float64(piMul32(1, -1)), float64(x)))
	}
	return round32(func(prec uint) (*big.Float, bool) { return AtanBig(float64(x), prec), false })
}
