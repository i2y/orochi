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

// Translates mpd_qsqrt and _mpd_qsqrt of mpdecimal.c. orochi: the Newton
// iteration works on the coefficient directly, since every operand inside
// the loop is an integer decimal with exponent zero; _mpd_qdivmod, _mpd_cmp
// and _mpd_qadd_exact on those values are integer division, comparison and
// addition.
package mpdec

// Qsqrt is mpd_qsqrt().
func Qsqrt(a *Mpd, ctx *Context, status *uint32) Mpd {
	xstatus := uint32(0)
	r := qsqrtInner(a, ctx, &xstatus)
	if xstatus&(MPD_Malloc_error|MPD_Division_impossible) != 0 {
		ystatus := uint32(0)
		workctx := *ctx
		workctx.Prec = a.Digits
		if workctx.Prec >= ctx.Prec {
			*status |= xstatus | MPD_Errors
			return r
		}
		r = qsqrtInner(a, &workctx, &ystatus)
		if ystatus != 0 {
			ystatus = *status | ((xstatus | ystatus) & MPD_Errors)
			return Seterror(ystatus, status)
		}
		return r
	}
	*status |= xstatus
	return r
}

func qsqrtInner(a *Mpd, ctx *Context, status *uint32) Mpd {
	idealExp := (a.Exp - (a.Exp & 1)) / 2

	if a.isspecial() {
		if r, ok := qcheckNan(a, ctx, status); ok {
			return r
		}
		if a.isnegative() {
			return Seterror(MPD_Invalid_operation, status)
		}
		return Setspecial(MPD_POS, MPD_INF)
	}
	if a.iszero() {
		r := Settriple(a.sign(), 0, idealExp)
		return Qfinalize(r, ctx, status)
	}
	if a.isnegative() {
		return Seterror(MPD_Invalid_operation, status)
	}

	prec := ctx.Prec + 1
	c := a.Coeff
	ok := true

	var l int64
	if a.Exp&1 != 0 {
		if c, ok = shiftlCoeff(ctx.Work, c, 1); !ok {
			return Seterror(MPD_Malloc_error, status)
		}
		l = (a.Digits >> 1) + 1
	} else {
		l = (a.Digits + 1) >> 1
	}

	shift := prec - l
	exact := false
	if shift >= 0 {
		if c, ok = shiftlCoeff(ctx.Work, c, 2*shift); !ok {
			return Seterror(MPD_Malloc_error, status)
		}
		exact = true
	} else {
		var rnd uint64
		c, rnd = shiftrCoeff(ctx.Work, c, coeffDigits(c), -2*shift)
		exact = rnd == 0
	}
	idealExp -= shift

	// Newton iteration: result = floor(sqrt(c)).
	result, ok := shiftlCoeff(ctx.Work, coefficient{small: 1}, prec)
	if !ok {
		return Seterror(MPD_Malloc_error, status)
	}
	for {
		q, _ := quoRemCoeff(ctx.Work, c, result)
		if result.cmp(q) <= 0 {
			break
		}
		result, _ = quoRemCoeff(ctx.Work, addCoeff(ctx.Work, result, q), coefficient{small: 2})
	}

	if exact {
		exact = mulCoeff(ctx.Work, result, result).cmp(c) == 0
	}

	if exact {
		if shift >= 0 {
			result, _ = shiftrCoeff(ctx.Work, result, coeffDigits(result), shift)
		} else if result, ok = shiftlCoeff(ctx.Work, result, -shift); !ok {
			return Seterror(MPD_Malloc_error, status)
		}
		idealExp += shift
	} else {
		lsd := result.lsd()
		if lsd == 0 || lsd == 5 {
			result = incrCoeff(ctx.Work, result)
		}
	}

	r := settripleCoeff(MPD_POS, result, idealExp)
	finctx := *ctx
	finctx.Round = MPD_ROUND_HALF_EVEN
	return Qfinalize(r, &finctx, status)
}
