package ref

import (
	"math"
	"math/big"
)

// Hypotf returns sqrt(x^2 + y^2) rounded correctly to a float32, with Annex
// F's special cases as hypotf.c defines them: a signaling NaN gives a NaN
// (hypotf.c returns x + y, which raises invalid), even with an infinity;
// otherwise hypot(+-inf, y) is +inf for any y, a quiet NaN included, and a
// quiet NaN gives a NaN.
//
// The value comes from HypotBig, on the float32s converted exactly. Its
// exact cases include all the float32 results and the midpoints between two
// float32s: both have at most 25 significant bits, so they are float64s, and
// HypotBig reports exact every root that is a float64. Any other root is not
// a dyadic number of 53 bits or fewer (the square root of the dyadic number
// x^2 + y^2 is either dyadic or irrational), so it is neither a float32 nor a
// midpoint, and Ziv's strategy stops on it.
func Hypotf(x, y float32) float32 {
	switch {
	case isSignaling32(x) || isSignaling32(y):
		return float32(math.NaN())
	case math.IsInf(float64(x), 0) || math.IsInf(float64(y), 0):
		return float32(math.Inf(1))
	case x != x || y != y:
		return float32(math.NaN())
	case x == 0 && y == 0:
		return 0
	}
	xd, yd := float64(x), float64(y)
	return round32(func(prec uint) (*big.Float, bool) { return HypotBig(xd, yd, prec) })
}
