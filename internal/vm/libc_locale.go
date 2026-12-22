//go:build darwin || linux

// The locale of the C library: setlocale(), localeconv(), nl_langinfo(),
// wcscoll() and wcsxfrm(), which Modules/_localemodule.c of CPython 3.15.3
// calls (localemodule.go), and _Py_GetLocaleconvNumeric of
// Python/fileutils.c.
//
// orochi: a C program has one locale, the process's. orochi's is the run's:
// a Go program can run several interpreters, and one that sets its locale
// must not change the numbers and dates of the others. The interpreters and
// threads of a run share it, as they do in C. It is an immutable value
// (libc_locale) that setlocale() replaces, so a reader needs no lock and
// never sees half of a change. A run starts with the LC_CTYPE locale that
// its start-up set (_PyRuntimeState.setlocale) and the C locale in the
// other categories.
//
// The platform files find the locales and their data: those of Apple's Libc
// (libc_locale_darwin.go), and the POSIX locale's on linux
// (libc_locale_linux.go). LC_CTYPE is fileutils.go's.

package vm

import (
	"sync/atomic"
	"unicode/utf8"
)

// libc_locale is the locale of a run: for each category (an index is a
// lc_category; the one of LC_ALL is not used) its name, and the data of the
// categories that the C library's functions read.
type libc_locale struct {
	names    [libc_LC_LAST]string
	ctype    *libc_ctype
	numeric  *libc_lc_numeric
	monetary *libc_lc_monetary
	time     *lc_time_T
	messages *libc_lc_messages
	collate  libc_collate
}

// libc_lc_monetary are the fields of struct lconv that the LC_MONETARY
// locale sets (see libc_lc_numeric).
type libc_lc_monetary struct {
	int_curr_symbol   string
	currency_symbol   string
	mon_decimal_point string
	mon_thousands_sep string
	mon_grouping      string
	positive_sign     string
	negative_sign     string
	int_frac_digits   int64
	frac_digits       int64
	p_cs_precedes     int64
	p_sep_by_space    int64
	n_cs_precedes     int64
	n_sep_by_space    int64
	p_sign_posn       int64
	n_sign_posn       int64
}

// libc_lc_messages is an LC_MESSAGES locale.
type libc_lc_messages struct {
	yesexpr string
	noexpr  string
}

var libc_C_monetary = libc_lc_monetary{
	int_frac_digits: libc_CHAR_MAX,
	frac_digits:     libc_CHAR_MAX,
	p_cs_precedes:   libc_CHAR_MAX,
	p_sep_by_space:  libc_CHAR_MAX,
	n_cs_precedes:   libc_CHAR_MAX,
	n_sep_by_space:  libc_CHAR_MAX,
	p_sign_posn:     libc_CHAR_MAX,
	n_sign_posn:     libc_CHAR_MAX,
}

var libc_C_messages = libc_lc_messages{yesexpr: "^[yY]", noexpr: "^[nN]"}

// libc_C_locale returns the locale that is ctype's in LC_CTYPE and C's in
// the other categories.
func libc_C_locale(ctype *libc_ctype) *libc_locale {
	loc := &libc_locale{
		ctype:    ctype,
		numeric:  &libc_C_numeric,
		monetary: &libc_C_monetary,
		time:     &_C_time_locale,
		messages: &libc_C_messages,
	}
	for i := range loc.names {
		loc.names[i] = "C"
	}
	loc.names[LC_CTYPE] = ctype.name
	return loc
}

// libc_locale_state is the C library's locale of a run (see above), nil
// until it is first read or set, and the state of its libintl.
type libc_locale_state struct {
	atomic.Pointer[libc_locale]
	gettext libc_libintl_state
}

// libc_no_runtime_locale is the locale of the interpreters that have no
// runtime state.
var libc_no_runtime_locale libc_locale_state

// libc_locale_runtime returns the state of the run of ts, nil if it has
// none.
func libc_locale_runtime(ts *ThreadState) *_PyRuntimeState {
	if rt := ts.interp.config.runtime; rt != nil {
		return rt
	}
	return ts.interp.runtime
}

// libc_locale_of returns where the locale of the run of ts is.
func libc_locale_of(ts *ThreadState) *libc_locale_state {
	if rt := libc_locale_runtime(ts); rt != nil {
		return &rt.libc_locale
	}
	return &libc_no_runtime_locale
}

// libc_current_locale returns the C library's locale of the run of ts.
func libc_current_locale(ts *ThreadState) *libc_locale {
	state := libc_locale_of(ts)
	if loc := state.Load(); loc != nil {
		return loc
	}

	ctype := libc_C_ctype()
	if rt := libc_locale_runtime(ts); rt != nil {
		name := rt.lc_ctype.name
		if name == "" {
			// The interpreter was made without the start-up:
			// _Py_SetLocaleFromEnv(LC_CTYPE).
			name = "C"
			if rt.preconfig.ConfigureLocale != 0 {
				name = libc_locale_env(rt.environ, "LC_CTYPE")
			}
		}
		if loaded := libc_load_ctype(libc_locale_environ(ts), name); loaded != nil {
			ctype = loaded
		}
	}
	state.CompareAndSwap(nil, libc_C_locale(ctype))
	return state.Load()
}

// libc_current_ctype returns the C library's LC_CTYPE locale for the thread
// of ts: the run's, except inside libc_change_locale.
func libc_current_ctype(ts *ThreadState) *libc_ctype {
	if ts.libcCtype != nil {
		return ts.libcCtype
	}
	// Each search of a regular expression comes here: this is
	// libc_current_locale for a run whose locale is known.
	if rt := ts.interp.config.runtime; rt != nil {
		if loc := rt.libc_locale.Load(); loc != nil {
			return loc.ctype
		}
	}
	return libc_current_locale(ts).ctype
}

// libc_locale_environ returns the environment that setlocale() reads.
// orochi: PATH_LOCALE and LOCPATH name directories where the C library
// looks for locales. A sandboxed program could set them to read files that
// it cannot open, so its setlocale() does not see them.
func libc_locale_environ(ts *ThreadState) []string {
	rt := libc_locale_runtime(ts)
	if rt == nil {
		return nil
	}
	if ts.interp.sandbox == nil {
		return rt.environ
	}
	environ := make([]string, 0, len(rt.environ))
	for _, name := range libc_locale_variables {
		if value, ok := getenv(rt.environ, name); ok {
			environ = append(environ, name+"="+value)
		}
	}
	return environ
}

// libc_locale_env returns the name that the environment gives the category
// whose variable is variable: that of LC_ALL, the variable or LANG, the
// first that is set and not empty, else "C".
func libc_locale_env(environ []string, variable string) string {
	for _, name := range [...]string{"LC_ALL", variable, "LANG"} {
		if value, ok := getenv(environ, name); ok && value != "" {
			return value
		}
	}
	return "C"
}

// libc_setlocale is setlocale(category, locale) for the run of ts (see
// setlocale(3)): it returns the name of the category's locale, or false
// when the locale cannot be set, and then nothing changes. A nil locale is
// NULL: it only queries the name.
func libc_setlocale(ts *ThreadState, category lc_category, locale *string) (string, bool) {
	if !libc_valid_category(category) {
		return "", false
	}
	current := libc_current_locale(ts)
	if locale == nil {
		return current.name(category), true
	}
	environ := libc_locale_environ(ts)
	names, ok := libc_new_categories(environ, current, category, *locale)
	if !ok {
		return "", false
	}
	// orochi: another thread can set another category at the same time. In
	// C that is a race; here the later one keeps the earlier one's change.
	state := libc_locale_of(ts)
	for {
		loc := *current
		for i, name := range names {
			if name == nil {
				continue
			}
			if *name != loc.names[i] && !loc.load(environ, lc_category(i), *name) {
				return "", false
			}
		}
		if state.CompareAndSwap(current, &loc) {
			return loc.name(category), true
		}
		current = state.Load()
	}
}

// libc_change_locale makes the locale of category the LC_CTYPE locale of
// the thread ts, for decoding a string of that category. The function it
// returns ends that. orochi: C sets the LC_CTYPE locale of the process.
func libc_change_locale(ts *ThreadState, category lc_category) func() {
	loc := libc_current_locale(ts)
	if loc.names[category] == loc.names[LC_CTYPE] {
		return func() {}
	}
	if ctype := libc_load_ctype(libc_locale_environ(ts), loc.names[category]); ctype != nil {
		old := ts.libcCtype
		ts.libcCtype = ctype
		return func() { ts.libcCtype = old }
	}
	return func() {}
}

// is_all_ascii reports whether the C string str has ASCII characters only.
func is_all_ascii(str string) bool {
	for i := 0; i < len(str); i++ {
		if str[i] > 127 {
			return false
		}
	}
	return true
}

// libc_localeconv_numeric returns the LC_NUMERIC part of localeconv(), nil
// in the C locale.
func libc_localeconv_numeric(ts *ThreadState) *libc_lc_numeric {
	if lc := libc_current_locale(ts).numeric; lc != &libc_C_numeric {
		return lc
	}
	return nil
}

// _Py_GetLocaleconvNumeric sets *decimal_point and *thousands_sep to the
// strings of lc, the LC_NUMERIC part of localeconv(), decoded from the
// encoding of the LC_NUMERIC locale. It returns 0, or -1 with an exception.
func _Py_GetLocaleconvNumeric(ts *ThreadState, lc *libc_lc_numeric, decimal_point, thousands_sep *Value) int {
	if len(lc.decimal_point) > 1 || !is_all_ascii(lc.decimal_point) ||
		len(lc.thousands_sep) > 1 || !is_all_ascii(lc.thousands_sep) {
		/* Only set the locale temporarily the LC_CTYPE locale
		   if LC_NUMERIC locale is different than LC_CTYPE locale and
		   decimal_point and/or thousands_sep are non-ASCII or longer than
		   1 byte */
		defer libc_change_locale(ts, LC_NUMERIC)()
	}
	*decimal_point = PyUnicode_DecodeLocale(ts, lc.decimal_point, cstring{})
	if decimal_point.IsNULL() {
		return -1
	}
	*thousands_sep = PyUnicode_DecodeLocale(ts, lc.thousands_sep, cstring{})
	if thousands_sep.IsNULL() {
		return -1
	}
	return 0
}

// libc_dotsep_as_utf8 converts s, a string of one character in the encoding
// of the LC_CTYPE locale, to UTF-8 (dotsep_as_utf8 of _decimal.c). ok is
// false when s is something else.
func libc_dotsep_as_utf8(ts *ThreadState, s string) (_ string, ok bool) {
	var buf [2]rune
	if mbstowcs(ts, buf[:], s, 2) != 1 || !utf8.ValidRune(buf[0]) {
		return "", false
	}
	return string(buf[0]), true
}

// wcscmp compares the wide strings a and b by the values of their
// characters: the difference of the first two that differ, where the end
// of a string is 0.
func wcscmp(a, b []rune) int {
	for i := 0; ; i++ {
		var x, y rune
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x != y || x == 0 {
			return int(x) - int(y)
		}
	}
}
