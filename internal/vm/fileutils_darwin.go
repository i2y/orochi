// What Python/fileutils.c (see fileutils.go) and the C library it calls do
// on darwin: Apple's Libc. fopen_mode, libc_setlocale_ctype and
// libc_cachedRuneLocale are translations of its stdio/FreeBSD/flags.c,
// locale/FreeBSD/setlocale.c and locale/FreeBSD/setrunelocale.c (Copyright (c)
// The Regents of the University of California, and the FreeBSD Project for
// setlocale.c); their notices are in sections 5.7 to 5.9 of
// THIRD_PARTY_NOTICES.md.

package vm

import (
	"os"
	"strings"
	"sync"

	"golang.org/x/sys/unix"
)

// On Windows, the count parameter of read() is an int (bpo-9015, bpo-9611).
// On macOS 10.13, read() and write() with more than INT_MAX bytes
// fail with EINVAL (bpo-24658).
const (
	_PY_READ_MAX  = INT_MAX
	_PY_WRITE_MAX = INT_MAX
)

// The ioctl requests of <sys/filio.h>: _IO('f', 1), _IO('f', 2) and
// _IOW('f', 126, int).
const (
	FIOCLEX  uint = 0x20006601
	FIONCLEX uint = 0x20006602
	FIONBIO  uint = 0x8004667e
)

// defined_O_PATH says whether <fcntl.h> defines O_PATH.
const defined_O_PATH = false

// FIODTYPE is the ioctl request of <sys/filio.h> that gets a device's
// type: _IOR('f', 122, int).
const FIODTYPE uint = 0x4004667a

// D_TTY is the type of a terminal (<sys/conf.h>).
const D_TTY = 3

// isatty is isatty(3) of Apple's Libc: 1 when the type of the device of fd
// is D_TTY, else 0 with errno set (the master of a pseudo-terminal is a
// terminal, though tcgetattr() fails for it).
func isatty(ts *ThreadState, fd int) int {
	typ, err := unix.IoctlGetInt(fd, FIODTYPE)
	if err != nil {
		ts.errno = posix_errno(err)
		return 0
	}
	if typ == D_TTY {
		return 1
	}
	ts.errno = int(unix.ENOTTY)
	return 0
}

// UTF-8 of Apple's Libc (_UTF8_mbrtowc): sequences of at most 4 bytes,
// characters up to U+10FFFF.
const (
	libc_utf8_max_len      = 4
	libc_utf8_max     rune = 0x10ffff
)

// sysconf_SC_CLK_TCK is sysconf(_SC_CLK_TCK): CLK_TCK.
func sysconf_SC_CLK_TCK() int64 {
	return 100
}

/* Closes all file descriptors in [first, last], ignoring errors. */
// orochi: Apple's Libc has neither close_range() nor closefrom(), nor
// fdwalk() (HAVE_CLOSE_RANGE, USE_CLOSEFROM and USE_FDWALK are not
// defined), so this is the close() loop.
func _Py_closerange(first int, last int) {
	first = max(first, 0)
	for i := first; i <= last; i++ {
		/* Ignore errors */
		unix.Close(i)
	}
}

// fopen_mode returns the flags of open() for the mode of fopen(), as
// __sflags() of Apple's Libc reads it; ok is false (EINVAL) when it does
// not start with r, w or a.
func fopen_mode(mode string) (oflags int, ok bool) {
	var m, o int

	if mode == "" {
		return 0, false
	}
	switch mode[0] {
	case 'r': /* open for reading */
		m = unix.O_RDONLY
		o = 0
	case 'w': /* open for writing */
		m = unix.O_WRONLY
		o = unix.O_CREAT | unix.O_TRUNC
	case 'a': /* open for appending */
		m = unix.O_WRONLY
		o = unix.O_CREAT | unix.O_APPEND
	default: /* illegal mode */
		return 0, false
	}
	mode = mode[1:]

	/* [rwa]\+ or [rwa]b\+ means read and write */
	if strings.HasPrefix(mode, "b") {
		mode = mode[1:]
	}
	if strings.HasPrefix(mode, "+") {
		m = unix.O_RDWR
		mode = mode[1:]
		if strings.HasPrefix(mode, "b") {
			mode = mode[1:]
		}
	}
	if strings.HasPrefix(mode, "x") {
		o |= unix.O_EXCL
	}
	return m | o, true
}

// libc_C_ctype returns the LC_CTYPE of the C locale: _DefaultRuneLocale,
// whose encoding is NONE.
func libc_C_ctype() *libc_ctype {
	return &libc_ctype{name: "C", codeset: "US-ASCII", enc: libc_enc_bytes}
}

// Limits of Apple's Libc's locales (setlocale.h, <sys/syslimits.h>).
const (
	libc_ENCODING_LEN = 31
	libc_CATEGORY_LEN = 11
	libc_PATH_MAX     = 1024
	libc_PATH_LOCALE  = "/usr/share/locale" // _PATH_LOCALE
)

// libc_cachedRuneLocale is CachedRuneLocale of Apple's Libc's
// __setrunelocale(): the locale that it last loaded from its LC_CTYPE file,
// which it uses again, without reading the file, for the same name.
var libc_cachedRuneLocale struct {
	sync.Mutex
	ctype *libc_ctype
}

// libc_setlocale_ctype is setlocale(LC_CTYPE, locale) of Apple's Libc
// (setlocale(), __get_locale_env(), loadlocale(), __detect_path_locale()
// and __setrunelocale()), environ being the environment: it returns the
// locale, or nil when the locale cannot be loaded (setlocale() fails, and
// the locale stays as it was).
// orochi: of the LC_CTYPE file, _Read_RuneMagi() checks the size, the
// magic and the tables; this reads the size, the magic and the encoding
// only, which is what the conversions use.
func libc_setlocale_ctype(environ []string, locale string) *libc_ctype {
	name := locale
	if name == "" {
		// __get_locale_env(LC_CTYPE)
		env, ok := getenv(environ, "LC_ALL")
		if !ok || env == "" {
			env, ok = getenv(environ, "LC_CTYPE")
		}
		if !ok || env == "" {
			env, ok = getenv(environ, "LANG")
		}
		if !ok || env == "" {
			env = "C"
		}
		name = env
	}
	if len(name) > libc_ENCODING_LEN {
		return nil // EINVAL
	}

	// loadlocale(LC_CTYPE)
	if name == "." || name == ".." || strings.Contains(name, "/") {
		return nil // EINVAL
	}
	// __detect_path_locale()
	pathLocale := libc_PATH_LOCALE
	if p, ok := getenv(environ, "PATH_LOCALE"); ok && !unix.Issetugid() {
		if len(p)+1+libc_ENCODING_LEN+1+libc_CATEGORY_LEN >= libc_PATH_MAX {
			return nil // ENAMETOOLONG
		}
		pathLocale = p
	}

	// __setrunelocale(name)
	/*
	 * The "C" and "POSIX" locale are always here.
	 */
	if name == "C" || name == "POSIX" {
		ctype := libc_C_ctype()
		ctype.name = name
		ctype.codeset = libc_codeset(name)
		return ctype
	}
	/*
	 * If the locale name is the same as our cache, use the cache.
	 */
	libc_cachedRuneLocale.Lock()
	cached := libc_cachedRuneLocale.ctype
	libc_cachedRuneLocale.Unlock()
	if cached != nil && cached.name == name {
		ctype := *cached
		return &ctype
	}
	/*
	 * Slurp the locale file into the cache.
	 */
	data, err := os.ReadFile(pathLocale + "/" + name + "/LC_CTYPE")
	if err != nil && pathLocale != libc_PATH_LOCALE {
		// orochi: Apple's Libc then looks in _PATH_LOCALE, which
		// FreeBSD's does not (observed: a name that PATH_LOCALE does not
		// have is that of _PATH_LOCALE, while a bad file of PATH_LOCALE
		// fails).
		data, err = os.ReadFile(libc_PATH_LOCALE + "/" + name + "/LC_CTYPE")
	}
	if err != nil {
		return nil
	}
	// _Read_RuneMagi(): sizeof(_FileRuneLocale) is 3132 bytes: the magic
	// (8 bytes), the encoding (32 bytes), the three tables of 256 values
	// and five counts of 4 bytes.
	if len(data) < 3132 || string(data[:8]) != "RuneMagB" {
		return nil // EFTYPE
	}
	encoding := string(data[8:40])
	encoding = encoding[:strlen(encoding)]
	var enc libc_encoding
	switch {
	case encoding == "NONE:US-ASCII":
		enc = libc_enc_ascii // _ascii_init()
	case strings.HasPrefix(encoding, "NONE"):
		enc = libc_enc_bytes // _none_init()
	case encoding == "UTF-8":
		enc = libc_enc_utf8 // _UTF8_init()
	case strings.HasPrefix(encoding, "EUC"), encoding == "GB18030",
		encoding == "GB2312", encoding == "GBK", encoding == "BIG5",
		encoding == "MSKanji", encoding == "UTF2":
		enc = libc_enc_unsupported
	default:
		return nil // EFTYPE
	}
	ctype := &libc_ctype{name: name, codeset: libc_codeset(name), enc: enc}
	/*
	 * Save the cache.
	 */
	saved := *ctype
	libc_cachedRuneLocale.Lock()
	libc_cachedRuneLocale.ctype = &saved
	libc_cachedRuneLocale.Unlock()
	return ctype
}

// libc_codeset is nl_langinfo(CODESET) of Apple's Libc in the LC_CTYPE
// locale name: what follows the dot of the name, US-ASCII for C and
// POSIX, UTF-8 for UTF-8, else the empty string.
func libc_codeset(name string) string {
	if _, cs, ok := strings.Cut(name, "."); ok {
		return cs
	} else if name == "C" || name == "POSIX" {
		return "US-ASCII"
	} else if name == "UTF-8" {
		return "UTF-8"
	}
	return ""
}

// fs_encoding_is_utf8 says whether the file system encoding is UTF-8
// whatever the locale: _Py_FORCE_UTF8_FS_ENCODING is defined on Apple's
// platforms (pyport.h), where _Py_DecodeLocaleEx and encode_locale_ex with
// current_locale 0 are UTF-8.
func fs_encoding_is_utf8(ts *ThreadState) bool { return true }

// run_locale_ctype is nil: the start-up decodes from UTF-8 too.
func run_locale_ctype(runtime *_PyRuntimeState) *libc_ctype { return nil }
