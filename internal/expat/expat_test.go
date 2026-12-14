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

// The first buffer expat allocates is 2048 bytes (C doubles
// INIT_BUFFER_SIZE at least once).
func TestGetBufferFirstSize(t *testing.T) {
	p := ParserCreate(nil)
	buf := p.GetBuffer(10)
	if len(buf) != 10 || p.bufferLim != 2048 {
		t.Errorf("len=%d bufferLim=%d want 10 and 2048", len(buf), p.bufferLim)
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
