package ref

import (
	"math"
	"math/big"
)

// Sin returns sin(x) rounded correctly. sin(+-0) = +-0 is exact; sin of an
// infinity is NaN (C99 Annex F, F.10.1.6).
//
// No other float64 gives an exact result or a midpoint between two float64s:
// a float64 is rational, and by the Lindemann-Weierstrass theorem sin(x) is
// transcendental for every algebraic x other than 0, so it is neither a
// float64 nor a midpoint, which are rational. round therefore stops.
func Sin(x float64) float64 {
	switch {
	case math.IsNaN(x) || math.IsInf(x, 0):
		return math.NaN()
	case x == 0:
		return x
	}
	return round(func(prec uint) (*big.Float, bool) {
		s, _ := sinCosBig(x, prec)
		return s, false
	})
}

// SinBig returns sin(x) for a finite x to prec bits, for the tests that need
// the exact value, such as those of the flags.
func SinBig(x float64, prec uint) *big.Float {
	s, _ := sinCosBig(x, prec)
	return s
}
