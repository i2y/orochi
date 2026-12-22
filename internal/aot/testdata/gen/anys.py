"""Functions with parameters of which nothing is known: no annotation, and no
call in the program that says what they are. The tests give them numbers of all
kinds and other objects (any_*), or numbers and what multiplies none (mul_*)."""

import math


def any_add(a, b):
    return a + b


def any_sub(a, b):
    return a - b


def mul_both(a, b):
    return a * b


def any_div(a, b):
    return a / b


def any_floordiv(a, b):
    return a // b


def any_mod(a, b):
    return a % b


def mul_inplace(a, b):
    a += b
    a *= 2
    a -= b
    return a


def mul_mixed(a, b):
    return a * 0.5 + b / 3 - a * b


def any_int_ops(a):
    return a + 1, 1 - a, a // 3, a % 5


def mul_int(a):
    return a * 3, 3 * a, a**2, a / 2


def any_float_ops(a):
    return a + 0.5, 2.5 - a, a / 0.25


def mul_float(a, x: float):
    return a * x + x * a


def any_float_more(a, x: float):
    return a // x + a % x


def any_float_pow(a, x: float):
    return a**x


def any_rfloat_pow(a, x: float):
    return x**a


def any_float_zero(a, x: float):
    return x / a


def any_bits(a, b):
    return (a & b) | (a ^ 7)


def any_shift(a):
    return (a << 3) + (a >> 1)


def any_lt(a, b):
    return a < b


def any_ge(a, b):
    return a >= b


def any_eq(a, b):
    return a == b


def any_ne(a, b):
    return a != b


def any_lt_int(a):
    return a < 3


def any_gt_int(a, i: int):
    return i > a


def any_le_float(a):
    return a <= 1.5


def any_between(a):
    return 0 <= a < 10.0


def any_eq_int(a):
    return a == 1


def any_eq_str(a):
    return a == "12"


def any_eq_none(a):
    return a == None


def any_ne_bool(a, b: bool):
    return b != a


def any_neg(a):
    return -a


def any_not(a):
    return not a


def any_if(a):
    if a:
        return 1
    return 2


def any_and(a, b):
    return a and b


def any_or_not(a, b):
    if not a or b:
        return a
    return b


def any_sqrt(a):
    return math.sqrt(a)


def any_floor(a):
    return math.floor(a) + math.ceil(a)


def any_atan2(a, b):
    return math.atan2(a, b)


def any_isnan(a):
    return math.isnan(a)


def any_log(a):
    return math.log(a)


def any_range(a, b):
    for i in range(a, b, 2):
        return i
    return None


def any_len(a):
    return len(a)


def any_abs(a):
    return abs(a)


def any_min(a, b):
    return min(a, b)


def any_max(a):
    return max(1, a)


def any_int(a):
    return int(a)


def any_float(a):
    return float(a)


def any_bool(a):
    return bool(a)


def any_item(xs: list[int], i):
    return xs[i]


def any_tuple_item(xs: tuple[float, ...], i):
    return xs[i]


def any_char(s: str, i):
    return s[i]


def any_store(xs: list[int], i):
    xs[i] = 5


def any_or_none(x: float | None):
    if x is None:
        return 0.5
    return x * 2.0


def any_int_or_none(n: int | None, m: int | None):
    if n and n > m:
        return n - 1
    return m


def any_sum(xs: list):
    s = 0.0
    for x in xs:
        s += x * 0.5
    return s


def any_count(xs: list, limit):
    n = 0
    for x in xs:
        if x > limit:
            n += 1
    return n


def any_early(a, b):
    # The stop is behind what the function has done.
    c = a + 1
    d = [c]
    d[0] = b * 2.0
    return c < b, d


def any_true_int(n: int | None):
    # A true int | None is an int, on both kinds of jumps.
    if n:
        return n + 1
    return 0 if n is None else -1


def any_true_float(x: float | None, y: float):
    while not x:
        x = y or 1.5
    return x * 2.0


def any_true_list(xs: list[int] | None):
    if xs:
        return xs[0] + len(xs)
    return -1


def any_true_str(s: str | None):
    if not s:
        return "none"
    return s + s


def any_true_bool(b: bool | None, n: int):
    if b and n > 1:
        return b
    return n or b


def any_true_loop(xs: list[int], n: int):
    best = None
    for x in xs:
        if best and best > x or x > n:
            best = x
    return best


# What can be None is the other type where None raises.


def any_opt_item(xs: list[int] | None, i: int | None):
    return xs[i]


def any_opt_unpack(t: tuple[int, float] | None):
    a, b = t
    return a + b


def any_opt_key(d: dict[str, int] | None, k: str):
    return d[k]


def any_opt_store(xs: list[int] | None, i: int | None):
    xs[i] = 1
    return xs


def any_opt_delete(xs: list[int] | None, i):
    del xs[i]
    return xs


def any_opt_iter(xs: list[int] | None):
    s = 0
    for x in xs:
        s += x
    return s


def any_opt_in(x: int, xs: list[int] | None):
    return x in xs


def any_opt_len(s: str | None):
    return len(s)


def any_opt_slice(s: str | None, i: int):
    return s[i:]


def any_opt_concat(s: str | None, t: str | None):
    return s + t


def any_opt_method(s: str | None):
    return s.upper()


def any_opt_append(xs: list[int] | None, x: int):
    xs.append(x)
    return len(xs)


def any_opt_less(s: str | None, t: str | None):
    return s < t


def any_opt_max(n: int | None):
    return max(n, 1) + abs(n)


# Objects of which nothing is known as containers.


def box_item(o, k):
    return o[k]


def box_first(o):
    return o[0], o[-1]


def box_store(o, k, v):
    o[k] = v
    return o


def box_in(o, x):
    return x in o, x not in o


def box_two(o):
    a, b = o
    return b, a


def box_swap(o):
    o, b = o
    return o, b


def box_count(o, k):
    n = 0
    for i in range(3):
        if k in o:
            n += 1
            o[k] = n
    return n, o


def any_joined(a):
    return "<" + a + ">"


def any_inside(a, b):
    return a in "abc", "b" not in b, a in "" or b in "xa"
