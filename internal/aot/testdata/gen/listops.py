"""Lists and tuples: the methods, slices, deletions, concatenation and
repetition, comparisons, tests for an item and for emptiness, and displays of
any items. The lists are looked at after each call: what the code did to them
is the interpreter's, up to the room that they keep."""


def append_(xs: list[int], x: int) -> int:
    xs.append(x)
    xs.append(0.5)
    return len(xs)


def extend_l(xs: list[int], ys: list[int]) -> None:
    xs.extend(ys)


def extend_t(xs: list[float], t: tuple[float, ...]) -> None:
    xs.extend(t)


def extend_self(xs: list[int]) -> None:
    xs.extend(xs)


def insert_(xs: list[int], i: int, x: int) -> None:
    xs.insert(i, x)


def pop_(xs: list[int]) -> int:
    return xs.pop()


def pop_f(xs: list[float]) -> float:
    return xs.pop() * 0.5


def pop_at(xs: list[int], i: int) -> int:
    return xs.pop(i)


def pop_all(xs: list[int]) -> int:
    s = 0
    while xs:
        s = s ^ xs.pop()
    return s


def remove_(xs: list[int], x: int) -> None:
    xs.remove(x)


def clear_(xs: list[int]) -> int:
    xs.clear()
    return len(xs)


def reverse_(xs: list[float]) -> None:
    xs.reverse()


def copy_(xs: list[int]) -> list[int]:
    ys = xs.copy()
    ys.append(1)
    return ys


def sort_i(xs: list[int]) -> None:
    xs.sort()


def sort_f(xs: list[float]) -> None:
    xs.sort()


def sort_b(xs: list[bool]) -> None:
    xs.sort()


def sort_s(xs: list[str]) -> None:
    xs.sort()


def index_(xs: list[int], x: int) -> int:
    return xs.index(x)


def index_f(xs: list[float], x: float) -> int:
    return xs.index(x)


def index_t(t: tuple[int, ...], x: int) -> int:
    return t.index(x)


def count_(xs: list[int], x: int) -> int:
    return xs.count(x)


def count_t(t: tuple[float, ...], x: float) -> int:
    return t.count(x)


def del_at(xs: list[int], i: int) -> None:
    del xs[i]


def del_slices(xs: list[int]) -> int:
    del xs[1:3]
    del xs[-1:]
    return len(xs)


def del_all(xs: list[float]) -> None:
    del xs[:]


def slice_ij(xs: list[int], i: int, j: int) -> list[int]:
    return xs[i:j]


def slice_from(xs: list[float], i: int) -> list[float]:
    return xs[i:]


def slice_to(t: tuple[int, ...], i: int) -> tuple[int, ...]:
    return t[:i]


def slice_whole(t: tuple[int, ...]) -> bool:
    return t[:] == t


def slice_consts(xs: list[int]):
    return xs[1:], xs[:2], xs[-3:-1], xs[::2], xs[::-1], xs[3:0:-2], xs[:]


def slice_consts_t(t: tuple[float, ...]):
    return t[1:], t[:2], t[-3:-1], t[::2], t[::-1], t[3:0:-2], t[:]


def slice_step(xs: list[int], i: int, j: int) -> list[int]:
    return xs[i::j]


def slice_step_t(t: tuple[int, ...], i: int, j: int) -> tuple[int, ...]:
    return t[:i:j]


def slice_bool(xs: list[int], b: bool, i: int):
    return xs[b:], xs[:b:i], xs[None:None:None]


def slice_store(xs: list[int], i: int, j: int, ys: list[int]) -> None:
    xs[i:j] = ys


def slice_store_t(xs: list[int], t: tuple[int, ...]) -> None:
    xs[1:2] = t
    xs[len(xs):] = t


def slice_store_self(xs: list[int], i: int) -> None:
    xs[i:] = xs


def slice_store_whole(xs: list[int], ys: list[int]) -> None:
    xs[:] = ys


def concat(xs: list[int], ys: list[int]) -> list[int]:
    return xs + ys


def concat_t(t: tuple[int, ...], u: tuple[int, ...]) -> tuple[int, ...]:
    return t + u


def concat_mixed(xs: list[int], ys: list[float]):
    return xs + ys


def repeat(xs: list[int], n: int) -> list[int]:
    return xs * n


def repeat_left(t: tuple[float, ...], n: int) -> tuple[float, ...]:
    return n * t


def repeat_bool(xs: list[int], b: bool) -> list[int]:
    return xs * b


def zeros(n: int) -> list[int]:
    return [0] * n


def iadd(xs: list[int], ys: list[int]) -> bool:
    zs = xs
    xs += ys
    return zs is None or len(zs) == len(xs)


def iadd_t(xs: list[int], t: tuple[int, ...]) -> list[int]:
    xs += t
    return xs


def iadd_tt(t: tuple[int, ...], u: tuple[int, ...]) -> tuple[int, ...]:
    t += u
    return t


def imul(xs: list[int], n: int) -> list[int]:
    ys = xs
    xs *= n
    return ys


def eq_l(xs: list[int], ys: list[int]) -> bool:
    return xs == ys


def ne_l(xs: list[float], ys: list[float]) -> bool:
    return xs != ys


def eq_t(t: tuple[int, ...], u: tuple[int, ...]) -> bool:
    return t == u


def eq_lt(xs: list[int], t: tuple[int, ...]) -> bool:
    return xs == t


def eq_li(xs: list[int], n: int) -> bool:
    return xs == n or None != xs


def order_l(xs: list[int], ys: list[int]):
    return xs < ys, xs <= ys, xs > ys, xs >= ys


def order_t(t: tuple[float, ...], u: tuple[float, ...]):
    return t < u, t <= u, t > u, t >= u


def in_l(xs: list[int], x: int) -> bool:
    return x in xs


def not_in_f(xs: list[float], x: float) -> bool:
    return x not in xs


def in_t(t: tuple[int, ...], x: float) -> bool:
    return x in t


def none_in(xs: list[bool]) -> bool:
    return None in xs


def in_const(x: int) -> bool:
    return x in (1, 2, -7) or x not in (0, 3, 63)


def in_const_f(x: float) -> bool:
    return x in (1.0, 2.5, 0.0)


def truths(xs: list[int], t: tuple[int, ...]) -> int:
    k = 0
    if xs:
        k += 1
    if not t:
        k += 2
    if bool(xs):
        k += 4
    if bool(t) and not xs:
        k += 8
    return k


def display(a: int, x: float, xs: list[int]):
    return [a, x, None, xs, [a], (x, a)], (xs, [x]), [xs]


def display_star(xs: list[int], t: tuple[int, ...], a: int):
    return [*xs, a, *t], [1, 2, 3, 4, 5], [a, 1, 2, 3]


def constants(i: int):
    t = (1, 2.5, None, "a", (3, 4))
    return t, t[i], (10, 20, 30, 40, 50)[i], ()


def none_items(n: int) -> int:
    xs = [None] * n
    k = 0
    for x in xs:
        if x is None:
            k += 1
    return k


def rotate(xs: list[int], n: int) -> list[int]:
    for i in range(n):
        xs.append(xs.pop(0))
    return xs


def last_by_bool(xs: list[int], b: bool) -> int:
    xs[b] = 5
    return xs[b] + xs[-1]


def sized(xs: list[str], t: tuple[int, int], i: int):
    a, b = t
    return xs[i], a + b, len(xs), xs[0]

def slice_steps(xs: list[int], i: int, k: int):
    if k != 0:
        ys = xs[i::k]
        xs[i::k] = ys[::-1]
    return xs

def slice_steps_any(xs: list[int], i: int, k: int):
    xs[i::k] = [0, 1]
    return xs

def slice_steps_const(xs: list[int]):
    xs[::-1] = xs
    xs[::2] = xs[1::2]
    return xs

def slice_flip(xs: list[int], k: int):
    xs[: k + 1] = xs[k::-1]
    return xs
