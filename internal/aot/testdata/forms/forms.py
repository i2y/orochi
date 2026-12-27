"""One function for each form of the generated Go, which forms.go.golden shows."""

import math


class Point:
    def __init__(self, x: float, y: float) -> None:
        self.x = x
        self.y = y

    def norm(self) -> float:
        return math.sqrt(self.x * self.x + self.y * self.y)


# A loop of ints: int64 variables, and stops where a result leaves int64.
def triangle(n: int) -> int:
    total = 0
    for i in range(n):
        total += i
    return total


# Floats, and a stop before the ZeroDivisionError, which the interpreter raises.
def mean(a: float, b: float, n: int) -> float:
    return (a + b) / n


# Calls of compiled functions, one of itself.
def fib(n: int) -> int:
    if n < 2:
        return n
    return fib(n - 1) + fib(n - 2)


# The attributes of an object, whose type and shape are tested once.
def move(p: Point, dx: float) -> float:
    p.x += dx
    return p.x - p.y


# A str.
def vowels(text: str) -> int:
    n = 0
    for c in text:
        if c in "aeiou":
            n += 1
    return n


# A list that the function changes.
def double(xs: list[int]) -> None:
    for i in range(len(xs)):
        xs[i] = xs[i] * 2


# A list from outside, whose items are tested when they are read.
def largest(xs: list[int]) -> int:
    best = xs[0]
    for x in xs:
        if x > best:
            best = x
    return best


# An object, methods of two classes, and super().
class Moved(Point):
    def __init__(self, x: float, y: float, by: float = 1.0) -> None:
        super().__init__(x, y)
        self.by = by

    def norm(self) -> float:
        return super().norm() + self.by


def far(p: Point, limit: float) -> bool:
    return isinstance(p, Moved) and p.norm() > limit


def moved(x: float, y: float) -> Moved:
    return Moved(x, y)


# A function in a function: its object, the cell that they share, and a call of it.
def scaled(k: int, x: int) -> int:
    def scale(y: int) -> int:
        nonlocal k
        k += 1
        return y * k
    return scale(x)


# A generator expression that a builtin reads to its end: its code stands in place
# of the calls, and where it stops, the interpreter begins it again.
def weighted(xs: list[int], k: int) -> int:
    return sum(x * k for x in xs if x > 0)
