// Translated from CPython 3.15.3 Objects/bytesobject.c: _PyBytes_DecodeEscape2
// (strict errors).

package parser

import (
	"fmt"
	"github.com/i2y/orochi/internal/pyerr"
)

type bytesEscapeResult struct {
	value                  string
	firstInvalidEscapeChar int
	firstInvalidEscapePos  int
	err                    *pyerr.Exception
}

func _PyBytes_DecodeEscape2(s string) bytesEscapeResult {
	res := bytesEscapeResult{firstInvalidEscapeChar: -1, firstInvalidEscapePos: -1}
	out := make([]byte, 0, len(s))
	end := len(s)
	pos := 0
	for pos < end {
		if s[pos] != '\\' {
			out = append(out, s[pos])
			pos++
			continue
		}
		pos++
		if pos == end {
			res.err = pyerr.New(PyExc_ValueError, "Trailing \\ in string")
			return res
		}
		c := s[pos]
		pos++
		switch c {
		case '\n':
		case '\\':
			out = append(out, '\\')
		case '\'':
			out = append(out, '\'')
		case '"':
			out = append(out, '"')
		case 'b':
			out = append(out, '\b')
		case 'f':
			out = append(out, '\f')
		case 't':
			out = append(out, '\t')
		case 'n':
			out = append(out, '\n')
		case 'r':
			out = append(out, '\r')
		case 'v':
			out = append(out, '\v')
		case 'a':
			out = append(out, '\a')
		case '0', '1', '2', '3', '4', '5', '6', '7':
			v := int(c - '0')
			if pos < end && '0' <= s[pos] && s[pos] <= '7' {
				v = (v << 3) + int(s[pos]-'0')
				pos++
				if pos < end && '0' <= s[pos] && s[pos] <= '7' {
					v = (v << 3) + int(s[pos]-'0')
					pos++
				}
			}
			if v > 0377 && res.firstInvalidEscapeChar == -1 {
				res.firstInvalidEscapeChar = v
				res.firstInvalidEscapePos = pos - 3
			}
			out = append(out, byte(v))
		case 'x':
			if pos+1 < end && hexval(s[pos]) < 16 && hexval(s[pos+1]) < 16 && hexval(s[pos]) >= 0 && hexval(s[pos+1]) >= 0 {
				out = append(out, byte((hexval(s[pos])<<4)+hexval(s[pos+1])))
				pos += 2
				break
			}
			res.err = pyerr.New(PyExc_ValueError, fmt.Sprintf("invalid \\x escape at position %d", pos-2))
			return res
		default:
			if res.firstInvalidEscapeChar == -1 {
				res.firstInvalidEscapeChar = int(c)
				res.firstInvalidEscapePos = pos - 1
			}
			out = append(out, '\\')
			pos--
		}
	}
	res.value = string(out)
	return res
}
