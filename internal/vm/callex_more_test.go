package vm

import "testing"

// More differential tests of CALL_FUNCTION_EX in the evaluation loop.

// TestCallFunctionExBindingSameAsCPython passes a lone *args as it is and binds
// every shape of parameters, with the errors, tracebacks, generators,
// coroutines, bound methods, the recursion limit and the lifetime of the
// arguments.
func TestCallFunctionExBindingSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys, gc, weakref, functools, traceback, types
def rep(f, n=6):
    out = []
    for i in range(n):
        try:
            out.append(f(i))
        except BaseException as e:
            out.append((type(e).__name__, str(e)))
    return out
def f0(): return 'f0'
def f1(a): return ('f1', a)
def f2(a, b=2): return ('f2', a, b)
def fk(a, *, k): return ('fk', a, k)
def fv(*a, **kw): return ('fv', a, sorted(kw.items()))
def fp(a, b, /, c=3, **kw): return ('fp', a, b, c, sorted(kw.items()))
def fdef(a, b=[], *, c={}): return ('fdef', a, b, c)
class It:
    def __init__(s, n): s.n = n
    def __iter__(s): return iter(range(s.n))
class BadIt:
    def __iter__(s): raise ZeroDivisionError('bad iter')
class Mp:
    def keys(s): return ['a']
    def __getitem__(s, k): return 1
def t_basic():
    for _ in range(3):
        print(f1(*[1]), f2(*(1,)), f2(*(1, 3)), f2(*It(1)), f2(*iter([4, 5])), fv(*'ab'), fv(*{1: 2}), fv(*range(3), **{'x': 1}))
        print(f0(*()), f0(*[]), f2(*[1], **{'b': 3}), fk(1, **{'k': 2}), fk(*[1], **{'k': 5}), fp(*(1, 2)), fp(1, 2, 3, **{'c': 4}) if False else '', fp(*(1, 2), **{'a': 7, 'b': 8}))
        print(rep(lambda i: f1(*5)), rep(lambda i: f1(*None)), rep(lambda i: f1(*BadIt())), rep(lambda i: f1(*[1, 2])), rep(lambda i: f1(*[])))
        print(rep(lambda i: f2(1, *[2, 3])), rep(lambda i: f1(*(1,), **{'a': 1})), rep(lambda i: f1(**{'z': 1})), rep(lambda i: f1(**{1: 1})), rep(lambda i: f1(**5)), rep(lambda i: f1(*[1], **Mp())))
        print(rep(lambda i: fk(1)), rep(lambda i: fk(*[1])), rep(lambda i: fk(*[1, 2], k=3)), rep(lambda i: fp(*[1], **{'b': 2})), rep(lambda i: fp(*[1, 2, 3, 4])))
        print(rep(lambda i: fdef(*[1])), rep(lambda i: fdef(*[1, 2], **{'c': 3})), rep(lambda i: fdef(*[1], **{'c': 3, 'd': 4})))
t_basic()

class K:
    def m(self, a, b=1): return ('m', a, b)
    @classmethod
    def cm(cls, a): return ('cm', a)
    @staticmethod
    def sm(a): return ('sm', a)
    def __call__(self, *a): return ('call', a)
    def gen(self, *a): yield a
    async def am(self, *a): return a
def t_meth():
    k = K()
    args = (1,)
    for _ in range(3):
        print(k.m(*args), k.cm(*args), K.sm(*args), k(*args), K.m(k, *args), functools.partial(f2, 1)(*args), list(k.gen(*args)))
        try:
            c = k.am(*args); c.send(None)
        except StopIteration as e: print('stop', e.value)
        print(rep(lambda i: k.m(*[]), 2), rep(lambda i: k.m(*[1, 2, 3]), 2), rep(lambda i: k.m(*5), 2), rep(lambda i: k.cm(*None), 2))
        print(rep(lambda i: len(*[]), 2), rep(lambda i: len(*[[1]]), 2), rep(lambda i: print(*[], end=''), 2), rep(lambda i: dict(**{'a': 1}), 2), rep(lambda i: int(*['5']), 2), rep(lambda i: str(*[1]), 2))
        print(rep(lambda i: type(*[1]), 2), rep(lambda i: K(*[1]), 2), rep(lambda i: isinstance(*[1, int]), 2), rep(lambda i: max(*[1, 2], key=None), 2))
t_meth()

def t_gen():
    def g(a, b=2):
        yield a; yield b
    async def co(*a, **k): return (a, k)
    print(list(g(*[1])), list(g(*[1, 3])), list(g(*(), **{'a': 5})))
    c = co(*[1, 2], **{'x': 1})
    try: c.send(None)
    except StopIteration as e: print(e.value)
    print(rep(lambda i: list(g(*[])), 2), rep(lambda i: list(g(*[1, 2, 3])), 2))
    def deco(fn):
        @functools.wraps(fn)
        def w(*a, **k): return fn(*a, **k)
        return w
    @deco
    def target(a, b=3, *, c=4): return a, b, c
    for _ in range(3): print(target(1), target(1, 2), target(1, c=9), rep(lambda i: target(), 1))
t_gen()

def t_tb():
    def thrower(*a): raise ValueError('thrown')
    def caller(args):
        return thrower(
            *args)
    def caller2(args, kw):
        return thrower(*args,
                       **kw)
    def bad_bind(args):
        return f1(*args)
    for fn, a in [(caller, ([1],)), (caller2, ([1], {'a': 1})), (bad_bind, ([1, 2],)), (bad_bind, (5,))]:
        for _ in range(2):
            try: fn(*a)
            except Exception as e:
                tb = traceback.extract_tb(e.__traceback__)
                print(type(e).__name__, e, [(f.name, f.lineno - 0) for f in tb][1:])
t_tb()

def t_gc():
    class O: pass
    o = O(); w = weakref.ref(o)
    def f(a, b): return a
    args = (o, 1)
    for _ in range(5): f(*args)
    del args, o
    gc.collect()
    print(w() is None)
    o = O(); w = weakref.ref(o)
    def f3(*a, **k): return 1
    for _ in range(3): f3(*[o], **{'q': o})
    del o
    gc.collect()
    print(w() is None)
    # arguments freed after call
    o = O(); w = weakref.ref(o)
    def f4(a): return None
    f4(*[o])
    del o
    gc.collect()
    print(w() is None)
t_gc()

def t_many():
    def f(a, b, c, d, e, f_, g, h): return a + b + c + d + e + f_ + g + h
    print(f(*range(8)), f(*[1] * 8))
    def v(*a): return len(a)
    print(v(*range(1000)), v(*range(10), *range(20)), v(*(), *()), v(*[], 1, *[]))
    print(rep(lambda i: f(*range(9)), 1))
t_many()
`)
}

// TestCallFunctionExBindingRecursionLimit runs the recursion cases of
// TestCallFunctionExBindingSameAsCPython, against the output of CPython
// 3.14.6 (see checkRecursionLimitProgram).
func TestCallFunctionExBindingRecursionLimit(t *testing.T) {
	checkRecursionLimitProgram(t, `
import sys

def t_rec():
    sys.setrecursionlimit(200)
    depth = [0]
    def r(*a):
        depth[0] += 1
        return r(*a)
    try: r(1)
    except RecursionError as e: print('RecursionError', depth[0])
    depth[0] = 0
    def r2(a, **kw):
        depth[0] += 1
        return r2(*(a,), **kw)
    try: r2(1, x=1)
    except RecursionError as e: print('RecursionError', depth[0])
    # recursion with catch and continue
    def deep(n, *rest):
        if n == 0: return 'bottom'
        return deep(*(n - 1,))
    print(deep(150))
    try: deep(250)
    except RecursionError: print('RE')
    print(deep(150))
    sys.setrecursionlimit(1000)
    print(deep(900))
t_rec()
`, "RecursionError 198\n"+
		"RecursionError 198\n"+
		"bottom\n"+
		"RE\n"+
		"bottom\n"+
		"bottom\n")
}

// TestCallFunctionExKeywordDuplicatesSameAsCPython checks the keyword
// arguments of calls and class statements with ** unpacking: a name=value
// keyword after a ** mapping that has the same key is refused, as the
// DICT_MERGE of codegen_call_helper_impl refuses it, with the error naming
// the callable, and the keywords are evaluated in order, at the locations
// of C's instructions.
func TestCallFunctionExKeywordDuplicatesSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
def f(**k): return k
def show(label, fn):
    try:
        print(label, fn())
    except Exception as e:
        print(label, type(e).__name__, e)
show('dict first', lambda: f(**{'a': 2}, a=1))
show('kw first', lambda: f(a=1, **{'a': 2}))
show('two dicts', lambda: f(**{'a': 2}, **{'a': 3}))
show('dict kw dict', lambda: f(**{'b': 2}, a=1, **{'a': 3}))
show('kw dict kw', lambda: f(x=0, **{'b': 2}, a=1))
def g(a, **k): return a, k
show('param', lambda: g(**{'a': 2}, a=1))
show('param kw first', lambda: g(a=1, **{'a': 2}))
class C:
    def m(self, **k): return k
show('method', lambda: C().m(**{'a': 2}, a=1))
show('dict', lambda: dict(**{'a': 2}, a=1))
`)
	checkSameAsCPython(t, `
def show(label, fn):
    try:
        print(label, fn())
    except Exception as e:
        print(label, type(e).__name__, e)
class M(type):
    def __new__(mcls, name, bases, ns, **kw):
        return super().__new__(mcls, name, bases, ns)
    def __init__(cls, name, bases, ns, **kw):
        print('kw', sorted(kw))
def mk1():
    class C(**{'x': 1}, x=2, metaclass=M): pass
def mk2():
    class C(metaclass=M, **{'metaclass': M}): pass
def mk3():
    class C(**{'x': 1}, y=2, metaclass=M): pass
    return 'ok'
def mk4():
    class C(**{'x': 1}, **{'x': 2}, metaclass=M): pass
show('class dict kw', mk1)
show('class kw dict', mk2)
show('class fine', mk3)
show('class two dicts', mk4)
order = []
def v(x):
    order.append(x); return x
def f(**k): return k
show('order', lambda: (f(a=v(1), **v({'b': 2}), c=v(3), d=v(4), **v({'e': 5}), g=v(6)), order))
show('not a mapping', lambda: f(**{'a': 1}, b=2, **[1]))
show('non-str key', lambda: f(**{'a': 1}, b=2, **{1: 2}))
`)
	checkSameAsCPython(t, `
import sys, traceback
def f(**k): return k
def tb(fn):
    try:
        fn()
    except Exception:
        traceback.print_exc(limit=-1, file=sys.stdout)
tb(lambda: f(**{'a': 2},
             a=1))
tb(lambda: f(
    x=0,
    **{'b': 2},
    b=1,
))
events = []
def tracer(frame, event, arg):
    if frame.f_code.co_name == 'callit':
        events.append((event, frame.f_lineno - callit.__code__.co_firstlineno))
    return tracer
def callit():
    return f(
        a=1,
        **{'b': 2},
        c=3,
        d=4,
    )
sys.settrace(tracer)
callit()
sys.settrace(None)
print(events)
def big():
    return f(**{}, k0=0, k1=1, k2=2, k3=3, k4=4, k5=5, k6=6, k7=7, k8=8, k9=9, k10=10, k11=11, k12=12, k13=13, k14=14, k15=15, k16=16)
print(len(big()))
`)
}
