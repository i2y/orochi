package vm

import "testing"

// The class-object attribute caches (CPython's LOAD_ATTR_CLASS and
// LOAD_ATTR_CLASS_WITH_METACLASS_CHECK) must keep the full type_getattro
// semantics when classes, bases or metaclasses change after a site is cached.
func TestClassAttrCacheSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import traceback

def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        tb = traceback.extract_tb(e.__traceback__)[-1]
        print(label, type(e).__name__, e, tb.lineno, tb.colno, tb.end_colno)

def warm(f, n=30):
    for _ in range(n):
        f()

class C:
    x = 5
    def method(self):
        return ('method', self)

def read_x():
    return C.x

def read_method():
    return C.method

warm(read_x)
warm(read_method)
print('initial', read_x(), read_method().__name__)
C.x = 6
print('reassigned', read_x())
del C.x
show('deleted', read_x)
C.x = 7
print('restored', read_x())

class Sub(C):
    pass

def read_sub():
    return Sub.x
warm(read_sub)
print('sub inherited', read_sub())
Sub.x = 8
print('sub override', read_sub(), read_x())
C.x = 9
print('base reassigned after override', read_sub(), read_x())
del Sub.x
print('base visible again', read_sub())

class Override(C):
    def method(self):
        return ('override', self)

def read_override_method():
    return Override.method
warm(read_override_method)
print('override method', read_override_method().__name__, read_override_method()(object())[0])
Override.method = lambda self: ('lambda', self)
print('method reassigned', read_override_method()(object())[0])

class Meta(type):
    same = 'meta same'
    def nondata(self, obj=None):
        return 'meta nondata'

class UsesMeta(metaclass=Meta):
    x = 10
    same = 'class same'

def read_meta_x():
    return UsesMeta.x

def read_meta_same():
    return UsesMeta.same

warm(read_meta_x)
warm(read_meta_same)
print('metaclass initial', read_meta_x(), read_meta_same())
Meta.x = 'meta x'
print('metaclass ordinary added', read_meta_x())
UsesMeta.x = 11
print('class reassigned with meta same name', read_meta_x())
del Meta.x
print('metaclass ordinary removed', read_meta_x())

class DataMeta(type):
    @property
    def shadow(cls):
        return 'data descriptor'

class DataShadowed(metaclass=DataMeta):
    shadow = 'class shadow'
    x = 12

def read_shadow():
    return DataShadowed.shadow

def read_data_x():
    return DataShadowed.x
warm(read_shadow)
warm(read_data_x)
print('data descriptor precedence', read_shadow(), read_data_x())

class Mutable:
    pass
class HoldsMutable:
    value = Mutable()
    x = 13

def read_mutable():
    return HoldsMutable.value

def read_hm_x():
    return HoldsMutable.x
warm(read_mutable)
warm(read_hm_x)
print('mutable value', type(read_mutable()).__name__, read_hm_x())

class Getattribute:
    x = 14
    def __getattribute__(self, name):
        return object.__getattribute__(self, name)

def read_ga_x():
    return Getattribute.x
warm(read_ga_x)
print('instance getattribute does not affect class load', read_ga_x())

print('dunder class', UsesMeta.__class__ is Meta, C.__class__ is type)
`)
}

// The module-attribute cache must follow rebinding, deletion and module
// __getattr__ exactly.
func TestModuleAttrCacheSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import types, traceback

def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        tb = traceback.extract_tb(e.__traceback__)[-1]
        print(label, type(e).__name__, e, tb.lineno, tb.colno, tb.end_colno)

mod = types.ModuleType('cache_mod')
mod.x = 1

def read_x():
    return mod.x
for _ in range(30):
    read_x()
print('initial', read_x())
mod.x = 2
print('rebound', read_x())
del mod.x
show('deleted', read_x)
mod.x = 3
print('restored', read_x())
mod.__getattr__ = lambda name: ('fallback', name)
print('present beats getattr', read_x())
del mod.x
print('fallback after delete', read_x())
del mod.__getattr__
show('fallback removed', read_x)
`)
}

// The __slots__ fast paths (CPython's LOAD_ATTR_SLOT and STORE_ATTR_SLOT)
// must miss for unset or deleted slots so the full member descriptor raises,
// and must be invalidated when the class changes.
func TestSlotsAttrCacheSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import traceback

def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        tb = traceback.extract_tb(e.__traceback__)[-1]
        print(label, type(e).__name__, e, tb.lineno, tb.colno, tb.end_colno)

class S:
    __slots__ = ('x', 'y')

def warm(f, n=30):
    for _ in range(n):
        f()

s = S()
s.x = 1
s.y = 2

def read_x():
    return s.x

def write_x():
    global written
    s.x = written
    return s.x
written = 3
warm(read_x)
warm(write_x)
print('initial', read_x(), write_x())
written = 4
print('store hit after warm', write_x(), s.x)
del s.x
show('deleted load', read_x)
show('delete twice', lambda: s.__delattr__('x'))
s.x = 5
print('restored', read_x())

class Base:
    __slots__ = ('a',)
class Sub(Base):
    __slots__ = ('b',)
sub = Sub()
sub.a = 10
sub.b = 11

def read_a():
    return sub.a

def read_b():
    return sub.b

def write_b():
    sub.b = 12
warm(read_a)
warm(read_b)
warm(write_b)
print('inherited slots', read_a(), read_b(), sub.b)
del sub.a
show('inherited deleted', read_a)
sub.a = 13
print('inherited restored', read_a())

class Duplicate(Base):
    __slots__ = ('a',)
dup = Duplicate()
dup.a = 20

def read_dup():
    return dup.a
warm(read_dup)
print('duplicate slot', read_dup())
del Duplicate.a
show('class descriptor deleted', read_dup)
Duplicate.a = Base.__dict__['a']
show('base descriptor reassigned to subclass name', read_dup)

class Reassign:
    __slots__ = ('x',)
r = Reassign()
r.x = 30

def read_r():
    return r.x
warm(read_r)
print('before class delete', read_r())
del Reassign.x
show('after class delete', read_r)
Reassign.x = 31
print('after class plain reassign', read_x(), read_r())

class CallableSlot:
    __slots__ = ('f',)
c = CallableSlot()
c.f = lambda: 'called'

def call_slot():
    return c.f()
warm(call_slot)
print('method-load of slot value', call_slot())

class HasDictBase:
    __slots__ = ('x',)
class HasDict(HasDictBase):
    pass
h = HasDict()
h.x = 40
h.extra = 41

def read_hx():
    return h.x

def write_hx():
    h.x = 42
warm(read_hx)
warm(write_hx)
print('slots with dict subclass', read_hx(), h.x, h.extra)
del h.x
show('slots with dict deleted', read_hx)
`)
}

// Python __getitem__ frames pushed by BINARY_OP_SUBSCR_GETITEM must have
// the same lookup, mutation, traceback, frame-introspection and lifetime
// behavior as the generic mapping protocol.
func TestGetItemPythonFrameCacheSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import gc, traceback, weakref

def warm(f, n=30):
    for _ in range(n):
        f()

def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        tb = traceback.extract_tb(e.__traceback__)
        print(label, type(e).__name__, e, [(x.name, x.lineno) for x in tb])

class C:
    def __getitem__(self, key):
        return ('base', key)

c = C()

def read1():
    return c[1]
warm(read1)
print('initial', read1(), c['x'], c[(1, 2)])

class Sub(C):
    pass
sub = Sub()

def read_sub():
    return sub[2]
warm(read_sub)
print('inherited', read_sub())
C.__getitem__ = lambda self, key: ('reassigned', key)
print('class reassigned', read1(), read_sub())
del C.__getitem__
show('class deleted', read1)

class Base:
    def __getitem__(self, key):
        return ('baseimpl', key)
class Child(Base):
    def __getitem__(self, key):
        return ('childimpl', key)
child = Child()

def read_child():
    return child[3]
warm(read_child)
print('override before delete', read_child())
del Child.__getitem__
print('override deleted falls back', read_child())

def original(self, key):
    return ('original', key)
def replacement(self, key):
    return ('replacement', key)
class MutCode:
    def __getitem__(self, key):
        return ('mutcode', key)
m = MutCode()

def read_m():
    return m[4]
warm(read_m)
print('code before', read_m())
MutCode.__dict__['__getitem__'].__code__ = replacement.__code__
print('code replaced', read_m())
def complex_code(self, key, extra=None):
    return ('complex', key, extra)
MutCode.__dict__['__getitem__'].__code__ = complex_code.__code__
show('without the default', read_m)
MutCode.__dict__['__getitem__'].__defaults__ = (None,)
print('complex code still correct', read_m())

class Raises:
    def __getitem__(self, key):
        if failing:
            raise ValueError(('getitem', key))
        return ('ok', key)
r = Raises()
failing = False

def read_r():
    return r[5]
warm(read_r)
print('raise warm', read_r())
failing = True
show('raise traceback', read_r)

class Frames:
    def __getitem__(self, key):
        import sys
        f = sys._getframe()
        return (f.f_code.co_name, f.f_back.f_code.co_name, f.f_locals['key'], self is fr)
fr = Frames()

def read_frame():
    return fr[6]
warm(read_frame)
print('frame introspection', read_frame())

def closure_maker():
    tag = 'closure'
    class ClosureGet:
        def __getitem__(self, key):
            return (tag, key)
    return ClosureGet()
cg = closure_maker()

def read_cg():
    return cg[7]
warm(read_cg)
print('closure getitem', read_cg())

class InstanceIgnores:
    pass
ii = InstanceIgnores()
ii.__getitem__ = lambda key: ('instance', key)
show('instance attribute ignored', lambda: ii[8])

class Meta(type):
    def __getitem__(cls, key):
        return ('meta', cls.__name__, key)
class UsesMeta(metaclass=Meta):
    pass

def read_meta():
    return UsesMeta[9]
warm(read_meta)
print('metaclass getitem', read_meta())
Meta.__getitem__ = lambda cls, key: ('meta2', cls.__name__, key)
print('metaclass reassigned', read_meta())

def cache_lifetime():
    calls = []
    def outer():
        class Local:
            def __getitem__(self, key):
                return key
        fn = Local.__getitem__
        obj = Local()
        ref = weakref.ref(fn, lambda ref: calls.append('dead'))
        for i in range(5):
            obj[0]
        return ref
    ref = outer()
    gc.collect()
    return ref(), calls
print('cache lifetime', cache_lifetime())
`)
}

// Property fget frames pushed by LOAD_ATTR_PROPERTY must preserve data
// descriptor precedence, mutation behavior, tracebacks, frame objects and
// object lifetimes.
func TestPropertyFrameCacheSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import gc, traceback, weakref

def warm(f, n=30):
    for _ in range(n):
        f()

def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        tb = traceback.extract_tb(e.__traceback__)
        print(label, type(e).__name__, e, [(x.name, x.lineno) for x in tb])

class P:
    def __init__(self):
        self.hidden = 3
    @property
    def x(self):
        return self.hidden + 1

p = P()

def read_x():
    return p.x
warm(read_x)
print('initial', read_x())
p.hidden = 8
print('state visible', read_x())
show('no setter', lambda: setattr(p, 'x', 20))
print('after the error', read_x())
class Sub(P):
    pass
sub = Sub()

def read_sub():
    return sub.x
warm(read_sub)
print('inherited', read_sub())
P.x = property(lambda self: ('reassigned', self.hidden))
print('property reassigned', read_x(), read_sub())
del P.x
show('property deleted', read_x)

class CodeMut:
    @property
    def x(self):
        return 'original'
cm = CodeMut()

def read_cm():
    return cm.x
warm(read_cm)
print('code before', read_cm())
def replacement(self):
    return 'replacement'
CodeMut.__dict__['x'].fget.__code__ = replacement.__code__
print('code replaced', read_cm())
def complex_code(self, extra=None):
    return 'complex'
CodeMut.__dict__['x'].fget.__code__ = complex_code.__code__
show('without the default', read_cm)
CodeMut.__dict__['x'].fget.__defaults__ = (None,)
print('complex code still correct', read_cm())

class Raises:
    @property
    def x(self):
        if failing:
            raise ValueError('property')
        return 'ok'
rp = Raises()
failing = False

def read_rp():
    return rp.x
warm(read_rp)
print('raise warm', read_rp())
failing = True
show('raise traceback', read_rp)

class Frames:
    @property
    def x(self):
        import sys
        f = sys._getframe()
        return (f.f_code.co_name, f.f_back.f_code.co_name, self is fp)
fp = Frames()

def read_frame():
    return fp.x
warm(read_frame)
print('frame introspection', read_frame())

class Fallback:
    @property
    def x(self):
        raise AttributeError('x missing')
    def __getattr__(self, name):
        return ('fallback', name)
fb = Fallback()

def read_fb():
    return fb.x
warm(read_fb)
print('getattr after AttributeError', read_fb())

def closure_maker():
    tag = 'closure'
    class ClosureProp:
        @property
        def x(self):
            return tag
    return ClosureProp()
cp = closure_maker()

def read_cp():
    return cp.x
warm(read_cp)
print('closure property', read_cp())

class InstanceData:
    @property
    def x(self):
        return 'property'
idat = InstanceData()
idat.__dict__['x'] = 'instance'

def read_idat():
    return idat.x
warm(read_idat)
print('data descriptor precedence', read_idat())

def cache_lifetime():
    calls = []
    def outer():
        class Local:
            @property
            def x(self):
                return 1
        fn = Local.__dict__['x'].fget
        obj = Local()
        ref = weakref.ref(fn, lambda ref: calls.append('dead'))
        for i in range(5):
            obj.x
        return ref
    ref = outer()
    gc.collect()
    return ref(), calls
print('cache lifetime', cache_lifetime())
`)
}

// ---- generated from .cache/t scripts ----

// Class-object caches (including values of mutable types, which orochi guards
// by the version of the value's type, and gc.collect() lifetimes) must follow
// every change of the class, its bases and its metaclass.
func TestClassAttrCacheEdgeCasesSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import gc, weakref, traceback, enum

def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        tb = traceback.extract_tb(e.__traceback__)[-1]
        print(label, type(e).__name__, e, tb.lineno, tb.colno, tb.end_colno)

def warm(f, n=40):
    for _ in range(n):
        f()

# Metaclass data descriptor added after the site is cached.
class Meta(type):
    pass
class A(metaclass=Meta):
    x = 1
def rx(): return A.x
warm(rx)
print('plain', rx())
Meta.x = property(lambda cls: 'meta data')
print('meta data descriptor added', rx())
del Meta.x
print('meta data descriptor removed', rx())
Meta.x = 'meta plain'
print('meta nondata value added (class wins)', rx())
del A.x
print('class attr gone (meta plain visible)', rx())
A.x = 5
print('class attr back', rx())

# Metaclass changed by __class__ assignment.
class M1(type): tag = 'm1'
class M2(type): tag = 'm2'
class B(metaclass=M1):
    y = 'by'
def ry(): return B.y
def rtag(): return B.tag
warm(ry); warm(rtag)
print('m1', ry(), rtag())
B.__class__ = M2
print('m2', ry(), rtag())

# Bases reassigned.
class P1: z = 'p1'
class P2: z = 'p2'
class C(P1): pass
def rz(): return C.z
warm(rz)
print('bases p1', rz())
C.__bases__ = (P2,)
print('bases p2', rz())

# Builtin classes.
def rapp(): return list.append
def rdoc(): return int.real
def rfk(): return dict.fromkeys
def rinit(): return object.__init__
def rnew(): return object.__new__
for f in (rapp, rdoc, rfk, rinit, rnew):
    warm(f)
print(rapp() is list.append, rdoc(), rfk() == dict.fromkeys, rinit() is object.__init__, rnew() is object.__new__)
class MyInt(int): pass
def rmi(): return MyInt.real
warm(rmi)
print('getset', type(rmi()).__name__)

# Many classes through one site.
classes = []
for i in range(6):
    classes.append(type('K%d' % i, (), {'v': i, 'f': (lambda self, i=i: i)}))
def rv(c): return c.v
def rf(c): return c.f
for _ in range(50):
    out = [rv(c) for c in classes]
    out2 = [rf(c)(None) for c in classes]
print(out, out2)
classes[2].v = 'changed'
print([rv(c) for c in classes])

# Version tags run out after 1000 modifications.
class D: pass
def rd(): return D.q
res = []
for i in range(1300):
    D.q = i
    res.append(rd())
print(res == list(range(1300)))

# Metaclass with __getattr__ / __getattribute__.
class MGA(type):
    def __getattr__(cls, name): return ('getattr', name)
class E(metaclass=MGA): present = 'here'
def re_(): return E.present
def re2(): return E.absent
warm(re_); warm(re2)
print(re_(), re2())
E.absent = 'now present'
print(re2())
class MGB(type):
    def __getattribute__(cls, name): return ('getattribute', name)
class F(metaclass=MGB): present = 'here'
def rf_(): return F.present
warm(rf_)
print(rf_())

# Class attr values of several kinds.
class G:
    i = 12; s = 'str'; t = (1, 2); fl = 1.5; n = None; fn = lambda self: 1; sm = staticmethod(lambda: 's'); cm = classmethod(lambda cls: cls)
    prop = property(lambda self: 'p')
    @enum.property
    def ep(self): return 1
for name in ('i', 's', 't', 'fl', 'n', 'fn', 'sm', 'cm', 'prop', '__init__', '__doc__', '__module__', '__dict__', 'mro', '__mro__', '__name__', '__qualname__', '__class__', '__bases__'):
    src = 'def r(): return G.%s' % name
    ns = {'G': G}
    exec(src, ns)
    r = ns['r']
    warm(r, 20)
    v = r()
    print(name, type(v).__name__)
    G.i = 12
class H:
    def __init__(self): pass
    __slots__ = ('a',)
def rh(): return H.a
warm(rh)
print(type(rh()).__name__)

# Mutable descriptor-like values: later become descriptors.
class Val: pass
class Holder: v = Val()
def rhv(): return Holder.v
warm(rhv)
print(type(rhv()).__name__)
Val.__get__ = lambda self, obj, tp: 'now a descriptor'
print(rhv())
del Val.__get__
print(type(rhv()).__name__)
v2 = Val()
Holder.v = v2
warm(rhv)
print(type(rhv()).__name__)
class Val2: pass
v2.__class__ = Val2
Val2.__get__ = lambda self, obj, tp: 'val2 descriptor'
print(rhv())


# The value's type is a subclass of the class that gains __get__ (or __set__).
class Base0: pass
class Sub0(Base0): pass
class Sub1(Sub0): pass
class Holder2: w = Sub1()
def rw2(): return Holder2.w
warm(rw2)
print(type(rw2()).__name__)
Base0.__get__ = lambda self, obj, tp: 'base descriptor'
print(rw2())
del Base0.__get__
print(type(rw2()).__name__)
Sub0.__get__ = lambda self, obj, tp: 'sub0 descriptor'
print(rw2())
del Sub0.__get__
warm(rw2)
Sub1.__set__ = lambda self, obj, value: None
print(type(rw2()).__name__)
class Mixin:
    def __get__(self, obj, tp): return 'mixin descriptor'
del Sub1.__set__
warm(rw2)
Sub1.__bases__ = (Sub0, Mixin)
print(rw2())

# Enum.
class Color(enum.Enum):
    RED = 1
    GREEN = 2
def rc(): return Color.RED
warm(rc)
print(rc(), rc() is Color.RED)
type.__setattr__(Color, 'RED', 'overwritten')
print(rc())

# GC lifetime of cached class-level values.
class Obj: pass
def mk():
    def fn(self): return 1
    return fn
class L: pass
L.m = mk()
def rl(): return L.m
warm(rl)
wr = weakref.ref(L.m)
L.m = 1
gc.collect()
print('freed after reassign', wr() is None)
class Meta3(type): pass
class L3(metaclass=Meta3): pass
L3.m = mk()
def rl3(): return L3.m
warm(rl3)
wr = weakref.ref(L3.m)
L3.m = 1
gc.collect()
print('freed after reassign (meta)', wr() is None)
`)
}

// Slot caches must keep polymorphism, __setattr__ and __getattr__ hooks, class
// swaps, subclass properties and the lifetime of overwritten values.
func TestSlotsAttrCacheEdgeCasesSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import gc, weakref, traceback

def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        tb = traceback.extract_tb(e.__traceback__)[-1]
        print(label, type(e).__name__, e, tb.lineno, tb.colno, tb.end_colno)

def warm(f, *a, n=40):
    for _ in range(n):
        f(*a)

class L(list):
    __slots__ = ('a', 'b')
l = L([1, 2]); l.a = 5
def rl(o): return o.a
def wl(o, v): o.a = v
warm(rl, l); warm(wl, l, 7)
print(rl(l), l)
del l.a
show('del list-slot', lambda: rl(l))

class W:
    __slots__ = ('x', '__weakref__')
w = W(); w.x = 1
def rw(o): return o.x
warm(rw, w)
r = weakref.ref(w)
print(rw(w), r() is w)

class D:
    __slots__ = ('x', '__dict__')
d = D(); d.x = 3; d.y = 4
warm(rw, d)
print(rw(d), d.y, d.__dict__)

# Polymorphic slot site with two classes (same slot name) and a plain class.
class S1: __slots__ = ('v',)
class S2: __slots__ = ('v',)
class P:
    def __init__(self): self.v = 'plain'
class S3(S1): __slots__ = ()
objs = []
for k in (S1, S2, S3):
    o = k(); o.v = k.__name__; objs.append(o)
objs.append(P())
def rv(o): return o.v
for _ in range(50):
    out = [rv(o) for o in objs]
print(out)
def wv(o, x): o.v = x
for _ in range(50):
    for o in objs: wv(o, 'w')
print([rv(o) for o in objs])

# __setattr__ defined later / slot store with __setattr__
class SA:
    __slots__ = ('v',)
sa = SA()
def wsa(o, x): o.v = x
warm(wsa, sa, 1)
print(sa.v)
log = []
SA.__setattr__ = lambda self, name, value: (log.append((name, value)), object.__setattr__(self, name, value))[1]
wsa(sa, 2)
print(sa.v, log)
del SA.__setattr__
wsa(sa, 3)
print(sa.v, log)

# __getattr__ fallback with unset slots.
class G:
    __slots__ = ('v',)
    def __getattr__(self, n): return ('fallback', n)
g = G()
def rg(o): return o.v
warm(rg, g)
print(rg(g))
g.v = 1
print(rg(g))
del g.v
print(rg(g))

# class swap between compatible slot layouts
class X1: __slots__ = ('a',)
class X2: __slots__ = ('a',)
x = X1(); x.a = 1
warm(rl, x)
x.__class__ = X2
print(rl(x), type(x).__name__)
wl(x, 9); print(x.a)

# Slot holding value then replaced by property in subclass
class Base: __slots__ = ('p',)
class Sub(Base):
    p = property(lambda self: 'prop')
b = Base(); b.p = 'slot'
s = Sub()
def rp(o): return o.p
for _ in range(50):
    rp(b)
print(rp(b))
print(rp(s))

# slots + value types
class V: __slots__ = ('i', 'f', 's', 'n')
v = V(); v.i = 1; v.f = 1.5; v.s = 'x'; v.n = None
def ri(o): return (o.i, o.f, o.s, o.n)
warm(ri, v)
print(ri(v))
v.i = 2 ** 70; v.f = float('nan')
print(ri(v))

# Slot lifetime: replaced value is freed
class Obj: pass
class H: __slots__ = ('x',)
h = H(); o = Obj(); h.x = o
wr = weakref.ref(o)
del o
def wh(o, v): o.x = v
warm(wh, h, 1)
gc.collect()
print('freed after overwrite', wr() is None)
`)
}

// Sites that see several types, classes or kinds of owner must stay correct as
// they move between monomorphic and polymorphic and as the types change.
func TestPolymorphicAttrCachesSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import traceback

def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        tb = traceback.extract_tb(e.__traceback__)
        print(label, type(e).__name__, e, [(x.name, x.lineno) for x in tb])

def make(i):
    class T:
        tag = i
        @property
        def p(self):
            return ('p', i)
        def __getitem__(self, k):
            return ('gi', i, k)
        __slots__ = ('s',)
    T.__name__ = 'T%d' % i
    return T

types = [make(i) for i in range(6)]
objs = []
for t in types:
    o = t(); o.s = ('s', t.tag); objs.append(o)

def load_p(o): return o.p
def load_gi(o): return o[1]
def load_s(o): return o.s
def load_tag(o): return o.tag
def store_s(o, v): o.s = v
def load_cls_tag(c): return c.tag
def load_cls_attr(c): return c.__getitem__

# monomorphic then polymorphic then back
for rounds, group in ((60, objs[:1]), (60, objs[:2]), (60, objs), (60, objs[3:4]), (60, objs[:3])):
    for _ in range(rounds):
        out = [(load_p(o), load_gi(o), load_s(o), load_tag(o)) for o in group]
        outc = [load_cls_tag(type(o)) for o in group]
    print(len(group), out[-1], outc[-1])

for _ in range(60):
    for i, o in enumerate(objs):
        store_s(o, i)
print([load_s(o) for o in objs])

# Change one type while the site is polymorphic.
types[1].p = property(lambda self: 'changed')
types[2].__getitem__ = lambda self, k: ('gi-changed', k)
types[3].tag = 'tag-changed'
for _ in range(10):
    out = [(load_p(o), load_gi(o), load_tag(o)) for o in objs]
print(out)
print([load_cls_tag(type(o)) for o in objs])
del types[1].p
show('deleted property', lambda: load_p(objs[1]))
del types[2].__getitem__
show('deleted getitem', lambda: load_gi(objs[2]))
show('deleted class attr', lambda: (types[3].__dict__.get('tag'), load_cls_tag(types[3])))
del types[3].tag
show('missing', lambda: load_cls_tag(types[3]))

# Many classes through one class-load site, with a metaclass that changes.
class Meta(type): pass
ks = [Meta('K%d' % i, (), {'v': i}) for i in range(8)]
def lv(c): return c.v
for _ in range(100):
    out = [lv(k) for k in ks]
print(out)
Meta.v = property(lambda cls: 'meta-data-%s' % cls.__name__)
print([lv(k) for k in ks][:2])
del Meta.v
print([lv(k) for k in ks][:2])

# The same attribute name as module attribute, class attribute and instance attribute at one site.
import types as _types
m = _types.ModuleType('m'); m.v = 'module'
class C: v = 'class'
class I:
    def __init__(self): self.v = 'instance'
for _ in range(80):
    out = [lv(m), lv(C), lv(I())]
print(out)
`)
}

// A class that is its own metatype (type) loads attributes through the same
// cache kinds as any other class.
func TestTypeLoadsFromTypeSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import traceback
class M(type):
    def __call__(cls, *a): return 'mcall'
class A(metaclass=M):
    x = 1
def r(): return type.__call__
def r2(): return M.__call__.__name__
def r3(): return type.mro
def r4(): return A.x
def r5(): return M.__name__
def r6(): return type.__name__, type.__mro__
def r7(): return type.__init__
for _ in range(30):
    pass
for f in (r, r2, r3, r4, r5, r6, r7):
    vals = [f() for _ in range(50)]
    print(f.__name__, vals[0] if f is not r4 else vals[-1], len(set(map(repr, vals))))
`)
}

// A module attribute hit must follow every way the module dict can change
// underneath it: removal and re-insertion, a resize, clear, update, another
// module at the same site, a module subclass with a property of the name, and
// a module __getattr__.
func TestModuleAttrCacheMutationsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import types, os

def warm(f, n=40):
    r = None
    for _ in range(n):
        r = f()
    return r

def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        print(label, type(e).__name__, e)

m = types.ModuleType('m1')
m.x = 1
def rx(): return m.x
def mx(): return m.x.bit_length()
warm(rx); warm(mx)
print(rx(), mx())
d = m.__dict__
d.pop('x')
show('popped', rx)
show('popped method', mx)
d['x'] = 2
print('readded', rx(), mx())
for i in range(200):
    d['k%d' % i] = i
print('after resize', rx(), mx())
d['x'] = 3
print(rx(), mx())
d.clear()
show('cleared', rx)
d['x'] = 4
print(rx())
d.update(x=5)
print(rx())

m2 = types.ModuleType('m2')
m2.x = 'two'
def rxx(mod): return mod.x
for _ in range(30):
    rxx(m)
    rxx(m2)
print(rxx(m), rxx(m2))
m.x = 'rebound'
print(rxx(m), rxx(m2))

class SubMod(types.ModuleType):
    @property
    def x(self): return 'prop-x'
warm(rx)
m.__class__ = SubMod
print('module subclass property', rx())
m.__class__ = types.ModuleType
print('module type restored', rx())

m3 = types.ModuleType('m3')
m3.__getattr__ = lambda n: ('getattr', n)
def r3(): return m3.zz
warm(r3)
print(r3())
m3.zz = 1
print(r3())
del m3.zz
print(r3())

def rp(): return os.sep
warm(rp)
print(rp())
os.sep = 'X'
print(rp())
os.sep = '/'
print(rp())
def rj(): return os.path.join('a', 'b')
print(warm(rj))
`)
}

// Property and __getitem__ frames pushed inline: the shapes of function that
// the generic call would run differently (generator, coroutine, defaults,
// *args, keyword-only parameters, super()), values that make the property or
// the container special, and exceptions in the pushed frame.
func TestInlinePropertyAndGetItemVariantsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys, enum, functools, asyncio, gc

def warm(f, n=40):
    r = None
    for _ in range(n):
        r = f()
    return r

def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        print(label, type(e).__name__, e)

class Slotted:
    __slots__ = ('_v',)
    def __init__(self): self._v = 3
    @property
    def v(self): return self._v
s = Slotted()
def rv(): return s.v
print(warm(rv))
del s._v
show('slot unset in property', rv)
s._v = 4
print(rv())

class AsyncProp:
    @property
    async def a(self): return 'awaited'
async def amain():
    return [await AsyncProp().a for _ in range(40)][-1]
print(asyncio.run(amain()))

class GenProp:
    @property
    def g(self):
        yield 1
        yield 2
print(list(warm(lambda: GenProp().g)))

class Cache:
    def __init__(self): self.n = 0
    @functools.cached_property
    def c(self):
        self.n += 1
        return self.n
cc = Cache()
def rc(): return cc.c
warm(rc)
print(rc(), cc.n)

class PSub(property):
    def __get__(self, obj, tp=None):
        return ('psub', super().__get__(obj, tp))
class UsesPSub:
    @PSub
    def p(self): return 'value'
up = UsesPSub()
print(warm(lambda: up.p))

class SI:
    @property
    def p(self): raise StopIteration('si')
def gensi():
    yield SI().p
for _ in range(3):
    try:
        list(gensi())
    except RuntimeError as e:
        print('RuntimeError', e, type(e.__cause__).__name__)

class EI:
    @property
    def p(self): return sys.exc_info()[0].__name__
ei = EI()
for _ in range(3):
    try:
        raise KeyError
    except KeyError:
        print(ei.p)

class DG(dict):
    def __getitem__(self, k):
        return ('dg', dict.__getitem__(self, k))
dg = DG(a=1)
print(warm(lambda: dg['a']))
show('dict subclass miss', lambda: dg['b'])
class DM(dict):
    def __missing__(self, k): return ('missing', k)
dm = DM()
print(warm(lambda: dm[1]))
class LS(list):
    def __getitem__(self, i): return super().__getitem__(i) + 1
ls = LS([1, 2, 3])
print(warm(lambda: ls[0]), ls[-1])
class GI:
    def __getitem__(self, k): return k
gi = GI()
print(warm(lambda: gi[1:2]), warm(lambda: gi[1:2:3]), warm(lambda: gi[1, 2]), warm(lambda: gi[...]))
class GIdef:
    def __getitem__(self, k, d=5): return (k, d)
print(warm(lambda: GIdef()[1]))
class GIstar:
    def __getitem__(self, *a): return a
print(warm(lambda: GIstar()[1]))
class GIkw:
    def __getitem__(self, k, *, z=1): return (k, z)
print(warm(lambda: GIkw()[1]))
class Early:
    def __getitem__(self, k):
        try:
            return self.nothing
        except AttributeError:
            return 'caught'
print(warm(lambda: Early()[0]))
class Nest:
    @property
    def p(self):
        try:
            return self.q
        except AttributeError:
            return 'caught'
    @property
    def q(self): raise AttributeError('inner')
print(warm(lambda: Nest().p))

class E(enum.Enum):
    A = 1
    B = 2
print(warm(lambda: E['A']), E['B'])
class IE(enum.IntEnum):
    X = 1
print(warm(lambda: IE.X), IE.X + 1, E.A.value, E.A.name)
show('enum missing', lambda: E.C)
show('enum item missing', lambda: E['C'])
class CA: pass
show('class missing', lambda: CA.nothing)
CA.v = 1
print(warm(lambda: CA.v))
del CA.v
show('class deleted', lambda: CA.v)

# gc.collect() inside a pushed frame sweeps the caches that are in use.
class P:
    @property
    def x(self):
        gc.collect()
        return 1
    def __getitem__(self, k):
        gc.collect()
        return k
class V: pass
class H:
    v = V()
p = P()
tot = 0
for i in range(100):
    tot += p.x + p[i]
    if i % 7 == 0:
        gc.collect()
    tot += (H.v is H.v) + E.A.value
print(tot)
`)
}

// Unbounded recursion through a pushed property or __getitem__ frame ends in
// RecursionError at the same place, leaves the interpreter usable and the
// recursion counter balanced.
func TestInlinePropertyAndGetItemRecursionSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys, traceback
sys.setrecursionlimit(200)

class R:
    @property
    def x(self):
        return self.x
    def __getitem__(self, k):
        return self[k]
r = R()
def px(): return r.x
def gi(): return r[1]
for _ in range(40):
    for f in (px, gi):
        try:
            f()
        except RecursionError:
            pass
for f in (px, gi):
    try:
        f()
    except RecursionError as e:
        tb = traceback.extract_tb(e.__traceback__)
        print(f.__name__, 'RecursionError', e, len(tb) > 100, tb[0].name, tb[-1].name, tb[-1].lineno)
        print(sorted(set((t.name, t.lineno) for t in tb)))

class S:
    def __init__(self, n): self.n = n
    @property
    def depth(self):
        if self.n == 0:
            return 0
        return S(self.n - 1).depth + 1
for n in (10, 50, 150):
    print(n, S(n).depth)
sys.setrecursionlimit(1000)
print(S(300).depth)
`)
}

// A value kept in a class attribute, and the function of a property or
// __getitem__, must not stay alive through a cache once they are replaced and
// gc.collect() has run.
func TestClassValueCacheLifetimeSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import gc, weakref

class Obj: pass
class H: pass

def setup():
    H.x = Obj()
def watch():
    return weakref.ref(H.x)
setup()
wr = watch()
def rd(): return H.x
for _ in range(50):
    rd()
print('alive before', wr() is not None)
H.x = 1
gc.collect()
print('freed after reassign', wr() is None)

class Meta(type): pass
class H2(metaclass=Meta): pass
def setup2():
    H2.x = Obj()
def watch2():
    return weakref.ref(H2.x)
setup2()
wr2 = watch2()
def rd2(): return H2.x
for _ in range(50):
    rd2()
H2.x = 1
gc.collect()
print('freed after reassign (metaclass)', wr2() is None)

def mkprop():
    def getter(self): return 1
    return getter
class HP: pass
def setupp():
    HP.p = property(mkprop())
def watchp():
    return weakref.ref(HP.__dict__['p'].fget)
setupp()
wrp = watchp()
hp = HP()
def rp(): return hp.p
for _ in range(50):
    rp()
HP.p = 1
gc.collect()
print('property getter freed after reassign', wrp() is None)
`)
}

// A cache is guarded by the version of the type that its plan was made for,
// not by the version the type has once the full protocol has run: the getter
// of a property can modify the class, and the loads after that must see the
// class as it is.
func TestAttrCachePlanVersionSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
class C:
    n = 0
    @property
    def p(self):
        if C.n == 0:
            C.n = 1
            C.p = property(lambda s: 'new')
            C.zz = 1
            C().zz
        return 'old'
c = C()
def r1(): return c.p
print([r1() for _ in range(5)])

class B0:
    n = 0
    @property
    def p(self):
        if B0.n == 0:
            B0.n = 1
            del B0.p
            B0.p = property(lambda s: 'base-new')
            getattr(B1(), 'q', None)
        return 'base-old'
class B1(B0): pass
b1 = B1()
def r2(): return b1.p
print([r2() for _ in range(5)])

class Del:
    n = 0
    @property
    def p(self):
        if Del.n == 0:
            Del.n = 1
            del Del.p
            getattr(Del(), 'nothing', None)
        return 'was'
de = Del()
def r3():
    try:
        return de.p
    except AttributeError:
        return 'AttributeError'
print([r3() for _ in range(5)])

class G:
    def __getitem__(self, k):
        if not hasattr(G, 'done'):
            G.done = 1
            G.__getitem__ = lambda self, k: 'new'
            getattr(G(), '__getitem__')
        return 'old'
g = G()
def r4(): return g[0]
print([r4() for _ in range(5)])
`)
}
