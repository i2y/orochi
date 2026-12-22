//go:build darwin || linux

// The parts of the start-up (initconfig.go, pylifecycle.go) of CPython
// 3.15.3 that call the C library of fileutils.go, which is translated for
// darwin and linux: Py_EncodeLocale (Python/fileutils.c) and
// setlocale(LC_CTYPE, ...); and ioModuleBuilt, which says whether the _io
// module (iomodule.go), built for darwin and linux too, is there for the
// start-up. initconfig_other.go has their stand-ins for the other
// platforms.

package vm

// ioModuleBuilt says whether the _io module is built, which the start-up
// needs for the importers of files (importlib._bootstrap_external imports
// it) and for builtins.open: see init_interp_main.
const ioModuleBuilt = true

/* Encode a wide character string to the locale encoding with the
   surrogateescape error handler: surrogate characters in the range
   U+DC80..U+DCFF are converted to bytes 0x80..0xFF.

   Return a pointer to a newly allocated byte string, use PyMem_Free() to free
   the memory. Return NULL on encoding or memory allocation error.

   If error_pos is not NULL, *error_pos is set to (size_t)-1 on success, or set
   to the index of the invalid character on encoding error.

   Use the Py_DecodeLocale() function to decode the bytes string back to a wide
   character string. */

// Py_EncodeLocale encodes the wide string text (generalized UTF-8) as
// above. orochi: the result needs no freeing. runtime is as for
// Py_DecodeLocale.
func Py_EncodeLocale(runtime *_PyRuntimeState, text string, error_pos *int) *string {
	ctype := run_locale_ctype(runtime)
	if ctype == nil {
		return encode_locale(nil, text, error_pos, 0)
	}
	return encode_locale(&ThreadState{libcCtype: ctype}, text, error_pos, 1)
}

// decode_run_locale is Py_DecodeLocale where the encoding of the run of
// runtime is not UTF-8, and false where it is. orochi: a thread state with
// the locale of the run stands for the thread, as the start-up decodes the
// command line before the interpreter has one; the conversion reads only
// its locale, and sets its errno.
func decode_run_locale(runtime *_PyRuntimeState, arg string) (string, bool) {
	ctype := run_locale_ctype(runtime)
	if ctype == nil {
		return "", false
	}
	var wstr string
	if decode_current_locale(&ThreadState{libcCtype: ctype}, arg, &wstr, nil, nil,
		_Py_ERROR_SURROGATEESCAPE) != 0 {
		return "", false
	}
	return wstr, true
}

// setlocale_LC_CTYPE is setlocale(LC_CTYPE, locale) of the C library
// (fileutils.go's libc_setlocale_ctype) with the environment environ (nil:
// the process's): it returns the name of the locale and its codeset
// (nl_langinfo(CODESET)), and false when the C library cannot set it.
func setlocale_LC_CTYPE(environ []string, locale string) (name, codeset string, ok bool) {
	ctype := libc_setlocale_ctype(environ, locale)
	if ctype == nil {
		return "", "", false
	}
	return ctype.name, ctype.codeset, true
}
