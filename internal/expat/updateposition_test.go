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

// A document parsed in chunks, valid or not, reports at each event and at the
// error the position that the walk of XmlUpdatePosition gives for the bytes
// before the event, for UTF-8, Latin-1 and ASCII documents. The parser only
// updates the position up to a token that it accepted, so the fast path
// never sees the bytes that are not valid UTF-8.
func TestUpdatePositionParsedDocuments(t *testing.T) {
	type spec struct {
		name   string
		encArg xmlString
		enc    *encoding
		pieces []string
	}
	common := []string{"a", " ", "\n", "\r", "\r\n", "\n\r", "\r\r\n", "<b/>", "<!--c\r\nd-->", "<![CDATA[x\ry\nz]]>", "<?pi q\r?>", "&amp;"}
	specs := []spec{
		{"utf8", nil, utf8Encoding, append([]string{"é", "€", "𐍈", "日本", "\xff", "\xc3(", "\x80", "\xe2\x82", "\xf0\x90\x8d", "\xc0\x80", "\xed\xa0\x80"}, common...)},
		{"latin1", xmlString("iso-8859-1"), latin1Encoding, append([]string{"\xe9", "\xff", "\xa0"}, common...)},
		{"ascii", xmlString("us-ascii"), asciiEncoding, append([]string{"\x80", "\xe9"}, common...)},
	}
	rng := rand.New(rand.NewSource(2))
	for _, sp := range specs {
		for iter := 0; iter < 1500; iter++ {
			doc := []byte("<a>")
			for n := rng.Intn(12); n > 0; n-- {
				doc = append(doc, sp.pieces[rng.Intn(len(sp.pieces))]...)
			}
			if rng.Intn(4) != 0 {
				doc = append(doc, "</a>"...)
			}
			p := ParserCreate(sp.encArg)
			check := func(what string) {
				bi := p.GetCurrentByteIndex()
				want := position{lineNumber: 1}
				updatePositionWalk(sp.enc, doc, 0, int(bi), &want)
				got := position{lineNumber: uint64(p.GetCurrentLineNumber()), columnNumber: uint64(p.GetCurrentColumnNumber())}
				if got != want {
					t.Fatalf("%s %q %s at byte %d: got %v want %v", sp.name, doc, what, bi, got, want)
				}
			}
			p.SetStartElementHandler(func(any, xmlString, []xmlString) { check("start") })
			p.SetEndElementHandler(func(any, xmlString) { check("end") })
			p.SetCharacterDataHandler(func(any, []byte) { check("chars") })
			p.SetCommentHandler(func(any, xmlString) { check("comment") })
			rest := doc
			for len(rest) > 0 {
				n := 1 + rng.Intn(len(rest))
				chunk := rest[:n]
				rest = rest[n:]
				if p.Parse(chunk, len(rest) == 0) != XML_STATUS_OK {
					check("error")
					break
				}
			}
		}
	}
}
