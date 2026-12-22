# Defs of every form that the picker takes: methods of each kind, defs in
# compound statements and in functions, decorated ones, those with defaults,
# and parameters of which nothing is known. TestDefs calls them.


class Point:
    scale = 3

    def add(self, a: int, b: int) -> int:
        return a + b

    def same(self, other):
        return self is other

    def me(self):
        return self

    def none_or(self, x, n: int):
        if x is None:
            return n
        return n - 1

    def step(self, n: int, by: int = 2, times: int = 3) -> int:
        return n + by * times

    @staticmethod
    def twice(n: int) -> int:
        return n * 2

    @classmethod
    def cls(cls, n: int):
        return cls

    @property
    def one(self) -> int:
        return 1

    def __len__(self) -> int:
        return 7

    def __add__(self, other: int) -> int:
        return other + 1

    class Inner:
        def neg(self, n: int) -> int:
            return -n


class Sub(Point):
    def add(self, a: int, b: int) -> int:
        return a - b


def twice_called(f):
    def call(*args, **kwargs):
        return f(*args, **kwargs), f(*args, **kwargs)
    return call


def make_adder():
    def adder(a: int, b: int = 10) -> int:
        return a + b
    return adder


@twice_called
def decorated(n: int) -> int:
    return n * n


if __name__:
    def in_if(n: int) -> int:
        return n + 100
else:
    def not_made(n: int) -> int:
        return n


try:
    def in_try(x: float) -> float:
        return x / 2.0
finally:
    pass


def typed[T](n: int) -> int:
    return n + 5


def defaults(a: int, b: int = 1 << 3, c: float = 0.5, d: bool = True) -> float:
    if d:
        return a * b + c
    return c


def anything(x, y):
    return y


def is_none(x) -> bool:
    return x is None


def is_same(x, y) -> bool:
    return x is not y


def first_known(x, n: int):
    if x is not None:
        n += 1
    return n


def pass_on(n: int, x: float, b: bool, xs: list[int]):
    if is_none(n) or is_none(x) or is_none(b) or is_none(xs):
        return anything(n, None)
    anything(n, x)
    return anything(b, anything(x, xs))


def pass_none(n: int) -> bool:
    return is_none(None) and is_same(n, n)


def keeps(x, n: int):
    # The object stays in its register over a call that runs in the
    # interpreter for a big int.
    y = x
    k = defaults(n, n, 1.0, True)
    if k > 0.0:
        return y
    return x
