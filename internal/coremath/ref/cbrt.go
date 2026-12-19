package ref

import (
	"math"
	"math/big"
)

// Cbrt returns the cube root of x rounded correctly.
func Cbrt(x float64) float64 {
	if math.IsNaN(x) || math.IsInf(x, 0) || x == 0 {
		return x
	}
	a := math.Abs(x)
	// A cube root is exact when a is the cube of a float64 (3 -> cbrt(27)): the
	// 128-bit value rounds to that float64, and cubing it gives a back.
	approx128 := cbrtBig(a, 128)
	r, _ := approx128.Float64()
	rb := new(big.Float).SetPrec(256).SetFloat64(r)
	cube := new(big.Float).SetPrec(256).Mul(rb, rb)
	cube.Mul(cube, rb) // exact: 3 * 53 bits
	if cube.Cmp(new(big.Float).SetFloat64(a)) == 0 {
		return math.Copysign(r, x)
	}
	// Otherwise the cube root is not a midpoint either, nor any other number of
	// 54 bits or more that round could not decide on: if it is rational, it is
	// n 2^j with n odd, as a = n^3 2^(3j) is, and n^3, odd with 3 bits for each
	// bit of n, must fit in the 53 bits of a's significand, so n has at most 18
	// bits and the cube root is a float64, found above. In particular a midpoint,
	// whose significand is a 54-bit odd integer, has a cube of more than 159
	// bits, which a does not have. A cube root that is not rational is neither.
	res := round(func(prec uint) (*big.Float, bool) { return cbrtBig(a, prec), false })
	return math.Copysign(res, x)
}

// cbrtBig returns the cube root of a finite a > 0 to prec bits, by the Newton
// iteration y = (2y + a/y^2) / 3 from the cube root of float64's math.Cbrt,
// which doubles the number of correct bits (about 50) at each step; it computes
// with 64 guard bits and stops when the correction is below the last bit.
func cbrtBig(a float64, prec uint) *big.Float {
	wp := prec + 64
	ab := new(big.Float).SetPrec(wp).SetFloat64(a)
	y := new(big.Float).SetPrec(wp).SetFloat64(math.Cbrt(a))
	t := new(big.Float).SetPrec(wp)
	d := new(big.Float).SetPrec(wp)
	three := newFloat(wp, 3)
	for range 64 {
		t.Mul(y, y)
		t.Quo(ab, t)
		d.Sub(t, y) // a/y^2 - y, so the new y is y + d/3
		d.Quo(d, three)
		y.Add(y, d)
		if d.Sign() == 0 || d.MantExp(nil)-y.MantExp(nil) < -int(wp)+4 {
			break
		}
	}
	return y
}
