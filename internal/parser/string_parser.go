// Translated from CPython 3.15.3 Parser/string_parser.c and string_parser.h.

package parser

import (
	"fmt"
	"strings"

	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/pyerr"
	"github.com/i2y/orochi/internal/tokenizer"
)

type parsedString struct {
	value      ast.ConstantValue
	isBytes    bool
	err        error
	exception  *pyerr.Exception
	knownToken *Token
	lineno     int
	colOffset  int
	endCol     int
	msg        string
}

func warn_invalid_escape_sequence(p *Parser, buffer string, firstInvalidEscape int, t *Token) int {
	if p.CallInvalidRules != 0 {
		return 0
	}
	c := byte(0)
	if firstInvalidEscape >= 0 && firstInvalidEscape < len(buffer) {
		c = buffer[firstInvalidEscape]
	}
	if (t.Type == tokenizer.FSTRING_MIDDLE || t.Type == tokenizer.FSTRING_END || t.Type == tokenizer.TSTRING_MIDDLE || t.Type == tokenizer.TSTRING_END) && (c == '{' || c == '}') {
		return 0
	}
	octal := '4' <= c && c <= '7'
	piece := string(c)
	if octal && firstInvalidEscape+3 <= len(buffer) {
		piece = buffer[firstInvalidEscape:min(firstInvalidEscape+3, len(buffer))]
	}
	var msg string
	if octal {
		msg = "\"\\" + piece + "\" is an invalid octal escape sequence. Such sequences will not work in the future. Did you mean \"\\\\" + piece + "\"? A raw string is also an option."
	} else {
		msg = "\"\\" + string(c) + "\" is an invalid escape sequence. Such sequences will not work in the future. Did you mean \"\\\\" + string(c) + "\"? A raw string is also an option."
	}
	category := PyExc_DeprecationWarning
	if p.FeatureVersion >= 12 {
		category = PyExc_SyntaxWarning
	}
	lineno := t.Lineno
	colOffset := t.ColOffset
	for i := 0; i < firstInvalidEscape && i < len(buffer); i++ {
		if buffer[i] == '\n' {
			lineno++
			colOffset = 0
		} else {
			colOffset++
		}
	}
	if lineno == t.Lineno {
		quoteCount := 0
		firstQuote := byte(0)
		for i := 0; i < len(t.Bytes); i++ {
			if t.Bytes[i] == '\'' || t.Bytes[i] == '"' {
				if quoteCount == 0 {
					firstQuote = t.Bytes[i]
				}
				if t.Bytes[i] == firstQuote {
					quoteCount++
				}
			} else {
				break
			}
		}
		colOffset += quoteCount
	}
	warn := p.Tok.Warn
	if warn != nil {
		if werr := warn(category, msg, p.Tok.Filename, lineno, p.Tok.Module); werr != nil {
			PyErr_Clear(p)
			p.KnownErrToken = t
			if octal {
				RAISE_ERROR_KNOWN_LOCATION(p, PyExc_SyntaxError, lineno, colOffset-1, lineno, colOffset+1,
					"\"\\%s\" is an invalid octal escape sequence. Did you mean \"\\\\%s\"? A raw string is also an option.", piece, piece)
			} else {
				RAISE_ERROR_KNOWN_LOCATION(p, PyExc_SyntaxError, lineno, colOffset-1, lineno, colOffset+1,
					"\"\\%c\" is an invalid escape sequence. Did you mean \"\\\\%c\"? A raw string is also an option.", int(c), int(c))
			}
			return -1
		}
	}
	return 0
}

func _PyPegen_decode_string(p *Parser, raw int, s string, t *Token) (ast.Str, *pyerr.Exception) {
	if raw != 0 {
		if exc := tokenizer.DecodeUTF8(s); exc != nil {
			return "", exc
		}
		return ast.Str(s), nil
	}
	return decode_unicode_with_escapes(p, s, t)
}

// decode_unicode_with_escapes decodes the escapes of s. Like C, it first
// writes the characters that are not ASCII as \UXXXXXXXX, so the positions
// of an error and of a warning count ten bytes for each. orochi: only when
// there are any.
func decode_unicode_with_escapes(p *Parser, s string, t *Token) (ast.Str, *pyerr.Exception) {
	nonASCII := false
	for i := 0; i < len(s) && !nonASCII; i++ {
		nonASCII = s[i]&0x80 != 0
	}
	if nonASCII {
		// "ä" (2 bytes) may become "\U000000E4" (10 bytes), or 1:5
		// "\ä" (3 bytes) may become "\u005c\U000000E4" (16 bytes), or ~1:6
		buf := make([]byte, 0, len(s)*6)
		for i := 0; i < len(s); {
			if s[i] == '\\' {
				buf = append(buf, s[i])
				i++
				if i >= len(s) || s[i]&0x80 != 0 {
					buf = append(buf, "u005c"...)
					if i >= len(s) {
						break
					}
				}
			}
			if s[i]&0x80 != 0 {
				// decode_utf8
				end := i
				for end < len(s) && s[end]&0x80 != 0 {
					end++
				}
				w := s[i:end]
				if exc := tokenizer.DecodeUTF8(w); exc != nil {
					return "", exc
				}
				for _, chr := range w {
					buf = fmt.Appendf(buf, "\\U%08x", chr)
				}
				i = end
			} else {
				buf = append(buf, s[i])
				i++
			}
		}
		s = string(buf)
	}
	r := _PyUnicode_DecodeUnicodeEscapeInternal2(s, p.UcnhashCAPI)
	if r.err != nil {
		return "", r.err
	}
	if r.firstInvalidEscapePos >= 0 && t != nil {
		if warn_invalid_escape_sequence(p, s, r.firstInvalidEscapePos, t) < 0 {
			return "", PyErr_Occurred(p)
		}
	}
	return ast.Str(r.value), nil
}

// parseString parses a complete non-f/t string token. s includes prefixes and quotes.
func _PyPegen_parse_string(p *Parser, t *Token) (ast.ConstantValue, *pyerr.Exception) {
	s := t.Bytes
	if s == "" {
		return nil, pyerr.New(PyExc_SystemError, "bad internal call")
	}
	pos := 0
	quote := s[pos]
	bytesmode, rawmode := false, false
	if ('a' <= quote && quote <= 'z') || ('A' <= quote && quote <= 'Z') {
		for !bytesmode || !rawmode {
			if quote == 'b' || quote == 'B' {
				pos++
				if pos >= len(s) {
					return nil, pyerr.New(PyExc_SystemError, "bad internal call")
				}
				quote = s[pos]
				bytesmode = true
			} else if quote == 'u' || quote == 'U' {
				pos++
				if pos >= len(s) {
					return nil, pyerr.New(PyExc_SystemError, "bad internal call")
				}
				quote = s[pos]
			} else if quote == 'r' || quote == 'R' {
				pos++
				if pos >= len(s) {
					return nil, pyerr.New(PyExc_SystemError, "bad internal call")
				}
				quote = s[pos]
				rawmode = true
			} else {
				break
			}
		}
	}
	if quote != '\'' && quote != '"' {
		return nil, pyerr.New(PyExc_SystemError, "bad internal call")
	}
	pos++
	rest := s[pos:]
	if len(rest) < 1 || rest[len(rest)-1] != quote {
		return nil, pyerr.New(PyExc_SystemError, "bad internal call")
	}
	rest = rest[:len(rest)-1]
	if len(rest) >= 4 && rest[0] == quote && rest[1] == quote {
		rest = rest[2:]
		if len(rest) < 2 || rest[len(rest)-1] != quote || rest[len(rest)-2] != quote {
			return nil, pyerr.New(PyExc_SystemError, "bad internal call")
		}
		rest = rest[:len(rest)-2]
	}
	rawmode = rawmode || !strings.Contains(rest, "\\")
	if bytesmode {
		for i := 0; i < len(rest); i++ {
			if rest[i] >= 0x80 {
				RAISE_SYNTAX_ERROR_KNOWN_LOCATION(p, t, "bytes can only contain ASCII literal characters")
				return nil, PyErr_Occurred(p)
			}
		}
		if rawmode {
			return ast.Bytes(rest), nil
		}
		r := _PyBytes_DecodeEscape2(rest)
		if r.err != nil {
			return nil, r.err
		}
		if r.firstInvalidEscapePos >= 0 {
			if warn_invalid_escape_sequence(p, rest, r.firstInvalidEscapePos, t) < 0 {
				return nil, PyErr_Occurred(p)
			}
		}
		return ast.Bytes(r.value), nil
	}
	ri := 0
	if rawmode {
		ri = 1
	}
	v, exc := _PyPegen_decode_string(p, ri, rest, t)
	if exc != nil {
		return nil, exc
	}
	return v, nil
}
