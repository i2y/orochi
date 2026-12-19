package ref

import (
	"math"
	"math/big"
)

// Tanf returns tan(x) rounded correctly to float32. tan(+-0) = +-0 is exact;
// tan of an infinity is NaN (C99 Annex F, F.10.1.7). No other float32 gives an
// exact result or a midpoint between two float32s (see Tan), so round32 never
// needs exact. tan of a finite float32 is finite, below 2^63.
func Tanf(x float32) float32 {
	switch {
	case x != x || math.IsInf(float64(x), 0):
		return float32(math.NaN())
	case x == 0:
		return x
	}
	return round32(func(prec uint) (*big.Float, bool) { return TanBig(float64(x), prec), false })
}
