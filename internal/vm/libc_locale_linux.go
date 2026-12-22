// The locale of the C library of linux (libc_locale.go), from its
// documentation: POSIX (the POSIX locale in the chapter Locale, and
// <langinfo.h>) and the manual pages setlocale(3), locale(5), locale(7),
// localeconv(3) and nl_langinfo(3).
//
// orochi: the format of the data that localedef(1) installs for a locale is
// not documented, so they are not read, but for the codeset of its LC_CTYPE
// (libc_setlocale_ctype).
//   - "C" and "POSIX" are the POSIX locale, and "C.UTF-8", which is always
//     there, is that locale with the codeset UTF-8.
//   - LC_CTYPE and LC_MESSAGES take the name of any other locale that is
//     installed. It gives its codeset, and the language of the catalogs of
//     libintl; yesexpr and noexpr stay those of the POSIX locale.
//   - LC_NUMERIC, LC_TIME, LC_COLLATE, LC_MONETARY, and so LC_ALL, do not:
//     setlocale() fails for such a name, as for one that is not installed,
//     so a program does not take the decimal point, the names of the days
//     and the order of strings of the POSIX locale for another's.
//   - setlocale(category, "") of a program that starts in such a locale
//     succeeds, and leaves these four categories in the POSIX locale. The
//     name that it returns says so.

package vm

import (
	"runtime"
	"slices"
	"strings"

	"golang.org/x/sys/unix"
)

// The categories of <locale.h>, with the values that Lib/locale.py gives
// them. orochi: the C library's own (LC_PAPER and the others of locale(7))
// are left out: the _locale module does not have them.
const (
	LC_CTYPE     lc_category = 0
	LC_NUMERIC   lc_category = 1
	LC_TIME      lc_category = 2
	LC_COLLATE   lc_category = 3
	LC_MONETARY  lc_category = 4
	LC_MESSAGES  lc_category = 5
	LC_ALL       lc_category = 6
	libc_LC_LAST             = 7
)

// libc_CHAR_MAX is CHAR_MAX of the platform's C: char has no sign in the
// ABI of most architectures.
var libc_CHAR_MAX = func() int64 {
	switch runtime.GOARCH {
	case "386", "amd64", "loong64", "mips", "mipsle", "mips64", "mips64le":
		return 127
	}
	return 255
}()

// libc_categories are the environment variables of the categories.
var libc_categories = [libc_LC_LAST]string{
	"LC_CTYPE",
	"LC_NUMERIC",
	"LC_TIME",
	"LC_COLLATE",
	"LC_MONETARY",
	"LC_MESSAGES",
	"LC_ALL",
}

// libc_locale_variables are the variables that a sandboxed setlocale()
// reads.
var libc_locale_variables = append([]string{"LANG"}, libc_categories[:]...)

// libc_collate is an LC_COLLATE locale: nothing (see above).
type libc_collate = struct{}

func libc_valid_category(category lc_category) bool {
	return 0 <= category && category < libc_LC_LAST
}

// name is setlocale(category, NULL). For LC_ALL it is the name that all
// categories have, or a string that names each: setlocale(3) says that its
// form is the C library's own, and that a later setlocale() takes it.
func (loc *libc_locale) name(category lc_category) string {
	if category != LC_ALL {
		return loc.names[category]
	}
	names := loc.names[:LC_ALL]
	if !slices.ContainsFunc(names, func(name string) bool { return name != names[0] }) {
		return names[0]
	}
	parts := make([]string, len(names))
	for i, name := range names {
		parts[i] = libc_categories[i] + "=" + name
	}
	return strings.Join(parts, ";")
}

// libc_new_categories finds the names of the categories that
// setlocale(category, locale) sets (nil: not set).
func libc_new_categories(environ []string, current *libc_locale, category lc_category, locale string) (names [libc_LC_LAST]*string, ok bool) {
	ok = true
	set := func(i lc_category, name string) {
		if name == "" {
			name = libc_locale_env(environ, libc_categories[i])
			if !libc_has_locale_data(i, name) {
				// See above: "C", if there is such a locale at all.
				if libc_load_ctype(environ, name) == nil {
					ok = false
				}
				name = "C"
			}
		}
		if name == "POSIX" {
			name = "C"
		}
		names[i] = &name
	}
	switch {
	case category != LC_ALL:
		set(category, locale)
	case !strings.Contains(locale, "="):
		for i := range LC_ALL {
			set(i, locale)
		}
	default:
		// A string that names each category (see name).
		for _, part := range strings.Split(locale, ";") {
			variable, name, _ := strings.Cut(part, "=")
			i := lc_category(slices.Index(libc_categories[:LC_ALL], variable))
			if i < 0 || name == "" {
				return names, false
			}
			set(i, name)
		}
	}
	return names, ok
}

// libc_has_locale_data reports whether orochi has the data of the locale
// name for the category (see above).
func libc_has_locale_data(category lc_category, name string) bool {
	switch category {
	case LC_CTYPE, LC_MESSAGES:
		return true
	}
	return name == "C" || name == "POSIX" || name == "C.UTF-8" || name == "C.utf8"
}

// libc_load_ctype is libc_setlocale_ctype(environ, name) with the C.UTF-8
// locale, which is always there.
func libc_load_ctype(environ []string, name string) *libc_ctype {
	ctype := libc_setlocale_ctype(environ, name)
	if ctype == nil && (name == "C.UTF-8" || name == "C.utf8") {
		return &libc_ctype{name: name, codeset: "UTF-8", enc: libc_enc_utf8}
	}
	return ctype
}

// load sets category to the locale name, and returns false when there is no
// such locale, or none that orochi can use.
func (loc *libc_locale) load(environ []string, category lc_category, name string) bool {
	if !libc_has_locale_data(category, name) {
		return false
	}
	ctype := libc_load_ctype(environ, name)
	if ctype == nil {
		return false
	}
	loc.names[category] = name
	if category == LC_CTYPE {
		loc.ctype = ctype
	}
	return true
}

// The constants of <langinfo.h>. POSIX names them and leaves their values to
// the C library: these are the ones that the _locale module of CPython has on
// linux.
const (
	_CODESET     = 14
	_RADIXCHAR   = 0x10000
	_THOUSEP     = 0x10001
	_ABDAY_1     = 0x20000
	_DAY_1       = 0x20007
	_ABMON_1     = 0x2000e
	_MON_1       = 0x2001a
	_AM_STR      = 0x20026
	_PM_STR      = 0x20027
	_D_T_FMT     = 0x20028
	_D_FMT       = 0x20029
	_T_FMT       = 0x2002a
	_T_FMT_AMPM  = 0x2002b
	_ERA         = 0x2002c
	_ERA_D_FMT   = 0x2002e
	_ALT_DIGITS  = 0x2002f
	_ERA_D_T_FMT = 0x20030
	_ERA_T_FMT   = 0x20031
	__DATE_FMT   = 0x2006c
	_CRNCYSTR    = 0x4000f
	_YESEXPR     = 0x50000
	_NOEXPR      = 0x50001
)

// langinfo_platform are the constants of langinfo_constants that not every
// platform has.
var langinfo_platform = []langinfo_constant{
	{"_DATE_FMT", __DATE_FMT, LC_TIME},
}

// locale_gettext_methods are the functions of libintl of the _locale
// module.
var locale_gettext_methods = locale_libintl_methods

// nl_langinfo is nl_langinfo(item) in the locale loc.
func (loc *libc_locale) nl_langinfo(item int) string {
	time := loc.time
	switch {
	case _DAY_1 <= item && item < _DAY_1+DAYSPERWEEK:
		return time.weekday[item-_DAY_1]
	case _ABDAY_1 <= item && item < _ABDAY_1+DAYSPERWEEK:
		return time.wday[item-_ABDAY_1]
	case _MON_1 <= item && item < _MON_1+MONSPERYEAR:
		return time.month[item-_MON_1]
	case _ABMON_1 <= item && item < _ABMON_1+MONSPERYEAR:
		return time.mon[item-_ABMON_1]
	}
	switch item {
	case _CODESET:
		return loc.ctype.codeset
	case _D_T_FMT:
		return time.c_fmt
	case _D_FMT:
		return time.x_fmt
	case _T_FMT:
		return time.X_fmt
	case _T_FMT_AMPM:
		return time.ampm_fmt
	case __DATE_FMT:
		return time.date_fmt
	case _AM_STR:
		return time.am
	case _PM_STR:
		return time.pm
	case _CRNCYSTR:
		return "-" // no symbol, in front of the value
	case _RADIXCHAR:
		return loc.numeric.decimal_point
	case _THOUSEP:
		return loc.numeric.thousands_sep
	case _YESEXPR:
		return loc.messages.yesexpr
	case _NOEXPR:
		return loc.messages.noexpr
	}
	// The POSIX locale has no eras and no alternative digits.
	return ""
}

// wcscoll is wcscoll(a, b) in the locale loc: the order of the code points,
// of which wcscoll(3) gives the sign only. a and b end with a null.
func (loc *libc_locale) wcscoll(a, b []rune) int {
	return min(max(wcscmp(a, b), -1), 1)
}

// wcsxfrm is wcsxfrm(dst, s, len(dst)) in the locale loc, with errno. s ends
// with a null.
func (loc *libc_locale) wcsxfrm(dst []rune, s []rune) (int, unix.Errno) {
	n := len(s) - 1
	if len(dst) > 0 {
		dst[copy(dst[:len(dst)-1], s[:n])] = 0
	}
	return n, 0
}

// libc_multibyte_mbrtowc and libc_multibyte_wcrtomb convert in the
// multibyte encodings other than UTF-8, which orochi does not translate.
func libc_multibyte_mbrtowc(ts *ThreadState, ctype *libc_ctype, pwc *rune, s string) (n int, ok bool) {
	return 0, false
}

func libc_multibyte_wcrtomb(ts *ThreadState, ctype *libc_ctype, b []byte, wc rune) (_ []byte, ok, found bool) {
	return b, false, false
}
