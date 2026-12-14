// NaN operand filtering of mpdecimal.c.
package mpdec

func qcheckNan(a *Mpd, ctx *Context, status *uint32) (Mpd, bool) {
	if !a.isnan() {
		return Mpd{}, false
	}
	if a.issnan() {
		*status |= MPD_Invalid_operation
	}
	r := a.copy()
	r.Flags = (r.Flags &^ MPD_SNAN) | MPD_NAN
	r = r.fixNan(ctx)
	return r, true
}

func qcheckNans(a, b *Mpd, ctx *Context, status *uint32) (Mpd, bool) {
	if (a.Flags|b.Flags)&(MPD_NAN|MPD_SNAN) == 0 {
		return Mpd{}, false
	}
	choice := b
	if a.issnan() {
		choice = a
		*status |= MPD_Invalid_operation
	} else if b.issnan() {
		*status |= MPD_Invalid_operation
	} else if a.isqnan() {
		choice = a
	}
	r := choice.copy()
	r.Flags = (r.Flags &^ MPD_SNAN) | MPD_NAN
	r = r.fixNan(ctx)
	return r, true
}

func qcheck3Nans(a, b, c *Mpd, ctx *Context, status *uint32) (Mpd, bool) {
	if (a.Flags|b.Flags|c.Flags)&(MPD_NAN|MPD_SNAN) == 0 {
		return Mpd{}, false
	}
	choice := c
	if a.issnan() {
		choice = a
		*status |= MPD_Invalid_operation
	} else if b.issnan() {
		choice = b
		*status |= MPD_Invalid_operation
	} else if c.issnan() {
		*status |= MPD_Invalid_operation
	} else if a.isqnan() {
		choice = a
	} else if b.isqnan() {
		choice = b
	}
	r := choice.copy()
	r.Flags = (r.Flags &^ MPD_SNAN) | MPD_NAN
	r = r.fixNan(ctx)
	return r, true
}
