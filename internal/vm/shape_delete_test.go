package vm

import "testing"

// TestDeleteAttributes compares attributes that come and go with CPython: the
// order of the others, class attributes that show again, what loads and
// stores with caches find, and errors.
func TestDeleteAttributes(t *testing.T) {
	checkSameAsCPython(t, `
import gc, sys, weakref

class A:
    x = 'class x'
    y = 'class y'

class Watched:
    pass

def get(o): return o.x
def put(o, v): o.x = v
def drop(o): del o.x

for round in range(40):
    o = A()
    o.a = 1
    put(o, round)
    assert get(o) == round
    drop(o)
    assert get(o) == 'class x'
    o.b = 2
    put(o, -round)
    assert get(o) == -round
    if round % 3 == 0:
        del o.b
        assert list(o.__dict__) == ['a', 'x'], list(o.__dict__)
        drop(o)
        assert get(o) == 'class x' and vars(o) == {'a': 1}
    elif round % 3 == 1:
        drop(o); del o.b; del o.a
        assert vars(o) == {} and get(o) == 'class x'
        put(o, 5)
        assert vars(o) == {'x': 5}
print(vars(o))

o = A()
for name in 'abc':
    setattr(o, name, name)
for name in 'c', 'b', 'x', 'a', 'a':
    try:
        delattr(o, name)
        print('deleted', name)
    except AttributeError as e:
        print(e, e.name, e.obj is o)
o.z = 1
print(vars(o))
try:
    del o.nothing
except AttributeError as e:
    print(e)
try:
    del o.nothing.more
except AttributeError as e:
    print(e)

# What a deleted attribute had is free.
o = A()
o.w = Watched()
r = weakref.ref(o.w)
del o.w
gc.collect()
print(r())

class S(str):
    pass

o = A()
o.p = 1
setattr(o, S('q'), 2)
delattr(o, 'q')
o.q = 3
delattr(o, S('q'))
print(vars(o), [type(k).__name__ for k in vars(o)])

class Many:
    def __init__(self, n):
        for i in range(n):
            setattr(self, f'a{i}', i)

for n in 1, 2, 5, 6, 10, 11, 21, 22, 29, 30, 31, 32, 60:
    m = Many(n)
    names = [f'a{i}' for i in range(n)]
    assert [getattr(m, k) for k in names] == list(range(n))
    assert list(vars(m)) == names and list(vars(m).values()) == list(range(n))
    m.more = 1
    del m.a0
    print(n, len(vars(m)), list(vars(m))[-2:], m.more, hasattr(m, 'a0'))
    m = Many(n)
    delattr(m, f'a{n - 1}')
    m.more = 2
    assert list(vars(m)) == names[:-1] + ['more']

class D:
    def __set_name__(self, owner, name): self.name = name
    def __set__(self, o, v): o.__dict__['_' + self.name] = v
    def __delete__(self, o): print('delete', self.name)

class E:
    d = D()
    __slots__ = 's', '__dict__'

e = E()
e.d = 1
del e.d
e.s = 1
e.t = 2
del e.t
del e.s
try:
    del e.s
except AttributeError as x:
    print(x)
print(vars(e))
`)
}
