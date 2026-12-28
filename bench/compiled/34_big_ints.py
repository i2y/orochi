import time


def pi_digits(n: int) -> str:
    """The first n digits of pi, by the unbounded spigot of Gibbons."""
    digits = []
    q, r, t, k, m, x = 1, 0, 1, 1, 3, 3
    while len(digits) < n:
        if 4 * q + r - t < m * t:
            digits.append(str(m))
            q, r, m = 10 * q, 10 * (r - m * t), 10 * (3 * q + r) // t - 10 * m
        else:
            q, r, t, k, m, x = (q * k, (2 * q + r) * x, t * x, k + 1,
                                (q * (7 * k + 2) + r * x) // (t * x), x + 2)
    return "".join(digits)


def fibonacci(n: int) -> int:
    a, b = 0, 1
    for _ in range(n):
        a, b = b, a + b
    return a


def binomial_row(n: int) -> int:
    row = [1]
    for _ in range(n):
        row = [1] + [row[i] + row[i + 1] for i in range(len(row) - 1)] + [1]
    return max(row)


def square_root(n: int) -> int:
    x = 1 << (n.bit_length() + 1) // 2
    while True:
        y = (x + n // x) // 2
        if y >= x:
            return x
        x = y


def work() -> tuple[str, int, int, int]:
    small = 0
    for n in range(80, 580):
        small += fibonacci(n) % 1_000_003
    roots = 0
    for n in range(12_000):
        roots += square_root(10**24 + n * 10**20) % 1_000
    return pi_digits(800)[-10:], small, binomial_row(400) % 1_000_003, roots


start = time.perf_counter()
result = work()
elapsed = time.perf_counter() - start
if result != ("8160963185", 263_187_170, 429_515, 5_990_046):
    print("wrong", result)
print(f"{elapsed * 1000:.3f}")
