package ref

import (
	"math"
	"math/big"
)

// Log10 returns the base 10 logarithm of x, rounded correctly. The special
// cases are those of Log.
//
// The result is exact exactly when x = 10^k for k = 0..22, which are the
// powers of 10 that a float64 holds (5^k < 2^53 for k <= 22, and 10^k = 5^k 2^k).
// If log10(x) = p/q is rational, with x > 0 a float64 m 2^e (m an odd
// integer), then x^q = 10^p, that is m^q 2^(e q) = 5^p 2^p. As m^q is odd, e q =
// p and m^q = 5^p, so m = 5^(p/q) with m an integer: p/q is an integer k >= 0,
// m = 5^k, e = k and x = 10^k. Then k <= 22, as m = 5^k < 2^53. For any other
// x, log10(x) is irrational: it is neither a float64 nor a midpoint between
// two (a rational), so round stops.
func Log10(x float64) float64 {
	switch {
	case math.IsNaN(x):
		return x
	case x < 0:
		return math.NaN()
	case x == 0:
		return math.Inf(-1)
	case math.IsInf(x, 1):
		return x
	}
	for k := 0; k <= 22; k++ {
		if x == math.Pow10(k) { // exact in float64
			return float64(k)
		}
	}
	xb := new(big.Float).SetFloat64(x)
	return round(func(prec uint) (*big.Float, bool) { return log10Big(xb, prec), false })
}

// log10Big returns log10(x) for a finite x > 0: log(x) / log(10), each with
// guard bits, which keeps the relative error below 2^-prec also near x = 1
// (logBig's error is relative).
func log10Big(x *big.Float, prec uint) *big.Float {
	wp := prec + 16
	l10 := logBig(newFloat(wp, 10), wp)
	return new(big.Float).SetPrec(wp).Quo(logBig(x, wp), l10)
}
