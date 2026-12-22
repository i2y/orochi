"""Calls between compiled functions: recursion, mutual recursion, results
of each kind, a callee that raises, one whose result is of another type
(an int past int64), one that returns None, one that never returns, and
calls in loops."""

import math


def sq(x: float) -> float:
    return x * x


def norm(x: float, y: float) -> float:
    return math.sqrt(sq(x) + sq(y))


def rec_fact(n: int) -> int:
    return 1 if n <= 1 else n * rec_fact(n - 1)


def rec_even(n: int) -> bool:
    return True if n == 0 else rec_odd(n - 1)


def rec_odd(n: int) -> bool:
    return False if n == 0 else rec_even(n - 1)


def rec_sum(n: int, x: float) -> float:
    if n <= 0:
        return x
    return rec_sum(n - 1, x * 0.5) + x


def inv(a: int) -> int:
    return 1000 // a


def inv_plus(a: int) -> int:
    return inv(a) + inv(a - 1)


def twice(a: int) -> int:
    return a * 2


def quad(a: int) -> int:
    return twice(twice(a))


def nothing(a: int) -> None:
    b = a + 1


def calls_nothing(a: int) -> int:
    nothing(a)
    nothing(a + 1)
    return a


def is_pos(a: int) -> bool:
    return a > 0


def count_pos(n: int) -> int:
    k = 0
    for i in range(-n, n):
        if is_pos(i):
            k += 1
    return k


def never(a: int) -> int:
    return y
    y = a


def calls_never(a: int) -> int:
    if a > 5:
        return never(a)
    return a


def loop_calls(n: int) -> float:
    s = 0.0
    for i in range(n):
        s += norm(float(i), 1.0) + twice(i)
    return s


def keep_locals(a: int, x: float) -> float:
    b = a * 3
    y = x + 1.0
    z = sq(y)
    return z + b + y + a + x


def live_across(a: int) -> int:
    return twice(a) + rec_fact(a)


def never_too(a: int) -> int:
    return never(a) + 1


def even_only(a: int) -> int:
    if a % 2 != 0:
        raise ValueError(a)
    return a


def loop_tries(n: int) -> int:
    # The except clause goes on with the loop, whose iterator nothing reads
    # after the call else.
    for i in range(1, n):
        try:
            return even_only(i) + inv(i - 2)
        except ValueError:
            continue
        except ZeroDivisionError:
            n -= 1
    return -n


# Arguments of which nothing is known, for parameters with a type: the call
# tests them, and the interpreter makes it for others.
def any_int(a):
    return inv(a)


def any_two(a, b):
    return norm(a, b), twice(b)


def any_left(a, b: float):
    x = b * 2.0
    return x + norm(a, x)


def maybe_int(a: int | None):
    return quad(a)


def any_items(xs: list):
    n = 0
    for x in xs:
        n += twice(x)
    return n


def any_keyword(a, b):
    return norm(y=b, x=a)
