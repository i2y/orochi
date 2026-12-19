package ref

import (
	"math"
	"math/big"
)

// log2fBig returns log2(x) to prec bits.
func log2fBig(x float32, prec uint) *big.Float {
	if x > 0 && math.Float32bits(x)&0x7fffff == 0 {
		_, ex := math.Frexp(float64(x)) // x = 0.5 * 2**ex
		return new(big.Float).SetPrec(prec).SetInt64(int64(ex - 1))
	}
	wp := prec + 64
	l := logBig(new(big.Float).SetFloat64(float64(x)), wp)
	return new(big.Float).SetPrec(wp).Quo(l, ln2(wp))
}

// Log2f returns log2(x) rounded correctly to float32.
func Log2f(x float32) float32 {
	switch {
	case math.IsNaN(float64(x)):
		return x
	case math.IsInf(float64(x), 1):
		return x
	case x == 0:
		return float32(math.Inf(-1))
	case x < 0:
		return float32(math.NaN())
	}
	// The exact results are the powers of 2, whose logarithm is an integer.
	// If another float32 x had a rational logarithm p/q, the prime factors of
	// x's numerator and denominator could not satisfy x**q = 2**p. A midpoint
	// is rational too, so no other input is exact or a midpoint.
	return round32(func(prec uint) (*big.Float, bool) {
		return log2fBig(x, prec), math.Float32bits(x)&0x7fffff == 0
	})
}

// Log2fBig returns log2(x) for a finite x > 0 to prec bits, for the tests
// that need the exact value, such as those of the flags.
func Log2fBig(x float32, prec uint) *big.Float { return log2fBig(x, prec) }
