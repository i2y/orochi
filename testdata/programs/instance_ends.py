# How __init__ ends, what changes inside it and what changes between two calls of
# a class at one site. The line of the caller shows where its frame stands, the
# depth that is left shows the recursion count, and f_back the frames.
import sys, traceback, types, warnings
warnings.simplefilter('ignore')
mon = sys.monitoring
def room():
    n = 0
    def down():
        nonlocal n
        n += 1
        down()
    try: down()
    except RecursionError: pass
    return n
def site(c, a):
    try:
        o = c(a)
        return type(o).__name__, getattr(o, '__dict__', o)
    except BaseException as e:
        t = traceback.extract_tb(e.__traceback__)
        return type(e).__name__, str(e), [(f.name, f.lineno - site.__code__.co_firstlineno if f.name == 'site' else 0, f.colno, f.end_colno) for f in t]
class C:
    def __init__(self, a):
        self.a = a
        end(self, a)
        if a == 'value': return 5
        if a == 'raise': raise KeyError(a)
def gen(self, a):
    yield a
def other(self, a):
    self.other = a
def end(self, a):
    f = sys._getframe(1)
    seen.append((f.f_code.co_name, f.f_back.f_code.co_name, f.f_back.f_lineno - site.__code__.co_firstlineno))
    if a == 'code': C.__init__.__code__ = other.__code__
    if a == 'trace': sys.settrace(lambda f, e, x: (events.append((f.f_code.co_name, e)), sys._getframe(1).f_code is not None)[0] or tracer)
    if a == 'tool': mon.set_events(4, mon.events.PY_RETURN | mon.events.PY_START | mon.events.LINE | mon.events.CALL)
def tracer(f, e, x):
    events.append((f.f_code.co_name, e)); return tracer
seen, events = [], []
mon.use_tool_id(4, 'x')
for e in 'PY_START', 'PY_RETURN', 'LINE', 'CALL':
    mon.register_callback(4, getattr(mon.events, e), lambda code, *a, e=e: events.append((code.co_name, e)))
orig = C.__init__.__code__
def warm():
    C.__init__.__code__ = orig
    for i in range(5): site(C, i)
    seen.clear(); events.clear()
warm(); before = room()
for how in 'plain', 'value', 'raise', 'code', 'trace', 'tool':
    warm()
    r = site(C, how)
    sys.settrace(None); mon.set_events(4, 0)
    print(how, r, seen[-1:], [e for e in events if e[0] in ('__init__', 'site')])
    print('   after', site(C, 'x')[1], room() == before)
print("-- between two calls")
def between(f):
    warm(); f(); return site(C, 1), site(C, 2)
keep = C.__init__
print('generator', between(lambda: setattr(C, '__init__', gen)))
print('generator code', end=' ')
g = types.FunctionType(gen.__code__, globals()); C.__init__ = keep
C.__init__ = keep; warm(); C.__init__.__code__ = gen.__code__; print(site(C, 1), site(C, 2)); warm()
print('init', between(lambda: setattr(C, '__init__', other))); C.__init__ = keep
print('no function', between(lambda: setattr(C, '__init__', len))); C.__init__ = keep
print('new', between(lambda: setattr(C, '__new__', lambda cls, a: ('new', a)))); del C.__new__
class Meta(type): pass
class C(metaclass=Meta):
    def __init__(self, a): self.a = a; end(self, a)
orig = C.__init__.__code__
print('metaclass __call__', between(lambda: setattr(Meta, '__call__', lambda cls, a: ('called', a)))); del Meta.__call__
print('again', site(C, 3)[1], room() == before)
print("-- what changes the class, between two calls and inside __init__, at a warm site")


def make():
    class Meta(type):
        pass

    class Other(type):
        def __call__(cls, *args):
            return 'metaclass', args

    class Base(metaclass=Meta):
        def __init__(self, a):
            self.base = a

    class Second(metaclass=Meta):
        def __init__(self, a):
            self.second = a

    class C(Base):
        def __init__(self, a):
            self.a = a
            hook(self)
            self.b = a

    class D(Base):
        # its __init__ is the one of the base
        pass
    return types.SimpleNamespace(**locals())


hook = lambda self: None


def static(a):
    return None


changes = {
    'abstract set': lambda n, c: setattr(c, '__abstractmethods__', frozenset(['m'])),
    'abstract cleared': lambda n, c: (setattr(c, '__abstractmethods__', frozenset(['m'])), setattr(c, '__abstractmethods__', frozenset())),
    'init': lambda n, c: setattr(c, '__init__', other),
    'no init': lambda n, c: '__init__' in vars(c) and delattr(c, '__init__'),
    'generator': lambda n, c: setattr(c, '__init__', gen),
    'staticmethod': lambda n, c: setattr(c, '__init__', staticmethod(static)),
    'code': lambda n, c: setattr(c.__init__, '__code__', other.__code__),
    'code of a generator': lambda n, c: setattr(c.__init__, '__code__', gen.__code__),
    'new': lambda n, c: setattr(c, '__new__', lambda cls, a: ('new', a)),
    'init of the base': lambda n, c: setattr(n.Base, '__init__', other),
    'new of the base': lambda n, c: setattr(n.Base, '__new__', lambda cls, a: ('base new', a)),
    'bases': lambda n, c: setattr(c, '__bases__', (n.Second,)),
    'metaclass': lambda n, c: setattr(c, '__class__', n.Other),
    'call of the metaclass': lambda n, c: setattr(n.Meta, '__call__', lambda cls, a: ('call', a)),
    'setattr': lambda n, c: setattr(c, '__setattr__', lambda self, k, v: object.__setattr__(self, k, (v,))),
    'class of the object': lambda n, c: None,
}


def fresh_site():
    return types.FunctionType(site.__code__.replace(), globals())


def shown(r):
    return r[:2] + ([(f[0], *f[2:]) for f in r[2]],) if len(r) == 3 else r


for name, f in changes.items():
    for cls in 'C', 'D':
        n = make()
        c = getattr(n, cls)
        s = fresh_site()
        for i in range(5):
            s(c, i)
        f(n, c)
        print(name, cls, *(shown(s(c, i)) for i in range(3)), shown(s(n.Second, 1)))
    n = make()
    s = fresh_site()
    for i in range(5):
        s(n.C, i)
    armed = [True]

    def hook(self):
        if armed:
            armed.clear()
            f(n, n.C)
            if name == 'class of the object':
                self.__class__ = n.D
    r = shown(s(n.C, 7))
    armed.clear()
    print('   inside', r, shown(s(n.C, 8)), shown(s(n.C, 9)))
hook = lambda self: None

print("-- a class that was changed more often than it can have versions")
n = make()
s = fresh_site()
for i in range(1100):
    n.C.x = i
    assert s(n.C, i) == ('C', {'a': i, 'b': i}), i
print(s(n.C, 1), s(n.D, 2))
n.C.__init__ = other
print(s(n.C, 1), s(n.D, 2))
n.C.__init__ = lambda self, a, b=3: setattr(self, 'd', (a, b))
print(s(n.C, 1), s(n.D, 2))

print("-- fifty classes at one site, one of which changes")
many = [make() for i in range(25)]
many = [n.C for n in many] + [n.D for n in many]
s = fresh_site()
for i in range(4):
    r = [s(c, i) for c in many]
print(len(r), r[0], r[-1], sorted({str(x) for x in r}))
many[7].__init__ = other
print(sorted({str(s(c, 0)) for c in many}), s(many[7], 1))

print("-- the limit of recursion")


class Deeper:
    made = 0

    def __init__(self, a):
        Deeper.made += 1
        Deeper(a)


for i in range(4):
    Deeper.made = 0
    r = site(Deeper, i)
    print(r[:2], len(r[2]) == Deeper.made + 1, room() == before)

print("-- two interpreters")
from concurrent import interpreters
import threading
source = """
class C:
    def __init__(self, a):
        self.a = a, tag
def f(a):
    return C(a).a
for i in range(20000):
    assert f(i) == (i, tag)
C.__init__ = lambda self, a: setattr(self, 'a', (tag, a))
for i in range(20000):
    assert f(i) == (tag, i)
done.put((tag, f(1)))
"""
done = interpreters.create_queue()
both = [interpreters.create() for i in range(2)]
threads = []
for i, interp in enumerate(both):
    interp.prepare_main(done=done, tag=i)
    threads.append(threading.Thread(target=interp.exec, args=(source,)))
for t in threads:
    t.start()
for t in threads:
    t.join()
print(sorted(done.get() for t in threads))
for interp in both:
    interp.close()
