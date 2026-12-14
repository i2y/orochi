// Basic string conversion of io.c.
package mpdec

import "strings"

const (
	mpdFmtUpper     = 0x1
	mpdFmtToSci     = 0x2
	mpdFmtToEng     = 0x4
	mpdFmtExp       = 0x8
	mpdFmtFixed     = 0x10
	mpdFmtPercent   = 0x20
	mpdFmtSignSpace = 0x40
	mpdFmtSignPlus  = 0x80
)

func positiveMod(x, m int64) int64 {
	r := x % m
	if r < 0 {
		r += m
	}
	return r
}

func signPrefix(neg bool, flags int) string {
	if neg {
		return "-"
	}
	if flags&mpdFmtSignSpace != 0 {
		return " "
	}
	if flags&mpdFmtSignPlus != 0 {
		return "+"
	}
	return ""
}

func coefficientString(dec *Mpd) string {
	return dec.Coeff.String()
}

func expString(exp int64) string {
	if exp >= 0 {
		return "+" + int64String(exp)
	}
	return int64String(exp)
}

func int64String(x int64) string {
	if x == 0 {
		return "0"
	}
	neg := x < 0
	var u uint64
	if neg {
		u = uint64(-(x + 1)) + 1
	} else {
		u = uint64(x)
	}
	var buf [20]byte
	i := len(buf)
	for u != 0 {
		i--
		buf[i] = byte('0' + u%10)
		u /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

func mpdToString(dec *Mpd, flags int, dplace int64) string {
	if dec.isspecial() {
		var b strings.Builder
		b.WriteString(signPrefix(dec.isnegative(), flags))
		if dec.isnan() {
			if dec.isqnan() {
				b.WriteString("NaN")
			} else {
				b.WriteString("sNaN")
			}
			if !dec.Coeff.isZero() {
				b.WriteString(coefficientString(dec))
			}
		} else {
			b.WriteString("Infinity")
		}
		if flags&mpdFmtPercent != 0 {
			b.WriteByte('%')
		}
		return b.String()
	}

	ldigits := dec.Digits + dec.Exp
	if flags&mpdFmtExp != 0 {
		// Keep the caller's dplace.
	} else if flags&mpdFmtFixed != 0 || (dec.Exp <= 0 && ldigits > -6) {
		dplace = ldigits
	} else if flags&mpdFmtToEng != 0 {
		if dec.iszero() {
			dplace = -1 + positiveMod(dec.Exp+2, 3)
		} else {
			dplace += positiveMod(ldigits-1, 3)
		}
	}

	var b strings.Builder
	b.WriteString(signPrefix(dec.isnegative(), flags))
	coeff := coefficientString(dec)
	if dplace <= 0 {
		b.WriteString("0.")
		for k := int64(0); k < -dplace; k++ {
			b.WriteByte('0')
		}
		b.WriteString(coeff)
	} else if dplace >= dec.Digits {
		b.WriteString(coeff)
		for k := int64(0); k < dplace-dec.Digits; k++ {
			b.WriteByte('0')
		}
	} else {
		b.WriteString(coeff[:dplace])
		b.WriteByte('.')
		b.WriteString(coeff[dplace:])
	}

	if ldigits != dplace || flags&mpdFmtExp != 0 {
		if flags&mpdFmtUpper != 0 {
			b.WriteByte('E')
		} else {
			b.WriteByte('e')
		}
		b.WriteString(expString(ldigits - dplace))
	}
	if flags&mpdFmtPercent != 0 {
		b.WriteByte('%')
	}
	return b.String()
}

// ToSci is mpd_to_sci().
func ToSci(dec *Mpd, upper bool) string {
	flags := mpdFmtToSci
	if upper {
		flags |= mpdFmtUpper
	}
	return mpdToString(dec, flags, 1)
}

// ToEng is mpd_to_eng().
func ToEng(dec *Mpd, upper bool) string {
	flags := mpdFmtToEng
	if upper {
		flags |= mpdFmtUpper
	}
	return mpdToString(dec, flags, 1)
}
