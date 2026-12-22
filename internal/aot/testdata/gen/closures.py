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


# Code that makes functions and calls them.
def twice(n: int):
    def add(x: int):
        return x + n
    return add(add(1))


def shared(n: int, k: int):
    def bump(by: int) -> int:
        nonlocal n
        n += by
        return n
    a = bump(1)
    b = bump(k)
    return a * b + n


# The code stops between the making of the function and the return.
def keep(n: int, k: int):
    def get() -> int:
        return n

    def add(x: int) -> int:
        nonlocal n
        n = n + x
        return n
    n = n * k
    add(1)
    return get


def keep_two(n: int, k: int):
    def get() -> int:
        return n

    def add(x: int) -> int:
        nonlocal n
        n = n + x
        return n
    add(2)
    m = n * k
    if m < 0:
        return get
    return add


def recursive(n: int) -> int:
    def fact(m: int) -> int:
        if m < 2:
            return 1
        return m * fact(m - 1)
    return fact(n)


def mutual(n: int, top: int) -> bool:
    def even(m: int) -> bool:
        if m == 0:
            return True
        return odd(m - 1)

    def odd(m: int) -> bool:
        if m == top:
            return False
        return even(m - 1)
    return even(n)


def with_lambdas(k: int) -> int:
    add = lambda x: x + k
    scale = lambda x, by=k: x * by
    both = lambda x: add(scale(x))
    return add(1) + scale(2) + scale(3, 4) + scale(by=5, x=6) + both(7)


def defaults(a: int, b: float) -> float:
    def f(x: int, y: float = b, z: int = a) -> float:
        return x * y + z

    def g(x: int = a) -> int:
        return x - 1
    return f(1) + f(2, 1.5) + f(3, z=4) + g() + g(9)


def annotated(n: int):
    """Has an inner function with everything that a def can have."""
    def inner(x: int, y: list[int] = None, *rest: str) -> float:
        "The inner one."
        return x + n
    return inner


# Functions as arguments, items and attributes.
def compose(f, g, x: int):
    return f(g(x))


def add_and_scale(a: int, b: int, x: int):
    return compose(lambda v: v + a,
                   lambda w: w * b, x)


def apply(f, x: int, n: int):
    for _ in range(n):
        x = f(x)
    return x


def apply_adder(a: int, x: int, n: int):
    return apply(lambda y: y + a, x, n)


def integrate(f, low: float, high: float, n: int) -> float:
    h = (high - low) / n

    def at(i: int) -> float:
        return low + (i + 0.5) * h
    total = 0.0
    for i in range(n):
        total += f(at(i))
    return total * h


def area(n: int) -> float:
    return integrate(polynomial(1.5, -2.0, 0.25), 0.0, 4.0, n)


def queens(columns: list[bool], rising: list[bool], falling: list[bool], n: int) -> int:
    def place(row: int) -> int:
        if row == n:
            return 1
        found = 0
        for column in range(n):
            if columns[column] or rising[row + column] or falling[row - column + n]:
                continue
            columns[column] = rising[row + column] = falling[row - column + n] = True
            found += place(row + 1)
            columns[column] = rising[row + column] = falling[row - column + n] = False
        return found
    return place(0)


# A loop makes functions of one def, which have one cell.
def one_cell(n: int) -> int:
    total = 0
    k = 0
    while k < n:
        def f(x: int) -> int:
            return x * k
        k += 1
        total += f(2)
    return total


# The callee stops, in calls of calls.
def deep_stop(a: int, b: int):
    c = a

    def inner(x: int) -> int:
        nonlocal c
        c += 1
        return x * b

    def middle(x: int) -> int:
        nonlocal c
        c += 10
        r = inner(x) + 1
        c += 100
        return r
    r = middle(a)
    return r + c


# What an inner function calls has another code now, or is no function.
def replaced(n: int):
    def callee(x: int) -> int:
        return x + n

    def caller(x: int) -> int:
        return callee(x) * 2
    return caller, callee


def raises_inside(n: int) -> int:
    def div(x: int) -> int:
        return 100 // (x - n)

    def through(x: int) -> int:
        return div(x) + 1
    return through(3)


top_lambda = lambda a, b=2: a * b


# Builtins call what the code made.
def by_last(pairs: list[tuple[int, float]]):
    return sorted(pairs, key=lambda p: p[1])


def mapped(xs: list[int], k: int):
    return list(map(lambda x: x * k, xs)), [x for x in filter(lambda x: x > k, xs)]


# A decorator.
def counted(f):
    calls = 0

    def wrapper(x: int):
        nonlocal calls
        calls += 1
        return f(x) + calls
    return wrapper


@counted
def decorated(x: int) -> int:
    return x * 2


def call_decorated(n: int) -> int:
    return decorated(n) + decorated(n + 1)


# Cells that are read before they have a value, and deleted ones.
def not_yet(n: int) -> int:
    def get() -> int:
        return later
    if n > 0:
        later = n
    return get()


def gone(n: int) -> int:
    def get() -> int:
        return n
    a = get()
    if a > 3:
        del n
    return a + get()


# The inner function calls a function of the module, which can be another one.
def helper(x: int) -> int:
    return x + 1000


def uses_helper(n: int) -> int:
    def g(x: int) -> int:
        return helper(x) * n
    return g(1) + g(2)


def uses_helper_in_a_loop(n: int) -> int:
    def g(x: int) -> int:
        return helper(x) * n
    total = 0
    for i in range(n):
        total += g(i)
        if i == 2:
            str(total)
    return total


# Containers that a function shares with the ones in it.
def tally(words: list[str]) -> dict[str, int]:
    counts = {}

    def add(word):
        if word in counts:
            counts[word] += 1
        else:
            counts[word] = 1
    for word in words:
        add(word)
    return counts


def collected(n: int) -> int:
    out = []

    def add(x):
        out.append(x * 2)
    for i in range(n):
        add(i)
    total = 0
    for x in out:
        total += x
    return total


def lambdas_in_a_list(n: int) -> int:
    adders = [lambda x, k=k: x + k for k in range(3)]
    total = 0
    for i in range(n):
        total = adders[i % 3](total)
    return total


def memo(f):
    known = {}

    def g(n: int) -> int:
        if n in known:
            return known[n]
        r = known[n] = f(n)
        return r
    return g


@memo
def fib(n: int) -> int:
    if n < 2:
        return n
    return fib(n - 1) + fib(n - 2)
