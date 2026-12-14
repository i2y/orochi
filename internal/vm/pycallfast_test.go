package vm

import "testing"

// Differential coverage of the exact-argument and general positional
// Python-call fast paths: larger arities, methods, defaults, closures and
// the mutations that must make their guards fall back to the general call.

func TestPythonCallExactArgsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
def f0(): return 'zero'
def f1(a): return a
def f3(a, b, c): return a, b, c
def f5(a, b, c, d, e): return a, b, c, d, e
def f8(a, b, c, d, e, f, g, h): return a, h
for _ in range(20):
    pass
print(f0(), f1(1), f3(1, 2, 3), f5(1, 2, 3, 4, 5), f8(1, 2, 3, 4, 5, 6, 7, 8))

class C:
    def m0(self): return 'm0'
    def m3(self, a, b, c): return a, b, c, self is not None
    @staticmethod
    def sm3(a, b, c): return a, b, c
    @classmethod
    def cm3(cls, a, b, c): return cls.__name__, a, b, c
o = C()
for _ in range(20):
    o.m3(1, 2, 3)
print(o.m0(), o.m3(4, 5, 6), o.sm3(7, 8, 9), o.cm3(10, 11, 12))

def recursive(n):
    if n == 0:
        return 'done'
    return recursive(n - 1)
print(recursive(30))
`)
}

func TestPythonCallDefaultsAndClosuresSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
def fd(a, b=2, *, c=3):
    return a, b, c
for _ in range(20):
    fd(1)
print(fd(1), fd(1, 4), fd(1, b=5, c=6), fd(1, 4, c=7))

def positional_only(a, b=2, /, c=3):
    return a, b, c
for _ in range(20):
    positional_only(1)
print(positional_only(1), positional_only(1, 4, 5))
try:
    positional_only(1, b=4)
except TypeError as e:
    print(type(e).__name__ + ':', e)

def outer():
    x = 10
    def inner():
        return x
    return inner
cl = outer()
for _ in range(20):
    cl()
print(cl())

def mutate_cell():
    x = []
    def inc():
        x.append(len(x))
        return len(x)
    return inc, x
inc, values = mutate_cell()
print([inc(), inc(), inc(), values])

def local_cell():
    y = 2
    def inner():
        return y
    y = 3
    return inner()
print(local_cell())

def param_cell(a):
    def inner(b=a):
        def nested():
            return b
        return nested()
    return inner
print(param_cell(7)())
`)
}

func TestPythonCallGuardMutationSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
def fd(a, b=2, *, c=3):
    return a, b, c
for _ in range(30):
    fd(1)
fd.__defaults__ = (9,)
print(fd(1))
fd.__kwdefaults__['c'] = 8
print(fd(1))
fd.__kwdefaults__ = {'c': 7}
print(fd(1))

def replacement(a, b=2, *, c=3):
    return 'replacement', a, b, c
fd.__code__ = replacement.__code__
print(fd(1))

def positional(a, b=2):
    return a, b
for _ in range(30):
    positional(1)
positional.__defaults__ = None
try:
    positional(1)
except TypeError as e:
    print(type(e).__name__ + ':', e)
positional.__defaults__ = (4, 5, 6)
print(positional(1), positional(1, 2))

def missing_kw(a, *, c=3):
    return a, c
for _ in range(30):
    missing_kw(1)
del missing_kw.__kwdefaults__['c']
try:
    missing_kw(1)
except TypeError as e:
    print(type(e).__name__ + ':', e)
missing_kw.__kwdefaults__['c'] = 11
print(missing_kw(1))
`)
}

func TestPythonCallErrorsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
def f3(a, b, c): return a
def fd(a, b=2, *, c=3): return a
def posonly(a, b=2, /, c=3): return a, b, c
def kwonly(a, *, c): return a, c
def varargs(a, *args): return a, args
def varkw(a, **kw): return a, kw
for call in [
    lambda: f3(1),
    lambda: f3(1, 2),
    lambda: f3(1, 2, 3, 4),
    lambda: fd(),
    lambda: fd(1, 2, 3),
    lambda: posonly(1, b=2),
    lambda: kwonly(1),
    lambda: kwonly(1, d=2),
    lambda: varargs(),
    lambda: varkw(),
]:
    try:
        print('result', call())
    except TypeError as e:
        print(type(e).__name__ + ':', e)
`)
}

func TestPythonCallGeneratorsAndCoroutinesSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
def gen():
    yield 1
    yield 2
async def coro():
    return 3
for _ in range(20):
    g = gen()
    g.close()
g = gen()
print(type(g).__name__, next(g), next(g))
c = coro()
print(type(c).__name__)
try:
    c.send(None)
except StopIteration as e:
    print('stopped', e.value)
`)
}

func TestPythonCallIntrospectionSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys
def inner(a, b=2, *, c=3):
    fr = sys._getframe()
    return fr.f_code.co_name, sorted(fr.f_locals), fr.f_back.f_code.co_name
def outer():
    return inner(1)
for _ in range(20):
    outer()
print(outer())

def closure_outer():
    x = 4
    def closure_inner():
        fr = sys._getframe()
        return x, sorted(fr.f_locals), fr.f_back.f_code.co_name
    return closure_inner
cl = closure_outer()
for _ in range(20):
    cl()
print(cl())
`)
}

func TestPythonCallTracebackSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
def f3(a, b, c):
    raise ValueError('inside')
def outer():
    return f3(1, 2, 3)
for _ in range(20):
    try:
        outer()
    except ValueError:
        pass
outer()
`)
}

func TestPythonCallCacheLifetimeSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import gc, weakref
class X: pass
def check():
    x = X()
    def fd(a=x):
        return a
    for _ in range(30):
        fd()
    r = weakref.ref(x)
    fd.__defaults__ = (X(),)
    del x
    gc.collect()
    return r() is None
print(check())
`)
}
