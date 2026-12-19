package ref

import (
	"math"
	"math/big"
)

// Sinf returns sin(x) rounded correctly to float32. sin(+-0) = +-0 is exact;
// sin of an infinity is NaN (C99 Annex F, F.10.1.6). No other float32 gives an
// exact result or a midpoint between two float32s (see Sin), so round32 never
// needs exact.
func Sinf(x float32) float32 {
	switch {
	case x != x || math.IsInf(float64(x), 0):
		return float32(math.NaN())
	case x == 0:
		return x
	}
	return round32(func(prec uint) (*big.Float, bool) { return SinBig(float64(x), prec), false })
}
