import math


def fib(n: int) -> int:
    return n if n < 2 else fib(n - 1) + fib(n - 2)


def floop(n: int) -> float:
    s = 0.0
    for i in range(n):
        s += i * 0.5
    return s


def idiv(a: int, b: int) -> int:
    return a // b


def hyp(x: float, y: float) -> float:
    return math.sqrt(x * x + y * y)


def iadd(a: int, b: int) -> int:
    return a + b


def idiv1(a: int, b: int) -> int:
    return idiv(a, b) + 1


def idiv2(a: int, b: int) -> int:
    return idiv1(a, b) * 2


def rec(n: int) -> int:
    return 0 if n <= 0 else rec(n - 1) + 1
