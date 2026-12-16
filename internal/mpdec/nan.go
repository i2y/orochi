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
