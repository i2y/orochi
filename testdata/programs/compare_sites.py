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

print("-- sites that meet other types later")


class Raises:
    def __lt__(self, other):
        raise ValueError(f"no order with {other!r}")

    __le__ = __eq__ = __ne__ = __gt__ = __ge__ = __lt__
    __hash__ = None


class Number(int):
    def __lt__(self, other):
        return "less"

    def __eq__(self, other):
        return []

    __hash__ = int.__hash__


def told(f, *args):
    try:
        return f(*args)
    except Exception as e:
        tb = e.__traceback__.tb_next
        code = tb.tb_frame.f_code
        return type(e).__name__, str(e), tb.tb_lineno - code.co_firstlineno, list(code.co_positions())[tb.tb_lasti // 2]


LATER = [
    (3, 5), (5, 3), (4, 4), (3.5, 5), (5, 3), (3, 5.5), (nan, 1), (3, 5), (True, 1), (0, False), (2**64, 2**64), (2**63 - 1, 2**63), (-2**63, 2**63 - 1),
    ("a", "b"), ("b", "b"), ("a", 5), (None, 5), (5, None), (Raises(), 5), (5, Raises()), (Loud([]), 5), (Loud("x"), 5), (Number(5), 5), (5, Number(4)), (3, 5), (5, 3),
]
JUMPS = {
    "if": "def f(a, b):\n    if a OP b:\n        return 'yes'\n    return 'no'\n",
    "if not": "def f(a, b):\n    if not a OP b:\n        return 'no'\n    return 'yes'\n",
    "or": "def f(a, b):\n    x = a OP b or b\n    return x\n",
    "and": "def f(a, b):\n    x = a OP b and b\n    return x\n",
    "both": "def f(a, b):\n    x = 1 if a OP b and b OP a else 2\n    y = 1 if a OP b or b OP a else 2\n    return x, y\n",
    "chain": "def f(a, b):\n    x = a OP b OP a\n    return x\n",
    "loop": "def f(a, b):\n    n = 0\n    while a OP b:\n        n += 1\n        a, b = b, a\n        if n > 5:\n            break\n    else:\n        n += 100\n    return n\n",
    "filter": "def f(a, b):\n    return [x for x in (a, b, a) if x OP b]\n",
    "constant": "def f(a, b):\n    if a OP 5:\n        return 'yes'\n    return 'no'\n",
    "constant or": "def f(a, b):\n    x = b OP 5 or b\n    return x\n",
    "constant first": "def f(a, b):\n    if 5 OP a:\n        return 'yes'\n    return 'no'\n",
    "str constant": "def f(a, b):\n    if a OP 'b':\n        return 'yes'\n    return 'no'\n",
    "large constant": "def f(a, b):\n    if a OP 9223372036854775807:\n        return 'yes'\n    return 'no'\n",
    "long constant": "def f(a, b):\n    if a OP 9223372036854775808:\n        return 'yes'\n    return 'no'\n",
}
for name, source in JUMPS.items():
    for op in OPS:
        # The first operands decide what the site is made for.
        for first in 0, 3, 13, 18:
            f = fresh(source.replace("OP", op))
            rows = [told(f, *LATER[(first + i) % len(LATER)]) for i in range(len(LATER))]
            print(name, op, first, *(r if isinstance(r, (int, str)) else "nan" if r != r else [str(x).split(" object")[0] for x in r] if isinstance(r, list) else repr(r).split(" object")[0] for r in rows))

print("-- events of the branches")
MON = sys.monitoring
EVENTS = ["LINE", "JUMP", "BRANCH_LEFT", "BRANCH_RIGHT"]
EVENTFUL = "def f(a, b, at):\n    n = 0\n    for i in range(6):\n        at(i)\n        if a OP b:\n            n += 1\n        if i OP 3:\n            n += 10\n        x = i OP a or b\n        while n OP 40 and i OP 2:\n            n += 7\n            if n > 60:\n                break\n    return n, x\n"


def with_events(f, a, b, names, begin, end):
    seen = []

    def at(i):
        if i == begin:
            MON.use_tool_id(3, "comparisons")
            for n in names:
                MON.register_callback(3, getattr(MON.events, n), lambda code, *where, n=n: seen.append((n[0] + n[-1], *where)) if code is f.__code__ else None)
            MON.set_local_events(3, f.__code__, sum(getattr(MON.events, n) for n in names))
        if i == end:
            MON.set_local_events(3, f.__code__, 0)
            MON.free_tool_id(3)
    r = f(a, b, at)
    if end > 5:
        at(end)
    return r, seen


for op in OPS:
    for a, b in (3, 4), (4, 4), (4.5, 3):
        f = fresh(EVENTFUL.replace("OP", op))
        plain = [f(a, b, lambda i: None) for _ in range(WARM)]
        for names in *([n] for n in EVENTS), EVENTS:
            for begin, end in (0, 9), (2, 4):
                print(op, a, b, *names, begin, end, *with_events(f, a, b, names, begin, end), f(a, b, lambda i: None) == plain[0])

print("-- lines set by a trace function")


def jumping(f, *args, line, to):
    done = []

    def tracer(frame, event, arg):
        if frame.f_code is not f.__code__:
            return None
        if event == "line" and frame.f_lineno == line and not done:
            done.append(True)
            frame.f_lineno = to
        return tracer
    sys.settrace(tracer)
    try:
        return f(*args)
    finally:
        sys.settrace(None)


for op in OPS:
    f = fresh("def f(a, b):\n    x = 0\n    if a OP b:\n        x += 1\n    if b OP 5:\n        x += 10\n    return x\n".replace("OP", op))
    print(op, [f(4, 5) for _ in range(WARM)], [jumping(f, 4, 5, line=line, to=to) for line in (3, 5) for to in (2, 4, 6, 7)], f(4, 5))
