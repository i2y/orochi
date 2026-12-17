package vm

import "testing"

// The inline caches that a type version guards borrow the type and what
// they found in its MRO (inlineCache), so a class that nothing else refers
// to dies at gc.collect(), as in CPython, after its attributes were read
// through them. Each program prints whether the class is dead.

// An instance attribute, a method, stores that replace and add attributes,
// and attributes of an instance whose __dict__ was materialized (the dict
// hint caches).
func TestTypeCacheInstanceKeepsNoClassSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `import gc, weakref
def make():
    class C:
        def m(self): return 1
    c = C(); c.x = 1
    return C, c
def use(c):
    for _ in range(3):
        c.x; c.m()
C, c = make(); w = weakref.ref(C); use(c); C = c = None; gc.collect()
print('class', 'dead' if w() is None else 'ALIVE')
def make2():
    class C:
        k = 5
        def m(self): return 1
    return C
def store(o):
    for i in range(50):
        o.a = i
        o.b = i
def load(o):
    t = 0
    for _ in range(50):
        t += o.a + o.k + o.m()
    return t
C = make2(); w = weakref.ref(C)
for _ in range(3):
    o = C(); store(o); print(load(o))
o = C = None; gc.collect()
print('stores and loads', 'dead' if w() is None else 'ALIVE')
def make3():
    class C:
        k = 5
        def m(self): return 1
    return C
C = make3(); w = weakref.ref(C)
o = C(); o.a = 1; o.__dict__; o.z = 2
def hint(o):
    t = 0
    for _ in range(50):
        o.a = 3
        t += o.a + o.z + o.k + o.m()
    return t
print(hint(o)); o = C = None; gc.collect()
print('dict hint', 'dead' if w() is None else 'ALIVE')
`)
}

// A method that uses super(), whose __class__ cell refers to the class.
func TestTypeCacheSuperMethodKeepsNoClassSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `import gc, weakref
def make():
    class B:
        def m(self): return 1
    class C(B):
        def m(self): return super().m() + 1
    return C
def use(o):
    t = 0
    for _ in range(50): t += o.m()
    return t
C = make(); w = weakref.ref(C); print(use(C())); C = None; gc.collect()
print('super method', 'dead' if w() is None else 'ALIVE')
`)
}

// A class attribute that is an instance of the class, read on the class
// (an enum member is one).
func TestTypeCacheClassValueKeepsNoClassSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `import gc, weakref, enum
def make():
    class E:
        pass
    E.a = E()
    return E
def use(E):
    for _ in range(50): E.a
    return type(E.a).__name__
E = make(); w = weakref.ref(E); print(use(E)); E = None; gc.collect()
print('instance in class', 'dead' if w() is None else 'ALIVE')
def make2():
    class Color(enum.Enum):
        RED = 1
        BLUE = 2
    return Color
def use2(Color):
    for _ in range(50): Color.RED; Color.BLUE.value
    return Color.RED.name
Color = make2(); w = weakref.ref(Color); print(use2(Color)); Color = None; gc.collect()
print('enum member', 'dead' if w() is None else 'ALIVE')
`)
}

// __slots__ members, loaded and stored.
func TestTypeCacheSlotsKeepsNoClassSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `import gc, weakref
def make():
    class S:
        __slots__ = ('x', 'y')
        def m(self): return self.x
    return S
def use(o):
    t = 0
    for i in range(50):
        o.x = i; o.y = 1
        t += o.x + o.y + o.m()
    return t
S = make(); w = weakref.ref(S); print(use(S())); S = None; gc.collect()
print('slots', 'dead' if w() is None else 'ALIVE')
`)
}

// A property with a getter and a setter.
func TestTypeCachePropertyKeepsNoClassSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `import gc, weakref
def make():
    class P:
        def __init__(self): self._v = 2
        @property
        def v(self): return self._v
        @v.setter
        def v(self, x): self._v = x
    return P
def use(o):
    t = 0
    for i in range(50):
        o.v = i
        t += o.v
    return t
P = make(); w = weakref.ref(P); print(use(P())); P = None; gc.collect()
print('property', 'dead' if w() is None else 'ALIVE')
`)
}

// Attributes, class methods and static methods read on the class object.
func TestTypeCacheClassObjectKeepsNoClassSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `import gc, weakref
def make():
    class K:
        n = 3
        def f(self): return 1
        @classmethod
        def cm(cls): return cls.n
        @staticmethod
        def sm(): return 4
    return K
def use(K):
    t = 0
    for _ in range(50):
        t += K.n + K.cm() + K.sm() + K.f(None)
    return t
K = make(); w = weakref.ref(K); print(use(K)); K = None; gc.collect()
print('class object', 'dead' if w() is None else 'ALIVE')
`)
}

// A class with a metaclass of its own, read on the class and an instance.
func TestTypeCacheMetaclassKeepsNoClassSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `import gc, weakref
def make():
    class Meta(type):
        def hello(cls): return 1
        tag = 7
    class M(metaclass=Meta):
        n = 3
        def f(self): return 2
    return Meta, M
def use(M):
    t = 0
    o = M()
    for _ in range(50):
        t += M.n + M.hello() + M.tag + o.f() + o.n
    return t
Meta, M = make(); wm = weakref.ref(Meta); w = weakref.ref(M); print(use(M)); Meta = M = None; gc.collect()
print('metaclass', 'dead' if wm() is None else 'ALIVE', 'class', 'dead' if w() is None else 'ALIVE')
`)
}

// A subclass whose base is replaced after the caches were filled: the
// loads see the new base, and the old base dies.
func TestTypeCacheChangedBaseKeepsNoClassSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `import gc, weakref
def make():
    class A:
        def m(self): return __class__.__name__
        k = 'A'
    class B:
        def m(self): return __class__.__name__
        k = 'B'
    class C(A): pass
    return A, B, C
def use(o):
    r = None
    for _ in range(50): r = (o.m(), o.k)
    return r
A, B, C = make(); c = C(); print(use(c))
wa = weakref.ref(A)
C.__bases__ = (B,)
print(use(c))
A = None; gc.collect()
print('old base', 'dead' if wa() is None else 'ALIVE')
w = weakref.ref(C); B = C = c = None; gc.collect()
print('subclass', 'dead' if w() is None else 'ALIVE')
`)
}

// A constructor that enters __init__, a Python __getitem__, and a site
// that sees three classes.
func TestTypeCacheCallsAndPolymorphicKeepNoClassSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `import gc, weakref
def make():
    class I:
        def __init__(self, v): self.v = v
    class G:
        def __getitem__(self, i): return i
    class X:
        def m(self): return 1
    class Y:
        def m(self): return 2
    class Z:
        def m(self): return 3
    return I, G, X, Y, Z
def build(I):
    return sum(I(i).v for i in range(50))
def getitem(g):
    return sum(g[i] for i in range(50))
def poly(objs):
    t = 0
    for _ in range(20):
        for o in objs: t += o.m()
    return t
classes = make(); ws = [weakref.ref(k) for k in classes]
I, G, X, Y, Z = classes
print(build(I), getitem(G()), poly([X(), Y(), Z()]))
classes = I = G = X = Y = Z = None; gc.collect()
print('init, getitem, polymorphic', ['dead' if w() is None else 'ALIVE' for w in ws])
`)
}

// Classes that die between the fills of the same sites: a new class can
// take the address of a dead one, and its new version tag makes the
// borrowed entry miss. An instance whose class is assigned keeps its
// shape.
func TestTypeCacheReusedAddressSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `import gc
def make(i):
    class C:
        v = i
        def m(self): return self.v + self.w
    return C
def read(o):
    return o.m(), o.v, o.w, type(o).v
def store(o, i):
    o.w = i
bad = []
for i in range(300):
    C = make(i); o = C(); store(o, i)
    if read(o) != (2 * i, i, i, i):
        bad.append(i)
    C = o = None
    if i % 7 == 0:
        gc.collect()
print('reused addresses', bad)
class A:
    def __init__(self): self.x = 1; self.y = 2
def mk():
    class B:
        def __init__(self): self.y = 3; self.x = 4
    return B
def getx(o): return o.x
bad = []
for i in range(100):
    a = A()
    B = mk(); b = B(); b.__class__ = A
    r = (getx(a), getx(b))
    if r != (1, 4):
        bad.append((i, r))
    B = b = None
    if i % 5 == 0:
        gc.collect()
print('class assignment', bad)
`)
}

// _abc._abc_init pops __abc_tpflags__ from the class dict after the
// _abc_impl assignment, which a metaclass __setattr__ can follow with loads
// of the attribute that fill a cache. orochi modifies the type with the pop,
// so the load after it raises; CPython does not, and its borrowed cache
// still returns the popped value.
func TestTypeCacheAbcTpflagsPopSameAsCPython(t *testing.T) {
	checkSameAsCPythonExcept(t, map[string]struct{ got, reason string }{
		"after not an intnot an intnot an int": {"after AttributeError", "CPython's cache keeps the value that _abc_init popped"},
	}, `import abc, gc
def get(c):
    return c.__abc_tpflags__
class Meta(abc.ABCMeta):
    def __setattr__(cls, name, value):
        super().__setattr__(name, value)
        if name == '_abc_impl':
            for _ in range(20):
                get(cls)
def make():
    class C(metaclass=Meta):
        __abc_tpflags__ = ''.join(['not an int'] * 3)
    return C
C = make()
gc.collect()
try:
    print('after', get(C))
except AttributeError as e:
    print('after AttributeError')
`)
}
