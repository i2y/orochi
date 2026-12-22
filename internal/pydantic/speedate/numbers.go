package speedate

// This file translates src/numbers.rs of the crate speedate 0.18.0, and the
// syntax of a number from the crate lexical-parse-float 1.0.6 (format STANDARD).

import (
	"strings"

	"github.com/i2y/orochi/internal/pyfmt"
)

type intParseError uint8

const (
	intOK intParseError = iota
	intInvalidDigit
	intOverflow
	intEmpty
)

// ParseInt reads an int64: a sign or none, then only digits.
func ParseInt(s string) (int64, bool) {
	v, e, _ := parseInt(s)
	return v, e == intOK
}

// parseInt also returns the byte that is not a digit for intInvalidDigit.
func parseInt(s string) (int64, intParseError, byte) {
	if s == "" {
		return 0, intEmpty, 0
	}
	digits, neg := s, false
	if len(s) > 1 && (s[0] == '-' || s[0] == '+') {
		digits, neg = s[1:], s[0] == '-'
	}
	var v uint64 // so that the smallest int64 has a place
	for i := 0; i < len(digits); i++ {
		d := digits[i] - '0'
		if d > 9 {
			return 0, intInvalidDigit, digits[i]
		}
		if i < 19 { // 19 digits always fit
			v = v*10 + uint64(d)
			continue
		}
		if v > (1<<64-1)/10 {
			return 0, intOverflow, 0
		}
		v *= 10
		if v+uint64(d) < v {
			return 0, intOverflow, 0
		}
		v += uint64(d)
	}
	if neg {
		if v > 1<<63 {
			return 0, intOverflow, 0
		}
		return int64(-v), intOK, 0
	}
	if v > 1<<63-1 {
		return 0, intOverflow, 0
	}
	return int64(v), intOK, 0
}

// NumberKind says which number ParseIntFloat found.
type NumberKind uint8

const (
	NotNumber NumberKind = iota
	IntNumber
	FloatNumber
)

// ParseIntFloat reads an int64, or a float when the text has a decimal point.
func ParseIntFloat(s string) (NumberKind, int64, float64) {
	v, e, c := parseInt(s)
	switch {
	case e == intOK:
		return IntNumber, v, 0
	case e == intInvalidDigit && c == '.':
	case e == intOverflow && strings.IndexByte(s, '.') >= 0: // a long float
	default:
		return NotNumber, 0, 0
	}
	if !isFloatSyntax(s) {
		return NotNumber, 0, 0
	}
	// Out of range it is an infinity or zero, as in the crate.
	return FloatNumber, 0, pyfmt.ParseFloat(s)
}

// isFloatSyntax reports whether s is [sign] digits [. digits] [(e|E) [sign] digits]
// with a digit before the exponent. strconv.ParseFloat also takes
// underscores, hexadecimal numbers and names.
func isFloatSyntax(s string) bool {
	i := 0
	if s != "" && (s[0] == '+' || s[0] == '-') {
		i++
	}
	digits := func() (n int) {
		for i < len(s) && isDigit(s[i]) {
			i++
			n++
		}
		return n
	}
	n := digits()
	if i < len(s) && s[i] == '.' {
		i++
		n += digits()
	}
	if n == 0 {
		return false
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		i++
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			i++
		}
		if digits() == 0 {
			return false
		}
	}
	return i == len(s)
}

// decimalDigits counts the bytes after the first point.
func decimalDigits(s string) int {
	if i := strings.IndexByte(s, '.'); i >= 0 {
		return len(s) - i - 1
	}
	return 0
}
