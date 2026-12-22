import time


def make(n: int, seed: int) -> list[list[float]]:
    m = []
    for _ in range(n):
        row = []
        for _ in range(n):
            seed = (seed * 48271) % 2147483647
            row.append(seed / 2147483647.0)
        m.append(row)
    return m


def matmul(a: list[list[float]], b: list[list[float]]) -> list[list[float]]:
    n = len(a)
    m = len(b[0])
    c = [[0.0] * m for _ in range(n)]
    for i in range(n):
        for j in range(m):
            s = 0.0
            for k in range(len(b)):
                s += a[i][k] * b[k][j]
            c[i][j] = s
    return c


def transpose(a: list[list[float]]) -> list[list[float]]:
    return [[row[j] for row in a] for j in range(len(a[0]))]


def trace(a: list[list[float]]) -> float:
    s = 0.0
    for i in range(len(a)):
        s += a[i][i]
    return s


start = time.perf_counter()
a = make(120, 1)
b = make(120, 7)
c = matmul(a, transpose(b))
d = matmul(c, b)
result = (trace(c), trace(d))
elapsed = time.perf_counter() - start
if result != (3737.81672475389, 211005.14296268966):
    print("wrong", result)
print(f"{elapsed * 1000:.3f}")
