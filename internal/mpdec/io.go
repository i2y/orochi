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

// Basic string conversion of io.c.
package mpdec

import "strings"

const (
	mpdFmtUpper     = 0x1
	mpdFmtToSci     = 0x2
	mpdFmtToEng     = 0x4
	mpdFmtExp       = 0x8
	mpdFmtFixed     = 0x10
	mpdFmtPercent   = 0x20
	mpdFmtSignSpace = 0x40
	mpdFmtSignPlus  = 0x80
)

func positiveMod(x, m int64) int64 {
	r := x % m
	if r < 0 {
		r += m
	}
	return r
}

func signPrefix(neg bool, flags int) string {
	if neg {
		return "-"
	}
	if flags&mpdFmtSignSpace != 0 {
		return " "
	}
	if flags&mpdFmtSignPlus != 0 {
		return "+"
	}
	return ""
}

// writeZeros writes n zeros.
func writeZeros(wk *Work, b *strings.Builder, n int64) {
	for n > 0 {
		piece := min(n, bytePiece)
		for range piece {
			b.WriteByte('0')
		}
		n -= piece
		wk.did(int(piece))
	}
}

func expString(exp int64) string {
	if exp >= 0 {
		return "+" + int64String(exp)
	}
	return int64String(exp)
}

func int64String(x int64) string {
	if x == 0 {
		return "0"
	}
	neg := x < 0
	var u uint64
	if neg {
		u = uint64(-(x + 1)) + 1
	} else {
		u = uint64(x)
	}
	var buf [20]byte
	i := len(buf)
	for u != 0 {
		i--
		buf[i] = byte('0' + u%10)
		u /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

func mpdToString(wk *Work, dec *Mpd, flags int, dplace int64) string {
	if dec.isspecial() {
		var b strings.Builder
		b.WriteString(signPrefix(dec.isnegative(), flags))
		if dec.isnan() {
			if dec.isqnan() {
				b.WriteString("NaN")
			} else {
				b.WriteString("sNaN")
			}
			if !dec.Coeff.isZero() {
				b.WriteString(dec.Coeff.digits(wk))
			}
		} else {
			b.WriteString("Infinity")
		}
		if flags&mpdFmtPercent != 0 {
			b.WriteByte('%')
		}
		return b.String()
	}

	ldigits := dec.Digits + dec.Exp
	if flags&mpdFmtExp != 0 {
		// Keep the caller's dplace.
	} else if flags&mpdFmtFixed != 0 || (dec.Exp <= 0 && ldigits > -6) {
		dplace = ldigits
	} else if flags&mpdFmtToEng != 0 {
		if dec.iszero() {
			dplace = -1 + positiveMod(dec.Exp+2, 3)
		} else {
			dplace += positiveMod(ldigits-1, 3)
		}
	}

	var b strings.Builder
	b.WriteString(signPrefix(dec.isnegative(), flags))
	coeff := dec.Coeff.digits(wk)
	if dplace <= 0 {
		b.WriteString("0.")
		writeZeros(wk, &b, -dplace)
		b.WriteString(coeff)
	} else if dplace >= dec.Digits {
		b.WriteString(coeff)
		writeZeros(wk, &b, dplace-dec.Digits)
	} else {
		b.WriteString(coeff[:dplace])
		b.WriteByte('.')
		b.WriteString(coeff[dplace:])
	}

	if ldigits != dplace || flags&mpdFmtExp != 0 {
		if flags&mpdFmtUpper != 0 {
			b.WriteByte('E')
		} else {
			b.WriteByte('e')
		}
		b.WriteString(expString(ldigits - dplace))
	}
	if flags&mpdFmtPercent != 0 {
		b.WriteByte('%')
	}
	return b.String()
}

// ToSci is mpd_to_sci().
func ToSci(dec *Mpd, upper bool, wk *Work) string {
	flags := mpdFmtToSci
	if upper {
		flags |= mpdFmtUpper
	}
	return mpdToString(wk, dec, flags, 1)
}

// ToEng is mpd_to_eng().
func ToEng(dec *Mpd, upper bool, wk *Work) string {
	flags := mpdFmtToEng
	if upper {
		flags |= mpdFmtUpper
	}
	return mpdToString(wk, dec, flags, 1)
}
