// Translated from CPython 3.14.6 Include/pyctype.h and Python/pyctype.c:
// the locale-independent character classes of bytes.
//
// orochi: C's macros index _Py_ctype_table, whose classes are ASCII's;
// these compare the byte with the ranges the table gives the class.
// Py_ISSPACE and Py_ISDIGIT are in pystrtod.go, Py_ISALNUM, Py_TOLOWER and
// Py_TOUPPER in unicode_codecs.go.

package vm

// Py_ISLOWER reports whether c is an ASCII lowercase letter (PY_CTF_LOWER).
func Py_ISLOWER(c byte) bool { return 'a' <= c && c <= 'z' }

// Py_ISUPPER reports whether c is an ASCII uppercase letter (PY_CTF_UPPER).
func Py_ISUPPER(c byte) bool { return 'A' <= c && c <= 'Z' }

// Py_ISALPHA reports whether c is an ASCII letter (PY_CTF_ALPHA).
func Py_ISALPHA(c byte) bool { return Py_ISLOWER(c) || Py_ISUPPER(c) }

// Py_ISXDIGIT reports whether c is an ASCII hexadecimal digit
// (PY_CTF_XDIGIT).
func Py_ISXDIGIT(c byte) bool {
	return '0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F'
}
