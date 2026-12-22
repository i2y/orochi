package vm

import "testing"

// TestDeepChains nests objects whose operations go to the object they hold.
// orochi: CPython has no check there and crashes when its stack is full;
// before these calls were counted, Go ended the process with a chain of a
// few million ("goroutine stack exceeds 1000000000-byte limit").
func TestDeepChains(t *testing.T) {
	got, gotErr, status := runOrochi(`
import weakref
from types import GenericAlias, MappingProxyType, MethodType
def fn(*a, **k): return 1
def chain(f, x, n):
    for _ in range(n): x = f(x)
    return x
class H(dict):
    def __hash__(self): return 1
class Ref(weakref.ref): pass
keep = []
def ref(x):
    keep.append(x)
    return Ref(x)
OPS = {
    'attr': lambda x: x.__code__, 'doc': lambda x: x.__doc__, 'call': lambda x: x(),
    'callkw': lambda x: x(a=1), 'hash': hash, 'len': len, 'item': lambda x: x[1],
    'in': lambda x: 1 in x, 'iter': iter, 'or': lambda x: x | x,
}
for name, f, x, ops in [
    ('alias', lambda x: GenericAlias(x, int), fn, 'attr doc call callkw hash'),
    ('method', lambda x: MethodType(x, 1), fn, 'attr doc call callkw hash'),
    ('proxy', MappingProxyType, H({1: 2}), 'len item in iter or hash'),
    ('slice', slice, 1, 'hash'),
    ('tuple', lambda x: (x,), 1, 'hash'),
    ('ref', ref, Ref, 'hash'),
]:
    small, deep = chain(f, x, 100), chain(f, x, 20000)
    for op in ops.split():
        OPS[op](small)
        try:
            OPS[op](deep)
            print(name, op, 'ok')
        except RecursionError as e:
            print(name, op, e)
`)
	want := `alias attr maximum recursion depth exceeded
alias doc maximum recursion depth exceeded
alias call maximum recursion depth exceeded while calling a Python object
alias callkw maximum recursion depth exceeded while calling a Python object
alias hash maximum recursion depth exceeded
method attr maximum recursion depth exceeded
method doc maximum recursion depth exceeded
method call maximum recursion depth exceeded while calling a Python object
method callkw maximum recursion depth exceeded while calling a Python object
method hash maximum recursion depth exceeded
proxy len maximum recursion depth exceeded
proxy item maximum recursion depth exceeded
proxy in maximum recursion depth exceeded
proxy iter maximum recursion depth exceeded
proxy or maximum recursion depth exceeded
proxy hash maximum recursion depth exceeded
slice hash maximum recursion depth exceeded
tuple hash maximum recursion depth exceeded while hashing a tuple
ref hash maximum recursion depth exceeded
`
	if got != want || gotErr != "" || status != 0 {
		t.Errorf("exit status %d, stderr:\n%s\ngot:\n%s\nwant:\n%s", status, gotErr, got, want)
	}
}
