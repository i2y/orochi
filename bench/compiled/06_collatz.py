import time


def chain(n: int) -> int:
    steps = 0
    while n != 1:
        if n % 2 == 0:
            n = n // 2
        else:
            n = 3 * n + 1
        steps += 1
    return steps


def longest(limit: int) -> int:
    best = 0
    best_n = 1
    for n in range(1, limit):
        s = chain(n)
        if s > best:
            best = s
            best_n = n
    return best_n


start = time.perf_counter()
n = longest(100_000)
elapsed = time.perf_counter() - start
if n != 77031:
    print("wrong")
print(f"{elapsed * 1000:.3f}")
