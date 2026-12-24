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

// Translates mpd_qexp, _mpd_qexp, _mpd_qexp_check_one,
// _mpd_get_exp_iterations, _mpd_qpow_uint, _mpd_qpow_mpd, _mpd_zeropad and
// the integer power functions of mpdecimal.c.
package mpdec

import "math"

var mpdOne = Settriple(MPD_POS, 1, 0)

func wordDigits(word uint64) int64 {
	return smallDigits(word)
}

func expDigits(exp int64) int64 {
	if exp < 0 {
		exp = -exp
	}
	return smallDigits(uint64(exp))
}

// zeropad is _mpd_zeropad().
func zeropad(r Mpd, ctx *Context, status *uint32) Mpd {
	if !r.isspecial() && !r.iszero() && r.Digits < ctx.Prec {
		shift := ctx.Prec - r.Digits
		r2, ok := shiftlMpd(ctx.Work, &r, shift, status)
		if !ok {
			*status |= MPD_Malloc_error
			return r
		}
		r2.Exp -= shift
		return r2
	}
	return r
}

// qpowUint is _mpd_qpow_uint(): power with a machine-word exponent by
// squaring, all intermediate results rounded to ctx.
func qpowUint(base *Mpd, exp uint64, resultsign uint8, ctx *Context, status *uint32) Mpd {
	workstatus := uint32(0)
	if exp == 0 {
		return Settriple(resultsign, 1, 0)
	}
	result := Qcopy(base, status)
	// Highest set bit of exp.
	n := uint64(1) << (bits64(exp) - 1)
	for n >>= 1; n != 0; n >>= 1 {
		ctx.Work.did(loopCost)
		result = Qmul(&result, &result, ctx, &workstatus)
		if exp&n != 0 {
			result = Qmul(&result, base, ctx, &workstatus)
		}
		if result.isspecial() || (result.iszerocoeff() && workstatus&MPD_Clamped != 0) {
			break
		}
	}
	*status |= workstatus
	result.Flags = (result.Flags &^ MPD_NEG) | (resultsign & MPD_NEG)
	return result
}

func bits64(x uint64) uint {
	if x == 0 {
		return 0
	}
	u := uint(0)
	for x != 0 {
		x >>= 1
		u++
	}
	return u
}

// qpowMpd is _mpd_qpow_mpd(): integer power with a decimal exponent.
func qpowMpd(tbase, texp *Mpd, resultsign uint8, ctx *Context, status *uint32) Mpd {
	workstatus := uint32(0)
	maxctx := maxcontextWith(ctx.Work)
	two := Settriple(MPD_POS, 2, 0)
	result := Qcopy(&mpdOne, status)
	texpv := *texp
	tbasev := *tbase
	for !texpv.iszero() {
		ctx.Work.did(loopCost)
		if texpv.Coeff.isOdd() {
			result = Qmul(&result, &tbasev, ctx, &workstatus)
			*status |= workstatus
			if result.isspecial() || (result.iszerocoeff() && workstatus&MPD_Clamped != 0) {
				break
			}
		}
		tbasev = Qmul(&tbasev, &tbasev, ctx, &workstatus)
		texpv = Qdivint(&texpv, &two, &maxctx, &workstatus)
		if tbasev.isnan() || texpv.isnan() {
			return Seterror(workstatus&MPD_Errors, status)
		}
	}
	result.Flags = (result.Flags &^ MPD_NEG) | (resultsign & MPD_NEG)
	return result
}

// qpowInt is _mpd_qpow_int(): power with an integral exponent.
func qpowInt(base, exp *Mpd, resultsign uint8, ctx *Context, status *uint32) Mpd {
	workctx := workcontext(ctx)
	workctx.Prec += exp.Digits + exp.Exp + 2
	workctx.Round = MPD_ROUND_HALF_EVEN
	workctx.Clamp = 0

	var tbase Mpd
	if exp.isnegative() {
		workstatus := uint32(0)
		workctx.Prec++
		tbase = Qdiv(&mpdOne, base, &workctx, &workstatus)
		*status |= workstatus
		if workstatus&MPD_Errors != 0 {
			return Setspecial(MPD_POS, MPD_NAN)
		}
	} else {
		tbase = Qcopy(base, status)
	}

	var result Mpd
	workstatus := uint32(0)
	n := qabsUint(exp, ctx.Work, &workstatus)
	if workstatus&MPD_Invalid_operation != 0 {
		texp := Qcopy(exp, status)
		result = qpowMpd(&tbase, &texp, resultsign, &workctx, status)
	} else {
		result = qpowUint(&tbase, n, resultsign, &workctx, status)
	}

	if result.isinfinite() {
		result = Settriple(resultsign, 1, MPD_EXP_INF)
	}
	return Qfinalize(result, ctx, status)
}

// qexpCheckOne is _mpd_qexp_check_one().
func qexpCheckOne(a *Mpd, ctx *Context, status *uint32) (Mpd, bool) {
	lim := Settriple(MPD_POS, 9, -(ctx.Prec + 1))
	aa := *a
	aa.Flags &^= MPD_NEG
	if cmpNumeric(ctx.Work, &aa, &lim) <= 0 {
		*status |= MPD_Rounded | MPD_Inexact
		return Settriple(MPD_POS, 1, 0), true
	}
	return Mpd{}, false
}

func getExpIterations(r *Mpd, p int64) int64 {
	if p > 1<<52 {
		return MPD_SSIZE_MAX
	}
	log10pbyr := (wordDigits(uint64(p)) - 1) - (r.adjexp() + 1)
	n := int64(math.Ceil((1.43503*float64(p) - 1.182) / float64(log10pbyr)))
	if n >= 3 {
		return n
	}
	return 3
}

// qexpInner is _mpd_qexp().
func qexpInner(a *Mpd, ctx *Context, status *uint32) Mpd {
	if a.iszerocoeff() {
		return Settriple(MPD_POS, 1, 0)
	}
	t := a.Digits + a.Exp
	if t < 0 {
		t = 0
	}
	if t > 19 { // MPD_EXP_MAX_T for CONFIG_64
		if a.ispositive() {
			*status |= MPD_Overflow | MPD_Inexact | MPD_Rounded
			return Setspecial(MPD_POS, MPD_INF)
		}
		r := Settriple(MPD_POS, 0, ctx.etiny())
		*status |= MPD_Inexact | MPD_Rounded | MPD_Subnormal | MPD_Underflow | MPD_Clamped
		return r
	}

	if r, ok := qexpCheckOne(a, ctx, status); ok {
		return r
	}

	workctx := maxcontextWith(ctx.Work)
	workctx.Prec = ctx.Prec + t + 2
	if workctx.Prec < 10 {
		workctx.Prec = 10
	}
	workctx.Round = MPD_ROUND_HALF_EVEN

	result := Qcopy(a, status)
	result.Exp -= t

	n := getExpIterations(&result, workctx.Prec)
	if n == MPD_SSIZE_MAX {
		return Seterror(MPD_Invalid_operation, status)
	}

	sum := Settriple(MPD_POS, 1, 0)
	for j := n - 1; j >= 1; j-- {
		ctx.Work.did(loopCost)
		word := Settriple(MPD_POS, uint64(j), 0)
		tmp := Qdiv(&result, &word, &workctx, &workctx.Status)
		sum = Qfma(&sum, &tmp, &mpdOne, &workctx, &workctx.Status)
	}

	result = qpowUint(&sum, pow10(t), MPD_POS, &workctx, status)
	*status |= workctx.Status & MPD_Errors
	*status |= MPD_Inexact | MPD_Rounded
	return result
}

func pow10(n int64) uint64 {
	if n < 20 {
		return mpdPow10[n]
	}
	// orochi: CONFIG_64 uses a single squaring chain with a word exponent;
	// t is at most 19 here, so this is unreachable in practice.
	x := uint64(1)
	for i := int64(0); i < n; i++ {
		x *= 10
	}
	return x
}

// Qexp is mpd_qexp().
func Qexp(a *Mpd, ctx *Context, status *uint32) Mpd {
	if a.isspecial() {
		if r, ok := qcheckNan(a, ctx, status); ok {
			return r
		}
		if a.isnegative() {
			return Settriple(MPD_POS, 0, 0)
		}
		return Setspecial(MPD_POS, MPD_INF)
	}
	if a.iszerocoeff() {
		return Settriple(MPD_POS, 1, 0)
	}

	workctx := *ctx
	workctx.Round = MPD_ROUND_HALF_EVEN

	if ctx.Allcr != 0 {
		workctx.Clamp = 0
		prec := ctx.Prec + 3
		var result Mpd
		for {
			workctx.Prec = prec
			workstatus := uint32(0)
			result = qexpInner(a, &workctx, &workstatus)
			*status |= workstatus

			ulpexp := result.Exp + result.Digits - workctx.Prec
			if workstatus&MPD_Underflow != 0 {
				ulpexp = result.Exp
			}
			ulp := Settriple(MPD_POS, 1, ulpexp)

			workctx.Prec = ctx.Prec
			t1 := Qadd(&result, &ulp, &workctx, &workctx.Status)
			t2 := Qsub(&result, &ulp, &workctx, &workctx.Status)
			cmpstatus := uint32(0)
			if result.isspecial() || result.iszerocoeff() || Qcmp(&t1, &t2, ctx.Work, &cmpstatus) == 0 {
				workctx.Clamp = ctx.Clamp
				result = zeropad(result, &workctx, status)
				CheckUnderflow(&result, &workctx, status)
				return Qfinalize(result, &workctx, status)
			}
			prec += MPD_RDIGITS
		}
	}
	result := qexpInner(a, &workctx, status)
	result = zeropad(result, &workctx, status)
	CheckUnderflow(&result, &workctx, status)
	return Qfinalize(result, &workctx, status)
}
