package vm

import "testing"

// Keyword calls of Python functions (CALL_KW), which a cache binds as
// initialize_locals would (cacheCallPyKw, and cacheCallPyKwCells for a
// callee with cells): keywords for positional and keyword-only parameters,
// defaults of both, bound methods, closures, and every change that must make
// a site take the generic call: another function, __code__, __defaults__,
// __kwdefaults__, a keyword that matches only by equality, errors.

func TestPythonCallKwSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys

def show(label, fn):
    try:
        print(label, fn())
    except BaseException as e:
        print(label, type(e).__name__, e)

def rep(fn, n=4):
    out = None
    for _ in range(n):
        out = fn()
    return out

def f(a, b=2, *, c=3, d):
    return (a, b, c, d)
def g(a, b, c=30):
    return (a, b, c)
def posonly(a, /, b=5, *, c=6):
    return (a, b, c)
def plain(x, y):
    return x - y

show('kw all', lambda: rep(lambda: f(1, b=20, c=30, d=40)))
show('kw some', lambda: rep(lambda: f(1, d=4)))
show('kw order', lambda: rep(lambda: f(d=4, a=1, c=7)))
show('kw for positional', lambda: rep(lambda: g(1, b=2)))
show('kw for all positional', lambda: rep(lambda: g(b=2, a=1)))
show('kw default skipped', lambda: rep(lambda: g(1, c=3, b=2)))
show('posonly', lambda: rep(lambda: posonly(1, b=2, c=3)))
show('posonly default', lambda: rep(lambda: posonly(1, c=3)))
show('plain', lambda: rep(lambda: plain(y=1, x=10)))

# errors, each made several times at one site
def rep_err(fn, n=4):
    out = []
    for _ in range(n):
        try:
            out.append(fn())
        except TypeError as e:
            out.append(str(e))
    return out
print('missing kwonly', rep_err(lambda: f(1, c=2)))
print('missing positional', rep_err(lambda: g(c=1, b=2)))
print('duplicate', rep_err(lambda: g(1, a=2)))
print('duplicate kwonly', rep_err(lambda: f(1, 2, b=3, d=4)))
print('unexpected', rep_err(lambda: g(1, 2, e=3)))
print('posonly as keyword', rep_err(lambda: posonly(a=1)))

# a site that changes callee, code, defaults and keyword defaults
def site(fn):
    return fn(1, d=4)
for _ in range(4):
    site(f)
def f2(a, b=-2, *, c=-3, d):
    return ('f2', a, b, c, d)
print('other function', site(f2), site(f))
f.__defaults__ = (200,)
print('defaults', site(f))
f.__kwdefaults__ = {'c': 300}
print('kwdefaults', site(f))
f.__kwdefaults__['c'] = 301
print('kwdefaults value', site(f))
f.__kwdefaults__['x'] = 0
print('kwdefaults key', site(f))
del f.__kwdefaults__['c']
show('kwdefaults deleted', lambda: site(f))
f.__kwdefaults__ = {'c': 3}
f.__code__ = f2.__code__
print('code', site(f))
f.__defaults__ = None
show('no defaults', lambda: site(f))

# methods: through LOAD_METHOD, through a bound method object, classmethods
class C:
    def m(self, a, b=1, *, k=2):
        return (type(self).__name__, a, b, k)
    @classmethod
    def cm(cls, a, *, k=0):
        return (cls.__name__, a, k)
    @staticmethod
    def sm(a, *, k=0):
        return (a, k)
o = C()
show('method', lambda: rep(lambda: o.m(1, k=5)))
show('method kw', lambda: rep(lambda: o.m(a=1, b=2)))
bm = o.m
show('bound method object', lambda: rep(lambda: bm(1, k=6)))
show('classmethod', lambda: rep(lambda: o.cm(1, k=7)))
show('staticmethod', lambda: rep(lambda: C.sm(1, k=8)))
class D(C):
    def m(self, a, b=10, *, k=20):
        return ('D', a, b, k)
def msite(x):
    return x.m(1, k=9)
for _ in range(4):
    msite(o)
print('method of subclass', msite(D()), msite(o))

# closures and cells
def outer(n):
    def inner(a, *, k=n):
        return a + k + n
    return inner
i1, i2 = outer(1), outer(100)
def csite(fn):
    return fn(1, k=2)
print('closure', rep(lambda: csite(i1)), csite(i2), csite(i1))
def cells(a, b=2, *, k=3):
    def get():
        return a + b + k
    a += 1
    return get()
print('cells', rep(lambda: cells(1, k=10)), rep(lambda: cells(b=1, a=2)))

# generators and **kwargs callees are not bound by the cache
def gen(a, *, k=1):
    yield a + k
def kwargs(a, **kw):
    return (a, sorted(kw.items()))
def varargs(*args, k=1):
    return (args, k)
print('generator', rep(lambda: list(gen(1, k=2))))
print('kwargs', rep(lambda: kwargs(1, x=2, y=3)), kwargs(a=1))
print('varargs', rep(lambda: varargs(1, 2, k=3)))

# C callables at a keyword site
print('builtins', rep(lambda: sorted([3, 1, 2], key=None, reverse=True)), rep(lambda: dict(a=1)))
def mixed(fn):
    return fn([2, 1], reverse=True)
for _ in range(4):
    mixed(sorted)
def mysorted(x, reverse=False):
    return ('mine', x, reverse)
print('mixed', mixed(mysorted), mixed(sorted), mixed(mysorted))

# recursion through a keyword call
def depth(n, *, acc=0):
    if n == 0:
        return acc
    return depth(n - 1, acc=acc + 1)
print('depth', depth(500, acc=0))
def boom(n, *, k=0):
    return boom(n + 1, k=k)
show('recursion', lambda: boom(0, k=1))

# the values the caches hold are not kept alive
import gc, weakref
def make():
    def h(a, *, k=0):
        return a + k
    return h
h = make()
r = weakref.ref(h)
for _ in range(4):
    h(1, k=2)
del h
gc.collect()
print('freed', r() is None)
print('end')
`)
}
