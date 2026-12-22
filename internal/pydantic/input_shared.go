// Translates src/input/shared.rs: the conversions between texts, numbers and
// bools that all inputs share.

package pydantic

import (
	"bytes"
	"math"
	"strconv"
	"strings"

	"github.com/i2y/orochi/internal/pydantic/jiter"
	"github.com/i2y/orochi/internal/pyfmt"
	"github.com/i2y/orochi/internal/vm"
)

// strAsBool is str_as_bool, with the exactness of the result.
func (in input) strAsBool(s string, e exactness) (bool, exactness, *valError) {
	var lower [5]byte
	if len(s) > 0 && len(s) <= len(lower) {
		for i := range len(s) {
			c := s[i]
			if 'A' <= c && c <= 'Z' {
				c += 'a' - 'A'
			}
			lower[i] = c
		}
		switch string(lower[:len(s)]) {
		case "0", "f", "n", "no", "off", "false":
			return false, e, nil
		case "1", "t", "y", "on", "yes", "true":
			return true, e, nil
		}
	}
	return false, 0, newValError(errBoolParsing(), in)
}

// intAsBool is int_as_bool.
func (in input) intAsBool(i int64) (bool, exactness, *valError) {
	if i != 0 && i != 1 {
		return false, 0, newValError(errBoolParsing(), in)
	}
	return i == 1, exactnessLax, nil
}

// floatAsInt is float_as_int.
func (in input) floatAsInt(f float64) (int64, *valError) {
	switch {
	case math.IsInf(f, 0) || math.IsNaN(f):
		return 0, newValError(errFiniteNumber(), in)
	case f != math.Trunc(f):
		return 0, newValError(errIntFromFloat(), in)
	case math.MinInt64 < f && f < math.MaxInt64:
		return int64(f), nil
	}
	return 0, newValError(errIntParsingSize(), in)
}

/* ----- texts of numbers */

// stripUnderscores is strip_underscores: s without its underscores, so that
// "1_000" is 1000. ok is false when there are none, or when one is where int()
// does not allow it.
func stripUnderscores(s string) (stripped string, ok bool) {
	if !strings.Contains(s, "_") || s[0] == '_' || s[len(s)-1] == '_' || strings.Contains(s, "__") {
		return "", false
	}
	return strings.ReplaceAll(s, "_", ""), true
}

// strAsInt is str_as_int, with the exactness of the result.
func (in input) strAsInt(s string, e exactness) (eitherInt, exactness, *valError) {
	n, err := jiter.NumberIntFromBytes(bytesOf(s))
	if err != nil {
		if err.Type == jiter.NumberOutOfRange {
			return eitherInt{}, 0, newValError(errIntParsingSize(), in)
		}
		clean, ok := cleanIntStr(s)
		if ok {
			n, err = jiter.NumberIntFromBytes(bytesOf(clean))
		}
		if !ok || err != nil {
			return eitherInt{}, 0, newValError(errIntParsing(), in)
		}
	}
	if n.Kind == jiter.BigInt {
		return eitherInt{big: n.BigInt()}, e, nil
	}
	return eitherInt{i: n.Int()}, e, nil
}

// cleanIntStr is clean_int_str: an int in the way Python's int() takes it, or
// a float without a fraction, as an int in the way JSON has it. ok is false
// when s is none, or would not change.
func cleanIntStr(s string) (clean string, ok bool) {
	before := len(s)
	// Both have the property White_Space of Unicode.
	s = strings.TrimSpace(s)
	if rest, found := strings.CutPrefix(s, "+"); found {
		if strings.HasPrefix(rest, "-") {
			return "", false
		}
		s = rest
	}
	// The sign goes away for the zeros and comes back at the end.
	sign := ""
	if rest, found := strings.CutPrefix(s, "-"); found {
		if strings.HasPrefix(rest, "-") || strings.HasPrefix(rest, "+") {
			return "", false
		}
		sign = "-"
		s = rest
	}
	if s, ok = stripLeadingZeros(s); !ok {
		return "", false
	}
	// A float would lose digits of a large number.
	if whole, fraction, found := strings.Cut(s, "."); found && fraction != "" && strings.Trim(fraction, "0") == "" {
		s = whole
	}
	if stripped, ok := stripUnderscores(s); ok {
		return sign + stripped, true
	}
	if len(s) == before {
		return "", false
	}
	return sign + s, true
}

// stripLeadingZeros is strip_leading_zeros: s without the zeros before its
// first other digit, and the underscores between them; one zero stays when
// there is nothing else, or a point.
func stripLeadingZeros(s string) (string, bool) {
	if s == "" {
		return "", false
	}
	if c := s[0]; c != '0' {
		return s, '1' <= c && c <= '9' || c == '-'
	}
	for i := 1; i < len(s); i++ {
		switch c := s[i]; {
		case c == '0' || c == '_':
		case '1' <= c && c <= '9' || c == '-':
			return s[i:], true
		case c == '.':
			return s[i-1:], true
		default:
			return "", false
		}
	}
	// This can be an underscore, which is no int.
	return s[len(s)-1:], true
}

// strAsFloat is str_as_float, with the exactness of the result.
func (in input) strAsFloat(s string, e exactness) (eitherFloat, exactness, *valError) {
	f, ok := parseRustFloat(strings.TrimSpace(s))
	if !ok {
		var stripped string
		if stripped, ok = stripUnderscores(s); ok {
			f, ok = parseRustFloat(stripped)
		}
		if !ok {
			return eitherFloat{}, 0, newValError(errFloatParsing(), in)
		}
	}
	return eitherFloat{f: f}, e, nil
}

// parseRustFloat is f64::from_str. It takes other texts than
// strconv.ParseFloat, which knows hexadecimal floats and underscores but not
// "-nan".
func parseRustFloat(s string) (float64, bool) {
	digits := s
	if s != "" && (s[0] == '-' || s[0] == '+') {
		digits = s[1:]
	}
	if len(digits) == 3 || len(digits) == 8 {
		f := 0.0
		switch {
		case strings.EqualFold(digits, "nan"):
			f = math.NaN()
		case strings.EqualFold(digits, "inf") || strings.EqualFold(digits, "infinity"):
			f = math.Inf(1)
		}
		if f != 0 {
			if s[0] == '-' {
				f = math.Copysign(f, -1)
			}
			return f, true
		}
	}
	i, n := 0, 0 // n is the number of digits before the exponent
	for ; i < len(digits) && isASCIIDigit(digits[i]); i++ {
		n++
	}
	if i < len(digits) && digits[i] == '.' {
		for i++; i < len(digits) && isASCIIDigit(digits[i]); i++ {
			n++
		}
	}
	if n == 0 {
		return 0, false
	}
	if i < len(digits) && digits[i]|0x20 == 'e' {
		i++
		if i < len(digits) && (digits[i] == '-' || digits[i] == '+') {
			i++
		}
		if i == len(digits) {
			return 0, false
		}
		for i < len(digits) && isASCIIDigit(digits[i]) {
			i++
		}
	}
	if i != len(digits) {
		return 0, false
	}
	return pyfmt.ParseFloat(s), true
}

func isASCIIDigit(c byte) bool { return '0' <= c && c <= '9' }

// rustFloatText is the Display of an f64: the shortest digits that give f
// back, never with an exponent.
func rustFloatText(f float64) string {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "inf"
	case math.IsInf(f, -1):
		return "-inf"
	}
	text := strconv.FormatFloat(f, 'f', -1, 64)
	if !halfWayUp(f) {
		return text
	}
	// The last digit that is not 0 is even, so this never carries.
	b := []byte(text)
	b[strings.LastIndexAny(text, "123456789")]++
	return string(b)
}

// halfWayUp reports whether f is just half way between its shortest digits in
// strconv and the next ones, such as 786611940535865.25, of which both ...5.2
// and ...5.3 give f back. strconv then takes the even digit, and Rust the one
// that is further from zero.
func halfWayUp(f float64) bool {
	var buf [32]byte
	short := strconv.AppendFloat(buf[:0], f, 'e', -1, 64)
	digits := bytes.IndexByte(short, 'e')
	if digits < 16 {
		return false // With so few digits no other text of that size gives f.
	}
	// One digit more is fast and rules out most floats.
	var more [32]byte
	next := strconv.AppendFloat(more[:0], f, 'e', digits-bytes.IndexByte(short, '.'), 64)
	if next[digits] != '5' {
		return false
	}
	var long [1100]byte
	exact := strconv.AppendFloat(long[:0], f, 'e', 800, 64)
	exact = exact[:bytes.IndexByte(exact, 'e')]
	return bytes.HasPrefix(exact, short[:digits]) && exact[digits] == '5' && len(bytes.TrimRight(exact[digits+1:], "0")) == 0
}

/* ----- Decimal and Fraction */

// decimalAsInt is decimal_as_int.
func (in input) decimalAsInt(ts *TS, decimal Value) (eitherInt, *valError) {
	finite := vm.PyObject_CallMethodNoArgs(ts, decimal, strIsFinite.value(ts))
	if finite.IsNULL() {
		return eitherInt{}, errInternal
	}
	b, ok := extractBool(ts, finite)
	if !ok {
		return eitherInt{}, errInternal
	}
	if !b {
		return eitherInt{}, newValError(errFiniteNumber(), in)
	}
	return in.fractionAsInt(ts, decimal)
}

// fractionAsInt is fraction_as_int.
func (in input) fractionAsInt(ts *TS, fraction Value) (eitherInt, *valError) {
	ratio := vm.PyObject_CallMethodNoArgs(ts, fraction, strAsIntegerRatio.value(ts))
	if ratio.IsNULL() {
		return eitherInt{}, errInternal
	}
	if !vm.PyTuple_Check(ratio) {
		notInstance(ts, ratio, "tuple")
		return eitherInt{}, errInternal
	}
	items := vm.ObjectOf[vm.TupleObject](ratio).ObItem
	if len(items) != 2 {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError, "expected tuple of length 2, but got tuple of length "+strconv.Itoa(len(items)))
		return eitherInt{}, errInternal
	}
	numerator := items[0]
	if d, ok := tryI64(ts, items[1]); !ok || d != 1 {
		return eitherInt{}, newValError(errIntFromFloat(), in)
	}
	return eitherInt{py: numerator}, nil
}
