package ref

import (
	"math"
	"math/big"
	"sync"
)

// The functions of math/big that the references share. Each returns its value
// with a relative error below 2^-prec, at a precision of more than prec bits,
// and accepts an argument of any precision.

// ziv returns the bits of the value that f approximates, rounded by bits, which
// is big.Float.Float64 or big.Float.Float32.
func ziv(f approx, bits func(*big.Float) uint64) uint64 {
	for prec := uint(128); prec <= maxPrec; prec *= 2 {
		v, exact := f(prec)
		r := bits(v)
		if exact {
			return r
		}
		// The interval [v - e, v + e], e = |v| * 2^-prec, rounds to r.
		e := new(big.Float).SetPrec(prec + 64).Abs(v)
		e.SetMantExp(e, -int(prec))
		lo := new(big.Float).SetPrec(prec+64).Sub(v, e)
		hi := new(big.Float).SetPrec(prec+64).Add(v, e)
		if bits(lo) == r && bits(hi) == r {
			return r
		}
	}
	panic("ref: the value is too close to a midpoint between two floats")
}

// round32 is round for float32: the float32 nearest to the value that f
// approximates, ties to even.
func round32(f approx) float32 {
	return math.Float32frombits(uint32(ziv(f, func(v *big.Float) uint64 {
		r, _ := v.Float32()
		return uint64(math.Float32bits(r))
	})))
}

func newFloat(prec uint, n int64) *big.Float { return new(big.Float).SetPrec(prec).SetInt64(n) }

var one = big.NewFloat(1)

// constCache holds a constant at the precisions asked, rounded up to a multiple
// of 64 bits.
type constCache struct {
	sync.Mutex
	byPrec  map[uint]*big.Float
	compute func(wp uint) *big.Float
}

// get returns the constant with |error| <= 2^-(prec+8) times its magnitude.
func (c *constCache) get(prec uint) *big.Float {
	prec = (prec + 63) &^ 63
	c.Lock()
	defer c.Unlock()
	if v, ok := c.byPrec[prec]; ok {
		return v
	}
	v := new(big.Float).SetPrec(prec + 16).Set(c.compute(prec + 32))
	if c.byPrec == nil {
		c.byPrec = map[uint]*big.Float{}
	}
	c.byPrec[prec] = v
	return v
}

var ln2Cache = constCache{compute: func(wp uint) *big.Float {
	// 2 atanh(1/3): the sum of 2/(3^(2n+1) (2n+1)).
	sum := new(big.Float).SetPrec(wp)
	pow := new(big.Float).SetPrec(wp).Quo(one, newFloat(wp, 3)) // 3^-(2n+1)
	ninth := new(big.Float).SetPrec(wp).Quo(one, newFloat(wp, 9))
	term := new(big.Float).SetPrec(wp)
	for n := int64(0); ; n++ {
		term.Quo(pow, newFloat(wp, 2*n+1))
		sum.Add(sum, term)
		if term.Sign() == 0 || term.MantExp(nil)-sum.MantExp(nil) < -int(wp) {
			break
		}
		pow.Mul(pow, ninth)
	}
	return sum.SetMantExp(sum, 1)
}}

// ln2 returns log(2) with |error| <= 2^-(prec+8).
func ln2(prec uint) *big.Float { return ln2Cache.get(prec) }

// atanInv returns atan(1/n), the sum of (-1)^k / ((2k+1) n^(2k+1)), for n >= 2.
func atanInv(n int64, wp uint) *big.Float {
	sum := new(big.Float).SetPrec(wp)
	pow := new(big.Float).SetPrec(wp).Quo(one, newFloat(wp, n)) // n^-(2k+1)
	n2 := newFloat(wp, n*n)
	term := new(big.Float).SetPrec(wp)
	for k := int64(0); ; k++ {
		term.Quo(pow, newFloat(wp, 2*k+1))
		if k%2 == 0 {
			sum.Add(sum, term)
		} else {
			sum.Sub(sum, term)
		}
		if term.Sign() == 0 || term.MantExp(nil)-sum.MantExp(nil) < -int(wp) {
			break
		}
		pow.Quo(pow, n2)
	}
	return sum
}

var piCache = constCache{compute: func(wp uint) *big.Float {
	// Machin's formula: pi/4 = 4 atan(1/5) - atan(1/239).
	a := atanInv(5, wp)
	a.SetMantExp(a, 2)
	a.Sub(a, atanInv(239, wp))
	return a.SetMantExp(a, 2)
}}

// piBig returns pi with |error| <= 2^-(prec+8) * pi.
func piBig(prec uint) *big.Float { return piCache.get(prec) }

// expBigF returns e**x for a finite x with |x| < 2^20: x = k log(2) + r with
// |r| <= log(2)/2 + 2^-30, and e**r is the sum of its Taylor series.
func expBigF(x *big.Float, prec uint) *big.Float {
	wp := prec + 64
	xf, _ := x.Float64()
	k := math.Round(xf / math.Ln2)
	r := new(big.Float).SetPrec(wp + 32).Set(x)
	kl := new(big.Float).SetPrec(wp+32).Mul(new(big.Float).SetPrec(wp+32).SetFloat64(k), ln2(wp+32))
	r.Sub(r, kl)
	sum := newFloat(wp, 1)
	term := newFloat(wp, 1)
	for n := int64(1); ; n++ {
		term.Mul(term, r)
		term.Quo(term, newFloat(wp, n))
		sum.Add(sum, term)
		if term.Sign() == 0 || term.MantExp(nil)-sum.MantExp(nil) < -int(wp) {
			break
		}
	}
	return sum.SetMantExp(sum, int(k))
}

// logBig returns log(x) for a finite x > 0: x = m 2^e with sqrt(1/2) <= m <
// sqrt(2), and log(m) = 2 atanh((m-1)/(m+1)), whose numerator is exact. The
// error is relative also near x = 1; log(1) is 0.
func logBig(x *big.Float, prec uint) *big.Float {
	wp := prec + 64
	m := new(big.Float)
	e := x.MantExp(m) // x = m 2^e, 1/2 <= m < 1
	if m.Cmp(big.NewFloat(0.70710678)) < 0 {
		m.SetMantExp(m, 1)
		e--
	}
	ep := max(wp, x.Prec()) + 8
	num := new(big.Float).SetPrec(ep).Sub(m, one) // exact
	den := new(big.Float).SetPrec(ep).Add(m, one)
	s := new(big.Float).SetPrec(wp).Quo(num, den)
	s2 := new(big.Float).SetPrec(wp).Mul(s, s)
	sum := new(big.Float).SetPrec(wp)
	pow := new(big.Float).SetPrec(wp).Set(s)
	term := new(big.Float).SetPrec(wp)
	for k := int64(0); s.Sign() != 0; k++ {
		term.Quo(pow, newFloat(wp, 2*k+1))
		sum.Add(sum, term)
		if term.Sign() == 0 || term.MantExp(nil)-sum.MantExp(nil) < -int(wp) {
			break
		}
		pow.Mul(pow, s2)
	}
	sum.SetMantExp(sum, 1)
	if e != 0 {
		// |log(m)| <= log(2)/2, so the sum loses at most one bit.
		sum.Add(sum, new(big.Float).SetPrec(wp).Mul(newFloat(wp, int64(e)), ln2(wp)))
	}
	return sum
}

// atanBig returns atan(x) for a finite x: pi/2 - atan(1/x) for |x| > 1, and for
// |x| <= 1 the Taylor series after halving the angle until |x| < 2^-12, with
// atan(x) = 2 atan(x / (1 + sqrt(1 + x^2))).
func atanBig(x *big.Float, prec uint) *big.Float {
	wp := prec + 64
	if x.Sign() == 0 {
		return new(big.Float).SetPrec(wp).Set(x)
	}
	y := new(big.Float).SetPrec(wp).Abs(x)
	var res *big.Float
	if y.Cmp(one) > 0 {
		y.Quo(one, y)
		half := new(big.Float).SetPrec(wp).Set(piBig(wp))
		half.SetMantExp(half, -1)
		res = half.Sub(half, atanSmall(y, wp)) // >= pi/4
	} else {
		res = atanSmall(y, wp)
	}
	if x.Sign() < 0 {
		res.Neg(res)
	}
	return res
}

// atanSmall returns atan(y) for 0 < y <= 1 at the precision of y.
func atanSmall(y *big.Float, wp uint) *big.Float {
	y = new(big.Float).SetPrec(wp).Set(y)
	t := new(big.Float).SetPrec(wp)
	k := 0
	for y.MantExp(nil) > -12 {
		t.Mul(y, y)
		t.Add(t, one)
		t.Sqrt(t)
		t.Add(t, one)
		y.Quo(y, t)
		k++
	}
	y2 := new(big.Float).SetPrec(wp).Mul(y, y)
	sum := new(big.Float).SetPrec(wp)
	pow := new(big.Float).SetPrec(wp).Set(y)
	term := new(big.Float).SetPrec(wp)
	for n := int64(0); ; n++ {
		term.Quo(pow, newFloat(wp, 2*n+1))
		if n%2 == 0 {
			sum.Add(sum, term)
		} else {
			sum.Sub(sum, term)
		}
		if term.Sign() == 0 || term.MantExp(nil)-sum.MantExp(nil) < -int(wp) {
			break
		}
		pow.Mul(pow, y2)
	}
	return sum.SetMantExp(sum, k)
}

// sinCosBig returns sin(x) and cos(x) for a finite x: x = k pi/2 + r with
// |r| <= pi/4 + 2^-30, computed with pi to prec + 128 bits more than the
// exponent of x (no float64 is closer than 2^-62 to a multiple of pi/2, so r
// keeps more than prec + 64 bits), and the Taylor series of sin(r) and cos(r).
func sinCosBig(x float64, prec uint) (sin, cos *big.Float) {
	_, ex := math.Frexp(x)
	wp := prec + 128 + uint(max(ex, 0))
	halfPi := new(big.Float).SetPrec(wp).Set(piBig(wp))
	halfPi.SetMantExp(halfPi, -1)
	xb := new(big.Float).SetPrec(wp).SetFloat64(x)
	q := new(big.Float).SetPrec(wp).Quo(xb, halfPi)
	if q.Sign() >= 0 {
		q.Add(q, big.NewFloat(0.5))
	} else {
		q.Sub(q, big.NewFloat(0.5))
	}
	k, _ := q.Int(nil) // round(x / (pi/2)), ties away from zero
	r := new(big.Float).SetPrec(wp).SetInt(k)
	r.Mul(r, halfPi)
	r.Sub(xb, r)
	sp := prec + 64
	r = new(big.Float).SetPrec(sp).Set(r)
	r2 := new(big.Float).SetPrec(sp).Mul(r, r)
	s := new(big.Float).SetPrec(sp).Set(r)
	c := newFloat(sp, 1)
	ts := new(big.Float).SetPrec(sp).Set(r) // r^(2n+1) / (2n+1)!
	tc := newFloat(sp, 1)                   // r^(2n) / (2n)!
	for n := int64(1); ; n++ {
		tc.Mul(tc, r2)
		tc.Quo(tc, newFloat(sp, (2*n-1)*(2*n)))
		ts.Mul(ts, r2)
		ts.Quo(ts, newFloat(sp, (2*n)*(2*n+1)))
		if n%2 == 1 {
			s.Sub(s, ts)
			c.Sub(c, tc)
		} else {
			s.Add(s, ts)
			c.Add(c, tc)
		}
		if ts.Sign() == 0 || ts.MantExp(nil)-s.MantExp(nil) < -int(sp) && tc.MantExp(nil)-c.MantExp(nil) < -int(sp) {
			break
		}
	}
	switch new(big.Int).And(k, big.NewInt(3)).Int64() {
	case 0:
		return s, c
	case 1:
		return c, s.Neg(s)
	case 2:
		return s.Neg(s), c.Neg(c)
	default:
		return c.Neg(c), s
	}
}
