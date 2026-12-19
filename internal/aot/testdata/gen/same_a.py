"""Functions whose names are also the names of functions of same_b, and
names that differ only in case or punctuation."""


def f(a: int) -> int:
    return a + 1


def F(a: int) -> int:
    return a + 10


def g_h(a: int) -> int:
    return f(a) * 100 + F(a)
