# Pattern matching as codegen.c compiles it: the order of the operations
# that a pattern performs on its subject, the names it binds (only once it
# has matched, in every kind of scope), or-patterns whose alternatives bind
# their names in different orders, and the SyntaxErrors of the compiler.

log = []


def show(*args):
    print(*args, log)
    log.clear()


class Seq(list):
    def __len__(self):
        log.append("len")
        return super().__len__()

    def __getitem__(self, i):
        log.append(("getitem", i))
        return super().__getitem__(i)

    def __iter__(self):
        log.append("iter")
        return super().__iter__()


class Map(dict):
    def __len__(self):
        log.append("len")
        return super().__len__()

    def get(self, key, default=None):
        log.append(("get", key))
        return super().get(key, default)


class Meta(type):
    def __instancecheck__(cls, obj):
        log.append(("isinstance", cls.__name__))
        return super().__instancecheck__(obj)


class Point(metaclass=Meta):
    __match_args__ = ("x", "y")

    def __init__(self, x, y):
        self._x, self._y = x, y

    @property
    def x(self):
        log.append("x")
        return self._x

    @property
    def y(self):
        log.append("y")
        return self._y


class Loud:
    def __init__(self, name):
        self.name = name

    def __eq__(self, other):
        log.append(("eq", self.name))
        return isinstance(other, Loud) and other.name == self.name

    __hash__ = None


class K:
    A = Loud("A")
    B = "b"
    ONE = 1


def subject(v):
    log.append("subject")
    return v


def sequences(v):
    match subject(v):
        case [first, *_, last]:
            return "first-last", first, last
        case [*_, 9]:
            return "ends in 9"
        case [x, *mid, y] if len(mid) > 2:
            return "long", x, mid, y
        case (a, b, *rest):
            return "unpack", a, b, rest
        case [*all_]:
            return "all", all_


for v in [Seq([1, 2, 3]), Seq([4]), Seq([]), (1, 2), "ab", b"ab", bytearray(b"ab"), [5, 9]]:
    show(sequences(v))


def mappings(v):
    match v:
        case {"a": 1, "b": b, **rest}:
            return "ab", b, rest
        case {K.B: x, K.ONE: y}:
            return "attr keys", x, y
        case {"k": [*items]} as whole:
            return "items", items, whole
        case {}:
            return "mapping"


for v in [Map(a=1, b=2, c=3, d=4), Map(a=1, b=2), Map(a=2, b=2), {"b": "x", 1: "y"},
          {"k": (1, 2)}, Map(k=3), [], {}]:
    show(mappings(v))


def classes(v):
    match v:
        case Point(0, 0):
            return "origin"
        case Point(x, 0) | Point(0, x):
            return "axis", x
        case Point(y=y, x=x) if x == y:
            return "diagonal", x
        case Point(_, y=_):
            return "point"
        case int(n) | float(n) if n < 0:
            return "negative", n
        case bool(b):
            return "bool", b
        case int(real=r, imag=i):
            return "int", r, i
        case str(s) | bytes(s):
            return "text", s
        case tuple((1, *rest)) | list([1, *rest]):
            return "starts with 1", rest
        case dict({"z": z}):
            return "dict z", z


for v in [Point(0, 0), Point(3, 0), Point(0, 4), Point(5, 5), Point(1, 2), -1, -2.5, True, 7,
          "s", b"b", (1, 2, 3), [1], {"z": 26}, None]:
    show(classes(v))


def values(v):
    match v:
        case None:
            return "None"
        case True:
            return "True"
        case 0 | -0.0:
            return "zero"
        case -1 | 1.5 | -2j | 1 + 2j | -3 - 4j:
            return "number", v
        case "a" | b"a":
            return "a"
        case K.A:
            return "K.A"
        case K.ONE:
            return "K.ONE"


for v in [None, True, 1, 0, False, 0.0, -1, 1.5, -2j, 1 + 2j, (-3 - 4j), "a", b"a", Loud("A"), Loud("B")]:
    show(values(v))


def orders(v):
    match v:
        case (a, b, "ab") | (b, a, "ba") | {"a": a, "b": b}:
            return "ab", a, b
        case [(1, c) | (c, 1)] | {"c": c}:
            return "c", c
        case ((d, 0) | (0, d)) | [d, 9]:
            return "d", d
        case [Point(x, y) | Point(y=x, x=y), *_] as p:
            return "p", x, y, len(p)
        case (1 | 2 | 3) as n:
            return "n", n


for v in [(1, 2, "ab"), (1, 2, "ba"), {"a": 3, "b": 4}, [(1, 5)], [(6, 1)], {"c": 7},
          (8, 0), (0, 8), [8, 9], [Point(1, 2)], 2]:
    show(orders(v))


def guards(v):
    match v:
        case [a] if a > 5:
            return "big", a
        case [b] if (c := b * 2) > 5:
            return "double", b, c
        case [d]:
            return "small", d, a, b, c
        case _ if v:
            return "truthy"
        case _:
            return "falsy"


for v in [[9], [4], [2], "x", ""]:
    show(guards(v))


def errors(v):
    try:
        match v:
            case Point(1, 2, 3):
                return "three"
    except TypeError as e:
        return "TypeError", str(e)


show(errors(Point(1, 2)))


class BadArgs:
    __match_args__ = ["x"]
    x = 1


class Twice:
    __match_args__ = ("x",)
    x = 1


for pattern_subject, pattern in [(BadArgs(), "BadArgs(a)"), (Twice(), "Twice(a, x=b)"),
                                 (1, "len(a)"), (1, "K.ONE(a)")]:
    try:
        exec(f"match s:\n case {pattern}:\n  print('matched')",
             {"s": pattern_subject, "BadArgs": BadArgs, "Twice": Twice, "K": K})
    except TypeError as e:
        show("TypeError", e)

# Captures in each kind of scope.
match subject([10, 20]):
    case [g1, g2]:
        show("module", g1, g2)
show(g1 + g2)


class C:
    match {"k": 30}:
        case {"k": ck}:
            pass


show(C.ck)


def closure():
    match (40, 50):
        case (o1, o2):
            def inner():
                return o1 + o2
    return inner()


show(closure())


def declared():
    x = 0

    def setter():
        nonlocal x
        match 60:
            case x:
                pass
    setter()
    global G
    match [70]:
        case [G]:
            pass
    return x


show(declared(), G)


def loop():
    out = []
    for v in range(6):
        match v:
            case 1:
                continue
            case 4:
                break
            case n if n % 2:
                out.append(("odd", n))
            case n:
                out.append(n)
    return out


show(loop())


def finally_():
    try:
        match 1:
            case 1:
                return "returned"
    finally:
        log.append("finally")


show(finally_())


def gen():
    match (yield "first"):
        case [x] if (yield x):
            yield "guarded", x
        case y:
            yield "other", y


g = gen()
show(next(g), g.send([5]), g.send(True))
g = gen()
show(next(g), g.send([6]), g.send(False))

# The SyntaxErrors of codegen_pattern_* and codegen_match.
for src in [
    "case {True: a, 1: b}: pass",
    "case {0: a, -0.0: b}: pass",
    "case {0: a, -0.0 - 0j: b}: pass",
    "case {1 + 2j: a, 1 + 2j: b}: pass",
    "case {'a': a, b'a': b, 'a': c}: pass",
    "case [*a, *b]: pass",
    "case f'a': pass",
    "case t'a': pass",
    "case a | b: pass",
    "case [a, a]: pass",
    "case [a, *_, a]: pass",
    "case {'k': a, **a}: pass",
    "case C(x=1, x=2): pass",
    "case C(a, b=[a]): pass",
    "case (a, b) | (b, c): pass",
    "case (a, b) | (a,): pass",
    "case [(a, 1) | (1, a), a]: pass",
    "case (a | b) | c: pass",
    "case _: pass\n case 1: pass",
    "case y: pass\n case 1: pass",
    "case _ if y: pass\n case z: pass\n case 1: pass",
]:
    try:
        compile("match x:\n " + src + "\n", "<pattern>", "exec")
    except SyntaxError as e:
        print(repr(src), e.msg, e.lineno, e.offset, e.end_lineno, e.end_offset)
    else:
        print(repr(src), "compiles")
