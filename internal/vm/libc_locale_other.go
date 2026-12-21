//go:build !darwin && !linux

// The locale of the C library (libc_locale.go) on the platforms other than
// darwin and linux. orochi does not emulate their C library's: the
// categories other than LC_CTYPE are those of the C locale, and there is no
// _locale module, so locale.py uses its emulation of the C locale.

package vm

// The categories of <locale.h> (Windows').
const (
	LC_ALL     lc_category = 0
	LC_COLLATE lc_category = 1
	LC_CTYPE   lc_category = 2
)

// libc_locale_state is the C library's locale of a run.
type libc_locale_state struct{}

func libc_dotsep_as_utf8(ts *ThreadState, s string) (string, bool) { return s, true }

// libc_localeconv_numeric returns the LC_NUMERIC part of localeconv(), nil
// in the C locale.
func libc_localeconv_numeric(ts *ThreadState) *libc_lc_numeric { return nil }

func _Py_GetLocaleconvNumeric(ts *ThreadState, lc *libc_lc_numeric, decimal_point, thousands_sep *Value) int {
	*decimal_point = PyUnicode_FromString(lc.decimal_point)
	*thousands_sep = PyUnicode_FromString(lc.thousands_sep)
	return 0
}
