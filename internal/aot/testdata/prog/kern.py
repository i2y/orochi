# The operations that count the C recursion (StopCRecursion), and calls of
# builtin functions, called from another module.

import math


def eq_none(x: int) -> bool:
    return x == None


def lt_bool(p: bool, a: int) -> bool:
    return p < a


def lt_mixed(a: int, x: float) -> bool:
    return a < x


def lo(a: int, b: int) -> int:
    return min(a, b)


def hi(x: float, y: float) -> float:
    return max(x, y)


def ab(a: int) -> int:
    return abs(a)


def fl(a: int) -> int:
    return math.floor(a)


def sq(x: float) -> float:
    return math.sqrt(x)


def at2(x: float, y: float) -> float:
    return math.atan2(x, y)
