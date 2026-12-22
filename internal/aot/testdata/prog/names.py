"""Functions that use names while other code changes what the names say. change
runs code of a test where the first item of its list is no int: after the
function that calls it has loaded the names that stand before the call, and
before it loads those behind it. The functions with a loop have a frame in the
corpus with few frames too, and call code without one there."""

import math

import geom


class Box:
    __slots__ = ("v",)

    def __init__(self, v: int):
        self.v = v

    def get(self) -> int:
        return self.v + 1


def change(xs: list[int]) -> int:
    return xs[0] + 1


def target(a: int) -> int:
    return a * 2


def func(xs: list[int]) -> int:
    return target(change(xs))


def attr(xs: list[int]) -> int:
    return geom.area(change(xs))


def builtin(xs: list[int]) -> int:
    return abs(change(xs))


def builtins(xs: list[int]) -> int:
    return max(change(xs), abs(change(xs)))


def of_math(xs: list[int]) -> float:
    return math.sqrt(change(xs))


def make(xs: list[int]) -> int:
    return Box(change(xs)).get()


def later(xs: list[int]) -> float:
    a = change(xs)
    return target(a) + geom.area(a) + abs(a) + math.sqrt(a) + Box(a).get()


def deep(xs: list[int]) -> int:
    return target(target(func(xs)))


def func_loop(xs: list[int]) -> int:
    s = 0
    for i in range(3):
        s += target(change(xs)) + i
    return s


def attr_loop(xs: list[int]) -> int:
    s = 0
    for i in range(3):
        s += geom.area(change(xs)) + i
    return s


def builtin_loop(xs: list[int]) -> int:
    s = 0
    for i in range(3):
        s += abs(change(xs)) + max(i, change(xs))
    return s


def math_loop(xs: list[int]) -> float:
    s = 0.0
    for i in range(3):
        s += math.sqrt(change(xs)) + i
    return s


def make_loop(xs: list[int]) -> int:
    s = 0
    for i in range(3):
        s += Box(change(xs)).get() + i
    return s


def later_loop(xs: list[int]) -> float:
    s = 0.0
    for i in range(3):
        a = change(xs)
        s += target(a) + geom.area(a) + abs(a) + math.sqrt(a) + Box(a).get()
    return s
