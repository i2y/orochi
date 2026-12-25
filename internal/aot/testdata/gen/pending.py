"""Functions for the pending work that compiled code does where the
interpreter checks the eval breaker: at the function's entry, at a back
edge and after the call of a builtin. The tests' signal handlers write
their locals, turn monitoring on and raise there."""


def edge(n: int) -> int:
    # The checks: the entry and the back edge.
    s = 0
    i = 0
    while i < n:
        s += i & 3
        i += 1
    return s


def callee(n: int) -> int:
    # The check: the entry.
    return n + 1


def caller(n: int) -> int:
    # The checks: the entry and the back edge, and callee's entry.
    t = 0
    i = 0
    while i < n:
        t += callee(i)
        i += 1
    return t


def after(n: int) -> int:
    # The checks: the entry, after the calls of abs and of min, and the back
    # edge. A handler that runs after the call of abs writes k: the
    # statement of the call stores s, which it read before the call.
    s = 0
    k = 0
    i = 0
    while i < n:
        s += abs(i - 5)
        s += min(i, 7)
        i += 1
    return s + k


def grow(xs: list[int]) -> int:
    # The checks: the entry, after the call of len and the back edge. A
    # handler at the back edge appends to xs, or binds xs to a longer list
    # or tuple: the loop reads the new item.
    s = 0
    i = 0
    while i < len(xs):
        s += xs[i]
        i += 1
    return s


def lens(xs: list[int]) -> int:
    s = 0
    i = 0
    while i < 200:
        n = len(xs)
        s += abs(n - i)
        i += 1
    return s


def oneline(n: int) -> int: return n + 1


def onecall(n: int) -> int: return abs(n) + oneline(n)


def lines(n: int) -> int:
    # The checks: the entry and the back edge, and the entry of oneline,
    # whose code starts with the body, which is on the line of the def.
    t = 0
    i = 0
    while i < n:
        t += oneline(i)
        i += 1
    return t


def retry(n: int) -> int:
    # A handler raises after the call of abs. The except clause goes on with
    # the loop, whose iterator nothing reads after the call else.
    for i in range(n):
        try:
            return abs(i - 5)
        except ValueError:
            continue
    return -1


def same(a: int) -> int:
    return a


def held(n: int, xs: list[int]) -> int:
    # A handler that runs after the call of min changes same, which the code
    # has loaded for the call that follows, or what its name says.
    for i in range(n):
        xs[0] = i
        xs[1] = same(min(i, n))
        i += 1
    return n


def stored(n: int) -> int:
    # A handler that runs at the end of the call of abs finds the value that k
    # had before, and what it writes there the result replaces.
    s = 0
    i = 0
    while i < n:
        k = -1
        k = abs(i - 5)
        s += k
        i += 1
    return s


def kept(n: int) -> int:
    # A handler that raises there leaves k as it was.
    k = 0
    for i in range(n):
        k = -1
        try:
            k = abs(i - 5)
        except ValueError:
            return k
    return 1
