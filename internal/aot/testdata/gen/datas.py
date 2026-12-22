"""Calls of data classes."""

from dataclasses import InitVar, dataclass, field
from typing import ClassVar


@dataclass
class Point:
    x: float
    y: float = 0.5


@dataclass(order=True)
class Order:
    ident: int
    customer: str
    price: float = 2.5
    count: int = 1
    kinds: ClassVar[int] = 7

    def total(self) -> float:
        return self.price * self.count


@dataclass
class Express(Order):
    customer: object = None
    hours: int = 24


class Quiet(Point):
    def norm(self) -> float:
        return self.x * self.x + self.y * self.y


# The types come from the calls.
@dataclass
class Loose:
    a: object
    b: object = None


@dataclass
class Empty:
    pass


# These the interpreter calls.
@dataclass(frozen=True)
class Frozen:
    x: int


@dataclass
class Listed:
    x: int
    items: list = field(default_factory=list)


@dataclass
class Posted:
    x: int
    k: InitVar[int] = 2

    def __post_init__(self, k: int) -> None:
        self.x *= k


def point(x: float, y: float) -> Point:
    return Point(x, y)


def point_default(x: float) -> float:
    p = Point(x)
    return p.x + p.y


def point_keywords(x: float) -> Point:
    return Point(y=x, x=1.0)


def order(ident: int, price: float) -> float:
    o = Order(ident, "c", price, ident % 5)
    return o.total() + o.kinds


def order_keywords(ident: int) -> Order:
    return Order(ident, count=3, customer="d")


def express(ident: int) -> int:
    e = Express(ident, "e")
    return e.hours + e.ident


def quiet(x: float) -> float:
    return Quiet(x, 2.0).norm()


def loose(n: int) -> int:
    found = 0
    for i in range(n):
        p = Loose(i, i * 2)
        found += p.a + p.b
    return found


def empty() -> Empty:
    return Empty()


def many(n: int) -> list[Point]:
    out = []
    for i in range(n):
        p = Point(i / 2.0, i * 1.0)
        p.x += p.y
        out.append(p)
    return out


def deep_points(n: int) -> int:
    if n <= 0:
        return 0
    p = Point(1.0)
    return deep_points(n - 1) + int(p.y * 2.0)


def caught(x: float) -> int:
    n = 1
    try:
        p = Point(x)
        n = 2
        p.x / p.y
    except ZeroDivisionError:
        n += 10
    return n
