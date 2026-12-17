package compiler

import (
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/parser"
	"github.com/i2y/orochi/internal/pyerr"
)

// TestCompileRecursionLimit checks that the passes of the compiler over a
// deep tree raise RecursionError, as CPython's ENTER_RECURSIVE does, instead
// of growing Go's stack until it ends the process. The trees come from
// left-recursive constructs, which the parser builds without recursing.
func TestCompileRecursionLimit(t *testing.T) {
	const deep = 1_000_000
	const shallow = pyerr.CompileRecursionLimit - 100
	for _, test := range []struct{ name, head, link string }{
		{"binop", "1", "+1"},
		{"attribute", "a", ".b"},
		{"call", "f", "()"},
		{"subscript", "a", "[0]"},
	} {
		t.Run(test.name, func(t *testing.T) {
			src := test.head + strings.Repeat(test.link, deep)
			mod, exc := parser.ParseString([]byte(src), "<deep>", parser.Py_eval_input, nil, nil)
			if exc != nil {
				t.Fatalf("parse: %v", exc)
			}
			_, exc = Compile(mod, "<deep>", "eval", nil, 0, nil, nil)
			if exc == nil || exc.Type != "RecursionError" || exc.Msg != "maximum recursion depth exceeded during compilation" {
				t.Fatalf("Compile of %d levels raised %v, want RecursionError", deep, exc)
			}
			src = test.head + strings.Repeat(test.link, shallow)
			mod, exc = parser.ParseString([]byte(src), "<deep>", parser.Py_eval_input, nil, nil)
			if exc != nil {
				t.Fatalf("parse: %v", exc)
			}
			if _, exc = Compile(mod, "<deep>", "eval", nil, 0, nil, nil); exc != nil {
				t.Fatalf("Compile of %d levels raised %v", shallow, exc)
			}
		})
	}
}
