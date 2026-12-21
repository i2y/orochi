package expat

import (
	"math/rand"
	"testing"
)

// updatePosition for UTF-8, Latin-1 and ASCII input counts the line breaks
// and the characters in bulk; it must give the position that the walk of
// XmlUpdatePosition gives, for every start and end of a range.
func TestUpdatePositionBulkSameAsWalk(t *testing.T) {
	pieces := []string{"a", "b", " ", "<", "\n", "\r", "\r\n", "\n\r", "\r\r", "\n\n", "é", "€", "𐍈", "日本"}
	rng := rand.New(rand.NewSource(1))
	encs := map[string]*encoding{"utf8": utf8Encoding, "latin1": latin1Encoding, "ascii": asciiEncoding}
	for name, enc := range encs {
		for iter := 0; iter < 3000; iter++ {
			var doc []byte
			for n := rng.Intn(40); n > 0; n-- {
				p := pieces[rng.Intn(len(pieces))]
				if enc != utf8Encoding && len(p) > 1 && p[0] >= 0x80 {
					continue
				}
				doc = append(doc, p...)
			}
			// ranges start and end between characters
			var bounds []int
			for i := 0; i <= len(doc); i++ {
				if i == len(doc) || enc != utf8Encoding || doc[i]&0xC0 != 0x80 {
					bounds = append(bounds, i)
				}
			}
			for k := 0; k < 8; k++ {
				a, b := bounds[rng.Intn(len(bounds))], bounds[rng.Intn(len(bounds))]
				if a > b {
					a, b = b, a
				}
				start := position{lineNumber: uint64(rng.Intn(5)), columnNumber: uint64(rng.Intn(5))}
				got, want := start, start
				updatePosition(enc, doc, a, b, &got)
				updatePositionWalk(enc, doc, a, b, &want)
				if got != want {
					t.Fatalf("%s %q [%d:%d] from %v: got %v want %v", name, doc, a, b, start, got, want)
				}
			}
		}
	}
}
