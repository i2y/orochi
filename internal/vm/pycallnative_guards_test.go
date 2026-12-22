package vm

import "testing"

// Differential tests of the identity and type guards of the adaptive calls of
// C functions and methods.

// TestNativeCallRebindingSameAsCPython rebinds isinstance, type, str and tuple,
// calls through list subclasses and metaclasses, applies method descriptors to
// subclass instances, and checks errors, tracebacks, signals handled after a
// call and the recursion limit through C functions.
func TestNativeCallRebindingSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys, gc, weakref, builtins, signal, collections, array
def rep(f, n=8):
    out = []
    for i in range(n):
        try:
            out.append(f(i))
        except BaseException as e:
            out.append((e.__class__.__name__, str(e)))
    return out

# isinstance
def isi(x, c): return isinstance(x, c)
class A: pass
class B(A): pass
class M(type):
    def __instancecheck__(cls, inst):
        return inst == 'magic'
class Mc(metaclass=M): pass
class Boom(type):
    def __instancecheck__(cls, inst): raise ZeroDivisionError('boom')
class Bc(metaclass=Boom): pass
def t_isinstance():
    print([isi(B(), A) for _ in range(5)], [isi(1, A) for _ in range(5)])
    print([isi('magic', Mc) for _ in range(3)], [isi('no', Mc) for _ in range(3)])
    print(rep(lambda i: isi(1, Bc), 3))
    print(rep(lambda i: isi(1, 5), 3), rep(lambda i: isi(1, (int, 5)), 3), rep(lambda i: isi(1, (str, (int,))), 3), rep(lambda i: isi(1, int | str), 3))
    print(rep(lambda i: isi(1), 3), rep(lambda i: isinstance(1, int, 3), 3))
    xs = [B(), 1, 'a', None, B()] * 3
    print([isi(x, (A, int)) for x in xs])
    def site(x): return isinstance(x, A)
    print([site(B()) for _ in range(5)])
    # rebinding
    g = globals()
    old = g.get('isinstance')
    g['isinstance'] = lambda x, c: 'shadowed'
    print([site(B()) for _ in range(3)])
    del g['isinstance']
    print([site(B()) for _ in range(3)])
    builtins.isinstance, saved = (lambda x, c: 'patched'), builtins.isinstance
    print([site(B()) for _ in range(3)])
    builtins.isinstance = saved
    print([site(B()) for _ in range(3)])
    # class __class__ trick
    class Liar:
        __class__ = property(lambda s: A)
    print(isi(Liar(), A), type(Liar()) is Liar)
t_isinstance()

# type(x)
def ty(x): return type(x)
def t_type():
    class P:
        @property
        def __class__(self): return int
    objs = [1, 'a', None, A(), B(), P(), type, M, 1.5]
    for _ in range(4):
        r = [ty(o) for o in objs]
    print(r)
    print(rep(lambda i: type(), 2), rep(lambda i: type(1, 2), 2), rep(lambda i: type('X', (), {}).__name__, 2))
    def site(x): return type(x)
    print([site(i) for i in range(3)])
    g = globals()
    g['type'] = M
    try:
        print(rep(lambda i: site('Q'), 3))
    finally:
        del g['type']
    class Sub(type): pass
    g['type'] = Sub
    try:
        print([site(5) for _ in range(3)])
    except Exception as e: print(e.__class__.__name__, e)
    finally:
        del g['type']
    print([site(i) for i in range(3)])
    class CallMeta(type):
        def __call__(cls, *a): return ('called', a)
    class WithCall(metaclass=CallMeta): pass
    def mk(x): return WithCall(x)
    print([mk(i) for i in range(5)])
t_type()

# list.append
def t_append():
    def app(l, x): l.append(x)
    l = []
    for i in range(1000): app(l, i)
    print(len(l), l[:3], l[-3:])
    class LA(list):
        def append(self, x): super().append(x * 2)
    la = LA()
    for i in range(5): app(la, i)
    print(la)
    class LB(list): pass
    lb = LB()
    for i in range(5): app(lb, i)
    print(lb, type(lb))
    mixed = [[], LA(), LB(), collections.deque(), bytearray(), [], LA(), LB()]
    for m in mixed:
        for i in range(3):
            try: app(m, i if not isinstance(m, bytearray) else i)
            except Exception as e: print(type(e).__name__, e)
    print(mixed)
    print(rep(lambda i: list.append([], 1), 2), rep(lambda i: list.append(), 2), rep(lambda i: [].append(), 2), rep(lambda i: [].append(1, 2), 2))
    ul = []
    for i in range(10): list.append(ul, i)
    print(ul)
    # append to list while iterating
    r = [0]
    for x in r:
        if len(r) < 10: r.append(x + 1)
    print(r)
    # append from several types at one site
    class Box:
        def __init__(s): s.items = []
        def append(s, x): s.items.append(('box', x))
    bx = Box()
    for target in [[], bx, [], bx, [], bx, []]:
        app(target, 1)
    print(bx.items)
    # __class__ assign
    class L1(list): pass
    class L2(list):
        def append(self, x): super().append(-x)
    o = L1()
    for i in range(4): app(o, i)
    o.__class__ = L2
    for i in range(4): app(o, i)
    print(o)
    # shadowed method on instance of subclass via __dict__?
    class L3(list): pass
    o3 = L3(); o3.append = lambda x: print('inst attr', x)
    for i in range(3): app(o3, i)
    # result
    def r(l): return l.append(3)
    print([r([]) for _ in range(5)])
t_append()

# METH_O / NOARGS / FAST descriptors, builtins
def t_descr():
    def f(o, a): return o.join(a)
    print([f(',', ['a', 'b']) for _ in range(4)])
    class S(str): pass
    print([f(S(','), ['a', 'b']) for _ in range(4)], rep(lambda i: f(',', [1]), 2), rep(lambda i: f(',', 5), 2))
    def up(s): return s.upper()
    print([up('abc') for _ in range(4)], [up(S('abc')) for _ in range(4)], rep(lambda i: str.upper(), 2), rep(lambda i: str.upper(5), 2), rep(lambda i: str.upper('a', 'b'), 2))
    def pop(l): return l.pop()
    print(rep(lambda i: pop([1, 2, 3]), 4), rep(lambda i: pop([]), 2))
    def get(d, k): return d.get(k)
    print([get({'a': 1}, 'a') for _ in range(4)], [get(collections.OrderedDict(a=2), 'a') for _ in range(4)], [get(collections.defaultdict(int), 'q') for _ in range(4)])
    def sp(s): return s.split(',')
    print([sp('a,b') for _ in range(4)], [sp(S('a,b')) for _ in range(3)], rep(lambda i: sp(5), 2))
    def ba(b): return b.hex()
    print([ba(b'ab') for _ in range(4)], [ba(bytearray(b'ab')) for _ in range(4)])
    def bl(x): return bin(x)
    print([bl(5) for _ in range(4)], rep(lambda i: bl('s'), 2))
    def ab(x): return abs(x)
    print([ab(-i) for i in range(5)], rep(lambda i: ab('x'), 2), rep(lambda i: ab(), 2), rep(lambda i: ab(1, 2), 2))
    def sa(l): return sorted(l)
    print([sa([3, 1, 2]) for _ in range(4)], rep(lambda i: sa(5), 2), rep(lambda i: sa([1, 'a']), 2))
    def mx(a, b): return max(a, b)
    print([mx(i, 3) for i in range(5)], rep(lambda i: mx('a', 1), 2))
    def nx(it): return next(it)
    print([nx(iter([1, 2, 3, 4])) for _ in range(4)], rep(lambda i: nx(iter([])), 2), rep(lambda i: nx(5), 2))
    def ga(o, n): return getattr(o, n)
    print([ga(A(), '__class__') for _ in range(4)], rep(lambda i: ga(A(), 'zzz'), 2))
    def rp(x): return repr(x)
    print([rp([1, 2]) for _ in range(4)], [rp(A) for _ in range(2)])
    def ln(x): return len(x)
    print([ln([1]) for _ in range(4)], rep(lambda i: ln(5), 2), rep(lambda i: ln(), 2))
    def st(x): return str(x)
    class BadStr:
        def __str__(s): return 5
    class ReprOnly:
        def __repr__(s): return 'RO'
    class RaiseStr:
        def __str__(s): raise KeyError('ks')
    s = 'hello'
    print([st(1) for _ in range(4)], [st(ReprOnly()) for _ in range(4)], rep(lambda i: st(BadStr()), 2), rep(lambda i: st(RaiseStr()), 2), st(s) is s, st(S('x')) == 'x', type(st(S('x'))))
    print(rep(lambda i: str(1, 2), 2), rep(lambda i: str(), 2), rep(lambda i: str(b'x', 'ascii'), 2))
    class I2(int):
        def __str__(s): return 'I2!'
    class I3(int): pass
    print([st(-5) for _ in range(4)], [st(10 ** 30) for _ in range(4)], [st(True) for _ in range(4)], [st(I2(3)) for _ in range(4)], [st(I3(3)) for _ in range(4)], st(0))
    print(rep(lambda i: st(10 ** 5000), 3), [len(st(10 ** 4000)) for _ in range(3)])
    def tp(x): return tuple(x)
    t = (1, 2)
    print([tp([1, 2]) for _ in range(4)], tp(t) is t, [tp(range(3)) for _ in range(3)], tp('ab'), rep(lambda i: tp(5), 2), rep(lambda i: tp((x for x in 'ab')), 2), rep(lambda i: tuple(), 2), rep(lambda i: tuple(1, 2), 2))
    class T2(tuple): pass
    print(tp(T2((1, 2))), type(tp(T2((1, 2)))))
    g = globals()
    g['str'] = lambda x: 'strshadow'
    print([st(1) for _ in range(3)])
    del g['str']
    g['tuple'] = lambda x: 'tupleshadow'
    print([tp(1) for _ in range(3)])
    del g['tuple']
    print([st(1) for _ in range(3)], [tp([1]) for _ in range(3)])
t_descr()

# exceptions' tracebacks through natives
def t_tb():
    def deep():
        x = {}
        return x.pop(
            'missing')
    for _ in range(3):
        try: deep()
        except KeyError as e:
            import traceback
            print([f.lineno for f in traceback.extract_tb(e.__traceback__)])
    def deep2(l):
        return (l.index(
            9))
    for _ in range(3):
        try: deep2([1])
        except ValueError as e:
            print([f.lineno for f in traceback.extract_tb(e.__traceback__)], e)
t_tb()

# signals through natives
def t_signal():
    if not hasattr(signal, 'SIGUSR1'):
        return
    got = []
    def h(sig, fr):
        got.append((sig, fr.f_lineno - fr.f_code.co_firstlineno))
        raise KeyError('from handler')
    old = signal.signal(signal.SIGUSR1, h)
    def trigger():
        for i in range(3):
            try:
                signal.raise_signal(signal.SIGUSR1)
                got.append('after-no')
            except KeyError as e:
                got.append(('caught', i))
    trigger()
    def h2(sig, fr): got.append('h2')
    signal.signal(signal.SIGUSR1, h2)
    def trigger2():
        l = []
        for i in range(3):
            signal.raise_signal(signal.SIGUSR1)
            l.append(i)
        return l
    print(trigger2())
    signal.signal(signal.SIGUSR1, old)
    print(got)
t_signal()

# getframe inside natives
def t_frame():
    def f():
        return sys._getframe(0).f_lineno - sys._getframe(0).f_code.co_firstlineno
    def g():
        return (sys._getframe(1).f_lineno -
                sys._getframe(1).f_code.co_firstlineno)
    print([f() for _ in range(3)], [g() for _ in range(3)])
t_frame()

# deep C recursion through natives
def t_crec():
    a = []
    for _ in range(100000): a = [a]
    # C recurses as deep as the stack is large, orochi to a fixed depth.
    try: repr(a)
    except RecursionError: pass
    d = {}
    cur = d
    for _ in range(100000):
        n = {}; cur['x'] = n; cur = n
    try: str(d)
    except RecursionError: pass
    class R:
        def __repr__(s): return repr(s)
    try: repr(R())
    except RecursionError as e: print('RecursionError', e)
    class Q:
        def __str__(s): return str(s)
    try: str(Q())
    except RecursionError as e: print('RecursionError', e)
    class H:
        def __hash__(s): return hash(s)
    try: hash(H())
    except RecursionError as e: print('RecursionError', e)
    del a, d, cur
t_crec()
`)
}
