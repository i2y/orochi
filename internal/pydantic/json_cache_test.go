package pydantic

import (
	"math/rand/v2"
	"testing"
	"unicode/utf8"
)

// TestMeasureUTF8 compares measureUTF8 with a count of the characters one by
// one, around the limits of the widths and at every position in a word.
func TestMeasureUTF8(t *testing.T) {
	limits := []rune{'a', 0x7F, 0x80, 0xBF, 0xC0, 0xFF, 0x100, 0x7FF, 0x800, 0xD7FF, 0xE000, 0xFFFF, 0x10000, utf8.MaxRune}
	random := rand.New(rand.NewPCG(1, 2))
	for range 200_000 {
		highest := 1 + random.IntN(len(limits))
		text := make([]rune, random.IntN(24))
		want := rune(0x7F)
		for i := range text {
			text[i] = 'x'
			if random.IntN(4) == 0 {
				text[i] = limits[random.IntN(highest)]
			}
			for _, width := range []rune{0xFF, 0xFFFF, utf8.MaxRune} {
				if text[i] > want {
					want = width
				}
			}
		}
		n, maxchar := measureUTF8(string(text))
		if n != len(text) || maxchar != want {
			t.Fatalf("%q: %d characters up to %#x, want %d up to %#x", string(text), n, maxchar, len(text), want)
		}
	}
}
