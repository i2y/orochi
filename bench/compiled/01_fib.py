import time


def fib(n: int) -> int:
    if n < 2:
        return n
    return fib(n - 1) + fib(n - 2)


start = time.perf_counter()
total = 0
for _ in range(3):
    total += fib(27)
elapsed = time.perf_counter() - start
if total != 3 * 196418:
    print("wrong")
print(f"{elapsed * 1000:.3f}")
