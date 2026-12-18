// This file translates portions of numpy/_core/src/multiarray/dragon4.c from NumPy 2.5.5.
//
// Copyright (c) 2014 Ryan Juckett
//
// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to
// deal in the Software without restriction, including without limitation the
// rights to use, copy, modify, merge, publish, distribute, sublicense, and/or
// sell copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in
// all copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING
// FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS
// IN THE SOFTWARE.
//
// This file contains a modified version of Ryan Juckett's Dragon4
// implementation, obtained from https://www.ryanjuckett.com,
// which has been ported from C++ to C and which has
// modifications specific to printing floats in numpy.
//
// Ryan Juckett's original code was under the Zlib license; he gave numpy
// permission to include it under the MIT license instead.

package dragon4

import (
	"math"
	"math/big"
	mathbits "math/bits"
	"strings"
)

// halfBitsFromFloat64 converts a float64 to IEEE binary16 bits using
// round-to-nearest-even. It is test infrastructure for supplying bit patterns
// to PositionalHalf and ScientificHalf.
func halfBitsFromFloat64(v float64) uint16 {
	bits := math.Float64bits(v)
	sign := uint16(bits >> 63)
	bits &^= 1 << 63
	if math.IsNaN(v) {
		return sign<<15 | 0x7e00
	}
	if math.IsInf(v, 0) {
		return sign<<15 | 0x7c00
	}
	if v == 0 {
		return sign << 15
	}
	r := new(big.Rat).SetFloat64(math.Abs(v))
	if r == nil {
		return sign << 15
	}
	return roundRatToHalf(r, sign)
}

// roundRatToHalf rounds a positive exact rational to binary16. It is exact:
// no intermediate binary floating-point rounding determines the significand.
func roundRatToHalf(r *big.Rat, sign uint16) uint16 {
	if r.Sign() == 0 {
		return sign << 15
	}

	// A float64 approximation is used only to locate the octave containing x.
	// The neighboring exponents are tried as well, so correct rounding at a
	// power-of-two boundary cannot be affected by approximation error.
	approx, _ := r.Float64()
	e0 := math.Ilogb(approx)
	one24 := big.NewInt(1024)
	two48 := big.NewInt(2048)

	for e := e0 - 1; e <= e0+1; e++ {
		if e < -14 || e > 15 {
			continue
		}
		m := roundRatScaledToInteger(r, e-10)
		if m.Cmp(one24) >= 0 && m.Cmp(two48) < 0 {
			mi := int(m.Int64())
			expField := uint16(e + 15)
			return sign<<15 | expField<<10 | uint16(mi-1024)
		}
		if m.Cmp(two48) == 0 && e+1 <= 15 {
			expField := uint16(e + 1 + 15)
			return sign<<15 | expField<<10
		}
	}

	// Below the normal range the spacing is fixed at 2^-24. If rounding
	// produces 1024, the numeric bit pattern is exactly the minimum normal;
	// encoding it as sign+m is therefore correct across the boundary.
	m := roundRatScaledToInteger(r, -24)
	mi := int(m.Int64())
	if mi == 0 {
		return sign << 15
	}
	if mi >= 2048 {
		return sign<<15 | 0x7c00
	}
	return sign<<15 | uint16(mi)
}

// roundRatScaledToInteger returns round(r / 2^unitExp) with exact
// round-to-nearest-even arithmetic. r must be positive.
func roundRatScaledToInteger(r *big.Rat, unitExp int) *big.Int {
	n := new(big.Int).Set(r.Num())
	d := new(big.Int).Set(r.Denom())
	if unitExp >= 0 {
		d.Lsh(d, uint(unitExp))
	} else {
		n.Lsh(n, uint(-unitExp))
	}

	q := new(big.Int)
	rem := new(big.Int)
	q.QuoRem(n, d, rem)
	twiceRem := new(big.Int).Lsh(rem, 1)
	cmp := twiceRem.Cmp(d)
	if cmp > 0 || (cmp == 0 && q.Bit(0) != 0) {
		q.Add(q, big.NewInt(1))
	}
	return q
}

// parseDecimalRat parses the finite positional/scientific decimal strings
// produced by the formatter into an exact rational. It handles a leading sign,
// one optional decimal point, and an optional decimal exponent.
func parseDecimalRat(s string) (*big.Rat, bool) {
	if strings.ContainsAny(s, " \t") {
		return nil, false
	}
	neg := false
	if strings.HasPrefix(s, "+") {
		s = s[1:]
	} else if strings.HasPrefix(s, "-") {
		neg = true
		s = s[1:]
	}
	if s == "" {
		return nil, false
	}

	exp10 := 0
	if i := strings.IndexAny(s, "eE"); i >= 0 {
		epart := s[i+1:]
		s = s[:i]
		if epart == "" {
			return nil, false
		}
		esign := 1
		if epart[0] == '+' {
			epart = epart[1:]
		} else if epart[0] == '-' {
			esign = -1
			epart = epart[1:]
		}
		if epart == "" {
			return nil, false
		}
		for _, c := range epart {
			if c < '0' || c > '9' {
				return nil, false
			}
			exp10 = exp10*10 + int(c-'0')
			if exp10 > 100000 {
				return nil, false
			}
		}
		exp10 *= esign
	}

	fracLen := 0
	if i := strings.IndexByte(s, '.'); i >= 0 {
		fracLen = len(s) - i - 1
		s = s[:i] + s[i+1:]
	}
	if s == "" {
		return nil, false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return nil, false
		}
	}

	num := new(big.Int)
	if _, ok := num.SetString(s, 10); !ok {
		return nil, false
	}
	den := big.NewInt(1)
	scale := exp10 - fracLen
	if scale >= 0 {
		num.Mul(num, pow10BigInt(scale))
	} else {
		den.Mul(den, pow10BigInt(-scale))
	}
	if neg {
		num.Neg(num)
	}
	return new(big.Rat).SetFrac(num, den), true
}

func pow10BigInt(n int) *big.Int {
	return new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(n)), nil)
}

// halfBitsFromDecimal parses a finite decimal exactly and rounds it to
// binary16. It avoids the double rounding of float64/float32 intermediates.
func halfBitsFromDecimal(s string) (uint16, bool) {
	textNegative := strings.HasPrefix(s, "-")
	r, ok := parseDecimalRat(s)
	if !ok {
		return 0, false
	}
	sign := uint16(0)
	if textNegative {
		sign = 1
	}
	if r.Sign() < 0 {
		r = new(big.Rat).Neg(r)
	}
	return roundRatToHalf(r, sign), true
}

func float32FromHalfBits(bits uint16) float32 {
	sign := uint32(bits>>15) << 31
	exp := uint32(bits>>10) & 0x1f
	mant := uint32(bits & 0x3ff)
	if exp == 0 {
		if mant == 0 {
			return math.Float32frombits(sign)
		}
		// Normalize the subnormal significand. If the highest set bit is k,
		// the value is (1+f/2^k) * 2^(k-24).
		k := uint32(mathbits.Len32(mant) - 1)
		exp = k - 24 + 127
		frac := (mant & ((uint32(1) << k) - 1)) << (23 - k)
		return math.Float32frombits(sign | exp<<23 | frac)
	}
	if exp == 0x1f {
		if mant == 0 {
			return math.Float32frombits(sign | 0xff<<23)
		}
		return math.Float32frombits(sign | 0xff<<23 | mant<<13 | 1)
	}
	return math.Float32frombits(sign | (exp-15+127)<<23 | mant<<13)
}
