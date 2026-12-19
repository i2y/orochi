package ref

import (
	"math"
	"math/big"
)

// Acosf returns the arccosine of x rounded correctly to float32. acos(1) = +0
// is exact, |x| > 1 and the infinities are invalid (NaN). No other float32
// gives an exact result or a midpoint (see Acos), so round32 never needs exact.
func Acosf(x float32) float32 {
	switch {
	case x != x:
		return x
	case math.IsInf(float64(x), 0), math.Abs(float64(x)) > 1:
		return float32(math.NaN())
	case x == 1:
		return 0
	case x == -1:
		return piMul32(1, 0)
	}
	return round32(func(prec uint) (*big.Float, bool) { return AcosBig(float64(x), prec), false })
}
