// Translated from regex-syntax 0.8.11: src/unicode.rs.

package rustregex

import (
	"encoding/binary"
	"sort"
	"strings"
	"sync"
)

func decodeRanges(data string) []runeRange {
	b := []byte(data)
	rs := make([]runeRange, 0, len(b)/2)
	prev := rune(0)
	for len(b) > 0 {
		d, n := binary.Uvarint(b)
		l, m := binary.Uvarint(b[n:])
		b = b[n+m:]
		lo := prev + rune(d)
		prev = lo + rune(l)
		rs = append(rs, runeRange{lo, prev})
	}
	return rs
}

func findTable(tables []table, name string) (string, bool) {
	i := sort.Search(len(tables), func(i int) bool { return tables[i].name >= name })
	if i < len(tables) && tables[i].name == name {
		return tables[i].data, true
	}
	return "", false
}

func mustDecode(tables []table, name string) []runeRange {
	data, _ := findTable(tables, name)
	return decodeRanges(data)
}

// The classes of \w, \d and \s, and what Rust's char calls
// alphabetic and numeric. Their ranges are shared: nobody writes to them.
var (
	perlWord     = sync.OnceValue(func() []runeRange { return decodeRanges(perlWordTable) })
	perlDigit    = sync.OnceValue(func() []runeRange { return mustDecode(generalCategoryTables, "Decimal_Number") })
	perlSpace    = sync.OnceValue(func() []runeRange { return mustDecode(propertyBoolTables, "White_Space") })
	alphabetic   = sync.OnceValue(func() []runeRange { return mustDecode(propertyBoolTables, "Alphabetic") })
	numeric      = sync.OnceValue(func() []runeRange { return mustDecode(generalCategoryTables, "Number") })
	caseFoldings = sync.OnceValue(decodeCaseFoldings)
)

// rangesContain tells whether c is in the sorted ranges rs.
func rangesContain(rs []runeRange, c rune) bool {
	lo, hi := 0, len(rs)
	for lo < hi {
		m := int(uint(lo+hi) >> 1)
		if rs[m].hi < c {
			lo = m + 1
		} else {
			hi = m
		}
	}
	return lo < len(rs) && rs[lo].lo <= c
}

// newerAlphabetic are the characters that char::is_alphabetic has beside
// those of Unicode 16: the Rust that pydantic-core 2.50.5 was built with is
// newer than the tables of the crate. (Found by asking for the groups
// (?P<c>x) of all characters c; U+11DE0 to U+11DE9 are digits.)
var newerAlphabetic = []runeRange{
	{0x558, 0x558}, {0x58b, 0x58c}, {0x5c8, 0x5c9}, {0x88f, 0x88f}, {0xc5c, 0xc5c}, {0xcdc, 0xcdc}, {0x208f, 0x208f},
	{0x209d, 0x209f}, {0xa7ce, 0xa7cf}, {0xa7d2, 0xa7d2}, {0xa7d4, 0xa7d4}, {0xa7dd, 0xa7dd}, {0xa7e2, 0xa7e2},
	{0xa7f1, 0xa7f1}, {0xab6c, 0xab6d}, {0x107bb, 0x107bf}, {0x10940, 0x10959}, {0x10ec5, 0x10ec7}, {0x10ecb, 0x10ecd},
	{0x10ed9, 0x10eee}, {0x10ef3, 0x10ef3}, {0x10ef5, 0x10ef5}, {0x10ef7, 0x10ef8}, {0x10efa, 0x10efb}, {0x11b0a, 0x11b0a},
	{0x11b60, 0x11b67}, {0x11db0, 0x11ddb}, {0x11df0, 0x11df1}, {0x1246f, 0x1246f}, {0x12475, 0x1247f}, {0x12550, 0x12686},
	{0x16ea0, 0x16eb8}, {0x16ebb, 0x16ed3}, {0x16ff2, 0x16ff6}, {0x187f8, 0x187ff}, {0x18cd6, 0x18cda}, {0x18d09, 0x18d20},
	{0x18d80, 0x18df2}, {0x18e00, 0x19191}, {0x191a0, 0x191d2}, {0x1b123, 0x1b128}, {0x1b168, 0x1b168}, {0x1d6a6, 0x1d6a6},
	{0x1df1f, 0x1df24}, {0x1df2b, 0x1df81}, {0x1df90, 0x1df96}, {0x1dfcd, 0x1dfff}, {0x1e6c0, 0x1e6de}, {0x1e6e0, 0x1e6f5},
	{0x1e6fe, 0x1e6ff}, {0x2b73a, 0x2b73f}, {0x2b81e, 0x2b81e}, {0x2cea2, 0x2cead}, {0x323b0, 0x33479},
}

func isAlphabetic(c rune) bool {
	return rangesContain(alphabetic(), c) || rangesContain(newerAlphabetic, c)
}

func isNumeric(c rune) bool {
	return rangesContain(numeric(), c) || 0x11de0 <= c && c <= 0x11de9
}

func isWhitespace(c rune) bool {
	if c < 0x80 {
		return c == ' ' || '\t' <= c && c <= '\r'
	}
	return rangesContain(perlSpace(), c)
}

// caseFolding is a character and the others that simple case folding
// takes for the same.
type caseFolding struct {
	c  rune
	n  int
	to [3]rune
}

func decodeCaseFoldings() []caseFolding {
	b := []byte(caseFoldingTable)
	fs := make([]caseFolding, 0, 2950)
	prev := rune(0)
	for len(b) > 0 {
		d, n := binary.Uvarint(b)
		f := caseFolding{c: prev + rune(d), n: int(b[n])}
		b = b[n+1:]
		for i := range f.n {
			t, n := binary.Varint(b)
			f.to[i] = f.c + rune(t)
			b = b[n:]
		}
		prev = f.c
		fs = append(fs, f)
	}
	return fs
}

// foldingsIn returns the entries of the characters lo to hi.
func foldingsIn(lo, hi rune) []caseFolding {
	fs := caseFoldings()
	i := sort.Search(len(fs), func(i int) bool { return fs[i].c >= lo })
	j := sort.Search(len(fs), func(i int) bool { return fs[i].c > hi })
	return fs[i:max(i, j)]
}

// lookupName finds the canonical name of name in lines of name=canonical.
func lookupName(lines, name string) (string, bool) {
	if strings.ContainsAny(name, "=\n") {
		return "", false
	}
	i := strings.Index(lines, "\n"+name+"=")
	if i < 0 {
		return "", false
	}
	value := lines[i+len(name)+2:]
	return value[:strings.IndexByte(value, '\n')], true
}

func canonicalGencat(name string) (string, bool) {
	switch name {
	case "any":
		return "Any", true
	case "assigned":
		return "Assigned", true
	case "ascii":
		return "ASCII", true
	}
	return canonicalValue("General_Category", name)
}

func canonicalValue(property, value string) (string, bool) {
	values, ok := findTable(propertyValues, property)
	if !ok {
		return "", false
	}
	return lookupName(values, value)
}

func gencat(name string) ([]runeRange, bool) {
	switch name {
	case "Decimal_Number":
		return perlDigit(), true
	case "ASCII":
		return []runeRange{{0, 0x7f}}, true
	case "Any":
		return []runeRange{{0, 0x10ffff}}, true
	case "Assigned":
		cls := class{ranges: mustDecode(generalCategoryTables, "Unassigned")}
		cls.negate()
		return cls.ranges, true
	}
	return propertySet(generalCategoryTables, name)
}

func propertySet(tables []table, name string) ([]runeRange, bool) {
	data, ok := findTable(tables, name)
	if !ok {
		return nil, false
	}
	return decodeRanges(data), true
}

// The order in which the versions of Unicode were made.
var ages = []string{"V1_1", "V2_0", "V2_1", "V3_0", "V3_1", "V3_2", "V4_0", "V4_1", "V5_0", "V5_1", "V5_2",
	"V6_0", "V6_1", "V6_2", "V6_3", "V7_0", "V8_0", "V9_0", "V10_0", "V11_0", "V12_0", "V12_1", "V13_0",
	"V14_0", "V15_0", "V15_1", "V16_0"}

func ageClass(name string) ([]runeRange, bool) {
	var cls class
	for _, age := range ages {
		cls.ranges = append(cls.ranges, mustDecode(ageTables, age)...)
		if age == name {
			cls.canonicalize()
			return cls.ranges, true
		}
	}
	return nil, false
}

// unicodeClassByName is the class of \pN and \p{name}, with an error
// message or "".
func unicodeClassByName(name string) ([]runeRange, string) {
	norm := normalizeSymbolicName(name)
	// 'cf' is the general category Format and an abbreviation of the
	// property Case_Folding, 'sc' Currency_Symbol and Script, 'lc'
	// Cased_Letter and Lowercase_Mapping: they are the categories.
	if norm != "cf" && norm != "sc" && norm != "lc" {
		if canon, ok := lookupName(propertyNames, norm); ok {
			if canon == "White_Space" {
				return perlSpace(), ""
			}
			if rs, ok := propertySet(propertyBoolTables, canon); ok {
				return rs, ""
			}
			return nil, errUnicodePropertyNotFound
		}
	}
	if canon, ok := canonicalGencat(norm); ok {
		if rs, ok := gencat(canon); ok {
			return rs, ""
		}
		return nil, errUnicodePropertyValueNotFound
	}
	if canon, ok := canonicalValue("Script", norm); ok {
		if rs, ok := propertySet(scriptTables, canon); ok {
			return rs, ""
		}
		return nil, errUnicodePropertyValueNotFound
	}
	return nil, errUnicodePropertyNotFound
}

// unicodeClassByValue is the class of \p{property=value}.
func unicodeClassByValue(property, value string) ([]runeRange, string) {
	property = normalizeSymbolicName(property)
	value = normalizeSymbolicName(value)
	canon, ok := lookupName(propertyNames, property)
	if !ok {
		return nil, errUnicodePropertyNotFound
	}
	var rs []runeRange
	switch canon {
	case "General_Category":
		if value, ok = canonicalGencat(value); ok {
			rs, ok = gencat(value)
		}
	case "Script":
		if value, ok = canonicalValue(canon, value); ok {
			rs, ok = propertySet(scriptTables, value)
		}
	default:
		if value, ok = canonicalValue(canon, value); !ok {
			break
		}
		switch canon {
		case "Age":
			rs, ok = ageClass(value)
		case "Script_Extensions":
			rs, ok = propertySet(scriptExtensionTables, value)
		case "Grapheme_Cluster_Break":
			rs, ok = propertySet(graphemeClusterBreakTables, value)
		case "Sentence_Break":
			rs, ok = propertySet(sentenceBreakTables, value)
		case "Word_Break":
			rs, ok = propertySet(wordBreakTables, value)
		default:
			return nil, errUnicodePropertyNotFound
		}
	}
	if !ok {
		return nil, errUnicodePropertyValueNotFound
	}
	return rs, ""
}

// normalizeSymbolicName drops an "is" in front, spaces, underscores,
// hyphens and what is not ASCII, and makes the rest lower case.
func normalizeSymbolicName(s string) string {
	b := make([]byte, 0, len(s))
	hasIs := len(s) >= 2 && s[0]|0x20 == 'i' && s[1]|0x20 == 's'
	rest := s
	if hasIs {
		rest = s[2:]
	}
	for i := range len(rest) {
		switch c := rest[i]; {
		case c == ' ' || c == '_' || c == '-' || c >= 0x80:
		case 'A' <= c && c <= 'Z':
			b = append(b, c+'a'-'A')
		default:
			b = append(b, c)
		}
	}
	// 'isc' is the abbreviation of ISO_Comment, not the category Other.
	if hasIs && len(b) == 1 && b[0] == 'c' {
		return "isc"
	}
	return string(b)
}
