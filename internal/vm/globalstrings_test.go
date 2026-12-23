package vm

import (
	"go/ast"
	"go/parser"
	"go/token"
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

// TestNoGlobalStrings checks that no variable of the package is made with
// unicodeFromString: interpreters that run at the same time share it, and the
// first use of a str writes its hash. The hashes of the static strings are
// there from the start.
func TestNoGlobalStrings(t *testing.T) {
	fset := token.NewFileSet()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range file.Decls {
			if _, ok := d.(*ast.GenDecl); !ok {
				continue
			}
			ast.Inspect(d, func(n ast.Node) bool {
				if call, ok := n.(*ast.CallExpr); ok {
					if f, ok := call.Fun.(*ast.Ident); ok && f.Name == "unicodeFromString" {
						t.Errorf("%s: a str in a global variable: use _Py_ID.name, then run scripts/globalstringsgen", fset.Position(call.Pos()))
					}
				}
				_, isFunc := n.(*ast.FuncLit)
				return !isFunc
			})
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
