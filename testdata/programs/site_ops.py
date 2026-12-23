# Loads, stores and calls whose instruction has learned what it meets, when
# what it has learned stops being true. Every case runs its own copy of the
# code (a fresh site), warms it, changes something and runs it again: as it is,
# under a trace function, under sys.monitoring, and in a generator.
import gc
import io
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


def case_many(title, source, makes, *changes):
    """As case, for a site that several kinds of objects reach in turn. A change
    applies to the first object."""
    out = []
    for way in WAYS:
        f = fresh(source)
        objects = [make() for make in makes]
        for _ in range(WARM):
            line = [plain(f, o) for o in objects]
        line += [way(f, o) for o in objects]
        for change in changes:
            changed = change(objects[0])
            if changed is not None:
                objects[0] = changed
            line += [way(f, o) for o in objects] + [plain(f, o) for o in objects]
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


print("-- a method")
METHOD_LOOP = "def f(o):\n    r = []\n    for _ in range(3):\n        r.append(o.x())\n    return r\n"
METHOD_ARGS = "def f(o):\n    return o.x(1, *()), o.x(k=2), o.x(3)\n"


def with_method(**attrs):
    def make():
        class C:
            def x(self, a=0, k=0):
                return "method", a, k, sorted(vars(self))
        o = C()
        for k, v in attrs.items():
            setattr(o, k, v)
        return o
    return make


def no_dict():
    class S:
        __slots__ = ()

        def x(self, a=0, k=0):
            return "method of S", a, k
    return S()


def function(text):
    return lambda *args, **kwargs: (text, len(args), kwargs)


class Sub(list):
    def x(self, a=0, k=0):
        return "method of Sub", a, k, len(self)


class HasX:
    @classmethod
    def x(cls, a=0, k=0):
        return "class method", cls.__name__, a, k


class HasStatic:
    @staticmethod
    def x(a=0, k=0):
        return "static method", a, k


def module(name):
    def make():
        m = types.ModuleType(name)
        m.a = 1
        m.x = function("function of a module")
        return m
    return make


class Module(types.ModuleType):
    # Not a property: CPython's LOAD_ATTR_MODULE does not see one that comes
    # with a class of the module's getattr.
    def x(self):
        return "method of a module"


def to_class(cls):
    def change(o):
        o.__class__ = cls
    return change


def grow_module(o):
    for i in range(50):
        setattr(o, f"name{i}", i)


def reuse_module_entry(o):
    d = vars(o)
    x = d.pop("x")
    d["x"] = x
    assert result(lambda: o.x())[0] == "("
    d.popitem()
    d["other"] = function("wrong")


def module_getattr(o):
    vars(o)["__getattr__"] = lambda name: function("__getattr__ of a module")


for name, source in ("once", METHOD), ("loop", METHOD_LOOP), ("args", METHOD_ARGS):
    make = with_method(a=1)
    case(name + ": other added", source, make, set_attr(b=1), set_attr(c=1), del_attr("a"))
    case(name + ": shadowed", source, make, set_attr(x=function("attribute")), del_attr("x"))
    case(name + ": class changed", source, make, set_class(x=function("new")), set_class(x=5), del_class("x"))
    case(name + ": data descriptor", source, make, set_class(x=Data()))
    case(name + ": __dict__ touched", source, make, touch_dict, dict_write(x=function("in the dict")), del_attr("x"))
    case(name + ": __dict__ replaced", source, make, set_dict({"x": function("in the dict")}), set_dict({}))
    case(name + ": __class__", source, make, other_class(), other_class(x=function("of D")), to_class(HasX), to_class(HasStatic))
    case(name + ": __getattribute__", source, make, getattribute)
    case(name + ": other kinds", source, make, another(no_dict), another(Sub), another(lambda: HasX), another(HasX), another(HasStatic),
         another(module("m")), another(instance(x=function("attribute"))), another(lambda: 5), another(make))
    case(name + ": no dict", source, no_dict, set_class(x=function("new")), another(no_dict), another(make), another(lambda: None))
    case(name + ": empty instance", source, with_method(), set_attr(z=1), another(with_method()), set_attr(x=function("attribute")))
    make = module("m")
    case(name + ": module", source, make, set_attr(x=function("new")), grow_module, set_attr(x=5), del_attr("x"), module_getattr)
    case(name + ": other module", source, make, another(module("n")), another(make), another(no_dict), another(make))
    case(name + ": entry of a module reused", source, make, reuse_module_entry, set_attr(x=function("again")))
    case(name + ": class of a module", source, make, to_class(Module), del_attr("x"), to_class(types.ModuleType))

for source in "def f(o):\n    return o.upper()\n", "def f(o):\n    return o.count('a')\n", "def f(o):\n    return o.append(1), o\n", "def f(o):\n    return o.bit_length()\n":
    for first in "'abca'", "[1]", "5", "b'abca'", "[]", "2**70", "True":
        case(first, source, lambda: eval(first), *(another(lambda x=x: eval(x)) for x in ("'xa'", "[2]", "6", "1.5", "(1, 'a')", "None", "bytearray(b'a')")))

print("-- a slot, a value of the class, a class, a module")


def with_class_value(**attrs):
    def make():
        o = new_class("C", (), x="value of the class")()
        for k, v in attrs.items():
            setattr(o, k, v)
        return o
    return make


def slots_and_value():
    return new_class("S", (), __slots__=("a",), x="value beside slots")()


def a_class(meta=type, **attrs):
    return lambda: meta("C", (), {"x": "attribute of a class", **attrs})


def meta_class(**attrs):
    return type("Meta", (type,), attrs)


def set_meta(**attrs):
    def change(o):
        for k, v in attrs.items():
            setattr(type(o), k, v)
    return change


def sub_class(o):
    return type("Sub", (o,), {})


def sub_slots(o):
    n = type("Sub", (type(o),), {"__slots__": ("b",)})()
    n.x = "slot of a subclass"
    return n


for name, source in ("once", LOAD), ("twice", LOAD_TWICE), ("loop", LOAD_LOOP), ("generator", LOAD_GEN):
    make = slots("a", "x", "b", a=1, x=2)
    case(name + ": slot", source, make, set_attr(x=3), del_attr("x"), set_attr(x=4), set_attr(b=5))
    case(name + ": slot of a changed class", source, make, set_class(x="class"), del_class("x"), set_class(x=Data()))
    case(name + ": slot, other kinds", source, make, sub_slots, another(slots("x", x=1)), another(instance(x=2)), another(make), another(lambda: 5))
    case(name + ": slot, hooks", source, make, getattr_hook, del_attr("x"), getattribute)
    make = with_class_value(a=1)
    case(name + ": value of the class", source, make, set_class(x="new"), set_attr(x="own"), del_attr("x"), del_class("x"))
    case(name + ": value of the class, descriptors", source, make, set_class(x=NonData()), set_class(x=Data()), set_class(x=property(lambda self: "property")))
    case(name + ": value of the class, dict", source, make, touch_dict, dict_write(x="in the dict"), set_dict({}))
    case(name + ": value of the class, others", source, make, set_attr(b=2), another(with_class_value()), another(slots_and_value), another(instance(x=3)))
    case(name + ": value beside slots", source, slots_and_value, set_class(x="new"), set_attr(a=1), set_class(x=NonData()), getattribute)
    make = a_class()
    case(name + ": class", source, make, set_attr(x="new"), sub_class, set_attr(x=NonData()), set_attr(x=Data()), del_attr("x"))
    case(name + ": class, others", source, make, another(a_class(meta_class())), another(make), another(lambda: 5), another(instance(x=1)))
    make = lambda: a_class(meta_class())()
    case(name + ": metaclass", source, make, set_attr(x="new"), set_meta(x="of the metaclass"), set_meta(x=Data()), del_class("x"), del_attr("x"))
    case(name + ": metaclass, hooks", source, make, getattribute)
    case(name + ": metaclass, __getattr__", source, make, getattr_hook, del_attr("x"))
    make = module("m")
    case(name + ": module", source.replace("o.x", "o.a"), make, set_attr(a=2), grow_module, del_attr("a"), set_attr(__getattr__=lambda name: "hook " + name))
    case(name + ": module, others", source.replace("o.x", "o.a"), make, another(module("n")), another(instance(a=3)), another(make), to_class(Module))

print("-- a site with several types and shapes")
FOUR = [instance(x=1), instance(a=0, x=2), instance(b=0, c=0, x=3), with_base(x=4)]


def module_with_x():
    m = types.ModuleType("m")
    m.x = "module"
    return m


def two_shapes(first, second):
    # Instances of one class, whose attributes came in another order.
    def make_first():
        nonlocal cls
        cls = new_class()
        return filled(first)

    def filled(names):
        o = cls()
        for n in names:
            setattr(o, n, n.upper())
        return o
    cls = None
    return [make_first, lambda: filled(second)]


for name, source in ("once", LOAD), ("twice", LOAD_TWICE), ("loop", LOAD_LOOP), ("generator", LOAD_GEN):
    for n in 2, 3, 4:
        makes = FOUR[:n]
        case_many(f"{name}: {n} types", source, makes, set_attr(x=5), del_attr("x"), set_attr(x=6), set_class(x=Data()), del_class("x"))
        case_many(f"{name}: {n} types, others", source, makes, another(slots("x", x=7)), another(lambda: 5), another(FOUR[0]), touch_dict, set_dict({"x": 8}))
    case_many(name + ": five types", source, FOUR + [instance(d=1, e=1, x=5)], set_attr(x=6), getattribute)
    case_many(name + ": mixed kinds", source, [instance(x=1), slots("x", x=2), with_class_value(), a_class(), module_with_x], set_attr(x=6), del_attr("x"))
    case_many(name + ": two shapes", source, two_shapes("ax", "xa"), set_attr(x=1), set_attr(b=1), del_attr("a"), del_attr("x"), set_class(x=Data()))
    case_many(name + ": two shapes, value of the class", source, two_shapes("abx", "ab"), set_class(x="class"), set_class(x="again"), del_class("x"))

METHODS = [with_method(), with_method(a=1), no_dict, with_method(b=1, c=2)]
for name, source in ("once", METHOD), ("loop", METHOD_LOOP), ("args", METHOD_ARGS):
    for n in 2, 3, 4:
        makes = METHODS[:n]
        case_many(f"{name}: methods of {n} types", source, makes, set_class(x=function("new")), set_attr(x=function("own")), del_attr("x"), touch_dict)
        case_many(f"{name}: methods of {n} types, others", source, makes, another(Sub), another(HasX), another(METHODS[0]), getattribute)
    case_many(name + ": mixed methods", source, [Sub, no_dict, with_method(), module("m"), lambda: HasX])
    case(name + ": lazy dict", source, Sub, set_attr(a=1), del_attr("a"), another(Sub), set_attr(x=function("own")), del_attr("x"))
    case(name + ": lazy dict, class", source, lambda: type("Sub2", (Sub,), {})(), set_class(x=function("new")), set_class(x=Data()), del_class("x"), to_class(Sub))

TELL = "def f(o):\n    return o.tell(), o.tell()\n"
make = lambda: io.BytesIO(b"abc")
case("dict made later", TELL, make, set_attr(a=1), del_attr("a"), another(make), set_attr(tell=function("own")), del_attr("tell"))
case("dict made later, others", TELL, make, another(lambda: io.StringIO("a")), another(make), another(lambda: 5), another(instance(tell=function("own"))))
case_many("dict made later, two types", TELL, [make, io.StringIO], set_attr(tell=function("own")), del_attr("tell"), touch_dict)

print("-- a store")
STORE_LOOP = "def f(o):\n    for i in range(3):\n        o.x = i, type(o.x).__name__ if hasattr(o, 'x') else None\n    return o.x\n"
STORE_TWICE = "def f(o):\n    o.x = 1\n    o.y = o.x = 2\n    return o.x, o.y\n"


class Records:
    def __get__(self, obj, tp=None):
        return vars(obj).get("stored") if obj else self

    def __set__(self, obj, value):
        vars(obj).setdefault("stored", []).append(value)


def setattr_hook(o):
    type(o).__setattr__ = lambda self, name, value: object.__setattr__(self, name, ("hook", value))


def no_attribute(o):
    def refuse(self, name, value):
        raise AttributeError("no " + name)
    type(o).__setattr__ = refuse


for name, source in ("once", STORE), ("loop", STORE_LOOP), ("twice", STORE_TWICE):
    make = instance(a=1, x=2, y=3)
    case(name + ": replaced", source, make, set_attr(b=1), del_attr("x"), del_attr("a"), del_attr("y"))
    case(name + ": class", source, make, set_class(x=Records()), del_class("x"), set_class(x="class"), set_class(x=property(lambda self: 5)))
    case(name + ": hooks", source, make, setattr_hook, no_attribute)
    case(name + ": dict", source, make, touch_dict, set_dict({"x": 0, "y": 0}), set_dict({}))
    case(name + ": others", source, make, another(instance(x=1, y=1)), another(slots("x", "y", y=1)), another(lambda: 5), another(lambda: None), another(make),
         another(lambda: types.SimpleNamespace(y=0)), another(make), other_class())
    make = slots("a", "x", "y", a=1, x=2, y=3)
    case(name + ": slot", source, make, del_attr("x"), set_class(x="read-only"), set_class(x=Data()))
    case(name + ": slot, others", source, make, sub_slots, another(slots("y", "x", y=1)), another(slots("y", y=1)), another(instance(y=1)), setattr_hook)
    makes = [instance(x=1, y=1), instance(y=1, x=1), slots("x", "y", x=1, y=1), with_base(x=1, y=1)]
    for n in 2, 3, 4:
        case_many(f"{name}: {n} types", source, makes[:n], del_attr("x"), touch_dict, setattr_hook)
    case_many(name + ": two shapes", source, two_shapes("axy", "xya"), del_attr("x"), set_class(x=Records()))


def constructor(title, init, *changes):
    """Changes of the class of a constructor that has made objects."""
    out = []
    for way in WAYS:
        ns = {"__name__": "site", "Base": type("Base", (), {})}
        exec("class C(Base):\n    def __init__(self, n):\n" + "".join(f"        {line}\n" for line in init.splitlines()) + "def f(n):\n    return list(vars(C(n)).items())\n", ns)
        f, cls = ns["f"], ns["C"]
        line = [plain(f, n) for n in (0, 1, 2) * WARM][-3:]
        for change in changes:
            change(cls)
            line += [way(f, n) for n in (0, 1, 2)] + [plain(f, n) for n in (0, 1, 2)]
        out.append(line)
    assert out[0] == out[1] == out[2], (title, out)
    print(title, *out[0], sep=" | ")


INITS = {
    "straight": "self.a = n\nself.b = self.a, 1\nself.c = self.d = None",
    "many": "\n".join(f"self.a{i} = n + {i}" for i in range(40)),
    "branches": "if n:\n    self.a = 1\nself.b = 2\nif n > 1:\n    self.c = 3\nself.a = 4",
    "deletes": "self.a = self.b = 1\nif n:\n    del self.a\nself.c = 2\nself.a = 3",
    "looks": "self.a = 1\nif n:\n    vars(self)\nself.b = 2\nif n > 1:\n    vars(self)['c'] = 5\nself.c = 3",
}
for name, init in INITS.items():
    constructor(name, init, lambda c: None)
    constructor(name + ": data descriptor", init, lambda c: setattr(c, "b", Records()), lambda c: delattr(c, "b"))
    constructor(name + ": of the base", init, lambda c: setattr(c.__bases__[0], "a", Records()), lambda c: setattr(c.__bases__[0], "a", 1))
    constructor(name + ": __setattr__", init, lambda c: setattr(c, "__setattr__", lambda self, k, v: object.__setattr__(self, k + k, v)), lambda c: delattr(c, "__setattr__"))

print("-- a name of the globals or of the builtins")
GLOBAL = "x = 1\nlast = 0\ndef f(o=None):\n    return x\n"
GLOBAL_CALL = "def x():\n    return 1\nlast = 0\ndef f(o=None):\n    return x()\n"
GLOBAL_LOOP = "x = 1\nlast = 0\ndef f(o=None):\n    r = []\n    for i in range(3):\n        r.append(x)\n    return r\n"
BUILTIN = "last = 0\ndef f(o=None):\n    return len\n"
BUILTIN_CALL = "last = 0\ndef f(o=None):\n    return len('abc')\n"
NAMES = {"GLOBAL": GLOBAL, "GLOBAL_CALL": GLOBAL_CALL, "GLOBAL_LOOP": GLOBAL_LOOP, "BUILTIN": BUILTIN, "BUILTIN_CALL": BUILTIN_CALL}


def names(title, *changes):
    """As case, for changes of the globals ns of the site, which may return
    another function of the same code."""
    for source in NAMES:
        out = []
        for way in WAYS:
            ns = {"__name__": "site", "__builtins__": dict(vars(__builtins__))}
            exec(NAMES[source], ns)
            f = ns["f"]
            for _ in range(WARM):
                last = result(f)
            line = [last, way(f), plain(f)]
            for change in changes:
                f = change(ns) or f
                line += [way(f), plain(f), plain(f)]
            out.append([str(x).split(" at 0x")[0] for x in line])
        assert out[0] == out[1] == out[2], (title, source, out)
        print(source, title, *out[0], sep=" | ")


def bind(**values):
    return lambda ns: ns.update(values)


def unbind(*keys):
    def change(ns):
        for k in keys:
            ns.pop(k, None)
    return change


def grow(ns):
    for i in range(100):
        ns[f"name{i}"] = i


def builtins(**values):
    return lambda ns: ns["__builtins__"].update(values)


def no_builtin(ns):
    ns["__builtins__"].pop("len", None)


def grow_builtins(ns):
    for i in range(300):
        ns["__builtins__"][f"name{i}"] = i


def reuse_entry(ns):
    # popitem gives the last entry of the table to the next key.
    f = ns["f"]
    x = ns.pop("x", None)
    ns["x"] = x
    for _ in range(WARM):
        result(f)
    assert ns.popitem() == ("x", x)
    ns["other"] = "wrong"


def other_globals(ns):
    return types.FunctionType(ns["f"].__code__, {"x": lambda: "other", "len": lambda s: "other len"}, "f", (None,))


def same_globals_again(ns):
    return ns["f"]


names("rebound", bind(x=2, len=3), bind(x=lambda: 4, len=lambda s: 5))
names("deleted", unbind("x"), bind(x=lambda: 6), unbind("x"))
names("others", bind(y=1, z=2), unbind("y"), grow, unbind("name5"))
names("shadowed", bind(len=lambda s: 7), unbind("len"), bind(len=8))
names("builtins changed", builtins(len=lambda s: 9), builtins(x=10), no_builtin, grow_builtins, builtins(len=lambda s: 11))
names("table grows", grow, grow_builtins, bind(x=12), builtins(len=13))
names("entry reused", reuse_entry, bind(x=14))
names("cleared", lambda ns: ns.clear(), bind(x=15, len=16))
names("other globals", other_globals, same_globals_again, bind(x=17, len=18), other_globals)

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


def store_changes_site(way):
    # The __set__ and the __setattr__ of other types store at the same site.
    f = fresh("def f(o, v):\n    o.x = v\n    return o.x\n")
    a, b = instance(x=1)(), instance(b=0, x=2)()

    class S:
        def __init__(self):
            self.log = []

        @property
        def x(self):
            return self.log

        @x.setter
        def x(self, v):
            self.log.append((v, f(a, v), f(b, v)))

    class H:
        def __setattr__(self, name, v):
            object.__setattr__(self, name, (f(a, v), v))
    r = []
    for n, o in enumerate([a, a, a, S(), a, b, H(), H(), S(), a, b]):
        r.append(way(f, o, n))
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


for f in reenter, property_changes_class, store_changes_site, collected:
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
