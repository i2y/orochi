"""Functions for the stops that the tests trigger from outside: globals and
attributes of math that change, callees that are replaced or turn
monitoring on, signals in loops and during calls, and the frame's locals
written by a signal handler during a call."""

import math


def hook(a: int) -> int:
    return a + 1


def inner(a: int) -> int:
    return hook(a) * 3


def outer(a: int) -> int:
    return inner(a) - 1


def root(x: float) -> float:
    return math.sqrt(x) + math.floor(x)


def spin(n: int) -> int:
    s = 0
    for i in range(n):
        s += i & 7
    return s


def watched(n: int) -> int:
    k = 1
    x = 2.5
    r = spin(n)
    return r * 0 + k + int(x)


def watched_maybe(n: int, flag: bool) -> int:
    if flag:
        k = 1
    r = spin(n)
    return r * 0 + k


def pending(n: int) -> float:
    # The float work after the calls, which has no check of the eval
    # breaker, is most of an iteration's time: a signal that comes during
    # it is seen at the back edge, one that comes during a call after it.
    s = 0.0
    for i in range(n):
        s += math.sin(i) + abs(i - 5) + min(i, 7) + float(i)
        t = s * 1e-9 + 1.0
        s += t ** 0.5 + t ** 1.5 + t ** 2.5 + t ** 3.5
    return s


def lookup(a: int) -> int:
    return hook(a) + spin(a)
