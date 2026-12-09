// Package pyunicode is CPython 3.14.6's Unicode database (Unicode 16.0.0):
// the character types of Objects/unicodectype.c and the unicodedata module
// of Modules/unicodedata.c, with their tables generated from CPython's
// headers by tools/ucdgen. Go's unicode package is newer (Unicode 17), so
// everything that must agree with CPython uses these.
package pyunicode

// IsXIDStart reports whether r has the XID_Start property. The underscore
// is not part of XID_Start; identifiers special-case it.
func IsXIDStart(r rune) bool { return _PyUnicode_IsXidStart(r) }

// IsXIDContinue reports whether r has the XID_Continue property.
func IsXIDContinue(r rune) bool { return _PyUnicode_IsXidContinue(r) }

// IsPrintable reports whether chr(r).isprintable() is true.
func IsPrintable(r rune) bool { return _PyUnicode_IsPrintable(r) }

// IsWhitespace reports whether chr(r).isspace() is true
// (Py_UNICODE_ISSPACE).
func IsWhitespace(r rune) bool { return _PyUnicode_IsWhitespace(r) }

// ToDecimalDigit returns the decimal value of r, or -1 when r is not a
// decimal digit (Py_UNICODE_TODECIMAL).
func ToDecimalDigit(r rune) int { return _PyUnicode_ToDecimalDigit(r) }
