package vm

import "testing"

// TestABCChecks compares isinstance and issubclass with abstract base classes
// with CPython: caches that fill, are invalidated and lose classes, classes of
// a metaclass of their own, changed globals, and what a tracer sees.
func TestABCChecks(t *testing.T) {
	checkSameAsCPython(t, `
import abc, sys, gc, collections.abc as cabc, numbers

class Base(abc.ABC):
    pass
class Child(Base):
    pass
class Other:
    pass
class Late:
    pass
def checks():
    return [isinstance(Child(), Base), isinstance(Other(), Base), isinstance(Late(), Base), isinstance(3, Base), isinstance(Base, Base), isinstance(None, Base),
            issubclass(Child, Base), issubclass(Other, Base), issubclass(Late, Base), issubclass(int, Base), issubclass(Base, Base), issubclass(type, Base)]
for i in range(3):
    print(checks())
Base.register(Late)
for i in range(3):
    print(checks())
class Reg(Other): pass
Base.register(Reg)
print(isinstance(Reg(), Base), isinstance(Other(), Base), checks())
abc._abc._reset_caches(Base) if hasattr(abc, '_abc') else __import__('_abc')._reset_caches(Base)
print(checks())

for i in range(3):
    print([issubclass(c, a) for a in (cabc.Mapping, cabc.Sequence, cabc.Iterable, cabc.Hashable, cabc.Callable, numbers.Number) for c in (dict, list, str, int, type(None), Child)])
    print([isinstance(o, (cabc.Mapping, cabc.Set, numbers.Real)) for o in ({}, [], '', 1, 1.5, set(), None, print, sys, Child)])

# No class, no weak reference, errors.
for i in range(2):
    for bad in 1, None, 'x', [int], list[int]:
        try:
            print(issubclass(bad, Base))
        except TypeError as e:
            print(e)

# __class__ that is another one.
class Fake:
    @property
    def __class__(self):
        print('asked')
        return Child
class FakeAttr:
    def __getattribute__(self, name):
        print('get', name)
        return super().__getattribute__(name)
class Hook:
    def __getattr__(self, name): raise AttributeError(name)
class Inst: pass
f = Inst()
f.__dict__['__class__'] = Child
for i in range(3):
    print(isinstance(Fake(), Base), isinstance(FakeAttr(), Base), isinstance(Hook(), Base), isinstance(f, Base))

# Metaclasses and hooks.
class Meta(abc.ABCMeta):
    def __instancecheck__(cls, o):
        print('meta', type(o).__name__)
        return super().__instancecheck__(o)
class M(metaclass=Meta): pass
class MC(M): pass
class Meta2(abc.ABCMeta):
    def __getattribute__(cls, name):
        if name == '_abc_impl': print('impl')
        return super().__getattribute__(name)
class M2(metaclass=Meta2): pass
class H(abc.ABC):
    @classmethod
    def __subclasshook__(cls, c):
        print('hook', c.__name__)
        return hasattr(c, 'quack') or NotImplemented
class Q: quack = 1
for i in range(2):
    print(isinstance(MC(), M), isinstance(3, M), issubclass(int, M), isinstance(3, M2), isinstance(M2(), M2), isinstance(Q(), H), isinstance(3, H), issubclass(Q, H))
Q2 = type('Q2', (), {})
print(isinstance(Q2(), H)); Q2.quack = 1; print(isinstance(Q2(), H))

# Metaclasses with a hash and an == of their own.
class Eq(abc.ABCMeta):
    def __eq__(cls, other): return cls is other or getattr(other, 'twin', 0) == getattr(cls, 'twin', 1)
    def __hash__(cls): return 7
class E1(metaclass=Eq): twin = 'a'
class E2(metaclass=Eq): twin = 'a'
class E3(metaclass=Eq): twin = 'b'
class E4(metaclass=Eq): pass
Base.register(E1)
for i in range(2):
    print([isinstance(c(), Base) for c in (E1, E2, E3, E4)], [issubclass(c, E4) for c in (E1, E2, E3, E4)])

# Many classes in one cache, some of which go.
many = [type('N%d' % i, (Base,) if i % 3 == 0 else (), {}) for i in range(300)]
for i in range(3):
    print(sum(isinstance(c(), Base) for c in many), sum(issubclass(c, Base) for c in many), len(many))
    del many[::2]
    gc.collect()

# Classes that go.
def temp(i):
    c = type('T%d' % i, (Base,) if i % 2 else (), {})
    return [isinstance(c(), Base) for _ in range(3)]
print([temp(i) for i in range(6)])
gc.collect()
print(checks())

# The functions of ABCMeta and their globals can be replaced.
saved = abc._abc_subclasscheck, abc._abc_instancecheck
abc._abc_subclasscheck = lambda c, s: (print('patched sub', s.__name__), True)[1]
abc._abc_instancecheck = lambda c, o: (print('patched inst', type(o).__name__), 'yes')[1]
print(issubclass(int, Base), isinstance(3, Base), isinstance(Child(), Base))
abc._abc_subclasscheck, abc._abc_instancecheck = saved
print(issubclass(int, Base), isinstance(3, Base))
old = abc.ABCMeta.__instancecheck__
abc.ABCMeta.__instancecheck__ = lambda c, o: print('new') or old(c, o)
print(isinstance(3, Base), isinstance(Child(), Base))
abc.ABCMeta.__instancecheck__ = old
print(isinstance(3, Base), isinstance(Child(), Base))

seen = []
def prof(frame, event, arg):
    if event in ('call', 'return') and frame.f_globals.get('__name__') == 'abc':
        seen.append((frame.f_code.co_name, event, arg))
sys.setprofile(prof)
isinstance(3, Base); issubclass(Child, Base)
sys.setprofile(None)
isinstance(3, Base)
print(seen)
`)
}

// TestImportsInFunctions compares imports that run again and again in a
// function with CPython: relative ones and from imports of packages, with
// submodules, specs and __package__ changed, and lazy names.
func TestImportsInFunctions(t *testing.T) {
	checkSameAsCPython(t, `
import sys, types, warnings, importlib.util
from importlib.machinery import ModuleSpec

class Finder:
    sources = {
        'pk': 'from . import one\nvalue = 1\ndef rel():\n    from . import one, value\n    from .one import x\n    from .sub import deep\n    from .sub.deep import y\n    return one.__name__, value, x, deep.__name__, y\n__all__ = ["one", "two"]',
        'pk.one': 'x = "x"\ndef up():\n    from . import value\n    from .sub.deep import y\n    return value, y',
        'pk.two': 'z = 2',
        'pk.sub': '',
        'pk.sub.deep': 'y = "y"\ndef up():\n    from .. import value, one\n    from ..one import x\n    from . import deep\n    return value, one.__name__, x, deep.__name__',
        'pkgetattr': 'def __getattr__(name):\n    print("getattr", name)\n    if name == "dyn": return 5\n    raise AttributeError(name)',
    }
    def find_spec(self, name, path=None, target=None):
        if name in self.sources:
            print('find', name)
            return ModuleSpec(name, self, is_package=name in ('pk', 'pk.sub', 'pkgetattr'))
    def create_module(self, spec): return None
    def exec_module(self, m): exec(self.sources[m.__name__], m.__dict__)
sys.meta_path.insert(0, Finder())

import pk
def show(f):
    with warnings.catch_warnings(record=True) as w:
        warnings.simplefilter('always')
        try:
            print(f())
        except Exception as e:
            print(type(e).__name__, e)
        print([(x.category.__name__, str(x.message)) for x in w])
def sub():
    from pk import two, one
    return two.z, one.x
def missing():
    from pk import nothing
def dyn():
    from pkgetattr import dyn
    return dyn
def dunder():
    from pk import __name__, __dict__, __path__, __doc__
    return __name__, 'value' in __dict__, list(__path__), __doc__
def star():
    ns = {}
    exec('from pk import *', ns)
    return sorted(k for k in ns if k[0] != '_')
deep = importlib.import_module('pk.sub.deep')
for i in range(3):
    for f in pk.rel, pk.one.up, deep.up, sub, missing, dyn, dunder, star:
        show(f)
del pk.two
show(sub)
del sys.modules['pk.two']  # an import of a module that is there sets no attribute
show(sub)
show(sub)

# Specs and __package__ that do not agree.
g = pk.one.__dict__
for package in 'pk', 'pk.sub', 'p', '', 'pk.', None, 5, 'pk\u0101':
    g['__package__'] = package
    show(pk.one.up)
g['__package__'] = 'pk'
spec = pk.one.__spec__
for name in 'pk.two', 'pk', 'pk.one.more', '', 'one', '.', 5:
    spec.name = name
    show(pk.one.up)
del spec.name
show(pk.one.up)
spec.name = 'pk.one'
spec.submodule_search_locations = []
show(pk.one.up)
spec.submodule_search_locations = None
show(pk.one.up)
class Sub(ModuleSpec):
    @property
    def parent(self):
        print('parent asked')
        return 'pk'
class Sub2(ModuleSpec):
    @property
    def name(self):
        print('name asked')
        return 'pk.one'
    @name.setter
    def name(self, v): pass
class Spec3:
    parent = 'pk'
for s in Sub('pk.one', None), Sub2('pk.one', None), Spec3(), None, types.SimpleNamespace(parent='q'), types.SimpleNamespace():
    g['__spec__'] = s
    show(pk.one.up)
g['__spec__'] = spec
show(pk.one.up)
old = ModuleSpec.parent
ModuleSpec.parent = property(lambda self: print('new parent') or 'pk')
show(pk.one.up)
ModuleSpec.parent = old
show(pk.one.up)

import importlib._bootstrap as b
h = b._handle_fromlist
b._handle_fromlist = lambda m, f, i: print('handle', f) or m
show(sub)
b._handle_fromlist = h
show(sub)
print('end')
`)
}

// TestABCChecksKnown checks that the functions of the frozen abc are found,
// without which the answers are right but not found in the caches by Go.
func TestABCChecksKnown(t *testing.T) {
	ts := newTestThreadState(t)
	importsOf(ts.interp).overrideFrozenModules = 1
	var info frozen_info
	if status := find_frozen(ts, ustr("abc"), &info); status != FROZEN_OKAY {
		t.Fatalf("find_frozen = %d", status)
	}
	if unmarshal_frozen_code(ts, ts.interp, &info).IsNULL() {
		t.Fatal("no code")
	}
	f := importsOf(ts.interp).frozenFuncs
	for name, code := range map[string]*PyCodeObject{
		"ABCMeta.__subclasscheck__": f.abcSubclasscheck,
		"ABCMeta.__instancecheck__": f.abcInstancecheck,
	} {
		if code == nil {
			t.Errorf("%s was not found", name)
		} else if got := code.coQualname.data; got != name {
			t.Errorf("%s is %s", name, got)
		}
	}
	// A program that looks at the code gets another code object, but the
	// functions of the class have the first one.
	if unmarshal_frozen_code(ts, ts.interp, &info).IsNULL() {
		t.Fatal("no code")
	}
	if importsOf(ts.interp).frozenFuncs != f {
		t.Error("the functions are those of the second code object")
	}
}

// TestFrozenCodeObjects: each call gives a new code object of a frozen module,
// which the interpreter does not keep.
func TestFrozenCodeObjects(t *testing.T) {
	checkSameAsCPython(t, `
import _imp
a = _imp.get_frozen_object('zipimport')
b = _imp.get_frozen_object('zipimport')
print(type(a), a is b, a == b)
_imp._fix_co_filename(a, 'elsewhere')
print(a.co_filename, b.co_filename, _imp.get_frozen_object('zipimport').co_filename)
`)
	g := newGILTest(t)
	if _, ok := embeddedMarshaledFrozenCode("zipimport"); !ok {
		t.Skip("the generated code of the frozen modules is out of date")
	}
	if n := len(importsOf(g.ts.interp).frozenCode); n != 0 {
		t.Errorf("the interpreter keeps %d code objects of frozen modules", n)
	}
}
