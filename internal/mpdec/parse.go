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

// Decimal string parsing of io.c.
package mpdec

import (
	"math"
	"strconv"
	"strings"
)

func digit(c byte) bool { return c >= '0' && c <= '9' }

func scanDpointExp(wk *Work, s string) (coeff int, dpoint int, exp int, end int, ok bool) {
	coeff, dpoint, exp = -1, -1, -1
	for i := 0; i < len(s); {
		for end := wk.nextBytes(i, len(s)); i < end; i++ {
			switch s[i] {
			case '.':
				if dpoint >= 0 || exp >= 0 {
					return 0, 0, 0, 0, false
				}
				dpoint = i
			case 'E', 'e':
				if exp >= 0 {
					return 0, 0, 0, 0, false
				}
				exp = i
				if i+1 < len(s) && (s[i+1] == '+' || s[i+1] == '-') {
					i++
				}
			default:
				if !digit(s[i]) {
					return 0, 0, 0, 0, false
				}
				if coeff < 0 && exp < 0 {
					if s[i] == '0' {
						if i+1 >= len(s) || !digit(s[i+1]) {
							if !(i+1 < len(s) && s[i+1] == '.' && i+2 < len(s) && digit(s[i+2])) {
								coeff = i
							}
						}
					} else {
						coeff = i
					}
				}
			}
		}
	}
	return coeff, dpoint, exp, len(s), true
}

func scanPayload(wk *Work, s string) (coeff int, end int, ok bool) {
	i := 0
	for i < len(s) && s[i] == '0' {
		if i++; i%bytePiece == 0 {
			wk.did(bytePiece)
		}
	}
	coeff = i
	for i < len(s) && digit(s[i]) {
		if i++; i%bytePiece == 0 {
			wk.did(bytePiece)
		}
	}
	return coeff, i, i == len(s)
}

func decimalDigitsFromParts(wk *Work, s string, dpoint int) coefficient {
	if dpoint < 0 {
		return coeffFromDigits(wk, s)
	}
	if dpoint < len(s) {
		s = s[:dpoint] + s[dpoint+1:]
	}
	return coeffFromDigits(wk, s)
}

func parseExponent(s string) (int64, bool) {
	if s == "" {
		return 0, false
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		if err.(*strconv.NumError).Err == strconv.ErrRange {
			if len(s) > 0 && s[0] == '-' {
				return math.MinInt64, true
			}
			return math.MaxInt64, true
		}
		return 0, false
	}
	return v, true
}

// parseShort is QsetString before the context for a number of at most 19 digits
// without an exponent, which is nearly every one that a program reads. ok is
// false for any other text.
func parseShort(s string) (r Mpd, ok bool) {
	i := 0
	if len(s) > 0 && (s[0] == '-' || s[0] == '+') {
		if s[0] == '-' {
			r.Flags = MPD_NEG
		}
		i = 1
	}
	if len(s)-i > rdigits+1 {
		return r, false
	}
	var x uint64
	digits, point := 0, -1
	for ; i < len(s); i++ {
		if digit(s[i]) {
			x = 10*x + uint64(s[i]-'0')
			digits++
		} else if s[i] == '.' && point < 0 {
			point = digits
		} else {
			return r, false
		}
	}
	if digits == 0 || digits > rdigits {
		return r, false
	}
	if point >= 0 {
		r.Exp = int64(point - digits)
	}
	r.Coeff = coefficient{small: x}
	r.Digits = smallDigits(x)
	return r, true
}

// QsetString is mpd_qset_string().
func QsetString(str string, ctx *Context, status *uint32) Mpd {
	if r, ok := parseShort(str); ok {
		return Qfinalize(r, ctx, status)
	}
	wk := ctx.Work
	s := str
	sign := uint8(MPD_POS)
	if len(s) > 0 && s[0] == '+' {
		s = s[1:]
	} else if len(s) > 0 && s[0] == '-' {
		sign = MPD_NEG
		s = s[1:]
	}

	var coeffText string
	relativeDpoint := -1
	var expv int64
	special := uint8(0)

	ls := strings.ToLower(s[:min(len(s), len("snan"))]) // as long as the longest prefix below
	if strings.HasPrefix(ls, "nan") {
		rest := s[3:]
		if rest == "" {
			return Setspecial(sign, MPD_NAN)
		}
		start, end, ok := scanPayload(wk, rest)
		if !ok {
			return Seterror(MPD_Conversion_syntax, status)
		}
		if start == end {
			return Setspecial(sign, MPD_NAN)
		}
		payload := rest[start:end]
		if int64(len(payload)) > ctx.Prec-int64(ctx.Clamp) {
			return Seterror(MPD_Conversion_syntax, status)
		}
		coeffText = payload
		special = MPD_NAN
	} else if strings.HasPrefix(ls, "snan") {
		rest := s[4:]
		if rest == "" {
			return Setspecial(sign, MPD_SNAN)
		}
		start, end, ok := scanPayload(wk, rest)
		if !ok {
			return Seterror(MPD_Conversion_syntax, status)
		}
		if start == end {
			return Setspecial(sign, MPD_SNAN)
		}
		payload := rest[start:end]
		if int64(len(payload)) > ctx.Prec-int64(ctx.Clamp) {
			return Seterror(MPD_Conversion_syntax, status)
		}
		coeffText = payload
		special = MPD_SNAN
	} else if strings.HasPrefix(ls, "inf") {
		rest := s[3:]
		if rest == "" || strings.EqualFold(rest, "inity") {
			return Setspecial(sign, MPD_INF)
		}
		return Seterror(MPD_Conversion_syntax, status)
	} else {
		coeff, dp, ep, end, ok := scanDpointExp(wk, s)
		if !ok || coeff < 0 {
			return Seterror(MPD_Conversion_syntax, status)
		}
		endCoeff := end
		expv = 0
		if ep >= 0 {
			endCoeff = ep
			var ok bool
			expv, ok = parseExponent(s[ep+1:])
			if !ok {
				return Seterror(MPD_Conversion_syntax, status)
			}
		}
		if dp >= 0 {
			relativeDpoint = dp - coeff
		}
		if dp >= 0 {
			fracdigits := int64(endCoeff - dp - 1)
			if fracdigits > MPD_MAX_PREC {
				return Seterror(MPD_Conversion_syntax, status)
			}
			if expv < math.MinInt64+fracdigits {
				expv = math.MinInt64
			} else {
				expv -= fracdigits
			}
		}
		digits := int64(endCoeff - coeff)
		if dp > coeff && dp < endCoeff {
			digits--
		}
		if digits > MPD_MAX_PREC {
			return Seterror(MPD_Conversion_syntax, status)
		}
		if expv > MPD_EXP_INF {
			expv = MPD_EXP_INF
		}
		if expv == math.MinInt64 {
			expv = math.MinInt64 + 1
		}
		coeffText = s[coeff:endCoeff]
	}

	c := decimalDigitsFromParts(wk, coeffText, relativeDpoint)
	if special != 0 {
		r := Setspecial(sign, special)
		r.Coeff = c
		r.Digits = coeffDigits(c)
		return Qfinalize(r, ctx, status)
	}
	r := Mpd{Flags: sign, Exp: expv, Coeff: c}
	r = r.freshDigits()
	return Qfinalize(r, ctx, status)
}

// QsetStringExact is mpd_qset_string_exact().
func QsetStringExact(s string, status *uint32) Mpd {
	maxctx := Maxcontext()
	r := QsetString(s, &maxctx, status)
	if *status&(MPD_Inexact|MPD_Rounded|MPD_Clamped) != 0 {
		return Seterror(MPD_Invalid_operation, status)
	}
	*status &= MPD_Errors
	return r
}
