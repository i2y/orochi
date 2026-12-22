"""Functions of strs: ord."""


def ord_c(c: str) -> int:
    return ord(c)


def ord_two(a: str, b: str) -> int:
    return ord(a) * 1114112 + ord(b)


def ord_diff(a: str, b: str, n: int) -> int:
    total = 0
    for i in range(n):
        total += ord(a) - ord(b) + i
    return total


def ord_local(c: str) -> int:
    d = c
    x = ord(d)
    return -x
