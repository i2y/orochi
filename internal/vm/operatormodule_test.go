package vm

// Tests of operatormodule.go: Python programs that use the _operator
// module run with orochi and with CPython 3.14, whose outputs must be the
// same (checkFunctoolsProgram, in functoolsmodule_test.go).

import (
	"strings"
	"testing"
)

// operatorPrelude follows functoolsPrelude: D is a class whose methods
// return what they are called with, and fresh() makes the operands of the
// operator functions anew for each call, as the in-place ones change them.
const operatorPrelude = `
import _operator as op

def dunder(name):
    def method(self, *args):
        return (name, self.tag) + args
    method.__name__ = name
    return method

ns = {
    '__init__': lambda self, tag: setattr(self, 'tag', tag),
    '__repr__': lambda self: 'D(%s)' % self.tag,
    '__index__': lambda self: 3,
    '__bool__': lambda self: False,
    '__iter__': lambda self: iter([1, 2, 1]),
    '__len__': lambda self: 4,
    '__hash__': lambda self: 0,
}
for name in ('add', 'sub', 'mul', 'matmul', 'floordiv', 'truediv', 'mod', 'pow',
             'lshift', 'rshift', 'and', 'or', 'xor'):
    ns['__%s__' % name] = dunder(name)
    ns['__r%s__' % name] = dunder('r' + name)
    ns['__i%s__' % name] = dunder('i' + name)
for name in ('lt', 'le', 'eq', 'ne', 'gt', 'ge', 'neg', 'pos', 'abs', 'invert',
             'contains', 'getitem', 'setitem', 'delitem'):
    ns['__%s__' % name] = dunder(name)
D = type('D', (), ns)

def fresh():
    return [7, -3, 0, 2.5, 'ab', [1, 2], (1,), None, D('x')]

BINARY = ['add', 'sub', 'mul', 'matmul', 'floordiv', 'truediv', 'mod', 'pow',
          'lshift', 'rshift', 'and_', 'or_', 'xor', 'lt', 'le', 'eq', 'ne', 'gt',
          'ge', 'concat', 'contains', 'countOf', 'indexOf', 'getitem', 'is_',
          'is_not']
INPLACE = ['iadd', 'isub', 'imul', 'imatmul', 'ifloordiv', 'itruediv', 'imod',
           'ipow', 'ilshift', 'irshift', 'iand', 'ior', 'ixor', 'iconcat']
UNARY = ['truth', 'not_', 'abs', 'neg', 'pos', 'inv', 'invert', 'index',
         'is_none', 'is_not_none']

def skip(name, a, b):
    # Powers of floats: C's pow and Go's math.Pow may round differently.
    return name in ('pow', 'ipow') and (isinstance(a, float) or isinstance(b, float))
`

// TestOperatorModule compares the module's names and the docstrings and
// text signatures of its functions and types.
func TestOperatorModule(t *testing.T) {
	checkFunctoolsProgram(t, functoolsPrelude+operatorPrelude+`
print(op.__name__, repr(op.__doc__))
print(dir(op))
names = [n for n in dir(op) if not n.startswith('__')]
for name in names:
    f = getattr(op, name)
    if isinstance(f, type):
        print(name, f, f.__name__, f.__qualname__, f.__module__, f.__mro__)
        print(repr(f.__doc__), repr(f.__text_signature__))
        print(f.__basicsize__, f.__itemsize__, f.__weakrefoffset__, f.__dictoffset__)
        # orochi: the types are static types (see operatormodule.go),
        # whose dicts lack the __module__ of CPython's heap types and the
        # slot wrapper of their Py_tp_getattro slot.
        print(sorted(k for k in f.__dict__ if k not in ('__doc__', '__module__', '__getattribute__')))
        describe(f, ['__reduce__', '__call__', '__repr__', '__new__'])
        d = f.__dict__['__vectorcalloffset__']
        print(type(d).__name__, repr(d.__doc__))
        show(name + '.x = 1', lambda: setattr(f, 'x', 1))
        show('subclass ' + name, lambda: type('X', (f,), {}))
    else:
        print(name, type(f).__name__, f.__name__, f.__qualname__, f.__module__, f.__self__ is op)
        print(repr(f.__doc__), repr(f.__text_signature__))
import _weakref
for obj in (op.itemgetter(1), op.attrgetter('a'), op.methodcaller('m')):
    show('weakref ' + type(obj).__name__, lambda: _weakref.ref(obj))
`)
}

// TestOperatorFunctions compares every function of the module on ints,
// floats, strs, lists, tuples, None and objects whose methods answer.
func TestOperatorFunctions(t *testing.T) {
	checkFunctoolsProgram(t, functoolsPrelude+operatorPrelude+`
for name in BINARY + INPLACE:
    f = getattr(op, name)
    for i in range(len(fresh())):
        for j in range(len(fresh())):
            a = fresh()[i]
            b = fresh()[j]
            if skip(name, a, b):
                continue
            label = '%s(%r, %r)' % (name, a, b)
            show(label, lambda: (f(a, b), a))
for name in UNARY:
    f = getattr(op, name)
    for a in fresh():
        show('%s(%r)' % (name, a), lambda: f(a))
x = 1 << 70
print(op.add(x, x), op.mul(x, x), op.floordiv(-x, 7), op.mod(-x, 7), op.neg(x), op.inv(x), op.index(x))
print(op.pow(2, 100), op.pow(-2, 3), op.pow(2, -1), op.lshift(1, 100), op.rshift(-x, 3))
print(op.truediv(1, 3), op.truediv(x, 3), op.floordiv(7.5, 2), op.mod(-7.5, 2))
show('pow(0, -1)', lambda: op.pow(0, -1))
show('floordiv(1, 0)', lambda: op.floordiv(1, 0))
show('truediv(1, 0)', lambda: op.truediv(1, 0))
show('mod(1, 0)', lambda: op.mod(1, 0))
show('lshift(1, -1)', lambda: op.lshift(1, -1))
show('index(True)', lambda: op.index(True))
show('index(2 ** 100)', lambda: op.index(2 ** 100))
show('concat(D, 1)', lambda: op.concat(D('c'), 1))
show('iconcat(D, 1)', lambda: op.iconcat(D('c'), 1))
class Seq:
    def __getitem__(self, i):
        if i < 3:
            return i * 10
        raise IndexError(i)
show('concat(Seq, [])', lambda: op.concat(Seq(), []))
show('contains(Seq, 20)', lambda: op.contains(Seq(), 20))
show('countOf(Seq, 20)', lambda: op.countOf(Seq(), 20))
show('indexOf(Seq, 20)', lambda: op.indexOf(Seq(), 20))
show('indexOf(Seq, 5)', lambda: op.indexOf(Seq(), 5))
# orochi: two NaNs are not compared, as a float held in the value has no
# identity of its own (see DESIGN.md, "Identity").
nan = float('nan')
show('countOf([nan, nan], same nan)', lambda: op.countOf([nan, nan], nan))
show('indexOf([nan], same nan)', lambda: op.indexOf([nan], nan))
show('getitem(dict)', lambda: op.getitem({'a': 1}, 'a'))
show('getitem(dict) missing', lambda: op.getitem({'a': 1}, 'b'))
show('getitem(slice)', lambda: op.getitem('abcdef', slice(1, None, 2)))

# setitem and delitem.
l = [1, 2, 3]
print(op.setitem(l, 0, 'x'), l, op.delitem(l, 1), l)
d = {}
print(op.setitem(d, 'k', 'v'), d, op.delitem(d, 'k'), d)
show('setitem(tuple)', lambda: op.setitem((1,), 0, 2))
show('delitem(tuple)', lambda: op.delitem((1,), 0))
show('setitem(list, 5)', lambda: op.setitem([1], 5, 2))
show('delitem(dict, missing)', lambda: op.delitem({}, 'k'))
show('setitem(D)', lambda: op.setitem(D('s'), 1, 2))
show('delitem(D)', lambda: op.delitem(D('s'), 1))
show('setitem(list, slice)', lambda: (lambda l: (op.setitem(l, slice(0, 2), 'ab'), l))([1, 2, 3]))

# Argument counts and keywords.
for name in BINARY + INPLACE + UNARY + ['setitem', 'delitem']:
    f = getattr(op, name)
    show(name + '()', lambda: f())
    show(name + '(1, 2, 3, 4)', lambda: f(1, 2, 3, 4))
    show(name + '(a=1)', lambda: f(a=1))
`)
}

// TestOperatorMisc compares _compare_digest, length_hint, call, is_none
// and is_not_none.
func TestOperatorMisc(t *testing.T) {
	checkFunctoolsProgram(t, functoolsPrelude+operatorPrelude+`
cd = op._compare_digest
# orochi: bytearray and memoryview (Objects/bytearrayobject.c,
# Objects/memoryobject.c) are not translated yet: the buffers are bytes.
for a, b in [('abc', 'abc'), ('abc', 'abd'), ('a', 'ab'), ('', ''), ('ab', 'a'),
             (b'abc', b'abc'), (b'abc', b'abd'), (b'', b'x'), (b'\xff' * 100, b'\xff' * 100),
             ('abc', b'abc'), (b'abc', 'abc'), ('é', 'é'), ('a', 'é'), ('é', 1), (1, 1),
             ('abc', 1), (1, b'a'), (None, None), ([1], [1])]:
    show('_compare_digest(%r, %r)' % (a, b), lambda: cd(a, b))
class S(str):
    pass
show('_compare_digest(S, str)', lambda: cd(S('ab'), 'ab'))
show('_compare_digest()', lambda: cd())
show('_compare_digest(a=1, b=2)', lambda: cd(a=1, b=2))
show('_compare_digest(1, 2, 3)', lambda: cd(1, 2, 3))

class Hint:
    def __init__(self, v):
        self.v = v
    def __repr__(self):
        return '%s(%r)' % (type(self).__name__, self.v)
    def __length_hint__(self):
        if isinstance(self.v, Exception):
            raise self.v
        return self.v
class Both(Hint):
    def __len__(self):
        return 9
class NoHint:
    def __repr__(self):
        return 'NoHint()'
class NotImpl:
    def __repr__(self):
        return 'NotImpl()'
    def __length_hint__(self):
        return NotImplemented
lh = op.length_hint
for args in [([1, 2, 3],), ('abcd',), (iter([1, 2]),), (range(10),), (iter(range(5)),), ({1: 2}.items(),), (Hint(5),), (Hint(0),),
             (Hint(-1),), (Hint('x'),), (Hint(True),), (Hint(2 ** 100),), (Hint(ValueError('v')),),
             (Hint(TypeError('t')),), (Both(5),), (NoHint(),), (NoHint(), 7), (NotImpl(), 3),
             ([1], 'x'), (NoHint(), 'x'), (NoHint(), -1), (NoHint(), 2.5), (D('h'),), ()]:
    show(mask('length_hint%r' % (args,)), lambda: lh(*args))
show('length_hint(default=1)', lambda: lh([], default=1))
show('length_hint(1, 2, 3)', lambda: lh(1, 2, 3))

def f(*args, **kw):
    return args, kw
print(op.call(f), op.call(f, 1, 2), op.call(f, 1, k=2), op.call(f, *range(3), **{'a': 1}))
show('call()', lambda: op.call())
show('call(obj=f)', lambda: op.call(obj=f))
show('call(1)', lambda: op.call(1))
show('call(f, obj=1)', lambda: op.call(f, obj=1))
print(op.call(op.call, f, 1))
for v in (None, 0, '', False, [], D('n')):
    print(repr(v), op.is_none(v), op.is_not_none(v), op.is_(v, None), op.is_not(v, None),
          op.truth(v), op.not_(v))
`)
}

// TestOperatorGetters compares itemgetter, attrgetter and methodcaller:
// their calls, reprs, __reduce__ and errors.
func TestOperatorGetters(t *testing.T) {
	checkFunctoolsProgram(t, functoolsPrelude+operatorPrelude+`
if 'functools' not in sys.modules:
    # orochi: methodcaller.__reduce__ imports functools.partial, which is
    # _functools.partial; until the start-up installs the import system,
    # functools (Lib/functools.py) cannot be imported, so the program puts
    # _functools in its place. CPython has functools already.
    import _functools
    sys.modules['functools'] = _functools

ig = op.itemgetter
ag = op.attrgetter
mc = op.methodcaller

# itemgetter.
data = [(1, 'a'), (3, 'c'), (2, 'b')]
print(sorted(data, key=ig(1)), list(map(ig(0), data)), ig(0, 1)('xyz'), ig(-1)((1, 2)), ig(1)((1, 2)))
print(ig('k')({'k': 1}), ig(slice(1, None))('abc'), ig(0)([5]), ig(0, 0, 0)([4]))
print(ig(D('i'))(D('j')), ig(0)(D('j')))
for args, obj in [((5,), (1, 2)), ((-3,), (1, 2)), ((1,), 'a'), ((2 ** 100,), (1,)), (('x',), (1,)),
                  ((0,), 1), ((1, 5), [1, 2]), ((True,), (1, 2)), ((0,), ())]:
    show('itemgetter%r(%r)' % (args, obj), lambda: ig(*args)(obj))
show('itemgetter()', lambda: ig())
show('itemgetter(k=1)', lambda: ig(k=1))
show('itemgetter(1)()', lambda: ig(1)())
show('itemgetter(1)(1, 2)', lambda: ig(1)(1, 2))
show('itemgetter(1)(obj=1)', lambda: ig(1)(obj=1))
for g in (ig(1), ig(1, 'a'), ig('a'), ig(()), ig((1,)), ig(None), ig(D('r'))):
    show('repr', lambda: g)
    red = g.__reduce__()
    print(red[0] is ig, red[1])
l = []
rec = ig(l)
l.append(rec)
show('repr recursive', lambda: rec)

# attrgetter.
class NS:
    def __init__(self, **kw):
        self.__dict__.update(kw)
    def __repr__(self):
        return 'NS(%s)' % ', '.join(sorted(self.__dict__))
o = NS(a=NS(b=NS(c=1)), x=2, y=NS(z=3))
print(ag('x')(o), ag('a.b.c')(o), ag('x', 'y.z', 'a.b')(o), ag('a.b.c', 'a.b.c')(o))
for args in [('q',), ('a.q',), ('a..b',), ('.a',), ('a.',), ('',), (1,), ('x', 2), (b'x',)]:
    show('attrgetter%r(o)' % (args,), lambda: ag(*args)(o))
show('attrgetter()', lambda: ag())
show('attrgetter(k=1)', lambda: ag(k=1))
show('attrgetter("x")()', lambda: ag('x')())
show('attrgetter("x")(o, o)', lambda: ag('x')(o, o))
show('attrgetter("x")(obj=o)', lambda: ag('x')(obj=o))
class Name(str):
    pass
show('attrgetter(Name)', lambda: ag(Name('x'))(o))
show('attrgetter(Name dotted)', lambda: ag(Name('a.b'))(o))
for g in (ag('x'), ag('a.b.c'), ag('x', 'a.b'), ag(Name('x')), ag("it's"), ag('é.ü')):
    show('repr', lambda: g)
    red = g.__reduce__()
    print(red[0] is ag, red[1], [type(n).__name__ for n in red[1]])

# methodcaller.
print(mc('upper')('ab'), mc('split', ',')('a,b,c'), mc('split', ',', maxsplit=1)('a,b,c'),
      mc('count', 'a')('banana'), mc('get', 'k', 0)({}), mc('get', 'k', default=0) is not None)
print(mc('f', 1, 2, 3, 4, 5, 6, 7, 8, 9, k=10)(NS(f=lambda *a, **k: (a, k))))
print(mc('f', 1, 2, 3, 4, 5, 6, 7)(NS(f=lambda *a, **k: (a, k))))
print(mc('f', 1, 2, 3, 4, 5, 6, 7, 8)(NS(f=lambda *a, **k: (a, k))))
print(mc('f', *range(20), **{'a%d' % i: i for i in range(10)})(NS(f=lambda *a, **k: (len(a), len(k)))))
print(mc('__add__', 1)(D('m')), mc('__getitem__', 0)('xy'))
show('methodcaller()', lambda: mc())
show('methodcaller(1)', lambda: mc(1))
show('methodcaller(name="x")', lambda: mc(name='x'))
show('methodcaller("q")(o)', lambda: mc('q')(o))
show('methodcaller("x")(o)', lambda: mc('x')(o))
show('methodcaller("upper")()', lambda: mc('upper')())
show('methodcaller("upper")("a", "b")', lambda: mc('upper')('a', 'b'))
show('methodcaller("upper")(obj="a")', lambda: mc('upper')(obj='a'))
show('methodcaller("upper", 1)("a")', lambda: mc('upper', 1)('a'))
show('methodcaller("upper", k=1)("a")', lambda: mc('upper', k=1)('a'))
show('methodcaller(Name)', lambda: mc(Name('upper'))('a'))
for g in (mc('m'), mc('m', 1, 'two'), mc('m', 1, k=2), mc('m', k=2, j=(3,)), mc(Name('m')), mc('é', 'é')):
    show('repr', lambda: g)
    red = g.__reduce__()
    if isinstance(red[0], type):
        print(red[0] is mc, red[1])
    else:
        print(type(red[0]).__name__, red[0].func is mc, red[0].args, red[0].keywords, red[1])
class RK:
    def __repr__(self):
        return 'RK'
show('repr with repr', lambda: mc('m', RK(), k=RK()))
l = []
rec = mc('m', l)
l.append(rec)
show('repr recursive', lambda: rec)
`)
}

// TestOperatorGettersRecursion calls getters that their own classes hold as
// the method, the property or the item access that the getter calls. CPython
// crashes; Go ended the process at the limit of its stack.
func TestOperatorGettersRecursion(t *testing.T) {
	checkChildProgram(t, `
from operator import attrgetter, itemgetter, methodcaller
def t(f, *args):
    try: print(f(*args))
    except (RecursionError, TypeError) as e: print(e)
def x(name, value): return type('A', (), {name: value})()
a = x('a', None)
type(a).a = methodcaller('a', a)
t(type(a).a, a)
type(a).a = methodcaller('a', a, k=1)
t(lambda: a.a(a))
a = x('a', property(attrgetter('a'))); t(lambda: a.a)
a = x('a', property(attrgetter('a', 'b'))); t(lambda: a.a)
a = x('a', property(attrgetter('a.b'))); t(lambda: a.a)
a = x('__getitem__', None)
type(a).__getitem__ = itemgetter(a); t(lambda: a[a])
type(a).__getitem__ = itemgetter(a, a); t(lambda: a[a])
for i in range(30000): # the count is right after calls that return and calls that raise
    methodcaller('upper')('a'); itemgetter(1)([1, 2]); itemgetter(0, 1)([1, 2]); attrgetter('real', 'imag')(1)
    for f in methodcaller('b'), itemgetter(5), itemgetter(0, 5), attrgetter('b'), attrgetter('real', 'b'):
        try: f([1])
        except (AttributeError, IndexError): pass
print('end')
`, "maximum recursion depth exceeded while calling a Python object\n"+
		"methodcaller() takes no keyword arguments\n"+
		strings.Repeat("maximum recursion depth exceeded while calling a Python object\n", 5)+"end\n")
}
