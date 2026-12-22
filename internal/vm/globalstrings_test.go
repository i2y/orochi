package vm

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestNoLiteralInterning checks that the package names its static strings
// as C does: a literal name is _Py_ID.name (C's &_Py_ID(name)), which costs
// no lookup, never internedStr or internedValue of a string literal.
func TestNoLiteralInterning(t *testing.T) {
	literal := regexp.MustCompile(`\binterned(Str|Value)\(\w+, "`)
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range files {
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(src), "\n") {
			if literal.MatchString(line) {
				t.Errorf("%s:%d: a literal name: use _Py_ID.name, _Py_STR.utf_8 or latin1[c], "+
					"then run scripts/globalstringsgen", name, i+1)
			}
		}
	}
}

// TestStaticStrings checks that each static string has its string, is
// interned and immortal, and is what interning an equal string gives.
func TestStaticStrings(t *testing.T) {
	ts := newTestThreadState(t)
	for _, g := range globalStrings {
		s := *g.field
		switch {
		case s == nil:
			t.Fatalf("%q: no string", g.s)
		case PyUnicode_AsUTF8(s) != g.s:
			t.Fatalf("%q: the string is %q", g.s, PyUnicode_AsUTF8(s))
		case s.interned != SSTATE_INTERNED_IMMORTAL_STATIC:
			t.Fatalf("%q: interned state %d", g.s, s.interned)
		case PyUnicode_InternFromString(ts, g.s) != s:
			t.Fatalf("%q: interning gives another string", g.s)
		}
	}
}
