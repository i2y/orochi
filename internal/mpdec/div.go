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

// Division operations of mpdecimal.c.
package mpdec

const (
	noIdealExp = iota
	setIdealExp
)

func qdivInf(a, b *Mpd, ctx *Context, status *uint32) Mpd {
	sign := a.sign() ^ b.sign()
	if a.isinfinite() {
		if b.isinfinite() {
			return Seterror(MPD_Invalid_operation, status)
		}
		return Setspecial(sign, MPD_INF)
	}
	r := Settriple(sign, 0, ctx.etiny())
	*status |= MPD_Clamped
	return r
}

func shiftForDiv(wk *Work, x *Mpd, n int64) (Mpd, bool) {
	c, ok := shiftlCoeff(wk, x.Coeff, n)
	if !ok {
		return Mpd{}, false
	}
	r := *x
	r.Coeff = c
	if !r.Coeff.isZero() {
		r.Digits = x.Digits + n
	}
	return r, true
}

func qdiv(action int, a, b *Mpd, ctx *Context, status *uint32) Mpd {
	signA, signB := a.sign(), b.sign()
	if a.isspecial() || b.isspecial() {
		if r, ok := qcheckNans(a, b, ctx, status); ok {
			return r
		}
		return qdivInf(a, b, ctx, status)
	}
	if b.iszerocoeff() {
		if a.iszerocoeff() {
			return Seterror(MPD_Division_undefined, status)
		}
		*status |= MPD_Division_by_zero
		return Setspecial(signA^signB, MPD_INF)
	}
	if a.iszerocoeff() {
		exp := a.Exp - b.Exp
		r := Settriple(signA^signB, 0, exp)
		return Qfinalize(r, ctx, status)
	}

	shift := (b.Digits - a.Digits) + ctx.Prec + 1
	idealExp := a.Exp - b.Exp
	exp := idealExp - shift
	aa, bb := *a, *b
	if shift > 0 {
		var ok bool
		aa, ok = shiftForDiv(ctx.Work, a, shift)
		if !ok {
			return Seterror(MPD_Malloc_error, status)
		}
	} else if shift < 0 {
		var ok bool
		bb, ok = shiftForDiv(ctx.Work, b, -shift)
		if !ok {
			return Seterror(MPD_Malloc_error, status)
		}
	}

	qc, rc := quoRemCoeff(ctx.Work, aa.Coeff, bb.Coeff)
	rem := !rc.isZero()
	q := Mpd{Flags: signA ^ signB, Coeff: qc}
	q = q.freshDigits()
	if rem {
		ld := q.Coeff.lsd()
		if ld == 0 || ld == 5 {
			q.Coeff = incrCoeff(ctx.Work, q.Coeff)
		}
	} else if action == setIdealExp {
		strip := idealExp - exp
		if strip > 0 {
			tz := trailingZerosCoeff(q.Coeff, q.Digits)
			if tz > strip {
				tz = strip
			}
			if tz > 0 {
				q.Coeff, _ = shiftrCoeff(ctx.Work, q.Coeff, q.Digits, tz)
				q.Digits -= tz
				exp += tz
			}
		}
	}
	q.Exp = exp
	return Qfinalize(q, ctx, status)
}

// Qdiv is mpd_qdiv().
func Qdiv(a, b *Mpd, ctx *Context, status *uint32) Mpd {
	xstatus := uint32(0)
	q := qdiv(setIdealExp, a, b, ctx, &xstatus)
	if xstatus&(MPD_Malloc_error|MPD_Division_impossible) != 0 {
		workctx := *ctx
		ystatus := uint32(0)
		workctx.Prec = a.Digits + b.Digits*4
		if workctx.Prec >= ctx.Prec {
			*status |= xstatus & MPD_Errors
			return q
		}
		q = qdiv(setIdealExp, a, b, &workctx, &ystatus)
		if ystatus != 0 {
			ystatus = *status | ((ystatus | xstatus) & MPD_Errors)
			return Seterror(ystatus, status)
		}
		return q
	}
	*status |= xstatus
	return q
}

func nanPair() (Mpd, Mpd) {
	return Setspecial(MPD_POS, MPD_NAN), Setspecial(MPD_POS, MPD_NAN)
}

func qdivmodFinite(a, b *Mpd, ctx *Context, status *uint32) (Mpd, Mpd) {
	signA, signAB := a.sign(), a.sign()^b.sign()
	idealExp := minInt64(a.Exp, b.Exp)
	if a.iszerocoeff() {
		r := a.copy()
		r.Exp = idealExp
		q := Settriple(signAB, 0, 0)
		return q, r
	}
	expdiff := a.adjexp() - b.adjexp()
	if expdiff < 0 {
		var r Mpd
		if a.Exp > b.Exp {
			shift := a.Exp - b.Exp
			c, ok := shiftlCoeff(ctx.Work, a.Coeff, shift)
			if !ok {
				*status |= MPD_Malloc_error
				return nanPair()
			}
			r = a.copy()
			r.Coeff = c
			r.Digits = a.Digits + shift
			r.Exp = idealExp
		} else {
			r = a.copy()
		}
		return Settriple(signAB, 0, 0), r
	}
	if expdiff > ctx.Prec {
		*status |= MPD_Division_impossible
		return nanPair()
	}

	aa, bb := *a, *b
	if a.Exp != b.Exp {
		shift := a.Exp - b.Exp
		if shift > 0 {
			var ok bool
			aa, ok = shiftForDiv(ctx.Work, a, shift)
			if !ok {
				*status |= MPD_Malloc_error
				return nanPair()
			}
		} else {
			var ok bool
			bb, ok = shiftForDiv(ctx.Work, b, -shift)
			if !ok {
				*status |= MPD_Malloc_error
				return nanPair()
			}
		}
	}
	qc, rc := quoRemCoeff(ctx.Work, aa.Coeff, bb.Coeff)
	q := Mpd{Flags: signAB, Exp: 0, Coeff: qc}.freshDigits()
	if q.Digits > ctx.Prec {
		*status |= MPD_Division_impossible
		return nanPair()
	}
	r := Mpd{Flags: signA, Exp: idealExp, Coeff: rc}.freshDigits()
	return q, r
}

// Qdivmod is mpd_qdivmod().
func Qdivmod(a, b *Mpd, ctx *Context, status *uint32) (Mpd, Mpd) {
	sign := a.sign() ^ b.sign()
	if a.isspecial() || b.isspecial() {
		if qn, ok := qcheckNans(a, b, ctx, status); ok {
			return qn, qn.copy()
		}
		if a.isinfinite() {
			var q Mpd
			if b.isinfinite() {
				q = Setspecial(MPD_POS, MPD_NAN)
			} else {
				q = Setspecial(sign, MPD_INF)
			}
			*status |= MPD_Invalid_operation
			return q, Setspecial(MPD_POS, MPD_NAN)
		}
		if b.isinfinite() {
			r := Qfinalize(a.copy(), ctx, status)
			return Settriple(sign, 0, 0), r
		}
	}
	if b.iszerocoeff() {
		if a.iszerocoeff() {
			*status |= MPD_Division_undefined
			return nanPair()
		}
		*status |= MPD_Division_by_zero | MPD_Invalid_operation
		return Setspecial(sign, MPD_INF), Setspecial(MPD_POS, MPD_NAN)
	}
	q, r := qdivmodFinite(a, b, ctx, status)
	q = Qfinalize(q, ctx, status)
	r = Qfinalize(r, ctx, status)
	return q, r
}

// Qdivint is mpd_qdivint().
func Qdivint(a, b *Mpd, ctx *Context, status *uint32) Mpd {
	sign := a.sign() ^ b.sign()
	if a.isspecial() || b.isspecial() {
		if r, ok := qcheckNans(a, b, ctx, status); ok {
			return r
		}
		if a.isinfinite() && b.isinfinite() {
			return Seterror(MPD_Invalid_operation, status)
		}
		if a.isinfinite() {
			return Setspecial(sign, MPD_INF)
		}
		if b.isinfinite() {
			return Settriple(sign, 0, 0)
		}
	}
	if b.iszerocoeff() {
		if a.iszerocoeff() {
			return Seterror(MPD_Division_undefined, status)
		}
		*status |= MPD_Division_by_zero
		return Setspecial(sign, MPD_INF)
	}
	q, _ := qdivmodFinite(a, b, ctx, status)
	return Qfinalize(q, ctx, status)
}

// Qrem is mpd_qrem().
func Qrem(a, b *Mpd, ctx *Context, status *uint32) Mpd {
	if a.isspecial() || b.isspecial() {
		if r, ok := qcheckNans(a, b, ctx, status); ok {
			return r
		}
		if a.isinfinite() {
			return Seterror(MPD_Invalid_operation, status)
		}
		if b.isinfinite() {
			r := Qcopy(a, status)
			return Qfinalize(r, ctx, status)
		}
	}
	if b.iszerocoeff() {
		if a.iszerocoeff() {
			return Seterror(MPD_Division_undefined, status)
		}
		return Seterror(MPD_Invalid_operation, status)
	}
	_, r := qdivmodFinite(a, b, ctx, status)
	if (*status)&MPD_Division_impossible != 0 {
		return r
	}
	return Qfinalize(r, ctx, status)
}

func minInt64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}
