// Translates the parts of Python/pystrtod.c of CPython 3.15.3 that float
// and complex use (its _PY_SHORT_FLOAT_REPR == 1 branch):
// PyOS_string_to_double, _Py_parse_inf_or_nan,
// _Py_string_to_number_with_underscores and PyOS_double_to_string, with
// the parsing of _Py_dg_strtod and the interface of _Py_dg_dtoa from
// Python/dtoa.c under them.
//
// orochi: a C string is a Go string here, read as C reads it: up to its
// first NUL byte (cAt returns 0 there and past the end), and an endptr is
// an index into the string. dtoa.c's bignum arithmetic is not translated:
// _Py_dg_strtod parses as dtoa.c does and converts the digits it found
// with strconv.ParseFloat; _Py_dg_dtoa takes its digits from
// strconv.FormatFloat (and math/big for negative ndigits in mode 3). Both
// round correctly with ties to even, as dtoa.c does. Functions return the
// errno they would set. _PyOS_ascii_formatd and the code for
// _PY_SHORT_FLOAT_REPR == 0 are left out: orochi always has
// correctly rounded conversions.

// The notice of Python/dtoa.c:
/****************************************************************
 *
 * The author of this software is David M. Gay.
 *
 * Copyright (c) 1991, 2000, 2001 by Lucent Technologies.
 *
 * Permission to use, copy, modify, and distribute this software for any
 * purpose without fee is hereby granted, provided that this entire notice
 * is included in all copies of any software which is or includes a copy
 * or modification of this software and in all copies of the supporting
 * documentation for such software.
 *
 * THIS SOFTWARE IS BEING PROVIDED "AS IS", WITHOUT ANY EXPRESS OR IMPLIED
 * WARRANTY.  IN PARTICULAR, NEITHER THE AUTHOR NOR LUCENT MAKES ANY
 * REPRESENTATION OR WARRANTY OF ANY KIND CONCERNING THE MERCHANTABILITY
 * OF THIS SOFTWARE OR ITS FITNESS FOR ANY PARTICULAR PURPOSE.
 *
 ***************************************************************/

package vm

import (
	"math"
	"math/big"
	"strconv"
	"strings"
)

// cAt returns s[i], or 0 (C's terminating NUL) when i is past the end.
func cAt(s string, i int) byte {
	if i < len(s) {
		return s[i]
	}
	return 0
}

// cString returns s up to its first NUL byte: the C string s points to.
func cString(s string) string {
	if i := strings.IndexByte(s, 0); i >= 0 {
		return s[:i]
	}
	return s
}

// Py_ISSPACE reports whether c is an ASCII whitespace character of
// Python/pyctype.c: '\t', '\n', '\v', '\f', '\r' or ' '.
func Py_ISSPACE(c byte) bool { return c == ' ' || '\t' <= c && c <= '\r' }

// Py_ISDIGIT reports whether c is an ASCII digit.
func Py_ISDIGIT(c byte) bool { return '0' <= c && c <= '9' }

// Case-insensitive string match used for nan and inf detection; t should
// be lower-case. Returns 1 for a successful match, 0 otherwise.
// orochi: s is matched from index i.
func case_insensitive_match(s string, i int, t string) bool {
	j := 0
	for j < len(t) && Py_TOLOWER(cAt(s, i)) == t[j] {
		i++
		j++
	}
	return j == len(t)
}

// _Py_parse_inf_or_nan: Attempt to parse a string of the form "nan", "inf"
// or "infinity", with an optional leading sign of "+" or "-". On success,
// return the NaN or Infinity as a double and set *endptr to point just
// beyond the successfully parsed portion of the string. On failure, return
// -1.0 and set *endptr to point to the start of the string.
// orochi: the end is returned as an index into p.
func _Py_parse_inf_or_nan(p string) (float64, int) {
	var retval float64
	negate := false

	s := 0
	if cAt(p, s) == '-' {
		negate = true
		s++
	} else if cAt(p, s) == '+' {
		s++
	}
	if case_insensitive_match(p, s, "inf") {
		s += 3
		if case_insensitive_match(p, s, "inity") {
			s += 5
		}
		if negate {
			retval = math.Inf(-1)
		} else {
			retval = math.Inf(1)
		}
	} else if case_insensitive_match(p, s, "nan") {
		s += 3
		if negate {
			retval = -math.Abs(Py_NAN)
		} else {
			retval = math.Abs(Py_NAN)
		}
	} else {
		s = 0
		retval = -1.0
	}
	return retval, s
}

// MAX_ABS_EXP is dtoa.c's maximum permitted exponent value for strtod;
// exponents larger than MAX_ABS_EXP in absolute value get truncated to
// +-MAX_ABS_EXP. MAX_DIGITS bounds the lengths of pieces of input strings
// in _Py_dg_strtod: the total number of digits ignoring leading zeros and
// the number of digits that follow the decimal point.
const (
	MAX_ABS_EXP = 1100000000
	MAX_DIGITS  = 1000000000
)

// The limits of float.h that _Py_dg_strtod and float use.
const (
	DBL_MANT_DIG   = 53
	DBL_MAX_EXP    = 1024
	DBL_MIN_EXP    = -1021
	DBL_MAX_10_EXP = 308
)

// _Py_dg_strtod parses the decimal string s00 as dtoa.c's does and returns
// the correctly rounded double, the index where parsing stopped (0 when
// nothing parsed), and errno: ERANGE when the value overflows to an
// infinity; an underflow to zero leaves errno alone.
//
// orochi: the parsing is dtoa.c's, line for line. The conversion of the
// significant digits found, n * 10**e, is strconv.ParseFloat's, which
// rounds correctly (ties to even) as dtoa.c's bignum code does; a value
// that is certainly out of range is sent to ovfl or undfl first, so that
// strconv only sees exponents within a few hundred of 0.
func _Py_dg_strtod(s00 string) (result float64, se int, errno int) {
	// Start parsing.
	s := 0
	c := cAt(s00, s)

	// Parse optional sign, if present.
	sign := false
	switch c {
	case '-':
		sign = true
		fallthrough
	case '+':
		s++
		c = cAt(s00, s)
	}

	// Skip leading zeros: lz is true iff there were leading zeros.
	s1 := s
	for c == '0' {
		s++
		c = cAt(s00, s)
	}
	lz := s != s1

	// Point s0 at the first nonzero digit (if any). fraclen will be the
	// number of digits between the decimal point and the end of the digit
	// string. ndigits will be the total number of digits ignoring leading
	// zeros.
	s0 := s
	s1 = s
	for '0' <= c && c <= '9' {
		s++
		c = cAt(s00, s)
	}
	ndigits := s - s1
	fraclen := 0

	// Parse decimal point and following digits.
	if c == '.' {
		s++
		c = cAt(s00, s)
		if ndigits == 0 {
			s1 = s
			for c == '0' {
				s++
				c = cAt(s00, s)
			}
			lz = lz || s != s1
			fraclen += s - s1
			s0 = s
		}
		s1 = s
		for '0' <= c && c <= '9' {
			s++
			c = cAt(s00, s)
		}
		ndigits += s - s1
		fraclen += s - s1
	}

	// Now lz is true if and only if there were leading zero digits, and
	// ndigits gives the total number of digits ignoring leading zeros. A
	// valid input must have at least one digit.
	if ndigits == 0 && !lz {
		// parse_error
		return 0.0, 0, 0
	}

	// Range check ndigits and fraclen to make sure that they, and values
	// computed with them, can safely fit in an int.
	if ndigits > MAX_DIGITS || fraclen > MAX_DIGITS {
		// parse_error
		return 0.0, 0, 0
	}
	nd := ndigits
	nd0 := ndigits - fraclen

	// Parse exponent.
	e := 0
	if c == 'e' || c == 'E' {
		eStart := s // orochi: dtoa.c reuses s00 for this
		s++
		c = cAt(s00, s)

		// Exponent sign.
		esign := false
		switch c {
		case '-':
			esign = true
			fallthrough
		case '+':
			s++
			c = cAt(s00, s)
		}

		// Skip zeros. lz is true iff there are leading zeros.
		s1 = s
		for c == '0' {
			s++
			c = cAt(s00, s)
		}
		lz = s != s1

		// Get absolute value of the exponent.
		s1 = s
		var abs_exp uint32
		for '0' <= c && c <= '9' {
			abs_exp = 10*abs_exp + uint32(c-'0')
			s++
			c = cAt(s00, s)
		}

		// abs_exp will be correct modulo 2**32. But 10**9 < 2**32, so if
		// there are at most 9 significant exponent digits then overflow
		// is impossible.
		if s-s1 > 9 || abs_exp > MAX_ABS_EXP {
			e = MAX_ABS_EXP
		} else {
			e = int(abs_exp)
		}
		if esign {
			e = -e
		}

		// A valid exponent must have at least one digit.
		if s == s1 && !lz {
			s = eStart
		}
	}

	// Adjust exponent to take into account position of the point.
	e -= nd - nd0
	if nd0 <= 0 {
		nd0 = nd
	}

	// Finished parsing. Set se to indicate how far we parsed
	se = s

	// If all digits were zero, exit with return value +-0.0. Otherwise,
	// strip trailing zeros: scan back until we hit a nonzero digit.
	if nd == 0 {
		return dgSigned(sign, 0.0), se, 0
	}
	i := nd
	for i > 0 {
		i--
		j := i
		if i >= nd0 {
			j = i + 1
		}
		if s00[s0+j] != '0' {
			i++
			break
		}
	}
	e += nd - i
	nd = i
	if nd0 > nd {
		nd0 = nd
	}

	// Summary of parsing results. After parsing, and dealing with zero
	// inputs, we have values s0, nd0, nd, e, sign, where:
	//
	//  - s0 points to the first significant digit of the input string
	//
	//  - nd is the total number of significant digits (here, and below,
	//    'significant digits' means the set of digits of the significand
	//    of the input that remain after ignoring leading and trailing
	//    zeros).
	//
	//  - nd0 indicates the position of the decimal point, if present; it
	//    satisfies 1 <= nd0 <= nd. The nd significant digits are in
	//    s0[0:nd0] and s0[nd0+1:nd+1] using the usual Python half-open
	//    slice notation. (If nd0 < nd, then s0[nd0] contains a '.'
	//    character; if nd0 == nd, then s0[nd0] could be any non-digit
	//    character.)
	//
	//  - e is the adjusted exponent: the absolute value of the number
	//    represented by the original input string is n * 10**e, where n is
	//    the integer represented by the concatenation of s0[0:nd0] and
	//    s0[nd0+1:nd+1]
	//
	//  - sign gives the sign of the input: 1 for negative, 0 for positive
	//
	//  - the first and last significant digits are nonzero

	// orochi: from here dtoa.c computes the correctly rounded value of
	// n * 10**e; strconv.ParseFloat does it for "0.<n>e<nd+e>". Since
	// 10**(nd+e-1) <= n * 10**e < 10**(nd+e), a value with nd+e-1 above
	// DBL_MAX_10_EXP overflows, and one with nd+e at most -324 is below
	// half the smallest subnormal and underflows to zero.
	if nd+e-1 > DBL_MAX_10_EXP {
		// ovfl
		return dgSigned(sign, math.Inf(1)), se, ERANGE
	}
	if nd+e <= -324 {
		// undfl
		return dgSigned(sign, 0.0), se, 0
	}
	// dtoa.c's fast path (Clinger's): at most 15 digits and a power of ten
	// up to 22 are exact doubles, so one multiplication or division is the
	// correctly rounded value.
	if nd <= 15 && e >= -22 && e <= 22 {
		var n uint64
		for i := 0; i < nd; i++ {
			j := s0 + i
			if nd0 < nd && i >= nd0 {
				j++ // the decimal point
			}
			n = n*10 + uint64(s00[j]-'0')
		}
		rv := float64(n)
		if e < 0 {
			rv /= dgTens[-e]
		} else {
			rv *= dgTens[e]
		}
		return dgSigned(sign, rv), se, 0
	}
	buf := make([]byte, 0, nd+16)
	buf = append(buf, "0."...)
	if nd0 < nd {
		buf = append(buf, s00[s0:s0+nd0]...)
		buf = append(buf, s00[s0+nd0+1:s0+nd+1]...)
	} else {
		buf = append(buf, s00[s0:s0+nd]...)
	}
	buf = append(buf, 'e')
	buf = strconv.AppendInt(buf, int64(nd+e), 10)
	rv, err := strconv.ParseFloat(string(buf), 64)
	if err != nil {
		// ovfl: strconv.ParseFloat's only error for this input is
		// ErrRange, with rv an infinity.
		return dgSigned(sign, math.Inf(1)), se, ERANGE
	}
	// ret
	return dgSigned(sign, rv), se, 0
}

// dgTens is dtoa.c's tens: the powers of ten that are exact doubles.
var dgTens = [...]float64{1e0, 1e1, 1e2, 1e3, 1e4, 1e5, 1e6, 1e7, 1e8, 1e9, 1e10, 1e11, 1e12, 1e13, 1e14, 1e15, 1e16, 1e17, 1e18, 1e19, 1e20, 1e21, 1e22}

// dgSigned is dtoa.c's "sign ? -dval(&rv) : dval(&rv)".
func dgSigned(sign bool, x float64) float64 {
	if sign {
		return -x
	}
	return x
}

// _PyOS_ascii_strtod converts a string to a double as the standard
// strtod() does in the C locale, without changing the locale: it returns
// the value, the index just past the characters used in the conversion
// (0 when none), and errno. If the correct value would cause overflow,
// plus or minus HUGE_VAL is returned (according to the sign of the value),
// and ERANGE is the errno; an underflow returns a zero.
func _PyOS_ascii_strtod(nptr string) (result float64, endptr int, errno int) {
	// Set errno to zero, so that we can distinguish zero results and
	// underflows
	result, endptr, errno = _Py_dg_strtod(nptr)

	if endptr == 0 {
		// string might represent an inf or nan
		result, endptr = _Py_parse_inf_or_nan(nptr)
	}

	return result, endptr, errno
}

// PyOS_string_to_double converts a null-terminated byte string s
// (interpreted as a string of ASCII characters) to a float. The string
// should not have leading or trailing whitespace. The conversion is
// independent of the current locale.
//
// If endptr is NULL, try to convert the whole string. Raise ValueError and
// return -1.0 if the string is not a valid representation of a
// floating-point number.
//
// If endptr is non-NULL, try to convert as much of the string as possible.
// If no initial segment of the string is the valid representation of a
// floating-point number then *endptr is set to point to the beginning of
// the string, -1.0 is returned and again ValueError is raised.
//
// On overflow (e.g., when trying to convert '1e500' on an IEEE 754
// machine), if overflow_exception is NULL then +-Py_INFINITY is returned,
// and no Python exception is raised. Otherwise, overflow_exception should
// point to a Python exception, this exception will be raised, -1.0 will
// be returned, and *endptr will point just past the end of the converted
// value.
//
// If any other failure occurs (for example lack of memory), -1.0 is
// returned and the appropriate Python exception will have been set.
//
// orochi: *endptr is an index into s.
func PyOS_string_to_double(ts *ThreadState, s string, endptr *int, overflow_exception *TypeObject) float64 {
	result := -1.0

	x, fail_pos, errno := _PyOS_ascii_strtod(s)

	// orochi: _Py_dg_strtod does not allocate here, so errno is never
	// ENOMEM.
	if endptr == nil && (fail_pos == 0 || cAt(s, fail_pos) != 0) {
		PyErr_Format(ts, PyExc_ValueError,
			"could not convert string to float: "+
				"'%.200s'", cString(s))
	} else if fail_pos == 0 {
		PyErr_Format(ts, PyExc_ValueError,
			"could not convert string to float: "+
				"'%.200s'", cString(s))
	} else if errno == ERANGE && math.Abs(x) >= 1.0 && overflow_exception != nil {
		PyErr_Format(ts, overflow_exception,
			"value too large to convert to float: "+
				"'%.200s'", cString(s))
	} else {
		result = x
	}

	if endptr != nil {
		*endptr = fail_pos
	}
	return result
}

// _Py_string_to_number_with_underscores removes underscores that follow
// the underscore placement rule from the string and then calls the
// innerfunc function on the result. It should return a new object or NULL
// on exception.
//
// what is used for the error message emitted when underscores are
// detected that don't follow the rule. arg is an opaque pointer passed to
// the inner function.
//
// This is used to implement underscore-agnostic conversion for floats and
// complex numbers.
//
// orochi: s carries its length (orig_len), and so does the string
// innerfunc gets.
func _Py_string_to_number_with_underscores(ts *ThreadState, s string, what string, obj Value, arg any,
	innerfunc func(ts *ThreadState, s string, arg any) Value) Value {
	if strings.IndexByte(cString(s), '_') < 0 {
		return innerfunc(ts, s, arg)
	}

	dup := make([]byte, 0, len(s))
	prev := byte(0)
	last := len(s)
	ok := true
	p := 0
	for ; cAt(s, p) != 0; p++ {
		if s[p] == '_' {
			// Underscores are only allowed after digits.
			if !(prev >= '0' && prev <= '9') {
				ok = false
				break
			}
		} else {
			dup = append(dup, s[p])
			// Underscores are only allowed before digits.
			if prev == '_' && !(s[p] >= '0' && s[p] <= '9') {
				ok = false
				break
			}
		}
		prev = s[p]
	}
	// Underscores are not allowed at the end.
	if ok && prev == '_' {
		ok = false
	}
	// No embedded NULs allowed.
	if ok && p != last {
		ok = false
	}
	if ok {
		return innerfunc(ts, string(dup), arg)
	}

	// error:
	return PyErr_Format(ts, PyExc_ValueError,
		"could not convert string to %s: "+
			"%R", what, obj)
}

// PyOS_double_to_string's "flags" parameter can be set to 0 or more of:
const (
	Py_DTSF_SIGN      = 0x01 // always add the sign
	Py_DTSF_ADD_DOT_0 = 0x02 // if the result is an integer add ".0"
	Py_DTSF_ALT       = 0x04 // "alternate" formatting. it's format_code specific
	Py_DTSF_NO_NEG_0  = 0x08 // negative zero result is coerced to 0
)

// PyOS_double_to_string's "type", if non-NULL, will be set to one of:
const (
	Py_DTST_FINITE   = 0
	Py_DTST_INFINITE = 1
	Py_DTST_NAN      = 2
)

// I'm using a lookup table here so that I don't have to invent a
// non-locale specific way to convert to uppercase
const (
	OFS_INF = 0
	OFS_NAN = 1
	OFS_E   = 2
)

// The lengths of these are known to the code below, so don't change them
var lc_float_strings = [3]string{
	"inf",
	"nan",
	"e",
}
var uc_float_strings = [3]string{
	"INF",
	"NAN",
	"E",
}

// _Py_dg_dtoa converts the double dd to decimal digits as dtoa.c's does in
// modes 0, 2 and 3, the ones CPython uses:
//
//	0 ==> shortest string that yields d when read in and rounded to
//	      nearest.
//	2 ==> max(1,ndigits) significant digits.  This gives a return value
//	      similar to that of ecvt, except that trailing zeros are
//	      suppressed.
//	3 ==> through ndigits past the decimal point.  This gives a return
//	      value similar to that from fcvt, except that trailing zeros are
//	      suppressed, and ndigits can be negative.
//
// It returns the digits (no decimal point or exponent; "" when mode 3
// rounds to zero), decpt, the position of the decimal point (-ndigits
// when the digits are empty), and sign, 1 when dd's sign bit is set. If dd
// is +-Infinity or NaN, the digits are "Infinity" or "NaN" and decpt is
// 9999; a zero gives "0" and 1.
//
// orochi: the digits are strconv.FormatFloat's (its shortest form for
// mode 0, a fixed precision for modes 2 and 3), and exact math/big
// arithmetic's for mode 3 with a negative ndigits; all round correctly,
// ties to even, as dtoa.c does in round-nearest mode. Other modes panic.
func _Py_dg_dtoa(dd float64, mode, ndigits int) (digits string, decpt int, sign int) {
	if math.Signbit(dd) {
		// set sign for everything, including 0's
		sign = 1
		dd = math.Abs(dd)
	}
	if math.IsInf(dd, 0) {
		return "Infinity", 9999, sign
	}
	if math.IsNaN(dd) {
		return "NaN", 9999, sign
	}
	if dd == 0 {
		return "0", 1, sign
	}
	var buf [32]byte
	switch mode {
	case 0:
		digits, decpt = dtoaExpDigits(strconv.AppendFloat(buf[:0], dd, 'e', -1, 64))
	case 2:
		if ndigits <= 0 {
			ndigits = 1
		}
		digits, decpt = dtoaExpDigits(strconv.AppendFloat(buf[:0], dd, 'e', ndigits-1, 64))
	case 3:
		// -330 < k < 330 for any finite nonzero double: clamp ndigits so
		// that ndigits + k + 1 stays within the int range; no double has
		// anywhere near this many decimal digits, so the digits are
		// unaffected (decpt saturates in the no digits case).
		if uint(ndigits+DOUBLE_TO_STRING_PRECISION_MAX) > 2*DOUBLE_TO_STRING_PRECISION_MAX {
			ndigits = max(-DOUBLE_TO_STRING_PRECISION_MAX, min(ndigits, DOUBLE_TO_STRING_PRECISION_MAX))
		}
		if ndigits >= 0 {
			digits, decpt = dtoaFixedDigits(strconv.AppendFloat(buf[:0], dd, 'f', ndigits, 64))
		} else {
			digits, decpt = dtoaRoundToPowerOf10(dd, -ndigits)
		}
		if digits == "" {
			// no digits, fcvt style
			decpt = -ndigits
		}
	default:
		panic("orochi: _Py_dg_dtoa: unsupported mode " + strconv.Itoa(mode))
	}
	return digits, decpt, sign
}

// dtoaExpDigits returns the digits without trailing zeros and the decimal
// point position of b, a positive number in strconv's 'e' format.
func dtoaExpDigits(b []byte) (string, int) {
	e := len(b) - 1
	for b[e] != 'e' {
		e--
	}
	exp, _ := strconv.Atoi(string(b[e+1:]))
	d := make([]byte, 0, e)
	d = append(d, b[0])
	if e > 1 {
		d = append(d, b[2:e]...)
	}
	return strings.TrimRight(string(d), "0"), exp + 1
}

// dtoaFixedDigits returns the digits without leading and trailing zeros
// and the decimal point position of b, a positive number in strconv's 'f'
// format; the digits are empty when b is all zeros.
func dtoaFixedDigits(b []byte) (string, int) {
	intLen := len(b)
	d := make([]byte, 0, len(b))
	for i, c := range b {
		if c == '.' {
			intLen = i
			continue
		}
		d = append(d, c)
	}
	k := 0
	for k < len(d) && d[k] == '0' {
		k++
	}
	if k == len(d) {
		return "", 0
	}
	return strings.TrimRight(string(d[k:]), "0"), intLen - k
}

// dtoaRoundToPowerOf10 rounds the positive finite x to a multiple of
// 10**k (k > 0), ties to even, and returns the digits of the result
// without trailing zeros and its decimal point position; the digits are
// empty when it is zero.
func dtoaRoundToPowerOf10(x float64, k int) (string, int) {
	r := new(big.Rat).SetFloat64(x)
	den := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(k)), nil)
	den.Mul(den, r.Denom())
	q, m := new(big.Int).QuoRem(r.Num(), den, new(big.Int))
	m.Lsh(m, 1)
	if c := m.Cmp(den); c > 0 || c == 0 && q.Bit(0) == 1 {
		q.Add(q, big.NewInt(1))
	}
	if q.Sign() == 0 {
		return "", 0
	}
	s := q.String()
	return strings.TrimRight(s, "0"), len(s) + k
}

// format_float_short converts a double d to a string.
//
// Arguments:
//
//	d is the double to be converted
//	format_code is one of 'e', 'f', 'g', 'r'.  'e', 'f' and 'g'
//	  correspond to '%e', '%f' and '%g';  'r' corresponds to repr.
//	mode is one of '0', '2' or '3', and is completely determined by
//	  format_code: 'e' and 'g' use mode 2; 'f' mode 3, 'r' mode 0.
//	precision is the desired precision
//	always_add_sign is nonzero if a '+' sign should be included for
//	  positive numbers
//	add_dot_0_if_integer is nonzero if integers in non-exponential form
//	  should have ".0" added.  Only applies to format codes 'r' and 'g'.
//	use_alt_formatting is nonzero if alternative formatting should be
//	  used.  Only applies to format codes 'e', 'f' and 'g'.  For code
//	  'g', at most one of use_alt_formatting and add_dot_0_if_integer
//	  should be nonzero.
//	type, if non-NULL, will be set to one of these constants to identify
//	  the type of the 'd' argument:
//	    Py_DTST_FINITE
//	    Py_DTST_INFINITE
//	    Py_DTST_NAN
//
// Returns the resulting string, or false on error. If false is returned,
// the Python error has been set.
func format_float_short(ts *ThreadState, d float64, format_code byte,
	mode, precision int,
	always_add_sign, add_dot_0_if_integer,
	use_alt_formatting, no_negative_zero bool,
	float_strings *[3]string, typ *int) (string, bool) {
	exp, use_exp := 0, false

	// _Py_dg_dtoa returns a digit string (no decimal point or exponent).
	digits, decpt, sign := _Py_dg_dtoa(d, mode, precision)

	digits_len := len(digits)

	if no_negative_zero && sign == 1 &&
		(digits_len == 0 || (digits_len == 1 && digits[0] == '0')) {
		sign = 0
	}

	var p []byte
	if digits_len != 0 && !Py_ISDIGIT(digits[0]) {
		// Infinities and nans here; adapt Gay's output, so convert
		// Infinity to inf and NaN to nan, and ignore sign of nan. Then
		// return.

		// ignore the actual sign of a nan
		if digits[0] == 'n' || digits[0] == 'N' {
			sign = 0
		}

		// We only need 5 bytes to hold the result "+inf\0" .
		p = make([]byte, 0, 5)

		if sign == 1 {
			p = append(p, '-')
		} else if always_add_sign {
			p = append(p, '+')
		}
		if digits[0] == 'i' || digits[0] == 'I' {
			p = append(p, float_strings[OFS_INF]...)

			if typ != nil {
				*typ = Py_DTST_INFINITE
			}
		} else if digits[0] == 'n' || digits[0] == 'N' {
			p = append(p, float_strings[OFS_NAN]...)

			if typ != nil {
				*typ = Py_DTST_NAN
			}
		} else {
			// shouldn't get here: Gay's code should always return
			// something starting with a digit, an 'I', or 'N'
			panic("orochi: format_float_short: unreachable")
		}
		return string(p), true
	}

	// The result must be finite (not inf or nan).
	if typ != nil {
		*typ = Py_DTST_FINITE
	}

	// We got digits back, format them. We may need to pad 'digits' either
	// on the left or right (or both) with extra zeros, so in general the
	// resulting string has the form
	//
	//   [<sign>]<zeros><digits><zeros>[<exponent>]
	//
	// where either of the <zeros> pieces could be empty, and there's a
	// decimal point that could appear either in <digits> or in the
	// leading or trailing <zeros>.
	//
	// Imagine an infinite 'virtual' string vdigits, consisting of the
	// string 'digits' (starting at index 0) padded on both the left and
	// right with infinite strings of zeros. We want to output a slice
	//
	//   vdigits[vdigits_start : vdigits_end]
	//
	// of this virtual string. Thus if vdigits_start < 0 then we'll end up
	// producing some leading zeros; if vdigits_end > digits_len there will
	// be trailing zeros in the output. The next section of code determines
	// whether to use an exponent or not, figures out the position 'decpt'
	// of the decimal point, and computes 'vdigits_start' and
	// 'vdigits_end'.
	vdigits_end := digits_len
	switch format_code {
	case 'e':
		use_exp = true
		vdigits_end = precision
	case 'f':
		vdigits_end = decpt + precision
	case 'g':
		limit := precision
		if add_dot_0_if_integer {
			limit = precision - 1
		}
		if decpt <= -4 || decpt > limit {
			use_exp = true
		}
		if use_alt_formatting {
			vdigits_end = precision
		}
	case 'r':
		// convert to exponential format at 1e16. We used to convert at
		// 1e17, but that gives odd-looking results for some values when a
		// 16-digit 'shortest' repr is padded with bogus zeros. For
		// example, repr(2e16+8) would give 20000000000000010.0; the true
		// value is 20000000000000008.0.
		if decpt <= -4 || decpt > 16 {
			use_exp = true
		}
	default:
		PyErr_BadInternalCall(ts)
		return "", false
	}

	// if using an exponent, reset decimal point position to 1 and adjust
	// exponent accordingly.
	if use_exp {
		exp = decpt - 1
		decpt = 1
	}
	// ensure vdigits_start < decpt <= vdigits_end, or vdigits_start <
	// decpt < vdigits_end if add_dot_0_if_integer and no exponent
	vdigits_start := 0
	if decpt <= 0 {
		vdigits_start = decpt - 1
	}
	if !use_exp && add_dot_0_if_integer {
		if vdigits_end <= decpt {
			vdigits_end = decpt + 1
		}
	} else {
		if vdigits_end <= decpt {
			vdigits_end = decpt
		}
	}

	// Compute an upper bound how much memory we need. This might be a few
	// chars too long, but no big deal.
	bufsize :=
		// sign, decimal point and trailing 0 byte
		3 +
			// total digit count (including zero padding on both sides)
			(vdigits_end - vdigits_start) +
			// exponent "e+100", max 3 numerical digits
			5
	p = make([]byte, 0, bufsize)

	// Add a negative sign if negative, and a plus sign if non-negative and
	// always_add_sign is true.
	if sign == 1 {
		p = append(p, '-')
	} else if always_add_sign {
		p = append(p, '+')
	}

	// note that exactly one of the three 'if' conditions is true, so we
	// include exactly one decimal point
	// Zero padding on left of digit string
	if decpt <= 0 {
		p = appendZeros(p, decpt-vdigits_start)
		p = append(p, '.')
		p = appendZeros(p, 0-decpt)
	} else {
		p = appendZeros(p, 0-vdigits_start)
	}

	// Digits, with included decimal point
	if 0 < decpt && decpt <= digits_len {
		p = append(p, digits[:decpt-0]...)
		p = append(p, '.')
		p = append(p, digits[decpt:]...)
	} else {
		p = append(p, digits...)
	}

	// And zeros on the right
	if digits_len < decpt {
		p = appendZeros(p, decpt-digits_len)
		p = append(p, '.')
		p = appendZeros(p, vdigits_end-decpt)
	} else {
		p = appendZeros(p, vdigits_end-digits_len)
	}

	// Delete a trailing decimal pt unless using alternative formatting.
	if p[len(p)-1] == '.' && !use_alt_formatting {
		p = p[:len(p)-1]
	}

	// Now that we've done zero padding, add an exponent if needed.
	if use_exp {
		p = append(p, float_strings[OFS_E][0])
		// sprintf(p, "%+.02d", exp)
		if exp < 0 {
			p = append(p, '-')
			exp = -exp
		} else {
			p = append(p, '+')
		}
		if exp < 10 {
			p = append(p, '0')
		}
		p = strconv.AppendInt(p, int64(exp), 10)
	}
	return string(p), true
}

// appendZeros appends n '0' bytes to p (C's memset of n zeros).
func appendZeros(p []byte, n int) []byte {
	for ; n > 0; n-- {
		p = append(p, '0')
	}
	return p
}

// DOUBLE_TO_STRING_PRECISION_MAX is the largest precision magnitude that
// PyOS_double_to_string accepts: it keeps the sums of the output buffer
// sizes inside the int range. _Py_dg_dtoa applies the same bound to its
// ndigits argument.
const DOUBLE_TO_STRING_PRECISION_MAX = math.MaxInt32 - 1024

// doubleToStringTooBig raises the ValueError of a precision past the bound;
// orochi: out of line so that the common path of PyOS_double_to_string keeps
// its frame small.
//
//go:noinline
func doubleToStringTooBig(ts *ThreadState) (string, bool) {
	PyErr_SetString(ts, PyExc_ValueError, "precision too big")
	return "", false
}

// PyOS_double_to_string converts val to a string as format_code ('e',
// 'f', 'g', their upper-case forms, or 'r' for repr) and precision say,
// with the Py_DTSF_* flags; typ, if not nil, is set to one of the
// Py_DTST_* constants. It returns false with an exception set on error.
func PyOS_double_to_string(ts *ThreadState, val float64, format_code byte, precision, flags int, typ *int) (string, bool) {
	float_strings := &lc_float_strings
	var mode int

	// orochi: one unsigned comparison for both bounds.
	if uint(precision+DOUBLE_TO_STRING_PRECISION_MAX) > 2*DOUBLE_TO_STRING_PRECISION_MAX {
		return doubleToStringTooBig(ts)
	}

	// Validate format_code, and map upper and lower case. Compute the mode
	// and make any adjustments as needed.
	switch format_code {
	// exponent
	case 'E':
		float_strings = &uc_float_strings
		format_code = 'e'
		fallthrough
	case 'e':
		mode = 2
		precision++

	// fixed
	case 'F':
		float_strings = &uc_float_strings
		format_code = 'f'
		fallthrough
	case 'f':
		mode = 3

	// general
	case 'G':
		float_strings = &uc_float_strings
		format_code = 'g'
		fallthrough
	case 'g':
		mode = 2
		// precision 0 makes no sense for 'g' format; interpret as 1
		if precision == 0 {
			precision = 1
		}

	// repr format
	case 'r':
		mode = 0
		// Supplied precision is unused, must be 0.
		if precision != 0 {
			PyErr_BadInternalCall(ts)
			return "", false
		}

	default:
		PyErr_BadInternalCall(ts)
		return "", false
	}

	return format_float_short(ts, val, format_code, mode, precision,
		flags&Py_DTSF_SIGN != 0,
		flags&Py_DTSF_ADD_DOT_0 != 0,
		flags&Py_DTSF_ALT != 0,
		flags&Py_DTSF_NO_NEG_0 != 0,
		float_strings, typ)
}
