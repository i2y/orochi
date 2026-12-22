// Translated from CPython 3.15.3 Objects/unicodeobject.c:
// _PyUnicode_DecodeUnicodeEscapeInternal2 (strict errors, consumed=NULL).

package parser

import (
	"fmt"

	"github.com/i2y/orochi/internal/gutf8"
	"github.com/i2y/orochi/internal/pyerr"
	"github.com/i2y/orochi/internal/pyunicode"
)

type unicodeEscapeResult struct {
	value                  string
	firstInvalidEscapeChar int
	firstInvalidEscapePos  int
	err                    *pyerr.Exception
}

func unicodeDecodeErrorMessage(start, end int, message string) string {
	if end < start {
		end = start
	}
	if end == start {
		return fmt.Sprintf("'unicodeescape' codec can't decode bytes in position %d: %s", start, message)
	}
	return fmt.Sprintf("'unicodeescape' codec can't decode bytes in position %d-%d: %s", start, end-1, message)
}

// escapedOffset returns the position in the buffer that CPython's
// decode_unicode_with_escapes makes of s, and decodes, of the position pos
// of s: it writes each character that is not ASCII as \UXXXXXXXX, and the
// backslash before one, or at the end, as \u005c.
func escapedOffset(s string, pos int) int {
	off := 0
	for i := 0; i < pos; {
		if s[i] == '\\' {
			i++
			off++
			if i >= len(s) || s[i] >= 0x80 {
				off += len("u005c")
			}
			if i >= pos {
				break
			}
		}
		if s[i] < 0x80 {
			i++
			off++
			continue
		}
		_, size := gutf8.DecodeRuneInString(s[i:])
		i += size
		off += len(`\UXXXXXXXX`)
	}
	return off
}

func hexval(c byte) int {
	switch {
	case '0' <= c && c <= '9':
		return int(c - '0')
	case 'a' <= c && c <= 'f':
		return int(c-'a') + 10
	case 'A' <= c && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}

func appendGUTF8(out []byte, r rune) []byte { return gutf8.AppendRune(out, r) }

func _PyUnicode_DecodeUnicodeEscapeInternal2(s string, ucnhashCAPI func() *pyerr.Exception) unicodeEscapeResult {
	res := unicodeEscapeResult{firstInvalidEscapeChar: -1, firstInvalidEscapePos: -1}
	out := make([]byte, 0, len(s))
	pos, end := 0, len(s)
	for pos < end {
		startinpos := pos
		r, size := gutf8.DecodeRuneInString(s[pos:])
		pos += size
		if r != '\\' {
			out = appendGUTF8(out, r)
			continue
		}
		if pos >= end {
			// CPython's decode_unicode_with_escapes writes "\u005c" after a
			// backslash that ends the buffer, which an f-string part ends
			// with before a replacement field (f'\{x}').
			out = append(out, '\\')
			break
		}
		escpos := pos
		c := s[pos]
		pos++
		one := func(r rune) { out = appendGUTF8(out, r) }
		switch c {
		case '\n':
		case '\\':
			one('\\')
		case '\'':
			one('\'')
		case '"':
			one('"')
		case 'b':
			one('\b')
		case 'f':
			one('\f')
		case 't':
			one('\t')
		case 'n':
			one('\n')
		case 'r':
			one('\r')
		case 'v':
			one('\v')
		case 'a':
			one('\a')
		case '0', '1', '2', '3', '4', '5', '6', '7':
			ch := int(c - '0')
			for k := 0; k < 2 && pos < end && '0' <= s[pos] && s[pos] <= '7'; k++ {
				ch = (ch << 3) + int(s[pos]-'0')
				pos++
			}
			if ch > 0377 && res.firstInvalidEscapeChar == -1 {
				res.firstInvalidEscapeChar = ch
				res.firstInvalidEscapePos = pos - 3
			}
			one(rune(ch))
		case 'x', 'u', 'U':
			count := 2
			message := "truncated \\xXX escape"
			if c == 'u' {
				count, message = 4, "truncated \\uXXXX escape"
			} else if c == 'U' {
				count, message = 8, "truncated \\UXXXXXXXX escape"
			}
			ch, bad := 0, false
			for count != 0 {
				if pos >= end {
					bad = true
					break
				}
				hv := hexval(s[pos])
				if hv < 0 {
					bad = true
					break
				}
				ch = (ch << 4) + hv
				pos++
				count--
			}
			if bad {
				res.err = pyerr.New(PyExc_UnicodeDecodeError, unicodeDecodeErrorMessage(escapedOffset(s, startinpos), escapedOffset(s, pos), message))
				return res
			}
			if ch > 0x10ffff {
				res.err = pyerr.New(PyExc_UnicodeDecodeError, unicodeDecodeErrorMessage(escapedOffset(s, startinpos), escapedOffset(s, pos), "illegal Unicode character"))
				return res
			}
			one(rune(ch))
		case 'N':
			if ucnhashCAPI != nil {
				if res.err = ucnhashCAPI(); res.err != nil {
					return res
				}
			}
			message := "malformed \\N character escape"
			if pos < end && s[pos] == '{' {
				pos++
				start := pos
				for pos < end && s[pos] != '}' {
					pos++
				}
				if pos < end {
					name := s[start:pos]
					if name != "" {
						pos++
						if r, ok := pyunicode.LookupName(name, false); ok {
							one(r)
							continue
						}
						message = "unknown Unicode character name"
					}
				}
			}
			res.err = pyerr.New(PyExc_UnicodeDecodeError, unicodeDecodeErrorMessage(escapedOffset(s, startinpos), escapedOffset(s, pos), message))
			return res
		default:
			// CPython first rewrites non-ASCII input characters as \UXXXXXXXX,
			// so a backslash before one is copied literally without an invalid
			// escape warning.
			if c < 0x80 && res.firstInvalidEscapeChar == -1 {
				res.firstInvalidEscapeChar = int(c)
				res.firstInvalidEscapePos = escpos
			}
			one('\\')
			pos--
			r, size = gutf8.DecodeRuneInString(s[pos:])
			pos += size
			one(r)
		}
	}
	res.value = string(out)
	return res
}
