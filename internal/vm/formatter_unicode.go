// Translates Objects/unicode_formatter.c of CPython 3.15.3 (Python/
// formatter_unicode.c of 3.14.6), the built-in formatters of str, int,
// float and complex that format(), str.format and f-strings reach through
// __format__, with _PyUnicode_InsertThousandsGrouping, which is in the same
// file, and its helpers of Objects/stringlib/localeutil.h, and the __format__ methods of
// int (Objects/longobject.c), float (Objects/floatobject.c) and complex
// (Objects/complexobject.c) with their Argument Clinic code
// (Objects/clinic/{longobject,floatobject,complexobject}.c.h).
//
// orochi: the 'n' presentation type (LT_CURRENT_LOCALE) formats with the
// LC_NUMERIC locale of the run (libc_locale.go).

package vm

import (
	"math"

	"github.com/i2y/orochi/internal/pyunicode"
)

// unknown_presentation_type raises an exception about an unknown
// presentation type for this type.
func unknown_presentation_type(ts *ThreadState, presentation_type rune, type_name string) {
	// %c might be out-of-range, hence the two cases.
	if presentation_type > 32 && presentation_type < 128 {
		PyErr_Format(ts, PyExc_ValueError,
			"Unknown format code '%c' "+
				"for object of type '%.200s'",
			int(presentation_type),
			type_name)
	} else {
		PyErr_Format(ts, PyExc_ValueError,
			"Unknown format code '\\x%x' "+
				"for object of type '%.200s'",
			uint32(presentation_type),
			type_name)
	}
}

// invalid_thousands_separator_type raises the ValueError of the thousands
// separator specifier (',' or '_') with a presentation type that does not
// take it.
func invalid_thousands_separator_type(ts *ThreadState, specifier byte, presentation_type rune) {
	if presentation_type > 32 && presentation_type < 128 {
		PyErr_Format(ts, PyExc_ValueError,
			"Cannot specify '%c' with '%c'.",
			int(specifier), int(presentation_type))
	} else {
		PyErr_Format(ts, PyExc_ValueError,
			"Cannot specify '%c' with '\\x%x'.",
			int(specifier), uint32(presentation_type))
	}
}

// invalid_comma_and_underscore raises the ValueError of a format
// specifier with both ',' and '_'.
func invalid_comma_and_underscore(ts *ThreadState) {
	PyErr_Format(ts, PyExc_ValueError, "Cannot specify both ',' and '_'.")
}

// get_integer consumes 0 or more decimal digit characters from an input
// string, updates *result with the corresponding positive integer, and
// returns the number of digits consumed.
//
// returns -1 on error.
//
// orochi: Objects/stringlib/unicode_format.h has a get_integer of its
// own, which is get_integer_SubString here.
func get_integer(ts *ThreadState, str *StrObject, ppos *int, end int, result *int) int {
	var accumulator, digitval int
	pos := *ppos
	kind := PyUnicode_KIND(str)
	data := str.data

	numdigits := 0
	for ; pos < end; pos, numdigits = pos+1, numdigits+1 {
		digitval = pyunicode.ToDecimalDigit(PyUnicode_READ(kind, data, pos))
		if digitval < 0 {
			break
		}
		// Detect possible overflow before it happens:
		//
		//    accumulator * 10 + digitval > PY_SSIZE_T_MAX if and only if
		//    accumulator > (PY_SSIZE_T_MAX - digitval) / 10.
		if accumulator > (maxSsize-digitval)/10 {
			PyErr_Format(ts, PyExc_ValueError,
				"Too many decimal digits in format string")
			*ppos = pos
			return -1
		}
		accumulator = accumulator*10 + digitval
	}
	*ppos = pos
	*result = accumulator
	return numdigits
}

/************************************************************************/
/*********** standard format specifier parsing **************************/
/************************************************************************/

// is_alignment_token returns true if this character is a specifier
// alignment token.
func is_alignment_token(c rune) bool {
	switch c {
	case '<', '>', '=', '^':
		return true
	default:
		return false
	}
}

// is_sign_element returns true if this character is a sign element.
func is_sign_element(c rune) bool {
	switch c {
	case ' ', '+', '-':
		return true
	default:
		return false
	}
}

// LocaleType is a locale type code. LT_NO_LOCALE must be zero.
type LocaleType int

// The locale type codes.
const (
	LT_NO_LOCALE         LocaleType = 0
	LT_DEFAULT_LOCALE    LocaleType = ','
	LT_UNDERSCORE_LOCALE LocaleType = '_'
	LT_UNDER_FOUR_LOCALE LocaleType = '_' + 1
	LT_CURRENT_LOCALE    LocaleType = '_' + 2
)

// InternalFormatSpec is a parsed standard format specifier. orochi: C's
// field type is typ here (type is a Go keyword); alternate and no_neg_0,
// C ints used as flags, are bools.
type InternalFormatSpec struct {
	fill_char                rune
	align                    rune
	alternate                bool
	no_neg_0                 bool
	sign                     rune
	width                    int
	thousands_separators     LocaleType
	precision                int
	frac_thousands_separator LocaleType
	typ                      rune
}

// parse_internal_render_format_spec parses format_spec[start:end], the
// format specifier given for obj, into format.
//
// ptr points to the start of the format_spec, end points just past its
// end. fills in format with the parsed information. returns 1 on success,
// 0 on failure. if failure, sets the exception
func parse_internal_render_format_spec(ts *ThreadState, obj Value,
	format_spec Value,
	start, end int,
	format *InternalFormatSpec,
	default_type rune,
	default_align rune) int {
	pos := start
	spec := asStr(format_spec)
	kind := PyUnicode_KIND(spec)
	data := spec.data
	// end-pos is used throughout this code to specify the length of the
	// input string
	READ_spec := func(index int) rune { return PyUnicode_READ(kind, data, index) }

	var consumed int
	align_specified := false
	fill_char_specified := false

	format.fill_char = ' '
	format.align = default_align
	format.alternate = false
	format.no_neg_0 = false
	format.sign = 0
	format.width = -1
	format.thousands_separators = LT_NO_LOCALE
	format.frac_thousands_separator = LT_NO_LOCALE
	format.precision = -1
	format.typ = default_type

	// If the second char is an alignment token, then parse the fill char
	if end-pos >= 2 && is_alignment_token(READ_spec(pos+1)) {
		format.align = READ_spec(pos + 1)
		format.fill_char = READ_spec(pos)
		fill_char_specified = true
		align_specified = true
		pos += 2
	} else if end-pos >= 1 && is_alignment_token(READ_spec(pos)) {
		format.align = READ_spec(pos)
		align_specified = true
		pos++
	}

	// Parse the various sign options
	if end-pos >= 1 && is_sign_element(READ_spec(pos)) {
		format.sign = READ_spec(pos)
		pos++
	}

	// If the next character is z, request coercion of negative 0. Applies
	// only to floats.
	if end-pos >= 1 && READ_spec(pos) == 'z' {
		format.no_neg_0 = true
		pos++
	}

	// If the next character is #, we're in alternate mode. This only
	// applies to integers.
	if end-pos >= 1 && READ_spec(pos) == '#' {
		format.alternate = true
		pos++
	}

	// The special case for 0-padding (backwards compat)
	if !fill_char_specified && end-pos >= 1 && READ_spec(pos) == '0' {
		format.fill_char = '0'
		if !align_specified && default_align == '>' {
			format.align = '='
		}
		pos++
	}

	consumed = get_integer(ts, spec, &pos, end, &format.width)
	if consumed == -1 {
		// Overflow error. Exception already set.
		return 0
	}

	// If consumed is 0, we didn't consume any characters for the width.
	// In that case, reset the width to -1, because get_integer() will have
	// set it to zero. -1 is how we record that the width wasn't specified.
	if consumed == 0 {
		format.width = -1
	}

	// Comma signifies add thousands separators
	if end-pos != 0 && READ_spec(pos) == ',' {
		format.thousands_separators = LT_DEFAULT_LOCALE
		pos++
	}
	// Underscore signifies add thousands separators
	if end-pos != 0 && READ_spec(pos) == '_' {
		if format.thousands_separators != LT_NO_LOCALE {
			invalid_comma_and_underscore(ts)
			return 0
		}
		format.thousands_separators = LT_UNDERSCORE_LOCALE
		pos++
	}
	if end-pos != 0 && READ_spec(pos) == ',' {
		if format.thousands_separators == LT_UNDERSCORE_LOCALE {
			invalid_comma_and_underscore(ts)
			return 0
		}
	}

	// Parse field precision
	if end-pos != 0 && READ_spec(pos) == '.' {
		pos++

		consumed = get_integer(ts, spec, &pos, end, &format.precision)
		if consumed == -1 {
			// Overflow error. Exception already set.
			return 0
		}

		if end-pos != 0 && READ_spec(pos) == ',' {
			if consumed == 0 {
				format.precision = -1
			}
			format.frac_thousands_separator = LT_DEFAULT_LOCALE
			pos++
			consumed++
		}
		if end-pos != 0 && READ_spec(pos) == '_' {
			if format.frac_thousands_separator != LT_NO_LOCALE {
				invalid_comma_and_underscore(ts)
				return 0
			}
			if consumed == 0 {
				format.precision = -1
			}
			format.frac_thousands_separator = LT_UNDERSCORE_LOCALE
			pos++
			consumed++
		}
		if end-pos != 0 && READ_spec(pos) == ',' {
			if format.frac_thousands_separator == LT_UNDERSCORE_LOCALE {
				invalid_comma_and_underscore(ts)
				return 0
			}
		}

		// Not having a precision or underscore/comma after a dot is an
		// error.
		if consumed == 0 {
			PyErr_Format(ts, PyExc_ValueError,
				"Format specifier missing precision")
			return 0
		}

	}

	// Finally, parse the type field.

	if end-pos > 1 {
		// More than one char remains, so this is an invalid format
		// specifier.
		// Create a temporary object that contains the format spec we're
		// operating on. It's format_spec[start:end] (in Python syntax).
		// orochi: PyUnicode_Substring makes the str that C's
		// PyUnicode_FromKindAndData makes of those code points.
		actual_format_spec := PyUnicode_Substring(spec, start, end)
		PyErr_Format(ts, PyExc_ValueError,
			"Invalid format specifier '%U' for object of type '%.200s'",
			actual_format_spec, Py_TYPE(obj).TpName)
		return 0
	}

	if end-pos == 1 {
		format.typ = READ_spec(pos)
		pos++
	}

	// Do as much validating as we can, just by looking at the format
	// specifier. Do not take into account what type of formatting we're
	// doing (int, float, string).

	if format.thousands_separators != LT_NO_LOCALE {
		switch format.typ {
		case 'd', 'e', 'f', 'g', 'E', 'G', '%', 'F', 0:
			// These are allowed. See PEP 378.
		case 'b', 'o', 'x', 'X':
			// Underscores are allowed in bin/oct/hex. See PEP 515.
			if format.thousands_separators == LT_UNDERSCORE_LOCALE {
				// Every four digits, not every three, in bin/oct/hex.
				format.thousands_separators = LT_UNDER_FOUR_LOCALE
				break
			}
			fallthrough
		default:
			invalid_thousands_separator_type(ts, byte(format.thousands_separators), format.typ)
			return 0
		}
	}

	if format.typ == 'n' && format.frac_thousands_separator != LT_NO_LOCALE {
		invalid_thousands_separator_type(ts, byte(format.frac_thousands_separator), format.typ)
		return 0
	}

	return 1
}

// calc_padding calculates the padding needed.
func calc_padding(nchars, width int, align rune,
	n_lpadding, n_rpadding, n_total *int) {
	if width >= 0 {
		if nchars > width {
			*n_total = nchars
		} else {
			*n_total = width
		}
	} else {
		// not specified, use all of the chars and no more
		*n_total = nchars
	}

	// Figure out how much leading space we need, based on the aligning
	if align == '>' {
		*n_lpadding = *n_total - nchars
	} else if align == '^' {
		*n_lpadding = (*n_total - nchars) / 2
	} else if align == '<' || align == '=' {
		*n_lpadding = 0
	} else {
		// We should never have an unspecified alignment.
		panic("orochi: unreachable: unspecified alignment")
	}

	*n_rpadding = *n_total - nchars - *n_lpadding
}

// fill_padding does the padding, and returns a pointer to where the
// caller-supplied content goes (it moves writer.pos there and returns 0).
func fill_padding(writer *PyUnicodeWriter,
	nchars int,
	fill_char rune, n_lpadding int,
	n_rpadding int) int {
	var pos int

	// Pad on left.
	if n_lpadding != 0 {
		pos = writer.pos
		_PyUnicode_FastFill(writer.buffer, pos, n_lpadding, fill_char)
	}

	// Pad on right.
	if n_rpadding != 0 {
		pos = writer.pos + nchars + n_lpadding
		_PyUnicode_FastFill(writer.buffer, pos, n_rpadding, fill_char)
	}

	// Pointer to the user content.
	writer.pos += n_lpadding
	return 0
}

/************************************************************************/
/*********** common routines for numeric formatting *********************/
/************************************************************************/

// LocaleInfo is the locale info needed for formatting integers and the
// part of floats before and including the decimal. Note that locales only
// support 8-bit chars, not unicode. orochi: grouping is C's
// NUL-terminated grouping string without its NUL (GroupGenerator_next
// reads 0 past its end); grouping_buffer, which held a copy of
// localeconv()'s, has nothing to hold.
type LocaleInfo struct {
	decimal_point      *StrObject
	thousands_sep      *StrObject
	frac_thousands_sep *StrObject
	grouping           string
}

// NumberFieldWidths describes the layout for an integer, see the comment
// in calc_number_widths() for details.
type NumberFieldWidths struct {
	n_lpadding            int
	n_prefix              int
	n_spadding            int
	n_rpadding            int
	sign                  rune
	n_sign                int // number of digits needed for sign (0/1)
	n_grouped_digits      int // Space taken up by the digits, including any grouping chars.
	n_decimal             int // 0 if only an integer
	n_remainder           int // Digits in decimal and/or exponent part, excluding the decimal itself, if present.
	n_frac                int
	n_grouped_frac_digits int

	// These 2 are not the widths of fields, but are needed by
	// STRINGLIB_GROUPING.
	n_digits    int // The number of digits before a decimal or exponent.
	n_min_width int // The min_width we used when we computed the n_grouped_digits width.
}

// parse_number: given a number of the form:
//
//	digits[remainder]
//
// where ptr points to the start and end points to the end, find where the
// integer part ends. This could be a decimal, an exponent, both, or
// neither. If a decimal point is present, set *has_decimal and increment
// remainder beyond it. Results are undefined (but shouldn't crash) for
// improperly formatted strings.
func parse_number(s *StrObject, pos, end int,
	n_remainder, n_frac *int, has_decimal *bool) {
	var frac int
	kind := PyUnicode_KIND(s)
	data := s.data

	// orochi: Py_ISDIGIT takes the low byte of the code point, as C's
	// Py_CHARMASK does.
	for pos < end && Py_ISDIGIT(byte(PyUnicode_READ(kind, data, pos))) {
		pos++
	}
	frac = pos

	// Does remainder start with a decimal point?
	*has_decimal = pos < end && PyUnicode_READ(kind, data, frac) == '.'

	// Skip the decimal point.
	if *has_decimal {
		frac++
		pos++
	}

	for pos < end && Py_ISDIGIT(byte(PyUnicode_READ(kind, data, pos))) {
		pos++
	}

	*n_frac = pos - frac
	*n_remainder = end - pos
}

// calc_number_widths computes the layout of a number in spec and returns
// its total width.
//
// not all fields of format are used. for example, precision is unused.
// should this take discrete params in order to be more clear about what
// it does? or is passing a single format parameter easier and more
// efficient enough to justify a little obfuscation? Return -1 on error.
func calc_number_widths(spec *NumberFieldWidths, n_prefix int,
	sign_char rune, n_start int,
	n_end int, n_remainder int, n_frac int,
	has_decimal bool, locale *LocaleInfo,
	format *InternalFormatSpec, maxchar *rune) int {
	var n_non_digit_non_padding int
	var n_padding int

	has_decimal_int := 0
	if has_decimal {
		has_decimal_int = 1
	}
	spec.n_digits = n_end - n_start - n_frac - n_remainder - has_decimal_int
	spec.n_lpadding = 0
	spec.n_prefix = n_prefix
	if has_decimal {
		spec.n_decimal = PyUnicode_GET_LENGTH(locale.decimal_point)
	} else {
		spec.n_decimal = 0
	}
	spec.n_remainder = n_remainder
	spec.n_frac = n_frac
	spec.n_spadding = 0
	spec.n_rpadding = 0
	spec.sign = 0
	spec.n_sign = 0

	// the output will look like:
	//   |                                                                                         |
	//   | <lpadding> <sign> <prefix> <spadding> <grouped_digits> <decimal> <remainder> <rpadding> |
	//   |                                                                                         |
	//
	// sign is computed from format->sign and the actual sign of the number
	//
	// prefix is given (it's for the '0x' prefix)
	//
	// digits is already known
	//
	// the total width is either given, or computed from the actual digits
	//
	// only one of lpadding, spadding, and rpadding can be non-zero, and
	// it's calculated from the width and other fields

	// compute the various parts we're going to write
	switch format.sign {
	case '+':
		// always put a + or -
		spec.n_sign = 1
		if sign_char == '-' {
			spec.sign = '-'
		} else {
			spec.sign = '+'
		}
	case ' ':
		spec.n_sign = 1
		if sign_char == '-' {
			spec.sign = '-'
		} else {
			spec.sign = ' '
		}
	default:
		// Not specified, or the default (-)
		if sign_char == '-' {
			spec.n_sign = 1
			spec.sign = '-'
		}
	}

	if spec.n_frac == 0 {
		spec.n_grouped_frac_digits = 0
	} else {
		var grouping_maxchar rune
		spec.n_grouped_frac_digits = _PyUnicode_InsertThousandsGrouping(
			nil, 0,
			nil, 0, spec.n_frac,
			spec.n_frac,
			locale.grouping, locale.frac_thousands_sep, &grouping_maxchar, true)
		if spec.n_grouped_frac_digits == -1 {
			return -1
		}
		*maxchar = max(*maxchar, grouping_maxchar)
	}

	// The number of chars used for non-digits and non-padding.
	n_non_digit_non_padding = spec.n_sign + spec.n_prefix + spec.n_decimal +
		+spec.n_frac + spec.n_remainder

	// min_width can go negative, that's okay. format->width == -1 means we
	// don't care.
	if format.fill_char == '0' && format.align == '=' {
		spec.n_min_width = (format.width - n_non_digit_non_padding +
			spec.n_frac - spec.n_grouped_frac_digits)
	} else {
		spec.n_min_width = 0
	}

	if spec.n_digits == 0 {
		// This case only occurs when using 'c' formatting, we need to
		// special case it because the grouping code always wants to have
		// at least one character.
		spec.n_grouped_digits = 0
	} else {
		var grouping_maxchar rune
		spec.n_grouped_digits = _PyUnicode_InsertThousandsGrouping(
			nil, 0,
			nil, 0, spec.n_digits,
			spec.n_min_width,
			locale.grouping, locale.thousands_sep, &grouping_maxchar, false)
		if spec.n_grouped_digits == -1 {
			return -1
		}
		*maxchar = max(*maxchar, grouping_maxchar)
	}

	// Given the desired width and the total of digit and non-digit space
	// we consume, see if we need any padding. format->width can be
	// negative (meaning no padding), but this code still works in that
	// case.
	n_padding = format.width -
		(n_non_digit_non_padding + spec.n_grouped_digits +
			spec.n_grouped_frac_digits - spec.n_frac)
	if n_padding > 0 {
		// Some padding is needed. Determine if it's left, space, or right.
		switch format.align {
		case '<':
			spec.n_rpadding = n_padding
		case '^':
			spec.n_lpadding = n_padding / 2
			spec.n_rpadding = n_padding - spec.n_lpadding
		case '=':
			spec.n_spadding = n_padding
		case '>':
			spec.n_lpadding = n_padding
		default:
			// Shouldn't get here
			panic("orochi: unreachable: unknown alignment")
		}
	}

	if spec.n_lpadding != 0 || spec.n_spadding != 0 || spec.n_rpadding != 0 {
		*maxchar = max(*maxchar, format.fill_char)
	}

	if spec.n_decimal != 0 {
		*maxchar = max(*maxchar, PyUnicode_MAX_CHAR_VALUE(locale.decimal_point))
	}

	return spec.n_lpadding + spec.n_sign + spec.n_prefix +
		spec.n_spadding + spec.n_grouped_digits + spec.n_decimal +
		spec.n_grouped_frac_digits + spec.n_remainder + spec.n_rpadding
}

// fill_number fills in the digit parts of a number's string
// representation, as determined in calc_number_widths(). Return -1 on
// error, or 0 on success.
func fill_number(ts *ThreadState, writer *PyUnicodeWriter, spec *NumberFieldWidths,
	digits *StrObject, d_start int,
	prefix *StrObject, p_start int,
	fill_char rune,
	locale *LocaleInfo, toupper bool) int {
	// Used to keep track of digits, decimal, and remainder.
	d_pos := d_start
	kind := writer.kind
	data := writer.data
	// orochi: C reads the code points back from writer->data, which
	// writer.buffer's data shares.
	read := func(index int) rune { return PyUnicode_READ(kind, writer.buffer.data, index) }
	var r int

	if spec.n_lpadding != 0 {
		_PyUnicode_FastFill(writer.buffer,
			writer.pos, spec.n_lpadding, fill_char)
		writer.pos += spec.n_lpadding
	}
	if spec.n_sign == 1 {
		PyUnicode_WRITE(kind, data, writer.pos, spec.sign)
		writer.pos++
	}
	if spec.n_prefix != 0 {
		_PyUnicode_FastCopyCharacters(writer.buffer, writer.pos,
			prefix, p_start,
			spec.n_prefix)
		if toupper {
			for t := 0; t < spec.n_prefix; t++ {
				c := read(writer.pos + t)
				c = rune(Py_TOUPPER(byte(c))) // Py_TOUPPER takes Py_CHARMASK(c)
				PyUnicode_WRITE(kind, data, writer.pos+t, c)
			}
		}
		writer.pos += spec.n_prefix
	}
	if spec.n_spadding != 0 {
		_PyUnicode_FastFill(writer.buffer,
			writer.pos, spec.n_spadding, fill_char)
		writer.pos += spec.n_spadding
	}

	// Only for type 'c' special case, it has no digits.
	if spec.n_digits != 0 {
		// Fill the digits with InsertThousandsGrouping.
		r = _PyUnicode_InsertThousandsGrouping(
			writer, spec.n_grouped_digits,
			digits, d_pos, spec.n_digits,
			spec.n_min_width,
			locale.grouping, locale.thousands_sep, nil, false)
		if r == -1 {
			return -1
		}
		d_pos += spec.n_digits
	}
	if toupper {
		for t := 0; t < spec.n_grouped_digits; t++ {
			c := read(writer.pos + t)
			c = rune(Py_TOUPPER(byte(c))) // Py_TOUPPER takes Py_CHARMASK(c)
			if c > 127 {
				PyErr_SetString(ts, PyExc_SystemError, "non-ascii grouped digit")
				return -1
			}
			PyUnicode_WRITE(kind, data, writer.pos+t, c)
		}
	}
	writer.pos += spec.n_grouped_digits

	if spec.n_decimal != 0 {
		_PyUnicode_FastCopyCharacters(
			writer.buffer, writer.pos,
			locale.decimal_point, 0, spec.n_decimal)
		writer.pos += spec.n_decimal
		d_pos += 1
	}

	if spec.n_frac != 0 {
		r = _PyUnicode_InsertThousandsGrouping(
			writer, spec.n_grouped_frac_digits,
			digits, d_pos, spec.n_frac, spec.n_frac,
			locale.grouping, locale.frac_thousands_sep, nil, true)
		if r == -1 {
			return -1
		}
		d_pos += spec.n_frac
		writer.pos += spec.n_grouped_frac_digits
	}

	if spec.n_remainder != 0 {
		_PyUnicode_FastCopyCharacters(
			writer.buffer, writer.pos,
			digits, d_pos, spec.n_remainder)
		writer.pos += spec.n_remainder
		// d_pos += spec->n_remainder;
	}

	if spec.n_rpadding != 0 {
		_PyUnicode_FastFill(writer.buffer,
			writer.pos, spec.n_rpadding,
			fill_char)
		writer.pos += spec.n_rpadding
	}
	return 0
}

// CHAR_MAX is the largest C char (signed on the platforms orochi runs
// CPython's code for).
const CHAR_MAX = 127

// no_grouping is the grouping string that stops the GroupGenerator at
// once.
const no_grouping = string(rune(CHAR_MAX))

// get_locale_info finds the decimal point character(s?), thousands
// separator(s?), and grouping description, either for the current locale
// if type is LT_CURRENT_LOCALE, a hard-coded locale if LT_DEFAULT_LOCALE
// or LT_UNDERSCORE_LOCALE/LT_UNDER_FOUR_LOCALE, or none if LT_NO_LOCALE.
func get_locale_info(ts *ThreadState, typ LocaleType, frac_type LocaleType,
	locale_info *LocaleInfo) int {
	switch typ {
	case LT_CURRENT_LOCALE:
		// orochi: lc is nil in the C locale, whose decimal_point is ".",
		// and whose thousands_sep and grouping are "".
		lc := libc_localeconv_numeric(ts)
		if lc == nil {
			locale_info.decimal_point = unicode_char(ts, '.')
			locale_info.thousands_sep = unicode_empty
			locale_info.grouping = ""
			break
		}
		var decimal_point, thousands_sep Value
		if _Py_GetLocaleconvNumeric(ts, lc, &decimal_point, &thousands_sep) < 0 {
			return -1
		}
		locale_info.decimal_point = asStr(decimal_point)
		locale_info.thousands_sep = asStr(thousands_sep)
		/* localeconv() grouping can become a dangling pointer or point
		   to a different string if another thread calls localeconv() during
		   the string formatting. Copy the string to avoid this risk. */
		locale_info.grouping = lc.grouping
	case LT_DEFAULT_LOCALE, LT_UNDERSCORE_LOCALE, LT_UNDER_FOUR_LOCALE:
		decimal_point := PyUnicode_FromOrdinal(ts, '.')
		sep := rune('_')
		if typ == LT_DEFAULT_LOCALE {
			sep = ','
		}
		thousands_sep := PyUnicode_FromOrdinal(ts, sep)
		if decimal_point.IsNULL() || thousands_sep.IsNULL() {
			return -1
		}
		locale_info.decimal_point = asStr(decimal_point)
		locale_info.thousands_sep = asStr(thousands_sep)
		if typ != LT_UNDER_FOUR_LOCALE {
			locale_info.grouping = "\x03" // Group every 3 characters. The (implicit) trailing 0 means repeat infinitely.
		} else {
			locale_info.grouping = "\x04" // Bin/oct/hex group every four.
		}
	case LT_NO_LOCALE:
		decimal_point := PyUnicode_FromOrdinal(ts, '.')
		if decimal_point.IsNULL() {
			return -1
		}
		locale_info.decimal_point = asStr(decimal_point)
		locale_info.thousands_sep = unicode_empty
		locale_info.grouping = no_grouping
	}
	if frac_type != LT_NO_LOCALE {
		sep := rune('_')
		if frac_type == LT_DEFAULT_LOCALE {
			sep = ','
		}
		frac_thousands_sep := PyUnicode_FromOrdinal(ts, sep)
		if frac_thousands_sep.IsNULL() {
			return -1
		}
		locale_info.frac_thousands_sep = asStr(frac_thousands_sep)
		if locale_info.grouping == no_grouping {
			locale_info.grouping = "\x03"
		}
	} else {
		locale_info.frac_thousands_sep = unicode_empty
	}
	return 0
}

// orochi: free_locale_info, which releases the references and the
// grouping copy, has nothing to do.

/************************************************************************/
/*********** string formatting ******************************************/
/************************************************************************/

// format_string_internal formats the str value as format says.
func format_string_internal(ts *ThreadState, value Value, format *InternalFormatSpec,
	writer *PyUnicodeWriter) int {
	var lpad, rpad, total int
	var length int
	result := -1
	var maxchar rune
	str := asStr(value)

	length = PyUnicode_GET_LENGTH(str)

	// sign is not allowed on strings
	if format.sign != 0 {
		if format.sign == ' ' {
			PyErr_SetString(ts, PyExc_ValueError,
				"Space not allowed in string format specifier")
		} else {
			PyErr_SetString(ts, PyExc_ValueError,
				"Sign not allowed in string format specifier")
		}
		goto done
	}

	// negative 0 coercion is not allowed on strings
	if format.no_neg_0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"Negative zero coercion (z) not allowed in string format "+
				"specifier")
		goto done
	}

	// alternate is not allowed on strings
	if format.alternate {
		PyErr_SetString(ts, PyExc_ValueError,
			"Alternate form (#) not allowed in string format "+
				"specifier")
		goto done
	}

	// '=' alignment not allowed on strings
	if format.align == '=' {
		PyErr_SetString(ts, PyExc_ValueError,
			"'=' alignment not allowed "+
				"in string format specifier")
		goto done
	}

	if (format.width == -1 || format.width <= length) &&
		(format.precision == -1 || format.precision >= length) {
		// Fast path
		return _PyUnicodeWriter_WriteStr(ts, writer, str)
	}

	// if precision is specified, output no more that format.precision
	// characters
	if format.precision >= 0 && length >= format.precision {
		length = format.precision
	}

	calc_padding(length, format.width, format.align, &lpad, &rpad, &total)

	maxchar = writer.maxchar
	if lpad != 0 || rpad != 0 {
		maxchar = max(maxchar, format.fill_char)
	}
	if PyUnicode_MAX_CHAR_VALUE(str) > maxchar {
		valmaxchar := _PyUnicode_FindMaxChar(str, 0, length)
		maxchar = max(maxchar, valmaxchar)
	}

	// allocate the resulting string
	if _PyUnicodeWriter_Prepare(ts, writer, total, maxchar) == -1 {
		goto done
	}

	// Write into that space. First the padding.
	result = fill_padding(writer, length, format.fill_char, lpad, rpad)
	if result == -1 {
		goto done
	}

	// Then the source string.
	if length != 0 {
		_PyUnicode_FastCopyCharacters(writer.buffer, writer.pos,
			str, 0, length)
	}
	writer.pos += (length + rpad)
	result = 0

done:
	return result
}

/************************************************************************/
/*********** long formatting ********************************************/
/************************************************************************/

// format_long_internal formats the int value as format says.
func format_long_internal(ts *ThreadState, value Value, format *InternalFormatSpec,
	writer *PyUnicodeWriter) int {
	result := -1
	maxchar := rune(127)
	var tmp *StrObject
	var inumeric_chars int
	var sign_char rune
	var n_digits int // count of digits need from the computed string
	n_remainder := 0 // Used only for 'c' formatting, which produces non-digits
	n_prefix := 0    // Count of prefix chars, (e.g., '0x')
	var n_total int
	prefix := 0
	var spec NumberFieldWidths
	var x int64

	// Locale settings, either from the actual locale or from a hard-code
	// pseudo-locale
	var locale LocaleInfo

	var localeType LocaleType

	// no precision allowed on integers
	if format.precision != -1 {
		PyErr_SetString(ts, PyExc_ValueError,
			"Precision not allowed in integer format specifier")
		goto done
	}
	// no negative zero coercion on integers
	if format.no_neg_0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"Negative zero coercion (z) not allowed in integer"+
				" format specifier")
		goto done
	}

	// special case for character formatting
	if format.typ == 'c' {
		// error to specify a sign
		if format.sign != 0 {
			PyErr_SetString(ts, PyExc_ValueError,
				"Sign not allowed with integer"+
					" format specifier 'c'")
			goto done
		}
		// error to request alternate format
		if format.alternate {
			PyErr_SetString(ts, PyExc_ValueError,
				"Alternate form (#) not allowed with integer"+
					" format specifier 'c'")
			goto done
		}

		// taken from unicodeobject.c formatchar()
		// Integer input truncated to a character
		x = PyLong_AsLong(ts, value)
		if x == -1 && PyErr_Occurred(ts) != nil {
			goto done
		}
		if x < 0 || x > 0x10ffff {
			PyErr_SetString(ts, PyExc_OverflowError,
				"%c arg not in range(0x110000)")
			goto done
		}
		tmp = asStr(PyUnicode_FromOrdinal(ts, rune(x)))
		if tmp == nil {
			goto done
		}
		inumeric_chars = 0
		n_digits = 1
		maxchar = max(maxchar, rune(x))

		// As a sort-of hack, we tell calc_number_widths that we only have
		// "remainder" characters. calc_number_widths thinks these are
		// characters that don't get formatted, only copied into the
		// output string. We do this for 'c' formatting, because the
		// characters are likely to be non-digits.
		n_remainder = 1
	} else {
		var base int
		leading_chars_to_skip := 0 // Number of characters added by PyNumber_ToBase that we want to skip over.

		// Compute the base and how many characters will be added by
		// PyNumber_ToBase
		switch format.typ {
		case 'b':
			base = 2
			leading_chars_to_skip = 2 // 0b
		case 'o':
			base = 8
			leading_chars_to_skip = 2 // 0o
		case 'x', 'X':
			base = 16
			leading_chars_to_skip = 2 // 0x
		default: // shouldn't be needed, but stops a compiler warning
			base = 10
		}

		if format.sign != '+' && format.sign != ' ' &&
			format.width == -1 &&
			format.typ != 'X' && format.typ != 'n' &&
			format.thousands_separators == LT_NO_LOCALE &&
			PyLong_CheckExact(value) {
			// Fast path
			return _PyLong_FormatWriter(ts, writer, value, base, format.alternate)
		}

		// The number of prefix chars is the same as the leading chars to
		// skip
		if format.alternate {
			n_prefix = leading_chars_to_skip
		}

		// Do the hard part, converting to a string in a given base
		t := _PyLong_Format(ts, value, base)
		if t.IsNULL() {
			goto done
		}
		tmp = asStr(t)

		inumeric_chars = 0
		n_digits = PyUnicode_GET_LENGTH(tmp)

		prefix = inumeric_chars

		// Is a sign character present in the output? If so, remember it
		// and skip it
		if PyUnicode_READ_CHAR(tmp, inumeric_chars) == '-' {
			sign_char = '-'
			prefix++
			leading_chars_to_skip++
		}

		// Skip over the leading chars (0x, 0b, etc.)
		n_digits -= leading_chars_to_skip
		inumeric_chars += leading_chars_to_skip
	}

	// Determine the grouping, separator, and decimal point, if any.
	if format.typ == 'n' {
		localeType = LT_CURRENT_LOCALE
	} else {
		localeType = format.thousands_separators
	}
	if get_locale_info(ts, localeType, LT_NO_LOCALE,
		&locale) == -1 {
		goto done
	}

	// Calculate how much memory we'll need.
	n_total = calc_number_widths(&spec, n_prefix, sign_char, inumeric_chars,
		inumeric_chars+n_digits, n_remainder, 0, false,
		&locale, format, &maxchar)
	if n_total == -1 {
		goto done
	}

	// Allocate the memory.
	if _PyUnicodeWriter_Prepare(ts, writer, n_total, maxchar) == -1 {
		goto done
	}

	// Populate the memory.
	result = fill_number(ts, writer, &spec,
		tmp, inumeric_chars,
		tmp, prefix, format.fill_char,
		&locale, format.typ == 'X')

done:
	return result
}

/************************************************************************/
/*********** float formatting *******************************************/
/************************************************************************/

// format_float_internal formats the float value as format says.
//
// much of this is taken from unicodeobject.c
func format_float_internal(ts *ThreadState, value Value,
	format *InternalFormatSpec,
	writer *PyUnicodeWriter) int {
	var buf string // buffer returned from PyOS_double_to_string
	var n_digits int
	var n_remainder int
	var n_frac int
	var n_total int
	var has_decimal bool
	var val float64
	var precision int
	default_precision := 6
	typ := format.typ
	add_pct := false
	var index int
	var spec NumberFieldWidths
	flags := 0
	result := -1
	maxchar := rune(127)
	var sign_char rune
	var float_type int // Used to see if we have a nan, inf, or regular float.
	var unicode_tmp *StrObject
	var ok bool
	var localeType LocaleType

	// Locale settings, either from the actual locale or from a hard-code
	// pseudo-locale
	var locale LocaleInfo

	if format.precision > math.MaxInt32 {
		PyErr_SetString(ts, PyExc_ValueError, "precision too big")
		goto done
	}
	precision = format.precision

	if format.alternate {
		flags |= Py_DTSF_ALT
	}
	if format.no_neg_0 {
		flags |= Py_DTSF_NO_NEG_0
	}

	if typ == 0 {
		// Omitted type specifier. Behaves in the same way as repr(x) and
		// str(x) if no precision is given, else like 'g', but with at
		// least one digit after the decimal point.
		flags |= Py_DTSF_ADD_DOT_0
		typ = 'r'
		default_precision = 0
	}

	if typ == 'n' {
		// 'n' is the same as 'g', except for the locale used to format the
		// result. We take care of that later.
		typ = 'g'
	}

	val = PyFloat_AsDouble(ts, value)
	if val == -1.0 && PyErr_Occurred(ts) != nil {
		goto done
	}

	if typ == '%' {
		typ = 'f'
		val *= 100
		add_pct = true
	}

	if precision < 0 {
		precision = default_precision
	} else if typ == 'r' {
		typ = 'g'
	}

	// Cast "type", because if we're in unicode we need to pass an 8-bit
	// char. This is safe, because we've restricted what "type" can be.
	buf, ok = PyOS_double_to_string(ts, val, byte(typ), precision, flags,
		&float_type)
	if !ok {
		goto done
	}
	n_digits = len(buf)

	if add_pct {
		// We know that buf has a trailing zero (since we just called
		// strlen() on it), and we don't use that fact any more. So we can
		// just write over the trailing zero.
		buf += "%"
		n_digits += 1
	}

	if format.sign != '+' && format.sign != ' ' &&
		format.width == -1 &&
		format.typ != 'n' &&
		format.thousands_separators == LT_NO_LOCALE &&
		format.frac_thousands_separator == LT_NO_LOCALE {
		// Fast path
		result = _PyUnicodeWriter_WriteASCIIString(ts, writer, buf)
		return result
	}

	// Since there is no unicode version of PyOS_double_to_string, just
	// use the 8 bit version and then convert to unicode.
	unicode_tmp = _PyUnicode_FromASCII(buf)

	// Is a sign character present in the output? If so, remember it and
	// skip it
	index = 0
	if PyUnicode_READ_CHAR(unicode_tmp, index) == '-' {
		sign_char = '-'
		index++
		n_digits--
	}

	// Determine if we have any "remainder" (after the digits, might
	// include decimal or exponent or both (or neither))
	parse_number(unicode_tmp, index, index+n_digits,
		&n_remainder, &n_frac, &has_decimal)

	// Determine the grouping, separator, and decimal point, if any.
	if format.typ == 'n' {
		localeType = LT_CURRENT_LOCALE
	} else {
		localeType = format.thousands_separators
	}
	if get_locale_info(ts, localeType,
		format.frac_thousands_separator,
		&locale) == -1 {
		goto done
	}

	// Calculate how much memory we'll need.
	n_total = calc_number_widths(&spec, 0, sign_char, index,
		index+n_digits, n_remainder, n_frac,
		has_decimal, &locale, format, &maxchar)
	if n_total == -1 {
		goto done
	}

	// Allocate the memory.
	if _PyUnicodeWriter_Prepare(ts, writer, n_total, maxchar) == -1 {
		goto done
	}

	// Populate the memory.
	result = fill_number(ts, writer, &spec,
		unicode_tmp, index,
		nil, 0, format.fill_char,
		&locale, false)

done:
	return result
}

/************************************************************************/
/*********** complex formatting *****************************************/
/************************************************************************/

// format_complex_internal formats the complex value as format says.
func format_complex_internal(ts *ThreadState, value Value,
	format *InternalFormatSpec,
	writer *PyUnicodeWriter) int {
	var re float64
	var im float64
	var re_buf string // buffer returned from PyOS_double_to_string
	var im_buf string // buffer returned from PyOS_double_to_string

	tmp_format := *format
	var n_re_digits int
	var n_im_digits int
	var n_re_remainder int
	var n_im_remainder int
	var n_re_frac int
	var n_im_frac int
	var n_re_total int
	var n_im_total int
	var re_has_decimal bool
	var im_has_decimal bool
	var precision int
	default_precision := 6
	typ := format.typ
	var i_re int
	var i_im int
	var re_spec NumberFieldWidths
	var im_spec NumberFieldWidths
	flags := 0
	result := -1
	maxchar := rune(127)
	var rkind int
	var rdata []byte
	var re_sign_char rune
	var im_sign_char rune
	var re_float_type int // Used to see if we have a nan, inf, or regular float.
	var im_float_type int
	add_parens := 0
	skip_re := false
	var lpad int
	var rpad int
	var total int
	var re_unicode_tmp *StrObject
	var im_unicode_tmp *StrObject
	var ok bool
	var localeType LocaleType

	// Locale settings, either from the actual locale or from a hard-code
	// pseudo-locale
	var locale LocaleInfo

	if format.precision > math.MaxInt32 {
		PyErr_SetString(ts, PyExc_ValueError, "precision too big")
		goto done
	}
	precision = format.precision

	// Zero padding is not allowed.
	if format.fill_char == '0' {
		PyErr_SetString(ts, PyExc_ValueError,
			"Zero padding is not allowed in complex format "+
				"specifier")
		goto done
	}

	// Neither is '=' alignment .
	if format.align == '=' {
		PyErr_SetString(ts, PyExc_ValueError,
			"'=' alignment flag is not allowed in complex format "+
				"specifier")
		goto done
	}

	re = PyComplex_RealAsDouble(ts, value)
	if re == -1.0 && PyErr_Occurred(ts) != nil {
		goto done
	}
	im = PyComplex_ImagAsDouble(ts, value)
	if im == -1.0 && PyErr_Occurred(ts) != nil {
		goto done
	}

	if format.alternate {
		flags |= Py_DTSF_ALT
	}
	if format.no_neg_0 {
		flags |= Py_DTSF_NO_NEG_0
	}

	if typ == 0 {
		// Omitted type specifier. Should be like str(self).
		typ = 'r'
		default_precision = 0
		if re == 0.0 && math.Copysign(1.0, re) == 1.0 {
			skip_re = true
		} else {
			add_parens = 1
		}
	}

	if typ == 'n' {
		// 'n' is the same as 'g', except for the locale used to format the
		// result. We take care of that later.
		typ = 'g'
	}

	if precision < 0 {
		precision = default_precision
	} else if typ == 'r' {
		typ = 'g'
	}

	// Cast "type", because if we're in unicode we need to pass an 8-bit
	// char. This is safe, because we've restricted what "type" can be.
	re_buf, ok = PyOS_double_to_string(ts, re, byte(typ), precision, flags,
		&re_float_type)
	if !ok {
		goto done
	}
	im_buf, ok = PyOS_double_to_string(ts, im, byte(typ), precision, flags,
		&im_float_type)
	if !ok {
		goto done
	}

	n_re_digits = len(re_buf)
	n_im_digits = len(im_buf)

	// Since there is no unicode version of PyOS_double_to_string, just
	// use the 8 bit version and then convert to unicode.
	re_unicode_tmp = _PyUnicode_FromASCII(re_buf)
	i_re = 0

	im_unicode_tmp = _PyUnicode_FromASCII(im_buf)
	i_im = 0

	// Is a sign character present in the output? If so, remember it and
	// skip it
	if PyUnicode_READ_CHAR(re_unicode_tmp, i_re) == '-' {
		re_sign_char = '-'
		i_re++
		n_re_digits--
	}
	if PyUnicode_READ_CHAR(im_unicode_tmp, i_im) == '-' {
		im_sign_char = '-'
		i_im++
		n_im_digits--
	}

	// Determine if we have any "remainder" (after the digits, might
	// include decimal or exponent or both (or neither))
	parse_number(re_unicode_tmp, i_re, i_re+n_re_digits,
		&n_re_remainder, &n_re_frac, &re_has_decimal)
	parse_number(im_unicode_tmp, i_im, i_im+n_im_digits,
		&n_im_remainder, &n_im_frac, &im_has_decimal)

	// Determine the grouping, separator, and decimal point, if any.
	if format.typ == 'n' {
		localeType = LT_CURRENT_LOCALE
	} else {
		localeType = format.thousands_separators
	}
	if get_locale_info(ts, localeType,
		format.frac_thousands_separator,
		&locale) == -1 {
		goto done
	}

	// Turn off any padding. We'll do it later after we've composed the
	// numbers without padding.
	tmp_format.fill_char = 0
	tmp_format.align = '<'
	tmp_format.width = -1

	// Calculate how much memory we'll need.
	n_re_total = calc_number_widths(&re_spec, 0, re_sign_char,
		i_re, i_re+n_re_digits, n_re_remainder,
		n_re_frac, re_has_decimal, &locale,
		&tmp_format, &maxchar)
	if n_re_total == -1 {
		goto done
	}

	// Same formatting, but always include a sign, unless the real part is
	// going to be omitted, in which case we use whatever sign convention
	// was requested by the original format.
	if !skip_re {
		tmp_format.sign = '+'
	}
	n_im_total = calc_number_widths(&im_spec, 0, im_sign_char,
		i_im, i_im+n_im_digits, n_im_remainder,
		n_im_frac, im_has_decimal, &locale,
		&tmp_format, &maxchar)
	if n_im_total == -1 {
		goto done
	}

	if skip_re {
		n_re_total = 0
	}

	// Add 1 for the 'j', and optionally 2 for parens.
	calc_padding(n_re_total+n_im_total+1+add_parens*2,
		format.width, format.align, &lpad, &rpad, &total)

	if lpad != 0 || rpad != 0 {
		maxchar = max(maxchar, format.fill_char)
	}

	if _PyUnicodeWriter_Prepare(ts, writer, total, maxchar) == -1 {
		goto done
	}
	rkind = writer.kind
	rdata = writer.data

	// Populate the memory. First, the padding.
	result = fill_padding(writer,
		n_re_total+n_im_total+1+add_parens*2,
		format.fill_char, lpad, rpad)
	if result == -1 {
		goto done
	}

	if add_parens != 0 {
		PyUnicode_WRITE(rkind, rdata, writer.pos, '(')
		writer.pos++
	}

	if !skip_re {
		result = fill_number(ts, writer, &re_spec,
			re_unicode_tmp, i_re,
			nil, 0,
			0,
			&locale, false)
		if result == -1 {
			goto done
		}
	}
	result = fill_number(ts, writer, &im_spec,
		im_unicode_tmp, i_im,
		nil, 0,
		0,
		&locale, false)
	if result == -1 {
		goto done
	}
	PyUnicode_WRITE(rkind, rdata, writer.pos, 'j')
	writer.pos++

	if add_parens != 0 {
		PyUnicode_WRITE(rkind, rdata, writer.pos, ')')
		writer.pos++
	}

	writer.pos += rpad

done:
	return result
}

/************************************************************************/
/*********** built in formatters ****************************************/
/************************************************************************/

// format_obj writes str(obj).
func format_obj(ts *ThreadState, obj Value, writer *PyUnicodeWriter) int {
	str := PyObject_Str(ts, obj)
	if str.IsNULL() {
		return -1
	}
	return _PyUnicodeWriter_WriteStr(ts, writer, asStr(str))
}

// _PyUnicode_FormatAdvancedWriter writes the str obj formatted with
// format_spec[start:end].
func _PyUnicode_FormatAdvancedWriter(ts *ThreadState, writer *PyUnicodeWriter,
	obj Value,
	format_spec Value,
	start, end int) int {
	var format InternalFormatSpec

	// check for the special case of zero length format spec, make it
	// equivalent to str(obj)
	if start == end {
		if PyUnicode_CheckExact(obj) {
			return _PyUnicodeWriter_WriteStr(ts, writer, asStr(obj))
		} else {
			return format_obj(ts, obj, writer)
		}
	}

	// parse the format_spec
	if parse_internal_render_format_spec(ts, obj, format_spec, start, end,
		&format, 's', '<') == 0 {
		return -1
	}

	// type conversion?
	switch format.typ {
	case 's':
		// no type conversion needed, already a string. do the formatting
		return format_string_internal(ts, obj, &format, writer)
	default:
		// unknown
		unknown_presentation_type(ts, format.typ, Py_TYPE(obj).TpName)
		return -1
	}
}

// _PyLong_FormatAdvancedWriter writes the int obj formatted with
// format_spec[start:end].
func _PyLong_FormatAdvancedWriter(ts *ThreadState, writer *PyUnicodeWriter,
	obj Value,
	format_spec Value,
	start, end int) int {
	var tmp Value
	var format InternalFormatSpec
	result := -1

	// check for the special case of zero length format spec, make it
	// equivalent to str(obj)
	if start == end {
		if PyLong_CheckExact(obj) {
			return _PyLong_FormatWriter(ts, writer, obj, 10, false)
		} else {
			return format_obj(ts, obj, writer)
		}
	}

	// parse the format_spec
	if parse_internal_render_format_spec(ts, obj, format_spec, start, end,
		&format, 'd', '>') == 0 {
		goto done
	}

	// type conversion?
	switch format.typ {
	case 'b', 'c', 'd', 'o', 'x', 'X', 'n':
		// no type conversion needed, already an int. do the formatting
		result = format_long_internal(ts, obj, &format, writer)

	case 'e', 'E', 'f', 'F', 'g', 'G', '%':
		// convert to float
		tmp = PyNumber_Float(ts, obj)
		if tmp.IsNULL() {
			goto done
		}
		result = format_float_internal(ts, tmp, &format, writer)

	default:
		// unknown
		unknown_presentation_type(ts, format.typ, Py_TYPE(obj).TpName)
		goto done
	}

done:
	return result
}

// _PyFloat_FormatAdvancedWriter writes the float obj formatted with
// format_spec[start:end].
func _PyFloat_FormatAdvancedWriter(ts *ThreadState, writer *PyUnicodeWriter,
	obj Value,
	format_spec Value,
	start, end int) int {
	var format InternalFormatSpec

	// check for the special case of zero length format spec, make it
	// equivalent to str(obj)
	if start == end {
		return format_obj(ts, obj, writer)
	}

	// parse the format_spec
	if parse_internal_render_format_spec(ts, obj, format_spec, start, end,
		&format, 0, '>') == 0 {
		return -1
	}

	// type conversion?
	switch format.typ {
	case 0, // No format code: like 'g', but with at least one decimal.
		'e', 'E', 'f', 'F', 'g', 'G', 'n', '%':
		// no conversion, already a float. do the formatting
		return format_float_internal(ts, obj, &format, writer)

	default:
		// unknown
		unknown_presentation_type(ts, format.typ, Py_TYPE(obj).TpName)
		return -1
	}
}

// _PyComplex_FormatAdvancedWriter writes the complex obj formatted with
// format_spec[start:end].
func _PyComplex_FormatAdvancedWriter(ts *ThreadState, writer *PyUnicodeWriter,
	obj Value,
	format_spec Value,
	start, end int) int {
	var format InternalFormatSpec

	// check for the special case of zero length format spec, make it
	// equivalent to str(obj)
	if start == end {
		return format_obj(ts, obj, writer)
	}

	// parse the format_spec
	if parse_internal_render_format_spec(ts, obj, format_spec, start, end,
		&format, 0, '>') == 0 {
		return -1
	}

	// type conversion?
	switch format.typ {
	case 0, // No format code: like 'g', but with at least one decimal.
		'e', 'E', 'f', 'F', 'g', 'G', 'n':
		// no conversion, already a complex. do the formatting
		return format_complex_internal(ts, obj, &format, writer)

	default:
		// unknown
		unknown_presentation_type(ts, format.typ, Py_TYPE(obj).TpName)
		return -1
	}
}

/************************************************************************/
/*********** thousands grouping (Objects/unicodeobject.c) ***************/
/************************************************************************/

// _PyUnicode_InsertThousandsGrouping() helper functions
// (Objects/stringlib/localeutil.h)

// GroupGenerator returns the widths of the groups of digits a grouping
// string describes.
type GroupGenerator struct {
	grouping string
	previous int8
	i        int // Where we're currently pointing in grouping.
}

// GroupGenerator_init starts self at grouping.
func GroupGenerator_init(self *GroupGenerator, grouping string) {
	self.grouping = grouping
	self.i = 0
	self.previous = 0
}

// GroupGenerator_next returns the next grouping, or 0 to signify end.
func GroupGenerator_next(self *GroupGenerator) int {
	// Note that we don't really do much error checking here. If a grouping
	// string contains just CHAR_MAX, for example, then just terminate the
	// generator. That shouldn't happen, but at least we fail gracefully.
	var c byte
	if self.i < len(self.grouping) {
		c = self.grouping[self.i]
	}
	switch c {
	case 0:
		return int(self.previous)
	case CHAR_MAX:
		// Stop the generator.
		return 0
	default:
		ch := int8(c)
		self.previous = ch
		self.i++
		return int(ch)
	}
}

// InsertThousandsGrouping_fill fills in some digits, leading zeros, and
// thousands separator. All are optional, depending on when we're called.
func InsertThousandsGrouping_fill(writer *PyUnicodeWriter, buffer_pos *int,
	digits *StrObject, digits_pos *int,
	n_chars, n_zeros int,
	thousands_sep *StrObject, thousands_sep_len int,
	maxchar *rune, forward bool) {
	if writer == nil {
		// if maxchar > 127, maxchar is already set
		if *maxchar == 127 && thousands_sep != nil {
			maxchar2 := PyUnicode_MAX_CHAR_VALUE(thousands_sep)
			*maxchar = max(*maxchar, maxchar2)
		}
		return
	}

	if thousands_sep != nil {
		if !forward {
			*buffer_pos -= thousands_sep_len
		}
		// Copy the thousands_sep chars into the buffer.
		_PyUnicode_FastCopyCharacters(writer.buffer, *buffer_pos,
			thousands_sep, 0,
			thousands_sep_len)
		if forward {
			*buffer_pos += thousands_sep_len
		}
	}

	if !forward {
		*buffer_pos -= n_chars
		*digits_pos -= n_chars
	}
	_PyUnicode_FastCopyCharacters(writer.buffer, *buffer_pos,
		digits, *digits_pos,
		n_chars)
	if forward {
		*buffer_pos += n_chars
		*digits_pos += n_chars
	}

	if n_zeros != 0 {
		if !forward {
			*buffer_pos -= n_zeros
		}
		kind := PyUnicode_KIND(writer.buffer)
		data := PyUnicode_DATA(writer.buffer)
		unicode_fill(kind, data, '0', *buffer_pos, n_zeros)
		if forward {
			*buffer_pos += n_zeros
		}
	}
}

// _PyUnicode_InsertThousandsGrouping inserts thousand grouping characters
// (as defined by grouping and thousands_sep) between the digits.
//
// writer: Unicode writer.
// n_buffer: Number of characters in buffer.
// digits: Digits we're reading from. If count is non-NULL, this is unused.
// d_pos: Start of digits string.
// n_digits: The number of digits in the string, in which we want to put
// the grouping chars.
// min_width: The minimum width of the digits in the output string. Output
// will be zero-padded on the left to fill.
// grouping: see definition in localeconv().
// thousands_sep: see definition in localeconv().
//
// There are 2 modes: counting and filling. If writer is NULL, we are in
// counting mode, else filling mode. If counting, the required buffer size
// is returned. If filling, we know the buffer will be large enough, so we
// don't need to pass in the buffer size. Inserts thousand grouping
// characters (as defined by grouping and thousands_sep) into writer.
//
// Return value: -1 on error, number of characters otherwise.
func _PyUnicode_InsertThousandsGrouping(
	writer *PyUnicodeWriter,
	n_buffer int,
	digits *StrObject,
	d_pos int,
	n_digits int,
	min_width int,
	grouping string,
	thousands_sep *StrObject,
	maxchar *rune,
	forward bool) int {
	min_width = max(0, min_width)

	count := 0
	var n_zeros int
	loop_broken := false
	use_separator := false // First time through, don't append the separator. They only go between groups.
	var buffer_pos int
	var digits_pos int
	var length int
	var n_chars int
	remaining := n_digits // Number of chars remaining to be looked at
	// A generator that returns all of the grouping widths, until it
	// returns 0.
	var groupgen GroupGenerator
	GroupGenerator_init(&groupgen, grouping)
	thousands_sep_len := PyUnicode_GET_LENGTH(thousands_sep)

	// if digits are not grouped, thousands separator should be an empty
	// string

	if forward {
		digits_pos = d_pos
	} else {
		digits_pos = d_pos + n_digits
	}
	if writer != nil {
		if forward {
			buffer_pos = writer.pos
		} else {
			buffer_pos = writer.pos + n_buffer
		}
	} else {
		if forward {
			buffer_pos = 0
		} else {
			buffer_pos = n_buffer
		}
	}

	if writer == nil {
		*maxchar = 127
	}

	sep := func() *StrObject {
		if use_separator {
			return thousands_sep
		}
		return nil
	}
	sepLen := func() int {
		if use_separator {
			return thousands_sep_len
		}
		return 0
	}

	for {
		length = GroupGenerator_next(&groupgen)
		if length <= 0 {
			break
		}
		length = min(length, max(max(remaining, min_width), 1))
		n_zeros = max(0, length-remaining)
		n_chars = max(0, min(remaining, length))

		// Use n_zero zero's and n_chars chars

		// Count only, don't do anything.
		count += sepLen() + n_zeros + n_chars

		// Copy into the writer.
		InsertThousandsGrouping_fill(writer, &buffer_pos,
			digits, &digits_pos,
			n_chars, n_zeros,
			sep(),
			thousands_sep_len, maxchar, forward)

		// Use a separator next time.
		use_separator = true

		remaining -= n_chars
		min_width -= length

		if remaining <= 0 && min_width <= 0 {
			loop_broken = true
			break
		}
		min_width -= thousands_sep_len
	}
	if !loop_broken {
		// We left the loop without using a break statement.

		length = max(max(remaining, min_width), 1)
		n_zeros = max(0, length-remaining)
		n_chars = max(0, min(remaining, length))

		// Use n_zero zero's and n_chars chars
		count += sepLen() + n_zeros + n_chars

		// Copy into the writer.
		InsertThousandsGrouping_fill(writer, &buffer_pos,
			digits, &digits_pos,
			n_chars, n_zeros,
			sep(),
			thousands_sep_len, maxchar, forward)
	}
	return count
}

/************************************************************************/
/*********** int.__format__, float.__format__, complex.__format__ *******/
/************************************************************************/

// INT___FORMAT___METHODDEF is int.__format__ in int's method table.
var INT___FORMAT___METHODDEF = PyMethodDef{
	MlName:  "__format__",
	MlMeth:  methO(int___format__),
	MlFlags: METH_O,
	MlDoc: "__format__($self, format_spec, /)\n" +
		"--\n" +
		"\n" +
		"Convert to a string according to format_spec.",
}

// int___format__ is int.__format__(format_spec, /): Argument Clinic's
// parsing (Objects/clinic/longobject.c.h).
func int___format__(ts *ThreadState, self, arg Value) Value {
	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, "__format__", "argument", "str", arg)
		return NULL
	}
	format_spec := arg
	return int___format___impl(ts, self, format_spec)
}

// int___format___impl converts to a string according to format_spec
// (Objects/longobject.c).
func int___format___impl(ts *ThreadState, self, format_spec Value) Value {
	var writer PyUnicodeWriter
	var ret int

	_PyUnicodeWriter_Init(&writer)
	ret = _PyLong_FormatAdvancedWriter(
		ts, &writer,
		self,
		format_spec, 0, PyUnicode_GET_LENGTH(asStr(format_spec)))
	if ret == -1 {
		_PyUnicodeWriter_Dealloc(&writer)
		return NULL
	}
	return _PyUnicodeWriter_Finish(ts, &writer)
}

// FLOAT___FORMAT___METHODDEF is float.__format__ in float's method table.
var FLOAT___FORMAT___METHODDEF = PyMethodDef{
	MlName:  "__format__",
	MlMeth:  methO(float___format__),
	MlFlags: METH_O,
	MlDoc: "__format__($self, format_spec, /)\n" +
		"--\n" +
		"\n" +
		"Formats the float according to format_spec.",
}

// float___format__ is float.__format__(format_spec, /): Argument Clinic's
// parsing (Objects/clinic/floatobject.c.h).
func float___format__(ts *ThreadState, self, arg Value) Value {
	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, "__format__", "argument", "str", arg)
		return NULL
	}
	format_spec := arg
	return float___format___impl(ts, self, format_spec)
}

// float___format___impl formats the float according to format_spec
// (Objects/floatobject.c).
func float___format___impl(ts *ThreadState, self, format_spec Value) Value {
	var writer PyUnicodeWriter
	var ret int

	_PyUnicodeWriter_Init(&writer)
	ret = _PyFloat_FormatAdvancedWriter(
		ts, &writer,
		self,
		format_spec, 0, PyUnicode_GET_LENGTH(asStr(format_spec)))
	if ret == -1 {
		_PyUnicodeWriter_Dealloc(&writer)
		return NULL
	}
	return _PyUnicodeWriter_Finish(ts, &writer)
}

// COMPLEX___FORMAT___METHODDEF is complex.__format__ in complex's method
// table.
var COMPLEX___FORMAT___METHODDEF = PyMethodDef{
	MlName:  "__format__",
	MlMeth:  methO(complex___format__),
	MlFlags: METH_O,
	MlDoc: "__format__($self, format_spec, /)\n" +
		"--\n" +
		"\n" +
		"Convert to a string according to format_spec.",
}

// complex___format__ is complex.__format__(format_spec, /): Argument
// Clinic's parsing (Objects/clinic/complexobject.c.h).
func complex___format__(ts *ThreadState, self, arg Value) Value {
	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, "__format__", "argument", "str", arg)
		return NULL
	}
	format_spec := arg
	return complex___format___impl(ts, self, format_spec)
}

// complex___format___impl converts to a string according to format_spec
// (Objects/complexobject.c).
func complex___format___impl(ts *ThreadState, self, format_spec Value) Value {
	var writer PyUnicodeWriter
	var ret int
	_PyUnicodeWriter_Init(&writer)
	ret = _PyComplex_FormatAdvancedWriter(
		ts, &writer,
		self,
		format_spec, 0, PyUnicode_GET_LENGTH(asStr(format_spec)))
	if ret == -1 {
		_PyUnicodeWriter_Dealloc(&writer)
		return NULL
	}
	return _PyUnicodeWriter_Finish(ts, &writer)
}
