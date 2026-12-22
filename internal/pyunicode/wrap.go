// Exported generalized-UTF-8 adapters for Modules/unicodedata.c and the
// _PyUnicode_Name_CAPI use in Objects/unicodeobject.c of CPython 3.15.3.

package pyunicode

import (
	"errors"

	"github.com/i2y/orochi/internal/gutf8"
)

func gutf8Runes(s string) ([]rune, error) {
	if !gutf8.ValidString(s) {
		return nil, errors.New("invalid generalized UTF-8")
	}
	out := make([]rune, 0, len(s))
	for len(s) != 0 {
		r, size := gutf8.DecodeRuneInString(s)
		out = append(out, r)
		s = s[size:]
	}
	return out, nil
}

func gutf8String(rs []rune) string {
	out := make([]byte, 0, len(rs)*3)
	for _, r := range rs {
		out = gutf8.AppendRune(out, r)
	}
	return string(out)
}

// NormalizeString is unicodedata.normalize for form "NFC", "NFKC", "NFD" or
// "NFKD", over generalized UTF-8.
func NormalizeString(form, s string) (string, error) {
	// orochi: validate the form before the empty-string special case, as this
	// exported contract requires every invalid form to be an error. CPython's
	// implementation returns the empty string before validating form.
	switch form {
	case "NFC", "NFKC", "NFD", "NFKD":
	default:
		return "", errInvalidNormalizationForm
	}
	rs, err := gutf8Runes(s)
	if err != nil {
		return "", err
	}
	out, err := unicodedata_UCD_normalize_impl(nil, form, rs)
	if err != nil {
		return "", err
	}
	return gutf8String(out), nil
}

// LookupName is the name C API's getcode as a string literal's \N{name} uses
// it: aliases are accepted, and named sequences only when namedSequences is true.
func LookupName(name string, namedSequences bool) (rune, bool) {
	return capi_getcode(name, len(name), namedSequences)
}

// Name is unicodedata.name without a default, for the current Unicode database.
func Name(r rune) (string, bool) {
	return unicodedata_UCD_name_impl(nil, r)
}
