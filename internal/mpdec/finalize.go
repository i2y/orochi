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

// Constructors, copying, rounding and finalization, translated from
// mpdecimal.c.
package mpdec

// NewZero returns +0E+0.
func NewZero() Mpd {
	return Mpd{Exp: 0, Digits: 1, Coeff: coeffSmall(0)}
}

// Settriple is _settriple().
func Settriple(sign uint8, coeff uint64, exp int64) Mpd {
	return Mpd{Flags: sign & MPD_NEG, Exp: exp, Digits: smallDigits(coeff), Coeff: coeffSmall(coeff)}
}

func settripleCoeff(sign uint8, c coefficient, exp int64) Mpd {
	return Mpd{Flags: sign & MPD_NEG, Exp: exp, Digits: coeffDigits(c), Coeff: c}
}

// Setspecial is mpd_setspecial().
func Setspecial(sign uint8, typ uint8) Mpd {
	return Mpd{Flags: (sign & MPD_NEG) | typ, Digits: 0, Coeff: coeffSmall(0)}
}

// Seterror is mpd_seterror().
func Seterror(flags uint32, status *uint32) Mpd {
	*status |= flags
	return Setspecial(MPD_POS, MPD_NAN)
}

func (a Mpd) copy() Mpd {
	// The coefficient is immutable, so a shallow copy is a full decimal copy.
	return a
}

// Qcopy is mpd_qcopy().
func Qcopy(a *Mpd, status *uint32) Mpd { return a.copy() }

func (a Mpd) withCoeff(c coefficient, digits int64) Mpd {
	a.Coeff = c
	a.Digits = digits
	return a
}

func (a Mpd) freshDigits() Mpd {
	a.Digits = coeffDigits(a.Coeff)
	if a.Coeff.isZero() && !a.isspecial() {
		a.Digits = 1
	}
	return a
}

func (a Mpd) zerocoeff() Mpd {
	a.Coeff = coeffSmall(0)
	a.Digits = 1
	return a
}

func maxcoeff(ctx *Context, status *uint32) (Mpd, bool) {
	if ctx.Prec > maxCoefficientDigits {
		*status |= MPD_Malloc_error
		return Setspecial(MPD_POS, MPD_NAN), true
	}
	return Mpd{Digits: ctx.Prec, Coeff: coeffNines(ctx.Prec)}, false
}

// capToPrec cuts off the most significant digits so that the rest fits in
// ctx.Prec. It is only used by NaN payload canonicalization in this Go
// representation.
func (a Mpd) capToPrec(prec int64) Mpd {
	if a.Coeff.isZero() || a.Digits <= prec {
		return a
	}
	if prec <= 0 {
		a.Coeff = coeffSmall(0)
		a.Digits = 0
		return a
	}
	a.Coeff = a.Coeff.modPow10(prec)
	if a.Coeff.isZero() {
		a.Digits = 1
	} else {
		a.Digits = coeffDigits(a.Coeff)
	}
	return a
}

func (a Mpd) fixNan(ctx *Context) Mpd {
	if !a.isnan() {
		return a
	}
	prec := ctx.Prec - int64(ctx.Clamp)
	return a.capToPrec(prec)
}

func roundIncr(dec *Mpd, rnd uint64, ctx *Context) bool {
	switch ctx.Round {
	case MPD_ROUND_DOWN, MPD_ROUND_TRUNC:
		return false
	case MPD_ROUND_HALF_UP:
		return rnd >= 5
	case MPD_ROUND_HALF_EVEN:
		return rnd > 5 || (rnd == 5 && dec.Coeff.isOdd())
	case MPD_ROUND_CEILING:
		return !(rnd == 0 || dec.isnegative())
	case MPD_ROUND_FLOOR:
		return !(rnd == 0 || dec.ispositive())
	case MPD_ROUND_HALF_DOWN:
		return rnd > 5
	case MPD_ROUND_UP:
		return rnd != 0
	case MPD_ROUND_05UP:
		ld := dec.Coeff.lsd()
		return rnd != 0 && (ld == 0 || ld == 5)
	default:
		return false
	}
}

func (a Mpd) incremented(wk *Work) Mpd {
	a.Coeff = incrCoeff(wk, a.Coeff)
	a.Digits = coeffDigits(a.Coeff)
	return a
}

func (a Mpd) applyRound(rnd uint64, ctx *Context, status *uint32) Mpd {
	if roundIncr(&a, rnd, ctx) {
		a = a.incremented(ctx.Work)
		if a.Digits > ctx.Prec {
			// The increment of an all-nines full-precision coefficient is a
			// power of ten: keep prec digits and adjust the exponent.
			if a.Coeff.isZero() {
				return a
			}
			var nr uint64
			a.Coeff, nr = shiftrCoeff(ctx.Work, a.Coeff, a.Digits, 1)
			if nr != 0 {
				// Impossible for a power of ten; keep the exact C structure's
				// fallback behavior by truncating the known trailing zero.
			}
			a.Exp++
			a.Digits = ctx.Prec
			a = a.checkExp(ctx, status)
		}
	}
	return a
}

func (a Mpd) applyRoundExcess(rnd uint64, ctx *Context, status *uint32) Mpd {
	if roundIncr(&a, rnd, ctx) {
		a = a.incremented(ctx.Work)
	}
	return a
}

func (a Mpd) applyRoundFit(rnd uint64, ctx *Context, status *uint32) (Mpd, bool) {
	if roundIncr(&a, rnd, ctx) {
		a = a.incremented(ctx.Work)
		if a.Digits > ctx.Prec {
			return Seterror(MPD_Invalid_operation, status), false
		}
	}
	return a, true
}

func (a Mpd) checkExp(ctx *Context, status *uint32) Mpd {
	adjexp := a.adjexp()
	if adjexp > ctx.Emax {
		if a.iszerocoeff() {
			a.Exp = ctx.Emax
			if ctx.Clamp != 0 {
				a.Exp -= ctx.Prec - 1
			}
			a = a.zerocoeff()
			*status |= MPD_Clamped
			return a
		}

		sign := a.sign()
		switch ctx.Round {
		case MPD_ROUND_HALF_UP, MPD_ROUND_HALF_EVEN, MPD_ROUND_HALF_DOWN, MPD_ROUND_UP, MPD_ROUND_TRUNC:
			a = Setspecial(sign, MPD_INF)
		case MPD_ROUND_DOWN, MPD_ROUND_05UP:
			var failed bool
			a, failed = maxcoeff(ctx, status)
			if failed {
				return a
			}
			a.Flags = sign
			a.Exp = ctx.Emax - ctx.Prec + 1
		case MPD_ROUND_CEILING:
			if sign != 0 {
				var failed bool
				a, failed = maxcoeff(ctx, status)
				if failed {
					return a
				}
				a.Flags = sign
				a.Exp = ctx.Emax - ctx.Prec + 1
			} else {
				a = Setspecial(MPD_POS, MPD_INF)
			}
		case MPD_ROUND_FLOOR:
			if sign == 0 {
				var failed bool
				a, failed = maxcoeff(ctx, status)
				if failed {
					return a
				}
				a.Flags = sign
				a.Exp = ctx.Emax - ctx.Prec + 1
			} else {
				a = Setspecial(MPD_NEG, MPD_INF)
			}
		}
		*status |= MPD_Overflow | MPD_Inexact | MPD_Rounded
		return a
	}

	if ctx.Clamp != 0 && a.Exp > ctx.etop() {
		shift := a.Exp - ctx.etop()
		c, ok := shiftlCoeff(ctx.Work, a.Coeff, shift)
		if !ok {
			*status |= MPD_Malloc_error
			return Setspecial(MPD_POS, MPD_NAN)
		}
		a.Coeff = c
		if !a.Coeff.isZero() {
			a.Digits += shift
		}
		a.Exp -= shift
		*status |= MPD_Clamped
		if !a.iszerocoeff() && adjexp < ctx.Emin {
			*status |= MPD_Subnormal
		}
		return a
	}

	if adjexp < ctx.Emin {
		etiny := ctx.etiny()
		if a.iszerocoeff() {
			if a.Exp < etiny {
				a.Exp = etiny
				a = a.zerocoeff()
				*status |= MPD_Clamped
			}
			return a
		}

		*status |= MPD_Subnormal
		if a.Exp < etiny {
			shift := etiny - a.Exp
			var rnd uint64
			a.Coeff, rnd = shiftrCoeff(ctx.Work, a.Coeff, a.Digits, shift)
			a.Digits = coeffDigits(a.Coeff)
			if a.Coeff.isZero() {
				a.Digits = 1
			}
			a.Exp = etiny
			a = a.applyRoundExcess(rnd, ctx, status)
			*status |= MPD_Rounded
			if rnd != 0 {
				*status |= MPD_Inexact | MPD_Underflow
				if a.iszerocoeff() {
					a = a.zerocoeff()
					*status |= MPD_Clamped
				}
			}
		}
	}
	return a
}

// CheckUnderflow is mpd_check_underflow().
func CheckUnderflow(a *Mpd, ctx *Context, status *uint32) {
	if a.adjexp() < ctx.Emin && !a.iszero() && a.Exp < ctx.etiny() {
		*status |= MPD_Underflow
	}
}

func (a Mpd) checkRound(ctx *Context, status *uint32) Mpd {
	if a.isspecial() {
		return a
	}
	if a.Digits > ctx.Prec {
		shift := a.Digits - ctx.Prec
		var rnd uint64
		a.Coeff, rnd = shiftrCoeff(ctx.Work, a.Coeff, a.Digits, shift)
		a.Digits = coeffDigits(a.Coeff)
		a.Exp += shift
		a = a.applyRound(rnd, ctx, status)
		*status |= MPD_Rounded
		if rnd != 0 {
			*status |= MPD_Inexact
		}
	}
	return a
}

// Qfinalize is mpd_qfinalize().
func Qfinalize(a Mpd, ctx *Context, status *uint32) Mpd {
	// orochi: a result that fits stays as it is, and is not copied through the
	// two checks.
	if adjexp := a.Exp + a.Digits - 1; a.Flags&MPD_SPECIAL == 0 && a.Digits <= ctx.Prec && ctx.Clamp == 0 &&
		ctx.Emin <= adjexp && adjexp <= ctx.Emax {
		return a
	}
	if a.isspecial() {
		if a.isnan() {
			return a.fixNan(ctx)
		}
		return a
	}
	a = a.checkExp(ctx, status)
	return a.checkRound(ctx, status)
}
