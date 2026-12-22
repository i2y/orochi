import time


def gcd(a: int, b: int) -> int:
    while b:
        a, b = b, a % b
    return a


def next_seed(seed: int) -> int:
    return (seed * 1103515245 + 12345) % 2147483648


def clamp(x: float, low: float, high: float) -> float:
    if x < low:
        return low
    if x > high:
        return high
    return x


def lerp(a: float, b: float, t: float) -> float:
    return a + (b - a) * t


def smooth(t: float) -> float:
    return t * t * (3.0 - 2.0 * t)


def is_prime(n: int) -> bool:
    if n < 2:
        return False
    if n % 2 == 0:
        return n == 2
    d = 3
    while d * d <= n:
        if n % d == 0:
            return False
        d += 2
    return True


def noise(x: float, a: float, b: float) -> float:
    return lerp(a, b, smooth(clamp(x, 0.0, 1.0)))


def run(n: int) -> tuple[int, int, float]:
    seed = 42
    coprime = 0
    primes = 0
    total = 0.0
    for i in range(n):
        seed = next_seed(seed)
        a = seed >> 12
        seed = next_seed(seed)
        b = seed >> 12
        if gcd(a, b) == 1:
            coprime += 1
        if is_prime(i):
            primes += 1
        total += noise(a / 400000.0 - 0.1, 1.0, b / 1000.0)
    return coprime, primes, total


start = time.perf_counter()
result = run(100_000)
elapsed = time.perf_counter() - start
if result != (60958, 9592, 14279676.79416626):
    print("wrong", result)
print(f"{elapsed * 1000:.3f}")
