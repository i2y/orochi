import time


def mandel_point(cr: float, ci: float, limit: int) -> int:
    zr = 0.0
    zi = 0.0
    for k in range(limit):
        tr = zr * zr - zi * zi + cr
        zi = 2.0 * zr * zi + ci
        zr = tr
        if zr * zr + zi * zi > 4.0:
            return k
    return limit


def mandelbrot(w: int, h: int, limit: int) -> int:
    total = 0
    for y in range(h):
        for x in range(w):
            total += mandel_point(2.0 * x / w - 1.5, 2.0 * y / h - 1.0, limit)
    return total


start = time.perf_counter()
total = mandelbrot(200, 200, 100)
elapsed = time.perf_counter() - start
if total <= 0:
    print("wrong")
print(f"{elapsed * 1000:.3f}")
