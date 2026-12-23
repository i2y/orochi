# Calls of Python functions whose instruction has learned what it calls, and
# the frames that they reuse: a frame of a call must show nothing of the frame
# that was at its place before.
import gc
import sys

WARM = 6


def result(f, *args):
    try:
        return repr(f(*args))
    except Exception as e:
        return f"{type(e).__name__}: {e}"


def fresh(source, name="site", **names):
    ns = {"__name__": "calls", **names}
    exec(source, ns)
    return ns[name]


ONE = "def site(f, a):\n    return f(a)\n"
NONE = "def site(f):\n    return f()\n"
TWO = "def site(f, a, b):\n    return f(a, b)\n"
SIX = "def site(f, a):\n    return f(a, a + 1, a + 2, a + 3, a + 4, a + 5)\n"

print("-- the functions of one site")


def make(k):
    def f(a):
        return a, "f"
    f.k = k
    return f


def closure(k):
    def f(a):
        return a, k
    return f


def other(a):
    return a, "other"


def default(a, b=2):
    return a, b


def star(*a):
    return a


def two(a, b):
    return a, b


def gen(a):
    yield a
    yield a


class M:
    def m(self):
        return "m", type(self).__name__

    def n(self, a):
        return "n", a

    @staticmethod
    def s(a):
        return "s", a

    @classmethod
    def c(cls):
        return "c", cls.__name__


class Callable:
    def __call__(self, a):
        return "called", a


functions = [make(1), make(2), closure(1), closure(2), other, default, star, two, gen, len, str, M().m, M().n, M.m, M.n, M.s, M.c,
             Callable(), M, 5, lambda a: [a], lambda: 0, lambda a, *, k: a, lambda a, *, k=3: (a, k)]
for i, first in enumerate(functions):
    row = []
    for second in functions:
        site = fresh(ONE)
        for _ in range(WARM):
            result(site, first, "x")
        r = [result(site, f, "x") for f in (second, second, first, second, second, first)]
        row.append([x.split(" at 0x")[0] for x in r])
    print(i, row)

print("-- self or no self at one site")


def method_site(o):
    return o.f(1)


class WithMethod:
    def f(self, a):
        return "method", a


class WithFunction:
    def __init__(self, f):
        self.f = f


objects = [WithMethod(), WithFunction(lambda a: ("function", a)), WithFunction(two), WithFunction(WithMethod().f), WithFunction(make(1))]
for a in objects:
    for b in objects:
        f = fresh("def site(o):\n    return o.f(1)\n")
        print([result(f, o) for o in [a] * WARM + [b, b, a, b, a, a]][WARM - 1:])

print("-- functions that each call makes again")


def outer(n, text):
    def plain(a):
        return a

    def closed(a):
        return a, n

    def two_free(a, b=2):
        return a, b, n, text

    def keyword(a, *, k=3):
        return a, k, n

    def own_default(a, b=[n]):
        return a, b, text

    def own_kwdefault(a, *, k=[n]):
        return a, k, text

    def cell(a):
        def inner():
            return a, n
        a += 1
        return inner

    def writes():
        nonlocal n
        n += 1
        return n
    return [plain(1), closed(2), two_free(3), two_free(4, 5), two_free(6, b=7), two_free(b=8, a=9), keyword(10), keyword(11, k=12), own_default(13),
            own_default(14, 15), own_kwdefault(16), own_kwdefault(17, k=18), cell(19)(), writes(), writes(), n]


for i in range(8):
    print(outer(i, str(i)))


def decorated(f):
    def wrapper(a, b=0):
        return "wrapped", f(a, b)
    return wrapper


site = fresh("def site(f, a):\n    return f(a), f(a, 1), f(a, b=2)\n")
wrappers = [decorated(lambda a, b, i=i: (i, a, b)) for i in range(4)]
print([result(site, w, "x") for w in wrappers * 2])
for w, defaults in zip(wrappers, [(5,), None, (6, 7), (0,)]):
    w.__defaults__ = defaults
    print([result(site, w, "y"), result(site, wrappers[3], "z"), result(site, w, "y")])

print("-- the code of a function changes")


def one_code(a):
    return "one", a


def two_code(a):
    b = a
    return "two", b


def big_code(a):
    b = c = d = e = f = g = h = a
    return [b, c, d, e, f, g, h, a, (a, b, c), {a: b}]


def two_args(a, b):
    return a, b


def changing(a):
    pass


for way in range(3):
    site = fresh(ONE)
    out = []
    for f in one_code, two_code, two_args, big_code, star, gen, one_code:
        changing.__code__ = f.__code__
        out += [result(site, changing, i).split(" at 0x")[0] for i in range(way + 1)]
    print(out)


def replaces_itself(a):
    replaces_itself.__code__ = two_code.__code__
    return "itself", a


site = fresh(ONE)
print([result(site, replaces_itself, i) for i in range(4)])

print("-- numbers of arguments and locals")
for n in range(9):
    for extra in range(6):
        params = ", ".join(f"p{i}" for i in range(n))
        rest = "".join(f"    if flag: v{i} = {i}\n" for i in range(extra))
        ns = {"flag": True}
        exec(f"def f({params}):\n{rest}    return locals()\ndef site():\n    return f({', '.join(str(i) for i in range(n))})\n", ns)
        for _ in range(WARM):
            full = ns["site"]()
        ns["flag"] = False
        less = ns["site"]()
        assert list(less.values()) == list(range(n)), less
        assert len(full) == n + extra, full
print("ok")


def unbound(flag):
    if flag:
        a = b = c = object()
        return a is b is c
    return a


site = fresh(ONE)
print([result(site, unbound, i % 2 == 0) for i in range(8)])
site = fresh(SIX)
print([result(site, lambda a, b, c, d, e, f: (f, e, d, c, b, a), i) for i in range(3)])

print("-- what a frame leaves behind")


class Kept(Exception):
    pass


class Constructor:
    def __init__(self, how):
        self.how = how
        if how == "raise":
            raise Kept(how)
        if how == "value":
            return 5
        if how == "frame":
            self.frame = sys._getframe()
        if how == "locals":
            self.locals = locals()
        if how == "nested":
            self.inner = Constructor("raise") if False else Constructor("plain")


def returns_none(a):
    pass


def shows_frame(a):
    f = sys._getframe()
    return f.f_code.co_name, sorted(f.f_locals), f.f_back.f_code.co_name, f.f_lineno - f.f_code.co_firstlineno


def raises(a):
    raise Kept(a)


def keeps_frame(a):
    keeps_frame.last = sys._getframe()
    return a


def runs_exec(a):
    ns = {"a": a}
    exec("b = a\nclass X:\n    c = b\n    seen = sorted(locals())\n", ns)
    exec("q = 1\nz = sorted(locals())", {}, ns)
    return ns["X"].seen, ns["z"][-2:]


def runs_gen(a):
    return [x for x in gen(a)], next(gen(a))


def awaits(a):
    async def inner():
        return a

    async def outer():
        return await inner(), await inner()
    try:
        outer().send(None)
    except StopIteration as e:
        return e.value


kinds = [returns_none, shows_frame, raises, keeps_frame, runs_exec, runs_gen, awaits] + [lambda a, how=how: type(Constructor(how)).__name__ for how in
                                                                                       ("plain", "raise", "value", "frame", "locals", "nested")]
for i, before in enumerate(kinds):
    out = []
    for after in kinds:
        s1, s2 = fresh(ONE), fresh(ONE)
        for _ in range(3):
            out.append(result(s1, before, "a"))
            out.append(result(s2, after, "b"))
    print(i, sorted(set(out)), len(out))
print(keeps_frame.last.f_locals, keeps_frame.last.f_back is None or keeps_frame.last.f_back.f_code.co_name)

print("-- constructors")


def constructs(how):
    return Constructor(how)


for hows in ("plain", "raise", "plain", "value", "plain", "frame", "plain"), ("frame", "nested", "locals", "plain"), ("value", "value", "plain"):
    site = fresh("def site(f, a):\n    return type(f(a)).__name__\n", Constructor=Constructor)
    print([result(site, Constructor, how) for how in hows for _ in range(3)])
o = Constructor("frame")
print(o.frame.f_code.co_name, o.frame.f_locals["self"] is o, o.frame.f_locals["how"])

print("-- the stack of the frames")


def down(n):
    if n == 0:
        return 0
    return down(n - 1) + 1


def wide(n):
    a = b = c = d = e = f = g = h = i = j = k = l = m = n
    if n == 0:
        return 0
    return wide(n - 1) + (a + b + c + d + e + f + g + h + i + j + k + l + m) - 13 * n + 1


def leaf(a):
    return a


def leaves(n):
    # At each depth a call that goes and comes back many times: at the end of a
    # chunk of frames too.
    t = 0
    for i in range(4):
        t += leaf(i)
    return t if n == 0 else t + leaves(n - 1)


def leaves_wide(n):
    a = [leaf(i) + wide(1) for i in range(3)]
    b, c, d, e, f, g, h = a, a, a, a, a, a, a
    return sum(a) if n == 0 else sum(h) + leaves_wide(n - 1)


class Tree:
    def __init__(self, depth):
        self.child = Tree(depth - 1) if depth else None

    def depth(self):
        return 1 + self.child.depth() if self.child else 0


print([down(n) for n in (0, 1, 62, 63, 64, 65, 66, 127, 128, 129, 300, 700)])
print([wide(n) for n in (0, 1, 62, 63, 64, 65, 66, 127, 128, 129, 300, 700)])
print([leaves(n) for n in (0, 1, 61, 62, 63, 64, 65, 126, 127, 128, 129, 300)])
print([leaves_wide(n) for n in (0, 1, 61, 62, 63, 64, 65, 126, 127, 128, 129, 200)])
print([Tree(n).depth() for n in (0, 1, 62, 63, 64, 65, 130)])


def without_end(n):
    return without_end(n + 1)


def without_end_init():
    class R:
        def __init__(self):
            R()
    return R()


for _ in range(3):
    print(result(without_end, 0)[:44], result(without_end_init)[:44], down(100), wide(100))


def deep_frames(n):
    if n == 0:
        f, names = sys._getframe(), []
        while f is not None and f.f_code.co_name == "deep_frames":
            names.append(f.f_locals["n"])
            f = f.f_back
        return names
    return deep_frames(n - 1)


print(deep_frames(130) == list(range(131)), deep_frames(5))


def deep_raise(n):
    if n == 0:
        raise Kept("deep")
    deep_raise(n - 1)


def depth_of_traceback(n):
    try:
        deep_raise(n)
    except Kept as e:
        t, k = e.__traceback__, 0
        while t is not None:
            t, k = t.tb_next, k + 1
        return k


print([depth_of_traceback(n) for n in (0, 1, 62, 63, 64, 65, 130)])


def collects(n):
    if n == 0:
        gc.collect()
        return 0
    kept = [n]
    r = collects(n - 1) + leaf(n)
    assert kept == [n]
    return r


print([collects(n) for n in (0, 1, 63, 64, 65, 130)], [collects(3) for _ in range(5)])
