package ref

import (
	"math"
	"math/big"
)

// Atan2f returns the angle of the point (x, y) rounded correctly to float32,
// with the special cases of C99 Annex F, F.10.1.4, as Atan2 (which see for the
// exact cases: only atan2(+-0, x > 0) and atan2(y, +inf) are exact).
func Atan2f(y, x float32) float32 {
	yz, xz := y == 0, x == 0
	yd, xd := float64(y), float64(x)
	switch {
	case y != y || x != x:
		return float32(math.NaN())
	case yz:
		if x > 0 || xz && !math.Signbit(xd) {
			return y
		}
		return float32(math.Copysign(float64(piMul32(1, 0)), yd))
	case math.IsInf(yd, 0):
		switch {
		case math.IsInf(xd, 1):
			return float32(math.Copysign(float64(piMul32(1, -2)), yd)) // +-pi/4
		case math.IsInf(xd, -1):
			return float32(math.Copysign(float64(piMul32(3, -2)), yd)) // +-3pi/4
		}
		return float32(math.Copysign(float64(piMul32(1, -1)), yd)) // +-pi/2
	case math.IsInf(xd, 1):
		return float32(math.Copysign(0, yd))
	case math.IsInf(xd, -1):
		return float32(math.Copysign(float64(piMul32(1, 0)), yd)) // +-pi
	case xz:
		return float32(math.Copysign(float64(piMul32(1, -1)), yd)) // +-pi/2
	}
	return round32(func(prec uint) (*big.Float, bool) { return Atan2Big(yd, xd, prec), false })
}
