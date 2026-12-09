// Package gutf8 handles generalized UTF-8: UTF-8 that also encodes each
// surrogate code point (U+D800..U+DFFF) on its own, in three bytes.
//
// It represents any sequence of Python code points. Unlike WTF-8, a high
// surrogate followed by a low surrogate stays two code points, because Python
// keeps '😀' distinct from '\U0001F600'. Text that comes from valid
// UTF-8 is unchanged.
package gutf8

import "unicode/utf8"

// IsSurrogate tells whether r is a surrogate code point.
func IsSurrogate(r rune) bool { return 0xD800 <= r && r <= 0xDFFF }

// AppendRune appends the generalized UTF-8 encoding of the code point r
// (0 <= r <= 0x10FFFF) to b.
func AppendRune(b []byte, r rune) []byte {
	if IsSurrogate(r) {
		return append(b, 0xED, byte(0x80|(r>>6)&0x3F), byte(0x80|r&0x3F))
	}
	return utf8.AppendRune(b, r)
}

// DecodeRuneInString decodes the first code point of s and returns it with
// its length in bytes. For an invalid sequence it returns (utf8.RuneError, 1),
// and for an empty s (utf8.RuneError, 0).
func DecodeRuneInString(s string) (rune, int) {
	if len(s) >= 3 && s[0] == 0xED && 0xA0 <= s[1] && s[1] <= 0xBF && 0x80 <= s[2] && s[2] <= 0xBF {
		return 0xD000 | rune(s[1]&0x3F)<<6 | rune(s[2]&0x3F), 3
	}
	return utf8.DecodeRuneInString(s)
}

// RuneCountInString returns the number of code points in s.
func RuneCountInString(s string) int {
	n := 0
	for len(s) > 0 {
		_, size := DecodeRuneInString(s)
		s = s[size:]
		n++
	}
	return n
}

// ValidString tells whether s is well-formed generalized UTF-8.
func ValidString(s string) bool {
	for len(s) > 0 {
		r, size := DecodeRuneInString(s)
		if r == utf8.RuneError && size <= 1 {
			return false
		}
		s = s[size:]
	}
	return true
}
