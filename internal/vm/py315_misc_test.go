// Differential tests of smaller changes of CPython 3.15 and of argument
// errors that name None as CPython does. Every program runs with orochi
// and with the CPython 3.15 reference; standard output, standard error and
// exit status must match.

package vm

import "testing"

// TestPy315MethodReducePrivateName pickles bound methods with private
// names: 3.15's method.__reduce__ mangles the name with the class of
// __self__ (or __self__ itself, for a class), so that getattr finds it.
func TestPy315MethodReducePrivateName(t *testing.T) {
	checkSameAsCPython315(t, `
import pickle
class Outer:
    def __m(self): return 'm'
    @classmethod
    def __c(cls): return 'c'
    def __dunder__(self): return 'd'
    def _single(self): return 's'
    def __x_(self): return 'x'
o = Outer()
for meth in [o._Outer__m, Outer._Outer__c, o.__dunder__, o._single, o._Outer__x_]:
    r = meth.__reduce__()
    print(r[0] is getattr, r[1][0] is meth.__self__, r[1][1])
    for proto in range(pickle.HIGHEST_PROTOCOL + 1):
        print(proto, pickle.loads(pickle.dumps(meth, proto))())
class __Under:
    def __p(self): return 'p'
print(__Under()._Under__p.__reduce__()[1][1])
class Sub(Outer):
    pass
print(Sub()._Outer__m.__reduce__()[1][1])
try:
    pickle.loads(pickle.dumps(Sub()._Outer__m))
except AttributeError as e:
    print(type(e).__name__, e)
class NoName:
    pass
def __f(self): return 'f'
import types
m = types.MethodType(__f, NoName())
print(m.__reduce__()[1][1])
`)
}

// TestNoneArgumentErrors checks argument errors that say "not None" for
// None, as _PyArg_BadArgument and the converters of getargs.c do, where
// other types are named by their type.
func TestNoneArgumentErrors(t *testing.T) {
	checkSameAsCPython315(t, `
import sqlite3
def t(label, f):
    try:
        f()
    except TypeError as e:
        print(label, e)
for v in [None, 1]:
    t('type.__new__ 1', lambda: type.__new__(type, v, (), {}))
    t('type.__new__ 2', lambda: type.__new__(type, 'X', v, {}))
    t('add_note', lambda: Exception().add_note(v))
    t('object.__format__', lambda: object().__format__(v))
    t('Cursor', lambda: sqlite3.Cursor(v))
    t('Row 1', lambda: sqlite3.Row(v, ()))
    c = sqlite3.connect(':memory:')
    t('Row 2', lambda: sqlite3.Row(c.cursor(), v))
    c.close()
`)
}

// TestPy315FrozensetGCTracking checks gh-140232: an exact frozenset whose
// elements may not be tracked is untracked when frozenset() or
// PyFrozenSet_New makes it, and the other ways of making one keep it
// tracked.
func TestPy315FrozensetGCTracking(t *testing.T) {
	checkSameAsCPython315(t, `
import gc, pickle, marshal
class C:
    pass
class F(frozenset):
    pass
cases = [
    ('empty', frozenset()),
    ('ints', frozenset([1, 2])),
    ('mixed atoms', frozenset(['a', b'b', 1.5, None, True, 2j])),
    ('object', frozenset([object()])),
    ('instance', frozenset([C()])),
    ('tuple of ints', frozenset([(1, 2)])),
    ('tuple of instance', frozenset([(1, C())])),
    ('nested', frozenset([frozenset([1])])),
    ('subclass', F([1, 2])),
    ('from set', frozenset({1, 2})),
    ('from frozenset', frozenset(frozenset([1]))),
    ('union', frozenset([1]) | frozenset([2])),
    ('copy', frozenset([1]).copy()),
    ('union method', frozenset([1]).union([2])),
    ('pickle', pickle.loads(pickle.dumps(frozenset([1, 2])))),
    ('marshal', marshal.loads(marshal.dumps(frozenset([1, 2])))),
]
# Not compared: a frozenset of tuples that marshal reads, which CPython
# tracks again in PySet_Add because PyTuple_New made the tuples tracked
# until a collection; orochi's tuples are untracked from their items.
for name, fs in cases:
    print(name, gc.is_tracked(fs))
def f(x):
    return x in {1, 2, 3}
consts = [c for c in f.__code__.co_consts if isinstance(c, frozenset)]
print('const', [gc.is_tracked(c) for c in consts])
`)
}
