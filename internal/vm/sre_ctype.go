//go:build darwin || linux

// The functions of the C library that sre_isalnum, sre_tolower and
// sre_toupper of Modules/_sre/sre.c of CPython 3.14.6 call (sre.go):
// btowc(), iswalnum(), towlower() and towupper() of Apple's Libc on darwin
// (USE_CTYPE_WINT_T), isalnum(), tolower() and toupper() of glibc on linux.
// They read the C library's LC_CTYPE locale, which is the run's in orochi
// (libc_current_ctype in fileutils.go).
//
// orochi: sre.c calls them for the values 0 to 255 only. libc_ctype holds
// what the C library's conversions need, not the tables of classes and
// case maps of a locale, so these follow the tables of the C locale for
// every locale:
//   - 0 to 127 have the classes and case maps of ASCII. So they do in the
//     locales of both C libraries, except two of Apple's, kk_KZ.PT154 and
//     zh_HK.Big5HKSCS, whose case maps of the letters are broken (A lowers
//     to z, a uppers to Z, and the other letters map to themselves).
//   - btowc() of a byte from 128 up returns the wide character of its
//     value where the locale's encoding is NONE (libc_enc_bytes: Apple's C
//     locale and its single-byte locales), and WEOF where the byte is no
//     character of the encoding: ASCII, UTF-8, and here the multibyte
//     encodings that orochi does not translate (libc_enc_unsupported),
//     where Apple's Libc makes some such bytes characters (the katakana of
//     Shift JIS, 0x80 and 0xFF of GBK).
//   - WEOF has no class, and towlower() and towupper() return it.
//   - From 128 to 255, the C locales of both C libraries and glibc's UTF-8
//     locales have no class, and their case maps leave the values as they
//     are; so do they here in every locale, where the single-byte locales
//     (ISO-8859-1, KOI8-R and the others) and some multibyte ones have
//     classes and case maps of their own (the letters of the code page),
//     which libc_ctype would have to carry.

package vm

// sre_ctype is the C library's LC_CTYPE locale that a match reads
// (SRE_STATE.ctype).
type sre_ctype = *libc_ctype

// sre_get_ctype returns the C library's LC_CTYPE locale of the run of ts.
func sre_get_ctype(ts *ThreadState) sre_ctype {
	if ts.sreCtype == nil {
		ts.sreCtype = libc_current_ctype(ts)
	}
	return ts.sreCtype
}

// sre_libc_WEOF is WEOF of Apple's Libc, ((wint_t)-1), wint_t being an
// int.
const sre_libc_WEOF = -1

// sre_libc_btowc is btowc(c) of Apple's Libc, c being the value of an
// unsigned char: the wide character of the byte c in the locale ctype, or
// WEOF (see above).
func sre_libc_btowc(ctype sre_ctype, c int) int32 {
	if c < 0x80 || ctype.enc == libc_enc_bytes {
		return int32(c)
	}
	return sre_libc_WEOF
}

// sre_libc_iswalnum is iswalnum(wc) of Apple's Libc in the locale ctype
// (see above).
func sre_libc_iswalnum(ctype sre_ctype, wc int32) bool {
	return 0 <= wc && wc < 0x80 && Py_ISALNUM(byte(wc))
}

// sre_libc_towlower is towlower(wc) of Apple's Libc in the locale ctype
// (see above).
func sre_libc_towlower(ctype sre_ctype, wc int32) int32 {
	if 0 <= wc && wc < 0x80 {
		return int32(Py_TOLOWER(byte(wc)))
	}
	return wc
}

// sre_libc_towupper is towupper(wc) of Apple's Libc in the locale ctype
// (see above).
func sre_libc_towupper(ctype sre_ctype, wc int32) int32 {
	if 0 <= wc && wc < 0x80 {
		return int32(Py_TOUPPER(byte(wc)))
	}
	return wc
}

// sre_libc_isalnum is isalnum(c) of glibc in the locale ctype, c being
// the value of an unsigned char (see above).
func sre_libc_isalnum(ctype sre_ctype, c int) bool {
	return c < 0x80 && Py_ISALNUM(byte(c))
}

// sre_libc_tolower is tolower(c) of glibc in the locale ctype, c being
// the value of an unsigned char (see above).
func sre_libc_tolower(ctype sre_ctype, c int) int {
	if c < 0x80 {
		return int(Py_TOLOWER(byte(c)))
	}
	return c
}

// sre_libc_toupper is toupper(c) of glibc in the locale ctype, c being
// the value of an unsigned char (see above).
func sre_libc_toupper(ctype sre_ctype, c int) int {
	if c < 0x80 {
		return int(Py_TOUPPER(byte(c)))
	}
	return c
}
