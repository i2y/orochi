// The locale of Apple's Libc (libc_locale.go). setlocale() and the search for
// the files of a locale are those of its setlocale.c (see the notice below).
// The files of LC_NUMERIC, LC_MONETARY, LC_TIME and LC_MESSAGES under
// /usr/share/locale are text, one item to a line; how they are read here
// comes from the files, the manual pages localeconv(3) and nl_langinfo(3),
// and comparisons with CPython in every locale of macOS. The collation,
// whose files are binary, the multibyte encodings other than UTF-8 and the
// classes of characters are libSystem's, called with a locale_t of
// newlocale(3), which does not touch the locale of the process.

// The notice of setlocale.c (locale/FreeBSD of Apple's Libc):
/*
 * Copyright (c) 1996 - 2002 FreeBSD Project
 * Copyright (c) 1991, 1993
 *	The Regents of the University of California.  All rights reserved.
 *
 * This code is derived from software contributed to Berkeley by
 * Paul Borman at Krystal Technologies.
 *
 * Redistribution and use in source and binary forms, with or without
 * modification, are permitted provided that the following conditions
 * are met:
 * 1. Redistributions of source code must retain the above copyright
 *    notice, this list of conditions and the following disclaimer.
 * 2. Redistributions in binary form must reproduce the above copyright
 *    notice, this list of conditions and the following disclaimer in the
 *    documentation and/or other materials provided with the distribution.
 * 4. Neither the name of the University nor the names of its contributors
 *    may be used to endorse or promote products derived from this software
 *    without specific prior written permission.
 *
 * THIS SOFTWARE IS PROVIDED BY THE REGENTS AND CONTRIBUTORS ``AS IS'' AND
 * ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT LIMITED TO, THE
 * IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR A PARTICULAR PURPOSE
 * ARE DISCLAIMED.  IN NO EVENT SHALL THE REGENTS OR CONTRIBUTORS BE LIABLE
 * FOR ANY DIRECT, INDIRECT, INCIDENTAL, SPECIAL, EXEMPLARY, OR CONSEQUENTIAL
 * DAMAGES (INCLUDING, BUT NOT LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS
 * OR SERVICES; LOSS OF USE, DATA, OR PROFITS; OR BUSINESS INTERRUPTION)
 * HOWEVER CAUSED AND ON ANY THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT
 * LIABILITY, OR TORT (INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY
 * OUT OF THE USE OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF
 * SUCH DAMAGE.
 */
package vm

import (
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The categories of <locale.h>.
const (
	LC_ALL       lc_category = 0
	LC_COLLATE   lc_category = 1
	LC_CTYPE     lc_category = 2
	LC_MONETARY  lc_category = 3
	LC_NUMERIC   lc_category = 4
	LC_TIME      lc_category = 5
	LC_MESSAGES  lc_category = 6
	libc_LC_LAST             = 7
)

// libc_CHAR_MAX is CHAR_MAX of the platform's C.
const libc_CHAR_MAX = 127

// libc_categories are the environment variables of the categories, which
// are the names of their files too.
var libc_categories = [libc_LC_LAST]string{
	"LC_ALL",
	"LC_COLLATE",
	"LC_CTYPE",
	"LC_MONETARY",
	"LC_NUMERIC",
	"LC_TIME",
	"LC_MESSAGES",
}

// libc_locale_variables are the variables that a sandboxed setlocale()
// reads.
var libc_locale_variables = append([]string{"LANG"}, libc_categories[:]...)

// libc_collate is an LC_COLLATE locale: a locale_t, 0 for the C locale.
type libc_collate = uintptr

func libc_valid_category(category lc_category) bool {
	return LC_ALL <= category && category < libc_LC_LAST
}

// name is setlocale(category, NULL): currentlocale() for LC_ALL.
func (loc *libc_locale) name(category lc_category) string {
	if category != LC_ALL {
		return loc.names[category]
	}
	for _, name := range loc.names[2:] {
		if name != loc.names[1] {
			return strings.Join(loc.names[1:], "/")
		}
	}
	return loc.names[1]
}

// libc_new_categories is the part of setlocale() that finds the names of
// the categories to set (nil: not set).
func libc_new_categories(environ []string, current *libc_locale, category lc_category, locale string) (names [libc_LC_LAST]*string, ok bool) {
	set := func(i int, name string) bool {
		names[i] = &name
		return len(name) <= libc_ENCODING_LEN
	}
	/*
	 * Now go fill up new_categories from the locale argument
	 */
	if locale == "" {
		if category != LC_ALL {
			return names, set(int(category), libc_locale_env(environ, libc_categories[category]))
		}
		for i := 1; i < libc_LC_LAST; i++ {
			if !set(i, libc_locale_env(environ, libc_categories[i])) {
				return names, false
			}
		}
		return names, true
	}
	if category != LC_ALL {
		return names, set(int(category), locale)
	}
	r := strings.IndexByte(locale, '/')
	if r < 0 {
		for i := 1; i < libc_LC_LAST; i++ {
			if !set(i, locale) {
				return names, false
			}
		}
		return names, true
	}
	for r+1 < len(locale) && locale[r+1] == '/' {
		r++
	}
	if r+1 == len(locale) {
		return names, false /* Hmm, just slashes... */
	}
	// The first name ends at the last of its slashes, so that a name with
	// two of them after it is no locale.
	if !set(1, locale[:r]) {
		return names, false
	}
	locale = locale[r+1:]
	i := 2
	for locale != "" && i < libc_LC_LAST {
		part := locale
		if r = strings.IndexByte(locale, '/'); r >= 0 {
			part = locale[:r]
			locale = strings.TrimLeft(locale[r:], "/")
		} else {
			locale = ""
		}
		if !set(i, part) {
			return names, false
		}
		i++
	}
	for ; i < libc_LC_LAST; i++ {
		set(i, *names[i-1])
	}
	return names, true
}

// load is loadlocale(category): it sets category to the locale name, and
// returns false when the locale cannot be loaded.
func (loc *libc_locale) load(environ []string, category lc_category, name string) bool {
	if name == "." || name == ".." || strings.Contains(name, "/") {
		return false
	}
	loc.names[category] = name
	switch category {
	case LC_CTYPE:
		loc.ctype = libc_load_ctype(environ, name)
		return loc.ctype != nil
	case LC_COLLATE:
		loc.collate = 0
		if libc_is_C_locale(name) {
			return true
		}
		if _, ok := libc_locale_file(environ, name, "LC_COLLATE"); !ok {
			return false
		}
		// orochi: newlocale() reads the PATH_LOCALE of the process. A
		// locale that only the run's names collates as C.
		loc.collate = libc_newlocale(name)
		return true
	case LC_MONETARY:
		loc.monetary = &libc_C_monetary
		if libc_is_C_locale(name) {
			return true
		}
		lines, ok := libc_locale_lines(environ, name, "LC_MONETARY", 15)
		if !ok {
			return false
		}
		monetary := &libc_lc_monetary{
			int_curr_symbol:   lines[0],
			currency_symbol:   lines[1],
			mon_decimal_point: lines[2],
			mon_thousands_sep: lines[3],
			mon_grouping:      libc_grouping(lines[4]),
			positive_sign:     lines[5],
			negative_sign:     lines[6],
		}
		for i, field := range []*int64{&monetary.int_frac_digits, &monetary.frac_digits,
			&monetary.p_cs_precedes, &monetary.p_sep_by_space, &monetary.n_cs_precedes,
			&monetary.n_sep_by_space, &monetary.p_sign_posn, &monetary.n_sign_posn} {
			*field = libc_locale_number(lines[7+i])
		}
		loc.monetary = monetary
		return true
	case LC_NUMERIC:
		loc.numeric = &libc_C_numeric
		if libc_is_C_locale(name) {
			return true
		}
		lines, ok := libc_locale_lines(environ, name, "LC_NUMERIC", 3)
		if !ok {
			return false
		}
		numeric := &libc_lc_numeric{lines[0], lines[1], libc_grouping(lines[2])}
		// localeconv(3): the decimal point is never empty.
		if numeric.decimal_point == "" {
			numeric.decimal_point = "."
		}
		loc.numeric = numeric
		return true
	case LC_TIME:
		loc.time = &_C_time_locale
		if libc_is_C_locale(name) {
			return true
		}
		lines, ok := libc_locale_lines(environ, name, "LC_TIME", 58)
		if !ok {
			return false
		}
		time := new(lc_time_T)
		i := 0
		next := func(fields ...*string) {
			for _, field := range fields {
				*field = lines[i]
				i++
			}
		}
		for _, names := range [][]string{time.mon[:], time.month[:], time.wday[:], time.weekday[:]} {
			i += copy(names, lines[i:])
		}
		next(&time.X_fmt, &time.x_fmt, &time.c_fmt, &time.am, &time.pm, &time.date_fmt)
		i += copy(time.alt_month[:], lines[i:])
		next(&time.md_order, &time.ampm_fmt)
		loc.time = time
		return true
	case LC_MESSAGES:
		loc.messages = &libc_C_messages
		if libc_is_C_locale(name) {
			return true
		}
		lines, ok := libc_locale_lines(environ, name, "LC_MESSAGES/LC_MESSAGES", 2)
		if !ok {
			return false
		}
		loc.messages = &libc_lc_messages{yesexpr: lines[0], noexpr: lines[1]}
		return true
	}
	return false
}

// libc_is_C_locale reports whether name is a locale whose categories other
// than LC_CTYPE are the C locale's.
func libc_is_C_locale(name string) bool {
	return name == "C" || name == "POSIX" || name == "C.UTF-8"
}

// libc_locale_file reads the file of a category of the locale name, in the
// directory of PATH_LOCALE or in /usr/share/locale.
func libc_locale_file(environ []string, name, file string) ([]byte, bool) {
	if p, ok := getenv(environ, "PATH_LOCALE"); ok && !unix.Issetugid() {
		if len(p)+1+libc_ENCODING_LEN+1+libc_CATEGORY_LEN >= libc_PATH_MAX {
			return nil, false // ENAMETOOLONG
		}
		if data, err := os.ReadFile(p + "/" + name + "/" + file); err == nil {
			return data, true
		}
	}
	data, err := os.ReadFile(libc_PATH_LOCALE + "/" + name + "/" + file)
	return data, err == nil
}

// libc_locale_lines returns the lines of the file of a category, of which
// there must be n at least.
func libc_locale_lines(environ []string, name, file string, n int) ([]string, bool) {
	data, ok := libc_locale_file(environ, name, file)
	if !ok {
		return nil, false
	}
	text, ok := strings.CutSuffix(string(data), "\n")
	if !ok {
		return nil, false
	}
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = line[:strlen(line)]
	}
	return lines, len(lines) >= n
}

// libc_locale_number returns the number of a line, which is CHAR_MAX where
// the locale has none (-1).
func libc_locale_number(line string) int64 {
	n, err := strconv.ParseUint(line, 10, 7)
	if err != nil {
		return libc_CHAR_MAX
	}
	return int64(n)
}

// libc_grouping returns the grouping of localeconv(3) that a line stands
// for, the sizes of the groups with semicolons between them ("3;2"), where
// -1 ends the grouping. A line without sizes is no grouping: CHAR_MAX alone.
func libc_grouping(line string) string {
	var grouping []byte
	for _, size := range strings.Split(line, ";") {
		n := libc_locale_number(size)
		if n == 0 {
			break
		}
		grouping = append(grouping, byte(n))
		if n == libc_CHAR_MAX {
			break
		}
	}
	return string(grouping)
}

// The values of <langinfo.h>.
const (
	_CODESET     = 0
	_D_T_FMT     = 1
	_D_FMT       = 2
	_T_FMT       = 3
	_T_FMT_AMPM  = 4
	_AM_STR      = 5
	_PM_STR      = 6
	_DAY_1       = 7
	_ABDAY_1     = 14
	_MON_1       = 21
	_ABMON_1     = 33
	_ERA         = 45
	_ERA_D_FMT   = 46
	_ERA_D_T_FMT = 47
	_ERA_T_FMT   = 48
	_ALT_DIGITS  = 49
	_RADIXCHAR   = 50
	_THOUSEP     = 51
	_YESEXPR     = 52
	_NOEXPR      = 53
	_CRNCYSTR    = 56
)

// langinfo_platform are the constants of langinfo_constants that not every
// platform has.
var langinfo_platform []langinfo_constant

// locale_gettext_methods are the functions of libintl of the _locale
// module.
var locale_gettext_methods []PyMethodDef

// nl_langinfo is nl_langinfo(item) of Apple's Libc in the locale loc.
func (loc *libc_locale) nl_langinfo(item int) string {
	time := loc.time
	// or_C returns s, or C's string where the locale (one with a clock of
	// 24 hours) has none, as Apple's Libc does (observed).
	or_C := func(s, c string) string {
		if s == "" {
			return c
		}
		return s
	}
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
		return or_C(time.ampm_fmt, _C_time_locale.ampm_fmt)
	case _AM_STR:
		return or_C(time.am, _C_time_locale.am)
	case _PM_STR:
		return or_C(time.pm, _C_time_locale.pm)
	case _RADIXCHAR:
		return loc.numeric.decimal_point
	case _THOUSEP:
		return loc.numeric.thousands_sep
	case _YESEXPR:
		return loc.messages.yesexpr
	case _NOEXPR:
		return loc.messages.noexpr
	case _CRNCYSTR:
		// nl_langinfo(3): the currency symbol, preceded by "-" if it goes
		// before the value, "+" if it goes after it, or "." if it replaces
		// the radix character.
		cs := loc.monetary.currency_symbol
		pos := loc.monetary.p_cs_precedes
		switch {
		case cs == "" || pos != loc.monetary.n_cs_precedes:
			return ""
		case pos == 1:
			return "-" + cs
		case pos == 0:
			return "+" + cs
		case cs == loc.monetary.mon_decimal_point:
			return "." + cs
		}
	}
	// ERA and the others: macOS has no data for them.
	return ""
}

// The masks of <xlocale.h>.
const (
	libc_LC_COLLATE_MASK = 1 << 0
	libc_LC_CTYPE_MASK   = 1 << 1
)

var (
	libc_newlocale_trampoline_addr  uintptr
	libc_wcscoll_l_trampoline_addr  uintptr
	libc_wcsxfrm_l_trampoline_addr  uintptr
	libc_mbrtowc_l_trampoline_addr  uintptr
	libc_wcrtomb_l_trampoline_addr  uintptr
	libc_btowc_l_trampoline_addr    uintptr
	libc_iswalnum_l_trampoline_addr uintptr
	libc_towlower_l_trampoline_addr uintptr
	libc_towupper_l_trampoline_addr uintptr
)

//go:cgo_import_dynamic locale_libc_newlocale newlocale "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic locale_libc_wcscoll_l wcscoll_l "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic locale_libc_wcsxfrm_l wcsxfrm_l "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic locale_libc_mbrtowc_l mbrtowc_l "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic locale_libc_wcrtomb_l wcrtomb_l "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic locale_libc_btowc_l btowc_l "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic locale_libc_iswalnum_l iswalnum_l "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic locale_libc_towlower_l towlower_l "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic locale_libc_towupper_l towupper_l "/usr/lib/libSystem.B.dylib"

// libc_newlocales are the locale_t that libc_newlocale has made, by name.
// They are never freed: there is one for each locale of the machine at
// most.
var libc_newlocales struct {
	sync.Mutex
	m map[string]uintptr
}

// libc_newlocale returns a locale_t with the LC_COLLATE and LC_CTYPE of the
// locale name, or 0.
func libc_newlocale(name string) uintptr {
	libc_newlocales.Lock()
	defer libc_newlocales.Unlock()
	if loc, ok := libc_newlocales.m[name]; ok {
		return loc
	}
	cname := append([]byte(name), 0)
	loc, _, _ := posix_syscallPtr(libc_newlocale_trampoline_addr,
		libc_LC_COLLATE_MASK|libc_LC_CTYPE_MASK, uintptr(unsafe.Pointer(&cname[0])), 0)
	if loc == 0 {
		return 0
	}
	if libc_newlocales.m == nil {
		libc_newlocales.m = make(map[string]uintptr)
	}
	libc_newlocales.m[name] = loc
	return loc
}

// wcscoll is wcscoll(a, b) in the locale loc. a and b end with a null.
func (loc *libc_locale) wcscoll(a, b []rune) int {
	if loc.collate == 0 {
		return wcscmp(a, b)
	}
	r, _, _ := posix_syscall(libc_wcscoll_l_trampoline_addr, uintptr(unsafe.Pointer(&a[0])),
		uintptr(unsafe.Pointer(&b[0])), loc.collate)
	runtime.KeepAlive(a)
	runtime.KeepAlive(b)
	return int(int32(r))
}

// wcsxfrm is wcsxfrm(dst, s, len(dst)) in the locale loc, with errno. s ends
// with a null.
func (loc *libc_locale) wcsxfrm(dst []rune, s []rune) (int, unix.Errno) {
	if loc.collate == 0 {
		n := len(s) - 1
		if len(dst) > 0 {
			dst[copy(dst[:len(dst)-1], s[:n])] = 0
		}
		return n, 0
	}
	r, _, errno := posix_syscall6(libc_wcsxfrm_l_trampoline_addr, uintptr(unsafe.Pointer(&dst[0])),
		uintptr(unsafe.Pointer(&s[0])), uintptr(len(dst)), loc.collate, 0, 0)
	runtime.KeepAlive(dst)
	runtime.KeepAlive(s)
	if r == ^uintptr(0) {
		return 0, errno
	}
	return int(r), 0
}

// libc_load_ctype is libc_setlocale_ctype(environ, name) with the classes of
// the locale.
func libc_load_ctype(environ []string, name string) *libc_ctype {
	ctype := libc_setlocale_ctype(environ, name)
	if ctype == nil || ctype.enc == libc_enc_utf8 || libc_is_C_locale(ctype.name) {
		return ctype
	}
	loc := libc_newlocale(ctype.name)
	if loc == 0 {
		return ctype
	}
	call := func(fn uintptr, c int32) int32 {
		r, _, _ := posix_syscall(fn, uintptr(c), loc, 0)
		return int32(r)
	}
	classes := new(libc_ctype_classes)
	for i := range classes {
		class := &classes[i]
		class.wc = call(libc_btowc_l_trampoline_addr, int32(0x80+i))
		if class.wc == sre_libc_WEOF {
			continue
		}
		class.alnum = call(libc_iswalnum_l_trampoline_addr, class.wc) != 0
		class.lower = call(libc_towlower_l_trampoline_addr, class.wc)
		class.upper = call(libc_towupper_l_trampoline_addr, class.wc)
	}
	ctype.classes = classes
	return ctype
}

// libc_mbstate is a mbstate_t.
type libc_mbstate [128]byte

// libc_multibyte_mbrtowc is libc_mbrtowc for the multibyte encodings other
// than UTF-8; ok is false when it cannot convert in the locale ctype.
func libc_multibyte_mbrtowc(ts *ThreadState, ctype *libc_ctype, pwc *rune, s string) (n int, ok bool) {
	loc := libc_newlocale(ctype.name)
	if loc == 0 || len(s) == 0 {
		return 0, false
	}
	var state libc_mbstate
	r, _, errno := posix_syscall6(libc_mbrtowc_l_trampoline_addr, uintptr(unsafe.Pointer(pwc)),
		uintptr(unsafe.Pointer(unsafe.StringData(s))), uintptr(len(s)), uintptr(unsafe.Pointer(&state)), loc, 0)
	runtime.KeepAlive(pwc)
	runtime.KeepAlive(s)
	runtime.KeepAlive(&state)
	if int(r) == DECODE_ERROR {
		ts.errno = int(errno)
	}
	return int(r), true
}

// libc_multibyte_wcrtomb is libc_wcrtomb for the multibyte encodings other
// than UTF-8; found is false when it cannot convert in the locale ctype.
func libc_multibyte_wcrtomb(ts *ThreadState, ctype *libc_ctype, b []byte, wc rune) (_ []byte, ok, found bool) {
	loc := libc_newlocale(ctype.name)
	if loc == 0 {
		return b, false, false
	}
	var state libc_mbstate
	var buf [16]byte // MB_LEN_MAX is 6.
	r, _, errno := posix_syscall6(libc_wcrtomb_l_trampoline_addr, uintptr(unsafe.Pointer(&buf[0])),
		uintptr(wc), uintptr(unsafe.Pointer(&state)), loc, 0, 0)
	runtime.KeepAlive(&buf)
	runtime.KeepAlive(&state)
	if int(r) == DECODE_ERROR {
		ts.errno = int(errno)
		return b, false, true
	}
	return append(b, buf[:min(int(r), len(buf))]...), true, true
}
