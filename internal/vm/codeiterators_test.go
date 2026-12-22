package vm

import "testing"

const heapTypesPrelude = `
import sys, gc
def show(label, f):
    try:
        print(label, '->', repr(f()))
    except BaseException as e:
        print(label, '->', type(e).__name__ + ':', e)
VALID_VERSION_TAG = 1 << 19
def describe(t):
    print(t, t.__name__, t.__qualname__, t.__module__, hex(t.__flags__ & ~VALID_VERSION_TAG))
    print('  ', sorted(vars(t)), repr(vars(t).get('__module__')))
    print('  ', t.__basicsize__, t.__dictoffset__, t.__weakrefoffset__, gc.is_tracked(t),
          sys.getsizeof(t) > 900, sys.getrefcount(t) > 1 << 30)
    show('  annotations', lambda: t.__annotations__)
    show('  annotate', lambda: t.__annotate__)
    show('  set', lambda: setattr(t, 'x', 1))
    show('  get', lambda: t.x)
    show('  del', lambda: delattr(t, 'x'))
    show('  set __module__', lambda: setattr(t, '__module__', t.__module__))
    show('  set __doc__', lambda: setattr(t, '__doc__', t.__doc__))
`

// TestCodeIterators compares the iterators of code objects, which give their
// items one at a time, and code._varname_from_oparg.
func TestCodeIterators(t *testing.T) {
	checkSameAsCPython(t, heapTypesPrelude+`
# CPython does not make the type of co_branches() with its built-in types.
STATIC_BUILTIN = 1 << 1
def f(a, *b, c=1, **d):
    x = [i for i in b if i]
    try:
        y = lambda: (a, x)
    except ValueError as e:
        pass
    return y
for name in ('co_lines', 'co_positions', 'co_branches'):
    for code in (f.__code__, compile('', 'e', 'exec')):
        it = getattr(code, name)()
        print(type(it).__name__, iter(it) is it, hasattr(it, '__length_hint__'), hex(type(it).__flags__ & ~VALID_VERSION_TAG & ~STATIC_BUILTIN))
        n = len(list(getattr(code, name)()))
        first = [next(it, None) for _ in range(3)]
        rest = list(it)
        print(type(first[0]).__name__, len([x for x in first if x is not None]) + len(rest) == n, next(it, 'end'), list(it))
        show('call', lambda: type(it)())
        show('attr', lambda: setattr(it, 'x', 1))
        show('args', lambda: getattr(code, name)(1))
c = f.__code__
print([c._varname_from_oparg(i) for i in range(len(c.co_varnames) + len(c.co_cellvars) - 1)])
show('kw', lambda: c._varname_from_oparg(oparg=0))
show('none', lambda: c._varname_from_oparg())
show('str', lambda: c._varname_from_oparg('a'))
show('float', lambda: c._varname_from_oparg(1.0))
show('big', lambda: c._varname_from_oparg(2**40))
for name in ('co_varnames', 'co_cellvars', 'co_freevars', 'co_code', 'co_consts', '_co_code_adaptive'):
    print(name, type(type(c).__dict__[name]).__name__, type(c).__dict__[name].__doc__)
`)
}
