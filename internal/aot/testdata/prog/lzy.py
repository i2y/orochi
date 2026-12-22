# Lazy imports (PEP 810) whose names compiled functions read: the first
# read imports the module, in the interpreter, and binds the global.

lazy import math
lazy import lzy_mod
lazy import lzy_bad
lazy from lzy_mod import twice as lazy_twice


def by_attr(x: int) -> int:
    return lzy_mod.inc(x) * 2


def by_from(x: int) -> int:
    return lazy_twice(x) + 1


def by_math(x: float) -> float:
    return math.sqrt(x) + 1.0


def loop(n: int) -> int:
    s = 0
    for i in range(n):
        s += lzy_mod.inc(i)
    return s


def outer(n: int) -> int:
    return by_attr(n) + by_from(n)


def fails(x: int) -> int:
    return lzy_bad.f(x) + 1
