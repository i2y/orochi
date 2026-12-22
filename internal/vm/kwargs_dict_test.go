package vm

import "testing"

// TestKwargsDict compares the *args and **kwargs of calls with CPython: which
// dict a callee gets, what it holds, in which order, and the errors.
func TestKwargsDict(t *testing.T) {
	checkSameAsCPython(t, `
import sys, functools

def g(*a, **k): return a, k
def p(x, /, y=0, *a, z=5, **k): return x, y, a, z, k
def q(x, /, **k): return x, k
def n(x, y=1): return x, y
def nested(**k):
    def inner(): return k
    k = dict(k, more=1)
    return inner()
def store(**k):
    k['new'] = 1
    return k

class S(str):
    pass

class M:
    def keys(self): return ['m1', 'm2']
    def __getitem__(self, k): return k * 2

def show(f, *a, **k):
    try:
        print(f.__name__, f(*a, **k))
    except TypeError as e:
        print(f.__name__, 'TypeError', e)

kw = {'b': 2, 'a': 1}
for i in range(3):
    print(g(1, a=1, b=2), g(a=1), g(1), g(*(1, 2), **kw), g(**kw, c=3), g(c=3, **kw), g(**M()), g(**kw, **M()))
    show(p, 1); show(p, 1, 2, 3, z=4, w=5); show(p, 1, y=2, w=3); show(p, x=1); show(p, 1, x=2); show(p, 1, 2, y=3)
    show(q, 1, x=2); show(q, x=2); show(q); show(n, 1, y=2); show(n, 1, q=2); show(n, 1, x=2); show(n, 1, 2, 3)
    print(nested(a=1), nested(**kw), store(a=1), store(**kw), kw)

# The dict of the callee is its own.
r = g(**kw)[1]
r['c'] = 3
r2 = store(**r)
print(kw, r, r2, r2 is r)
def twice(**k):
    one, two = g(**k)[1], g(**k)[1]
    return one is two, one is k, one == k
print(twice(a=1, b=2))

# Names that are no exact str, names made at run time, no strings.
name = ''.join(['z', 'z'])
print(g(**{name: 1, 'a': 2}), [type(x).__name__ for x in g(**{S('u'): 1})[1]])
print(p(1, **{''.join(['y']): 7, S('z'): 8, S('o'): 9}))
for bad in {1: 2}, {'a': 1, 2: 3}, 5:
    for f in g, p, n:
        try:
            print(f(1, **bad))
        except TypeError as e:
            print(e)
try:
    g(a=1, **{'a': 2})
except TypeError as e:
    print(e)
try:
    g(**{'a': 2}, **{'a': 3})
except TypeError as e:
    print(e)

# The size of the dict and a deleted entry.
for count in 1, 4, 5, 6, 10, 11, 21, 22, 42, 43, 170, 171, 400:
    d = {f'k{i}': i for i in range(count)}
    e = g(**d)[1]
    assert e == d and list(e) == list(d)
    del d['k0']
    e = g(**d)[1]
    assert e == d and list(e) == list(d)
    e['x'] = 1
    assert len(e) == count and e['x'] == 1
    names = ', '.join(f'k{i}={i}' for i in range(count))
    e = eval(f'g({names})')[1]
    assert list(e.items()) == [(f'k{i}', i) for i in range(count)]
print(sys.getsizeof(g(a=1)[1]), sys.getsizeof(g(**kw)[1]), sys.getsizeof(g(a=1, b=2, c=3, d=4, e=5, f=6)[1]))

# Methods, partial objects, classes, generators, coroutines.
class C:
    def __init__(self, *a, **k): self.a, self.k = a, k
    def m(self, *a, **k): return a, k
    def __call__(self, **k): return k
    @classmethod
    def c(cls, **k): return k
c = C(1, a=2)
print(c.a, c.k, c.m(1, b=2), c.m(**kw), c(self2=1), C.c(**kw), C(**kw).k, functools.partial(g, 1, a=2)(3, b=4))
try:
    c(self=1)
except TypeError as e:
    print(e)
def gen(*a, **k):
    yield a
    yield k
print(list(gen(1, a=2)), list(gen(**kw)))
print(eval('locals()', {}, g(**kw)[1]))
def f():
    try:
        return sys._getframe(1).f_locals['k']
    finally:
        pass
def viaframe(**k): return f() is k
print(viaframe(a=1), viaframe(**kw))
`)
}
