# Locals, temporaries and results that have different types on different paths.
def none_or_int(xs: list[int], k: int):
    last = None
    for x in xs:
        if x > k:
            last = x
    return last


def none_again(xs: list[int], k: int):
    best = None
    n = 0
    for x in xs:
        if best is None:
            best = x
        elif x > k:
            best = None
        n += 1 if best is None else 2
    return best, n


def int_or_float(n: int, x: float):
    y = n
    if n > 0:
        y = x * 2.0
    return y


def last_of(xs: list[float]):
    last = 0
    for x in xs:
        last = x
    return last


def halved(n: int):
    if n > 3:
        n = n / 2
    return n


def lost(x: float, n: int):
    for i in range(n & 7):
        if i == 3:
            x = None
    return x, n


def exchanged(n: int, x: float, k: int):
    a = n
    b = x
    for i in range(k & 7):
        a, b = b, a
    return a, b


def and_(a: int, b: float):
    return a and b


def or_(a: int, b: bool):
    return a or b


def or_none(a: str, b: int):
    return a or None, b or None


def conditional(c: bool, a: int, x: float):
    return (a if c else x), (None if c else x), (x if c else None) is None


def beside(c: bool, a: int, b: int):
    # A temporary of two types is alive where the code may stop.
    return (a if c else None), b * b + a


def results(n: int):
    if n > 2:
        return 1
    if n > 1:
        return 1.5
    if n > 0:
        return True
    if n < -3:
        return None
    return n, n


def no_result(n: int):
    if n > 0:
        return n * 2


def maybe_unbound(n: int, x: float):
    if n > 0:
        y = n
    elif n < -2:
        y = x
    return y


def twice_or_none(n: int):
    return n * 2 if n & 1 else None


def after_a_call(n: int):
    x = 0.5
    if n & 1:
        x = twice_or_none(n)
    y = twice_or_none(n >> 1)
    return x, y


def nested(xs: list[int], ys: list[float]):
    out = None
    for x in xs:
        for y in ys:
            if y > x:
                out = y
                break
        else:
            out = x
    return out


def handled(n: int):
    x = None
    try:
        x = 10 // n
        x = (n + 1) * 1.5
        x = str(10 // (n - 1))
    except ZeroDivisionError:
        return x, n
    return x, None


def names(n: int):
    # The names of the variables: x and x_v are both locals.
    x = n
    x_v = 1.5
    if n > 1:
        x = x_v
        x_v = n
    return x, x_v


def kinds(n: int, x: float, s: str):
    v = n
    for i in range(n & 7):
        if i == 1:
            v = x
        elif i == 2:
            v = s
        elif i == 3:
            v = [n, i]
        elif i == 4:
            v = i > n
        elif i == 5:
            v = (v, x)
    return v
