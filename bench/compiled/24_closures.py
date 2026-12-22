import time
from collections.abc import Callable


def polynomial(a: float, b: float, c: float) -> Callable[[float], float]:
    def value(x: float) -> float:
        return (a * x + b) * x + c

    return value


def counter(step: int) -> Callable[[], int]:
    n = 0

    def tick() -> int:
        nonlocal n
        n += step
        return n

    return tick


def integrate(f: Callable[[float], float], low: float, high: float, n: int) -> float:
    h = (high - low) / n

    def at(i: int) -> float:
        return low + (i + 0.5) * h

    total = 0.0
    for i in range(n):
        total += f(at(i))
    return total * h


def queens(n: int) -> int:
    columns = [False] * n
    rising = [False] * (2 * n)
    falling = [False] * (2 * n)

    def place(row: int) -> int:
        if row == n:
            return 1
        found = 0
        for column in range(n):
            if columns[column] or rising[row + column] or falling[row - column + n]:
                continue
            columns[column] = rising[row + column] = falling[row - column + n] = True
            found += place(row + 1)
            columns[column] = rising[row + column] = falling[row - column + n] = False
        return found

    return place(0)


def run() -> tuple[float, int, int, int]:
    area = integrate(polynomial(1.5, -2.0, 0.25), 0.0, 4.0, 400_000)
    tick = counter(3)
    last = 0
    for _ in range(500_000):
        last = tick()
    adders = [lambda x, k=k: x + k for k in range(5)]
    total = 0
    for i in range(200_000):
        total = adders[i % 5](total)
    return area, last, total, queens(8)


start = time.perf_counter()
result = run()
elapsed = time.perf_counter() - start
if result != (16.999999999949893, 1_500_000, 400_000, 92):
    print("wrong", result)
print(f"{elapsed * 1000:.3f}")
