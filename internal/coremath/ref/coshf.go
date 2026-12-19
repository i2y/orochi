package ref

import (
	"math"
	"math/big"
)

// Coshf returns the hyperbolic cosine of x, rounded correctly to float32.
// cosh(+-0) = 1 is the only exact case (Cosh).
func Coshf(x float32) float32 {
	d := float64(x)
	switch {
	case x != x:
		return x
	case math.IsInf(d, 0) || math.Abs(d) > hyperbolicMax:
		return float32(math.Inf(1))
	case x == 0:
		return 1
	}
	return round32(func(prec uint) (*big.Float, bool) { return coshBig(d, prec), false })
}
