# Calls of classes with a Python __init__: which __init__ runs, what it gets and
# what the call returns or raises, at sites that call one class or many, while
# classes, functions and tools change.
import abc
import gc
import inspect
import sys
import threading
import traceback
import types
import weakref


def result(f, *args, **kwargs):
    try:
        return repr(f(*args, **kwargs))
    except BaseException as e:
        return f"{type(e).__name__}: {e}"


def show(o):
    if not hasattr(o, "__slots__") and not hasattr(o, "__dict__"):
        return repr(o)
    d = getattr(o, "__dict__", None)
    return type(o).__name__, dict(d) if d is not None else [getattr(o, s, None) for s in type(o).__slots__]


class Zero:
    def __init__(self):
        self.x = 0


class One:
    def __init__(self, a):
        self.a = a


class Two:
    def __init__(self, a, b):
        self.a = a
        self.b = b


class Default:
    def __init__(self, a, b=2):
        self.a, self.b = a, b


class Many:
    def __init__(self, *args, **kwargs):
        self.args, self.kwargs = args, kwargs


class KwOnly:
    def __init__(self, a, *, k=3):
        self.a, self.k = a, k


class Slots:
    __slots__ = ("a", "b")

    def __init__(self, a):
        self.a = a


class Bare:
    __slots__ = ()

    def __init__(self, a):
        pass


class Child(One):
    pass


class Super(One):
    def __init__(self, a):
        super().__init__(a)
        self.more = a


class Cell:
    def __init__(self, a):
        self.f = lambda: a


class Plain:
    pass


class ListChild(list):
    def __init__(self, a):
        super().__init__([a, a])
        self.a = a


class Error(Exception):
    def __init__(self, a):
        self.a = a


class NewToo:
    def __new__(cls, a):
        o = object.__new__(cls)
        o.new = a
        return o

    def __init__(self, a):
        self.a = a


class NoneToo:
    def __init__(self, a):
        return a


class Generates:
    def __init__(self, a):
        yield a


class Raises:
    def __init__(self, a):
        self.a = a
        raise ValueError(a)


class Static:
    @staticmethod
    def __init__(a):
        print("static", a)


class ClassInit:
    @classmethod
    def __init__(cls, a):
        print("class", cls.__name__, a)


class Partial:
    __init__ = lambda self, a: setattr(self, "a", a)


class Meta(type):
    def __call__(cls, *args):
        return "meta", cls.__name__, super().__call__(*args).__dict__


class WithMeta(metaclass=Meta):
    def __init__(self, a):
        self.a = a


class QuietMeta(type):
    pass


class WithQuiet(metaclass=QuietMeta):
    def __init__(self, a):
        self.a = a


class Abstract(abc.ABC):
    def __init__(self, a):
        self.a = a

    @abc.abstractmethod
    def m(self):
        pass


class Concrete(Abstract):
    def m(self):
        pass


classes = [Zero, One, Two, Default, Many, KwOnly, Slots, Bare, Child, Super, Cell, Plain, ListChild, Error, NewToo, NoneToo, Generates, Raises, Static, ClassInit, Partial, WithMeta, WithQuiet, Abstract, Concrete]


def fresh(source, name="site", **names):
    names.update(globals())
    exec(source, names)
    return names[name]


def tidy(r):
    if isinstance(r, tuple) or r is None:
        return r
    s = show(r)
    if "f" in s[1]:
        return s[0], s[1]["f"]()
    return s


print("-- one class at a site")
for c in classes:
    for args in (), (1,), (1, 2), (1, 2, 3):
        site = fresh(f"def site(c): return c({', '.join(map(str, args))})")
        out = []
        for _ in range(6):
            try:
                out.append(tidy(site(c)))
            except Exception as e:
                out.append(f"{type(e).__name__}: {e}")
        print(c.__name__, args, out[0], all(o == out[0] for o in out))

print("-- many classes and other callables at one site")
site = fresh("def site(fs, i):\n    r = []\n    for f in fs:\n        try:\n            r.append(tidy(f(i)))\n        except Exception as e:\n            r.append(str(e))\n    return r", tidy=tidy)
one_arg = [One, Child, Slots, Super, WithQuiet, Concrete, Partial]
others = [Default, Cell, NewToo, Many, KwOnly, Error]
for group in one_arg, one_arg + others, others + one_arg, [One, lambda a: None, Two], [One, Plain, One], [lambda a: (a,), One, One, One], [One, WithMeta, Abstract, One]:
    for i in range(6):
        r = site(group, i)
    print(r)

print("-- classes and functions that change")


def change(c, what):
    site = fresh("def site(c): return c(1)")
    before = [tidy(site(c)) for _ in range(4)][-1]
    what()
    after = result(lambda: tidy(site(c))), result(lambda: tidy(site(c)))
    print(before, *after)


def make(base=object):
    class C(base):
        def __init__(self, a):
            self.a = a
    return C


c = make()
change(c, lambda: setattr(c, "__init__", lambda self, a: setattr(self, "other", a)))
change(c, lambda: delattr(c, "__init__"))
c = make()
change(c, lambda: setattr(c, "__new__", lambda cls, a: "new"))
change(c, lambda: delattr(c, "__new__"))
c = make()
change(c, lambda: setattr(c.__init__, "__code__", (lambda self, a: setattr(self, "code", a)).__code__))
change(c, lambda: setattr(c.__init__, "__code__", (lambda self, a, b: 0).__code__))
change(make(), lambda: None)
c = make()
c.__init__.__code__ = (lambda self, a, b=1: setattr(self, "d", (a, b))).__code__
print(result(lambda: c(1)))
c.__init__.__defaults__ = (5,)
change(c, lambda: setattr(c.__init__, "__defaults__", (6,)))
c = make()
change(c, lambda: setattr(c, "__abstractmethods__", frozenset(["m"])))
change(Concrete, lambda: setattr(Concrete, "__abstractmethods__", frozenset(["m"])))
Concrete.__abstractmethods__ = frozenset()
base = make()
c = type("D", (base,), {})
change(c, lambda: setattr(base, "__init__", lambda self, a: setattr(self, "base", a)))
other = make()
other.__init__ = lambda self, a: setattr(self, "bases", a)
c = type("D", (base,), {})
change(c, lambda: setattr(c, "__bases__", (other,)))
c = QuietMeta("Q", (), {"__init__": lambda self, a: setattr(self, "a", a)})
change(c, lambda: setattr(QuietMeta, "__call__", lambda cls, a: ("called", a)))
change_back = lambda: delattr(QuietMeta, "__call__")
change_back()
print(tidy(c(1)))
c = make()
change(c, lambda: setattr(c, "__slots__", ()))
change(c, lambda: setattr(c, "__setattr__", lambda self, n, v: object.__setattr__(self, n, (v,))))


class Mutates:
    def __init__(self, a):
        Mutates.__init__ = lambda self, a: setattr(self, "second", a)
        self.first = a


class Morphs:
    def __init__(self, a):
        self.__class__ = One
        self.a = a


for c in Mutates, Morphs:
    site = fresh("def site(c): return c(1)")
    print([tidy(site(c)) for _ in range(3)])

print("-- the function of a class that is gone or changed")
c = make()
site = fresh("def site(c): return c(1)")
for _ in range(4):
    site(c)
r = weakref.ref(c.__init__)
del c.__init__
gc.collect()
print(r() is None)
r = weakref.ref(c)
del c, site
gc.collect()
print(r() is None)

print("-- frames, tracebacks and recursion")


class Frames:
    def __init__(self, keep):
        f = sys._getframe()
        keep.append(f)
        self.names = f.f_code.co_name, f.f_back.f_code.co_name, sorted(f.f_locals), f.f_locals["self"] is self


def frames():
    keep = []
    for _ in range(5):
        o = Frames(keep)
    return o.names, [f.f_locals["self"].names == o.names for f in keep], len(keep)


print(frames())


def fails(n):
    return Raises(n)


for i in range(4):
    try:
        fails(i)
    except ValueError as e:
        tb = [(f.name, f.lineno - fails.__code__.co_firstlineno, f.colno, f.end_colno) for f in traceback.extract_tb(e.__traceback__)]
        print(tb[1:], e.__traceback__.tb_next.tb_next.tb_frame.f_locals["self"].a)


class Deep:
    def __init__(self, n):
        self.child = Deep(n - 1) if n else None


def depth(o):
    n = 0
    while o:
        o, n = o.child, n + 1
    return n


print(depth(Deep(500)))


class Endless:
    count = 0

    def __init__(self, a):
        Endless.count += 1
        Endless(a)


for _ in range(3):
    Endless.count = 0
    print(result(lambda: Endless(1)), Endless.count > 900)

print("-- tools")


class Traced:
    def __init__(self, on):
        if on:
            sys.settrace(tracer)
        self.on = on
        self.done = True


events = []


def tracer(frame, event, arg):
    if frame.f_code.co_filename == __file__:
        events.append((event, frame.f_code.co_name, repr(arg)[:20] if event == "return" else ""))
    return tracer


def trace(on):
    a = Traced(on)
    b = Traced(False)
    sys.settrace(None)
    return a.done, b.done


for _ in range(4):
    trace(False)
print(trace(True), events)
events.clear()
sys.setprofile(lambda f, e, a: events.append((e, f.f_code.co_name)) if f.f_code.co_filename == __file__ else None)
trace(False)
sys.setprofile(None)
print([e for e in events if e[1] in ("trace", "__init__")])
events.clear()
mon = sys.monitoring
mon.use_tool_id(3, "t")
for e in mon.events.PY_START, mon.events.PY_RETURN, mon.events.CALL, mon.events.C_RETURN:
    mon.register_callback(3, e, lambda code, *a, e=e: events.append((e, code.co_name, len(a))) if code in (Monitored.__init__.__code__, monitored.__code__) else None)


class Monitored:
    def __init__(self, on):
        if on:
            mon.set_events(3, mon.events.PY_START | mon.events.PY_RETURN | mon.events.CALL)
        self.on = on


def monitored(on):
    a = Monitored(on)
    b = Monitored(False)
    mon.set_events(3, 0)
    return a.on, b.on


for _ in range(4):
    monitored(False)
print(monitored(True), events, monitored(False))
mon.free_tool_id(3)

print("-- the end of an object, threads and signatures")


class Dies:
    def __init__(self, a):
        self.a = a

    def __del__(self):
        dead.append(self.a)


dead = []


def die():
    for i in range(5):
        Dies(i)


die()
gc.collect()
print(sorted(dead))


class Resurrects:
    kept = []

    def __init__(self, a):
        self.kept.append(self)
        self.a = a
        if a % 2:
            raise ValueError(a)


for i in range(5):
    result(lambda: Resurrects(i))
print([o.a for o in Resurrects.kept])
sums = {}


def works(k):
    t = 0
    for i in range(1500):
        for c in One, Child, Slots, Super:
            o = c(i + k)
            assert o.a == i + k
            t += o.a
        two = Two(i, k)
        assert (two.a, two.b) == (i, k)
    sums[k] = t


old = sys.getswitchinterval()
sys.setswitchinterval(1e-5)
threads = [threading.Thread(target=works, args=(k,)) for k in range(4)]
for t in threads:
    t.start()
for t in threads:
    t.join()
sys.setswitchinterval(old)
print(sorted(sums.items()))
print(inspect.signature(Two), [type(o).__name__ for o in gc.get_referents(One) if isinstance(o, types.FunctionType)])
