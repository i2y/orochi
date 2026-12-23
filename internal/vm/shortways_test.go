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
class C: pass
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
C.__class__ = property(lambda self: B)
check("C has __class__")
del C.__class__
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
`)
}
