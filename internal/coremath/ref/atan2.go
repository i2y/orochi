package ref

import (
	"math"
	"math/big"
)

// Atan2 returns the angle of the point (x, y) rounded correctly, with the
// special cases of C99 Annex F, F.10.1.4.
//
// For finite nonzero y and x, atan2(y, x) is atan(y/x) for x > 0, and
// atan(y/x) + pi or - pi (the sign of y) for x < 0. It is a float only for
// y = +-0 and x > 0 (the result is +-0, exactly): atan(y/x) is transcendental
// for the algebraic y/x other than 0 (as atan(x) in Atan), and so is the sum
// with pi, so such a value is neither a float nor a midpoint between floats.
// The infinities and the zero x give multiples of pi, rounded, of a
// transcendental value too, except for the +-0 of an infinite x.
func Atan2(y, x float64) float64 {
	yz, xz := y == 0, x == 0
	switch {
	case math.IsNaN(y) || math.IsNaN(x):
		return math.NaN()
	case yz:
		// atan2(+-0, +0) = +-0, atan2(+-0, -0) = +-pi, atan2(+-0, x) = +-0 for x > 0
		// and +-pi for x < 0, also for x = -inf.
		if x > 0 || xz && !math.Signbit(x) {
			return y
		}
		return math.Copysign(piMul(1, 0), y)
	case math.IsInf(y, 0):
		switch {
		case math.IsInf(x, 1):
			return math.Copysign(piMul(1, -2), y) // +-pi/4
		case math.IsInf(x, -1):
			return math.Copysign(piMul(3, -2), y) // +-3pi/4
		}
		return math.Copysign(piMul(1, -1), y) // +-pi/2
	case math.IsInf(x, 1):
		return math.Copysign(0, y) // +-0, exactly
	case math.IsInf(x, -1):
		return math.Copysign(piMul(1, 0), y) // +-pi
	case xz:
		return math.Copysign(piMul(1, -1), y) // +-pi/2
	}
	yb, xb := new(big.Float).SetFloat64(y), new(big.Float).SetFloat64(x)
	return round(func(prec uint) (*big.Float, bool) { return atan2Big(yb, xb, prec), false })
}

// atan2Big returns atan2(y, x) for finite nonzero y and x.
func atan2Big(y, x *big.Float, prec uint) *big.Float {
	wp := prec + 16
	q := new(big.Float).SetPrec(wp).Quo(y, x)
	a := atanBig(q, wp)
	if x.Sign() > 0 {
		return a
	}
	// x < 0: atan(y/x) + pi for y > 0 (so the sum is in (pi/2, pi), with at
	// most one bit lost), and atan(y/x) - pi for y < 0.
	p := new(big.Float).SetPrec(wp + 8).Set(piBig(wp + 8))
	if y.Sign() < 0 {
		p.Neg(p)
	}
	return new(big.Float).SetPrec(wp+8).Add(a, p)
}

// Atan2Big returns atan2(y, x) for finite nonzero y and x to prec bits, for the
// tests that need the exact value, such as those of the flags.
func Atan2Big(y, x float64, prec uint) *big.Float {
	return atan2Big(new(big.Float).SetFloat64(y), new(big.Float).SetFloat64(x), prec)
}
