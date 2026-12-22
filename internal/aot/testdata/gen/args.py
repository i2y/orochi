# Calls whose arguments are not one for each parameter by position: defaults,
# keywords, keyword-only parameters, *args and **kwargs. TestArguments calls
# the functions in every way, and the callers call them in compiled code.

EPS = 0.25


def plain(a: int, b: int = 2, c: int = 3):
    return a * 100 + b * 10 + c


def posonly(a: int, b: int = 2, /, c: int = 3):
    return a * 100 + b * 10 + c


def kwonly(a: int, *, b: int = 2, c: int):
    return a * 100 + b * 10 + c


def kinds_a(a: float = 1.5, b: bool = True, c: str = "c", d=None, e: float = EPS):
    return a


def kinds_b(a: float = 1.5, b: bool = True, c: str = "c", d=None, e: float = EPS):
    return b


def kinds_c(a: float = 1.5, b: bool = True, c: str = "c", d=None, e: float = EPS):
    return c


def kinds_d(a: float = 1.5, b: bool = True, c: str = "c", d=None, e: float = EPS):
    return d


def kinds_e(a: float = 1.5, b: bool = True, c: str = "c", d=None, e: float = EPS):
    return e


def rest(a: int, b=1, *args):
    return args


def rest_b(a: int, b=1, *args):
    return b


def count(*args) -> int:
    return len(args)


def kwrest(a: int = 1, **kw):
    return kw


def every_a(a, b=None, /, c: int = 1, *args, d: float = 0.5, e=EPS, **kw):
    return a


def every_b(a, b=None, /, c: int = 1, *args, d: float = 0.5, e=EPS, **kw):
    return b


def every_c(a, b=None, /, c: int = 1, *args, d: float = 0.5, e=EPS, **kw):
    return c


def every_d(a, b=None, /, c: int = 1, *args, d: float = 0.5, e=EPS, **kw):
    return d


def every_e(a, b=None, /, c: int = 1, *args, d: float = 0.5, e=EPS, **kw):
    return e


def every_args(a, b=None, /, c: int = 1, *args, d: float = 0.5, e=EPS, **kw):
    return args


def every_kw(a, b=None, /, c: int = 1, *args, d: float = 0.5, e=EPS, **kw):
    return kw


def same_name(a, /, b: int = 2, **kw):
    return kw


class Private:
    def meth(self, __x: int, __y: int = 5):
        return __x - __y

    @staticmethod
    def stat(__x: int, *, __y: int = 6):
        return __x - __y


# The callers.

def plain_1(x: int):
    return plain(x)


def plain_2(x: int):
    return plain(x, x + 1)


def plain_c(x: int):
    return plain(x, c=x + 1)


def plain_cba(x: int):
    return plain(c=x, b=x + 1, a=x + 2)


def plain_ba(x: int):
    return plain(b=x, a=x + 2)


def posonly_1(x: int):
    return posonly(x) + posonly(x, 7) + posonly(x, c=9) + posonly(x, 1, c=x)


def kwonly_c(x: int):
    return kwonly(x, c=1) + kwonly(c=x, a=3) + kwonly(x, c=5, b=x)


def kinds_1(x: float):
    return kinds_a(), kinds_a(x), kinds_a(b=False, a=x), kinds_e(d=x), kinds_e(e=x, b=False), kinds_e(x, True, d=x, e=x)


def kinds_2(x: float):
    return kinds_b(), kinds_b(x), kinds_b(b=False, a=x)


def kinds_3(x: float):
    return kinds_c(x, d=x)


def kinds_4(x: float):
    return kinds_d(d=x)


def rest_0(x: int, y):
    return rest(x)


def rest_1(x: int, y):
    return rest(x, y)


def rest_2(x: int, y):
    return rest(x, y, x)


def rest_4(x: int, y):
    return rest(x, y, 1.5, None, y)


def rest_names(x: int, y):
    return rest_b(b=y, a=x)


def rest_default(x: int, y):
    return rest_b(x)


def count_all(x: int, y) -> int:
    return count() + count(x) * 10 + count(x, y) * 100 + count(y, y, x) * 1000


def kwrest_0(x: int, y):
    return kwrest()


def kwrest_1(x: int, y):
    return kwrest(x)


def kwrest_y(x: int, y):
    return kwrest(x, y=y)


def kwrest_bac(x: int, y):
    return kwrest(b=x, a=x, c=y)


def kwrest_ex(x: int, y):
    return kwrest(**{})


def every_1(x: int, y: float, z):
    return every_a(z, a=1, b=2, e=z, f=x, d=y)


def every_2(x: int, y: float, z):
    return every_b(x, y)


def every_3(x: int, y: float, z):
    return every_b(x)


def every_4(x: int, y: float, z):
    return every_c(z, c=x, g=y) + every_c(x, y, x) + every_c(z)


def every_5(x: int, y: float, z):
    return every_d(x, y, x, z, x, d=y) + every_d(x)


def every_6(x: int, y: float, z):
    return every_e(x)


def every_7(x: int, y: float, z):
    return every_args(x, y, x, z, x, d=y)


def every_8(x: int, y: float, z):
    return every_args(x, y, x)


def every_9(x: int, y: float, z):
    return every_kw(z, a=1, b=2, e=z, f=x, d=y)


def same_name_1(x: int, z):
    return same_name(z, a=x)


def same_name_2(x: int, z):
    return same_name(x, b=x, a=z)


def same_name_3(x: int, z):
    return same_name(z, x, c=z)


def missing(x: int):
    return plain(b=x)


def too_many(x: int):
    return plain(x, x, x, x)


def twice(x: int):
    return plain(x, a=x)


def unknown(x: int):
    return plain(x, z=x)


def by_position(x: int):
    return posonly(a=x)


def recurse(n: int, acc: int = 0, *, step: int = 1) -> int:
    if n <= 0:
        return acc
    return recurse(n - step, acc + n, step=step)


def raises(n: int, *, at: int = 3) -> int:
    if n == at:
        return n // 0
    return raises(n + 1, at=at) + 1


def look(a: int, b: int = 2, *args, c: int = 3, **kw):
    return peek(), a + b + c


def peek():
    import sys
    f = sys._getframe(1)
    return f.f_code.co_name, sorted(f.f_locals.items()), f.f_lineno


def look_all(x: int):
    return look(x), look(x, 1, 2, c=5, d=6)


def square(n: int, *, minus: int = 0) -> int:
    return n * n - minus


def live(x: int) -> int:
    # The result of the call may be past int64, with x * 2 in a temporary.
    return x * 2 + square(minus=x, n=x) + square(x)
