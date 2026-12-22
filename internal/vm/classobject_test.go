package vm

import "testing"

// TestMethodRecursion calls types.MethodType objects that lead back to
// themselves through types whose call makes no Python frame. orochi: CPython
// has no check there and crashes; before the calls were counted, Go ended the
// process ("goroutine stack exceeds 1000000000-byte limit").
func TestMethodRecursion(t *testing.T) {
	got, gotErr, status := runOrochi(`
from types import MethodType
def show(name, f, x):
    try:
        print(name, f(x))
    except RecursionError as e:
        print(name, 'RecursionError', str(e).startswith('maximum recursion depth exceeded'))
class A: pass
x = A(); A.__index__ = MethodType(int, x); show('index', int, x)
class A: pass
x = A(); A.__iter__ = MethodType(tuple, x); show('iter', tuple, x)
class A: pass
x = A(); A.__hash__ = MethodType(frozenset, (x,)); show('hash', hash, x)
class A: pass
x = A(); A.__bool__ = MethodType(bool, x); show('bool', bool, x)
class A: pass
x = A(); A.__float__ = MethodType(float, x); show('float', float, x)
class A: pass
x = A(); A.__reversed__ = MethodType(reversed, x); show('reversed', reversed, x)
# Methods of functions that are not Python's work as before, also deep ones.
m = MethodType(max, 3)
print(m(5), m(1, 2), MethodType(int, '12')(base=3))
m = max
for i in range(1000): m = MethodType(m, i)
print(m(-1))
`)
	want := `index RecursionError True
iter RecursionError True
hash RecursionError True
bool RecursionError True
float RecursionError True
reversed RecursionError True
5 3 5
999
`
	if got != want || gotErr != "" || status != 0 {
		t.Errorf("exit status %d, stderr:\n%s\ngot:\n%s\nwant:\n%s", status, gotErr, got, want)
	}
}
