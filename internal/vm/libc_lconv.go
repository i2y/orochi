// The numeric part of the C library's struct lconv, which the formatting of
// numbers reads on every platform (see libc_locale.go).

package vm

// libc_lc_numeric are the fields of struct lconv that the LC_NUMERIC locale
// sets, in the encoding of that locale. grouping is C's string without its
// NUL; a byte that is C's CHAR_MAX, which ends it, is CHAR_MAX here on every
// platform.
type libc_lc_numeric struct {
	decimal_point string
	thousands_sep string
	grouping      string
}

// libc_C_numeric is the LC_NUMERIC of the C locale.
var libc_C_numeric = libc_lc_numeric{decimal_point: "."}
