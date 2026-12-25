package vm

import "testing"

// TestDeepNests makes nests of 100,000 objects of the builtin types that hold
// another object, and has each type do what asks the object that it holds. With
// a stack of at most 32 MB, a function that calls itself for the held object
// and does not look at the depth ends the process. Every line has the type of
// each result, or of the exception.
func TestDeepNests(t *testing.T) {
	stdout, stderr := runOrochiInChild(t, 32<<20, `
import abc, sys
N = 100000
def nest(f, x, n=N):
    for i in range(n): x = f(x)
    return x
def show(*fs):
    for f in fs:
        try: r = type(f())
        except BaseException as e: r = type(e)
        print('', r.__name__, end='')
def go():
    import types, functools, weakref, pickle, io, typing, collections, operator, itertools
    if case == 'static': x = nest(staticmethod, len); show(lambda: x.__isabstractmethod__, lambda: x(''), lambda: x.__doc__, lambda: x.__wrapped__)
    if case == 'class': x = nest(classmethod, len); show(lambda: x.__isabstractmethod__, lambda: x.__get__(1), lambda: x.__doc__)
    if case == 'prop': x = nest(property, len); show(lambda: x.__isabstractmethod__, lambda: x.__get__(1), lambda: x.__name__, lambda: x.__doc__)
    if case == 'abstract':
        x = nest(staticmethod, len); show(lambda: abc.ABCMeta('A', (), {'f': x}))
    if case == 'alias':
        T = typing.TypeVar('T'); x = nest(lambda x: list[x], T); show(lambda: x.__parameters__, lambda: x[int], lambda: hash(x), lambda: repr(x), lambda: x == x[int], lambda: isinstance(1, x), lambda: x.__mro_entries__)
    if case == 'aliasorigin':
        x = nest(lambda x: types.GenericAlias(x, int), list); show(lambda: x(), lambda: x.append, lambda: x.__doc__, lambda: iter(x), lambda: dir(x), lambda: x.__mro_entries__(()), lambda: issubclass(int, x), lambda: x.__origin__, lambda: type('A', (x,), {}))
    if case == 'union':
        T = typing.TypeVar('T'); x = nest(lambda x: list[x] | None, T); show(lambda: x.__parameters__, lambda: x[int], lambda: hash(x), lambda: x == x[T], lambda: isinstance(1, x), lambda: repr(x))
    if case == 'picklebuf': x = nest(pickle.PickleBuffer, b'abc'); show(lambda: bytes(x), lambda: x.raw(), lambda: x.release())
    if case == 'memview': x = nest(memoryview, b'abc'); show(lambda: bytes(x), lambda: hash(x), lambda: x == b'abc', lambda: x.release())
    if case == 'mproxy':
        x = nest(types.MappingProxyType, {1: 2}); show(lambda: len(x), lambda: x[1], lambda: 1 in x, lambda: iter(x), lambda: reversed(x), lambda: x.keys(), lambda: x.get(1), lambda: x.copy(), lambda: x | {}, lambda: hash(x), lambda: repr(x), lambda: str(x), lambda: x == x.copy(), lambda: bool(x), lambda: dict(x), lambda: x.items())
    if case == 'ref':
        class R(weakref.ref): pass
        keep = [R]
        def f(x): keep.append(x); return R(x)
        x = nest(f, R); y = nest(f, R); show(lambda: hash(x), lambda: x == y, lambda: x(), lambda: repr(x), lambda: x < y)
    if case == 'partial':
        class P(functools.partial): pass
        def f(x): r = P(len); r.__setstate__((x, (), {}, None)); return r
        x = nest(f, len); show(lambda: x(''), lambda: repr(x), lambda: x.func, lambda: x.__get__(1))
    if case == 'method':
        x = nest(lambda f: types.MethodType(f, 1), len); show(lambda: x(), lambda: x.__doc__, lambda: x.__name__, lambda: hash(x), lambda: x == x, lambda: repr(x), lambda: x.__reduce__(), lambda: x.__qualname__)
    if case == 'methodself':
        x = nest(lambda s: types.MethodType(len, s), 1); y = nest(lambda s: types.MethodType(len, s), 1); show(lambda: hash(x), lambda: x == y, lambda: repr(x), lambda: x())
    if case == 'group':
        x = nest(lambda e: ExceptionGroup('a', [e]), ValueError(1)); show(lambda: x.split(ValueError), lambda: x.subgroup(TypeError), lambda: str(x), lambda: repr(x), lambda: x.derive([x]))
        def star():
            try: raise x
            except* ValueError: pass
        show(star)
    if case == 'context':
        def f(e): r = ValueError(); r.__context__ = e; return r
        x = nest(f, ValueError(1)); y = nest(f, ValueError(1))
        def r():
            try: raise x
            except ValueError: raise y
        show(r)
    if case == 'buffered':
        class Raw(io.RawIOBase):
            pass
        def f(x):
            r = Any(); r.x = x
            return io.BufferedReader(r)
        class Any(io.RawIOBase):
            def readable(self): return True
            def __getattribute__(self, n):
                if go_deep and n in names: return getattr(object.__getattribute__(self, 'x'), n)
                return object.__getattribute__(self, n)
        go_deep = False
        names = ('closed', 'flush', 'close', 'seekable', 'fileno', 'isatty', 'tell', 'name', 'mode', 'read', 'readinto')
        x = nest(f, io.BufferedReader(io.FileIO(0, closefd=False)), 20000); go_deep = True
        show(lambda: x.closed, lambda: x.flush(), lambda: x.seekable(), lambda: x.fileno(), lambda: x.isatty(), lambda: x.name, lambda: x.mode, lambda: repr(x), lambda: x.read(1), lambda: x.close())
    if case == 'cmpkey':
        K = functools.cmp_to_key(lambda a, b: 0); x = nest(K, 1); y = nest(K, 1); show(lambda: x < y, lambda: x == y)
    if case == 'slicey': x = nest(lambda s: slice(s, None), 1); y = nest(lambda s: slice(s, None), 1); show(lambda: hash(x), lambda: x == y, lambda: repr(x), lambda: x.indices(3))
    if case == 'template':
        from string.templatelib import Interpolation, Template
        x = nest(lambda v: Interpolation(v), 1); show(lambda: repr(x), lambda: repr(Template(x)))
    if case == 'getters':
        x = nest(lambda f: operator.attrgetter('a'), 1); show(lambda: repr(x))
        y = nest(lambda k: operator.itemgetter(k), 1); show(lambda: repr(y), lambda: y.__reduce__())
    if case == 'views':
        d = {}
        for i in range(N): d = {1: d.values()}
        show(lambda: repr(d.values()), lambda: d.items() == {1: d}.items(), lambda: d == {1: d.values()})
    if case == 'odict':
        x = nest(lambda d: collections.OrderedDict(a=d), 1); y = nest(lambda d: collections.OrderedDict(a=d), 1); show(lambda: x == y, lambda: repr(x), lambda: x != y)
    if case == 'dd':
        x = nest(lambda d: collections.defaultdict(None, a=d), 1); y = nest(lambda d: collections.defaultdict(None, a=d), 1); show(lambda: x == y, lambda: repr(x), lambda: x.copy())
    if case == 'simplens':
        x = nest(lambda d: types.SimpleNamespace(a=d), 1); y = nest(lambda d: types.SimpleNamespace(a=d), 1); show(lambda: x == y, lambda: repr(x))
    if case == 'deque':
        D = collections.deque; x = nest(lambda d: D([d]), 1); y = nest(lambda d: D([d]), 1); show(lambda: x == y, lambda: repr(x), lambda: x < y)
    if case == 'dumps':
        import marshal, json
        x = nest(lambda d: [d], 1); show(lambda: marshal.dumps(x), lambda: json.dumps(x), lambda: pickle.dumps(x), lambda: str(x), lambda: sorted([x, x]), lambda: x == nest(lambda d: [d], 1), lambda: max(x, x), lambda: '%s' % x, lambda: f'{x}')
        t = nest(lambda d: (d,), 1); show(lambda: marshal.dumps(t), lambda: json.dumps(t), lambda: pickle.dumps(t), lambda: hash(t), lambda: isinstance(1, t), lambda: issubclass(int, t), lambda: {t: 1}, lambda: ''.startswith(t), lambda: sys.intern(t))
    if case == 'except':
        t = nest(lambda d: (d,), ValueError)
        def r():
            try: raise ValueError
            except t: return 1
        show(r)
    if case == 'elem':
        import xml.etree.ElementTree as E
        def f(e): r = E.Element('a'); r.append(e); return r
        import copy
        x = nest(f, E.Element('b')); show(lambda: list(x.iter('b')), lambda: x.find('.//b'), lambda: copy.deepcopy(x), lambda: x.__getstate__(), lambda: E.tostring(x), lambda: ''.join(x.itertext()), lambda: x.__sizeof__())
    if case == 'xmlparse':
        import xml.etree.ElementTree as E
        show(lambda: E.fromstring('<a>' * N + '</a>' * N))
    if case == 'loads':
        import json, marshal, ast, tomllib
        show(lambda: json.loads('[' * N + ']' * N), lambda: marshal.loads(b')\x01' * N + b'N'), lambda: ast.literal_eval('[' * N + ']' * N), lambda: compile('-' * N + '1', '', 'eval'), lambda: compile('a' + '.b' * N, '', 'eval'), lambda: compile('1' + '+1' * N, '', 'eval'), lambda: pickle.loads(b'(' * N + b't' * N + b'.'), lambda: __import__('re').compile('(' * N + ')' * N), lambda: tomllib.loads('a=' + '[' * N + ']' * N))
    if case == 'fmt':
        show(lambda: ('{:' + '{:' * N + '}' * N + '}').format(*[1] * 5), lambda: '{0[a]' * N, lambda: '{0' .format(1), lambda: ('{0' + '.a' * N + '}').format(1))
    if case == 'tee':
        x = itertools.tee([1], 1)[0]
        for i in range(N): x = itertools.tee(x, 2)[1]
        show(lambda: next(x))
    if case == 'typealias':
        x = nest(lambda v: typing.TypeAliasType('A', v), int); show(lambda: x.__value__, lambda: repr(x), lambda: x[int], lambda: x | None, lambda: x.__parameters__)
        T = typing.TypeVar('T'); y = nest(lambda v: tuple[v], T); show(lambda: y[int], lambda: y.__parameters__, lambda: iter(y))
    if case == 'typevar':
        x = nest(lambda v: typing.TypeVar('T', bound=v), int); show(lambda: x.__bound__, lambda: repr(x)); y = nest(lambda v: typing.TypeVar('T', default=v), int); show(lambda: y.has_default(), lambda: list[y][()], lambda: y.__default__)
    if case == 'lru':
        x = nest(lambda f: functools.lru_cache(maxsize=None)(f), len); show(lambda: x(''), lambda: x.__get__(1), lambda: x.__wrapped__, lambda: x.__name__)
    if case == 'proxy':
        class A:
            def __init__(self, x): self.x = x
            def __hash__(self): return 1
        def f(x): return weakref.proxy(x)
        show(lambda: nest(f, A(1)))
    if case == 'gc':
        import gc
        x = nest(lambda d: [d], 1); show(lambda: gc.collect(), lambda: gc.get_referents(x), lambda: gc.is_tracked(x), lambda: sys.getsizeof(x)); del x; show(lambda: gc.collect())
    if case == 'ctx':
        import contextvars
        c = contextvars.copy_context()
        f = len
        for i in range(N):
            f = functools.partial(contextvars.copy_context().run, f)
        show(lambda: f(''))
for case in 'static class prop abstract alias aliasorigin union picklebuf memview mproxy ref partial method methodself group context buffered cmpkey slicey template getters views odict dd simplens deque dumps except elem xmlparse loads fmt tee typealias typevar lru proxy gc ctx'.split():
    print(case, end=':')
    go()
    print()
sys.stdout.flush()
import os; os._exit(0) # the end of the interpreter closes the files one by one
`)
	const want = `
static: RecursionError RecursionError str staticmethod
class: RecursionError method str
prop: RecursionError TypeError RecursionError str
abstract: RecursionError
alias: RecursionError RecursionError RecursionError RecursionError RecursionError TypeError builtin_function_or_method
aliasorigin: RecursionError RecursionError RecursionError generic_alias_iterator RecursionError tuple TypeError GenericAlias TypeError
union: RecursionError RecursionError int RecursionError TypeError RecursionError
picklebuf: bytes memoryview NoneType
memview: bytes int bool NoneType
mproxy: RecursionError RecursionError RecursionError RecursionError RecursionError RecursionError RecursionError RecursionError RecursionError RecursionError RecursionError RecursionError RecursionError RecursionError RecursionError RecursionError
ref: RecursionError RecursionError R str TypeError
partial: RecursionError RecursionError P method
method: RecursionError RecursionError RecursionError RecursionError bool RecursionError RecursionError RecursionError
methodself: int bool RecursionError TypeError
group: RecursionError RecursionError str RecursionError ExceptionGroup RecursionError
context: ValueError
buffered: RecursionError RecursionError RecursionError RecursionError RecursionError RecursionError RecursionError RecursionError RecursionError RecursionError
cmpkey: bool bool
slicey: RecursionError RecursionError RecursionError TypeError
template: RecursionError RecursionError
getters: str RecursionError tuple
views: RecursionError bool bool
odict: RecursionError RecursionError RecursionError
dd: RecursionError RecursionError defaultdict
simplens: RecursionError RecursionError
deque: RecursionError RecursionError RecursionError
dumps: ValueError RecursionError RecursionError RecursionError list RecursionError list RecursionError RecursionError ValueError RecursionError RecursionError RecursionError RecursionError RecursionError RecursionError TypeError TypeError
except: TypeError
elem: list Element RecursionError dict RecursionError str int
xmlparse: Element
loads: RecursionError ValueError SyntaxError MemoryError RecursionError RecursionError tuple RecursionError RecursionError
fmt: ValueError str ValueError AttributeError
tee: int
typealias: TypeAliasType str TypeError Union tuple RecursionError RecursionError generic_alias_iterator
typevar: TypeVar str bool GenericAlias TypeVar
lru: RecursionError method _lru_cache_wrapper str
proxy: TypeError
gc: int list bool int int
ctx: RecursionError
`
	if stdout != want[1:] || stderr != "" {
		t.Errorf("stdout differs:\n%s\nstderr: %.2000s", lineDiff(stdout, want[1:]), stderr)
	}
}
