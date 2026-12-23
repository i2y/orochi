# Items of arrays and bytearrays, tests of truth and membership in sets: what
# evalFast decides itself and what it leaves to the methods of the operands, at
# sites that have met other types before.
import math
import warnings
from array import array

warnings.simplefilter("ignore")  # the type code u
log = []


def told(f, *args):
    # Calls in a row of one method count once: whether the search in a set
    # comes to the same entry again depends on addresses.
    log.clear()
    try:
        r = f(*args)
    except Exception as e:
        r = f"{type(e).__name__}({e})"
    if isinstance(r, float) and math.isnan(r):
        r = "nan"
    return (type(r).__name__[0] + ":" + (repr(r) if not isinstance(r, str) else r)) + (log and " <" + " ".join(x for i, x in enumerate(log) if log[i - 1 : i] != [x]) + ">" or "")


def get(a, i):
    return a[i]


def put(a, i, v):
    a[i] = v


def true(a):
    if a:
        return 1
    return 0


def false(a):
    if not a:
        return 0
    return 1


def isin(k, s):
    return k in s


def notin(k, s):
    if k not in s:
        return 0
    return 1


class Sub(array):
    pass


class Loud(array):
    def __getitem__(self, i):
        log.append("getitem")
        return super().__getitem__(i)

    def __setitem__(self, i, v):
        log.append("setitem")
        super().__setitem__(i, v)


class Index:
    def __init__(self, n):
        self.n = n

    def __index__(self):
        log.append("index")
        return self.n

    def __float__(self):
        log.append("float")
        return self.n + 0.5


class Bytes(bytearray):
    pass


class LoudBytes(bytearray):
    def __setitem__(self, i, v):
        log.append("setitem")
        super().__setitem__(i, v)


for _ in range(3):
    get([1], 0), put([1], 0, 1), true([1]), false(""), isin(1, {1}), notin(1, {2})

print("-- arrays")
FILL = {"u": "ab\u3042\U0001f600", "w": "ab\u3042\U0001f600", "f": [1.5, -0.0, float("inf"), float("nan")], "d": [1.5, -0.0, 1e300, float("nan")], "Zf": [1j, 2.5, 0j, 3 - 1j], "Zd": [1j, 2.5, 0j, 3 - 1j], "e": [1.5, 0.0, 2.0, -1.0]}
LIMITS = {"b": 7, "B": 8, "h": 15, "H": 16, "i": 31, "I": 32, "l": 63, "L": 64, "q": 63, "Q": 64}
VALUES = [0, 1, -1, 127, 128, -128, -129, 255, 256, 2**15, -(2**15) - 1, 2**16, 2**31 - 1, 2**31, -(2**31), -(2**31) - 1, 2**32 - 1, 2**32, 2**63 - 1, 2**63, -(2**63), 2**64, 1.5, -0.0, 1e300, True, None, "a", "\u3042", "ab", 1j, Index(3)]
for code in "bBuwhHiIlLqQefd":
    data = FILL.get(code) or [0, 1, (1 << LIMITS[code]) - 1, 0 if code in "BHILQ" else -(1 << LIMITS[code])]
    for cls in array, Sub, Loud:
        a = cls(code, data)
        print(code, cls.__name__, *(told(get, a, i) for i in (0, 1, 2, 3, 4, -1, -4, -5, True, 2**62, -(2**62), 2**70, 1.0, None, Index(2))), told(get, a, slice(1, 3)))
        for v in VALUES:
            r = [told(put, a, i, v) for i in (0, -1, 4, -5, Index(1), 2**70)]
            print("  ", repr(v) if not isinstance(v, Index) else "Index", *dict.fromkeys(r), [told(get, a, i) for i in range(4)])
    a = array(code)
    print(code, "empty", told(get, a, 0), told(get, a, -1), told(put, a, 0, data[0]), told(true, a), told(false, a))
    a.extend(array(code, data))
    a.pop(0)
    view = memoryview(a) if code not in "uw" else None
    print(code, "after pop", [told(get, a, i) for i in range(-4, 4)], told(put, a, 0, data[1]), told(get, a, 0), told(a.append, data[1]))

print("-- bytearrays")
for cls in bytearray, Bytes, LoudBytes:
    b = cls(b"0123456789")
    del b[:3]
    for v in 0, 65, 255, 256, -1, True, 2**70, 65.0, None, "A", b"A", Index(66):
        print(cls.__name__, *(told(put, b, i, v) for i in (0, -1, 6, 7, -7, -8, Index(2), 2**70, None)), bytes(b))
    with memoryview(b):
        print(told(put, b, 1, 90), told(put, b, slice(0, 1), b""), bytes(b))
    b.clear()
    print(told(put, b, 0, 1), told(put, b, -1, 1), told(true, b), told(false, b))
print(told(put, b"abc", 0, 1), told(put, (1,), 0, 1), told(put, "a", 0, 1), told(put, None, 0, 1.5), told(put, range(3), 0, 1.5))

print("-- truth")


class Len(bytes):
    def __len__(self):
        log.append("len")
        return 0


class Bool(frozenset):
    def __bool__(self):
        log.append("bool")
        return False


class PlainBytes(bytes):
    pass


class PlainSet(set):
    pass


for x in b"", b"a", bytes(3), Len(b"a"), PlainBytes(), PlainBytes(b"a"), set(), {0}, PlainSet(), PlainSet([1]), frozenset(), frozenset([0]), Bool([1]), bytearray(), bytearray(1), range(0), range(1), memoryview(b""), memoryview(b"a"), {}.keys(), {1: 1}.keys(), array("i"), array("i", [0]):
    print(type(x).__name__, told(true, x), told(false, x), end="; ")
print()

print("-- sets")


class Node:
    pass


class Meta(type):
    def __eq__(cls, other):
        log.append("Meta.eq")
        return cls is other

    def __hash__(cls):
        log.append("Meta.hash")
        return 7


class Seven(metaclass=Meta):
    pass


class Text(str):
    pass


class LoudText(str):
    def __eq__(self, other):
        log.append("eq")
        return str.__eq__(self, other)

    def __hash__(self):
        log.append("hash")
        return str.__hash__(self)


class Twin:
    """has the hash of what it is made from, and is equal to it when told so"""

    def __init__(self, of, equal):
        self.h, self.equal = hash(of), equal

    def __hash__(self):
        log.append("hash")
        return self.h

    def __eq__(self, other):
        log.append("eq")
        return self.equal


class Unhashable:
    __hash__ = None


long, wide = "x" * 40, "\u3042\u3044"
nodes = [Node() for _ in range(40)]
n, m = nodes[:2]
KEYS = {
    "a": "a", "''": "", "made": "".join(["a", "b"]), "ab": "ab", "long": "".join(["x"] * 40), "short": "x" * 39, "wide": "".join(["\u3042", "\u3044"]), "Text": Text("a"), "LoudText": LoudText("a"), "n": n, "m": m, "last": nodes[-1], "int": int, "str": str, "Seven": Seven,
    "None": None, "...": ..., "1": 1, "True": True, "1.0": 1.0, "0": 0, "big": 2**70, "b'a'": b"a", "()": (), "len": len, "list": [], "Unhashable": Unhashable(), "set": {1}, "twin a": Twin("a", True), "no twin a": Twin("a", False), "twin n": Twin(n, True), "no twin n": Twin(n, False),
}
holes = {str(i) for i in range(50)} | {"a", long}
for i in range(49):
    holes.discard(str(i))
SETS = {
    "empty": set(), "strs": {"a", "ab", long, wide, ""}, "nodes": set(nodes), "types": {int, list, Seven}, "mixed": {None, 1, "a", n, 2.5, b"a", ()}, "twins": {Twin("a", True), Twin(n, True)}, "no twins": {Twin("a", False), Twin(n, False), "ab"},
    "loud": {LoudText("a"), LoudText("ab")}, "many": {str(i) for i in range(3000)} | {"a"}, "holes": holes, "ints": set(range(20)), "text": {Text("a")},
}
for name, s in SETS.items():
    for cls in set, frozenset, PlainSet:
        print(name, cls.__name__, *(f"{k}={told(isin, key, t)}{told(notin, key, t)}" for t in [cls(s)] for k, key in KEYS.items()))
many = SETS["many"]
print(sum(isin(str(i), many) for i in range(-100, 4000)), sum(notin(str(i), holes) for i in range(60)), sum(isin(x, set(nodes[::2])) for x in nodes))

print("-- a class that gets a hash and an ==, and loses them")
s = {n, "a"}
print(told(isin, n, s), told(isin, m, s))
Node.__eq__ = lambda self, other: log.append("eq") or True
print(told(isin, n, s), told(isin, m, s))
Node.__hash__ = lambda self: log.append("hash") or hash("a")
print(told(isin, n, s), told(isin, m, s))
del Node.__eq__
print(told(isin, n, s), told(isin, m, s))
del Node.__hash__
print(told(isin, n, s), told(isin, m, s))
Node.__hash__ = None
print(told(isin, n, s), told(isin, m, s))


class Shrinks:
    def __hash__(self):
        return hash("a")

    def __eq__(self, other):
        log.append(str(len(shrinking)))
        shrinking.clear()
        return False


shrinking = {Shrinks(), 1, 2}
print(told(isin, "a", shrinking), shrinking)
