// Addition and subtraction of mpdecimal.c.
package mpdec

func qaddsubInf(a, b *Mpd, signB uint8, status *uint32) Mpd {
	if a.isinfinite() {
		if a.sign() != signB && b.isinfinite() {
			return Seterror(MPD_Invalid_operation, status)
		}
		return Setspecial(a.sign(), MPD_INF)
	}
	return Setspecial(signB, MPD_INF)
}

func qaddsub(a, b *Mpd, signB uint8, ctx *Context, status *uint32) Mpd {
	big, small := a, b
	swap := 0
	if big.Exp != small.Exp {
		if small.Exp > big.Exp {
			big, small = small, big
			swap++
		}
		if !big.iszerocoeff() {
			exp := big.Exp - 1
			if big.Digits <= ctx.Prec {
				exp += big.Digits - ctx.Prec - 1
			}
			if small.adjexp() < exp {
				tiny := Mpd{
					Flags:  small.Flags,
					Exp:    exp,
					Digits: 1,
					Coeff:  coeffSmall(0),
				}
				if !small.iszerocoeff() {
					tiny.Coeff = coeffSmall(1)
				}
				small = &tiny
			}
			shift := big.Exp - small.Exp
			c, ok := shiftlCoeff(big.Coeff, shift)
			if !ok {
				return Seterror(MPD_Malloc_error, status)
			}
			aligned := Mpd{
				Flags:  big.Flags,
				Exp:    big.Exp,
				Digits: big.Digits,
				Coeff:  c,
			}
			if !big.iszerocoeff() {
				aligned.Digits = big.Digits + shift
			}
			big = &aligned
		}
	}

	resultExp := small.Exp
	signA := a.sign()
	var resultSign uint8
	var resultCoeff coefficient
	if signA == signB {
		resultCoeff = addCoeff(big.Coeff, small.Coeff)
		resultSign = signB
	} else {
		cmp := big.Coeff.cmp(small.Coeff)
		if cmp < 0 {
			big, small = small, big
			swap++
		}
		resultCoeff = subCoeff(big.Coeff, small.Coeff)
		resultSign = signA
		if swap&1 != 0 {
			resultSign = signB
		}
	}

	zeroFixup := signA != signB
	r := Mpd{Flags: resultSign, Exp: resultExp, Coeff: resultCoeff}
	r = r.freshDigits()
	if zeroFixup && r.iszerocoeff() {
		r.Flags &^= MPD_NEG
		if ctx.Round == MPD_ROUND_FLOOR {
			r.Flags |= MPD_NEG
		}
	}
	return r
}

// Qadd is mpd_qadd().
func Qadd(a, b *Mpd, ctx *Context, status *uint32) Mpd {
	if a.isspecial() || b.isspecial() {
		if r, ok := qcheckNans(a, b, ctx, status); ok {
			return r
		}
		return qaddsubInf(a, b, b.sign(), status)
	}
	r := qaddsub(a, b, b.sign(), ctx, status)
	return Qfinalize(r, ctx, status)
}

// Qsub is mpd_qsub().
func Qsub(a, b *Mpd, ctx *Context, status *uint32) Mpd {
	if a.isspecial() || b.isspecial() {
		if r, ok := qcheckNans(a, b, ctx, status); ok {
			return r
		}
		return qaddsubInf(a, b, b.sign()^MPD_NEG, status)
	}
	r := qaddsub(a, b, b.sign()^MPD_NEG, ctx, status)
	return Qfinalize(r, ctx, status)
}

func qaddExact(a, b *Mpd, ctx *Context, status *uint32) Mpd {
	workstatus := uint32(0)
	r := Qadd(a, b, ctx, &workstatus)
	*status |= workstatus
	if workstatus&(MPD_Inexact|MPD_Rounded|MPD_Clamped) != 0 {
		return Seterror(MPD_Invalid_operation, status)
	}
	return r
}

func qsubExact(a, b *Mpd, ctx *Context, status *uint32) Mpd {
	workstatus := uint32(0)
	r := Qsub(a, b, ctx, &workstatus)
	*status |= workstatus
	if workstatus&(MPD_Inexact|MPD_Rounded|MPD_Clamped) != 0 {
		return Seterror(MPD_Invalid_operation, status)
	}
	return r
}
