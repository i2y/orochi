"""Calls with defaults, keywords, *args and **kwargs, three deep. Each function
stops before the call that it makes where its number a (c in the outer ones) is
2, after it where it is 1, and not where it is 0. The interpreter, which goes on
there, makes the call then, while the call of the function itself still runs.
Those with _l have a loop, for which they need a frame."""


def tick():
    # The tests put a function here that collects.
    return 0


def needs(a: int, b: int, c: int):
    # The tests call it in place of others, with too few arguments.
    return f'needs {a} {b} {c}'


def many(a: int, b: int = 21, c: int = 22, d: int = 23, e: int = 24, *args, f: int = 25, **kw):
    return f'many {a} {b} {c} {d} {e} {len(args)} {f}'


def pos(a: int, b: int = 5):
    tick()
    return f'pos {a} {b}'


def key(a: int, *, c: int = 7):
    tick()
    return f'key {a} {c}'


def rest(a: int = 8, *args):
    tick()
    return f'rest {a} {len(args)}'


def kwrest(a: int = 9, **kw):
    tick()
    return f'kwrest {a}'


def mid_pos(a: int, b: int = 50, *, c: int = 51):
    x = a * 4611686018427387904
    r = pos(a)
    y = (a + 1) * 4611686018427387904
    return f'({r}) {a} {b} {c} {x >> 62} {y >> 62}'


def mid_pos_l(a: int, b: int = 50, *, c: int = 51):
    for _ in range(a & 1):
        pass
    x = a * 4611686018427387904
    r = pos(a)
    y = (a + 1) * 4611686018427387904
    return f'({r}) {a} {b} {c} {x >> 62} {y >> 62}'


def mid_key(a: int, b: int = 50, *, c: int = 51):
    x = a * 4611686018427387904
    r = key(a)
    y = (a + 1) * 4611686018427387904
    return f'({r}) {a} {b} {c} {x >> 62} {y >> 62}'


def mid_key_l(a: int, b: int = 50, *, c: int = 51):
    for _ in range(a & 1):
        pass
    x = a * 4611686018427387904
    r = key(a)
    y = (a + 1) * 4611686018427387904
    return f'({r}) {a} {b} {c} {x >> 62} {y >> 62}'


def mid_rest(a: int, b: int = 50, *, c: int = 51):
    x = a * 4611686018427387904
    r = rest()
    y = (a + 1) * 4611686018427387904
    return f'({r}) {a} {b} {c} {x >> 62} {y >> 62}'


def mid_rest_l(a: int, b: int = 50, *, c: int = 51):
    for _ in range(a & 1):
        pass
    x = a * 4611686018427387904
    r = rest()
    y = (a + 1) * 4611686018427387904
    return f'({r}) {a} {b} {c} {x >> 62} {y >> 62}'


def mid_kwrest(a: int, b: int = 50, *, c: int = 51):
    x = a * 4611686018427387904
    r = kwrest()
    y = (a + 1) * 4611686018427387904
    return f'({r}) {a} {b} {c} {x >> 62} {y >> 62}'


def mid_kwrest_l(a: int, b: int = 50, *, c: int = 51):
    for _ in range(a & 1):
        pass
    x = a * 4611686018427387904
    r = kwrest()
    y = (a + 1) * 4611686018427387904
    return f'({r}) {a} {b} {c} {x >> 62} {y >> 62}'


def out_pos(a: int, b: int = 500, *args, c: int = 0, d: int = 501, **kw):
    x = c * 4611686018427387904
    r = mid_pos(a)
    y = (c + 1) * 4611686018427387904
    return f'[{r}] {a} {b} {len(args)} {c} {d} {x >> 62} {y >> 62}'


def out_pos_l(a: int, b: int = 500, *args, c: int = 0, d: int = 501, **kw):
    for _ in range(a & 1):
        pass
    x = c * 4611686018427387904
    r = mid_pos(a)
    y = (c + 1) * 4611686018427387904
    return f'[{r}] {a} {b} {len(args)} {c} {d} {x >> 62} {y >> 62}'


def out_pos_ll(a: int, b: int = 500, *args, c: int = 0, d: int = 501, **kw):
    for _ in range(a & 1):
        pass
    x = c * 4611686018427387904
    r = mid_pos_l(a)
    y = (c + 1) * 4611686018427387904
    return f'[{r}] {a} {b} {len(args)} {c} {d} {x >> 62} {y >> 62}'


def out_key(a: int, b: int = 500, *args, c: int = 0, d: int = 501, **kw):
    x = c * 4611686018427387904
    r = mid_key(a)
    y = (c + 1) * 4611686018427387904
    return f'[{r}] {a} {b} {len(args)} {c} {d} {x >> 62} {y >> 62}'


def out_key_l(a: int, b: int = 500, *args, c: int = 0, d: int = 501, **kw):
    for _ in range(a & 1):
        pass
    x = c * 4611686018427387904
    r = mid_key(a)
    y = (c + 1) * 4611686018427387904
    return f'[{r}] {a} {b} {len(args)} {c} {d} {x >> 62} {y >> 62}'


def out_key_ll(a: int, b: int = 500, *args, c: int = 0, d: int = 501, **kw):
    for _ in range(a & 1):
        pass
    x = c * 4611686018427387904
    r = mid_key_l(a)
    y = (c + 1) * 4611686018427387904
    return f'[{r}] {a} {b} {len(args)} {c} {d} {x >> 62} {y >> 62}'


def out_rest(a: int, b: int = 500, *args, c: int = 0, d: int = 501, **kw):
    x = c * 4611686018427387904
    r = mid_rest(a)
    y = (c + 1) * 4611686018427387904
    return f'[{r}] {a} {b} {len(args)} {c} {d} {x >> 62} {y >> 62}'


def out_rest_l(a: int, b: int = 500, *args, c: int = 0, d: int = 501, **kw):
    for _ in range(a & 1):
        pass
    x = c * 4611686018427387904
    r = mid_rest(a)
    y = (c + 1) * 4611686018427387904
    return f'[{r}] {a} {b} {len(args)} {c} {d} {x >> 62} {y >> 62}'


def out_rest_ll(a: int, b: int = 500, *args, c: int = 0, d: int = 501, **kw):
    for _ in range(a & 1):
        pass
    x = c * 4611686018427387904
    r = mid_rest_l(a)
    y = (c + 1) * 4611686018427387904
    return f'[{r}] {a} {b} {len(args)} {c} {d} {x >> 62} {y >> 62}'


def out_kwrest(a: int, b: int = 500, *args, c: int = 0, d: int = 501, **kw):
    x = c * 4611686018427387904
    r = mid_kwrest(a)
    y = (c + 1) * 4611686018427387904
    return f'[{r}] {a} {b} {len(args)} {c} {d} {x >> 62} {y >> 62}'


def out_kwrest_l(a: int, b: int = 500, *args, c: int = 0, d: int = 501, **kw):
    for _ in range(a & 1):
        pass
    x = c * 4611686018427387904
    r = mid_kwrest(a)
    y = (c + 1) * 4611686018427387904
    return f'[{r}] {a} {b} {len(args)} {c} {d} {x >> 62} {y >> 62}'


def out_kwrest_ll(a: int, b: int = 500, *args, c: int = 0, d: int = 501, **kw):
    for _ in range(a & 1):
        pass
    x = c * 4611686018427387904
    r = mid_kwrest_l(a)
    y = (c + 1) * 4611686018427387904
    return f'[{r}] {a} {b} {len(args)} {c} {d} {x >> 62} {y >> 62}'
