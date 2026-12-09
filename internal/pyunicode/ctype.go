package pyunicode

// The character types and case mappings of Objects/unicodectype.c that
// str's methods use, under the names of the Py_UNICODE_IS* and
// Py_UNICODE_TO* macros of Include/cpython/unicodeobject.h.

// IsLowercase reports whether r is lowercase (Py_UNICODE_ISLOWER).
func IsLowercase(r rune) bool { return _PyUnicode_IsLowercase(r) }

// IsUppercase reports whether r is uppercase (Py_UNICODE_ISUPPER).
func IsUppercase(r rune) bool { return _PyUnicode_IsUppercase(r) }

// IsTitlecase reports whether r is titlecase (Py_UNICODE_ISTITLE).
func IsTitlecase(r rune) bool { return _PyUnicode_IsTitlecase(r) }

// IsLinebreak reports whether r breaks lines (Py_UNICODE_ISLINEBREAK).
func IsLinebreak(r rune) bool { return _PyUnicode_IsLinebreak(r) }

// IsDecimalDigit reports whether r is a decimal digit (Py_UNICODE_ISDECIMAL).
func IsDecimalDigit(r rune) bool { return _PyUnicode_IsDecimalDigit(r) }

// IsDigit reports whether r is a digit (Py_UNICODE_ISDIGIT).
func IsDigit(r rune) bool { return _PyUnicode_IsDigit(r) }

// IsNumeric reports whether r is numeric (Py_UNICODE_ISNUMERIC).
func IsNumeric(r rune) bool { return _PyUnicode_IsNumeric(r) }

// IsAlpha reports whether r is alphabetic (Py_UNICODE_ISALPHA).
func IsAlpha(r rune) bool { return _PyUnicode_IsAlpha(r) }

// IsCased reports whether r is cased (_PyUnicode_IsCased).
func IsCased(r rune) bool { return _PyUnicode_IsCased(r) }

// IsCaseIgnorable reports whether r is case-ignorable
// (_PyUnicode_IsCaseIgnorable).
func IsCaseIgnorable(r rune) bool { return _PyUnicode_IsCaseIgnorable(r) }

// ToLowercase returns the simple lowercase mapping of r (Py_UNICODE_TOLOWER).
func ToLowercase(r rune) rune { return _PyUnicode_ToLowercase(r) }

// ToUppercase returns the simple uppercase mapping of r (Py_UNICODE_TOUPPER).
func ToUppercase(r rune) rune { return _PyUnicode_ToUppercase(r) }

// ToTitlecase returns the simple titlecase mapping of r (Py_UNICODE_TOTITLE).
func ToTitlecase(r rune) rune { return _PyUnicode_ToTitlecase(r) }

// ToDigit returns the digit value of r, or -1 (Py_UNICODE_TODIGIT).
func ToDigit(r rune) int { return _PyUnicode_ToDigit(r) }

// ToNumeric returns the numeric value of r, or -1.0 (Py_UNICODE_TONUMERIC).
func ToNumeric(r rune) float64 { return _PyUnicode_ToNumeric(r) }

// ToLowerFull stores the full lowercase mapping of r in res, which holds 3
// code points, and returns how many there are (_PyUnicode_ToLowerFull).
func ToLowerFull(r rune, res []rune) int { return _PyUnicode_ToLowerFull(r, res) }

// ToTitleFull stores the full titlecase mapping of r in res
// (_PyUnicode_ToTitleFull).
func ToTitleFull(r rune, res []rune) int { return _PyUnicode_ToTitleFull(r, res) }

// ToUpperFull stores the full uppercase mapping of r in res
// (_PyUnicode_ToUpperFull).
func ToUpperFull(r rune, res []rune) int { return _PyUnicode_ToUpperFull(r, res) }

// ToFoldedFull stores the full case folding of r in res
// (_PyUnicode_ToFoldedFull).
func ToFoldedFull(r rune, res []rune) int { return _PyUnicode_ToFoldedFull(r, res) }

// GetName returns the name of the code point code, the getname of the
// _PyUnicode_Name_CAPI (capi_getucname of Modules/unicodedata.c): with
// withAliasAndSeq, the code points of the private use area that stand for
// the aliases and the named sequences have their names too.
func GetName(code rune, withAliasAndSeq bool) (string, bool) {
	buffer := make([]byte, 256) // the char buffer[256] of PyCodec_NameReplaceErrors (NAME_MAXLEN)
	if !capi_getucname(code, buffer, withAliasAndSeq) {
		return "", false
	}
	return cString(buffer), true
}
