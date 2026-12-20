package compiler

import (
	"fmt"
	"slices"
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/pyerr"
)

// oracleCompareDiagnostics compiles src with orochi and with CPython and
// fails the test unless both issue the same warnings, in the same order,
// and either both raise the same exception at the same place or both
// compile src to code without differences that diffOracle reports.
func oracleCompareDiagnostics(t *testing.T, src string) {
	t.Helper()
	or, mod := oracleOne(t, src, "exec")
	if mod == nil {
		t.Fatalf("CPython does not parse: %+v", or.Error)
	}
	var got []string
	warn := func(category, msg, filename string, lineno int, module any) *pyerr.Exception {
		got = append(got, fmt.Sprintf("%s:%d: %s: %s", filename, lineno, category, msg))
		return nil
	}
	co, ex := Compile(mod, "<test>", "exec", nil, 0, []byte(src), warn)
	var want []string
	for _, w := range or.Warnings {
		want = append(want, fmt.Sprintf("%s:%d: %s: %s", w.Filename, w.Lineno, w.Category, w.Message))
	}
	if !slices.Equal(got, want) {
		t.Errorf("warnings:\n got  %q\n want %q", got, want)
	}
	switch {
	case or.Error != nil && ex != nil:
		e := or.Error
		gotErr := fmt.Sprintf("%s: %s (%d:%d-%d:%d)", ex.Type, ex.Msg, ex.Lineno, ex.Offset, ex.EndLineno, ex.EndOffset)
		wantErr := fmt.Sprintf("%s: %s (%d:%d-%d:%d)", e.Type, e.Msg, e.Lineno, e.Offset, e.EndLineno, e.EndOffset)
		if gotErr != wantErr {
			t.Errorf("error:\n got  %s\n want %s", gotErr, wantErr)
		}
	case or.Error != nil:
		t.Errorf("compiles; CPython raises %+v", *or.Error)
	case ex != nil:
		t.Errorf("raises %s: %s (%d:%d); CPython compiles", ex.Type, ex.Msg, ex.Lineno, ex.Offset)
	default:
		if err := bytecode.Validate(co); err != nil {
			t.Fatal(err)
		}
		diffs := diffOracle("<module>", or.Codes[0], orochiOracleCode(co))
		for _, d := range diffs {
			t.Log(d)
		}
		if len(diffs) != 0 {
			t.Errorf("%d oracle differences", len(diffs))
		}
	}
}

// TestPatternOracle compares the code of match statements (codegen_match
// and codegen_pattern_*) with CPython's, and the SyntaxErrors of patterns,
// with their messages and locations.
func TestPatternOracle(t *testing.T) {
	cases := map[string]string{
		"value":     "match x:\n    case 1:\n        pass\n    case -1.5 | 2 - 3j | a.b:\n        pass\n",
		"singleton": "match x:\n    case None:\n        y = 1\n    case True | False:\n        y = 2\n",
		"sequence": "match x:\n    case []:\n        pass\n    case [a]:\n        pass\n    case [a, *b, c]:\n" +
			"        pass\n    case (*_, a, _):\n        pass\n    case [_, *_]:\n        pass\n",
		"mapping": "match x:\n    case {}:\n        pass\n    case {'a': 1, b.c: d}:\n        pass\n" +
			"    case {'k': v, **rest}:\n        pass\n    case {**rest}:\n        pass\n",
		"class": "match x:\n    case C():\n        pass\n    case C(a, _, b=c, d=_):\n        pass\n" +
			"    case m.D(e, f=[g]):\n        pass\n",
		"as": "match x:\n    case [a] as b:\n        pass\n    case (1 | 2) as n:\n        pass\n",
		"or": "match x:\n    case (a, b) | (b, a) | {'a': a, 'b': b}:\n        pass\n" +
			"    case [(1, c) | (c, 1)] | C(c):\n        pass\n",
		"guard": "def f(x):\n    match x:\n        case [a] if a > 1:\n            return a\n" +
			"        case _ if x:\n            return 0\n",
		"default":      "match x:\n    case 1:\n        y = 1\n    case _:\n        y = 2\n",
		"lone-default": "match x:\n    case _:\n        y = 2\n",
		"multiline": "match (\n    x\n):\n    case [\n        a,\n        b\n    ] | (\n        b,\n        a\n    ):\n" +
			"        pass\n    case {\n        'k':\n            v\n    }:\n        pass\n",
		"scopes": "class C:\n    match x:\n        case [a]:\n            pass\n" +
			"def f():\n    global g\n    match x:\n        case [g, h]:\n            def i():\n                return h\n",
		"nested-match": "for x in y:\n    match x:\n        case 1:\n            continue\n        case [z]:\n" +
			"            match z:\n                case 2:\n                    break\n",
		"dup-key-bool":   "match x:\n    case {True: a, 1: b}:\n        pass\n",
		"dup-key-zero":   "match x:\n    case {0: a, -0.0 - 0j: b}:\n        pass\n",
		"dup-key-str":    "match x:\n    case {'a': a, b'a': b, 'a': c}:\n        pass\n",
		"key-kind":       "match x:\n    case {f'k': a}:\n        pass\n",
		"two-stars":      "match x:\n    case [*a, *b]:\n        pass\n",
		"fstring":        "match x:\n    case f'a':\n        pass\n",
		"tstring":        "match x:\n    case t'a{b}':\n        pass\n",
		"irrefutable":    "match x:\n    case a | b:\n        pass\n",
		"wildcard-first": "match x:\n    case _:\n        pass\n    case 1:\n        pass\n",
		"capture-first":  "match x:\n    case y:\n        pass\n    case 1:\n        pass\n",
		"dup-capture":    "match x:\n    case [a, *_, a]:\n        pass\n",
		"dup-rest":       "match x:\n    case {'k': a, **a}:\n        pass\n",
		"dup-or":         "match x:\n    case [(a, 1) | (1, a), a]:\n        pass\n",
		"dup-attr":       "match x:\n    case C(x=1, y=2, x=3):\n        pass\n",
		"alt-names":      "match x:\n    case (a, b) | (b, c):\n        pass\n",
		"alt-count":      "match x:\n    case (a, b) | (a,):\n        pass\n",
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) { oracleCompareDiagnostics(t, src) })
	}
}
