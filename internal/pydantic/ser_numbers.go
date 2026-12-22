// The text of ints and floats in JSON, written straight into the buffer. The
// digits of a float are found as in shortFloat of the Go standard library
// (internal/strconv/uscale.go), here only for the floats whose product with the
// power of ten fits in 128 bits; strconv does the others.

package pydantic

import (
	"math"
	"math/bits"
	"slices"
	"strconv"
)

// maxNumberText is more than the longest text of an int64 or of a float that
// appendShortFloat writes: "-0.0000" and 17 digits.
const maxNumberText = 32

// digitPairs is "00" to "99".
const digitPairs = "00010203040506070809" +
	"10111213141516171819" +
	"20212223242526272829" +
	"30313233343536373839" +
	"40414243444546474849" +
	"50515253545556575859" +
	"60616263646566676869" +
	"70717273747576777879" +
	"80818283848586878889" +
	"90919293949596979899"

var pow10u64 = [20]uint64{
	1, 1e1, 1e2, 1e3, 1e4, 1e5, 1e6, 1e7, 1e8, 1e9, 1e10, 1e11, 1e12, 1e13, 1e14, 1e15, 1e16, 1e17, 1e18, 1e19,
}

// decimalLen is the number of decimal digits of u, 1 for 0.
func decimalLen(u uint64) int {
	n := bits.Len64(u|1) * 1233 >> 12
	if n < len(pow10u64) && u >= pow10u64[n] {
		n++
	}
	return max(n, 1)
}

// putDecimal writes the last len(b) digits of u into b.
func putDecimal(b []byte, u uint64) {
	i := len(b)
	for i >= 2 {
		q := u / 100
		r := (u - q*100) * 2
		u = q
		b[i-1], b[i-2] = digitPairs[r+1], digitPairs[r]
		i -= 2
	}
	if i > 0 {
		b[0] = '0' + byte(u%10)
	}
}

// appendJSONInt appends v.
func appendJSONInt(b []byte, v int64) []byte {
	n := len(b)
	if cap(b)-n < maxNumberText {
		b = slices.Grow(b, maxNumberText)
	}
	b = b[:n+maxNumberText]
	u := uint64(v)
	if v < 0 {
		b[n] = '-'
		n++
		u = -u
	}
	if u < 10 {
		b[n] = '0' + byte(u)
		return b[:n+1]
	}
	end := n + decimalLen(u)
	putDecimal(b[n:end], u)
	return b[:end]
}

// appendJSONFloat appends the shortest text that reads back as v, in the form
// of zmij: 1.0, 0.00001, 1e-6, 1.5e+16.
func appendJSONFloat(b []byte, v float64) []byte {
	abs := math.Abs(v)
	switch {
	case abs >= 1e-5 && abs < 1<<53:
		return appendShortFloat(b, v)
	case v != v:
		return append(b, "NaN"...)
	case math.IsInf(v, 1):
		return append(b, "Infinity"...)
	case math.IsInf(v, -1):
		return append(b, "-Infinity"...)
	case abs < 1e16 && abs >= 1<<53 || abs == 0:
		return append(strconv.AppendFloat(b, v, 'f', -1, 64), '.', '0')
	}
	b = strconv.AppendFloat(b, v, 'e', -1, 64)
	// Go writes the exponent with two digits at least.
	if n := len(b); b[n-2] == '0' && (b[n-3] == '-' || b[n-3] == '+') {
		b[n-2] = b[n-1]
		b = b[:n-1]
	}
	return b
}

// pow5 are the powers of five that appendShortFloat needs.
var pow5 = [22]uint64{
	1, 5, 25, 125, 625, 3125, 15625, 78125, 390625, 1953125, 9765625, 48828125, 244140625, 1220703125, 6103515625,
	30517578125, 152587890625, 762939453125, 3814697265625, 19073486328125, 95367431640625, 476837158203125,
}

// appendShortFloat is appendJSONFloat for 1e-5 <= |v| < 1<<53.
func appendShortFloat(b []byte, v float64) []byte {
	n := len(b)
	if cap(b)-n < maxNumberText {
		b = slices.Grow(b, maxNumberText)
	}
	b = b[:n+maxNumberText]
	if v < 0 {
		b[n] = '-'
		n++
		v = -v
	}
	if u := uint64(v); float64(u) == v {
		end := n + decimalLen(u)
		putDecimal(b[n:end], u)
		b[end], b[end+1] = '.', '0'
		return b[:end+2]
	}

	// v is mant * 2**exp with -69 <= exp < 0. The numbers that read back as v
	// are those between mant-1/2 and mant+1/2 of these units, and the bounds
	// themselves when mant is even. Below a power of two the floats are twice as
	// dense, so there the lower bound is mant-1/4.
	b64 := math.Float64bits(v)
	exp := int(b64>>52) - 1075
	mant := b64&(1<<52-1) | 1<<52
	// Times 10**p the numbers between the bounds have an integer among them and
	// at most one multiple of 10: p is -floor(log10(width)).
	p := -(exp * 78913 >> 18)
	below := uint64(2)
	if mant == 1<<52 {
		p = -((exp*631305 - 261663) >> 21)
		below = 1
	}
	// v and the bounds in quarters of a unit, times 10**p. The product is exact:
	// mant*4 has 55 bits, and 5**21 has 49. shift is what remains of 10**p, 2**exp
	// and the quarters, 2 to 50.
	five := pow5[p]
	shift := uint(2-p-exp) & 63
	hi, lo := bits.Mul64(mant*4, five)
	minLo, borrow := bits.Sub64(lo, below*five, 0)
	minHi := hi - borrow
	maxLo, carry := bits.Add64(lo, 2*five, 0)
	maxHi := hi + carry
	odd := mant & 1
	rest := uint64(1)<<shift - 1
	low := minHi<<(64-shift) | minLo>>shift
	if minLo&rest != 0 || odd != 0 {
		low++
	}
	high := maxHi<<(64-shift) | maxLo>>shift
	if maxLo&rest == 0 {
		high -= odd
	}

	// The shortest is the multiple of 10 if there is one, and else the integer
	// next to v, the even one of two.
	d := high / 10
	if d*10 >= low {
		d, p = trimZeros(d, p-1)
	} else if d = low; d < high {
		d = hi<<(64-shift) | lo>>shift
		half := uint64(1) << (shift - 1)
		if r := lo & rest; r > half || r == half && d&1 != 0 {
			d++
		}
	}

	// The text of d / 10**p. v is no integer, so p is not 0.
	digits := decimalLen(d)
	if digits <= p {
		b[n], b[n+1] = '0', '.'
		n += 2
		for range p - digits {
			b[n] = '0'
			n++
		}
		putDecimal(b[n:n+digits], d)
		return b[:n+digits]
	}
	putDecimal(b[n+1:n+1+digits], d)
	point := n + digits - p
	for i := n; i < point; i++ {
		b[i] = b[i+1]
	}
	b[point] = '.'
	return b[:n+1+digits]
}

// trimZeros drops the zeros at the end of d, which is not 0, and as many from
// p.
func trimZeros(d uint64, p int) (uint64, int) {
	if q := d / 1e8; q*1e8 == d {
		d, p = q, p-8
	}
	if q := d / 1e4; q*1e4 == d {
		d, p = q, p-4
	}
	if q := d / 100; q*100 == d {
		d, p = q, p-2
	}
	if q := d / 10; q*10 == d {
		d, p = q, p-1
	}
	return d, p
}
