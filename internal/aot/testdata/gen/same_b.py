"""Functions whose names are also the names of functions of same_a."""


def f(a: int) -> int:
    return a + 2


def F(a: int) -> int:
    return a + 20


def g_h(a: int) -> int:
    return f(a) * 1000 + F(a)
