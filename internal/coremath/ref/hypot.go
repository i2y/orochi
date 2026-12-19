package ref

import (
	"math"
	"math/big"
)

// hypotPrec holds the sum of two squares of float64s exactly: the squares have
// 106 bits, and their exponents differ by at most 2 * (1023 + 1074) = 4194, so
// the sum spans 106 + 4194 bits.
const hypotPrec = 4400

// Hypot returns sqrt(x^2 + y^2) rounded correctly, with Annex F's special cases.
func Hypot(x, y float64) float64 {
	switch {
	case math.IsInf(x, 0) || math.IsInf(y, 0):
		// hypot(+-inf, y) is +inf for any y, a quiet NaN included. The C
		// returns a NaN for a signaling NaN, which raises invalid.
		if isSignaling(x) || isSignaling(y) {
			return math.NaN()
		}
		return math.Inf(1)
	case math.IsNaN(x):
		return x
	case math.IsNaN(y):
		return y
	}
	xb, yb := new(big.Float).SetFloat64(x), new(big.Float).SetFloat64(y)
	s := new(big.Float).SetPrec(hypotPrec).Mul(xb, xb)
	s.Add(s, new(big.Float).SetPrec(hypotPrec).Mul(yb, yb)) // exact
	if s.Sign() == 0 {
		return 0
	}
	// The square root of s is exact for some inputs (3, 4 -> 5, and hypot(x, 0) =
	// |x|), and a midpoint between two floats for some others (a midpoint has 54
	// bits, so its square has 107 or 108, which a sum of two squares of 53 bits
	// can have). Any other root, if it were a float64 or a midpoint, would be
	// found as one of these: the float64 nearest to it, and the midpoints on each
	// side of that one, are tested by squaring them exactly.
	r, _ := new(big.Float).SetPrec(128).Sqrt(s).Float64()
	if !math.IsInf(r, 0) && sqBig(new(big.Float).SetFloat64(r)).Cmp(s) == 0 {
		return r
	}
	for _, p := range [][2]float64{{math.Nextafter(r, 0), r}, {r, math.Nextafter(r, math.Inf(1))}} {
		if math.IsInf(p[0], 0) {
			continue // r is the infinity, and the pair above it
		}
		mid := new(big.Float).SetPrec(64).Add(posBig(p[0]), posBig(p[1]))
		mid.SetMantExp(mid, -1) // exact, on 54 bits
		if sqBig(mid).Cmp(s) == 0 {
			res, _ := mid.Float64() // the tie goes to the even significand
			return res
		}
	}
	return round(func(prec uint) (*big.Float, bool) {
		return new(big.Float).SetPrec(prec + 64).Sqrt(s), false
	})
}

func isSignaling(x float64) bool {
	return math.IsNaN(x) && math.Float64bits(x)&(1<<51) == 0
}

// posBig returns x >= 0, or 2^1024 for the infinity, as a big.Float.
func posBig(x float64) *big.Float {
	if math.IsInf(x, 1) {
		return new(big.Float).SetMantExp(one, 1024)
	}
	return new(big.Float).SetFloat64(x)
}

// sqBig returns x*x exactly, for x of at most 64 bits.
func sqBig(x *big.Float) *big.Float { return new(big.Float).SetPrec(256).Mul(x, x) }

// HypotBig returns sqrt(x^2 + y^2) to prec bits for finite x and y that are not
// both zero, and whether it is exact (a float64 whose square is x^2 + y^2), for
// the tests that need the exact value, such as those of the flags.
func HypotBig(x, y float64, prec uint) (v *big.Float, exact bool) {
	xb, yb := new(big.Float).SetFloat64(x), new(big.Float).SetFloat64(y)
	s := new(big.Float).SetPrec(hypotPrec).Mul(xb, xb)
	s.Add(s, new(big.Float).SetPrec(hypotPrec).Mul(yb, yb))
	v = new(big.Float).SetPrec(prec).Sqrt(s)
	r, _ := v.Float64()
	return v, !math.IsInf(r, 0) && sqBig(new(big.Float).SetFloat64(r)).Cmp(s) == 0
}
