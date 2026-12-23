"""Operations whose methods turn a trace function, a profile function or a
monitoring tool on or off before they return, which changes the instructions of
the code that called them: each operation goes on with what its method has
returned. The program prints what the operations give, once for all ways, and
what differs in one of them, which nothing does.

TestToolsInMethods of package gentest puts the expressions into loops, which are
then compiled, and changes FRESH and STARTS."""

import sys
import types

M = sys.monitoring
E = M.events
TOOL = 4
EVENTS = E.LINE | E.INSTRUCTION | E.CALL | E.PY_START | E.PY_RETURN | E.STOP_ITERATION
EVENTS |= E.JUMP | E.BRANCH_LEFT | E.BRANCH_RIGHT


def nothing(*args):
    pass


def tracer(frame, event, arg):
    return tracer


def trace():
    # Not f_trace_opcodes: its events stay on the code when tracing is off, and
    # compiled code would not run again.
    frame = sys._getframe(1)
    while frame is not None:
        frame.f_trace = tracer
        frame = frame.f_back
    sys.settrace(tracer)


def profile():
    sys.setprofile(nothing)


def off():
    sys.settrace(None)
    sys.setprofile(None)
    M.set_events(TOOL, 0)


def monitor(events):
    return lambda: M.set_events(TOOL, events)


def local(events):
    """Events of the code of the operation alone."""

    def hook():
        M.set_local_events(TOOL, OPERATION[0].__code__, events)

    return hook


def on_and_off():
    trace()
    off()


def at(start, hook):
    """hook at the call with the number start, or at each."""

    def count():
        nonlocal start
        start -= 1
        if start == 0:
            hook()

    return count if start else hook


# Whether each way begins with code that has not run yet.
FRESH = True
# The calls of a method at which a tool begins or ends; 0 is each.
STARTS = (0,)
OPERATION = [nothing]
# What turns on or off before the operation, and in its method.
WAYS = {
    "trace": (nothing, trace),
    "profile": (nothing, profile),
    "events": (nothing, monitor(EVENTS)),
    "local events": (nothing, local(EVENTS)),
    "trace off": (trace, off),
    "events off": (monitor(EVENTS), off),
    "trace on and off": (nothing, on_and_off),
}


class V:
    """An object with all methods, which call hook before they return."""

    def __init__(self, hook, value):
        object.__setattr__(self, "hook", hook)
        object.__setattr__(self, "value", value)
        object.__setattr__(self, "log", [])

    def __contains__(self, key):
        self.hook()
        return self.value

    def __bool__(self):
        self.hook()
        return self.value

    def __eq__(self, other):
        self.hook()
        return self.value

    def __ne__(self, other):
        self.hook()
        return self.value

    def __lt__(self, other):
        self.hook()
        return self.value

    def __le__(self, other):
        self.hook()
        return self.value

    def __gt__(self, other):
        self.hook()
        return self.value

    def __ge__(self, other):
        self.hook()
        return self.value

    def __hash__(self):
        self.hook()
        return 7

    def __index__(self):
        self.hook()
        return int(self.value)

    def __len__(self):
        self.hook()
        return 2 + self.value

    def __getitem__(self, key):
        self.hook()
        return ("item", self.value, key)

    def __setitem__(self, key, value):
        self.log.append(("set", key, value))
        self.hook()

    def __delitem__(self, key):
        self.log.append(("del", key))
        self.hook()

    def __getattr__(self, name):
        self.hook()
        return ("attribute", self.value, name)

    def __setattr__(self, name, value):
        self.log.append(("setattr", name, value))
        self.hook()

    def __delattr__(self, name):
        self.log.append(("delattr", name))
        self.hook()

    @property
    def prop(self):
        self.hook()
        return self.value

    @property
    def function(self):
        self.hook()
        return lambda *args: ("function", args)

    def method(self, *args, **kwargs):
        self.hook()
        return ("method", self.value, args, kwargs)

    def simple(self, x):
        self.hook()
        return self.value

    def __call__(self, *args, **kwargs):
        self.hook()
        return ("call", self.value, args, kwargs)

    def __iter__(self):
        self.hook()
        return iter((1, 2, 3))

    def keys(self):
        self.hook()
        return ["a", "b"]

    def __enter__(self):
        self.hook()
        return ("enter", self.value)

    def __exit__(self, *args):
        self.hook()
        return self.value

    def __format__(self, spec):
        self.hook()
        return f"format {spec}"

    def __repr__(self):
        self.hook()
        return "repr"

    def __str__(self):
        self.hook()
        return "str"

    def __await__(self):
        self.hook()
        return iter(())

    def __aiter__(self):
        self.hook()
        return Steps(self)

    async def __aenter__(self):
        self.hook()
        return ("aenter", self.value)

    async def __aexit__(self, *args):
        self.hook()
        return self.value

    def __mro_entries__(self, bases):
        self.hook()
        return (dict,)


def operator(name):
    def method(self, other=None):
        self.hook()
        return (name, self.value)

    return method


for name in "add sub mul truediv floordiv mod pow lshift rshift and or xor matmul".split():
    for prefix in "", "i", "r":
        setattr(V, f"__{prefix}{name}__", operator(prefix + name))
for name in "neg", "pos", "invert", "abs":
    setattr(V, f"__{name}__", operator(name))


class Steps:
    """An iterator whose steps call the hook of v."""

    def __init__(self, v):
        self.v = v
        self.n = 0

    def __iter__(self):
        return self

    def __next__(self):
        self.n += 1
        self.v.hook()
        if self.n == 4:
            raise StopIteration
        return self.n

    async def __anext__(self):
        self.n += 1
        self.v.hook()
        if self.n == 4:
            raise StopAsyncIteration
        return self.n


class Checks(type):
    """A class whose isinstance calls the hook of the object."""

    def __instancecheck__(cls, v):
        if type(v) is not V:
            return False
        v.hook()
        return v.value


class Checked(metaclass=Checks):
    __match_args__ = ("prop", "foo")


class Made:
    def __init__(self, v):
        v.hook()
        self.made = v.value


class Allocated:
    def __new__(cls, v):
        v.hook()
        return ("allocated", v.value)


class Names(dict):
    """The names of a class body, whose lookups call the hook of v."""

    def __init__(self, v):
        self.v = v

    def __getitem__(self, name):
        self.v.hook()
        return super().__getitem__(name)

    def __setitem__(self, name, value):
        self.v.hook()
        super().__setitem__(name, value)

    def __delitem__(self, name):
        self.v.hook()
        super().__delitem__(name)


class Prepared(type):
    def __prepare__(name, bases, v):
        v.hook()
        return Names(v)

    def __new__(cls, name, bases, names, v):
        return tuple(k for k in names if k[0] != "_")


class Base:
    @property
    def above(self):
        self.v.hook()
        return ("above", self.v.value)

    def over(self, x):
        self.v.hook()
        return ("over", self.v.value, x)


class Below(Base):
    def __init__(self, v):
        self.v = v

    def both(self):
        return super().above, super().over(1), super(Below, self).above


def gives(*args, **kwargs):
    return args, kwargs


EXPRESSIONS = """
3 in v
3 not in v
not v
not 3 in v
not 3 not in v
bool(v)
v and 5
v or 5
(v and 5) == 5
(v or 5) == 5
v and v and 5
v or v or 5
not (v and v)
1 if v else 2
1 if not v else 2
1 if 3 in v else 2
1 if 3 not in v else 2
1 if v and 3 in v else 2
1 if v or 3 not in v else 2
(3 in v) + 1
[3 in v, 3 not in v, not v]
[x for x in (1, 2) if v]
[x for x in (1, 2) if not v]
[x for x in (1, 2) if x in v]
[x for x in (1, 2) if x not in v]
{x: 3 in v for x in (1, 2) if v or x}
[x in v for x in Steps(v)]
v == 1
v != 1
v < 1
v <= 1
v > 1
v >= 1
1 == v
1 != v
1 < v
1 >= v
1 if v == 1 else 2
1 if v != 1 else 2
1 if v < 1 else 2
1 if not v < 1 else 2
1 if v > 1 else 2
0 < v < 2
0 < 1 != v
v == 1 == v
1 if 0 < v < 2 else 2
[v] == [1]
(v, 1) < (1, 2)
v in [1, 2]
v not in (1, 2)
1 if v in [1, 2] else 2
1 if v not in (1, 2) else 2
[1, v].index(2) if v == 2 else 0
v is None
v.foo is None
1 if v.foo is None else 2
1 if v.prop is None else 2
1 if v.prop else 2
v.prop and 5
v.prop is True
v + 1
v - 1
v * 2
v / 2
v // 2
v % 2
v ** 2
v << 2
v >> 2
v & 2
v | 2
v ^ 2
v @ 2
1 + v
1 - v
2 * v
2 ** v
-v
+v
~v
abs(v)
divmod(v, 1) if v is None else 0
-v, not v, ~v
v[2]
v[1:2]
v[1:2:3]
v[v.prop]
[10, 20][v]
(10, 20)[v]
"ab"[v]
[10, 20, 30][v:]
[10, 20, 30][:v]
range(v)
[1] * v
len(v)
len(v) + len(v)
v.foo
v.prop
v.foo[0]
v.function(1)
v.method(1, 2)
v.method(1, k=2)
v.simple(1)
1 if v.simple(1) else 2
not v.simple(1)
v(1, 2)
v(1, k=2)
v(*(1, 2), **{"k": 3})
v(*v)
gives(v.prop, v.prop, k=v.prop)
gives(*v)
gives(*v, *v)
gives(**v)
gives(*v, k=1, **v)
Made(v).made
Made(v=v).made
Allocated(v)
isinstance(v, Checked)
1 if isinstance(v, Checked) else 2
getattr(v, "foo")
hasattr(v, "foo")
str(v)
repr(v)
int(v)
list(v)
tuple(v)
sorted(v)
sum(v)
max(v)
max(1, 2, key=v.simple)
list(map(v, (1, 2)))
list(map(v.simple, (1, 2)))
list(filter(v.simple, (1, 2)))
[*v]
(*v, 1)
{*v}
{*v, 9}
{**v}
{"c": 1, **v}
[x for x in v]
{x for x in v}
{x: x for x in v}
[x + y for x in v for y in v]
[x for x in Steps(v)]
list(x for x in v)
any(v for x in (1, 2))
all(v for x in (1, 2))
sum(1 for x in Steps(v) if v)
len({v})
len({v, 1})
len({v: 1, 1: 2})
len({v for x in (1, 2)})
len({v: x for x in (1, 2)})
{1: 2}.get(v)
v in {1: 2}
v in {1}
{7: 1}.get(v, 0)
f"{v}"
f"{v!r}"
f"{v!s}"
f"{v!a}"
f"{v:>3}"
f"{v:{v}}{v}"
f"{1:{v.prop:d}}"
"%s" % (v,)
"{} {}".format(v, v)
Below(v).both()
(lambda: 3 in v)()
(lambda x: x in v)(3)
[(x := 3) in v, x]
"""


def s_while(v):
    n = 0
    while v:
        n += 1
        if n == 3:
            break
    return n


def s_while_not(v):
    n = 0
    while not v:
        n += 1
        if n == 3:
            break
    else:
        n = -1
    return n


def s_while_in(v):
    n = 0
    while n in v and n < 5:
        n += 1
    return n


def s_while_not_in(v):
    n = 0
    while n not in v and n < 5:
        n += 1
    return n


def s_if(v):
    out = []
    if v:
        out.append(1)
    elif 3 in v:
        out.append(2)
    else:
        out.append(3)
    if not v:
        out.append(4)
    if 3 not in v:
        out.append(5)
    if v == 1 and v != 2:
        out.append(6)
    if v or v < 1:
        out.append(7)
    return out


def s_assert(v):
    try:
        assert v
        assert 3 in v, v
        return "true"
    except AssertionError:
        return "false"


def s_assert_not(v):
    try:
        assert not v
        assert 3 not in v
        return "false"
    except AssertionError:
        return "true"


def s_inplace(v):
    out = []
    for i in range(3):
        a = b = c = d = e = v
        a += 1
        b -= i
        c *= 2
        d @= 2
        e **= 2
        out.append((a, b, c, d, e))
    a, b, c, d = v, v, v, v
    a //= 1
    b >>= 1
    c |= 1
    d %= 1
    return out, a, b, c, d


def s_items(v):
    v[1] = 2
    v[1:2] = 3
    v[1] += (4,)
    del v[1]
    del v[1:2]
    return v.log


def s_attributes(v):
    v.foo = 1
    v.foo += (2,)
    del v.foo
    return v.log


def s_unpack(v):
    a, b, c = v
    d, *e = v
    *f, g = v
    (h, i), j = [v.foo[:2], v.prop]
    return a, b, c, d, e, f, g, h, i, j


def s_unpack_fails(v):
    try:
        a, b = v
    except ValueError as e:
        return str(e)


def s_for(v):
    n = 0
    for x in v:
        n += x
        for y in Steps(v):
            n += y
            if y in v:
                n += 100
    else:
        n += 1000
    return n


def s_for_steps(v):
    out = []
    for x in Steps(v):
        if x == 2:
            continue
        out.append(x)
    return out


def s_enumerate(v):
    out = []
    for i, x in enumerate(Steps(v)):
        out.append((i, x))
    for a, b in zip(Steps(v), v):
        out.append((a, b))
    return out


def s_with(v):
    with v as x:
        pass
    with v, v as y:
        z = 3 in v
    return x, y, z


def s_with_raise(v):
    try:
        with v:
            raise ValueError(1)
        return "suppressed"
    except ValueError as e:
        return repr(e)


def s_with_return(v):
    with v:
        return 3 in v


def s_try(v):
    out = []
    for i in range(3):
        try:
            if v:
                raise KeyError(i)
            out.append("no")
        except (KeyError if v.prop else ValueError) as e:
            out.append(repr(e))
        finally:
            out.append(3 in v)
    return out


def s_match(v):
    out = []
    for x in v, 1, (1, 2):
        match x:
            case Checked(True, foo):
                out.append(("class", foo))
            case 1 if v:
                out.append("guard")
            case 1:
                out.append("one")
            case (a, b) if a in v:
                out.append((a, b))
            case _:
                out.append("other")
    return out


def s_match_value(v):
    match 1:
        case v.foo:
            return "attribute"
        case _:
            return "other"


def s_class(v):
    class C(v):
        pass

    class D(metaclass=Prepared, v=v):
        x = 1
        y = x
        z = 3 in v
        del x

    return C.__mro__[1], D


def s_decorator(v):
    @v.method
    def f():
        pass

    return f[0], len(f[2])


def s_import(v):
    module = types.ModuleType("aot_tools_module")
    module.__getattr__ = v.simple
    sys.modules["aot_tools_module"] = module
    from aot_tools_module import a, b

    return a, b


def s_yield_from(v):
    def g():
        x = yield from v
        yield from Steps(v)
        yield 3 in v

    return list(g())


def s_coroutine(v):
    async def f():
        out = [await v]
        async for x in v:
            out.append(x)
        async with v as y:
            out.append(y)
        out.append([x async for x in v if v])
        return out

    try:
        f().send(None)
    except StopIteration as e:
        return e.value


def s_sort(v):
    a = [2, 1, 3]
    a.sort(key=v.simple)
    return a


def s_nested(v):
    def inner(x):
        return x in v

    n = 0
    for i in range(4):
        if inner(i):
            n += 1
        if not inner(i):
            n += 10
    return n


def s_loops(v):
    a = b = c = d = 0
    for i in range(6):
        if i in v:
            a += 1
        if i not in v:
            b += 1
        if not v:
            c += 1
        if v and i > 2:
            d += 1
    return a, b, c, d


def operations():
    for expression in EXPRESSIONS.strip().splitlines():
        names = {}
        exec(f"def f(v): return ({expression})", globals(), names)
        yield expression, names["f"]
    for name, f in list(globals().items()):
        if name[:2] == "s_":
            yield name, f


def show(x):
    """The repr of x without a call of a method of V."""
    if type(x) is V:
        return "v"
    if type(x) in (list, tuple, set, dict):
        return f"{type(x).__name__}({', '.join([show(y) for y in (x.items() if type(x) is dict else x)])})"
    return repr(x)


def result(f, hook, value):
    try:
        return f(V(hook, value))
    except Exception as e:
        return e


def main():
    M.use_tool_id(TOOL, "tools")
    for i in range(32):
        if EVENTS >> i & 1:
            M.register_callback(TOOL, 1 << i, nothing)
    for name, f in operations():
        for value in True, False:
            want = show(result(f, nothing, value))
            print(f"{name}, {value}: {want}")
            for way, (before, hook) in WAYS.items():
                if FRESH:
                    f.__code__ = f.__code__.replace()
                OPERATION[0] = f
                for warm in False, True:
                    if warm:
                        for _ in range(12):
                            result(f, nothing, value)
                    for start in STARTS:
                        before()
                        got = result(f, at(start, hook), value)
                        off()
                        if way == "local events":
                            M.set_local_events(TOOL, f.__code__, 0)
                        if show(got) != want:
                            print(f"  {way}, {'warm' if warm else 'cold'}, start {start}: {show(got)}")


main()
