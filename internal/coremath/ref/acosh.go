package ref

import (
	"math"
	"math/big"
)

// Acosh returns the inverse hyperbolic cosine of x, rounded correctly. The
// special cases are those of C99 Annex F: acosh(1) = +0, acosh(+Inf) = +Inf,
// and acosh(x) is NaN (invalid) for x < 1, including -Inf.
//
// The result is exact only for x = 1: for any other x > 1, x + sqrt(x^2 - 1) is
// an algebraic number other than 1, and its logarithm acosh(x) is
// transcendental (Hermite-Lindemann), so it is neither a float64 nor a
// midpoint between two.
func Acosh(x float64) float64 {
	switch {
	case math.IsNaN(x):
		return x
	case x < 1:
		return math.NaN()
	case x == 1:
		return 0
	case math.IsInf(x, 1):
		return x
	}
	return round(func(prec uint) (*big.Float, bool) { return acoshBig(x, prec), false })
}

// AcoshBig returns acosh(x) for a finite x > 1 to prec bits, for the tests
// that need the exact value.
func AcoshBig(x float64, prec uint) *big.Float { return acoshBig(x, prec) }

// acoshBig returns acosh(x) with a relative error below 2^-prec, also for x
// near 1: acosh(x) = log1p(y) with y = (x - 1) + sqrt((x - 1)(x + 1)). The
// subtraction x - 1 is exact for the x that are near 1 (which has at most 53
// bits, a multiple of 2^-52), and for the others it is a relative error of 2^-wp
// of a sum of positive terms.
func acoshBig(x float64, prec uint) *big.Float {
	wp := prec + 96
	xb := new(big.Float).SetPrec(wp).SetFloat64(x)
	xm1 := new(big.Float).SetPrec(wp).Sub(xb, one)
	xp1 := new(big.Float).SetPrec(wp).Add(xb, one)
	s := new(big.Float).SetPrec(wp).Mul(xm1, xp1)
	s.Sqrt(s)
	s.Add(s, xm1)
	return log1pBigF(s, prec+32)
}
