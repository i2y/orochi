# Keyword arguments, written out and from a dict, of functions with **kwargs:
# which parameter gets which value, what is left for the dict and in which order,
# and what a call that cannot be bound raises.
import itertools
import sys


def result(f, *args):
    try:
        return repr(f(*args))
    except Exception as e:
        return f"{type(e).__name__}: {e}"


def f(a, b=2, *, c=3, **k):
    return a, b, c, k


def g(a, b, /, c="c", **k):
    return a, b, c, k


def h(*r, d="d", **k):
    return r, d, k


def only(**k):
    return k


def cells(a, b=2, **k):
    return (lambda: (a, b, k))()


def gen(a, b=2, **k):
    yield a, b, k


def required(a, *, b, c, **k):
    return a, b, c, k


def no_dict(a, b=2, *, c=3):
    return a, b, c


functions = [f, g, h, only, cells, lambda *a, **k: next(gen(*a, **k)), required, no_dict]
print("-- every order of some names")
names = ["a", "b", "c", "x", "yy"]
for fn in functions:
    for n in range(4):
        for keys in itertools.permutations(names, n):
            d = dict(zip(keys, range(10, 20)))
            text = ", ".join(f"{k}={v}" for k, v in d.items())
            for pos in (), (1,), (1, 2), (1, 2, 3):
                plain = ", ".join(map(str, pos))
                written = result(eval(f"lambda f: f({', '.join(filter(None, [plain, text]))})"), fn)
                starred = result(lambda: fn(*pos, **d))
                print(fn.__name__, pos, keys, written, "" if starred == written else starred)

print("-- the dict")
for n in 0, 1, 4, 5, 6, 10, 11, 15, 16, 17, 21, 22, 40, 200, 300:
    d = {f"key{i}": i for i in range(n)}
    row = []
    for extra in {}, {"b": "b"}, {"c": "c", "b": "b"}:
        for args in {**extra, **d}, {**d, **extra}:
            k = f(1, **args)[3]
            row.append((k == d, list(k) == list(d), k is args, sys.getsizeof(k)))
            k["more"] = 1
            k.pop("key0", None)
            row.append((len(k), sys.getsizeof(k), "more" in args, len(args)))
    written = eval("lambda f: f(1, " + ", ".join(f"{k}={v}" for k, v in {**d, "b": 1}.items()) + ")")(f)[3]
    print(n, len(set(row)), row[0], row[1], row[-1], written == d, sys.getsizeof(written))
d = {"x": 1, "b": 2, "y": 3}
seen = [f(0, **d) for _ in range(3)]
seen[0][3]["z"] = 1
print(seen, d, [f(0, **{"x": 1}, **{"y": 2}), f(0, **{}, b=1, **{"y": 2})])
holes = {"p": 0, "x": 1, "b": 2, "q": 3, "y": 4}
del holes["p"], holes["q"]
print(f(0, **holes), list(f(0, **holes)[3]))

print("-- names that are equal and not the same object")
made = "".join(["long", "_name"])
again = "".join(["long", "_", "name"])
print(made is again)


def named(long_name=1, **k):
    return long_name, k


print(named(**{made: 2}), named(**{again: 3, "x": 1}), result(lambda: named(0, **{made: 2})), named(**{"".join(["\u00e9", "x"]): 2, made: 3}))


class S(str):
    """Tells what it is compared with."""

    def __eq__(self, other):
        log.append((str(self), str(other)))
        return str.__eq__(self, other)

    __hash__ = str.__hash__


class Never(S):
    def __eq__(self, other):
        log.append((str(self), str(other)))
        return False

    __hash__ = str.__hash__


class Fails(S):
    def __eq__(self, other):
        log.append((str(self), str(other)))
        raise ZeroDivisionError(str(other))

    __hash__ = str.__hash__


for fn in functions:
    for keys in [S("b")], ["x", S("b")], [S("x"), "b"], [S("c"), "x", S("b")], ["x", "y", Never("b")], ["x", Fails("b")], [Fails("x"), "b"], ["b", S("x"), "c"]:
        log = []
        args = dict(zip(keys, range(10)))
        log.clear()
        r = result(lambda: fn(1, **args))
        print(fn.__name__, [type(k).__name__ + ":" + str.__str__(k) for k in keys], r, log)

print("-- errors")
for bad in {1: 2}, {"x": 1, 2: 3}, {None: 1}:
    print([result(lambda: fn(1, **bad)) for fn in functions])
print(result(lambda: f(1, **{"a": 2, "b": 3})), result(lambda: f(1, 2, **{"x": 0, "b": 3, "a": 1})), result(lambda: f(**{"x": 0})), result(lambda: f(1, 2, 3, **{"x": 0})))
print(result(lambda: g(1, **{"b": 3})), result(lambda: g(1, 2, **{"b": 3, "a": 4, "c": 5})), result(lambda: required(1, **{"x": 3})), result(lambda: required(1, **{"x": 3, "c": 1})))
print(result(lambda: f(1, **{"x": 1}, **{"x": 2})), result(lambda: f(1, x=1, **{"x": 2})), result(lambda: f(1, **None)))

print("-- methods, classes and calls that pass their arguments on")


class C:
    def __init__(self, a, b=2, **k):
        self.v = a, b, k

    def m(self, a, b=2, **k):
        return self.v, a, b, k

    @classmethod
    def c(cls, a, b=2, **k):
        return cls.__name__, a, b, k

    def __call__(self, *a, **k):
        return self.m(*a, **k)


def on(*a, **k):
    return f(*a, **k), C(*a, **k)(*a, **k), C.c(*a, **k)


for _ in range(3):
    print(on(1, x=1, b=3), on(1, **{"y": 2, "b": 4, "z": 5}), result(on, 1, 2, 3))


def down(n, step=1, **k):
    return k if n <= 0 else down(n - 1, **{"x": n, **k, "step": 2})


print(down(5), down(300))
