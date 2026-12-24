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

// Multiplication and unary sign operations of mpdecimal.c.
package mpdec

func qmulInf(a, b *Mpd, status *uint32) Mpd {
	if a.isinfinite() {
		if b.iszero() {
			return Seterror(MPD_Invalid_operation, status)
		}
		return Setspecial(a.sign()^b.sign(), MPD_INF)
	}
	if a.iszero() {
		return Seterror(MPD_Invalid_operation, status)
	}
	return Setspecial(a.sign()^b.sign(), MPD_INF)
}

func qmulUnfinalized(a, b *Mpd, ctx *Context, status *uint32) Mpd {
	if a.isspecial() || b.isspecial() {
		if r, ok := qcheckNans(a, b, ctx, status); ok {
			return r
		}
		return qmulInf(a, b, status)
	}
	c := mulCoeff(ctx.Work, a.Coeff, b.Coeff)
	r := Mpd{
		Flags: a.sign() ^ b.sign(),
		Exp:   a.Exp + b.Exp,
		Coeff: c,
	}
	return r.freshDigits()
}

// Qmul is mpd_qmul().
func Qmul(a, b *Mpd, ctx *Context, status *uint32) Mpd {
	r := qmulUnfinalized(a, b, ctx, status)
	return Qfinalize(r, ctx, status)
}

func qmulExact(a, b *Mpd, ctx *Context, status *uint32) Mpd {
	workstatus := uint32(0)
	r := Qmul(a, b, ctx, &workstatus)
	*status |= workstatus
	if workstatus&(MPD_Inexact|MPD_Rounded|MPD_Clamped) != 0 {
		return Seterror(MPD_Invalid_operation, status)
	}
	return r
}

// Qminus is mpd_qminus().
func Qminus(a *Mpd, ctx *Context, status *uint32) Mpd {
	if a.isspecial() {
		if r, ok := qcheckNan(a, ctx, status); ok {
			return r
		}
	}
	var r Mpd
	if a.iszero() && ctx.Round != MPD_ROUND_FLOOR {
		r = QcopyAbs(a, status)
	} else {
		r = QcopyNegate(a, status)
	}
	return Qfinalize(r, ctx, status)
}

// Qplus is mpd_qplus().
func Qplus(a *Mpd, ctx *Context, status *uint32) Mpd {
	if a.isspecial() {
		if r, ok := qcheckNan(a, ctx, status); ok {
			return r
		}
	}
	var r Mpd
	if a.iszero() && ctx.Round != MPD_ROUND_FLOOR {
		r = QcopyAbs(a, status)
	} else {
		r = Qcopy(a, status)
	}
	return Qfinalize(r, ctx, status)
}

// Qabs is mpd_qabs().
func Qabs(a *Mpd, ctx *Context, status *uint32) Mpd {
	if a.isspecial() {
		if r, ok := qcheckNan(a, ctx, status); ok {
			return r
		}
	}
	r := QcopyAbs(a, status)
	return Qfinalize(r, ctx, status)
}

// QmulI64 is mpd_qmul_i64().
func QmulI64(a *Mpd, x int64, ctx *Context, status *uint32) Mpd {
	maxctx := Maxcontext()
	st := uint32(0)
	b := QsetI64(x, &maxctx, &st)
	*status |= st
	return Qmul(a, &b, ctx, status)
}

// QmulU64 is mpd_qmul_u64().
func QmulU64(a *Mpd, x uint64, ctx *Context, status *uint32) Mpd {
	maxctx := Maxcontext()
	st := uint32(0)
	b := QsetU64(x, &maxctx, &st)
	*status |= st
	return Qmul(a, &b, ctx, status)
}
