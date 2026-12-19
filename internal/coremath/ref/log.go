package ref

import (
	"math"
	"math/big"
)

// Log returns the natural logarithm of x, rounded correctly. The special cases
// are those of C99 Annex F: log(+-0) = -Inf (divide-by-zero), log(x) is NaN
// (invalid) for x < 0 including -Inf, log(+Inf) = +Inf, and log(1) = +0.
//
// The result is exact only for x = 1: for any other x > 0, log(x) is
// irrational (if log(x) = p/q then x^q = e^p, and e^p is irrational, indeed
// transcendental, for an integer p other than 0, while x^q is rational), so it
// is neither a float64 nor a midpoint between two.
func Log(x float64) float64 {
	switch {
	case math.IsNaN(x):
		return x
	case x < 0:
		return math.NaN()
	case x == 0:
		return math.Inf(-1)
	case math.IsInf(x, 1):
		return x
	case x == 1:
		return 0
	}
	xb := new(big.Float).SetFloat64(x)
	return round(func(prec uint) (*big.Float, bool) { return logBig(xb, prec), false })
}
