package vm

import "testing"

// Differential tests of the guards of the adaptive Python calls: what changes
// between calls at a hot site (defaults, keyword-only defaults, __code__,
// closures, methods, shadowing), the recursion limit at every call shape,
// generators, coroutines and the lifetime of what the caches reach.

// TestPythonCallStarRecursionLimit checks the recursion limit of
// recursion through calls with *args and **kwargs, against the output of
// CPython 3.14.6 (see checkRecursionLimitProgram).
func TestPythonCallStarRecursionLimit(t *testing.T) {
	checkRecursionLimitProgram(t, `
import sys

def t_recursion():
    depth = [0]
    def rex(*a):
        depth[0] += 1
        return rex(*a)
    def rexp(a, b):
        depth[0] += 1
        return rexp(*(a, b))
    def rexk(a, b=0):
        depth[0] += 1
        return rexk(a, **{'b': 1})
    for name, fn, args in [('rex', rex, (1, 2)), ('rexp', rexp, (1, 2)), ('rexk', rexk, (1,))]:
        for lim in (100, 1000):
            sys.setrecursionlimit(lim)
            depth[0] = 0
            try:
                fn(*args)
            except RecursionError as e:
                print(name, lim, 'RecursionError', str(e), depth[0])
    sys.setrecursionlimit(1000)
t_recursion()
`, "rex 100 RecursionError maximum recursion depth exceeded 98\n"+
		"rex 1000 RecursionError maximum recursion depth exceeded 998\n"+
		"rexp 100 RecursionError maximum recursion depth exceeded 98\n"+
		"rexp 1000 RecursionError maximum recursion depth exceeded 998\n"+
		"rexk 100 RecursionError maximum recursion depth exceeded 98\n"+
		"rexk 1000 RecursionError maximum recursion depth exceeded 998\n")
}

// TestPythonCallMutationsSameAsCPython changes the callee under hot call sites.
func TestPythonCallMutationsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys, gc, weakref, types, functools, traceback
def rep(f, n=12):
    out = []
    for i in range(n):
        try:
            out.append(f(i))
        except BaseException as e:
            out.append((type(e).__name__, str(e)))
    return out

def sig_default(a, b=2, c=3): return (a, b, c)
def kwonly(a, *, k=5, j): return (a, k, j)
def kwonly2(a, b=1, *, k=5, j=6): return (a, b, k, j)
def posonly(a, b, /, c=3): return (a, b, c)

def t_defaults():
    def call(i):
        return sig_default(i), sig_default(i, 10), sig_default(i, 10, 20)
    print(rep(call, 4))
    sig_default.__defaults__ = (7, 8)
    print(rep(call, 4))
    sig_default.__defaults__ = (9,)
    def call2(i): return sig_default(i, 1, 2), sig_default(i, 1)
    print(rep(call2, 4))
    sig_default.__defaults__ = None
    print(rep(call, 4))
    def call3(i): return sig_default(i, 1, 2)
    print(rep(call3, 4))
    sig_default.__defaults__ = (1, 2, 3)
    print(rep(call, 4))
t_defaults()

def t_kwdefaults():
    def call(i): return kwonly2(i), kwonly2(i, 2)
    print(rep(call, 5))
    kwonly2.__kwdefaults__['k'] = 50
    print(rep(call, 5))
    del kwonly2.__kwdefaults__['j']
    print(rep(call, 5))
    kwonly2.__kwdefaults__['j'] = 60
    print(rep(call, 5))
    kwonly2.__kwdefaults__ = {'k': 1, 'j': 2}
    print(rep(call, 5))
    kwonly2.__kwdefaults__ = None
    print(rep(call, 5))
    kwonly2.__kwdefaults__ = {'k': 1, 'j': 2, 'zz': 3}
    print(rep(call, 5))
    kwonly2.__kwdefaults__.clear()
    print(rep(call, 5))
    kwonly2.__kwdefaults__.update(k=11, j=12)
    print(rep(call, 5))
    def call2(i): return kwonly(i)
    print(rep(call2, 5))
    kwonly.__kwdefaults__['j'] = 4
    print(rep(call2, 5))
    class DS(dict):
        def __getitem__(s, k): raise RuntimeError
        def get(s, k, d=None): raise RuntimeError
    kwonly.__kwdefaults__ = DS(k=1, j=3)
    print(rep(call2, 5))
t_kwdefaults()

def t_code_swap():
    def a(x, y=1): return ('a', x, y)
    def b(x, y=2): return ('b', x, y)
    def call(i): return a(i), a(i, 5)
    print(rep(call, 4))
    a.__code__ = b.__code__
    print(rep(call, 4))
    def c(x): return ('c', x)
    a.__code__ = c.__code__
    print(rep(call, 4))
    def mk():
        z = 1
        def inner(x): return x + z
        return inner
    i1, i2 = mk(), mk()
    def callf(i, f=None): return f(i)
    out = []
    for k in range(10):
        out.append(callf(k, i1)); out.append(callf(k, i2))
    print(out)
t_code_swap()

def t_closure():
    def mk(n):
        def inner(a, b=3): return a + b + n
        def inner_cell(a):
            x = a
            def deep(): return x + n
            return deep()
        return inner, inner_cell
    f, g = mk(100)
    def call(i): return f(i), f(i, 1), g(i)
    print(rep(call, 20)[-3:])
    f2, g2 = mk(200)
    def call2(i): return f2(i), g2(i)
    print(rep(call2, 8)[-2:])
    out = []
    for fn in [f, f2, f, f2, f, f2, f, f2]:
        out.append(fn(1))
    print(out)
t_closure()

class C:
    def __init__(self): self.v = 1
    def m0(self): return self.v
    def m2(self, a, b=2): return (self.v, a, b)
    @classmethod
    def cm(cls, a, b=5): return (cls.__name__, a, b)
    @staticmethod
    def sm(a, b=6): return (a, b)
    def kw(self, a, *, k=1): return (a, k)
class D(C):
    def m2(self, a, b=9): return ('D',) + super().m2(a, b)
def t_methods():
    c = C(); d = D()
    bm = c.m2; bm2 = d.m2; bcm = C.cm; bsm = c.sm; bkw = c.kw
    def call(i): return bm(i), bm(i, 4), bm2(i), bcm(i), bsm(i), bkw(i), c.m0(), c.m2(i), d.m2(i), c.cm(i), d.sm(i)
    for _ in range(3): print(rep(call, 6)[-1])
    out = []
    for o in [c, d, c, d, c, d]:
        out.append(o.m2(1))
    print(out)
    out = []
    for f in [bm, bm2, bm, bm2, bm, bm2]:
        out.append(f(1))
    print(out)
    m = types.MethodType(len, [1, 2, 3])
    print(rep(lambda i: m(), 4))
    mp = types.MethodType(sig_default, 'selfx')
    print(rep(lambda i: mp(), 4), rep(lambda i: mp(1), 4), rep(lambda i: mp(1, 2, 3), 4))
    # method rebind
    C.m2 = lambda self, a, b=0: ('new', a, b)
    print(rep(lambda i: c.m2(i), 4))
    del C.m0
    print(rep(lambda i: c.m0(), 4))
    print(rep(lambda i: bm(i), 3))
t_methods()

def t_errors():
    def f3(a, b, c): return a
    def call(i): return f3(1, 2)
    print(rep(call, 4))
    def call_b(i): return f3(1, 2, 3, 4)
    print(rep(call_b, 4))
    def callk(i): return kwonly(1)
    print(rep(callk, 4))
    def callp(i): return posonly(1)
    print(rep(callp, 4))
    def callp2(i): return posonly(1, 2, 3, 4)
    print(rep(callp2, 4))
    print(rep(lambda i: sig_default(), 3))
    print(rep(lambda i: C().m2(), 3))
    print(rep(lambda i: C().m2(1, 2, 3), 3))
    print(rep(lambda i: C.cm(), 3))
    print(rep(lambda i: C.sm(), 3))
    print(rep(lambda i: C.m2(), 3))
    print(rep(lambda i: C.m2(1), 3))
    print(rep(lambda i: C().kw(1, 2), 3))
t_errors()

def t_recursion():
    depth = [0]
    def r3(a, b, c):
        depth[0] += 1
        return r3(a, b, c)
    def r1(a):
        depth[0] += 1
        return r1(a)
    def rd(a, b=1):
        depth[0] += 1
        return rd(a)
    class R:
        def m(self, a, b):
            depth[0] += 1
            return self.m(a, b)
    def rcell(a):
        depth[0] += 1
        z = a
        def g(): return z
        return rcell(a)
    # TestPythonCallStarRecursionLimit has the recursion through *args and
    # **kwargs.
    for name, fn, args in [('r3', r3, (1, 2, 3)), ('r1', r1, (1,)), ('rd', rd, (1,)), ('m', R().m, (1, 2)), ('rcell', rcell, (1,))]:
        for lim in (100, 1000):
            sys.setrecursionlimit(lim)
            depth[0] = 0
            try:
                fn(*args)
            except RecursionError as e:
                print(name, lim, 'RecursionError', str(e), depth[0])
    sys.setrecursionlimit(1000)
t_recursion()

def t_gen():
    def g3(a, b, c):
        yield a; yield b; yield c
    def g_def(a, b=2):
        yield a; yield b
    async def co(a, b): return a + b
    def call(i): return list(g3(i, 2, 3)), list(g_def(i)), list(g_def(i, 5))
    print(rep(call, 4)[-1])
    class G:
        def gm(self, a, b): yield self; yield a; yield b
        async def am(self, a): return a
    gg = G()
    print([list(gg.gm(i, 2))[1:] for i in range(5)])
    r = []
    for i in range(5):
        c = co(i, 1)
        try: c.send(None)
        except StopIteration as e: r.append(e.value)
    print(r)
    r = []
    for i in range(5):
        c = gg.am(i)
        try: c.send(None)
        except StopIteration as e: r.append(e.value)
    print(r)
    print(rep(lambda i: g3(1), 3))
t_gen()

def t_gc():
    class Obj: pass
    out = []
    for kind in range(4):
        o = Obj()
        w = weakref.ref(o)
        if kind == 0:
            def f(a, b, c): return a
            args = (o, 1, 2)
        elif kind == 1:
            def f(a, b=o): return a
            args = (1,)
        elif kind == 2:
            z = o
            def f(a, b, c=None): return z
            args = (1, 2)
        else:
            def f(a, b, *, k=o): return k
            args = (1, 2)
        for _ in range(10): f(*args)
        wf = weakref.ref(f)
        for _ in range(10):
            [f(*args) for _ in range(1)]
        def callit(i):
            return f(*args)
        # a hot site with literal arity
        src = "def hot(f, a):\n    for _ in range(5): f(a, 1)\n"
        del f, args, callit
        z = None
        o = None
        gc.collect(); gc.collect()
        out.append((wf() is None, w() is None))
    print(out)
t_gc()

def t_gc2():
    class Obj: pass
    def drive(fn, n):
        for _ in range(n): fn(1, 2, 3)
    o = Obj(); w = weakref.ref(o)
    def f(a, b, c, d=o): return d
    drive(f, 10)
    wf = weakref.ref(f)
    del f, o
    gc.collect()
    print(w() is None, wf() is None)
    # the call site cache must not keep the last callee alive
    def site(fn):
        return fn(1, 2, 3)
    class Obj2: pass
    o = Obj2(); w = weakref.ref(o)
    def g(a, b, c, d=o): return d
    for _ in range(5): site(g)
    wg = weakref.ref(g)
    del g, o
    gc.collect()
    print(w() is None, wg() is None)
    l = []
    def site2(x): x.append(1)
    class L(list): pass
    o = L(); w = weakref.ref(o)
    for _ in range(5): site2(o)
    del o
    gc.collect()
    print(w() is None)
    def site3(x, y): return isinstance(x, y)
    class Meta(type):
        def __instancecheck__(cls, inst): return True
    class T(metaclass=Meta): pass
    w = weakref.ref(T)
    for _ in range(5): site3(1, T)
    del T
    gc.collect()
    print(w() is None)
t_gc2()
`)
}

// TestPythonCallDefaultsEdgesSameAsCPython covers defaults tuples longer than the
// parameter list, keyword-only defaults whose table has other keys or objects
// that compare unequal, and wide calls.
func TestPythonCallDefaultsEdgesSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys
def rep(f, n=5):
    out = []
    for i in range(n):
        try: out.append(f(i))
        except BaseException as e: out.append((type(e).__name__, str(e)))
    return out
def f2(a, b): return (a, b)
f2.__defaults__ = (1, 2, 3, 4)
def call(i): return f2(), f2(10), f2(10, 20)
print(rep(call))
f2.__defaults__ = (1, 2)
print(rep(call))
def kk(a, *, x, y=3): return (a, x, y)
kk.__kwdefaults__ = {'x': 1, 'y': 2, 5: 6}
def callk(i): return kk(i)
print(rep(callk))
kk.__kwdefaults__ = {'x': 1}
print(rep(callk))
kk.__kwdefaults__ = {'x': 1, 'y': 'q'}
print(rep(callk))
class W:
    def __eq__(s, o): raise RuntimeError('eq')
    def __hash__(s): return 1
kk.__kwdefaults__ = {W(): 1, 'x': 1, 'y': 2}
print(rep(callk))
kk.__kwdefaults__ = {'x': 1, 'y': 2}
print(rep(callk))
# method with defaults via classmethod/staticmethod
class C:
    def m(self, a=1, *, k=2): return (a, k)
    @classmethod
    def c(cls, a=1, *, k=2): return (a, k)
    @staticmethod
    def s(a=1, *, k=2): return (a, k)
c = C()
for _ in range(3):
    print(c.m(), c.m(5), c.c(), c.c(7), c.s(), c.s(8), C.c(), C.s(), C.m(c), C.m(c, 3))
C.m.__kwdefaults__['k'] = 99
print(c.m(), C.m(c))
# bound method with functools / lambda defaults
fs = [lambda a, b=i: a + b for i in range(5)]
print([f(10) for f in fs], [f(10) for f in fs], [f(10) for f in fs])
# many args w/ defaults
def many(a, b, c, d, e, f, g=7, h=8, i=9): return (a, b, c, d, e, f, g, h, i)
print([many(*range(6)) for _ in range(3)], rep(lambda i: many(1, 2, 3, 4, 5)), rep(lambda i: many(1, 2, 3, 4, 5, 6, 7, 8, 9, 10)))
def many2(a, b, c, d, e, f, g, h, i, j): return a + j
print([many2(1, 2, 3, 4, 5, 6, 7, 8, 9, 10) for _ in range(3)], rep(lambda i: many2(1, 2, 3)))
def many3(a, b, c, d, e, f, g, h): return h
print([many3(*range(8)) for _ in range(3)], [many3(1, 2, 3, 4, 5, 6, 7, 8) for _ in range(3)])
`)
}
