import math
import time


def simpson(a: float, b: float, n: int) -> float:
    h = (b - a) / n
    s = math.sin(a) + math.sin(b)
    for i in range(1, n):
        x = a + i * h
        if i % 2 == 1:
            s += 4.0 * math.sin(x)
        else:
            s += 2.0 * math.sin(x)
    return s * h / 3.0


start = time.perf_counter()
area = simpson(0.0, math.pi, 1_000_000)
elapsed = time.perf_counter() - start
if abs(area - 2.0) > 1e-9:
    print("wrong")
print(f"{elapsed * 1000:.3f}")
