package vm

// Tests of abcmodule.go: Python programs that use the _abc module through
// the ABCMeta of Lib/abc.py run with orochi and with CPython 3.15, whose
// outputs must be the same (checkFunctoolsProgram, in
// functoolsmodule_test.go).

import "testing"

// abcPrelude follows functoolsPrelude: Lib/abc.py's abstractmethod, its
// ABCMeta (the class that uses _abc) and ABC, copied as they are, and
// dump(cls), which prints what _get_dump returns: the names of the classes
// in the registry and the caches, and the cache version and the cache
// token relative to the token at the start (CPython's start-up registers
// classes before the program runs).
const abcPrelude = `
import _abc
from _abc import (get_cache_token, _abc_init, _abc_register,
                  _abc_instancecheck, _abc_subclasscheck, _get_dump,
                  _reset_registry, _reset_caches)

def abstractmethod(funcobj):
    """A decorator indicating abstract methods.

    Requires that the metaclass is ABCMeta or derived from it.  A
    class that has a metaclass derived from ABCMeta cannot be
    instantiated unless all of its abstract methods are overridden.
    The abstract methods can be called using any of the normal
    'super' call mechanisms.  abstractmethod() may be used to declare
    abstract methods for properties and descriptors.

    Usage:

        class C(metaclass=ABCMeta):
            @abstractmethod
            def my_abstract_method(self, arg1, arg2, argN):
                ...
    """
    funcobj.__isabstractmethod__ = True
    return funcobj

class ABCMeta(type):
    """Metaclass for defining Abstract Base Classes (ABCs).

    Use this metaclass to create an ABC.  An ABC can be subclassed
    directly, and then acts as a mix-in class.  You can also register
    unrelated concrete classes (even built-in classes) and unrelated
    ABCs as 'virtual subclasses' -- these and their descendants will
    be considered subclasses of the registering ABC by the built-in
    issubclass() function, but the registering ABC won't show up in
    their MRO (Method Resolution Order) nor will method
    implementations defined by the registering ABC be callable (not
    even via super()).
    """
    def __new__(mcls, name, bases, namespace, /, **kwargs):
        cls = super().__new__(mcls, name, bases, namespace, **kwargs)
        _abc_init(cls)
        return cls

    def register(cls, subclass):
        """Register a virtual subclass of an ABC.

        Returns the subclass, to allow usage as a class decorator.
        """
        return _abc_register(cls, subclass)

    def __instancecheck__(cls, instance):
        """Override for isinstance(instance, cls)."""
        return _abc_instancecheck(cls, instance)

    def __subclasscheck__(cls, subclass):
        """Override for issubclass(subclass, cls)."""
        return _abc_subclasscheck(cls, subclass)

    def _dump_registry(cls, file=None):
        """Debug helper to print the ABC registry."""
        print(f"Class: {cls.__module__}.{cls.__qualname__}", file=file)
        print(f"Inv. counter: {get_cache_token()}", file=file)
        (_abc_registry, _abc_cache, _abc_negative_cache,
         _abc_negative_cache_version) = _get_dump(cls)
        print(f"_abc_registry: {_abc_registry!r}", file=file)
        print(f"_abc_cache: {_abc_cache!r}", file=file)
        print(f"_abc_negative_cache: {_abc_negative_cache!r}", file=file)
        print(f"_abc_negative_cache_version: {_abc_negative_cache_version!r}",
              file=file)

    def _abc_registry_clear(cls):
        """Clear the registry (for debugging or testing)."""
        _reset_registry(cls)

    def _abc_caches_clear(cls):
        """Clear the caches (for debugging or testing)."""
        _reset_caches(cls)

class ABC(metaclass=ABCMeta):
    """Helper class that provides a standard way to create an ABC using
    inheritance.
    """
    __slots__ = ()

T0 = get_cache_token()

def names(refs):
    out = []
    for r in refs:
        c = r()
        out.append('<dead>' if c is None else c.__name__)
    return sorted(out)

def dump(cls):
    registry, cache, negative, version = _get_dump(cls)
    print(cls.__name__, 'registry', names(registry), 'cache', names(cache),
          'negative', names(negative), 'version', version - T0,
          'token', get_cache_token() - T0)

def flags(cls):
    # Py_TPFLAGS_SEQUENCE (1) and Py_TPFLAGS_MAPPING (2).
    return (cls.__flags__ >> 5) & 3
`

// TestAbcModule compares the module, its functions and the _abc_data type.
func TestAbcModule(t *testing.T) {
	checkFunctoolsProgram(t, functoolsPrelude+abcPrelude+`
print(_abc.__name__, repr(_abc.__doc__))
print(dir(_abc))
describe(_abc, [n for n in dir(_abc) if not n.startswith('__')])
data = type(ABC._abc_impl)
print(data, data.__name__, data.__qualname__, data.__module__, data.__mro__, repr(data.__doc__))
print(data.__basicsize__, data.__itemsize__, data.__weakrefoffset__, data.__dictoffset__)
# orochi: _abc_data is a static type (see abcmodule.go), whose dict lacks
# the __module__ of CPython's heap types, and which is immutable where
# CPython's is not, so that setting its attributes is not compared.
print(sorted(k for k in data.__dict__ if k not in ('__doc__', '__module__')))
print(type(data()).__name__, type(data(1, k=2)).__name__)
show('subclass _abc_data', lambda: type('X', (data,), {}))
show('ABC._abc_impl.x = 1', lambda: setattr(ABC._abc_impl, 'x', 1))
print(type(ABC.__dict__['_abc_impl']).__name__, ABC.__abstractmethods__, ABC.__slots__)
show('get_cache_token(1)', lambda: get_cache_token(1))
show('_abc_init()', lambda: _abc_init())
show('_abc_init(1)', lambda: _abc_init(1))
show('_abc_register(ABC)', lambda: _abc_register(ABC))
show('_abc_instancecheck(ABC)', lambda: _abc_instancecheck(ABC))
show('_abc_subclasscheck(ABC, 1, 2)', lambda: _abc_subclasscheck(ABC, 1, 2))
show('_get_dump()', lambda: _get_dump())
show('_get_dump(1)', lambda: _get_dump(1))
show('_reset_caches(int)', lambda: _reset_caches(int))
show('_reset_registry(int)', lambda: _reset_registry(int))
show('_abc_register(int, str)', lambda: _abc_register(int, str))
show('_abc_subclasscheck(int, str)', lambda: _abc_subclasscheck(int, str))
show('_abc_instancecheck(int, 1)', lambda: _abc_instancecheck(int, 1))
class Wrong(ABC):
    pass
Wrong._abc_impl = 1
for name, f in (('isinstance', lambda: isinstance(1, Wrong)), ('issubclass', lambda: issubclass(int, Wrong)),
                ('register', lambda: Wrong.register(int)), ('_get_dump', lambda: _get_dump(Wrong)),
                ('_reset_caches', lambda: _reset_caches(Wrong)), ('_reset_registry', lambda: _reset_registry(Wrong))):
    show('wrong _abc_impl ' + name, f)
`)
}

// TestAbcAbstractMethods compares the abstract methods that _abc_init
// computes and the __abc_tpflags__ that it turns into type flags.
func TestAbcAbstractMethods(t *testing.T) {
	checkFunctoolsProgram(t, functoolsPrelude+abcPrelude+`
class A(ABC):
    @abstractmethod
    def f(self):
        pass
    @abstractmethod
    def g(self):
        pass
    def h(self):
        return 'h'
    x = property(abstractmethod(lambda self: 1))
print(sorted(A.__abstractmethods__), type(A.__abstractmethods__).__name__)
show('A()', lambda: A())
class B(A):
    def f(self):
        return 'f'
print(sorted(B.__abstractmethods__))
show('B()', lambda: B())
class C(B):
    g = 1
    x = 2
print(sorted(C.__abstractmethods__), C().f(), C().h(), C().g)
class D2(C):
    @abstractmethod
    def h(self):
        pass
print(sorted(D2.__abstractmethods__))
show('D2()', lambda: D2())
class E(A):
    f = None
    g = abstractmethod(lambda self: 0)
print(sorted(E.__abstractmethods__))
class NotAbstract:
    __isabstractmethod__ = False
class F(ABC):
    a = NotAbstract()
    b = 0
print(sorted(F.__abstractmethods__), F() is not None)
class Mixin:
    def f(self):
        return 'mixin'
class G(Mixin, A):
    pass
print(sorted(G.__abstractmethods__))

# A base whose __abstractmethods__ is not what _abc_init expects.
class Weird:
    __abstractmethods__ = 1
show('not iterable', lambda: ABCMeta('X', (Weird, ABC), {}))
class Weird2:
    __abstractmethods__ = (1,)
show('not a name', lambda: ABCMeta('X', (Weird2, ABC), {}))
class Weird3:
    __abstractmethods__ = ('missing', 'f')
    def f(self):
        pass
f3 = ABCMeta('X', (Weird3, ABC), {})
print(sorted(f3.__abstractmethods__))
class BadAbstract:
    @property
    def __isabstractmethod__(self):
        raise ValueError('isabstractmethod')
show('raising __isabstractmethod__', lambda: ABCMeta('X', (ABC,), {'m': BadAbstract()}))

# __abc_tpflags__.
class Seq(ABC):
    __abc_tpflags__ = 1 << 5
class Map(ABC):
    __abc_tpflags__ = 1 << 6
class Other(ABC):
    __abc_tpflags__ = 1 << 7
class NotInt(ABC):
    __abc_tpflags__ = '32'
class Sub(Seq):
    pass
for cls in (ABC, Seq, Map, Other, NotInt, Sub):
    print(cls.__name__, flags(cls), '__abc_tpflags__' in cls.__dict__)
show('both', lambda: ABCMeta('Both', (ABC,), {'__abc_tpflags__': 3 << 5}))
show('big', lambda: ABCMeta('Big', (ABC,), {'__abc_tpflags__': 2 ** 100}))
class IntSub(int):
    pass
show('int subclass', lambda: flags(ABCMeta('IS', (ABC,), {'__abc_tpflags__': IntSub(32)})))
show('negative', lambda: flags(ABCMeta('Neg', (ABC,), {'__abc_tpflags__': -1 ^ (1 << 6)})))
`)
}

// TestAbcRegisterAndChecks compares register, isinstance and issubclass
// with the registry, the positive and negative caches and their
// invalidation, __subclasshook__, subclasses of subclasses, the reset
// functions and the flags that register passes on.
func TestAbcRegisterAndChecks(t *testing.T) {
	checkFunctoolsProgram(t, functoolsPrelude+abcPrelude+`
class R(ABC):
    pass
class Plain:
    pass
class PlainSub(Plain):
    pass
dump(R)
print(R.register(Plain) is Plain)
dump(R)
print(issubclass(Plain, R), issubclass(PlainSub, R), isinstance(Plain(), R), isinstance(PlainSub(), R))
dump(R)
print(issubclass(int, R), isinstance('s', R), issubclass(R, R), issubclass(object, R))
dump(R)
print(R.register(Plain) is Plain, R.register(PlainSub) is PlainSub, R.register(R) is R)
dump(R)
show('register(1)', lambda: R.register(1))
show('register(None)', lambda: R.register(None))
class RSub(R):
    pass
show('register cycle', lambda: RSub.register(R))
show('issubclass(1, R)', lambda: issubclass(1, R))
show('isinstance(1, R)', lambda: isinstance(1, R))
dump(R)

# _dump_registry, without its counters (CPython's start-up registers
# classes before the program runs).
class DR(ABC):
    pass
DR.register(Plain)
print(issubclass(Plain, DR), issubclass(PlainSub, DR), issubclass(int, DR))
class Collect:
    def __init__(self):
        self.parts = []
    def write(self, s):
        self.parts.append(s)
out = Collect()
DR._dump_registry(out)
for line in ''.join(out.parts).splitlines():
    if not line.startswith(('Inv. counter', '_abc_negative_cache_version')):
        print(mask(line))

# The negative cache and its version.
class N(ABC):
    pass
print(isinstance(1, N), issubclass(int, N), issubclass(str, N))
dump(N)
N.register(int)
dump(N)
print(isinstance(1, N), issubclass(int, N), issubclass(bool, N), issubclass(str, N))
dump(N)
N._abc_caches_clear()
dump(N)
N._abc_registry_clear()
dump(N)
print(isinstance(1, N), issubclass(bool, N))
dump(N)
N.register(int)
N.register(float)
dump(N)
print(issubclass(float, N), issubclass(bool, N))
dump(N)

# __class__ that differs from the type.
class Liar:
    __class__ = property(lambda self: int)
class Liar2:
    __class__ = property(lambda self: 1)
class Liar3:
    @property
    def __class__(self):
        raise ValueError('class')
for obj in (Liar(), Liar2(), Liar3()):
    show('isinstance(%s, N)' % type(obj).__name__, lambda: isinstance(obj, N))
dump(N)

# __subclasshook__.
class H(ABC):
    @classmethod
    def __subclasshook__(cls, C):
        if C is int:
            return True
        if C is str:
            return False
        if C is float:
            return 'bad'
        if C is complex:
            raise ValueError('hook')
        return NotImplemented
print(issubclass(int, H), issubclass(str, H), issubclass(list, H), isinstance(1, H), isinstance('s', H))
show('bad hook', lambda: issubclass(float, H))
show('raising hook', lambda: issubclass(complex, H))
dump(H)
H.register(str)
print(issubclass(str, H))
dump(H)
class H2(H):
    pass
print(issubclass(int, H2), issubclass(str, H2), issubclass(H2, H))
dump(H2)

# The subclasses of a class, and theirs.
class Root(ABC):
    pass
class Child(Root):
    pass
class GrandChild(Child):
    pass
GrandChild.register(dict)
Child.register(list)
print(issubclass(dict, Root), issubclass(list, Root), issubclass(set, Root), issubclass(dict, Child))
dump(Root)
dump(Child)
dump(GrandChild)
class BadSubclasses(ABC):
    __subclasses__ = classmethod(lambda cls: ())
class BadSubclasses2(ABC):
    __subclasses__ = 1
class BadSubclasses3(ABC):
    @classmethod
    def __subclasses__(cls):
        raise ValueError('subclasses')
for cls in (BadSubclasses, BadSubclasses2, BadSubclasses3):
    show('issubclass(int, %s)' % cls.__name__, lambda: issubclass(int, cls))

# A class that dies leaves the registry and the caches: the callbacks of
# the weak references in them (_destroy) discard them.
import _weakref, gc
class Keep:
    pass
class WR(ABC):
    pass
WR.register(Keep)
def make():
    class Temp:
        pass
    class TempSub(Temp):
        pass
    class Other:
        pass
    WR.register(Temp)
    print(issubclass(Temp, WR), issubclass(TempSub, WR), issubclass(Other, WR), isinstance(Temp(), WR))
    dump(WR)
    return _weakref.ref(Temp), _weakref.ref(TempSub), _weakref.ref(Other)
refs = make()
gc.collect()
print([r() for r in refs])
dump(WR)
print(issubclass(Keep, WR), isinstance(Keep(), WR))
dump(WR)

print(issubclass(R, ABC), issubclass(ABC, R), isinstance(R, ABCMeta))

# The tokens: each register of a new class adds one.
t = get_cache_token()
class Tk(ABC):
    pass
Tk.register(bytes)
Tk.register(bytes)
Tk.register(Tk)
print(get_cache_token() - t)

# register passes Py_TPFLAGS_SEQUENCE or Py_TPFLAGS_MAPPING on to the
# class and its subclasses, which do not have one already.
class Seq(ABC):
    __abc_tpflags__ = 1 << 5
class Map(ABC):
    __abc_tpflags__ = 1 << 6
class L:
    pass
class LSub(L):
    pass
class LSubSub(LSub):
    pass
class K:
    pass
class KSub(K):
    pass
Map.register(KSub)
print(flags(L), flags(LSub), flags(LSubSub), flags(K), flags(KSub))
Seq.register(L)
print(flags(L), flags(LSub), flags(LSubSub))
Map.register(L)
Seq.register(K)
print(flags(L), flags(LSub), flags(K), flags(KSub))
class LSub2(L):
    pass
print(flags(LSub2), flags(Seq), flags(Map))
class Plain2:
    pass
R.register(Plain2)
print(flags(Plain2))
Seq.register(int)
print(flags(int), issubclass(int, Seq), issubclass(bool, Seq))
`)
}
