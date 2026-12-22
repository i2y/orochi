//go:build darwin || linux

// Translates Python/fileutils.c of CPython 3.14.6 for darwin and linux (with
// the declarations of Include/internal/pycore_fileutils.h and
// Include/cpython/fileutils.h): the file descriptors (_Py_read, _Py_write,
// _Py_fstat, _Py_open, _Py_dup, the inheritable and blocking flags,
// _Py_closerange, _Py_IsValidFD), the locale encoding (_Py_DecodeLocaleEx,
// _Py_EncodeLocaleEx, _Py_GetLocaleEncoding, _Py_device_encoding) and the
// rest of the file that initconfig.go does not have; with the functions of
// Objects/unicodeobject.c that sit on them: _Py_DecodeUTF8Ex,
// _Py_DecodeUTF8_surrogateescape and _Py_EncodeUTF8Ex, and the locale codec
// (unicode_encode_locale, PyUnicode_EncodeLocale, unicode_decode_locale,
// PyUnicode_DecodeLocaleAndSize, PyUnicode_DecodeLocale).
// fileutils_darwin.go and fileutils_linux.go hold what differs between the
// platforms.
//
// libc_utf8_mbrtowc is a translation of _UTF8_mbrtowc of Apple's Libc
// (locale/FreeBSD/utf8.c, Copyright (c) 2002-2004 Tim J. Robbins); its notice
// is in section 5.6 of THIRD_PARTY_NOTICES.md.
//
// orochi: how this differs from CPython:
//   - errno: C's errno is a variable of each thread; orochi's is the field
//     errno of the thread state, ts.errno, since a thread state belongs to
//     one thread. The functions that set errno in C set ts.errno where the
//     system call or the C library function sets errno, and their callers
//     read ts.errno where C reads errno (Go's system calls return the errno
//     as an error, which posix_errno converts). PyErr_SetFromErrno takes
//     the errno as an argument (errors.go): the callers pass ts.errno.
//   - Py_BEGIN_ALLOW_THREADS and Py_END_ALLOW_THREADS are
//     PyEval_SaveThread and PyEval_RestoreThread (ceval_gil.go), which take
//     the thread state. _Py_BEGIN_SUPPRESS_IPH and _Py_END_SUPPRESS_IPH
//     (Windows) and _Py_AssertHoldsTstate disappear, as do the other
//     asserts.
//   - Wide strings (wchar_t *: UCS-4 on darwin and linux) are generalized
//     UTF-8 Go strings (internal/gutf8), as in initconfig.go; one that may
//     be NULL is a *string. Byte strings (char *) are Go strings, and where
//     C takes a NUL-terminated string the string ends at its first NUL
//     (strlen, wcslen). Lengths and positions in wide strings count wide
//     characters (code points). The memory allocators disappear: the
//     raw_malloc arguments, which choose between PyMem_RawMalloc and
//     PyMem_Malloc, are left out, and the paths of failed allocations are
//     kept only where a function can also fail otherwise.
//   - The file system encoding: orochi decodes and encodes file names,
//     the command line and the environment as UTF-8 on every platform
//     (initconfig.go; unicode_codecs.go's fs_codec), as CPython does on
//     macOS. So the functions of this file that take a thread state
//     (_Py_DecodeLocaleEx, encode_locale_ex with current_locale 0) are
//     UTF-8 on darwin, as _Py_FORCE_UTF8_FS_ENCODING (pyport.h: Apple's
//     platforms) makes them, and on linux where the UTF-8 Mode is on; else
//     they decode and encode with the locale, as CPython does there
//     (fs_encoding_is_utf8 in the platform files). The functions that
//     take no thread state (Py_DecodeLocale, Py_EncodeLocale) are UTF-8
//     on linux too. USE_FORCE_ASCII is not defined: check_force_ascii,
//     encode_ascii, decode_ascii and _PyRuntime.fileutils.force_ascii are
//     left out (see fs_encoding_is_utf8 for glibc, where it is 0).
//     _Py_FORCE_UTF8_LOCALE (Android, VxWorks) is not defined.
//   - The C library: CPython calls the platform's C library for isatty(),
//     mbstowcs(), mbrtowc(), wcstombs(), nl_langinfo(CODESET), fopen() and
//     sysconf(), and for the system calls. orochi makes the system calls
//     with golang.org/x/sys/unix and translates the rest from the C
//     library of darwin (Apple's Libc), or writes it from the documented
//     behavior of the C library of linux: see "The C library" below and the
//     platform files.
//   - FILE * is *os.File, as in pymain.go's Py_fopen (which returns the
//     errno of a failed fopen() with the file);
//     _Py_fopen_obj, the deprecated alias of the header, calls it.
//   - Not here: Py_DecodeLocale is initconfig.go's, which decodes UTF-8
//     with the surrogateescape error handler (_Py_DecodeLocaleEx with
//     current_locale 0), and so are _Py_wreadlink, _Py_wrealpath,
//     _Py_isabs, _Py_abspath, _Py_skiproot, _Py_normpath (with
//     _Py_normpath_and_size) and _Py_wgetcwd. Py_EncodeLocale is
//     initconfig_unix.go's (encode_locale with current_locale 0;
//     initconfig_other.go's elsewhere). Py_fopen is pymain.go's.
//   - Left out: the MS_WINDOWS parts (the Windows functions
//     _Py_attribute_data_to_stat, _Py_stat_basic_info_to_stat,
//     _Py_get_osfhandle, _Py_open_osfhandle and the time conversions,
//     and the Windows branches; struct _Py_stat_struct is struct stat on
//     darwin and linux), HAVE_NON_UNICODE_WCHAR_T_REPRESENTATION (Solaris:
//     _Py_LocaleUsesNonUnicodeWchar, _Py_DecodeNonUnicodeWchar,
//     _Py_EncodeNonUnicodeWchar_InPlace), and _Py_GetLocaleconvNumeric,
//     which reads localeconv() of the LC_NUMERIC locale and switches the
//     LC_CTYPE locale: orochi has no LC_NUMERIC locale until the _locale
//     module is translated, and formatter_unicode.go formats numbers in
//     the C locale.

package vm

import (
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"weak"

	"golang.org/x/sys/unix"

	"github.com/i2y/orochi/internal/gutf8"
)

/* --- The C library ------------------------------------------------- */

// orochi: the C library's LC_CTYPE locale. A C program starts in the "C"
// locale; CPython's start-up sets LC_CTYPE with setlocale(LC_CTYPE, "")
// from LC_ALL, LC_CTYPE and LANG (_PyPreConfig_Write, when the
// pre-configuration's configure_locale is set), and the C library's
// conversions (mbstowcs(), mbrtowc(), wcstombs()) and nl_langinfo(CODESET)
// follow it. The C library's locale is the process's; orochi's is the
// run's (a run has one interpreter, pylifecycle.go): libc_current_ctype
// makes it the first time it is needed, as setlocale(LC_CTYPE, "") would
// have set it from the run's environment, when the run's
// pre-configuration has configure_locale set, and "C" otherwise (an
// interpreter made without a configuration has no pre-configuration and
// reads a zero one, as iomodule.go does). The run's environment is the
// one that the start-up leaves: where it coerces the legacy C locale (PEP
// 538, _Py_CoerceLegacyLocale in pylifecycle.go), it sets LC_CTYPE there,
// so the locale made here is the coerced one, as the C library's is after
// CPython's coercion (and as the start-up's own, the run's
// _PyRuntimeState.lc_ctype, is). The platform files translate how their C
// library finds a locale and names its codeset (libc_setlocale_ctype).
// The conversions below are those of the C libraries for the encodings
// that their locales use, except the multibyte encodings other than UTF-8
// (EUC, GB 18030, GBK, Big5, Shift JIS), which orochi does not
// translate: in a locale of one of those, the conversions here handle
// ASCII only (libc_enc_unsupported). Nothing sets the locale again:
// setlocale() has no caller until the _locale module is translated.

// libc_encoding says how the C library converts between the multibyte
// characters of a locale and wide characters.
type libc_encoding int

const (
	// libc_enc_ascii is ASCII: a byte or a wide character above 0x7F is
	// an error (glibc's C locale, ANSI_X3.4-1968; Apple's NONE:US-ASCII).
	libc_enc_ascii libc_encoding = iota
	// libc_enc_bytes makes each byte the wide character of its value, and
	// a wide character up to 0xFF the byte of its value (Apple's NONE,
	// the encoding of its C locale and of its single-byte locales;
	// glibc's ISO-8859-1).
	libc_enc_bytes
	// libc_enc_utf8 is UTF-8 (libc_utf8_max_len and libc_utf8_max say
	// what the platform's decoder accepts).
	libc_enc_utf8
	// libc_enc_unsupported is a multibyte encoding that orochi does not
	// translate: ASCII only, as libc_enc_ascii.
	libc_enc_unsupported
)

// libc_ctype is an LC_CTYPE locale of the C library.
type libc_ctype struct {
	name    string        // its name: setlocale(LC_CTYPE, NULL)
	codeset string        // nl_langinfo(CODESET)
	enc     libc_encoding // how mbrtowc() and wcrtomb() convert
}

// libc_ctypes maps each interpreter to its C library's LC_CTYPE locale.
var libc_ctypes struct {
	sync.Mutex
	m map[weak.Pointer[Interpreter]]*libc_ctype
}

// libc_current_ctype returns the C library's LC_CTYPE locale of the run of
// ts (see above).
func libc_current_ctype(ts *ThreadState) *libc_ctype {
	interp := ts.interp
	key := weak.Make(interp)
	libc_ctypes.Lock()
	defer libc_ctypes.Unlock()
	if ctype := libc_ctypes.m[key]; ctype != nil {
		return ctype
	}

	ctype := libc_C_ctype()
	preconfig := &PyPreConfig{}
	var environ []string
	if rt := interp.config.runtime; rt != nil {
		preconfig = &rt.preconfig
		environ = rt.environ
	}
	if preconfig.ConfigureLocale != 0 {
		/* Set LC_CTYPE to the user preferred locale */
		// _Py_SetLocaleFromEnv(LC_CTYPE): setlocale(LC_CTYPE, "").
		if loaded := libc_setlocale_ctype(environ, ""); loaded != nil {
			ctype = loaded
		}
	}

	if libc_ctypes.m == nil {
		libc_ctypes.m = make(map[weak.Pointer[Interpreter]]*libc_ctype)
	}
	libc_ctypes.m[key] = ctype
	runtime.AddCleanup(interp, func(key weak.Pointer[Interpreter]) {
		libc_ctypes.Lock()
		delete(libc_ctypes.m, key)
		libc_ctypes.Unlock()
	}, key)
	return ctype
}

// nl_langinfo_CODESET is nl_langinfo(CODESET): the name of the codeset of
// the LC_CTYPE locale of the run of ts.
func nl_langinfo_CODESET(ts *ThreadState) string {
	return libc_current_ctype(ts).codeset
}

// libc_mbrtowc converts the multibyte character at the start of s, the
// bytes that mbrtowc(3) may read, as the C library does in the locale
// ctype: it stores the wide character into *pwc and returns the number of
// bytes it takes, 0 for the null character, DECODE_ERROR (errno EILSEQ)
// for an invalid sequence and INCOMPLETE_CHARACTER when s ends inside one.
// orochi: the shift state (mbstate_t) is left out: none of these
// encodings has one, and a sequence left incomplete is not continued
// (CPython passes the null byte that ends the string, and starts again in
// the initial state after an error).
func libc_mbrtowc(ts *ThreadState, ctype *libc_ctype, pwc *rune, s string) int {
	if len(s) == 0 {
		return INCOMPLETE_CHARACTER
	}
	ch := s[0]
	switch ctype.enc {
	case libc_enc_bytes:
		*pwc = rune(ch)
	case libc_enc_utf8:
		return libc_utf8_mbrtowc(ts, pwc, s)
	default: // libc_enc_ascii, libc_enc_unsupported
		if ch&0x80 != 0 {
			ts.errno = int(unix.EILSEQ)
			return DECODE_ERROR
		}
		*pwc = rune(ch)
	}
	if ch == 0 {
		return 0
	}
	return 1
}

// libc_utf8_mbrtowc is mbrtowc() of UTF-8 (FreeBSD's _UTF8_mbrtowc, which
// Apple's Libc has, and glibc's): the length of a sequence comes from its
// first byte, every other byte must be a continuation byte, and the
// character must not have a shorter encoding, be a surrogate or be above
// libc_utf8_max.
func libc_utf8_mbrtowc(ts *ThreadState, pwc *rune, s string) int {
	var mask byte
	var want int
	var lbound rune

	/*
	 * Determine the number of octets that make up this character
	 * from the first octet, and a mask that extracts the
	 * interesting bits of the first octet.
	 */
	ch := s[0]
	switch {
	case ch&0x80 == 0:
		mask, want, lbound = 0x7f, 1, 0
	case ch&0xe0 == 0xc0:
		mask, want, lbound = 0x1f, 2, 0x80
	case ch&0xf0 == 0xe0:
		mask, want, lbound = 0x0f, 3, 0x800
	case ch&0xf8 == 0xf0:
		mask, want, lbound = 0x07, 4, 0x10000
	case libc_utf8_max_len >= 5 && ch&0xfc == 0xf8:
		mask, want, lbound = 0x03, 5, 0x200000
	case libc_utf8_max_len >= 6 && ch&0xfe == 0xfc:
		mask, want, lbound = 0x01, 6, 0x4000000
	default:
		/*
		 * Malformed input; input is not UTF-8.
		 */
		ts.errno = int(unix.EILSEQ)
		return DECODE_ERROR
	}

	/*
	 * Decode the octet sequence representing the character in chunks
	 * of 6 bits, most significant first.
	 */
	wch := rune(ch & mask)
	i := 1
	for ; i < min(want, len(s)); i++ {
		if s[i]&0xc0 != 0x80 {
			/*
			 * Malformed input; bad characters in the middle
			 * of a character.
			 */
			ts.errno = int(unix.EILSEQ)
			return DECODE_ERROR
		}
		wch <<= 6
		wch |= rune(s[i] & 0x3f)
	}
	if i < want {
		/* Incomplete multibyte sequence. */
		return INCOMPLETE_CHARACTER
	}
	if wch < lbound || wch > libc_utf8_max || (wch >= 0xd800 && wch <= 0xdfff) {
		/*
		 * Malformed input; redundant encoding, illegal code
		 * sequence or invalid code points.
		 */
		ts.errno = int(unix.EILSEQ)
		return DECODE_ERROR
	}
	*pwc = wch
	if wch == 0 {
		return 0
	}
	return want
}

// libc_wcrtomb appends the multibyte character of the wide character wc
// to b, as wcrtomb(3) does in the locale ctype; ok is false (errno
// EILSEQ) when the locale's encoding has no character for wc.
func libc_wcrtomb(ts *ThreadState, ctype *libc_ctype, b []byte, wc rune) (_ []byte, ok bool) {
	switch ctype.enc {
	case libc_enc_bytes:
		if wc < 0 || wc > 0xff {
			ts.errno = int(unix.EILSEQ)
			return b, false
		}
		return append(b, byte(wc)), true
	case libc_enc_utf8:
		switch {
		case wc < 0 || (wc >= 0xd800 && wc <= 0xdfff) || wc > libc_utf8_max:
			ts.errno = int(unix.EILSEQ)
			return b, false
		case wc < 0x80:
			return append(b, byte(wc)), true
		case wc < 0x800:
			return append(b, byte(0xc0|wc>>6), byte(0x80|wc&0x3f)), true
		case wc < 0x10000:
			return append(b, byte(0xe0|wc>>12), byte(0x80|(wc>>6)&0x3f), byte(0x80|wc&0x3f)), true
		case wc < 0x200000:
			return append(b, byte(0xf0|wc>>18), byte(0x80|(wc>>12)&0x3f), byte(0x80|(wc>>6)&0x3f),
				byte(0x80|wc&0x3f)), true
		case wc < 0x4000000:
			return append(b, byte(0xf8|wc>>24), byte(0x80|(wc>>18)&0x3f), byte(0x80|(wc>>12)&0x3f),
				byte(0x80|(wc>>6)&0x3f), byte(0x80|wc&0x3f)), true
		}
		return append(b, byte(0xfc|wc>>30), byte(0x80|(wc>>24)&0x3f), byte(0x80|(wc>>18)&0x3f),
			byte(0x80|(wc>>12)&0x3f), byte(0x80|(wc>>6)&0x3f), byte(0x80|wc&0x3f)), true
	default: // libc_enc_ascii, libc_enc_unsupported
		if wc < 0 || wc > 0x7f {
			ts.errno = int(unix.EILSEQ)
			return b, false
		}
		return append(b, byte(wc)), true
	}
}

// mbrtowc is mbrtowc(3) in the LC_CTYPE locale of the run of ts (see
// libc_mbrtowc): s holds the bytes it may read.
func mbrtowc(ts *ThreadState, pwc *rune, s string) int {
	return libc_mbrtowc(ts, libc_current_ctype(ts), pwc, s)
}

// isatty is the platform files'.

// mbstowcs is mbstowcs(3) in the LC_CTYPE locale of the run of ts: it
// converts the multibyte string src, up to its first null byte. With a nil
// dest, it returns the number of wide characters (the null character not
// counted); else it stores at most n wide characters into dest, the null
// character included when there is room, and returns the number stored
// before it. It returns DECODE_ERROR (errno EILSEQ) for an invalid or
// incomplete sequence.
func mbstowcs(ts *ThreadState, dest []rune, src string, n int) int {
	ctype := libc_current_ctype(ts)
	src = src[:strlen(src)] + "\x00" // the C string
	count := 0
	for in := 0; dest == nil || count < n; {
		var wc rune
		converted := libc_mbrtowc(ts, ctype, &wc, src[in:])
		if converted == DECODE_ERROR || converted == INCOMPLETE_CHARACTER {
			ts.errno = int(unix.EILSEQ)
			return DECODE_ERROR
		}
		if dest != nil {
			dest[count] = wc
		}
		if converted == 0 {
			break
		}
		in += converted
		count++
	}
	return count
}

// wcstombs is wcstombs(3) in the LC_CTYPE locale of the run of ts: it
// converts the wide characters of src up to the first null character.
// With a nil dest, it returns the number of bytes (the null byte not
// counted); else it stores the bytes into dest while they fit, each
// character whole, and the null byte when there is room, and returns the
// number of bytes stored before it. It returns DECODE_ERROR (errno
// EILSEQ) for a wide character the locale cannot encode.
func wcstombs(ts *ThreadState, dest []byte, src []rune) int {
	ctype := libc_current_ctype(ts)
	var buf [6]byte
	count := 0
	for _, wc := range src {
		if wc == 0 {
			break
		}
		mb, ok := libc_wcrtomb(ts, ctype, buf[:0], wc)
		if !ok {
			return DECODE_ERROR
		}
		if dest != nil {
			if count+len(mb) > len(dest) {
				return count
			}
			copy(dest[count:], mb)
		}
		count += len(mb)
	}
	if dest != nil && count < len(dest) {
		dest[count] = 0
	}
	return count
}

// fopen is fopen(3) for the modes of the C library (fopen_mode): it opens
// path and returns the file, or nil with errno set. orochi: the C
// library's stdio buffering is left out (an *os.File reads and writes
// with system calls).
func fopen(ts *ThreadState, path string, mode string) *os.File {
	oflags, ok := fopen_mode(mode)
	if !ok {
		ts.errno = int(unix.EINVAL)
		return nil
	}
	path = path[:strlen(path)]
	fd, err := unix.Open(path, oflags, 0o666) // DEFFILEMODE
	if err != nil {
		ts.errno = posix_errno(err)
		return nil
	}
	return os.NewFile(uintptr(fd), path)
}

// fileno is fileno(3).
func fileno(f *os.File) int { return int(f.Fd()) }

// strlen returns the length of the C string s: the bytes before its first
// null byte.
func strlen(s string) int {
	if i := strings.IndexByte(s, 0); i >= 0 {
		return i
	}
	return len(s)
}

// wcslen returns the length of the wide string s: the number of wide
// characters before its first null character.
func wcslen(s string) int {
	return gutf8.RuneCountInString(s[:strlen(s)])
}

// wcsFromString returns the wide characters of the wide string s before
// its first null character, as the array of a C wide string.
func wcsFromString(s string) []rune {
	s = s[:strlen(s)]
	w := make([]rune, 0, len(s))
	for i := 0; i < len(s); {
		r, size := gutf8.DecodeRuneInString(s[i:])
		w = append(w, r)
		i += size
	}
	return w
}

// wcsToString returns the wide characters w as a wide string.
func wcsToString[T rune | uint32](w []T) string {
	b := make([]byte, 0, len(w))
	for _, c := range w {
		b = gutf8.AppendRune(b, rune(c))
	}
	return string(b)
}

/* --- Python/fileutils.c --------------------------------------------- */

// Does open() support the O_CLOEXEC flag? Possible values:
//
//	-1: unknown
//	 0: open() ignores O_CLOEXEC flag, ex: Linux kernel older than 2.6.23
//	 1: open() supports O_CLOEXEC flag, close-on-exec is set
//
// The flag is used by _Py_open(), _Py_open_noraise(), io.FileIO
// and os.open().
// orochi: an int32, which set_inheritable reads and writes atomically as
// C does (_Py_atomic_load_int_relaxed).
var _Py_open_cloexec_works int32 = -1

// The value must be the same in unicodeobject.c: MAX_UNICODE is
// unicodeobject.go's.

// mbstowcs() and mbrtowc() errors
const (
	DECODE_ERROR         = -1 // (size_t)-1
	INCOMPLETE_CHARACTER = -2 // (size_t)-2
)

func get_surrogateescape(errors _Py_error_handler, surrogateescape *int) int {
	switch errors {
	case _Py_ERROR_STRICT:
		*surrogateescape = 0
		return 0
	case _Py_ERROR_SURROGATEESCAPE:
		*surrogateescape = 1
		return 0
	default:
		return -1
	}
}

// _Py_device_encoding returns the encoding of the terminal fd, or None
// when fd is not a terminal.
func _Py_device_encoding(ts *ThreadState, fd int) Value {
	var valid int
	_save := PyEval_SaveThread(ts)
	valid = isatty(ts, fd)
	PyEval_RestoreThread(_save)
	if valid == 0 {
		return Py_None
	}

	// orochi: _PyRuntime.preconfig is the pre-configuration of the run of
	// the interpreter; an interpreter made without a configuration reads
	// a zero one (as iomodule.go does).
	preconfig := &PyPreConfig{}
	if rt := ts.interp.config.runtime; rt != nil {
		preconfig = &rt.preconfig
	}
	if preconfig.Utf8Mode != 0 {
		return _Py_STR.utf_8.value()
	}
	return _Py_GetLocaleEncodingObject(ts)
}

func is_valid_wide_char(ch rune) int {
	// orochi: HAVE_NON_UNICODE_WCHAR_T_REPRESENTATION (Solaris) is not
	// defined.
	if Py_UNICODE_IS_SURROGATE(ch) {
		// Reject lone surrogate characters
		return 0
	}
	// SIZEOF_WCHAR_T > 2
	if ch > MAX_UNICODE || ch < 0 {
		// bpo-35883: Reject characters outside [U+0000; U+10ffff] range.
		// The glibc mbstowcs() UTF-8 decoder does not respect the RFC 3629,
		// it creates characters outside the [U+0000; U+10ffff] range:
		// https://sourceware.org/bugzilla/show_bug.cgi?id=2373
		// orochi: ch < 0 is a C wchar_t above 0x7fffffff, which is
		// above MAX_UNICODE as an unsigned value.
		return 0
	}
	return 1
}

func _Py_mbstowcs(ts *ThreadState, dest []rune, src string, n int) int {
	count := mbstowcs(ts, dest, src, n)
	if dest != nil && count != DECODE_ERROR {
		for i := 0; i < count; i++ {
			ch := dest[i]
			if is_valid_wide_char(ch) == 0 {
				return DECODE_ERROR
			}
		}
	}
	return count
}

// HAVE_MBRTOWC
func _Py_mbrtowc(ts *ThreadState, pwc *rune, str string) int {
	count := mbrtowc(ts, pwc, str)
	if count != 0 && count != DECODE_ERROR && count != INCOMPLETE_CHARACTER {
		if is_valid_wide_char(*pwc) == 0 {
			return DECODE_ERROR
		}
	}
	return count
}

// _Py_GetForceASCII returns 0: the force ASCII workaround of mbstowcs()
// and wcstombs() is not used (the version for _Py_FORCE_UTF8_FS_ENCODING:
// see the top of the file).
func _Py_GetForceASCII() int {
	return 0
}

// _Py_ResetForceASCII does nothing (the version for
// _Py_FORCE_UTF8_FS_ENCODING).
func _Py_ResetForceASCII() {
	/* nothing to do */
}

func decode_current_locale(ts *ThreadState, arg string, wstr *string, wlen *int,
	reason *string, errors _Py_error_handler) int {
	var res []rune
	var argsize int
	var count int
	// HAVE_MBRTOWC
	var in, out int
	var carg string

	var surrogateescape int
	if get_surrogateescape(errors, &surrogateescape) < 0 {
		return -3
	}

	// orochi: arg is a C string: it ends at its first NUL.
	arg = arg[:strlen(arg)]

	argsize = _Py_mbstowcs(ts, nil, arg, 0)
	if argsize != DECODE_ERROR {
		if argsize > maxSsize/4-1 { // PY_SSIZE_T_MAX / sizeof(wchar_t) - 1
			return -1
		}
		res = make([]rune, argsize+1)

		count = _Py_mbstowcs(ts, res, arg, argsize+1)
		if count != DECODE_ERROR {
			*wstr = wcsToString(res[:count])
			if wlen != nil {
				*wlen = count
			}
			return 0
		}
	}

	/* Conversion failed. Fall back to escaping with surrogateescape. */
	/* Try conversion with mbrtwoc (C99), and escape non-decodable bytes. */

	/* Overallocate; as multi-byte characters are in the argument, the
	   actual output could use less memory. */
	argsize = len(arg) + 1
	res = make([]rune, argsize)

	carg = arg + "\x00" // the C string with its null byte
	in = 0
	out = 0
	for argsize != 0 {
		converted := _Py_mbrtowc(ts, &res[out], carg[in:in+argsize])
		if converted == 0 {
			/* Reached end of string; null char stored. */
			break
		}

		if converted == DECODE_ERROR || converted == INCOMPLETE_CHARACTER {
			if surrogateescape == 0 {
				goto decode_error
			}

			/* Decoding error. Escape as UTF-8b, and start over in the initial
			   shift state. */
			res[out] = 0xdc00 + rune(carg[in])
			out++
			in++
			argsize--
			continue
		}

		// _Py_mbrtowc() reject lone surrogate characters

		/* successfully converted some bytes */
		in += converted
		argsize -= converted
		out++
	}
	if wlen != nil {
		*wlen = out
	}
	*wstr = wcsToString(res[:out])
	return 0

decode_error:
	if wlen != nil {
		*wlen = in
	}
	if reason != nil {
		*reason = "decoding error"
	}
	return -2
}

// Decode a byte string from the locale encoding.
//
// Use the strict error handler if 'surrogateescape' is zero.  Use the
// surrogateescape error handler if 'surrogateescape' is non-zero: undecodable
// bytes are decoded as characters in range U+DC80..U+DCFF. If a byte sequence
// can be decoded as a surrogate character, escape the bytes using the
// surrogateescape error handler instead of decoding them.
//
// On success, return 0 and write the newly allocated wide character string into
// *wstr (use PyMem_RawFree() to free the memory). If wlen is not NULL, write
// the number of wide characters excluding the null character into *wlen.
//
// On memory allocation failure, return -1.
//
// On decoding error, return -2. If wlen is not NULL, write the start of
// invalid byte sequence in the input string into *wlen. If reason is not NULL,
// write the decoding error message into *reason.
//
// Return -3 if the error handler 'errors' is not supported.
//
// Use the Py_EncodeLocaleEx() function to encode the character string back to
// a byte string.
// orochi: ts is not used when current_locale is 0, and may be nil then.
func _Py_DecodeLocaleEx(ts *ThreadState, arg string, wstr *string, wlen *int,
	reason *string,
	current_locale int, errors _Py_error_handler) int {
	if current_locale != 0 {
		// _Py_FORCE_UTF8_LOCALE is not defined.
		return decode_current_locale(ts, arg, wstr, wlen, reason, errors)
	}

	// _Py_FORCE_UTF8_FS_ENCODING, or the UTF-8 Mode (fs_encoding_is_utf8
	// in the platform files)
	if fs_encoding_is_utf8(ts) {
		return _Py_DecodeUTF8Ex(arg[:strlen(arg)], wstr, wlen, reason,
			errors)
	}
	return decode_current_locale(ts, arg, wstr, wlen, reason, errors)
}

// Py_DecodeLocale is initconfig.go's (see the top of the file).

func encode_current_locale(ts *ThreadState, text string, str *string,
	error_pos *int, reason *string,
	errors _Py_error_handler) int {
	var length int
	var result []byte // C's result, NULL until the second step
	var bytes int     // C's bytes: the index of the next byte of result
	var i, size, converted int
	var c rune
	var buf [2]rune

	var surrogateescape int
	if get_surrogateescape(errors, &surrogateescape) < 0 {
		return -3
	}

	wtext := wcsFromString(text)
	length = len(wtext) // wcslen(text)

	/* The function works in two steps:
	   1. compute the length of the output buffer in bytes (size)
	   2. outputs the bytes */
	size = 0
	buf[1] = 0
	for {
		for i = 0; i < length; i++ {
			c = wtext[i]
			if c >= 0xdc80 && c <= 0xdcff {
				if surrogateescape == 0 {
					goto encode_error
				}
				/* UTF-8b surrogate */
				if result != nil {
					result[bytes] = byte(c - 0xdc00)
					bytes++
					size--
				} else {
					size++
				}
				continue
			} else {
				buf[0] = c
				if result != nil {
					converted = wcstombs(ts, result[bytes:bytes+size], buf[:])
				} else {
					converted = wcstombs(ts, nil, buf[:])
				}
				if converted == DECODE_ERROR {
					goto encode_error
				}
				if result != nil {
					bytes += converted
					size -= converted
				} else {
					size += converted
				}
			}
		}
		if result != nil {
			result[bytes] = 0
			break
		}

		size += 1 /* nul byte at the end */
		result = make([]byte, size)
		bytes = 0
	}
	*str = string(result[:bytes])
	return 0

encode_error:
	if error_pos != nil {
		*error_pos = i
	}
	if reason != nil {
		*reason = "encoding error"
	}
	return -2
}

// Encode a string to the locale encoding.
//
// Parameters:
//
//   - raw_malloc: if non-zero, allocate memory using PyMem_RawMalloc() instead
//     of PyMem_Malloc().
//   - current_locale: if non-zero, use the current LC_CTYPE, otherwise use
//     Python filesystem encoding.
//   - errors: error handler like "strict" or "surrogateescape".
//
// Return value:
//
//	 0: success, *str is set to a newly allocated decoded string.
//	-1: memory allocation failure
//	-2: encoding error, set *error_pos and *reason (if set).
//	-3: the error handler 'errors' is not supported.
//
// orochi: without raw_malloc (see the top of the file). ts is not used
// when current_locale is 0, and may be nil then.
func encode_locale_ex(ts *ThreadState, text string, str *string, error_pos *int,
	reason *string,
	current_locale int, errors _Py_error_handler) int {
	if current_locale != 0 {
		// _Py_FORCE_UTF8_LOCALE is not defined.
		return encode_current_locale(ts, text, str, error_pos, reason,
			errors)
	}

	// _Py_FORCE_UTF8_FS_ENCODING, or the UTF-8 Mode (fs_encoding_is_utf8
	// in the platform files)
	if fs_encoding_is_utf8(ts) {
		return _Py_EncodeUTF8Ex(text, str, error_pos, reason,
			errors)
	}
	return encode_current_locale(ts, text, str, error_pos, reason,
		errors)
}

func encode_locale(ts *ThreadState, text string, error_pos *int,
	current_locale int) *string {
	var str string
	res := encode_locale_ex(ts, text, &str, error_pos, nil,
		current_locale,
		_Py_ERROR_SURROGATEESCAPE)
	if res != -2 && error_pos != nil {
		*error_pos = -1 // (size_t)-1
	}
	if res != 0 {
		return nil
	}
	return &str
}

// Py_EncodeLocale is initconfig_unix.go's (see the top of the file).

// Similar to Py_EncodeLocale(), but result must be freed by PyMem_RawFree()
// instead of PyMem_Free().
func _Py_EncodeLocaleRaw(ts *ThreadState, text string, error_pos *int) *string {
	return encode_locale(ts, text, error_pos, 0)
}

func _Py_EncodeLocaleEx(ts *ThreadState, text string, str *string,
	error_pos *int, reason *string,
	current_locale int, errors _Py_error_handler) int {
	return encode_locale_ex(ts, text, str, error_pos, reason,
		current_locale, errors)
}

// Get the current locale encoding name:
//
// - Return "utf-8" if _Py_FORCE_UTF8_LOCALE macro is defined (ex: on Android)
// - Return "utf-8" if the UTF-8 Mode is enabled
// - On Windows, return the ANSI code page (ex: "cp1250")
// - Return "utf-8" if nl_langinfo(CODESET) returns an empty string.
// - Otherwise, return nl_langinfo(CODESET).
//
// Return NULL on memory allocation failure.
//
// See also config_get_locale_encoding()
func _Py_GetLocaleEncoding(ts *ThreadState) *string {
	// _Py_FORCE_UTF8_LOCALE and MS_WINDOWS are not defined.
	encoding := nl_langinfo_CODESET(ts)
	if encoding == "" {
		// Use UTF-8 if nl_langinfo() returns an empty string. It can happen on
		// macOS if the LC_CTYPE locale is not supported.
		return _PyMem_RawWcsdup("utf-8")
	}

	var wstr string
	res := decode_current_locale(ts, encoding, &wstr, nil,
		nil, _Py_ERROR_SURROGATEESCAPE)
	if res < 0 {
		return nil
	}
	return &wstr
}

// _Py_GetLocaleEncodingObject returns the locale encoding as a str.
func _Py_GetLocaleEncodingObject(ts *ThreadState) Value {
	encoding := _Py_GetLocaleEncoding(ts)
	if encoding == nil {
		PyErr_NoMemory(ts)
		return NULL
	}

	// PyUnicode_FromWideChar(encoding, -1)
	return PyUnicode_FromString(*encoding)
}

// struct _Py_stat_struct is struct stat on darwin and linux.
type _Py_stat_struct = unix.Stat_t

// Return information about a file.
//
// On POSIX, use fstat().
//
// On Windows, use GetFileType() and GetFileInformationByHandle() which support
// files larger than 2 GiB.  fstat() may fail with EOVERFLOW on files larger
// than 2 GiB because the file size type is a signed 32-bit integer: see issue
// #23152.
//
// On Windows, set the last Windows error and return nonzero on error. On
// POSIX, set errno and return nonzero on error. Fill status and return 0 on
// success.
func _Py_fstat_noraise(ts *ThreadState, fd int, status *_Py_stat_struct) int {
	if err := unix.Fstat(fd, status); err != nil {
		ts.errno = posix_errno(err)
		return -1
	}
	return 0
}

// Return information about a file.
//
// On POSIX, use fstat().
//
// On Windows, use GetFileType() and GetFileInformationByHandle() which support
// files larger than 2 GiB.  fstat() may fail with EOVERFLOW on files larger
// than 2 GiB because the file size type is a signed 32-bit integer: see issue
// #23152.
//
// Raise an exception and return -1 on error. On Windows, set the last Windows
// error on error. On POSIX, set errno on error. Fill status and return 0 on
// success.
//
// Release the GIL to call GetFileType() and GetFileInformationByHandle(), or
// to call fstat(). The caller must hold the GIL.
func _Py_fstat(ts *ThreadState, fd int, status *_Py_stat_struct) int {
	var res int

	_save := PyEval_SaveThread(ts)
	res = _Py_fstat_noraise(ts, fd, status)
	PyEval_RestoreThread(_save)

	if res != 0 {
		PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
		return -1
	}
	return 0
}

/* Like _Py_stat() but with a raw filename. */
// orochi: C's struct stat is unix.Stat_t.
func _Py_wstat(ts *ThreadState, path string, buf *unix.Stat_t) int {
	var err int
	var fname *string
	fname = _Py_EncodeLocaleRaw(ts, path, nil)
	if fname == nil {
		ts.errno = int(unix.EINVAL)
		return -1
	}
	err = libc_stat(ts, *fname, buf)
	return err
}

// Call _wstat() on Windows, or encode the path to the filesystem encoding and
// call stat() otherwise. Only fill st_mode attribute on Windows.
//
// Return 0 on success, -1 on _wstat() / stat() error, -2 if an exception was
// raised.
func _Py_stat(ts *ThreadState, path Value, statbuf *unix.Stat_t) int {
	var ret int
	var bytes Value
	var cpath string

	bytes = PyUnicode_EncodeFSDefault(ts, path)
	if bytes.IsNULL() {
		return -2
	}

	/* check for embedded null bytes */
	// orochi: the check of PyBytes_AsStringAndSize(bytes, &cpath, NULL),
	// which bytesobject.go does not have yet.
	cpath = PyBytes_AS_STRING(bytes)
	if strings.IndexByte(cpath, 0) >= 0 {
		PyErr_SetString(ts, PyExc_ValueError, "embedded null byte")
		return -2
	}

	ret = libc_stat(ts, cpath, statbuf)
	return ret
}

// libc_stat is stat(2): 0, or -1 with errno set.
func libc_stat(ts *ThreadState, path string, buf *unix.Stat_t) int {
	if err := unix.Stat(path, buf); err != nil {
		ts.errno = posix_errno(err)
		return -1
	}
	return 0
}

// libc_fcntl is fcntl(2) with an int argument: its result, or -1 with
// errno set.
func libc_fcntl(ts *ThreadState, fd int, cmd int, arg int) int {
	res, err := unix.FcntlInt(uintptr(fd), cmd, arg)
	if err != nil {
		ts.errno = posix_errno(err)
		return -1
	}
	return res
}

// libc_close is close(2): 0, or -1 with errno set.
func libc_close(ts *ThreadState, fd int) int {
	if err := cancel_close(ts, fd); err != nil {
		ts.errno = posix_errno(err)
		return -1
	}
	return 0
}

/* This function MUST be kept async-signal-safe on POSIX when raise=0. */
func get_inheritable(ts *ThreadState, fd int, raise int) int {
	var flags int

	flags = libc_fcntl(ts, fd, unix.F_GETFD, 0)
	if flags == -1 {
		if raise != 0 {
			PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
		}
		return -1
	}
	if flags&unix.FD_CLOEXEC != 0 {
		return 0
	}
	return 1
}

// Get the inheritable flag of the specified file descriptor.
// Return 1 if the file descriptor can be inherited, 0 if it cannot,
// raise an exception and return -1 on error.
func _Py_get_inheritable(ts *ThreadState, fd int) int {
	return get_inheritable(ts, fd, 1)
}

// ioctl_works is the static variable of set_inheritable: whether
// ioctl(FIOCLEX) works (-1: unknown). HAVE_SYS_IOCTL_H, FIOCLEX and
// FIONCLEX are defined on darwin and linux.
var ioctl_works int32 = -1

/* This function MUST be kept async-signal-safe on POSIX when raise=0. */
func set_inheritable(ts *ThreadState, fd int, inheritable int, raise int, atomic_flag_works *int32) int {
	var request uint
	var err error
	var flags, new_flags int
	var res int

	/* atomic_flag_works can only be used to make the file descriptor
	   non-inheritable */

	if atomic_flag_works != nil && inheritable == 0 {
		if atomic.LoadInt32(atomic_flag_works) == -1 {
			isInheritable := get_inheritable(ts, fd, raise)
			if isInheritable == -1 {
				return -1
			}
			var works int32
			if isInheritable == 0 {
				works = 1
			}
			atomic.StoreInt32(atomic_flag_works, works)
		}

		if atomic.LoadInt32(atomic_flag_works) != 0 {
			return 0
		}
	}

	if raise != 0 && atomic.LoadInt32(&ioctl_works) != 0 {
		/* fast-path: ioctl() only requires one syscall */
		/* caveat: raise=0 is an indicator that we must be async-signal-safe
		 * thus avoid using ioctl() so we skip the fast-path. */
		if inheritable != 0 {
			request = FIONCLEX
		} else {
			request = FIOCLEX
		}
		err = unix.IoctlSetInt(fd, request, 0) // ioctl(fd, request, NULL)
		if err == nil {
			if atomic.LoadInt32(&ioctl_works) == -1 {
				atomic.StoreInt32(&ioctl_works, 1)
			}
			return 0
		}
		ts.errno = posix_errno(err)

		if defined_O_PATH && ts.errno == int(unix.EBADF) {
			// bpo-44849: On Linux and FreeBSD, ioctl(FIOCLEX) fails with EBADF
			// on O_PATH file descriptors. Fall through to the fcntl()
			// implementation.
		} else if ts.errno != int(unix.ENOTTY) && ts.errno != int(unix.EACCES) {
			if raise != 0 {
				PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
			}
			return -1
		} else {
			/* Issue #22258: Here, ENOTTY means "Inappropriate ioctl for
			   device". The ioctl is declared but not supported by the kernel.
			   Remember that ioctl() doesn't work. It is the case on
			   Illumos-based OS for example.

			   Issue #27057: When SELinux policy disallows ioctl it will fail
			   with EACCES. While FIOCLEX is safe operation it may be
			   unavailable because ioctl was denied altogether.
			   This can be the case on Android. */
			atomic.StoreInt32(&ioctl_works, 0)
		}
		/* fallback to fcntl() if ioctl() does not work */
	}

	/* slow-path: fcntl() requires two syscalls */
	flags = libc_fcntl(ts, fd, unix.F_GETFD, 0)
	if flags < 0 {
		if raise != 0 {
			PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
		}
		return -1
	}

	if inheritable != 0 {
		new_flags = flags &^ unix.FD_CLOEXEC
	} else {
		new_flags = flags | unix.FD_CLOEXEC
	}

	if new_flags == flags {
		/* FD_CLOEXEC flag already set/cleared: nothing to do */
		return 0
	}

	res = libc_fcntl(ts, fd, unix.F_SETFD, new_flags)
	if res < 0 {
		if raise != 0 {
			PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
		}
		return -1
	}
	return 0
}

// Make the file descriptor non-inheritable.
// Return 0 on success, set errno and return -1 on error.
func make_non_inheritable(ts *ThreadState, fd int) int {
	return set_inheritable(ts, fd, 0, 0, nil)
}

// Set the inheritable flag of the specified file descriptor.
// On success: return 0, on error: raise an exception and return -1.
//
// If atomic_flag_works is not NULL:
//
//   - if *atomic_flag_works==-1, check if the inheritable is set on the file
//     descriptor: if yes, set *atomic_flag_works to 1, otherwise set to 0 and
//     set the inheritable flag
//   - if *atomic_flag_works==1: do nothing
//   - if *atomic_flag_works==0: set inheritable flag to False
//
// Set atomic_flag_works to NULL if no atomic flag was used to create the
// file descriptor.
//
// atomic_flag_works can only be used to make a file descriptor
// non-inheritable: atomic_flag_works must be NULL if inheritable=1.
func _Py_set_inheritable(ts *ThreadState, fd int, inheritable int, atomic_flag_works *int32) int {
	return set_inheritable(ts, fd, inheritable, 1, atomic_flag_works)
}

// Same as _Py_set_inheritable() but on error, set errno and
// don't raise an exception.
// This function is async-signal-safe.
func _Py_set_inheritable_async_safe(ts *ThreadState, fd int, inheritable int, atomic_flag_works *int32) int {
	return set_inheritable(ts, fd, inheritable, 0, atomic_flag_works)
}

func _Py_open_impl(ts *ThreadState, pathname string, flags int, gil_held int) int {
	var fd int
	async_err := 0
	var atomic_flag_works *int32

	// O_CLOEXEC is defined.
	atomic_flag_works = &_Py_open_cloexec_works
	flags |= unix.O_CLOEXEC

	// orochi: pathname is a C string: it ends at its first NUL.
	pathname = pathname[:strlen(pathname)]

	if gil_held != 0 {
		pathname_obj := PyUnicode_DecodeFSDefault(ts, pathname)
		if pathname_obj.IsNULL() {
			return -1
		}
		if PySys_Audit(ts, "open", pathname_obj, Py_None, flags) < 0 {
			return -1
		}

		for {
			_save := PyEval_SaveThread(ts)
			fd = libc_open(ts, pathname, flags)
			PyEval_RestoreThread(_save)
			if !(fd < 0 && ts.errno == EINTR) {
				break
			}
			if async_err = PyErr_CheckSignals(ts); async_err != 0 {
				break
			}
		}
		if async_err != 0 {
			return -1
		}
		if fd < 0 {
			PyErr_SetFromErrnoWithFilenameObjects(ts, PyExc_OSError, ts.errno, pathname_obj, NULL)
			return -1
		}
	} else {
		fd = libc_open(ts, pathname, flags)
		if fd < 0 {
			return -1
		}
	}

	if set_inheritable(ts, fd, 0, gil_held, atomic_flag_works) < 0 {
		libc_close(ts, fd)
		return -1
	}

	return fd
}

// libc_open is open(2) without a mode (the callers here do not create
// files): the descriptor, or -1 with errno set.
func libc_open(ts *ThreadState, pathname string, flags int) int {
	fd, err := unix.Open(pathname, flags, 0)
	if err != nil {
		ts.errno = posix_errno(err)
		return -1
	}
	return fd
}

// Open a file with the specified flags (wrapper to open() function).
// Return a file descriptor on success. Raise an exception and return -1 on
// error.
//
// The file descriptor is created non-inheritable.
//
// When interrupted by a signal (open() fails with EINTR), retry the syscall,
// except if the Python signal handler raises an exception.
//
// Release the GIL to call open(). The caller must hold the GIL.
func _Py_open(ts *ThreadState, pathname string, flags int) int {
	/* _Py_open() must be called with the GIL held. */
	return _Py_open_impl(ts, pathname, flags, 1)
}

// Open a file with the specified flags (wrapper to open() function).
// Return a file descriptor on success. Set errno and return -1 on error.
//
// The file descriptor is created non-inheritable.
//
// If interrupted by a signal, fail with EINTR.
func _Py_open_noraise(ts *ThreadState, pathname string, flags int) int {
	return _Py_open_impl(ts, pathname, flags, 0)
}

// Open a file. Use _wfopen() on Windows, encode the path to the locale
// encoding and use fopen() otherwise.
//
// The file descriptor is created non-inheritable.
//
// If interrupted by a signal, fail with EINTR.
func _Py_wfopen(ts *ThreadState, path string, mode string) *os.File {
	var f *os.File
	if PySys_Audit(ts, "open", path, mode, 0) < 0 {
		return nil
	}
	var cpath *string
	var cmode [10]byte
	var r int
	r = wcstombs(ts, cmode[:], wcsFromString(mode))
	if r == DECODE_ERROR || r >= 10 {
		ts.errno = int(unix.EINVAL)
		return nil
	}
	cpath = _Py_EncodeLocaleRaw(ts, path, nil)
	if cpath == nil {
		return nil
	}
	f = fopen(ts, *cpath, string(cmode[:r]))
	if f == nil {
		return nil
	}
	if make_non_inheritable(ts, fileno(f)) < 0 {
		f.Close()
		return nil
	}
	return f
}

// _Py_fopen_obj is the deprecated alias of Py_fopen (pymain.go), from
// Include/cpython/fileutils.h.
func _Py_fopen_obj(ts *ThreadState, path Value, mode string) (*os.File, int) {
	return Py_fopen(ts, path, mode)
}

// Call fclose().
//
// On Windows, files opened by Py_fopen() in the Python DLL must be closed by
// the Python DLL to use the same C runtime version. Otherwise, calling
// fclose() directly can cause undefined behavior.
// orochi: fclose() returns 0, or EOF (-1) with errno set.
func Py_fclose(ts *ThreadState, file *os.File) int {
	if err := file.Close(); err != nil {
		ts.errno = posix_errno(err)
		return -1
	}
	return 0
}

// Read count bytes from fd into buf.
//
// On success, return the number of read bytes, it can be lower than count.
// If the current file offset is at or past the end of file, no bytes are read,
// and read() returns zero.
//
// On error, raise an exception, set errno and return -1.
//
// When interrupted by a signal (read() fails with EINTR), retry the syscall.
// If the Python signal handler raises an exception, the function returns -1
// (the syscall is not retried).
//
// Release the GIL to call read(). The caller must hold the GIL.
// orochi: buf and count are the slice buf.
func _Py_read(ts *ThreadState, fd int, buf []byte) int {
	return _Py_read_ex(ts, fd, buf, false)
}

// _Py_read_ex is _Py_read. orochi: in the thread that handles signals, the
// read waits until fd is readable, or until a signal whose action has no
// SA_RESTART interrupts it, as EINTR interrupts read in C
// (signalmodule_eintr.go); regular says that fd is a regular file, which
// is always readable, so that the read does not check (FileIO knows it).
func _Py_read_ex(ts *ThreadState, fd int, buf []byte, regular bool) int {
	var n int
	var err int
	async_err := 0

	/* _Py_read() must not be called with an exception set, otherwise the
	 * caller may think that read() was interrupted by a signal and the signal
	 * handler raised an exception. */

	count := len(buf)
	if count > _PY_READ_MAX {
		count = _PY_READ_MAX
	}

	for {
		var e eintr
		if !regular {
			e = eintr_start_restartable(ts)
		}
		_save := PyEval_SaveThread(ts)
		ts.errno = 0
		n = read_intr(ts, e, fd, buf[:count])
		/* save/restore errno because PyErr_CheckSignals()
		 * and PyErr_SetFromErrno() can modify it */
		err = ts.errno
		PyEval_RestoreThread(_save)
		if !(n < 0 && err == EINTR) {
			break
		}
		if async_err = PyErr_CheckSignals(ts); async_err != 0 {
			break
		}
	}

	if async_err != 0 {
		/* read() was interrupted by a signal (failed with EINTR)
		 * and the Python signal handler raised an exception */
		ts.errno = err
		return -1
	}
	if n < 0 {
		PyErr_SetFromErrno(ts, PyExc_OSError, err)
		ts.errno = err
		return -1
	}

	return n
}

// libc_read is read(2): the number of bytes read, or -1 with errno set.
func libc_read(ts *ThreadState, fd int, buf []byte) int {
	n, err := unix.Read(fd, buf)
	if err != nil {
		ts.errno = posix_errno(err)
		return -1
	}
	return n
}

// libc_write is write(2): the number of bytes written, or -1 with errno
// set.
func libc_write(ts *ThreadState, fd int, buf []byte) int {
	n, err := unix.Write(fd, buf)
	if err != nil {
		ts.errno = posix_errno(err)
		return -1
	}
	return n
}

// read_intr is libc_read for a read that e interrupts: it waits until fd
// is readable first (fd_wait_intr), and fails with EINTR when a signal
// interrupts the wait. The cancellation of a Run interrupts the read too,
// which waits when another thread took the bytes (cancel_read).
func read_intr(ts *ThreadState, e eintr, fd int, buf []byte) int {
	if len(buf) > 0 && fd_wait_intr(ts, e, fd, unix.POLLIN) < 0 {
		return -1
	}
	if len(buf) > 0 {
		if blocks, device := cancel_blocks(ts, e, fd, 0); blocks {
			return cancel_read(ts, e, fd, device, buf)
		}
	}
	return libc_read(ts, fd, buf)
}

// write_intr is libc_write for a write that e interrupts: it waits until
// fd is writable first (fd_wait_intr), and fails with EINTR when a signal
// interrupts the wait. A write that the kernel has begun is not
// interrupted by a signal: one larger than the room of a pipe or a socket
// blocks there until it is done. The cancellation of a Run interrupts it
// (cancel_write).
func write_intr(ts *ThreadState, e eintr, fd int, buf []byte) int {
	if len(buf) > 0 && fd_wait_intr(ts, e, fd, unix.POLLOUT) < 0 {
		return -1
	}
	if len(buf) > 0 {
		if blocks, device := cancel_blocks(ts, e, fd, len(buf)); blocks {
			return cancel_write(ts, e, fd, device, buf)
		}
	}
	return libc_write(ts, fd, buf)
}

// orochi: regular says that fd is a regular file, which is always
// writable, so that the write of the thread that handles signals does not
// wait for it (see _Py_read_ex).
func _Py_write_impl(ts *ThreadState, fd int, buf []byte, gil_held int, regular bool) int {
	var n int
	var err int
	async_err := 0

	count := len(buf)
	if count > _PY_WRITE_MAX {
		count = _PY_WRITE_MAX
	}

	if gil_held != 0 {
		for {
			var e eintr
			if !regular {
				e = eintr_start_restartable(ts)
			}
			_save := PyEval_SaveThread(ts)
			ts.errno = 0
			n = write_intr(ts, e, fd, buf[:count])
			/* save/restore errno because PyErr_CheckSignals()
			 * and PyErr_SetFromErrno() can modify it */
			err = ts.errno
			PyEval_RestoreThread(_save)
			if !(n < 0 && err == EINTR) {
				break
			}
			if async_err = PyErr_CheckSignals(ts); async_err != 0 {
				break
			}
		}
	} else {
		for {
			ts.errno = 0
			n = libc_write(ts, fd, buf[:count])
			err = ts.errno
			if !(n < 0 && err == EINTR) {
				break
			}
		}
	}

	if async_err != 0 {
		/* write() was interrupted by a signal (failed with EINTR)
		   and the Python signal handler raised an exception (if gil_held is
		   nonzero). */
		ts.errno = err
		return -1
	}
	if n < 0 {
		if gil_held != 0 {
			PyErr_SetFromErrno(ts, PyExc_OSError, err)
		}
		ts.errno = err
		return -1
	}

	return n
}

// Write count bytes of buf into fd.
//
// On success, return the number of written bytes, it can be lower than count
// including 0. On error, raise an exception, set errno and return -1.
//
// When interrupted by a signal (write() fails with EINTR), retry the syscall.
// If the Python signal handler raises an exception, the function returns -1
// (the syscall is not retried).
//
// Release the GIL to call write(). The caller must hold the GIL.
func _Py_write(ts *ThreadState, fd int, buf []byte) int {
	/* _Py_write() must not be called with an exception set, otherwise the
	 * caller may think that write() was interrupted by a signal and the signal
	 * handler raised an exception. */

	return _Py_write_impl(ts, fd, buf, 1, false)
}

// _Py_write_ex is _Py_write. orochi: regular says that fd is a regular
// file (see _Py_read_ex).
func _Py_write_ex(ts *ThreadState, fd int, buf []byte, regular bool) int {
	return _Py_write_impl(ts, fd, buf, 1, regular)
}

// Write count bytes of buf into fd.
//
// On success, return the number of written bytes, it can be lower than count
// including 0. On error, set errno and return -1.
//
// When interrupted by a signal (write() fails with EINTR), retry the syscall
// without calling the Python signal handler.
func _Py_write_noraise(ts *ThreadState, fd int, buf []byte) int {
	return _Py_write_impl(ts, fd, buf, 0, false)
}

// The caller must ensure "buffer" is big enough.
// orochi: buffer is the wide string that the join replaces, and bufsize
// the number of wide characters C's buffer holds.
func join_relfile(buffer *string, bufsize int,
	dirname string, relfile string) int {
	dirname = dirname[:strlen(dirname)]
	relfile = relfile[:strlen(relfile)]
	dirlen := wcslen(dirname)
	rellen := wcslen(relfile)
	maxlen := bufsize - 1
	if maxlen > MAXPATHLEN || dirlen >= maxlen || rellen >= maxlen-dirlen {
		return -1
	}
	if dirlen == 0 {
		// We do not add a leading separator.
		*buffer = relfile
	} else {
		joined := dirname
		if dirlen > 1 && dirname[len(dirname)-1] != SEP {
			joined += string(rune(SEP))
		}
		*buffer = joined + relfile
	}
	return 0
}

// Join the two paths together, like os.path.join().  Return NULL
// if memory could not be allocated.  The caller is responsible
// for calling PyMem_RawFree() on the result.
func _Py_join_relfile(dirname string, relfile string) *string {
	maxlen := wcslen(dirname) + 1 + wcslen(relfile)
	bufsize := maxlen + 1
	var filename string
	if join_relfile(&filename, bufsize, dirname, relfile) < 0 {
		return nil
	}
	return &filename
}

// Join the two paths together, like os.path.join().
//
//	dirname: the target buffer with the dirname already in place,
//	         including trailing NUL
//	relfile: this must be a relative path
//	bufsize: total allocated size of the buffer
//
// Return -1 if anything is wrong with the path lengths.
func _Py_add_relfile(dirname *string, relfile string, bufsize int) int {
	return join_relfile(dirname, bufsize, *dirname, relfile)
}

// _Py_find_basename returns the index (in wide characters) of the base
// name of filename: after its last separator, which is not its first
// character.
func _Py_find_basename(filename string) int {
	w := append(wcsFromString(filename), 0) // with C's null character
	for i := len(w) - 1; i > 0; i-- {
		if w[i] == SEP {
			return i + 1
		}
	}
	return 0
}

// Duplicate a file descriptor. The new file descriptor is created as
// non-inheritable. Return a new file descriptor on success, raise an OSError
// exception and return -1 on error.
//
// The GIL is released to call dup(). The caller must hold the GIL.
func _Py_dup(ts *ThreadState, fd int) int {
	// HAVE_FCNTL_H and F_DUPFD_CLOEXEC are defined.
	_save := PyEval_SaveThread(ts)
	newfd := libc_fcntl(ts, fd, unix.F_DUPFD_CLOEXEC, 0)
	PyEval_RestoreThread(_save)
	if newfd < 0 && collectDescriptors(ts) { // orochi: dropped_files.go
		newfd = libc_fcntl(ts, fd, unix.F_DUPFD_CLOEXEC, 0)
	}
	fd = newfd
	if fd < 0 {
		PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
		return -1
	}

	return fd
}

// Get the blocking mode of the file descriptor.
// Return 0 if the O_NONBLOCK flag is set, 1 if the flag is cleared,
// raise an exception and return -1 on error.
func _Py_get_blocking(ts *ThreadState, fd int) int {
	var flags int
	flags = libc_fcntl(ts, fd, unix.F_GETFL, 0)
	if flags < 0 {
		PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
		return -1
	}

	if flags&unix.O_NONBLOCK != 0 {
		return 0
	}
	return 1
}

// Set the blocking mode of the specified file descriptor.
//
// Set the O_NONBLOCK flag if blocking is False, clear the O_NONBLOCK flag
// otherwise.
//
// Return 0 on success, raise an exception and return -1 on error.
func _Py_set_blocking(ts *ThreadState, fd int, blocking int) int {
	/* bpo-41462: On VxWorks, ioctl(FIONBIO) only works on sockets.
	   Use fcntl() instead. */
	// HAVE_SYS_IOCTL_H and FIONBIO are defined.
	arg := 0
	if blocking == 0 {
		arg = 1
	}
	if err := unix.IoctlSetPointerInt(fd, FIONBIO, arg); err != nil {
		ts.errno = posix_errno(err)
		goto error
	}
	return 0

error:
	PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
	return -1
}

// _Py_GetLocaleconvNumeric is left out (see the top of the file), and
// _Py_closerange is the platform files': the C libraries have different
// functions for it.

// Ticks per second used by clock() and times() functions.
// See os.times() and time.process_time() implementations.
// orochi: C's long is an int64. It takes no thread state: sysconf() of
// _SC_CLK_TCK does not fail.
func _Py_GetTicksPerSecond(ticks_per_second *int64) int {
	// HAVE_SYSCONF and _SC_CLK_TCK are defined.
	value := sysconf_SC_CLK_TCK()
	if value < 1 {
		return -1
	}
	*ticks_per_second = value
	return 0
}

// Check if a file descriptor is valid or not.
// Return 0 if the file descriptor is invalid, return non-zero otherwise.
func _Py_IsValidFD(ts *ThreadState, fd int) int {
	/* dup() is faster than fstat(): fstat() can require input/output operations,
	   whereas dup() doesn't. There is a low risk of EMFILE/ENFILE at Python
	   startup. Problem: dup() doesn't check if the file descriptor is valid on
	   some platforms.

	   fcntl(fd, F_GETFD) is even faster, because it only checks the process table.
	   It is preferred over dup() when available, since it cannot fail with the
	   "too many open files" error (EMFILE).

	   bpo-30225: On macOS Tiger, when stdout is redirected to a pipe and the other
	   side of the pipe is closed, dup(1) succeed, whereas fstat(1, &st) fails with
	   EBADF. FreeBSD has similar issue (bpo-32849).

	   Only use dup() on Linux where dup() is enough to detect invalid FD
	   (bpo-32849).
	*/
	if fd < 0 {
		return 0
	}
	// F_GETFD on linux and Apple's platforms
	if libc_fcntl(ts, fd, unix.F_GETFD, 0) >= 0 {
		return 1
	}
	return 0
}

/* --- Include/internal/pycore_fileutils.h ----------------------------- */

/* A routine to check if a file descriptor can be select()-ed. */
func _PyIsSelectable_fd(fd int) bool {
	return uint32(fd) < FD_SETSIZE
}

// FD_SETSIZE is the size of select()'s fd_set on darwin and linux.
const FD_SETSIZE = 1024

/* --- Objects/unicodeobject.c ---------------------------------------- */

// UTF-8 decoder: use surrogateescape error handler if 'surrogateescape' is
// non-zero, use strict error handler otherwise.
//
// On success, write a pointer to a newly allocated wide character string into
// *wstr (use PyMem_RawFree() to free the memory) and write the output length
// (in number of wchar_t units) into *wlen (if wlen is set).
//
// On memory allocation failure, return -1.
//
// On decoding error (if surrogateescape is zero), return -2. If wlen is
// non-NULL, write the start of the illegal byte sequence into *wlen. If reason
// is not NULL, write the decoding error message into *reason.
// orochi: s and size are the string s.
func _Py_DecodeUTF8Ex(s string, wstr *string, wlen *int,
	reason *string, errors _Py_error_handler) int {
	orig_s := 0
	var e int
	var unicode []uint32
	var outpos int

	surrogateescape := 0
	surrogatepass := 0
	switch errors {
	case _Py_ERROR_STRICT:
	case _Py_ERROR_SURROGATEESCAPE:
		surrogateescape = 1
	case _Py_ERROR_SURROGATEPASS:
		surrogatepass = 1
	default:
		return -3
	}

	size := len(s)
	/* Note: size will always be longer than the resulting Unicode
	   character count */
	if maxSsize/4-1 < size { // PY_SSIZE_T_MAX / sizeof(wchar_t) - 1
		return -1
	}

	unicode = make([]uint32, size+1)

	/* Unpack UTF-8 encoded data */
	p := 0 // C's s
	e = size
	outpos = 0
	for p < e {
		var ch rune
		// SIZEOF_WCHAR_T == 4
		ch = ucslib_utf8_decode(s, &p, e, unicode, &outpos, MAX_UNICODE)
		if ch > 0xFF {
			panic("orochi: unreachable: _Py_DecodeUTF8Ex") // Py_UNREACHABLE()
		} else {
			if ch == 0 && p == e {
				break
			}

			if surrogateescape != 0 {
				unicode[outpos] = 0xDC00 + uint32(s[p])
				outpos++
				p++
			} else {
				/* Is it a valid three-byte code? */
				if surrogatepass != 0 &&
					e-p >= 3 &&
					s[p]&0xf0 == 0xe0 &&
					s[p+1]&0xc0 == 0x80 &&
					s[p+2]&0xc0 == 0x80 {
					ch = rune(s[p]&0x0f)<<12 + rune(s[p+1]&0x3f)<<6 + rune(s[p+2]&0x3f)
					p += 3
					unicode[outpos] = uint32(ch)
					outpos++
				} else {
					if reason != nil {
						switch ch {
						case 0:
							*reason = "unexpected end of data"
						case 1:
							*reason = "invalid start byte"
						/* 2, 3, 4 */
						default:
							*reason = "invalid continuation byte"
						}
					}
					if wlen != nil {
						*wlen = p - orig_s
					}
					return -2
				}
			}
		}
	}
	if wlen != nil {
		*wlen = outpos
	}
	*wstr = wcsToString(unicode[:outpos])
	return 0
}

// orochi: arg and arglen are the string arg; the result is NULL (nil) on
// error, with *wlen set to the error.
func _Py_DecodeUTF8_surrogateescape(arg string, wlen *int) *string {
	var wstr string
	res := _Py_DecodeUTF8Ex(arg,
		&wstr, wlen,
		nil, _Py_ERROR_SURROGATEESCAPE)
	if res != 0 {
		/* _Py_DecodeUTF8Ex() must support _Py_ERROR_SURROGATEESCAPE */
		if wlen != nil {
			*wlen = res // (size_t)res
		}
		return nil
	}
	return &wstr
}

// UTF-8 encoder.
//
// On success, return 0 and write the newly allocated character string (use
// PyMem_Free() to free the memory) into *str.
//
// On encoding failure, return -2 and write the position of the invalid
// surrogate character into *error_pos (if error_pos is set) and the decoding
// error message into *reason (if reason is set).
//
// On memory allocation failure, return -1.
// orochi: without raw_malloc (see the top of the file).
func _Py_EncodeUTF8Ex(text string, str *string, error_pos *int,
	reason *string, errors _Py_error_handler) int {
	const max_char_size = 4
	wtext := wcsFromString(text)
	length := len(wtext) // wcslen(text)

	surrogateescape := 0
	surrogatepass := 0
	switch errors {
	case _Py_ERROR_STRICT:
	case _Py_ERROR_SURROGATEESCAPE:
		surrogateescape = 1
	case _Py_ERROR_SURROGATEPASS:
		surrogatepass = 1
	default:
		return -3
	}

	if length > maxSsize/max_char_size-1 {
		return -1
	}
	bytes := make([]byte, 0, (length+1)*max_char_size)

	var i int
	for i = 0; i < length; {
		ch_pos := i
		ch := wtext[i]
		i++
		// Py_UNICODE_SIZE == 4: there are no surrogate pairs to join.

		if ch < 0x80 {
			/* Encode ASCII */
			bytes = append(bytes, byte(ch))

		} else if ch < 0x0800 {
			/* Encode Latin-1 */
			bytes = append(bytes, byte(0xc0|(ch>>6)), byte(0x80|(ch&0x3f)))
		} else if Py_UNICODE_IS_SURROGATE(ch) && surrogatepass == 0 {
			/* surrogateescape error handler */
			if surrogateescape == 0 || !(0xDC80 <= ch && ch <= 0xDCFF) {
				if error_pos != nil {
					*error_pos = ch_pos
				}
				if reason != nil {
					*reason = "encoding error"
				}
				return -2
			}
			bytes = append(bytes, byte(ch&0xff))
		} else if ch < 0x10000 {
			bytes = append(bytes, byte(0xe0|(ch>>12)), byte(0x80|((ch>>6)&0x3f)), byte(0x80|(ch&0x3f)))
		} else { /* ch >= 0x10000 */
			/* Encode UCS4 Unicode ordinals */
			bytes = append(bytes, byte(0xf0|(ch>>18)), byte(0x80|((ch>>12)&0x3f)),
				byte(0x80|((ch>>6)&0x3f)), byte(0x80|(ch&0x3f)))
		}
	}
	*str = string(bytes)
	return 0
}

func unicode_encode_locale(ts *ThreadState, unicode Value, error_handler _Py_error_handler,
	current_locale int) Value {
	// PyUnicode_AsWideCharString(unicode, &wlen)
	if !PyUnicode_Check(unicode) {
		PyErr_BadArgument(ts)
		return NULL
	}
	wstr := PyUnicode_AsUTF8(asStr(unicode))
	wlen := PyUnicode_GET_LENGTH(asStr(unicode))

	if wlen != wcslen(wstr) {
		PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
		return NULL
	}

	var str string
	var error_pos int
	var reason string
	res := _Py_EncodeLocaleEx(ts, wstr, &str, &error_pos, &reason,
		current_locale, error_handler)

	if res != 0 {
		if res == -2 {
			// orochi: PyObject_CallFunction(PyExc_UnicodeEncodeError,
			// "sOnns", ...) builds the arguments from its format.
			exc := PyObject_CallFunctionObjArgs(ts, typeValue(PyExc_UnicodeEncodeError),
				PyUnicode_FromString("locale"), unicode,
				MakeInt(int64(error_pos)),
				MakeInt(int64(error_pos+1)),
				PyUnicode_FromString(reason))
			if !exc.IsNULL() {
				PyCodec_StrictErrors(ts, exc)
			}
		} else if res == -3 {
			PyErr_SetString(ts, PyExc_ValueError, "unsupported error handler")
		} else {
			PyErr_NoMemory(ts)
		}
		return NULL
	}

	return PyBytes_FromString(str)
}

// PyUnicode_EncodeLocale encodes unicode to the encoding of the current
// locale (LC_CTYPE) with the error handler errors ("strict" or
// "surrogateescape").
func PyUnicode_EncodeLocale(ts *ThreadState, unicode Value, errors cstring) Value {
	error_handler := _Py_GetErrorHandler(errors)
	return unicode_encode_locale(ts, unicode, error_handler, 1)
}

// orochi: str and len are the string str, which C reads up to the null
// byte that must follow it.
func unicode_decode_locale(ts *ThreadState, str string,
	errors _Py_error_handler, current_locale int) Value {
	if strings.IndexByte(str, 0) >= 0 { // str[len] != '\0' || len != strlen(str)
		PyErr_SetString(ts, PyExc_ValueError, "embedded null byte")
		return NULL
	}

	var wstr string
	var wlen int
	var reason string
	res := _Py_DecodeLocaleEx(ts, str, &wstr, &wlen, &reason,
		current_locale, errors)
	if res != 0 {
		if res == -2 {
			// orochi: PyObject_CallFunction(PyExc_UnicodeDecodeError,
			// "sy#nns", ...) builds the arguments from its format.
			exc := PyObject_CallFunctionObjArgs(ts, typeValue(PyExc_UnicodeDecodeError),
				PyUnicode_FromString("locale"), PyBytes_FromString(str),
				MakeInt(int64(wlen)),
				MakeInt(int64(wlen+1)),
				PyUnicode_FromString(reason))
			if !exc.IsNULL() {
				PyCodec_StrictErrors(ts, exc)
			}
		} else if res == -3 {
			PyErr_SetString(ts, PyExc_ValueError, "unsupported error handler")
		} else {
			PyErr_NoMemory(ts)
		}
		return NULL
	}

	// PyUnicode_FromWideChar(wstr, wlen)
	return PyUnicode_FromString(wstr)
}

// PyUnicode_DecodeLocaleAndSize decodes str from the encoding of the
// current locale (LC_CTYPE) with the error handler errors ("strict" or
// "surrogateescape"). orochi: str carries its size.
func PyUnicode_DecodeLocaleAndSize(ts *ThreadState, str string,
	errors cstring) Value {
	error_handler := _Py_GetErrorHandler(errors)
	return unicode_decode_locale(ts, str, error_handler, 1)
}

// PyUnicode_DecodeLocale is PyUnicode_DecodeLocaleAndSize of the C string
// str: up to its first null byte.
func PyUnicode_DecodeLocale(ts *ThreadState, str string, errors cstring) Value {
	size := strlen(str)
	error_handler := _Py_GetErrorHandler(errors)
	return unicode_decode_locale(ts, str[:size], error_handler, 1)
}
