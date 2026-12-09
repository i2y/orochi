package pyunicode

import (
	"testing"

	"github.com/i2y/orochi/internal/gutf8"
)

func TestExportedWrappers(t *testing.T) {
	got, err := NormalizeString("NFC", "e\u0301")
	if err != nil || got != "é" {
		t.Fatalf("NormalizeString NFC: got %q, %v", got, err)
	}
	got, err = NormalizeString("NFKD", "ﬀ")
	if err != nil || got != "ff" {
		t.Fatalf("NormalizeString NFKD: got %q, %v", got, err)
	}
	if _, err = NormalizeString("bad", ""); err == nil || err.Error() != "invalid normalization form" {
		t.Fatalf("NormalizeString invalid form error: %v", err)
	}
	if _, err = NormalizeString("NFC", "\xff"); err == nil {
		t.Fatal("NormalizeString accepted malformed generalized UTF-8")
	}

	// A lone surrogate is a Python code point and survives normalization as a
	// three-byte generalized-UTF-8 sequence.
	in := string(gutf8.AppendRune(nil, 0xD800)) + "e\u0301"
	want := string(gutf8.AppendRune(nil, 0xD800)) + "é"
	if got, err = NormalizeString("NFC", in); err != nil || got != want {
		t.Fatalf("NormalizeString surrogate: got %q, %v; want %q", got, err, want)
	}

	if r, ok := LookupName("latin capital letter a", false); !ok || r != 'A' {
		t.Fatalf("LookupName case-insensitive lookup: U+%04X, %v", r, ok)
	}
	if r, ok := LookupName("NULL", false); !ok || r != 0 {
		t.Fatalf("LookupName alias: U+%04X, %v", r, ok)
	}
	if r, ok := LookupName("KEYCAP NUMBER SIGN", false); ok {
		t.Fatalf("LookupName accepted named sequence as U+%04X", r)
	}
	if r, ok := LookupName("KEYCAP NUMBER SIGN", true); !ok || !IS_NAMED_SEQ(r) {
		t.Fatalf("LookupName named sequence pseudo-codepoint: U+%04X, %v", r, ok)
	}
	if name, ok := Name('A'); !ok || name != "LATIN CAPITAL LETTER A" {
		t.Fatalf("Name('A'): %q, %v", name, ok)
	}
	if name, ok := Name(0x0378); ok || name != "" {
		t.Fatalf("Name(unassigned): %q, %v", name, ok)
	}

	buf := make([]byte, NAME_MAXLEN+1)
	if !capi_getucname(aliases_start, buf, true) || cString(buf) != "NULL" {
		t.Fatalf("capi_getucname alias pseudo-codepoint: %q", cString(buf))
	}
	if capi_getucname(aliases_start, buf, false) {
		t.Fatal("capi_getucname returned an alias with aliases disabled")
	}
	if !capi_getucname(named_sequences_start, buf, true) || cString(buf) != "KEYCAP NUMBER SIGN" {
		t.Fatalf("capi_getucname named-sequence pseudo-codepoint: %q", cString(buf))
	}
	if capi_getucname(named_sequences_start, buf, false) {
		t.Fatal("capi_getucname returned a named sequence with sequences disabled")
	}
}
