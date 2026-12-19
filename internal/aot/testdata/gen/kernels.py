"""The kernels of the measurements: the loop of spectral_norm over eval_A
and mandelbrot's loops over the pixels (int) and the orbit (float)."""


def eval_A(i: int, j: int) -> float:
    return 1.0 / ((i + j) * (i + j + 1) // 2 + i + 1)


def eval_A_loop(n: int) -> float:
    s = 0.0
    for i in range(n):
        for j in range(n):
            s += eval_A(i, j) * (j + 1)
    return s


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
