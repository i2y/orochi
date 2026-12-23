# Comparisons by identity, tests of truth and membership in short lists and
# tuples: what the interpreter decides itself, and what it must leave to the
# methods of the operands, at sites that have met something else before.
import enum
import sys

WARM = 3
log = []


class Plain:
    pass


class Child(Plain):
    pass


class Slots:
    __slots__ = ()


class Color(enum.Enum):
    RED = 1
    BLUE = 2


class Flag(enum.IntFlag):
    A = 1
    B = 2


class Equal:
    def __eq__(self, other):
        log.append("Equal.__eq__")
        return True

    __hash__ = None


class Unequal:
    def __ne__(self, other):
        log.append("Unequal.__ne__")
        return False


class Ordered:
    def __lt__(self, other):
        return True


class ChildEqual(Plain):
    def __eq__(self, other):
        log.append("ChildEqual.__eq__")
        return NotImplemented

    __hash__ = object.__hash__


class Raises:
    def __eq__(self, other):
        raise ValueError("eq")

    def __bool__(self):
        raise ValueError("bool")

    __hash__ = None


class Empty:
    def __len__(self):
        log.append("Empty.__len__")
        return 0


class False_:
    def __bool__(self):
        log.append("False_.__bool__")
        return False


class BadLen:
    def __len__(self):
        return -1


class BadBool:
    def __bool__(self):
        return 1


class Text(str):
    def __eq__(self, other):
        log.append("Text.__eq__")
        return True

    __hash__ = str.__hash__


class Whole(int):
    pass


class Meta(type):
    def __eq__(cls, other):
        log.append("Meta.__eq__")
        return True

    __hash__ = type.__hash__

    def __bool__(cls):
        return False


class WithMeta(metaclass=Meta):
    pass


nan = float("nan")
p, q, c, s = Plain(), Plain(), Child(), Slots()
VALUES = {
    "p": p, "q": q, "c": c, "s": s, "RED": Color.RED, "BLUE": Color.BLUE, "Flag.A": Flag.A, "Equal": Equal(), "Unequal": Unequal(), "Ordered": Ordered(),
    "ChildEqual": ChildEqual(), "Raises": Raises(), "None": None, "...": ..., "NotImplemented": NotImplemented, "True": True, "False": False, "0": 0, "1": 1, "big": 2**70,
    "1.0": 1.0, "nan": nan, "''": "", "'a'": "a", "'ab'": "ab", "'\u3042'": "\u3042", "'\u3042b'": "\u3042b"[:1] + "b", "Text": Text("a"), "Whole": Whole(1), "b'a'": b"a", "()": (), "[]": [], "[1]": [1],
    "{}": {}, "{1}": {1}, "set()": set(), "Plain": Plain, "WithMeta": WithMeta, "int": int, "len": len, "lambda": lambda: 0, "method": "a".upper, "bound": p.__init__, "module": sys,
    "Empty": Empty(), "False_": False_(), "BadLen": BadLen(), "BadBool": BadBool(), "object": object(), "range(0)": range(0), "iter": iter([]), "generator": (i for i in ()),
}


def fresh(source):
    ns = {}
    exec(source, ns)
    return ns["f"]


def told(f, *args):
    log.clear()
    try:
        r = f(*args)
    except Exception as e:
        r = f"{type(e).__name__}({e})"
    return {True: "1", False: "0"}.get(r, r) if isinstance(r, (bool, str)) else "?", log.copy()


def show(name, results):
    calls = [(k, r, calls) for k, (r, calls) in results if calls or len(r) != 1]
    print(name, "".join(r for _, (r, _) in results if len(r) == 1), *calls)


COMPARE = {
    "value": "def f(a, b):\n    return a OP b\n",
    "if": "def f(a, b):\n    if a OP b:\n        return True\n    return False\n",
    "not": "def f(a, b):\n    if not a OP b:\n        return False\n    return True\n",
}
for op in "==", "!=":
    for name, source in COMPARE.items():
        f = fresh(source.replace("OP", op))
        for _ in range(WARM):
            f(p, q), f(p, p)
        for k, a in VALUES.items():
            show(f"{name} {op} {k}", [(l, told(f, a, b)) for l, b in VALUES.items()])

print("-- a class that gets a method, and loses it")
f, g = fresh(COMPARE["if"].replace("OP", "==")), fresh(COMPARE["if"].replace("OP", "!="))
t, h = fresh("def f(a):\n    if a:\n        return True\n    return False\n"), fresh("def f(a, b):\n    return a in (0, 'x', b)\n")


def all_of(a, b):
    return [told(f, a, b), told(f, b, a), told(g, a, b), told(t, a), told(h, a, b), told(h, b, a)]


print(all_of(p, q), all_of(p, c), all_of(c, p))
for cls in Plain, Child:
    for name, value in ("__eq__", True), ("__ne__", True), ("__bool__", False), ("__len__", 0):
        setattr(cls, name, lambda *args, value=value, name=name: log.append(name) or value)
        print(cls.__name__, name, all_of(p, q), all_of(p, c), all_of(c, p))
        delattr(cls, name)
        print(cls.__name__, "without", all_of(p, q), all_of(p, c), all_of(c, p))
Plain.__eq__ = None
print(told(f, p, q), told(f, p, 1), told(g, p, q))
del Plain.__eq__
p.__eq__ = lambda other: True
p.__bool__ = lambda: False
print(all_of(p, q))
del p.__eq__, p.__bool__

print("-- truth")
TRUTH = {
    "if": "def f(a):\n    if a:\n        return True\n    return False\n",
    "if not": "def f(a):\n    if not a:\n        return False\n    return True\n",
    "or": "def f(a):\n    return (a or 7) == 7\n",
    "and": "def f(a):\n    return (a and 7) == 7\n",
    "while": "def f(a):\n    n = 0\n    while a:\n        n += 1\n        if n == 3:\n            break\n    return n == 3\n",
    "none": "def f(a):\n    return (1 if a is None else 2) == 1\n",
    "not none": "def f(a):\n    if a is not None:\n        return True\n    return False\n",
    "assert": "def f(a):\n    assert a, 'no'\n    return True\n",
}
for name, source in TRUTH.items():
    for first in True, None, 1, p:
        f = fresh(source)
        for _ in range(WARM):
            told(f, first)
        show(f"{name} {first is p or first}", [(k, told(f, a)) for k, a in VALUES.items()])

print("-- membership")
SEQUENCES = [
    ("ints", (0, 1, 2, 3)), ("one", (1,)), ("strs", ("a", "b", "ab", "\u3042", "")), ("mixed", (None, 0, "a", p, Color.RED)), ("bools", (True, False)), ("floats", (1.0, nan)), ("nan", (nan,)),
    ("late", (p, "x", None, 5, Equal())), ("raises", (0, "a", Raises())), ("raises after", (1, "a", p, None, Raises())), ("big", (2**70, 1)), ("types", (int, Plain, WithMeta)), ("bytes", (b"a", bytearray(b"a"))),
    ("texts", (Text("b"),)), ("empty", ()), ("nested", ((), [], {})), ("long", tuple(range(100, 140)) + (1, "a", p)), ("32", tuple(range(100, 131)) + (1,)), ("33", tuple(range(100, 132)) + (1,)), ("others", (len, sys, ..., NotImplemented)),
]
for op in "in", "not in":
    for name, source in ("value", "def f(a, b):\n    return a OP b\n"), ("if", "def f(a, b):\n    if a OP b:\n        return True\n    return False\n"):
        f = fresh(source.replace("OP", op))
        for what, items in SEQUENCES:
            for kind in tuple, list:
                show(f"{name} {op} {what} {kind.__name__}", [(k, told(f, a, kind(items))) for k, a in VALUES.items()])


class Shrinks:
    def __eq__(self, other):
        log.append(len(shrinking))
        shrinking.clear()
        return False


f = fresh("def f(a, b):\n    return a in b\n")
shrinking = [0, "b", Shrinks(), 1]
print(told(f, 1, shrinking), shrinking)
word = "ab"
print([f(w, ["".join(["a", "b"]), "zz"]) for w in (word, "".join("ab"), "az", "a", "abc", "zz")], [f("".join("x" * n), ("x" * n, "y" * n)) for n in range(6)])
