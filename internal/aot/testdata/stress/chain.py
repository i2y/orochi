# Calls of depth 5, recursion, and exceptions that are caught at another
# depth, while handlers walk the frames.
from rt import Boom, emit, invariants, oops, pure


def a(n: int, k: int) -> int:
    return b(n + 1, k) + 1


def b(n: int, k: int) -> int:
    m = n * 2
    return c(m, k) + n


def c(n: int, k: int) -> int:
    t = 0
    for i in range(3):
        t += d(n, k) + i
    return t


def d(n: int, k: int) -> int:
    return e(n, k) - e(n - 1, k + 1)


def e(n: int, k: int) -> int:
    if k == 0:
        return n // k
    if k == 1000:
        raise Boom(n)
    return n * k


def fib(n: int) -> int:
    if n < 2:
        return n
    return fib(n - 1) + fib(n - 2)


def even(n: int) -> bool:
    return True if n == 0 else odd(n - 1)


def odd(n: int) -> bool:
    return False if n == 0 else even(n - 1)


def depth(n: int, acc: int) -> int:
    below = acc + n
    if n == 0:
        return below
    return depth(n - 1, below) + 1


def big(n: int, x: int) -> int:
    # Leaves int64 at the depth 62 - n.
    if n == 0:
        return x
    return big(n - 1, x * 2) - 1


def guarded(n: int, k: int) -> int:
    try:
        return a(n, k)
    except ZeroDivisionError:
        return -1
    finally:
        n += 1


def finite() -> int:
    return fib(8)


pure(finite)
invariants(
    b=lambda v: v["m"] == v["n"] * 2,
    fib=lambda v: v["n"] >= 0,
    depth=lambda v: v["below"] == v["acc"] + v["n"],
)

for i in range(400):
    x = a(i, i % 7 + 1)
    y = guarded(i, i % 5)
    if i % 100 == 0:
        emit(x, y)
emit(fib(19), even(300), odd(301), depth(400, 1))
for n in (0, 1, 60, 61, 62, 63, 64, 200):
    emit(big(n, 1), big(n, -1))
for i in range(5):
    for k in (0, 1000):
        try:
            emit(a(i, k))
        except (Boom, ZeroDivisionError) as error:
            oops(error)
total = 0
for i in range(3000):
    try:
        total += e(i, 1000 if i % 3 == 0 else i % 4)
    except Boom as error:
        total += error.args[0]
    except ZeroDivisionError:
        total -= 1
emit(total)
