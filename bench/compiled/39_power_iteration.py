import math
import time


def entry(i: int, j: int) -> float:
    return 1.0 / ((i + j) * (i + j + 1) / 2 + i + 1)


def times(v: list[float]) -> list[float]:
    n = len(v)
    return [sum(entry(i, j) * v[j] for j in range(n)) for i in range(n)]


def times_transposed(v: list[float]) -> list[float]:
    n = len(v)
    return [sum(entry(j, i) * v[j] for j in range(n)) for i in range(n)]


def dot(a: list[float], b: list[float]) -> float:
    return sum(x * y for x, y in zip(a, b))


def norm(n: int, rounds: int) -> float:
    v = [1.0] * n
    for _ in range(rounds):
        v = times_transposed(times(v))
        length = math.sqrt(dot(v, v))
        v = [x / length for x in v]
    w = times(v)
    return math.sqrt(dot(w, w))


start = time.perf_counter()
result = f"{norm(180, 10):.9f}"
elapsed = time.perf_counter() - start
if result != "1.274223402":
    print("wrong", result)
print(f"{elapsed * 1000:.3f}")
