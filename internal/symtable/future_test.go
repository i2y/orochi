package symtable_test

import (
	"testing"

	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/symtable"
)

func TestFutureFromAST(t *testing.T) {
	features := []string{
		"nested_scopes", "generators", "division", "absolute_import",
		"with_statement", "print_function", "unicode_literals",
		"barry_as_FLUFL", "generator_stop", "annotations",
	}
	var cases []oracleCase
	add := func(name, src string) {
		cases = append(cases, oracleCase{Name: name, Source: src, Filename: name + ".py", Mode: "exec"})
	}
	for _, feature := range features {
		add("feature-"+feature, "from __future__ import "+feature+"\n")
	}
	add("feature-multiple", "from __future__ import annotations, barry_as_FLUFL, division\n")
	add("feature-two-lines", "from __future__ import annotations\nfrom __future__ import barry_as_FLUFL\n")
	add("feature-after-docstring", "\"\"\"doc\"\"\"\nfrom __future__ import annotations\nx: int\n")
	add("feature-after-comment", "# comment\n\nfrom __future__ import annotations\n")
	add("feature-after-code", "x=1\nfrom __future__ import annotations\n")
	add("feature-after-import", "import os\nfrom __future__ import annotations\n")
	add("feature-in-function", "def f():\n  from __future__ import annotations\n")
	add("feature-in-class", "class C:\n  from __future__ import annotations\n")
	add("feature-second-after-code", "from __future__ import annotations\nx=1\nfrom __future__ import division\n")
	add("feature-same-line-after", "from __future__ import annotations\nfrom x import y\nfrom __future__ import division\n")
	add("unknown-feature", "from __future__ import no_such_feature\n")
	add("unknown-feature-unicode", "from __future__ import é\n")
	add("braces", "from __future__ import braces\n")
	add("braces-and-known", "from __future__ import braces, annotations\n")
	add("known-and-braces", "from __future__ import annotations, braces\n")
	add("relative-future", "from .__future__ import annotations\n")
	add("future-module-alias", "from __future__ import annotations as ann\n")
	add("future-star", "from __future__ import *\n")
	add("future-with-parens", "from __future__ import (annotations, division)\n")
	add("future-semicolon", "from __future__ import annotations; x=1\n")

	var parseRejected, errors, matched, mismatches int
	runOracle(t, "symtable-future.jsonl", cases, func(i int, r *oracleReply) {
		c := cases[i]
		if r.ParseError != nil {
			parseRejected++
			return
		}
		mod, err := ast.FromJSON(r.Tree)
		if err != nil {
			t.Errorf("%s: ast.FromJSON: %v", c.Name, err)
			return
		}
		future, futureErr := symtable.PyFutureFromAST(mod.(ast.ModTy), c.Filename, []byte(c.Source))
		if futureErr != nil {
			errors++
			if diff := compareError("future", futureErr, r.Error); diff != "" {
				mismatches++
				if mismatches <= 30 {
					t.Errorf("%s:\n%s", c.Name, diff)
				}
				return
			}
			matched++
			return
		}
		// Flags are observable in compile()'s co_flags only when the module
		// compiles. When a later future import is misplaced, future.c has
		// already collected the leading features and symtable.c raises below.
		if r.Error == nil && future.FfFeatures&symtable.PyCF_MASK != r.FutureFlags {
			mismatches++
			if mismatches <= 30 {
				t.Errorf("%s: future flags got %#x, want %#x", c.Name, future.FfFeatures&symtable.PyCF_MASK, r.FutureFlags)
			}
			return
		}
		// Misplaced imports are errors of the symtable stage, not future.c.
		_, buildErr := symtable.PySymtableBuild(mod.(ast.ModTy), c.Filename, future, []byte(c.Source))
		if buildErr != nil {
			errors++
		}
		if diff := compareError("future/symtable", buildErr, r.Error); diff != "" {
			mismatches++
			if mismatches <= 30 {
				t.Errorf("%s:\n%s", c.Name, diff)
			}
			return
		}
		matched++
	})
	t.Logf("%d cases: %d matched, %d future/symtable errors, %d parser-rejected, %d mismatches",
		len(cases), matched, errors, parseRejected, mismatches)
	if mismatches != 0 {
		t.Fatalf("%d mismatches", mismatches)
	}
}

// TestFutureFeatureErrors exercises future.c errors that can never come back
// through the oracle's AST channel: CPython's parser itself validates unknown
// future features, so there is no CPython tree to load with ast.FromJSON.
func TestFutureFeatureErrors(t *testing.T) {
	cases := []struct {
		name    string
		source  string
		feature string
		col     int
		endCol  int
		wantMsg string
		wantOff int
		wantEnd int
	}{
		{"unknown", "from __future__ import no_such_feature\n", "no_such_feature", 23, 38, "future feature no_such_feature is not defined", 24, 39},
		{"unknown-unicode", "from __future__ import é\n", "é", 23, 25, "future feature é is not defined", 24, 26},
		{"braces", "from __future__ import braces\n", "braces", 23, 29, "not a chance", 24, 30},
		{"braces-second", "from __future__ import annotations, braces\n", "braces", 36, 42, "not a chance", 37, 43},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			alias := &ast.Alias{
				Loc:  ast.Loc{Lineno: 1, ColOffset: tc.col, EndLineno: 1, EndColOffset: tc.endCol},
				Name: tc.feature,
			}
			imp := &ast.ImportFrom{
				Loc:    ast.Loc{Lineno: 1, ColOffset: 0, EndLineno: 1, EndColOffset: len(tc.source) - 1},
				Module: "__future__",
				Names:  []ast.AliasTy{alias},
			}
			mod := ast.ModTy(&ast.Module{Body: []ast.StmtTy{imp}})
			ff, err := symtable.PyFutureFromAST(mod, tc.name+".py", []byte(tc.source))
			if err == nil {
				t.Fatalf("no error, flags %#x", ff.FfFeatures)
			}
			if err.Msg != tc.wantMsg || err.Lineno != 1 || err.Offset != tc.wantOff || err.EndLineno != 1 || err.EndOffset != tc.wantEnd {
				t.Fatalf("got %q line %d:%d-%d:%d, want %q line 1:%d-1:%d",
					err.Msg, err.Lineno, err.Offset, err.EndLineno, err.EndOffset, tc.wantMsg, tc.wantOff, tc.wantEnd)
			}
		})
	}
}
