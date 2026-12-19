"""Lists and tuples of int, float and bool: subscripts and item stores, len,
iteration, unpacking, displays, and lists and tuples passed to compiled
functions and returned by them. The items are checked where they are read:
a list[int] may hold anything."""


def get_i(xs: list[int], i: int) -> int:
    return xs[i]


def get_f(xs: list[float], i: int) -> float:
    return xs[i]


def get_b(xs: list[bool], i: int) -> bool:
    return xs[i]


def get_t(t: tuple[int, ...], i: int) -> int:
    return t[i]


def get_tf(t: tuple[float, float], i: int) -> float:
    return t[i]


def ends(xs: list[int]) -> int:
    return xs[0] - xs[-1]


def set_i(xs: list[int], i: int, v: int) -> None:
    xs[i] = v


def set_f(xs: list[float], i: int, x: float) -> None:
    xs[i] = x


def set_int_in_floats(xs: list[float], i: int, v: int) -> None:
    xs[i] = v


def set_b(xs: list[bool], i: int, b: bool) -> int:
    xs[i] = b
    xs[-1] = None
    return len(xs)


def swap_items(xs: list[float], i: int, j: int) -> None:
    xs[i], xs[j] = xs[j], xs[i]


def len_l(xs: list[int]) -> int:
    return len(xs)


def len_t(t: tuple[float, ...]) -> int:
    return len(t)


def sum_l(xs: list[int]) -> int:
    s = 0
    for x in xs:
        s += x
    return s


def sum_f(xs: list[float]) -> float:
    s = 0.0
    for x in xs:
        s += x
    return s


def count_true(xs: list[bool]) -> int:
    n = 0
    for b in xs:
        if b:
            n += 1
    return n


def sum_t(t: tuple[int, ...]) -> int:
    s = 0
    for x in t:
        s += x
    return s


def any_t(t: tuple[bool, ...]) -> bool:
    for b in t:
        if b:
            return True
    return False


def dot(xs: list[float], ys: list[float]) -> float:
    s = 0.0
    for i in range(len(xs)):
        s += xs[i] * ys[i]
    return s


def scale(xs: list[float], k: float) -> float:
    for i in range(len(xs)):
        xs[i] = xs[i] * k
    return xs[0]


def nested_loops(xs: list[int], ys: tuple[int, ...]) -> int:
    s = 0
    for x in xs:
        for y in ys:
            s += x * y
    return s


def unpack2(xs: list[int]) -> int:
    a, b = xs
    return a * 10 + b


def unpack_t(t: tuple[float, ...]) -> float:
    x, y, z = t
    return x + y * z


def unpack_b(t: tuple[bool, ...]) -> bool:
    p, q = t
    return p and not q


def pair(a: int, b: int):
    return (a, b)


def triple(x: float, y: float):
    return [x, y, x * y]


def flags(a: bool, b: bool):
    return [a, b, a and b]


def build_sum(a: int, b: int, c: int) -> int:
    xs = [a, b, c]
    return sum_l(xs) + len(xs)


def tuple_arg(a: int, b: int) -> int:
    return sum_t((a, b, a + b))


def norm2(t: tuple[float, float]) -> float:
    x, y = t
    return x * x + y * y


def pass_list(xs: list[float]) -> float:
    return sum_f(xs) + scale(xs, 2.0)


def rotate(t: tuple[int, int, int]):
    a, b, c = t
    return (b, c, a)


def rotate_twice(t: tuple[int, ...]) -> int:
    u = rotate(t)
    v = rotate(u)
    return v[0] * 100 + u[0] * 10 + t[0]


def maybe_list(n: int):
    if n > 0:
        xs = [n, n + 1]
    return xs[0]


def is_none(xs: list[int]) -> bool:
    return xs is None


def mutate(xs: list[int], i: int) -> int:
    return i


def hook(xs: list[int], i: int) -> int:
    return mutate(xs, i)


def iter_mutated(xs: list[int]) -> int:
    # hook calls mutate, which a test rebinds to a function that appends to
    # the list or shrinks it while the loop runs.
    s = 0
    k = 0
    for x in xs:
        s = s * 3 + x + hook(xs, k)
        k += 1
    return s * 1000 + k


def triple_last(x: float, y: float) -> float:
    ys = triple(x, y)
    return ys[2] + len(ys)
