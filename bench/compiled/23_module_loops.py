import math
import time

start = time.perf_counter()

# The sum of the digits of the numbers below LIMIT, by a while loop.
LIMIT: int = 60_000
digits: int = 0
for number in range(LIMIT):
    rest: int = number
    while rest > 0:
        digits += rest % 10
        rest //= 10

# Newton's method for the square roots of 1 to 40,000.
error: float = 0.0
for number in range(1, 40_000):
    guess: float = number / 2.0
    for _ in range(14):
        guess = 0.5 * (guess + number / guess)
    error += abs(guess - math.sqrt(number))

# A histogram of a pseudo-random sequence.
seed: int = 1
histogram: list[int] = [0] * 16
for _ in range(200_000):
    seed = (seed * 48271) % 2147483647
    histogram[seed & 15] += 1

# The longest run of rising values.
longest: int = 0
current: int = 0
previous: int = 0
for _ in range(200_000):
    seed = (seed * 48271) % 2147483647
    if seed > previous:
        current += 1
        if current > longest:
            longest = current
    else:
        current = 0
    previous = seed

result = (digits, error, min(histogram), max(histogram), longest)
elapsed = time.perf_counter() - start
if result != (1_230_000, 2.1414403583719377e-10, 12313, 12633, 7):
    print("wrong", result)
print(f"{elapsed * 1000:.3f}")
