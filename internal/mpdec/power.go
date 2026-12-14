// Translates mpd_qpow, _mpd_qpow_int, _mpd_qpow_real, _qcheck_pow_one,
// _qcheck_pow_one_inf, _qcheck_pow_bounds, _lower_bound_zeta and
// mpd_qpowmod of mpdecimal.c.
package mpdec

// isInteger is mpd_isinteger(): the value is integral when the exponent is
// non-negative or the coefficient has enough trailing zeros.
func (a *Mpd) isInteger() bool {
	if a.isspecial() {
		return false
	}
	if a.Exp >= 0 {
		return true
	}
	// Count trailing zeros of the coefficient: enough for -exp digits.
	if a.Coeff.isZero() {
		return true
	}
	need := -a.Exp
	s := a.Coeff.Big().String()
	if need >= int64(len(s))+1 {
		// More zeros needed than digits minus the leading digit: only zero
		// qualifies, handled above.
		return false
	}
	for i := int64(0); i < need; i++ {
		if s[len(s)-1-int(i)] != '0' {
			return false
		}
	}
	return true
}

// qcheckPowOneInf is _qcheck_pow_one_inf().
func qcheckPowOneInf(base *Mpd, resultsign uint8, ctx *Context, status *uint32) (Mpd, int) {
	cmp := cmpNumeric(base, &mpdOne)
	if cmp == 0 {
		shift := ctx.Prec - 1
		result, _ := shiftlMpd(&mpdOne, shift, status)
		result.Exp = -shift
		result.Flags = (result.Flags &^ MPD_NEG) | (resultsign & MPD_NEG)
		*status |= MPD_Inexact | MPD_Rounded
		return result, 0
	}
	return Mpd{}, cmp
}

// qcheckPowOne is _qcheck_pow_one().
func qcheckPowOne(base, exp *Mpd, resultsign uint8, ctx *Context, status *uint32) (Mpd, int) {
	cmp := cmpAbs(base, &mpdOne)
	if cmp != 0 {
		return Mpd{}, cmp
	}
	if exp.isInteger() {
		if exp.isnegative() {
			return Settriple(resultsign, 1, 0), 0
		}
		workstatus := uint32(0)
		// shift = -base.exp * exp (digits-1 after exponentiation)
		ebig := exp.Coeff.Big()
		mul := mulInt64Big(ebig, -base.Exp)
		if !mul.IsInt64() {
			return Mpd{}, -2 // overflow: treated as too large below
		}
		shift := mul.Int64() * int64(exp.arithSign())
		_ = workstatus
		if shift > ctx.Prec-1 {
			shift = ctx.Prec - 1
			*status |= MPD_Rounded
		}
		if shift < 0 {
			shift = 0
		}
		result, _ := shiftlMpd(&mpdOne, shift, status)
		result.Exp = -shift
		result.Flags = (result.Flags &^ MPD_NEG) | (resultsign & MPD_NEG)
		return result, 0
	}
	if base.ispositive() {
		shift := ctx.Prec - 1
		*status |= MPD_Inexact | MPD_Rounded
		result, _ := shiftlMpd(&mpdOne, shift, status)
		result.Exp = -shift
		result.Flags = (result.Flags &^ MPD_NEG) | (resultsign & MPD_NEG)
		return result, 0
	}
	return Mpd{}, -2
}

// lowerBoundZeta is _lower_bound_zeta().
func lowerBoundZeta(x *Mpd, status *uint32) int64 {
	t := x.adjexp()
	if t > 0 {
		return expDigits(t) - 1
	}
	if t < -1 {
		return expDigits(t+1) - 1
	}
	maxctx := Maxcontext()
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
	lbZeta := lowerBoundZeta(&absX, status)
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
	workctx := Maxcontext()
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
	if !result.isspecial() && cmpNumeric(&result, &mpdOne) == 0 {
		shift := ctx.Prec - 1
		result, _ = shiftlMpd(&mpdOne, shift, status)
		result.Exp = -shift
	}
	if result.isinfinite() {
		result = Settriple(MPD_POS, 1, MPD_EXP_INF)
	}
	return Qfinalize(result, ctx, status)
}
