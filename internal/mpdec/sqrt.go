// Translates mpd_qsqrt and _mpd_qsqrt of mpdecimal.c. orochi: the Newton
// iteration works on the coefficient as a big.Int directly, since every
// operand inside the loop is an integer decimal with exponent zero;
// _mpd_qdivmod, _mpd_cmp and _mpd_qadd_exact on those values are integer
// division, comparison and addition.
package mpdec

import "math/big"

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
	c := new(big.Int).Set(a.Coeff.Big())

	var l int64
	if a.Exp&1 != 0 {
		c.Mul(c, big.NewInt(10))
		l = (a.Digits >> 1) + 1
	} else {
		l = (a.Digits + 1) >> 1
	}

	shift := prec - l
	exact := false
	if shift >= 0 {
		if shift > 0 {
			c.Mul(c, pow10Big(2*shift))
		}
		exact = true
	} else {
		d := pow10Big(-2 * shift)
		q, rem := new(big.Int), new(big.Int)
		q.QuoRem(c, d, rem)
		exact = rem.Sign() == 0
		c = q
	}
	idealExp -= shift

	// Newton iteration: result = floor(sqrt(c)).
	result := new(big.Int).Set(pow10Big(prec))
	q := new(big.Int)
	for {
		q.Quo(c, result)
		if result.Cmp(q) <= 0 {
			break
		}
		result.Add(result, q)
		result.Quo(result, big.NewInt(2))
	}

	if exact {
		sq := new(big.Int).Mul(result, result)
		exact = sq.Cmp(c) == 0
	}

	if exact {
		if shift >= 0 {
			result.Quo(result, pow10Big(shift))
		} else {
			result.Mul(result, pow10Big(-shift))
		}
		idealExp += shift
	} else {
		lsd := new(big.Int).Mod(result, big.NewInt(10)).Int64()
		if lsd == 0 || lsd == 5 {
			result.Add(result, big.NewInt(1))
		}
	}

	r := settripleCoeff(MPD_POS, coeffBig(result), idealExp)
	finctx := *ctx
	finctx.Round = MPD_ROUND_HALF_EVEN
	return Qfinalize(r, &finctx, status)
}
