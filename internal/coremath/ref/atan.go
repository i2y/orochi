package ref

import (
	"math"
	"math/big"
)

// Atan returns the arctangent of x rounded correctly.
//
// atan(x) is not a float for any finite x but 0: for an algebraic x other than
// 0 the angle is transcendental (Lindemann-Weierstrass: if atan(x) were
// algebraic and not 0, then x = tan(atan(x)) would be transcendental), and the
// midpoints between two floats are algebraic too. So only +-0 is exact, and
// round never meets a midpoint.
func Atan(x float64) float64 {
	switch {
	case math.IsNaN(x), x == 0:
		return x // atan(+-0) = +-0, exactly
	case math.IsInf(x, 0):
		return math.Copysign(piMul(1, -1), x) // +-pi/2, rounded
	}
	xb := new(big.Float).SetFloat64(x)
	return round(func(prec uint) (*big.Float, bool) { return atanBig(xb, prec), false })
}

// AtanBig returns atan(x) for a finite x to prec bits, for the tests that need
// the exact value, such as those of the flags.
func AtanBig(x float64, prec uint) *big.Float {
	return atanBig(new(big.Float).SetFloat64(x), prec)
}

// piMul returns pi * num * 2^shift rounded correctly to float64, for a
// small integer num: no such multiple of pi is a float.
func piMul(num int64, shift int) float64 {
	return round(func(prec uint) (*big.Float, bool) { return piMulBig(num, shift, prec), false })
}

// piMulBig returns pi * num * 2^shift to prec bits (relative error below
// 2^-prec).
func piMulBig(num int64, shift int, prec uint) *big.Float {
	p := new(big.Float).SetPrec(prec+32).Mul(piBig(prec+32), newFloat(prec+32, num))
	return p.SetMantExp(p, shift)
}
