package ref

import (
	"math"
	"math/big"
)

// Log1p returns log(1+x), rounded correctly. The special cases are those of
// C99 Annex F: log1p(+-0) = +-0, log1p(-1) = -Inf (divide-by-zero), log1p(x) is
// NaN (invalid) for x < -1 including -Inf, and log1p(+Inf) = +Inf.
//
// The result is exact only for x = +-0: for any other x > -1, log(1+x) is
// irrational (1+x is a rational other than 1, see Log), so it is neither a
// float64 nor a midpoint between two. A subnormal x gives a result that is
// inexact and subnormal too (x - x^2/2 ...), which round rounds as a subnormal.
func Log1p(x float64) float64 {
	switch {
	case math.IsNaN(x):
		return x
	case x < -1:
		return math.NaN()
	case x == -1:
		return math.Inf(-1)
	case x == 0:
		return x
	case math.IsInf(x, 1):
		return x
	}
	return round(func(prec uint) (*big.Float, bool) { return log1pBig(x, prec), false })
}

// Log1pBig returns log(1+x) for a finite x > -1 other than 0 to prec bits, for
// the tests that need the exact value, such as those of the flags.
func Log1pBig(x float64, prec uint) *big.Float { return log1pBig(x, prec) }

// log1pBig returns log(1+x) with a relative error below 2^-prec, also for
// tiny x. For |x| < 1/4, log(1+x) = 2 atanh(s) with s = x / (2+x), whose series
// has no cancellation, and in which the rounding of 2+x (the exact x can have
// more than a thousand bits) is a relative error of s. Otherwise 1+x is
// computed with prec + 128 bits, which is exact unless x is more than 2^53 (it
// needs msb - lsb + 1 bits, below 110 for 1/4 <= x < 2^53, and below 56 for
// -1 < x <= -1/4), where its relative error 2^-(prec+128) is an absolute error
// of the same size for log(1+x) >= 36.
func log1pBig(x float64, prec uint) *big.Float {
	return log1pBigF(new(big.Float).SetFloat64(x), prec)
}

// log1pBigF is log1pBig for a x > -1 of any precision, which may be a
// computed value (as asinh and atanh do); the relative error of its result is
// below 2^-prec when x is exact.
func log1pBigF(xb *big.Float, prec uint) *big.Float {
	wp := prec + 64
	if xb.MantExp(nil) > -2 { // |x| >= 1/4
		y := new(big.Float).SetPrec(wp+64).Add(xb, one)
		return logBig(y, prec)
	}
	den := new(big.Float).SetPrec(wp).Add(xb, big.NewFloat(2))
	s := new(big.Float).SetPrec(wp).Quo(xb, den)
	s2 := new(big.Float).SetPrec(wp).Mul(s, s)
	sum := new(big.Float).SetPrec(wp)
	pow := new(big.Float).SetPrec(wp).Set(s)
	term := new(big.Float).SetPrec(wp)
	for k := int64(0); ; k++ {
		term.Quo(pow, newFloat(wp, 2*k+1))
		sum.Add(sum, term)
		if term.Sign() == 0 || term.MantExp(nil)-sum.MantExp(nil) < -int(wp) {
			break
		}
		pow.Mul(pow, s2)
	}
	return sum.SetMantExp(sum, 1)
}
