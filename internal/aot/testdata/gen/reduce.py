"""The builtins over the items of an iterable (sum, min, max, any, all,
sorted), and divmod, round, pow, and isinstance with a builtin type. The items
are of other types than the annotations say, too: compiled code stops where the
builtin would run Python code or raise."""


def sum_i(xs: list[int]) -> int:
    return sum(xs)


def sum_f(xs: list[float]) -> float:
    return sum(xs)


def sum_from(xs: list[float], x: float) -> float:
    return sum(xs, x) + sum(xs, start=0.5)


def sum_from_int(t: tuple[int, ...], n: int) -> int:
    return sum(t, n)


def sum_keys(d: dict[int, int]) -> int:
    return sum(d)


def sum_values(d: dict[int, int]) -> int:
    return sum(d.values()) + sum(d.keys(), 3)


def sum_range(a: int, b: int, c: int) -> int:
    return sum(range(a % 50 - 20, b % 50, c % 7 - 3), a) + sum(range(b % 100)) + sum(range(3, 9), start=1)


def of_items(d: dict[int, int]):
    pairs = sorted(d.items(), reverse=True)
    if not d:
        return pairs, any(d.items()), all(d.items())
    return pairs, max(d.items()), min(d.items())[1], any(d.values()), all(d.keys())


def of_values(d: dict[int, int], k: int):
    n = max(d.values(), default=0)
    d[k] = n
    return sorted(d.values()), min(d.values()), max(d.keys()), n, sum(d.values())


def sum_any(xs: list[object]):
    return sum(xs)


def min_i(xs: list[int]) -> int:
    return min(xs)


def max_i(xs: list[int]) -> int:
    return max(xs) - 1


def min_f(xs: list[float]) -> float:
    return min(xs)


def max_f(xs: list[float]) -> float:
    return max(xs) + 0.0


def min_s(xs: list[str]) -> str:
    return min(xs)


def max_t(t: tuple[float, ...]) -> float:
    return max(t)


def max_char(s: str) -> str:
    return max(s)


def min_pairs(xs: list[int], ys: list[int]):
    pairs = [(0, 0)]
    for x in xs:
        pairs.append((x, len(ys)))
        pairs.append((len(xs), x))
    return min(pairs), max(pairs), sorted(pairs)


def min_or(xs: list[int], n: int) -> int:
    return min(xs, default=n)


def max_or_none(xs: list[float]):
    return max(xs, default=None)


def min_3(a: int, b: int, c: int) -> int:
    return min(a, b, c)


def max_3(x: float, y: float, z: float) -> float:
    return max(x, y, z)


def edit_cost(a: int, b: int, same: bool) -> int:
    return min(a % 100 + (not same), b % 100 + 1, a % 7 + 1, 50)


def range_of(xs: list[int]) -> int:
    return max(xs) - min(xs)


def min_key(d: dict[int, int]) -> int:
    return min(d)


def any_i(xs: list[int]) -> bool:
    return any(xs)


def all_f(xs: list[float]) -> bool:
    return all(xs)


def any_s(xs: list[str]) -> bool:
    return any(xs) and not all(xs)


def all_any(xs: list[object]) -> bool:
    return all(xs)


def any_all(t: tuple[int, ...]) -> int:
    n = 0
    if any(t):
        n += 1
    if all(t):
        n += 2
    return n


def sorted_i(xs: list[int]) -> list[int]:
    return sorted(xs)


def sorted_down(xs: list[int], down: bool) -> list[int]:
    return sorted(xs, reverse=down)


def sorted_f(xs: list[float]) -> float:
    ys = sorted(xs)
    ys.append(1.5)
    return ys[0] * 2.0 + ys[-1]


def sorted_s(xs: list[str]) -> list[str]:
    return sorted(xs, reverse=True)


def sorted_t(t: tuple[int, ...]):
    ys = sorted(t)
    return ys, ys == sorted(ys), t


def sorted_keys(d: dict[int, int]) -> list[int]:
    return sorted(d)


def median(xs: list[float]) -> float:
    ys = sorted(xs)
    n = len(ys)
    if n % 2:
        return ys[n // 2]
    return (ys[n // 2 - 1] + ys[n // 2]) / 2


def divmod_i(a: int, b: int):
    return divmod(a, b)


def divmod_f(x: float, y: float):
    q, r = divmod(x, y)
    return r, q


def divmod_mixed(a: int, x: float) -> float:
    q, r = divmod(a, x)
    return q + r


def digits(n: int, base: int) -> list[int]:
    out = [0]
    k = 0
    while n > 0 and k < 70:
        n, r = divmod(n, base)
        out.append(r)
        k += 1
    return out


def round_f(x: float) -> int:
    return round(x)


def round_half(n: int) -> int:
    return round(n / 2) + round(-n / 2)


def round_digits(x: float, n: int) -> float:
    return round(x, n)


def round_2(x: float) -> float:
    return round(x, 2) + round(x * 0.1, 1)


def round_i(n: int, b: bool) -> int:
    return round(n) + round(b)


def pow_i(a: int, b: int) -> int:
    return pow(a, b)


def pow_f(x: float, y: float) -> float:
    return pow(x, y)


def pow_mixed(n: int, x: float) -> float:
    return pow(x, n) + pow(n, 2.0)


def pow_mod(a: int, b: int, m: int) -> int:
    return pow(a, b, m)


def is_int(x: object) -> bool:
    return isinstance(x, int)


def is_float(x: object) -> bool:
    return isinstance(x, float)


def is_str_or_bool(x: object) -> int:
    n = 0
    if isinstance(x, str):
        n += 1
    if isinstance(x, bool):
        n += 2
    return n


def is_known(a: int, x: float, b: bool):
    return isinstance(a, int), isinstance(a, float), isinstance(x, float), isinstance(b, int), isinstance(b, bool), isinstance(x, str)


def is_item(xs: list[object], s: str) -> int:
    n = 0
    for x in xs:
        if isinstance(x, int):
            n += 1
        if not isinstance(x, str):
            n += 10
    return n + isinstance(s, str)
