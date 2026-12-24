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

// Translates mpd_qmax, mpd_qmin, mpd_qmax_mag, mpd_qmin_mag,
// mpd_qrem_near, mpd_qnext_plus, mpd_qnext_minus, mpd_qnext_toward and
// mpd_qfma of mpdecimal.c.
package mpdec

// workcontext is mpd_workcontext(): precision, exponents, rounding, clamp
// and allcr are copied; traps, status and newtrap are cleared.
func workcontext(ctx *Context) Context {
	return Context{
		Prec:  ctx.Prec,
		Emax:  ctx.Emax,
		Emin:  ctx.Emin,
		Round: ctx.Round,
		Clamp: ctx.Clamp,
		Allcr: ctx.Allcr,
		Work:  ctx.Work,
	}
}

// cmpNumequal is _mpd_cmp_numequal(): the tie-break of numerically equal
// operands by sign and exponent.
func cmpNumequal(a, b *Mpd) int {
	if a.sign() != b.sign() {
		return int(b.sign()) - int(a.sign())
	}
	c := 1
	if a.Exp < b.Exp {
		c = -1
	}
	return c * a.arithSign()
}

func qmaxmin(a, b *Mpd, ctx *Context, status *uint32, wantMax, mag bool) Mpd {
	if a.isqnan() && !b.isnan() {
		r := Qcopy(b, status)
		return Qfinalize(r, ctx, status)
	}
	if b.isqnan() && !a.isnan() {
		r := Qcopy(a, status)
		return Qfinalize(r, ctx, status)
	}
	if r, ok := qcheckNans(a, b, ctx, status); ok {
		return r
	}
	var c int
	if mag {
		c = cmpAbs(ctx.Work, a, b)
	} else {
		c = cmpNumeric(ctx.Work, a, b)
	}
	if c == 0 {
		c = cmpNumequal(a, b)
	}
	pickA := (c < 0) != wantMax
	var r Mpd
	if pickA {
		r = Qcopy(a, status)
	} else {
		r = Qcopy(b, status)
	}
	return Qfinalize(r, ctx, status)
}

// Qmax is mpd_qmax().
func Qmax(a, b *Mpd, ctx *Context, status *uint32) Mpd {
	return qmaxmin(a, b, ctx, status, true, false)
}

// Qmin is mpd_qmin().
func Qmin(a, b *Mpd, ctx *Context, status *uint32) Mpd {
	return qmaxmin(a, b, ctx, status, false, false)
}

// QmaxMag is mpd_qmax_mag().
func QmaxMag(a, b *Mpd, ctx *Context, status *uint32) Mpd {
	return qmaxmin(a, b, ctx, status, true, true)
}

// QminMag is mpd_qmin_mag().
func QminMag(a, b *Mpd, ctx *Context, status *uint32) Mpd {
	return qmaxmin(a, b, ctx, status, false, true)
}

// QremNear is mpd_qrem_near().
func QremNear(a, b *Mpd, ctx *Context, status *uint32) Mpd {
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

	q, r := qdivmodFinite(a, b, ctx, status)
	if q.isnan() || r.isnan() {
		return Qfinalize(r, ctx, status)
	}
	if r.iszerocoeff() {
		return Qfinalize(r, ctx, status)
	}

	expdiff := b.adjexp() - r.adjexp()
	if -1 <= expdiff && expdiff <= 1 {
		allnine := q.Coeff.isAllNines()
		qdigits := q.Digits
		isodd := q.Coeff.isOdd()

		wctx := maxcontextWith(ctx.Work)
		wctx.Status = 0
		var q2 Mpd
		if a.sign() == b.sign() {
			q2 = Qsub(&r, b, &wctx, &wctx.Status)
		} else {
			q2 = Qadd(&r, b, &wctx, &wctx.Status)
		}
		if wctx.Status&MPD_Errors != 0 {
			e := Seterror(wctx.Status&MPD_Errors, status)
			return e
		}
		cmp := cmpAbs(ctx.Work, &q2, &r)
		if cmp < 0 || (cmp == 0 && isodd) {
			if allnine && qdigits == ctx.Prec {
				return Seterror(MPD_Division_impossible, status)
			}
			r = Qcopy(&q2, status)
		}
	}
	return Qfinalize(r, ctx, status)
}

// QnextPlus is mpd_qnext_plus().
func QnextPlus(a *Mpd, ctx *Context, status *uint32) Mpd {
	tiny := Settriple(MPD_POS, 1, ctx.etiny()-1)
	if a.isspecial() {
		if r, ok := qcheckNan(a, ctx, status); ok {
			return r
		}
		if a.ispositive() {
			return Qcopy(a, status)
		}
		r, failed := maxcoeff(ctx, status)
		if failed {
			return r
		}
		r.Flags |= MPD_NEG
		r.Exp = ctx.etop()
		return r
	}
	wctx := workcontext(ctx)
	wctx.Round = MPD_ROUND_CEILING
	r := Qcopy(a, status)
	r = Qfinalize(r, &wctx, &wctx.Status)
	if wctx.Status&(MPD_Inexact|MPD_Errors) != 0 {
		*status |= wctx.Status & MPD_Errors
		return r
	}
	wctx.Status = 0
	r = Qadd(a, &tiny, &wctx, &wctx.Status)
	*status |= wctx.Status & MPD_Errors
	return r
}

// QnextMinus is mpd_qnext_minus().
func QnextMinus(a *Mpd, ctx *Context, status *uint32) Mpd {
	tiny := Settriple(MPD_POS, 1, ctx.etiny()-1)
	if a.isspecial() {
		if r, ok := qcheckNan(a, ctx, status); ok {
			return r
		}
		if a.isnegative() {
			return Qcopy(a, status)
		}
		r, failed := maxcoeff(ctx, status)
		if failed {
			return r
		}
		r.Exp = ctx.etop()
		return r
	}
	wctx := workcontext(ctx)
	wctx.Round = MPD_ROUND_FLOOR
	r := Qcopy(a, status)
	r = Qfinalize(r, &wctx, &wctx.Status)
	if wctx.Status&(MPD_Inexact|MPD_Errors) != 0 {
		*status |= wctx.Status & MPD_Errors
		return r
	}
	wctx.Status = 0
	r = Qsub(a, &tiny, &wctx, &wctx.Status)
	*status |= wctx.Status & MPD_Errors
	return r
}

// Qfma is mpd_qfma().
func Qfma(a, b, c *Mpd, ctx *Context, status *uint32) Mpd {
	workstatus := uint32(0)
	r := qmulUnfinalized(a, b, ctx, &workstatus)
	if workstatus&MPD_Invalid_operation == 0 {
		r = Qadd(&r, c, ctx, &workstatus)
	}
	*status |= workstatus
	return r
}
