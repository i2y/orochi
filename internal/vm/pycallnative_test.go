package vm

import "testing"

// Calls of C functions and methods that the adaptive CallNative
// instruction runs (CALL_BUILTIN_O, CALL_METHOD_DESCRIPTOR_*, CALL_TYPE_1,
// CALL_ISINSTANCE, CALL_LIST_APPEND and the others). Each guard must fail
// when the callable or its receiver is not what the cache saw: a rebound
// builtin, a list subclass, a method of a subclass, a call site that sees
// several callables. The errors, tracebacks and pending signals of the
// calls must be those of the generic call.

func TestNativeCallBasicsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys
lst = [1,2,3]
def f(l):
    for i in range(5):
        l.append(i)
    return l
print(f(lst))
def g(l):
    out = []
    for i in range(5):
        out.append(l.pop())
    return out
print(g(list(range(10))))
try:
    g([1,2])
except IndexError as e:
    print('IndexError', e)
def h(x):
    return type(x), isinstance(x, int), isinstance(x, (str, bytes)), str(x), tuple(x) if hasattr(x, '__iter__') else None
for v in (1, 'a', [1], (2,), b'z'):
    print(h(v))
try:
    for v in (1, 2, 3):
        isinstance(v, 5)
except TypeError as e:
    print(e)
print("done")
`)
}

func TestNativeCallGuardsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys, builtins, math, collections, gc, weakref

def show(label, fn):
    try:
        print(label, fn())
    except BaseException as e:
        print(label, type(e).__name__, e)

# list.append: exact list, subclasses, overrides, errors
class L(list): pass
class L2(list):
    def append(self, x): super().append(('L2', x))
class L3(list):
    pass
L3.append = lambda self, x: list.append(self, ('L3', x))
def appender(seq, v):
    seq.append(v)
    return seq
for rnd in range(3):
    for seq in ([], L(), L2(), L3(), collections.deque(), [], [], L()):
        for i in range(5):
            try: appender(seq, i)
            except Exception as e: print(type(e).__name__, e)
    print(appender([], 1), appender(L(), 2), appender(L2(), 3), appender(L3(), 4))
show('append-no-arg', lambda: [].append())
show('append-two-args', lambda: [].append(1, 2))
def ap2(l): return l.append(1, 2)
def ap0(l): return l.append()
show('ap2', lambda: ap2([]))
show('ap0', lambda: ap0([]))
for i in range(5):
    appender([], i)
show('ap-after-warm-0', lambda: ap0([]))
x = [1]
r = x.append(2)
print(r, x)
def ret_append(l):
    return l.append(1)
for i in range(10): v = ret_append([])
print(v)
# list append that needs to grow the list
big = []
for i in range(1000): big.append(i)
print(len(big), big[-1])
# append while the list is being sorted
def sorter():
    l = [3, 1, 2]
    def key(x):
        try: l.append(0)
        except ValueError as e: print('append during sort:', e)
        return x
    l.sort(key=key)
    return l
show('sort-mutation', sorter)

# list.pop / methods with FASTCALL, errors
def popper(l): return l.pop()
for i in range(5): popper([1, 2])
show('pop-empty', lambda: popper([]))
show('pop-sub', lambda: popper(L([1, 2, 3])))
def pop2(l, i): return l.pop(i)
for i in range(5): pop2([1, 2, 3], 0)
show('pop-idx', lambda: pop2([1, 2, 3], 7))
show('pop-badidx', lambda: pop2([1, 2, 3], 'x'))
show('pop-three', lambda: [1].pop(1, 2, 3))

# type()
def ty(x): return type(x)
for v in (1, 'a', 1.5, [], (), None, ty, int, L(), True, 10**30):
    print(ty(v).__name__, end=' ')
print()
saved = builtins.type
class FakeType:
    def __call__(self, x): return 'fake'
for i in range(5): ty(1)
builtins.type = FakeType()
try:
    print(ty(1))
finally:
    builtins.type = saved
print(ty(1))
def ty2(a, b, c): return type(a, b, c)
show('type3', lambda: ty2('X', (object,), {}).__name__)
def ty0(): return type()
show('type0', ty0)

# isinstance
def isi(x, c): return isinstance(x, c)
class A: pass
class B(A): pass
class Meta(type):
    def __instancecheck__(cls, inst): return inst == 'magic'
class M(metaclass=Meta): pass
class Boom:
    @property
    def __class__(self): raise RuntimeError('class!')
for rnd in range(3):
    print([isi(1, int), isi(True, int), isi('a', int), isi(B(), A), isi(A(), B), isi(1, (str, int)), isi('magic', M), isi(1, M), isi([], (list, M))])
show('isi-bad', lambda: isi(1, 5))
show('isi-boom', lambda: isi(Boom(), int))
show('isi-boom2', lambda: isi(Boom(), (str, A)))
real_isinstance = builtins.isinstance
builtins.isinstance = lambda x, c: 'patched'
try:
    print(isi(1, int))
finally:
    builtins.isinstance = real_isinstance
print(isi(1, int))
def isi1(x): return isinstance(x)
show('isi1', lambda: isi1(1))
def isi3(x): return isinstance(x, int, str)
show('isi3', lambda: isi3(1))

# str / tuple
def st(x): return str(x)
class S(str): pass
class WithStr:
    def __str__(self): return 'with-str'
class BadStr:
    def __str__(self): return 5
for v in (1, 'a', S('x'), WithStr(), None, [1], b'q', 1.5, 10**20, True):
    print(repr(st(v)), end=' ')
print()
show('str-bad', lambda: st(BadStr()))
def tu(x): return tuple(x)
for v in ([1, 2], (3,), 'ab', range(3), {1: 2}, iter([4, 5]), set()):
    print(tu(v), end=' ')
print()
show('tuple-int', lambda: tu(5))
saved = builtins.str
builtins.str = lambda x: 'patched-str'
try: print(st(1))
finally: builtins.str = saved
print(st(1))
class mytuple(tuple): pass
def tu2(x): return tuple(x)
print(type(tu2(mytuple((1, 2)))))
tup = (1, 2)
print(tu(tup) is tup)
def st2(x): return str(x) is x
s = 'abc'
print(st2(s))

# builtin functions: O / FASTCALL / FASTCALL|KEYWORDS
def ab(x): return abs(x)
for v in (1, -2, -1.5, True, -10**30):
    print(ab(v), end=' ')
print()
show('abs-str', lambda: ab('x'))
show('abs-0', lambda: abs())
def mn(a, b): return min(a, b)
def mx(a, b): return max(a, b)
print(mn(1, 2), mx(1, 2), mn('a', 'b'), mx(1.5, 2))
show('min-bad', lambda: mn(1, 'a'))
def sq(x): return math.sqrt(x)
for v in (4, 2.25, 0):
    print(sq(v), end=' ')
print()
show('sqrt-neg', lambda: sq(-1))
show('sqrt-str', lambda: sq('x'))
def rp(x): return repr(x)
def ha(x): return hash(x)
def ch(x): return chr(x)
def od(x): return ord(x)
def cal(x): return callable(x)
def fmt(x, s): return format(x, s)
def gt(o, n): return getattr(o, n)
def gt3(o, n, d): return getattr(o, n, d)
for v in (1, "a", None, (1,)):
    print(rp(v), ha(v) == hash(v), cal(v), end=' | ')
print()
print(ch(65), od('a'), fmt(3.14159, '.2f'), gt(A(), '__class__'), gt3(A(), 'zz', 'dflt'))
show('chr-bad', lambda: ch(-1))
show('getattr-bad', lambda: gt(A(), 'nope'))
def srt(x): return sorted(x)
def srt_k(x): return sorted(x, key=abs)
print(srt([3, 1, 2]), srt_k([-3, 1, -2]))
show('sorted-bad', lambda: srt([1, 'a']))
# rebinding a builtin used by a warmed site
def use_abs(x): return abs(x)
for i in range(5): use_abs(-i)
real_abs = builtins.abs
builtins.abs = lambda x: 'my-abs'
try: print(use_abs(-1))
finally: builtins.abs = real_abs
print(use_abs(-1))

# method descriptors: O / NOARGS / FASTCALL / FASTCALL|KEYWORDS, subclass receivers
def up(s): return s.upper()
def sw(s, p): return s.startswith(p)
def jn(s, it): return s.join(it)
def ds(d, k): return d.get(k)
def ds2(d, k, v): return d.get(k, v)
def sa(s, v): return s.add(v)
def dsa(d, k, v): return d.setdefault(k, v)
class SS(str):
    def upper(self): return 'SS-upper'
class SS2(str): pass
class D(dict):
    def get(self, k, d=None): return 'D-get'
class D2(dict): pass
for rnd in range(3):
    print(up('a'), up(SS('a')), up(SS2('b')), sw('abc', 'a'), sw(SS2('abc'), 'b'), jn(',', ['a', 'b']), jn(SS2(','), ('x', 'y')))
    print(ds({1: 2}, 1), ds(D({1: 2}), 1), ds(D2({1: 2}), 1), ds2({}, 1, 'dflt'), ds(collections.OrderedDict({1: 5}), 1), ds(collections.defaultdict(int, {1: 7}), 1))
    s = set(); print(sa(s, 1), s)
    print(dsa({}, 1, 2), dsa(D2(), 1, 2))
show('upper-args', lambda: 'a'.upper(1))
show('startswith-none', lambda: sw('a', 5))
show('startswith-0', lambda: 'a'.startswith())
show('join-bad', lambda: jn(',', [1, 2]))
show('descr-wrongtype', lambda: str.upper(5))
show('descr-explicit', lambda: str.upper('x'))
show('descr-explicit2', lambda: str.join(',', ['a', 'b']))
show('list-append-explicit', lambda: list.append([1], 2))
def explicit(l, v): return list.append(l, v)
x = []
for i in range(5): explicit(x, i)
print(x)
show('explicit-bad', lambda: explicit(L2(), 1))
show('explicit-notlist', lambda: explicit(5, 1))
# split with keywords stays generic; FASTCALL|KEYWORDS positional
def spl(s): return s.split()
def spl1(s, p): return s.split(p)
def spl2(s, p, n): return s.split(p, n)
print(spl('a b c'), spl1('a,b', ','), spl2('a,b,c', ',', 1))
print('a,b'.split(sep=','), 'a b'.split(maxsplit=0))
show('split-bad', lambda: spl1('a', 5))
def enc(s): return s.encode()
def enc2(s, e): return s.encode(e)
print(enc('é'), enc2('é', 'latin-1'))
show('enc-bad', lambda: enc2('é', 'nope'))

# the same call site seeing different kinds
def site(f, *a): return f(*a)
def poly(f, x): return f(x)
for rnd in range(6):
    print([poly(f, [3, 1, 2]) for f in (len, sorted, list, tuple, str, repr, type, id.__class__.__name__.__len__ if False else bool)])
    print([poly(f, 5) for f in (abs, str, type, repr, lambda x: x + 1, int, float, bool)])
class Obj:
    def m(self, x): return ('py', x)
def poly2(o, x): return o.m(x)
class Native:
    def __init__(self): self.m = lambda x: ('lam', x)
for rnd in range(6):
    print(poly2(Obj(), 1), poly2(Native(), 2))
    l = []
    print(poly2(type('T', (), {'m': list.append})(), 1) if False else None)
# an object whose method is a list-like descriptor bound to another type
def poly3(o, x): return o.append(x)
for rnd in range(6):
    r = [poly3(o, rnd) for o in ([], collections.deque(), L2(), bytearray(), [], collections.deque())] if rnd == 0 else [poly3(o, rnd) for o in ([], collections.deque(), L2(), [])]
    print(r)
show('bytearray', lambda: poly3(bytearray(), 300))

# recursion error through native calls
def recur_isinstance(n):
    class RC(type):
        def __instancecheck__(cls, inst):
            return isinstance(inst, RC2) if False else recur(n)
    return RC
depth = [0]
class RecMeta(type):
    def __instancecheck__(cls, inst):
        depth[0] += 1
        return isinstance(inst, cls)
class Rec(metaclass=RecMeta): pass
show('isinstance-recursion', lambda: isinstance(1, Rec))
print(depth[0] > 10)
def recstr(o): return str(o)
class RecS:
    def __str__(self): return recstr(self)
show('str-recursion', lambda: recstr(RecS()))

# traceback line numbers through native calls
import traceback
def tb_site(l):
    return l.pop()
for i in range(3): tb_site([1])
try: tb_site([])
except IndexError: traceback.print_exc(file=sys.stdout)
def tb_site2(x):
    return isinstance(
        x,
        3)
for i in range(3):
    try: tb_site2(1)
    except TypeError: pass
try: tb_site2(1)
except TypeError: traceback.print_exc(file=sys.stdout)

# lifetime: cached identity-guarded callables
def lifetime():
    class X: pass
    x = X()
    r = weakref.ref(x)
    lst = [x]
    def f(l):
        l.append(None)
        return isinstance(l, list)
    for i in range(10): f([])
    del lst, x
    gc.collect()
    return r() is None
print(lifetime())

# KeyboardInterrupt-like pending: signal handler during native loop
import signal
hits = []
def handler(sig, frm): hits.append(sig)
signal.signal(signal.SIGUSR1, handler)
def loop_native():
    l = []
    for i in range(1000):
        l.append(i)
        if i == 500:
            signal.raise_signal(signal.SIGUSR1)
        l.pop()
    return len(l)
print(loop_native(), hits)
def loop_native2():
    s = 0
    for i in range(300):
        s += len(str(i))
        if i == 200:
            signal.raise_signal(signal.SIGUSR1)
        s += abs(-i)
    return s
print(loop_native2(), len(hits))
`)
}
