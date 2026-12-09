package gutf8

import (
	"testing"
	"unicode/utf8"
)

func TestRoundTrip(t *testing.T) {
	for _, r := range []rune{0, 'a', 0x7f, 0x80, 0x7ff, 0x800, 0xD7FF, 0xD800, 0xDBFF, 0xDC00, 0xDFFF, 0xE000, 0xFFFF, 0x10000, 0x10FFFF} {
		b := AppendRune(nil, r)
		got, size := DecodeRuneInString(string(b))
		if got != r || size != len(b) {
			t.Errorf("rune %U: encoded % x, decoded %U (%d bytes)", r, b, got, size)
		}
	}
}

func TestSurrogatePairStaysTwoCodePoints(t *testing.T) {
	s := string(AppendRune(AppendRune(nil, 0xD83D), 0xDE00))
	if n := RuneCountInString(s); n != 2 {
		t.Fatalf("got %d code points, want 2", n)
	}
	if s == "\U0001F600" {
		t.Fatal("pair encoded as the supplementary code point")
	}
	if !ValidString(s) || utf8.ValidString(s) {
		t.Fatalf("ValidString = %v, utf8.ValidString = %v", ValidString(s), utf8.ValidString(s))
	}
}
