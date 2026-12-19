package ref

import (
	"math"
	"math/big"
)

// Cbrtf returns the cube root of the float32 x rounded correctly.
func Cbrtf(x float32) float32 {
	if x != x || math.IsInf(float64(x), 0) || x == 0 {
		return x
	}
	a := math.Abs(float64(x))
	// A cube root is exact when a is the cube of a float32 (3 -> cbrt(27)): the
	// 128-bit value rounds to that float32, and cubing it gives a back.
	r, _ := cbrtBig(a, 128).Float32()
	rb := new(big.Float).SetPrec(256).SetFloat64(float64(r))
	cube := new(big.Float).SetPrec(256).Mul(rb, rb)
	cube.Mul(cube, rb) // exact: 3 * 24 bits
	if cube.Cmp(new(big.Float).SetFloat64(a)) == 0 {
		return float32(math.Copysign(float64(r), float64(x)))
	}
	// Otherwise the cube root is not a midpoint between two float32s either, nor
	// any other number that round could not decide on: if it is rational, it is
	// n 2^j with n odd, as a = n^3 2^(3j) is, and n^3, odd with 3 bits for each
	// bit of n, must fit in the 24 bits of a's significand, so n has at most 8
	// bits and the cube root is a float32, found above. A midpoint, whose
	// significand is a 25-bit odd integer, has a cube of more than 73 bits,
	// which a does not have. A cube root that is not rational is neither.
	res := round32(func(prec uint) (*big.Float, bool) { return cbrtBig(a, prec), false })
	return float32(math.Copysign(float64(res), float64(x)))
}
