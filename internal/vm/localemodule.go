//go:build darwin || linux

/***********************************************************
Copyright (C) 1997, 2002, 2003, 2007, 2008 Martin von Loewis

Permission to use, copy, modify, and distribute this software and its
documentation for any purpose and without fee is hereby granted,
provided that the above copyright notice appear in all copies.

This software comes with no warranty. Use at your own risk.

******************************************************************/

// The _locale module: Modules/_localemodule.c of CPython 3.15.3, support
// for POSIX locales, with its Argument Clinic code
// (clinic/_localemodule.c.h).
//
// orochi: the functions of the C library that it calls are those of the
// run's locale (libc_locale.go), which is not the process's. The functions
// of libintl exist on linux only (localemodule_gettext.go), as in
// CPython, whose build on macOS has no libintl. The Windows parts are left
// out: there is no _locale there (libc_locale_other.go).

package vm

import (
	"golang.org/x/sys/unix"
)

// _locale_state is the module's state.
type _locale_state struct {
	Error Value
}

func get_locale_state(ts *ThreadState, m Value) *_locale_state {
	return PyModule_GetState(ts, m).(*_locale_state)
}

/* support functions for formatting floating-point numbers */

/* the grouping is terminated by either 0 or CHAR_MAX */
func copy_grouping(s string) Value {
	if s == "" {
		/* empty string: no grouping at all */
		return PyList_New(0).value()
	}
	var items []Value
	for i := 0; i < len(s); i++ {
		if s[i] == CHAR_MAX {
			// orochi: see libc_lc_numeric.
			items = append(items, PyLong_FromLong(libc_CHAR_MAX))
			return listFromSlice(items).value()
		}
		items = append(items, PyLong_FromLong(int64(s[i])))
	}
	items = append(items, PyLong_FromLong(0))
	return listFromSlice(items).value()
}

// locale_string converts arg, a str, to a C string.
func locale_string(ts *ThreadState, arg Value) (string, bool) {
	s, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(arg))
	if !ok {
		return "", false
	}
	if strlen(s) != len(s) {
		PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
		return "", false
	}
	return s, true
}

// locale_string_or_none converts arg, a str or None, to a C string or nil.
func locale_string_or_none(ts *ThreadState, fname, displayname string, arg Value) (*string, bool) {
	if Is(arg, Py_None) {
		return nil, true
	}
	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, fname, displayname, "str or None", arg)
		return nil, false
	}
	s, ok := locale_string(ts, arg)
	return &s, ok
}

func _locale_setlocale(ts *ThreadState, module Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "setlocale", len(args), 1, 2) {
		return NULL
	}
	category := PyLong_AsInt(ts, args[0])
	if category == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	var locale *string
	if len(args) >= 2 {
		var ok bool
		if locale, ok = locale_string_or_none(ts, "setlocale", "argument 2", args[1]); !ok {
			return NULL
		}
	}

	result, ok := libc_setlocale(ts, lc_category(category), locale)
	if !ok {
		msg := "locale query failed"
		if locale != nil {
			/* operation failed, no setting was changed */
			msg = "unsupported locale setting"
		}
		PyErr_SetString(ts, asType(get_locale_state(ts, module).Error), msg)
		return NULL
	}
	return PyUnicode_DecodeLocale(ts, result, cstring{})
}

func locale_is_ascii(str string) bool {
	return len(str) == 1 && str[0] <= 127
}

// locale_item is an item of the dict of localeconv(): a string to decode
// from the encoding of the LC_CTYPE locale, or a value.
type locale_item struct {
	name  string
	str   string
	value Value
}

func locale_set_items(ts *ThreadState, dict Value, items []locale_item) int {
	for _, item := range items {
		value := item.value
		if value.IsNULL() {
			value = PyUnicode_DecodeLocale(ts, item.str, cstring{})
			if value.IsNULL() {
				return -1
			}
		}
		if PyDict_SetItemString(ts, dict, item.name, value) < 0 {
			return -1
		}
	}
	return 0
}

func locale_decode_monetary(ts *ThreadState, dict Value, lc *libc_lc_monetary) int {
	if !locale_is_ascii(lc.int_curr_symbol) ||
		!locale_is_ascii(lc.currency_symbol) ||
		!locale_is_ascii(lc.mon_decimal_point) ||
		!locale_is_ascii(lc.mon_thousands_sep) {
		/* Only set the locale temporarily the LC_CTYPE locale
		   to the LC_MONETARY locale if the two locales are different and
		   at least one string is non-ASCII. */
		defer libc_change_locale(ts, LC_MONETARY)()
	}
	return locale_set_items(ts, dict, []locale_item{
		{name: "int_curr_symbol", str: lc.int_curr_symbol},
		{name: "currency_symbol", str: lc.currency_symbol},
		{name: "mon_decimal_point", str: lc.mon_decimal_point},
		{name: "mon_thousands_sep", str: lc.mon_thousands_sep},
	})
}

func _locale_localeconv(ts *ThreadState, module Value) Value {
	loc := libc_current_locale(ts)
	result := PyDict_New()

	/* Monetary information: LC_MONETARY encoding */
	lc := loc.monetary
	if locale_decode_monetary(ts, result, lc) < 0 {
		return NULL
	}
	if locale_set_items(ts, result, []locale_item{
		{name: "mon_grouping", value: copy_grouping(lc.mon_grouping)},
		{name: "positive_sign", str: lc.positive_sign},
		{name: "negative_sign", str: lc.negative_sign},
		{name: "int_frac_digits", value: PyLong_FromLong(lc.int_frac_digits)},
		{name: "frac_digits", value: PyLong_FromLong(lc.frac_digits)},
		{name: "p_cs_precedes", value: PyLong_FromLong(lc.p_cs_precedes)},
		{name: "p_sep_by_space", value: PyLong_FromLong(lc.p_sep_by_space)},
		{name: "n_cs_precedes", value: PyLong_FromLong(lc.n_cs_precedes)},
		{name: "n_sep_by_space", value: PyLong_FromLong(lc.n_sep_by_space)},
		{name: "p_sign_posn", value: PyLong_FromLong(lc.p_sign_posn)},
		{name: "n_sign_posn", value: PyLong_FromLong(lc.n_sign_posn)},
	}) < 0 {
		return NULL
	}

	/* Numeric information: LC_NUMERIC encoding */
	var decimal_point, thousands_sep Value
	if _Py_GetLocaleconvNumeric(ts, loc.numeric, &decimal_point, &thousands_sep) < 0 {
		return NULL
	}
	if locale_set_items(ts, result, []locale_item{
		{name: "decimal_point", value: decimal_point},
		{name: "thousands_sep", value: thousands_sep},
		{name: "grouping", value: copy_grouping(loc.numeric.grouping)},
	}) < 0 {
		return NULL
	}
	return result
}

// locale_wide_string is PyUnicode_AsWideCharString of str, whose result has
// no null but the last, as both callers require.
func locale_wide_string(ts *ThreadState, str *StrObject) []rune {
	n := PyUnicode_GET_LENGTH(str)
	kind := PyUnicode_KIND(str)
	if allocTooLarge(4 * (n + 1)) {
		PyErr_NoMemory(ts)
		return nil
	}
	ws := make([]rune, n+1)
	for i := 0; i < n; i++ {
		ch := PyUnicode_READ(kind, str.data, i)
		if ch == 0 {
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			return nil
		}
		ws[i] = rune(ch)
	}
	return ws
}

func _locale_strcoll(ts *ThreadState, module Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "strcoll", len(args), 2, 2) {
		return NULL
	}
	if !PyUnicode_Check(args[0]) {
		_PyArg_BadArgument(ts, "strcoll", "argument 1", "str", args[0])
		return NULL
	}
	if !PyUnicode_Check(args[1]) {
		_PyArg_BadArgument(ts, "strcoll", "argument 2", "str", args[1])
		return NULL
	}

	/* Convert the unicode strings to wchar[]. */
	ws1 := locale_wide_string(ts, asStr(args[0]))
	if ws1 == nil {
		return NULL
	}
	ws2 := locale_wide_string(ts, asStr(args[1]))
	if ws2 == nil {
		return NULL
	}
	/* Collate the strings. */
	return PyLong_FromLong(int64(libc_current_locale(ts).wcscoll(ws1, ws2)))
}

func _locale_strxfrm(ts *ThreadState, module, arg Value) Value {
	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, "strxfrm", "argument", "str", arg)
		return NULL
	}
	s := locale_wide_string(ts, asStr(arg))
	if s == nil {
		return NULL
	}
	loc := libc_current_locale(ts)
	var dummy [1]rune

	/* Query the size with a real one-element buffer: DragonFly BSD's
	   wcsxfrm() crashes when the destination is NULL or the size is 0. */
	n2, errno := loc.wcsxfrm(dummy[:], s)
	if errno != 0 && errno != unix.ERANGE {
		return PyErr_SetFromErrno(ts, PyExc_OSError, int(errno))
	}
	if allocTooLarge(8 * (n2 + 1)) { // buf and buf2
		return PyErr_NoMemory(ts)
	}
	buf := make([]rune, n2+1)
	n2, errno = loc.wcsxfrm(buf, s)
	if errno != 0 {
		return PyErr_SetFromErrno(ts, PyExc_OSError, int(errno))
	}
	/* The result is just a sequence of integers, they are not necessary
	   Unicode code points, so PyUnicode_FromWideChar() cannot be used
	   here. For example, 0xD83D 0xDC0D should not be larger than 0xFF41.
	*/
	/* Some codes can exceed the range of Unicode code points
	   (0 - 0x10FFFF), so they cannot be directly used in
	   PyUnicode_FromKindAndData(). They should be first encoded in
	   a way that preserves the lexicographical order.

	   Codes in the range 0-0xFFFF represent themself.
	   Codes larger than 0xFFFF are encoded as a pair:
	   * 0x1xxxx -- the highest 16 bits
	   * 0x0xxxx -- the lowest 16 bits
	*/
	buf2 := make([]uint32, 0, n2)
	for _, wc := range buf[:min(n2, len(buf))] {
		c := uint32(wc)
		if c > 0x10000 {
			buf2 = append(buf2, (c>>16)|0x10000, c&0xFFFF)
		} else {
			buf2 = append(buf2, c)
		}
	}
	return PyUnicode_FromKindAndData(ts, PyUnicode_4BYTE_KIND, buf2)
}

// langinfo_constant is a constant of <langinfo.h>, with the category whose
// encoding its value has.
type langinfo_constant struct {
	name     string
	value    int
	category lc_category
}

var langinfo_constants = func() []langinfo_constant {
	var constants []langinfo_constant
	LANGINFO := func(name string, value int, category lc_category) {
		constants = append(constants, langinfo_constant{name, value, category})
	}
	/* These constants should exist on any langinfo implementation */
	digits := []string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11", "12"}
	for i, digit := range digits[:DAYSPERWEEK] {
		LANGINFO("DAY_"+digit, _DAY_1+i, LC_TIME)
	}
	for i, digit := range digits[:DAYSPERWEEK] {
		LANGINFO("ABDAY_"+digit, _ABDAY_1+i, LC_TIME)
	}
	for i, digit := range digits {
		LANGINFO("MON_"+digit, _MON_1+i, LC_TIME)
	}
	for i, digit := range digits {
		LANGINFO("ABMON_"+digit, _ABMON_1+i, LC_TIME)
	}

	/* The following are not available with glibc 2.0 */
	LANGINFO("RADIXCHAR", _RADIXCHAR, LC_NUMERIC)
	LANGINFO("THOUSEP", _THOUSEP, LC_NUMERIC)
	/* YESSTR and NOSTR are deprecated in glibc, since they are
	   a special case of message translation, which should be rather
	   done using gettext. So we don't expose it to Python in the
	   first place.
	LANGINFO(YESSTR, LC_MESSAGES),
	LANGINFO(NOSTR, LC_MESSAGES),
	*/
	LANGINFO("CRNCYSTR", _CRNCYSTR, LC_MONETARY)

	LANGINFO("D_T_FMT", _D_T_FMT, LC_TIME)
	LANGINFO("D_FMT", _D_FMT, LC_TIME)
	LANGINFO("T_FMT", _T_FMT, LC_TIME)
	LANGINFO("AM_STR", _AM_STR, LC_TIME)
	LANGINFO("PM_STR", _PM_STR, LC_TIME)

	/* The following constants are available only with XPG4, but...
	   OpenBSD doesn't have CODESET but has T_FMT_AMPM, and doesn't have
	   a few of the others.
	   Solution: ifdef-test them all. */
	LANGINFO("CODESET", _CODESET, LC_CTYPE)
	LANGINFO("T_FMT_AMPM", _T_FMT_AMPM, LC_TIME)
	LANGINFO("ERA", _ERA, LC_TIME)
	LANGINFO("ERA_D_FMT", _ERA_D_FMT, LC_TIME)
	LANGINFO("ERA_D_T_FMT", _ERA_D_T_FMT, LC_TIME)
	LANGINFO("ERA_T_FMT", _ERA_T_FMT, LC_TIME)
	LANGINFO("ALT_DIGITS", _ALT_DIGITS, LC_TIME)
	LANGINFO("YESEXPR", _YESEXPR, LC_MESSAGES)
	LANGINFO("NOEXPR", _NOEXPR, LC_MESSAGES)
	return append(constants, langinfo_platform...)
}()

func _locale_nl_langinfo(ts *ThreadState, module, arg Value) Value {
	item := PyLong_AsInt(ts, arg)
	if item == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	/* Check whether this is a supported constant. GNU libc sometimes
	   returns numeric values in the char* return value, which would
	   crash PyUnicode_FromString.  */
	for _, constant := range langinfo_constants {
		if constant.value == item {
			// orochi: on linux the strings of ALT_DIGITS and ERA have
			// semicolons between them already.
			result := libc_current_locale(ts).nl_langinfo(item)
			if constant.category != LC_CTYPE && !is_all_ascii(result) {
				defer libc_change_locale(ts, constant.category)()
			}
			return PyUnicode_DecodeLocale(ts, result, cstring{})
		}
	}
	PyErr_SetString(ts, PyExc_ValueError, "unsupported langinfo constant")
	return NULL
}

func _locale_getencoding(ts *ThreadState, module Value) Value {
	return _Py_GetLocaleEncodingObject(ts)
}

var PyLocale_Methods = append([]PyMethodDef{
	{MlName: "setlocale", MlMeth: methFastcall(_locale_setlocale), MlFlags: METH_FASTCALL,
		MlDoc: "setlocale($module, category, locale=None, /)\n" +
			"--\n" +
			"\n" +
			"Activates/queries locale processing."},
	{MlName: "localeconv", MlMeth: methNoargs(_locale_localeconv), MlFlags: METH_NOARGS,
		MlDoc: "localeconv($module, /)\n" +
			"--\n" +
			"\n" +
			"Returns numeric and monetary locale-specific parameters."},
	{MlName: "strcoll", MlMeth: methFastcall(_locale_strcoll), MlFlags: METH_FASTCALL,
		MlDoc: "strcoll($module, os1, os2, /)\n" +
			"--\n" +
			"\n" +
			"Compares two strings according to the locale."},
	{MlName: "strxfrm", MlMeth: methO(_locale_strxfrm), MlFlags: METH_O,
		MlDoc: "strxfrm($module, string, /)\n" +
			"--\n" +
			"\n" +
			"Return a string that can be used as a key for locale-aware comparisons."},
	{MlName: "nl_langinfo", MlMeth: methO(_locale_nl_langinfo), MlFlags: METH_O,
		MlDoc: "nl_langinfo($module, key, /)\n" +
			"--\n" +
			"\n" +
			"Return the value for the locale information associated with key."},
}, append(locale_gettext_methods, PyMethodDef{
	MlName: "getencoding", MlMeth: methNoargs(_locale_getencoding), MlFlags: METH_NOARGS,
	MlDoc: "getencoding($module, /)\n" +
		"--\n" +
		"\n" +
		"Get the current locale encoding."})...)

func _locale_exec(ts *ThreadState, module Value) int {
	ints := []struct {
		name  string
		value int64
	}{
		{"LC_CTYPE", int64(LC_CTYPE)},
		{"LC_TIME", int64(LC_TIME)},
		{"LC_COLLATE", int64(LC_COLLATE)},
		{"LC_MONETARY", int64(LC_MONETARY)},
		{"LC_MESSAGES", int64(LC_MESSAGES)},
		{"LC_NUMERIC", int64(LC_NUMERIC)},
		{"LC_ALL", int64(LC_ALL)},
		{"CHAR_MAX", libc_CHAR_MAX},
	}
	for _, c := range ints {
		if PyModule_AddIntConstant(ts, module, c.name, c.value) < 0 {
			return -1
		}
	}

	state := &_locale_state{Error: PyErr_NewException(ts, "locale.Error", NULL, nil)}
	PyModule_SetState(module, state)
	if PyModule_AddObjectRef(ts, module, "Error", state.Error) < 0 {
		return -1
	}

	for _, constant := range langinfo_constants {
		if PyModule_AddIntConstant(ts, module, constant.name, int64(constant.value)) < 0 {
			return -1
		}
	}
	return 0
}

var _localemodule = PyModuleDef{
	MName:    "_locale",
	MDoc:     "Support for POSIX locales.",
	MMethods: PyLocale_Methods,
	MExec:    _locale_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit__locale makes the _locale module.
func PyInit__locale(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &_localemodule)
}

func init() {
	PyImport_AppendInittab("_locale", PyInit__locale)
}
