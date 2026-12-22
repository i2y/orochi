import time


def tak(x: int, y: int, z: int) -> int:
    if y >= x:
        return z
    return tak(tak(x - 1, y, z), tak(y - 1, z, x), tak(z - 1, x, y))


def ackermann(m: int, n: int) -> int:
    if m == 0:
        return n + 1
    if n == 0:
        return ackermann(m - 1, 1)
    return ackermann(m - 1, ackermann(m, n - 1))


def hanoi(n: int, a: int, b: int, c: int) -> int:
    if n == 0:
        return 0
    return hanoi(n - 1, a, c, b) + a * c + hanoi(n - 1, b, a, c)


def is_even(n: int) -> bool:
    if n == 0:
        return True
    return is_odd(n - 1)


def is_odd(n: int) -> bool:
    if n == 0:
        return False
    return is_even(n - 1)


def power(x: float, n: int) -> float:
    if n == 0:
        return 1.0
    half = power(x, n // 2)
    if n % 2 == 0:
        return half * half
    return half * half * x


def run() -> tuple[int, int, int, int, float]:
    evens = 0
    for n in range(300):
        if is_even(n):
            evens += 1
    s = 0.0
    for n in range(40_000):
        s += power(1.001, n)
    return tak(20, 14, 7), ackermann(2, 250), hanoi(17, 1, 2, 3), evens, s


start = time.perf_counter()
result = run()
elapsed = time.perf_counter() - start
if result != (8, 503, 480_593, 150, 2.307274003079796e+20):
    print("wrong", result)
print(f"{elapsed * 1000:.3f}")
