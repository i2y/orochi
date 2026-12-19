package ref

import (
	"math"
	"math/big"
)

// Cos returns cos(x) rounded correctly. cos(+-0) = 1 is exact; cos of an
// infinity is NaN (C99 Annex F, F.10.1.5).
//
// No other float64 gives an exact result or a midpoint between two float64s:
// a float64 is rational, and by the Lindemann-Weierstrass theorem cos(x) is
// transcendental for every algebraic x other than 0, so it is neither a
// float64 nor a midpoint, which are rational. round therefore stops.
func Cos(x float64) float64 {
	switch {
	case math.IsNaN(x) || math.IsInf(x, 0):
		return math.NaN()
	case x == 0:
		return 1
	}
	return round(func(prec uint) (*big.Float, bool) {
		_, c := sinCosBig(x, prec)
		return c, false
	})
}

// CosBig returns cos(x) for a finite x to prec bits, for the tests that need
// the exact value, such as those of the flags.
func CosBig(x float64, prec uint) *big.Float {
	_, c := sinCosBig(x, prec)
	return c
}

// SinCosPiMultiple returns the float64 nearest to m * pi/4, for a finite m
// with m * pi/4 below 2^1024 in magnitude: the tests of Sin and Cos take it
// for the float64s near the multiples of pi/2 and pi/4.
func SinCosPiMultiple(m float64) float64 {
	_, e := math.Frexp(m)
	prec := uint(128 + max(e, 0))
	v := new(big.Float).SetPrec(prec).Set(piBig(prec))
	v.Mul(v, new(big.Float).SetPrec(prec).SetFloat64(m))
	v.SetMantExp(v, -2)
	r, _ := v.Float64()
	return r
}
