package ref

import (
	"math"
	"math/big"
)

// Sinhf returns the hyperbolic sine of x, rounded correctly to float32.
// sinh(+-0) = +-0 is the only exact case (Sinh), so round32 never needs the
// exact flag; sinh(x) overflows float32 from 89.4, and a float32 x never
// reaches the hyperbolicMax of Sinh with a result that is not infinite.
func Sinhf(x float32) float32 {
	d := float64(x)
	switch {
	case x != x || math.IsInf(d, 0) || x == 0:
		return x
	case math.Abs(d) > hyperbolicMax:
		return float32(math.Copysign(math.Inf(1), d))
	}
	return round32(func(prec uint) (*big.Float, bool) { return sinhBig(d, prec), false })
}
