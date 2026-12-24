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

// Comparison and simple assignment operations of mpdecimal.c.
package mpdec

import (
	"math"
	"math/big"
	"math/bits"
)

func cmpSameAdjexp(wk *Work, a, b *Mpd) int {
	if a.Exp == b.Exp {
		return a.Coeff.cmp(b.Coeff)
	}
	// Equal adjusted exponents imply that the exponent difference is the
	// inverse digit-count difference, so this scale is bounded by the input
	// coefficients rather than by the exponents alone.
	aa, bb := a, b
	invert := false
	if aa.Exp < bb.Exp {
		aa, bb = bb, aa
		invert = true
	}
	shift := aa.Exp - bb.Exp
	ac, ok := shiftlCoeff(wk, aa.Coeff, shift)
	if !ok {
		// The shift is the difference of existing digit counts. Reaching the
		// allocation bound means the larger coefficient certainly wins unless
		// the inputs are equal, which the digit lengths rule out here.
		if aa.Digits == bb.Digits {
			return 0
		}
		if aa.Digits > bb.Digits {
			if invert {
				return -1
			}
			return 1
		}
		if invert {
			return 1
		}
		return -1
	}
	c := ac.cmp(bb.Coeff)
	if invert {
		c = -c
	}
	return c
}

func cmpNumeric(wk *Work, a, b *Mpd) int {
	if a == b {
		return 0
	}
	if a.isinfinite() {
		if b.isinfinite() {
			return boolint(b.isnegative()) - boolint(a.isnegative())
		}
		return a.arithSign()
	}
	if b.isinfinite() {
		return -b.arithSign()
	}
	if a.iszerocoeff() {
		if b.iszerocoeff() {
			return 0
		}
		return -b.arithSign()
	}
	if b.iszerocoeff() {
		return a.arithSign()
	}
	if a.sign() != b.sign() {
		return boolint(b.isnegative()) - boolint(a.isnegative())
	}
	adjA, adjB := a.adjexp(), b.adjexp()
	if adjA != adjB {
		if adjA < adjB {
			return -a.arithSign()
		}
		return a.arithSign()
	}
	return cmpSameAdjexp(wk, a, b) * a.arithSign()
}

func cmpAbs(wk *Work, a, b *Mpd) int {
	if a == b {
		return 0
	}
	if a.isinfinite() {
		if b.isinfinite() {
			return 0
		}
		return 1
	}
	if b.isinfinite() {
		return -1
	}
	if a.iszerocoeff() {
		if b.iszerocoeff() {
			return 0
		}
		return -1
	}
	if b.iszerocoeff() {
		return 1
	}
	adjA, adjB := a.adjexp(), b.adjexp()
	if adjA != adjB {
		if adjA < adjB {
			return -1
		}
		return 1
	}
	return cmpSameAdjexp(wk, a, b)
}

func boolint(x bool) int {
	if x {
		return 1
	}
	return 0
}

// Qcmp is mpd_qcmp(). It returns math.MaxInt for a NaN comparison.
func Qcmp(a, b *Mpd, wk *Work, status *uint32) int {
	if a.isspecial() || b.isspecial() {
		if a.isnan() || b.isnan() {
			*status |= MPD_Invalid_operation
			return math.MaxInt
		}
	}
	return cmpNumeric(wk, a, b)
}

// Qcompare is mpd_qcompare().
func Qcompare(a, b *Mpd, ctx *Context, status *uint32) (Mpd, int) {
	if a.isspecial() || b.isspecial() {
		if r, ok := qcheckNans(a, b, ctx, status); ok {
			return r, math.MaxInt
		}
	}
	c := cmpNumeric(ctx.Work, a, b)
	return Settriple(boolUint(c < 0), uint64(boolint(c != 0)), 0), c
}

// QcompareSignal is mpd_qcompare_signal().
func QcompareSignal(a, b *Mpd, ctx *Context, status *uint32) (Mpd, int) {
	if a.isspecial() || b.isspecial() {
		if r, ok := qcheckNans(a, b, ctx, status); ok {
			*status |= MPD_Invalid_operation
			return r, math.MaxInt
		}
	}
	c := cmpNumeric(ctx.Work, a, b)
	return Settriple(boolUint(c < 0), uint64(boolint(c != 0)), 0), c
}

// CmpTotal is mpd_cmp_total().
func CmpTotal(a, b *Mpd, wk *Work) int {
	if a.sign() != b.sign() {
		return boolint(b.isnegative()) - boolint(a.isnegative())
	}
	var c int
	if a.isnan() {
		c = 1
		if b.isnan() {
			nanA, nanB := boolint(a.isqnan()), boolint(b.isqnan())
			if nanA == nanB {
				hasA, hasB := a.Digits > 0, b.Digits > 0
				if hasA && hasB {
					c = a.Coeff.cmp(b.Coeff)
				} else {
					c = boolint(hasA) - boolint(hasB)
				}
			} else {
				c = nanA - nanB
			}
		}
	} else if b.isnan() {
		c = -1
	} else {
		c = cmpAbs(wk, a, b)
		if c == 0 && a.Exp != b.Exp {
			if a.Exp < b.Exp {
				c = -1
			} else {
				c = 1
			}
		}
	}
	return c * a.arithSign()
}

func CompareTotal(a, b *Mpd, wk *Work) (Mpd, int) {
	c := CmpTotal(a, b, wk)
	return Settriple(boolUint(c < 0), uint64(boolint(c != 0)), 0), c
}

func CmpTotalMag(a, b *Mpd, wk *Work) int {
	aa, bb := *a, *b
	aa.Flags &^= MPD_NEG
	bb.Flags &^= MPD_NEG
	return CmpTotal(&aa, &bb, wk)
}

func CompareTotalMag(a, b *Mpd, wk *Work) (Mpd, int) {
	c := CmpTotalMag(a, b, wk)
	return Settriple(boolUint(c < 0), uint64(boolint(c != 0)), 0), c
}

func boolUint(x bool) uint8 {
	if x {
		return MPD_NEG
	}
	return MPD_POS
}

// QcopyAbs is mpd_qcopy_abs().
func QcopyAbs(a *Mpd, status *uint32) Mpd {
	r := a.copy()
	r.Flags &^= MPD_NEG
	return r
}

// QcopyNegate is mpd_qcopy_negate().
func QcopyNegate(a *Mpd, status *uint32) Mpd {
	r := a.copy()
	r.Flags ^= MPD_NEG
	return r
}

// QcopySign is mpd_qcopy_sign().
func QcopySign(a, b *Mpd, status *uint32) Mpd {
	r := a.copy()
	r.Flags = (r.Flags &^ MPD_NEG) | (b.Flags & MPD_NEG)
	return r
}

// QsetI64 is mpd_qset_i64().
func QsetI64(x int64, ctx *Context, status *uint32) Mpd {
	sign := uint8(0)
	u := uint64(x)
	if x < 0 {
		sign = MPD_NEG
		u = uint64(-(x + 1)) + 1
	}
	r := Mpd{Flags: sign, Digits: smallDigits(u), Coeff: coeffSmall(u)}
	return Qfinalize(r, ctx, status)
}

// QsetU64 is mpd_qset_u64().
func QsetU64(u uint64, ctx *Context, status *uint32) Mpd {
	r := Mpd{Digits: smallDigits(u), Coeff: coeffSmall(u)}
	return Qfinalize(r, ctx, status)
}

// QsetBig is the exact big-integer assignment used by the module for Python
// ints outside uint64. The coefficient's sign is ignored.
func QsetBig(x *big.Int, sign uint8, ctx *Context, status *uint32) Mpd {
	c := coeffBig(x)
	r := Mpd{Flags: sign & MPD_NEG, Digits: coeffDigits(c), Coeff: c}
	return Qfinalize(r, ctx, status)
}

// qgetUint is _mpd_qget_uint(): the value of a finite integral decimal as a
// word below MPD_RADIX; Invalid_operation otherwise.
func qgetUint(useSign bool, a *Mpd, wk *Work, status *uint32) uint64 {
	if a.isspecial() {
		*status |= MPD_Invalid_operation
		return math.MaxUint64
	}
	if a.iszero() {
		return 0
	}
	if useSign && a.isnegative() {
		*status |= MPD_Invalid_operation
		return math.MaxUint64
	}
	if a.Digits+a.Exp > MPD_RDIGITS+1 {
		*status |= MPD_Invalid_operation
		return math.MaxUint64
	}
	c := a.Coeff
	exp := a.Exp
	if exp < 0 {
		if !a.isInteger() {
			*status |= MPD_Invalid_operation
			return math.MaxUint64
		}
		c, _ = shiftrCoeff(wk, c, a.Digits, -exp)
		exp = 0
	}
	if c.w != nil {
		*status |= MPD_Invalid_operation
		return math.MaxUint64
	}
	lo := c.small
	if exp > 0 {
		hi, l := bits.Mul64(lo, mpdPow10[exp])
		if hi != 0 || l >= radix {
			*status |= MPD_Invalid_operation
			return math.MaxUint64
		}
		lo = l
	}
	return lo
}

// qabsUint is mpd_qabs_uint().
func qabsUint(a *Mpd, wk *Work, status *uint32) uint64 { return qgetUint(false, a, wk, status) }

// QgetI64 is mpd_qget_i64().
func QgetI64(a *Mpd, wk *Work, status *uint32) int64 {
	workstatus := uint32(0)
	u := qabsUint(a, wk, &workstatus)
	if workstatus&MPD_Invalid_operation != 0 {
		*status |= workstatus
		return math.MaxInt64
	}
	isneg := a.isnegative()
	if u <= math.MaxInt64 {
		if isneg {
			return -int64(u)
		}
		return int64(u)
	}
	if isneg && u == uint64(math.MaxInt64)+1 {
		return math.MinInt64
	}
	*status |= MPD_Invalid_operation
	return math.MaxInt64
}

// QgetU64 is mpd_qget_u64().
func QgetU64(a *Mpd, wk *Work, status *uint32) uint64 {
	if a.isnegative() && !a.iszero() {
		*status |= MPD_Invalid_operation
		return math.MaxUint64
	}
	return qabsUint(a, wk, status)
}
