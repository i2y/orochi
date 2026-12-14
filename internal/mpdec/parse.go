// Decimal string parsing of io.c.
package mpdec

import (
	"math"
	"strconv"
	"strings"
)

func digit(c byte) bool { return c >= '0' && c <= '9' }

func scanDpointExp(s string) (coeff int, dpoint int, exp int, end int, ok bool) {
	coeff, dpoint, exp = -1, -1, -1
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '.':
			if dpoint >= 0 || exp >= 0 {
				return 0, 0, 0, 0, false
			}
			dpoint = i
		case 'E', 'e':
			if exp >= 0 {
				return 0, 0, 0, 0, false
			}
			exp = i
			if i+1 < len(s) && (s[i+1] == '+' || s[i+1] == '-') {
				i++
			}
		default:
			if !digit(s[i]) {
				return 0, 0, 0, 0, false
			}
			if coeff < 0 && exp < 0 {
				if s[i] == '0' {
					if i+1 >= len(s) || !digit(s[i+1]) {
						if !(i+1 < len(s) && s[i+1] == '.' && i+2 < len(s) && digit(s[i+2])) {
							coeff = i
						}
					}
				} else {
					coeff = i
				}
			}
		}
	}
	return coeff, dpoint, exp, len(s), true
}

func scanPayload(s string) (coeff int, end int, ok bool) {
	i := 0
	for i < len(s) && s[i] == '0' {
		i++
	}
	coeff = i
	for i < len(s) && digit(s[i]) {
		i++
	}
	return coeff, i, i == len(s)
}

func parseCoeff(s string) coefficient {
	// s consists of ASCII digits. Chunks of at most 19 digits keep the
	// common small case allocation-free.
	var c coefficient
	for len(s) > 0 {
		n := len(s)
		if n > 19 {
			n = 19
		}
		var x uint64
		for i := 0; i < n; i++ {
			x = 10*x + uint64(s[i]-'0')
		}
		if len(s) == n {
			if c.big == nil && c.small == 0 {
				c = coeffSmall(x)
			} else {
				c = mulCoeffUint(c, mpdPow10[n])
				c = addCoeff(c, coeffSmall(x))
			}
		} else {
			if c.big == nil && c.small == 0 {
				c = coeffSmall(x)
			} else {
				c = mulCoeffUint(c, mpdPow10[n])
				c = addCoeff(c, coeffSmall(x))
			}
		}
		s = s[n:]
	}
	return c
}

func decimalDigitsFromParts(s string, dpoint int) coefficient {
	if dpoint < 0 {
		return parseCoeff(s)
	}
	var b strings.Builder
	b.Grow(len(s) - 1)
	for i := 0; i < len(s); i++ {
		if i != dpoint {
			b.WriteByte(s[i])
		}
	}
	return parseCoeff(b.String())
}

func parseExponent(s string) (int64, bool) {
	if s == "" {
		return 0, false
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		if err.(*strconv.NumError).Err == strconv.ErrRange {
			if len(s) > 0 && s[0] == '-' {
				return math.MinInt64, true
			}
			return math.MaxInt64, true
		}
		return 0, false
	}
	return v, true
}

// QsetString is mpd_qset_string().
func QsetString(str string, ctx *Context, status *uint32) Mpd {
	s := str
	sign := uint8(MPD_POS)
	if len(s) > 0 && s[0] == '+' {
		s = s[1:]
	} else if len(s) > 0 && s[0] == '-' {
		sign = MPD_NEG
		s = s[1:]
	}

	var coeffText string
	relativeDpoint := -1
	var expv int64
	special := uint8(0)

	ls := strings.ToLower(s)
	if strings.HasPrefix(ls, "nan") {
		rest := s[3:]
		if rest == "" {
			return Setspecial(sign, MPD_NAN)
		}
		start, end, ok := scanPayload(rest)
		if !ok {
			return Seterror(MPD_Conversion_syntax, status)
		}
		if start == end {
			return Setspecial(sign, MPD_NAN)
		}
		payload := rest[start:end]
		if int64(len(payload)) > ctx.Prec-int64(ctx.Clamp) {
			return Seterror(MPD_Conversion_syntax, status)
		}
		coeffText = payload
		special = MPD_NAN
	} else if strings.HasPrefix(ls, "snan") {
		rest := s[4:]
		if rest == "" {
			return Setspecial(sign, MPD_SNAN)
		}
		start, end, ok := scanPayload(rest)
		if !ok {
			return Seterror(MPD_Conversion_syntax, status)
		}
		if start == end {
			return Setspecial(sign, MPD_SNAN)
		}
		payload := rest[start:end]
		if int64(len(payload)) > ctx.Prec-int64(ctx.Clamp) {
			return Seterror(MPD_Conversion_syntax, status)
		}
		coeffText = payload
		special = MPD_SNAN
	} else if strings.HasPrefix(ls, "inf") {
		rest := s[3:]
		if rest == "" || strings.EqualFold(rest, "inity") {
			return Setspecial(sign, MPD_INF)
		}
		return Seterror(MPD_Conversion_syntax, status)
	} else {
		coeff, dp, ep, end, ok := scanDpointExp(s)
		if !ok || coeff < 0 {
			return Seterror(MPD_Conversion_syntax, status)
		}
		endCoeff := end
		expv = 0
		if ep >= 0 {
			endCoeff = ep
			var ok bool
			expv, ok = parseExponent(s[ep+1:])
			if !ok {
				return Seterror(MPD_Conversion_syntax, status)
			}
		}
		if dp >= 0 {
			relativeDpoint = dp - coeff
		}
		if dp >= 0 {
			fracdigits := int64(endCoeff - dp - 1)
			if fracdigits > MPD_MAX_PREC {
				return Seterror(MPD_Conversion_syntax, status)
			}
			if expv < math.MinInt64+fracdigits {
				expv = math.MinInt64
			} else {
				expv -= fracdigits
			}
		}
		digits := int64(endCoeff - coeff)
		if dp > coeff && dp < endCoeff {
			digits--
		}
		if digits > MPD_MAX_PREC {
			return Seterror(MPD_Conversion_syntax, status)
		}
		if expv > MPD_EXP_INF {
			expv = MPD_EXP_INF
		}
		if expv == math.MinInt64 {
			expv = math.MinInt64 + 1
		}
		coeffText = s[coeff:endCoeff]
	}

	c := decimalDigitsFromParts(coeffText, relativeDpoint)
	if special != 0 {
		r := Setspecial(sign, special)
		r.Coeff = c
		r.Digits = coeffDigits(c)
		return Qfinalize(r, ctx, status)
	}
	r := Mpd{Flags: sign, Exp: expv, Coeff: c}
	r = r.freshDigits()
	return Qfinalize(r, ctx, status)
}

// QsetStringExact is mpd_qset_string_exact().
func QsetStringExact(s string, status *uint32) Mpd {
	maxctx := Maxcontext()
	r := QsetString(s, &maxctx, status)
	if *status&(MPD_Inexact|MPD_Rounded|MPD_Clamped) != 0 {
		return Seterror(MPD_Invalid_operation, status)
	}
	*status &= MPD_Errors
	return r
}
