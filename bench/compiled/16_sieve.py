import time


def sieve_slices(n: int) -> list[bool]:
    flags = [True] * n
    flags[0] = flags[1] = False
    i = 2
    while i * i < n:
        if flags[i]:
            flags[i * i :: i] = [False] * ((n - 1 - i * i) // i + 1)
        i += 1
    return flags


def sieve_loops(n: int) -> bytearray:
    flags = bytearray(n)
    for i in range(2, n):
        if i * i >= n:
            break
        if flags[i] == 0:
            for j in range(i * i, n, i):
                flags[j] = 1
    return flags


def gaps(primes: list[int]) -> tuple[int, int]:
    widest = 0
    where = 0
    for i in range(1, len(primes)):
        gap = primes[i] - primes[i - 1]
        if gap > widest:
            widest = gap
            where = primes[i - 1]
    return widest, where


start = time.perf_counter()
N = 1_000_000
flags = sieve_slices(N)
primes = [i for i in range(N) if flags[i]]
composites = sieve_loops(N)
count = 0
for i in range(2, N):
    if not composites[i]:
        count += 1
result = (len(primes), count, primes[-1], gaps(primes))
elapsed = time.perf_counter() - start
if result != (78498, 78498, 999_983, (114, 492_113)):
    print("wrong", result)
print(f"{elapsed * 1000:.3f}")
