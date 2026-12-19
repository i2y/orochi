package ref

import (
	"math"
	"math/big"
)

// Log2 returns the base-2 logarithm of x rounded correctly.
func Log2(x float64) float64 {
	switch {
	case math.IsNaN(x):
		return x
	case x == 0:
		return math.Inf(-1)
	case x < 0:
		return math.NaN()
	case math.IsInf(x, 1):
		return x
	}
	// A power of 2, subnormal or not, has an integer logarithm, which is exact.
	// For any other x = m 2^e, with m odd and more than 1, log2(x) is irrational
	// (if it were p/q, x^q = 2^p would give m^q = 1), so it is never a float64
	// nor a midpoint between two, which are rationals: round never needs exact.
	if m, e := math.Frexp(x); m == 0.5 {
		return float64(e - 1)
	}
	return round(func(prec uint) (*big.Float, bool) { return log2Big(x, prec), false })
}

// log2Big returns log2(x) for a finite x > 0 that is not 1, to prec bits:
// log(x) / log(2), with 64 guard bits. log(x) is relative to its own size, also
// near x = 1.
func log2Big(x float64, prec uint) *big.Float {
	wp := prec + 64
	l := logBig(new(big.Float).SetFloat64(x), wp)
	return l.Quo(l, ln2(wp))
}
