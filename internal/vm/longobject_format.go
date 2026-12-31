// Translates the conversions between ints and strings of
// Objects/longobject.c of CPython 3.15.3: long_to_decimal_string_internal,
// long_format_binary, _PyLong_Format, _PyLong_FormatWriter,
// _PyLong_FormatBytesWriter, long_from_binary_base,
// long_from_non_binary_base, long_from_string_base, PyLong_FromString,
// _PyLong_FromBytes and PyLong_FromUnicodeObject.
//
// orochi: the digits of a string are converted to and from an int's
// value by strconv and math/big (CPython converts between its 30-bit digits
// and the string's digits, through the _pylong module for huge ints), after
// the same validation and with the same checks of the digit limit
// (sys.set_int_max_str_digits). The _pylong paths' quirk is kept: the
// decimal string of an int of more than 1000 digits is checked against the
// limit only by the quick pre-check.

package vm

import (
	"math"
	"math/big"
	"math/bits"
	"strconv"
	"strings"
	"unicode/utf8"
	"unsafe"
)

// pylongToDecimalDigits is the number of digits past which CPython's
// long_to_decimal_string_internal calls _pylong.int_to_decimal_string
// (WITH_PYLONG_MODULE).
const pylongToDecimalDigits = 1000

// Convert an integer to a base 10 string.  Returns a new non-shared
// string.  (Return value is non-shared so that callers can modify the
// returned value if necessary.)

// long_to_decimal_string_internal converts the int aa to a decimal string,
// stored in *p_output, written to writer, or appended to *bytes_str
// (orochi: the _PyBytesWriter and its position). It returns 0, or -1 with
// an exception.
func long_to_decimal_string_internal(ts *ThreadState, aa Value, p_output *Value, writer *PyUnicodeWriter, bytes_str *[]byte) int {
	if aa.IsNULL() || !PyLong_Check(aa) {
		PyErr_BadInternalCall(ts)
		return -1
	}
	if small, b := longValue(aa); b == nil {
		// An int64 has at most twenty digits, far below the interpreter's
		// decimal-string limit, so the limit checks below cannot fire.
		// Formatting straight from a stack buffer avoids strconv's temporary
		// string; the common object result then copies directly into its
		// backing store.
		var buf [20]byte
		i := len(buf)
		u := absUint64(small)
		for u >= 10 {
			i--
			buf[i] = byte('0' + u%10)
			u /= 10
		}
		i--
		buf[i] = byte('0' + u)
		if small < 0 {
			i--
			buf[i] = '-'
		}
		if writer != nil {
			// A copy: the writer can keep the string, and buf stays on the stack.
			return writer.WriteASCII(ts, string(buf[i:]))
		} else if bytes_str != nil {
			*bytes_str = append(*bytes_str, buf[i:]...)
		} else {
			n := len(buf) - i
			res := newStrAlloc(n, PyUnicode_1BYTE_KIND, true)
			copy(PyUnicode_1BYTE_DATA(res), buf[i:])
			*p_output = res.value()
		}
		return 0
	}
	if _, b := longValue(aa); b.BitLen() <= 128 {
		// At most 39 digits, far below the limit too.
		var buf [40]byte
		s := decimalWords(b, &buf)
		return long_write_string(ts, unsafe.String(unsafe.SliceData(s), len(s)), p_output, writer, bytes_str)
	}
	size_a := _PyLong_DigitCount(aa)
	negative := _PyLong_IsNegative(aa)

	// quick and dirty pre-check for overflowing the decimal digit limit,
	// based on the inequality 10/3 >= log2(10)
	//
	// explanation in https://github.com/python/cpython/pull/96537
	if size_a >= 10*_PY_LONG_MAX_STR_DIGITS_THRESHOLD/(3*PyLong_SHIFT)+2 {
		max_str_digits := ts.interp.intMaxStrDigits
		if max_str_digits > 0 &&
			int64(max_str_digits/(3*PyLong_SHIFT)) <= (size_a-11)/10 {
			PyErr_Format(ts, PyExc_ValueError, _MAX_STR_DIGITS_ERROR_FMT_TO_STR,
				max_str_digits)
			return -1
		}
	}

	// orochi: the digits are strconv's or math/big's (CPython converts its
	// digits to base 10**9 following Knuth (TAOCP, Volume 2 (3rd edn),
	// section 4.4, Method 1b), or past 1000 digits calls
	// _pylong.int_to_decimal_string, which checks no limit).
	var str string
	small, b := longValue(aa)
	if b == nil {
		str = strconv.FormatInt(small, 10)
	} else {
		w := longWork{ts: ts}
		str = w.decimal(b)
		if w.failed {
			return -1
		}
	}

	// calculate exact length of output string
	strlen := int64(len(str))
	if size_a <= pylongToDecimalDigits && strlen > _PY_LONG_MAX_STR_DIGITS_THRESHOLD {
		max_str_digits := ts.interp.intMaxStrDigits
		strlen_nosign := strlen
		if negative {
			strlen_nosign--
		}
		if max_str_digits > 0 && strlen_nosign > int64(max_str_digits) {
			PyErr_Format(ts, PyExc_ValueError, _MAX_STR_DIGITS_ERROR_FMT_TO_STR,
				max_str_digits)
			return -1
		}
	}
	return long_write_string(ts, str, p_output, writer, bytes_str)
}

// long_write_string delivers the ASCII string str of an int as
// long_to_decimal_string_internal and long_format_binary do. It returns 0, or
// -1 with an exception.
func long_write_string(ts *ThreadState, str string, p_output *Value, writer *PyUnicodeWriter, bytes_str *[]byte) int {
	if writer != nil {
		return writer.WriteASCII(ts, str)
	} else if bytes_str != nil {
		*bytes_str = append(*bytes_str, str...)
	} else {
		*p_output = PyUnicode_FromString(str)
	}
	return 0
}

// long_to_decimal_string is repr(int).
func long_to_decimal_string(ts *ThreadState, aa Value) Value {
	var v Value
	if long_to_decimal_string_internal(ts, aa, &v, nil, nil) == -1 {
		return NULL
	}
	return v
}

// Convert an int object to a string, using a given conversion base,
// which should be one of 2, 8 or 16.  Return a string object.
// If base is 2, 8 or 16, add the proper prefix '0b', '0o' or '0x'
// if alternate is nonzero.

// long_format_binary converts the int aa to a string in base 2, 8 or 16,
// delivered as long_to_decimal_string_internal delivers it.
func long_format_binary(ts *ThreadState, aa Value, base int, alternate bool, p_output *Value, writer *PyUnicodeWriter, bytes_str *[]byte) int {
	if aa.IsNULL() || !PyLong_Check(aa) {
		PyErr_BadInternalCall(ts)
		return -1
	}
	size_a := _PyLong_DigitCount(aa)
	negative := _PyLong_IsNegative(aa)

	// Compute a rough upper bound for the length of the string
	switch base {
	case 16, 8, 2:
	default:
		panic("orochi: long_format_binary of base " + strconv.Itoa(base))
	}

	// Ensure overflow doesn't occur during computation of sz.
	if size_a != 0 && size_a > (math.MaxInt64-3)/PyLong_SHIFT {
		PyErr_SetString(ts, PyExc_OverflowError, "int too large to format")
		return -1
	}

	// orochi: the digits are strconv's or math/big's (CPython takes
	// log2(base) bits at a time from its digits), in lower case; then
	// come the prefix and the sign.
	var digits string
	small, b := longValue(aa)
	if b == nil {
		digits = strconv.FormatUint(absUint64(small), base)
	} else {
		digits = new(big.Int).Abs(b).Text(base)
	}
	var sb strings.Builder
	sb.Grow(len(digits) + 3)
	if negative {
		sb.WriteByte('-')
	}
	if alternate {
		switch base {
		case 16:
			sb.WriteString("0x")
		case 8:
			sb.WriteString("0o")
		default: // (base == 2)
			sb.WriteString("0b")
		}
	}
	sb.WriteString(digits)
	return long_write_string(ts, sb.String(), p_output, writer, bytes_str)
}

// _PyLong_Format returns the string of the int obj in base 2, 8, 10 or 16,
// with the prefix '0b', '0o' or '0x' for 2, 8 and 16.
func _PyLong_Format(ts *ThreadState, obj Value, base int) Value {
	var str Value
	var err int
	if base == 10 {
		err = long_to_decimal_string_internal(ts, obj, &str, nil, nil)
	} else {
		err = long_format_binary(ts, obj, base, true, &str, nil, nil)
	}
	if err == -1 {
		return NULL
	}
	return str
}

// _PyLong_FormatWriter writes the int obj in base 2, 8, 10 or 16 to writer,
// with the prefix of the base when alternate. It returns 0, or -1 with an
// exception.
func _PyLong_FormatWriter(ts *ThreadState, writer *PyUnicodeWriter, obj Value, base int, alternate bool) int {
	if base == 10 {
		return long_to_decimal_string_internal(ts, obj, nil, writer, nil)
	}
	return long_format_binary(ts, obj, base, alternate, nil, writer, nil)
}

// _PyLong_FormatBytesWriter appends the int obj in base 2, 8, 10 or 16 to
// str, with the prefix of the base when alternate, and returns the longer
// str, or nil with an exception. orochi: str stands for CPython's
// _PyBytesWriter and its position.
func _PyLong_FormatBytesWriter(ts *ThreadState, str []byte, obj Value, base int, alternate bool) []byte {
	str2 := str
	var res int
	if base == 10 {
		res = long_to_decimal_string_internal(ts, obj, nil, nil, &str2)
	} else {
		res = long_format_binary(ts, obj, base, alternate, nil, nil, &str2)
	}
	if res < 0 {
		return nil
	}
	return str2
}

// Table of digit values for 8-bit string -> integer conversion.
// '0' maps to 0, ..., '9' maps to 9.
// 'a' and 'A' map to 10, ..., 'z' and 'Z' map to 35.
// All other indices map to 37.
// Note that when converting a base B string, a char c is a legitimate
// base B digit iff _PyLong_DigitValue[Py_CHARPyLong_MASK(c)] < B.
var _PyLong_DigitValue = [256]uint8{
	37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37,
	37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37,
	37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37,
	0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 37, 37, 37, 37, 37, 37,
	37, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24,
	25, 26, 27, 28, 29, 30, 31, 32, 33, 34, 35, 37, 37, 37, 37, 37,
	37, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24,
	25, 26, 27, 28, 29, 30, 31, 32, 33, 34, 35, 37, 37, 37, 37, 37,
	37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37,
	37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37,
	37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37,
	37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37,
	37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37,
	37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37,
	37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37,
	37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37, 37,
}

// digitsValue returns the int whose digits in base are the validated
// digits and underscores s, or NULL with the exception of a signal handler.
// orochi: CPython accumulates the digits into its 30-bit digits; here they
// are parsed by strconv, or by math/big when the value does not fit in an
// int64.
func digitsValue(ts *ThreadState, s string, base int) Value {
	// Up to 18 decimal digits cannot overflow an int64: the common case of
	// int("12345"), which strconv's general loop makes slow.
	if base == 10 && len(s) > 0 && len(s) <= 18 {
		var x int64
		i := 0
		for ; i < len(s); i++ {
			d := s[i] - '0'
			if d > 9 {
				break // an underscore: the general code
			}
			x = x*10 + int64(d)
		}
		if i == len(s) {
			return MakeInt(x)
		}
	}
	if base == 10 && len(s) >= 19 && len(s) <= 38 {
		if v, ok := parseWords(s); ok {
			return v
		}
	}
	if strings.IndexByte(s, '_') >= 0 {
		s = strings.ReplaceAll(s, "_", "")
	}
	if len(s) <= 64 {
		if x, err := strconv.ParseInt(s, base, 64); err == nil {
			return MakeInt(x)
		}
	}
	w := longWork{ts: ts}
	z := w.parse(s, base)
	if w.failed {
		return NULL
	}
	return PyLong_FromBig(z)
}

// `start` and `end` point to the start and end of a string of base `base`
// digits.  base is a power of 2 (2, 4, 8, 16, or 32). An unnormalized int is
// returned in *res. The string should be already validated by the caller and
// consists only of valid digit characters and underscores. `digits` gives the
// number of digit characters.
//
// The point to this routine is that it takes time linear in the
// number of string characters.
//
// Return values:
//   -1 on syntax error (exception needs to be set, *res is untouched)
//   0 else (exception may be set, in that case *res is set to NULL)

// long_from_binary_base converts the digits s (orochi: the string from
// start to end) to the int *res.
func long_from_binary_base(ts *ThreadState, s string, digits int64, base int, res *Value) int {
	var bits_per_char int64
	n := base
	for bits_per_char = -1; n != 0; bits_per_char++ {
		n >>= 1
	}

	// n <- the number of Python digits needed,
	//      = ceiling((digits * bits_per_char) / PyLong_SHIFT).
	if digits > (math.MaxInt64-(PyLong_SHIFT-1))/bits_per_char {
		PyErr_SetString(ts, PyExc_ValueError, "int string too large to convert")
		*res = NULL
		return 0
	}
	size := (digits*bits_per_char + PyLong_SHIFT - 1) / PyLong_SHIFT
	if !long_alloc_size(ts, size) {
		*res = NULL
		return 0
	}
	*res = digitsValue(ts, s, base)
	return 0
}

// log_base_BASE[base] == log(base)/log(BASE), for long_from_non_binary_base.
// Tables are computed by Tools/scripts/long_conv_tables.py
// (PYLONG_BITS_IN_DIGIT == 30). orochi: convwidth_base and
// convmultmax_base, which only the conversion uses, are left out.
var log_base_BASE = [37]float64{0.0, 0.0, 0.0,
	0.05283208335737188, 0.0, 0.07739760316291208,
	0.08616541669070521, 0.09357849740192013, 0.0,
	0.10566416671474375, 0.11073093649624542, 0.11531438728790992,
	0.11949875002403855, 0.12334799060470308, 0.12691183073525347,
	0.13022968652028397, 0.0, 0.13624876137501132,
	0.13899750004807707, 0.14159758378145285, 0.14406426982957873,
	0.14641058075929203, 0.14864772062124326, 0.15078539853523376,
	0.1528320833573719, 0.15479520632582416, 0.1566813239380364,
	0.15849625007211562, 0.1602451640685868, 0.16193269983758574,
	0.1635630198536173, 0.16513987701289584, 0.0,
	0.1681464706452818, 0.16958209470834465, 0.17097610056483223,
	0.17233083338141042}

// long_from_non_binary_base: parameters and return values are the same as
// long_from_binary_base. orochi: CPython's quadratic algorithm, which
// treats the input as being in base base**convwidth_base[base], is
// strconv's or math/big's conversion.
func long_from_non_binary_base(ts *ThreadState, s string, digits int64, base int, res *Value) int {
	// Create an int object that can contain the largest possible
	// integer with this base and length.
	fsize_z := float64(digits)*log_base_BASE[base] + 1.0
	if fsize_z > float64(MAX_LONG_DIGITS) {
		// The same exception as in long_alloc().
		PyErr_SetString(ts, PyExc_OverflowError, "too many digits in integer")
		*res = NULL
		return 0
	}
	size_z := int64(fsize_z)
	if !long_alloc_size(ts, size_z) {
		*res = NULL
		return 0
	}
	*res = digitsValue(ts, s, base)
	return 0
}

// *str points to the first digit in a string of base `base` digits. base is an
// integer from 2 to 36 inclusive. Here we don't need to worry about prefixes
// like 0x or leading +- signs. The string should be null terminated consisting
// of ASCII digits and separating underscores possibly with trailing whitespace
// but we have to validate all of those points here.
//
// If base is a power of 2 then the complexity is linear in the number of
// characters in the string. Otherwise a quadratic algorithm is used for
// non-binary bases.
//
// Return values:
//
//   - Returns -1 on syntax error (exception needs to be set, *res is untouched)
//   - Returns 0 and sets *res to NULL for MemoryError, OverflowError, or
//     _pylong.int_from_string() errors.
//   - Returns 0 and sets *res to an unsigned, unnormalized PyLong (success!).
//
// Afterwards *str is set to point to the first non-digit (which may be *str!).

// long_from_string_base parses the C string s from the offset *str
// (orochi: C's char pointers are offsets into s, which ends at its first
// NUL or its end).
func long_from_string_base(ts *ThreadState, s string, str *int, base int, res *Value) int {
	var prev byte
	var digits int64
	is_binary_base := base&(base-1) == 0

	// Here we do four things:
	//
	// - Find the `end` of the string.
	// - Validate the string.
	// - Count the number of `digits` (rather than underscores)
	// - Point *str to the end-of-string or first invalid character.
	start := *str
	p := start
	// Leading underscore not allowed.
	if cAt(s, start) == '_' {
		return -1
	}
	// Verify all characters are digits and underscores.
	for int(_PyLong_DigitValue[cAt(s, p)]) < base || cAt(s, p) == '_' {
		if cAt(s, p) == '_' {
			// Double underscore not allowed.
			if prev == '_' {
				*str = p - 1
				return -1
			}
		} else {
			digits++
		}
		prev = cAt(s, p)
		p++
	}
	// Trailing underscore not allowed.
	if prev == '_' {
		*str = p - 1
		return -1
	}
	end := p
	*str = end
	// Reject empty strings
	if start == end {
		return -1
	}
	// Allow only trailing whitespace after `end`
	for cAt(s, p) != 0 && Py_ISSPACE(cAt(s, p)) {
		p++
	}
	*str = p
	if cAt(s, p) != 0 {
		return -1
	}

	// Pass a validated string consisting of only valid digits and underscores
	// to long_from_xxx_base.
	if is_binary_base {
		// Use the linear algorithm for binary bases.
		return long_from_binary_base(ts, s[start:end], digits, base, res)
	}
	// Limit the size to avoid excessive computation attacks exploiting the
	// quadratic algorithm.
	if digits > _PY_LONG_MAX_STR_DIGITS_THRESHOLD {
		max_str_digits := ts.interp.intMaxStrDigits
		if max_str_digits > 0 && digits > int64(max_str_digits) {
			PyErr_Format(ts, PyExc_ValueError, _MAX_STR_DIGITS_ERROR_FMT_TO_INT,
				max_str_digits, digits)
			*res = NULL
			return 0
		}
	}
	// orochi: WITH_PYLONG_MODULE's _pylong.int_from_string, for more
	// than 6000 decimal digits, is math/big's conversion too.
	// Use the quadratic algorithm for non binary bases.
	return long_from_non_binary_base(ts, s[start:end], digits, base, res)
}

// Parses an int from a bytestring. Leading and trailing whitespace will be
// ignored.
//
// If successful, a PyLong object will be returned and 'pend' will be pointing
// to the first unused byte unless it's NULL.
//
// If unsuccessful, NULL will be returned.

// PyLong_FromString parses an int in base (0 or 2 to 36) from the C string
// str: str up to its first NUL. It returns the int and pend, the offset of
// the first byte not used, or NULL with an exception and pend, which is -1
// (C's NULL) when the error happened before parsing.
func PyLong_FromString(ts *ThreadState, str string, base int) (Value, int) {
	sign := 1
	error_if_nonzero := false
	orig_str := cString(str)
	str = orig_str
	pos := 0 // orochi: str's pointer, an offset into orig_str
	var z Value

	if (base != 0 && base < 2) || base > 36 {
		PyErr_SetString(ts, PyExc_ValueError, "int() arg 2 must be >= 2 and <= 36")
		return NULL, -1
	}
	for cAt(str, pos) != 0 && Py_ISSPACE(cAt(str, pos)) {
		pos++
	}
	if cAt(str, pos) == '+' {
		pos++
	} else if cAt(str, pos) == '-' {
		pos++
		sign = -1
	}
	if base == 0 {
		if cAt(str, pos) != '0' {
			base = 10
		} else if c := cAt(str, pos+1); c == 'x' || c == 'X' {
			base = 16
		} else if c == 'o' || c == 'O' {
			base = 8
		} else if c == 'b' || c == 'B' {
			base = 2
		} else {
			// "old" (C-style) octal literal, now invalid.
			// it might still be zero though
			error_if_nonzero = true
			base = 10
		}
	}
	if c := cAt(str, pos+1); cAt(str, pos) == '0' &&
		((base == 16 && (c == 'x' || c == 'X')) ||
			(base == 8 && (c == 'o' || c == 'O')) ||
			(base == 2 && (c == 'b' || c == 'B'))) {
		pos += 2
		// One underscore allowed here.
		if cAt(str, pos) == '_' {
			pos++
		}
	}

	onError := func() (Value, int) {
		slen := min(len(orig_str), 200)
		strobj := longUTF8Strobj(ts, orig_str[:slen])
		if strobj.IsNULL() {
			return NULL, pos
		}
		PyErr_Format(ts, PyExc_ValueError,
			"invalid literal for int() with base %d: %.200R",
			base, strobj)
		return NULL, pos
	}

	// long_from_string_base is the main workhorse here.
	ret := long_from_string_base(ts, str, &pos, base, &z)
	if ret == -1 {
		// Syntax error.
		return onError()
	}
	if z.IsNULL() {
		// Error. exception already set.
		return NULL, -1
	}

	if error_if_nonzero {
		// reset the base to 0, else the exception message
		// doesn't make too much sense
		base = 0
		if !_PyLong_IsZero(z) {
			return onError()
		}
		// there might still be other problems, therefore base
		// remains zero here for the same reason
	}

	// Set sign and normalize
	if sign < 0 {
		z = long_neg(ts, z)
	}
	return z, pos
}

// longUTF8Strobj is PyUnicode_FromStringAndSize for PyLong_FromString's
// message: the str of the UTF-8 s, or NULL with UnicodeDecodeError.
// orochi: the error is the first one of CPython's strict UTF-8 decoder
// (Objects/stringlib/codecs.h's utf8_decode, the reasons and positions of
// unicode_decode_utf8).
func longUTF8Strobj(ts *ThreadState, s string) Value {
	if utf8.ValidString(s) {
		return PyUnicode_FromString(s)
	}
	isCont := func(c byte) bool { return 0x80 <= c && c < 0xC0 }
	startinpos, endinpos, errmsg := 0, 0, ""
	end := len(s)
	for i := 0; i < end && errmsg == ""; {
		ch := s[i]
		n := end - i
		switch {
		case ch < 0x80:
			i++
		case ch < 0xC2:
			startinpos, endinpos, errmsg = i, i+1, "invalid start byte"
		case ch < 0xE0:
			if n < 2 {
				startinpos, endinpos, errmsg = i, end, "unexpected end of data"
			} else if !isCont(s[i+1]) {
				startinpos, endinpos, errmsg = i, i+1, "invalid continuation byte"
			}
			i += 2
		case ch < 0xF0:
			if n < 3 {
				if n >= 2 {
					ch2 := s[i+1]
					if !isCont(ch2) || (ch2 < 0xA0 && ch == 0xE0) || (ch2 >= 0xA0 && ch == 0xED) {
						startinpos, endinpos, errmsg = i, i+1, "invalid continuation byte"
						break
					}
				}
				startinpos, endinpos, errmsg = i, end, "unexpected end of data"
			} else if ch2 := s[i+1]; !isCont(ch2) || (ch == 0xE0 && ch2 < 0xA0) || (ch == 0xED && ch2 >= 0xA0) {
				startinpos, endinpos, errmsg = i, i+1, "invalid continuation byte"
			} else if !isCont(s[i+2]) {
				startinpos, endinpos, errmsg = i, i+2, "invalid continuation byte"
			}
			i += 3
		case ch < 0xF5:
			if n < 4 {
				if n >= 2 {
					ch2 := s[i+1]
					if !isCont(ch2) || (ch2 < 0x90 && ch == 0xF0) || (ch2 >= 0x90 && ch == 0xF4) {
						startinpos, endinpos, errmsg = i, i+1, "invalid continuation byte"
						break
					}
					if n >= 3 && !isCont(s[i+2]) {
						startinpos, endinpos, errmsg = i, i+2, "invalid continuation byte"
						break
					}
				}
				startinpos, endinpos, errmsg = i, end, "unexpected end of data"
			} else if ch2 := s[i+1]; !isCont(ch2) || (ch == 0xF0 && ch2 < 0x90) || (ch == 0xF4 && ch2 >= 0x90) {
				startinpos, endinpos, errmsg = i, i+1, "invalid continuation byte"
			} else if !isCont(s[i+2]) {
				startinpos, endinpos, errmsg = i, i+2, "invalid continuation byte"
			} else if !isCont(s[i+3]) {
				startinpos, endinpos, errmsg = i, i+3, "invalid continuation byte"
			}
			i += 4
		default:
			startinpos, endinpos, errmsg = i, i+1, "invalid start byte"
		}
	}
	exc := PyUnicodeDecodeError_Create(ts, "utf-8", s, startinpos, endinpos, errmsg)
	if exc.IsNULL() {
		return NULL
	}
	PyErr_SetObject(ts, PyExc_UnicodeDecodeError, exc)
	return NULL
}

// Since PyLong_FromString doesn't have a length parameter,
// check here for possible NULs in the string.
//
// Reports an invalid literal as a bytes object.

// _PyLong_FromBytes is int(s, base) for the bytes s.
func _PyLong_FromBytes(ts *ThreadState, s string, base int) Value {
	result, end := PyLong_FromString(ts, s, base)
	if end == -1 || (!result.IsNULL() && end == len(s)) {
		return result
	}
	strobj := PyBytes_FromStringAndSize(s[:min(len(s), 200)])
	if !strobj.IsNULL() {
		PyErr_Format(ts, PyExc_ValueError,
			"invalid literal for int() with base %d: %.200R",
			base, strobj)
	}
	return NULL
}

// shortInt returns int(s, base) for the usual short strings: up to 18 decimal
// digits, or 15 in another base up to 16, with a sign, the prefix 0x and spaces
// around them. ok is false for all others, right and wrong (orochi's own).
func shortInt(s string, base int) (x int64, ok bool) {
	for len(s) > 0 && (s[0] == ' ' || s[0] == '\n') {
		s = s[1:]
	}
	for len(s) > 0 && (s[len(s)-1] == ' ' || s[len(s)-1] == '\n') {
		s = s[:len(s)-1]
	}
	negative := false
	if len(s) > 0 && (s[0] == '-' || s[0] == '+') {
		negative = s[0] == '-'
		s = s[1:]
	}
	if len(s) == 0 {
		return 0, false
	}
	if base == 10 {
		if len(s) > 18 {
			return 0, false
		}
		for i := range len(s) {
			d := s[i] - '0'
			if d > 9 {
				return 0, false
			}
			x = 10*x + int64(d)
		}
	} else {
		if s[0] == '0' && len(s) > 2 && s[1]|0x20 == 'x' && (base == 16 || base == 0) {
			s, base = s[2:], 16
		} else if base == 0 && s[0] != '0' {
			base = 10
		}
		if len(s) > 15 || base < 2 || base > 16 {
			return 0, false
		}
		for i := range len(s) {
			d := int64(_PyLong_DigitValue[s[i]])
			if d >= int64(base) {
				return 0, false
			}
			x = int64(base)*x + d
		}
	}
	if negative {
		x = -x
	}
	return x, true
}

// ten19 is the largest power of ten in a word.
const ten19 = 10_000_000_000_000_000_000

// decimalWords returns the decimal digits of x, which has at most two words,
// with its sign, in buf (orochi's own).
func decimalWords(x *big.Int, buf *[40]byte) []byte {
	var hi, lo uint64
	switch words := x.Bits(); len(words) {
	case 2:
		hi, lo = uint64(words[1]), uint64(words[0])
	case 1:
		lo = uint64(words[0])
	}
	i := len(buf)
	put := func(u uint64, digits int) {
		for ; u != 0 || digits > 0; digits-- {
			i--
			buf[i] = byte('0' + u%10)
			u /= 10
		}
	}
	// x = (high*10**19 + middle)*10**19 + low, where high is at most 3.
	if hi != 0 {
		q := hi / ten19
		mid, low := bits.Div64(hi%ten19, lo, ten19)
		put(low, 19)
		if q != 0 {
			var high uint64
			high, mid = bits.Div64(q, mid, ten19)
			put(mid, 19)
			put(high, 1)
		} else {
			put(mid, 1)
		}
	} else {
		put(lo, 1)
	}
	if x.Sign() < 0 {
		i--
		buf[i] = '-'
	}
	return buf[i:]
}

// parseWords returns the int of 19 to 38 decimal digits s, or false when s has
// something else (orochi's own).
func parseWords(s string) (Value, bool) {
	number := func(s string) (x uint64, ok bool) {
		for i := range len(s) {
			d := s[i] - '0'
			if d > 9 {
				return 0, false
			}
			x = 10*x + uint64(d)
		}
		return x, true
	}
	high, ok1 := number(s[:len(s)-19])
	low, ok2 := number(s[len(s)-19:])
	if !ok1 || !ok2 {
		return NULL, false
	}
	hi, lo := bits.Mul64(high, ten19)
	lo, carry := bits.Add64(lo, low, 0)
	hi += carry
	if hi == 0 {
		if lo <= math.MaxInt64 {
			return MakeInt(int64(lo)), true
		}
		return PyLong_FromBig(new(big.Int).SetUint64(lo)), true
	}
	return PyLong_FromBig(new(big.Int).SetBits([]big.Word{big.Word(lo), big.Word(hi)})), true
}

// PyLong_FromUnicodeObject is int(u, base) for the str u.
func PyLong_FromUnicodeObject(ts *ThreadState, u Value, base int) Value {
	if s := asStr(u); s.ascii && len(s.data) <= 24 {
		if x, ok := shortInt(s.data, base); ok {
			return MakeInt(x)
		}
	}
	asciidig := _PyUnicode_TransformDecimalAndSpaceToASCII(ts, u)
	if asciidig.IsNULL() {
		return NULL
	}
	// Simply get a pointer to existing ASCII characters.
	buffer := asStr(asciidig).data
	buflen := len(buffer)

	result, end := PyLong_FromString(ts, buffer, base)
	if end == -1 || (!result.IsNULL() && end == buflen) {
		return result
	}
	PyErr_Format(ts, PyExc_ValueError,
		"invalid literal for int() with base %d: %.200R",
		base, u)
	return NULL
}
