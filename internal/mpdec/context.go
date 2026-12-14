// Context setters of context.c.
package mpdec

// Qsetprec is mpd_qsetprec().
func (ctx *Context) Qsetprec(prec int64) bool {
	if prec < 1 || prec > MPD_MAX_PREC {
		return false
	}
	ctx.Prec = prec
	return true
}

// Qsetemin is mpd_qsetemin().
func (ctx *Context) Qsetemin(emin int64) bool {
	if emin > 0 || emin < MPD_MIN_EMIN {
		return false
	}
	ctx.Emin = emin
	return true
}

// Qsetemax is mpd_qsetemax().
func (ctx *Context) Qsetemax(emax int64) bool {
	if emax < 0 || emax > MPD_MAX_EMAX {
		return false
	}
	ctx.Emax = emax
	return true
}

// Qsettraps is mpd_qsettraps().
func (ctx *Context) Qsettraps(traps uint32) bool {
	if traps > MPD_Max_status {
		return false
	}
	ctx.Traps = traps
	return true
}

// Qsetstatus is mpd_qsetstatus().
func (ctx *Context) Qsetstatus(status uint32) bool {
	if status > MPD_Max_status {
		return false
	}
	ctx.Status = status
	return true
}

// Qsetround is mpd_qsetround().
func (ctx *Context) Qsetround(round int) bool {
	if round < 0 || round >= MPD_ROUND_GUARD {
		return false
	}
	ctx.Round = round
	return true
}

// Qsetclamp is mpd_qsetclamp().
func (ctx *Context) Qsetclamp(clamp int) bool {
	if clamp != 0 && clamp != 1 {
		return false
	}
	ctx.Clamp = clamp
	return true
}

// Qsetcr is mpd_qsetcr().
func (ctx *Context) Qsetcr(cr int) bool {
	if cr != 0 && cr != 1 {
		return false
	}
	ctx.Allcr = cr
	return true
}

// MPD_IEEE_CONTEXT_MAX_BITS is 512 for 64-bit builds.
const MPD_IEEE_CONTEXT_MAX_BITS = 512

// IEEEContext is mpd_ieee_context().
func IEEEContext(bits int) (Context, bool) {
	var ctx Context
	if bits <= 0 || bits > MPD_IEEE_CONTEXT_MAX_BITS || bits%32 != 0 {
		return ctx, false
	}
	ctx.Prec = int64(9*(bits/32) - 2)
	ctx.Emax = 3 * (int64(1) << uint(bits/16+3))
	ctx.Emin = 1 - ctx.Emax
	ctx.Round = MPD_ROUND_HALF_EVEN
	ctx.Traps = 0
	ctx.Status = 0
	ctx.Newtrap = 0
	ctx.Clamp = 1
	ctx.Allcr = 1
	return ctx, true
}
