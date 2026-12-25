package vm

import "testing"

// TestDescriptorsReadInEvalFast has static methods, class methods and the fields of
// named tuples, which evalFast reads from the descriptor that the cache of the
// instruction holds: replaced, hidden by the instance, of several types, and of kinds
// that it does not read.
func TestDescriptorsReadInEvalFast(t *testing.T) {
	t.Parallel()
	checkSameAsCPython(t, `
import collections, functools, sys
class C:
    def __init__(self, **kw):
        self.x = 1
        for k, v in kw.items(): setattr(self, k, v) # without a dict of the instance
    @staticmethod
    def sm(a=0): return 'sm', a
    @classmethod
    def cm(cls, a=0): return 'cm', cls.__name__, a
    sb = staticmethod(len)
    cb = classmethod(len)
    cp = classmethod(functools.partial(lambda *args: ('cp', len(args))))
    ct = classmethod(type)
    sn = staticmethod(None)
class D(C): pass
class E(C):
    __slots__ = 'y',
class S:
    __slots__ = 'x',
    sm = C.__dict__['sm']; cm = C.__dict__['cm']; sb = C.__dict__['sb']; cb = C.__dict__['cb']; cp = C.__dict__['cp']; ct = C.__dict__['ct']; sn = C.__dict__['sn']
class L(list):
    sm = C.__dict__['sm']; cm = C.__dict__['cm']
def name(f, *args):
    try: return f(*args)
    except Exception as e: return type(e).__name__, str(e)
def sites():
    # Functions of their own have caches of their own.
    d = {}
    exec('''
def sm(o): return o.sm(1)
def cm(o): return o.cm(2)
def sm0(o): return o.sm
def cm0(o): f = o.cm; return f.__name__, getattr(f, '__self__', None).__class__.__name__, f(3)
def sb(o): return o.sb('abc')
def cb(o): return o.cb()
def cp(o): return o.cp(1)
def ct(o): return o.ct()
def sn(o): return o.sn, o.sn()
def ty(o): return type(o.sm).__name__, type(o.cm).__name__
def kw(o): return o.sm(a=1), o.cm(a=2), o.sm(*[3]), o.cm(*[4])
''', d)
    return [d[n] for n in ('sm', 'cm', 'sm0', 'cm0', 'sb', 'cb', 'cp', 'ct', 'sn', 'ty', 'kw')]
def text(v): return v.__qualname__ if hasattr(v, '__qualname__') else repr(v)
for objects in [C()], [D()], [S()], [E()], [L()], [C(), D()], [C(), S(), D(), E(), L()], [C(), C(y=1), C(z=1), C(y=1, z=2)]:
    for f in sites():
        r = [text(name(f, o)) for i in range(40) for o in objects]
        print(f.__name__, len(objects), r[:len(objects)], len(set(r)), r[:len(objects)] == r[-len(objects):])

# What the instance has hides the descriptor, before and after.
for f in sites()[:4]:
    o, r = C(), []
    for i in range(60):
        if i == 30: o.sm = o.cm = lambda a=0: ('own', a)
        if i == 45: del o.sm, o.cm
        if i == 50: o = C(cm=lambda a=0: ('other', a), sm=lambda a=0: ('other', a))
        r.append(text(name(f, o))[:14])
    print(f.__name__, [(i, v) for i, v in enumerate(r) if i == 0 or r[i - 1] != v])
    o, r = C(), []
    for i in range(60):
        if i == 20: o.__dict__['sm'] = o.__dict__['cm'] = lambda a=0: ('dict', a)
        if i == 40: o.__class__ = D; o.__dict__.clear()
        r.append(text(name(f, o))[:14])
    print(f.__name__, [(i, v) for i, v in enumerate(r) if i == 0 or r[i - 1] != v])

# __init__ gives the descriptor another callable without a change of the class.
for f in sites()[:4] + sites()[-1:]:
    class R:
        @staticmethod
        def sm(a=0): return 'one', a
        @classmethod
        def cm(cls, a=0): return 'one', a
    o, r = R(), []
    for i in range(80):
        if i == 20:
            R.__dict__['sm'].__init__(lambda a=0: ('two', a)); R.__dict__['cm'].__init__(lambda cls, a=0: ('two', cls.__name__, a))
        if i == 40: R.__dict__['sm'].__init__(repr); R.__dict__['cm'].__init__(functools.partial(lambda *a, **k: ('part', len(a))))
        if i == 60: R.sm = lambda self, a=0: ('class', a); R.cm = 5
        v = name(f, o); r.append(v if not callable(v) else name(v, 1))
    print(f.__name__, [(i, v) for i, v in enumerate(r) if i == 0 or r[i - 1] != v])

# The frames of the calls, and an error in them.
def where():
    f = sys._getframe(1); return f.f_code.co_name, sorted(f.f_locals)
class F:
    @classmethod
    def make(cls, n): return cls.make(n - 1) if n else (where(), cls.__name__)
    @staticmethod
    def fails(n): return n / 0
    @classmethod
    def gen(cls, n):
        for i in range(n): yield cls.__name__, i
class G(F): pass
def frames(o):
    r = [o.make(3) for _ in range(20)][-1]
    try: o.fails(1)
    except ZeroDivisionError as e: r += (e.__traceback__.tb_next.tb_frame.f_code.co_name,)
    return r, list(o.gen(2))
for o in F(), G(), F(): print(frames(o))

# Fields of named tuples.
NT = collections.namedtuple('NT', 'a b')
class Sub(NT):
    c = NT.__dict__['a']
    def m(self): return self.a, self.b, self.c
class With(NT): __slots__ = ()
class NotATuple: a = NT.__dict__['a']; b = NT.__dict__['b']
Other = collections.namedtuple('Other', 'b a')
def a(o): return o.a
def b(o): return o.b
def call(o): return o.a(1)
def new():
    d = {}; exec('def a(o): return o.a\ndef b(o): return o.b\ndef call(o): return o.a(1)', d); return d['a'], d['b'], d['call']
short = tuple.__new__(NT, (1,)); empty = tuple.__new__(NT)
objects = NT(1, 2), Sub(3, 4), With(5, 6), Other(7, 8), short, empty, NotATuple(), NT(len, abs), NT, Sub
for k in range(1, len(objects) + 1):
    for f in new():
        r = [name(f, o) if o not in (NT, Sub) else type(name(f, o)).__name__ for i in range(30) for o in objects[k - 1:] + objects[:k - 1]]
        print(k, f.__name__, r[-len(objects):])
print([Sub(1, 2).m() for _ in range(9)][-1])
s = Sub(1, 2)
for i in range(40):
    if i == 20: Sub.a = property(lambda self: 'property')
    if i == 30: Sub.a = 'plain'
    print(a(s), end=' ')
s.b2 = 3; print(s.b2, b(s))

# Attributes that only __getattr__ has.
class W:
    def __init__(self): self.w = 1
    def __getattr__(self, name):
        if name == 'no': raise AttributeError('no')
        return name
def zz(o): return o.zz, o.w, o.zz.upper()
def no(o): return o.no
w, r = W(), []
for i in range(300):
    if i == 100: w.zz = 'own'
    if i == 200: del w.zz
    if i == 250: W.zz = 'class'
    r.append((zz(w), name(no, w)))
print([(i, v) for i, v in enumerate(r) if i == 0 or r[i - 1] != v])
print('end')
`)
}
