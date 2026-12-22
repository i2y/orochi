# Loops of numbers whose locals have a relation at every point where another
# thread or a signal handler can look at the frame.
from rt import emit, invariants, pure


def triangle(n: int) -> int:
    i = 0
    s = 0
    while i < n:
        i += 1
        s += i
    return s


def squares(n: int) -> int:
    total = 0
    for i in range(n):
        odd = 2 * i + 1
        total += odd
    return total


def nested(rows: int, columns: int) -> int:
    count = 0
    for y in range(rows):
        for x in range(columns):
            count += 1
    return count


def halves(n: int) -> float:
    a = 0.0
    b = 0
    while b < n:
        b += 1
        a += 0.5
    return a


def swaps(n: int) -> int:
    a, b = 0, 1
    for _ in range(n):
        a, b = b, a
    return a * 10 + b


def overflow(n: int) -> int:
    # Leaves int64 in the middle of the loop.
    x = 1
    k = 0
    while k < n:
        k += 1
        x *= 2
    return x


def changes(n: int):
    # The local x is an int, then a float, then a str.
    x = 0
    for i in range(n):
        if i == n // 3:
            x = 0.5
        elif i == 2 * n // 3:
            x = "s"
        elif i < 2 * n // 3:
            x += 1
    return x


def collatz(limit: int) -> tuple[int, int]:
    best = 0
    where = 0
    for start in range(1, limit):
        n = start
        steps = 0
        while n != 1:
            n = n // 2 if n % 2 == 0 else 3 * n + 1
            steps += 1
        if steps > best:
            best = steps
            where = start
    return best, where


def small() -> int:
    total = 0
    for k in range(20):
        total += k * k
    return total


pure(small)
invariants(
    triangle=lambda v: v["s"] == v["i"] * (v["i"] + 1) // 2,
    squares=lambda v: v["total"] in (v["i"] ** 2, (v["i"] + 1) ** 2),
    nested=lambda v: v["count"] == v["y"] * v["columns"] or 0 <= v["count"] - (v["y"] * v["columns"] + v["x"]) <= 1,
    halves=lambda v: v["a"] * 2 == v["b"],
    swaps=lambda v: {v["a"], v["b"]} == {0, 1},
    overflow=lambda v: v["x"] == 1 << v["k"],
    collatz=lambda v: v["n"] >= 1 and v["where"] <= v["start"],
)

for round in range(4):
    emit(triangle(30_000 + round), squares(30_000), nested(120, 150 + round), halves(30_000), swaps(20_001))
    for n in range(61, 70):
        emit(overflow(n))
    emit(overflow(300), changes(9000 + round), collatz(1200), small())
