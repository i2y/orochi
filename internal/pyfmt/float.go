// Package pyfmt formats numbers as CPython does, and reads floats of any length.
package pyfmt

import (
	"math"
	"strconv"
	"strings"
)

// Flags of PyOS_double_to_string (Include/pystrtod.h).
const (
	DTSFSign    = 0x01 // always add the sign
	DTSFAddDot0 = 0x02 // if the result is an integer, add ".0"
	DTSFAlt     = 0x04 // "alternate" formatting: it's format_code specific
	DTSFNoNeg0  = 0x08 // negative zero becomes positive zero
)

// shortest returns the shortest digits that round-trip to d (d finite and
// non-negative), with decpt as _Py_dg_dtoa(d, 0, ...) returns them: the value is
// 0.<digits> * 10**decpt.
func shortest(d float64) (digits string, decpt int) {
	if d == 0 {
		return "0", 1
	}
	s := strconv.FormatFloat(d, 'e', -1, 64) // d.ddddde±XX
	mant, exp, _ := strings.Cut(s, "e")
	e, _ := strconv.Atoi(exp)
	digits = strings.Replace(mant, ".", "", 1)
	digits = strings.TrimRight(digits, "0")
	if digits == "" {
		digits = "0"
	}
	return digits, e + 1
}

// Repr formats d as repr(float) does: PyOS_double_to_string(d, 'r', 0,
// Py_DTSF_ADD_DOT_0, NULL).
func Repr(d float64) string {
	return ReprFlags(d, DTSFAddDot0)
}

// ReprFlags is PyOS_double_to_string(d, 'r', 0, flags, NULL), following
// format_float_short in Python/pystrtod.c.
func ReprFlags(d float64, flags int) string {
	var b strings.Builder
	neg := math.Signbit(d)
	if flags&DTSFNoNeg0 != 0 && d == 0 {
		neg = false
	}
	switch {
	case math.IsNaN(d):
		if flags&DTSFSign != 0 {
			b.WriteByte('+')
		}
		b.WriteString("nan")
		return b.String()
	case math.IsInf(d, 0):
		if neg {
			b.WriteByte('-')
		} else if flags&DTSFSign != 0 {
			b.WriteByte('+')
		}
		b.WriteString("inf")
		return b.String()
	}
	if neg {
		b.WriteByte('-')
	} else if flags&DTSFSign != 0 {
		b.WriteByte('+')
	}
	digits, decpt := shortest(math.Abs(d))
	addDot0 := flags&DTSFAddDot0 != 0
	useExp := decpt <= -4 || decpt > 16
	exp := 0
	if useExp {
		exp = decpt - 1
		decpt = 1
	}
	// Output vdigits[vdigitsStart:vdigitsEnd] of digits padded with zeros on
	// both sides, with a decimal point before index decpt.
	vdigitsEnd := len(digits)
	vdigitsStart := 0
	if decpt <= 0 {
		vdigitsStart = decpt - 1
	}
	if !useExp && addDot0 {
		vdigitsEnd = max(vdigitsEnd, decpt+1)
	} else {
		vdigitsEnd = max(vdigitsEnd, decpt)
	}
	digit := func(i int) byte {
		if i < 0 || i >= len(digits) {
			return '0'
		}
		return digits[i]
	}
	for i := vdigitsStart; i < vdigitsEnd; i++ {
		if i == decpt {
			b.WriteByte('.')
		}
		b.WriteByte(digit(i))
	}
	if useExp {
		b.WriteByte('e')
		if exp < 0 {
			b.WriteByte('-')
			exp = -exp
		} else {
			b.WriteByte('+')
		}
		if exp < 10 {
			b.WriteByte('0')
		}
		b.WriteString(strconv.Itoa(exp))
	}
	return b.String()
}

// ComplexRepr formats a complex number as repr(complex) does (complex_repr in
// Objects/complexobject.c).
func ComplexRepr(re, im float64) string {
	if re == 0 && !math.Signbit(re) {
		return ReprFlags(im, 0) + "j"
	}
	return "(" + ReprFlags(re, 0) + ReprFlags(im, DTSFSign) + "j)"
}
