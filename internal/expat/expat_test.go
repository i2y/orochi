package expat

import (
	"strings"
	"testing"
)

// recorder collects handler callbacks in order for assertions.
type recorder struct {
	events []string
}

func (r *recorder) attach(p *Parser) {
	p.SetStartElementHandler(func(userData any, name xmlString, atts []xmlString) {
		var b strings.Builder
		b.WriteString("start ")
		b.WriteString(string(name))
		for i := 0; atts[i] != nil; i += 2 {
			b.WriteString(" ")
			b.WriteString(string(atts[i]))
			b.WriteString("=")
			b.WriteString(string(atts[i+1]))
		}
		r.events = append(r.events, b.String())
	})
	p.SetEndElementHandler(func(userData any, name xmlString) {
		r.events = append(r.events, "end "+string(name))
	})
	p.SetCharacterDataHandler(func(userData any, data []byte) {
		r.events = append(r.events, "chars "+string(data))
	})
}

func parseDoc(t *testing.T, p *Parser, doc string) {
	t.Helper()
	if st := p.Parse([]byte(doc), true); st != XML_STATUS_OK {
		t.Fatalf("parse of %q failed: err=%d %q line=%d col=%d", doc, p.GetErrorCode(), XMLErrorString(p.GetErrorCode()), p.GetCurrentLineNumber(), p.GetCurrentColumnNumber())
	}
}

func TestBasicElements(t *testing.T) {
	p := ParserCreate(nil)
	r := &recorder{}
	r.attach(p)
	parseDoc(t, p, `<doc a="1" b="2">hello<sub/>world</doc>`)
	want := []string{"start doc a=1 b=2", "chars hello", "start sub", "end sub", "chars world", "end doc"}
	if strings.Join(r.events, "|") != strings.Join(want, "|") {
		t.Fatalf("got %v want %v", r.events, want)
	}
}

func TestErrorPositions(t *testing.T) {
	cases := []struct {
		doc     string
		code    XMLError
		line    uint64
		col     uint64
		byteIdx int64
	}{
		{`<doc>`, XML_ERROR_NO_ELEMENTS, 1, 5, 5},
		{"<doc></doc\x00", XML_ERROR_INVALID_TOKEN, 1, 10, 10},
		{`<doc><sub></doc>`, XML_ERROR_TAG_MISMATCH, 1, 12, 12},
		{`junk`, XML_ERROR_SYNTAX, 1, 0, 0},
		{`<doc/>trailing`, XML_ERROR_JUNK_AFTER_DOC_ELEMENT, 1, 6, 6},
		{`<doc>&#x110000;</doc>`, XML_ERROR_BAD_CHAR_REF, 1, 5, 5},
		{`<doc>&undef;</doc>`, XML_ERROR_UNDEFINED_ENTITY, 1, 5, 5},
		{`<doc a="1" a="2"/>`, XML_ERROR_DUPLICATE_ATTRIBUTE, 1, 11, 11},
		{"<doc>\n\n\n<x", XML_ERROR_UNCLOSED_TOKEN, 4, 0, 8},
		{`<>`, XML_ERROR_INVALID_TOKEN, 1, 1, 1},
		{`<doc><!-- x`, XML_ERROR_UNCLOSED_TOKEN, 1, 5, 5},
	}
	for _, c := range cases {
		p := ParserCreate(nil)
		st := p.Parse([]byte(c.doc), true)
		if st != XML_STATUS_ERROR {
			t.Fatalf("%q: expected error, got success", c.doc)
		}
		if p.GetErrorCode() != c.code {
			t.Errorf("%q: code=%d (%q) want %d (%q)", c.doc, p.GetErrorCode(), XMLErrorString(p.GetErrorCode()), c.code, XMLErrorString(c.code))
		}
		if p.GetCurrentLineNumber() != c.line || p.GetCurrentColumnNumber() != c.col {
			t.Errorf("%q: pos=%d,%d want %d,%d", c.doc, p.GetCurrentLineNumber(), p.GetCurrentColumnNumber(), c.line, c.col)
		}
		if p.GetCurrentByteIndex() != c.byteIdx {
			t.Errorf("%q: byte=%d want %d", c.doc, p.GetCurrentByteIndex(), c.byteIdx)
		}
	}
}

func TestChunkedParsing(t *testing.T) {
	doc := `<d a="1">text<s/>more</d>`
	want := "start d a=1|chars text|start s|end s|chars more|end d"
	for _, chunk := range []int{1, 2, 3, 5, 7, 13, 1024} {
		p := ParserCreate(nil)
		r := &recorder{}
		r.attach(p)
		for i := 0; i < len(doc); i += chunk {
			end := i + chunk
			if end > len(doc) {
				end = len(doc)
			}
			if st := p.Parse([]byte(doc[i:end]), end == len(doc)); st != XML_STATUS_OK {
				t.Fatalf("chunk=%d parse failed err=%d", chunk, p.GetErrorCode())
			}
		}
		// Character data may be split at chunk boundaries (matching CPython's
		// behavior); merge adjacent chars events before comparing.
		var merged []string
		for _, ev := range r.events {
			if strings.HasPrefix(ev, "chars ") && len(merged) > 0 && strings.HasPrefix(merged[len(merged)-1], "chars ") {
				merged[len(merged)-1] += ev[len("chars "):]
			} else {
				merged = append(merged, ev)
			}
		}
		if strings.Join(merged, "|") != want {
			t.Fatalf("chunk=%d got %v", chunk, merged)
		}
	}
}

func TestInternalEntities(t *testing.T) {
	doc := `<!DOCTYPE d [<!ENTITY e "expanded"><!ENTITY x "&e;&e;">]><d>&x;</d>`
	p := ParserCreate(nil)
	r := &recorder{}
	r.attach(p)
	parseDoc(t, p, doc)
	want := []string{"start d", "chars expanded", "chars expanded", "end d"}
	if strings.Join(r.events, "|") != strings.Join(want, "|") {
		t.Fatalf("got %v want %v", r.events, want)
	}
}

func TestRecursiveEntity(t *testing.T) {
	doc := `<!DOCTYPE d [<!ENTITY e "&e;">]><d>&e;</d>`
	p := ParserCreate(nil)
	if st := p.Parse([]byte(doc), true); st != XML_STATUS_ERROR || p.GetErrorCode() != XML_ERROR_RECURSIVE_ENTITY_REF {
		t.Fatalf("err=%d want %d (recursive)", p.GetErrorCode(), XML_ERROR_RECURSIVE_ENTITY_REF)
	}
}

func TestNamespaces(t *testing.T) {
	doc := `<d xmlns="urn:default" xmlns:p="urn:pns"><p:e p:a="1" a="2"/></d>`
	p := ParserCreateNS(nil, '|')
	r := &recorder{}
	r.attach(p)
	parseDoc(t, p, doc)
	want := []string{
		"start urn:default|d",
		"start urn:pns|e urn:pns|a=1 a=2",
		"end urn:pns|e",
		"end urn:default|d",
	}
	if strings.Join(r.events, "|") != strings.Join(want, "|") {
		t.Fatalf("got %v want %v", r.events, want)
	}
}

func TestNamespaceTriplets(t *testing.T) {
	doc := `<p:d xmlns:p="urn:pns"><p:e/></p:d>`
	p := ParserCreateNS(nil, '|')
	p.SetReturnNSTriplet(1)
	r := &recorder{}
	r.attach(p)
	parseDoc(t, p, doc)
	if !strings.Contains(r.events[0], "urn:pns|d|p") {
		t.Fatalf("triplet missing: %v", r.events)
	}
}

func TestUnboundPrefix(t *testing.T) {
	p := ParserCreateNS(nil, '|')
	st := p.Parse([]byte(`<p:d/>`), true)
	if st != XML_STATUS_ERROR || p.GetErrorCode() != XML_ERROR_UNBOUND_PREFIX {
		t.Fatalf("err=%d want unbound prefix", p.GetErrorCode())
	}
}

func TestUTF16Encodings(t *testing.T) {
	doc := "<d>hi</d>"
	le := []byte{0xff, 0xfe}
	for i := 0; i < len(doc); i++ {
		le = append(le, doc[i], 0)
	}
	p := ParserCreate(nil)
	r := &recorder{}
	r.attach(p)
	if st := p.Parse(le, true); st != XML_STATUS_OK {
		t.Fatalf("utf16le err=%d", p.GetErrorCode())
	}
	if strings.Join(r.events, "|") != "start d|chars hi|end d" {
		t.Fatalf("utf16le events %v", r.events)
	}

	doc2 := `<?xml version="1.0" encoding="utf-16"?><d>hi</d>`
	be := []byte{}
	for i := 0; i < len(doc2); i++ {
		be = append(be, 0, doc2[i])
	}
	p2 := ParserCreate(nil)
	r2 := &recorder{}
	r2.attach(p2)
	if st := p2.Parse(be, true); st != XML_STATUS_OK {
		t.Fatalf("utf16be err=%d", p2.GetErrorCode())
	}
	if strings.Join(r2.events, "|") != "start d|chars hi|end d" {
		t.Fatalf("utf16be events %v", r2.events)
	}
}

func TestLatin1(t *testing.T) {
	doc := "<?xml version=\"1.0\" encoding=\"iso-8859-1\"?><d>\xe9</d>"
	p := ParserCreate(nil)
	var chars []byte
	p.SetCharacterDataHandler(func(userData any, data []byte) { chars = append(chars, data...) })
	if st := p.Parse([]byte(doc), true); st != XML_STATUS_OK {
		t.Fatalf("latin1 err=%d %q", p.GetErrorCode(), XMLErrorString(p.GetErrorCode()))
	}
	if string(chars) != "\xc3\xa9" { // U+00E9 in UTF-8
		t.Fatalf("latin1 chars %q", chars)
	}
}

func TestAttlistDefaults(t *testing.T) {
	doc := `<!DOCTYPE d [
<!ATTLIST e a CDATA "dflt" i ID #IMPLIED>
]><d><e/></d>`
	p := ParserCreate(nil)
	r := &recorder{}
	r.attach(p)
	var attlists []string
	p.SetAttlistDeclHandler(func(userData any, elname, attname, attType, dflt xmlString, isreq int) {
		attlists = append(attlists, string(elname)+" "+string(attname)+" "+string(attType)+" dflt="+string(dflt))
	})
	parseDoc(t, p, doc)
	if len(attlists) != 2 || attlists[0] != "e a CDATA dflt=dflt" {
		t.Fatalf("attlist decls %v", attlists)
	}
	found := false
	for _, ev := range r.events {
		if ev == "start e a=dflt" {
			found = true
		}
	}
	if !found {
		t.Fatalf("default attribute not injected: %v", r.events)
	}
}

func TestElementDeclContentModel(t *testing.T) {
	doc := `<!DOCTYPE d [<!ELEMENT e (a|b)*><!ELEMENT x EMPTY>]><d/>`
	p := ParserCreate(nil)
	var decls []string
	p.SetElementDeclHandler(func(userData any, name xmlString, model *XMLContent) {
		decls = append(decls, string(name))
		if string(name) == "e" {
			if model.Type != XML_CTYPE_CHOICE || model.Quant != XML_CQUANT_REP || model.Numchildren != 2 {
				t.Fatalf("model for e: type=%d quant=%d n=%d", model.Type, model.Quant, model.Numchildren)
			}
			if string(model.Children[0].Name) != "a" || string(model.Children[1].Name) != "b" {
				t.Fatalf("children %v %v", model.Children[0].Name, model.Children[1].Name)
			}
		}
	})
	parseDoc(t, p, doc)
	if len(decls) != 2 {
		t.Fatalf("decls %v", decls)
	}
}

func TestExternalEntityRef(t *testing.T) {
	doc := `<!DOCTYPE d [<!ENTITY ext SYSTEM "foo.xml">]><d>&ext;</d>`
	p := ParserCreate(nil)
	p.paramEntityParsing = XML_PARAM_ENTITY_PARSING_ALWAYS
	var chars []string
	p.SetExternalEntityRefHandler(func(parser *Parser, context, base, systemID, publicID xmlString) int {
		if string(systemID) != "foo.xml" {
			t.Errorf("sysid %q", systemID)
		}
		sub := parser.ExternalEntityParserCreate(context, nil)
		if sub == nil {
			t.Error("sub parser creation failed")
			return 0
		}
		sub.SetCharacterDataHandler(func(userData any, data []byte) {
			chars = append(chars, string(data))
		})
		if st := sub.Parse([]byte("<sub>extcontent</sub>"), true); st != XML_STATUS_OK {
			t.Errorf("sub parse err=%d", sub.GetErrorCode())
			return 0
		}
		return 1
	})
	parseDoc(t, p, doc)
	if strings.Join(chars, "") != "extcontent" {
		t.Fatalf("chars %v", chars)
	}
}

func TestBillionLaughsProtection(t *testing.T) {
	doc := `<!DOCTYPE d [
<!ENTITY a "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa">
<!ENTITY b "&a;&a;&a;&a;&a;&a;&a;&a;&a;&a;">
<!ENTITY c "&b;&b;&b;&b;&b;&b;&b;&b;&b;&b;">
<!ENTITY d "&c;&c;&c;&c;&c;&c;&c;&c;&c;&c;">
]><d>&d;</d>`
	p := ParserCreate(nil)
	p.SetBillionLaughsAttackProtectionActivationThreshold(1)
	if st := p.Parse([]byte(doc), true); st != XML_STATUS_ERROR || p.GetErrorCode() != XML_ERROR_AMPLIFICATION_LIMIT_BREACH {
		t.Fatalf("err=%d want amplification breach", p.GetErrorCode())
	}
	// With the default 8 MiB threshold this small document parses fine.
	p2 := ParserCreate(nil)
	if st := p2.Parse([]byte(doc), true); st != XML_STATUS_OK {
		t.Fatalf("default threshold err=%d", p2.GetErrorCode())
	}
}

func TestXmlDeclAndMisc(t *testing.T) {
	doc := "<?xml version=\"1.0\" encoding=\"UTF-8\" standalone=\"yes\"?>\n<!-- c -->\n<?pi data?>\n<d><![CDATA[x<>&]]></d>"
	p := ParserCreate(nil)
	var got []string
	p.SetXmlDeclHandler(func(userData any, version, encoding xmlString, standalone int) {
		got = append(got, "decl "+string(version)+" "+string(encoding))
		if standalone != 1 {
			t.Errorf("standalone=%d want 1", standalone)
		}
	})
	p.SetCommentHandler(func(userData any, data xmlString) { got = append(got, "comment "+string(data)) })
	p.SetProcessingInstructionHandler(func(userData any, target, data xmlString) {
		got = append(got, "pi "+string(target)+" "+string(data))
	})
	var cdata string
	p.SetCharacterDataHandler(func(userData any, data []byte) { cdata += string(data) })
	parseDoc(t, p, doc)
	if len(got) != 3 || got[0] != "decl 1.0 UTF-8" || got[1] != "comment  c " || got[2] != "pi pi data" {
		t.Fatalf("got %v", got)
	}
	if cdata != "x<>&" {
		t.Fatalf("cdata %q", cdata)
	}
}

func TestEventPositionsInHandlers(t *testing.T) {
	p := ParserCreate(nil)
	type pos struct {
		what      string
		line, col uint64
		byteIndex int64
	}
	var positions []pos
	p.SetStartElementHandler(func(userData any, name xmlString, atts []xmlString) {
		positions = append(positions, pos{"start " + string(name), p.GetCurrentLineNumber(), p.GetCurrentColumnNumber(), p.GetCurrentByteIndex()})
	})
	p.SetEndElementHandler(func(userData any, name xmlString) {
		positions = append(positions, pos{"end " + string(name), p.GetCurrentLineNumber(), p.GetCurrentColumnNumber(), p.GetCurrentByteIndex()})
	})
	parseDoc(t, p, "<a>\n  <b>x</b>\n</a>")
	want := []pos{
		{"start a", 1, 0, 0},
		{"start b", 2, 2, 6},
		{"end b", 2, 6, 10},
		{"end a", 3, 0, 15},
	}
	if len(positions) != len(want) {
		t.Fatalf("positions %v", positions)
	}
	for i := range want {
		if positions[i] != want[i] {
			t.Errorf("pos[%d]=%v want %v", i, positions[i], want[i])
		}
	}
}

func TestErrorStrings(t *testing.T) {
	// Exact strings CPython exposes through pyexpat.
	strings := map[XMLError]string{
		XML_ERROR_NO_ELEMENTS:                "no element found",
		XML_ERROR_INVALID_TOKEN:              "not well-formed (invalid token)",
		XML_ERROR_TAG_MISMATCH:               "mismatched tag",
		XML_ERROR_UNCLOSED_TOKEN:             "unclosed token",
		XML_ERROR_JUNK_AFTER_DOC_ELEMENT:     "junk after document element",
		XML_ERROR_UNKNOWN_ENCODING:           "unknown encoding",
		XML_ERROR_INCORRECT_ENCODING:         "encoding specified in XML declaration is incorrect",
		XML_ERROR_UNCLOSED_CDATA_SECTION:     "unclosed CDATA section",
		XML_ERROR_ABORTED:                    "parsing aborted",
		XML_ERROR_SUSPENDED:                  "parser suspended",
		XML_ERROR_AMPLIFICATION_LIMIT_BREACH: "limit on input amplification factor (from DTD and entities) breached",
	}
	for code, want := range strings {
		if got := XMLErrorString(code); got != want {
			t.Errorf("code %d: %q want %q", code, got, want)
		}
	}
}

func TestLineColumnMultiline(t *testing.T) {
	// Error positions must count \r, \r\n and \n as line ends.
	for _, nl := range []string{"\n", "\r", "\r\n"} {
		p := ParserCreate(nil)
		doc := "<d>" + nl + nl + "  &bad;</d>"
		p.Parse([]byte(doc), true)
		if p.GetErrorCode() != XML_ERROR_UNDEFINED_ENTITY {
			t.Fatalf("nl=%q err=%d", nl, p.GetErrorCode())
		}
		if p.GetCurrentLineNumber() != 3 || p.GetCurrentColumnNumber() != 2 {
			t.Errorf("nl=%q pos=%d,%d want 3,2", nl, p.GetCurrentLineNumber(), p.GetCurrentColumnNumber())
		}
	}
}

// A bad XML declaration is reported where the bad pseudo-attribute is:
// parsePseudoAttribute leaves the caller's position where it found
// nothing.
func TestXMLDeclErrorPosition(t *testing.T) {
	p := ParserCreate(nil)
	if p.Parse([]byte("<?xml ?><a/>"), true) != XML_STATUS_ERROR {
		t.Fatal("expected an error")
	}
	if p.GetErrorCode() != XML_ERROR_XML_DECL {
		t.Fatalf("code=%d", p.GetErrorCode())
	}
	if p.GetCurrentLineNumber() != 1 || p.GetCurrentColumnNumber() != 5 || p.GetCurrentByteIndex() != 5 {
		t.Errorf("pos=%d,%d byte=%d want 1,5 byte 5", p.GetCurrentLineNumber(), p.GetCurrentColumnNumber(), p.GetCurrentByteIndex())
	}
}

// A bad public identifier is reported at the offending character.
func TestPublicIDErrorPosition(t *testing.T) {
	p := ParserCreate(nil)
	if p.Parse([]byte("<!DOCTYPE a PUBLIC 'ok^id' 's'><a/>"), true) != XML_STATUS_ERROR {
		t.Fatal("expected an error")
	}
	if p.GetErrorCode() != XML_ERROR_PUBLICID {
		t.Fatalf("code=%d", p.GetErrorCode())
	}
	if p.GetCurrentByteIndex() != 22 {
		t.Errorf("byte=%d want 22", p.GetCurrentByteIndex())
	}
}

// The parameter flag of the declaration of a parameter entity with an
// external identifier is 1.
func TestExternalParameterEntityDeclFlag(t *testing.T) {
	p := ParserCreate(nil)
	var flags []int
	p.SetEntityDeclHandler(func(userData any, name xmlString, isParam int, value []byte, base, systemID, publicID, notationName xmlString) {
		flags = append(flags, isParam)
	})
	parseDoc(t, p, "<!DOCTYPE a [<!ENTITY % pe SYSTEM 'p.ent'><!ENTITY e SYSTEM 's.ent'>]><a/>")
	if len(flags) != 2 || flags[0] != 1 || flags[1] != 0 {
		t.Errorf("flags=%v want [1 0]", flags)
	}
}

// The default handler of a parser that converts its input (Latin-1)
// moves the event's start to the end of what it reported, also for the
// partial line break at the end of the document.
func TestDefaultHandlerTrailingCRLatin1(t *testing.T) {
	doc := "<?xml version='1.0' encoding='ISO-8859-1'?><r>x</r>\r"
	p := ParserCreate(nil)
	var got []string
	p.SetDefaultHandler(func(userData any, data []byte) { got = append(got, string(data)) })
	parseDoc(t, p, doc)
	if len(got) == 0 || got[len(got)-1] != "\r" {
		t.Fatalf("default data %q", got)
	}
	if p.GetCurrentLineNumber() != 2 || p.GetCurrentColumnNumber() != 0 || p.GetCurrentByteIndex() != int64(len(doc)) {
		t.Errorf("pos=%d,%d byte=%d want 2,0 byte %d", p.GetCurrentLineNumber(), p.GetCurrentColumnNumber(), p.GetCurrentByteIndex(), len(doc))
	}
}

// In a namespace-aware parser, a document in an encoding that expat gets
// from the unknown encoding handler keeps the colon a colon
// (XmlInitUnknownEncodingNS fills the table, then sets BT_COLON): "a:" in
// the epilog is an unclosed token there and junk without namespaces.
func TestNamespaceUnknownEncodingColon(t *testing.T) {
	for _, enc := range []string{"koi8-r", "windows-1252"} {
		for _, ns := range []bool{true, false} {
			var p *Parser
			if ns {
				p = ParserCreateNS(nil, ' ')
			} else {
				p = ParserCreate(nil)
			}
			p.SetUnknownEncodingHandler(func(encData any, name xmlString, info *XMLEncoding) int {
				for i := 0; i < 256; i++ {
					info.Map[i] = i
				}
				return 1
			}, nil)
			st := p.Parse([]byte("<?xml version='1.0' encoding='"+enc+"'?><a/>a:"), true)
			want := XML_ERROR_JUNK_AFTER_DOC_ELEMENT
			if ns {
				want = XML_ERROR_UNCLOSED_TOKEN
			}
			if st != XML_STATUS_ERROR || p.GetErrorCode() != want {
				t.Errorf("%s ns=%v: status=%v code=%d want %d", enc, ns, st, p.GetErrorCode(), want)
			}
		}
	}
}

// The first buffer expat allocates is INIT_BUFFER_SIZE, 1024 bytes: since
// expat 2.8 the buffer doubles only while it is smaller than needed.
func TestGetBufferFirstSize(t *testing.T) {
	p := ParserCreate(nil)
	buf := p.GetBuffer(10)
	if len(buf) != 10 || p.bufferLim != 1024 {
		t.Errorf("len=%d bufferLim=%d want 10 and 1024", len(buf), p.bufferLim)
	}
}

// A predefined entity reference counts one indirect byte without being
// checked itself (C ignores the result of that call): with a factor of 1
// the breach shows at the next token, after the character data of the
// entity was delivered.
func TestPredefinedEntityAccountingNotChecked(t *testing.T) {
	doc := "<r>more &amp; &lt;</r>"
	p := ParserCreate(nil)
	p.SetBillionLaughsAttackProtectionActivationThreshold(0)
	p.SetBillionLaughsAttackProtectionMaximumAmplification(1.0)
	var got []string
	p.SetCharacterDataHandler(func(userData any, data []byte) { got = append(got, string(data)) })
	if p.Parse([]byte(doc), true) != XML_STATUS_ERROR || p.GetErrorCode() != XML_ERROR_AMPLIFICATION_LIMIT_BREACH {
		t.Fatalf("code=%d", p.GetErrorCode())
	}
	if len(got) != 2 || got[1] != "&" || p.GetCurrentByteIndex() != 13 {
		t.Errorf("got=%q byte=%d want [\"more \" \"&\"] byte 13", got, p.GetCurrentByteIndex())
	}
}

// ---- Behavior of expat 2.11.0 (bundled by CPython 3.15.3) ----

func TestVersion2_11_0(t *testing.T) {
	if XML_MAJOR_VERSION != 2 || XML_MINOR_VERSION != 11 || XML_MICRO_VERSION != 0 {
		t.Errorf("XML_*_VERSION = %d.%d.%d, want 2.11.0", XML_MAJOR_VERSION, XML_MINOR_VERSION, XML_MICRO_VERSION)
	}
	if XMLMajorVersion != 2 || XMLMinorVersion != 11 || XMLMicroVersion != 0 {
		t.Errorf("XML*Version = %d.%d.%d, want 2.11.0", XMLMajorVersion, XMLMinorVersion, XMLMicroVersion)
	}
	if got := XMLExpatVersion(); got != "expat_2.11.0" {
		t.Errorf("XMLExpatVersion() = %q, want expat_2.11.0", got)
	}
}

// parseNameDoc parses `<NAME/>` and returns the error code.
func parseNameDoc(doc []byte) XMLError {
	p := ParserCreate(nil)
	if p.Parse(doc, true) == XML_STATUS_OK {
		return XML_ERROR_NONE
	}
	return p.GetErrorCode()
}

func isNameStartChar5e(c rune) bool {
	switch {
	case c == ':' || c == '_' || 'A' <= c && c <= 'Z' || 'a' <= c && c <= 'z',
		0xC0 <= c && c <= 0xD6, 0xD8 <= c && c <= 0xF6, 0xF8 <= c && c <= 0x2FF,
		0x370 <= c && c <= 0x37D, 0x37F <= c && c <= 0x1FFF, 0x200C <= c && c <= 0x200D,
		0x2070 <= c && c <= 0x218F, 0x2C00 <= c && c <= 0x2FEF, 0x3001 <= c && c <= 0xD7FF,
		0xF900 <= c && c <= 0xFDCF, 0xFDF0 <= c && c <= 0xFFFD, 0x10000 <= c && c <= 0xEFFFF:
		return true
	}
	return false
}

func isNameChar5e(c rune) bool {
	return isNameStartChar5e(c) || c == '-' || c == '.' || '0' <= c && c <= '9' ||
		c == 0xB7 || 0x300 <= c && c <= 0x36F || 0x203F <= c && c <= 0x2040
}

// The name tables follow the XML 1.0 Fifth Edition NameStartChar and
// NameChar productions (expat 2.11.0), for every code point of the Basic
// Multilingual Plane in UTF-8 and, for the two-byte range, in UTF-16.
func TestNameCharsXML10Fifth(t *testing.T) {
	for c := rune(0x80); c <= 0xFFFF; c++ {
		if 0xD800 <= c && c <= 0xDFFF {
			continue
		}
		s := string(c)
		gotStart := parseNameDoc([]byte("<"+s+"/>")) == XML_ERROR_NONE
		if gotStart != isNameStartChar5e(c) {
			t.Fatalf("U+%04X as a name start char: accepted=%v want %v", c, gotStart, isNameStartChar5e(c))
		}
		gotName := parseNameDoc([]byte("<a"+s+"/>")) == XML_ERROR_NONE
		if gotName != isNameChar5e(c) {
			t.Fatalf("U+%04X as a name char: accepted=%v want %v", c, gotName, isNameChar5e(c))
		}
	}
}

func utf16Doc(s string, bigEndian bool) []byte {
	var b []byte
	if bigEndian {
		b = []byte{0xfe, 0xff}
	} else {
		b = []byte{0xff, 0xfe}
	}
	for _, u := range utf16Units(s) {
		if bigEndian {
			b = append(b, byte(u>>8), byte(u))
		} else {
			b = append(b, byte(u), byte(u>>8))
		}
	}
	return b
}

func utf16Units(s string) []uint16 {
	var out []uint16
	for _, r := range s {
		if r >= 0x10000 {
			r -= 0x10000
			out = append(out, uint16(0xD800+(r>>10)), uint16(0xDC00+(r&0x3FF)))
		} else {
			out = append(out, uint16(r))
		}
	}
	return out
}

// Names with characters beyond the Basic Multilingual Plane (U+10000 to
// U+EFFFF) are valid in UTF-8 and in UTF-16, where they are surrogate pairs.
func TestNameCharsSupplementaryPlanes(t *testing.T) {
	cases := []struct {
		c     rune
		start bool
	}{
		{0x10000, true}, {0x1F600, true}, {0xEFFFF, true}, {0xF0000, false}, {0x10FFFF, false},
	}
	for _, c := range cases {
		s := string(c.c)
		for _, doc := range []string{"<" + s + "/>", "<a" + s + "/>", `<a ` + s + `="1"/>`, `<a ` + s + `x="1"></a>`} {
			want := XML_ERROR_NONE
			if !c.start {
				want = XML_ERROR_INVALID_TOKEN
			}
			if strings.HasSuffix(doc, "></a>") {
				// the end tag does not repeat the name: only the attribute
				// name is under test
				want = XML_ERROR_NONE
				if !c.start {
					want = XML_ERROR_INVALID_TOKEN
				}
			}
			if got := parseNameDoc([]byte(doc)); got != want {
				t.Errorf("UTF-8 %+q: error %d, want %d", doc, got, want)
			}
			for _, be := range []bool{false, true} {
				if got := parseNameDoc(utf16Doc(doc, be)); got != want {
					t.Errorf("UTF-16 (big endian %v) %+q: error %d, want %d", be, doc, got, want)
				}
			}
		}
	}
}

// A four-byte UTF-16 character whose second unit is not a low surrogate is
// invalid, in names and in character data.
func TestUTF16SurrogateNotFollowedByLowSurrogate(t *testing.T) {
	for _, be := range []bool{false, true} {
		unit := func(u uint16) []byte {
			if be {
				return []byte{byte(u >> 8), byte(u)}
			}
			return []byte{byte(u), byte(u >> 8)}
		}
		docs := map[string][][]byte{
			"in a name": {utf16Doc("<a", be)[2:], unit(0xD800), unit('x'), utf16Doc("/>", be)[2:]},
			"in data":   {utf16Doc("<a>", be)[2:], unit(0xD800), unit('x'), utf16Doc("</a>", be)[2:]},
		}
		for what, parts := range docs {
			doc := utf16Doc("", be)
			for _, part := range parts {
				doc = append(doc, part...)
			}
			if got := parseNameDoc(doc); got != XML_ERROR_INVALID_TOKEN {
				t.Errorf("UTF-16 (big endian %v) lone high surrogate %s: error %d, want %d", be, what, got, XML_ERROR_INVALID_TOKEN)
			}
		}
	}
}

// The Latin-1 characters U+00AA, U+00B5 and U+00BA are not name characters
// in XML 1.0 Fifth Edition (they are outside NameStartChar and NameChar).
func TestLatin1NotNameChars(t *testing.T) {
	for _, b := range []byte{0xAA, 0xB5, 0xBA} {
		decl := "<?xml version=\"1.0\" encoding=\"iso-8859-1\"?>"
		for _, doc := range []string{decl + "<" + string([]byte{b}) + "/>", decl + "<a" + string([]byte{b}) + "/>"} {
			if got := parseNameDoc([]byte(doc)); got != XML_ERROR_INVALID_TOKEN {
				t.Errorf("%+q: error %d, want %d", doc, got, XML_ERROR_INVALID_TOKEN)
			}
		}
	}
	// U+00B7 is still a NameChar; U+00C0 a NameStartChar.
	decl := "<?xml version=\"1.0\" encoding=\"iso-8859-1\"?>"
	for _, doc := range []string{decl + "<a\xb7/>", decl + "<\xc0/>"} {
		if got := parseNameDoc([]byte(doc)); got != XML_ERROR_NONE {
			t.Errorf("%+q: error %d, want none", doc, got)
		}
	}
}

// The version pseudo-attribute must match "1." followed by digits.
func TestXMLDeclVersionNum(t *testing.T) {
	cases := []struct {
		version string
		ok      bool
	}{
		{"1.0", true}, {"1.1", true}, {"1.10", true}, {"1.0123456789", true},
		{"", false}, {"1", false}, {"1.", false}, {"1.x", false}, {"1.0x", false},
		{"2.0", false}, {"0.9", false}, {"10.0", false}, {" 1.0", false}, {"1.0 ", false},
		{"1,0", false},
	}
	for _, c := range cases {
		doc := "<?xml version='" + c.version + "'?><a/>"
		docs := map[string][]byte{
			"UTF-8":    []byte(doc),
			"UTF-16LE": utf16Doc(doc, false),
			"UTF-16BE": utf16Doc(doc, true),
		}
		for enc, data := range docs {
			got := parseNameDoc(data)
			if c.ok && got != XML_ERROR_NONE {
				t.Errorf("%s version=%q: error %d, want none", enc, c.version, got)
			}
			if !c.ok && got != XML_ERROR_XML_DECL {
				t.Errorf("%s version=%q: error %d, want %d", enc, c.version, got, XML_ERROR_XML_DECL)
			}
		}
	}
	// The error is reported at the start of the value.
	p := ParserCreate(nil)
	if p.Parse([]byte("<?xml version='2.0'?><a/>"), true) != XML_STATUS_ERROR {
		t.Fatal("version 2.0 accepted")
	}
	if line, col := p.GetCurrentLineNumber(), p.GetCurrentColumnNumber(); line != 1 || col != 15 {
		t.Errorf("position %d:%d, want 1:15", line, col)
	}
}

// A text declaration is checked the same way.
func TestTextDeclVersionNum(t *testing.T) {
	for _, c := range []struct {
		decl string
		ok   bool
	}{
		{"<?xml version='1.0' encoding='UTF-8'?>", true},
		{"<?xml version='1.1' encoding='UTF-8'?>", true},
		{"<?xml version='2.0' encoding='UTF-8'?>", false},
		{"<?xml version='' encoding='UTF-8'?>", false},
	} {
		doc := `<!DOCTYPE d [<!ENTITY ext SYSTEM "foo.xml">]><d>&ext;</d>`
		p := ParserCreate(nil)
		var subErr XMLError
		p.SetExternalEntityRefHandler(func(parser *Parser, context, base, systemID, publicID xmlString) int {
			sub := parser.ExternalEntityParserCreate(context, nil)
			if sub.Parse([]byte(c.decl+"<s/>"), true) != XML_STATUS_OK {
				subErr = sub.GetErrorCode()
				return 0
			}
			return 1
		})
		st := p.Parse([]byte(doc), true)
		if c.ok && (st != XML_STATUS_OK || subErr != XML_ERROR_NONE) {
			t.Errorf("%q: status %v, sub error %d, want success", c.decl, st, subErr)
		}
		if !c.ok && subErr != XML_ERROR_TEXT_DECL {
			t.Errorf("%q: sub error %d, want %d", c.decl, subErr, XML_ERROR_TEXT_DECL)
		}
	}
}

// An unknown encoding's multi-byte character cut off by the end of the
// input is reported as incomplete, without calling the converter.
func TestUnknownEncodingConvertIncompleteInput(t *testing.T) {
	calls := 0
	var table [256]int
	for i := range table {
		table[i] = i
	}
	table[0xA1] = -2 // lead byte of a two-byte character
	enc := xmlInitUnknownEncoding(table, func(userData any, p []byte, pos int) int {
		calls++
		return 0x4e00
	}, nil, false)
	dst := make([]byte, 16)
	from, to, res := enc.utf8Convert([]byte{'a', 0xA1}, 0, 2, dst, 0)
	if res != XML_CONVERT_INPUT_INCOMPLETE || from != 1 || to != 1 || calls != 0 || dst[0] != 'a' {
		t.Errorf("from=%d to=%d res=%d calls=%d, want 1, 1, %d, 0", from, to, res, calls, XML_CONVERT_INPUT_INCOMPLETE)
	}
	from, to, res = enc.utf8Convert([]byte{0xA1, 0x41}, 0, 2, dst, 0)
	if res != XML_CONVERT_COMPLETED || from != 2 || to != 3 || calls != 1 {
		t.Errorf("complete character: from=%d to=%d res=%d calls=%d", from, to, res, calls)
	}
}

// The expanded size of an entity is checked when the entity is opened: a
// document that amplifies is rejected before any of its text is delivered.
func TestEntityAmplificationRejectedAtOpen(t *testing.T) {
	doc := `<!DOCTYPE d [
<!ENTITY a "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa">
<!ENTITY b "&a;&a;&a;&a;&a;&a;&a;&a;&a;&a;">
<!ENTITY c "&b;&b;&b;&b;&b;&b;&b;&b;&b;&b;">
<!ENTITY d "&c;&c;&c;&c;&c;&c;&c;&c;&c;&c;">
]><d>&d;</d>`
	p := ParserCreate(nil)
	p.SetBillionLaughsAttackProtectionActivationThreshold(1)
	var chars int
	p.SetCharacterDataHandler(func(userData any, data []byte) { chars += len(data) })
	if p.Parse([]byte(doc), true) != XML_STATUS_ERROR || p.GetErrorCode() != XML_ERROR_AMPLIFICATION_LIMIT_BREACH {
		t.Fatalf("error %d, want amplification limit breach", p.GetErrorCode())
	}
	if chars != 0 {
		t.Errorf("%d bytes of character data delivered before the rejection", chars)
	}
	want := int64(strings.Index(doc, "&d;"))
	if got := p.GetCurrentByteIndex(); got != want {
		t.Errorf("error byte index %d, want %d (the reference to d)", got, want)
	}
}

// The check also covers the parameter entities and entity values.
func TestParameterEntityAmplificationRejectedAtOpen(t *testing.T) {
	dtd := `<!ENTITY % a "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa">
<!ENTITY % b "%a;%a;%a;%a;%a;%a;%a;%a;%a;%a;">
<!ENTITY % c "%b;%b;%b;%b;%b;%b;%b;%b;%b;%b;">
%c;
`
	p := ParserCreate(nil)
	p.SetBillionLaughsAttackProtectionActivationThreshold(1)
	p.SetBillionLaughsAttackProtectionMaximumAmplification(2)
	st, subErr := parseWithDTD(p, dtd)
	if st != XML_STATUS_ERROR || subErr != XML_ERROR_AMPLIFICATION_LIMIT_BREACH {
		t.Fatalf("status %v, sub error %d, want amplification limit breach", st, subErr)
	}
}

// A cycle that is declared but never expanded is accepted; expanding it is
// a recursive entity reference.
func TestEntityCycleOnlyRejectedWhenExpanded(t *testing.T) {
	decl := `<!DOCTYPE d [<!ENTITY r1 "&r2;"><!ENTITY r2 "&r1;">]>`
	p := ParserCreate(nil)
	if p.Parse([]byte(decl+"<d/>"), true) != XML_STATUS_OK {
		t.Errorf("unreferenced cycle: error %d", p.GetErrorCode())
	}
	p = ParserCreate(nil)
	if p.Parse([]byte(decl+"<d>&r1;</d>"), true) != XML_STATUS_ERROR || p.GetErrorCode() != XML_ERROR_RECURSIVE_ENTITY_REF {
		t.Errorf("expanded cycle: error %d, want %d", p.GetErrorCode(), XML_ERROR_RECURSIVE_ENTITY_REF)
	}
}

// An error in an entity value is reported without declaring the entity.
func TestEntityValueErrorNotDeclared(t *testing.T) {
	p := ParserCreate(nil)
	declared := 0
	p.SetEntityDeclHandler(func(userData any, name xmlString, isParam int, value []byte, base, systemID, publicID, notation xmlString) {
		declared++
	})
	doc := `<!DOCTYPE d [<!ENTITY e "a&#x110000;b">]><d/>`
	if p.Parse([]byte(doc), true) != XML_STATUS_ERROR || p.GetErrorCode() != XML_ERROR_BAD_CHAR_REF {
		t.Fatalf("error %d, want %d", p.GetErrorCode(), XML_ERROR_BAD_CHAR_REF)
	}
	if declared != 0 {
		t.Errorf("entity declaration handler called %d times, want 0", declared)
	}
}

// After a chunk is parsed, the current event position moves to the end of
// the parsed input (the event pointer is advanced when it is unset or
// behind the parse position).
func TestEventPositionAfterChunk(t *testing.T) {
	p := ParserCreate(nil)
	if p.Parse(nil, false) != XML_STATUS_OK {
		t.Fatalf("empty chunk: error %d", p.GetErrorCode())
	}
	if got := p.GetCurrentByteIndex(); got != 0 {
		t.Errorf("after an empty chunk: byte index %d, want 0", got)
	}
	p = ParserCreate(nil)
	if p.Parse([]byte("<a><b/>"), false) != XML_STATUS_OK {
		t.Fatalf("chunk: error %d", p.GetErrorCode())
	}
	if got := p.GetCurrentByteIndex(); got != 7 {
		t.Errorf("after <a><b/>: byte index %d, want 7", got)
	}
	if got := p.GetCurrentByteCount(); got != 0 {
		t.Errorf("after <a><b/>: byte count %d, want 0", got)
	}
	if line, col := p.GetCurrentLineNumber(), p.GetCurrentColumnNumber(); line != 1 || col != 7 {
		t.Errorf("after <a><b/>: position %d:%d, want 1:7", line, col)
	}
	// The next chunk continues from there.
	if p.Parse([]byte("</a>"), true) != XML_STATUS_OK {
		t.Fatalf("second chunk: error %d", p.GetErrorCode())
	}
	if got := p.GetCurrentByteIndex(); got != 11 {
		t.Errorf("after the final chunk: byte index %d, want 11", got)
	}
}

// Parse, ParseBuffer, GetBuffer and ResumeParser fail without an error code,
// and GetInputContext and DefaultCurrent work only, from inside a handler.
func TestCalledFromInsideHandler(t *testing.T) {
	p := ParserCreate(nil)
	var inner struct {
		parse, parseBuffer, resume XMLStatus
		getBuffer                  []byte
		code                       XMLError
		ctx                        []byte
		defaults                   int
	}
	p.SetDefaultHandler(func(userData any, data []byte) { inner.defaults++ })
	p.SetStartElementHandler(func(userData any, name xmlString, atts []xmlString) {
		inner.parse = p.Parse([]byte("<x/>"), false)
		inner.parseBuffer = p.ParseBuffer(0, false)
		inner.getBuffer = p.GetBuffer(10)
		inner.resume = p.ResumeParser()
		inner.code = p.GetErrorCode()
		inner.ctx, _, _ = p.GetInputContext()
	})
	if p.Parse([]byte("<a/>"), true) != XML_STATUS_OK {
		t.Fatalf("error %d", p.GetErrorCode())
	}
	if inner.parse != XML_STATUS_ERROR || inner.parseBuffer != XML_STATUS_ERROR || inner.resume != XML_STATUS_ERROR || inner.getBuffer != nil {
		t.Errorf("inside a handler: Parse %v, ParseBuffer %v, ResumeParser %v, GetBuffer %v; want failures", inner.parse, inner.parseBuffer, inner.resume, inner.getBuffer)
	}
	if inner.code != XML_ERROR_NONE {
		t.Errorf("the failed calls set error code %d", inner.code)
	}
	if inner.ctx == nil {
		t.Error("GetInputContext inside a handler returned nothing")
	}
	if buf, _, _ := p.GetInputContext(); buf != nil {
		t.Error("GetInputContext outside a handler returned a buffer")
	}
	p.DefaultCurrent() // outside a handler: no effect
	if inner.defaults != 0 {
		t.Errorf("default handler called %d times", inner.defaults)
	}
}

// An external entity parser fed an empty first chunk still reads the text
// declaration of the next one.
func TestExternalEntityEmptyFirstChunk(t *testing.T) {
	doc := `<!DOCTYPE d [<!ENTITY ext SYSTEM "foo.xml">]><d>&ext;</d>`
	p := ParserCreate(nil)
	var subErr XMLError
	var chars []string
	p.SetExternalEntityRefHandler(func(parser *Parser, context, base, systemID, publicID xmlString) int {
		sub := parser.ExternalEntityParserCreate(context, nil)
		sub.SetCharacterDataHandler(func(userData any, data []byte) { chars = append(chars, string(data)) })
		if sub.Parse(nil, false) != XML_STATUS_OK || sub.Parse([]byte("<?xml version='1.0' encoding='UTF-8'?>text"), true) != XML_STATUS_OK {
			subErr = sub.GetErrorCode()
			return 0
		}
		return 1
	})
	if p.Parse([]byte(doc), true) != XML_STATUS_OK || subErr != XML_ERROR_NONE {
		t.Fatalf("error %d, sub error %d", p.GetErrorCode(), subErr)
	}
	if strings.Join(chars, "") != "text" {
		t.Errorf("chars %q", chars)
	}
}

// The first declaration of an attribute is binding: it decides how the
// attribute value is normalized.
func TestAttlistFirstDeclarationBinding(t *testing.T) {
	doc := `<!DOCTYPE d [<!ATTLIST d a NMTOKENS #IMPLIED><!ATTLIST d a CDATA #IMPLIED><!ATTLIST d b CDATA #IMPLIED><!ATTLIST d b NMTOKENS #IMPLIED>]><d a="  x   y " b="  x   y "/>`
	p := ParserCreate(nil)
	got := map[string]string{}
	p.SetStartElementHandler(func(userData any, name xmlString, atts []xmlString) {
		for i := 0; atts[i] != nil; i += 2 {
			got[string(atts[i])] = string(atts[i+1])
		}
	})
	parseDoc(t, p, doc)
	if got["a"] != "x y" || got["b"] != "  x   y " {
		t.Errorf("attribute values %q", got)
	}
}
