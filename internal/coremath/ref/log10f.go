package ref

import (
	"math"
	"math/big"
)

// Log10f returns the base 10 logarithm of the float32 x, rounded correctly.
// The special cases are those of Log10.
//
// The result is exact exactly when x = 10^k for k = 0..10, which are the
// powers of 10 that a float32 holds (5^k < 2^24 for k <= 10, and 10^k = 5^k
// 2^k). If log10(x) = p/q is rational, with x > 0 a float32 m 2^e (m an odd
// integer), then x^q = 10^p, that is m^q 2^(e q) = 5^p 2^p. As m^q is odd, e q
// = p and m^q = 5^p, so m = 5^(p/q) with m an integer: p/q is an integer k >=
// 0, m = 5^k, e = k and x = 10^k. Then k <= 10, as m = 5^k < 2^24. For any
// other x, log10(x) is irrational: it is neither a float32 nor a midpoint
// between two (a rational), so round32 stops.
func Log10f(x float32) float32 {
	switch {
	case x != x:
		return x
	case x < 0:
		return float32(math.NaN())
	case x == 0:
		return float32(math.Inf(-1))
	case math.IsInf(float64(x), 1):
		return x
	}
	for k := 0; k <= 10; k++ {
		if float64(x) == math.Pow10(k) { // exact in float64
			return float32(k)
		}
	}
	xb := new(big.Float).SetFloat64(float64(x))
	return round32(func(prec uint) (*big.Float, bool) { return log10Big(xb, prec), false })
}
