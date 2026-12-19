package ref

import (
	"math"
	"math/big"
)

// Tan returns tan(x) rounded correctly. tan(+-0) = +-0 is exact; tan of an
// infinity is NaN (C99 Annex F, F.10.1.7).
//
// No other float64 gives an exact result or a midpoint between two float64s:
// a float64 is rational, and for an algebraic x other than 0, tan(x) is
// transcendental, since e^(2ix) = (1 + i tan(x)) / (1 - i tan(x)) would
// otherwise be algebraic, which the Lindemann-Weierstrass theorem excludes.
// So tan(x) is neither a float64 nor a midpoint, which are rational, and round
// stops.
//
// tan(x) of a finite float64 is finite: cos(x) is not 0, as pi is irrational,
// and as no float64 is closer than 2^-62 to an odd multiple of pi/2,
// |tan(x)| < 2^63, far below the largest float64, so nothing overflows.
func Tan(x float64) float64 {
	switch {
	case math.IsNaN(x) || math.IsInf(x, 0):
		return math.NaN()
	case x == 0:
		return x
	}
	return round(func(prec uint) (*big.Float, bool) { return TanBig(x, prec), false })
}

// TanBig returns tan(x) for a finite x to prec bits: sin(x)/cos(x), each with
// a relative error below 2^-(prec+8), and the quotient with 64 bits more, so
// that the relative error of the quotient is below 2^-(prec+6).
func TanBig(x float64, prec uint) *big.Float {
	s, c := sinCosBig(x, prec+8)
	return new(big.Float).SetPrec(prec+64).Quo(s, c)
}
