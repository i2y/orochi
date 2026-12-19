// Package ref computes elementary functions with math/big and rounds them
// correctly to float64 and float32: the reference that the tests of coremath
// compare with. It computes with more bits until the value, with its bound of
// error, rounds to one float (Ziv's strategy), so its results are the correctly
// rounded ones. It is slow: microseconds to tens of microseconds a call.
//
// big.go has the functions of math/big that the references share; each other
// file has the references of one family of functions.
package ref

import (
	"math"
	"math/big"
)

// approx computes a function at a precision: it returns v with
// |v - exact| <= |v| * 2^-prec, or exact reports that v is the exact value.
// The functions whose value can be exact, or a midpoint between two floats,
// detect it and report it, as round would not stop.
type approx func(prec uint) (v *big.Float, exact bool)

// maxPrec is the precision past which round gives up: no known case of the
// binary64 functions needs more than about 2^8 bits.
const maxPrec = 1 << 14

// round returns the float64 nearest to the value that f approximates, ties to
// even, with Go's rule for the results past the range of float64, which is
// IEEE 754's (big.Float.Float64).
func round(f approx) float64 {
	return math.Float64frombits(ziv(f, func(v *big.Float) uint64 {
		r, _ := v.Float64()
		return math.Float64bits(r)
	}))
}

// Exp returns e**x rounded correctly.
func Exp(x float64) float64 {
	switch {
	case math.IsNaN(x):
		return x
	case math.IsInf(x, 1):
		return x
	case math.IsInf(x, -1):
		return 0
	case x == 0:
		return 1
	case x > 710:
		return math.Inf(1)
	case x < -746:
		return 0
	}
	return round(func(prec uint) (*big.Float, bool) { return expBig(x, prec), false })
}

func expBig(x float64, prec uint) *big.Float { return expBigF(new(big.Float).SetFloat64(x), prec) }

// ExpBig returns e**x for a finite x with |x| < 2^12 to prec bits, for the
// tests that need the exact value, such as those of the flags.
func ExpBig(x float64, prec uint) *big.Float { return expBig(x, prec) }
