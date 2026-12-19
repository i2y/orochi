"""The builtins that the picker accepts: abs, min, max, int, float, bool and
range."""


def abs_i(a: int) -> int:
    return abs(a)


def abs_f(x: float) -> float:
    return abs(x)


def abs_b(c: bool) -> int:
    return abs(c)


def min_ii(a: int, b: int) -> int:
    return min(a, b)


def max_ii(a: int, b: int) -> int:
    return max(a, b)


def min_ff(x: float, y: float) -> float:
    return min(x, y)


def max_ff(x: float, y: float) -> float:
    return max(x, y)


def min_bb(c: bool, d: bool) -> bool:
    return min(c, d)


def max_bb(c: bool, d: bool) -> bool:
    return max(c, d)


def int_f(x: float) -> int:
    return int(x)


def int_i(a: int) -> int:
    return int(a)


def int_b(c: bool) -> int:
    return int(c)


def float_i(a: int) -> float:
    return float(a)


def float_f(x: float) -> float:
    return float(x)


def float_b(c: bool) -> float:
    return float(c)


def bool_i(a: int) -> bool:
    return bool(a)


def bool_f(x: float) -> bool:
    return bool(x)


def bool_b(c: bool) -> bool:
    return bool(c)


def range_sum(a: int, b: int) -> int:
    s = 0
    for i in range(a, b, 7):
        s += i
        if s > 10**9:
            break
    return s


def clamp(x: float, lo: float, hi: float) -> float:
    return max(lo, min(x, hi))


def mixed(a: int, x: float) -> float:
    return abs(float(a) - x) + int(x * 0.5) + min(a, 3) - max(-a, 5)
