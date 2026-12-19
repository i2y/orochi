"""The first runs of the calls of builtin functions whose cache hits compiled
code computes: math functions of METH_O and of METH_FASTCALL, abs, min,
max and len. The tests of cold_test.go call each loop once, so that its code meets
each call with the call's cache empty and runs on with the cache filled, and
call the other functions once each, or a new code object of the function
each time, with arguments that raise and near the recursion limit."""

import math


def sin_loop(n: int) -> float:
    s = 0.0
    for i in range(n):
        s += math.sin(i * 0.25)
    return s


def atan2_loop(n: int) -> float:
    s = 0.0
    for i in range(n):
        s += math.atan2(i, 3.0)
    return s


def copysign_loop(n: int) -> float:
    s = 0.0
    for i in range(n):
        s += math.copysign(i * 0.5, 2 - i)
    return s


def abs_loop(n: int) -> int:
    s = 0
    for i in range(n):
        s += abs(i - 5)
    return s


def absf_loop(n: int) -> float:
    s = 0.0
    for i in range(n):
        s += abs(2.5 - i)
    return s


def min_loop(n: int) -> int:
    s = 0
    for i in range(n):
        s += min(i, 7)
    return s


def max_loop(n: int) -> float:
    s = 0.0
    for i in range(n):
        s += max(i * 0.5, 3.0)
    return s


def floor_loop(n: int) -> int:
    s = 0
    for i in range(n):
        s += math.floor(i) + math.ceil(i * 0.5)
    return s


def mixed_loop(n: int) -> float:
    s = 0.0
    for i in range(n):
        s += math.sin(i) + math.atan2(i, 2) + abs(i - 3) + min(i, 4) + max(i * 0.5, 0.5)
    return s


def sqrt_first(x: float) -> float:
    return math.sqrt(x)


def log_first(x: float) -> float:
    return math.log(x)


def floor_first(x: float) -> int:
    return math.floor(x)


def floori_first(a: int) -> int:
    return math.floor(a)


def abs_first(a: int) -> int:
    return abs(a)


def atan2_first(y: float, x: float) -> float:
    return math.atan2(y, x)


def min_first(a: int, b: int) -> int:
    return min(a, b)


def max_first(x: float, y: float) -> float:
    return max(x, y)


def len_loop(n: int) -> int:
    xs = [n, 2, 3]
    t = (n, 1)
    s = 0
    for i in range(n):
        s += len(xs) + len(t)
    return s


def len_first(xs: list[int]) -> int:
    return len(xs)
