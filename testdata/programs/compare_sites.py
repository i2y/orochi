# Comparisons and tests of truth, alone and with the branch that follows them.
import sys

nan, inf = float("nan"), float("inf")
VALUES = [0, 1, -1, 2, 2**62, -2**63, 2**63 - 1, 2**63, -2**63 - 1, 2**70, 0.0, -0.0, 1.0, 1.5, -1.5, nan, inf, -inf, True, False, None, "", "a", "b", "ab" * 20, (), (1,), [], [0], {}, {1: 2}, b"", b"a", set(), {1}, 1j]
OPS = "<", "<=", "==", "!=", ">", ">="
WARM = 3


def result(f, *args):
    try:
        return f(*args)
    except TypeError:
        return "TypeError"


def fresh(source):
    ns = {}
    exec(source, ns)
    return ns["f"]


class Loud:
    """Its comparisons give what is no bool."""

    def __init__(self, r):
        self.r = r

    def __lt__(self, other):
        return self.r

    __le__ = __eq__ = __ne__ = __gt__ = __ge__ = __lt__
    __hash__ = None


def text(rows):
    # One character a result, so that a table stays short.
    return "".join({True: "1", False: "0", "TypeError": "e"}.get(r, "?") if isinstance(r, (bool, str)) else "?" for r in rows)


SHAPES = {
    "value": "def f(a, b):\n    return a OP b\n",
    "if": "def f(a, b):\n    if a OP b:\n        return True\n    return False\n",
    "if not": "def f(a, b):\n    if not a OP b:\n        return False\n    return True\n",
    "kept": "def f(a, b):\n    r = a OP b\n    if r:\n        return r\n    return r\n",
    "while": "def f(a, b):\n    n = 0\n    while a OP b:\n        n += 1\n        if n == 2:\n            return True\n    return n == 2\n",
    "and": "def f(a, b):\n    return bool(a OP b and b OP a)\n",
    "chain": "def f(a, b):\n    return bool(a OP b OP a)\n",
    "ternary": "def f(a, b):\n    return True if a OP b else False\n",
}
for name, shape in SHAPES.items():
    for op in OPS:
        f = fresh(shape.replace("OP", op))
        print(name, op, *[text(result(f, a, b) for b in VALUES) for a in VALUES])

CONSTS = "0", "1", "-1", "5", "255", "256", "100000", "9223372036854775807", "9223372036854775808", "1.5", "0.0", "'a'", "''", "None", "True"
for name, shape in SHAPES.items():
    for c in CONSTS:
        rows = []
        for op in OPS:
            source = shape.replace("OP", op).replace(f"{op} b {op} a", f"{op} {c} {op} a").replace(f"b {op} a", f"{c} {op} a").replace(f"{op} b", f"{op} {c}")
            f = fresh("import warnings\nwarnings.simplefilter('ignore')\n" + source)
            rows.append(text(result(f, a, None) for a in VALUES))
        print(name, c, *rows)

print("-- truth")
TRUTH = {
    "if": "def f(a):\n    if a:\n        return True\n    return False\n",
    "not": "def f(a):\n    return not a\n",
    "or": "def f(a):\n    return a or 'other'\n",
    "and": "def f(a):\n    return a and 'other'\n",
    "while": "def f(a):\n    while a:\n        return True\n    return False\n",
    "none": "def f(a):\n    if a is None:\n        return 'none'\n    return 'some' if a is not None else 'never'\n",
}
for name, source in TRUTH.items():
    f = fresh(source)
    for _ in range(WARM):
        row = [result(f, v) for v in VALUES]
    print(name, *map(repr, row))

print("-- results that are no bools")
for r in 0, 1, "", "yes", None, [], nan:
    for op in OPS:
        value, branch, chain = fresh(SHAPES["value"].replace("OP", op)), fresh(SHAPES["if"].replace("OP", op)), fresh("def f(a, b):\n    return a OP b OP a\n".replace("OP", op))
        for _ in range(WARM):
            row = [value(1, 2), value(Loud(r), 2), branch(Loud(r), 2), chain(Loud(r), 1), value(1, 2)]
        print(repr(r), op, row)

print("-- lines of the branches")


def lines_of(f, *args):
    lines = []

    def tracer(frame, event, arg):
        # Not the callback of a weak reference that the collector finds now.
        if frame.f_code is not f.__code__:
            return None
        lines.append(frame.f_lineno)
        return tracer
    sys.settrace(tracer)
    try:
        r = f(*args)
    finally:
        sys.settrace(None)
    return r, lines


for op in OPS:
    f = fresh("def f(a, b):\n    if a OP b:\n        x = 1\n    else:\n        x = 2\n    if a OP 5:\n        x += 10\n    while b OP 5:\n        b = a\n        a = 5.5\n        if x > 50:\n            break\n        x += 20\n    return x\n".replace("OP", op))
    print(op, [lines_of(f, a, b) for a in (4, 5, 6) for b in (4, 5.0, 6)], [f(a, b) for a in (4, 5, 6) for b in (4, 5.0, 6)])
