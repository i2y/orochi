# Call sites that call many kinds of callables that are no Python functions:
# such a site has no cache, and each call asks the callable what it is.
import collections
import functools
import gc
import itertools
import operator
import re
import sys
import threading

MON = sys.monitoring
TOOL = 4


def show(x):
    return re.sub(r" at 0x[0-9a-f]+", "", repr(x))


def fresh(source, name="site"):
    ns = {"__name__": "nonpy"}
    exec(source, ns)
    return ns[name]


SITE = "def site(f, *a):\n    return f(%s)\n"
METHOD = "def site(o, *a):\n    return o.%s(%s)\n"


def result(f, *args):
    try:
        return show(f(*args))
    except RecursionError:
        return "RecursionError"
    except Exception as e:
        tb = e.__traceback__.tb_next
        lines = []
        while tb:
            lines.append((tb.tb_frame.f_code.co_name, tb.tb_lineno))
            tb = tb.tb_next
        return f"{type(e).__name__}: {e} {lines}"


class Meta(type):
    def __call__(cls, *a):
        return "Meta", super().__call__(*a)


class Quiet(type):
    pass


class WithMeta(metaclass=Meta):
    def __init__(self, *a):
        self.a = a


class WithQuiet(metaclass=Quiet):
    def __init__(self, *a):
        self.a = a

    def __repr__(self):
        return f"WithQuiet{self.a}"


class New:
    def __new__(cls, *a):
        return "New", a


class Init:
    def __init__(self, *a):
        self.a = a

    def __repr__(self):
        return f"Init{self.a}"


class BadInit:
    def __init__(self, *a):
        return 1


class Plain:
    pass


class Call:
    def __call__(self, *a):
        return "Call", a


class CallStatic:
    __call__ = staticmethod(lambda *a: ("CallStatic", a))


class SubDict(dict):
    pass


class SubStr(str):
    pass


@functools.lru_cache
def cached(*a):
    return "cached", a


def star(*a):
    return "star", a


def exact(a):
    return "exact", a


def none():
    return "none"


def fails(*a):
    raise ValueError(a)


def gen(*a):
    yield a


none_of = [
    (5).__repr__, int.__repr__, "a".__add__, str.__add__, cached, functools.partial(star, 1), functools.partial(fails),
    functools.partial(exact), operator.itemgetter(0), operator.attrgetter("real"), Meta, WithMeta, WithQuiet, New, Init, BadInit,
    Plain, Call(), CallStatic(), SubDict, SubStr, AttributeError, collections.defaultdict, collections.deque, itertools.count,
    itertools.chain.from_iterable, {1: 2}.copy, {}.keys, dict.get, dict.keys, list.append, "%s".format, str.format, abs, len, repr,
    getattr, isinstance, sorted, sum, type, str, int, tuple, float, object, Init().__repr__, star, exact, none, fails, gen, lambda *a: a, 5, None,
]
print("-- one callable after the site was given up, then a Python function and again")
for n, args in enumerate(["", "*[]", "7", "(1, 2)", "7, 8", "7, 8, 9"]):
    if "*" in args:
        continue
    for i, f in enumerate(none_of):
        site = fresh(SITE % args)
        row = []
        for g in (5, None, 5, None, f, f, f, exact, f, star, f, Init, f, f, exact, abs, f):
            r = result(site, g)
            if g is f:
                row.append(r)
        print(n, i, len(set(row)), row[0], row[-1], sep=" | ")
print("-- all at one site")
for args in "", "7", "(1, 2)", "7, 8":
    site = fresh(SITE % args)
    first = [result(site, f) for f in none_of]
    again = [result(site, f) for _ in range(3) for f in none_of]
    back = [result(site, f) for f in none_of[::-1]][::-1]
    print(args, [i for i, r in enumerate(first) if not r == again[i] == again[-len(first) + i] == back[i]])

print("-- methods of builtin types on objects of subclasses")
objects = [SubDict({1: "one"}), {1: "one"}, SubDict(), collections.defaultdict(list), collections.OrderedDict({1: 1}), collections.Counter("ab")]
for name, args in ("get", "1"), ("get", "1, 2"), ("get", ""), ("keys", ""), ("copy", ""), ("setdefault", "3, 4"), ("pop", "3"), ("update", "((5, 6),)"):
    site = fresh(METHOD % (name, args))
    print(name, args, [result(site, o) for _ in range(4) for o in objects][-2 * len(objects):])
site = fresh(METHOD % ("startswith", '"a"'))
print([result(site, o) for o in (SubStr("ab"), "ab", b"ab", SubStr("ba"), 5) * 4][-5:])
site = fresh("def site(o, *a):\n    return dict.get(o, 1)\n")
print([result(site, o) for o in (SubDict({1: 3}), {1: 2}, 5, SubDict(), "") * 4][-5:])

print("-- what the callable sees and does")
site = fresh("def site(f, a):\n    x = 1\n    y = f(a)\n    return x, y\n")


def looks(a):
    f = sys._getframe(1)
    return f.f_code.co_name, f.f_lineno, sorted(f.f_locals), f.f_lasti > 0


for f in (5, None, 5, None):
    result(site, f, 1)
look = functools.partial(looks)
print([site(look, 1) for _ in range(3)])


def recodes(a):
    site.__code__ = other.__code__
    return a


def other(f, a):
    return "other", a


before = site.__code__
print(site(functools.partial(recodes), 1), site(look, 1))
site.__code__ = before
print(site(look, 1)[0])


def collects(a):
    gc.collect()
    return a


print([site(functools.partial(collects), i) for i in range(5)], site(look, 1)[0])


class Nested:
    """Calls the site again, with callables that take its form away."""

    def __call__(self, a):
        if a == 0:
            return "end"
        return [site(f, a - 1)[1] for f in (self, exact, cached, self)]


print([site(Nested(), n) for n in (0, 1, 2, 1)])


def switches(a):
    done = []
    t = threading.Thread(target=lambda: done.extend(site(f, a) for f in (exact, cached, look, abs)))
    t.start()
    t.join()
    return done


print(site(functools.partial(switches), 3))


def deletes(a):
    raise KeyError(a)


partial_deletes = functools.partial(deletes)
handler = fresh("def site(f, a):\n    r = 'before'\n    try:\n        r = f(a)\n    except KeyError as e:\n        return r, e.args, e.__traceback__.tb_lineno, e.__traceback__.tb_next.tb_frame.f_code.co_name\n    return r\n")
print([result(handler, f, 1) for f in (5, 5, 5, partial_deletes, partial_deletes, cached, partial_deletes)])
del partial_deletes

print("-- events that begin in the callable")


def tool(a):
    MON.use_tool_id(TOOL, "nonpy")
    for name in "PY_START", "PY_RETURN", "CALL", "C_RETURN", "C_RAISE":
        def callback(code, *rest, name=name):
            if code.co_name in ("loop", "exact", "star"):
                seen.append((name, code.co_name, show(rest[1:])))
        MON.register_callback(TOOL, getattr(MON.events, name), callback)
    MON.set_events(TOOL, MON.events.PY_START | MON.events.PY_RETURN | MON.events.CALL)
    return "tool"


def no_tool(a):
    MON.set_events(TOOL, 0)
    MON.free_tool_id(TOOL)
    return "no tool"


def tracer(frame, event, arg):
    if frame.f_code.co_name in ("loop", "exact", "star"):
        seen.append((event, frame.f_code.co_name, frame.f_lineno - frame.f_code.co_firstlineno))
    return tracer


def trace(a):
    sys.settrace(tracer)
    sys._getframe(1).f_trace = tracer
    return "trace"


def no_trace(a):
    sys.settrace(None)
    sys._getframe(1).f_trace = None
    return "no trace"


def profile(a):
    sys.setprofile(lambda frame, event, arg: frame.f_code.co_name == "loop" and seen.append((event, show(arg))))
    return "profile"


def no_profile(a):
    sys.setprofile(None)
    return "no profile"


def loop(fs, a):
    out = []
    for f in fs:
        r = f(a)
        out.append(r)
    return out


p = functools.partial
for on, off in (tool, no_tool), (trace, no_trace), (profile, no_profile):
    for f in (5, None, 5, None):
        result(loop, (f,), 1)
    for _ in range(2):
        seen = []
        print(show(loop([(7).__add__, p(on), (7).__add__, cached, p(exact), "a b".__mul__, WithQuiet, exact, star, (8).__add__, p(off), (9).__add__, cached], 1)))
        for e in seen:
            print("  ", *e)

print("-- coroutines")


async def coro(a):
    return "coro", a


class AsyncCall:
    async def __call__(self, a):
        return "async call", a


async def awaits(f, a):
    return await f(a)


def drive(c):
    try:
        c.send(None)
    except StopIteration as e:
        return e.value


print([result(drive, awaits(f, 1)) for f in (functools.partial(coro), AsyncCall(), coro, (5).__add__, AsyncCall(), functools.partial(coro)) * 3][-6:])


async def keeps(f, a):
    c = f(a)
    return await c, c.cr_frame, c.cr_running


print([drive(keeps(f, 1)) for f in (functools.partial(coro), AsyncCall()) * 4][-2:])

print("-- recursion")


def down(n):
    return 0 if n == 0 else 1 + step(n - 1)


step = functools.partial(down)


class Down:
    def __call__(self, n):
        return 0 if n == 0 else 1 + self(n - 1)


print(down(100), Down()(100), result(down, 10**6), result(Down(), 10**6), down(100), Down()(100))
