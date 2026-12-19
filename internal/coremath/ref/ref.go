// Package ref computes elementary functions with math/big and rounds them
// correctly to float64: the reference that the tests of coremath compare with.
// It computes with more bits until the value, with its bound of error, rounds to
// one float64 (Ziv's strategy), so its results are the correctly rounded ones.
// It is slow: tens of microseconds a call.
package ref

import (
	"math"
	"math/big"
	"sync"
)

// approx computes a function at a precision: it returns v with
// |v - exact| <= |v| * 2^-prec, or exact reports that v is the exact value.
type approx func(prec uint) (v *big.Float, exact bool)

// maxPrec is the precision past which round gives up: no known case of the
// binary64 functions needs more than about 2^8 bits.
const maxPrec = 1 << 14

// round returns the float64 nearest to the value that f approximates, ties to
// even, with Go's rule for the results past the range of float64, which is
// IEEE 754's (big.Float.Float64).
func round(f approx) float64 {
	for prec := uint(128); prec <= maxPrec; prec *= 2 {
		v, exact := f(prec)
		r, _ := v.Float64()
		if exact {
			return r
		}
		// The interval [v - e, v + e], e = |v| * 2^-prec, rounds to r.
		e := new(big.Float).SetPrec(prec + 64).Abs(v)
		e.SetMantExp(e, -int(prec))
		lo := new(big.Float).SetPrec(prec+64).Sub(v, e)
		hi := new(big.Float).SetPrec(prec+64).Add(v, e)
		rlo, _ := lo.Float64()
		rhi, _ := hi.Float64()
		if math.Float64bits(rlo) == math.Float64bits(r) && math.Float64bits(rhi) == math.Float64bits(r) {
			return r
		}
	}
	panic("ref: the value is too close to a midpoint between two float64s")
}

var ln2Cache struct {
	sync.Mutex
	byPrec map[uint]*big.Float
}

// ln2 returns log(2) with |error| <= 2^-(prec+8): 2 * atanh(1/3), the sum of
// 2/(3^(2n+1) (2n+1)).
func ln2(prec uint) *big.Float {
	ln2Cache.Lock()
	defer ln2Cache.Unlock()
	if v, ok := ln2Cache.byPrec[prec]; ok {
		return v
	}
	wp := prec + 32
	sum := new(big.Float).SetPrec(wp)
	pow := new(big.Float).SetPrec(wp).Quo(big.NewFloat(1).SetPrec(wp), big.NewFloat(3).SetPrec(wp)) // 3^-(2n+1)
	ninth := new(big.Float).SetPrec(wp).Quo(big.NewFloat(1).SetPrec(wp), big.NewFloat(9).SetPrec(wp))
	term := new(big.Float).SetPrec(wp)
	for n := int64(0); ; n++ {
		term.Quo(pow, new(big.Float).SetPrec(wp).SetInt64(2*n+1))
		sum.Add(sum, term)
		if term.Sign() == 0 || term.MantExp(nil)-sum.MantExp(nil) < -int(wp) {
			break
		}
		pow.Mul(pow, ninth)
	}
	sum.SetMantExp(sum, 1) // times 2
	v := new(big.Float).SetPrec(prec + 16).Set(sum)
	if ln2Cache.byPrec == nil {
		ln2Cache.byPrec = map[uint]*big.Float{}
	}
	ln2Cache.byPrec[prec] = v
	return v
}

// expBig returns e**x for a finite x, |x| < 2^12, with a relative error below
// 2^-prec: x = k log(2) + r with |r| <= log(2)/2 + 2^-40, and e**r is the sum of
// its Taylor series.
func expBig(x float64, prec uint) *big.Float {
	wp := prec + 64
	k := math.Round(x / math.Ln2)
	r := new(big.Float).SetPrec(wp).SetFloat64(x)
	kl := new(big.Float).SetPrec(wp).Mul(new(big.Float).SetPrec(wp).SetFloat64(k), ln2(wp))
	r.Sub(r, kl)
	sum := new(big.Float).SetPrec(wp).SetInt64(1)
	term := new(big.Float).SetPrec(wp).SetInt64(1)
	for n := int64(1); ; n++ {
		term.Mul(term, r)
		term.Quo(term, new(big.Float).SetPrec(wp).SetInt64(n))
		sum.Add(sum, term)
		if term.Sign() == 0 || term.MantExp(nil)-sum.MantExp(nil) < -int(wp) {
			break
		}
	}
	return sum.SetMantExp(sum, int(k))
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

// ExpBig returns e**x for a finite x with |x| < 2^12 to prec bits, for the
// tests that need the exact value, such as those of the flags.
func ExpBig(x float64, prec uint) *big.Float { return expBig(x, prec) }
