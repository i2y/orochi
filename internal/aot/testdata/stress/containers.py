# Lists, dicts, sets and strings that change in loops.
from rt import emit, invariants, oops, pure


def fill(n: int) -> list[int]:
    xs = []
    for i in range(n):
        xs.append(i * i)
    return xs


def prefix(xs: list[int]) -> list[int]:
    out = [0]
    for x in xs:
        out.append(out[-1] + x)
    return out


def rotate(xs: list[int], n: int) -> list[int]:
    for _ in range(n):
        xs.append(xs.pop(0))
    return xs


def bubble(xs: list[int]) -> int:
    swaps = 0
    n = len(xs)
    while n > 1:
        for i in range(n - 1):
            if xs[i] > xs[i + 1]:
                xs[i], xs[i + 1] = xs[i + 1], xs[i]
                swaps += 1
        n -= 1
    return swaps


def table(n: int) -> list[list[int]]:
    rows = [[0] * n for _ in range(n)]
    for y in range(n):
        for x in range(n):
            rows[y][x] = rows[y - 1][x] + x if y else x
    return rows


def count(words: list[str]) -> dict[str, int]:
    counts = {}
    for word in words:
        counts[word] = counts.get(word, 0) + 1
    return counts


def primes(n: int) -> list[int]:
    found = []
    composite = set()
    for i in range(2, n):
        if i in composite:
            continue
        found.append(i)
        for k in range(i * i, n, i):
            composite.add(k)
    return found


def digits(n: int) -> str:
    text = ""
    while n:
        text = chr(48 + n % 10) + text
        n //= 10
    return text


def grows(xs: list[int]) -> int:
    # The list grows while it is read.
    total = 0
    for x in xs:
        total += x
        if len(xs) < 2000:
            xs.append(x + 1)
    return total


def mixed(xs: list) -> float:
    total = 0
    for x in xs:
        try:
            total += x
        except TypeError as e:
            total += len(x)
    return total


def shrink(d: dict[int, int]) -> int:
    seen = 0
    for key in d:
        seen += 1
        if seen == 50:
            del d[key]
    return seen


def tiny() -> int:
    return bubble([5, 3, 1, 4, 2])


pure(tiny)
invariants(
    fill=lambda v: len(v["xs"]) in (v["i"], v["i"] + 1),
    prefix=lambda v: len(v["out"]) >= 1,
    rotate=lambda v: len(v["xs"]) in (39, 40),
    count=lambda v: v["word"] in v["counts"] or sum(v["counts"].values()) >= 0,
)

xs = fill(4000)
emit(len(xs), xs[-1], prefix(xs)[-1])
emit(rotate(list(range(40)), 3000))
values = [(i * 7919) % 211 for i in range(150)]
emit(bubble(values), values)
emit(table(70)[-1])
emit(count([f"w{i % 17}" for i in range(3000)]))
emit(len(primes(6000)), primes(100))
emit([digits(n) for n in (0, 7, 1234567890, 2**63, 2**70)])
emit(grows([1, 2, 3]))
emit(mixed([1, 2.5, "abc", True, [1, 2], 2**70] * 200))
try:
    emit(shrink({k: k for k in range(100)}))
except RuntimeError as error:
    oops(error)
