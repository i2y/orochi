# Loops whose instruction has learned what it steps, when the next loop steps
# something else, and when the list, the iterator or the tools change meanwhile.
import gc
import sys

WARM = 5
MON = sys.monitoring


def result(f, *args):
    try:
        return repr(f(*args))
    except Exception as e:
        return f"{type(e).__name__}: {e}"


def fresh(source, **names):
    ns = {"__name__": "loops", **names}
    exec(source, ns)
    return ns["f"]


SOURCES = {
    "for": "def f(it):\n    r = []\n    for x in it:\n        r.append(x)\n    else:\n        r.append('else')\n    return r\n",
    "no store": "def f(it):\n    n = 0\n    for _.x in it:\n        n += 1\n    return n, _.x\n",
    "unpack": "def f(it):\n    r = []\n    for a, b in it:\n        r += [b, a]\n    return r\n",
    "break": "def f(it):\n    for x in it:\n        if x == 2:\n            break\n    else:\n        x = 'else'\n    return x, list(it)[:3]\n",
    "list": "def f(it):\n    return [x for x in it]\n",
    "sum": "def f(it):\n    return sum(1 for x in it)\n",
    "nested": "def f(it):\n    return [(x, y) for x in it for y in (x, 1)]\n",
    "line": "def f(it):\n    r = []\n    for (\n        x\n    ) in it:\n        r.append(\n            x)\n    return r\n",
}


class Hold:
    pass


class Seq:
    def __getitem__(self, i):
        if i > 2:
            raise IndexError
        return i * 10


class Iter:
    def __init__(self):
        self.n = 0

    def __iter__(self):
        return self

    def __next__(self):
        self.n += 1
        if self.n > 3:
            raise StopIteration
        return self.n


class ListOf(list):
    pass


class ListWithIter(list):
    def __iter__(self):
        return iter((7, 8))


def gen():
    yield 1
    yield 2


def raising():
    yield 1
    raise ValueError("in the loop")


makers = {
    "range": lambda: range(4), "range step": lambda: range(9, -9, -4), "range empty": lambda: range(3, 3), "range big": lambda: range(2**63 - 2, 2**63 + 2),
    "range edge": lambda: range(2**63 - 3, 2**63 - 1), "range low": lambda: range(-2**63, -2**63 + 3), "range iterator": lambda: iter(range(5)),
    "list": lambda: [1, 2, 3], "list empty": lambda: [], "list of pairs": lambda: [(1, 2), (3, 4)], "list of range": lambda: list(range(3)),
    "sub": lambda: ListOf([4, 5]), "sub with iter": lambda: ListWithIter([4, 5]), "list iterator": lambda: iter([1, 2, 3]), "reversed": lambda: reversed([1, 2, 3]),
    "tuple": lambda: (1, 2.5, None), "tuple empty": lambda: (), "tuple of pairs": lambda: ((1, 2), "ab"),
    "str": lambda: "ab\u3042", "bytes": lambda: b"ab", "bytearray": lambda: bytearray(b"ab"), "dict": lambda: {1: 2, 3: 4}, "items": lambda: {1: 2, 3: 4}.items(),
    "values": lambda: {1: 2, 3: 4}.values(), "set": lambda: {5}, "enumerate": lambda: enumerate("ab"), "zip": lambda: zip([1, 2], (3, 4)), "map": lambda: map(str, [1, 2]),
    "generator": gen, "raising": raising, "getitem": Seq, "iterator": Iter, "int": lambda: 5, "None": lambda: None,
}


def tracer_of(lines):
    def tracer(frame, event, arg):
        if event == "line":
            lines.append(frame.f_lineno)
        return tracer
    return tracer


print("-- one kind of iterator after another")
for name, source in SOURCES.items():
    for first in "range", "list", "tuple", "list of pairs", "items", "generator", "enumerate", "zip":
        f = fresh(source, _=Hold())
        row = [[result(f, makers[first]()) for _ in range(WARM)][-1]]
        for second in makers:
            f = fresh(source, _=Hold())
            for _ in range(WARM):
                result(f, makers[first]())
            row += [result(f, makers[m]()) for m in (second, second, first)]
        print(name, first, *row, sep=" | ")

print("-- the list changes in its loop")


def grows(n):
    a, r = [1, 2, 3], []
    for x in a:
        r.append(x)
        if len(a) < n:
            a.append(x * 10)
    a.append("late")
    return r


def shrinks(n):
    a, r = list(range(10)), []
    for x in a:
        r.append(x)
        if len(r) == n:
            del a[4:]
    return r


def clears(n):
    a, r = list(range(10)), []
    for x in a:
        r.append(x)
        if x == n:
            a.clear()
            a += "ab"
    return r


def ended(kind):
    # An iterator that has ended stays ended.
    a = [1, 2]
    it = iter(a) if kind == "list" else iter((1, 2)) if kind == "tuple" else iter(range(2))
    r = []
    for _ in range(3):
        for x in it:
            r.append(x)
        a.append(3)
        r.append(type(it).__name__)
    return r, list(it), it.__length_hint__(), next(it, "end")


def shared(kind):
    it = iter({"list": [1, 2, 3, 4, 5], "tuple": (1, 2, 3, 4, 5), "range": range(1, 6)}[kind])
    r = []
    for x in it:
        r.append((x, next(it, "end")))
        for y in it:
            r.append(y)
            break
    return r


def set_state(kind, at):
    it = iter({"list": [1, 2, 3], "tuple": (1, 2, 3), "range": range(1, 4)}[kind])
    it.__setstate__(at)
    r = []
    for x in it:
        r.append(x)
    return r, it.__length_hint__(), it.__reduce__()[1:]


def loop_variable():
    for i in range(3):
        kept = i
        i = "other"
    r = [i, kept]
    for i in range(0):
        pass
    r.append(i)
    del i
    for i in [None, 2.5]:
        r.append(i)
        del i
    try:
        i
    except UnboundLocalError as e:
        r.append(str(e))
    return r


def frame_sees(kind):
    r = []
    for x in {"list": [1, 2], "tuple": (1, 2), "range": range(1, 3)}[kind]:
        r.append(dict(sys._getframe().f_locals, r=None))
        if x == 1:
            gc.collect()
    return r


for _ in range(3):
    print([grows(n) for n in (0, 4, 7)], [shrinks(n) for n in (1, 4, 5, 6)], [clears(n) for n in (0, 1, 2, 9)])
    print([ended(k) for k in ("list", "tuple", "range")], [shared(k) for k in ("list", "tuple", "range")])
    print([set_state(k, at) for k in ("list", "tuple", "range") for at in (-5, -1, 0, 1, 3, 99)])
    print(loop_variable(), [frame_sees(k) for k in ("list", "tuple", "range")])

print("-- items that the loop unpacks")
PAIRS = "def f(make):\n    r = []\n    a = b = None\n    it = make()\n    for a, b in it:\n        r.append((a, b))\n    return r, a, b, next(it, 'end')\n"
# The dict display moves the registers of the loop: the item is not in one that
# the unpacking writes.
BESIDE = PAIRS.replace("    r = []\n", "    r = []\n    d = {0: None, 1: None, 2: None}\n")
TRIPLES = "def f(make):\n    r = []\n    for a, b, c in make():\n        r += [c, b, a]\n    return r\n"
TO_GLOBAL = "def f(make):\n    global a\n    r = []\n    for a, r in make():\n        pass\n    return a, r\n"
NESTED = "def f(make):\n    return [(i, a, b) for i, (a, b) in enumerate(make())]\n"
kept = []


def left(make):
    # What the iterators have left when the zip has ended.
    def with_left():
        x, y = iter([1, 2, 3, 4]), iter((5, 6))
        kept[:] = [x, y]
        return make(x, y)
    return with_left


def growing():
    a = [1, 2]
    kept[:] = [a]
    return zip(a, range(5))


def same():
    it = iter(range(7))
    return zip(it, it)


def same_three(*more):
    it = iter(range(1, 8))
    return zip(it, it, *more or (it,))


def state(at):
    it = iter([1, 2, 3])
    it.__setstate__(at)
    return it


class Raises:
    def __init__(self, n):
        self.n = n

    def __iter__(self):
        return self

    def __next__(self):
        self.n -= 1
        if self.n < 0:
            raise ValueError("in __next__")
        return self.n


def same_strict(n):
    it = iter(list(range(n)))
    return zip(it, it, strict=True)


unpacked = {
    "enumerate list": lambda: enumerate(["a", "b"]), "enumerate tuple": lambda: enumerate(("a", None, 2.5)), "enumerate range": lambda: enumerate(range(3, 9, 2)),
    "enumerate start": lambda: enumerate([1, 2, 3], 2**63 - 3), "enumerate far": lambda: enumerate([1, 2, 3], 2**63 - 2), "enumerate big": lambda: enumerate((1, 2), 2**70),
    "enumerate negative": lambda: enumerate((1, 2), -1), "enumerate empty": lambda: enumerate([]), "enumerate str": lambda: enumerate("ab"), "enumerate raises": lambda: enumerate(Raises(2)),
    "enumerate state": lambda: enumerate(state(1)), "enumerate ended": lambda: enumerate(state(9)),
    "zip lists": lambda: zip([1, 2], [3, 4]), "zip short": lambda: zip((1, 2, 3), [4]), "zip long": lambda: zip([1], (2, 3)), "zip empty": lambda: zip([], [1]), "zip none": lambda: zip(),
    "zip one": lambda: zip([1, 2]), "zip ranges": lambda: zip(range(3), range(0, -9, -3)), "zip same": same, "zip strict": lambda: zip([1, 2], (3, 4), strict=True),
    "zip strict short": lambda: zip([1, 2], (3,), strict=True), "zip strict long": lambda: zip([1], (3, 4), strict=True), "zip str": lambda: zip("ab", [1, 2]),
    "zip strict ranges": lambda: zip(range(4), range(4), strict=True), "zip strict same": lambda: same_strict(3), "zip strict same even": lambda: same_strict(4), "zip strict tuple list": lambda: zip((1, 2, 3), [4, 5], strict=True),
    "zip strict empty": lambda: zip([], (), strict=True), "zip strict three": lambda: zip([1], (2,), range(1), strict=True), "zip strict str": lambda: zip("ab", [1, 2], strict=True), "zip strict one": lambda: zip([1, 2], strict=True),
    "zip raises": lambda: zip([1, 2, 3], Raises(1)), "zip raises first": lambda: zip(Raises(1), [1, 2, 3]), "zip three": lambda: zip([1, 2], (3, 4), range(5)), "zip three str": lambda: zip(range(3), (3, 4), "ab"), "zip three same": same_three, "zip two same str": lambda: same_three("abcd"),
    "zip range str": lambda: zip(range(9, 0, -4), "ab"), "zip tuple dict": lambda: zip((1, 2), {3: 4, 5: 6, 7: 8}), "zip four": lambda: zip([1, 2], (3, 4), range(5), [6]), "zip nine": lambda: zip(*[[i, i] for i in range(9)]),
    "zip of pairs": lambda: zip([(1, 2)], ["ab"]), "zip state": lambda: zip(state(1), state(-5)), "items": lambda: iter({1: 2, 3: 4}.items()), "pairs": lambda: iter([(1, 2), "ab", [3, 4]]),
}
for name, source in ("pairs", PAIRS), ("beside", BESIDE), ("triples", TRIPLES), ("globals", TO_GLOBAL), ("nested", NESTED):
    for first in "enumerate list", "zip lists", "zip strict", "zip three", "items", "enumerate str":
        row = []
        for second in unpacked:
            f = fresh(source)
            row += [result(f, unpacked[k]) for k in (first,) * WARM + (second, second, first)][WARM - 1:]
        print(name, first, *row, sep=" | ")


def changed(n):
    r = []
    for a, b in growing():
        r.append((a, b))
        if len(kept[0]) < n:
            kept[0].append(b)
        if b == 3:
            kept[0].clear()
    return r


def enumerated(n):
    a, r = [1, 2, 3], []
    for i, x in enumerate(a):
        r.append((i, x))
        if len(a) < n:
            a.append(i)
        else:
            del a[-1]
    return r


def ends(make):
    r = []
    for a, b in left(make)():
        r.append((a, b))
    return r, [list(x) for x in kept]


def pair_seen():
    r = []
    for a, b in zip([1, 2], "xy"):
        gc.collect()
        r.append(dict(sys._getframe().f_locals, r=None))
    for a, b in enumerate((3, 4)):
        gc.collect()
        r.append(dict(sys._getframe().f_locals, r=None))
    return r


for _ in range(4):
    print([changed(n) for n in (0, 3, 9)], [enumerated(n) for n in (0, 4, 6)], ends(lambda x, y: zip(x, y)), ends(lambda x, y: zip(y, x)), ends(lambda x, y: enumerate(x)), pair_seen())

print("-- a strict zip whose list changes, and one that goes on after its end")


def strict_changed(change, n=4):
    x, y, r = list(range(n)), list(range(10, 10 + n)), []
    z = zip(x, y, strict=True)
    try:
        for a, b in z:
            r.append((a, b))
            if a == 1:
                change(x, y)
    except ValueError as e:
        r.append(str(e))
    x += [7, 8]
    y += [9]
    for _ in range(2):
        try:
            for a, b in z:
                r.append((a, b))
        except ValueError as e:
            r.append(str(e))
    return r


changes = lambda x, y: None, lambda x, y: x.pop(), lambda x, y: y.pop(), lambda x, y: y.append(5), lambda x, y: x.append(5), lambda x, y: (x.clear(), y.clear()), lambda x, y: x.clear()
for _ in range(3):
    print([strict_changed(c) for c in changes])

print("-- lines, and a tool that begins in the loop")
for name, source in SOURCES.items():
    for first in "range", "list", "tuple", "enumerate", "zip":
        f, lines = fresh(source, _=Hold()), []
        for _ in range(WARM):
            result(f, makers[first]())
        sys.settrace(tracer_of(lines))
        r = result(f, makers[first]())
        sys.settrace(None)
        print(name, first, r, lines, result(f, makers[first]()))


def with_events(kind):
    seen = []
    source = "def f(it, at):\n    r = []\n    for x in it:\n        at(x)\n        r.append(x)\n    return r\n"
    if kind in ("enumerate", "zip"):
        source = source.replace("for x in it", "for _, x in it()")
    f = fresh(source)
    names = {E: n for n, E in vars(MON.events).items() if n in ("LINE", "JUMP", "BRANCH_LEFT", "BRANCH_RIGHT")}

    def at(x):
        if x == 1:
            MON.use_tool_id(3, "loops")
            for e, n in names.items():
                MON.register_callback(3, e, lambda code, *a, n=n: seen.append((n, a[0] if n == "LINE" else None)) if code is f.__code__ else None)
            MON.set_events(3, sum(names))
        if x == 3:
            MON.set_events(3, 0)
            MON.free_tool_id(3)
    items = {"list": [0, 1, 2, 3, 4], "tuple": (0, 1, 2, 3, 4), "range": range(5), "enumerate": lambda: enumerate(range(5)), "zip": lambda: zip("abcde", range(5))}[kind]
    for _ in range(WARM):
        f(items, lambda x: None)
    r = f(items, at)
    return r, seen, f(items, lambda x: None), len(seen)


for _ in range(2):
    for kind in "list", "tuple", "range", "enumerate", "zip":
        print(kind, with_events(kind))
