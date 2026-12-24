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

// Translates mpd_qpow, _mpd_qpow_int, _mpd_qpow_real, _qcheck_pow_one,
// _qcheck_pow_one_inf, _qcheck_pow_bounds, _lower_bound_zeta and
// mpd_qpowmod of mpdecimal.c.
package mpdec

// isInteger is _mpd_isint(): the value is integral when the exponent is
// non-negative or the coefficient has enough trailing zeros.
func (a *Mpd) isInteger() bool {
	if a.isspecial() {
		return false
	}
	if a.Coeff.isZero() {
		return true
	}
	return a.Exp+trailingZerosCoeff(a.Coeff, a.Digits) >= 0
}

// qcheckPowOneInf is _qcheck_pow_one_inf().
func qcheckPowOneInf(base *Mpd, resultsign uint8, ctx *Context, status *uint32) (Mpd, int) {
	cmp := cmpNumeric(ctx.Work, base, &mpdOne)
	if cmp == 0 {
		shift := ctx.Prec - 1
		result, _ := shiftlMpd(ctx.Work, &mpdOne, shift, status)
		result.Exp = -shift
		result.Flags = (result.Flags &^ MPD_NEG) | (resultsign & MPD_NEG)
		*status |= MPD_Inexact | MPD_Rounded
		return result, 0
	}
	return Mpd{}, cmp
}

// qcheckPowOne is _qcheck_pow_one(). A result of 0 means that the returned
// value is the result of the power.
func qcheckPowOne(base, exp *Mpd, resultsign uint8, ctx *Context, status *uint32) (Mpd, int) {
	cmp := cmpAbs(ctx.Work, base, &mpdOne)
	if cmp != 0 {
		return Mpd{}, cmp
	}
	var shift int64
	if exp.isInteger() {
		if exp.isnegative() {
			return Settriple(resultsign, 1, 0), 0
		}
		// 1.000**3 = 1.000000000
		workstatus := uint32(0)
		result := QmulI64(exp, -base.Exp, ctx, &workstatus)
		if workstatus&MPD_Errors != 0 {
			*status |= workstatus & MPD_Errors
			return result, 0
		}
		// digits-1 after exponentiation
		shift = QgetI64(&result, ctx.Work, &workstatus)
		// shift is MPD_SSIZE_MAX if result is too large
		if shift > ctx.Prec-1 {
			shift = ctx.Prec - 1
			*status |= MPD_Rounded
		}
	} else if base.ispositive() {
		shift = ctx.Prec - 1
		*status |= MPD_Inexact | MPD_Rounded
	} else {
		return Mpd{}, -2
	}
	result, ok := shiftlMpd(ctx.Work, &mpdOne, shift, status)
	if !ok {
		return result, 0
	}
	result.Exp = -shift
	result.Flags = (result.Flags &^ MPD_NEG) | (resultsign & MPD_NEG)
	return result, 0
}

// lowerBoundZeta is _lower_bound_zeta().
func lowerBoundZeta(x *Mpd, wk *Work, status *uint32) int64 {
	t := x.adjexp()
	if t > 0 {
		return expDigits(t) - 1
	}
	if t < -1 {
		return expDigits(t+1) - 1
	}
	maxctx := maxcontextWith(wk)
	scratch := Qsub(x, &mpdOne, &maxctx, status)
	if scratch.isspecial() {
		return MPD_SSIZE_MAX
	}
	u := scratch.adjexp()
	if t == 0 {
		return u - 2
	}
	return u - 1
}

// qcheckPowBounds is _qcheck_pow_bounds().
func qcheckPowBounds(x, y *Mpd, resultsign uint8, ctx *Context, status *uint32) (Mpd, bool) {
	absX := *x
	absX.Flags &^= MPD_NEG

	lbTheta := y.adjexp()
	lbZeta := lowerBoundZeta(&absX, ctx.Work, status)
	if lbZeta == MPD_SSIZE_MAX {
		return Seterror(MPD_Malloc_error, status), true
	}

	sign := (absX.adjexp() < 0) != (y.sign() != 0)
	if !sign {
		ubOmega := expDigits(ctx.Emax)
		if ubOmega < lbZeta+lbTheta {
			r := Settriple(resultsign, 1, MPD_EXP_INF)
			return Qfinalize(r, ctx, status), true
		}
	} else {
		ubOmega := expDigits(ctx.etiny())
		if ubOmega < lbZeta+lbTheta {
			r := Settriple(resultsign, 1, ctx.etiny()-1)
			return Qfinalize(r, ctx, status), true
		}
	}
	return Mpd{}, false
}

// qpowReal is _mpd_qpow_real().
func qpowReal(base, exp *Mpd, ctx *Context, status *uint32) Mpd {
	workctx := maxcontextWith(ctx.Work)
	workctx.Prec = base.Digits
	if ctx.Prec > workctx.Prec {
		workctx.Prec = ctx.Prec
	}
	workctx.Prec += 4 + MPD_EXPDIGITS
	workctx.Round = MPD_ROUND_HALF_EVEN
	workctx.Allcr = ctx.Allcr

	result := Qln(base, &workctx, &workctx.Status)
	result = Qmul(&result, exp, &workctx, &workctx.Status)
	result = Qexp(&result, &workctx, status)

	*status |= workctx.Status & MPD_Errors
	*status |= MPD_Inexact | MPD_Rounded
	return result
}

// Qpow is mpd_qpow().
func Qpow(base, exp *Mpd, ctx *Context, status *uint32) Mpd {
	resultsign := uint8(MPD_POS)
	intexp := false

	if base.isspecial() || exp.isspecial() {
		if r, ok := qcheckNans(base, exp, ctx, status); ok {
			return r
		}
	}
	if exp.isInteger() {
		intexp = true
		if base.isnegative() && exp.isOddInt() {
			resultsign = MPD_NEG
		}
	}

	if base.iszero() {
		if exp.iszero() {
			return Seterror(MPD_Invalid_operation, status)
		}
		if exp.isnegative() {
			return Setspecial(resultsign, MPD_INF)
		}
		return Settriple(resultsign, 0, 0)
	}
	if base.isnegative() {
		if !intexp || exp.isinfinite() {
			return Seterror(MPD_Invalid_operation, status)
		}
	}
	if exp.isinfinite() {
		r, cmp := qcheckPowOneInf(base, resultsign, ctx, status)
		if cmp == 0 {
			return r
		}
		cmp *= exp.arithSign()
		if cmp < 0 {
			return Settriple(resultsign, 0, 0)
		}
		return Setspecial(resultsign, MPD_INF)
	}
	if base.isinfinite() {
		if exp.iszero() {
			return Settriple(resultsign, 1, 0)
		}
		if exp.isnegative() {
			return Settriple(resultsign, 0, 0)
		}
		return Setspecial(resultsign, MPD_INF)
	}
	if exp.iszero() {
		return Settriple(resultsign, 1, 0)
	}
	if r, cmp := qcheckPowOne(base, exp, resultsign, ctx, status); cmp == 0 {
		return r
	}
	if r, done := qcheckPowBounds(base, exp, resultsign, ctx, status); done {
		return r
	}

	if intexp {
		return qpowInt(base, exp, resultsign, ctx, status)
	}
	result := qpowReal(base, exp, ctx, status)
	if !result.isspecial() && cmpNumeric(ctx.Work, &result, &mpdOne) == 0 {
		shift := ctx.Prec - 1
		result, _ = shiftlMpd(ctx.Work, &mpdOne, shift, status)
		result.Exp = -shift
	}
	if result.isinfinite() {
		result = Settriple(MPD_POS, 1, MPD_EXP_INF)
	}
	return Qfinalize(result, ctx, status)
}
