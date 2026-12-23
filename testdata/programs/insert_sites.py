# New keys in dicts and sets: the order, the sizes, tables that grow or hold
# deleted entries, keys of one hash and different types, and whoever watches a
# dict (iterators, the caches of names).
import builtins
import sys
from collections import Counter, OrderedDict, defaultdict

log = []


def put(d, k, v):
    d[k] = v


def told(f, *args):
    log.clear()
    try:
        r = f(*args)
    except Exception as e:
        r = f"{type(e).__name__}({e})"
    return r, log.copy()


class Text(str):
    def __eq__(self, other):
        log.append("Text.eq")
        return str.__eq__(self, other)

    __hash__ = str.__hash__


class Whole(int):
    pass


class Same:
    def __init__(self, h, equal):
        self.h, self.equal = h, equal

    def __hash__(self):
        log.append("hash")
        return self.h

    def __eq__(self, other):
        log.append("eq")
        return self.equal

    def __repr__(self):
        return f"Same({self.equal})"


class Loud(dict):
    def __setitem__(self, k, v):
        log.append(f"set {k}")
        dict.__setitem__(self, k, v)


class Quiet(dict):
    pass


for _ in range(3):
    put({}, 1, 2), put({}, "a", 1), put([0], 0, 1)

KEYS = ["a", "b", "ab", "", "\u3042", "x" * 40, "".join(["a", "b"]), 0, 1, -1, -2, 2**61 - 2, 2**61 - 1, 2**61, 2**63 - 1, -(2**63), 2**70, True, 1.0, 2.5, None, (), (1, "a"), Text("a"), Whole(1), Same(1, True), Same(1, False), int, [], {}]
print("-- one key after another")
for cls in dict, Quiet, Loud, OrderedDict, Counter, lambda: defaultdict(int):
    for step in 1, 7, 11, 13:
        d = cls()
        for i in range(len(KEYS)):
            k = KEYS[i * step % len(KEYS)]
            r = told(put, d, k, i)
            if r != (None, []):
                print(type(d).__name__, step, i, r)
        print(type(d).__name__, step, len(d), sys.getsizeof(d) if cls is dict else "", list(d.items()))
for step in 1, 7, 11, 13:
    print("display", step, told(lambda: {k: i for i, k in enumerate(KEYS[i * step % len(KEYS)] for i in range(len(KEYS) - 2)) if not isinstance(k, (list, dict))}))
    print("display", step, told(lambda: {k: k for k in [KEYS[i * step % 9] for i in range(9)]}), told(lambda: {k: 0 for k in [1, "a", 2, "b"]}), told(lambda: {k: 0 for k in ["a", 1, []]}))
    s = told(lambda: {k for k in [KEYS[i * step % 28] for i in range(28)]})
    print("set", step, len(s[0]), "a" in s[0], 1 in s[0], [x for x in s[1] if x != "eq"], told(lambda: {k for k in [1, "a", []]}))

print("-- growing")
for make in (lambda i: i), str, (lambda i: i * 8), (lambda i: -i), (lambda i: i * 2**20 + 7), (lambda i: "k" * i):
    d, s, sizes, setsizes = {}, set(), [], []
    for i in range(700):
        put(d, make(i), i)
        sizes.append(sys.getsizeof(d))
        s |= {make(i)}
    print(len(d), list(d.values()) == list(range(len(d))) or len(d), sorted(set(sizes)), [sizes.index(x) for x in sorted(set(sizes))], [d[make(i)] for i in range(0, 700, 99)])
    for n in 0, 1, 4, 5, 6, 10, 11, 21, 22, 85, 300:
        t = {make(i) for i in range(n)}
        c = {make(i): i for i in range(n)}
        print(n, len(t), sys.getsizeof(t), sys.getsizeof(c), list(c.values())[-3:], all(make(i) in t for i in range(n)), list(t)[:12] if isinstance(make(1), int) else "", end="; ")
    print()

print("-- small dicts from everywhere")


def kwargs(**kw):
    return kw


def passed(d):
    return kwargs(**d)


class Holder:
    pass


def attributes(d):
    o = Holder()
    for k, v in d.items():
        setattr(o, k, v)
    return vars(o)


def display(d):
    a, b, c = (*d.values(), 0, 0, 0)[:3]
    return [{}, {"a": a}, {"a": a, "b": b}, {"a": a, "b": b, "c": c}][len(d)]


def merged(d):
    return {**d}


SOURCES = {
    "display": display, "dict": dict, "pairs": lambda d: dict(list(d.items())), "kwargs": lambda d: dict(**d), "copy": lambda d: d.copy(), "or": lambda d: d | {}, "merged": merged, "passed": passed, "comprehension": lambda d: {k: v for k, v in d.items()},
    "fromkeys": lambda d: dict.fromkeys(d, 0), "zip": lambda d: dict(zip(d, d.values())), "attributes": attributes, "Quiet": Quiet, "popped": lambda d: [x := {**d, "z": 9}, x.pop("z")][0], "popitem": lambda d: [x := {**d, "z": 9}, x.popitem()][0], "update": lambda d: [x := {}, x.update(d)][0],
}
NEW = {"strs": ["n1", "a", "n2", "n3", "b", "n4", "n5", "n6", "n7"], "ints": [5, 13, 0, 8, 16, 1, 5, 21], "mixed": ["n1", 1, "n2", None, "n1", 2.0, 2, "n3"]}


def fill(d, keys, sized=True):
    out = []
    for i, k in enumerate(keys):
        d[k] = i
        out.append((len(d), sys.getsizeof(d) if sized and type(d) is dict else 0))
    return out


for name, make in SOURCES.items():
    for n in range(4):
        of = dict(list({"a": 1, "b": 2, "c": 3}.items())[:n])
        for kind, keys in NEW.items():
            results = []
            for round in range(4):
                d = make(of)
                # The dict of an instance shares its keys with the class in
                # CPython, and its size depends on the instances before it.
                sized = name != "attributes"
                size = sys.getsizeof(d) if sized and type(d) is dict else 0
                sizes = fill(d, keys, sized)
                e = make(of)
                put(e, "x", 1), put(e, "a", 2), put(e, "y", 3), put(e, "z", 4), put(e, "w", 5), put(e, "v", 6)
                results.append((size, sizes, list(d.items()), list(e.items()), d.get("n3"), d.get("c"), "n2" in d, 5 in d))
            print(name, n, kind, results[0], all(r == results[0] for r in results), of)
for n in range(5):
    small = [{i: i for i in range(n)}, dict.fromkeys(range(n)), {**{i: i for i in range(n)}}, {i: i for i in range(n)}.copy()]
    small.append({0: 0} if n == 1 else {0: 0, 1: 1} if n == 2 else {0: 0, 1: 1, 2: 2} if n == 3 else {})
    for d in small:
        r = fill(d, [8, 0, 16, 24, 1, 32, 9, 7])
        print(n, r, list(d), [k in d for k in (0, 1, 2, 3, 7, 8, 9, 16, 40)], end="; ")
    print()
keep = [{"a": i} for i in range(200)]
for i, d in enumerate(keep):
    put(d, "b", i), put(d, "c", i), put(d, "d", i)
print(all(d == {"a": i, "b": i, "c": i, "d": i} for i, d in enumerate(keep)), {sys.getsizeof(d) for d in keep})

print("-- deleted entries")
for keys in "abcdefghij", range(10):
    d, s = {}, set()
    for round in range(40):
        for k in keys:
            put(d, k, round)
            if (round + len(d)) % 3 == 0:
                del d[k]
            if round % 5 == 4 and d:
                d.popitem()
        s = {k for k in d} | s
        if round % 2:
            s.discard(next(iter(keys)))
        if round % 8 == 7:
            print(round, d, sys.getsizeof(d), len(s), sorted(s))
    d.clear()
    put(d, 1, 1), put(d, "a", 2), put(d, 1, 3)
    print(d, sys.getsizeof(d), d.pop(1), put(d, 1, 4), d)

print("-- the order of comparisons after deletions")


class Asks:
    def __init__(self, h):
        self.h = h

    def __hash__(self):
        return self.h

    def __eq__(self, other):
        log.append(repr(other))
        return False


P = 2**61 - 1  # ints that differ by P have one hash
for first in [8, P, 2 * P], [P, 8, 2 * P], [8, 16, P], [P, 2 * P, 3 * P]:
    for gone in range(3):
        for new in 0, 8, 16:
            d = {}
            for k in first:
                put(d, k, 0)
            s = {k for k in first}
            del d[first[gone]]
            s.discard(first[gone])
            put(d, new, 1)
            for k in 0, 8:
                print(told(d.get, Asks(k))[1], told(s.__contains__, Asks(k))[1], end=" ")
            for k in (new, 24, P):
                s |= {k}
                put(d, k, 2)
            c = {k: k for k in list(d) + [0, 32, P]}
            print(told(d.get, Asks(0))[1], told(c.get, Asks(0))[1], told(s.__contains__, Asks(0))[1], list(d), list(c))
d = {1: 1, 2: 2, 3: 3}
print(d.popitem(), put(d, 4, 4), d.popitem(), put(d, 3 + P, 5), put(d, 3, 6), told(d.get, Asks(3)), d, sys.getsizeof(d))

print("-- a dict that changes under its iterator")


def grow(d, keys):
    seen = []
    for k in d:
        seen.append(k)
        d[keys.pop()] = 0
    return seen


for start, keys in (["a"], ["b", "c"]), ([1], [2, 3]), (["a"], ["a", "b"]), ([1, 2], [1, 1, 1]):
    d = dict.fromkeys(start)
    print(told(grow, d, keys), d)

print("-- the caches of names")


def name():
    return len("abc")


def missing():
    return late


print([name() for _ in range(5)], told(missing), told(missing))
g = globals()
g["late"] = 5
print([missing() for _ in range(3)])
g["len"] = lambda x: "global"
print([name() for _ in range(5)])
del g["len"]
print([name() for _ in range(5)])
b = vars(builtins)
b["fresh_builtin"] = 7


def fresh():
    return fresh_builtin


print([fresh() for _ in range(5)])
g["fresh_builtin"] = 8
print([fresh() for _ in range(3)])
del g["fresh_builtin"], b["fresh_builtin"]
print(told(fresh))


class Object:
    pass


o = Object()


def attr():
    return o.x


vars(o)["x"] = 1
print([attr() for _ in range(4)])
del vars(o)["x"]
Object.x = "class"
print([attr() for _ in range(4)])
vars(o)["x"] = 2
print([attr() for _ in range(4)], vars(o))
o.y = 3
vars(o)["z"] = 4
print(vars(o), o.y, o.z, told(put, vars(Object), "x", 1))
ns = {"__builtins__": {"len": len}}
exec("def f(): return len('ab')", ns)
print([ns["f"]() for _ in range(3)])
ns["__builtins__"]["other"] = 1
ns["len"] = lambda x: "own"
print([ns["f"]() for _ in range(3)])
