//go:build darwin || linux

// The functions of the C library that sre_isalnum, sre_tolower and
// sre_toupper of Modules/_sre/sre.c of CPython 3.15.3 call (sre.go):
// btowc(), iswalnum(), towlower() and towupper() of Apple's Libc on darwin
// (USE_CTYPE_WINT_T), isalnum(), tolower() and toupper() of glibc on linux.
// They read the C library's LC_CTYPE locale, which is the run's in orochi
// (libc_current_ctype in fileutils.go).
//
// orochi: sre.c calls them for the values 0 to 255 only.
//   - 0 to 127 have the classes and case maps of ASCII here. So they do in
//     the locales of both C libraries, except two of Apple's, kk_KZ.PT154
//     and zh_HK.Big5HKSCS, whose case maps of the letters are broken (A
//     lowers to z, a uppers to Z, and the other letters map to themselves).
//   - From 128 up they are those of the locale (libc_ctype.classes, which
//     the platform files read), or, in a locale that has none there (the C
//     locale and the UTF-8 locales), no class, and case maps that leave the
//     values as they are. There btowc() of a byte returns the wide
//     character of its value where the locale's encoding is NONE
//     (libc_enc_bytes: Apple's C locale), else WEOF.
//   - WEOF has no class, and towlower() and towupper() return it.

package vm

// sre_ctype is the C library's LC_CTYPE locale that a match reads
// (SRE_STATE.ctype).
type sre_ctype = *libc_ctype

// libc_ctype_classes are the classes and case maps of the bytes from 0x80
// up in an LC_CTYPE locale. lower and upper are those of the wide character
// wc of the byte on darwin, and of the byte itself on linux, which has no
// use for wc.
type libc_ctype_classes [128]struct {
	alnum            bool
	wc, lower, upper int32
}

// sre_get_ctype returns the C library's LC_CTYPE locale of the run of ts.
func sre_get_ctype(ts *ThreadState) sre_ctype {
	return libc_current_ctype(ts)
}

// sre_libc_WEOF is WEOF of Apple's Libc, ((wint_t)-1), wint_t being an
// int.
const sre_libc_WEOF = -1

// sre_libc_btowc is btowc(c) of Apple's Libc, c being the value of an
// unsigned char: the wide character of the byte c in the locale ctype, or
// WEOF (see above).
func sre_libc_btowc(ctype sre_ctype, c int) int32 {
	if c >= 0x80 && ctype.classes != nil {
		return ctype.classes[c-0x80].wc
	}
	if c < 0x80 || ctype.enc == libc_enc_bytes {
		return int32(c)
	}
	return sre_libc_WEOF
}

// sre_libc_iswalnum is iswalnum(wc) of Apple's Libc in the locale ctype
// (see above).
func sre_libc_iswalnum(ctype sre_ctype, wc int32) bool {
	if wc >= 0x80 && ctype.classes != nil {
		i := ctype.classes.index(wc)
		return i >= 0 && ctype.classes[i].alnum
	}
	return 0 <= wc && wc < 0x80 && Py_ISALNUM(byte(wc))
}

// index returns the index of the wide character wc in the table, or -1:
// btowc() has made wc from a byte.
func (classes *libc_ctype_classes) index(wc int32) int {
	if wc <= 0xff && classes[wc-0x80].wc == wc {
		return int(wc - 0x80)
	}
	for i := range classes {
		if classes[i].wc == wc {
			return i
		}
	}
	return -1
}

// sre_libc_towlower is towlower(wc) of Apple's Libc in the locale ctype
// (see above).
func sre_libc_towlower(ctype sre_ctype, wc int32) int32 {
	if wc >= 0x80 && ctype.classes != nil {
		if i := ctype.classes.index(wc); i >= 0 {
			return ctype.classes[i].lower
		}
	}
	if 0 <= wc && wc < 0x80 {
		return int32(Py_TOLOWER(byte(wc)))
	}
	return wc
}

// sre_libc_towupper is towupper(wc) of Apple's Libc in the locale ctype
// (see above).
func sre_libc_towupper(ctype sre_ctype, wc int32) int32 {
	if wc >= 0x80 && ctype.classes != nil {
		if i := ctype.classes.index(wc); i >= 0 {
			return ctype.classes[i].upper
		}
	}
	if 0 <= wc && wc < 0x80 {
		return int32(Py_TOUPPER(byte(wc)))
	}
	return wc
}

// sre_libc_isalnum is isalnum(c) of glibc in the locale ctype, c being
// the value of an unsigned char (see above).
func sre_libc_isalnum(ctype sre_ctype, c int) bool {
	if c >= 0x80 && ctype.classes != nil {
		return ctype.classes[c-0x80].alnum
	}
	return c < 0x80 && Py_ISALNUM(byte(c))
}

// sre_libc_tolower is tolower(c) of glibc in the locale ctype, c being
// the value of an unsigned char (see above).
func sre_libc_tolower(ctype sre_ctype, c int) int {
	if c >= 0x80 && ctype.classes != nil {
		return int(ctype.classes[c-0x80].lower)
	}
	if c < 0x80 {
		return int(Py_TOLOWER(byte(c)))
	}
	return c
}

// sre_libc_toupper is toupper(c) of glibc in the locale ctype, c being
// the value of an unsigned char (see above).
func sre_libc_toupper(ctype sre_ctype, c int) int {
	if c >= 0x80 && ctype.classes != nil {
		return int(ctype.classes[c-0x80].upper)
	}
	if c < 0x80 {
		return int(Py_TOUPPER(byte(c)))
	}
	return c
}
