package vm

import "testing"

// Differential tests of the CPython 3.15 behavior of the type machinery,
// functions, code objects and frames, run against the 3.15 reference
// through checkSameAsCPython315 (internal/vm/programs_test.go).

// TestPy315BoolSlotMessages covers the messages of the type slots of
// 3.15's typeobject.c: __bool__ must return a bool, and the validation
// of the __len__ fallback of bool().
func TestPy315BoolSlotMessages(t *testing.T) {
	checkSameAsCPython315(t, `
def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        print(label, type(e).__name__ + ':', e)

class B1:
    def __bool__(self):
        return 1
class B2:
    def __bool__(self):
        return 'x'
class B3:
    def __bool__(self):
        return None
show('bool-int', lambda: bool(B1()))
show('bool-str', lambda: bool(B2()))
show('bool-none', lambda: bool(B3()))

# bool subclasses fall through to the same check
class B4(B1):
    pass
show('bool-subclass', lambda: bool(B4()))

# the __len__ fallback validates the result as len() does
class L1:
    def __len__(self):
        return '4'
class L2:
    def __len__(self):
        return -1
class L3:
    def __len__(self):
        return 2**70
class L4:
    def __len__(self):
        return 3
class L5:
    def __len__(self):
        return 0
show('len-str', lambda: bool(L1()))
show('len-neg', lambda: bool(L2()))
show('len-huge', lambda: bool(L3()))
print('len-3', bool(L4()))
print('len-0', bool(L5()))

# __bool__ = None in the class body keeps the type error
class BN:
    __bool__ = None
show('bool-is-none', lambda: bool(BN()))
`)
}

// TestPy315SetBasesWidened covers the wider assignment of __bases__ of
// 3.15: plain classes can be re-based onto one another, the layout checks
// compare the type itself with the new base, and lookups see the new
// bases at once.
func TestPy315SetBasesWidened(t *testing.T) {
	checkSameAsCPython315(t, `
def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        print(label, type(e).__name__ + ':', e)

# plain-class to plain-class is allowed in 3.15
class A:
    def hello(self):
        return 'A'
    aval = 'a'
class B:
    def hello(self):
        return 'B'
    bval = 'b'
class C(A):
    pass
c = C()
print('before', c.hello(), c.aval, isinstance(c, A))
C.__bases__ = (B,)
print('after', c.hello(), c.bval, isinstance(c, B), isinstance(c, A))
print('mro', [t.__name__ for t in C.__mro__])
print('bases', [t.__name__ for t in C.__bases__])

# instance attribute access still works after rebasing
c.x = 42
print('instattr', c.x)
d = C()
print('newinst', d.hello())

# rebase back and forth
C.__bases__ = (A,)
print('back', c.hello())
C.__bases__ = (B,)
print('again', c.hello())

# a subclass of the re-based class sees the new MRO at once
class D(C):
    pass
dd = D()
print('subclass', dd.hello(), [t.__name__ for t in D.__mro__])
C.__bases__ = (A,)
print('subclass-after', dd.hello(), isinstance(dd, A))

# method overrides of the class itself still win
class E(B):
    def hello(self):
        return 'E'
e = E()
print('own-override', e.hello())
E.__bases__ = (A,)
print('own-override-after', e.hello())

# rebasing onto object works
class F(B):
    pass
F.__bases__ = (object,)
print('to-object', [t.__name__ for t in F.__mro__])
f = F()
show('no-hello', lambda: f.hello())

# incompatible layouts still fail, with the new base and the old base
# in the message
class WithSlots:
    __slots__ = ('x',)
class Plain:
    pass
show('plain-to-slots', lambda: setattr(Plain, '__bases__', (WithSlots,)))
print('plain-unchanged', Plain.__bases__[0].__name__)

# a slotted class cannot gain a dict base
class Slotted:
    __slots__ = ('x',)
class Dicty:
    pass
show('slots-to-dicty', lambda: setattr(Slotted, '__bases__', (Dicty,)))

# two slotted classes with different slots are incompatible
class SX:
    __slots__ = ('x',)
class SY:
    __slots__ = ('y',)
show('sx-to-sy', lambda: setattr(SX, '__bases__', (SY,)))

# slotted classes with a dict base can be re-based onto plain classes:
# the slots stay in the instance layout
class SA:
    pass
class SA2:
    pass
class SS(SA):
    __slots__ = ('x',)
ss = SS()
ss.x = 7
show('ss-to-sa2', lambda: setattr(SS, '__bases__', (SA2,)))
print('slot-kept', ss.x)

# along its own base chain works too
class SB:
    pass
class ST(SB):
    __slots__ = ('y',)
st = ST()
st.y = 8
show('st-to-object', lambda: setattr(ST, '__bases__', (object,)))
print('slot-kept2', st.y)

# but a plain class cannot gain slots through rebasing
class SU:
    pass
show('su-to-ss', lambda: setattr(SU, '__bases__', (SS,)))

# multiple bases at once, and the best-base conflict of builtin layouts
class M1:
    pass
class M2:
    pass
class M3:
    pass
show('multi', lambda: setattr(M3, '__bases__', (M1, M2)))
print('mro-multi', [t.__name__ for t in M3.__mro__])
show('conflict', lambda: setattr(M3, '__bases__', (int, tuple)))

# builtin layouts still conflict
class Mine:
    pass
show('to-int', lambda: setattr(Mine, '__bases__', (int,)))
show('to-type', lambda: setattr(Mine, '__bases__', (type,)))
class MyInt(int):
    pass
show('myint-to-object', lambda: setattr(MyInt, '__bases__', (object,)))
class MyTuple(tuple):
    pass
show('mytuple-to-object', lambda: setattr(MyTuple, '__bases__', (object,)))

# non-acceptable base types are rejected before the layout checks
class Mine2:
    pass
show('to-bool', lambda: setattr(Mine2, '__bases__', (bool,)))

# cycles are still rejected
class G:
    pass
class H(G):
    pass
show('cycle', lambda: setattr(G, '__bases__', (H,)))
show('self-cycle', lambda: setattr(G, '__bases__', (G,)))

# tuples that are not of types, empty tuples, non-tuples
class I:
    pass
show('nontype-item', lambda: setattr(I, '__bases__', (42,)))
show('empty', lambda: setattr(I, '__bases__', ()))
show('nontuple', lambda: setattr(I, '__bases__', [object]))

# rebasing changes the type attribute lookups at once: a method cache
# filled before the assignment must not survive it
class J1:
    def m(self):
        return 'j1'
class J2:
    def m(self):
        return 'j2'
class J(J1):
    pass
j = J()
for _ in range(100):
    j.m()
print('cache-warm', j.m())
J.__bases__ = (J2,)
print('cache-cold', j.m())
for _ in range(100):
    j.m()
J.__bases__ = (J1,)
print('cache-back', j.m())
`)
}

// TestPy315SetBasesMessages covers the messages of setattr and delattr
// of the special attributes of types.
func TestPy315SetBasesMessages(t *testing.T) {
	checkSameAsCPython315(t, `
def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        print(label, type(e).__name__ + ':', e)

class H:
    pass
show('del-bases-heap', lambda: delattr(H, '__bases__'))
show('del-name-heap', lambda: delattr(H, '__name__'))
show('del-qualname-heap', lambda: delattr(H, '__qualname__'))
show('del-bases-object', lambda: delattr(object, '__bases__'))
show('set-name-int', lambda: setattr(int, '__name__', 'x'))
show('del-name-int', lambda: delattr(int, '__name__'))
show('set-bases-int', lambda: setattr(int, '__bases__', (object,)))

# setting __bases__ to a tuple with a non-type item
show('set-bases-nontype', lambda: setattr(H, '__bases__', (1,)))
`)
}

// TestPy315MroMessages covers the messages of mro() checks of 3.15,
// prefixed with the name of the type.
func TestPy315MroMessages(t *testing.T) {
	checkSameAsCPython315(t, `
def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        print(label, type(e).__name__ + ':', e)

class M(type):
    def mro(cls):
        return [cls, 42, object]
show('nonclass', lambda: M('X', (), {}))

class M2(type):
    def mro(cls):
        return [cls, int, object]
show('layout', lambda: M2('Y', (), {}))

class M3(type):
    def mro(cls):
        return [cls, object]
class Z3(metaclass=M3):
    pass
print('ok', [t.__name__ for t in Z3.__mro__])

# nested class names in the message
class Outer:
    class M4(type):
        def mro(cls):
            return [cls, 42, object]
show('nested', lambda: Outer.M4('W', (), {}))

# custom mro through instance creation as well
class M5(type):
    def mro(cls):
        return [cls, 42, object]
try:
    class Z5(metaclass=M5):
        pass
except TypeError as e:
    print('classbody', type(e).__name__ + ':', e)
`)
}

// TestPy315SlotsVarsize covers __slots__ of subtypes of variable-size
// types: tuple subclasses may have slots in 3.15, other variable-size
// bases may not.
func TestPy315SlotsVarsize(t *testing.T) {
	checkSameAsCPython315(t, `
def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        print(label, type(e).__name__ + ':', e)

def mktuple_slots():
    class T(tuple):
        __slots__ = ('x',)
    t = T((1, 2))
    t.x = 5
    return (t.x, t[0], len(t), t + (3,))
show('tuple-slots', mktuple_slots)

def mktuple_slots2():
    class T(tuple):
        __slots__ = ('x', 'y')
    t = T((1,))
    t.x = 1
    t.y = 2
    del t.x
    try:
        t.x
    except AttributeError as e:
        return (t.y, 'deleted')
show('tuple-slots-del', mktuple_slots2)

def mklist_slots():
    class L(list):
        __slots__ = ('x',)
    l = L([1, 2])
    l.x = 5
    return (l.x, len(l))
show('list-slots', mklist_slots)

def mkstr_slots():
    class S(str):
        __slots__ = ('x',)
    s = S('abc')
    s.x = 9
    return s.x
show('str-slots', mkstr_slots)

def mkbytes_slots():
    class B(bytes):
        __slots__ = ('y',)
show('bytes-slots', mkbytes_slots)

def mkint_slots():
    class I(int):
        __slots__ = ('x',)
show('int-slots', mkint_slots)

def mktuple_weakref():
    class T(tuple):
        __slots__ = ('__weakref__',)
    import weakref
    t = T((1,))
    r = weakref.ref(t)
    return r() is t
show('tuple-weakref-slot', mktuple_weakref)

def mkint_weakref():
    class I(int):
        __slots__ = ('__weakref__',)
    import weakref
    i = I(5)
    r = weakref.ref(i)
    return r() is i
show('int-weakref-slot', mkint_weakref)

def mkbytes_weakref():
    class B(bytes):
        __slots__ = ('__weakref__',)
show('bytes-weakref-slot', mkbytes_weakref)

# tuple subclass with both weakref and a slot
def mktuple_both():
    class T(tuple):
        __slots__ = ('x', '__weakref__')
    import weakref
    t = T((1,))
    t.x = 3
    return (t.x, weakref.ref(t)() is t)
show('tuple-both', mktuple_both)

# no dict appears for slotted tuple subclasses
def mktuple_nodict():
    class T(tuple):
        __slots__ = ('x',)
    t = T((1,))
    try:
        t.__dict__
        return 'has-dict'
    except AttributeError:
        return 'no-dict'
show('tuple-nodict', mktuple_nodict)

# a plain tuple subclass still gets a dict but no weakref
def mktuple_plain():
    class T(tuple):
        pass
    t = T((1,))
    r = 'dict' if t.__dict__ == {} else 'no'
    import weakref
    try:
        weakref.ref(t)
        w = 'weakref'
    except TypeError:
        w = 'no-weakref'
    return (r, w)
show('tuple-plain', mktuple_plain)

# slots survive inheritance to a further subclass
def mktuple_sub():
    class T(tuple):
        __slots__ = ('x',)
    class U(T):
        __slots__ = ('y',)
    u = U((1,))
    u.x = 1
    u.y = 2
    return (u.x, u.y)
show('tuple-sub-slots', mktuple_sub)

# the member descriptors are members of the right class
class TT(tuple):
    __slots__ = ('x',)
print('member', type(TT.__dict__['x']).__name__, TT.__dict__['x'].__objclass__.__name__)
`)
}

// TestPy315SharedDictDescriptors covers the shared __dict__ and
// __weakref__ descriptors of 3.15: one per interpreter, created for
// object, in the dict of every class that uses them.
func TestPy315SharedDictDescriptors(t *testing.T) {
	checkSameAsCPython315(t, `
class C1:
    pass
class C2:
    pass
print('dict-shared', C1.__dict__['__dict__'] is C2.__dict__['__dict__'])
print('weakref-shared', C1.__dict__['__weakref__'] is C2.__dict__['__weakref__'])
print('dict-objclass', C1.__dict__['__dict__'].__objclass__.__name__)
print('weakref-objclass', C1.__dict__['__weakref__'].__objclass__.__name__)
print('dict-repr', repr(C1.__dict__['__dict__']))
print('weakref-repr', repr(C1.__dict__['__weakref__']))
print('obj-init-repr', repr(object.__init__))
print('obj-str-repr', repr(object.__str__))
import re
print('obj-new-repr', re.sub(r'0x[0-9a-f]+', '0xADDR', repr(object.__new__)))
print('int-add-repr', repr(int.__add__))
print('type-mro-repr', repr(type.mro)[:40])

# the shared descriptors are in the class dict, not inherited
class B:
    pass
class D(B):
    pass
print('own-dict-descr', '__dict__' in B.__dict__, '__dict__' in D.__dict__)
print('shared-across-inheritance', B.__dict__['__dict__'] is D.__dict__['__dict__'])

# slotted classes with no dict have no __dict__ descriptor but share
# __weakref__
class S:
    __slots__ = ('x',)
print('slotted-dict-descr', '__dict__' in S.__dict__)
class SW:
    __slots__ = ('__weakref__',)
print('slotted-weakref-shared', SW.__dict__['__weakref__'] is C1.__dict__['__weakref__'])

# instances still use the descriptors as before
c = C1()
c.a = 1
print('inst-dict', c.__dict__)
c.__dict__ = {'b': 2}
print('inst-dict-set', c.__dict__, c.b)
import weakref
print('inst-weakref', weakref.ref(c)() is c, type(c.__weakref__).__name__)
`)
}

// TestPy315TypeAnnotateMessages covers the message of a non-dict
// __annotate__ result of a type.
func TestPy315TypeAnnotateMessages(t *testing.T) {
	checkSameAsCPython315(t, `
def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        print(label, type(e).__name__ + ':', e)

def typeann():
    class A:
        x: int
    A.__annotate__ = lambda fmt: [1]
    return A.__annotations__
show('annotate-nondict', typeann)

def typeann2():
    class A:
        x: int
    A.__annotate__ = lambda fmt: {'x': str}
    return A.__annotations__
show('annotate-dict', typeann2)

# a non-dict-returning annotate on a class without annotations
class B:
    pass
B.__annotate__ = lambda fmt: 42
show('annotate-int', lambda: B.__annotations__)
`)
}

// TestPy315LazyImportType covers the type object of types.LazyImportType,
// which _types exports since 3.15. orochi runs lazy imports eagerly, so no
// lazy_import instance can exist; what is left to observe is the type
// itself: its name, doc, methods, and its refusals.
func TestPy315LazyImportType(t *testing.T) {
	checkSameAsCPython315(t, `
import types
T = types.LazyImportType
print(repr(T), T.__module__, T.__qualname__, T.__name__)
print(repr(T.__doc__))
print(T.resolve, repr(T.resolve.__doc__))
print(sorted(n for n in dir(T) if not n.startswith('__')))
for expr in ['T()', 'T(1)', 'T.resolve(42)', 'T.resolve(None)']:
    try:
        eval(expr)
        print(expr, 'ok')
    except Exception as e:
        print(expr, type(e).__name__ + ':', str(e))
try:
    class S(T):
        pass
    print('subclass ok')
except Exception as e:
    print('subclass', type(e).__name__ + ':', str(e))
try:
    T.x = 1
except Exception as e:
    print('setattr', type(e).__name__ + ':', str(e))
print(T.__bases__, T.__mro__)
import _types
print(types.LazyImportType is _types.LazyImportType)
print('keys', sorted(T.__dict__.keys()))
print('kind', type(T.__dict__['__repr__']).__name__, type(T.__dict__['__getattribute__']).__name__, type(T.__dict__['resolve']).__name__)
`)
}

// TestPy315BufferSlotMessage covers slot_bf_getbuffer's validation of a
// Python-defined __buffer__: 3.15 rewords the non-memoryview error.
func TestPy315BufferSlotMessage(t *testing.T) {
	checkSameAsCPython315(t, `
class B:
    def __buffer__(self, flags):
        return 42
try:
    memoryview(B())
except TypeError as e:
    print('non-mv:', e)
class C:
    def __buffer__(self, flags):
        return memoryview(b'xy')
print('ok', bytes(memoryview(C())))
class D:
    def __buffer__(self, flags):
        return b'bytes-instead'
try:
    memoryview(D())
except TypeError as e:
    print('bytes:', e)
`)
}

// TestPy315SetBasesReentrance covers the reentrancy rules of the 3.15
// type_set_bases: assigning __bases__ of a class whose metaclass mro()
// reenters the assignment is rejected differently than in 3.14.
func TestPy315SetBasesReentrance(t *testing.T) {
	checkSameAsCPython315(t, `
class A: pass
class B: pass
class EvilMeta(type):
    def mro(cls):
        try:
            cls.__bases__ = cls.__bases__
        except Exception as e:
            print('reentrant err', type(e).__name__)
        return type.mro(cls)
class C(A, metaclass=EvilMeta):
    pass
print('C mro ok', [t.__name__ for t in C.__mro__])
try:
    C.__bases__ = (B,)
    print('rebase ok', [t.__name__ for t in C.__mro__])
except Exception as e:
    print('rebase:', type(e).__name__ + ':', e)
print('final', [t.__name__ for t in C.__mro__], C.__bases__[0].__name__)
`)
}
