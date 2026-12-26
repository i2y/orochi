package expat

import (
	"testing"
)

// parseDTD parses doc and returns the parser, so the entity tables can be
// inspected.
func parseDTD(t *testing.T, doc string) *Parser {
	t.Helper()
	p := ParserCreate(nil)
	if p.Parse([]byte(doc), true) != XML_STATUS_OK {
		t.Fatalf("parse of %q: error %d", doc, p.GetErrorCode())
	}
	return p
}

// expandedSize counts, per character, 1; per reference, its token length
// plus the expansion of the entity; no expansion inside CDATA sections,
// comments and processing instructions.
func TestEntityExpandedSize(t *testing.T) {
	doc := `<!DOCTYPE d [
<!ENTITY a "xyz">
<!ENTITY b "&a;&a;">
<!ENTITY p "&amp;&lt;x">
<!ENTITY c "<!-- &a; -->!">
<!ENTITY i "<?pi &a; ?>!">
<!ENTITY k "<![CDATA[&a;]]>!">
<!ENTITY uc "<!-- &a;">
<!ENTITY ls "<a>&a;">
<!ENTITY empty "">
<!ENTITY e2 "&empty;&a;">
<!ENTITY r1 "&r2;">
<!ENTITY r2 "&r1;">
<!ENTITY top "&b;&p;&c;&i;&k;&uc;&ls;&e2;">
]><d/>`
	p := parseDTD(t, doc)
	top := p.dtd.generalEntities["top"]
	if got := resolveEntityClosureExpandedSize(p, p.dtd.generalEntities, top); got != XML_ERROR_NONE {
		t.Fatalf("resolveEntityClosureExpandedSize = %d", got)
	}
	want := map[string]uint64{
		"a":  3,
		"b":  2 * (3 + 3),
		"p":  6 + 5 + 1, // &amp; counts 5+1, &lt; counts 4+1, then x
		"c":  4 + 8 + 1, // "<!--" then " &a; -->" (no expansion) then "!"
		"i":  2 + 9 + 1, // "<?" then "pi &a; ?>" (no expansion) then "!"
		"k":  9 + 6 + 1, // "<![CDATA[" then "&a;]]>" (no expansion) then "!"
		"uc": 4 + 4,     // an unterminated comment runs to the end
		"ls": 3 + 3 + 3, // "<a>" is not a section opening; &a; is 3 + 3
		"e2": 7 + 0 + 6, // the token of &empty; plus its (empty) text, then &a;
	}
	for name, size := range want {
		if got := p.dtd.generalEntities[name].expandedSize; got != size {
			t.Errorf("expandedSize of %s = %d, want %d", name, got, size)
		}
	}
	for name, e := range p.dtd.generalEntities {
		if e.beingAnalyzed {
			t.Errorf("entity %s is still marked as being analyzed", name)
		}
	}
	// A cycle is resolved without looping.
	r1 := p.dtd.generalEntities["r1"]
	if got := resolveEntityClosureExpandedSize(p, p.dtd.generalEntities, r1); got != XML_ERROR_NONE {
		t.Errorf("resolve of a cycle = %d", got)
	}
}

// parseWithDTD parses a document whose external subset is dtd.
// It returns the status and the error of the external subset's parser.
func parseWithDTD(p *Parser, dtd string) (XMLStatus, XMLError) {
	var subErr XMLError
	p.SetParamEntityParsing(XML_PARAM_ENTITY_PARSING_ALWAYS)
	p.SetExternalEntityRefHandler(func(parser *Parser, context, base, systemID, publicID xmlString) int {
		sub := parser.ExternalEntityParserCreate(nil, nil)
		if sub.Parse([]byte(dtd), true) != XML_STATUS_OK {
			subErr = sub.GetErrorCode()
			return 0
		}
		return 1
	})
	st := p.Parse([]byte(`<!DOCTYPE d SYSTEM "x.dtd"><d/>`), true)
	return st, subErr
}

func TestParameterEntityExpandedSize(t *testing.T) {
	dtd := `<!ENTITY % inner "<!ENTITY g 'val'>">
<!ENTITY % outer "%inner;%inner;">
%outer;
`
	p := ParserCreate(nil)
	if st, subErr := parseWithDTD(p, dtd); st != XML_STATUS_OK {
		t.Fatalf("error %d, sub error %d", p.GetErrorCode(), subErr)
	}
	inner := uint64(len("<!ENTITY g 'val'>"))
	if got := p.dtd.paramEntities["inner"].expandedSize; got != inner {
		t.Errorf("expandedSize of inner = %d, want %d", got, inner)
	}
	// The references of an entity value are replaced when it is declared.
	if got, want := p.dtd.paramEntities["outer"].expandedSize, 2*inner; got != want {
		t.Errorf("expandedSize of outer = %d, want %d", got, want)
	}
}

func TestScanEntityTextOverflow(t *testing.T) {
	p := ParserCreate(nil)
	big := &entity{name: xstr("big"), textPtr: []byte("x"), textLen: 1, expandedSize: ^uint64(0) - 2}
	top := &entity{name: xstr("top"), textPtr: []byte("&big;"), textLen: 5}
	p.dtd.generalEntities["big"] = big
	p.dtd.generalEntities["top"] = top
	var size uint64
	var blocker *entity
	pos := 0
	if got := scanEntityText(p, top, &pos, &size, &blocker); got != entityScanOverflow {
		t.Errorf("scanEntityText = %d, want overflow (%d)", got, entityScanOverflow)
	}
	// A counter at its maximum overflows on the next character.
	size = ^uint64(0)
	pos = 0
	plain := &entity{name: xstr("plain"), textPtr: []byte("ab"), textLen: 2}
	if got := scanEntityText(p, plain, &pos, &size, &blocker); got != entityScanOverflow {
		t.Errorf("scanEntityText at the maximum count = %d, want overflow", got)
	}
	// resolve reports the breach.
	p.dtd.generalEntities["top"].expandedSize = 0
	if got := resolveEntityClosureExpandedSize(p, p.dtd.generalEntities, top); got != XML_ERROR_AMPLIFICATION_LIMIT_BREACH {
		t.Errorf("resolveEntityClosureExpandedSize = %d, want %d", got, XML_ERROR_AMPLIFICATION_LIMIT_BREACH)
	}
}

func TestScanEntityTextBlocked(t *testing.T) {
	p := ParserCreate(nil)
	inner := &entity{name: xstr("in"), textPtr: []byte("abcd"), textLen: 4}
	top := &entity{name: xstr("top"), textPtr: []byte("xy&in;z"), textLen: 7}
	p.dtd.generalEntities["in"] = inner
	p.dtd.generalEntities["top"] = top
	var size uint64
	var blocker *entity
	pos := 0
	if got := scanEntityText(p, top, &pos, &size, &blocker); got != entityScanBlocked || blocker != inner || pos != 2 || size != 2 {
		t.Fatalf("scan = %d, blocker %v, pos %d, size %d; want blocked at inner, 2, 2", got, blocker, pos, size)
	}
	inner.expandedSize = 4
	if got := scanEntityText(p, top, &pos, &size, &blocker); got != entityScanComplete || pos != 7 || size != 2+4+4+1 {
		t.Fatalf("resumed scan = %d, pos %d, size %d; want complete, 7, 11", got, pos, size)
	}
}

func TestIsPredefinedEntityName(t *testing.T) {
	for name, want := range map[string]int{
		"lt": '<', "gt": '>', "amp": '&', "apos": '\'', "quot": '"',
		"": 0, "l": 0, "ls": 0, "gT": 0, "am": 0, "ampp": 0, "apoS": 0, "quo": 0, "quotx": 0, "aposs": 0, "x": 0,
	} {
		if got := isPredefinedEntityName([]byte(name)); got != want {
			t.Errorf("isPredefinedEntityName(%q) = %d, want %d", name, got, want)
		}
	}
}

func TestIsCDataCommentOrPIStart(t *testing.T) {
	cases := []struct {
		text string
		max  int
		tok  int
		n    int
	}{
		{"<?x", 3, XML_TOK_PI, 2},
		{"<![CDATA[x", 10, XML_TOK_CDATA_SECT_OPEN, 9},
		{"<![CDATA[x", 8, XML_TOK_INVALID, 0},
		{"<!--x", 5, XML_TOK_COMMENT, 4},
		{"<!-", 3, XML_TOK_INVALID, 0},
		{"<!DOCTYPE", 9, XML_TOK_INVALID, 0},
		{"<a", 2, XML_TOK_INVALID, 0},
		{"<", 1, XML_TOK_INVALID, 0},
		{"x?", 2, XML_TOK_INVALID, 0},
		{"<?", 1, XML_TOK_INVALID, 0},
	}
	for _, c := range cases {
		tok, n := isCDataCommentOrPIStart([]byte(c.text), c.max)
		if tok != c.tok || n != c.n {
			t.Errorf("isCDataCommentOrPIStart(%q, %d) = %d, %d; want %d, %d", c.text, c.max, tok, n, c.tok, c.n)
		}
	}
}

func TestXcsnstr(t *testing.T) {
	cases := []struct {
		haystack, needle string
		max, want        int
	}{
		{"abc-->def", "-->", 9, 3},
		{"abc-->def", "-->", 6, 3},
		{"abc-->def", "-->", 5, -1}, // the needle does not fit in maxLen
		{"abc", "", 3, 0},
		{"abc", "abcd", 3, -1},
		{"ab\x00c-->", "-->", 8, -1}, // stops at NUL like a C string
		{"-->", "-->", 3, 0},
	}
	for _, c := range cases {
		if got := xcsnstr([]byte(c.haystack), []byte(c.needle), c.max); got != c.want {
			t.Errorf("xcsnstr(%q, %q, %d) = %d, want %d", c.haystack, c.needle, c.max, got, c.want)
		}
	}
}

func TestAccountingAmplificationWithExtra(t *testing.T) {
	p := ParserCreate(nil)
	root := p.root()
	root.accounting.countBytesDirect = 100
	root.accounting.countBytesIndirect = 50
	root.accounting.activationThresholdBytes = 0
	root.accounting.maximumAmplificationFactor = 2
	if got := accountingGetCurrentAmplification(root, 0); got != 1.5 {
		t.Errorf("amplification = %v, want 1.5", got)
	}
	if got := accountingGetCurrentAmplification(root, 150); got != 3 {
		t.Errorf("amplification with 150 extra bytes = %v, want 3", got)
	}
	if !accountingCurrentAmplificationTolerated(root, 50) || accountingCurrentAmplificationTolerated(root, 51) {
		t.Error("tolerance does not switch at an amplification of exactly 2")
	}
	// An extra count at the maximum must not wrap the total around.
	if accountingCurrentAmplificationTolerated(root, ^uint64(0)) {
		t.Error("an extra count of the maximum is tolerated")
	}
	// Without direct bytes the amplification is measured against the
	// shortest include.
	root.accounting.countBytesDirect = 0
	root.accounting.countBytesIndirect = 0
	if got, want := accountingGetCurrentAmplification(root, 22), float32(2); got != want {
		t.Errorf("amplification without direct bytes = %v, want %v", got, want)
	}
}

// Below the activation threshold any amplification is tolerated, and at or
// above it the factor decides: accountingDiffTolerated and
// accountingCurrentAmplificationTolerated both skip the factor below it.
func TestAccountingToleratedBelowThreshold(t *testing.T) {
	p := ParserCreate(nil)
	root := p.root()
	root.accounting.maximumAmplificationFactor = 2
	root.accounting.activationThresholdBytes = 1000
	root.accounting.setLookAt()
	root.accounting.countBytesDirect = 10
	root.accounting.countBytesIndirect = 0
	// 10 direct + 500 indirect is an amplification of 51, below the threshold.
	if !accountingDiffTolerated(p, XML_TOK_DATA_CHARS, 500, XML_ACCOUNT_ENTITY_EXPANSION) {
		t.Error("amplification below the activation threshold is not tolerated")
	}
	if !accountingCurrentAmplificationTolerated(root, 400) {
		t.Error("extra bytes below the activation threshold are not tolerated")
	}
	// 10 + 500 + 600 = 1110 reaches the threshold at an amplification of 111.
	if accountingDiffTolerated(p, XML_TOK_DATA_CHARS, 600, XML_ACCOUNT_ENTITY_EXPANSION) {
		t.Error("amplification above the activation threshold is tolerated")
	}
	// Exactly the threshold counts as reached.
	root.accounting.countBytesIndirect = 989
	if accountingDiffTolerated(p, XML_TOK_DATA_CHARS, 1, XML_ACCOUNT_ENTITY_EXPANSION) {
		t.Error("an output of exactly the activation threshold is not checked")
	}
}

func TestProperties(t *testing.T) {
	p := ParserCreate(nil)
	if v, e := p.GetPropertyBool(XML_PROP_REPARSE_DEFERRAL_ENABLED); !v || e != XML_PROP_ERROR_NONE {
		t.Errorf("reparse deferral default = %v, %d", v, e)
	}
	if e := p.SetPropertyBool(XML_PROP_REPARSE_DEFERRAL_ENABLED, false); e != XML_PROP_ERROR_NONE {
		t.Errorf("SetPropertyBool = %d", e)
	}
	if v, _ := p.GetPropertyBool(XML_PROP_REPARSE_DEFERRAL_ENABLED); v {
		t.Error("reparse deferral still enabled")
	}
	if v, e := p.GetPropertyDouble(XML_PROP_BILLION_LAUGHS_MAXIMUM_AMPLIFICATION); v != 100 || e != XML_PROP_ERROR_NONE {
		t.Errorf("billion laughs factor default = %v, %d", v, e)
	}
	if v, e := p.GetPropertyDouble(XML_PROP_ALLOC_TRACKER_MAXIMUM_AMPLIFICATION); v != 100 || e != XML_PROP_ERROR_NONE {
		t.Errorf("alloc tracker factor default = %v, %d", v, e)
	}
	if v, e := p.GetPropertyUInt64(XML_PROP_BILLION_LAUGHS_ACTIVATION_THRESHOLD); v != 8388608 || e != XML_PROP_ERROR_NONE {
		t.Errorf("billion laughs threshold default = %v, %d", v, e)
	}
	if v, e := p.GetPropertyUInt64(XML_PROP_ALLOC_TRACKER_ACTIVATION_THRESHOLD); v != 67108864 || e != XML_PROP_ERROR_NONE {
		t.Errorf("alloc tracker threshold default = %v, %d", v, e)
	}
	if e := p.SetPropertyDouble(XML_PROP_BILLION_LAUGHS_MAXIMUM_AMPLIFICATION, 7.5); e != XML_PROP_ERROR_NONE {
		t.Errorf("SetPropertyDouble = %d", e)
	}
	if v, _ := p.GetPropertyDouble(XML_PROP_BILLION_LAUGHS_MAXIMUM_AMPLIFICATION); v != 7.5 {
		t.Errorf("billion laughs factor = %v", v)
	}
	if e := p.SetPropertyUInt64(XML_PROP_ALLOC_TRACKER_ACTIVATION_THRESHOLD, 1234); e != XML_PROP_ERROR_NONE {
		t.Errorf("SetPropertyUInt64 = %d", e)
	}
	if v, _ := p.GetPropertyUInt64(XML_PROP_ALLOC_TRACKER_ACTIVATION_THRESHOLD); v != 1234 {
		t.Errorf("alloc tracker threshold = %v", v)
	}
	// Invalid values and types.
	for _, v := range []float64{0.5, 0, -1} {
		if e := p.SetPropertyDouble(XML_PROP_ALLOC_TRACKER_MAXIMUM_AMPLIFICATION, v); e != XML_PROP_ERROR_INVALID_VALUE {
			t.Errorf("SetPropertyDouble(%v) = %d, want invalid value", v, e)
		}
	}
	nan := 0.0
	nan = nan / nan
	if e := p.SetPropertyDouble(XML_PROP_BILLION_LAUGHS_MAXIMUM_AMPLIFICATION, nan); e != XML_PROP_ERROR_INVALID_VALUE {
		t.Errorf("SetPropertyDouble(NaN) = %d, want invalid value", e)
	}
	if e := p.SetPropertyBool(XML_PROP_BILLION_LAUGHS_MAXIMUM_AMPLIFICATION, true); e != XML_PROP_ERROR_INVALID_TYPE {
		t.Errorf("SetPropertyBool on a double property = %d", e)
	}
	if e := p.SetPropertyUInt64(XML_PROP_REPARSE_DEFERRAL_ENABLED, 1); e != XML_PROP_ERROR_INVALID_TYPE {
		t.Errorf("SetPropertyUInt64 on a bool property = %d", e)
	}
	if e := p.SetPropertyDouble(XML_PROP_ALLOC_TRACKER_ACTIVATION_THRESHOLD, 1); e != XML_PROP_ERROR_INVALID_TYPE {
		t.Errorf("SetPropertyDouble on a uint64 property = %d", e)
	}
	if _, e := p.GetPropertyBool(XML_PROP_ALLOC_TRACKER_ACTIVATION_THRESHOLD); e != XML_PROP_ERROR_INVALID_TYPE {
		t.Errorf("GetPropertyBool on a uint64 property = %d", e)
	}
	if _, e := p.GetPropertyDouble(XML_PROP_BILLION_LAUGHS_ACTIVATION_THRESHOLD); e != XML_PROP_ERROR_INVALID_TYPE {
		t.Errorf("GetPropertyDouble on a uint64 property = %d", e)
	}
	if _, e := p.GetPropertyUInt64(XML_PROP_ALLOC_TRACKER_MAXIMUM_AMPLIFICATION); e != XML_PROP_ERROR_INVALID_TYPE {
		t.Errorf("GetPropertyUInt64 on a double property = %d", e)
	}
	for _, key := range []XMLParserProperty{0, 6, 99} {
		if e := p.SetPropertyBool(key, true); e != XML_PROP_ERROR_INVALID_KEY {
			t.Errorf("SetPropertyBool(%d) = %d, want invalid key", key, e)
		}
		if _, e := p.GetPropertyDouble(key); e != XML_PROP_ERROR_INVALID_KEY {
			t.Errorf("GetPropertyDouble(%d) = %d, want invalid key", key, e)
		}
	}
	// A nil parser and a subparser.
	var none *Parser
	if e := none.SetPropertyBool(XML_PROP_REPARSE_DEFERRAL_ENABLED, true); e != XML_PROP_ERROR_PARSER_NULL {
		t.Errorf("nil parser: %d", e)
	}
	if _, e := none.GetPropertyUInt64(XML_PROP_BILLION_LAUGHS_ACTIVATION_THRESHOLD); e != XML_PROP_ERROR_PARSER_NULL {
		t.Errorf("nil parser: %d", e)
	}
	// With the low threshold set above, the memory of the subparser alone is
	// over the limit.
	if sub := p.ExternalEntityParserCreate(nil, nil); sub != nil {
		t.Errorf("ExternalEntityParserCreate over the limit of memory = %v, want nil", sub)
	}
	if e := p.SetPropertyUInt64(XML_PROP_ALLOC_TRACKER_ACTIVATION_THRESHOLD, 1<<26); e != XML_PROP_ERROR_NONE {
		t.Errorf("SetPropertyUInt64 = %d", e)
	}
	sub := p.ExternalEntityParserCreate(nil, nil)
	if e := sub.SetPropertyUInt64(XML_PROP_BILLION_LAUGHS_ACTIVATION_THRESHOLD, 1); e != XML_PROP_ERROR_PARSER_NOT_ROOT {
		t.Errorf("subparser: %d, want not root", e)
	}
	if e := sub.SetPropertyDouble(XML_PROP_ALLOC_TRACKER_MAXIMUM_AMPLIFICATION, 5); e != XML_PROP_ERROR_PARSER_NOT_ROOT {
		t.Errorf("subparser: %d, want not root", e)
	}
	// The property setters and the old setters share their state.
	if !p.SetBillionLaughsAttackProtectionActivationThreshold(99) {
		t.Error("old setter failed")
	}
	if v, _ := p.GetPropertyUInt64(XML_PROP_BILLION_LAUGHS_ACTIVATION_THRESHOLD); v != 99 {
		t.Errorf("threshold after the old setter = %d", v)
	}
	if p.SetAllocTrackerMaximumAmplification(0.5) || sub.SetAllocTrackerMaximumAmplification(2) {
		t.Error("old setter accepted an invalid value or a subparser")
	}
}
