package pyfmt

import (
	"math"
	"strconv"
)

// ParseFloat returns the float64 nearest to text, a decimal float with an
// optional sign, digits on one side of the point at least, and an optional
// exponent: an infinity or zero when it is out of range.
//
// strconv.ParseFloat does it for a text of the usual length. In a long one it
// takes the point to be after the 800th digit when it is further on, and it
// stops reading an exponent after five digits, although as many zeros can make
// up for it.
func ParseFloat(text string) float64 {
	if len(text) <= 800 {
		// The only error is the one of a number out of range.
		f, _ := strconv.ParseFloat(text, 64)
		return f
	}
	return parseLongFloat(text)
}

func parseLongFloat(text string) float64 {
	negative := text[0] == '-'
	if negative || text[0] == '+' {
		text = text[1:]
	}
	// The value is 0.<digits> * 10**exp.
	digits := make([]byte, 2, 1024)
	copy(digits, "0.")
	exp := int64(0)
	point, rest := false, false
	i := 0
	for ; i < len(text) && text[i]|0x20 != 'e'; i++ {
		c := text[i]
		switch {
		case c == '.':
			point = true
			continue
		case c == '0' && len(digits) == 2:
			if point {
				exp--
			}
			continue
		case len(digits) < 1000:
			digits = append(digits, c)
		case c != '0':
			rest = true
		}
		if !point {
			exp++
		}
	}
	if i < len(text) {
		// Out of range, the result is the largest int64 of its sign. No text
		// has as many digits as half of it.
		e, _ := strconv.ParseInt(text[i+1:], 10, 64)
		exp += e / 2
		if e > -1<<32 && e < 1<<32 {
			exp += e - e/2
		}
	}
	var f float64
	switch {
	case len(digits) == 2 || exp < -400:
	case exp > 400:
		f = math.Inf(1)
	default:
		if rest {
			// No number half way between two floats has so many digits, so
			// that it is more than these digits is all that counts.
			digits = append(digits, '1')
		}
		digits = append(digits, 'e')
		digits = strconv.AppendInt(digits, exp, 10)
		f, _ = strconv.ParseFloat(string(digits), 64)
	}
	if negative {
		f = -f
	}
	return f
}
