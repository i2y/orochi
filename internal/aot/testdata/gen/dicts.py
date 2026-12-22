"""Dicts and sets whose keys are ints, floats, strs, bools, None and tuples of
these: what the hash or the equality of any other key runs is the
interpreter's."""


def get_i(d: dict[int, int], k: int) -> int:
    return d[k]


def get_s(d: dict[str, int], k: str) -> int:
    return d[k]


def get_f(d: dict[int, int], x: float) -> int:
    return d[x]


def get_t(d: dict[int, int], a: int, b: int) -> int:
    return d[a, b]


def get_none(d: dict[int, int]) -> int:
    return d[None] + d[True]


def store(d: dict[int, int], k: int, v: int) -> None:
    d[k] = v


def store_s(d: dict[str, int], k: str, v: float) -> int:
    d[k] = v
    return len(d)


def store_t(d: dict[int, int], a: int, x: float) -> None:
    d[a, x] = a
    d[None] = 1
    d[False] = 2


def delete(d: dict[int, int], k: int) -> None:
    del d[k]


def add_to(d: dict[int, int], k: int) -> None:
    d[k] += 1


def in_d(d: dict[int, int], k: int) -> int:
    n = 0
    if k in d:
        n = 1
    if None not in d:
        n += 2
    return n


def get_one(d: dict[int, int], k: int):
    return d.get(k)


def get_two(d: dict[int, int], k: int) -> int:
    return d.get(k, -1)


def get_other(d: dict[str, int], k: str):
    return d.get(k, 0.5), d.get(k, d), d.get(k, None)


def set_default(d: dict[int, int], k: int) -> int:
    return d.setdefault(k, 7)


def default_list(d: dict[int, list[int]], k: int) -> int:
    d.setdefault(k, []).append(k)
    return len(d[k])


def pop_one(d: dict[int, int], k: int) -> int:
    return d.pop(k)


def pop_two(d: dict[int, int], k: int):
    return d.pop(k, 0), d.pop(k, None)


def update(d: dict[int, int], e: dict[int, int]) -> None:
    d.update(e)


def update_self(d: dict[int, int]) -> None:
    d.update(d)


def clear(d: dict[str, int]) -> int:
    d.clear()
    return len(d)


def copy(d: dict[int, int], k: int) -> dict[int, int]:
    e = d.copy()
    e[k] = 0
    return e


def truth(d: dict[int, int], s: set[int]) -> int:
    k = 0
    if d:
        k = 1
    if not s:
        k += 2
    if bool(d) and bool(s):
        k += 4
    return k + len(d) + len(s)


def display(a: int, x: float, s: str):
    return {}, {a: x}, {x: a, s: None, None: s, (a, x): 1, True: 2, 1: 3}


def display_star(d: dict[int, int], a: int):
    return {**d, a: a}, {a: 1, **d}


def histogram(xs: list[int]):
    d = {}
    for x in xs:
        d[x] = d.get(x, 0) + 1
    return d


def words(xs: list[str]):
    d = {}
    for x in xs:
        if x in d:
            d[x] += 1
        else:
            d[x] = 1
    return d


def groups(xs: list[int]):
    d = {}
    for x in xs:
        k = x % 3
        if k not in d:
            d[k] = []
        d[k].append(x)
    return d


def fib_memo(n: int, memo: dict[int, int]) -> int:
    if n in memo:
        return memo[n]
    if n < 2:
        return 1
    r = (fib_memo(n - 1, memo) + fib_memo(n - 2, memo)) % 1000
    memo[n] = r
    return r


def lists_in(d: dict[int, list[int]], k: int, i: int) -> int:
    return d[k][i]


def grid(n: int):
    g = {}
    for i in range(n):
        for j in range(n):
            g[i, j] = i - j
    s = 0
    for i in range(n):
        s += g[i, i] + g.get((i, n), 5)
    return s, g


def set_add(s: set[int], x: int) -> int:
    s.add(x)
    return len(s)


def set_ops(s: set[int], x: int) -> bool:
    s.discard(x)
    s.add(x)
    s.remove(x)
    return x in s


def set_remove(s: set[int], x: int) -> None:
    s.remove(x)


def set_in(s: set[int], x: float) -> bool:
    return x in s or None in s


def set_in_s(s: set[str], x: str) -> bool:
    return x not in s


def set_update(s: set[int], xs: list[int], t: tuple[int, ...]) -> None:
    s.update(xs)
    s.update(t)


def set_update_set(s: set[int], u: set[int]) -> None:
    s.update(u)


def set_copy(s: set[int], x: int):
    u = s.copy()
    u.add(x)
    s.clear()
    return u


def set_display(a: int, x: float, s: str):
    return {a}, {x, a, s, None, (a, x)}, {1, 2, 3, 4}, {*(1, 2), a}


def set_const(a: int, s: str) -> int:
    k = 0
    if a in {1, 2, 3, "a"}:
        k = 1
    if s in {"a", "b", "ab"}:
        k += 2
    return k


def unique(xs: list[int]):
    seen = set_of(xs)
    out = []
    for x in xs:
        if x in seen:
            seen.remove(x)
            out.append(x)
    return out


def set_of(xs: list[int]):
    s = {0}
    s.clear()
    for x in xs:
        s.add(x)
    return s
