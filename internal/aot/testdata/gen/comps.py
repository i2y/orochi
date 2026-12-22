# Comprehensions, which the compiler inlines into the function: the locals that
# they bind have their old values again after them, also after an exception.

def squares(n: int):
    return [i * i for i in range(n)]

def evens(xs: list[int]):
    return [x for x in xs if x % 2 == 0]

def halves(xs: list[float]):
    return [x / 2 for x in xs if x > 0.5]

def products(xs: list[int], ys: list[int]):
    return [x * y for x in xs for y in ys if x != y]

def grid(n: int, k: int):
    return [[k] * n for _ in range(n)]

def table(n: int):
    return [[i * j for j in range(i)] for i in range(n)]

def transpose(m: list[list[int]]):
    if not m:
        return m
    return [[row[j] for row in m] for j in range(len(m[0]))]

def dict_of(xs: list[int]):
    return {x: x * x for x in xs}

def dict_str(xs: list[str]):
    return {s: len(s) for s in xs}

def set_of(xs: list[int]):
    return {x % 3 for x in xs}

def sums(xs: list[int]):
    t = 0
    for y in [x + 1 for x in xs]:
        t += y
    return t

def pairs(xs: list[int]):
    return [(x, x + 0.5) for x in xs]

def unpacked(ps: list[tuple[int, int]]):
    return [a - b for a, b in ps]

def tuple_items(t: tuple[int, ...]):
    return [x + 1 for x in t]

# The names of a comprehension and of the function around it.

def shadow_param(x: int, xs: list[int]):
    ys = [x for x in xs]
    return x, ys

def shadow_local(xs: list[int]):
    i = 100
    ys = [i for i in xs]
    return i, ys

def shadow_maybe(xs: list[int], b: bool):
    if b:
        i = 25
    ys = [i + 1 for i in xs]
    if b:
        return i, ys
    return 0, ys

def shadow_unbound(xs: list[int], b: bool):
    ys = [i + 1 for i in xs]
    if b:
        i = len(ys)
    return i


def shadow_nested(xs: list[int]):
    x = -1
    ys = [[x + y for y in xs if y > x] for x in xs]
    return x, ys

def shadow_twice(xs: list[int]):
    a = [v * 2 for v in xs]
    b = [v + 1 for v in a]
    v = len(a)
    c = [v for v in b]
    return v, c

def loop_after(xs: list[int]):
    t = 0
    for i in xs:
        t += i
        ys = [i for i in range(3)]
        t += i * len(ys)
    return t

def reads_outer(xs: list[int], k: int):
    return [x * k for x in xs if x < k]

# Exceptions inside and around them.

def raises(xs: list[int], d: int):
    return [x // d for x in xs]

def raises_caught(x: int, xs: list[int], d: int):
    ys = [x // d for x in xs]
    zs = [x % d for x in ys]
    return x, zs

def raises_index(xs: list[int], at: list[int]):
    i = -1
    ys = [xs[i] for i in at]
    return i, ys

def helper(x: int) -> int:
    if x > 4:
        return 1 // (x - 5)
    return x

def calls(xs: list[int]):
    return [helper(x) for x in xs]

def calls_shadow(x: int, xs: list[int]):
    ys = [helper(x) for x in xs]
    return x, ys

def calls_in_calls(xs: list[int]):
    return [helper(y) for y in [helper(x) for x in xs]]

def keys(xs: list[int], ys: list[int]):
    return {(x, y): x for x in xs for y in ys}

def in_loop(n: int):
    r = []
    for i in range(n):
        r.append([j for j in range(i) if j != 2])
    return r

def in_condition(xs: list[int]):
    if [x for x in xs if x > 2]:
        return 1
    return 0

def walrus(xs: list[int]):
    last = 0
    ys = [last := x + last for x in xs]
    return last, ys

def star(xs: list[int]):
    return [0, *[x + 1 for x in xs], 9]

def filled(n: int):
    primes = [True for _ in range(n)]
    for i in range(2, n):
        if primes[i]:
            for j in range(i * i, n, i):
                primes[j] = False
    return [i for i in range(2, n) if primes[i]]

def matmul(a: list[list[float]], b: list[list[float]]):
    n = len(b)
    return [[row[0] * b[0][j] + row[-1] * b[n - 1][j] for j in range(len(b[0]))] for row in a]
