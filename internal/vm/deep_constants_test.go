package vm

import "testing"

// TestDeepConstants gives the compiler and code objects a constant of 20,000
// nested tuples. orochi: C recurses into these without a check; Go ended the
// process with a few million ("goroutine stack exceeds 1000000000-byte
// limit").
func TestDeepConstants(t *testing.T) {
	got, gotErr, status := runOrochi(`
import ast
def fn(): pass
def nest(n):
    x = 1
    for _ in range(n): x = (x,)
    return x
def replace(x): return fn.__code__.replace(co_consts=(x,))
def equal(x): return replace(slice(x)) == replace(slice(x))
def constant(x): return eval(compile(ast.Expression(ast.Constant(x, lineno=1, col_offset=0)), 'f', 'eval'))
print(replace(nest(100)).co_consts == (nest(100),), equal(nest(100)), constant(nest(100)) == nest(100))
for f in replace, equal, constant:
    try:
        f(nest(20000))
        print(f.__name__, 'ok')
    except RecursionError as e:
        print(f.__name__, e)
`)
	want := `True True True
replace maximum recursion depth exceeded during compilation
equal maximum recursion depth exceeded during compilation
constant maximum recursion depth exceeded during compilation
`
	if got != want || gotErr != "" || status != 0 {
		t.Errorf("exit status %d, stderr:\n%s\ngot:\n%s\nwant:\n%s", status, gotErr, got, want)
	}
}
