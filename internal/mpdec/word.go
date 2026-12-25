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

// orochi: addition, multiplication, quantization and the text of decimals
// whose coefficients are one word, for results that need no more than one
// either. An Mpd is seven words, which Go copies through the memory from
// mpd_qadd to mpd_qfinalize; a Word is four, which stay in registers. Whatever
// is not that simple is for the function that translates the one of
// mpdecimal.c: ok is false then, and nothing has been done.
package mpdec

import "math/bits"

// Word is a finite Mpd whose coefficient is less than MPD_RADIX.
type Word struct {
	Flags  uint8 // MPD_POS or MPD_NEG
	Exp    int64
	Digits int64
	Coeff  uint64
}

// Word returns a as a Word if it is one.
func (a *Mpd) Word() (w Word, ok bool) {
	if a.Flags&MPD_SPECIAL != 0 || a.Coeff.w != nil {
		return Word{}, false
	}
	return Word{a.Flags, a.Exp, a.Digits, a.Coeff.small}, true
}

// Mpd returns w as an Mpd.
func (w Word) Mpd() Mpd {
	return Mpd{Flags: w.Flags, Exp: w.Exp, Digits: w.Digits, Coeff: coefficient{small: w.Coeff}}
}

// WordI64 is mpd_qset_i64() with the context of mpd_maxcontext().
func WordI64(x int64) Word {
	if x < 0 {
		u := -uint64(x)
		return Word{Flags: MPD_NEG, Digits: smallDigits(u), Coeff: u}
	}
	return Word{Digits: smallDigits(uint64(x)), Coeff: uint64(x)}
}

// wordFits reports whether mpd_qfinalize() leaves a result of these digits
// and this exponent as it is (see Qfinalize).
func wordFits(digits, exp int64, ctx *Context) bool {
	adjexp := exp + digits - 1
	return digits <= ctx.Prec && ctx.Clamp == 0 && ctx.Emin <= adjexp && adjexp <= ctx.Emax
}

// AddWord is mpd_qadd().
func AddWord(a, b Word, ctx *Context) (r Word, ok bool) {
	exp := a.Exp
	if a.Exp != b.Exp {
		big, small := &a, &b
		if b.Exp > a.Exp {
			big, small = small, big
		}
		shift := uint64(big.Exp) - uint64(small.Exp)
		if shift >= rdigits {
			return Word{}, false
		}
		hi, lo := bits.Mul64(big.Coeff, mpdPow10[shift])
		if hi != 0 || lo >= radix {
			return Word{}, false
		}
		big.Coeff = lo
		exp = small.Exp
	}
	r = Word{Flags: b.Flags, Exp: exp}
	if a.Flags == b.Flags {
		sum, carry := bits.Add64(a.Coeff, b.Coeff, 0)
		if carry != 0 || sum >= radix {
			return Word{}, false
		}
		r.Coeff = sum
	} else if a.Coeff > b.Coeff {
		r.Flags, r.Coeff = a.Flags, a.Coeff-b.Coeff
	} else if r.Coeff = b.Coeff - a.Coeff; r.Coeff == 0 {
		r.Flags = MPD_POS
		if ctx.Round == MPD_ROUND_FLOOR {
			r.Flags = MPD_NEG
		}
	}
	r.Digits = smallDigits(r.Coeff)
	return r, wordFits(r.Digits, exp, ctx)
}

// MulWord is mpd_qmul().
func MulWord(a, b Word, ctx *Context) (r Word, ok bool) {
	hi, lo := bits.Mul64(a.Coeff, b.Coeff)
	if hi != 0 || lo >= radix {
		return Word{}, false
	}
	digits, exp := smallDigits(lo), a.Exp+b.Exp
	return Word{a.Flags ^ b.Flags, exp, digits, lo}, wordFits(digits, exp, ctx)
}

// QuantizeWord is mpd_qquantize() of a to the exponent exp. status is what the
// operation adds to the status of the context.
func QuantizeWord(a Word, exp int64, ctx *Context) (r Word, status uint32, ok bool) {
	if exp > ctx.Emax || exp < ctx.etiny() {
		return Word{}, 0, false
	}
	r = Word{a.Flags, exp, 1, 0}
	switch n := a.Exp - exp; {
	case a.Coeff == 0:
	case n >= 0:
		if n >= rdigits || a.Digits+n > ctx.Prec {
			return Word{}, 0, false
		}
		hi, lo := bits.Mul64(a.Coeff, mpdPow10[n])
		if hi != 0 || lo >= radix {
			return Word{}, 0, false
		}
		r.Coeff, r.Digits = lo, a.Digits+n
	default:
		n = -n
		if n >= a.Digits || a.Digits-n > ctx.Prec {
			return Word{}, 0, false
		}
		var rnd uint64
		r.Coeff, rnd = shiftrWord(a.Coeff, n)
		status = MPD_Rounded
		if rnd != 0 {
			status |= MPD_Inexact
		}
		if d := r.Mpd(); roundIncr(&d, rnd, ctx) {
			r.Coeff++
		}
		if r.Coeff >= radix {
			return Word{}, 0, false
		}
		r.Digits = smallDigits(r.Coeff)
	}
	return r, status, wordFits(r.Digits, exp, ctx)
}

// shiftrWord is shiftrCoeff for a word of more than n digits.
func shiftrWord(x uint64, n int64) (q, rnd uint64) {
	d, p := mpdPow10[n], mpdPow10[n-1]
	q = x / d
	low := x - q*d
	first := low / p
	return q, roundIndicator(first, low != first*p)
}

// WordText is the text of mpd_to_sci() of w in buf where it has no exponent.
// The result is empty where it has one.
func WordText(w Word, buf *[32]byte) []byte {
	point := w.Digits + w.Exp // where the point goes in the digits
	if w.Exp > 0 || point <= -6 {
		return nil
	}
	i := len(buf)
	x := w.Coeff
	for n := int64(0); n < w.Digits || n <= -w.Exp; n++ {
		if n == -w.Exp && n != 0 {
			i--
			buf[i] = '.'
		}
		i--
		buf[i] = byte('0' + x%10)
		x /= 10
	}
	if w.Flags&MPD_NEG != 0 {
		i--
		buf[i] = '-'
	}
	return buf[i:]
}
