# Loads, stores and calls whose instruction has learned what it meets, when
# what it has learned stops being true. Every case runs its own copy of the
# code (a fresh site), warms it, changes something and runs it again: as it is,
# under a trace function, under sys.monitoring, and in a generator.
import gc
import sys
import types

WARM = 6
MON = sys.monitoring
TOOL = 3


def result(f, *args):
    try:
        return repr(f(*args))
    except Exception as e:
        return f"{type(e).__name__}: {e}"


def plain(f, *args):
    return result(f, *args)


def traced(f, *args):
    def tracer(frame, event, arg):
        frame.f_trace_opcodes = True
        return tracer
    sys.settrace(tracer)
    try:
        return result(f, *args)
    finally:
        sys.settrace(None)


def monitored(f, *args):
    seen = []
    MON.use_tool_id(TOOL, "site")
    MON.register_callback(TOOL, MON.events.INSTRUCTION, lambda code, at: seen.append(at))
    MON.register_callback(TOOL, MON.events.LINE, lambda code, line: None)
    MON.set_events(TOOL, MON.events.INSTRUCTION | MON.events.LINE)
    try:
        r = result(f, *args)
    finally:
        MON.set_events(TOOL, 0)
        MON.free_tool_id(TOOL)
    assert seen
    return r


WAYS = plain, traced, monitored


def fresh(source, name="f", **names):
    ns = {"__name__": "site", **names}
    exec(source, ns)
    return ns[name]


LOAD = "def f(o):\n    return o.x\n"
LOAD_TWICE = "def f(o):\n    a = o.x\n    b = o.x\n    return a, b\n"
LOAD_LOOP = "def f(o):\n    r = []\n    for _ in range(3):\n        r.append(o.x)\n    return r\n"
LOAD_GEN = "def g(o):\n    for _ in range(3):\n        yield o.x\ndef f(o):\n    return list(g(o))\n"
METHOD = "def f(o):\n    return o.x()\n"
STORE = "def f(o, v=7):\n    o.x = v\n    return sorted(vars(o).items()) if hasattr(o, '__dict__') else o.x\n"
STORE_NEW = "def f(make):\n    o = make()\n    o.x = 1\n    o.y = 2\n    return o.x, o.y, list(vars(o))\n"


def case(title, source, make, *changes):
    """Warms the site with make(), applies each change, and runs the site
    after it with the same object and with a new one."""
    out = []
    for way in WAYS:
        f = fresh(source)
        o = make()
        for _ in range(WARM):
            last = result(f, o)
        line = [last, way(f, o), plain(f, o)]
        for change in changes:
            changed = change(o)
            if changed is not None:
                o = changed
            line += [way(f, o), plain(f, o), plain(f, o)]
        out.append(line)
    assert out[0] == out[1] == out[2], (title, out)
    print(title, *out[0], sep=" | ")


def new_class(name="C", bases=(), **attrs):
    return type(name, bases, attrs)


def instance(**attrs):
    def make():
        o = new_class()()
        for k, v in attrs.items():
            setattr(o, k, v)
        return o
    return make


class Data:
    def __get__(self, obj, tp=None):
        return "data descriptor"

    def __set__(self, obj, value):
        pass


class NonData:
    def __get__(self, obj, tp=None):
        return "non-data descriptor"


def set_class(**attrs):
    def change(o):
        for k, v in attrs.items():
            setattr(type(o), k, v)
    return change


def del_class(*names):
    def change(o):
        for n in names:
            delattr(type(o), n)
    return change


def set_attr(**attrs):
    def change(o):
        for k, v in attrs.items():
            setattr(o, k, v)
    return change


def del_attr(*names):
    def change(o):
        for n in names:
            delattr(o, n)
    return change


def set_dict(d):
    def change(o):
        o.__dict__ = d
    return change


def touch_dict(o):
    vars(o)["z"] = 0


def dict_write(**attrs):
    def change(o):
        vars(o).update(attrs)
    return change


def other_class(**attrs):
    def change(o):
        o.__class__ = new_class("D", (), **attrs)
    return change


def base_change(o):
    type(o).__bases__ = (new_class("B", (), x=Data()),)


def getattribute(o):
    type(o).__getattribute__ = lambda self, name: "hook " + name


def getattr_hook(o):
    type(o).__getattr__ = lambda self, name: "missing " + name


def another(make):
    return lambda o: make()


def with_base(**attrs):
    def make():
        class Base:
            pass

        class C(Base):
            pass
        o = C()
        for k, v in attrs.items():
            setattr(o, k, v)
        return o
    return make


def slots(*names, **attrs):
    def make():
        o = new_class("S", (), __slots__=names)()
        for k, v in attrs.items():
            setattr(o, k, v)
        return o
    return make


print("-- an attribute of the instance")
for name, source in ("once", LOAD), ("twice", LOAD_TWICE), ("loop", LOAD_LOOP), ("generator", LOAD_GEN):
    make = instance(a=1, x=2)
    case(name + ": replaced", source, make, set_attr(x=3))
    case(name + ": deleted", source, make, del_attr("x"), set_attr(x=4))
    case(name + ": other deleted", source, make, del_attr("a"))
    case(name + ": other added", source, make, set_attr(b=1), set_attr(c=1))
    case(name + ": data descriptor", source, make, set_class(x=Data()), del_class("x"))
    case(name + ": non-data descriptor", source, make, set_class(x=NonData()), del_attr("x"))
    case(name + ": class value", source, make, set_class(x="class"), del_attr("x"))
    case(name + ": __dict__ touched", source, make, touch_dict, dict_write(x=5), del_attr("x"))
    case(name + ": __dict__ replaced", source, make, set_dict({"x": 6}), set_dict({}))
    case(name + ": __class__", source, make, other_class(), other_class(x=Data()), other_class(x=9))
    case(name + ": bases", source, with_base(a=1, x=2), base_change)
    case(name + ": __getattribute__", source, make, getattribute)
    case(name + ": __getattr__", source, make, getattr_hook, del_attr("x"))
    case(name + ": other order", source, make, another(instance(x=1, a=2)), another(instance(b=1, c=2, x=3)))
    case(name + ": other kinds", source, make, another(slots("x", x=1)), another(lambda: 5), another(lambda: 1.5),
         another(lambda: None), another(lambda: types.SimpleNamespace(x=8)), another(lambda: new_class("K", (), x=10)), another(make))


print("-- the site's cache changes while its instruction runs")
LOAD_SHARED = """
def f(o):
    return o.x
def again(o, n):
    return f(o) if n else None
"""


class Meta(type):
    pass


def reenter(way):
    # __getattr__ of another type runs the same site again with a third one.
    ns = {"__name__": "site"}
    exec(LOAD_SHARED, ns)
    f = ns["f"]
    a = instance(x=1)()

    class E:
        def __getattr__(self, name):
            inner = f(a), f(b)
            if self.__class__ is E:
                self.__class__ = F
            return name, inner

    class F(E):
        x = "class of F"
    b = instance(b=0, x=2)()
    r = []
    for o in a, a, a, E(), a, b, E(), E(), a, b, F(), a:
        r.append(way(f, o))
    return r


def property_changes_class(way):
    f = fresh(LOAD)

    class P:
        @property
        def x(self):
            self.__class__ = Q
            f(q)
            return "property"

    class Q:
        def __init__(self):
            self.x = "q"
    q = Q()
    r = []
    for o in q, q, q, P(), q, P(), P(), q:
        r += [way(f, o), result(f, o)]
    return r


def collected(way):
    # The collector drops caches while the instruction runs.
    f = fresh(LOAD)

    class G:
        def __getattr__(self, name):
            gc.collect()
            return name
    a = instance(x=1)()
    return [way(f, o) for o in (a, a, a, G(), a, a, G(), a)]


for f in reenter, property_changes_class, collected:
    out = [f(way) for way in WAYS]
    assert out[0] == out[1] == out[2], out
    print(f.__name__, out[0])

print("-- a tool begins in the instruction")


def tool_begins(source, first, later):
    # The second object of the site turns instruction events on while its
    # attribute is loaded, and the third one turns them off.
    f = fresh(source)
    seen = []

    class On:
        def __getattr__(self, name):
            MON.use_tool_id(TOOL, "site")
            MON.register_callback(TOOL, MON.events.INSTRUCTION, lambda code, at: seen.append(at) if code is f.__code__ else None)
            MON.set_events(TOOL, MON.events.INSTRUCTION)
            return "on"

    class Off:
        def __getattr__(self, name):
            MON.set_events(TOOL, 0)
            MON.free_tool_id(TOOL)
            return "off"
    r = [result(f, first) for _ in range(WARM)][-1:]
    for o in On(), first, later, first, Off(), first, later, first:
        r.append(result(f, o))
    assert seen
    return r


print(tool_begins(LOAD, instance(x=1)(), instance(a=0, x=2)()))
print(tool_begins(LOAD, instance(x=1)(), slots("x", x=2)()))
print(tool_begins(LOAD_TWICE, instance(x=1)(), 5))
