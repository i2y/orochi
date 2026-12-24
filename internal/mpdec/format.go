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

// Translates mpd_parse_fmt_str, mpd_qformat_spec and the helper machinery
// (_mpd_add_sep_dot, _mpd_apply_lconv, _mpd_add_pad, _mpd_round) of io.c.
package mpdec

import (
	"runtime"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Spec is mpd_spec_t: a parsed format specification.
type Spec struct {
	MinWidth int64
	Prec     int64
	Type     byte
	Align    byte
	Sign     byte
	Fill     string
	Dot      string
	Sep      string
	Grouping string
}

const mpdDefaultDotplace = int64(1)

// CHAR_MAX is the CHAR_MAX of the platform's C, which ends a grouping: char
// has no sign on Linux but for the architectures below.
var CHAR_MAX = func() byte {
	if runtime.GOOS != "linux" {
		return 127
	}
	switch runtime.GOARCH {
	case "386", "amd64", "loong64", "mips", "mipsle", "mips64", "mips64le":
		return 127
	}
	return 255
}()

// ParseFmtStr is mpd_parse_fmt_str(). caps selects the default type
// ('G' vs 'g'), and dot, sep and grouping are those of localeconv(), for
// the type 'n'; 127 is the CHAR_MAX of grouping on every platform. The
// second return value reports a valid parse.
func ParseFmtStr(fmt string, caps int, dot, sep, grouping string) (Spec, bool) {
	spec := Spec{
		Prec:  -1,
		Align: '>',
		Sign:  '-',
	}
	if caps != 0 {
		spec.Type = 'G'
	} else {
		spec.Type = 'g'
	}

	cp := fmt
	haveAlign := false

	// presume the first character is a UTF-8 fill character
	if len(cp) > 0 {
		_, n := utf8.DecodeRuneInString(cp)
		if len(cp) > n {
			switch cp[n] {
			case '<', '>', '=', '^':
				spec.Fill = cp[:n]
				cp = cp[n:]
				spec.Align = cp[0]
				cp = cp[1:]
				haveAlign = true
			}
		}
	}
	if !haveAlign {
		spec.Fill = " "
		if len(cp) > 0 {
			switch cp[0] {
			case '<', '>', '=', '^':
				spec.Align = cp[0]
				cp = cp[1:]
				haveAlign = true
			}
		}
	}

	// sign formatting
	if len(cp) > 0 && (cp[0] == '+' || cp[0] == '-' || cp[0] == ' ') {
		spec.Sign = cp[0]
		cp = cp[1:]
	}

	// zero padding
	if len(cp) > 0 && cp[0] == '0' {
		if haveAlign {
			return Spec{}, false
		}
		spec.Align = 'z'
		spec.Fill = "0"
		cp = cp[1:]
	}

	// minimum width
	if len(cp) > 0 && cp[0] >= '0' && cp[0] <= '9' {
		if cp[0] == '0' {
			return Spec{}, false
		}
		i := 0
		for i < len(cp) && cp[i] >= '0' && cp[i] <= '9' {
			i++
		}
		v, err := strconv.ParseInt(cp[:i], 10, 64)
		if err != nil {
			return Spec{}, false
		}
		spec.MinWidth = v
		cp = cp[i:]
	}

	// thousands separator
	if len(cp) > 0 && cp[0] == ',' {
		spec.Dot = "."
		spec.Sep = ","
		spec.Grouping = "\x03\x03"
		cp = cp[1:]
	}

	// fraction digits or significant digits
	if len(cp) > 0 && cp[0] == '.' {
		cp = cp[1:]
		if len(cp) == 0 || cp[0] < '0' || cp[0] > '9' {
			return Spec{}, false
		}
		i := 0
		for i < len(cp) && cp[i] >= '0' && cp[i] <= '9' {
			i++
		}
		v, err := strconv.ParseInt(cp[:i], 10, 64)
		if err != nil {
			return Spec{}, false
		}
		spec.Prec = v
		cp = cp[i:]
	}

	// type
	if len(cp) > 0 {
		switch cp[0] {
		case 'E', 'e', 'F', 'f', 'G', 'g', '%':
			spec.Type = cp[0]
			cp = cp[1:]
		case 'N', 'n':
			if spec.Sep != "" {
				return Spec{}, false
			}
			spec.Type = cp[0]
			cp = cp[1:]
			if spec.Type == 'N' {
				spec.Type = 'G'
			} else {
				spec.Type = 'g'
			}
			spec.Dot = dot
			spec.Sep = sep
			spec.Grouping = strings.ReplaceAll(grouping, "\x7f", string([]byte{CHAR_MAX}))
			if !ValidateLconv(&spec) {
				return Spec{}, false
			}
		}
	}

	if len(cp) != 0 {
		return Spec{}, false
	}
	return spec, true
}

// ValidateLconv is mpd_validate_lconv(): it reports whether the decimal
// point, the thousands separator and the grouping of spec are valid.
func ValidateLconv(spec *Spec) bool {
	if CHAR_MAX == 127 { // CHAR_MAX == SCHAR_MAX
		for i := 0; i < len(spec.Grouping); i++ {
			if spec.Grouping[i] >= 0x80 { // a negative char
				return false
			}
		}
	}
	if n := len(spec.Dot); n == 0 || n > 4 {
		return false
	}
	return len(spec.Sep) <= 4
}

// mbstr accumulates a multibyte string written in reverse order.
type mbstr struct {
	wk     *Work
	nbytes int64
	nchars int64
	cur    int64
	data   []byte
}

// copyBytes is _mbstr_copy_ascii(): the write position moves backwards,
// but the bytes of src keep their order.
func (d *mbstr) copyBytes(src string) {
	n := int64(len(src))
	d.nbytes += n
	d.nchars += n
	d.cur -= n
	if d.data != nil {
		copy(d.data[d.cur:], src)
	}
}

func (d *mbstr) copyPad(n int64) {
	d.nbytes += n
	d.nchars += n
	d.cur -= n
	if d.data != nil {
		for i := int64(0); i < n; i++ {
			d.wk.did(1)
			d.data[d.cur+i] = '0'
		}
	}
}

// addSepDot is _mpd_add_sep_dot().
func (d *mbstr) addSepDot(sign byte, hasSign bool, src string, dot string, rest string, spec *Spec) {
	nSign := int64(0)
	if hasSign {
		nSign = 1
	}
	nSep := int64(len(spec.Sep))
	d.cur = d.nbytes
	d.nbytes = 0
	d.nchars = 0

	// write rest in reverse: since we build right-to-left, write the tail first
	d.copyBytes(rest)

	if dot != "" {
		d.copyChar(dot)
	}

	nSrc := int64(len(src))
	pad := false
	g := 0 // index into grouping
	var consume int64
	if len(spec.Grouping) > 0 {
		consume = int64(spec.Grouping[0])
	}
	for groups := 1; ; groups++ {
		if groups%loopPiece == 0 {
			d.wk.did(loopPiece * groupCost)
		}
		if len(spec.Grouping) == 0 || spec.Grouping[g] == 0 || spec.Grouping[g] == CHAR_MAX || consume > nSrc {
			consume = nSrc
		}
		nSrc -= consume
		if pad {
			d.copyPad(consume)
		} else {
			d.copyBytes(src[nSrc : nSrc+consume])
		}

		if nSrc == 0 {
			if spec.Align == 'z' && d.nchars+nSign < spec.MinWidth {
				nSrc = spec.MinWidth - (d.nchars + nSign)
				if len(spec.Grouping) > 0 {
					consume = int64(spec.Grouping[g]) - consume
				}
				pad = true
				continue
			}
			break
		}

		if nSep > 0 {
			if pad && nSrc > 1 {
				nSrc--
			}
			d.copyChar(spec.Sep)
		}

		if len(spec.Grouping) > 0 && spec.Grouping[g] != 0 && g+1 < len(spec.Grouping) && spec.Grouping[g+1] != 0 {
			g++
		}
		if len(spec.Grouping) > 0 {
			consume = int64(spec.Grouping[g])
		}
	}

	if hasSign {
		d.copyBytes(string(sign))
	}
}

// copyChar is _mbstr_copy_char(): a single possibly multibyte character.
func (d *mbstr) copyChar(src string) {
	n := int64(len(src))
	d.nbytes += n
	if n > 0 {
		d.nchars++
	}
	d.cur -= n
	if d.data != nil {
		copy(d.data[d.cur:], src)
	}
}

// applyLconv is _mpd_apply_lconv(): insert decimal point, separators and
// zero padding into a plain numeric string.
func applyLconv(wk *Work, numstr string, spec *Spec) (string, int64, bool) {
	dp := numstr
	sign := byte(0)
	hasSign := false
	if len(dp) > 0 && (dp[0] == '+' || dp[0] == '-' || dp[0] == ' ') {
		sign = dp[0]
		hasSign = true
		dp = dp[1:]
	}
	i := 0
	for i < len(dp) && dp[i] >= '0' && dp[i] <= '9' {
		if i++; i%bytePiece == 0 {
			wk.did(bytePiece)
		}
	}
	intpart := dp[:i]
	rest := dp[i:]
	dot := ""
	if len(rest) > 0 && rest[0] == '.' {
		dot = spec.Dot
		rest = rest[1:]
	}
	// note: exponent part stays inside rest

	if dot == "" && (spec.Sep == "" || spec.Grouping == "") {
		return numstr, int64(len(numstr)), true
	}

	// first run: compute size
	meas := mbstr{wk: wk}
	meas.addSepDot(sign, hasSign, intpart, dot, rest, spec)
	// second run: write
	out := mbstr{wk: wk, nbytes: meas.nbytes, data: make([]byte, meas.nbytes)}
	out.addSepDot(sign, hasSign, intpart, dot, rest, spec)
	// a decimal point or separator of several bytes counts as one character
	return string(out.data), out.nchars, true
}

// addPad is _mpd_add_pad().
func addPad(wk *Work, numstr string, nchars int64, spec *Spec) string {
	if nchars >= spec.MinWidth {
		return numstr
	}
	fill := spec.Fill
	addChars := spec.MinWidth - nchars
	align := spec.Align
	if align == 'z' {
		align = '='
	}
	var lpad, rpad int64
	switch align {
	case '<':
		rpad = addChars
	case '>', '=':
		lpad = addChars
	default: // '^'
		lpad = addChars / 2
		rpad = addChars - lpad
	}
	body := numstr
	prefix := ""
	if align == '=' && len(numstr) > 0 && (numstr[0] == '-' || numstr[0] == '+' || numstr[0] == ' ') {
		prefix = numstr[:1]
		body = numstr[1:]
	}
	var b strings.Builder
	b.WriteString(prefix)
	for i := int64(0); i < lpad; i++ {
		wk.did(fillCost)
		b.WriteString(fill)
	}
	b.WriteString(body)
	for i := int64(0); i < rpad; i++ {
		wk.did(fillCost)
		b.WriteString(fill)
	}
	return b.String()
}

// roundFmt is the _mpd_round() used for formatting.
func roundFmt(a *Mpd, prec int64, ctx *Context, status *uint32) Mpd {
	exp := a.Exp + a.Digits - prec
	if prec <= 0 {
		return Seterror(MPD_Invalid_operation, status)
	}
	if a.isspecial() || a.iszero() {
		return Qcopy(a, status)
	}
	result := qrescaleFmt(a, exp, ctx, status)
	if result.Digits > prec {
		result = qrescaleFmt(&result, exp+1, ctx, status)
	}
	return result
}

// qrescaleFmt is mpd_qrescale_fmt().
func qrescaleFmt(a *Mpd, exp int64, ctx *Context, status *uint32) Mpd {
	if exp > MPD_MAX_EMAX+1 || exp < MPD_MIN_ETINY-MPD_MAX_PREC {
		return Seterror(MPD_Invalid_operation, status)
	}
	return Qrescale(a, exp, ctx, status)
}

// QformatSpec is mpd_qformat_spec().
func QformatSpec(dec *Mpd, spec *Spec, ctx *Context, status *uint32) (string, bool) {
	dplace := mpdDefaultDotplace
	typ := spec.Type
	flags := 0

	if spec.MinWidth > MPD_MAX_PREC {
		*status |= MPD_Invalid_operation
		return "", false
	}

	if typ >= 'A' && typ <= 'Z' {
		typ = typ - 'A' + 'a'
		flags |= mpdFmtUpper
	}
	if spec.Sign == ' ' {
		flags |= mpdFmtSignSpace
	} else if spec.Sign == '+' {
		flags |= mpdFmtSignPlus
	}

	localSpec := *spec
	spec = &localSpec
	d := *dec

	if d.isspecial() {
		if spec.Align == 'z' {
			spec.Fill = " "
			spec.Align = '>'
		}
		if typ == '%' {
			flags |= mpdFmtPercent
		}
	} else {
		workstatus := uint32(0)
		switch typ {
		case 'g':
			flags |= mpdFmtToSci
		case 'e':
			flags |= mpdFmtExp
		case '%':
			flags |= mpdFmtPercent
			d.Exp += 2
			typ = 'f'
			flags |= mpdFmtFixed
		case 'f':
			flags |= mpdFmtFixed
		}

		if spec.Prec >= 0 {
			if spec.Prec > MPD_MAX_PREC {
				*status |= MPD_Invalid_operation
				return "", false
			}
			switch typ {
			case 'g':
				prec := spec.Prec
				if prec == 0 {
					prec = 1
				}
				if d.Digits > prec {
					d = roundFmt(&d, prec, ctx, &workstatus)
				}
			case 'e':
				if d.iszero() {
					dplace = 1 - spec.Prec
				} else {
					d = roundFmt(&d, spec.Prec+1, ctx, &workstatus)
				}
			case 'f':
				d = Qrescale(&d, -spec.Prec, ctx, &workstatus)
			}
		}

		if typ == 'f' {
			if d.iszero() && d.Exp > 0 {
				d = Qrescale(&d, 0, ctx, &workstatus)
			}
		}

		if workstatus&MPD_Errors != 0 {
			*status |= workstatus & MPD_Errors
			return "", false
		}
	}

	result := mpdToString(ctx.Work, &d, flags, dplace)
	nchars := int64(len(result))

	if spec.Dot != "" && !d.isspecial() {
		if nchars > MPD_MAX_PREC+36 {
			*status |= MPD_Invalid_operation
			return "", false
		}
		var ok bool
		result, nchars, ok = applyLconv(ctx.Work, result, spec)
		if !ok {
			*status |= MPD_Malloc_error
			return "", false
		}
	}

	if spec.MinWidth != 0 {
		result = addPad(ctx.Work, result, nchars, spec)
	}

	return result, true
}
