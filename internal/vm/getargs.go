// Translates Python/getargs.c of CPython 3.14.6: parsing the arguments of
// built-in functions.
//
// orochi: C's va_list is the slice ptrs, consumed in order: a *Value for
// O, S and U, the *TypeObject and the *Value for O!, the converter
// (func(ts *ThreadState, arg Value, addr any) int) and its address for O&,
// a *uint8 for b, B and c, an *int16 for h, a *uint16 for H, an *int for
// i, n, p and C (C's int and Py_ssize_t), a *uint32 for I, an *int64 for l
// and L, a *uint64 for k and K, a *float32 for f, a *float64 for d, a
// *Py_complex for D, a *string for s. The other format units (bytes,
// buffers, encodings) come with the code that needs them; a format that
// uses one fails with SystemError, as an unknown unit does in C.

package vm

import (
	"fmt"
	"math"
	"strings"
	"sync"
)

// argsCursor walks the pointers of a parse, as C's va_list does.
type argsCursor struct {
	ptrs []any
	i    int
}

// next returns the next pointer.
func (c *argsCursor) next() any {
	if c == nil {
		return nil
	}
	p := c.ptrs[c.i]
	c.i++
	return p
}

// PyArg_ParseTuple parses the tuple args as format says.
func PyArg_ParseTuple(ts *ThreadState, args *TupleObject, format string, ptrs ...any) bool {
	return vgetargs1_impl(ts, args.ObItem, format, &argsCursor{ptrs: ptrs})
}

// _PyArg_ParseStack parses the arguments args as format says.
func _PyArg_ParseStack(ts *ThreadState, args []Value, format string, ptrs ...any) bool {
	return vgetargs1_impl(ts, args, format, &argsCursor{ptrs: ptrs})
}

// isAlpha is Py_ISALPHA for a byte of a format.
func isAlpha(c byte) bool { return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' }

// formatAt returns format[i], or 0 past its end (C's terminating NUL).
func formatAt(format string, i int) byte {
	if i < len(format) {
		return format[i]
	}
	return 0
}

// vgetargs1_impl parses the arguments stack as format says.
func vgetargs1_impl(ts *ThreadState, stack []Value, format string, va *argsCursor) bool {
	var levels [32]int
	fname, message := "", ""
	hasFname, hasMessage := false, false
	min, max, level := -1, 0, 0
	nargs := len(stack)

	for i := 0; i < len(format); i++ {
		c := format[i]
		stop := false
		switch c {
		case '(':
			if level == 0 {
				max++
			}
			level++
			if level >= 30 {
				panic("too many tuple nesting levels in argument format string")
			}
		case ')':
			if level == 0 {
				panic("excess ')' in getargs format")
			}
			level--
		case ':':
			fname, hasFname = format[i+1:], true
			stop = true
		case ';':
			message, hasMessage = format[i+1:], true
			stop = true
		case '|':
			if level == 0 {
				min = max
			}
		default:
			if level == 0 {
				if isAlpha(c) {
					if c != 'e' { // skip encoded
						max++
					}
				}
			}
		}
		if stop {
			break
		}
	}
	if level != 0 {
		panic("missing ')' in getargs format")
	}
	if min < 0 {
		min = max
	}

	if nargs < min || max < nargs {
		if !hasMessage {
			n := max
			how := "exactly"
			if min != max {
				if nargs < min {
					how = "at least"
				} else {
					how = "at most"
				}
			}
			if nargs < min {
				n = min
			}
			PyErr_Format(ts, PyExc_TypeError, "%.150s%s takes %s %d argument%s (%zd given)",
				orFunction(fname, hasFname), parens(hasFname), how, n, plural(n), nargs)
		} else {
			PyErr_SetString(ts, PyExc_TypeError, message)
		}
		return false
	}

	pos := 0
	for i := 0; i < nargs; i++ {
		if formatAt(format, pos) == '|' {
			pos++
		}
		msg := convertitem(ts, stack[i], format, &pos, va, levels[:])
		if msg != "" {
			seterror(ts, i+1, msg, levels[:], fname, hasFname, message, hasMessage)
			return false
		}
	}
	c := formatAt(format, pos)
	if c != 0 && !isAlpha(c) && c != '(' && c != '|' && c != ':' && c != ';' {
		PyErr_Format(ts, PyExc_SystemError, "bad format string: %.200s", format)
		return false
	}
	return true
}

// orFunction returns fname, or "function" when there is none.
func orFunction(fname string, has bool) string {
	if !has {
		return "function"
	}
	return fname
}

// orThisFunction returns fname, or "this function" when there is none.
func orThisFunction(fname string, has bool) string {
	if !has {
		return "this function"
	}
	return fname
}

// parens returns "()" when there is a function name.
func parens(has bool) string {
	if has {
		return "()"
	}
	return ""
}

// plural returns "s" unless n is 1.
func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// seterror raises the error of argument iarg, whose conversion failed with
// msg.
func seterror(ts *ThreadState, iarg int, msg string, levels []int, fname string, hasFname bool, message string, hasMessage bool) {
	if PyErr_Occurred(ts) != nil {
		return
	} else if !hasMessage {
		var b strings.Builder
		if hasFname {
			fmt.Fprintf(&b, "%.200s() ", fname)
		}
		if iarg != 0 {
			fmt.Fprintf(&b, "argument %d", iarg)
			for i := 0; i < 32 && levels[i] > 0 && b.Len() < 220; i++ {
				fmt.Fprintf(&b, ", item %d", levels[i]-1)
			}
		} else {
			b.WriteString("argument")
		}
		fmt.Fprintf(&b, " %.256s", msg)
		message = b.String()
	}
	if msg[0] == '(' {
		PyErr_SetString(ts, PyExc_SystemError, message)
	} else {
		PyErr_SetString(ts, PyExc_TypeError, message)
	}
}

// converttuple converts a tuple argument. On entry, format[*pos] is the
// character after the opening '('. On successful exit, format[*pos] is the
// closing ')'. It returns "" when the argument converts, else a message,
// with the item numbers in levels (0-terminated).
func converttuple(ts *ThreadState, arg Value, format string, pos *int, va *argsCursor, levels []int) string {
	level, n := 0, 0
	istuple := PyTuple_Check(arg)
	mustbetuple := istuple
	for i := *pos; ; {
		c := formatAt(format, i)
		i++
		if c == '(' {
			if level == 0 {
				n++
			}
			level++
		} else if c == ')' {
			if level == 0 {
				break
			}
			level--
		} else if c == ':' || c == ';' || c == 0 {
			break
		} else {
			if level == 0 && isAlpha(c) {
				n++
			}
			if c == 'e' && (formatAt(format, i) == 's' || formatAt(format, i) == 't') {
				i++
				continue
			}
			if !mustbetuple {
				switch c {
				case 'y', 's', 'z':
					if formatAt(format, i) != '*' {
						mustbetuple = true
					}
				case 'S', 'Y', 'U':
					mustbetuple = true
				case 'O':
					if formatAt(format, i) != '&' {
						mustbetuple = true
					}
				}
			}
		}
	}
	if istuple {
		// fallthrough
	} else if !PySequence_Check(arg) || PyUnicode_Check(arg) || PyBytes_Check(arg) || PyByteArray_Check(arg) {
		levels[0] = 0
		return fmt.Sprintf("must be %d-item tuple, not %.50s", n, typeNameOrNone(arg))
	} else {
		if mustbetuple {
			if PyErr_WarnFormat(ts, PyExc_DeprecationWarning, 0,
				"argument must be %d-item tuple, not %T", n, arg) != 0 {
				return "(warning)"
			}
		}
		l := PySequence_Size(ts, arg)
		if l != n {
			levels[0] = 0
			kind := "sequence"
			if mustbetuple {
				kind = "tuple"
			}
			return fmt.Sprintf("must be %s of length %d, not %d", kind, n, l)
		}
		arg = PySequence_Tuple(ts, arg)
		if arg.IsNULL() {
			return "(error)"
		}
	}
	items := asTuple(arg).ObItem
	if len(items) != n {
		levels[0] = 0
		return fmt.Sprintf("must be tuple of length %d, not %d", n, len(items))
	}
	p := *pos
	for i := 0; i < n; i++ {
		msg := convertitem(ts, items[i], format, &p, va, levels[1:])
		if msg != "" {
			levels[0] = i + 1
			return msg
		}
	}
	*pos = p
	return ""
}

// convertitem converts a single item.
func convertitem(ts *ThreadState, arg Value, format string, pos *int, va *argsCursor, levels []int) string {
	p := *pos
	var msg string
	if formatAt(format, p) == '(' {
		p++
		msg = converttuple(ts, arg, format, &p, va, levels)
		if msg == "" {
			p++
		}
	} else {
		msg = convertsimple(ts, arg, format, &p, va)
		if msg != "" {
			levels[0] = 0
		}
	}
	if msg == "" {
		*pos = p
	}
	return msg
}

// _PyArg_BadArgument raises the TypeError of an argument of the wrong
// type.
func _PyArg_BadArgument(ts *ThreadState, fname, displayname, expected string, arg Value) {
	PyErr_Format(ts, PyExc_TypeError, "%.200s() %.200s must be %.50s, not %.50s",
		fname, displayname, expected, typeNameOrNone(arg))
}

// typeNameOrNone returns "None" for None, else the name of arg's type.
func typeNameOrNone(arg Value) string {
	if Is(arg, Py_None) {
		return "None"
	}
	return Py_TYPE(arg).TpName
}

// converterr returns the message of an argument that is not what expected
// says.
func converterr(expected string, arg Value) string {
	if expected[0] == '(' {
		if len(expected) > 100 {
			expected = expected[:100]
		}
		return expected
	}
	return fmt.Sprintf("must be %.50s, not %.50s", expected, typeNameOrNone(arg))
}

// convertcharerr returns the message of an argument of length size, which
// must be of length 1.
func convertcharerr(expected, what string, size int) string {
	return fmt.Sprintf("must be %.50s, not %.50s of length %d", expected, what, size)
}

// errOccurred is the message convertsimple returns when it raised an
// exception (C's RETURN_ERR_OCCURRED returns its message buffer).
const errOccurred = "(error occurred)"

// convertsimple converts a non-tuple argument. It returns "" if conversion
// went OK, or a string with a message describing the failure. The message
// is formatted as "must be <desired type>, not <actual type>". When
// failing, an exception may or may not have been raised. Don't call if a
// tuple is expected.
func convertsimple(ts *ThreadState, arg Value, format string, pos *int, va *argsCursor) string {
	c := formatAt(format, *pos)
	*pos++
	switch c {
	case 'b': // unsigned byte -- very short int
		p := va.next().(*uint8)
		ival := PyLong_AsLong(ts, arg)
		if ival == -1 && PyErr_Occurred(ts) != nil {
			return errOccurred
		} else if ival < 0 {
			PyErr_SetString(ts, PyExc_OverflowError,
				"unsigned byte integer is less than minimum")
			return errOccurred
		} else if ival > math.MaxUint8 {
			PyErr_SetString(ts, PyExc_OverflowError,
				"unsigned byte integer is greater than maximum")
			return errOccurred
		} else {
			*p = uint8(ival)
		}
	case 'B': // byte sized bitfield - both signed and unsigned values allowed
		p := va.next().(*uint8)
		ival := PyLong_AsUnsignedLongMask(ts, arg)
		if ival == math.MaxUint64 && PyErr_Occurred(ts) != nil {
			return errOccurred
		} else {
			*p = uint8(ival)
		}
	case 'h': // signed short int
		p := va.next().(*int16)
		ival := PyLong_AsLong(ts, arg)
		if ival == -1 && PyErr_Occurred(ts) != nil {
			return errOccurred
		} else if ival < math.MinInt16 {
			PyErr_SetString(ts, PyExc_OverflowError,
				"signed short integer is less than minimum")
			return errOccurred
		} else if ival > math.MaxInt16 {
			PyErr_SetString(ts, PyExc_OverflowError,
				"signed short integer is greater than maximum")
			return errOccurred
		} else {
			*p = int16(ival)
		}
	case 'H': // short int sized bitfield, both signed and unsigned allowed
		p := va.next().(*uint16)
		ival := PyLong_AsUnsignedLongMask(ts, arg)
		if ival == math.MaxUint64 && PyErr_Occurred(ts) != nil {
			return errOccurred
		} else {
			*p = uint16(ival)
		}
	case 'i': // signed int
		p := va.next().(*int)
		ival := PyLong_AsLong(ts, arg)
		if ival == -1 && PyErr_Occurred(ts) != nil {
			return errOccurred
		} else if ival > math.MaxInt32 {
			PyErr_SetString(ts, PyExc_OverflowError,
				"signed integer is greater than maximum")
			return errOccurred
		} else if ival < math.MinInt32 {
			PyErr_SetString(ts, PyExc_OverflowError,
				"signed integer is less than minimum")
			return errOccurred
		} else {
			*p = int(ival)
		}
	case 'I': // int sized bitfield, both signed and unsigned allowed
		p := va.next().(*uint32)
		ival := PyLong_AsUnsignedLongMask(ts, arg)
		if ival == math.MaxUint64 && PyErr_Occurred(ts) != nil {
			return errOccurred
		} else {
			*p = uint32(ival)
		}
	case 'n': // Py_ssize_t
		p := va.next().(*int)
		ival := -1
		iobj := _PyNumber_Index(ts, arg)
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			return errOccurred
		}
		*p = ival
	case 'l': // long int
		p := va.next().(*int64)
		ival := PyLong_AsLong(ts, arg)
		if ival == -1 && PyErr_Occurred(ts) != nil {
			return errOccurred
		} else {
			*p = ival
		}
	case 'k': // long sized bitfield
		p := va.next().(*uint64)
		if !PyIndex_Check(arg) {
			return converterr("int", arg)
		}
		ival := PyLong_AsUnsignedLongMask(ts, arg)
		if ival == math.MaxUint64 && PyErr_Occurred(ts) != nil {
			return errOccurred
		}
		*p = ival
	case 'L': // long long
		p := va.next().(*int64)
		ival := PyLong_AsLongLong(ts, arg)
		if ival == -1 && PyErr_Occurred(ts) != nil {
			return errOccurred
		} else {
			*p = ival
		}
	case 'K': // long long sized bitfield
		p := va.next().(*uint64)
		if !PyIndex_Check(arg) {
			return converterr("int", arg)
		}
		ival := PyLong_AsUnsignedLongLongMask(ts, arg)
		if ival == math.MaxUint64 && PyErr_Occurred(ts) != nil {
			return errOccurred
		}
		*p = ival
	case 'f': // float
		p := va.next().(*float32)
		dval := PyFloat_AsDouble(ts, arg)
		if dval == -1.0 && PyErr_Occurred(ts) != nil {
			return errOccurred
		} else {
			*p = float32(dval)
		}
	case 'd': // double
		p := va.next().(*float64)
		dval := PyFloat_AsDouble(ts, arg)
		if dval == -1.0 && PyErr_Occurred(ts) != nil {
			return errOccurred
		} else {
			*p = dval
		}
	case 'D': // complex double
		p := va.next().(*Py_complex)
		cval := PyComplex_AsCComplex(ts, arg)
		if PyErr_Occurred(ts) != nil {
			return errOccurred
		} else {
			*p = cval
		}
	case 'c': // char
		p := va.next().(*uint8)
		if PyBytes_Check(arg) {
			if PyBytes_GET_SIZE(arg) != 1 {
				return convertcharerr("a byte string of length 1",
					"a bytes object", PyBytes_GET_SIZE(arg))
			}
			*p = PyBytes_AS_STRING(arg)[0]
		} else if PyByteArray_Check(arg) {
			if PyByteArray_GET_SIZE(arg) != 1 {
				return convertcharerr("a byte string of length 1",
					"a bytearray object", PyByteArray_GET_SIZE(arg))
			}
			*p = PyByteArray_AS_STRING(arg)[0]
		} else {
			return converterr("a byte string of length 1", arg)
		}
	case 'C': // unicode char
		p := va.next().(*int)
		if !PyUnicode_Check(arg) {
			return converterr("a unicode character", arg)
		}
		if PyUnicode_GET_LENGTH(asStr(arg)) != 1 {
			return convertcharerr("a unicode character",
				"a string", PyUnicode_GET_LENGTH(asStr(arg)))
		}
		*p = int(PyUnicode_READ_CHAR(asStr(arg), 0))
	case 'p': // boolean *p*redicate
		p := va.next().(*int)
		val := PyObject_IsTrue(ts, arg)
		if val > 0 {
			*p = 1
		} else if val == 0 {
			*p = 0
		} else {
			return errOccurred
		}
	case 's': // text string
		if f := formatAt(format, *pos); f == '*' || f == '#' {
			return converterr("(impossible<bad format char>)", arg)
		}
		p := va.next().(*string)
		if !PyUnicode_Check(arg) {
			return converterr("str", arg)
		}
		sarg, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(arg))
		if !ok {
			return converterr("(unicode conversion error)", arg)
		}
		if strings.IndexByte(sarg, 0) >= 0 {
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			return errOccurred
		}
		*p = sarg
	case 'S': // PyBytes object
		p := va.next().(*Value)
		if !PyBytes_Check(arg) {
			return converterr("bytes", arg)
		}
		*p = arg
	case 'U': // PyUnicode object
		p := va.next().(*Value)
		if !PyUnicode_Check(arg) {
			return converterr("str", arg)
		}
		*p = arg
	case 'O': // object
		switch formatAt(format, *pos) {
		case '!':
			t := va.next().(*TypeObject)
			p := va.next().(*Value)
			*pos++
			if !PyType_IsSubtype(Py_TYPE(arg), t) {
				return converterr(t.TpName, arg)
			}
			*p = arg
		case '&':
			convert := va.next().(func(ts *ThreadState, arg Value, addr any) int)
			addr := va.next()
			*pos++
			if convert(ts, arg, addr) == 0 {
				return converterr("(unspecified)", arg)
			}
		default:
			p := va.next().(*Value)
			*p = arg
		}
	default:
		return converterr("(impossible<bad format char>)", arg)
	}
	return ""
}

// PyArg_ParseTupleAndKeywords parses the tuple args and the dict kwds (nil
// for none) as format and kwlist say ("" in kwlist names a positional-only
// parameter).
func PyArg_ParseTupleAndKeywords(ts *ThreadState, args *TupleObject, kwds *DictObject, format string, kwlist []string, ptrs ...any) bool {
	if args == nil || format == "" || kwlist == nil {
		PyErr_BadInternalCall(ts)
		return false
	}
	return vgetargskeywords(ts, args, kwds, format, kwlist, &argsCursor{ptrs: ptrs})
}

// isEndOfFormat is IS_END_OF_FORMAT.
func isEndOfFormat(c byte) bool { return c == 0 || c == ';' || c == ':' }

// vgetargskeywords parses args and kwargs as format and kwlist say.
func vgetargskeywords(ts *ThreadState, args *TupleObject, kwargs *DictObject, format string, kwlist []string, va *argsCursor) bool {
	var levels [32]int
	min, max := math.MaxInt, math.MaxInt
	skip := false

	// grab the function name or custom error msg first (mutually exclusive)
	fname, customMsg := "", ""
	hasFname, hasCustomMsg := false, false
	if i := strings.IndexByte(format, ':'); i >= 0 {
		fname, hasFname = format[i+1:], true
	} else if i := strings.IndexByte(format, ';'); i >= 0 {
		customMsg, hasCustomMsg = format[i+1:], true
	}

	// scan kwlist and count the number of positional-only parameters
	pos := 0
	for pos < len(kwlist) && kwlist[pos] == "" {
		pos++
	}
	// scan kwlist and get greatest possible nbr of args
	l := pos
	for ; l < len(kwlist); l++ {
		if kwlist[l] == "" {
			PyErr_SetString(ts, PyExc_SystemError, "Empty keyword parameter name")
			return false
		}
	}

	nargs := len(args.ObItem)
	nkwargs := 0
	if kwargs != nil {
		nkwargs = PyDict_GET_SIZE(kwargs)
	}
	if nargs+nkwargs > l {
		// Adding "keyword" (when nargs == 0) prevents producing wrong error
		// messages in some special cases (see bpo-31229).
		kw := ""
		if nargs == 0 {
			kw = "keyword "
		}
		PyErr_Format(ts, PyExc_TypeError, "%.200s%s takes at most %d %sargument%s (%zd given)",
			orFunction(fname, hasFname), parens(hasFname), l, kw, plural(l), nargs+nkwargs)
		return false
	}

	// convert tuple args and keyword args in same loop, using kwlist to
	// drive process
	f := 0
	i := 0
	for ; i < l; i++ {
		if formatAt(format, f) == '|' {
			if min != math.MaxInt {
				PyErr_SetString(ts, PyExc_SystemError, "Invalid format string (| specified twice)")
				return false
			}
			min = i
			f++
			if max != math.MaxInt {
				PyErr_SetString(ts, PyExc_SystemError, "Invalid format string ($ before |)")
				return false
			}
		}
		if formatAt(format, f) == '$' {
			if max != math.MaxInt {
				PyErr_SetString(ts, PyExc_SystemError, "Invalid format string ($ specified twice)")
				return false
			}
			max = i
			f++
			if max < pos {
				PyErr_SetString(ts, PyExc_SystemError, "Empty parameter name after $")
				return false
			}
			if skip {
				// Now we know the minimal and the maximal numbers of
				// positional arguments and can raise an exception with
				// informative message (see below).
				break
			}
			if max < nargs {
				if max == 0 {
					PyErr_Format(ts, PyExc_TypeError, "%.200s%s takes no positional arguments",
						orFunction(fname, hasFname), parens(hasFname))
				} else {
					how := "exactly"
					if min != math.MaxInt {
						how = "at most"
					}
					PyErr_Format(ts, PyExc_TypeError, "%.200s%s takes %s %d positional argument%s (%zd given)",
						orFunction(fname, hasFname), parens(hasFname), how, max, plural(max), nargs)
				}
				return false
			}
		}
		if isEndOfFormat(formatAt(format, f)) {
			PyErr_Format(ts, PyExc_SystemError, "More keyword list entries (%d) than format specifiers (%d)", l, i)
			return false
		}
		if !skip {
			var currentArg Value
			if i < nargs {
				currentArg = args.ObItem[i]
			} else if nkwargs != 0 && i >= pos {
				if PyDict_GetItemStringRef(ts, kwargs.value(), kwlist[i], &currentArg) < 0 {
					return false
				}
				if !currentArg.IsNULL() {
					nkwargs--
				}
			}
			if !currentArg.IsNULL() {
				msg := convertitem(ts, currentArg, format, &f, va, levels[:])
				if msg != "" {
					seterror(ts, i+1, msg, levels[:], fname, hasFname, customMsg, hasCustomMsg)
					return false
				}
				continue
			}
			if i < min {
				if i < pos {
					skip = true
					// At that moment we still don't know the minimal and
					// the maximal numbers of positional arguments. Raising
					// an exception is deferred until we encounter | and $
					// or the end of the format.
				} else {
					PyErr_Format(ts, PyExc_TypeError, "%.200s%s missing required argument '%s' (pos %d)",
						orFunction(fname, hasFname), parens(hasFname), kwlist[i], i+1)
					return false
				}
			}
			// current code reports success when all required args
			// fulfilled and no keyword args left, with no further
			// validation. XXX Maybe skip this in debug build ?
			if nkwargs == 0 && !skip {
				return true
			}
		}
		// We are into optional args, skip through to any remaining keyword
		// args
		if msg := skipitem(format, &f, va); msg != "" {
			PyErr_Format(ts, PyExc_SystemError, "%s: '%s'", msg, format[f:])
			return false
		}
	}

	if skip {
		m := pos
		if min < m {
			m = min
		}
		how := "exactly"
		if m < i {
			how = "at least"
		}
		PyErr_Format(ts, PyExc_TypeError, "%.200s%s takes %s %d positional argument%s (%zd given)",
			orFunction(fname, hasFname), parens(hasFname), how, m, plural(m), nargs)
		return false
	}

	if c := formatAt(format, f); !isEndOfFormat(c) && c != '|' && c != '$' {
		PyErr_Format(ts, PyExc_SystemError, "more argument specifiers than keyword list entries (remaining format:'%s')", format[f:])
		return false
	}

	if nkwargs > 0 {
		// make sure there are no arguments given by name and position
		for i := pos; i < nargs; i++ {
			var currentArg Value
			if PyDict_GetItemStringRef(ts, kwargs.value(), kwlist[i], &currentArg) < 0 {
				return false
			}
			if !currentArg.IsNULL() {
				// arg present in tuple and in dict
				PyErr_Format(ts, PyExc_TypeError, "argument for %.200s%s given by name ('%s') and position (%d)",
					orFunction(fname, hasFname), parens(hasFname), kwlist[i], i+1)
				return false
			}
		}
		// make sure there are no extraneous keyword arguments
		j := 0
		var key Value
		for PyDict_Next(kwargs.value(), &j, &key, nil) {
			if !PyUnicode_Check(key) {
				PyErr_SetString(ts, PyExc_TypeError, "keywords must be strings")
				return false
			}
			match := false
			for i := pos; i < l; i++ {
				if PyUnicode_EqualToUTF8(key, kwlist[i]) {
					match = true
					break
				}
			}
			if !match {
				pykwlist := PyList_New(0)
				for _, kw := range kwlist[pos:l] {
					pykwlist.ObItem = append(pykwlist.ObItem, internedValue(ts, kw))
				}
				suggestionKeyword := _Py_CalculateSuggestions(ts, pykwlist.value(), key)
				if !suggestionKeyword.IsNULL() {
					PyErr_Format(ts, PyExc_TypeError, "%.200s%s got an unexpected keyword argument '%S'. Did you mean '%S'?",
						orThisFunction(fname, hasFname), parens(hasFname), key, suggestionKeyword)
				} else {
					PyErr_Format(ts, PyExc_TypeError, "%.200s%s got an unexpected keyword argument '%S'",
						orThisFunction(fname, hasFname), parens(hasFname), key)
				}
				return false
			}
		}
		// Something wrong happened. There are extraneous keyword
		// arguments, but we don't know what. And we don't bother.
		PyErr_Format(ts, PyExc_TypeError, "invalid keyword argument for %.200s%s",
			orThisFunction(fname, hasFname), parens(hasFname))
		return false
	}
	return true
}

// skipitem skips the format unit at format[*pos] and its pointers.
func skipitem(format string, pos *int, va *argsCursor) string {
	f := *pos
	c := formatAt(format, f)
	f++
	switch c {
	// codes that take a single data pointer as an argument (the type of
	// the pointer is irrelevant)
	case 'b', 'B', 'h', 'H', 'i', 'I', 'l', 'k', 'L', 'K', 'n', 'f', 'd', 'D', 'c', 'C', 'p', 'S', 'Y', 'U':
		va.next()
	case 's', 'z', 'y', 'w':
		va.next()
		if c == 'w' && formatAt(format, f) != '*' {
			// after 'w', only '*' is allowed
			return "impossible<bad format char>"
		}
		if formatAt(format, f) == '#' {
			va.next()
			f++
		} else if formatAt(format, f) == '*' {
			f++
		}
	case 'O': // object
		if formatAt(format, f) == '!' {
			f++
			va.next()
			va.next()
		} else if formatAt(format, f) == '&' {
			va.next()
			va.next()
			f++
		} else {
			va.next()
		}
	case '(': // bypass tuple, not handled at all previously
		for {
			if formatAt(format, f) == ')' {
				break
			}
			if isEndOfFormat(formatAt(format, f)) {
				return "Unmatched left paren in format string"
			}
			if msg := skipitem(format, &f, va); msg != "" {
				return msg
			}
		}
		f++
	case ')':
		return "Unmatched right paren in format string"
	default:
		return "impossible<bad format char>"
	}
	*pos = f
	return ""
}

// _PyArg_Parser describes the parameters of a function whose arguments
// _PyArg_UnpackKeywords parses (as Argument Clinic's generated code does).
type _PyArg_Parser struct {
	// keywords names the parameters; "" names a positional-only one.
	keywords []string
	fname    string

	once    sync.Once
	pos     int          // number of positional-only arguments
	kwtuple *TupleObject // tuple of keyword parameter names
}

// parser_init fills in the counts and the keyword tuple of parser, once.
// orochi: the keyword tuple holds strings of no interpreter, which every
// interpreter shares (they are immutable).
func parser_init(parser *_PyArg_Parser) {
	parser.once.Do(func() {
		pos := 0
		for pos < len(parser.keywords) && parser.keywords[pos] == "" {
			pos++
		}
		names := make([]Value, 0, len(parser.keywords)-pos)
		for _, k := range parser.keywords[pos:] {
			if k == "" {
				panic("orochi: empty keyword parameter name in the parser of " + parser.fname)
			}
			s := unicodeFromString(k)
			unicodeHash(s)
			names = append(names, s.value())
		}
		parser.pos = pos
		parser.kwtuple = tupleFromSlice(names)
	})
}

// find_keyword returns the value of the keyword argument key, or NULL.
func find_keyword(kwnames *TupleObject, kwstack []Value, key Value) Value {
	for i, kwname := range kwnames.ObItem {
		// kwname == key will normally find a match in since keyword keys
		// should be interned strings; if not retry below in a new loop.
		if Is(kwname, key) {
			return kwstack[i]
		}
	}
	for i, kwname := range kwnames.ObItem {
		if _PyUnicode_Equal(asStr(kwname), asStr(key)) {
			return kwstack[i]
		}
	}
	return NULL
}

// error_unexpected_keyword_arg raises the TypeError of a keyword argument
// that kwtuple does not name.
func error_unexpected_keyword_arg(ts *ThreadState, kwargs *DictObject, kwnames, kwtuple *TupleObject, fname string) {
	hasFname := fname != ""
	// make sure there are no extraneous keyword arguments
	j := 0
	for {
		var keyword Value
		if kwargs != nil {
			if !PyDict_Next(kwargs.value(), &j, &keyword, nil) {
				break
			}
		} else {
			if j >= len(kwnames.ObItem) {
				break
			}
			keyword = kwnames.ObItem[j]
			j++
		}
		if !PyUnicode_Check(keyword) {
			PyErr_SetString(ts, PyExc_TypeError, "keywords must be strings")
			return
		}
		match := PySequence_Contains(ts, kwtuple.value(), keyword)
		if match <= 0 {
			if match == 0 {
				kwlist := PySequence_List(ts, kwtuple.value())
				if kwlist.IsNULL() {
					return
				}
				suggestionKeyword := _Py_CalculateSuggestions(ts, kwlist, keyword)
				if !suggestionKeyword.IsNULL() {
					PyErr_Format(ts, PyExc_TypeError, "%.200s%s got an unexpected keyword argument '%S'. Did you mean '%S'?",
						orThisFunction(fname, hasFname), parens(hasFname), keyword, suggestionKeyword)
				} else {
					PyErr_Format(ts, PyExc_TypeError, "%.200s%s got an unexpected keyword argument '%S'",
						orThisFunction(fname, hasFname), parens(hasFname), keyword)
				}
			}
			return
		}
	}
	// Something wrong happened. There are extraneous keyword arguments,
	// but we don't know what. And we don't bother.
	PyErr_Format(ts, PyExc_TypeError, "invalid keyword argument for %.200s%s",
		orThisFunction(fname, hasFname), parens(hasFname))
}

// _PyArg_UnpackKeywords puts the arguments args[:nargs] and the keyword
// arguments (kwargs, or kwnames with their values after args[:nargs]) in
// the order of parser's parameters. It returns args itself when it can
// (the fast path), else buf filled in, with NULL for a parameter that got
// no argument; it returns nil with an exception set on error.
func _PyArg_UnpackKeywords(ts *ThreadState, args []Value, nargs int, kwargs *DictObject, kwnames *TupleObject,
	parser *_PyArg_Parser, minpos, maxpos, minkw int, varpos bool, buf []Value) []Value {
	reqlimit := minpos
	if minkw != 0 {
		reqlimit = maxpos + minkw
	}
	if parser == nil {
		PyErr_BadInternalCall(ts)
		return nil
	}
	if args == nil && nargs == 0 {
		args = buf
		// orochi: nil is the error result here, so an empty buf stands
		// for C's argsbuf, which is never NULL.
		if args == nil {
			args = []Value{}
		}
	}
	parser_init(parser)
	kwtuple := parser.kwtuple
	posonly := parser.pos
	minposonly := min(posonly, minpos)
	maxargs := posonly + len(kwtuple.ObItem)
	fname, hasFname := parser.fname, parser.fname != ""

	var nkwargs int
	var kwstack []Value
	if kwargs != nil {
		nkwargs = PyDict_GET_SIZE(kwargs)
	} else if kwnames != nil {
		nkwargs = len(kwnames.ObItem)
		kwstack = args[nargs:]
	}
	if nkwargs == 0 && minkw == 0 && minpos <= nargs && (varpos || nargs <= maxpos) {
		// Fast path.
		return args
	}
	if !varpos && nargs+nkwargs > maxargs {
		// Adding "keyword" (when nargs == 0) prevents producing wrong error
		// messages in some special cases (see bpo-31229).
		kw := ""
		if nargs == 0 {
			kw = "keyword "
		}
		PyErr_Format(ts, PyExc_TypeError, "%.200s%s takes at most %d %sargument%s (%zd given)",
			orFunction(fname, hasFname), parens(hasFname), maxargs, kw, plural(maxargs), nargs+nkwargs)
		return nil
	}
	if !varpos && nargs > maxpos {
		if maxpos == 0 {
			PyErr_Format(ts, PyExc_TypeError, "%.200s%s takes no positional arguments",
				orFunction(fname, hasFname), parens(hasFname))
		} else {
			how := "exactly"
			if minpos < maxpos {
				how = "at most"
			}
			PyErr_Format(ts, PyExc_TypeError, "%.200s%s takes %s %d positional argument%s (%zd given)",
				orFunction(fname, hasFname), parens(hasFname), how, maxpos, plural(maxpos), nargs)
		}
		return nil
	}
	if nargs < minposonly {
		how := "exactly"
		if varpos || minposonly < maxpos {
			how = "at least"
		}
		PyErr_Format(ts, PyExc_TypeError, "%.200s%s takes %s %d positional argument%s (%zd given)",
			orFunction(fname, hasFname), parens(hasFname), how, minposonly, plural(minposonly), nargs)
		return nil
	}
	if varpos {
		nargs = min(maxpos, nargs)
	}
	// copy tuple args
	copy(buf, args[:nargs])

	// copy keyword args using kwtuple to drive process
	for i := max(nargs, posonly); i < maxargs; i++ {
		var currentArg Value
		if nkwargs != 0 {
			keyword := kwtuple.ObItem[i-posonly]
			if kwargs != nil {
				if PyDict_GetItemRef(ts, kwargs.value(), keyword, &currentArg) < 0 {
					return nil
				}
			} else {
				currentArg = find_keyword(kwnames, kwstack, keyword)
			}
		} else if i >= reqlimit {
			break
		}
		buf[i] = currentArg
		if !currentArg.IsNULL() {
			nkwargs--
		} else if i < minpos || (maxpos <= i && i < reqlimit) {
			// Less arguments than required
			keyword := kwtuple.ObItem[i-posonly]
			PyErr_Format(ts, PyExc_TypeError, "%.200s%s missing required argument '%U' (pos %d)",
				orFunction(fname, hasFname), parens(hasFname), keyword, i+1)
			return nil
		}
	}

	if nkwargs > 0 {
		// make sure there are no arguments given by name and position
		for i := posonly; i < nargs; i++ {
			var currentArg Value
			keyword := kwtuple.ObItem[i-posonly]
			if kwargs != nil {
				if PyDict_GetItemRef(ts, kwargs.value(), keyword, &currentArg) < 0 {
					return nil
				}
			} else {
				currentArg = find_keyword(kwnames, kwstack, keyword)
			}
			if !currentArg.IsNULL() {
				// arg present in tuple and in dict
				PyErr_Format(ts, PyExc_TypeError, "argument for %.200s%s given by name ('%U') and position (%d)",
					orFunction(fname, hasFname), parens(hasFname), keyword, i+1)
				return nil
			}
		}
		error_unexpected_keyword_arg(ts, kwargs, kwnames, kwtuple, fname)
		return nil
	}
	return buf
}

// _PyArg_UnpackKeywordsTo is _PyArg_UnpackKeywords storing the argument of
// each parameter through out (NULL for one that got none), as the code
// Argument Clinic generates does with its result.
func _PyArg_UnpackKeywordsTo(ts *ThreadState, parser *_PyArg_Parser, args []Value, nargs int, kwargs *DictObject, kwnames *TupleObject,
	minpos, maxpos, minkw int, out ...*Value) bool {
	buf := make([]Value, len(out))
	fastargs := _PyArg_UnpackKeywords(ts, args, nargs, kwargs, kwnames, parser, minpos, maxpos, minkw, false, buf)
	if fastargs == nil {
		return false
	}
	for i, p := range out {
		if i < len(fastargs) {
			*p = fastargs[i]
		}
	}
	return true
}

// _PyArg_CheckPositional checks that a function named name (or an unpacked
// tuple, when name is "") got between min and max positional arguments.
func _PyArg_CheckPositional(ts *ThreadState, name string, nargs, min, max int) bool {
	if nargs < min {
		how := "at least "
		if min == max {
			how = ""
		}
		if name != "" {
			PyErr_Format(ts, PyExc_TypeError, "%.200s expected %s%zd argument%s, got %zd",
				name, how, min, plural(min), nargs)
		} else {
			PyErr_Format(ts, PyExc_TypeError, "unpacked tuple should have %s%zd element%s, but has %zd",
				how, min, plural(min), nargs)
		}
		return false
	}
	if nargs == 0 {
		return true
	}
	if nargs > max {
		how := "at most "
		if min == max {
			how = ""
		}
		if name != "" {
			PyErr_Format(ts, PyExc_TypeError, "%.200s expected %s%zd argument%s, got %zd",
				name, how, max, plural(max), nargs)
		} else {
			PyErr_Format(ts, PyExc_TypeError, "unpacked tuple should have %s%zd element%s, but has %zd",
				how, max, plural(max), nargs)
		}
		return false
	}
	return true
}

// PyArg_UnpackTuple stores the items of args through out, checking that
// there are between min and max of them.
func PyArg_UnpackTuple(ts *ThreadState, args *TupleObject, name string, min, max int, out ...*Value) bool {
	return _PyArg_UnpackStack(ts, args.ObItem, name, min, max, out...)
}

// _PyArg_UnpackStack stores the arguments args through out, checking that
// there are between min and max of them.
func _PyArg_UnpackStack(ts *ThreadState, args []Value, name string, min, max int, out ...*Value) bool {
	if !_PyArg_CheckPositional(ts, name, len(args), min, max) {
		return false
	}
	for i, a := range args {
		*out[i] = a
	}
	return true
}

// _PyArg_NoKeywords raises TypeError and returns false if kwargs (of a type
// constructor that doesn't take keyword args) is not empty.
func _PyArg_NoKeywords(ts *ThreadState, funcname string, kwargs *DictObject) bool {
	if kwargs == nil {
		return true
	}
	if PyDict_GET_SIZE(kwargs) == 0 {
		return true
	}
	PyErr_Format(ts, PyExc_TypeError, "%.200s() takes no keyword arguments", funcname)
	return false
}

// _PyArg_NoPositional raises TypeError and returns false if args is not
// empty.
func _PyArg_NoPositional(ts *ThreadState, funcname string, args *TupleObject) bool {
	if args == nil || len(args.ObItem) == 0 {
		return true
	}
	PyErr_Format(ts, PyExc_TypeError, "%.200s() takes no positional arguments", funcname)
	return false
}

// _PyArg_NoKwnames raises TypeError and returns false if kwnames (of a
// vectorcall) is not empty.
func _PyArg_NoKwnames(ts *ThreadState, funcname string, kwnames *TupleObject) bool {
	if kwnames == nil || len(kwnames.ObItem) == 0 {
		return true
	}
	PyErr_Format(ts, PyExc_TypeError, "%s() takes no keyword arguments", funcname)
	return false
}
