package vm

import (
	"strings"
	"testing"
)

// checkSmallStack is checkChildProgram with a stack of at most 64 MB: a
// recursion that nothing bounds ends the process soon.
func checkSmallStack(t *testing.T, src, want string) {
	t.Helper()
	stdout, stderr := runOrochiInChild(t, 64<<20, src)
	if stdout != want {
		t.Errorf("stdout differs:\n%s\nsource:\n%s", lineDiff(stdout, want), src)
	}
	if stderr != "" {
		t.Errorf("stderr: %.2000s", stderr)
	}
}

// TestGetterIsType has a type as the getter of a special method that the call
// of the type looks up again. Nothing counts the call of such a type.
func TestGetterIsType(t *testing.T) {
	checkSmallStack(t, `
def show(f, a):
    try: print(f(a))
    except RecursionError as e: print(str(e))
for name, getter, f in [('__iter__', list, iter), ('__iter__', tuple, list), ('__iter__', set, iter),
        ('__iter__', dict, iter), ('__iter__', enumerate, iter), ('__int__', int, int), ('__float__', float, float),
        ('__len__', bool, len), ('__bool__', bool, bool), ('__bytes__', bytes, bytes), ('__reversed__', reversed, reversed),
        ('__buffer__', memoryview, memoryview)]:
    show(f, type('A', (), {name: property(getter)})())
class Zip:
    __get__ = zip
Zip.__iter__ = Zip()
show(iter, Zip())
class B:
    x = property(list)
    def __iter__(self): return iter([1, 2])
print(B().x)
`, strings.Repeat("maximum recursion depth exceeded while calling a Python object\n", 13)+"[1, 2]\n")
}

// TestOrigClassIsAlias calls a GenericAlias that sets __orig_class__ by a call
// of itself.
func TestOrigClassIsAlias(t *testing.T) {
	checkSmallStack(t, `
from types import GenericAlias
class A:
    def __init__(self, *args): pass
class L(A, list): pass
for t in A, L:
    t.__setattr__ = staticmethod(GenericAlias(t, int))
    try: print(GenericAlias(t, int)())
    except RecursionError as e: print(e)
    del t.__setattr__
    print(type(GenericAlias(t, int)()).__name__)
`, `maximum recursion depth exceeded
A
maximum recursion depth exceeded
L
`)
}
