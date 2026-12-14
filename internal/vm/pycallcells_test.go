package vm

import "testing"

// Calls of Python functions that own cell variables (a local used by an inner
// function, a cell argument, free variables of a closure) with defaults and
// keyword-only defaults. Such callees take the driver's general call
// (cacheCallPyGeneralCells), which makes the cells; these checks cover the
// guards that must fall back when __defaults__, __kwdefaults__ or __code__
// change, the errors for wrong argument counts, recursion and lifetime.

func TestPythonCallCellsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import gc, weakref, sys

def show(label, fn):
    try:
        print(label, fn())
    except BaseException as e:
        print(label, type(e).__name__, e)

# callees that have cell variables of their own (own cells, cell arguments, free variables)
def own_cell(a, b=2):
    x = a + b
    def get(): return x
    return get() + x
def cell_arg(a, b=3, *, k=4):
    def get(): return a * b * k
    a += 1
    return get()
def cell_free(y):
    z = y * 2
    def mid(w):
        def inner(): return z + w + y
        return inner()
    return mid(z)
def make_free(n):
    def f(a, b=n):
        return a + b + n
    return f
def make_free_kw(n):
    def f(a, *, k=n):
        return a + k + n
    return f
def gen_cell(a, b=1):
    def g(): return a + b
    yield g()
    yield g() + 1
def counter(start=0):
    n = start
    def inc():
        nonlocal n
        n += 1
        return n
    return inc
def site1(f): return f(1)
def site2(f): return f(1, 2)
def site0(f): return f()

for rnd in range(8):
    r = (site1(own_cell), site2(own_cell), site1(cell_arg), site2(cell_arg),
         site1(cell_free), site1(make_free(10)), site2(make_free(10)),
         site1(make_free_kw(5)), list(site1(gen_cell)), list(site2(gen_cell)))
    c = site0(counter)
    c2 = site1(counter)
    r2 = (c(), c(), c2(), c2())
print(r, r2)

# the same site with callees that differ: identity guard misses, refill
fs = [own_cell, cell_arg, make_free(1), make_free(2), make_free_kw(3), cell_free, own_cell]
for rnd in range(6):
    out = [site1(f) for f in fs]
print(out)

# errors: wrong number of arguments for a callee with cells
show('too many', lambda: site2(cell_free))
show('too few', lambda: site0(cell_free))
show('kwonly', lambda: site2(make_free_kw(1)))
# a cell variable that is unbound when read
def unbound(a, b=1):
    def g(): return u
    r = g
    try:
        return g()
    except NameError as e:
        return str(e)
    u = 1
for _ in range(5):
    rr = site1(unbound)
print(rr)

# defaults and closure replaced after the site is warm
f = make_free(7)
for _ in range(6): site1(f)
f.__defaults__ = (100,)
print(site1(f))
f.__defaults__ = None
show('no default', lambda: site1(f))
f.__defaults__ = (1,)
print(site1(f))
def other(a, b=0): return ('other', a, b)
for _ in range(6): site1(own_cell)
own_cell.__code__ = other.__code__
print(site1(own_cell))
cell_arg.__kwdefaults__ = {'k': 9}
for _ in range(3): print(site1(cell_arg))
cell_arg.__kwdefaults__ = {}
show('kwdef gone', lambda: site1(cell_arg))
def mk3():
    q = 1
    def f(a, b=2):
        return a + b + q
    def setq(v):
        nonlocal q
        q = v
    return f, setq
f3, setq = mk3()
for i in range(6):
    setq(i)
    print(site1(f3), end=' ')
print()
# recursion through cells
def rec(n, acc=0):
    def add(): return acc + n
    return acc if n == 0 else rec(n - 1, add())
print(site1(lambda a: rec(100, a)))
def deep(n, k=1):
    def g(): return n
    return deep(n + 1) + g()
show('recursion', lambda: site1(deep))
# lifetime: a callee's cells and the function are freed
class Obj: pass
def life():
    o = Obj()
    r = weakref.ref(o)
    def h(a, b=o):
        def g(): return a
        return g()
    for _ in range(5): site1(h)
    return r
wr = life()
gc.collect()
print(wr() is None)
print('done')
`)
}
