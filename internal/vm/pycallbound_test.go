package vm

import "testing"

// Calls of bound method objects (CALL_BOUND_METHOD_EXACT_ARGS and
// CALL_BOUND_METHOD_GENERAL) share the cache of the method-form call of
// their function. These checks cover the guards that must fall back: a
// replaced __code__, __defaults__ or __kwdefaults__, a method whose function
// is not a Python function, wrong argument counts, generator and coroutine
// functions, recursion, tracebacks and the lifetime of what the cache holds.

func TestPythonCallBoundMethodsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import functools, types, gc, weakref, sys

def show(label, fn):
    try:
        print(label, fn())
    except BaseException as e:
        print(label, type(e).__name__, e)

class A:
    def m0(self): return ('m0', type(self).__name__)
    def m1(self, a): return ('m1', a)
    def m3(self, a, b=2, c=3): return ('m3', a, b, c)
    def mk(self, a, *, k=5): return ('mk', a, k)
    def mv(self, *a): return ('mv', a)
    def gen(self, a, b=1):
        yield a; yield b
    async def co(self, a, b=1): return a + b
    @classmethod
    def cm(cls, a, b=0): return ('cm', cls.__name__, a, b)
    @staticmethod
    def sm(a, b=0): return ('sm', a, b)
class B(A):
    def m1(self, a): return ('B.m1', a)

a, b = A(), B()
# bound-method objects at one call site, many rounds
meths = [a.m0, a.m1, a.m3, a.mk, b.m1, A.cm, b.cm, A.sm, a.mv, a.gen]
def call_site(m, *args):
    return m(*args)
def site0(m): return m()
def site1(m): return m(1)
def site2(m): return m(1, 2)
def site3(m): return m(1, 2, 3)
for rnd in range(6):
    for m in (a.m0,):
        r0 = site0(m)
    r1 = [site1(m) for m in (a.m1, a.m1, a.m1, b.m1, a.m3, a.mk, A.cm, a.sm if hasattr(a, 'sm') else A.sm)]
    r2 = [site2(m) for m in (a.m3, a.m3, a.m3, A.cm, A.sm, a.m3)]
    r3 = [site3(m) for m in (a.m3, a.m3)]
print(r0, r1, r2, r3)
show('too many', lambda: site2(a.m1))
show('too few', lambda: site0(a.m1))
show('too many2', lambda: site3(a.m1))
show('gen', lambda: list(site1(a.gen)))
show('gen2', lambda: list(site2(a.gen)))
import asyncio
show('co', lambda: asyncio.run(site1(a.co)))

# bound methods with non-function imFunc
pm = functools.partial(A.m3, a)
bm = types.MethodType(pm, 5)
show('partial-method', lambda: site1(bm))
bm2 = types.MethodType(len, [1, 2, 3])  # len([1,2,3], ...)
show('len-method0', lambda: site0(bm2))
class Callable:
    def __call__(self, *a): return ('called', a)
bm3 = types.MethodType(Callable(), 'self')
show('callable-method', lambda: [site1(bm3) for _ in range(5)])

# mutate __func__ of a method? read-only; replace function code of a bound function
def fx(self, a): return ('fx', a)
def fy(self, a): return ('fy', a)
class C:
    def m(self, a): return ('C.m', a)
c = C()
bmc = c.m
res = []
for i in range(10):
    res.append(site1(bmc))
C.m.__code__ = fy.__code__
for i in range(5):
    res.append(site1(bmc))
C.m.__defaults__ = (7,)
res.append(site0(bmc) if False else site1(bmc))
print(res)
C.m = fx
for i in range(5):
    res.append(site1(c.m))
print(res[-2:])

# defaults + bound method + changes
class D:
    def m(self, a, b=2, *, k=3): return (a, b, k)
d = D()
bd = d.m
for i in range(10): site1(bd)
D.m.__defaults__ = (20,)
print(site1(bd), site2(bd))
D.m.__kwdefaults__['k'] = 30
print(site1(bd))
D.m.__kwdefaults__ = {'k': 31}
print(site1(bd))
del D.m.__kwdefaults__['k']
show('missing kwdefault', lambda: site1(bd))
D.m.__kwdefaults__ = {'k': 32}
print(site1(bd))
D.m.__defaults__ = None
show('no defaults', lambda: site1(bd))
D.m.__defaults__ = (1, 2, 3)
show('extra defaults', lambda: site1(bd))

# unbound-method style calls: function from class called with explicit self
for i in range(5):
    r = site2.__defaults__
print([A.m1(a, i) for i in range(5)], [A.m3(a, 1) for i in range(5)])

# recursion through a general call
def rec(n, acc=0, *, step=1):
    if n == 0: return acc
    return rec(n - 1, acc + step, step=step) if False else rec(n - 1, acc + step)
print(rec(100))
def deep(n, a=1):
    return deep(n + 1, a)
show('recursion', lambda: deep(0))
class R:
    def m(self, n, a=1): return self.m(n + 1)
show('recursion-method', lambda: R().m(0))
bmr = R().m
show('recursion-bound', lambda: bmr(0))

# exceptions through new paths, tracebacks
def boom(a, b=2, c=3): raise ValueError(a, b, c)
import traceback
for i in range(5):
    try: boom(1)
    except ValueError as e:
        pass
try: boom(1)
except ValueError:
    traceback.print_exc(file=sys.stdout)
class E:
    def m(self, a, b=2): raise KeyError(a, b)
e = E()
for i in range(5):
    try: e.m(1)
    except KeyError: pass
try: e.m.__call__(1)
except KeyError: traceback.print_exc(file=sys.stdout)
bme = e.m
for i in range(5):
    try: bme(1)
    except KeyError: pass
try: bme(1)
except KeyError: traceback.print_exc(file=sys.stdout)

# lifetime
def lifetime():
    class X: pass
    x = X()
    class H:
        def m(self, a=x): return a
    h = H()
    bmh = h.m
    for i in range(20): site0(bmh)
    r = weakref.ref(x)
    H.m.__defaults__ = (None,)
    del x
    gc.collect()
    return r() is None
print(lifetime())
def lifetime2():
    class X: pass
    x = X()
    def f(a, b=x): return b
    for i in range(20): f(1)
    r = weakref.ref(x)
    f.__defaults__ = (0,)
    del x
    gc.collect()
    return r() is None
print(lifetime2())
def lifetime3():
    class X: pass
    x = X()
    def f(a, *, k=x): return k
    for i in range(20): f(1)
    r = weakref.ref(x)
    f.__kwdefaults__ = {'k': 0}
    del x
    gc.collect()
    return r() is None
print(lifetime3())
def lifetime4():
    class X: pass
    def mk():
        x = X()
        def f(a): return x
        return f, weakref.ref(x)
    f, r = mk()
    for i in range(20): f(1)
    del f
    gc.collect()
    return r() is None
print(lifetime4())
`)
}
