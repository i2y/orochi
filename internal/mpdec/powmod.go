// Translates mpd_qpowmod and _mpd_qpowmod_uint of mpdecimal.c.
package mpdec

// qpowmodUint is _mpd_qpowmod_uint().
func qpowmodUint(base *Mpd, exp uint64, mod *Mpd, status *uint32) (result, newBase Mpd) {
	maxcontext := Maxcontext()
	result = Qcopy(&mpdOne, status)
	b := *base
	for exp > 0 {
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
		if cmpAbs(mod, &mpdOne) == 0 {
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

	maxcontext := Maxcontext()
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
	result, _ := shiftlMpd(&mpdOne, tbaseExp, status)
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
		tmp, exhausted := qpowmodUint(&tbase, 10, &tmod, status)
		_ = exhausted
		tbase = tmp
	}
	if tbase.isspecial() {
		return Setspecial(MPD_POS, MPD_NAN)
	}

	result = Qcopy(&mpdOne, status)
	two := Settriple(MPD_POS, 2, 0)
	for texp.isfinite() && !texp.iszero() {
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
