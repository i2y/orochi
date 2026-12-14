// Translates the coefficient arithmetic of basearith.c and the decimal
// shifting of mpdecimal.c. orochi: coefficients are immutable magnitudes:
// a uint64 when possible, a positive big.Int otherwise.
package mpdec

import (
	"math/big"
	"math/bits"
	"strconv"
)

type coefficient struct {
	small uint64
	big   *big.Int // positive when not nil; read-only after creation
}

var mpdPow10 = [20]uint64{
	1,
	10,
	100,
	1000,
	10000,
	100000,
	1000000,
	10000000,
	100000000,
	1000000000,
	10000000000,
	100000000000,
	1000000000000,
	10000000000000,
	100000000000000,
	1000000000000000,
	10000000000000000,
	100000000000000000,
	1000000000000000000,
	10000000000000000000,
}

const maxCoefficientDigits = int64(500_000_000)

func coeffSmall(x uint64) coefficient { return coefficient{small: x} }

func coeffBigOwned(x *big.Int) coefficient {
	if x == nil {
		return coefficient{}
	}
	if x.Sign() < 0 {
		x = new(big.Int).Neg(x)
	}
	if x.BitLen() <= 64 {
		return coeffSmall(x.Uint64())
	}
	return coefficient{big: x}
}

func coeffBig(x *big.Int) coefficient {
	if x == nil {
		return coefficient{}
	}
	return coeffBigOwned(new(big.Int).Set(x))
}

func (c coefficient) isZero() bool { return c.big == nil && c.small == 0 }

func (c coefficient) toBig() *big.Int {
	if c.big != nil {
		return c.big
	}
	return new(big.Int).SetUint64(c.small)
}

func (c coefficient) cmp(d coefficient) int {
	if c.big == nil && d.big == nil {
		switch {
		case c.small < d.small:
			return -1
		case c.small > d.small:
			return 1
		default:
			return 0
		}
	}
	return c.toBig().Cmp(d.toBig())
}

func smallDigits(x uint64) int64 {
	// Binary search over the powers of ten. This is mpd_word_digits().
	switch {
	case x < 1000000000:
		switch {
		case x < 10000:
			switch {
			case x < 100:
				if x < 10 {
					return 1
				}
				return 2
			case x < 1000:
				return 3
			default:
				return 4
			}
		case x < 1000000:
			if x < 100000 {
				return 5
			}
			return 6
		case x < 100000000:
			if x < 10000000 {
				return 7
			}
			return 8
		default:
			return 9
		}
	case x < 100000000000000:
		switch {
		case x < 100000000000:
			if x < 10000000000 {
				return 10
			}
			return 11
		case x < 1000000000000:
			return 12
		case x < 10000000000000:
			return 13
		default:
			return 14
		}
	case x < 1000000000000000000:
		switch {
		case x < 1000000000000000:
			return 15
		case x < 10000000000000000:
			return 16
		case x < 100000000000000000:
			return 17
		default:
			return 18
		}
	default:
		if x < 10000000000000000000 {
			return 19
		}
		return 20
	}
}

func coeffDigits(c coefficient) int64 {
	if c.big == nil {
		return smallDigits(c.small)
	}
	// Correctness matters more here than asymptotic conversion cost; large
	// coefficients are outside telco's hot path. Decimal string length is
	// exact by definition.
	return int64(len(c.big.Text(10)))
}

func (c coefficient) String() string {
	if c.big == nil {
		return strconv.FormatUint(c.small, 10)
	}
	return c.big.Text(10)
}

func (c coefficient) lsd() uint64 {
	if c.big == nil {
		return c.small % 10
	}
	return new(big.Int).Mod(c.big, big.NewInt(10)).Uint64()
}

func (c coefficient) isOdd() bool {
	if c.big == nil {
		return c.small&1 != 0
	}
	return c.big.Bit(0) != 0
}

var bigTen = big.NewInt(10)

var pow10BigCache = func() []*big.Int {
	p := make([]*big.Int, 1025)
	p[0] = big.NewInt(1)
	for i := 1; i < len(p); i++ {
		p[i] = new(big.Int).Mul(p[i-1], bigTen)
	}
	return p
}()

func pow10Big(n int64) *big.Int {
	if n >= 0 && n < int64(len(pow10BigCache)) {
		return pow10BigCache[n]
	}
	return new(big.Int).Exp(big.NewInt(10), big.NewInt(n), nil)
}

func addCoeff(a, b coefficient) coefficient {
	if a.big == nil && b.big == nil {
		sum, carry := bits.Add64(a.small, b.small, 0)
		if carry == 0 {
			return coeffSmall(sum)
		}
	}
	return coeffBigOwned(new(big.Int).Add(a.toBig(), b.toBig()))
}

// subCoeff returns a-b. It requires a >= b.
func subCoeff(a, b coefficient) coefficient {
	if a.big == nil && b.big == nil {
		return coeffSmall(a.small - b.small)
	}
	return coeffBigOwned(new(big.Int).Sub(a.toBig(), b.toBig()))
}

func mulCoeff(a, b coefficient) coefficient {
	if a.big == nil && b.big == nil {
		hi, lo := bits.Mul64(a.small, b.small)
		if hi == 0 {
			return coeffSmall(lo)
		}
	}
	return coeffBigOwned(new(big.Int).Mul(a.toBig(), b.toBig()))
}

func mulCoeffUint(a coefficient, x uint64) coefficient {
	if a.big == nil {
		hi, lo := bits.Mul64(a.small, x)
		if hi == 0 {
			return coeffSmall(lo)
		}
	}
	return coeffBigOwned(new(big.Int).Mul(a.toBig(), new(big.Int).SetUint64(x)))
}

// shiftlCoeff appends n decimal zeros. ok is false when the requested
// coefficient is beyond the implementation's allocation bound.
func shiftlCoeff(a coefficient, n int64) (coefficient, bool) {
	if n == 0 || a.isZero() {
		return a, true
	}
	if n < 0 || n > maxCoefficientDigits {
		return coefficient{}, false
	}
	if a.big == nil && n < 20 {
		hi, lo := bits.Mul64(a.small, mpdPow10[n])
		if hi == 0 {
			return coeffSmall(lo), true
		}
	}
	z := new(big.Int).Mul(a.toBig(), pow10Big(n))
	return coeffBigOwned(z), true
}

// quoRemCoeff divides positive coefficients.
func quoRemCoeff(a, b coefficient) (q, r coefficient) {
	qq, rr := new(big.Int).QuoRem(a.toBig(), b.toBig(), new(big.Int))
	return coeffBigOwned(qq), coeffBigOwned(rr)
}

// shiftrCoeff removes n decimal digits and returns libmpdec's rounding
// indicator: the first discarded digit, incremented when it is 0 or 5 and
// any following discarded digit is non-zero.
func shiftrCoeff(a coefficient, adigits int64, n int64) (coefficient, uint64) {
	if n == 0 || a.isZero() {
		return a, 0
	}
	if n >= adigits {
		if n == adigits {
			s := a.String()
			rnd := uint64(s[0] - '0')
			rest := false
			for i := 1; i < len(s); i++ {
				if s[i] != '0' {
					rest = true
					break
				}
			}
			if (rnd == 0 || rnd == 5) && rest {
				rnd++
			}
			return coeffSmall(0), rnd
		}
		if a.isZero() {
			return coeffSmall(0), 0
		}
		return coeffSmall(0), 1
	}

	if a.big == nil && n < 20 {
		d := mpdPow10[n]
		q := a.small / d
		r := a.small % d
		first := r / mpdPow10[n-1]
		rest := r % mpdPow10[n-1]
		rnd := first
		if (rnd == 0 || rnd == 5) && rest != 0 {
			rnd++
		}
		return coeffSmall(q), rnd
	}

	div := pow10Big(n)
	q, r := new(big.Int).QuoRem(a.toBig(), div, new(big.Int))
	divMinus1 := pow10Big(n - 1)
	firstz, rest := new(big.Int).QuoRem(r, divMinus1, new(big.Int))
	rnd := firstz.Uint64()
	if (rnd == 0 || rnd == 5) && rest.Sign() != 0 {
		rnd++
	}
	return coeffBigOwned(q), rnd
}

func incrCoeff(a coefficient) coefficient {
	if a.big == nil {
		sum, carry := bits.Add64(a.small, 1, 0)
		if carry == 0 {
			return coeffSmall(sum)
		}
	}
	return coeffBigOwned(new(big.Int).Add(a.toBig(), big.NewInt(1)))
}

func trailingZerosCoeff(a coefficient, adigits int64) int64 {
	if a.isZero() {
		return 0
	}
	if a.big == nil {
		x := a.small
		var n int64
		for n < 19 && x%10 == 0 {
			x /= 10
			n++
		}
		return n
	}
	s := a.big.Text(10)
	var n int64
	for i := len(s) - 1; i > 0 && s[i] == '0' && n < adigits-1; i-- {
		n++
	}
	return n
}

// Big returns the coefficient as a read-only big.Int (orochi: an exported
// accessor for the _decimal module's int conversions and hashing).
func (c coefficient) Big() *big.Int {
	if c.big != nil {
		return c.big
	}
	return new(big.Int).SetUint64(c.small)
}

// mulInt64Big multiplies a non-negative big.Int by a signed int64.
func mulInt64Big(x *big.Int, n int64) *big.Int {
	r := new(big.Int).Set(x)
	if n < 0 {
		r.Mul(r, big.NewInt(-n))
		return r.Neg(r)
	}
	return r.Mul(r, big.NewInt(n))
}
