package vm

import (
	"strings"
	"testing"
)

// Behavior that changed in Python/ and Parser/ between CPython 3.14 and 3.15.

// TestExceptStarHandlerNameNotValidated checks that compile() refuses the
// name None of an except handler of a try statement, but not of try-star.
func TestExceptStarHandlerNameNotValidated(t *testing.T) {
	checkSameAsCPython(t, `
import ast
for src in ("try: pass\nexcept E as e: pass", "try: pass\nexcept* E as e: pass"):
    for name in ("None", "True", "False", "__debug__", "x"):
        tree = ast.parse(src)
        tree.body[0].handlers[0].name = name
        try:
            print(compile(tree, "f", "exec").co_names)
        except Exception as e:
            print(type(e).__name__, e)
`)
}

// TestDictCompStarredKey checks the error of a dict comprehension that an
// AST object gives a starred key.
func TestDictCompStarredKey(t *testing.T) {
	checkSameAsCPython(t, `
import ast
for src in ("{**d for d in x}", "{d: 1 for d in x}", "{1: d for d in x}"):
    for f in ("key", "value"):
        tree = ast.parse(src)
        setattr(tree.body[0].value, f, ast.Starred(ast.Name("y", ast.Load()), ast.Load()))
        ast.fix_missing_locations(tree)
        try:
            print(compile(tree, "f", "exec").co_names)
        except Exception as e:
            print(type(e).__name__, e)
`)
}

// TestASTNoneInLists checks that a None in a list of an AST object, through
// which CPython reads a NULL pointer, raises ValueError.
func TestASTNoneInLists(t *testing.T) {
	out, _, _ := runOrochi(`
import ast
for src, path in (
    ("try: pass\nexcept E: pass", "body[0].handlers"),
    ("try: pass\nexcept* E: pass", "body[0].handlers"),
    ("def f[T](): pass", "body[0].type_params"),
    ("class C[T]: pass", "body[0].type_params"),
    ("type X[T] = int", "body[0].type_params"),
    ("match x:\n case [a]: pass", "body[0].cases[0].pattern.patterns"),
    ("match x:\n case a.b | 1: pass", "body[0].cases[0].pattern.patterns"),
    ("match x:\n case {1: a}: pass", "body[0].cases[0].pattern.patterns"),
    ("match x:\n case {1: a}: pass", "body[0].cases[0].pattern.keys"),
    ("match x:\n case C(a): pass", "body[0].cases[0].pattern.patterns"),
    ("match x:\n case C(a=b): pass", "body[0].cases[0].pattern.kwd_patterns"),
):
    tree = ast.parse(src)
    eval("tree." + path)[0] = None
    try:
        compile(tree, "f", "exec")
        print("compiled", path)
    except ValueError as e:
        print(e)
`)
	want := strings.TrimLeft(`
None disallowed in except handler list
None disallowed in except handler list
None disallowed in type parameter list
None disallowed in type parameter list
None disallowed in type parameter list
None disallowed in pattern list
None disallowed in pattern list
None disallowed in pattern list
None disallowed in expression list
None disallowed in pattern list
None disallowed in pattern list
`, "\n")
	if out != want {
		t.Errorf("got:\n%s\nwant:\n%s", out, want)
	}
}
