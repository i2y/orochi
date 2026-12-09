# Control flow the flowgraph passes fold or remove, and annotations
# (PEP 649) of every scope.

import sys


def chained(i, n):
    # The conditional jump after a chained comparison is reached both from
    # the comparison and from the constant False of its short circuit.
    if 0 <= i < n:
        return "in"
    return "out"


print([chained(i, 3) for i in range(-2, 5)])
print([w if 0 <= w < 3 else None for w in range(-1, 5)])
print([(a < b < c, a < b > c, a == b == c) for a, b, c in ((1, 2, 3), (3, 2, 1), (2, 2, 2))])


def constant_conditions(x):
    out = []
    if True:
        out.append("true")
    if False:
        out.append("false")
    if 0:
        out.append("zero")
    if "":
        out.append("empty")
    if (1, 2):
        out.append("tuple")
    while False:
        out.append("never")
    while 1:
        out.append(x)
        break
    out.append(x and True)
    out.append(x or False)
    out.append(None and x)
    out.append(0 or x)
    return out


print(constant_conditions(0), constant_conditions(5))


def unreachable(x):
    if x:
        return 1
    else:
        return 2
    print("never")


print(unreachable(0), unreachable(1))


def loops(n):
    total = 0
    for i in range(n):
        if i % 2:
            continue
        if i > 6:
            break
        total += i
    else:
        total = -total
    return total


print(loops(3), loops(10))


def handlers(x):
    try:
        if x:
            raise ValueError(x)
        return "ok"
    except ValueError as e:
        return "caught %s" % e
    finally:
        print("finally", x)


print(handlers(0), handlers(7))

long_list = [1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20,
             21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32, 33]
long_tuple = (1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20,
              21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32, 33)
print(sum(long_list), sum(long_tuple), len({*long_list}))


def defaults(a=(1, 2, 3), b=[1, 2], c=None, *, d={}, e="e"):
    return a, b, c, d, e


print(defaults(), defaults.__defaults__, defaults.__kwdefaults__)

x: int = 1
if len(sys.argv) > 5:
    y: str = "a"
z: list[int]


def f(a: int, b: "str" = "q", *args: float, c: bytes = b"", **kw: dict) -> None:
    v: int = 3
    return v


print(f.__annotations__)
print(f.__annotate__(1))
print(sorted(k for k in globals() if "annot" in k))


class C:
    a: int
    b: str = "x"
    if True:
        c: float = 1.0
    if False:
        d: bytes
    for _ in range(1):
        e: complex

    def m(self, q: "C") -> "C":
        pass


print(C.__annotations__)
print(C.m.__annotations__)
print(C.__annotate__(1))
C.__annotations__ = {"replaced": int}
print(C.__annotations__, C.__annotate__)


class Empty:
    pass


print(Empty.__annotations__, Empty.__annotate__)
try:
    int.__annotations__
except AttributeError as e:
    print("AttributeError", e)
try:
    int.__annotate__ = None
except TypeError as e:
    print("TypeError", e)


def g[T: int, **P](a: T) -> T:
    return a


print(g.__type_params__, g.__annotations__)

type Alias[K] = dict[K, int]
print(Alias.__value__, Alias.__type_params__)

# Displays with starred elements and displays beyond _PY_STACK_USE_GUIDELINE.
a = [1, 2, 3]
b = "xy"
print({*a}, {*a, 4}, sorted({0, *a, 9}), sorted({*b}), [*a], [0, *a, 5, *b], (*a,), (0, *a, *b, 7))
print(len({*range(40), *a}), [*range(3), *(), *[]], (*(),), {*()})
big = [a, a, a, a, a, a, a, a, a, a, a, a, a, a, a, a, a, a, a, a, a, a, a, a, a, a, a, a, a, a, a, b]
print(len(big), big[-1])
print(len({1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20,
           21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, len(a)}))
t = (a, a, a, a, a, a, a, a, a, a, a, a, a, a, a, a, a, a, a, a, a, a, a, a, a, a, a, a, a, a, a, b)
print(len(t), type(t).__name__, t[-1])


def star_args(*args):
    return args


print(star_args(*a), star_args(0, *a), star_args(*a, *b, 1))
