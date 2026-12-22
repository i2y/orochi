"""Lists and tuples of lists and tuples: what the lists hold is known from what
the code stores into them, and tested where it is read."""


def get2(m: list[list[int]], i: int, j: int) -> int:
    return m[i][j]


def set2(m: list[list[float]], i: int, x: float) -> None:
    m[i][0] = x


def rows_of(m: list[list[int]]) -> int:
    s = 0
    for row in m:
        for x in row:
            s = s ^ x
    return s


def matmul(a: list[list[float]], b: list[list[float]]) -> list[list[float]]:
    n = len(a)
    m = len(b[0])
    c = []
    for i in range(n):
        row = []
        ai = a[i]
        for j in range(m):
            s = 0.0
            for k in range(len(b)):
                s += ai[k] * b[k][j]
            row.append(s)
        c.append(row)
    return c


def table(n: int):
    rows = []
    for i in range(n):
        rows.append([0] * n)
    for i in range(n):
        for j in range(n):
            rows[i][j] = i * j
    return rows


def same_row(n: int):
    rows = [[0] * 3] * 2
    rows[0][1] = n
    return rows, rows[1][1]


def aliases(n: int) -> int:
    xs = []
    ys = xs
    ys.append(n)
    xs.append(n + 1)
    zs = [xs, ys]
    zs[1][0] += 5
    return xs[0] - ys[1]


def grown(n: int):
    xs = []
    for i in range(n):
        xs.append(i * 0.5)
    ys = []
    while xs:
        ys.append(xs.pop())
    return ys


def never_filled(n: int):
    xs = []
    if n > 100:
        return xs[n], n
    return None, len(xs)


def one_of(c: bool, n: int):
    xs = [n]
    if c:
        xs = [1.5]
    return xs[0]


def pairs(ps: list[tuple[int, int]]) -> int:
    s = 0
    for p in ps:
        a, b = p
        s += a - b
    for a, b in ps:
        s = s ^ a ^ b
    return s


def swap(a: int, b: int):
    return b, a


def swap_twice(a: int, b: int) -> int:
    a, b = swap(a, b)
    c, d = swap(b, a)
    return a - b + c - d


def fill(xs: list[int], n: int) -> None:
    for i in range(n):
        xs.append(i)


def filled(n: int):
    xs = []
    fill(xs, n)
    if xs:
        return xs[-1]
    return -1


def made(n: int):
    m = table(n)
    m.append([n])
    return m[-1][0] + len(m)


def deep(n: int):
    a = [[[n]]]
    a[0][0][0] = 2
    b = [[[a]]]
    return a[0][0], b


def self_item(n: int):
    xs = [None]
    xs[0] = xs
    ys = [xs, xs]
    return len(ys) + len(xs) + n, xs[0] is xs


def mixed_tuple(t: tuple[int, float], k: int):
    n, x = t
    return t[0] + k, t[1] * x, n


def list_in_tuple(m: list[list[int]], k: int):
    t = (m[0], k)
    t[0].append(k)
    return t[0][-1], len(t)


def sieve(n: int) -> int:
    flags = [True] * (n + 1)
    count = 0
    for i in range(2, n + 1):
        if flags[i]:
            count += 1
            for j in range(i * i, n + 1, i):
                flags[j] = False
    return count


def queens(n: int) -> int:
    if n > 6:
        return -1
    cols, up, down = [0] * n, [0] * (2 * n), [0] * (2 * n)
    return place(0, n, cols, up, down)


def place(r: int, n: int, cols: list[int], up: list[int], down: list[int]) -> int:
    if r == n:
        return 1
    k = 0
    for c in range(n):
        if not cols[c] and not up[r + c] and not down[r - c + n]:
            cols[c] = up[r + c] = down[r - c + n] = 1
            k += place(r + 1, n, cols, up, down)
            cols[c] = up[r + c] = down[r - c + n] = 0
    return k


def flips(p: list[int]) -> int:
    n = 0
    k = p[0]
    while k > 0 and k < len(p) and n < 50:
        p[:k + 1] = p[k::-1]
        n += 1
        k = p[0]
    return n


def distance(a: list[int], b: list[int]) -> int:
    prev = [0] * (len(b) + 1)
    for j in range(len(b) + 1):
        prev[j] = j
    for i in range(len(a)):
        cur = [i + 1]
        for j in range(len(b)):
            cost = prev[j]
            if a[i] != b[j]:
                cost = min(cost, min(prev[j + 1], cur[j])) + 1
            cur.append(cost)
        prev = cur
    return prev[-1]
