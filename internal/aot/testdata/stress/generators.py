# Generators and closures that run between the steps of loops.
from rt import emit, invariants, oops, pure


def count_to(n: int):
    i = 0
    while i < n:
        yield i
        i += 1


def pairs(xs):
    last = None
    for x in xs:
        if last is not None:
            yield last, x
        last = x


def tree(n: int):
    if n:
        yield from tree(n - 1)
        yield n
        yield from tree(n - 1)


def accumulate(step: int):
    total = 0

    def add(x: int) -> int:
        nonlocal total
        total += x * step
        return total

    return add


def total(n: int) -> int:
    s = 0
    k = 0
    for x in count_to(n):
        s += x
        k += 1
    return s


def consume(n: int) -> int:
    add = accumulate(3)
    last = 0
    for i in range(n):
        last = add(i)
    return last


def fails(n: int):
    for i in range(n):
        yield 10 // (n - 2 - i)


def one() -> int:
    return total(5)


pure(one)
invariants(
    total=lambda v: v["s"] == v["k"] * (v["k"] - 1) // 2 or v["s"] == v["k"] * (v["k"] + 1) // 2,
    count_to=lambda v: 0 <= v["i"] <= v["n"],
)

emit(total(15_000), sum(count_to(15_000)))
emit(sum(b - a for a, b in pairs(count_to(5000))))
emit(sum(tree(11)), list(tree(3)))
emit(consume(10_000))
emit(max(x * x % 1009 for x in range(5000)))
try:
    emit(list(fails(10)))
except ZeroDivisionError as error:
    oops(error)
running = count_to(1000)
s = 0
for x in running:
    s += x
    if x == 500:
        break
for x in running:
    s -= x
emit(s, next(running, None))
