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
		if c, ok = shiftlCoeff(c, 1); !ok {
			return Seterror(MPD_Malloc_error, status)
		}
		l = (a.Digits >> 1) + 1
	} else {
		l = (a.Digits + 1) >> 1
	}

	shift := prec - l
	exact := false
	if shift >= 0 {
		if c, ok = shiftlCoeff(c, 2*shift); !ok {
			return Seterror(MPD_Malloc_error, status)
		}
		exact = true
	} else {
		var rnd uint64
		c, rnd = shiftrCoeff(c, coeffDigits(c), -2*shift)
		exact = rnd == 0
	}
	idealExp -= shift

	// Newton iteration: result = floor(sqrt(c)).
	result, ok := shiftlCoeff(coefficient{small: 1}, prec)
	if !ok {
		return Seterror(MPD_Malloc_error, status)
	}
	for {
		q, _ := quoRemCoeff(c, result)
		if result.cmp(q) <= 0 {
			break
		}
		result, _ = quoRemCoeff(addCoeff(result, q), coefficient{small: 2})
	}

	if exact {
		exact = mulCoeff(result, result).cmp(c) == 0
	}

	if exact {
		if shift >= 0 {
			result, _ = shiftrCoeff(result, coeffDigits(result), shift)
		} else if result, ok = shiftlCoeff(result, -shift); !ok {
			return Seterror(MPD_Malloc_error, status)
		}
		idealExp += shift
	} else {
		lsd := result.lsd()
		if lsd == 0 || lsd == 5 {
			result = incrCoeff(result)
		}
	}

	r := settripleCoeff(MPD_POS, result, idealExp)
	finctx := *ctx
	finctx.Round = MPD_ROUND_HALF_EVEN
	return Qfinalize(r, &finctx, status)
}
