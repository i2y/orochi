# Iteration over dicts, sets and views, enumerate, zip and reversed, and the
# builtin types that take an iterable.

def keys(d: dict[int, int]):
    t = 0
    for k in d:
        t += k
    return t

def keys_method(d: dict[str, int]):
    r = []
    for k in d.keys():
        r.append(k)
    return r

def values(d: dict[int, int]):
    t = 0
    for v in d.values():
        t += v
    return t

def items(d: dict[int, int]):
    t = 0
    for k, v in d.items():
        t += k * 3 + v
    return t

def items_tuple(d: dict[str, int]):
    r = []
    for kv in d.items():
        r.append(kv)
    return r

def items_lists(d: dict[int, list[int]]):
    t = 0
    for k, xs in d.items():
        for x in xs:
            t += k * x
    return t

def grows(d: dict[int, int]):
    n = 0
    for k in d:
        n += 1
        if k == 2:
            d[100 + n] = n
    return n

def shrinks(d: dict[int, int]):
    n = 0
    for k, v in d.items():
        n += v
        if n > 10:
            d.pop(k, None)
    return n

def changes_values(d: dict[int, int]):
    for k in d:
        d[k] = k + 1
    return d

def replaces(d: dict[int, int]):
    # As many keys as before, but others.
    n = 0
    for k in d:
        n += 1
        if n < 20:
            del d[k]
            d[k + 1000] = n
    return n

def set_items(s: set[int]):
    t = 0
    for x in s:
        t += x
    return t

def set_grows(s: set[int]):
    n = 0
    for x in s:
        n += 1
        s.add(x + 50)
    return n

def numbered(xs: list[int]):
    t = 0
    for i, x in enumerate(xs):
        t += i * x
    return t

def numbered_from(xs: list[int], start: int):
    r = []
    for i, x in enumerate(xs, start):
        r.append((i, x))
    return r

def numbered_tuple(t: tuple[int, ...]):
    r = 0
    for i, x in enumerate(t, True):
        r += i * x
    return r

def numbered_str(s: str):
    r = []
    for i, c in enumerate(s):
        r.append((c, i))
    return r

def numbered_pairs(ps: list[tuple[int, int]]):
    r = 0
    for i, (a, b) in enumerate(ps):
        r += i * a - b
    return r

def numbered_items(d: dict[int, int]):
    r = 0
    for i, (k, v) in enumerate(d.items()):
        r += i * k + v
    return r

def numbered_one(xs: list[int]):
    r = []
    for p in enumerate(xs):
        r.append(p)
    return r

def numbered_grows(xs: list[int]):
    for i, x in enumerate(xs):
        if i < 5:
            xs.append(x)
    return xs

def numbered_break(xs: list[int], y: int):
    for i, x in enumerate(xs):
        if x == y:
            break
    else:
        i = -1
    return i

def zipped(xs: list[int], ys: list[int]):
    t = 0
    for x, y in zip(xs, ys):
        t += x * y
    return t

def zipped_three(xs: list[int], ys: list[float], s: str):
    r = []
    for x, y, c in zip(xs, ys, s):
        r.append((c, y, x))
    return r

def zipped_next(xs: list[int]):
    r = []
    for a, b in zip(xs, xs[1:]):
        r.append(b - a)
    return r

def zipped_range(n: int, xs: list[int]):
    r = []
    for i, x in zip(range(n), xs):
        r.append(i + x)
    return r

def zipped_dict(xs: list[int], d: dict[int, int]):
    r = []
    for x, k in zip(xs, d):
        r.append(x - k)
    return r

def zipped_none():
    n = 0
    for x in zip():
        n += 1
    return n

def backwards(xs: list[int]):
    r = []
    for x in reversed(xs):
        r.append(x)
    return r

def backwards_range(a: int, b: int, c: int):
    r = []
    if c != 0:
        for i in reversed(range(a, b, c)):
            r.append(i)
    return r

def backwards_grows(xs: list[int]):
    n = 0
    for x in reversed(xs):
        n += 1
        if n < 3:
            xs.insert(0, x)
    return n

def numbered_backwards(xs: list[int]):
    r = []
    for i, x in enumerate(reversed(xs)):
        r.append(i * x)
    return r

# The builtin types.

def width_list_range(n: int):
    return list(range(n))

def width_list_step(a: int, b: int):
    return list(range(a, b, 3))

def list_list(xs: list[int]):
    ys = list(xs)
    ys.append(1)
    return xs, ys

def list_tuple(t: tuple[int, ...]):
    return list(t)

def list_dict(d: dict[int, int]):
    return list(d)

def list_set(s: set[int]):
    return list(s)

def list_items(d: dict[str, int]):
    return list(d.items())

def list_values(d: dict[int, list[int]]):
    return list(d.values())

def list_str(s: str):
    return list(s)

def list_zip(xs: list[int], ys: list[float]):
    return list(zip(xs, ys))

def list_enumerate(xs: list[int]):
    return list(enumerate(xs, 2))

def list_reversed(xs: list[int]):
    return list(reversed(xs))

def list_none():
    r = list()
    r.append(1.5)
    return r

def tuple_list(xs: list[int]):
    return tuple(xs)

def tuple_tuple(t: tuple[int, ...]):
    return tuple(t), len(tuple(t))

def width_tuple_range(n: int):
    return tuple(range(n))

def tuple_items(xs: list[int]):
    t = tuple(xs)
    n = 0
    for x in t:
        n += x
    return n

def tuple_none():
    return tuple()

def set_list(xs: list[int]):
    return set(xs)

def set_str(s: str):
    return set(s)

def width_set_range(n: int):
    return set(range(0, n, 2))

def set_dict(d: dict[int, int]):
    return set(d)

def set_none(xs: list[int]):
    seen = set()
    r = []
    for x in xs:
        if x not in seen:
            seen.add(x)
            r.append(x)
    return r

def dict_none(xs: list[int]):
    d = dict()
    for x in xs:
        d[x] = d.get(x, 0) + 1
    return d

def dict_dict(d: dict[int, int]):
    e = dict(d)
    e[5] = 6
    return d, e

def dict_zip(ks: list[str], xs: list[int]):
    return dict(zip(ks, xs))

def dict_enumerate(xs: list[int]):
    return dict(enumerate(xs))

def dict_pairs(ps: list[tuple[int, int]]):
    return dict(ps)

def dict_items(d: dict[int, int]):
    return dict(d.items())

# In comprehensions.

def comp_items(d: dict[int, int]):
    return [k * v for k, v in d.items() if v > 3]

def comp_swap(d: dict[str, int]):
    return {v: k for k, v in d.items()}

def comp_enumerate(xs: list[int]):
    return {x: i for i, x in enumerate(xs)}

def comp_zip(xs: list[float], ys: list[float]):
    return [a * b for a, b in zip(xs, ys)]

def comp_columns(m: list[list[int]]):
    return [[row[i] for row in m] for i, x in enumerate(m[0])]

def comp_set(s: set[int]):
    return {x + 1 for x in s}

# The types of the items come from what the code stores, after the loops were
# seen for the first time.

def learned_items(xs: list[int]):
    d = {}
    for x in xs:
        d[x] = d.get(x, 0) + 1
    t = 0
    for k, n in d.items():
        t += k * n
    return t, [(n, k) for k, n in d.items()]

def learned_later(n: int):
    d = {}
    t = 0
    for i in range(3):
        for k, v in d.items():
            t += k + v
        for j, k in enumerate(d):
            t += j * k
        for k, v in zip(d, d.values()):
            t -= v
        d[n + i] = i
    return t

def learned_sets(xs: list[int]):
    after = {}
    last = 0
    for x in xs:
        after.setdefault(last, set()).add(x)
        last = x
    most = 0
    for s in after.values():
        if len(s) > most:
            most = len(s)
    return most

def then_bool(d: dict[int, int], xs: list[int]):
    # The bools are where the pairs were.
    t = 0
    for k, v in d.items():
        t += k * v
    a = (t, t > 3)
    for i, x in enumerate(xs):
        t -= i * x
    for x, y in zip(xs, xs):
        t += x - y
    return a, (t, t > 3, t > 4, t > 5)

def numbered_big(xs: list[int]):
    r = []
    for i, x in enumerate(xs, 9223372036854775805):
        r.append(i)
    for i, x in enumerate(xs, 4611686018427387904):
        r.append(i)
    return r

def numbered_both(xs: list[int], t: tuple[int, ...]):
    r = 0
    for i, x in enumerate(xs):
        for j, y in enumerate(t, i):
            r += i * y - j * x
            if y > 50:
                break
    return r

def zipped_grows(xs: list[int], t: tuple[int, ...]):
    n = 0
    for x, y in zip(xs, t):
        xs.append(y)
        n += 1
    return n, xs

def zipped_one(xs: list[int], ys: list[float]):
    r = []
    for p in zip(xs, ys):
        r.append(p)
    return r

# Objects of which nothing is known.

def any_items(xs):
    r = []
    for x in xs:
        r.append(x)
    return r

def any_count(xs):
    n = 0
    for x in xs:
        n += 1
    return n

def any_two(xs, n: int):
    r = []
    for x in xs:
        for i in range(n):
            r.append((x, i))
    return r

def any_comp(xs):
    return [(x, 1) for x in xs]
