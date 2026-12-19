package ref

import (
	"math"
	"math/big"
)

// Cosf returns cos(x) rounded correctly to float32. cos(+-0) = 1 is exact; cos
// of an infinity is NaN (C99 Annex F, F.10.1.5). No other float32 gives an
// exact result or a midpoint between two float32s (see Cos), so round32 never
// needs exact.
func Cosf(x float32) float32 {
	switch {
	case x != x || math.IsInf(float64(x), 0):
		return float32(math.NaN())
	case x == 0:
		return 1
	}
	return round32(func(prec uint) (*big.Float, bool) { return CosBig(float64(x), prec), false })
}
