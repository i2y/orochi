package vm

import "testing"

// TestBinarySliceRandom compares container[start:stop] of the types that are
// sliced without a slice object, of their subclasses and of others.
func TestBinarySliceRandom(t *testing.T) {
	checkSameAsCPython(t, `
import random
R = random.Random(31)
class S(str): pass
class T(tuple): pass
class B(bytes): pass
class G(str):
    def __getitem__(self, i): return i
class I:
    def __init__(self, n): self.n = n
    def __index__(self): return self.n
class Bad:
    def __index__(self): raise KeyError("index")
texts = ["", "a", "hello world", "x" * 40, "caf\xe9 \xfc" * 3, "\u3042\u3044" * 9, "a\U0001f600b" * 5, "ab\u3042" + "c" * 20]
cs = texts + [S(t) for t in texts] + [G("abc")]
cs += [tuple(range(n)) for n in (0, 1, 2, 3, 9, 20)] + [T(range(5)), T()]
cs += [bytes(range(n)) for n in (0, 1, 2, 9, 40)] + [B(b"hello"), bytearray(b"abcdef"), [1, 2, 3], range(10), memoryview(b"abcd"), None, 3]
def bound(n):
    k = R.randrange(12)
    if k < 7: return R.randrange(-n - 3, n + 4)
    if k < 9: return None
    return R.choice([True, 2 ** 70, -2 ** 70, 2 ** 63 - 1, -2 ** 63, I(2), I(-1), "x", 1.0, Bad()])
for i in range(6000):
    c = R.choice(cs)
    n = len(c) if hasattr(c, "__len__") else 3
    a, b = bound(n), bound(n)
    try:
        if i % 3 == 0: r = c[a:b]
        elif i % 3 == 1: r = c[a:]; a, b = a, None
        else: r = c[:b]; a = None
    except Exception as e:
        r = type(e).__name__, str(e)
        print(r)
        continue
    if type(r) is memoryview: r = bytes(r)
    print(type(r).__name__, repr(r) if type(r) is not slice else (repr(r.stop)[:4]), r is c, r == c[slice(a, b)] if type(c) not in (memoryview, G) else None)
`)
}

// TestBigIntCompare compares ints on both sides of the limits of int64.
func TestBigIntCompare(t *testing.T) {
	checkSameAsCPython(t, `
class I(int): pass
vs = [0, 1, -1, 2 ** 62, 2 ** 63 - 1, 2 ** 63, 2 ** 63 + 1, -2 ** 63, -2 ** 63 - 1, 2 ** 64, -2 ** 64, 2 ** 200, -2 ** 200]
vs += [I(v) for v in vs] + [True, False]
for a in vs:
    for b in vs:
        print(a < b, a <= b, a == b, a != b, a > b, a >= b, min(a, b), max(a, b), (a,) < (b,), (a,) == (b,), end=" ")
    print([a, a - 1, a + 1].index(a), sorted([a, 0, -a, 5]))
`)
}

// TestInstanceCalls calls instances of classes with a __call__.
func TestInstanceCalls(t *testing.T) {
	checkSameAsCPython(t, `
class C:
    def __call__(self, *a, **k): return self, a, k
class D(C):
    __call__ = C()
class S:
    @staticmethod
    def __call__(*a): return a
class B:
    __call__ = print
class R: pass
R.__call__ = R()
c = C()
for i in range(12):
    a = list(range(i))
    r = c(*a, k=i)
    print(r[0] is c, r[1:], c()[1:], D()(*a)[1:], S()(*a), S()(), B()(*a), c(i, i)[1])
try: R()(1)
except RecursionError: print("RecursionError")
`)
}

// TestIsinstanceAfterChanges checks isinstance() when a class gets or loses a
// __class__, and a metaclass an __instancecheck__, after a call that needed
// neither.
func TestIsinstanceAfterChanges(t *testing.T) {
	checkSameAsCPython(t, `
class MetaBase(type): pass
class Meta(MetaBase): pass
class A(metaclass=Meta): pass
class B(A): pass
class C0: pass
class C1:
    __class__ = property(lambda self: B)
class C(C0): pass
class D(C): pass
class E: __slots__ = ()
class P:
    @property
    def __class__(self): return B
class G:
    def __getattribute__(self, n):
        print("get", n)
        return B if n == "__class__" else object.__getattribute__(self, n)
objs = [A(), B(), C(), D(), E(), P(), G(), 3, "s", A, C, Meta, None]
def check(what):
    print(what)
    for o in objs:
        for _ in range(2):
            print([isinstance(o, k) for k in (A, B, C, D, E, P, int, Meta, MetaBase, type)],
                  isinstance(o, (A, C)), isinstance(o, (str, B, (D, E))), isinstance(o, A | int), end=" ")
        print()
check("plain")
C.__bases__ = (C1,)
check("C has __class__")
C.__bases__ = (C0,)
check("C has none")
MetaBase.__instancecheck__ = lambda cls, o: (cls.__name__, 1)
check("check in the base of the metaclass")
del MetaBase.__instancecheck__
check("no check")
Meta.__instancecheck__ = lambda cls, o: 0
check("check in the metaclass")
del Meta.__instancecheck__
check("none again")
D.__getattribute__ = G.__getattribute__
check("D has __getattribute__")
del D.__getattribute__
B.__bases__ = (A, C)
check("other bases")
o = objs[2]
o.__class__ = D
check("other class")
class Other(MetaBase):
    def __instancecheck__(cls, o): return o == 3
A.__class__ = Other
check("other metaclass")
print("end")
`)
}

// TestPrintToObjects prints to files of every kind.
func TestPrintToObjects(t *testing.T) {
	checkSameAsCPython(t, `
import io, sys, traceback, types
class F:
    def __init__(self): self.out = []
    def write(self, s): self.out.append(s)
class S:
    out = []
    @staticmethod
    def write(s): S.out.append(s)
class K:
    out = []
    @classmethod
    def write(cls, s): cls.out.append((cls.__name__, s))
class P:
    out = []
    @property
    def write(self): self.out.append("get"); return self.out.append
class B:
    out = []
    write = out.append
class G:
    out = []
    def __getattr__(self, n): self.out.append(n); return self.out.append
class N:
    out = []
    write = None
class Bad:
    out = []
    def write(self): pass
class IO(io.StringIO):
    out = property(lambda self: self.getvalue())
class IO2(io.StringIO):
    log = []
    out = property(lambda self: (self.getvalue(), self.log))
    def write(self, s): self.log.append(s); return super().write(s)
class Changes:
    def __str__(self):
        F.write = lambda self, s: self.out.append("changed " + s)
        return "changes"
class Raises:
    def __str__(self): raise ValueError("str")
m = types.ModuleType("m"); m.out = []; m.write = m.out.append
i = F(); i.write = lambda s: i.out.append("own " + s)
for f in F(), S(), S, K(), K, P(), B(), G(), N(), Bad(), IO(), IO2(), m, i, F(), 5:
    for args, kw in (("a", 1), {}), ((), {}), (("x", "y"), dict(sep="-", end="!")), ((2.5, None, [1]), {}), ((Raises(),), {}):
        try: print(*args, file=f, **kw)
        except Exception as e: print(type(e).__name__, e)
    print(type(f).__name__, getattr(f, "out", None))
f = F()
print(1, Changes(), 2, file=f)
print(f.out)
w = io.TextIOWrapper(io.BytesIO(), encoding="utf-8", newline="")
print("h", "\u00e9", file=w); w.flush(); print(w.buffer.getvalue())
w.close()
try: print("x", file=w)
except ValueError as e: print(e)
`)
}

// TestLruCacheOneArgument calls cached functions with one argument.
func TestLruCacheOneArgument(t *testing.T) {
	checkSameAsCPython(t, `
import functools, random
r = random.Random(5)
class I(int): pass
class T(str): pass
keys = [0, 1, True, 1.0, "a", "b", 2**70, -1, I(1), T("a"), (1,), None, (), ("a",), 3, 4, 5, 6]
for size in None, 0, 1, 3, 8:
    for typed in False, True:
        calls = []
        @functools.lru_cache(maxsize=size, typed=typed)
        def f(x, y=0):
            calls.append((type(x).__name__, x))
            if x == 6: raise ValueError(x)
            return [x, len(calls)]
        got = []
        for i in range(400):
            k = r.choice(keys)
            try: got.append(f(k) if r.random() < .8 else f(x=k) if r.random() < .5 else f(k, 0))
            except ValueError as e: got.append(e.args)
        print(size, typed, f.cache_info(), len(calls), calls[-3:], got)
        f.cache_clear(); print(f.cache_info())
        try: f([])
        except TypeError as e: print(e)
@functools.cache
def fib(n): return n if n < 2 else fib(n - 1) + fib(n - 2)
print(fib(90), fib.cache_info())
`)
}

// TestSpecialMethodsUnbound calls __reversed__, __length_hint__, __format__ and
// __fspath__ in every form that a class can give them.
func TestSpecialMethodsUnbound(t *testing.T) {
	checkSameAsCPython(t, `
import operator, os, functools
class D:
    def __init__(self, r): self.r = r
    def __get__(self, obj, cls=None):
        if isinstance(self.r, Exception): raise self.r
        return self.r
class C:
    def __call__(self, *a): return ('called', a)
def raises(*a): raise TypeError('inner')
def show(f, *a):
    try: r = f(*a); return r if isinstance(r, (int, str, bytes, tuple, list)) else type(r).__name__
    except BaseException as e: return type(e).__name__, str(e)
forms = {
    'function': lambda v: lambda self, *a: v, 'noself': lambda v: lambda: v, 'many': lambda v: lambda self, a, b, c: v,
    'static': lambda v: staticmethod(lambda *a: v), 'class': lambda v: classmethod(lambda cls, *a: (cls.__name__, v)),
    'none': lambda v: None, 'int': lambda v: 5, 'callable': lambda v: C(), 'partial': lambda v: functools.partial(lambda *a: v, 1),
    'property': lambda v: property(lambda self: lambda *a: v), 'raising': lambda v: raises,
    'getattr': lambda v: D(AttributeError('gone')), 'geterror': lambda v: D(ValueError('no')), 'got': lambda v: D(lambda *a: v),
    'builtin': lambda v: len, 'method': lambda v: list.__len__,
}
for name, values, f in (('__reversed__', [7, (1, 2)], reversed), ('__length_hint__', [3, -1, 'x', NotImplemented, 2**70], operator.length_hint),
                        ('__length_hint__', [3, -1, 'x', NotImplemented], lambda o: list(o)),
                        ('__format__', ['ab', 4], format), ('__format__', ['ab', 4], lambda o: f'{o:x}{o}'),
                        ('__fspath__', ['/nowhere/x', b'/nowhere/y', 3], os.fspath), ('__fspath__', ['/nowhere/x', b'/nowhere/y', 3], os.stat)):
    for form, make in forms.items():
        for v in values:
            for base in (object, list):
                ns = {name: make(v)}
                if base is object: ns['__iter__'] = lambda self: iter([1, 2])
                T = type('T', (base,), ns)
                print(name, form, v, base.__name__, show(f, T()))
                o = T()
                try: setattr(o, name, lambda *a: 'instance'); print(show(f, o))
                except AttributeError: pass
for o in [1, 2], (1, 2), {1: 2}, {1: 2}.items(), range(3), 'ab', 5, {1}, None:
    print(show(reversed, o), show(lambda: list(reversed(o))), show(operator.length_hint, iter(o) if hasattr(o, '__iter__') else o))
`)
}

// TestItemsOfBuiltins gives sum, min, max, reduce and others lists, tuples and
// their iterators, some of which change on the way.
func TestItemsOfBuiltins(t *testing.T) {
	checkSameAsCPython(t, `
import functools, operator, random
r = random.Random(3)
pool = [0, 1, -1, 7, 2**31, 2**60, -2**60, 2**62, -2**62, 2**63 - 1, -2**63, 2**64, True, False, 1.5, -0.0, 1e300, 2j]
def show(f, *a, **k):
    try: return f(*a, **k)
    except Exception as e: return type(e).__name__, str(e)
for i in range(600):
    l = [r.choice(pool[:r.randrange(3, len(pool) + 1)]) for _ in range(r.randrange(8))]
    t = tuple(l); it = iter(l); jt = iter(t)
    for _ in range(r.randrange(3)): next(it, None); next(jt, None)
    print(show(sum, l), show(sum, t), show(sum, it), next(it, 'end'), show(sum, jt), next(jt, 'end'), show(sum, l, r.choice(pool)), show(sum, l, start=0.0), show(max, l), show(min, t))
    print(show(functools.reduce, operator.add, l), show(functools.reduce, lambda a, b: (a, b), t, 'x'), show(functools.reduce, max, l), any(l), all(t), set(map(type, l)) == set(type(x) for x in t))
for n in range(40): print(tuple(i * i for i in range(n)), tuple(iter(range(n))) == tuple(range(n)), len(tuple({i for i in range(n)})))
def stops(n):
    yield from range(n)
    raise KeyError(n)
print([show(tuple, stops(n)) for n in (0, 1, 15, 16, 17, 40)], tuple(x for x in ()) is ())
def grow(l, n):
    def key(x):
        if len(l) < n: l.append(x + 1)
        elif len(l) > 12: l.clear()
        return -x
    return key
for n in (3, 9, 14):
    l = [3, 1, 2]; print(show(max, l, key=grow(l, n)), l)
    l = [3, 1, 2]; print(show(min, l, key=grow(l, n)), l)
    l = [3, 1, 2]; k = grow(l, n); print(show(functools.reduce, lambda a, b: a + k(b), l), l)
class I(int):
    def __radd__(self, o): return ('radd', int(self))
    def __add__(self, o): return ('add', int(self))
print(show(sum, [1, 2, I(3)]), show(sum, [I(3), 1]), show(sum, (1, I(2))), show(sum, [1, 'a']), show(sum, []), show(sum, ()))
for f in (len, 5, None, lambda a: a, int, functools.partial(pow, 2), operator.methodcaller('x'), dict.get):
    print(show(functools.reduce, f, [1, 2, 3]), show(functools.reduce, f, []), show(functools.reduce, f, [1]))
`)
}

// TestSearchInSequences searches lists and tuples of random items for ints, strs
// and others, with items that compare in Python and change the list.
func TestSearchInSequences(t *testing.T) {
	checkSameAsCPython(t, `
import random
R = random.Random(7)
class S(str): pass
class I(int): pass
class Q:
    def __init__(s, v): s.v = v
    def __eq__(s, o): seen.append(s.v); return s.v == o
    __hash__ = None
    def __repr__(s): return "Q%r" % (s.v,)
class Cut:
    def __eq__(s, o): del l[1:]; return False
    def __repr__(s): return "Cut"
class Bad:
    def __eq__(s, o): raise ValueError("bad")
    def __repr__(s): return "Bad"
class P:
    def __repr__(s): return "P"
class Same(type):
    def __eq__(s, o): seen.append(1); return isinstance(o, type)
    __hash__ = type.__hash__
class M(metaclass=Same): pass
p, q = P(), P()
def word(): return "".join(R.choice("ab\u00e9\u0416") for i in range(R.randrange(4)))
def item():
    k = R.randrange(18)
    if k > 13: return (p, q, P, int, str, M, None, len, NotImplemented, R.randrange(3))[R.randrange(10)]
    if k < 4: return R.randrange(-3, 4)
    if k < 9: return word()
    return (float(R.randrange(3)), 2 ** 64, None, True, S(word()), I(R.randrange(3)), Q(R.randrange(3)), Q(word()), b"a", (1, "a"), 2 ** 62)[R.randrange(11)]
def run(f):
    try: return f()
    except ValueError as e: return str(e)
seen = []
for n in range(1500):
    base = [item() for i in range(R.randrange(12))]
    if R.randrange(20) == 0: base.insert(R.randrange(len(base) + 1), Bad())
    v = item()
    a, b = R.randrange(-14, 14), R.randrange(-14, 14)
    t = tuple(base)
    out = [run(lambda: v in base), run(lambda: base.index(v)), run(lambda: base.index(v, a)), run(lambda: base.index(v, a, b)), run(lambda: base.count(v)),
        run(lambda: v in t), run(lambda: t.index(v)), run(lambda: t.index(v, a, b)), run(lambda: t.count(v))]
    out.append(run(lambda: base.remove(v)))
    print(v, base, out, len(seen))
for v in (3, "x", 2.0):
    for f in (lambda: v in l, lambda: l.index(v), lambda: l.count(v), lambda: l.remove(v)):
        l = [1, Cut(), 2, "y", 3, "x"]
        print(run(f), l)
`)
}
