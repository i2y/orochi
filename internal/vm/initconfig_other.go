//go:build !darwin && !linux

// Stand-ins of initconfig_unix.go's functions (Py_EncodeLocale of
// Python/fileutils.c of CPython 3.14.6, and setlocale(LC_CTYPE, ...)) for
// the platforms, Windows among them, that fileutils.go, whose C library
// they call, is not translated for; and ioModuleBuilt, false on them.

package vm

import (
	"strings"

	"github.com/i2y/orochi/internal/gutf8"
)

// ioModuleBuilt says whether the _io module is built: not on these
// platforms, which wait for the MS_WINDOWS branches of Modules/_io
// (fileio.c, winconsoleio.c) and of Python/fileutils.c. So the start-up
// installs no importers of files, leaves builtins.open unset and makes
// the standard streams of stdio.go (see init_interp_main).
const ioModuleBuilt = false

// Py_EncodeLocale encodes the wide string text (generalized UTF-8) to the
// locale encoding with the surrogateescape error handler: surrogate
// characters in the range U+DC80..U+DCFF are converted to bytes 0x80..0xFF.
// It returns NULL on encoding error, with the index of the invalid
// character in *error_pos when error_pos is not NULL (-1 on success).
// orochi: what fileutils.go's encode_locale does with current_locale 0
// (_Py_EncodeUTF8Ex), written again here, where fileutils.go is not
// compiled: the encoding is UTF-8 on every platform (see initconfig.go).
func Py_EncodeLocale(text string, error_pos *int) *string {
	if i := strings.IndexByte(text, 0); i >= 0 {
		text = text[:i] // wcslen(text)
	}
	b := make([]byte, 0, len(text))
	for i, ch_pos := 0, 0; i < len(text); ch_pos++ {
		ch, size := gutf8.DecodeRuneInString(text[i:])
		switch {
		case 0xDC80 <= ch && ch <= 0xDCFF:
			/* UTF-8b codec */
			b = append(b, byte(ch-0xDC00))
		case 0xD800 <= ch && ch <= 0xDFFF:
			if error_pos != nil {
				*error_pos = ch_pos
			}
			return nil
		default:
			b = append(b, text[i:i+size]...)
		}
		i += size
	}
	if error_pos != nil {
		*error_pos = -1
	}
	str := string(b)
	return &str
}

// setlocale_LC_CTYPE is setlocale(LC_CTYPE, locale) of the C library with
// the environment environ: it returns the name of the locale and its
// codeset, and false when the C library cannot set it. orochi: the C
// library of these platforms is not emulated, so only the locales that
// every C library has, "C" and "POSIX", can be set (the start-up reads
// the LC_CTYPE locale on other platforms than Windows only).
func setlocale_LC_CTYPE(environ []string, locale string) (name, codeset string, ok bool) {
	if locale == "C" || locale == "POSIX" {
		return locale, "", true
	}
	return "", "", false
}
