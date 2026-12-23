# One call instruction that calls many functions: each call takes from its own
# function what the frame needs, and none of what an earlier callee had.
import gc
import sys
import threading
import types
import weakref

MON = sys.monitoring
TOOL = 4


def result(f, *args):
    try:
        return repr(f(*args)).split(" at 0x")[0]
    except RecursionError:
        return "RecursionError"
    except Exception as e:
        return f"{type(e).__name__}: {e}"


def fresh(source, name="site", **names):
    ns = {"__name__": "callees", **names}
    exec(source, ns)
    return ns[name]


ONE = "def site(f, a):\n    return f(a)\n"
LOOP = "def site(fs, a):\n    out = []\n    for f in fs:\n        out.append(f(a))\n    return out\n"
METHOD = "def site(os, a):\n    out = []\n    for o in os:\n        out.append(o.m(a))\n    return out\n"

print("-- globals and builtins are those of the function that is called")


def in_module(name, text, **names):
    ns = {"__name__": name, "WHO": name, **names}
    exec(text, ns)
    return ns["f"]


TEXT = "def f(a):\n    return WHO, len(a), COUNT(a) if 'COUNT' in globals() else None\n"
own = {"len": lambda a: "own len", "globals": globals}
spaces = [in_module("one", TEXT), in_module("two", TEXT, COUNT=len), in_module("three", TEXT, len=lambda a: "global len"),
          in_module("four", TEXT, __builtins__=own), in_module("five", TEXT, __builtins__=types.ModuleType("empty"))]
site = fresh(LOOP)
for order in spaces[:4], spaces[3::-1], spaces[:4] * 3:
    print(site(order, "abc"))
print([result(fresh(ONE), f, "abc") for f in spaces])
# The functions of one code, with globals of their own.
code = spaces[0].__code__
shared = [types.FunctionType(code, {"WHO": i, "__builtins__": b}) for i, b in enumerate([__builtins__, own, __builtins__, own])]
print(site(shared, "xy"), site(shared[::-1], "xy"))
shared[0].__globals__["WHO"] = "changed"
shared[1].__globals__["len"] = lambda a: "late"
shared[2].__globals__["COUNT"] = lambda a: "count"
print(site(shared, "xy"))
own["len"] = lambda a: "newer len"
print(site(shared, "xy"), site(spaces[:4], "abc"))
del shared[1].__globals__["len"]
print(site(shared, "xy"))

print("-- the locals of a frame are its own")


def few(a):
    return sorted(locals())


def many(a):
    if a == "all":
        b = c = d = e = f = g = h = i = j = k = 1
    return sorted(locals())


def unbound(a):
    if a == "never":
        x = 1
    return x


site = fresh(LOOP)
print(site([few, many, few, many], "all"), site([many, few, many], "some"))
one = fresh(ONE)
print([result(one, f, a) for a in ("all", "some") for f in (many, unbound, few, unbound)])

print("-- methods of several classes")


class Base:
    def m(self, a):
        return "Base", a


class Sub(Base):
    pass


class Over(Base):
    def m(self, a):
        return "Over", super().m(a)


class Default(Base):
    def m(self, a, b=5):
        return "Default", a, b


class Slots:
    __slots__ = ("x",)

    def m(self, a):
        return "Slots", a, hasattr(self, "x")


class Static:
    @staticmethod
    def m(a):
        return "Static", a


class Klass:
    @classmethod
    def m(cls, a):
        return cls.__name__, a


class Gen:
    def m(self, a):
        yield a


class Held:
    def __init__(self, f):
        self.m = f


class Getter:
    @property
    def m(self):
        return lambda a: ("Getter", a)


class Hook:
    def __getattr__(self, name):
        return lambda a: (name, a)


kinds = [Base(), Sub(), Over(), Default(), Slots(), Static(), Klass(), Klass, Static, Gen(), Held(lambda a: ("Held", a)), Held(len), Held(Base().m), Getter(), Hook()]
for n in range(1, len(kinds) + 1):
    site = fresh(METHOD)
    print(n, [str(x).split(" at 0x")[0] for x in site(kinds[:n] * 2, "ab")[-n:]])
site = fresh(METHOD)
objects = [Base(), Sub(), Slots()]
print(site(objects, 1))
Base.m = lambda self, a: ("replaced", a)
print(site(objects, 2))
Sub.m = lambda self, a, *rest: ("rest", a, rest)
print(site(objects, 3))
del Sub.m
Slots.m = lambda self, *, a: a
print([result(site, [o], 4) for o in objects])

print("-- wrong numbers of arguments")


def none():
    return "none"


def one_arg(a):
    return "one", a


def two_args(a, b):
    return "two", a, b


def three_args(a, b, c):
    return "three", a, b, c


functions = [none, one_arg, two_args, three_args, lambda a, b=1: (a, b), lambda *a: a, lambda a, *, k=1: (a, k), lambda a, /: a]
for text in "f()", "f(1)", "f(1, 2)", "f(1, 2, 3)":
    site = fresh(f"def site(f):\n    return {text}\n")
    print([result(site, f) for f in functions * 2])

print("-- a callee that changes what it is")


def plain(a):
    return "plain", a


def generator(a):
    yield a


def closed():
    free = "free"

    def f(a):
        return a, free
    return f


def star(*a):
    return a


for new in two_args, generator, star, lambda a: ("lambda", a), lambda a, b=1: (a, b), lambda a, *, k: (a, k):
    def itself(a):
        itself.__code__ = new.__code__
        return "first", a
    site = fresh(ONE)
    out = [result(site, f, 1) for f in (plain, one_arg, plain, itself, plain, itself, itself, plain)]
    itself.__defaults__ = (7,)
    itself.__kwdefaults__ = {"k": 8}
    print(out, [result(site, f, 2) for f in (itself, plain, itself)])


def swaps(a):
    try:
        swaps.__code__ = closed().__code__
    except ValueError as e:
        return str(e)


print(result(fresh(ONE), swaps, 1))


def drops(a):
    global dropped
    del dropped
    gc.collect()
    return "dropped", a


dropped = drops
site = fresh("def site(a):\n    return dropped(a)\n", dropped=drops)
print(result(fresh(ONE), dropped, 1), "dropped" in globals(), result(site, 1))

print("-- tools and trace functions that begin and end in a callee")
seen = []


def note(kind):
    return lambda code, *rest: seen.append((kind, code.co_name)) if code.co_filename == __file__ else None


def tool_on(a):
    MON.use_tool_id(TOOL, "callees")
    for name in "PY_START", "PY_RETURN", "PY_UNWIND":
        MON.register_callback(TOOL, getattr(MON.events, name), note(name))
    MON.set_events(TOOL, MON.events.PY_START | MON.events.PY_RETURN | MON.events.PY_UNWIND)
    return plain(a)


def tool_off(a):
    MON.set_events(TOOL, 0)
    MON.free_tool_id(TOOL)
    return plain(a)


def raises(a):
    raise KeyError(a)


def catches(a):
    try:
        raises(a)
    except KeyError:
        return "caught"


def trace(frame, event, arg):
    if frame.f_code.co_filename == __file__:
        seen.append((event, frame.f_code.co_name, frame.f_lineno - frame.f_code.co_firstlineno))
    return trace


def trace_on(a):
    sys.settrace(trace)
    return plain(a)


def trace_off(a):
    sys.settrace(None)
    return plain(a)


def profile_on(a):
    sys.setprofile(lambda frame, event, arg: seen.append((event, frame.f_code.co_name)) if frame.f_code.co_filename == __file__ else None)


def profile_off(a):
    sys.setprofile(None)


for on, off in (tool_on, tool_off), (trace_on, trace_off), (profile_on, profile_off):
    site = fresh(LOOP)
    for _ in range(3):
        seen.clear()
        site([plain, one_arg, plain], 0)
        site([plain, on, plain, catches, one_arg, off, plain], 1)
        site([one_arg, plain], 2)
        print(seen)

print("-- exceptions and frames")


def shows(a):
    f = sys._getframe()
    return f.f_code.co_name, f.f_locals["a"], f.f_back.f_code.co_name, f.f_back.f_lineno


kept = []


def keeps(a):
    b = [a]
    kept.append(sys._getframe())
    return b


def tail(e):
    t, out = e.__traceback__, []
    while t is not None:
        out.append((t.tb_frame.f_code.co_name, t.tb_lineno - t.tb_frame.f_code.co_firstlineno, sorted(t.tb_frame.f_locals)))
        t = t.tb_next
    return out


site = fresh(LOOP)
print(site([shows, keeps, shows, keeps, plain], 1), [(f.f_locals["b"], f.f_back.f_code.co_name, f.f_back.f_locals["out"]) for f in kept])
for order in [raises], [plain, raises], [keeps, plain, raises], [lambda a: raises(a)], [two_args]:
    try:
        site(order, "x")
    except Exception as e:
        print(type(e).__name__, e, tail(e)[1:])

print("-- recursion")


def even(n):
    return True if n == 0 else jump(odd, n - 1)


def odd(n):
    return False if n == 0 else jump(even, n - 1)


def jump(f, n):
    return f(n)


print([even(n) for n in (0, 1, 7, 64, 150)])


def deep_a(n):
    global deepest
    deepest = n
    return jump(deep_b, n + 1)


def deep_b(n):
    global deepest
    deepest = n
    return jump(deep_a, n + 1)


def from_here(limit):
    sys.setrecursionlimit(limit)
    try:
        return result(jump, deep_a, 0), deepest
    finally:
        sys.setrecursionlimit(1000)


first = from_here(200)
print(first, from_here(200) == first, from_here(201)[1] - first[1], from_here(230)[1] - first[1], jump(even, 20))

print("-- other callables between the functions")


class Made:
    def __init__(self, a):
        self.a = a

    def __repr__(self):
        return f"Made({self.a})"


class Called:
    def __call__(self, a):
        return "called", a


async def coroutine(a):
    return a


def runs(f):
    try:
        f.send(None)
    except StopIteration as e:
        return e.value


callables = [plain, Made, one_arg, len, plain, Called(), generator, one_arg, closed(), star, str, plain, Base().m, tuple, one_arg]
for step in 1, 2, 4, 7:
    site = fresh(LOOP)
    row = [callables[i * step % len(callables)] for i in range(2 * len(callables))]
    print(step, [str(x).split(" at 0x")[0] for x in site(row, "q")])
site = fresh(ONE)
print([runs(site(f, 5)) if f is coroutine else site(f, 5) for f in (plain, coroutine, plain, coroutine, coroutine, plain)])

print("-- a site keeps no function")


def make(i):
    def f(a):
        return i
    f.i = i
    return f


def same(i):
    def f(a):
        return a
    return f


for maker in make, same:
    site = fresh(ONE)
    refs = []
    for i in range(5):
        f = maker(i)
        refs.append(weakref.ref(f))
        site(f, 1)
        site(plain, 1)
    del f
    gc.collect()
    print([r() is None for r in refs])

print("-- threads at one site")
site = fresh(LOOP)
sums = {}


def works(k):
    fs = [lambda a: a + k, one_arg, lambda a: a * k, few, lambda a, b=k: a + b]
    t = 0
    for i in range(400):
        r = site(fs, i)
        assert r[1] == ("one", i) and r[3] == ["a"], r
        t += r[0] + r[2] + r[4]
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

print("-- method objects whose function is a class")


class Keeps:
    def __init__(self, *args, **kwargs):
        self.args = args, kwargs


class Two:
    def __init__(self, a, b):
        self.args = a, b


def one(m):
    return m(6).args


def named(m):
    return m(b=6).args


def star(m):
    return m(*(6,)).args


class Has:
    k = types.MethodType(Keeps, 1)
    t = types.MethodType(Two, 1)


def attributes(o):
    return o.k(2).args, o.t(2).args


for _ in range(5):
    print(one(types.MethodType(Keeps, 5)), one(types.MethodType(Two, 5)), named(types.MethodType(Keeps, 5)), named(types.MethodType(Two, 5)))
    print(star(types.MethodType(Two, 5)), attributes(Has()), result(lambda: types.MethodType(Two, 5)()), result(lambda: types.MethodType(Two, 5)(1, 2)))
