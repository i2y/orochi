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

// Translates mpd_qpowmod and _mpd_qpowmod_uint of mpdecimal.c.
package mpdec

// qpowmodUint is _mpd_qpowmod_uint().
func qpowmodUint(base *Mpd, exp uint64, mod *Mpd, wk *Work, status *uint32) (result, newBase Mpd) {
	maxcontext := maxcontextWith(wk)
	result = Qcopy(&mpdOne, status)
	b := *base
	for exp > 0 {
		wk.did(loopCost)
		if exp&1 != 0 {
			result = qmulExact(&result, &b, &maxcontext, status)
			result = Qrem(&result, mod, &maxcontext, status)
		}
		b = qmulExact(&b, &b, &maxcontext, status)
		b = Qrem(&b, mod, &maxcontext, status)
		exp >>= 1
	}
	return result, b
}

// Qpowmod is mpd_qpowmod().
func Qpowmod(base, exp, mod *Mpd, ctx *Context, status *uint32) Mpd {
	if base.isspecial() || exp.isspecial() || mod.isspecial() {
		if r, ok := qcheck3Nans(base, exp, mod, ctx, status); ok {
			return r
		}
		return Seterror(MPD_Invalid_operation, status)
	}
	if !base.isInteger() || !exp.isInteger() || !mod.isInteger() {
		return Seterror(MPD_Invalid_operation, status)
	}
	if mod.iszerocoeff() {
		return Seterror(MPD_Invalid_operation, status)
	}
	if mod.Digits+mod.Exp > ctx.Prec {
		return Seterror(MPD_Invalid_operation, status)
	}

	sign := uint8(MPD_POS)
	if base.isnegative() && exp.isOddInt() {
		sign = MPD_NEG
	}
	if exp.iszerocoeff() {
		if base.iszerocoeff() {
			return Seterror(MPD_Invalid_operation, status)
		}
		r := uint64(1)
		if cmpAbs(ctx.Work, mod, &mpdOne) == 0 {
			r = 0
		}
		return Settriple(sign, r, 0)
	}
	if exp.isnegative() {
		return Seterror(MPD_Invalid_operation, status)
	}
	if base.iszerocoeff() {
		return Settriple(sign, 0, 0)
	}

	maxcontext := maxcontextWith(ctx.Work)
	tmod := Qrescale(mod, 0, &maxcontext, &maxcontext.Status)
	if maxcontext.Status&MPD_Errors != 0 {
		return Seterror(maxcontext.Status&MPD_Errors, status)
	}
	maxcontext.Status = 0
	tmod.Flags &^= MPD_NEG

	tbase := QroundToInt(base, &maxcontext, status)
	tbase.Flags &^= MPD_NEG
	tbaseExp := tbase.Exp
	tbase.Exp = 0

	texp := QroundToInt(exp, &maxcontext, status)
	texpExp := texp.Exp
	texp.Exp = 0

	// base = (base.int % modulo * pow(10, base.exp, modulo)) % modulo
	tbase = Qrem(&tbase, &tmod, &maxcontext, status)
	result, _ := shiftlMpd(ctx.Work, &mpdOne, tbaseExp, status)
	result = Qrem(&result, &tmod, &maxcontext, status)
	tbase = qmulExact(&tbase, &result, &maxcontext, status)
	tbase = Qrem(&tbase, &tmod, &maxcontext, status)
	if tbase.isspecial() || texp.isspecial() || tmod.isspecial() {
		return Setspecial(MPD_POS, MPD_NAN)
	}

	for i := int64(0); i < texpExp; i++ {
		// _mpd_qpowmod_uint(&tmp, &tbase, 10, ...) leaves the base squared
		// to the tenth power in tmp and the exhausted base in tbase; the
		// two are swapped, so tbase becomes the new power.
		tmp, exhausted := qpowmodUint(&tbase, 10, &tmod, ctx.Work, status)
		_ = exhausted
		tbase = tmp
	}
	if tbase.isspecial() {
		return Setspecial(MPD_POS, MPD_NAN)
	}

	result = Qcopy(&mpdOne, status)
	two := Settriple(MPD_POS, 2, 0)
	for texp.isfinite() && !texp.iszero() {
		ctx.Work.did(loopCost)
		if texp.isOddInt() {
			result = qmulExact(&result, &tbase, &maxcontext, status)
			result = Qrem(&result, &tmod, &maxcontext, status)
		}
		tbase = qmulExact(&tbase, &tbase, &maxcontext, status)
		tbase = Qrem(&tbase, &tmod, &maxcontext, status)
		texp = Qdivint(&texp, &two, &maxcontext, status)
	}
	if texp.isspecial() || tbase.isspecial() || tmod.isspecial() || result.isspecial() {
		return Setspecial(MPD_POS, MPD_NAN)
	}
	result.Flags = (result.Flags &^ MPD_NEG) | (sign & MPD_NEG)
	return result
}
