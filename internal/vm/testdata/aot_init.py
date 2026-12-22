# Calls of classes whose __init__ is a function: what the call returns and
# raises, what __init__ sees of its frames, and classes that change while
# __init__ runs. The calls are made in loops of the module, of functions and of
# generators, by one instruction for many classes, and from C functions.
import functools
import gc
import sys
import traceback
import weakref


def where(depth=1, n=5):
    out = []
    f = sys._getframe(depth)
    while f is not None and len(out) < n:
        co = f.f_code
        out.append((co.co_qualname, f.f_lineno, list(co.co_positions())[f.f_lasti // 2]))
        f = f.f_back
    return out


def error(e):
    """An exception with its context and the lines of its traceback."""
    out = []
    while e is not None:
        out.append((type(e).__name__, str(e), [(f.name, f.lineno, f.colno, f.end_colno) for f in traceback.extract_tb(e.__traceback__)]))
        e = e.__context__
    return out


def calls(what, cls, *args, n=4, **kw):
    """The same call instruction for every class."""
    for i in range(n):
        try:
            if kw:
                r = cls(*args, **kw)
            elif len(args) == 1:
                r = cls(args[0])
            elif not args:
                r = cls()
            else:
                r = cls(*args)
        except BaseException as e:
            r = error(e)
        else:
            r = type(r).__name__, vars(r) if hasattr(r, "__dict__") else r
        if i in (0, n - 1):
            print(what, i, r)


# ---- parameters
class Plain:
    def __init__(self, x):
        self.x = x


class Nothing:
    def __init__(self):
        pass


class Bound:
    def __init__(self, a, b=2, *rest, c, d="d", **kw):
        self.all = a, b, rest, c, d, sorted(kw.items())


class PosOnly:
    def __init__(self, a, /, b=5):
        self.a, self.b = a, b


calls("plain", Plain, 1)
calls("plain none", Plain)
calls("plain two", Plain, 1, 2)
calls("plain name", Plain, x=3)
calls("plain wrong", Plain, y=3)
calls("plain twice", Plain, 1, x=3)
calls("nothing", Nothing)
calls("nothing one", Nothing, 1)
calls("bound", Bound, 1, c=3)
calls("bound more", Bound, 1, 2, 3, 4, c=3, e=5, d=6)
calls("bound missing", Bound, 1)
calls("posonly", PosOnly, 1)
calls("posonly name", PosOnly, a=1, b=2)
calls("posonly both", PosOnly, 1, b=2)


def by_name(n):
    out = []
    for i in range(n):
        out += [Bound(i, c=i), Bound(i, i, i, c=1, z=i), PosOnly(i, b=i), Plain(x=i)]
    return [vars(o) for o in out]


print(by_name(3))


# ---- results
class Returns:
    def __init__(self, x):
        self.x = x
        if x != 1:
            return x


class Gen:
    def __init__(self, x):
        yield x


class Lambda:
    __init__ = lambda self, x: setattr(self, "x", x)


class LambdaValue:
    __init__ = lambda self, x: x


calls("returns 1", Returns, 1)
calls("returns 2", Returns, 2)
calls("returns self", Returns, [])
calls("returns None", Returns, None)
calls("gen", Gen, 1)
calls("lambda", Lambda, 1)
calls("lambda value", LambdaValue, 1)


def returns(n):
    """The TypeError belongs to the caller, whose handler gets it."""
    out = []
    for i in range(n):
        try:
            out.append(Returns(i).x)
        except TypeError as e:
            out.append(error(e))
        finally:
            out.append(i)
    return out


print(returns(4))


# ---- frames
class Looks:
    def __init__(self, x):
        self.seen = where()
        self.caller = sorted(sys._getframe(1).f_locals)
        self.mine = sorted(sys._getframe().f_locals)
        sys._getframe(1).f_locals["found"] = x


class LooksDeeper(Looks):
    def __init__(self, x):
        local = x
        super().__init__(x)
        self.again = where()


def looks(n):
    found = -1
    for i in range(n):
        o = LooksDeeper(i)
        print(o.seen, o.caller, o.mine, o.again, found)
        p = [Looks(j) for j in range(i)]
        print([q.caller for q in p], found)


looks(3)
for i in range(3):
    o = Looks(i)
    print(o.seen, i, found)


def gen_looks(n):
    for i in range(n):
        yield Looks(i).seen


print(list(gen_looks(2)))


# ---- exceptions
class Raises:
    def __init__(self, depth):
        self.depth = depth
        if depth == 0:
            raise ValueError("bottom")
        try:
            self.inner = Raises(depth - 1)
        except ValueError as e:
            if depth == 2:
                raise KeyError(depth) from e
            if depth == 3:
                [].x
            raise


def raises(n):
    out = []
    for i in range(n):
        try:
            Raises(i)
        except Exception as e:
            out.append(error(e))
        else:
            out.append("none")
    return out


for r in raises(5):
    print(r)


# ---- classes that change while __init__ runs
class Changing:
    def __init__(self, how):
        self.how = how
        change(type(self), how)
        self.after = getattr(self, "made", "by the first")


def second(self, how):
    self.how = how
    self.made = "by the second"


def change(cls, how):
    if how == "replace":
        cls.__init__ = second
    elif how == "delete":
        del cls.__init__
    elif how == "code":
        first.__code__ = second.__code__
    elif how == "defaults":
        first.__defaults__ = ("default",)
    elif how == "new":
        cls.__new__ = lambda c, *a: object.__new__(Plain)
    elif how == "bases":
        cls.__bases__ = (Other,)
    elif how == "abstract":
        cls.__abstractmethods__ = frozenset(["f"])


class Base:
    pass


class Other:
    def __init__(self, how="other"):
        self.other = how


first = Changing.__init__


def make(cls, n):
    """The class changes at the call in the middle."""
    global first
    out = []
    for i in range(n):
        first = cls.__dict__.get("__init__", first)
        try:
            o = cls("keep") if i != n // 2 else cls(cls.how)
            out.append((type(o).__name__, sorted(vars(o).items())))
        except TypeError as e:
            out.append(str(e))
        try:
            o = cls()
            out.append((type(o).__name__, sorted(vars(o).items())))
        except TypeError as e:
            out.append(str(e))
    return out


def fresh(name):
    f = Changing.__init__
    init = type(f)(f.__code__, f.__globals__, "__init__")
    init.__qualname__ = "Fresh.__init__"
    return type("Fresh", (Base,), {"__init__": init, "how": name})


for how in "replace", "delete", "code", "defaults", "new", "bases", "abstract":
    print(how, make(fresh(how), 5))


# ---- objects that change their class, and subclasses
class Shaped:
    def __init__(self, x):
        self.x = x
        if x == 2:
            self.__class__ = Plain
        self.kind = type(self).__name__


class Sub(Shaped):
    extra = 1


class SubProperty(Shaped):
    @property
    def x(self):
        return self._x * 2

    @x.setter
    def x(self, v):
        self._x = v + self.kind_of(v)

    def kind_of(self, v):
        return 10


class SubSlots(Shaped):
    __slots__ = ("y",)


class SubSetattr(Shaped):
    def __setattr__(self, name, value):
        super().__setattr__(name, (value, name))


class Meta(type):
    def __call__(cls, *args):
        o = super().__call__(*args)
        o.meta = "called"
        return o


class WithMeta(Shaped, metaclass=Meta):
    pass


class WithNew(Shaped):
    def __new__(cls, x):
        return object.__new__(cls) if x != 1 else Plain(x)


class Broken(Exception):
    def __init__(self, a, b):
        super().__init__(a)
        self.b = b


def shapes(classes, n):
    out = []
    for i in range(n):
        for cls in classes:
            try:
                o = cls(i)
                out.append((type(o).__name__, sorted(vars(o).items()), getattr(o, "x", None)))
            except TypeError as e:
                out.append(str(e))
    return out


for row in shapes([Shaped, Sub, SubProperty, SubSlots, SubSetattr, WithMeta, WithNew, Broken], 3):
    print(row)
print(vars(Broken(1, 2)), Broken(1, 2).args)


# ---- calls from C functions
print([o.x for o in map(Plain, range(4))], [o.x for o in map(functools.partial(Plain), "ab")])
print(sorted([3, 1, 2], key=lambda v: Plain(-v).x), functools.reduce(lambda a, b: Plain(a.x + b.x), map(Plain, range(5))).x)
print([type(o).__name__ for o in map(functools.partial(Bound, c=1), range(2))])


# ---- cells, functions made in __init__
class Cells:
    def __init__(self, x):
        def get():
            return x, self.k

        def put(v):
            nonlocal x
            x = v

        self.k = [x]
        self.get, self.put = get, put
        put(x + 1)


def cells(n):
    out = []
    for i in range(n):
        c = Cells(i)
        before = c.get()
        c.put("p")
        out.append((before, c.get()))
    return out


print(cells(3))


# ---- the limit of the recursion, and objects that nobody holds
class Endless:
    def __init__(self, n):
        self.next = Endless(n + 1)


def endless(times):
    out = []
    for i in range(times):
        try:
            Endless(0)
        except RecursionError as e:
            out.append((str(e), len({f.name for f in traceback.extract_tb(e.__traceback__)})))
    return out


print(endless(3))
refs = []
dead = []


class Lost:
    def __init__(self, x):
        refs.append(weakref.ref(self, lambda r, x=x: dead.append(x)))
        if x % 2:
            raise ValueError(x)


def lost(n):
    held = []
    for i in range(n):
        try:
            held.append(Lost(i))
        except ValueError:
            pass
    return held


held = lost(6)
gc.collect()
print([r() is not None for r in refs], sorted(dead))
held.clear()
gc.collect()
print([r() for r in refs], sorted(dead))


# ---- trace functions and monitoring that __init__ turns on
events = []


def tracer(frame, event, arg):
    if frame.f_code.co_filename == __file__:
        events.append((frame.f_code.co_qualname, event, frame.f_lineno))
    return tracer


class Traces:
    def __init__(self, x):
        self.x = x
        if x == 1:
            sys.settrace(tracer)
            sys._getframe().f_trace = tracer
        elif x == 3:
            sys.settrace(None)
        self.y = Plain(x)


def traces(n):
    for i in range(n):
        Traces(i)


traces(5)
print(events)
events.clear()
mon = sys.monitoring
mon.use_tool_id(3, "init")
E = mon.events
for name in "PY_START", "PY_RETURN", "PY_UNWIND", "CALL", "C_RETURN", "C_RAISE":
    if name not in ("C_RETURN", "C_RAISE"):
        mon.register_callback(3, getattr(E, name), lambda code, *rest, name=name: events.append((name, code.co_qualname, rest[0])))


class Monitors:
    def __init__(self, x):
        self.x = x
        if x == 1:
            mon.set_events(3, E.PY_START | E.PY_RETURN | E.PY_UNWIND | E.CALL)
        elif x == 3:
            mon.set_events(3, 0)
        self.y = Plain(x)
        if x == 2:
            raise ValueError(x)


def monitors(n):
    for i in range(n):
        try:
            Monitors(i)
        except ValueError:
            pass


monitors(5)
mon.free_tool_id(3)
print([(name, code) for name, code, _ in events])
