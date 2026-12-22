# Functions without annotations, whose parameters have the types of the calls
# in this module.
def fib(n):
    if n < 2:
        return n
    return fib(n - 1) + fib(n - 2)


def even(n):
    return True if n == 0 else odd(n - 1)


def odd(n):
    return False if n == 0 else even(n - 1)


def scale(x, by=2.0):
    return x * by


def shift(x, by=3):
    return scale(x) + by


def clamp(x, *, low, high):
    if x < low:
        return low
    return high if x > high else x


def total(xs):
    s = 0
    for x in xs:
        s += x
    return s


def same(x):
    return x


def is_none(x):
    return x is None


def only_default(n=10):
    return n * n


def through(n):
    return total([n, n + 1, n + 2]) + fib(n)


def run():
    a = fib(7) + clamp(5, low=1, high=3)
    b = scale(1.5) + shift(2.5) + shift(0.5, by=1)
    return a + b + through(4)


if __name__ == "sites":
    even(4)
    same(1)
    same(1.5)
    is_none(None)
    is_none(2)
    run()
