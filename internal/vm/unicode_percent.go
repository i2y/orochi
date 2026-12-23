// Translates the printf-style formatting of str (str % args) of
// Objects/unicode_format.c of CPython 3.15.3: PyUnicode_Format and its helpers, and _PyUnicode_FormatLong.
// The flags F_LJUST, F_ZERO and F_ALT of Include/internal/pycore_format.h
// are in unicode_format.go; F_SIGN and F_BLANK are here.

package vm

import (
	"math"
	"strings"
)

// Helpers for PyUnicode_Format()

// unicode_formatter_t is the state of PyUnicode_Format. orochi: without
// args_owned, which tracks a reference.
type unicode_formatter_t struct {
	args           Value
	arglen, argidx int
	dict           Value

	fmtkind        int
	fmtcnt, fmtpos int
	fmtdata        string
	fmtstr         *StrObject

	writer PyUnicodeWriter
}

// unicode_format_arg_t is one conversion of the format. orochi: sign, a
// C int used as a flag, is a bool.
type unicode_format_arg_t struct {
	ch       rune
	flags    int
	width    int
	prec     int
	sign     bool
	fmtstart int
	key      Value
}

// unicode_formatError is the FORMAT_ERROR macro of unicode_format.c: it
// reports the failure of one conversion, naming its argument by its
// mapping key when the conversion used one, by its 1-based position when
// the arguments are a tuple, and not at all for one argument that is not
// a tuple.
func unicode_formatError(ts *ThreadState, ctx *unicode_formatter_t, arg *unicode_format_arg_t, exc *TypeObject, format string, args ...any) {
	if !arg.key.IsNULL() {
		PyErr_Format(ts, exc, "format argument %R: "+format, append([]any{arg.key}, args...)...)
	} else if ctx.argidx >= 0 {
		PyErr_Format(ts, exc, "format argument %zd: "+format, append([]any{ctx.argidx}, args...)...)
	} else {
		PyErr_Format(ts, exc, "format argument: "+format, args...)
	}
}

// read returns the code point at index i of the format:
// PyUnicode_READ(ctx->fmtkind, ctx->fmtdata, i). orochi: C's str data
// ends with a NUL, which PyUnicode_Format reads at the end of the format
// (after a trailing '%', and when it looks for the next '%'); this returns
// 0 there too.
func (ctx *unicode_formatter_t) read(i int) rune {
	if i >= PyUnicode_GET_LENGTH(ctx.fmtstr) {
		return 0
	}
	return PyUnicode_READ(ctx.fmtkind, ctx.fmtdata, i)
}

// unicode_format_getnextarg returns the next argument to format.
// allowone is whether the single argument of "format % arg", which is
// not a tuple, may be the argument returned: the conversion itself may
// take it, the width and the precision of '*' may not.
func unicode_format_getnextarg(ts *ThreadState, ctx *unicode_formatter_t, allowone bool) Value {
	argidx := ctx.argidx

	if argidx < ctx.arglen && (allowone || ctx.arglen >= 0) {
		ctx.argidx++
		if ctx.arglen >= 0 {
			// orochi: PyTuple_GetItem, whose checks argidx passes.
			return asTuple(ctx.args).ObItem[argidx]
		} else if allowone {
			return ctx.args
		}
	}
	got := ctx.arglen
	if got < 0 {
		got = 1
	}
	PyErr_Format(ts, PyExc_TypeError,
		"not enough arguments for format string (got %zd)", got)
	return NULL
}

// Returns a new reference to a PyUnicode object, or NULL on failure.

// formatfloat formats a float into the writer if the writer is not NULL,
// or into *p_output otherwise.
//
// Return 0 on success, raise an exception and return -1 on error.
func formatfloat(ts *ThreadState, v Value, ctx *unicode_formatter_t, arg *unicode_format_arg_t,
	p_output *Value,
	writer *PyUnicodeWriter) int {
	var p string
	var x float64
	var prec int
	dtoa_flags := 0
	var ok bool

	x = PyFloat_AsDouble(ts, v)
	if x == -1.0 && PyErr_Occurred(ts) != nil {
		if PyErr_ExceptionMatches(ts, PyExc_TypeError) {
			unicode_formatError(ts, ctx, arg, PyExc_TypeError,
				"%%%c requires a real number, not %T",
				int(arg.ch), v)
		}
		return -1
	}

	prec = arg.prec
	if prec < 0 {
		prec = 6
	}

	if arg.flags&F_ALT != 0 {
		dtoa_flags |= Py_DTSF_ALT
	}
	p, ok = PyOS_double_to_string(ts, x, byte(arg.ch), prec, dtoa_flags, nil)
	if !ok {
		return -1
	}
	if writer != nil {
		if _PyUnicodeWriter_WriteASCIIString(ts, writer, p) < 0 {
			return -1
		}
	} else {
		*p_output = _PyUnicode_FromASCII(p).value()
	}
	return 0
}

// _PyUnicode_FormatLong emulates the format codes d, u, o, x and X, and
// the F_ALT flag, for Python's long (unbounded) ints. It's not used for
// Python's regular ints.
//
// Return value: a new PyUnicodeObject*, or NULL if error.
//
//	The output string is of the form
//	    "-"? ("0x" | "0X")? digit+
//	"0x"/"0X" are present only for x and X conversions, with F_ALT
//	    set in flags.  The case of hex digits will be correct,
//	There will be at least prec digits, zero-filled on the left if
//	    necessary to get that many.
//
// val          object to be converted
// flags        bitmask of format flags; only F_ALT is looked at
// prec         minimum number of digits; 0-fill on left if needed
// type         a character in [duoxX]; u acts the same as d
//
// CAUTION: o, x and X conversions on regular ints can never produce a '-'
// sign, but can for Python's unbounded ints.
//
// orochi: alt, a C int used as a flag, is a bool; callers pass
// flags&F_ALT != 0.
func _PyUnicode_FormatLong(ts *ThreadState, val Value, alt bool, prec int, typ rune) Value {
	var result Value
	var buf []byte
	var sign int   // 1 if '-', else 0
	var length int // number of characters
	var llen int
	var numdigits int // len == numnondigits + numdigits
	numnondigits := 0

	// Avoid exceeding SSIZE_T_MAX
	if prec > math.MaxInt32-3 {
		PyErr_SetString(ts, PyExc_OverflowError,
			"precision too large")
		return NULL
	}

	switch typ {
	default:
		panic("orochi: unreachable: _PyUnicode_FormatLong type")
	case 'd', 'i', 'u':
		// int and int subclasses should print numerically when a numeric
		// format code is used (see issue18780)
		result = PyNumber_ToBase(ts, val, 10)
	case 'o':
		numnondigits = 2
		result = PyNumber_ToBase(ts, val, 8)
	case 'x', 'X':
		numnondigits = 2
		result = PyNumber_ToBase(ts, val, 16)
	}
	if result.IsNULL() {
		return NULL
	}

	if (typ == 'd' || typ == 'i' || typ == 'u') && prec <= len(strings.TrimPrefix(asStr(result).data, "-")) {
		return result // orochi: nothing to change; one digit is not the shared str
	}

	// To modify the string in-place, there can only be one reference.
	// orochi: C modifies the str PyNumber_ToBase returned in place; this
	// works on a copy of its bytes (ASCII) and makes a str of them at the
	// end, as C does when the digits do not fit the str.
	buf = []byte(asStr(result).data)
	llen = PyUnicode_GET_LENGTH(asStr(result))
	if llen > math.MaxInt32 {
		PyErr_SetString(ts, PyExc_ValueError,
			"string too large in _PyUnicode_FormatLong")
		return NULL
	}
	length = llen
	if buf[0] == '-' {
		sign = 1
	}
	numnondigits += sign
	numdigits = length - numnondigits

	// Get rid of base marker unless F_ALT
	if !alt &&
		(typ == 'o' || typ == 'x' || typ == 'X') {
		numnondigits -= 2
		buf = buf[2:]
		length -= 2
		if sign != 0 {
			buf[0] = '-'
		}
	}

	// Fill with leading zeroes to meet minimum width.
	if prec > numdigits {
		b1 := make([]byte, 0, numnondigits+prec)
		b1 = append(b1, buf[:numnondigits]...)
		for i := 0; i < prec-numdigits; i++ {
			b1 = append(b1, '0')
		}
		b1 = append(b1, buf[numnondigits:numnondigits+numdigits]...)
		buf = b1
		length = numnondigits + prec
	}

	// Fix up case for hex conversions.
	if typ == 'X' {
		// Need to convert all lower case letters to upper case. and need
		// to convert 0x to 0X (and -0x to -0X).
		for i := 0; i < length; i++ {
			if buf[i] >= 'a' && buf[i] <= 'x' {
				buf[i] -= 'a' - 'A'
			}
		}
	}
	return _PyUnicode_FromASCII(string(buf[:length])).value()
}

// mainformatlong formats an integer or a float as an integer.
//
// Return 1 if the number has been formatted into the writer, 0 if the
// number has been formatted into *p_output -1 and raise an exception on
// error
func mainformatlong(ts *ThreadState, v Value, ctx *unicode_formatter_t,
	arg *unicode_format_arg_t,
	p_output *Value,
	writer *PyUnicodeWriter) int {
	var iobj, res Value
	typ := byte(arg.ch)

	// orochi: C's wrongtype label.
	wrongtype := func() int {
		switch typ {
		case 'o', 'x', 'X':
			unicode_formatError(ts, ctx, arg, PyExc_TypeError,
				"%%%c requires an integer, not %T",
				int(typ), v)
		default:
			unicode_formatError(ts, ctx, arg, PyExc_TypeError,
				"%%%c requires a real number, not %T",
				int(typ), v)
		}
		return -1
	}

	if !PyNumber_Check(v) {
		return wrongtype()
	}

	// make sure number is a type of integer for o, x, and X
	if !PyLong_Check(v) {
		if typ == 'o' || typ == 'x' || typ == 'X' {
			iobj = _PyNumber_Index(ts, v)
		} else {
			iobj = PyNumber_Long(ts, v)
		}
		if iobj.IsNULL() {
			if PyErr_ExceptionMatches(ts, PyExc_TypeError) {
				return wrongtype()
			}
			return -1
		}
	} else {
		iobj = v
	}

	if PyLong_CheckExact(v) &&
		arg.width == -1 && arg.prec == -1 &&
		arg.flags&(F_SIGN|F_BLANK) == 0 &&
		typ != 'X' {
		// Fast path
		alternate := arg.flags&F_ALT != 0
		var base int

		switch typ {
		default:
			panic("orochi: unreachable: mainformatlong type")
		case 'd', 'i', 'u':
			base = 10
		case 'o':
			base = 8
		case 'x', 'X':
			base = 16
		}

		if _PyLong_FormatWriter(ts, writer, v, base, alternate) == -1 {
			return -1
		}
		return 1
	}

	res = _PyUnicode_FormatLong(ts, iobj, arg.flags&F_ALT != 0, arg.prec, rune(typ))
	if res.IsNULL() {
		return -1
	}
	*p_output = res
	return 0
}

// formatchar returns the code point of %c's argument v, or -1 with an
// exception set.
func formatchar(ts *ThreadState, v Value, ctx *unicode_formatter_t, arg *unicode_format_arg_t) rune {
	// presume that the buffer is at least 3 characters long
	if PyUnicode_Check(v) {
		if PyUnicode_GET_LENGTH(asStr(v)) == 1 {
			return PyUnicode_READ_CHAR(asStr(v), 0)
		}
		unicode_formatError(ts, ctx, arg, PyExc_TypeError,
			"%%c requires an integer or a unicode character, "+
				"not a string of length %zd",
			PyUnicode_GET_LENGTH(asStr(v)))
		return -1
	} else {
		// orochi: PyLong_AsLongAndOverflow here takes only ints; C's
		// converts any other object with _PyNumber_Index first, as this
		// does.
		var x int64
		iobj := v
		if !PyLong_Check(iobj) {
			iobj = _PyNumber_Index(ts, v)
		}
		if iobj.IsNULL() {
			x = -1
		} else {
			x, _ = PyLong_AsLongAndOverflow(iobj)
		}
		if x == -1 && PyErr_Occurred(ts) != nil {
			if PyErr_ExceptionMatches(ts, PyExc_TypeError) {
				unicode_formatError(ts, ctx, arg, PyExc_TypeError,
					"%%c requires an integer or a unicode character, "+
						"not %T",
					v)
				return -1
			}
			return -1
		}

		if x < 0 || x > MAX_UNICODE {
			// this includes an overflow in converting to C long
			unicode_formatError(ts, ctx, arg, PyExc_OverflowError,
				"%%c argument not in range(0x110000)")
			return -1
		}

		return rune(x)
	}
}

// unicode_format_arg_parse parses options of an argument: flags, width,
// precision. Handle also "%(name)" syntax.
//
// Return 0 if the argument has been formatted into arg->str. Return 1 if
// the argument has been written into ctx->writer, Raise an exception and
// return -1 on error.
func unicode_format_arg_parse(ts *ThreadState, ctx *unicode_formatter_t,
	arg *unicode_format_arg_t) int {
	FORMAT_READ := func() rune { return ctx.read(ctx.fmtpos) }

	var v Value

	if arg.ch == '(' {
		// Get argument value from a dictionary. Example: "%(name)s".
		var keystart int
		var keylen int
		var key *StrObject
		pcount := 1

		if ctx.dict.IsNULL() {
			PyErr_Format(ts, PyExc_TypeError,
				"format requires a mapping, not %T",
				ctx.args)
			return -1
		}
		ctx.fmtpos++
		ctx.fmtcnt--
		keystart = ctx.fmtpos
		// Skip over balanced parentheses
		for pcount > 0 {
			ctx.fmtcnt--
			if ctx.fmtcnt < 0 {
				break
			}
			arg.ch = FORMAT_READ()
			if arg.ch == ')' {
				pcount--
			} else if arg.ch == '(' {
				pcount++
			}
			ctx.fmtpos++
		}
		keylen = ctx.fmtpos - keystart - 1
		if ctx.fmtcnt < 0 || pcount > 0 {
			PyErr_Format(ts, PyExc_ValueError,
				"stray %% or incomplete format key at position %zd",
				arg.fmtstart)
			return -1
		}
		key = PyUnicode_Substring(ctx.fmtstr,
			keystart, keystart+keylen)
		arg.key = key.value()
		ctx.args = PyObject_GetItem(ts, ctx.dict, arg.key)
		if ctx.args.IsNULL() {
			return -1
		}
		ctx.arglen = -3
		ctx.argidx = -4
	} else {
		if ctx.arglen < -1 {
			PyErr_Format(ts, PyExc_ValueError,
				"format requires a parenthesised mapping key "+
					"at position %zd",
				arg.fmtstart)
			return -1
		}
	}

	// Parse flags. Example: "%+i" => flags=F_SIGN.
	for {
		ctx.fmtcnt--
		if ctx.fmtcnt < 0 {
			break
		}
		arg.ch = FORMAT_READ()
		ctx.fmtpos++
		switch arg.ch {
		case '-':
			arg.flags |= F_LJUST
			continue
		case '+':
			arg.flags |= F_SIGN
			continue
		case ' ':
			arg.flags |= F_BLANK
			continue
		case '#':
			arg.flags |= F_ALT
			continue
		case '0':
			arg.flags |= F_ZERO
			continue
		}
		break
	}

	// Parse width. Example: "%10s" => width=10
	if arg.ch == '*' {
		if ctx.arglen < -1 {
			PyErr_Format(ts, PyExc_ValueError,
				"* cannot be used with a parenthesised mapping key "+
					"at position %zd",
				arg.fmtstart)
			return -1
		}
		v = unicode_format_getnextarg(ts, ctx, false)
		if v.IsNULL() {
			return -1
		}
		if !PyLong_Check(v) {
			unicode_formatError(ts, ctx, arg, PyExc_TypeError,
				"* requires int, not %T", v)
			return -1
		}
		arg.width = PyLong_AsSsize_t(ts, v)
		if arg.width == -1 && PyErr_Occurred(ts) != nil {
			if PyErr_ExceptionMatches(ts, PyExc_OverflowError) {
				unicode_formatError(ts, ctx, arg, PyExc_OverflowError,
					"too big for width")
			}
			return -1
		}
		if arg.width < 0 {
			if arg.width == math.MinInt {
				unicode_formatError(ts, ctx, arg, PyExc_OverflowError,
					"too big for width")
				return -1
			}
			arg.flags |= F_LJUST
			arg.width = -arg.width
		}
		ctx.fmtcnt--
		if ctx.fmtcnt >= 0 {
			arg.ch = FORMAT_READ()
			ctx.fmtpos++
		}
	} else if arg.ch >= '0' && arg.ch <= '9' {
		arg.width = int(arg.ch - '0')
		for {
			ctx.fmtcnt--
			if ctx.fmtcnt < 0 {
				break
			}
			arg.ch = FORMAT_READ()
			ctx.fmtpos++
			if arg.ch < '0' || arg.ch > '9' {
				break
			}
			// Since arg->ch is unsigned, the RHS would end up as
			// unsigned, mixing signed and unsigned comparison. Since
			// arg->ch is between '0' and '9', casting to int is safe.
			if arg.width > (maxSsize-int(arg.ch-'0'))/10 {
				PyErr_Format(ts, PyExc_ValueError,
					"width too big at position %zd",
					arg.fmtstart)
				return -1
			}
			arg.width = arg.width*10 + int(arg.ch-'0')
		}
	}

	// Parse precision. Example: "%.3f" => prec=3
	if arg.ch == '.' {
		arg.prec = 0
		ctx.fmtcnt--
		if ctx.fmtcnt >= 0 {
			arg.ch = FORMAT_READ()
			ctx.fmtpos++
		}
		if arg.ch == '*' {
			if ctx.arglen < -1 {
				PyErr_Format(ts, PyExc_ValueError,
					"* cannot be used with a parenthesised mapping key "+
						"at position %zd",
					arg.fmtstart)
				return -1
			}
			v = unicode_format_getnextarg(ts, ctx, false)
			if v.IsNULL() {
				return -1
			}
			if !PyLong_Check(v) {
				unicode_formatError(ts, ctx, arg, PyExc_TypeError,
					"* requires int, not %T", v)
				return -1
			}
			arg.prec = PyLong_AsInt(ts, v)
			if arg.prec == -1 && PyErr_Occurred(ts) != nil {
				if PyErr_ExceptionMatches(ts, PyExc_OverflowError) {
					unicode_formatError(ts, ctx, arg, PyExc_OverflowError,
						"too big for precision")
				}
				return -1
			}
			if arg.prec < 0 {
				arg.prec = 0
			}
			ctx.fmtcnt--
			if ctx.fmtcnt >= 0 {
				arg.ch = FORMAT_READ()
				ctx.fmtpos++
			}
		} else if arg.ch >= '0' && arg.ch <= '9' {
			arg.prec = int(arg.ch - '0')
			for {
				ctx.fmtcnt--
				if ctx.fmtcnt < 0 {
					break
				}
				arg.ch = FORMAT_READ()
				ctx.fmtpos++
				if arg.ch < '0' || arg.ch > '9' {
					break
				}
				if arg.prec > (math.MaxInt32-int(arg.ch-'0'))/10 {
					PyErr_Format(ts, PyExc_ValueError,
						"precision too big at position %zd",
						arg.fmtstart)
					return -1
				}
				arg.prec = arg.prec*10 + int(arg.ch-'0')
			}
		}
	}

	// Ignore "h", "l" and "L" format prefix (ex: "%hi" or "%ls")
	if ctx.fmtcnt >= 0 {
		if arg.ch == 'h' || arg.ch == 'l' || arg.ch == 'L' {
			ctx.fmtcnt--
			if ctx.fmtcnt >= 0 {
				arg.ch = FORMAT_READ()
				ctx.fmtpos++
			}
		}
	}
	if ctx.fmtcnt < 0 {
		PyErr_Format(ts, PyExc_ValueError,
			"stray %% at position %zd", arg.fmtstart)
		return -1
	}
	return 0
}

// unicode_format_arg_format formats one argument. Supported conversion
// specifiers:
//
//   - "s", "r", "a": any type
//   - "i", "d", "u": int or float
//   - "o", "x", "X": int
//   - "e", "E", "f", "F", "g", "G": float
//   - "c": int or str (1 character)
//
// When possible, the output is written directly into the Unicode writer
// (ctx->writer). A string is created when padding is required.
//
// Return 0 if the argument has been formatted into *p_str, 1 if the
// argument has been written into ctx->writer, -1 on error.
func unicode_format_arg_format(ts *ThreadState, ctx *unicode_formatter_t,
	arg *unicode_format_arg_t,
	p_str *Value) int {
	var v Value
	writer := &ctx.writer

	if ctx.fmtcnt == 0 {
		ctx.writer.overallocate = false
	}

	v = unicode_format_getnextarg(ts, ctx, true)
	if v.IsNULL() {
		return -1
	}

	switch arg.ch {
	case 's', 'r', 'a':
		if PyLong_CheckExact(v) && arg.width == -1 && arg.prec == -1 {
			// Fast path
			if _PyLong_FormatWriter(ts, writer, v, 10, arg.flags&F_ALT != 0) == -1 {
				return -1
			}
			return 1
		}

		if PyUnicode_CheckExact(v) && arg.ch == 's' {
			*p_str = v
		} else {
			if arg.ch == 's' {
				*p_str = PyObject_Str(ts, v)
			} else if arg.ch == 'r' {
				*p_str = PyObject_Repr(ts, v)
			} else {
				*p_str = PyObject_ASCII(ts, v)
			}
		}

	case 'i', 'd', 'u', 'o', 'x', 'X':
		ret := mainformatlong(ts, v, ctx, arg, p_str, writer)
		if ret != 0 {
			return ret
		}
		arg.sign = true

	case 'e', 'E', 'f', 'F', 'g', 'G':
		if arg.width == -1 && arg.prec == -1 &&
			arg.flags&(F_SIGN|F_BLANK) == 0 {
			// Fast path
			if formatfloat(ts, v, ctx, arg, nil, writer) == -1 {
				return -1
			}
			return 1
		}

		arg.sign = true
		if formatfloat(ts, v, ctx, arg, p_str, nil) == -1 {
			return -1
		}

	case 'c':
		ch := formatchar(ts, v, ctx, arg)
		if ch == -1 {
			return -1
		}
		if arg.width == -1 && arg.prec == -1 {
			// Fast path
			// orochi: _PyUnicodeWriter_WriteCharInline is
			// _PyUnicodeWriter_WriteChar.
			if _PyUnicodeWriter_WriteChar(ts, writer, ch) < 0 {
				return -1
			}
			return 1
		}
		*p_str = PyUnicode_FromOrdinal(ts, ch)

	default:
		if arg.ch < 128 && Py_ISALPHA(byte(arg.ch)) {
			PyErr_Format(ts, PyExc_ValueError,
				"unsupported format %%%c at position %zd",
				int(arg.ch), arg.fmtstart)
		} else if arg.ch == '\'' {
			PyErr_Format(ts, PyExc_ValueError,
				"stray %% at position %zd or unexpected "+
					"format character \"'\" at position %zd",
				arg.fmtstart,
				ctx.fmtpos-1)
		} else if arg.ch >= 32 && arg.ch < 127 {
			PyErr_Format(ts, PyExc_ValueError,
				"stray %% at position %zd or unexpected "+
					"format character '%c' at position %zd",
				arg.fmtstart,
				int(arg.ch), ctx.fmtpos-1)
		} else if Py_UNICODE_ISPRINTABLE(arg.ch) {
			PyErr_Format(ts, PyExc_ValueError,
				"stray %% at position %zd or unexpected "+
					"format character '%c' (U+%04X) at position %zd",
				arg.fmtstart,
				int(arg.ch), int(arg.ch), ctx.fmtpos-1)
		} else {
			PyErr_Format(ts, PyExc_ValueError,
				"stray %% at position %zd or unexpected "+
					"format character U+%04X at position %zd",
				arg.fmtstart, int(arg.ch), ctx.fmtpos-1)
		}
		return -1
	}
	if p_str.IsNULL() {
		return -1
	}
	return 0
}

// unicode_format_arg_output writes the formatted argument str to the
// writer, with its sign, prefix and padding.
func unicode_format_arg_output(ts *ThreadState, ctx *unicode_formatter_t,
	arg *unicode_format_arg_t,
	str Value) int {
	var length int
	var kind int
	var pbuf string
	var pindex int
	var signchar rune
	var buflen int
	var maxchar rune
	var sublen int
	writer := &ctx.writer
	var fill rune
	s := asStr(str)

	fill = ' '
	if arg.sign && arg.flags&F_ZERO != 0 {
		fill = '0'
	}

	length = PyUnicode_GET_LENGTH(s)
	if (arg.width == -1 || arg.width <= length) &&
		(arg.prec == -1 || arg.prec >= length) &&
		arg.flags&(F_SIGN|F_BLANK) == 0 {
		// Fast path
		if _PyUnicodeWriter_WriteStr(ts, writer, s) == -1 {
			return -1
		}
		return 0
	}

	// Truncate the string for "s", "r" and "a" formats if the precision
	// is set
	if arg.ch == 's' || arg.ch == 'r' || arg.ch == 'a' {
		if arg.prec >= 0 && length > arg.prec {
			length = arg.prec
		}
	}

	// Adjust sign and width
	kind = PyUnicode_KIND(s)
	pbuf = s.data
	pindex = 0
	signchar = 0
	if arg.sign {
		ch := PyUnicode_READ(kind, pbuf, pindex)
		if ch == '-' || ch == '+' {
			signchar = ch
			length--
			pindex++
		} else if arg.flags&F_SIGN != 0 {
			signchar = '+'
		} else if arg.flags&F_BLANK != 0 {
			signchar = ' '
		} else {
			arg.sign = false
		}
	}
	if arg.width < length {
		arg.width = length
	}

	// Prepare the writer
	maxchar = writer.maxchar
	if arg.flags&F_LJUST == 0 {
		if arg.sign {
			if (arg.width - 1) > length {
				maxchar = max(maxchar, fill)
			}
		} else {
			if arg.width > length {
				maxchar = max(maxchar, fill)
			}
		}
	}
	if PyUnicode_MAX_CHAR_VALUE(s) > maxchar {
		strmaxchar := _PyUnicode_FindMaxChar(s, 0, pindex+length)
		maxchar = max(maxchar, strmaxchar)
	}

	buflen = arg.width
	if arg.sign && length == arg.width {
		buflen++
	}
	if _PyUnicodeWriter_Prepare(ts, writer, buflen, maxchar) == -1 {
		return -1
	}

	// Write the sign if needed
	if arg.sign {
		if fill != ' ' {
			PyUnicode_WRITE(writer.kind, writer.data, writer.pos, signchar)
			writer.pos += 1
		}
		if arg.width > length {
			arg.width--
		}
	}

	// Write the numeric prefix for "x", "X" and "o" formats if the
	// alternate form is used. For example, write "0x" for the "%#x"
	// format.
	if arg.flags&F_ALT != 0 && (arg.ch == 'x' || arg.ch == 'X' || arg.ch == 'o') {
		if fill != ' ' {
			PyUnicode_WRITE(writer.kind, writer.data, writer.pos, '0')
			PyUnicode_WRITE(writer.kind, writer.data, writer.pos+1, arg.ch)
			writer.pos += 2
			pindex += 2
		}
		arg.width -= 2
		if arg.width < 0 {
			arg.width = 0
		}
		length -= 2
	}

	// Pad left with the fill character if needed
	if arg.width > length && arg.flags&F_LJUST == 0 {
		sublen = arg.width - length
		unicode_fill(writer.kind, writer.data, fill, writer.pos, sublen)
		writer.pos += sublen
		arg.width = length
	}

	// If padding with spaces: write sign if needed and/or numeric prefix
	// if the alternate form is used
	if fill == ' ' {
		if arg.sign {
			PyUnicode_WRITE(writer.kind, writer.data, writer.pos, signchar)
			writer.pos += 1
		}
		if arg.flags&F_ALT != 0 && (arg.ch == 'x' || arg.ch == 'X' || arg.ch == 'o') {
			PyUnicode_WRITE(writer.kind, writer.data, writer.pos, '0')
			PyUnicode_WRITE(writer.kind, writer.data, writer.pos+1, arg.ch)
			writer.pos += 2
			pindex += 2
		}
	}

	// Write characters
	if length != 0 {
		_PyUnicode_FastCopyCharacters(writer.buffer, writer.pos,
			s, pindex, length)
		writer.pos += length
	}

	// Pad right with the fill character if needed
	if arg.width > length {
		sublen = arg.width - length
		unicode_fill(writer.kind, writer.data, ' ', writer.pos, sublen)
		writer.pos += sublen
	}
	return 0
}

// unicode_format_arg is a helper of PyUnicode_Format(): format one arg.
// Return 0 on success, raise an exception and return -1 on error.
func unicode_format_arg(ts *ThreadState, ctx *unicode_formatter_t) int {
	var arg unicode_format_arg_t
	var str Value
	var ret int

	arg.ch = ctx.read(ctx.fmtpos)
	if arg.ch == '%' {
		ctx.fmtpos++
		ctx.fmtcnt--
		// orochi: _PyUnicodeWriter_WriteCharInline is
		// _PyUnicodeWriter_WriteChar.
		if _PyUnicodeWriter_WriteChar(ts, &ctx.writer, '%') < 0 {
			return -1
		}
		return 0
	}
	arg.flags = 0
	arg.width = -1
	arg.prec = -1
	arg.sign = false
	arg.fmtstart = ctx.fmtpos - 1
	arg.key = NULL
	str = NULL

	ret = unicode_format_arg_parse(ts, ctx, &arg)
	if ret == -1 {
		return -1
	}

	ret = unicode_format_arg_format(ts, ctx, &arg, &str)
	if ret == -1 {
		return -1
	}

	if ret != 1 {
		ret = unicode_format_arg_output(ts, ctx, &arg, str)
		if ret == -1 {
			return -1
		}
	}

	if !ctx.dict.IsNULL() && (ctx.argidx < ctx.arglen) {
		PyErr_SetString(ts, PyExc_TypeError,
			"not all arguments converted during string formatting")
		return -1
	}
	return 0
}

// PyUnicode_Format returns format % args.
func PyUnicode_Format(ts *ThreadState, format Value, args Value) Value {
	var ctx unicode_formatter_t

	if format.IsNULL() || args.IsNULL() {
		PyErr_BadInternalCall(ts)
		return NULL
	}

	if ensure_unicode(ts, format) < 0 {
		return NULL
	}

	if s := asStr(format); s.ascii {
		// orochi: the usual conversions of ints, floats and strs.
		one := [1]Value{args}
		items := one[:]
		switch Py_TYPE(args) {
		case &PyTuple_Type:
			items = asTuple(args).ObItem
		case &PyLong_Type, &PyFloat_Type, &PyUnicode_Type:
		default:
			items = nil
		}
		if len(items) == 1 && s.data == "%s" && PyUnicode_CheckExact(items[0]) {
			return items[0]
		}
		if len(items) != 0 {
			if r, ok := aotPercent(s.data, items); ok {
				return r
			}
		}
	}

	ctx.fmtstr = asStr(format)
	ctx.fmtdata = ctx.fmtstr.data
	ctx.fmtkind = PyUnicode_KIND(ctx.fmtstr)
	ctx.fmtcnt = PyUnicode_GET_LENGTH(ctx.fmtstr)
	ctx.fmtpos = 0

	_PyUnicodeWriter_Init(&ctx.writer)
	// CPython starts with room for the format and 100 more code points.
	// That is only an allocation-size heuristic, and in Go it makes nearly
	// every small formatted string pay for a separate backing allocation.
	// A smaller head start uses the inline backing of short strings while
	// the writer's ordinary geometric growth covers larger results.
	ctx.writer.min_length = ctx.fmtcnt + 16
	ctx.writer.overallocate = true

	if PyTuple_Check(args) {
		ctx.arglen = PyTuple_GET_SIZE(asTuple(args))
		ctx.argidx = 0
	} else {
		ctx.arglen = -1
		ctx.argidx = -2
	}
	if PyMapping_Check(args) && !PyTuple_Check(args) && !PyUnicode_Check(args) {
		ctx.dict = args
	} else {
		ctx.dict = NULL
	}
	ctx.args = args

	for {
		ctx.fmtcnt--
		if ctx.fmtcnt < 0 {
			break
		}
		if ctx.read(ctx.fmtpos) != '%' {
			var nonfmtpos int

			nonfmtpos = ctx.fmtpos
			ctx.fmtpos++
			for ctx.fmtcnt >= 0 &&
				ctx.read(ctx.fmtpos) != '%' {
				ctx.fmtpos++
				ctx.fmtcnt--
			}
			if ctx.fmtcnt < 0 {
				ctx.fmtpos--
				ctx.writer.overallocate = false
			}

			if _PyUnicodeWriter_WriteSubstring(ts, &ctx.writer, ctx.fmtstr,
				nonfmtpos, ctx.fmtpos) < 0 {
				goto onError
			}
		} else {
			ctx.fmtpos++
			if unicode_format_arg(ts, &ctx) == -1 {
				goto onError
			}
		}
	}

	if ctx.argidx < ctx.arglen && ctx.dict.IsNULL() {
		required := 0
		got := 1
		if ctx.arglen >= 0 {
			required = ctx.argidx
			got = ctx.arglen
		}
		PyErr_Format(ts, PyExc_TypeError,
			"not all arguments converted during string formatting "+
				"(required %zd, got %zd)",
			required, got)
		goto onError
	}

	return _PyUnicodeWriter_Finish(ts, &ctx.writer)

onError:
	_PyUnicodeWriter_Dealloc(&ctx.writer)
	return NULL
}
