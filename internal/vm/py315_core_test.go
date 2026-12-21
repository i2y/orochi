package vm

import "testing"

// Differential tests of the built-in types, functions and generators against
// CPython 3.15, for the cases that CPython's own test suite covers.

// TestBuiltinsNotADict covers a __builtins__ that is no dict: the frame and
// the function keep it, and each lookup of a builtin reads it.
func TestBuiltinsNotADict(t *testing.T) {
	checkSameAsCPython(t, `
import types

class Missing(dict):
    def __missing__(self, key):
        print('missing', key)
        return 7

programs = [
    ('zz', 'eval'), ('zz', 'exec'), ('import foo.bar', 'exec'), ('from foo import bar', 'exec'),
    ('class A: pass', 'exec'), ('def f(): return zz\nf()', 'exec'), ('(lambda: 0).__builtins__', 'eval'),
    ('x.__reduce__()', 'eval'), ('__import__("sys")', 'eval'), ('[zz for i in (1, 2)]', 'eval'),
]
hooks = {'zz': 1, '__import__': lambda *a: a[0], '__build_class__': lambda *a: a[1], 'iter': 5}
for b in (123, None, 1.5, 10**30, 'abc', [], {}, types, Missing(), frozendict(zz=3),
          types.MappingProxyType({}), types.MappingProxyType(hooks), hooks):
    for source, mode in programs:
        ns = {'__builtins__': b, 'x': iter([1])}
        try:
            r = eval(compile(source, 'test', mode), ns)
            r = r if not isinstance(r, dict) else type(r)
            print(type(b).__name__, source.encode(), repr(r)[:60], ns.get('foo'), ns.get('A'))
        except Exception as e:
            print(type(b).__name__, source.encode(), type(e).__name__, e)

# A function keeps the mapping, and sees its later changes.
d = {'zz': 9}
f = types.FunctionType((lambda: zz).__code__, {'__builtins__': types.MappingProxyType(d)})
for i in range(3):
    d['zz'] = i
    print(f(), f.__builtins__)
del d['zz']
try:
    f()
except NameError as e:
    print(e)
`)
}
