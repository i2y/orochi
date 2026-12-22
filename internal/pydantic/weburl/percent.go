package weburl

import (
	"strings"
	"unicode/utf8"
)

// This file is a translation of percent-encoding 2.3.2 (src/lib.rs, src/ascii_set.rs) and of the parser of form_urlencoded 1.2.2
// (src/lib.rs), both of the rust-url project (MIT OR Apache-2.0).

// asciiSet is a set of ASCII characters. Bytes from 0x80 on are always percent-encoded.
type asciiSet [2]uint64

func (s asciiSet) add(chars string) asciiSet {
	for i := 0; i < len(chars); i++ {
		s[chars[i]>>6] |= 1 << (chars[i] & 63)
	}
	return s
}

func (s *asciiSet) encodes(b byte) bool {
	return b >= 0x80 || s[b>>6]&(1<<(b&63)) != 0
}

// controlsSet has the C0 controls and DEL, not the space.
var controlsSet = asciiSet{0xFFFFFFFF, 1 << 63}

const upperHex = "0123456789ABCDEF"

func appendPercentByte(dst []byte, b byte) []byte {
	return append(dst, '%', upperHex[b>>4], upperHex[b&15])
}

// appendPercentEncoded appends s with the bytes of the set percent-encoded.
func appendPercentEncoded(dst []byte, s string, set *asciiSet) []byte {
	start := 0
	for i := 0; i < len(s); i++ {
		if set.encodes(s[i]) {
			dst = append(dst, s[start:i]...)
			dst = appendPercentByte(dst, s[i])
			start = i + 1
		}
	}
	return append(dst, s[start:]...)
}

func hexDigit(b byte) (byte, bool) {
	switch {
	case '0' <= b && b <= '9':
		return b - '0', true
	case 'a' <= b && b <= 'f':
		return b - 'a' + 10, true
	case 'A' <= b && b <= 'F':
		return b - 'A' + 10, true
	}
	return 0, false
}

// percentDecode replaces the valid escapes of s. The result may be invalid UTF-8.
func percentDecode(s string) string {
	i := strings.IndexByte(s, '%')
	if i < 0 {
		return s
	}
	out := make([]byte, 0, len(s))
	out = append(out, s[:i]...)
	for ; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			h, ok1 := hexDigit(s[i+1])
			l, ok2 := hexDigit(s[i+2])
			if ok1 && ok2 {
				out = append(out, h<<4|l)
				i += 2
				continue
			}
		}
		out = append(out, s[i])
	}
	return string(out)
}

// toValidUTF8 replaces each maximal subpart of an ill-formed sequence by one U+FFFD, as String::from_utf8_lossy does (strings.ToValidUTF8 makes
// one of a whole run of invalid bytes, and a range loop makes one of each byte).
func toValidUTF8(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	out := make([]byte, 0, len(s)+8)
	for i := 0; i < len(s); {
		if s[i] < utf8.RuneSelf {
			out = append(out, s[i])
			i++
			continue
		}
		c, size := decodeRune(s[i:])
		out = utf8.AppendRune(out, c)
		i += size
	}
	return string(out)
}

// decodeRune is utf8.DecodeRuneInString, but the size of an ill-formed sequence is that of its maximal subpart.
func decodeRune(s string) (rune, int) {
	c, size := utf8.DecodeRuneInString(s)
	if c != utf8.RuneError || size != 1 {
		return c, size
	}
	need, lo, hi := 0, byte(0x80), byte(0xBF)
	switch b := s[0]; {
	case 0xC2 <= b && b <= 0xDF:
		need = 1
	case 0xE0 <= b && b <= 0xEF:
		need = 2
		if b == 0xE0 {
			lo = 0xA0
		} else if b == 0xED {
			hi = 0x9F
		}
	case 0xF0 <= b && b <= 0xF4:
		need = 3
		if b == 0xF0 {
			lo = 0x90
		} else if b == 0xF4 {
			hi = 0x8F
		}
	}
	n := 1
	for ; n <= need && n < len(s) && lo <= s[n] && s[n] <= hi; n++ {
		lo, hi = 0x80, 0xBF
	}
	return utf8.RuneError, n
}

// NextQueryPair splits the first name and value off an application/x-www-form-urlencoded text. ok is false at the end.
func NextQueryPair(query string) (name, value, rest string, ok bool) {
	for query != "" {
		sequence, tail, _ := strings.Cut(query, "&")
		query = tail
		if sequence == "" {
			continue
		}
		name, value, _ = strings.Cut(sequence, "=")
		return decodeForm(name), decodeForm(value), query, true
	}
	return "", "", "", false
}

func decodeForm(s string) string {
	return toValidUTF8(percentDecode(strings.ReplaceAll(s, "+", " ")))
}
