//go:build testcapi

// Translates Py_BuildValue of Python/modsupport.c of CPython 3.15.3, which
// only the test modules use: orochi's own code makes its tuples and dicts
// with PyTuple_Pack and PyDict_SetItem.
//
// orochi: C's va_list is a slice of values, consumed in order: a Value for
// O, S and N, a func(ts *ThreadState, arg any) Value and its argument for
// O&, a Go integer of any type for the integer units, c, C and p, a float64
// for d and f, a Py_complex for D, and a string or a cstring (cstring{} for
// NULL) for s, z, U and y (with an int after it for a #). The unit u, of a
// wchar_t string, is left out: Go has no such type.

package vm

import (
	"fmt"
	"strings"
)

// buildValueArgs is C's va_list and the rest of the format (*p_format).
type buildValueArgs struct {
	format string
	args   []any
}

func (a *buildValueArgs) next() any {
	v := a.args[0]
	a.args = a.args[1:]
	return v
}

// char returns **p_format, 0 at the end of the format.
func (a *buildValueArgs) char() byte { return formatAt(a.format, 0) }

// integer returns the next argument, an integer, as C's long.
func (a *buildValueArgs) integer() int64 {
	switch v := a.next().(type) {
	case int:
		return int64(v)
	case int8:
		return int64(v)
	case int16:
		return int64(v)
	case int32:
		return int64(v)
	case int64:
		return v
	case uint8:
		return int64(v)
	case uint16:
		return int64(v)
	case uint32:
		return int64(v)
	case uint64:
		return int64(v)
	case bool:
		return int64(b2i(v))
	default:
		panic(fmt.Sprintf("orochi: Py_BuildValue: a %T for an integer unit", v))
	}
}

/* Helper for mkvalue() to scan the length of a format */

func buildvalue_countformat(ts *ThreadState, format string, endchar byte) int {
	count := 0
	level := 0
	i := 0
	for level > 0 || formatAt(format, i) != endchar {
		switch formatAt(format, i) {
		case 0:
			/* Premature end */
			PyErr_SetString(ts, PyExc_SystemError,
				"unmatched paren in format")
			return -1
		case '(', '[', '{':
			if level == 0 {
				count++
			}
			level++
		case ')', ']', '}':
			level--
		case '#', '&', ',', ':', ' ', '\t':
		default:
			if level == 0 {
				count++
			}
		}
		i++
	}
	return count
}

/* Generic function to create a value -- the inverse of getargs() */
/* After an original idea and first implementation by Steven Miale */

func buildvalue_check_end(ts *ThreadState, va *buildValueArgs, endchar byte) bool {
	f := va.format
	for formatAt(f, 0) != endchar {
		if c := formatAt(f, 0); c != ' ' && c != '\t' && c != ',' && c != ':' {
			PyErr_SetString(ts, PyExc_SystemError,
				"Unmatched paren in format")
			return false
		}
		f = f[1:]
	}
	if endchar != 0 {
		f = f[1:]
	}
	va.format = f
	return true
}

func buildvalue_do_ignore(ts *ThreadState, va *buildValueArgs, endchar byte, n int) {
	for i := 0; i < n; i++ {
		exc := PyErr_GetRaisedException(ts)
		buildvalue_do_mkvalue(ts, va)
		PyErr_SetRaisedException(ts, exc)
	}
	buildvalue_check_end(ts, va, endchar)
}

func buildvalue_do_mkdict(ts *ThreadState, va *buildValueArgs, endchar byte, n int) Value {
	if n < 0 {
		return NULL
	}
	if n%2 != 0 {
		PyErr_SetString(ts, PyExc_SystemError,
			"Bad dict format")
		buildvalue_do_ignore(ts, va, endchar, n)
		return NULL
	}
	d := PyDict_New()
	for i := 0; i < n; i += 2 {
		k := buildvalue_do_mkvalue(ts, va)
		if k.IsNULL() {
			buildvalue_do_ignore(ts, va, endchar, n-i-1)
			return NULL
		}
		v := buildvalue_do_mkvalue(ts, va)
		if v.IsNULL() || PyDict_SetItem(ts, d, k, v) < 0 {
			buildvalue_do_ignore(ts, va, endchar, n-i-2)
			return NULL
		}
	}
	if !buildvalue_check_end(ts, va, endchar) {
		return NULL
	}
	return d
}

// buildvalue_items makes the n values up to endchar, for do_mklist and
// do_mktuple of C, which differ only in the type of what they fill.
func buildvalue_items(ts *ThreadState, va *buildValueArgs, endchar byte, n int) ([]Value, bool) {
	if n < 0 {
		return nil, false
	}
	items := make([]Value, n)
	for i := 0; i < n; i++ {
		w := buildvalue_do_mkvalue(ts, va)
		if w.IsNULL() {
			buildvalue_do_ignore(ts, va, endchar, n-i-1)
			return nil, false
		}
		items[i] = w
	}
	return items, buildvalue_check_end(ts, va, endchar)
}

func buildvalue_do_mklist(ts *ThreadState, va *buildValueArgs, endchar byte, n int) Value {
	items, ok := buildvalue_items(ts, va, endchar, n)
	if !ok {
		return NULL
	}
	v := PyList_New(0)
	for _, item := range items {
		if PyList_Append(ts, valueOf(v), item) < 0 {
			return NULL
		}
	}
	return valueOf(v)
}

func buildvalue_do_mktuple(ts *ThreadState, va *buildValueArgs, endchar byte, n int) Value {
	items, ok := buildvalue_items(ts, va, endchar, n)
	if !ok {
		return NULL
	}
	return PyTuple_Pack(items...)
}

// buildvalue_string returns the string argument of s or y, and whether it
// is not NULL.
func buildvalue_string(va *buildValueArgs) (string, bool) {
	var s string
	ok := true
	switch v := va.next().(type) {
	case string:
		s = v
	case cstring:
		s, ok = v.s, !v.isNULL()
	default:
		panic(fmt.Sprintf("orochi: Py_BuildValue: a %T for a string unit", v))
	}
	n := -1
	if va.char() == '#' {
		va.format = va.format[1:]
		n = int(va.integer())
	}
	if !ok {
		return "", false
	}
	if n < 0 {
		if i := strings.IndexByte(s, 0); i >= 0 {
			s = s[:i]
		}
		return s, true
	}
	return s[:n], true
}

func buildvalue_do_mkvalue(ts *ThreadState, va *buildValueArgs) Value {
	for {
		c := va.char()
		if c != 0 {
			va.format = va.format[1:]
		}
		switch c {
		case '(':
			return buildvalue_do_mktuple(ts, va, ')', buildvalue_countformat(ts, va.format, ')'))
		case '[':
			return buildvalue_do_mklist(ts, va, ']', buildvalue_countformat(ts, va.format, ']'))
		case '{':
			return buildvalue_do_mkdict(ts, va, '}', buildvalue_countformat(ts, va.format, '}'))
		case 'b', 'B', 'h', 'i':
			return PyLong_FromLong(int64(int32(va.integer())))
		case 'H', 'I':
			return PyLong_FromUnsignedLong(uint64(uint32(va.integer())))
		case 'n', 'l', 'L':
			return PyLong_FromLong(va.integer())
		case 'k', 'K':
			return PyLong_FromUnsignedLong(uint64(va.integer()))
		case 'f', 'd':
			return PyFloat_FromDouble(va.next().(float64))
		case 'D':
			return PyComplex_FromCComplex(va.next().(Py_complex))
		case 'c':
			return PyBytes_FromStringAndSize(string([]byte{byte(va.integer())}))
		case 'C':
			return PyUnicode_FromOrdinal(ts, rune(int32(va.integer())))
		case 'p':
			return PyBool_FromLong(int32(va.integer()) != 0)
		case 's', 'z', 'U': /* XXX deprecated alias */
			s, ok := buildvalue_string(va)
			if !ok {
				return Py_None
			}
			return PyUnicode_DecodeUTF8(ts, s, cstring{})
		case 'y':
			s, ok := buildvalue_string(va)
			if !ok {
				return Py_None
			}
			return PyBytes_FromStringAndSize(s)
		case 'N', 'S', 'O':
			if va.char() == '&' {
				fn := va.next().(func(ts *ThreadState, arg any) Value)
				arg := va.next()
				va.format = va.format[1:]
				return fn(ts, arg)
			}
			v := va.next().(Value)
			if v.IsNULL() && PyErr_Occurred(ts) == nil {
				/* If a NULL was passed
				 * because a call that should
				 * have constructed a value
				 * failed, that's OK, and we
				 * pass the error on; but if
				 * no error occurred it's not
				 * clear that the caller knew
				 * what she was doing. */
				PyErr_SetString(ts, PyExc_SystemError,
					"NULL object passed to Py_BuildValue")
			}
			return v
		case ':', ',', ' ', '\t':
		default:
			PyErr_SetString(ts, PyExc_SystemError,
				"bad format char passed to Py_BuildValue")
			return NULL
		}
	}
}

// Py_BuildValue makes a value from args as format says.
func Py_BuildValue(ts *ThreadState, format string, args ...any) Value {
	n := buildvalue_countformat(ts, format, 0)
	if n < 0 {
		return NULL
	}
	if n == 0 {
		return Py_None
	}
	va := &buildValueArgs{format: format, args: args}
	if n == 1 {
		return buildvalue_do_mkvalue(ts, va)
	}
	return buildvalue_do_mktuple(ts, va, 0, n)
}
