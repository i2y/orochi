# Functions in functions, which share variables. TestClosures makes them and
# calls them, also after other code has written the variables.


def add_int(n: int):
    def add(x: int):
        return x + n
    return add


def add_float(n: float):
    def add(x: float) -> float:
        return x * n + 0.5
    return add


def polynomial(a: float, b: float, c: float):
    def value(x: float) -> float:
        return (a * x + b) * x + c
    return value


def either(flag: bool, a: int):
    def pick(x: int):
        if flag:
            return x + a
        return x - a
    return pick


def nothing(x=None):
    def is_none():
        return x is None

    def the_same():
        return x
    return is_none, the_same


def text(s: str):
    def join(t: str):
        return s + t

    def twice():
        return s + ", " + s
    return join, twice


def items(xs: list[int], ys: tuple[float, ...], i: int):
    def at(j: int):
        return xs[i + j]

    def second(j: int):
        return ys[j]

    def put(j: int, x: int):
        xs[j] = x
        return x

    def total():
        t = 0
        for x in xs:
            t += x
        return t
    return at, second, put, total


# The type of an unannotated variable is that of what the code gives it.
def guessed(k):
    a = 1
    b = 2.5
    if k:
        b = 3.5
    c = d = k

    def both(x: float) -> float:
        return a * x + b

    def through():
        return c

    def sum_all(x: int):
        return c + d + x
    return both, through, sum_all


def call_guessed():
    return guessed(3), guessed(4)


# Variables that have values of several types.
def mixed(n: int):
    v = n
    if n > 2:
        v = 1.5
    if n > 4:
        v = None

    def get():
        return v

    def is_none():
        return v is None
    return get, is_none


def counter(step: int):
    n = 0

    def tick() -> int:
        nonlocal n
        n += step
        return n

    def get() -> int:
        return n

    def reset(to: int):
        nonlocal n
        n = to

    def clear():
        nonlocal n
        del n
    return tick, get, reset, clear


def assign(x):
    a = b = c = None

    def ints(v: int):
        nonlocal a
        a = v
        return a

    def floats(v: float):
        nonlocal b
        b = v
        return b

    def any_(v):
        nonlocal c
        c = v
        return c

    def swap(v: int):
        nonlocal a, b
        t = a
        a = v
        b = 2.0
        return t

    def look():
        return c
    return ints, floats, any_, swap, look


# Variables of functions further out.
def outside(a: int):
    b = a + 1

    def middle(c: int):
        def inside(d: int) -> int:
            return a * 1000 + b * 100 + c * 10 + d

        def set_all(x: int):
            nonlocal a, b, c
            a = x
            b = x + 1
            c = x + 2
        return inside, set_all
    return middle


# Not assigned when the function reads it, or never.
def late(k: int):
    def read() -> int:
        return v + k

    def remove():
        nonlocal v
        del v
    if k > 0:
        v = k * 2
    return read, remove


def shadow(int_: int):
    def only_locals(x: int):
        int_ = x
        return int_

    def with_default(x: int, y: int = 7):
        return x * int_ + y

    def with_keyword(x: int, *, y: int = 7):
        return x * int_ - y

    def with_rest(x: int, *rest, **kw):
        return x + int_
    return only_locals, with_default, with_keyword, with_rest


def loops(n: int):
    limit = n

    def count(x: int) -> int:
        nonlocal limit
        done = 0
        while x < limit:
            x += 1
            done += 1
            if done == 5:
                limit -= 1
        return done

    def triangle(m: int) -> int:
        t = 0
        for i in range(m):
            for j in range(limit):
                t += i * j
        return t
    return count, triangle


def table(seen: list[int], used: list[bool]):
    def mark(i: int) -> int:
        if used[i]:
            return 0
        used[i] = True
        seen[i] += 1
        return seen[i]
    return mark


class Base:
    def __init__(self, x: int):
        self.x = x

    def get(self) -> int:
        return self.x


class Derived(Base):
    def cls(self):
        return __class__

    def plus(self, y: int) -> int:
        k = __class__
        if k is None:
            return -1
        return self.x + y


def of_object(o: Base):
    def read() -> int:
        return o.x

    def write(v: int):
        o.x = v
    return read, write
