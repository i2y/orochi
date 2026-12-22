package vm

// Tests of functoolsmodule.go: Python programs that use the _functools
// module run with orochi and with CPython 3.14, whose outputs must be the
// same. The runner (checkFunctoolsProgram) and the prelude
// (functoolsPrelude) also serve the tests of operatormodule.go and
// abcmodule.go.

import (
	"bytes"
	"fmt"
	"runtime/debug"
	"strings"
	"sync"
	"testing"
)

// functoolsStartupImports reports whether the start-up installs the import
// system, so that a program run by runOrochi imports the modules that the
// programs of these tests import.
var functoolsStartupImports = sync.OnceValue(func() bool {
	_, _, status := runOrochi("import _functools, _operator, _abc, _weakref, gc\n")
	return status == 0
})

// checkFunctoolsProgram runs src, which imports _functools, _operator or
// _abc, with orochi and with CPython 3.14 and fails the test when their
// standard output or error differ.
//
// orochi: the start-up does not install the import system yet (see the
// top of pylifecycle.go), so an import statement finds only the modules in
// sys.modules. Until it does, the orochi run starts an interpreter as the
// start-up does, puts the built-in modules _functools, _operator and _abc
// in sys.modules itself, with _weakref and gc, which the programs use to
// check weak references, and runs src as the -c command runs it; once the
// start-up imports them, the test is checkSameAsCPython's.
func checkFunctoolsProgram(t *testing.T, src string) {
	t.Helper()
	if functoolsStartupImports() {
		checkSameAsCPython(t, src)
		return
	}
	wantOut, wantErr, _ := runCPythonFull(t, src)
	gotOut, gotErr := runFunctoolsProgram(t, src)
	if gotOut != wantOut {
		t.Errorf("stdout differs:\n%s", lineDiff(gotOut, wantOut))
	}
	if gotErr != wantErr {
		t.Errorf("stderr differs:\n%s", lineDiff(gotErr, wantErr))
	}
}

// runFunctoolsProgram runs src in the __main__ module of a new interpreter
// whose sys.modules has _functools, _operator, _abc, _weakref and gc (see
// checkFunctoolsProgram), and returns what it wrote to the standard output
// and error. A panic of the interpreter fails the test.
func runFunctoolsProgram(t *testing.T, src string) (string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	var failure string
	func() {
		defer func() {
			if r := recover(); r != nil {
				failure = fmt.Sprintf("panic: %v\n%s", r, debug.Stack())
			}
		}()
		var config PyConfig
		PyConfig_InitIsolatedConfig(&config)
		config.Stdin = strings.NewReader("")
		config.Stdout = &stdout
		config.Stderr = &stderr
		config.WriteBytecode = 0
		ts, status := Py_InitializeFromConfig(&config)
		if _PyStatus_EXCEPTION(status) {
			failure = fmt.Sprintf("start-up: %s: %s\n%s", status.Func, status.ErrMsg, stderr.String())
			return
		}
		for _, m := range []struct {
			name string
			init func(*ThreadState) Value
		}{
			{"_functools", PyInit__functools},
			{"_operator", PyInit__operator},
			{"_abc", PyInit__abc},
			{"_weakref", PyInit__weakref},
			{"gc", PyInit_gc},
		} {
			mod := m.init(ts)
			if mod.IsNULL() || _PyImport_SetModuleString(ts, m.name, mod) < 0 {
				failure = fmt.Sprintf("module %s: %s", m.name, formatExceptionForPanic(ts))
				return
			}
		}
		PyRun_SimpleStringFlags(ts, []byte(src), nil)
		Py_FinalizeEx(ts)
	}()
	if failure != "" {
		t.Fatalf("%s\nstdout:\n%s\nstderr:\n%s", failure, stdout.String(), stderr.String())
	}
	return stdout.String(), stderr.String()
}

// functoolsPrelude starts each program: mask(s) masks the addresses in
// reprs (" at 0x?"), and show(label, f) prints repr(f()), or the type and
// message of the exception f raises.
const functoolsPrelude = `import sys

def mask(s):
    out = []
    i = 0
    while True:
        j = s.find(' at 0x', i)
        if j < 0:
            out.append(s[i:])
            return ''.join(out)
        k = j + 6
        while k < len(s) and s[k] in '0123456789abcdef':
            k += 1
        out.append(s[i:j] + ' at 0x?')
        i = k

def show(label, f):
    try:
        r = f()
    except Exception as e:
        print(label, '->', type(e).__name__ + ':', mask(str(e)))
    else:
        print(label, '->', mask(repr(r)))

def describe(obj, names):
    # The kind, docstring and text signature of each attribute of obj.
    for name in names:
        m = getattr(obj, name)
        print(name, type(m).__name__, repr(m.__doc__), repr(getattr(m, '__text_signature__', '?')))
`

// TestFunctoolsModule compares the module, its types and their
// attributes, docstrings and text signatures.
func TestFunctoolsModule(t *testing.T) {
	checkFunctoolsProgram(t, functoolsPrelude+`
import _functools
from _functools import partial, reduce, cmp_to_key, Placeholder, _PlaceholderType, _lru_cache_wrapper
print(_functools.__name__, repr(_functools.__doc__))
print(dir(_functools))
KeyWrapper = type(cmp_to_key(None))
for tp in (partial, _PlaceholderType, _lru_cache_wrapper, KeyWrapper):
    print(tp, tp.__name__, tp.__qualname__, tp.__module__, tp.__mro__)
    print(repr(tp.__doc__), repr(getattr(tp, '__text_signature__', '?')))
    print(tp.__basicsize__, tp.__itemsize__, tp.__weakrefoffset__, tp.__dictoffset__)
    # orochi: the types are static types (see functoolsmodule.go), whose
    # dicts lack the __module__ of CPython's heap types and the slot
    # wrappers of their Py_tp_getattro and Py_tp_setattro slots.
    print(sorted(k for k in tp.__dict__ if k not in ('__doc__', '__module__', '__getattribute__', '__setattr__', '__delattr__')))
describe(_functools, ['reduce', 'cmp_to_key'])
describe(partial, ['__reduce__', '__setstate__', '__class_getitem__', '__get__', '__call__', '__repr__', '__new__'])
describe(_PlaceholderType, ['__reduce__', '__repr__', '__new__'])
describe(_lru_cache_wrapper, ['cache_info', 'cache_clear', '__reduce__', '__copy__', '__deepcopy__', '__get__', '__call__'])
describe(KeyWrapper, ['__call__', '__lt__', '__hash__'])
for tp, names in ((partial, ('func', 'args', 'keywords', '__vectorcalloffset__', '__dict__')),
                  (KeyWrapper, ('obj',)), (_lru_cache_wrapper, ('__dict__',))):
    for name in names:
        d = tp.__dict__[name]
        print(tp.__name__, name, type(d).__name__, repr(d.__doc__))
print(partial.__hash__ is object.__hash__, KeyWrapper.__hash__)
print(partial[int], partial.__class_getitem__(str))
show('partial.x = 3', lambda: setattr(partial, 'x', 3))
show('KeyWrapper()', lambda: KeyWrapper())
show('_PlaceholderType(1)', lambda: _PlaceholderType(1))
show('_PlaceholderType(a=1)', lambda: _PlaceholderType(a=1))
show('subclass _PlaceholderType', lambda: type('X', (_PlaceholderType,), {}))
show('subclass KeyWrapper', lambda: type('X', (KeyWrapper,), {}))
show('subclass _lru_cache_wrapper', lambda: type('X', (_lru_cache_wrapper,), {}))
class P(partial):
    pass
print(P.__mro__, P.__weakrefoffset__ != 0, P.__dictoffset__ != 0)
print(Placeholder, repr(Placeholder), _PlaceholderType() is Placeholder, type(Placeholder) is _PlaceholderType)
print(Placeholder.__reduce__(), bool(Placeholder), Placeholder == Placeholder)

import _weakref
def f():
    pass
for obj in (partial(f), P(f), _lru_cache_wrapper(f, 1, False, tuple), cmp_to_key(f)(1), Placeholder):
    show('weakref ' + type(obj).__name__, lambda: _weakref.ref(obj)() is obj)
`)
}

// TestFunctoolsPartial compares partial objects: calls, keywords,
// flattening of nested partials, placeholders, their errors, repr with its
// recursion guard, __reduce__ and __setstate__, the instance dict and
// partial as a method descriptor.
func TestFunctoolsPartial(t *testing.T) {
	checkFunctoolsProgram(t, functoolsPrelude+`
from _functools import partial, Placeholder as PH

def f(*args, **kw):
    return args, kw

p = partial(f, 1, 2, a=3)
print(p(4, b=5), p.func is f, p.args, p.keywords, mask(repr(p)))
print(p(), p(a=9), p(*range(3), **{'c': 1}))
q = partial(p, 6, c=7)
print(q.func is f, q.args, q.keywords, q(8, a=0))
show('repr q', lambda: q)
print(partial(f)(), partial(f, a=1)(a=2), partial(f, 'x')('y', z=1))
show('partial()', lambda: partial())
show('partial(1)', lambda: partial(1))
show('partial(func=f)', lambda: partial(func=f))
show('partial(f, 1, PH)', lambda: partial(f, 1, PH))
show('partial(f, PH)', lambda: partial(f, PH))
show('partial(f, a=PH)', lambda: partial(f, a=PH))
show('partial(f, PH, PH, 1, PH, 2)', lambda: partial(f, PH, PH, 1, PH, 2))

r = partial(f, PH, 2, PH, 4)
print(r.args, mask(repr(r)), r(1, 3), r(1, 3, 5, k=6))
show('r()', lambda: r())
show('r(1)', lambda: r(1))
s = partial(r, 'a')
print(s.func is f, s.args, s('b'), mask(repr(s)))
s2 = partial(r, 'a', 'b', 'c')
print(s2.func is f, s2.args, s2())
s3 = partial(r, PH, 'b')
print(s3.args, s3('a'))
show('partial(r, PH)', lambda: partial(r, PH))
show('partial(r, PH, PH)', lambda: partial(r, PH, PH))
s4 = partial(partial(f, PH, PH, 3), 1)
print(s4.args, s4(2), mask(repr(s4)))

class Sub(partial):
    pass

t1 = Sub(partial(f, 1), 2)
t2 = partial(Sub(f, 1), 2)
print(type(t1).__name__, t1.func is f, t1.args, type(t2).__name__, t2.func is f, t2.args)
show('repr Sub', lambda: t1)
u = partial(f, 1)
u.attr = 'x'
v = partial(u, 2)
print(v.func is u, v.args, v(), u.__dict__, v.__dict__)
print(sorted(vars(u)))
u.__dict__ = {'y': 1}
print(u.y, u.__dict__)
show('u.__dict__ = 1', lambda: setattr(u, '__dict__', 1))
show('del u.__dict__', lambda: delattr(u, '__dict__'))
show('u.func = 1', lambda: setattr(u, 'func', 1))
show('u.args = 1', lambda: setattr(u, 'args', 1))
show('del u.keywords', lambda: delattr(u, 'keywords'))

# The keyword arguments of the call replace those of the partial; their
# dict is a copy.
kw = {'a': 1}
w = partial(f, **kw)
kw['b'] = 2
print(w.keywords, w(a=2), w(c=3), w.keywords)
show('w(**{1: 2})', lambda: w(**{1: 2}))

# repr and its recursion guard.
class R:
    def __repr__(self):
        return 'R()'
x = partial(f, R(), 'é', k=R())
show('repr x', lambda: x)
y = partial(f)
y.__setstate__((y, (y,), {'k': y}, None))
show('repr y', lambda: y)
print(y.func is y, y.args[0] is y, y.keywords['k'] is y)
z = partial(f, PH, 1)
show('repr z', lambda: z)

# __reduce__ and __setstate__.
p = partial(f, 1, a=2)
red = p.__reduce__()
print(red[0] is partial, red[1][0] is f, red[2][0] is f, red[2][1:])
p.attr = 3
print(p.__reduce__()[2][1:])
p2 = partial(f)
p2.__setstate__((f, (5,), {'k': 6}, {'d': 7}))
print(p2.args, p2.keywords, p2.d, p2(), mask(repr(p2)))
p2.__setstate__((f, (5,), None, None))
print(p2.args, p2.keywords, p2.__dict__)
show('setstate list args', lambda: p2.__setstate__((f, [5, 6], {}, None)))
class T(tuple):
    pass
p2.__setstate__((f, T((7,)), {}, None))
print(type(p2.args).__name__, p2.args)
class Dct(dict):
    pass
p2.__setstate__((f, (), Dct(a=1), None))
print(type(p2.keywords).__name__, p2.keywords)
p2.__setstate__((f, (PH, 1), {}, None))
print(p2.args, p2('a'))
show('setstate 1', lambda: p2.__setstate__(1))
show('setstate ()', lambda: p2.__setstate__(()))
show('setstate (f, (), {})', lambda: p2.__setstate__((f, (), {})))
show('setstate not callable', lambda: p2.__setstate__((1, (), {}, None)))
show('setstate args not tuple', lambda: p2.__setstate__((f, 1, {}, None)))
show('setstate kw not dict', lambda: p2.__setstate__((f, (), 1, None)))
show('setstate trailing PH', lambda: p2.__setstate__((f, (1, PH), {}, None)))
show('setstate dict 1', lambda: p2.__setstate__((f, (), {}, 1)))
print(p2.args, p2.keywords)

# partial is a method descriptor.
class C:
    m = partial(f, 'm')
    def __repr__(self):
        return 'C()'
c = C()
print(C.m is C.__dict__['m'], c.m(1), type(c.m).__name__)
print(C.__dict__['m'].__get__(None, C) is C.__dict__['m'], C.__dict__['m'].__get__(c)(2))

# Calls through tp_call and vectorcall agree.
g = partial(f, 1, k=1)
print(g(2, k=2), g(*[2], **{'k': 2}), partial.__call__(g, 3))
show('partial.__call__(1)', lambda: partial.__call__(1))
class Fail:
    def __call__(self, *args, **kw):
        raise ValueError(args, kw)
show('fail', lambda: partial(Fail(), 1)(2, a=3))
`)
}

// TestFunctoolsReduce compares reduce with and without its initial value,
// as a keyword too, and its errors.
func TestFunctoolsReduce(t *testing.T) {
	checkFunctoolsProgram(t, functoolsPrelude+`
from _functools import reduce

def add(a, b):
    return a + b

def pair(a, b):
    return (a, b)

show('add', lambda: reduce(add, [1, 2, 3, 4]))
show('add initial', lambda: reduce(add, [1, 2, 3, 4], 10))
show('pair', lambda: reduce(pair, 'abcd'))
show('pair initial', lambda: reduce(pair, 'abcd', 'z'))
show('pair initial kw', lambda: reduce(pair, 'ab', initial='z'))
show('pair initial None', lambda: reduce(pair, 'ab', None))
show('one item', lambda: reduce(pair, [5]))
show('empty initial', lambda: reduce(pair, [], 7))
show('empty', lambda: reduce(pair, []))
show('empty iterator', lambda: reduce(pair, iter([])))
show('not iterable', lambda: reduce(pair, 1))
show('no args', lambda: reduce())
show('one arg', lambda: reduce(pair))
show('too many', lambda: reduce(pair, [], 1, 2))
show('bad keyword', lambda: reduce(pair, [], init=1))
show('function keyword', lambda: reduce(function=pair, iterable=[]))
show('initial twice', lambda: reduce(pair, [], 1, initial=2))
show('not callable', lambda: reduce(1, [1, 2]))
show('not callable one item', lambda: reduce(1, [1]))
show('raises', lambda: reduce(lambda a, b: 1 / 0, [1, 2]))

def gen():
    yield 1
    yield 2
    raise KeyError('gen')

show('iterator raises', lambda: reduce(add, gen()))
show('range', lambda: reduce(add, range(100)))
show('tuples', lambda: reduce(add, [(1,), (2,), (3,)]))

# The function may keep the tuple of the arguments it is called with.
kept = []
def keep(*args):
    kept.append(args)
    return len(kept)
print(reduce(keep, 'abc'), kept)
print(reduce.__name__, reduce.__qualname__, reduce.__module__)
`)
}

// TestFunctoolsCmpToKey compares cmp_to_key, its key objects (KeyWrapper)
// and their comparisons and errors.
func TestFunctoolsCmpToKey(t *testing.T) {
	checkFunctoolsProgram(t, functoolsPrelude+`
from _functools import cmp_to_key

def cmp(a, b):
    return (a > b) - (a < b)

K = cmp_to_key(cmp)
print(sorted([5, 3, 1, 4, 2], key=K), sorted('hello', key=cmp_to_key(lambda a, b: cmp(b, a))))
show('repr K', lambda: K)
k1, k2 = K(1), K(2)
print(k1 < k2, k1 <= k2, k1 == k2, k1 != k2, k1 > k2, k1 >= k2, k1.obj, k2.obj)
print(K(3) == K(3), K(3) < K(3), K(3) <= K(3))
show('K(obj=5).obj', lambda: K(obj=5).obj)
show('K()', lambda: K())
show('K(1, 2)', lambda: K(1, 2))
show('K(x=1)', lambda: K(x=1))
show('hash', lambda: hash(k1))
show('k1 < 1', lambda: k1 < 1)
show('1 < k1', lambda: 1 < k1)
show('k1 == 1', lambda: k1 == 1)
k1.obj = 'x'
print(k1.obj)
del k1.obj
print(k1.obj)
show('k1 < k2', lambda: k1 < k2)
del k1.obj
show('cmp_to_key()', lambda: cmp_to_key())
show('cmp_to_key(mycmp=cmp)', lambda: cmp_to_key(mycmp=cmp)(1) < cmp_to_key(mycmp=cmp)(2))
show('cmp_to_key(cmp, cmp)', lambda: cmp_to_key(cmp, cmp))
show('cmp_to_key(cmp=cmp)', lambda: cmp_to_key(cmp=cmp))

# The comparison compares the result of the function with 0.
show('str result', lambda: cmp_to_key(lambda a, b: 'x')(1) < cmp_to_key(lambda a, b: 'x')(2))
class Res:
    def __lt__(self, other):
        return ('lt', other)
    def __eq__(self, other):
        return ('eq', other)
    def __ge__(self, other):
        raise ValueError('ge')
KR = cmp_to_key(lambda a, b: Res())
show('Res <', lambda: KR(1) < KR(2))
show('Res ==', lambda: KR(1) == KR(2))
show('Res >=', lambda: KR(1) >= KR(2))
show('raises', lambda: cmp_to_key(lambda a, b: 1 / 0)(1) < cmp_to_key(lambda a, b: 1 / 0)(2))
# Keys of two cmp_to_key calls compare with the function of the left one.
KA = cmp_to_key(lambda a, b: -1)
KB = cmp_to_key(lambda a, b: 1)
print(KA(1) < KB(2), KB(1) < KA(2))
show('not callable', lambda: cmp_to_key(1)(1) < cmp_to_key(1)(2))
print(type(k1).__name__, type(k1).__qualname__, type(k1).__module__)
`)
}

// TestFunctoolsLRUCache compares _lru_cache_wrapper: the bounded,
// unbounded and uncached variants, the keys of typed and keyword calls,
// cache_info and cache_clear, its methods and errors, and calls that change
// the cache while it works.
func TestFunctoolsLRUCache(t *testing.T) {
	checkFunctoolsProgram(t, functoolsPrelude+`
from _functools import _lru_cache_wrapper as lru

def CacheInfo(*args):
    return args

calls = []
def g(x, y=0, *args, **kw):
    calls.append((x, y, args, kw))
    return (x, y, args, kw)

def run(maxsize, typed, seq):
    del calls[:]
    w = lru(g, maxsize, typed, CacheInfo)
    out = []
    for args, kw in seq:
        out.append(w(*args, **kw))
    print(maxsize, typed, w.cache_info(), len(calls), calls)
    return w

SEQ = [((1,), {}), ((2,), {}), ((1,), {}), ((3,), {}), ((1,), {}), ((2,), {}),
       ((1.0,), {}), ((1, 0), {}), ((1,), {'y': 0}), ((1,), {'y': 0}), (('a',), {}), (('a',), {}),
       ((True,), {}), ((1, 2, 3), {}), ((1, 2, 3), {}), ((1,), {'z': 1, 'y': 2}),
       ((1,), {'y': 2, 'z': 1}), ((1,), {'y': 2, 'z': 1}), ((1.0,), {'y': 2, 'z': 1})]
for maxsize in (0, 1, 2, 3, 100, None, -1, -100):
    for typed in (False, True):
        run(maxsize, typed, SEQ)

w = run(2, False, [((1,), {}), ((2,), {}), ((1,), {}), ((3,), {})])
w.cache_clear()
print(w.cache_info())
w(1)
w(1)
print(w.cache_info())
w = run(None, False, [((1,), {}), ((1,), {})])
w.cache_clear()
print(w.cache_info())
w(1)
print(w.cache_info())
w = run(0, False, [((1,), {}), ((1,), {})])
w.cache_clear()
print(w.cache_info())

class BoolMax:
    def __index__(self):
        return 2
print(lru(g, True, False, CacheInfo).cache_info(), lru(g, BoolMax(), False, CacheInfo).cache_info())
print(lru(g, 1, 'yes', CacheInfo)(1, 2), lru(g, 1, [], CacheInfo).cache_info())
show('lru()', lambda: lru())
show('lru(g)', lambda: lru(g))
show('lru(1, ...)', lambda: lru(1, 1, False, CacheInfo))
show('maxsize str', lambda: lru(g, 'x', False, CacheInfo))
show('maxsize float', lambda: lru(g, 1.5, False, CacheInfo))
show('maxsize big', lambda: lru(g, 2 ** 100, False, CacheInfo))
show('maxsize -big', lambda: lru(g, -2 ** 100, False, CacheInfo).cache_info())
show('keywords', lambda: lru(user_function=g, maxsize=1, typed=False, cache_info_type=CacheInfo).cache_info())
class BadBool:
    def __bool__(self):
        raise ValueError('bool')
show('typed raises', lambda: lru(g, 1, BadBool(), CacheInfo))
show('cache_info_type raises', lambda: lru(g, 1, False, 1).cache_info())
show('unhashable', lambda: lru(g, 2, False, CacheInfo)([1]))
show('unhashable kw', lambda: lru(g, 2, False, CacheInfo)(1, k=[1]))
show('unhashable unbounded', lambda: lru(g, None, False, CacheInfo)([1]))
show('unhashable uncached', lambda: lru(g, 0, False, CacheInfo)([1]))

def boom(x):
    raise ValueError(x)
for maxsize in (0, 1, None):
    b = lru(boom, maxsize, False, CacheInfo)
    show('boom', lambda: b(1))
    show('boom', lambda: b(1))
    print(b.cache_info())

# The methods and the instance dict.
w = lru(g, 2, False, CacheInfo)
print(w.__copy__() is w, w.__deepcopy__({}) is w)
show('w.__deepcopy__()', lambda: w.__deepcopy__())
show('w.__reduce__()', lambda: w.__reduce__())
w.__qualname__ = 'g.qual'
print(w.__reduce__(), w.__dict__)
w.__dict__ = {'a': 1}
print(w.a, vars(w))
show('w.__dict__ = 1', lambda: setattr(w, '__dict__', 1))
show('w.cache_info(1)', lambda: w.cache_info(1))
show('repr', lambda: w)

# _lru_cache_wrapper is a method descriptor.
class C:
    m = lru(g, 2, False, CacheInfo)
    def __repr__(self):
        return 'C()'
c = C()
print(C.m is C.__dict__['m'], type(c.m).__name__, c.m(1), c.m(1), C.m.cache_info())
print(C.__dict__['m'].__get__(None, C) is C.__dict__['m'])

# Recursive calls fill the cache while the outer calls run.
def fib(n):
    return n if n < 2 else wfib(n - 1) + wfib(n - 2)
for maxsize in (None, 0, 1, 2, 10):
    wfib = lru(fib, maxsize, False, CacheInfo)
    print(maxsize, wfib(20), wfib.cache_info())

# The user function adds the key it is called with, and others, to the
# cache.
def again(x):
    depth[0] += 1
    if depth[0] < 3:
        wa(x)
        wa(x + 100)
    return (x, depth[0])
for maxsize in (None, 1, 2, 5):
    depth = [0]
    wa = lru(again, maxsize, False, CacheInfo)
    print(maxsize, wa(0), wa(0), wa(100), wa(1), wa(0), wa.cache_info())

# The user function clears the cache.
def clearing(x):
    wc.cache_clear()
    return x * 2
for maxsize in (None, 1, 2):
    wc = lru(clearing, maxsize, False, CacheInfo)
    print(maxsize, wc(1), wc(2), wc(1), wc.cache_info())

# Keys whose __eq__ clears the cache while the cache looks them up: the
# key in the cache is the one whose __eq__ the lookup calls.
class Key:
    def __init__(self, v, clear=False):
        self.v = v
        self.clear = clear
    def __hash__(self):
        return 1
    def __eq__(self, other):
        if self.clear:
            wk.cache_clear()
        return isinstance(other, Key) and self.v == other.v
    def __repr__(self):
        return 'Key(%r)' % (self.v,)
def ident(k):
    return k
for maxsize in (None, 1, 2, 3):
    wk = lru(ident, maxsize, False, CacheInfo)
    print(maxsize, wk(Key(1)), wk(Key(2)), wk(Key(1)), wk.cache_info())
    print(maxsize, wk(Key(3, True)), wk(Key(3)), wk(Key(4)), wk(Key(3)), wk.cache_info())
    print(maxsize, wk(Key(5, True)), wk(Key(5, True)), wk(Key(5)), wk.cache_info())

class BadHash:
    def __hash__(self):
        raise ValueError('hash')
for maxsize in (None, 0, 1):
    wb = lru(ident, maxsize, False, CacheInfo)
    show('bad hash', lambda: wb(BadHash()))
    print(wb.cache_info())

class BadEq:
    def __hash__(self):
        return 1
    def __eq__(self, other):
        raise ValueError('eq')
for maxsize in (None, 1, 2):
    we = lru(ident, maxsize, False, CacheInfo)
    show('first', lambda: we(BadEq()) is not None)
    show('second', lambda: we(BadEq()))
    print(we.cache_info())
`)
}

// TestFunctoolsPartialCallReentrant changes a partial from the __eq__ of a
// keyword in the merge of the keywords, for a function that had no __call__
// when the partial was made, whose calls take another way.
func TestFunctoolsPartialCallReentrant(t *testing.T) {
	checkChildProgram(t, `
from functools import partial, Placeholder as P
class A:
    def __call__(self, *args, **kwargs): return args, kwargs
class K(str):
    armed = None
    __hash__ = str.__hash__
    def __eq__(self, other):
        f, K.armed = K.armed, None
        if f: f()
        return str.__eq__(self, other)
call = A.__call__
def no_call(): del A.__call__
def make(*args):
    K.armed = no_call
    p = partial(partial(A(), x=1), *args, **{K('x'): 2})
    A.__call__ = call
    return p
for args, new in ((P, 1), (P, P, P, 1)), ((1,), (P, P, 1)), ((P, 2), ()):
    p = make(*args)
    print(p('a'))
    K.armed = lambda: p.__setstate__((len, new, {'x': 3}, None))
    print(p('a', 'b', **{K('x'): 5}))
`, `(('a', 1), {'x': 2})
(('a', 1, 'b'), {'x': 5})
((1, 'a'), {'x': 2})
((1, 'a', 'b'), {'x': 5})
(('a', 2), {'x': 2})
(('a', 2, 'b'), {'x': 5})
`)
}

// TestFunctoolsPartialSetstateTuple gives partial.__setstate__ a tuple whose
// __iter__ has other items than the tuple: they are the arguments, and their
// placeholders count. CPython counts those of the tuple and reads past the
// end of the arguments.
func TestFunctoolsPartialSetstateTuple(t *testing.T) {
	checkChildProgram(t, `
from functools import partial, Placeholder as P
def g(*args): return args
class T(tuple):
    def __iter__(self): return iter(self.items)
def t(new, items, *args):
    p = partial(g)
    a = T(new)
    a.items = items
    try:
        p.__setstate__((g, a, None, None))
        print(p(*args), end=' ')
    except Exception as e: print(type(e).__name__, e, end=' ')
    print(type(p.args).__name__, len(p.args))
t((P, 1), (P, P, 1), 5)
t((P, 1), (P, P, 1), 5, 6)
t((P, 1), (P, P, 1), 5, 6, 7)
t((P, P, 1), (1,), 5)
t((1, 2), (1, 2, P), 5)
t((1, P), (P, 2), 5)
t((1, 2), 5)
`, `TypeError missing positional arguments in 'partial' call; expected at least 2, got 1 tuple 3
(5, 6, 1) tuple 3
(5, 6, 1, 7) tuple 3
(1, 5) tuple 1
TypeError trailing Placeholders are not allowed tuple 0
(5, 2) tuple 2
TypeError 'int' object is not iterable tuple 0
`)
}
