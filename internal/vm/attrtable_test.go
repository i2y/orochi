package vm

import "testing"

// attrSites has functions with one instruction each that loads, calls or stores an
// attribute, made anew by sites(), and use(), which runs them for a list of objects
// and prints what each gives.
const attrSites = `
import sys
def sites():
    d = {}
    exec('''
def load(o): return o.v
def call(o): return o.v()
def store(o, x): o.v = x
def loads(l):
    r = []
    for o in l:
        try: r.append(o.v)
        except Exception as e: r.append((type(e).__name__, str(e)))
    return r
def calls(l):
    r = []
    for o in l:
        try: r.append(o.v())
        except Exception as e: r.append((type(e).__name__, str(e)))
    return r
''', d)
    return d
D = sites()
def show(x):
    if type(x) is list: return [show(i) for i in x]
    if type(x) is tuple: return tuple(show(i) for i in x)
    if type(x) in (int, str, bool, type(None)): return x
    return type(x).__name__
def use(title, objs, turns=1, d=None):
    d = d or D
    objs = list(objs)
    last = None
    for i in range(turns):
        now = show(d['loads'](objs)), show(d['calls'](objs))
        if now != last: print(title, i, *now)
        last = now
def warm(objs, d=None):
    d = d or D
    for i in range(300): d['loads'](objs); d['calls'](objs)
def plain(i):
    class T:
        def __init__(self): self.v = i
    T.__name__ = T.__qualname__ = 'T%d' % i
    return T
`

// TestAttributesOfClassesWithGetattr loads attributes of classes with a
// __getattr__, whose sites have caches, and changes what the caches rest on.
func TestAttributesOfClassesWithGetattr(t *testing.T) {
	for _, test := range []struct{ name, src string }{
		{"kinds of attributes", `
class Base:
    def __getattr__(self, name):
        log.append(name)
        if name == 'v': return lambda: 'from getattr'
        raise AttributeError('no ' + name)
log = []
class InDict(Base):
    def __init__(self): self.v = lambda: 'dict'
class Method(Base):
    def v(self): return 'method'
class ClassValue(Base):
    v = 7
class Prop(Base):
    @property
    def v(self): return lambda: 'property'
class PropRaises(Base):
    @property
    def v(self): raise AttributeError('in the property')
class PropRaisesOther(Base):
    @property
    def v(self): raise KeyError('in the property')
class Slot(Base):
    __slots__ = 'v',
    def __init__(self, x=None):
        if x: self.v = x
class Static(Base):
    v = staticmethod(lambda: 'static')
class ClassM(Base):
    @classmethod
    def v(cls): return cls.__name__
class Desc:
    def __init__(self, exc=None): self.exc = exc
    def __get__(self, obj, cls):
        if self.exc: raise self.exc
        return lambda: 'desc'
class DescOK(Base): v = Desc()
class DescRaises(Base): v = Desc(AttributeError('desc'))
class Missing(Base): pass
class Named(Base, int): pass
class ShadowedMethod(Method):
    def __init__(self): self.v = lambda: 'shadow'
kinds = [InDict(), Method(), ClassValue(), Prop(), PropRaises(), PropRaisesOther(), Slot(lambda: 'slot'), Slot(), Static(), ClassM(), DescOK(), DescRaises(), Missing(), Named(3), ShadowedMethod()]
for o in kinds:
    d = sites()
    use(type(o).__name__, [o] * 5, 200, d)
    print(len(log)); log.clear()
    use('others', kinds, 3, d)
    print(len(log)); log.clear()
use('all', kinds, 300)
print(len(log))
`},
		{"slot set and deleted", `
class S:
    __slots__ = 'v',
    def __getattr__(self, name): return lambda: 'hook ' + name
s, d = S(), sites()
for i in range(100):
    use('unset', [s], 1, d) if i < 2 else warm([s], d) if i == 2 else None
    s.v = lambda: i
    r = show(d['load'](s)), d['call'](s)
    del s.v
    r += d['call'](s),
    if i in (0, 1, 50, 99): print(i, r)
`},
		{"the hook comes, changes and goes", `
class Base: pass
class A(Base):
    def __init__(self): self.v = 1
class B(Base):
    def v(self): return 'B.v'
class C(Base): pass
objs = [A(), B(), C()]
warm(objs); use('none', objs)
for cls in Base, C, A:
    cls.__getattr__ = lambda self, name: (lambda: 'one')
    use('one', objs, 100); warm(objs)
    cls.__getattr__ = lambda self, name: (lambda: 'two')
    use('two', objs, 100); warm(objs)
    del cls.__getattr__
    use('gone', objs, 100); warm(objs)
# __getattribute__ in Python, alone and with __getattr__
def ga(self, name):
    if name == 'v': raise AttributeError('hidden')
    return object.__getattribute__(self, name)
for cls in Base, A, B:
    cls.__getattribute__ = ga
    use('getattribute', objs, 100); warm(objs)
    cls.__getattr__ = lambda self, name: (lambda: 'both')
    use('both', objs, 100); warm(objs)
    del cls.__getattribute__
    use('getattr alone', objs, 100); warm(objs)
    cls.__getattribute__ = object.__getattribute__
    use('the default', objs, 100); warm(objs)
    del cls.__getattribute__, cls.__getattr__
    use('neither', objs, 100)
`},
		{"the instance and the class change", `
class H:
    def __getattr__(self, name): return lambda: 'hook'
class A(H): pass
a = A(); d = sites()
for i in range(3):
    warm([a], d); use('hook', [a], 2, d)
    a.v = lambda: 'inst'
    warm([a], d); use('inst', [a], 2, d)
    A.v = lambda self: 'class'
    warm([a], d); use('both', [a], 2, d)
    A.v = property(lambda self: lambda: 'prop')
    warm([a], d); use('prop', [a], 2, d)
    A.v = 3
    warm([a], d); use('value', [a], 2, d)
    del a.v
    warm([a], d); use('value alone', [a], 2, d)
    a.__dict__
    warm([a], d); use('with a dict', [a], 2, d)
    a.__dict__['v'] = lambda: 'in dict'
    warm([a], d); use('in the dict', [a], 2, d)
    del a.v, A.v
class Z(H):
    v = 'Z'
z = Z(); warm([z], d); use('Z', [z], 2, d)
z.__class__ = A
use('now A', [z], 5, d)
`},
		{"the hook raises and recurses", `
class R:
    def __getattr__(self, name): return self.v
r = R(); d = sites()
for i in range(20):
    try: d['load'](r)
    except RecursionError as e: x = str(e)
print(x)
r.v = 5
warm([r], d); use('set', [r], 2, d)
del r.v
try: d['load'](r)
except RecursionError as e: print(e)
class E:
    def __getattr__(self, name): raise KeyError(name)
use('KeyError', [E()], 50, sites())
`},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			checkSameAsCPython(t, attrSites+test.src+"print('end')\n")
		})
	}
}

// TestAttributesAtSitesWithManyTypes uses each instruction for more types than its
// cache has entries (attrTable), while the classes and the instances change.
func TestAttributesAtSitesWithManyTypes(t *testing.T) {
	for _, test := range []struct{ name, src string }{
		{"loads and calls", `
def kind(k, i):
    class T: pass
    T.__name__ = T.__qualname__ = 'T%d_%d' % (k, i)
    if k == 0: T.__init__ = lambda self: setattr(self, 'v', i)
    elif k == 1: T.v = lambda self: i
    elif k == 2: T.v = i
    elif k == 3: T.v = property(lambda self: i)
    elif k == 4: T.v = staticmethod(lambda: i)
    elif k == 5: T.__getattr__ = lambda self, name: i
    elif k == 6:
        class T:
            __slots__ = 'v',
            def __init__(self): self.v = i
    elif k == 7: T.v = classmethod(lambda cls: i)
    elif k == 8:
        class T(dict): v = dict.get
    elif k == 9:
        T.v = T()
    return T
classes = [kind(k, i) for i in range(7) for k in range(10)]
objs = [c() for c in classes]
use('all', objs, 200)
use('classes', classes, 100)
import random
random.seed(5)
for step in range(300):
    i = random.randrange(len(classes))
    c, o = classes[i], objs[i]
    what = random.randrange(8)
    try:
        if what == 0: c.v = step
        elif what == 1: c.v = lambda self, step=step: step
        elif what == 2: del c.v
        elif what == 3: o.v = step
        elif what == 4: del o.v
        elif what == 5: o.__dict__['v'] = step
        elif what == 6: c.v = property(lambda self, step=step: step)
        else: objs[i] = c()
    except (AttributeError, TypeError) as e: pass
    use(step, objs)
`},
		{"stores", `
def kind(k, i):
    class T: pass
    T.__name__ = T.__qualname__ = 'T%d_%d' % (k, i)
    if k == 0: T.__init__ = lambda self: setattr(self, 'v', i)
    elif k == 1: T.__init__ = lambda self: setattr(self, 'w', i)
    elif k == 2:
        class T: __slots__ = 'v',
    elif k == 3: T.v = property(lambda self: 1, lambda self, x: log.append((i, x)))
    elif k == 4: T.v = property(lambda self: 1)
    elif k == 5: T.__setattr__ = lambda self, name, x: log.append((name, i, x))
    elif k == 6:
        class T: __slots__ = ()
    elif k == 7: T.v = 4
    return T
log = []
classes = [kind(k, i) for i in range(6) for k in range(8)]
def stores(objs, x, store=D['store']):
    r = []
    for o in objs:
        try: store(o, x)
        except Exception as e: r.append((type(e).__name__, str(e)))
        r.append(getattr(o, 'v', 'none'))
    return r
objs = [c() for c in classes]
for i in range(60):
    r = stores(objs, i)
    if i % 20 == 0: print(r, log)
    log.clear()
    r = stores([c() for c in classes], i)
    if i % 20 == 0: print(r, log)
    log.clear()
for i, c in enumerate(classes):
    if i % 5 == 0: c.v = property(lambda self: 'p', lambda self, x: log.append(x))
    elif i % 5 == 1: c.__setattr__ = lambda self, name, x: log.append(name)
    elif i % 5 == 2: objs[i].__dict__ if hasattr(objs[i], '__dict__') else None
    elif i % 5 == 3 and hasattr(objs[i], '__dict__'): objs[i].__class__ = classes[0] if hasattr(classes[0](), '__dict__') else c
    print(i, stores(objs, i), log); log.clear()
    print(i, [getattr(o, '__dict__', None) for o in objs])
`},
		{"shapes of one type", `
class T: pass
def make(n):
    o = T()
    for i in range(n): setattr(o, 'a%d' % i, i)
    if n % 3: o.v = n
    return o
T.v = lambda self: len(self.__dict__)
objs = [make(n) for n in range(40)]
use('shapes', objs, 100)
T.v = 3
use('value', objs, 100)
del T.v
use('without', objs, 100)
`},
		{"attributes of classes", `
class M(type):
    @property
    def v(cls): return 'property of the metaclass'
class N(type):
    v = 'value of the metaclass'
def load(d, name):
    ns = {}
    exec(f'def f(l):\n return [getattr(c, "zz", None) or c.{name} for c in l]\ndef g(l):\n r = []\n for c in l: r.append(c.{name})\n return r', ns)
    return ns['g']
classes = [type('C%d' % i, (), {'v': i}) for i in range(9)] + [M('MC%d' % i, (), {'v': i}) for i in range(6)] + [N('NC%d' % i, (), {}) for i in range(6)] + [int, str, type, object, M, N]
for name in ('__name__', '__qualname__', '__module__', '__mro__', '__bases__', '__base__', '__flags__', '__basicsize__', '__class__', '__doc__', '__dictoffset__'):
    g = load(None, name)
    for i in range(80): r = g(classes)
    print(name, r)
    for c in classes[:3]:
        g1 = load(None, name)
        for i in range(80): r = g1([c])
    print(r)
g = load(None, '__dict__')
for i in range(80): r = g(classes[:21])
print([sorted(k for k in d if k != '__static_attributes__' and k != '__firstlineno__') for d in r])
d = sites()
use('v', [c for c in classes if hasattr(c, 'v')], 100, d)
names = load(None, '__name__')
for i in range(100): names(classes)
classes[2].__name__ = 'Renamed'; classes[10].__name__ = 'Renamed too'
print(names(classes))
M.__name__ = 'Meta'; M.v = 'now a value'
use('v', [c for c in classes if hasattr(c, 'v')], 100, d)
print(names(classes))
class Late(type): pass
late = Late('late', (), {})
for i in range(100): names([late])
Late.__name__ = property(lambda cls: 'by the metaclass')
print(names([late]), names([Late]) if False else '')
del Late.__name__
print(names([late]))
`},
		{"classes come and go", `
import gc
def turn(n):
    r = []
    for i in range(n):
        T = plain(i)
        o = T()
        r.append((D['load'](o), D['loads']([o, o, T(), T])[0]))
        D['store'](o, -i)
        r.append(D['load'](o))
    return r
for i in range(5):
    r = turn(400)
    print(r == turn(400), r[:5], r[-3:])
    gc.collect()
`},
		{"__class__", `
exec("""
def cls(o): return o.__class__
def new(o): return o.__class__()
""")
class A: pass
class B: __slots__ = ()
class C:
    @property
    def __class__(self): return int
class D(C): pass
class E: __class__ = str
class F(int): pass
class G:
    def __getattr__(self, name): return name
class H:
    def __getattribute__(self, name): return dict
class M(type): pass
class N(metaclass=M): pass
objs = [A(), B(), C(), D(), E(), F(), G(), H(), N(), 5, 'x', None, [], N, M, A, len, sys]
def both(o):
    r = [cls(o).__name__ if type(cls(o)) in (type, M) else cls(o)]
    try: r.append(type(new(o)).__name__)
    except Exception as e: r.append(type(e).__name__)
    return r
for o in objs:
    for i in range(50): r = both(o)
    print(r)
for i in range(50): r = [both(o) for o in objs]
print(r)
a = objs[0]
for i in range(50): both(a)
a.__class__ = type('Other', (), {})
print(both(a))
type(a).__class__ = property(lambda self: float)
print(both(a), both(objs[0]))
del type(a).__class__
print(both(a))
a.__dict__['__class__'] = 7
print(both(a))
`},
		{"values of classes of Python", `
class V:
    def __init__(self, n): self.n = n
    def __call__(self, *args): return self.n, len(args)
class W(V): pass
def get(self, obj, cls=None): return lambda: ('got', self.n)
def classes(): return [type('K%d' % i, (), {'v': (V if i % 2 else W)(i)}) for i in range(7)]
def slotted():
    class S:
        __slots__ = 'other',
        v = W(9)
    return S
for turn in range(3):
    cs = classes() + [slotted()]
    objs = [c() for c in cs]
    for o in objs:
        d = sites(); warm([o], d); use('one', [o], 2, d)
    d = sites()
    for change in ('objs[6].v = 7', 'objs[5].__dict__["v"] = 8', 'V.__set__ = lambda self, obj, x: None; V.__get__ = get', 'del V.__get__, V.__set__',
                   'del objs[6].v', 'del objs[5].v', 'W.__get__ = get', 'del W.__get__', 'V.__get__ = get', 'V.__set__ = lambda self, obj, x: None', 'objs[1].__dict__["v"] = 5',
                   'del V.__get__', 'del V.__set__', 'objs[2].v = 6', 'del objs[2].v', 'cs[3].v.__class__ = W', 'W.__get__ = get', 'W.n = 1', 'del W.__get__, W.n',
                   'cs[4].v = 8', 'cs[5].v = V(3)', 'objs[0].__class__ = cs[6]', 'W.__bases__ = (type("X", (V,), {"__get__": get}),)', 'W.__bases__ = (V,)'):
        warm(objs, d); use('before ' + change, objs, 2, d)
        exec(change)
        use('after ' + change, objs, 2, d)
`},
		{"values behind attributes of instances", `
import functools, enum
class State(enum.Enum):
    ANY = 1; NEW = 2
class Lazy:
    def __init__(self, f): self.f = f; self.name = f.__name__
    def __get__(self, obj, cls=None):
        if obj is None: return 'lazy ' + self.name
        r = obj.__dict__[self.name] = self.f(obj)
        return r
class Plain:
    def __call__(self): return 'plain called'
    def __repr__(self): return 'Plain()'
class PlainToo(Plain): pass
def getter(self, obj, cls=None): return lambda: 'got'
def setter(self, obj, value): obj.__dict__['set'] = value
def deleter(self, obj): pass
def classes(hook):
    r = []
    for kind in range(3):
        ns = {'v': [Lazy(lambda self: (lambda: 'v')), PlainToo(), State.ANY][kind], 'n': 0}
        if hook: ns['__getattr__'] = lambda self, name: (lambda: 'hook ' + name)
        class C:
            @functools.cached_property
            def cached(self): return lambda: 'cached'
        if kind == 0: C.v = Lazy(lambda self: (lambda: 'v')); C.v.name = 'v'
        else: C.v = ns['v']
        if hook: C.__getattr__ = ns['__getattr__']
        r.append(C)
    return r
def show(what, objs, ds):
    print(what)
    for i, (o, d) in enumerate(zip(objs, ds)):
        for turn in range(12):
            r = []
            for f in 'load', 'call':
                try: x = d[f](o); r.append(x() if callable(x) and not isinstance(x, Plain) else str(x))
                except Exception as e: r.append((type(e).__name__, str(e)))
        print(i, r, sorted(k for k in o.__dict__))
def stores(objs, ds, x):
    for o, d in zip(objs, ds):
        for turn in range(6):
            try: d['store'](o, x)
            except Exception as e: print(type(e).__name__, e)
for hook in (False, True):
    cs = classes(hook)
    def new():
        objs = [c() for c in cs]
        for i, o in enumerate([c() for c in cs]):
            o.__dict__['other'] = i; objs.append(o)
        for o in [c() for c in cs]: o.v = lambda: 'own'; objs.append(o)
        return objs
    objs = new(); d = [sites() for o in objs]
    show('start', objs, d)
    print([o.cached() for o in objs for i in range(5)][::7])
    stores(objs[1:3], d[1:], lambda: 'stored'); show('stored', objs, d)
    for change in ('Plain.__set__ = setter', 'del Plain.__set__', 'Lazy.__set__ = setter', 'del Lazy.__set__', 'State.__get__ = getter', 'del State.__get__',
                   'Plain.__delete__ = deleter', 'del Plain.__delete__', 'Plain.__get__ = getter', 'Plain.__set__ = setter', 'del Plain.__get__', 'del Plain.__set__',
                   'PlainToo.__bases__ = (type("B", (Plain,), {"__set__": setter, "__get__": getter}),)', 'PlainToo.__bases__ = (Plain,)',
                   'cs[1].v.__class__ = type("Data", (Plain,), {"__set__": setter, "__get__": getter})', 'cs[1].v.__class__ = PlainToo',
                   'cs[1].v.__class__ = type("Later", (Plain,), {})', 'type(cs[1].v).__set__ = setter', 'del type(cs[1].v).__set__'):
        # Each object has its own sites, warm for it when the change comes.
        objs = new(); d = [sites() for o in objs]
        for o, s in list(zip(objs, d)) * 5:
            for f in 'load', 'call':
                try: s[f](o)
                except Exception: pass
        stores(objs[3:6], d[3:6], 5)
        exec(change)
        show('after ' + change, objs, d)
        stores(objs, d, 6)
        show('stored ' + change, objs, d)
# More changes than orochi assumes nothing after.
o = cs[1](); o.v = 'own'
r = []
for i in range(70):
    r.append(D['load'](o)); r.append(D['load'](o))
    Plain.__set__ = setter; Plain.__get__ = lambda self, obj, cls: 'data'
    r.append(D['load'](o)); r.append(D['load'](o))
    del Plain.__set__, Plain.__get__
print([r.count(x) for x in ('own', 'data')])
`},
		{"a value becomes a descriptor", `
def get(self, obj, cls=None): return 'got'
def sett(self, obj, x): obj.__dict__['set'] = x
class V: pass
def change(kind):
    v = V()
    class C: pass
    C.v = v
    o = C(); q = C(); q.v = 1; d = sites()
    class N(V): pass
    class G(V): __get__ = get
    class S(V): __set__ = sett
    class GS(V): __get__ = get; __set__ = sett
    # The value is behind the attribute of q, and is the attribute of o.
    for i in range(300): d['load'](o); d['store'](q, i)
    before = show(d['load'](o)), d['load'](q)
    if kind == 'get': v.__class__ = G
    if kind == 'set': v.__class__ = S
    if kind == 'both': v.__class__ = GS
    if kind == 'plain, then get': v.__class__ = N; N.__get__ = get
    if kind == 'plain, then set': v.__class__ = N; N.__set__ = sett
    if kind == 'set of its class': V.__set__ = sett
    if kind == 'get of its class': V.__get__ = get
    after = show(d['load'](o))
    d['store'](q, 'new')
    print(kind, before, after, sorted(q.__dict__), d['load'](q))
    for name in '__set__', '__get__':
        if name in V.__dict__: delattr(V, name)
for kind in 'get', 'set', 'both', 'plain, then get', 'plain, then set', 'set of its class', 'get of its class': change(kind)
`},
		{"class methods", `
import functools
class M(type):
    def __getattr__(cls, name): return lambda *a: ('meta', name, cls.__name__)
class A:
    @classmethod
    def v(cls, *a): return cls.__name__, a
class B(A): pass
class C(A):
    v = classmethod(len)
class D(metaclass=M):
    v = classmethod(lambda cls: 'D.v ' + cls.__name__)
class E(D): pass
class F(A):
    @classmethod
    def v(cls): return super().v(1)
class G(A):
    v = classmethod(functools.partial(lambda *a: a[1:], 2))
class Sub(classmethod): pass
class H: v = Sub(lambda cls: 'H.v')
class I(dict): v = dict.fromkeys
class J:
    v = classmethod(property(lambda cls: lambda: 'chained'))
class K: v = classmethod(type('Callable', (), {'__call__': lambda self, cls: 'called ' + cls.__name__})())
all = [A, B, C, D, E, F, G, H, I, J, K]
def text(x): return x if isinstance(x, (str, tuple)) else type(x).__name__
def seen(c, d):
    r = []
    for f in 'call', 'load':
        try: x = d[f](c); r.append((text(x), getattr(x, '__self__', None) is c, getattr(x, '__func__', None) is getattr(c.__dict__.get('v'), '__func__', 0)))
        except Exception as e: r.append((type(e).__name__, str(e)))
    return r
for turn in range(2):
    ds = [sites() for c in all]
    one = sites()
    for change in ('', 'A.__dict__["v"].__init__(lambda cls: "new " + cls.__name__)', 'A.__dict__["v"].__init__(repr)', 'A.v = classmethod(lambda cls: "again")',
                   'M.v = property(lambda cls: lambda: "data of the metaclass")', 'del M.v', 'del D.v', 'D.v = 5', 'D.v = classmethod(lambda cls: "D again")',
                   'B.v = lambda *a: "function"', 'del B.v', 'B.__bases__ = (H,)', 'B.__bases__ = (A,)', 'E.__class__ = type("M2", (M,), {"v": property(lambda cls: lambda: "M2")})', 'E.__class__ = M'):
        for i in range(40):
            for c, d in zip(all, ds): seen(c, d)
            for c in all: seen(c, one)
        exec(change)
        print(change)
        for c, d in zip(all, ds): print(c.__name__, seen(c, d), seen(c, one))
def f(): return A.v(), B.v(), A().v()
def bad(): return F.v(3)
for i in range(20): f()
try:
    for i in range(20): F.v()
    bad()
except TypeError as e: print(e)
class T:
    @classmethod
    def v(cls, x=0): return x
def g():
    r = 0
    for i in range(4): r += T.v(i) + T.v()
    return r
for i in range(30): g()
mon = sys.monitoring; events = []
mon.use_tool_id(3, 'test')
mon.register_callback(3, mon.events.CALL, lambda code, offset, fn, arg: events.append((code.co_name, getattr(fn, '__name__', fn), arg is T, arg is mon.MISSING)))
mon.set_local_events(3, g.__code__, mon.events.CALL)
g(); mon.set_local_events(3, g.__code__, 0); mon.free_tool_id(3)
print(events)
events = []
sys.setprofile(lambda frame, event, arg: events.append((event, frame.f_code.co_name))); g(); sys.setprofile(None)
print(events)
`},
		{"threads", `
import threading
sys.setswitchinterval(1e-5)
classes = [plain(i) for i in range(30)]
errors = []
def work(k):
    objs = [c() for c in classes]
    for n in range(150):
        got = D['loads'](objs)
        if got != list(range(30)): errors.append((k, n, got))
        for i, o in enumerate(objs): D['store'](o, k)
        if D['loads'](objs) != [k] * 30: errors.append((k, n))
        for i, o in enumerate(objs): D['store'](o, i)
def change():
    for n in range(300):
        for c in classes: c.w = n
ts = [threading.Thread(target=work, args=(k,)) for k in range(4)] + [threading.Thread(target=change)]
for t in ts: t.start()
for t in ts: t.join()
print(errors[:3])
`},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			checkSameAsCPython(t, attrSites+test.src+"print('end')\n")
		})
	}
}

// Two uses can have one key: the entry is one for its name only.
func TestAttrTableOfTwoNamesWithOneKey(t *testing.T) {
	ts := newInitializedThreadState(t)
	obj := MakeInt(1)
	name := func(s string) *StrObject { return internedStr(ts, s) }
	real, imag := name("real"), name("imag")
	for range attrTableMisses + 2 {
		// The first load can be the one that gives the type its version.
		if v := loadAttrByTable(ts, obj, real); v.IsNULL() {
			t.Fatal("no attribute real")
		}
	}
	slot := attrTableAt(ts, obj, real, attrTableLoad)
	if slot.entry(real) == nil {
		t.Fatal("the table has no entry for real")
	}
	if slot.entry(imag) != nil {
		t.Error("the entry of real is one for imag")
	}
}

// An interpreter that has only started and imported modules has no table yet; one
// with a site of many types gets it.
func TestAttrTableIsMadeLate(t *testing.T) {
	ts := newInitializedThreadState(t)
	evalSpecializeTestModule(t, ts, "import json, re, collections\njson.loads('[1]'); re.compile('a+b')\n")
	if ts.interp.attrTable != nil {
		t.Errorf("the imports made the table")
	}
	t.Logf("%d uses without room", ts.interp.attrTableMisses)
	evalSpecializeTestModule(t, ts, `
objs = [type('T%d' % i, (), {'v': i})() for i in range(50)]
for i in range(50):
    for o in objs: o.v
`)
	if ts.interp.attrTable == nil {
		t.Errorf("no table after 2500 loads at a site of 50 types")
	}
}
