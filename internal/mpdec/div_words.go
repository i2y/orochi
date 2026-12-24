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

package mpdec

import "math/bits"

// Division of large word vectors.
//
// orochi: libmpdec divides large coefficients with a Newton iteration for
// the reciprocal followed by a correction of the estimated quotient
// (_mpd_base_ndivmod and _mpd_qreciprocal, working on mpd_t values).
// Here the recursive Burnikel-Ziegler division on word vectors plays that
// part: it divides 2n words by n words in terms of 3n/2n divisions, with
// the same multiplication (Karatsuba and the transform) underneath and
// Knuth's algorithm (_mpd_basedivmod) as the base case. The quotient and
// remainder of integer division are unique, so the result is the same.

// bzCutoff is the divisor size (in words) up to which Knuth's algorithm
// is used.
const bzCutoff = 96

func wordsTrim(a []uint64) []uint64 { return trimWords(a) }

func wordsCmp(a, b []uint64) int {
	return cmpWords(wordsTrim(a), wordsTrim(b))
}

// wordsSub returns a - b for a >= b, trimmed.
func wordsSub(wk *Work, a, b []uint64) []uint64 {
	a, b = wordsTrim(a), wordsTrim(b)
	return wordsTrim(subWords(wk, a, b))
}

// wordsAdd returns a + b, trimmed.
func wordsAdd(wk *Work, a, b []uint64) []uint64 {
	a, b = wordsTrim(a), wordsTrim(b)
	if len(a) == 0 {
		return append([]uint64(nil), b...)
	}
	if len(b) == 0 {
		return append([]uint64(nil), a...)
	}
	return wordsTrim(addWords(wk, a, b))
}

// wordsShl returns a * radix**k, trimmed.
func wordsShl(a []uint64, k int) []uint64 {
	a = wordsTrim(a)
	if len(a) == 0 {
		return nil
	}
	w := make([]uint64, k+len(a))
	copy(w[k:], a)
	return w
}

// wordsMul returns a * b, trimmed.
func wordsMul(wk *Work, a, b []uint64) []uint64 {
	a, b = wordsTrim(a), wordsTrim(b)
	if len(a) == 0 || len(b) == 0 {
		return nil
	}
	return wordsTrim(mulWordsDispatch(wk, a, b))
}

// divide2n1n divides a (at most 2n words) by b (n words, top word at least
// radix/2), where a < b * radix**n; the quotient has at most n words.
func divide2n1n(wk *Work, a, b []uint64) (q, r []uint64) {
	n := len(b)
	a = wordsTrim(a)
	if n%2 != 0 || n <= bzCutoff {
		if wordsCmp(a, b) < 0 {
			return nil, append([]uint64(nil), a...)
		}
		qq, rr := divModWordsBase(wk, a, b)
		return wordsTrim(qq), wordsTrim(rr)
	}
	h := n / 2
	// a = [a1 a2 a3 a4], blocks of h words, a1 the most significant.
	wk.did(4 * h * copyCost)
	pad := make([]uint64, 4*h)
	copy(pad, a)
	q1, r1 := divide3n2n(wk, pad[h:], b)
	wk.did(3 * h * copyCost)
	t := make([]uint64, 3*h)
	copy(t, pad[:h])
	copy(t[h:], r1)
	q2, r2 := divide3n2n(wk, t, b)
	return wordsAdd(wk, wordsShl(q1, h), q2), r2
}

// divide3n2n divides a (3h words) by b (2h words, normalized) where
// a < b * radix**h; the quotient has at most h words.
func divide3n2n(wk *Work, a, b []uint64) (q, r []uint64) {
	h := len(b) / 2
	a1 := wordsTrim(a[2*h : 3*h])
	b1 := b[h:]
	b2 := b[:h]
	var qhat, r1 []uint64
	if wordsCmp(a1, b1) < 0 {
		qhat, r1 = divide2n1n(wk, a[h:3*h], b1)
	} else {
		// qhat = radix**h - 1 and r1 = [a1 a2] - qhat*b1 = a2 + b1 (a1 == b1).
		qhat = make([]uint64, h)
		for i := range qhat {
			qhat[i] = radix - 1
		}
		r1 = wordsAdd(wk, wordsTrim(a[h:2*h]), b1)
	}
	d := wordsMul(wk, qhat, b2)
	wk.did(2 * h * copyCost)
	x := wordsAdd(wk, wordsShl(r1, h), wordsTrim(a[:h]))
	var rem []uint64
	neg := false
	if wordsCmp(x, d) >= 0 {
		rem = wordsSub(wk, x, d)
	} else {
		rem = wordsSub(wk, d, x)
		neg = true
	}
	one := []uint64{1}
	for neg {
		// rem = -rem + b, qhat--
		if wordsCmp(rem, b) <= 0 {
			rem = wordsSub(wk, b, rem)
			neg = false
		} else {
			rem = wordsSub(wk, rem, b)
		}
		qhat = wordsSub(wk, qhat, one)
	}
	for wordsCmp(rem, b) >= 0 {
		rem = wordsSub(wk, rem, b)
		qhat = wordsAdd(wk, qhat, one)
	}
	return qhat, rem
}

// divWordsDispatch divides u by v (len(v) >= 2, u >= v): Knuth's algorithm
// for small divisors, Burnikel-Ziegler above bzCutoff.
func divWordsDispatch(wk *Work, u, v []uint64) (q, r []uint64) {
	n := len(v)
	if wk != nil && len(u) == n && n > loopPiece {
		return divWordsOneDigit(wk, u, v)
	}
	if n <= bzCutoff || len(u)-n < 1 {
		return divModWordsBase(wk, u, v)
	}
	// Normalize.
	d := radix / (v[n-1] + 1)
	var un, vn []uint64
	if d == 1 {
		un = append([]uint64(nil), u...)
		vn = v
	} else {
		un = wordsTrim(mulWordsShort(wk, u, d))
		vn = mulWordsShort(wk, v, d)[:n]
	}
	// Pad the divisor to h0*2**L words, h0 <= bzCutoff.
	l := 0
	h0 := n
	for h0 > bzCutoff {
		h0 = (h0 + 1) / 2
		l++
	}
	np := h0 << l
	padw := np - n
	if padw > 0 {
		wk.did((len(un) + len(vn)) * copyCost)
		un = wordsShl(un, padw)
		vn = wordsShl(vn, padw)
	}
	// Blocks of np words, most significant first.
	t := (len(un) + np - 1) / np
	blocks := make([][]uint64, t+1)
	for i := 0; i < t; i++ {
		lo := i * np
		hi := lo + np
		if hi > len(un) {
			hi = len(un)
		}
		blocks[i] = un[lo:hi]
	}
	blocks[t] = nil
	// Make sure the top block is smaller than the divisor.
	top := t
	if wordsCmp(blocks[t-1], vn) >= 0 {
		top = t + 1
	} else {
		top = t
	}
	qw := make([]uint64, top*np)
	var rem []uint64
	if top == t+1 {
		rem = nil
		// The block t is zero: start the loop with rem = blocks[t-1]?? The
		// top block is >= vn, so divide [0, blocks[t-1]] first.
		rem = nil
	} else {
		rem = wordsTrim(blocks[t-1])
	}
	start := t - 2
	if top == t+1 {
		start = t - 1
	}
	for i := start; i >= 0; i-- {
		wk.did(2 * np * copyCost)
		cur := make([]uint64, 2*np)
		copy(cur, blocks[i])
		copy(cur[np:], rem)
		qi, ri := divide2n1n(wk, cur, vn)
		copy(qw[i*np:], qi)
		rem = ri
	}
	rem = wordsTrim(rem)
	// Unpad and unnormalize the remainder.
	if padw > 0 {
		if len(rem) <= padw {
			rem = nil
		} else {
			rem = rem[padw:]
		}
	}
	if d != 1 && len(rem) > 0 {
		rem, _ = divWordsShort(wk, rem, d)
	}
	return wordsTrim(qw), wordsTrim(append([]uint64(nil), rem...))
}

// divWordsOneDigit is divModWordsBase for u and v of the same length, whose
// quotient is one word: its only row in pieces.
func divWordsOneDigit(wk *Work, u, v []uint64) (q, r []uint64) {
	n := len(v)
	d := radix / (v[n-1] + 1)
	un, vn := mulWordsShort(wk, u, d), mulWordsShort(wk, v, d)[:n]
	// The two highest words of un over the highest one of vn, which is at
	// least radix/2, are the quotient or up to 2 more.
	hi, lo := bits.Mul64(un[n], radix)
	lo, c := bits.Add64(lo, un[n-1], 0)
	digit, _ := bits.Div64(hi+c, lo, vn[n-1])
	digit = min(digit, radix-1)
	p := mulWordsShort(wk, vn, digit)
	for cmpWords(p, un) > 0 {
		subInPlace(wk, p, 0, vn)
		digit--
	}
	subInPlace(wk, un, 0, p)
	r, _ = divWordsShort(wk, un[:n], d)
	return []uint64{digit}, r
}
