// The notice of Modules/_decimal/libmpdec (the same text heads each of its C files, as mpdecimal.c has it):
/*
 * Copyright (c) 2008-2020 Stefan Krah. All rights reserved.
 *
 * Redistribution and use in source and binary forms, with or without
 * modification, are permitted provided that the following conditions
 * are met:
 *
 * 1. Redistributions of source code must retain the above copyright
 *    notice, this list of conditions and the following disclaimer.
 *
 * 2. Redistributions in binary form must reproduce the above copyright
 *    notice, this list of conditions and the following disclaimer in the
 *    documentation and/or other materials provided with the distribution.
 *
 * THIS SOFTWARE IS PROVIDED BY THE AUTHOR AND CONTRIBUTORS "AS IS" AND
 * ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT LIMITED TO, THE
 * IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR A PARTICULAR PURPOSE
 * ARE DISCLAIMED.  IN NO EVENT SHALL THE AUTHOR OR CONTRIBUTORS BE LIABLE
 * FOR ANY DIRECT, INDIRECT, INCIDENTAL, SPECIAL, EXEMPLARY, OR CONSEQUENTIAL
 * DAMAGES (INCLUDING, BUT NOT LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS
 * OR SERVICES; LOSS OF USE, DATA, OR PROFITS; OR BUSINESS INTERRUPTION)
 * HOWEVER CAUSED AND ON ANY THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT
 * LIABILITY, OR TORT (INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY
 * OUT OF THE USE OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF
 * SUCH DAMAGE.
 */

// Translates the coefficient arithmetic of basearith.c and the decimal
// shifting of mpdecimal.c in the CONFIG_64 configuration: a coefficient is a
// non-negative integer in radix MPD_RADIX = 10**19, as a little-endian
// vector of 64-bit words.
//
// orochi: coefficients are immutable (every operation returns a fresh
// value, where C writes through a result pointer that may alias an operand).
// A value below MPD_RADIX is kept inline in `small`; larger values are a
// word slice of at least two words whose top word is non-zero. The double-word
// arithmetic of typearith.h uses math/bits.
package mpdec

import (
	"math/big"
	"math/bits"
	"strings"
	"sync"
)

const (
	radix   = MPD_RADIX
	rdigits = MPD_RDIGITS
)

type coefficient struct {
	small uint64   // the value when w == nil; always < radix
	w     []uint64 // words, least significant first, len >= 2, top word != 0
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

// maxCoefficientDigits bounds the size of a coefficient the implementation
// is willing to allocate; larger requests fail like a failed malloc in
// libmpdec (MPD_Malloc_error, MemoryError in _decimal).
const maxCoefficientDigits = int64(500_000_000)

// coeffSmall returns the coefficient with value x (any uint64).
func coeffSmall(x uint64) coefficient {
	if x < radix {
		return coefficient{small: x}
	}
	return coefficient{w: []uint64{x - radix, 1}}
}

// coeffFromWords takes ownership of w (least significant word first,
// possibly with leading zero words).
func coeffFromWords(w []uint64) coefficient {
	n := len(w)
	for n > 0 && w[n-1] == 0 {
		n--
	}
	switch n {
	case 0:
		return coefficient{}
	case 1:
		return coefficient{small: w[0]}
	}
	return coefficient{w: w[:n:n]}
}

// view returns the words of c; zero has no words. buf provides the storage
// for the one-word case.
func (c coefficient) view(buf *[1]uint64) []uint64 {
	if c.w != nil {
		return c.w
	}
	if c.small == 0 {
		return nil
	}
	buf[0] = c.small
	return buf[:1]
}

func (c coefficient) isZero() bool { return c.w == nil && c.small == 0 }

// lowWord is the least significant word.
func (c coefficient) lowWord() uint64 {
	if c.w != nil {
		return c.w[0]
	}
	return c.small
}

func (c coefficient) isOdd() bool { return c.lowWord()&1 != 0 }

// lsd is the least significant decimal digit.
func (c coefficient) lsd() uint64 { return c.lowWord() % 10 }

func (c coefficient) cmp(d coefficient) int {
	if c.w == nil && d.w == nil {
		switch {
		case c.small < d.small:
			return -1
		case c.small > d.small:
			return 1
		}
		return 0
	}
	if c.w == nil {
		return -1
	}
	if d.w == nil {
		return 1
	}
	return cmpWords(c.w, d.w)
}

func cmpWords(u, v []uint64) int {
	if len(u) != len(v) {
		if len(u) < len(v) {
			return -1
		}
		return 1
	}
	for i := len(u) - 1; i >= 0; i-- {
		if u[i] != v[i] {
			if u[i] < v[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}

// smallDigits is mpd_word_digits(): the decimal digits of a word.
func smallDigits(x uint64) int64 {
	// An int of n bits has floor(n * log10(2)) decimal digits or one more, and
	// 1233/4096 is close enough to log10(2) for n <= 64. x|1 makes 0 a digit,
	// and no power of ten but the first is odd.
	x |= 1
	n := bits.Len64(x) * 1233 >> 12
	if x >= mpdPow10[n] {
		n++
	}
	return int64(n)
}

// coeffDigits is the number of decimal digits of c (1 for zero).
func coeffDigits(c coefficient) int64 {
	if c.w == nil {
		return smallDigits(c.small)
	}
	return int64(len(c.w)-1)*rdigits + smallDigits(c.w[len(c.w)-1])
}

// digitsToWords is the word count of a coefficient with the given digits.
func digitsToWords(digits int64) int64 {
	return (digits + rdigits - 1) / rdigits
}

// ---------------------------------------------------------------------------
// Word-vector primitives (basearith.c). All results are fresh slices.

// addWords is _mpd_baseadd() on vectors with len(u) >= len(v); the result has
// len(u)+1 words.
func addWords(wk *Work, u, v []uint64) []uint64 {
	if len(u) < len(v) {
		u, v = v, u
	}
	w := make([]uint64, len(u)+1)
	if wk != nil {
		wk.did(len(u) * copyCost)
		copy(w, u)
		addInPlace(wk, w, 0, v)
		return w
	}
	var carry uint64
	i := 0
	for ; i < len(v); i++ {
		s, c := bits.Add64(u[i], v[i], carry)
		if c != 0 || s >= radix {
			s -= radix
			carry = 1
		} else {
			carry = 0
		}
		w[i] = s
	}
	for ; i < len(u); i++ {
		s := u[i] + carry
		if s >= radix {
			s -= radix
			carry = 1
		} else {
			carry = 0
		}
		w[i] = s
	}
	w[i] = carry
	return w
}

// subWords is _mpd_basesub(): u - v for u >= v, len(w) = len(u).
func subWords(wk *Work, u, v []uint64) []uint64 {
	w := make([]uint64, len(u))
	if wk != nil {
		wk.did(len(u) * copyCost)
		copy(w, u)
		subInPlace(wk, w, 0, v)
		return w
	}
	var borrow uint64
	i := 0
	for ; i < len(v); i++ {
		t := v[i] + borrow
		if u[i] < t {
			w[i] = u[i] + radix - t
			borrow = 1
		} else {
			w[i] = u[i] - t
			borrow = 0
		}
	}
	for ; i < len(u); i++ {
		if u[i] < borrow {
			w[i] = u[i] + radix - borrow
			borrow = 1
		} else {
			w[i] = u[i] - borrow
			borrow = 0
		}
	}
	return w
}

// subInPlace subtracts v from u (u >= v) at word offset off.
func subInPlace(wk *Work, u []uint64, off int, v []uint64) {
	for wk != nil && len(v) > loopPiece {
		// A borrow goes on into the words that the next pieces subtract from.
		subInPlace(wk, u, off, v[:loopPiece])
		off, v = off+loopPiece, v[loopPiece:]
	}
	wk.did(len(v) * addCost)
	var borrow uint64
	i := 0
	for ; i < len(v); i++ {
		t := v[i] + borrow
		if u[off+i] < t {
			u[off+i] = u[off+i] + radix - t
			borrow = 1
		} else {
			u[off+i] -= t
			borrow = 0
		}
	}
	for ; borrow != 0 && off+i < len(u); i++ {
		if u[off+i] < borrow {
			u[off+i] = u[off+i] + radix - borrow
			borrow = 1
		} else {
			u[off+i] -= borrow
			borrow = 0
		}
	}
}

// addInPlace adds v to u at word offset off; the sum must fit.
func addInPlace(wk *Work, u []uint64, off int, v []uint64) {
	for wk != nil && len(v) > loopPiece {
		// A carry goes on into the words that the next pieces are added to.
		addInPlace(wk, u, off, v[:loopPiece])
		off, v = off+loopPiece, v[loopPiece:]
	}
	wk.did(len(v) * addCost)
	var carry uint64
	i := 0
	for ; i < len(v); i++ {
		s, c := bits.Add64(u[off+i], v[i], carry)
		if c != 0 || s >= radix {
			s -= radix
			carry = 1
		} else {
			carry = 0
		}
		u[off+i] = s
	}
	for ; carry != 0 && off+i < len(u); i++ {
		s := u[off+i] + carry
		if s >= radix {
			s -= radix
			carry = 1
		} else {
			carry = 0
		}
		u[off+i] = s
	}
}

// mulWordsShort is _mpd_shortmul(): u * v for a single word v < radix.
func mulWordsShort(wk *Work, u []uint64, v uint64) []uint64 {
	w := make([]uint64, len(u)+1)
	if wk != nil {
		mulWork(wk, w, u, v)
		return w
	}
	var carry uint64
	for i, x := range u {
		hi, lo := bits.Mul64(x, v)
		var c uint64
		lo, c = bits.Add64(lo, carry, 0)
		hi += c
		carry, w[i] = bits.Div64(hi, lo, radix)
	}
	w[len(u)] = carry
	return w
}

// mulWork sets the len(u)+1 words of w to u * v in pieces.
func mulWork(wk *Work, w, u []uint64, v uint64) {
	var carry uint64
	for i := 0; i < len(u); {
		for end := wk.next(i, len(u), divCost); i < end; i++ {
			hi, lo := bits.Mul64(u[i], v)
			lo, c := bits.Add64(lo, carry, 0)
			carry, w[i] = bits.Div64(hi+c, lo, radix)
		}
	}
	w[len(u)] = carry
}

// baseMul is _mpd_basemul(): schoolbook multiplication, len(w) = len(u)+len(v).
// Each output word accumulates its column in a 192-bit register and reduces
// it once.
func baseMul(wk *Work, w, u, v []uint64) {
	n := len(u) + len(v) - 1
	piece := n
	if wk != nil {
		piece = max(loopPiece/min(len(u), len(v)), 1)
	}
	var c0, c1 uint64
	for k := 0; k < n; k += piece {
		wk.did(piece * (min(len(u), len(v))*mulCost + divCost))
		c0, c1 = baseMulColumns(w, u, v, k, min(k+piece, n), c0, c1)
	}
	w[n] = c0
}

// baseMulColumns computes the words from k up to end of the product, with the
// carry c0, c1 into the first of them, and returns the carry out.
func baseMulColumns(w, u, v []uint64, k, end int, c0, c1 uint64) (uint64, uint64) {
	m, n := len(u), len(v)
	for ; k < end; k++ {
		a0, a1, a2 := c0, c1, uint64(0)
		lo := 0
		if k >= n {
			lo = k - n + 1
		}
		hi := k
		if hi > m-1 {
			hi = m - 1
		}
		for i := lo; i <= hi; i++ {
			ph, pl := bits.Mul64(u[i], v[k-i])
			var c uint64
			a0, c = bits.Add64(a0, pl, 0)
			a1, c = bits.Add64(a1, ph, c)
			a2 += c
		}
		q1, r1 := bits.Div64(a2, a1, radix)
		q0, r0 := bits.Div64(r1, a0, radix)
		w[k] = r0
		c0, c1 = q0, q1
	}
	return c0, c1
}

// mulWords2 sets the four words of w to the product of two numbers of two
// words, which is what the default precision needs. No column has a part above
// 2**128 there, and only that in the middle may have a quotient above 2**64.
func mulWords2(w []uint64, u0, u1, v0, v1 uint64) {
	_ = w[3]
	hi, lo := bits.Mul64(u0, v0)
	carry, r := bits.Div64(hi, lo, radix)
	w[0] = r

	hi, lo = bits.Mul64(u0, v1)
	h, l := bits.Mul64(u1, v0)
	lo, c := bits.Add64(lo, l, 0)
	hi += h + c
	lo, c = bits.Add64(lo, carry, 0)
	hi += c
	var top uint64
	if hi >= radix {
		hi -= radix
		top = 1
	}
	carry, w[1] = bits.Div64(hi, lo, radix)

	hi, lo = bits.Mul64(u1, v1)
	lo, c = bits.Add64(lo, carry, 0)
	w[3], w[2] = bits.Div64(hi+top+c, lo, radix)
}

// karatsubaCutoff is the size below which schoolbook multiplication beats
// Karatsuba (libmpdec: MPD_KARATSUBA_BASECASE = 16 for its slower inner loop;
// measured with BenchmarkMul).
const karatsubaCutoff = 128

// trimWords removes high zero words.
func trimWords(w []uint64) []uint64 {
	n := len(w)
	for n > 0 && w[n-1] == 0 {
		n--
	}
	return w[:n]
}

// mulWordsKaratsuba multiplies two normalized vectors (len(u) >= len(v) >=
// karatsubaCutoff) in the manner of _mpd_kmul(); the result has len(u)+len(v)
// words.
func mulWordsKaratsuba(wk *Work, u, v []uint64) []uint64 {
	if len(u) < len(v) {
		u, v = v, u
	}
	w := make([]uint64, len(u)+len(v))
	if len(v) < karatsubaCutoff {
		baseMul(wk, w, u, v)
		return w
	}
	h := (len(u) + 1) / 2
	if len(v) <= h {
		// Unbalanced: u = u1*B**h + u0, so u*v = u0*v + (u1*v)*B**h.
		u0 := trimWords(u[:h])
		u1 := trimWords(u[h:])
		if len(u0) > 0 {
			p := mulWordsDispatch(wk, u0, v)
			addInPlace(wk, w, 0, p)
		}
		if len(u1) > 0 {
			p := mulWordsDispatch(wk, u1, v)
			addInPlace(wk, w, h, p)
		}
		return w
	}
	u0 := trimWords(u[:h])
	u1 := u[h:]
	v0 := trimWords(v[:h])
	v1 := v[h:]
	var z0, z2 []uint64
	if len(u0) > 0 && len(v0) > 0 {
		z0 = trimWords(mulWordsDispatch(wk, u0, v0))
	}
	z2 = trimWords(mulWordsDispatch(wk, u1, v1))
	su := trimWords(addWords(wk, u0, u1))
	sv := trimWords(addWords(wk, v0, v1))
	z1 := mulWordsDispatch(wk, su, sv)
	z1 = trimWords(z1)
	// z1 = (u0+u1)(v0+v1) - z0 - z2
	t := make([]uint64, len(z1)+1)
	copy(t, z1)
	if len(z0) > 0 {
		subInPlace(wk, t, 0, z0)
	}
	if len(z2) > 0 {
		subInPlace(wk, t, 0, z2)
	}
	t = trimWords(t)
	if len(z0) > 0 {
		addInPlace(wk, w, 0, z0)
	}
	if len(t) > 0 {
		addInPlace(wk, w, h, t)
	}
	if len(z2) > 0 {
		addInPlace(wk, w, 2*h, z2)
	}
	return w
}

// mulWordsDispatch multiplies two non-empty vectors; the result has
// len(u)+len(v) words (possibly with high zeros).
func mulWordsDispatch(wk *Work, u, v []uint64) []uint64 {
	if len(u) < len(v) {
		u, v = v, u
	}
	if len(v) == 1 {
		r := mulWordsShort(wk, u, v[0])
		return r
	}
	if len(u) == 2 {
		w := make([]uint64, 4)
		mulWords2(w, u[0], u[1], v[0], v[1])
		return w
	}
	if len(v) < karatsubaCutoff {
		w := make([]uint64, len(u)+len(v))
		if wk == nil {
			w[len(w)-1], _ = baseMulColumns(w, u, v, 0, len(w)-1, 0, 0)
			return w
		}
		baseMul(wk, w, u, v)
		return w
	}
	if fntWorthwhile(len(u), len(v)) {
		return mulWordsFNT(wk, u, v)
	}
	return mulWordsKaratsuba(wk, u, v)
}

// ---------------------------------------------------------------------------
// Division.

// divWordsShort is _mpd_shortdiv(): u / v for a single word v, returning the
// quotient and the remainder.
func divWordsShort(wk *Work, u []uint64, v uint64) ([]uint64, uint64) {
	q := make([]uint64, len(u))
	return q, divWordsShortTo(wk, q, u, v)
}

// divWordsShortTo sets the len(u) words of q, which may be u, to u / v, and
// returns the remainder.
func divWordsShortTo(wk *Work, q, u []uint64, v uint64) uint64 {
	if wk != nil {
		return divWork(wk, q, u, v)
	}
	var r uint64
	for i := len(u) - 1; i >= 0; i-- {
		hi, lo := bits.Mul64(r, radix)
		var c uint64
		lo, c = bits.Add64(lo, u[i], 0)
		hi += c
		q[i], r = bits.Div64(hi, lo, v)
	}
	return r
}

// divWork is divWordsShortTo in pieces.
func divWork(wk *Work, q, u []uint64, v uint64) uint64 {
	var r uint64
	for i := len(u) - 1; i >= 0; {
		// The pieces are counted from the most significant word.
		for end := len(u) - wk.next(len(u)-1-i, len(u), divCost); i >= end; i-- {
			hi, lo := bits.Mul64(r, radix)
			lo, c := bits.Add64(lo, u[i], 0)
			q[i], r = bits.Div64(hi+c, lo, v)
		}
	}
	return r
}

// divModWordsBase is _mpd_basedivmod(): Knuth's algorithm D in radix 10**19.
// len(v) >= 2, len(u) >= len(v), v normalized (top word non-zero).
func divModWordsBase(wk *Work, u, v []uint64) (q, r []uint64) {
	q, r, d := divWordsBase(wk, u, v)
	if d == 1 {
		return q, append([]uint64(nil), r...)
	}
	if len(u) <= 3*len(v) {
		divWordsShortTo(wk, r, r, d)
		return q, r
	}
	// Not in the memory of r, which is much more.
	r, _ = divWordsShort(wk, r, d)
	return q, r
}

// divWordsBase is divModWordsBase without the last step: r, which has len(v)
// words, is d times the remainder.
func divWordsBase(wk *Work, u, v []uint64) (q, r []uint64, d uint64) {
	n := len(v)
	m := len(u) - n
	// Normalize so that the top word of v is at least radix/2.
	d = radix / (v[n-1] + 1)
	var un, vn []uint64
	if d == 1 {
		un = make([]uint64, len(u)+1)
		copy(un, u)
		vn = v
	} else {
		un = mulWordsShort(wk, u, d)
		vn = mulWordsShort(wk, v, d)[:n]
	}
	q = make([]uint64, m+1)
	j := m
	if wk != nil {
		for piece := loopPiece/n + 1; j >= piece; j -= piece {
			wk.did(piece * n * divCost)
			divRows(q, un, vn, j, j-piece+1)
		}
		wk.did((j + 1) * n * divCost)
	}
	divRows(q, un, vn, j, 0)
	return q, un[:n], d
}

// divRows computes the words from q[j] down to q[end] of the quotient, and
// subtracts their products with vn from un.
func divRows(q, un, vn []uint64, j, end int) {
	n := len(vn)
	vtop := vn[n-1]
	vsec := vn[n-2]
	for ; j >= end; j-- {
		u2, u1, u0 := un[j+n], un[j+n-1], un[j+n-2]
		var qhat, rhat uint64
		rhatBig := false
		if u2 >= vtop {
			// u2 == vtop: qhat = radix-1, rhat = u1 + vtop (may be >= radix).
			var c uint64
			qhat = radix - 1
			rhat, c = bits.Add64(u1, vtop, 0)
			if c != 0 || rhat >= radix {
				rhatBig = true
			}
		} else {
			hi, lo := bits.Mul64(u2, radix)
			var c uint64
			lo, c = bits.Add64(lo, u1, 0)
			hi += c
			qhat, rhat = bits.Div64(hi, lo, vtop)
		}
		for !rhatBig {
			// while qhat*vsec > rhat*radix + u0
			ph, pl := bits.Mul64(qhat, vsec)
			rh, rl := bits.Mul64(rhat, radix)
			var c uint64
			rl, c = bits.Add64(rl, u0, 0)
			rh += c
			if ph > rh || (ph == rh && pl > rl) {
				qhat--
				rhat, c = bits.Add64(rhat, vtop, 0)
				if c != 0 || rhat >= radix {
					rhatBig = true
				}
			} else {
				break
			}
		}
		// Multiply and subtract: un[j..j+n] -= qhat * vn.
		var carry, borrow uint64
		for i := 0; i < n; i++ {
			hi, lo := bits.Mul64(qhat, vn[i])
			var c uint64
			lo, c = bits.Add64(lo, carry, 0)
			hi += c
			var pl uint64
			carry, pl = bits.Div64(hi, lo, radix)
			t := pl + borrow
			if un[j+i] < t {
				un[j+i] = un[j+i] + radix - t
				borrow = 1
			} else {
				un[j+i] -= t
				borrow = 0
			}
		}
		t := carry + borrow
		if un[j+n] < t {
			// qhat was one too large: add back.
			un[j+n] = un[j+n] + radix - t
			qhat--
			var c uint64
			for i := 0; i < n; i++ {
				s, c1 := bits.Add64(un[j+i], vn[i], c)
				if c1 != 0 || s >= radix {
					s -= radix
					c = 1
				} else {
					c = 0
				}
				un[j+i] = s
			}
			un[j+n] = (un[j+n] + c) % radix
		} else {
			un[j+n] -= t
		}
		q[j] = qhat
	}
}

// quoRemCoeff divides non-negative coefficients (b != 0).
func quoRemCoeff(wk *Work, a, b coefficient) (q, r coefficient) {
	if a.w == nil && b.w == nil {
		return coefficient{small: a.small / b.small}, coefficient{small: a.small % b.small}
	}
	if b.w == nil {
		qw, rem := divWordsShort(wk, a.w, b.small)
		return coeffFromWords(qw), coefficient{small: rem}
	}
	if a.w == nil || cmpWords(a.w, b.w) < 0 {
		return coefficient{}, a
	}
	if len(a.w) == 2 {
		return quoRemWords2(a.w, b.w)
	}
	if len(b.w) <= bzCutoff {
		qw, rw := divModWordsBase(wk, a.w, b.w)
		return coeffFromWords(qw), coeffFromWords(rw)
	}
	qw, rw := divWordsDispatch(wk, a.w, b.w)
	return coeffFromWords(qw), coeffFromWords(rw)
}

// quoRemWords2 is quoRemCoeff for a and b of two words, a >= b: they fit into 128
// bits, and the quotient into a word.
func quoRemWords2(a, b []uint64) (q, r coefficient) {
	ah, al := bits.Mul64(a[1], radix)
	al, c := bits.Add64(al, a[0], 0)
	ah += c
	bh, bl := bits.Mul64(b[1], radix)
	bl, c = bits.Add64(bl, b[0], 0)
	bh += c
	var quo, rh, rl uint64
	if bh == 0 {
		quo, rl = bits.Div64(ah, al, bl)
	} else {
		// The highest 64 bits of b give a quotient that is right or one too large.
		// One less leaves a remainder that is not negative, and below 2*b.
		s := bits.LeadingZeros64(bh)
		quo, _ = bits.Div64(ah>>1, ah<<63|al>>1, bh<<s|bl>>(64-s))
		quo >>= 63 - s
		if quo != 0 {
			quo--
		}
		ph, pl := bits.Mul64(quo, bl)
		rl, c = bits.Sub64(al, pl, 0)
		rh = ah - ph - quo*bh - c
		if rh > bh || rh == bh && rl >= bl {
			quo++
			rl, c = bits.Sub64(rl, bl, 0)
			rh -= bh + c
		}
	}
	if rh == 0 && rl < radix {
		return coefficient{small: quo}, coefficient{small: rl}
	}
	rh, rl = bits.Div64(rh, rl, radix)
	return coefficient{small: quo}, coefficient{w: []uint64{rl, rh}}
}

// quoCoeff returns the quotient of quoRemCoeff, and whether the remainder,
// which it does not compute, is zero.
func quoCoeff(wk *Work, a, b coefficient) (q coefficient, exact bool) {
	if len(b.w) < 2 || len(b.w) > bzCutoff || cmpWords(a.w, b.w) < 0 {
		q, r := quoRemCoeff(wk, a, b)
		return q, r.isZero()
	}
	qw, rw, _ := divWordsBase(wk, a.w, b.w)
	exact = true
	for _, x := range rw {
		if x != 0 {
			exact = false
			break
		}
	}
	return coeffFromWords(qw), exact
}

// ---------------------------------------------------------------------------
// The coefficient operations used by the decimal layer.

func addCoeff(wk *Work, a, b coefficient) coefficient {
	if a.w == nil && b.w == nil {
		s, c := bits.Add64(a.small, b.small, 0)
		if c == 0 && s < radix {
			return coefficient{small: s}
		}
		q, r := bits.Div64(c, s, radix)
		return coefficient{w: []uint64{r, q}}
	}
	var ba, bb [1]uint64
	return coeffFromWords(addWords(wk, a.view(&ba), b.view(&bb)))
}

// subCoeff returns a-b. It requires a >= b.
func subCoeff(wk *Work, a, b coefficient) coefficient {
	if a.w == nil {
		return coefficient{small: a.small - b.small}
	}
	var bb [1]uint64
	return coeffFromWords(subWords(wk, a.w, b.view(&bb)))
}

func mulCoeff(wk *Work, a, b coefficient) coefficient {
	if a.isZero() || b.isZero() {
		return coefficient{}
	}
	if a.w == nil && b.w == nil {
		hi, lo := bits.Mul64(a.small, b.small)
		if hi == 0 && lo < radix {
			return coefficient{small: lo}
		}
		q, r := bits.Div64(hi, lo, radix)
		return coefficient{w: []uint64{r, q}}
	}
	var ba, bb [1]uint64
	return coeffFromWords(mulWordsDispatch(wk, a.view(&ba), b.view(&bb)))
}

// shiftlCoeff appends n decimal zeros (mpd_qshiftl). ok is false when the
// requested coefficient is beyond the implementation's allocation bound.
func shiftlCoeff(wk *Work, a coefficient, n int64) (coefficient, bool) {
	if n == 0 || a.isZero() {
		return a, true
	}
	if n < 0 || n > maxCoefficientDigits {
		return coefficient{}, false
	}
	if a.w == nil && n < rdigits {
		hi, lo := bits.Mul64(a.small, mpdPow10[n])
		if hi == 0 && lo < radix {
			return coefficient{small: lo}, true
		}
	}
	k := int(n / rdigits)
	r := int(n % rdigits)
	var buf [1]uint64
	u := a.view(&buf)
	if r == 0 {
		w := make([]uint64, k+len(u))
		copy(w[k:], u)
		return coeffFromWords(w), true
	}
	if a.w == nil {
		// One word times 10**r: at most two words.
		hi, lo := bits.Mul64(a.small, mpdPow10[r])
		q, rem := bits.Div64(hi, lo, radix)
		w := make([]uint64, k+2)
		w[k] = rem
		w[k+1] = q
		return coeffFromWords(w), true
	}
	w := make([]uint64, k+len(u)+1)
	p := mpdPow10[r]
	if wk != nil {
		mulWork(wk, w[k:], u, p)
		return coeffFromWords(w), true
	}
	var carry uint64
	for i, x := range u {
		hi, lo := bits.Mul64(x, p)
		var c uint64
		lo, c = bits.Add64(lo, carry, 0)
		hi += c
		carry, w[k+i] = bits.Div64(hi, lo, radix)
	}
	w[k+len(u)] = carry
	return coeffFromWords(w), true
}

// digitAt is the decimal digit at position pos (0 is the least significant).
func (c coefficient) digitAt(pos int64) uint64 {
	k := int(pos / rdigits)
	r := int(pos % rdigits)
	var x uint64
	if c.w != nil {
		if k >= len(c.w) {
			return 0
		}
		x = c.w[k]
	} else {
		if k > 0 {
			return 0
		}
		x = c.small
	}
	return (x / mpdPow10[r]) % 10
}

// nonzeroBelow reports whether a digit below position pos is non-zero.
func (c coefficient) nonzeroBelow(pos int64) bool {
	k := int(pos / rdigits)
	r := int(pos % rdigits)
	var buf [1]uint64
	u := c.view(&buf)
	for i := 0; i < k && i < len(u); i++ {
		if u[i] != 0 {
			return true
		}
	}
	if k < len(u) && r > 0 {
		return u[k]%mpdPow10[r] != 0
	}
	return false
}

// roundIndicator is the rounding indicator of libmpdec's right shifts: the
// first discarded digit, incremented when it is 0 or 5 and any later
// discarded digit is non-zero.
func roundIndicator(first uint64, rest bool) uint64 {
	if (first == 0 || first == 5) && rest {
		return first + 1
	}
	return first
}

// shiftrCoeff removes n decimal digits (mpd_qshiftr) and returns libmpdec's
// rounding indicator. adigits is the digit count of a.
func shiftrCoeff(wk *Work, a coefficient, adigits int64, n int64) (coefficient, uint64) {
	if n == 0 || a.isZero() {
		return a, 0
	}
	if n >= adigits {
		if n == adigits {
			return coefficient{}, roundIndicator(a.digitAt(adigits-1), a.nonzeroBelow(adigits-1))
		}
		return coefficient{}, 1
	}
	if a.w == nil {
		// n < adigits <= 19
		d := mpdPow10[n]
		q := a.small / d
		r := a.small % d
		return coefficient{small: q}, roundIndicator(r/mpdPow10[n-1], r%mpdPow10[n-1] != 0)
	}
	k := int(n / rdigits)
	r := int(n % rdigits)
	u := a.w[k:]
	if r == 0 {
		rnd := roundIndicator(a.digitAt(n-1), a.nonzeroBelow(n-1))
		return coeffFromWords(append([]uint64(nil), u...)), rnd
	}
	w := make([]uint64, len(u))
	d := mpdPow10[r]
	m := mpdPow10[rdigits-r]
	// The digits that go are those below d in u[0] and the words before it.
	low, p := u[0]%d, mpdPow10[r-1]
	first := low / p
	rnd := roundIndicator(first, low != first*p || k != 0 && a.nonzeroBelow(int64(k)*rdigits))
	if wk != nil {
		shiftrWork(wk, w, u, d, m)
		return coeffFromWords(w), rnd
	}
	w[0] = u[0] / d
	for i := 1; i < len(u); i++ {
		q := u[i] / d
		w[i-1] += (u[i] - q*d) * m
		w[i] = q
	}
	return coeffFromWords(w), rnd
}

// shiftrWork sets the len(u) words of w to u / d in pieces, where d * m is
// the radix.
func shiftrWork(wk *Work, w, u []uint64, d, m uint64) {
	w[0] = u[0] / d
	for i := 1; i < len(u); {
		for end := wk.next(i, len(u), divCost); i < end; i++ {
			q := u[i] / d
			w[i-1] += (u[i] - q*d) * m
			w[i] = q
		}
	}
}

func incrCoeff(wk *Work, a coefficient) coefficient {
	return addCoeff(wk, a, coefficient{small: 1})
}

// trailingZerosCoeff is mpd_trail_zeros(): the number of trailing decimal
// zeros of a non-zero coefficient.
func trailingZerosCoeff(a coefficient, adigits int64) int64 {
	if a.isZero() {
		return 0
	}
	var buf [1]uint64
	u := a.view(&buf)
	var n int64
	i := 0
	for u[i] == 0 {
		n += rdigits
		i++
	}
	x := u[i]
	for x%10 == 0 {
		x /= 10
		n++
	}
	return n
}

// isAllNines reports whether every digit of the coefficient is 9.
func (c coefficient) isAllNines() bool {
	if c.isZero() {
		return false
	}
	var buf [1]uint64
	u := c.view(&buf)
	for i := 0; i < len(u)-1; i++ {
		if u[i] != radix-1 {
			return false
		}
	}
	top := u[len(u)-1]
	return top == mpdPow10[smallDigits(top)]-1
}

// isPow10 is mpd_coeff_ispow10(): the coefficient is 1 followed by zeros.
func (c coefficient) isPow10() bool {
	if c.isZero() {
		return false
	}
	var buf [1]uint64
	u := c.view(&buf)
	for i := 0; i < len(u)-1; i++ {
		if u[i] != 0 {
			return false
		}
	}
	top := u[len(u)-1]
	return top == mpdPow10[smallDigits(top)-1]
}

// ---------------------------------------------------------------------------
// Conversions.

// digits returns the decimal digits ("0" for zero).
func (c coefficient) digits(wk *Work) string {
	if c.w == nil {
		return u64String(c.small)
	}
	n := len(c.w)
	if n <= 2 {
		// The default precision: one allocation, that of the string.
		var buf [2 * rdigits]byte
		i := len(buf)
		for x := c.w[0]; i > rdigits; x /= 10 {
			i--
			buf[i] = byte('0' + x%10)
		}
		for x := c.w[1]; x != 0; x /= 10 {
			i--
			buf[i] = byte('0' + x%10)
		}
		return string(buf[i:])
	}
	top := u64String(c.w[n-1])
	var b strings.Builder
	b.Grow(len(top) + (n-1)*rdigits)
	b.WriteString(top)
	for i := n - 2; i >= 0; i-- {
		if i%1024 == 0 {
			wk.did(1024 * digitsCost)
		}
		x := c.w[i]
		var tmp [rdigits]byte
		for j := rdigits - 1; j >= 0; j-- {
			tmp[j] = byte('0' + x%10)
			x /= 10
		}
		b.Write(tmp[:])
	}
	return b.String()
}

// String returns the decimal digits of c.
func (c coefficient) String() string { return c.digits(nil) }

func u64String(x uint64) string {
	if x == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for x != 0 {
		i--
		buf[i] = byte('0' + x%10)
		x /= 10
	}
	return string(buf[i:])
}

// coeffFromDigits builds a coefficient from ASCII decimal digits.
func coeffFromDigits(wk *Work, s string) coefficient {
	n := len(s)
	if n <= rdigits {
		var x uint64
		for i := 0; i < n; i++ {
			x = 10*x + uint64(s[i]-'0')
		}
		return coefficient{small: x}
	}
	nw := (n + rdigits - 1) / rdigits
	w := make([]uint64, nw)
	end := n
	for i := 0; i < nw; i++ {
		wk.did(digitsCost)
		start := end - rdigits
		if start < 0 {
			start = 0
		}
		var x uint64
		for j := start; j < end; j++ {
			x = 10*x + uint64(s[j]-'0')
		}
		w[i] = x
		end = start
	}
	return coeffFromWords(w)
}

// Big returns the coefficient as a read-only big.Int.
func (c coefficient) Big() *big.Int { return c.toBig() }

var radixPowers struct {
	sync.Mutex
	p []*big.Int // p[k] = radix**(2**k)
}

func radixPow2k(k int) *big.Int {
	radixPowers.Lock()
	defer radixPowers.Unlock()
	if len(radixPowers.p) == 0 {
		radixPowers.p = append(radixPowers.p, new(big.Int).SetUint64(radix))
	}
	for len(radixPowers.p) <= k {
		last := radixPowers.p[len(radixPowers.p)-1]
		radixPowers.p = append(radixPowers.p, new(big.Int).Mul(last, last))
	}
	return radixPowers.p[k]
}

func wordsToBig(w []uint64) *big.Int {
	if len(w) <= 4 {
		x := new(big.Int)
		t := new(big.Int)
		for i := len(w) - 1; i >= 0; i-- {
			x.Mul(x, radixPow2k(0))
			t.SetUint64(w[i])
			x.Add(x, t)
		}
		return x
	}
	// Split at the largest power of two below len(w).
	k := bits.Len(uint(len(w)-1)) - 1
	h := 1 << k
	lo := wordsToBig(w[:h])
	hi := wordsToBig(w[h:])
	hi.Mul(hi, radixPow2k(k))
	return hi.Add(hi, lo)
}

func (c coefficient) toBig() *big.Int {
	if c.w == nil {
		return new(big.Int).SetUint64(c.small)
	}
	return wordsToBig(c.w)
}

// coeffBig converts a non-negative big.Int (its magnitude).
func coeffBig(x *big.Int) coefficient {
	if x == nil || x.Sign() == 0 {
		return coefficient{}
	}
	if x.IsUint64() {
		return coeffSmall(x.Uint64())
	}
	return coeffFromDigits(nil, new(big.Int).Abs(x).Text(10))
}

func coeffBigOwned(x *big.Int) coefficient { return coeffBig(x) }

// pow10Coeff is 10**n.
func pow10Coeff(n int64) coefficient {
	c, _ := shiftlCoeff(nil, coefficient{small: 1}, n)
	return c
}

// coeffNines is the coefficient with n nines (10**n - 1).
func coeffNines(n int64) coefficient {
	if n <= 0 {
		return coefficient{}
	}
	if n <= rdigits {
		return coefficient{small: mpdPow10[n] - 1}
	}
	k := int(n / rdigits)
	r := int(n % rdigits)
	w := make([]uint64, k, k+1)
	for i := range w {
		w[i] = radix - 1
	}
	if r != 0 {
		w = append(w, mpdPow10[r]-1)
	}
	return coeffFromWords(w)
}

// modPow10 is c mod 10**n (the n least significant digits).
func (c coefficient) modPow10(n int64) coefficient {
	if n <= 0 {
		return coefficient{}
	}
	if c.w == nil {
		if n >= rdigits {
			return c
		}
		return coefficient{small: c.small % mpdPow10[n]}
	}
	k := int(n / rdigits)
	r := int(n % rdigits)
	if k >= len(c.w) {
		return c
	}
	w := make([]uint64, k, k+1)
	copy(w, c.w[:k])
	if r != 0 {
		w = append(w, c.w[k]%mpdPow10[r])
	}
	return coeffFromWords(w)
}
