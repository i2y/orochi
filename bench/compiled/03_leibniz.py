import time


def leibniz(n: int) -> float:
    s = 0.0
    sign = 1.0
    for k in range(n):
        s += sign / (2 * k + 1)
        sign = -sign
    return 4.0 * s


start = time.perf_counter()
pi = leibniz(3_000_000)
elapsed = time.perf_counter() - start
if abs(pi - 3.14159265) > 1e-6:
    print("wrong")
print(f"{elapsed * 1000:.3f}")
