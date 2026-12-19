package ref

import (
	"math"
	"math/big"
)

// Acoshf returns the inverse hyperbolic cosine of x, rounded correctly to
// float32: acosh(1) = +0 and acosh(+Inf) = +Inf are the exact cases, and
// acosh(x) is NaN (invalid) for x < 1 (Acosh).
func Acoshf(x float32) float32 {
	d := float64(x)
	switch {
	case x != x:
		return x
	case x < 1:
		return float32(math.NaN())
	case x == 1:
		return 0
	case math.IsInf(d, 1):
		return x
	}
	return round32(func(prec uint) (*big.Float, bool) { return acoshBig(d, prec), false })
}
