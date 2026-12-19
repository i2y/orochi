"""Branches, loops and locals: if and else, while, for over range with one,
two and three arguments, break and continue, nested loops, locals that may
be unbound, tests of None, and the kinds of results."""


def loop_while(n: int) -> int:
    i = 0
    s = 0
    while i < n:
        s += i * i
        i += 1
    return s


def loop_range1(n: int) -> int:
    s = 0
    for i in range(n):
        s += i
    return s


def loop_range2(a: int, b: int) -> int:
    s = 0
    for i in range(a, b):
        s = s * 3 + i
    return s


def loop_range3(a: int, b: int, c: int) -> int:
    s = 0
    for i in range(a, b, c):
        s += i
        if s > 1000000:
            break
    return s


def loop_float(n: int, x: float) -> float:
    s = 0.0
    for i in range(n):
        s = s * x + i
    return s


def loop_break(n: int, stop: int) -> int:
    s = 0
    for i in range(n):
        if i == stop:
            break
        if i % 3 == 0:
            continue
        s += i
    return s


def loop_nested(n: int, m: int) -> int:
    s = 0
    for i in range(n):
        for j in range(m):
            if j > i:
                break
            s += i * j
    return s


def loop_while_else(n: int) -> int:
    i = 0
    while True:
        i += 1
        if i >= n:
            return i
        if i > 100:
            break
    return -i


def loop_last(n: int) -> int:
    for i in range(n):
        pass
    return i


def loop_long(a: int, b: int) -> int:
    s = 0
    for i in range(a, b):
        s += 1
        if s >= 3:
            break
    return s


def loop_neg_step(n: int) -> int:
    s = 0
    for i in range(n, -n, -3):
        s += i
    return s


def maybe(a: int, flag: bool) -> int:
    if flag:
        x = a
    return x


def maybe_float(x: float) -> float:
    if x > 0.0:
        y = x * 2.0
    elif x < 0.0:
        y = -x
    return y


def unbound(a: int) -> int:
    if a > 100:
        return a
    return z + a
    z = 1


def branches(a: int, b: int) -> int:
    if a > b:
        r = a - b
    elif a == b:
        r = 0
    else:
        r = b - a
    return r


def sign(x: float) -> int:
    if x > 0.0:
        return 1
    if x < 0.0:
        return -1
    if x == 0.0:
        return 0
    return 2


def truthy(a: int, x: float, c: bool) -> int:
    r = 0
    if a:
        r += 1
    if x:
        r += 2
    if c:
        r += 4
    if not a:
        r += 8
    if not x:
        r += 16
    while a and r < 100:
        r += 32
    return r


def none_tests(a: int) -> int:
    n = None
    r = 0
    if n is None:
        r += 1
    if n is not None:
        r += 2
    if a is None:
        r += 4
    if a is not None:
        r += 8
    if n:
        r += 16
    if not n:
        r += 32
    while n:
        r += 64
    return r


def returns_none(a: int) -> None:
    x = a + 1
    if x > 10:
        return
    x = x * 2


def returns_none_value(a: int) -> None:
    return None


def returns_bool(a: int) -> bool:
    return a > 0 and a < 10


def local_none(a: int) -> int:
    x = None
    y = x
    if y is None:
        return a
    return 0


def countdown(n: int) -> int:
    k = 0
    while n > 0:
        n -= 1
        k += 2
    return k


def collatz(n: int) -> int:
    steps = 0
    while n > 1 and steps < 1000:
        if n % 2 == 0:
            n = n // 2
        else:
            n = 3 * n + 1
        steps += 1
    return steps
