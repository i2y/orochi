package vm

import "testing"

// CALL_FUNCTION_EX of a Python function runs the callee in a frame of the
// same interpreter loop (_PyEvalFramePushAndInit_Ex) instead of a nested
// evaluation, and a lone *args is passed to it as it is, as CPython compiles
// it. These checks compare the results, the errors raised while the
// arguments are unpacked and bound, tracebacks, line numbers, frame links,
// recursion limits, lifetimes and the callables that keep the generic call
// (generators, coroutines, classes, builtins, bound methods) with CPython.

func TestCallFunctionExPythonFramesSameAsCPython(t *testing.T) {
	checkSameAsCPython315(t, `
import sys, gc, weakref, types, functools, traceback

def show(label, fn):
    try:
        print(label, fn())
    except BaseException as e:
        print(label, type(e).__name__, e)

def f0(): return ('f0',)
def f1(a): return ('f1', a)
def f3(a, b, c): return ('f3', a, b, c)
def fd(a, b=2, c=3): return ('fd', a, b, c)
def fk(a, *, k=5, m): return ('fk', a, k, m)
def fv(a, *args): return ('fv', a, args)
def fkw(a, **kw): return ('fkw', a, sorted(kw.items()))
def fall(a, b=2, *args, k=7, **kw): return ('fall', a, b, args, k, sorted(kw.items()))
def fcell(a, b=2, *, k=4):
    def g(): return a * b * k
    a += 1
    return g()
def make_free(n):
    def f(a, b=n):
        return a + b + n
    return f
def fgen(a, b=1):
    yield a
    yield b
async def fco(a, b=1): return a + b
async def fag(a):
    yield a
class A:
    def m(self, a, b=1): return ('m', a, b)
    @classmethod
    def c(cls, a): return ('c', a)
    @staticmethod
    def s(a, b=0): return ('s', a, b)
a = A()
t0, t1, t2, t3 = (), (1,), (1, 2), (1, 2, 3)
d0, dk, dm = {}, {'k': 1, 'm': 2}, {'m': 3}

def run(rounds=6):
    out = []
    for i in range(rounds):
        r = [f0(*t0), f1(*t1), f3(*t3), fd(*t1), fd(*t2), fd(*t3), fv(*t3), fv(*t1),
             fkw(*t1), fkw(*t1, **{'x': 1}), fkw(**{'a': 1, 'z': 2}), fk(1, **dk), fk(*t1, **dm), fk(*t1, m=1, **{'k': 8}),
             fall(*t1), fall(*t3, **{'k': 1, 'q': 2}), fall(1, 2, 3, 4, 5, **{'k': 0}),
             fd(*[1, 2]), fd(*(x for x in (7, 8))), fd(*'ab'), fd(*{1: 0, 2: 0}), fd(*range(2)),
             fd(1, *t2), fd(*t1, *t1[:0], *t0), fd(*t1, **d0),
             fcell(*t1), fcell(*t2, **{'k': 9}), make_free(3)(*t1), make_free(3)(*t2),
             a.m(*t1), a.m(*t2), A.c(*t1), a.c(*t1), a.s(*t2), A.m(a, *t1),
             (lambda x, y=2: (x, y))(*t1),
             list(fgen(*t1)), list(fgen(*t2))]
        out.append(r)
    return out
res = run()
print(res[0] == res[-1], res[-1])

# errors
show('too few', lambda: f3(*t1))
show('too many', lambda: f1(*t2))
show('too many kw', lambda: f1(*t1, **{'a': 1}))
show('unexpected kw', lambda: f1(*t1, **{'z': 1}))
show('multiple values', lambda: fd(*t1, **{'a': 1}))
show('missing kwonly', lambda: fk(*t1))
show('nonstring key', lambda: fkw(*t1, **{1: 2}))
show('nonstring key2', lambda: f1(**{1: 2}))
show('mixed key', lambda: fkw(**{'a': 1, 2: 3}))
show('not iterable', lambda: f1(*5))
show('not mapping', lambda: fkw(*t1, **5))
show('not mapping2', lambda: fkw(*t1, **[1]))
show('dup kw', lambda: fkw(*t1, **{'x': 1}, **{'x': 2}))
show('dup kw lit', lambda: fkw(*t1, x=1, **{'x': 2}))
class M:
    def keys(self): return ['x', 'y']
    def __getitem__(self, k): return k.upper()
show('mapping', lambda: fkw(*t1, **M()))
class It:
    def __iter__(self):
        yield 1
        yield 2
show('iter obj', lambda: fd(*It()))
class BadIt:
    def __iter__(self): raise ValueError('bad iter')
show('bad iter', lambda: fd(*BadIt()))
def gen_err():
    yield 1
    raise KeyError('g')
show('gen error', lambda: fd(*gen_err()))
def raiser(*a, **k): raise ZeroDivisionError(a, k)
show('callee raises', lambda: raiser(*t2, **dm))

# calls through other kinds of callables
show('builtin', lambda: max(*t3))
show('builtin kw', lambda: sorted(*[[3, 1, 2]], **{'reverse': True}))
show('class', lambda: A.__mro__.__class__(*t1))
show('type', lambda: type(*t1))
show('partial', lambda: functools.partial(fd, 1)(*t1, **{'c': 9}))
show('coroutine', lambda: fco(*t1).send(None))
class Done(Exception): pass
def run_co(co):
    try:
        co.send(None)
    except StopIteration as e:
        return e.value
show('coroutine2', lambda: run_co(fco(*t2)))
show('agen', lambda: type(fag(*t1)).__name__)
show('callable obj', lambda: (type('C', (), {'__call__': lambda self, *a, **k: (a, k)})())(*t2, **dm))
show('not callable', lambda: (lambda o: o(*t1))(5))
show('None', lambda: (lambda o: o(*t1, **dm))(None))
# non-optimized function (a module code object)
nf = types.FunctionType(compile('x = 1', 'nf', 'exec'), {})
show('module code', lambda: nf(*t0))

# frames: f_back chains, line numbers, tracebacks
def whoami(*a, **k):
    fr = sys._getframe(1)
    return (fr.f_code.co_name, fr.f_lineno - fr.f_code.co_firstlineno, sys._getframe(0).f_back is fr)
def caller():
    x = whoami(*t1,
               **dm)
    y = whoami(
        *t2)
    return x, y
print(caller())
def tb_inner(*a, **k):
    raise RuntimeError('tb')
def tb_outer(*a, **k):
    return tb_inner(*a,
                    **k)
try:
    tb_outer(*t2, **dm)
except RuntimeError:
    print([(f.name, f.lineno - tb_outer.__code__.co_firstlineno if f.name == 'tb_outer' else f.lineno - tb_inner.__code__.co_firstlineno if f.name == 'tb_inner' else '-') for f in traceback.extract_tb(sys.exc_info()[2])][1:])
    print(traceback.format_exc().count('File'))
def tb_arg_error(*a, **k):
    return f3(*a, **k)
try:
    tb_arg_error(*t1)
except TypeError:
    print([f.name for f in traceback.extract_tb(sys.exc_info()[2])])

# wrapper/decorator pattern
def deco(fn):
    @functools.wraps(fn)
    def wrapper(*args, **kwargs):
        return fn(*args, **kwargs)
    return wrapper
@deco
@deco
def target(a, b=2, *, k=3): return (a, b, k)
print([target(i, k=i) for i in range(5)], target(1, 2), target(1, b=5))
show('deco err', lambda: target())
show('deco err2', lambda: target(1, 2, 3))
show('deco err3', lambda: target(1, z=3))



# arguments mutated while the call runs; the tuple/dict are not shared with the callee
lst = [1, 2, 3]
def mutate(*a, **k):
    lst.append(4)
    k['new'] = 1
    return a, k
kd = {'q': 1}
print(mutate(*lst, **kd), kd, lst)
def keep(*a, **k): return a, k
args_t = (1, 2)
ra, rk = keep(*args_t, **{'x': 1})
print(ra is args_t, ra == args_t)
dd = {'x': 1}
ra, rk = keep(**dd)
print(rk is dd, rk == dd)

# args and kwargs are destroyed when no longer used; callee frame is freed
class Obj: pass
def life():
    o = Obj()
    r = weakref.ref(o)
    def h(*a, **k): return len(a) + len(k)
    for _ in range(5): h(*(o,), **{'k': o})
    return r
w = life()
gc.collect()
print(w() is None)
def life2():
    o = Obj()
    r = weakref.ref(o)
    def h(a, b=2):
        def g(): return a
        return g
    g = h(*(o,))
    del o
    gc.collect()
    alive = r() is not None
    del g
    gc.collect()
    return alive, r() is None
print(life2())

# the callee is replaced / changes between calls at one site
def site(f, *a, **k): return f(*a, **k)
fs = [f1, fd, fv, fcell, make_free(2), lambda *a: a, A.s, a.m, abs, fkw]
for _ in range(4):
    print([site(f, 1) for f in fs])
fd.__defaults__ = (20, 30)
print(site(fd, 1))
fd.__code__ = f3.__code__
show('code replaced', lambda: site(fd, 1, 2, 3))
show('code replaced2', lambda: site(fd, 1))
# generators created through *args
print(list(site(fgen, 5)), list(site(fgen, 5, 6)))
# class instantiation with *args (not a Python function: unchanged path)
class P:
    def __init__(self, a, b=0): self.v = (a, b)
print(P(*t2).v, P(*t1, **{'b': 4}).v)

# a lone *args is passed as it is (codegen_call_helper_impl)
class TS(tuple):
    def __iter__(self):
        print('TS.__iter__')
        return iter((1, 2))
class LS(list): pass
order = []
class Tracer:
    def __init__(self, n): self.n = n
    def __iter__(self):
        order.append(('iter', self.n))
        return iter((self.n,))
    def keys(self):
        order.append(('keys', self.n))
        return ['k%d' % self.n]
    def __getitem__(self, k):
        order.append(('get', self.n, k))
        return self.n
def sink(*a, **k): return (a, k)
def getf(n):
    order.append(('getf', n))
    return sink
print(sink(*TS((9, 9))), sink(*LS([1, 2])), sink(*'xy'), sink(*{3: 0, 4: 0}), sink(*{5, 5}),
      sink(*range(3)), sink(*map(abs, (-1, -2))), sink(*iter([7])), sink(*b'ab'))
print(getf(1)(*Tracer(2), **Tracer(3)), order)
order.clear()
print(getf(1)(*Tracer(2), 5, *Tracer(4), x=1, **Tracer(3), y=2), order)
show('lone star int', lambda: sink(*5))
show('lone star none', lambda: sink(*None))
show('lone star on f1', lambda: f1(*3.5))
show('lone star on method', lambda: a.m(*3))
show('lone star on builtin', lambda: print(*5))
show('lone star on class', lambda: A(*5))
show('lone star on lambda', lambda: (lambda: 0)(*5))
class Callable:
    def __call__(self, *a): return a
import re
try:
    Callable()(*5)
except TypeError as e:
    print('lone star on callable', re.sub(r'0x[0-9a-f]+', 'ADDR', str(e)))
def starcall(f, x): return f(*x)
for _ in range(3):
    print(starcall(sink, (1, 2)), starcall(sink, [1]), starcall(sink, 'ab'), starcall(sink, ()))
show('class bases star', lambda: type('K', (*(object,),), {}).__mro__)
bases = (A,)
class K1(*bases): pass
class K2(*bases, metaclass=type): pass
print(K1.__mro__, K2.__mro__)
class K3(*bases, **{'metaclass': type}): pass
print(K3.__mro__)
def kwonly_star(**kw): return kw
print(kwonly_star(**{'a': 1}), kwonly_star(**{}), kwonly_star(**dm, z=1), kwonly_star(z=1, **dm))
show('only star args', lambda: print(*[1, 2, 3], sep='-', end='!\n'))
`)
}

// TestCallFunctionExRecursionSameAsCPython runs the recursion cases of
// TestCallFunctionExPythonFramesSameAsCPython. They compare with CPython
// 3.14: CPython 3.15.3 does not raise RecursionError for recursion through
// CALL_FUNCTION_EX and the reference interpreter dies of it, and orochi's
// recursion accounting is still 3.14's.
// checkRecursionLimitProgram runs src with orochi and fails the test when
// its output is not want, with nothing on stderr and status 0. It is for
// recursion through calls with *args or **kwargs, where CPython 3.15.3 is no
// oracle: once such a call is specialized as CALL_EX_PY, it pushes the frame
// without _CHECK_RECURSION_REMAINING, so the recursion grows without a
// RecursionError until memory runs out. want is the output of CPython 3.14.6,
// and of 3.15.3 before the call is specialized.
func checkRecursionLimitProgram(t *testing.T, src, want string) {
	t.Helper()
	gotOut, gotErr, gotStatus := runOrochi(src)
	if gotStatus != 0 || gotErr != "" {
		t.Errorf("exit status %d, stderr:\n%s", gotStatus, gotErr)
	}
	if gotOut != want {
		t.Errorf("stdout differs:\n%s", lineDiff(gotOut, want))
	}
}

// TestCallFunctionExRecursionLimit checks that recursion through calls with
// *args and **kwargs reaches the recursion limit.
func TestCallFunctionExRecursionLimit(t *testing.T) {
	checkRecursionLimitProgram(t, `
import sys

def show(label, fn):
    try:
        print(label, fn())
    except BaseException as e:
        print(label, type(e).__name__, e)

def rec(n, *a, **k):
    return rec(n + 1, *a, **k)
show('recursion', lambda: rec(0, 1, x=2))
def rec2(n, *a):
    return 0 if n == 0 else 1 + rec2(n - 1, *a)
sys.setrecursionlimit(200)
show('recursion small', lambda: rec2(300, 1))
print(rec2(100))
sys.setrecursionlimit(1000)
`, "recursion RecursionError maximum recursion depth exceeded\n"+
		"recursion small RecursionError maximum recursion depth exceeded\n"+
		"100\n")
}

func TestCallFunctionExRecursionSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys

def show(label, fn):
    try:
        print(label, fn())
    except BaseException as e:
        print(label, type(e).__name__, e)

# recursion that stays under the limit (TestCallFunctionExRecursionLimit
# reaches it)
def rec2(n, *a):
    return 0 if n == 0 else 1 + rec2(n - 1, *a)
print(rec2(500, 1, 2))
sys.setrecursionlimit(200)
print(rec2(100))
sys.setrecursionlimit(1000)
# deep chain of wrappers then error
def deep(n, **k):
    if n == 0: raise ValueError('bottom')
    return deep(*(n - 1,), **k)
show('deep', lambda: deep(150, z=1))
`)
}
