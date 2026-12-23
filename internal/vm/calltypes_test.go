package vm

import "testing"

// TestCallTypesDirect calls the classes and the __new__ methods that take their
// arguments without a tuple from one place each, so that the call is cached and
// then meets another callable, other argument counts and errors.
func TestCallTypesDirect(t *testing.T) {
	checkSameAsCPython(t, `
import weakref, gc
from collections import namedtuple, deque

def show(f, *a):
    try:
        r = f(*a)
    except Exception as e:
        return type(e).__name__, str(e)
    return type(r).__name__

def one(f, x):
    try:
        return f(x)
    except Exception as e:
        return type(e).__name__, str(e)

def two(f, x, y):
    try:
        return f(x, y)
    except Exception as e:
        return type(e).__name__, str(e)

def none(f):
    try:
        return f()
    except Exception as e:
        return type(e).__name__, str(e)

class A: pass
class Meta(type):
    def __call__(cls, *a): return "meta", cls.__name__, len(a)
class M(metaclass=Meta): pass
class L(list): pass
class T(tuple):
    __slots__ = ()
class TD(tuple): pass
class Z(zip): pass
class R(weakref.ref): pass
class RS(weakref.ref):
    __slots__ = ("k",)
class New:
    def __new__(cls, *a):
        self = object.__new__(cls)
        self.a = a
        return self
class BadNew:
    def __new__(cls, *a): return object.__new__(cls, *a)
class IntArg:
    def __new__(cls, *a): return object.__new__(3)

a = A()
types = [list, set, dict, int, float, bool, range, frozenset, tuple, str, type, bytes, bytearray,
         enumerate, reversed, zip, map, filter, deque, complex, slice, property, staticmethod,
         A, M, L, T, TD, Z, New, BadNew, IntArg, ValueError, KeyError, object, super]
norm = lambda r: (type(r).__name__, r if type(r) in (int, float, bool, str, tuple, bytes, list, dict) and "0x" not in repr(r) else None)
for _ in range(3):
    for f in types:
        print(f.__name__, norm(none(f)), end=" ")
        for x in (3, "ab", [1, 2], (4, 5), None, a, 2.5):
            print(norm(one(f, x)), end=" ")
            print(norm(two(f, x, 1)), end=" ")
            print(norm(two(f, x, [7])), end=" ")
        print()

# weakref.ref
ref = weakref.ref
for r in (ref, R, RS):
    x = A()
    for _ in range(4):
        print(show(r), show(r, x), show(r, x, None), show(r, x, print), show(r, x, None, 1), show(r, 3), show(r, [], None))
    print(r(x) is r(x), r(x)() is x, r(x, None) is r(x), r(x, print) is r(x))
    try:
        r(x, callback=None)
    except TypeError as e:
        print(e)
    log = []
    keep = r(x, log.append)
    del x
    gc.collect()
    print(keep() is None, len(log) <= 1)

# zip
print(list(zip()), list(zip([1, 2], "ab", (3, 4, 5))), list(zip(strict=True)))
for bad in ((1,), ([], 2), ([], [], 3.5)):
    print(show(zip, *bad))
try:
    list(zip([1], [1, 2], strict=True))
except ValueError as e:
    print(e)
try:
    zip([1], foo=1)
except TypeError as e:
    print(e)
class It:
    def __iter__(self): raise KeyError("it")
print(show(zip, [1], It()))
class NoIter:
    def __iter__(self): return 3
print(show(zip, NoIter()))

# __new__ of built-in types
news = [object.__new__, tuple.__new__, list.__new__, int.__new__, dict.__new__, float.__new__, str.__new__, type.__new__, zip.__new__, weakref.ref.__new__]
def new1(n, c):
    try: return n(c)
    except Exception as e: return type(e).__name__, str(e)
def new2(n, c, x):
    try: return n(c, x)
    except Exception as e: return type(e).__name__, str(e)
def new3(n, c, x, y):
    try: return n(c, x, y)
    except Exception as e: return type(e).__name__, str(e)
for _ in range(3):
    for n in news:
        for c in (object, A, L, T, TD, tuple, list, int, bool, float, str, dict, 3, None, Z, R):
            row = [new1(n, c), new2(n, c, "12"), new2(n, c, (1, 2)), new2(n, c, 5), new3(n, c, a, None)]
            print([(type(r).__name__, r if type(r) in (int, tuple, float) and "0x" not in repr(r) else len(r) if isinstance(r, tuple) else None) for r in row])

def keep(n, c, x):
    y = [x, n]
    e = n(c, y, x)
    x = y = n = None
    return e
for _ in range(3):
    e = keep(ValueError.__new__, ValueError, 5)
    print(e.args[0][0], e.args[1])
import abc
class Ab(abc.ABC):
    @abc.abstractmethod
    def f(self): pass
print(new1(object.__new__, Ab), one(Ab, 1), none(Ab))
`)
}

// TestSlotWrapperCalls calls the slots of built-in types through their wrappers
// and method wrappers, as classes of Python code do.
func TestSlotWrapperCalls(t *testing.T) {
	checkSameAsCPython(t, `
import sys
class D(dict):
    def __setitem__(self, k, v): super().__setitem__(k, (v,))
    def __getitem__(self, k): return dict.__getitem__(self, k)
    def __contains__(self, k): return super().__contains__(k)
    def __eq__(self, o): return super().__eq__(o)
    def __len__(self): return dict.__len__(self) + 100
    def __delitem__(self, k): super().__delitem__(k)
    def __init__(self, *a, **k): super().__init__(*a, **k)
class F:
    def __setattr__(self, n, v): object.__setattr__(self, n, [v])
    def __getattribute__(self, n): return super().__getattribute__(n)
    def __delattr__(self, n): object.__delattr__(self, n)
    def __hash__(self): return super().__hash__() and 1
    def __repr__(self): return super().__repr__()[:12]
for i in range(4):
    d = D({1: 2}, a=3)
    d["x"] = i
    del d[1]
    f = F()
    f.a = i
    print(d["x"], "x" in d, d == {"a": 3, "x": (i,)}, len(d), f.a, hash(f), repr(f))
    del f.a
    for g in (lambda: f.a, lambda: d[[]], lambda: d["q"]):
        try: g()
        except Exception as e: print(type(e).__name__, e)

def call_me(*a): return len(a)
for g in (property(call_me), staticmethod(4), classmethod(call_me), call_me, int.real, int.to_bytes, F.__dict__["__dict__"]):
    for a in ((3,), (3, int), (None, int), (None, None), (3, None), (None,), (), (3, int, 1), (F, type), ("s", str)):
        for i in range(3):
            try: r = g.__get__(*a)
            except Exception as e: r = type(e).__name__, str(e)
        print(a, type(r).__name__, r if type(r) in (int, tuple, str) else "", [getattr(r, "__self__", "")] == [*a[:1]])
objs = [3, "s", (1, 2), [1], {1: 2}, 2.5, None, F(), D(), int, b"b", {1}, 2 ** 80, property(call_me), staticmethod(3), int.real, dict.get, call_me]
wrappers = [object.__eq__, object.__setattr__, object.__getattribute__, object.__repr__, object.__hash__, object.__init__, object.__str__,
    dict.__setitem__, dict.__getitem__, dict.__contains__, dict.__eq__, dict.__len__, dict.__delitem__, dict.__or__, dict.__iter__,
    list.__setitem__, list.__getitem__, list.__add__, list.__mul__, list.__contains__, list.__init__, list.__iadd__, list.__lt__,
    int.__add__, int.__radd__, int.__neg__, float.__pow__, int.__bool__, int.__eq__, int.__float__, str.__add__, str.__contains__, str.__mod__,
    tuple.__getitem__, tuple.__contains__, tuple.__add__, set.__or__, set.__contains__, type.__setattr__, type.__getattribute__, type.__repr__, float.__mul__,
    property.__get__, staticmethod.__get__, type(int.real).__get__, type(dict.get).__get__, type(call_me).__get__]
def call(f, *a):
    try: r = f(*a)
    except Exception as e: r = type(e).__name__, str(e)
    s = repr(r)
    return type(r).__name__ if "0x" in s or "hash" in getattr(f, "__name__", "") else s
def direct(f, n, a, b, c):
    try:
        if n == 0: r = f()
        elif n == 1: r = f(a)
        elif n == 2: r = f(a, b)
        else: r = f(a, b, c)
    except Exception as e: r = type(e).__name__, str(e)
    s = repr(r)
    return type(r).__name__ if "0x" in s or "hash" in getattr(f, "__name__", "") else s
for w in wrappers:
    for o in objs:
        if o is int and w is type.__setattr__: continue
        for args in ((), (0,), ("x",), ([],), (o,), (0, 5), ("x", 5), (S := type("S", (str,), {}), 1), (0, 1, 2)):
            print(w.__name__, call(w, o, *args), end=" ")
            x = (o,) + args + (None,) * 3
            print(direct(w, min(1 + len(args), 3), *x[:3]), end=" ")
            try: m = w.__get__(o)
            except TypeError as e: print(e); continue
            print(call(m, *args), direct(m, len(args), *(args + (None,) * 3)[:3]))
    print(call(w), direct(w, 0, 1, 2, 3))
    try: w(3, k=1)
    except TypeError as e: print(e)
    try: w({}, k=1)
    except TypeError as e: print(e)

class Deep(dict):
    def __getitem__(self, k): return super().__getitem__(k)
    def __missing__(self, k): return self[k]
try: Deep()["a"]
except RecursionError as e: print("RecursionError")
`)
}

// TestBareClass checks classes that add nothing to the instances of their
// built-in base, and those that derive from them.
func TestBareClass(t *testing.T) {
	checkSameAsCPython(t, `
import gc, copy, pickle, sys, weakref, types
from collections import namedtuple
import __main__

def err(f, *a):
    try:
        return f(*a)
    except Exception as e:
        return type(e).__name__, str(e)

for n in range(0, 20):
    N = namedtuple("N", ["f%d" % i for i in range(n)])
    __main__.N = N
    N.__module__ = "__main__"
    v = N(*range(n))
    print(v, len(v), hash(v) == hash(tuple(range(n))), v == tuple(range(n)), list(v), v[1:3], v + (1,), v * 2)
    print(copy.copy(v) == v, copy.deepcopy(v) == v, type(copy.deepcopy(v)) is N, pickle.loads(pickle.dumps(v)) == v)
    print(err(setattr, v, "x", 1), err(weakref.ref, v), hasattr(v, "__dict__"), v._asdict())
    print(sorted(map(str, gc.get_referents(v))) == sorted(map(str, list(range(n)) + [N])))
    if n:
        print(v._replace(f0="z"), err(setattr, v, "f0", 1), v.f0)

bases = [object, tuple, list, dict, int, float, str, bytes, set, frozenset, Exception, types.ModuleType, type]
args = {tuple: ((1, 2, 3, 4),), list: ([1, 2],), dict: ({"a": 1},), int: (2 ** 70,), float: (1.5,), str: ("abc",), bytes: (b"xy",),
        set: ([1, 2],), frozenset: ([3],), Exception: ("e",), types.ModuleType: ("m",), type: ("K", (), {})}
for b in bases:
    class B1(b): __slots__ = ()
    class B2(b): __slots__ = ()
    class B3(B1): __slots__ = ()
    class D(B1): pass
    class D2(B3): pass
    for slots in (("s", "__weakref__"), ("s",), ()):
        # Not each base takes them all.
        try: S = type("S", (B1,), {"__slots__": slots}); break
        except TypeError as e: print(b.__name__, e)
    a = args.get(b, ())
    for c in (B1, B2, B3, D, D2, S):
        x = c(*a)
        print(b.__name__, c.__name__, isinstance(x, b), err(setattr, x, "s", 5), err(getattr, x, "s"), err(setattr, x, "t", 6), err(getattr, x, "t"), hasattr(x, "__dict__"))
        for o in (B1, B2, B3, D, D2, S, b):
            y = c(*a)
            r = err(setattr, y, "__class__", o)
            print("  ", o.__name__, r, type(y).__name__, err(setattr, y, "s", 7), err(getattr, y, "s"))
        gc.collect()
        refs = gc.get_referents(x)
        print(c in refs, len(refs) if b is not type and b is not types.ModuleType else None)
    for c, o in ((D, B2), (D, b), (D, S), (B3, B2), (D2, B1), (S, B2)):
        print(c.__name__, o.__name__, err(setattr, c, "__bases__", (o,)), c.__bases__[0].__name__)
        x = c(*a)
        print(err(setattr, x, "s", 5), err(getattr, x, "s"))
print("end")
`)
}

// TestSuperAttrAfterChanges runs the same super() expressions for objects of
// many classes, which change all the time.
func TestSuperAttrAfterChanges(t *testing.T) {
	checkSameAsCPython(t, `
import random
r = random.Random(5)
class Desc:
    def __init__(self, v): self.v = v
    def __get__(self, o, c=None): return ('get', self.v, o is None, getattr(c, '__name__', None))
class Meta(type):
    def m(cls): return ('meta', cls.__name__)
    def viameta(cls): return super().mro()[0].__name__
    def __call__(cls, *a): return super().__call__(*a)
def value(i):
    k = r.randrange(8)
    if k < 3: return lambda self, *a: ('f', i, type(self).__name__, a)
    if k == 3: return classmethod(lambda cls, *a: ('c', i, cls.__name__, a))
    if k == 4: return staticmethod(lambda *a: ('s', i, len(a)))
    if k == 5: return property(lambda self: ('p', i))
    if k == 6: return Desc(i)
    return i
class Root(metaclass=Meta):
    def __new__(cls, *a): return super().__new__(cls)
    def __init__(self, *a): super().__init__(); self.a = a
    def base(self): return 'root'
def body():
    def m(self, *a): return super().m(*a)
    def attr(self): return super().m
    def base(self): return super().base()
    def two(self, other): return super(type(self), other).m
    @classmethod
    def k(cls): return super().m
    def text(self): return super().__repr__()[:3]
    return m, attr, base, two, k, text
classes = [Root]
log = []
def show(f, *a):
    try: x = f(*a)
    except BaseException as e: return type(e).__name__, str(e)
    if isinstance(x, property): return 'property'
    if callable(x) and not isinstance(x, type):
        try: x = 'called', x()
        except BaseException as e: x = type(e).__name__, str(e)
    return x
ns = {}
src = '''
class {n}({b}):
    def viasuper(self, *a): return super().m(*a)
    def attr(self): return super().m
    def base(self): return super().base()
    @classmethod
    def k(cls): return super().m
    @staticmethod
    def st(c, o): return super(c, o).m
    def text(self): return super().__repr__()[:3]
'''
ns['Root'] = Root
for i in range(24):
    bases = r.sample(classes, min(len(classes), r.randrange(1, 3)))
    try: exec(src.format(n=f'C{i}', b=', '.join(b.__name__ for b in bases)), ns)
    except TypeError as e: continue
    classes.append(ns[f'C{i}'])
print(len(classes))
def generic(c, o): return super(c, o).m
objs = [c() for c in classes[1:]]
for step in range(1500):
    k = r.randrange(12); c = r.choice(classes)
    if k == 0: c.m = value(step)
    elif k == 1 and 'm' in c.__dict__: del c.m
    elif k == 2 and c is not Root:
        try: c.__bases__ = tuple(r.sample(classes, r.randrange(1, 3)))
        except (TypeError, SystemError) as e: pass
    elif k == 3:
        o = r.choice(objs)
        try: o.__class__ = r.choice(classes[1:])
        except TypeError as e: log.append(str(e))
    for o in r.sample(objs, 4):
        log.append((show(o.viasuper, 1), show(o.attr), show(o.base), show(type(o).k), show(o.text)))
        d = r.choice(classes)
        log.append((show(generic, d, o), show(generic, d, type(o)), show(type(o).st, d, o), show(type(o).viameta)))
    if step % 50 == 0: print(step, log[-6:])
import hashlib
print(len(log), hashlib.sha256(repr(log).encode()).hexdigest())
class P:
    @property
    def __class__(self): return classes[1]
print(show(generic, Root, P()), show(generic, classes[1], P()), show(generic, 5, P()))
`)
}

// TestSuperOfBuiltinMethods calls methods of builtin classes and slot wrappers
// through super() in warm code: while the class gets and loses a __getattr__ or a
// __getattribute__, for a method that is for objects of another type, and with a
// method of a base that a class gets later.
func TestSuperOfBuiltinMethods(t *testing.T) {
	checkSameAsCPython(t, `
import itertools, random
def show(f, *a, **k):
    try: return f(*a, **k)
    except BaseException as e: return type(e).__name__, str(e)
class D(dict):
    def __init__(self, *a, **k): super().__init__(*a, **k)
    def __setitem__(self, k, v): super().__setitem__(k, v)
    def __delitem__(self, k): super().__delitem__(k)
    def __getitem__(self, k): return super().__getitem__(k)
    def __len__(self): return super().__len__()
    def __contains__(self, k): return super().__contains__(k)
    def __iter__(self): return super().__iter__()
    def __repr__(self): return 'D' + super().__repr__()
    def get(self, *a): return super().get(*a)
    def items(self): return super().items()
    def pop(self, *a): return super().pop(*a)
class L(list):
    def append(self, x): super().append(x)
    def count(self, x): return super().count(x)
    def sort(self, **k): super().sort(**k)
class E(Exception):
    def __init__(self, x, y): super().__init__(x); self.y = y
    def with_traceback(self, t): return super().with_traceback(t)
class S(str):
    def __eq__(self, o): return super().__eq__(o)
    def __hash__(self): return super().__hash__()
    def upper(self): return super().upper()
class I(int):
    def __add__(self, o): return I(super().__add__(o))
    def __radd__(self, o): return super().__radd__(o)
    def __bool__(self): return super().__bool__()
class N(enumerate):
    def __next__(self): return super().__next__()
class O:
    def __setattr__(self, n, v): super().__setattr__(n, v)
    def __delattr__(self, n): super().__delattr__(n)
    def __getattribute__(self, n): return super().__getattribute__(n)
    def __init__(self, *a): super().__init__(*a)
class D2(D): pass
class L2(L): pass
def use(D, L, k):
    d = D(a=1); d[k] = k; del d['a']; l = L(); l.append(k); l.append(k); l.sort(key=str)
    e = E(k, 2); o = O(); o.x = k; x = o.x; del o.x; n = N([7]); i = I(k)
    return (d, len(d), k in d, d[k], list(d), d.get(k), d.get(9), list(d.items()), d.pop(k), show(d.pop, k), show(d.__delitem__, 5), show(d.__getitem__, 5),
        l.count(k), l, e.args, e.y, e.with_traceback(None) is e, S('a') == 'a', S('a') == 5, hash(S('a')) == hash('a'), S('a').upper(), i + 1, 1 + i, bool(i),
        next(n), show(next, n), x, show(getattr, o, 'x'), show(O, 1), show(E, 1))
for k in range(30): r = use(D, L, k), use(D2, L2, k)
print(r)
# Other numbers and kinds of arguments, from the same instructions.
class A(dict):
    def f(self, *a, **k): return super().__setitem__(*a, **k)
    def g(self, a): return super().__setitem__(a)
    def h(self, a): return super().__len__(a)
    def i(self): return super().__init__(x=1)
for k in range(100): r = [show(A().f, 1, 2), show(A().f, 1), show(A().f, 1, x=2), show(A().g, 1), show(A().h, 1), show(A().i), show(A().f, [], 1)]
print(r)
# The class gets and loses its own ways to an attribute.
log = []
class B(list):
    def app(self, x): super().append(x)
    def ln(self): return super().__len__()
    def rep(self): return super().__repr__()
b = B()
def turn(n):
    for i in range(n): b.app(i)
    log.append((b.ln(), b.rep()[:9]))
turn(20)
B.__getattr__ = lambda self, n: log.append(n); turn(20); b.none
B.__getattribute__ = lambda self, n: list.__getattribute__(self, n); turn(20)
del B.__getattr__; turn(20)
del B.__getattribute__; turn(20); print(show(getattr, b, 'none'))
# A method for objects of another type, found and called for each object.
class Base: pass
class W(Base):
    def t(self): return super().__reversed__()
    def u(self): return super().upper()
    def v(self): return super().__len__()
w = W()
for k in range(100): r = show(w.t), show(w.u), show(w.v)
print(r)
Base.__reversed__ = dict.__reversed__; Base.upper = str.upper; Base.__len__ = list.__len__
for k in range(100): r = show(w.t), show(w.u), show(w.v)
print(r)
W.__getattr__ = lambda self, n: 'attr'
for k in range(100): r = show(w.t), show(w.u), show(w.v)
print(r)
Base.__reversed__ = lambda self: 'python'; Base.upper = classmethod(lambda c: c.__name__); Base.__len__ = staticmethod(lambda: 'st')
for k in range(100): r = show(w.t), show(w.u), show(w.v)
print(r, log)
print("end")
`)
}

// TestWithAfterChanges runs the same with statements over objects of classes
// whose methods change.
func TestWithAfterChanges(t *testing.T) {
	checkSameAsCPython(t, `
import random, threading
r = random.Random(9)
log = []
class Desc:
    def __init__(self, f): self.f = f
    def __get__(self, o, c=None): return lambda *a: (log.append('desc'), self.f)[1]
class A:
    def __enter__(self): log.append('A in'); return 1
    def __exit__(self, *a): log.append(('A out', a[0])); return False
class B(A):
    def __enter__(self): log.append('B in'); return 2
class C:
    __enter__ = Desc('d'); __exit__ = Desc(True)
class S:
    __enter__ = staticmethod(lambda: log.append('static')); __exit__ = staticmethod(lambda *a: log.append(len(a)))
class None_: __enter__ = None; __exit__ = None
class Bare: pass
objs = [A(), B(), C(), S(), None_(), Bare(), threading.Lock(), threading.RLock(), 5]
def use(o, bad):
    with o as v:
        if bad: raise KeyError('x')
        return type(v).__name__
def one(o): 
    with o: pass
def show(f, *a):
    try: return f(*a)
    except BaseException as e: return type(e).__name__, str(e)
for i in range(400):
    k = r.randrange(9)
    if k == 0: A.__enter__ = lambda self, i=i: log.append(('new', i))
    elif k == 1: A.__exit__ = lambda self, *a, i=i: log.append(('new out', i)) or i % 2
    elif k == 2 and '__enter__' in B.__dict__: del B.__enter__
    elif k == 3: B.__enter__ = Desc(i)
    elif k == 4: objs[0].__class__ = r.choice([A, B])
    elif k == 5: objs[1].__enter__ = lambda: 'never'
    for o in r.sample(objs, 3): log.append((show(use, o, r.random() < .3), show(one, o)))
    if i % 20 == 0: print(i, [str(x).split(' at 0x')[0] for x in log[-9:]])
import hashlib
print(len(log), hashlib.sha256('|'.join(str(x) for x in log).encode()).hexdigest())
`)
}

// TestCallSubclassesOfValues calls classes that derive from str, tuple, int and
// float with one argument.
func TestCallSubclassesOfValues(t *testing.T) {
	checkSameAsCPython(t, `
class Own:
    def __str__(self): return 'own str'
    def __int__(self): return 7
    def __float__(self): return 7.5
    def __iter__(self): return iter('xy')
class Index:
    def __index__(self): return 9
class Bad:
    def __str__(self): return 5
    __int__ = __float__ = __iter__ = __str__
class Raises:
    def __str__(self): raise KeyError('k')
    __int__ = __float__ = __iter__ = __str__
def make(base):
    class Plain(base): pass
    class Slots(base): __slots__ = ()
    class Again(Plain): x = 1
    class New(base):
        def __new__(cls, a): return super().__new__(cls, a)
    class Init(base):
        def __init__(self, a): self.a = a
    class Metaclass(type):
        def __call__(cls, *a): return ('meta', type.__call__(cls, *a))
    class Meta(base, metaclass=Metaclass): pass
    class Recurses(base):
        def __str__(self): return type(self)(self)
    return Plain, Slots, Again, New, Init, Meta, Recurses
def show(f, *a, **k):
    try:
        r = f(*a, **k)
        return type(r).__name__, base.__repr__(r) if isinstance(r, base) else r, getattr(r, '__dict__', None)
    except RecursionError: return 'RecursionError'
    except BaseException as e: return type(e).__name__, str(e)[:60]
for base in str, tuple, int, float:
    for T in make(base):
        for v in 'abc', '12', ' 3.5 ', b'5', bytearray(b'6'), (1, 2), [3], 5, 2**80, 1.5, float('nan'), None, True, Own(), Index(), Bad(), Raises(), T, 'é', '':
            print(base.__name__, T.__name__, type(v).__name__, str(show(T, v)).split(' at 0x')[0])
        print(show(T), show(T, 1, 2), show(T, x=1), show(T, '7', 16), show(T, b'a', 'ascii'), show(T, T('5') if base is not tuple else T('5')))
class E(str):
    pass
E.__init__ = lambda self, *a: print('init', a)
print(E('x')); del E.__init__; print(E('y'))
E.__new__ = lambda cls, *a: 'other'
print(type(E('x')).__name__); del E.__new__; print(type(E('y')).__name__)
`)
}

// TestPropertiesOfManyTypes loads a property from one place for more types than
// the instruction remembers, while the types change.
func TestPropertiesOfManyTypes(t *testing.T) {
	checkSameAsCPython(t, `
import random, sys
r = random.Random(4)
def kind(i):
    k = r.randrange(9)
    if k < 4: return property(lambda self: ('p', i, self.v))
    if k == 4: return property(lambda self, x=1: ('default', i, x))
    if k == 5: return property(lambda self: self.missing)
    if k == 6: return property(lambda self: [self.v for _ in range(2)])
    if k == 7: return i
    return property(None)
class Base:
    v = 0
    def __init__(self, v): self.v = v
types = [type('T%d' % i, (Base,), {'x': kind(i)}) for i in range(12)]
class G(Base):
    x = property(lambda self: self.nothing)
    def __getattr__(self, n): return ('getattr', n)
class S(Base):
    __slots__ = ()
    x = property(lambda self: ('slots', self.v))
types += [G, S]
objs = [t(i) for i, t in enumerate(types)]
log = []
def load(o): return o.x
def show(o):
    try: return load(o)
    except Exception as e: return type(e).__name__, str(e), e.__traceback__.tb_lineno - load.__code__.co_firstlineno > 0
for step in range(3000):
    k = r.randrange(12)
    if k == 0: r.choice(types).x = kind(step)
    elif k == 1:
        o = r.choice(objs)
        try: o.x = step
        except AttributeError as e: log.append(str(e))
    elif k == 2: r.choice(objs).__dict__['x'] = 'dict'
    elif k == 3: r.choice(objs).__dict__.pop('x', None)
    log.append(show(r.choice(objs)))
    if step % 100 == 0: print(step, log[-5:])
import hashlib
print(len(log), hashlib.sha256(repr(log).encode()).hexdigest())
class R(Base):
    x = property(lambda self: load(self))
R2 = type('R2', (R,), {}); types += [R, R2]
try: load(R(1))
except RecursionError as e: print('recursion')
seen = []
def tr(f, e, a): seen.append((f.f_code.co_name, e)); return tr
sys.settrace(tr)
for o in objs[:6]: show(o)
sys.settrace(None)
print(seen)
`)
}

// TestSlotsOfNewClasses makes classes with special methods here and there in
// their bases, and changes them afterwards.
func TestSlotsOfNewClasses(t *testing.T) {
	checkSameAsCPython(t, `
import random, operator as op, enum, abc, collections
r = random.Random(11)
names = '__len__ __bool__ __getitem__ __setitem__ __delitem__ __contains__ __iter__ __next__ __call__ __eq__ __ne__ __lt__ __hash__ __repr__ __str__ __add__ __radd__ __iadd__ __mul__ __rmul__ __neg__ __int__ __index__ __float__ __or__ __ror__ __getattr__ __getattribute__ __setattr__ __delattr__ __get__ __set__ __init__ __new__ __pow__ __del__ __await__ __aiter__'.split()
class S(str):
    __hash__ = str.__hash__
def value(n, i):
    if n == '__hash__' and r.randrange(3) == 0: return None
    if n == '__del__': return lambda self: None
    if n == '__new__': return lambda cls, *a: object.__new__(cls) if cls.__basicsize__ < 40 else ('new', i)
    if n == '__init__': return lambda self, *a: None
    if n == '__getattribute__': return lambda self, k: object.__getattribute__(self, k)
    if n in ('__repr__', '__str__'): return lambda self: '%s of %d' % (n, i)
    if n in ('__len__', '__int__', '__index__', '__hash__'): return lambda self: i
    if n == '__bool__': return lambda self: i % 2 == 0
    if n == '__float__': return lambda self: i / 4
    if n == '__iter__': return lambda self: iter((n, i))
    if n == '__getitem__':
        def item(self, k):
            if k == 2: raise IndexError(i)
            return n, i, k
        return item
    return lambda self, *a: (n, i, len(a))
def setitem(o): o[1] = 2; return 'set'
def delitem(o): del o[1]; return 'del'
def setattr_(o): o.zz = 2; return sorted(getattr(o, '__dict__', {}))
def delattr_(o): del o.zz; return 'del'
uses = [len, bool, lambda o: o[3], setitem, delitem, lambda o: 5 in o, lambda o: list(o), lambda o: next(o), lambda o: o(1, 2), lambda o: o == 3, lambda o: o != 3,
    lambda o: o < 3, lambda o: (hash(o), 0)[1], lambda o: repr(o)[:4], lambda o: str(o)[:4], lambda o: o + 1, lambda o: 1 + o, lambda o: op.iadd(o, 1), lambda o: o * 2, lambda o: 2 * o,
    lambda o: -o, int, op.index, float, lambda o: o | 1, lambda o: 1 | o, lambda o: o.missing, setattr_, delattr_, lambda o: o ** 2, lambda o: isinstance(hash(o), int)]
def show(c):
    out = []
    try: o = c()
    except Exception as e: return type(e).__name__, str(e)
    for u in uses:
        try: x = u(o)
        except Exception as e: x = type(e).__name__, str(e)
        if not isinstance(x, (int, str, tuple, list, float)): x = type(x).__name__
        out.append(x)
    return out
pool = [object, object, list, dict, int, tuple, collections.OrderedDict, collections.UserList, abc.ABC, Exception]
made = []
log = []
for i in range(400):
    ns = {}
    for n in r.sample(names, r.randrange(5)):
        ns[S(n) if r.randrange(8) == 0 else n] = value(n, i)
    if r.randrange(6) == 0: ns['__slots__'] = ()
    try: c = type('C%d' % i, tuple(r.sample(made[-12:] + pool, r.randrange(1, 3))), ns)
    except TypeError as e: log.append(('no', str(e).split(chr(10))[0])); continue
    made.append(c)
    log.append((i, [b.__name__ for b in c.__mro__], show(c)))
    if r.randrange(3) == 0:
        d = r.choice(made); n = r.choice(names)
        if n in d.__dict__ and r.randrange(2): delattr(d, n)
        elif n != '__new__': setattr(d, n, value(n, i))
        log.append((i, d.__name__, show(d), show(c)))
print(len(made))
for x in log: print(x)
class E(enum.IntFlag): A = 1; B = 2
print(len(E), E.A | E.B, E(3) == 3, hash(E.A) == hash(1))
`)
}

// TestCachedCallsWithStar calls cached functions with a tuple, which they get
// as it is: what they keep of it and what their function gets.
func TestCachedCallsWithStar(t *testing.T) {
	checkSameAsCPython(t, `
import functools, sys
class T(tuple): pass
log = []
def f(*a, **k): log.append((a, k)); return len(log)
for deco in (functools.cache, functools.lru_cache(2), functools.lru_cache(0), functools.lru_cache(8, typed=True)):
    del log[:]
    g = deco(f)
    out = []
    for a in ((), (1,), (1, 2), (1.0, 2), T((1, 2)), ("a", "b", "c"), (True, 2), (1, 2), (), [1, 2], range(2), ("x",), T(("x",))):
        for k in ({}, {"z": 1}, {}):
            out.append(g(*a, **k))
    try: g(*([], 1))
    except TypeError as e: out.append(str(e))
    print(out, g.cache_info(), log[-3:], [type(a) is tuple for a, k in log].count(False))
@functools.cache
def deep(n, m): return 0 if n == 0 else deep(*(n - 1, m)) + 1
print(deep(*(100, 1)), deep.cache_info())
`)
}

// TestElementCalls makes XML elements in every way that they are called.
func TestElementCalls(t *testing.T) {
	checkSameAsCPython(t, `
import gc
import xml.etree.ElementTree as ET
from xml.etree.ElementTree import Element, SubElement
class E(Element):
    def __init__(self, *a, **k):
        super().__init__(*a[:2], **k); self.seen = a
class N(Element): pass
class D(dict):
    def keys(self): print("keys"); return super().keys()
def show(f, *a, **k): return call(f, a, k)
def call(f, a, k):
    try: r = f(*a, **k)
    except Exception as e: print(type(e).__name__, e); return
    print(type(r).__name__, r.tag, r.attrib, r.text, r.tail, len(r))
    return r
at = {"x": "1"}
root = Element("root")
for cls in (Element, E, N):
    for a in ((), ("a",), ("a", at), ("a", {}), ("a", D(x=2)), ("a", 3), ("a", None), (5,), (None, at), ("a", at, 1)):
        for k in ({}, {"y": "2"}, {"attrib": {"z": "3"}}, {"attrib": 4}, {"tag": "t"}, {1: 2}):
            r = call(cls, a, k)
            if r is not None and len(a) == 2 and r.attrib is a[1]: print("shared")
            call(SubElement, (root, *a), k)
            call(SubElement, a, k)
show(Element, "a"); show(Element, "a", at); show(Element, "a", attrib=at); show(Element, "a", y="1"); show(Element); show(Element, "a", 3); show(Element, tag="a")
show(SubElement, root, "a"); show(SubElement, root, "a", at); show(SubElement, root, "a", y="1"); show(SubElement, root); show(SubElement, "a", root)
e = Element.__new__(Element); print(e.tag, e.attrib)
e = Element("b", at); e.__init__("c"); print(e.tag, e.attrib); e.__init__("d", {"q": "r"}); print(e.tag, e.attrib, at)
e.append(e); del e; gc.collect()
print(len(root), ET.tostring(Element("a", {"k": "v"})))
print("end")
`)
}

// TestCallsOfOtherCallables calls callables of the builtin types that have no
// kind of call of their own at one place, one after another and with errors.
func TestCallsOfOtherCallables(t *testing.T) {
	checkSameAsCPython(t, `
import functools, operator, re, weakref, struct, decimal, itertools, sys
class A:
    x = 5
    def m(self, *a): return a
    def __init__(self, *a): super().__init__()
a = A()
def f(*args): return len(args)
def deep(n): return n and part(n - 1) + 1
part = functools.partial(deep)
def where(): return sys._getframe(1).f_lineno - sys._getframe(1).f_code.co_firstlineno
pat = re.compile("a(b*)")
calls = [weakref.ref(a), pat.match, pat.search, operator.itemgetter(1), operator.attrgetter("x"), operator.methodcaller("m", 1), functools.partial(f, 1),
    functools.partial(where), functools.lru_cache(f), functools.lru_cache(maxsize=0)(where), (3).__add__, int.__neg__, "ab".join, len, struct.Struct("i").pack, decimal.Decimal(3).compare,
    [1].__contains__, object.__repr__, re.Pattern.match, dict.fromkeys, itertools.chain.from_iterable, A, a.m, f, None, functools.partial(functools.partial(f, 2), 3)]
args = [(), ("abb",), ((1, 2),), (a,), (3,), (pat, "ab"), (1, 2, 3), ([],)]
def show(r):
    if isinstance(r, re.Match): return r.span()
    s = repr(r)
    return type(r).__name__ if " at 0x" in s else s
def one(g, v):
    r = g(*v[:0]) if not v else g(v[0]) if len(v) == 1 else g(v[0], v[1]) if len(v) == 2 else g(v[0], v[1], v[2])
    return r
def plain(g): return g()
def single(g, x): return g(x)
def twice(g, x, y): return g(x, y)
for g in calls + calls[::-1]:
    out = []
    for v in args:
        for i in range(12 if g is not A else 2):
            try: r = plain(g) if not v else single(g, *v) if len(v) == 1 else twice(g, *v) if len(v) == 2 else one(g, v)
            except Exception as e: r = type(e).__name__ + ": " + str(e).split(" at 0x")[0]
        out.append(show(r) if not isinstance(r, str) else r.split(" at 0x")[0])
    print(getattr(g, "__name__", type(g).__name__), out)
print(deep(150))
def forever(): return again()
again = functools.partial(forever)
try: forever()
except RecursionError: print("RecursionError")
def gen(): yield from (single(pat.match, "abb").end() for i in range(20))
print(sum(gen()))
def cb(r): log.append(ref())
log = []
class B: pass
b = B(); ref = weakref.ref(b, cb)
for i in range(20): plain(ref)
del b
import gc; gc.collect()
print(log, plain(ref))
class R(weakref.ref): pass
class C(weakref.ref):
    def __call__(self): return "called"
for r in (R(a), C(a), R(a)):
    for i in range(12): out = plain(r)
    print(out is a, out == "called")
`)
}
