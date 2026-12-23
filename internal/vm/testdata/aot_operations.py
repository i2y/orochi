# Every operation on every pair of a list of objects, at one instruction for
# all of them, and for some at one of their own, three times: the result, the
# exception with its place, and what became of the operands. The argument
# gives the titles of the operations, or "first" or "second" half of them.
import re
import sys
import types


class Num:
    """Has every operator, and says which ran."""

    def __init__(self, v): self.v = v
    def __repr__(self): return f"Num({getattr(self, 'v', None)!r})"
    def __hash__(self): return 7
    def __bool__(self): return self.v > 2
    def __contains__(self, x): return x == self.v
    def __getitem__(self, k): return "item", self.v, short(k)
    def __setitem__(self, k, v): self.v = ("set", short(k), short(v))
    def __delitem__(self, k): self.v = ("del", short(k))
    def __iter__(self): return iter((self.v, 2))
    def __call__(self, *args, **kw): return "call", self.v, short(args), sorted(kw)
    def __enter__(self): return "entered"
    def __exit__(self, *exc): return exc[0] is not None
    def __format__(self, spec): return f"Num<{spec}>"
    def __await__(self): return iter((self.v,))
    def __neg__(self): return "neg", self.v
    def __pos__(self): return "pos", self.v
    def __invert__(self): return "invert", self.v
    def m(self, *args): return "m", self.v, short(args)
    @property
    def p(self): return "p", self.v
    @p.setter
    def p(self, v): self.v = "p", short(v)


class Reflected:
    """Has only the reflected operators and == and <."""

    def __repr__(self): return "Reflected()"
    def __eq__(self, o): return NotImplemented if o is None else ["eq", short(o)]
    def __lt__(self, o): return "lt", short(o)
    __hash__ = None


class Raises:
    """Raises in every operator."""

    def __repr__(self): return "Raises()"


BINARY = {
    "add": "+", "sub": "-", "mul": "*", "truediv": "/", "floordiv": "//", "mod": "%", "pow": "**",
    "lshift": "<<", "rshift": ">>", "and": "&", "or": "|", "xor": "^", "matmul": "@",
}


def make_methods():
    def method(name, what):
        def f(self, *args): return what, self.v, short(args)
        return f

    def reflected(name):
        def f(self, other): return name, short(other)
        return f

    def raising(name):
        def f(self, *args): raise LookupError(name)
        return f

    for name in BINARY:
        setattr(Num, f"__{name}__", method(name, name))
        setattr(Num, f"__r{name}__", method(name, "r" + name))
        if name not in ("add", "or"):
            setattr(Num, f"__i{name}__", method(name, "i" + name))
        setattr(Reflected, f"__r{name}__", reflected(name))
        for prefix in ("", "r", "i"):
            setattr(Raises, f"__{prefix}{name}__", raising(prefix + name))
    for name in ("lt", "le", "gt", "ge", "eq", "ne"):
        setattr(Num, f"__{name}__", method(name, name))
        setattr(Raises, f"__{name}__", raising(name))
    for name in ("hash", "bool", "contains", "getitem", "setitem", "delitem", "iter", "call", "enter", "exit", "format",
                 "neg", "pos", "invert", "len", "getattr", "await", "index"):
        setattr(Raises, f"__{name}__", raising(name))


class IntSub(int):
    def __add__(self, o): return "IntSub", short(o)


class StrSub(str):
    pass


class ListSub(list):
    def __getitem__(self, k): return "ListSub", short(k)


class DictSub(dict):
    def __missing__(self, k): return "missing", short(k)


class Slots:
    __slots__ = ("x", "v")

    def __repr__(self): return "Slots(%s)" % ", ".join(k for k in self.__slots__ if hasattr(self, k))


def func(a=1, *args, k=2, **kw): return short((a, args, k, sorted(kw)))


def short(v):
    s = re.sub(" at 0x[0-9a-f]+", "", repr(v))
    return s if len(s) < 60 else s[:40] + "..." + s[-15:]


OBJECTS = [
    "0", "1", "-7", "3", "1 << 70", "-(1 << 70)", "True", "1.5", "-0.0", "float('nan')", "float('inf')", "2j",
    "''", "'ab'", "'\\u3042b'", "b'xy'", "bytearray(b'yz')", "memoryview(b'mv')",
    "[]", "[1, 'a']", "[3, 1, 2]", "()", "(1, 'a')", "{}", "{'a': 1, 1: 2}", "set()", "{1, 2}", "frozenset([1])",
    "None", "...", "NotImplemented", "range(3)", "slice(0, 2)", "iter([1, 2])", "(x for x in 'gh')",
    "Num(3)", "Num(1)", "Reflected()", "Raises()", "IntSub(5)", "StrSub('s')", "ListSub([1, 2])", "DictSub(a=3)", "Slots()",
    "int", "func", "types.SimpleNamespace(x=1, v=2)", "ValueError('e')", "Num",
]


MAKE = [eval("lambda: " + s) for s in OBJECTS]


def attempt(f, *args):
    try:
        res = f(*args)
    except BaseException as e:
        tb = e.__traceback__.tb_next
        at = []
        while tb is not None and len(at) < 3:
            at.append((tb.tb_frame.f_code.co_name, tb.tb_lineno, tb.tb_lasti >= 0))
            tb = tb.tb_next
        return f"{type(e).__name__}: {re.sub(' at 0x[0-9a-f]+', '', str(e))} {at}"
    return f"{type(res).__name__} {short(res)}"


def left_out(op, a, b):
    """The operations that would take all memory or all time, the identity
    of two equal floats, which orochi has no objects for, and the powers of
    2j and an infinity where the C library sets errno for the cosine of an
    infinity (not on macOS): CPython takes the EDOM for a zero raised to a
    negative power, and orochi returns nan+nanj on every platform."""
    return (op in ("**", "<<") and "1 << 70" in b and a not in ("0", "1") or op in ("is", "{a, b}") and a == b and "float" in a
            or op == "**" and sys.platform != "darwin" and sorted((a, b)) == ["2j", "float('inf')"])


PAIRS = {
    **{f"a {op} b": f"return a {op} b" for op in BINARY.values()},
    **{f"a {op}= b": f"a {op}= b; return a" for op in BINARY.values()},
    **{f"a {op} b": f"return a {op} b" for op in ("<", "<=", "==", "!=", ">", ">=", "is", "is not", "in", "not in")},
    "if a < b": "if a < b: return 'yes'\n    return 'no'",
    "if a == b": "if a == b: return 'yes'\n    return 'no'",
    "if a in b": "if a in b: return 'yes'\n    return 'no'",
    "a < b < a": "return a < b < a",
    "a[b]": "return a[b]",
    "a[b] = 5": "a[b] = 5; return a",
    "a[0:1] = b": "a[0:1] = b; return a",
    "del a[b]": "del a[b]; return a",
    "a[b:]": "return a[b:]",
    "a[:b:b]": "return a[:b:b]",
    "a.x = b": "a.x = b; return a.x",
    "a.p = b": "a.p = b; return a.p",
    "a(b)": "return a(b)",
    "a(b, k=b)": "return a(b, k=b)",
    "a(*b)": "return a(*b)",
    "a(1, *b, k=1)": "return a(1, *b, k=1)",
    "a(**b)": "return a(**b)",
    "a(k=1, **b)": "return a(k=1, **b)",
    "a.m(b)": "return a.m(b)",
    "a.count(b)": "return a.count(b)",
    "a.append(b)": "a.append(b); return a",
    "[*a, *b]": "return [*a, *b]",
    "{*a, *b}": "return len({*a, *b})",
    "{**a, **b}": "return {**a, **b}",
    "{a: b}": "return {a: b}",
    "{x: b for x in a}": "return {x: b for x in a}",
    "{a, b}": "return len({a, b})",
    "f'{a:{b}}'": "return f'{a:{b}}'",
    "f'{a!r}{b!s}{a!a}'": "return short(f'{a!r}{b!s}{a!a}')",
    "x, y = a, b": "x, y = a, b; x, y = y, x; return x, y",
    "raise a from b": "raise a from b",
    "a or b": "return a or b, a and b",
    "isinstance(a, b)": "return isinstance(a, b)",
}

SINGLES = {
    "-a": "return -a", "+a": "return +a", "~a": "return ~a", "not a": "return not a",
    "if a": "if a: return 'yes'\n    return 'no'", "while a": "while a: return 'yes'\n    return 'no'",
    "for x in a": "r = []\n    for x in a: r.append(x)\n    else: r.append('else')\n    return r",
    "nested for": "r = []\n    for i in range(2):\n        for x in a:\n            if i: break\n            r.append(x)\n        else: r.append('else')\n    return r",
    "[x for x in a if x]": "return [x for x in a if x]",
    "{x for x in a}": "return len({x for x in a})",
    "tuple(x for x in a)": "return tuple(x for x in a)",
    "x, y = a": "x, y = a; return x, y", "x, = a": "x, = a; return x", "x, y, z = a": "x, y, z = a; return z, y, x",
    "x, *y = a": "x, *y = a; return x, y", "*x, y, z = a": "*x, y, z = a; return x, y, z",
    "f'{a}'": "return short(f'{a}')", "f'{a:>9}'": "return f'{a:>9}'", "f'{a!r:.4}'": "return f'{a!r:.4}'", "f'{a=}'": "return short(f'{a=}')",
    "a.real": "return a.real", "a.x": "return a.x", "a.v": "return a.v", "a.__class__": "return a.__class__", "a.nothing": "return a.nothing",
    "del a.v": "del a.v; return a.v", "del a.x": "del a.x; return a", "a.p": "return a.p",
    "a()": "return a()", "a(1, 2, 3)": "return a(1, 2, 3)", "a(k=1)": "return a(k=1)", "a(*(), **{})": "return a(*(), **{})",
    "a.m()": "return a.m()", "a.upper()": "return a.upper()", "a.sort()": "a.sort(); return a", "a.items()": "return list(a.items())",
    "a[0]": "return a[0]", "a['a']": "return a['a']", "a[-1]": "return a[-1]", "a[1 << 70]": "return a[1 << 70]", "a[0, 1]": "return a[0, 1]",
    "a[0:1]": "return a[0:1]", "a[::2]": "return a[::2]", "a[:]": "return a[:]", "a[0] = 9": "a[0] = 9; return a", "a[:] = [4]": "a[:] = [4]; return a",
    "del a[0]": "del a[0]; return a", "del a[:1]": "del a[:1]; return a", "a[0] += 1": "a[0] += 1; return a", "a.v += 1": "a.v += 1; return a.v",
    "len(a)": "return len(a)", "hash(a)": "return hash(a) == hash(a)", "str(a)": "return short(str(a))", "int(a)": "return int(a)",
    "with a": "with a as x: return x", "with a: raise": "with a: raise KeyError(1)\n    return 'swallowed'",
    "raise a": "raise a",
    "except a": "try: raise KeyError(1)\n    except a: return 'caught'",
    "finally": "try: return a + 1\n    finally: a = 'finally'",
    "assert a": "assert a, 'message'",
    "match a": """match a:
        case 1 | 3: return 'one'
        case int(x) if x > 2: return 'int', x
        case 'ab': return 'str'
        case []: return 'empty'
        case [1, x]: return 'pair', x
        case [x, *rest]: return 'sequence', x, rest
        case {'a': x, **rest}: return 'mapping', x, rest
        case Num(v=x): return 'class', x
        case None: return 'none'
        case float(x): return 'float', x
    return 'nothing'""",
    "yield from a": "def g(): r = yield from a; yield 'end', r\n    return list(g())",
    "await a": "async def g(): return await a\n    c = g()\n    try:\n        while True: c.send(None)\n    except StopIteration as e: return e.value\n    finally: c.close()",
    "class C(a)": "class C(a): y = 1\n    return C.__name__, C.y, C.__mro__[1:]",
    "nested function": "def g(b=a, *, k=a): nonlocal a; a = (b, k); return a\n    return g(), a",
    "global": "global G; G = a; r = G; del G\n    try: return r, G\n    except NameError as e: return r, str(e)",
    "del a": "del a\n    try: return a\n    except UnboundLocalError as e: return str(e)",
    "import": "import types as t; from types import FunctionType as F; return t is types, F.__name__",
    "[a] * 2": "return [a] * 2 == [a, a]",
}


def run(templates, pairs):
    for k, (title, body) in enumerate(templates.items()):
        src = f"def op({'a, b' if pairs else 'a'}):\n    {body}\n"
        namespace = dict(globals())
        exec(src, namespace)
        shared = namespace["op"]
        # A copy of the code has nothing of what the calls of the other pairs
        # left in its instructions.
        def copy(): return types.FunctionType(shared.__code__.replace(), namespace)
        op = title.split(" ")[1].rstrip("=") if pairs and title.count(" ") >= 2 else ""
        lines = []
        for i, (sa, a) in enumerate(zip(OBJECTS, MAKE)):
            for j, sb in enumerate(OBJECTS if pairs else [None]):
                if pairs and left_out(op or title, sa, sb):
                    continue
                results = []
                own = [copy()] * 3 if (i + j + k) % 5 == 0 or not pairs else []
                for f in (shared, *own):
                    args = [a(), MAKE[j]()] if pairs else [a()]
                    r = attempt(f, *args)
                    results.append(r + " | " + ", ".join(map(short, args)))
                first = results[0]
                # CPython's specialized instruction for a sequence times an
                # int has the message of another conversion.
                results = [r.replace("Python int too large to convert to C ssize_t", "cannot fit 'int' into an index-sized integer")
                           for r in results] if op == "*" else results
                if any(r != first for r in results):
                    lines.append(f"{sa}, {sb}: DIFFERENT {results}")
                else:
                    lines.append(f"{sa}, {sb}: {first}")
        yield title, lines


make_methods()
which = sys.argv[1:]
titles = [*PAIRS, *SINGLES]
if which == ["first"]:
    which = titles[::2]
elif which == ["second"]:
    which = titles[1::2]
for templates, pairs in ((PAIRS, True), (SINGLES, False)):
    for title, lines in run({t: b for t, b in templates.items() if not which or t in which}, pairs):
        print("==", title, len(lines))
        print("\n".join(lines))
