package pyunicode

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

const nameCheckScript = `
import unicodedata
old = unicodedata.ucd_3_2_0
def lookup(db, name):
    try: return ','.join('%X' % ord(c) for c in db.lookup(name))
    except (KeyError, ValueError): return '-'
def capi(name):
    try:
        s = ('\\N{' + name + '}').encode('ascii').decode('unicode_escape')
        return ','.join('%X' % ord(c) for c in s)
    except (UnicodeDecodeError, ValueError): return '-'
with open('.cache/pyunicode-name-candidates.txt', 'r', encoding='ascii') as f, open('.cache/pyunicode-name-results.txt', 'w', encoding='ascii') as out:
    for line in f:
        name = line.rstrip('\n')
        out.write(lookup(unicodedata, name) + '\t' + lookup(old, name) + '\t' + capi(name) + '\n')
`

var invalidLookupNames = []string{
	"",
	"UNKNOWN CHARACTER NAME",
	"LATIN  CAPITAL LETTER A",
	" LATIN CAPITAL LETTER A",
	"LATIN CAPITAL LETTER A ",
	"HANGUL SYLLABLE",
	"HANGUL SYLLABLE X",
	"CJK UNIFIED IDEOGRAPH-",
	"CJK UNIFIED IDEOGRAPH-0",
	"CJK UNIFIED IDEOGRAPH-110000",
	"CJK UNIFIED IDEOGRAPH-2A6E0",
	"TANGUT IDEOGRAPH-187F8",
	"KEYCAP NUMBER SIGNX",
}

var nameResultsOnce sync.Once
var nameResultsErr error

func enumerateNameCandidates(t testing.TB) []string {
	t.Helper()
	seen := make(map[string]bool)
	var names []string
	add := func(name string) {
		if !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}

	buf := make([]byte, NAME_MAXLEN+1)
	aliases, sequences := 0, 0
	for pos := 0; pos < dawg_pos_to_codepoint_len; pos++ {
		clear(buf)
		if !_inverse_dawg_lookup(buf, pos) {
			t.Fatalf("inverse DAWG lookup failed at position %d", pos)
		}
		add(cString(buf))
		cp := rune(packedU32(dawg_pos_to_codepoint, pos*4))
		if IS_ALIAS(cp) {
			aliases++
		}
		if IS_NAMED_SEQ(cp) {
			sequences++
		}
	}
	if aliases != int(aliases_end-aliases_start) {
		t.Fatalf("DAWG has %d aliases, table range has %d", aliases, aliases_end-aliases_start)
	}
	if sequences != len(named_sequences) {
		t.Fatalf("DAWG has %d named sequences, table has %d", sequences, len(named_sequences))
	}

	for _, dr := range derived_name_ranges {
		for cp := dr.First; cp <= dr.Last; cp++ {
			if dr.PrefixID == 2 {
				// _getcode accepts Tangut names in CPython 3.14, while _getucname
				// only generates them in 3.15. Enumerate the accepted lookup names.
				add(fmt.Sprintf("%s%04X", derived_name_prefixes[dr.PrefixID], cp))
				continue
			}
			clear(buf)
			if !_getucname(nil, cp, buf, false) {
				t.Fatalf("no generated name for U+%04X", cp)
			}
			add(cString(buf))
		}
	}
	names = append(names, invalidLookupNames...)
	return names
}

func ensureNameResults(t testing.TB, names []string) {
	t.Helper()
	nameResultsOnce.Do(func() {
		var b strings.Builder
		for _, name := range names {
			if strings.ContainsAny(name, "\r\n\t") || len(name) > NAME_MAXLEN {
				nameResultsErr = fmt.Errorf("bad candidate name %q", name)
				return
			}
			b.WriteString(name)
			b.WriteByte('\n')
		}
		if err := os.WriteFile(cachePath("pyunicode-name-candidates.txt"), []byte(b.String()), 0o644); err != nil {
			nameResultsErr = err
			return
		}
		cmd := cpytest.Command315(t, "-c", nameCheckScript)
		cmd.Dir = "../.."
		out, err := cmd.CombinedOutput()
		if err != nil {
			nameResultsErr = fmt.Errorf("CPython name lookup generation: %v\n%s", err, out)
		}
	})
	if nameResultsErr != nil {
		t.Fatal(nameResultsErr)
	}
}

func parseLookupResult(s string) ([]rune, bool) {
	if s == "-" {
		return nil, false
	}
	parts := strings.Split(s, ",")
	out := make([]rune, len(parts))
	for i, p := range parts {
		x, err := strconv.ParseUint(p, 16, 32)
		if err != nil {
			panic("bad fixture code point")
		}
		out[i] = rune(x)
	}
	return out, true
}

func TestLookupNamesCPython(t *testing.T) {
	names := enumerateNameCandidates(t)
	ensureNameResults(t, names)
	f, err := os.Open(cachePath("pyunicode-name-results.txt"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 1024), 1024)
	mismatch := 0
	checkedLower := 0
	for i, name := range names {
		if !scanner.Scan() {
			t.Fatalf("only %d expected rows for %d names", i, len(names))
		}
		fields := strings.Split(scanner.Text(), "\t")
		if len(fields) != 3 {
			t.Fatalf("bad expected row %d: %q", i, scanner.Text())
		}
		wantCurrent, okCurrent := parseLookupResult(fields[0])
		wantOld, okOld := parseLookupResult(fields[1])
		wantCAPI, okCAPI := parseLookupResult(fields[2])

		gotCurrent, gotOK := unicodedata_UCD_lookup_impl(nil, name)
		if gotOK != okCurrent || (gotOK && !slicesEqual(gotCurrent, wantCurrent)) {
			mismatch++
			if mismatch < 30 {
				t.Errorf("lookup(%q): got %U,%v want %U,%v", name, gotCurrent, gotOK, wantCurrent, okCurrent)
			}
		}
		gotOld, gotOldOK := unicodedata_UCD_lookup_impl(UCD_3_2_0, name)
		if gotOldOK != okOld || (gotOldOK && !slicesEqual(gotOld, wantOld)) {
			mismatch++
			if mismatch < 30 {
				t.Errorf("ucd_3_2_0.lookup(%q): got %U,%v want %U,%v", name, gotOld, gotOldOK, wantOld, okOld)
			}
		}
		gotCAPI, gotCAPIOK := LookupName(name, false)
		wantOne := rune(0)
		if okCAPI {
			if len(wantCAPI) != 1 {
				t.Fatalf("C API fixture row for %q has %d code points", name, len(wantCAPI))
			}
			wantOne = wantCAPI[0]
		}
		if gotCAPIOK != okCAPI || (gotCAPIOK && gotCAPI != wantOne) {
			mismatch++
			if mismatch < 30 {
				t.Errorf("LookupName(%q): got U+%04X,%v want U+%04X,%v", name, gotCAPI, gotCAPIOK, wantOne, okCAPI)
			}
		}

		if i%97 == 0 && strings.ToLower(name) != name {
			lower := strings.ToLower(name)
			lowerGot, lowerOK := LookupName(lower, false)
			if lowerOK != gotCAPIOK || (lowerOK && lowerGot != gotCAPI) {
				mismatch++
				if mismatch < 30 {
					t.Errorf("LookupName lowercase %q: got U+%04X,%v; uppercase result U+%04X,%v", lower, lowerGot, lowerOK, gotCAPI, gotCAPIOK)
				}
			}
			checkedLower++
		}
	}
	if scanner.Scan() {
		t.Fatal("more expected rows than names")
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if mismatch != 0 {
		t.Fatalf("%d name lookup mismatches", mismatch)
	}
	if got, ok := LookupName("UNKNOWN CHARACTER NAME", false); ok {
		t.Fatalf("unknown name lookup succeeded as U+%04X", got)
	}
	t.Logf("compared %d names (including aliases, named sequences, derived names and invalid candidates), %d lowercase variants", len(names), checkedLower)
}

func slicesEqual(a, b []rune) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
