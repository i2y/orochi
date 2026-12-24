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

// Quantize, reduce, rescale and integral rounding of mpdecimal.c.
package mpdec

func shiftrMpd(wk *Work, a *Mpd, n int64) (Mpd, uint64) {
	r := a.copy()
	c, rnd := shiftrCoeff(wk, a.Coeff, a.Digits, n)
	r.Coeff = c
	r.Digits = coeffDigits(c)
	if c.isZero() {
		r.Digits = 1
	}
	return r, rnd
}

func shiftlMpd(wk *Work, a *Mpd, n int64, status *uint32) (Mpd, bool) {
	c, ok := shiftlCoeff(wk, a.Coeff, n)
	if !ok {
		return Seterror(MPD_Malloc_error, status), false
	}
	r := a.copy()
	r.Coeff = c
	if !r.Coeff.isZero() {
		r.Digits = a.Digits + n
	}
	return r, true
}

// Qquantize is mpd_qquantize().
func Qquantize(a, b *Mpd, ctx *Context, status *uint32) Mpd {
	workstatus := uint32(0)
	if a.isspecial() || b.isspecial() {
		if r, ok := qcheckNans(a, b, ctx, status); ok {
			return r
		}
		if a.isinfinite() && b.isinfinite() {
			return Qcopy(a, status)
		}
		return Seterror(MPD_Invalid_operation, status)
	}
	if b.Exp > ctx.Emax || b.Exp < ctx.etiny() {
		return Seterror(MPD_Invalid_operation, status)
	}
	if a.iszero() {
		r := Settriple(a.sign(), 0, b.Exp)
		return Qfinalize(r, ctx, status)
	}

	expdiff := a.Exp - b.Exp
	if a.Digits+expdiff > ctx.Prec {
		return Seterror(MPD_Invalid_operation, status)
	}
	var r Mpd
	if expdiff >= 0 {
		var ok bool
		r, ok = shiftlMpd(ctx.Work, a, expdiff, status)
		if !ok {
			return r
		}
		r.Exp = b.Exp
	} else {
		shift := -expdiff
		var rnd uint64
		r, rnd = shiftrMpd(ctx.Work, a, shift)
		r.Exp = b.Exp
		var fit bool
		r, fit = r.applyRoundFit(rnd, ctx, status)
		if !fit {
			return r
		}
		workstatus |= MPD_Rounded
		if rnd != 0 {
			workstatus |= MPD_Inexact
		}
	}

	if r.adjexp() > ctx.Emax || r.adjexp() < ctx.etiny() {
		return Seterror(MPD_Invalid_operation, status)
	}
	*status |= workstatus
	return Qfinalize(r, ctx, status)
}

// Qreduce is mpd_qreduce().
func Qreduce(a *Mpd, ctx *Context, status *uint32) Mpd {
	signA := a.sign()
	if a.isspecial() {
		if r, ok := qcheckNan(a, ctx, status); ok {
			return r
		}
		return Qcopy(a, status)
	}
	r := Qcopy(a, status)
	r = Qfinalize(r, ctx, status)
	if r.isspecial() {
		return r
	}
	if r.iszero() {
		return Settriple(signA, 0, 0)
	}
	shift := trailingZerosCoeff(r.Coeff, r.Digits)
	maxexp := ctx.Emax
	if ctx.Clamp != 0 {
		maxexp = ctx.etop()
	}
	maxshift := maxexp - r.Exp
	if shift > maxshift {
		shift = maxshift
	}
	if shift > 0 {
		r.Coeff, _ = shiftrCoeff(ctx.Work, r.Coeff, r.Digits, shift)
		r.Digits -= shift
		r.Exp += shift
	}
	return r
}

func qrescale(a *Mpd, exp int64, ctx *Context, status *uint32) Mpd {
	if a.isspecial() {
		return Qcopy(a, status)
	}
	if a.iszero() {
		return Settriple(a.sign(), 0, exp)
	}
	expdiff := a.Exp - exp
	var r Mpd
	if expdiff >= 0 {
		if a.Digits+expdiff > MPD_MAX_PREC+1 {
			return Seterror(MPD_Invalid_operation, status)
		}
		var ok bool
		r, ok = shiftlMpd(ctx.Work, a, expdiff, status)
		if !ok {
			return r
		}
		r.Exp = exp
	} else {
		var rnd uint64
		r, rnd = shiftrMpd(ctx.Work, a, -expdiff)
		r.Exp = exp
		r = r.applyRoundExcess(rnd, ctx, status)
		*status |= MPD_Rounded
		if rnd != 0 {
			*status |= MPD_Inexact
		}
	}
	if r.issubnormal(ctx) {
		*status |= MPD_Subnormal
	}
	return r
}

// Qrescale is mpd_qrescale().
func Qrescale(a *Mpd, exp int64, ctx *Context, status *uint32) Mpd {
	if exp > MPD_MAX_EMAX+1 || exp < MPD_MIN_ETINY {
		return Seterror(MPD_Invalid_operation, status)
	}
	return qrescale(a, exp, ctx, status)
}

// QrescaleFmt is mpd_qrescale_fmt().
func QrescaleFmt(a *Mpd, exp int64, ctx *Context, status *uint32) Mpd {
	if exp > MPD_MAX_EMAX+1 || exp < MPD_MIN_ETINY-MPD_MAX_PREC {
		return Seterror(MPD_Invalid_operation, status)
	}
	return qrescale(a, exp, ctx, status)
}

const (
	toIntExact = iota
	toIntSilent
	toIntTrunc
)

func qroundToIntegral(action int, a *Mpd, ctx *Context, status *uint32) Mpd {
	if a.isspecial() {
		if r, ok := qcheckNan(a, ctx, status); ok {
			return r
		}
		return Qcopy(a, status)
	}
	if a.Exp >= 0 {
		return Qcopy(a, status)
	}
	if a.iszerocoeff() {
		return Settriple(a.sign(), 0, 0)
	}
	r, rnd := shiftrMpd(ctx.Work, a, -a.Exp)
	r.Exp = 0
	if action == toIntExact || action == toIntSilent {
		r = r.applyRoundExcess(rnd, ctx, status)
		if action == toIntExact {
			*status |= MPD_Rounded
			if rnd != 0 {
				*status |= MPD_Inexact
			}
		}
	}
	return r
}

// QroundToIntx is mpd_qround_to_intx().
func QroundToIntx(a *Mpd, ctx *Context, status *uint32) Mpd {
	return qroundToIntegral(toIntExact, a, ctx, status)
}

// QroundToInt is mpd_qround_to_int().
func QroundToInt(a *Mpd, ctx *Context, status *uint32) Mpd {
	return qroundToIntegral(toIntSilent, a, ctx, status)
}

// Qtrunc is mpd_qtrunc().
func Qtrunc(a *Mpd, ctx *Context, status *uint32) Mpd {
	if a.isspecial() {
		return Seterror(MPD_Invalid_operation, status)
	}
	return qroundToIntegral(toIntTrunc, a, ctx, status)
}

// Qfloor is mpd_qfloor().
func Qfloor(a *Mpd, ctx *Context, status *uint32) Mpd {
	if a.isspecial() {
		return Seterror(MPD_Invalid_operation, status)
	}
	workctx := *ctx
	workctx.Round = MPD_ROUND_FLOOR
	return qroundToIntegral(toIntSilent, a, &workctx, status)
}

// Qceil is mpd_qceil().
func Qceil(a *Mpd, ctx *Context, status *uint32) Mpd {
	if a.isspecial() {
		return Seterror(MPD_Invalid_operation, status)
	}
	workctx := *ctx
	workctx.Round = MPD_ROUND_CEILING
	return qroundToIntegral(toIntSilent, a, &workctx, status)
}

// SameQuantum is mpd_same_quantum().
func SameQuantum(a, b *Mpd) bool {
	if a.isspecial() || b.isspecial() {
		return (a.isnan() && b.isnan()) || (a.isinfinite() && b.isinfinite())
	}
	return a.Exp == b.Exp
}
