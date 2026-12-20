//go:build !darwin && !linux

// The functions of the C library that sre_isalnum, sre_tolower and
// sre_toupper of Modules/_sre/sre.c of CPython 3.15.3 call (sre.go), on
// the platforms other than darwin and linux: isalnum(), tolower() and
// toupper() (btowc(), iswalnum(), towlower() and towupper() for
// USE_CTYPE_WINT_T, which is defined on darwin only).
//
// orochi: orochi does not model the C library's locales on these
// platforms (fileutils.go is darwin's and linux's), so these are the C
// locale's: ASCII's classes and case maps below 128, no class from 128 up,
// where the case maps leave the values as they are. CPython sets LC_CTYPE
// from the environment at start-up, and a locale of the user's code page
// has classes and case maps of its own from 128 up.

package vm

// sre_ctype is the C library's LC_CTYPE locale that a match reads
// (SRE_STATE.ctype): the C locale.
type sre_ctype = struct{}

// sre_get_ctype returns the C library's LC_CTYPE locale (see above).
func sre_get_ctype(ts *ThreadState) sre_ctype {
	return sre_ctype{}
}

// sre_libc_WEOF is WEOF, ((wint_t)-1).
const sre_libc_WEOF = -1

// sre_libc_btowc is btowc(c) in the C locale, c being the value of an
// unsigned char.
func sre_libc_btowc(ctype sre_ctype, c int) int32 {
	if c < 0x80 {
		return int32(c)
	}
	return sre_libc_WEOF
}

// sre_libc_iswalnum is iswalnum(wc) in the C locale.
func sre_libc_iswalnum(ctype sre_ctype, wc int32) bool {
	return 0 <= wc && wc < 0x80 && Py_ISALNUM(byte(wc))
}

// sre_libc_towlower is towlower(wc) in the C locale.
func sre_libc_towlower(ctype sre_ctype, wc int32) int32 {
	if 0 <= wc && wc < 0x80 {
		return int32(Py_TOLOWER(byte(wc)))
	}
	return wc
}

// sre_libc_towupper is towupper(wc) in the C locale.
func sre_libc_towupper(ctype sre_ctype, wc int32) int32 {
	if 0 <= wc && wc < 0x80 {
		return int32(Py_TOUPPER(byte(wc)))
	}
	return wc
}

// sre_libc_isalnum is isalnum(c) in the C locale, c being the value of an
// unsigned char.
func sre_libc_isalnum(ctype sre_ctype, c int) bool {
	return c < 0x80 && Py_ISALNUM(byte(c))
}

// sre_libc_tolower is tolower(c) in the C locale, c being the value of an
// unsigned char.
func sre_libc_tolower(ctype sre_ctype, c int) int {
	if c < 0x80 {
		return int(Py_TOLOWER(byte(c)))
	}
	return c
}

// sre_libc_toupper is toupper(c) in the C locale, c being the value of an
// unsigned char.
func sre_libc_toupper(ctype sre_ctype, c int) int {
	if c < 0x80 {
		return int(Py_TOUPPER(byte(c)))
	}
	return c
}
