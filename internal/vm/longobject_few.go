// Arithmetic on ints of a few words.
//
// Most ints that do not fit in an int64 are only a little larger: a hash of 64
// bits, a product before its modulus, a counter that outgrew its word. Of an
// operation of math/big on them most of the time goes into the memory of its
// result, which is three pieces: the LongObject, the big.Int and its words. The
// functions here compute the words themselves, and the result is one piece.
//
// orochi: none of this is CPython's, which does the same: its ints hold their
// digits, and its loops go over them.

package vm

import (
	"math"
	"math/big"
	"math/bits"
	"unsafe"
)

// longFew is the most words of an operand of the functions here. From about
// there on the loops of math/big, in assembly, make up for its memory.
const longFew = 16

// longInWords is a LongObject with its value in one piece of memory. A is an
// array of words.
type longInWords[A any] struct {
	LongObject
	value big.Int
	words A
}

func newLongInWords[A any]() (*LongObject, []big.Word) {
	l := new(longInWords[A])
	l.ObType = &PyLong_Type
	l.big = &l.value
	return &l.LongObject, unsafe.Slice((*big.Word)(unsafe.Pointer(&l.words)), unsafe.Sizeof(l.words)/unsafe.Sizeof(big.Word(0)))
}

// newLongWords returns an int with room for n words, all of them 0, for
// longDone. The sizes are those that fill the pieces of memory that Go has.
func newLongWords(n int) (*LongObject, []big.Word) {
	var l *LongObject
	var words []big.Word
	switch {
	case n <= 1:
		l, words = newLongInWords[[1]big.Word]()
	case n <= 3:
		l, words = newLongInWords[[3]big.Word]()
	case n <= 5:
		l, words = newLongInWords[[5]big.Word]()
	case n <= 7:
		l, words = newLongInWords[[7]big.Word]()
	case n <= 9:
		l, words = newLongInWords[[9]big.Word]()
	case n <= 13:
		l, words = newLongInWords[[13]big.Word]()
	case n <= 17:
		l, words = newLongInWords[[17]big.Word]()
	default:
		l, _ = newLongInWords[[1]big.Word]()
		return l, make([]big.Word, n)
	}
	return l, words[:n]
}

// longDone returns the int whose absolute value is words, those of l, and
// which is negative when neg is true. l is new, and nothing else has it yet.
func longDone(l *LongObject, words []big.Word, neg bool) Value {
	n := len(words)
	for n > 0 && words[n-1] == 0 {
		n--
	}
	if n <= 1 {
		var u uint64
		if n == 1 {
			u = uint64(words[0])
		}
		if small, ok := longSmall(u, neg); ok {
			return small
		}
	}
	l.big.SetBits(words[:n])
	if neg {
		l.big.Neg(l.big)
	}
	return Value{O: &l.Object}
}

// longSmall returns the int with the absolute value u, and whether it fits in
// an int64.
func longSmall(u uint64, neg bool) (Value, bool) {
	switch {
	case u <= math.MaxInt64:
		if neg {
			return MakeInt(-int64(u)), true
		}
		return MakeInt(int64(u)), true
	case neg && u == 1<<63:
		return MakeInt(math.MinInt64), true
	}
	return NULL, false
}

// longFrom2 returns the int whose absolute value is hi * 2**64 + lo.
func longFrom2(hi, lo uint64, neg bool) Value {
	if hi == 0 {
		if small, ok := longSmall(lo, neg); ok {
			return small
		}
		l, z := newLongWords(1)
		z[0] = big.Word(lo)
		return longDone(l, z, neg)
	}
	l, z := newLongWords(2)
	z[0], z[1] = big.Word(lo), big.Word(hi)
	return longDone(l, z, neg)
}

// longAbs returns the words of the absolute value of the int v, those of an int
// that fits in an int64 in buf, and whether it is negative. The caller does not
// change them. The highest word is 0 for a zero only.
func longAbs(v Value, buf *[1]big.Word) (abs []big.Word, neg bool) {
	small, b := longValue(v)
	if b != nil && b.Sign() != 0 {
		return b.Bits(), b.Sign() < 0
	}
	buf[0] = big.Word(absUint64(small))
	return buf[:], small < 0
}

// AOTUint is the int u.
func AOTUint(u uint64) Value { return longFrom2(0, u, false) }

// AOTWord is the int v if it is one from 0 to 1<<64 - 1 that is not held in a
// Value.
func AOTWord(v Value) (uint64, bool) {
	if v.O == nil || v.O.ObType != &PyLong_Type {
		return 0, false
	}
	b := asLong(v).big
	return b.Uint64(), b.IsUint64()
}

// AOTLowWord is the low 64 bits of the int v that is not held in a Value.
func AOTLowWord(v Value) (uint64, bool) {
	if v.O == nil || v.O.ObType != &PyLong_Type {
		return 0, false
	}
	b := asLong(v).big
	low := uint64(b.Bits()[0])
	if b.Sign() < 0 {
		low = -low
	}
	return low, true
}

// longIsFew reports whether the int v has at most longFew words.
func longIsFew(v Value) bool {
	_, b := longValue(v)
	return b == nil || len(b.Bits()) <= longFew
}

// absCmp compares x and y: -1, 0 or 1.
func absCmp(x, y []big.Word) int {
	switch {
	case len(x) < len(y):
		return -1
	case len(x) > len(y):
		return 1
	}
	for i := len(x) - 1; i >= 0; i-- {
		switch {
		case x[i] < y[i]:
			return -1
		case x[i] > y[i]:
			return 1
		}
	}
	return 0
}

// longSum returns a + b, or a - b for minus.
func longSum(a, b Value, minus bool) Value {
	var xb, yb [1]big.Word
	x, neg := longAbs(a, &xb)
	y, other := longAbs(b, &yb)
	other = other != minus
	if len(x) > longFew || len(y) > longFew {
		l, _ := newLongWords(1)
		if minus {
			l.big.Sub(longBig(a), longBig(b))
		} else {
			l.big.Add(longBig(a), longBig(b))
		}
		return longBigDone(l)
	}
	if neg == other {
		return absAdd(x, y, neg)
	}
	switch absCmp(x, y) {
	case 0:
		return MakeInt(0)
	case -1:
		return absSub(y, x, !neg)
	}
	return absSub(x, y, neg)
}

// longBigDone returns the int l, whose value math/big has computed.
func longBigDone(l *LongObject) Value {
	if l.big.IsInt64() {
		return MakeInt(l.big.Int64())
	}
	return Value{O: &l.Object}
}

// absAdd returns x + y, or -(x + y) for neg.
func absAdd(x, y []big.Word, neg bool) Value {
	if len(x) < len(y) {
		x, y = y, x
	}
	if len(x) == 1 && len(y) == 1 {
		lo, hi := bits.Add64(uint64(x[0]), uint64(y[0]), 0)
		return longFrom2(hi, lo, neg)
	}
	l, z := newLongWords(len(x))
	c := uint(0)
	z = z[:len(x)]
	for i := range y {
		var s uint
		s, c = bits.Add(uint(x[i]), uint(y[i]), c)
		z[i] = big.Word(s)
	}
	for i := len(y); i < len(x); i++ {
		var s uint
		s, c = bits.Add(uint(x[i]), 0, c)
		z[i] = big.Word(s)
	}
	if c != 0 { // seldom: the sum has a word more
		more, w := newLongWords(len(x) + 1)
		copy(w, z)
		w[len(x)] = 1
		l, z = more, w
	}
	return longDone(l, z, neg)
}

// absSub returns x - y, or -(x - y) for neg, for x > y.
func absSub(x, y []big.Word, neg bool) Value {
	if len(x) == 1 {
		return longFrom2(0, uint64(x[0]-y[0]), neg)
	}
	l, z := newLongWords(len(x))
	c := uint(0)
	z = z[:len(x)]
	for i := range y {
		var s uint
		s, c = bits.Sub(uint(x[i]), uint(y[i]), c)
		z[i] = big.Word(s)
	}
	for i := len(y); i < len(x); i++ {
		var s uint
		s, c = bits.Sub(uint(x[i]), 0, c)
		z[i] = big.Word(s)
	}
	return longDone(l, z, neg)
}

// longProduct returns a * b, and false when one of them has more than longFew
// words.
func longProduct(a, b Value) (Value, bool) {
	var xb, yb [1]big.Word
	x, xn := longAbs(a, &xb)
	y, yn := longAbs(b, &yb)
	neg := xn != yn
	switch {
	case len(x) > longFew || len(y) > longFew:
		return NULL, false
	case len(x) == 1 && len(y) == 1:
		hi, lo := bits.Mul64(uint64(x[0]), uint64(y[0]))
		return longFrom2(hi, lo, neg), true
	}
	if len(x) < len(y) {
		x, y = y, x
	}
	size := len(x) + len(y)
	if bits.LeadingZeros(uint(x[len(x)-1]))+bits.LeadingZeros(uint(y[len(y)-1])) >= bits.UintSize {
		size-- // the highest word would be 0
	}
	l, z := newLongWords(size)
	for i, yi := range y {
		row := z[i:]
		row = row[:len(x)]
		c := uint(0)
		for j, xj := range x {
			hi, lo := bits.Mul(uint(xj), uint(yi))
			lo, carry := bits.Add(lo, uint(row[j]), 0)
			hi += carry
			lo, carry = bits.Add(lo, c, 0)
			c = hi + carry
			row[j] = big.Word(lo)
		}
		if i+len(x) < size {
			z[i+len(x)] = big.Word(c)
		}
	}
	return longDone(l, z, neg), true
}

// longDivmod computes a // b and a % b for b != 0, into those of pdiv and pmod
// that are not nil. It returns false, with nothing done, when one of them has
// more than longFew words.
func longDivmod(a, b Value, pdiv, pmod *Value) bool {
	var xb, yb [1]big.Word
	x, xn := longAbs(a, &xb)
	y, yn := longAbs(b, &yb)
	if len(x) > longFew || len(y) > longFew {
		return false
	}
	// The quotient towards zero, and the remainder with the sign of a. Where
	// the signs differ and there is a remainder, the floor is one below it.
	var q [longFew + 1]big.Word
	var r [longFew + 1]big.Word
	nq := absDivide(q[:], r[:], x, y)
	if xn != yn && !absZero(r[:len(y)]) {
		for i := range q {
			q[i]++
			if q[i] != 0 {
				break
			}
		}
		nq++
		c := uint(0)
		for i := range y {
			var s uint
			s, c = bits.Sub(uint(y[i]), uint(r[i]), c)
			r[i] = big.Word(s)
		}
	}
	if pdiv != nil {
		*pdiv = longOfWords(q[:nq], xn != yn)
	}
	if pmod != nil {
		*pmod = longOfWords(r[:len(y)], yn)
	}
	return true
}

func absZero(x []big.Word) bool {
	for _, w := range x {
		if w != 0 {
			return false
		}
	}
	return true
}

// longOfWords returns the int whose absolute value is x, which it copies.
func longOfWords(x []big.Word, neg bool) Value {
	n := len(x)
	for n > 0 && x[n-1] == 0 {
		n--
	}
	switch n {
	case 0:
		return MakeInt(0)
	case 1:
		return longFrom2(0, uint64(x[0]), neg)
	}
	l, z := newLongWords(n)
	copy(z, x[:n])
	return longDone(l, z, neg)
}

// absDivide divides x by y, whose highest word is not 0. It writes the quotient
// to q and the remainder to the first len(y) words of r, which are all 0 and
// have room for a word more than x, and returns the most words of the quotient:
// Knuth, The Art of Computer Programming, volume 2, 4.3.1, algorithm D.
func absDivide(q, r, x, y []big.Word) int {
	n, m := len(y), len(x)-len(y)
	if m < 0 {
		copy(r, x)
		return 0
	}
	if n == 1 {
		rest := uint(0)
		for i := len(x) - 1; i >= 0; i-- {
			var d uint
			d, rest = bits.Div(rest, uint(x[i]), uint(y[0]))
			q[i] = big.Word(d)
		}
		r[0] = big.Word(rest)
		return len(x)
	}
	// Both are shifted so that the highest bit of y is set.
	shift := uint(bits.LeadingZeros(uint(y[n-1])))
	back := bits.UintSize - shift // a shift by that many bits gives 0 for shift 0
	var ybuf [longFew]big.Word
	v := ybuf[:n]
	for i := n - 1; i > 0; i-- {
		v[i] = y[i]<<shift | y[i-1]>>back
	}
	v[0] = y[0] << shift
	u := r[:len(x)+1]
	u[len(x)] = x[len(x)-1] >> back
	for i := len(x) - 1; i > 0; i-- {
		u[i] = x[i]<<shift | x[i-1]>>back
	}
	u[0] = x[0] << shift

	top, next := uint(v[n-1]), uint(v[n-2])
	for j := m; j >= 0; j-- {
		high, second, third := uint(u[j+n]), uint(u[j+n-1]), uint(u[j+n-2])
		if high == 0 && second < top {
			continue // the digit is 0
		}
		digit, rest, over := uint(math.MaxUint), uint(0), false
		if high < top {
			digit, rest = bits.Div(high, second, top)
		} else { // high == top
			var c uint
			rest, c = bits.Add(second, top, 0)
			over = c != 0
		}
		for !over {
			hi, lo := bits.Mul(digit, next)
			if hi < rest || hi == rest && lo <= third {
				break
			}
			digit--
			var c uint
			rest, c = bits.Add(rest, top, 0)
			over = c != 0
		}
		// u -= digit * v at j.
		part := u[j : j+n+1]
		c := uint(0)
		for i, vi := range v {
			hi, lo := bits.Mul(digit, uint(vi))
			lo, carry := bits.Add(lo, c, 0)
			hi += carry
			s, borrow := bits.Sub(uint(part[i]), lo, 0)
			part[i] = big.Word(s)
			c = hi + borrow
		}
		s, borrow := bits.Sub(uint(part[n]), c, 0)
		part[n] = big.Word(s)
		if borrow != 0 { // seldom: the digit was one too large
			digit--
			c = 0
			for i, vi := range v {
				var s uint
				s, c = bits.Add(uint(part[i]), uint(vi), c)
				part[i] = big.Word(s)
			}
			part[n] += big.Word(c)
		}
		q[j] = big.Word(digit)
	}
	for i := range n {
		u[i] = u[i]>>shift | u[i+1]<<back
	}
	return m + 1
}

// longShiftLeft returns a << shift, and false when the result has more words
// than longFew.
func longShiftLeft(a Value, shift int64) (Value, bool) {
	var xb [1]big.Word
	x, neg := longAbs(a, &xb)
	if shift > longFew*bits.UintSize || len(x) > longFew {
		return NULL, false
	}
	size := (len(x)*bits.UintSize - bits.LeadingZeros(uint(x[len(x)-1])) + int(shift) + bits.UintSize - 1) / bits.UintSize
	if size > longFew {
		return NULL, false
	}
	l, z := newLongWords(size)
	words, up := int(shift/bits.UintSize), uint(shift%bits.UintSize)
	for i, w := range x {
		z[i+words] |= w << up
		if i+words+1 < size {
			z[i+words+1] = w >> (bits.UintSize - up)
		}
	}
	return longDone(l, z, neg), true
}

// longShiftRight returns a >> shift for a >= 0, and false for another a or one
// of more than longFew words.
func longShiftRight(a Value, shift int64) (Value, bool) {
	var xb [1]big.Word
	x, neg := longAbs(a, &xb)
	if neg || len(x) > longFew {
		return NULL, false
	}
	if shift >= int64(len(x))*bits.UintSize {
		return MakeInt(0), true
	}
	x = x[shift/bits.UintSize:]
	down := uint(shift % bits.UintSize)
	if len(x) == 1 {
		return longFrom2(0, uint64(x[0]>>down), false), true
	}
	if len(x) == 2 {
		return longFrom2(uint64(x[1]>>down), uint64(x[0]>>down|x[1]<<(bits.UintSize-down)), false), true
	}
	l, z := newLongWords(len(x))
	for i := range x {
		z[i] = x[i] >> down
		if i+1 < len(x) {
			z[i] |= x[i+1] << (bits.UintSize - down)
		}
	}
	return longDone(l, z, false), true
}

// longBits returns a & b, a | b or a ^ b, as op is '&', '|' or '^', of two ints
// that are not negative and have at most longFew words, and false for others.
func longBits(op byte, a, b Value) (Value, bool) {
	var xb, yb [1]big.Word
	x, xn := longAbs(a, &xb)
	y, yn := longAbs(b, &yb)
	if xn || yn || len(x) > longFew || len(y) > longFew {
		return NULL, false
	}
	if len(x) < len(y) {
		x, y = y, x
	}
	if op == '&' {
		x = x[:len(y)]
	}
	if len(x) == 1 {
		w, v := uint64(x[0]), uint64(y[0])
		switch op {
		case '&':
			w &= v
		case '|':
			w |= v
		default:
			w ^= v
		}
		return longFrom2(0, w, false), true
	}
	l, z := newLongWords(len(x))
	copy(z, x)
	for i, w := range y {
		switch op {
		case '&':
			z[i] &= w
		case '|':
			z[i] |= w
		default:
			z[i] ^= w
		}
	}
	return longDone(l, z, false), true
}

// longHashWords is the absolute value of x modulo _PyHASH_MODULUS, which is
// 2**61 - 1: 2**64 is 8 there, so a word goes up by a rotation of 61 bits.
func longHashWords(x []big.Word) uint64 {
	const m = _PyHASH_MODULUS
	h := uint64(0)
	for i := len(x) - 1; i >= 0; i-- {
		w := uint64(x[i])
		h = (h<<3)&m | h>>58
		h += w&m + w>>61
		h = h&m + h>>61
		if h >= m {
			h -= m
		}
	}
	return h
}
