package vm

// Differential tests of what CPython 3.15 changed in generators,
// coroutines, type parameters, exceptions, iterators, tuples,
// OrderedDict, float and printf-style formatting. Every program runs with
// orochi and with the CPython 3.15 reference; standard output, standard
// error and exit status must match.

import "testing"

func TestPy315GeneratorStateAndClose(t *testing.T) {
	checkSameAsCPython315(t, `
def show(label, f):
    try:
        print(label, 'ok', repr(f()))
    except BaseException as e:
        print(label, 'err', type(e).__name__, str(e))

def gen():
    yield 'first'
    yield 'second'

g = gen()
print('created', g.gi_state, g.gi_running, g.gi_suspended, g.gi_frame is None)
import sys
print('identity', g.gi_state is g.gi_state, g.gi_state is sys.intern('GEN_CREATED'))
print('doc', type(g).__dict__['gi_state'].__doc__)
show('set state', lambda: setattr(g, 'gi_state', 'X'))
show('del state', lambda: delattr(g, 'gi_state'))
print('first', next(g), g.gi_state, g.gi_running, g.gi_suspended, g.gi_frame is None)
print('second', next(g), g.gi_state)
show('exhaust', lambda: next(g))
print('exhausted', g.gi_state, g.gi_running, g.gi_suspended, g.gi_frame is None)

holder = []
def selfref():
    print('inside', holder[0].gi_state, holder[0].gi_running, holder[0].gi_suspended)
    yield 'paused'
holder.append(selfref())
print('running yield', next(holder[0]))
print('after yield', holder[0].gi_state, holder[0].gi_running, holder[0].gi_suspended)
holder[0].close()
print('after close', holder[0].gi_state, holder[0].gi_frame is None)

def returns_on_close():
    try:
        yield 'x'
    except GeneratorExit:
        return 'closed-value'
r = returns_on_close()
next(r)
show('close returns', lambda: r.close())
print('close returns state', r.gi_state, r.gi_frame is None)

def ignores_exit():
    try:
        yield 'x'
    except GeneratorExit:
        yield 'ignored'
i = ignores_exit()
next(i)
show('close ignored', lambda: i.close())
print('close ignored state', i.gi_state, i.gi_frame is None, i.gi_suspended)
show('close ignored again', lambda: i.close())
print('close ignored final', i.gi_state, i.gi_frame is None, i.gi_suspended)

z = None
def reentrant():
    try:
        yield 'x'
    finally:
        for name, call in [
            ('close', lambda: z.close()),
            ('throw', lambda: z.throw(ValueError('inner'))),
            ('send', lambda: z.send('inner')),
        ]:
            show('reentrant ' + name, call)
z = reentrant()
next(z)
show('outer close', lambda: z.close())
print('reentrant state', z.gi_state)
`)
}

func TestPy315CoroutineAndAsyncGeneratorState(t *testing.T) {
	checkSameAsCPython315(t, `
def show(label, f):
    try:
        print(label, 'ok', repr(f()))
    except BaseException as e:
        print(label, 'err', type(e).__name__, str(e))

holder = []
async def coro():
    print('coro inside', holder[0].cr_state, holder[0].cr_running, holder[0].cr_suspended)

c = coro()
holder.append(c)
print('coro created', c.cr_state, c.cr_running, c.cr_suspended, c.cr_frame is None)
print('coro doc', type(c).__dict__['cr_state'].__doc__)
show('coro set state', lambda: setattr(c, 'cr_state', 'X'))
show('coro send', lambda: c.send(None))
print('coro exhausted', c.cr_state, c.cr_running, c.cr_suspended, c.cr_frame is None)
show('coro send again', lambda: c.send(None))
show('coro close again', lambda: c.close())

async def agen():
    print('agen inside', holder[1].ag_state, holder[1].ag_running, holder[1].ag_suspended)
    x = yield 'first'
    yield ('got', x)

a = agen()
holder.append(a)
print('agen created', a.ag_state, a.ag_running, a.ag_suspended, a.ag_frame is None)
print('agen doc', type(a).__dict__['ag_state'].__doc__)
show('agen set state', lambda: setattr(a, 'ag_state', 'X'))
aw = a.asend(None)
show('asend first', lambda: aw.send(None))
print('agen suspended', a.ag_state, a.ag_running, a.ag_suspended, a.ag_frame is None)
cl = a.aclose()
show('aclose', lambda: cl.send(None))
print('agen closed', a.ag_state, a.ag_running, a.ag_suspended, a.ag_frame is None)
`)
}

func TestPy315ThrowValidationOrder(t *testing.T) {
	checkSameAsCPython315(t, `
import warnings
warnings.simplefilter('ignore', DeprecationWarning)

def show(label, f):
    try:
        print(label, 'ok', repr(f()))
    except BaseException as e:
        print(label, 'err', type(e).__name__, str(e))

async def coro():
    pass

def exhausted_coro():
    x = coro()
    try:
        x.send(None)
    except StopIteration:
        pass
    return x

cases = [
    ('badtype', (1,)),
    ('badtb', (ValueError, ValueError('x'), 1)),
    ('instance-value', (ValueError('x'), 1)),
    ('valid', (ValueError('x'),)),
]
for label, args in cases:
    x = exhausted_coro()
    show('exhausted coro ' + label, lambda x=x, args=args: x.throw(*args))

def gen():
    yield 1

def exhausted_gen():
    x = gen()
    next(x)
    try:
        next(x)
    except StopIteration:
        pass
    return x
for label, args in cases:
    x = exhausted_gen()
    show('exhausted gen ' + label, lambda x=x, args=args: x.throw(*args))

class ConstructorProbe(Exception):
    def __init__(self, *args):
        print('constructor sees', probe.gi_state, probe.gi_running)
        super().__init__(*args)

def probe_gen():
    try:
        yield 1
    except ConstructorProbe:
        yield 'caught'
probe = probe_gen()
next(probe)
show('constructor state', lambda: probe.throw(ConstructorProbe))
print('constructor after', probe.gi_state)

z = None
def selfthrow(args):
    try:
        yield 'x'
    finally:
        show('executing ' + args[0], lambda: z.throw(*args[1]))
for label, args in cases:
    z = selfthrow((label, args))
    next(z)
    show('close after ' + label, lambda: z.close())
`)
}

func TestPy315AwaitErrorMessages(t *testing.T) {
	checkSameAsCPython315(t, `
import asyncio

def factory():
    class Outer:
        def __await__(self):
            async def inner():
                pass
            c = inner()
            c.close()
            return c
    return Outer
Outer = factory()

class ReturnsInt:
    def __await__(self):
        return 3

class ReturnsList:
    def __await__(self):
        return []

class ReturnsIterator:
    def __await__(self):
        return iter([])

async def probe(obj, label):
    try:
        result = await obj
    except BaseException as e:
        print(label, 'err', type(e).__name__, str(e))
    else:
        print(label, 'ok', repr(result))

async def main():
    await probe(Outer(), 'coroutine result')
    await probe(ReturnsInt(), 'int result')
    await probe(ReturnsList(), 'list result')
    await probe(ReturnsIterator(), 'iterator result')

asyncio.run(main())
`)
}

func TestPy315AsyncGenAThrowValidationTiming(t *testing.T) {
	checkSameAsCPython315(t, `
import warnings
warnings.simplefilter('ignore', DeprecationWarning)

def show(label, f):
    try:
        print(label, 'ok', repr(f()))
    except BaseException as e:
        print(label, 'err', type(e).__name__, str(e))

async def agen():
    try:
        yield 'x'
    except ValueError as e:
        yield ('caught', str(e))

def fresh():
    return agen()

for label, args in [
    ('zero', ()),
    ('four', (1, 2, 3, 4)),
]:
    a = fresh()
    show(label, lambda a=a, args=args: a.athrow(*args))
    print(label, 'state', a.ag_state)

for label, args in [
    ('one-valid', (ValueError('one'),)),
    ('two-valid', (ValueError, ValueError('two'))),
    ('three-valid', (ValueError, ValueError('three'), None)),
]:
    a = fresh()
    aw = a.athrow(*args)
    print(label, 'made', type(aw).__name__, a.ag_state)
    show(label + ' drive', lambda aw=aw: aw.send(None))
    print(label, 'after', a.ag_state)

a = fresh()
aw = a.athrow(1)
print('bad exception made', type(aw).__name__)
show('bad exception drive', lambda: aw.send(None))
print('bad exception state', a.ag_state)
`)
}

func TestPy315TypeVarTupleVarianceAndBound(t *testing.T) {
	checkSameAsCPython315(t, `
from typing import TypeVarTuple

def show(label, f):
    try:
        print(label, 'ok', repr(f()))
    except BaseException as e:
        print(label, 'err', type(e).__name__, str(e))

def attrs(x):
    return (repr(x), x.__bound__, x.__covariant__, x.__contravariant__,
            x.__infer_variance__, x.__default__)

for label, kwargs in [
    ('plain', {}),
    ('bound', {'bound': int}),
    ('covariant', {'covariant': True}),
    ('contravariant', {'contravariant': True}),
    ('infer', {'infer_variance': True}),
    ('default', {'default': (int,)}),
    ('false-flags', {'covariant': 0, 'contravariant': False, 'infer_variance': 0}),
]:
    show(label, lambda kwargs=kwargs: attrs(TypeVarTuple('Ts', **kwargs)))

for label, kwargs in [
    ('bivariant', {'covariant': True, 'contravariant': True}),
    ('infer-covariant', {'infer_variance': True, 'covariant': True}),
    ('infer-contravariant', {'infer_variance': True, 'contravariant': 1}),
]:
    show(label, lambda kwargs=kwargs: TypeVarTuple('Ts', **kwargs))

show('positional keyword', lambda: TypeVarTuple('Ts', int))
show('unknown keyword', lambda: TypeVarTuple('Ts', unknown=1))

class Truth:
    def __init__(self, label): self.label = label
    def __bool__(self):
        print('bool', self.label)
        if self.label == 'raise': raise KeyError('truth')
        return self.label == 'yes'
show('truthy flags', lambda: attrs(TypeVarTuple('Ts', covariant=Truth('yes'), contravariant=Truth('no'), infer_variance=Truth('no'))))
show('raising truth', lambda: TypeVarTuple('Ts', covariant=Truth('raise')))

x = TypeVarTuple('Ts')
for attr in ['__bound__', '__covariant__', '__contravariant__', '__infer_variance__']:
    show('set ' + attr, lambda attr=attr: setattr(x, attr, 1))
    show('del ' + attr, lambda attr=attr: delattr(x, attr))
print('readonly attrs', attrs(x))
show('other attribute', lambda: setattr(x, 'custom', 3))
print('other attribute', x.custom)

def f[*Ts]():
    pass
p = f.__type_params__[0]
print('syntax attrs', repr(p), p.__bound__, p.__covariant__, p.__contravariant__, p.__infer_variance__)
`)
}

func TestPy315ParamSpecBoundAndVariance(t *testing.T) {
	checkSameAsCPython315(t, `
from typing import ParamSpec

def show(label, f):
    try:
        print(label, 'ok', repr(f()))
    except BaseException as e:
        print(label, 'err', type(e).__name__, str(e))

def attrs(p):
    return (repr(p), p.__bound__, p.__covariant__, p.__contravariant__,
            p.__infer_variance__, p.__default__)

for label, kwargs in [
    ('plain', {}),
    ('none-bound', {'bound': None}),
    ('int-bound', {'bound': 1}),
    ('type-bound', {'bound': int}),
    ('string-bound', {'bound': 'Forward'}),
    ('covariant', {'covariant': True}),
    ('contravariant', {'contravariant': True}),
    ('infer', {'infer_variance': True}),
]:
    show(label, lambda kwargs=kwargs: attrs(ParamSpec('P', **kwargs)))

for label, kwargs in [
    ('bivariant', {'covariant': True, 'contravariant': True}),
    ('infer-covariant', {'infer_variance': True, 'covariant': True}),
]:
    show(label, lambda kwargs=kwargs: ParamSpec('P', **kwargs))

def f[**P]():
    pass
p = f.__type_params__[0]
print('syntax attrs', repr(p), p.__bound__, p.__covariant__, p.__contravariant__, p.__infer_variance__)
`)
}

func TestPy315TypeAliasQualnameAndModule(t *testing.T) {
	checkSameAsCPython315(t, `
from typing import TypeAliasType

def show(label, f):
    try:
        print(label, 'ok', repr(f()))
    except BaseException as e:
        print(label, 'err', type(e).__name__, str(e))

def attrs(a):
    return (repr(a), a.__name__, a.__qualname__, a.__module__, a.__type_params__)

for label, kwargs in [
    ('basic', {}),
    ('qualname', {'qualname': 'Q.A'}),
    ('qualname-none', {'qualname': None}),
    ('empty-params', {'type_params': ()}),
]:
    show(label, lambda kwargs=kwargs: attrs(TypeAliasType('A', int, **kwargs)))
show('qualname bad', lambda: TypeAliasType('A', int, qualname=1))

a = TypeAliasType('A', int, qualname='Q.A')
print('before', attrs(a))
show('set module', lambda: setattr(a, '__module__', 'somewhere'))
print('after module', attrs(a))
show('set module none', lambda: setattr(a, '__module__', None))
print('none module', attrs(a))
show('set module object', lambda: setattr(a, '__module__', 3))
print('object module', attrs(a))
show('delete module', lambda: delattr(a, '__module__'))
print('deleted module', attrs(a))
show('set qualname', lambda: setattr(a, '__qualname__', 'Z'))
show('delete qualname', lambda: delattr(a, '__qualname__'))

def outer():
    type Nested = list[int]
    return Nested
n = outer()
print('nested', attrs(n))
type Top = list[int]
print('top', attrs(Top))

def generic_outer():
    type Generic[T] = list[T]
    return Generic
g = generic_outer()
print('generic', attrs(g))
`)
}

func TestPy315GenericAlias315SubstitutionAndParameters(t *testing.T) {
	checkSameAsCPython315(t, `
from types import GenericAlias
from typing import TypeVar, TypeVarTuple, Unpack

def show(label, f):
    try:
        print(label, 'ok', repr(f()))
    except RecursionError as e:
        print(label, 'recursion', str(e).endswith('in __parameter__ calculation'))
    except BaseException as e:
        print(label, 'err', type(e).__name__, str(e))

class X:
    def __repr__(self): return '<X>'

T = TypeVar('T')
x = X()
a = GenericAlias(list, (T, x))
print('parameters before', a.__parameters__)
x.__typing_subst__ = lambda v: v
show('stale subst', lambda: a[int])
print('parameters after', a.__parameters__)

r = []
r.append(r)
b = GenericAlias(list, (r,))
show('recursive parameters', lambda: b.__parameters__)
show('recursive getitem', lambda: b[int])

class P:
    def __repr__(self): return '<P>'
    def __typing_subst__(self, v): return (v, v)
p = P()
c = GenericAlias(list, (p,))
print('subst parameters', c.__parameters__)
show('subst tuple', lambda: c[int])

Ts = TypeVarTuple('Ts')
d = list[Unpack[Ts]]
print('unpack parameters', d.__parameters__)
print('doc', GenericAlias.__doc__)
`)
}

func TestPy315ImportErrorRepr(t *testing.T) {
	checkSameAsCPython315(t, `
def show(label, f):
    try:
        print(label, 'ok', repr(f()))
    except BaseException as e:
        print(label, 'err', type(e).__name__, str(e))

print('plain', repr(ImportError('msg')))
print('namepath', repr(ImportError('msg', name='mod', path='/x/y.py')))
print('name-noargs', repr(ImportError(name='mod')))
print('path', repr(ImportError('m', path='/p')))
print('path-noargs', repr(ImportError(path='/p')))
print('empty', repr(ImportError()))
print('mnf', repr(ModuleNotFoundError('msg', name='mod', path='/x')))
print('tuplearg', repr(ImportError(('tup',), name='mod')))
print('twoargs', repr(ImportError('a', 'b', name='mod')))
print('name-none', repr(ImportError('m', name=None)))
print('name-int', repr(ImportError('m', name=3)))
print('name-from', repr(ImportError('m', name_from='x')))

class MyImport(ImportError): pass
print('subclass', repr(MyImport('msg', name='mod', path='/p')))

e = ImportError('msg', name='mod')
e.name = 'other'
print('mutated', repr(e))
del e.name
print('deleted', repr(e))
e.path = '/pp'
print('path-only-after-delete', repr(e))
`)
}

func TestPy315BaseExceptionGroupReprArgs(t *testing.T) {
	checkSameAsCPython315(t, `
def show(label, f):
    try:
        print(label, 'ok', repr(f()))
    except BaseException as e:
        print(label, 'err', type(e).__name__, str(e))

g = BaseExceptionGroup('eg', [ValueError(1)])
print('plain', repr(g))
g.args = ('eg',)
print('args1', repr(g))
g.args = ()
print('args0', repr(g))
g.args = ('eg', [ValueError(1)], 'extra')
print('args3', repr(g))
g.args = ('eg', (ValueError(1),))
print('tuplearg', repr(g))
h = BaseExceptionGroup('eg', [ValueError(1)])
h.args = ('eg', [ValueError(2), TypeError(3)])
print('listmutated', repr(h), repr(h.exceptions))
e = ExceptionGroup('eg', [ValueError(1)])
print('eg-sub', repr(e))
show('str-after-args0', lambda: str(g))
`)
}

func TestPy315SeqIterReentrancyAndExhaustion(t *testing.T) {
	checkSameAsCPython315(t, `
items = list('abcdefgh')
state = {'consumed': False}
holder = {}
class Seq:
    def __len__(self):
        return len(items)
    def __getitem__(self, i):
        if i >= len(items):
            raise IndexError
        if i == 0 and not state['consumed']:
            state['consumed'] = True
            for _ in range(5):
                next(holder['it'])
        return items[i]
s = Seq()
it = iter(s)
holder['it'] = it
print('first', next(it))
print('rest', list(it))

it2 = iter([1, 2])
list(it2)
it2.__setstate__(0)
print('exhausted setstate', list(it2))
print('lenhint', it2.__length_hint__())

it3 = iter([1, 2, 3])
next(it3)
it3.__setstate__(2)
print('setstate2', list(it3))
it4 = iter([1, 2, 3])
try:
    it4.__setstate__(100)
    print('setstate100', list(it4))
except BaseException as e:
    print('setstate100 err', type(e).__name__, str(e))
try:
    it4.__setstate__(1.5)
    print('setstate-float ok')
except BaseException as e:
    print('setstate-float err', type(e).__name__, str(e))
`)
}

func TestPy315TupleHashRecursion(t *testing.T) {
	checkSameAsCPython315(t, `
def build(n):
    t = ()
    for _ in range(n):
        t = (t,)
    return t
t = build(1000000)
try:
    h = hash(t)
    print('hash ok', type(h).__name__)
except RecursionError as e:
    print('hash recursion', str(e).endswith('while hashing a tuple'))
print('after', hash((1, 2)) == hash((1, 2)))
`)
}

func TestPy315ODictCopyMutation(t *testing.T) {
	checkSameAsCPython315(t, `
from collections import OrderedDict

class Evil(OrderedDict):
    def __getitem__(self, key):
        if len(self) < 5:
            self['z'] = 99
        return super().__getitem__(key)
e = Evil()
e['a'] = 1
try:
    c = e.copy()
    print('evil copy ok', sorted(c))
except RuntimeError as ex:
    print('evil copy err', type(ex).__name__, str(ex))

state = {'armed': False}
class Key:
    def __init__(self, name, od):
        self.name = name
        self.od = od
    def __hash__(self):
        return 42
    def __eq__(self, other):
        if state['armed'] and isinstance(other, Key) and 'victim' in self.od:
            self.od.__delitem__('victim')
        return self is other
    def __repr__(self):
        return self.name
o = OrderedDict()
o['victim'] = 3
k1 = Key('k1', o)
o[k1] = 1
k2 = Key('k2', o)
o[k2] = 2
state['armed'] = True
try:
    c = o.copy()
    print('exact copy ok lens', len(c), len(o))
except RuntimeError as ex:
    print('exact copy err', type(ex).__name__, str(ex))

o2 = OrderedDict()
o2['x'] = 1
c2 = o2.copy()
print('clean copy', c2 == o2, type(c2).__name__)
`)
}

func TestPy315FloatDunderMessages(t *testing.T) {
	checkSameAsCPython315(t, `
import warnings, math

def factory():
    class Bad:
        def __float__(self):
            return 42
    return Bad
Bad = factory()
x = Bad()
try:
    math.floor(x)
    print('floor ok')
except TypeError as e:
    print('floor err', str(e))
try:
    math.fmod(x, 2.0)
    print('fmod ok')
except TypeError as e:
    print('fmod err', str(e))

def factory2():
    class MyFloat(float):
        pass
    class Sub:
        def __float__(self):
            return MyFloat(1.5)
    return Sub
Sub = factory2()
y = Sub()
with warnings.catch_warnings(record=True) as ws:
    warnings.simplefilter('always')
    r = math.floor(y)
    print('sub floor', r, len(ws), str(ws[0].message) if ws else '')

print('getformat-doc', "'unknown'" in float.__getformat__.__doc__)
print('getformat-double', float.__getformat__('double'))
`)
}

func TestPy315PercentFormatMessages(t *testing.T) {
	checkSameAsCPython315(t, `
def show(label, fmt, args):
    try:
        r = fmt % args
        print(label, 'ok', repr(r)[:60])
    except BaseException as e:
        print(label, 'err', type(e).__name__, str(e))

show('notenough0', '%d', ())
show('notenough1', '%d %d', (1,))
show('notenough-nontuple', '%d %d', 5)
show('notall', '%d', (1, 2))
show('notall3', '%d', (1, 2, 3))
show('notall-nontuple', '%s %s', 'ab')
show('notall-nonzero-required', '%d%d', (1, 2, 3))
show('d-str', '%d', ('x',))
show('d-str2', '%d %d', (1, 'x'))
show('x-str', '%x', ('x',))
show('f-str', '%f', ('x',))
show('c-str2', '%c', ('xy',))
show('c-int', '%c', ('x',))
show('c-type', '%c', ([],))
show('c-range', '%c', (0x110000,))
show('c-neg', '%c', (-1,))
show('key-nomap', '%(a)s', (1,))
show('key-nomap2', '%(a)s', 'abc')
show('incomplete-key', '%(a', {'a': 1})
show('incomplete', '%', ())
show('incomplete2', 'abc%', ())
show('unsupported', '%z', (1,))
show('unsupported-digit', '%1z', (1,))
show('unsupported-quote', "%'", (1,))
show('unsupported-nonalpha', '%\x01', (1,))
show('unsup-printable-nonascii', '%€', (1,))
show('unsup-nonprint-high', '%\U00010000', (1,))
show('widthtoobig', '%99999999999999999999d', (1,))
show('prectoobig', '%.99999999999999999999f', (1.5,))
show('star-noint', '%*d', ('x', 1))
show('star-noint2', '%.*f', ('x', 1.5))
show('star-key', '%(a)*d', {'a': 1})
show('prec-star-key', '%(a).*f', {'a': 1})
show('key-star', '%*(a)d', (5, 1))
show('mix-key-plain', '%(a)d %d', {'a': 1})
show('key-err', '%(a)d', {'a': 'x'})
show('key-c-err', '%(a)c', {'a': []})
show('c-key-range', '%(k)c', {'k': 0x110000})
show('pos-after-key', '%(a)d %z', {'a': 1})
show('stray-hl', '%h', ())
show('stray-end-width', '%5', (1,))
show('stray-end-prec', '%.5', (1,))
show('stray-end-star', '%*', (5, 1))
show('star-width-overflow', '%*d', (2**70, 1))
show('star-width-min', '%*d', (-2**63, 1))
show('star-prec-overflow', '%.*f', (2**70, 1.5))
show('star-nontuple', '%*f', 5)
show('star-ok', '%*f', (5, 1.5))
show('neg-width', '%*d', (-5, 1))
show('two-keys', '%(a)d %(b)d', {'a': 1, 'b': 2})
show('c-width', '%5c', ('x',))
show('c-width-int', '%5c', (120,))
show('c-unicode-max', '%c', (0x10ffff,))
show('percent-percent-args', '%%', (1,))

class Bad:
    def __float__(self):
        return 42
show('f-badfloat', '%f', (Bad(),))
show('f-badfloat-nt', '%f', Bad())
show('f-str-nt', '%f', 'x')
show('d-float', '%d', (1.9,))
`)
}
