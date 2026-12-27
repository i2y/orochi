package gentest_test

import (
	"testing"

	"github.com/i2y/orochi/internal/aot/gentest/progrun"
)

// genericPrograms are programs of functions in whose compiled code the
// interpreter's own code does some of the instructions.
var genericPrograms = map[string]string{
	// The variables of the module that get a number once are constants of the
	// compiled code, as long as no other code writes them.
	"constants": `
import math, sys, traceback
W, H = 80, 40
N = 10
M = N * N + 1
NEG = -5
FAR = 1 << 40
RATE = 0.1
STEP = RATE * 3
ON = False
MOST = 2**63 - 1
SIZE = W * H

def place(x: int, y: int) -> int:
    return (y % H) * W + x % W
def numbers(x: int) -> int:
    return x * N + M - x % N + x // N + (x ^ M)
def negative(x: int) -> int:
    return x // NEG * 100 + x % NEG
def wide(x: int) -> int:
    return x + MOST
def far(x: int) -> int:
    return x * FAR + (x << N) - (FAR >> N)
def floats(x: float) -> float:
    return x * RATE + STEP - math.pi * N + N / 4
def switched(x: int) -> int:
    if ON:
        return -x
    return x
def divided(x: int) -> int:
    return x % N + x // N
def compared(x: int) -> int:
    return (x < N) + (x == N) * 2 + (N <= x < M) * 4
def looped(n: int) -> int:
    s = N
    for i in range(n):
        for j in range(12):
            s += place(i, j) % M
    return s
def shown(f, *args):
    try:
        return f(*args)
    except Exception as e:
        return type(e).__name__, str(e), [(x.name, x.lineno) for x in traceback.extract_tb(e.__traceback__)]
def every():
    for i in range(3):
        print(shown(place, i * 37, i * 91), shown(numbers, i - 1), shown(negative, i * 7 - 6), shown(wide, i - 1), shown(far, i - 1),
              shown(floats, i / 2), shown(switched, i), shown(divided, i * 9 - 5), shown(compared, i * 10), shown(looped, i))
every()
here = globals()
for name in "W", "H", "N", "M", "NEG", "FAR", "RATE", "STEP", "ON", "MOST", "SIZE":
    old = here[name]
    for value in (0, 1, -3, 7, 2.5, True, "s", None, 2**64, [1]):
        here[name] = value
        print(name, value)
        every()
    del here[name]
    every()
    here[name] = old
    every()
setattr(sys.modules[__name__], "N", 3)
every()
exec("N = 10; global RATE; RATE = 2", here)
every()
pi, math.pi = math.pi, 3
every()
del math.pi
every()
math.pi = pi
every()
# The functions of the code with other globals.
import types
other = types.FunctionType(place.__code__, {"W": 7, "H": 3, "__builtins__": __builtins__})
print([other(i, i) for i in range(5)], [place(i, i) for i in range(5)])
`,
	// What no rule compiles, between code that is typed.
	"instructions": `
import sys
def imports(n):
    import math
    from collections import deque, OrderedDict as od
    import os.path as p
    s = 0
    for i in range(n):
        s += i * 2
    d = deque([s, n])
    return s, math.floor(s / 3), d, od([(1, s)]), p.basename("a/b")
print(imports(5), imports(5.0) if False else None)
def missing(n):
    s = n + 1
    from math import no_such_name
    return s
try:
    missing(1)
except ImportError as e:
    print(type(e).__name__, e.__traceback__.tb_next.tb_lineno)
def prints(a, b=2, *rest, c=3.5, **more):
    s = a * b
    print("prints", a, b, rest, c, sorted(more.items()), s, sep="|")
    for x in rest:
        s += x
        print(x, end=";")
    print()
    return s + c
print(prints(1), prints(1, 4), prints(1, 2, 3, 4, c=1), prints(b=5, a=2, z=1, y=[2]))
def displays(a, b, c):
    s = {a, b, *c}
    d = {a: b, **{str(x): x for x in c}}
    l = [a, *c, b]
    t = (*c, a)
    first, *mid, last = l
    del d[a]
    l[1:2] = [a + b] * 3
    del l[0]
    return sorted(s), d, l, t, first, mid, last, l[::-1], l[a:b]
print(displays(1, 3, [5, 6]), displays(0, 2, (7,)))
def strings(a, b, name):
    x = a * b
    y = f"{name!r:>8}|{x:5.1f}|{a=}"
    return y + name.center(9, "*") + "%s-%d" % (name, a), name.join(["1", "2"])
print(strings(2, 3, "ab"), strings(1, 0.5, "q"))
def swaps(a, b):
    a, b = b, a
    print(a, b)
    a, b = b + 1, a
    del b
    try:
        return a, b
    except UnboundLocalError as e:
        print(e)
    b = a
    return a, b
print(swaps(1, 2), swaps(1.5, 2))
def deletes(n):
    k = n * 2
    if n > 1:
        print("delete", k)
        del k
    n += 1
    return k + n
print(deletes(1))
try:
    deletes(2)
except UnboundLocalError as e:
    print(e, e.__traceback__.tb_next.tb_lineno)
def matches(v, n):
    n = n * 2
    match v:
        case [a, b]:
            return a + b + n
        case {"x": x, **rest}:
            return x, rest, n
        case str():
            return v + str(n)
        case _:
            return n
print(matches([1, 2], 3), matches({"x": 1, "y": 2}, 4), matches("s", 1), matches(3.5, 2))
def lambdas(n):
    k = 3
    f = lambda x, y=n: x * y
    g = [f(i) for i in range(n)]
    return f(2) + n * k, g, sorted(g, key=lambda x: -x)
print(lambdas(4))
def big(n):
    m = n * 123456789012345678901234567890
    return m - n, n + 2j, n * 1.5
print(big(2), big(True))
def local_class(n):
    class C:
        k = 5
        def get(self):
            return self.k
    return C().get() * n
print(local_class(3))
`,
	// The calls of functions that do not compile, and what they return.
	"calls": `
import sys
def interpreted(x):
    yield x
def makes(x):
    return list(interpreted(x))
async def never(): pass
def plain(*a, **k):
    exec("x = 1")
    return len(a) + len(k)
def typed(a, b):
    return a * b + 1
def caller(n):
    s = 0
    for i in range(n):
        s += plain(i, k=i) + typed(i, n)
    return s
print(caller(5), caller(0))
def kinds(n):
    exec("pass")
    return [n, n + 0.5, str(n), None, True, [n], {n: n}, (n,)][n]
def uses(n):
    r = kinds(n)
    m = n * 2
    return r, m, kinds(n + 1), typed(n, m)
print([uses(i) for i in range(7)])
def expects(n):
    exec("pass")
    return n + 1
def result(n):
    r = expects(n)
    return r * 2 + n
print(result(3), result(3.5), result(2**62), result(2**70), result(True))
_old = expects
def expects(n):
    return "s" * n
def changed(n):
    r = expects(n)
    return r * 2, n * 2
print(changed(2))
def swap(n):
    global expects
    a = expects(n)
    expects = _old
    b = expects(n)
    return a, b, n * n
print(swap(3), swap(3))
class A:
    k = 2
    def __init__(self, v):
        exec("pass")
        self.v = v
    def scaled(self, n):
        return self.v * n * self.k
    def shows(self, n):
        print("shows", self.v, n)
        return self.scaled(n) + n
    @property
    def twice(self):
        return self.v * 2
    @staticmethod
    def static(n):
        exec("pass")
        return n + 1
    @classmethod
    def make(cls, n):
        o = cls(n * 2)
        o.extra = [n]
        return o
class B(A):
    def __init__(self, v, w=1):
        super().__init__(v)
        self.w = w
        print("B", v, w)
    def scaled(self, n):
        r = super().scaled(n)
        print("scaled", r)
        return r + self.w
def objects(n):
    a = A(n)
    b = B(n + 1, w=n)
    t = 0
    for o in (a, b, B.make(n)):
        t += o.shows(n) + o.twice + o.static(n)
    return t, a.v, b.w, b.make(1).extra
print(objects(3), objects(2.5))
def recursion(n):
    if n < 1:
        import math
        return math.pi
    print("down", n)
    return recursion(n - 1) + n
print(recursion(3))
def deep(n):
    exec("pass")
    return deep(n + 1) + 1
try:
    deep(0)
except RecursionError as e:
    print("deep", type(e).__name__)
def mutual_a(n):
    exec("pass")
    return 0 if n <= 0 else mutual_b(n - 1) + n
def mutual_b(n):
    print("b", n)
    return 0 if n <= 0 else mutual_a(n - 1) * n
print(mutual_a(5))
`,
	// Exceptions in the interpreter's code, handlers, with and finally.
	"exceptions": `
import sys
class Ctx:
    def __init__(self, name, swallow=False):
        self.name, self.swallow = name, swallow
    def __enter__(self):
        print("enter", self.name)
        return self
    def __exit__(self, t, v, tb):
        print("exit", self.name, t and t.__name__, v, tb and tb.tb_lineno)
        return self.swallow
def withs(n, k):
    s = n * 2
    with Ctx("a") as a, Ctx("b", swallow=True):
        s += k
        if k > 2:
            raise ValueError(s)
        s += 100 // k
    return s, a.name
print(withs(1, 1), withs(1, 3), withs(1, 0))
def returns(n):
    with Ctx("r"):
        for i in range(n):
            if i == 2:
                return i * n
    return n
print(returns(5), returns(1))
def handlers(items, d):
    done, bad = 0, []
    for x in items:
        try:
            done += d[x]
            done += int(x)
        except KeyError as e:
            bad.append(e.args[0])
        except (ValueError, TypeError) as e:
            bad.append(type(e).__name__)
        else:
            done += 1
        finally:
            done += 10
    return done, bad
print(handlers(["1", "2", "x", "q"], {"1": 1, "2": 2, "x": 3}))
def nested(n):
    out = []
    k = n * 3
    try:
        try:
            print(out[k])
        except IndexError:
            out.append(k)
            print({}[k])
        finally:
            out.append("inner")
    except KeyError as e:
        out.append((k, e.args, type(e.__context__).__name__))
    return out
print(nested(2))
def lines(n, what):
    a = n + 1
    if what == 0:
        print(
            undefined_name)
    b = a * 2
    if what == 1:
        return {}[
            b]
    if what == 2:
        a.no_attribute(b)
    if what == 3:
        "x".no_attribute = b
    if what == 4:
        a, b = [1, 2, 3], (yield_ := b)
        x, y = a
    if what == 5:
        for x in b: pass
    if what == 6:
        assert b < 0, f"b is {b}"
    if what == 7:
        raise KeyError(b) from None
    return b
for what in range(9):
    try:
        print(lines(3, what))
    except Exception as e:
        tb = e.__traceback__.tb_next
        print(what, type(e).__name__, e, tb.tb_lineno, tb.tb_lasti, sorted(tb.tb_frame.f_locals.items(), key=str))
def rethrow(f, n):
    c = n * 2
    try:
        r = f(c)
    except ZeroDivisionError as e:
        e.add_note("at %d" % c)
        raise
    return r
def div(c):
    exec("pass")
    return 1 / (c - 4)
print(rethrow(div, 1))
try:
    rethrow(div, 2)
except ZeroDivisionError as e:
    tb, n = e.__traceback__, []
    while tb:
        n.append((tb.tb_frame.f_code.co_name, tb.tb_lineno))
        tb = tb.tb_next
    print(e.__notes__, n)
`,
	// Python code that runs in the instructions sees the frame, and changes
	// its locals, the names and what the containers hold.
	"frames": `
import sys
def look(*a):
    f = sys._getframe(1)
    return f.f_code.co_name, f.f_lineno, sorted((k, v) for k, v in f.f_locals.items() if not callable(v))
def seen(n, m=2.5):
    a = n * 2
    b = None
    print(look(a))
    for i in range(2):
        a += i
        c = a * m
        print(look(c))
    del b
    print(look(), a, c)
    return a + c
print(seen(3))
def poke(name, v):
    sys._getframe(1).f_locals[name] = v
    return v
def poked(n):
    a = n + 1
    b = a * 2
    poke("a", 100)
    c = a + b
    poke("b", "text")
    d = str(b)
    poke("n", None)
    return a, b, c, d, n
print(poked(1), poked(2))
def poked_loop(n):
    t = 0
    for i in range(n):
        t += i
        if i == 2:
            poke("t", 1000.5)
        if i == 3:
            poke("i", 7)
        t += i
    return t
print(poked_loop(6))
class Num:
    def __init__(self, v): self.v = v
    def __add__(self, o): print("add", sys._getframe(1).f_locals["k"]); return self.v + o
    __radd__ = __add__
    def __bool__(self): print("bool"); return self.v > 1
    def __iter__(self): print("iter"); return iter([self.v, "x", None])
    def __len__(self): return 3
    def __getitem__(self, i): print("item", i); return self.v
    def __contains__(self, i): print("contains", i); return i == self.v
    def __eq__(self, o): print("eq"); return NotImplemented
    def __hash__(self): print("hash"); return 1
    def __call__(self, *a, **k): print("call", a, k); return self.v
    def __getattr__(self, n): print("getattr", n); return n * 2
def objects(x, k):
    k += 1
    r = [x + k, k + x]
    if x:
        r.append(k)
    while not x:
        k += 1
        if k > 3:
            break
    for y in x:
        r.append(y)
    r += [x[k], k in x, x == k, {x: k}[x], x(k, z=1), x.name, x.method(k) if k > 100 else 0]
    return r, k
print(objects(Num(1), 1), objects(Num(2), 1))
class Bad:
    def __bool__(self): raise RuntimeError("bool")
    def __iter__(self): return self
    def __next__(self): raise OSError("next")
def bad(x, n, what):
    n *= 2
    try:
        if what == 0:
            return n if x else 0
        for y in x:
            n += 1
    except RuntimeError as e:
        return n, "R", str(e)
    return n
print(bad(Bad(), 1, 0))
try:
    bad(Bad(), 1, 1)
except OSError as e:
    print(e, e.__traceback__.tb_next.tb_frame.f_locals["n"])
import builtins
def names(n):
    a = len([n])
    builtins.len = lambda x: 42
    b = len([n])
    del builtins.len
    try:
        len([n])
    except NameError as e:
        print(e)
    builtins.len = _len
    return a, b, n * 2, len([n])
_len = len
print(names(3), names(4))
`,
	// The cells of the variables of the functions around a function, which the
	// functions made in it get.
	"cells": `
def outer(n):
    base = 3
    name = "x"
    def inner(m: int, k: float):
        t = 0
        for i in range(m):
            t += i * base
        s = sum(base + j for j in range(4))
        def add(x):
            nonlocal base
            base += x
            return base, name, k
        if m == 2:
            t += add(m)[0]
            t += base
        return t, s, k * 2, add, [base * v for v in (1, 2)]
    def lambdas(m: int):
        t = 0
        for i in range(m):
            t += i * m
        try:
            return t, (lambda: name)(), sorted([3, 1, 2], key=lambda x: -x * base)
        except NameError as e:
            return t, type(e).__name__
    t, s, k, add, l = inner(n, 1.5)
    r = [t, s, k, add(4), base, l, lambdas(n)]
    base = 1.5
    r.append(add(2))
    r.append(lambdas(n))
    del name
    r.append(lambdas(n))
    return r
print(outer(5), outer(2))
def sums(m: int):
    t = 0
    for i in range(m):
        t += i * m
    return t, sum(x * 2 for x in range(m)), list(map(lambda x: x + 1, range(m)))
print(sums(4))
class Base:
    def value(self, n):
        return n * 2
class Derived(Base):
    def value(self, n: int):
        t = 0
        for i in range(n):
            t += i * n
        import sys
        return t + super().value(n), (lambda: __class__.__name__)(), super(Derived, self).value(1)
print(Derived().value(4))
`,
	// Attributes, methods and builtins of objects of which nothing is known: one
	// instruction sees objects of several classes, whose caches it has then.
	"unknown-objects": `
import types
class Plain:
    kind = "class value"
    def __init__(self, a):
        self.a = a
    def m(self, x=1):
        return "m", self.a, x
    @property
    def p(self):
        print("p of", self.a)
        return self.a
class Slots:
    __slots__ = "a", "kind"
    def m(self, x=1):
        return "slots", x
class Getattr:
    def __getattr__(self, name):
        if name == "boom":
            raise ValueError(name)
        if name in ("p", "__call__"):
            raise AttributeError("no " + name)
        return lambda *args: ("dynamic", name, args)
class Dict(dict):
    def m(self, x=1):
        return "dict", len(self), x
class Meta(type):
    q = 5
    def __instancecheck__(cls, obj):
        print("asked", type(obj).__name__)
        return obj == 1
class WithMeta(metaclass=Meta):
    a = "of the class"
    kind = 2
    def m(x=1):
        return "function", x
class Lies:
    a = None
    @property
    def __class__(self):
        return Plain
class Raises:
    @property
    def a(self):
        raise AttributeError("a of Raises")
    @property
    def boom(self):
        raise KeyError("boom")
def attr(o, n):
    k = n * 2 + 1
    v = o.a
    return k, v
def kind(o, n):
    k = n * 2 + 1
    return k, o.kind, o.a
def meth(o, n):
    k = n * 2 + 1
    return k, o.m(k)
def bound(o, n):
    k = n * 2 + 1
    f = o.m
    return k, f(k), o.m()
def lists(n):
    items = []
    add = items.append
    for i in range(n):
        add(i * n)
    get = items.__getitem__
    return items, get(0), add.__self__ is items
def show(f, *args):
    try:
        r = f(*args)
        print(f.__name__, r if "0x" not in repr(r) else "an address")
    except Exception as e:
        print(f.__name__, type(e).__name__, e)
slots, module, shadowed, filled, asdict = Slots(), types.ModuleType("mod"), Plain(3), Dict(x=1), Plain(4)
slots.a = "slot"
module.a, module.m, module.kind = "of the module", (lambda x=0: ("module", x)), 1
shadowed.m = lambda x=0: ("shadowed", x)
filled.a = "in the dict"
vars(asdict)["b"] = 1
objects = [Plain(1), slots, Getattr(), module, WithMeta, filled, Dict(), shadowed, asdict, Lies(), Raises(), 5, "s", None, Plain, [1]]
for turn in range(3):
    for o in objects:
        for f in attr, kind, meth, bound:
            show(f, o, turn)
            show(f, o, turn)
        for f in attr, kind, meth, bound:
            show(f, objects[turn], turn)
print(lists(3), lists(1))
def builtins1(o, n):
    k = n * 2 + 1
    return k, type(o).__name__, type(o) is Plain, id(o) == id(o), callable(o)
def builtins2(o, name, n):
    k = n * 2 + 1
    return k, hasattr(o, name), getattr(o, name, None), getattr(o, name, k)
def get(o, name, n):
    k = n * 2 + 1
    return k, getattr(o, name)
def classes(o, n):
    k = n * 2 + 1
    return k, isinstance(o, Plain), isinstance(o, (int, str, Plain)), isinstance(o, types.ModuleType), isinstance(o, (int, (str, Dict))), isinstance(o, int | str)
def check(o, c, n):
    k = n * 2 + 1
    return k, isinstance(o, c)
def subclasses(o, c, n):
    k = n * 2 + 1
    return k, issubclass(type(o), Plain), issubclass(o, c)
for turn in range(2):
    for o in objects + [WithMeta(), len, 1 << 70, 2.5, True]:
        show(builtins1, o, turn)
        show(classes, o, turn)
        for name in "a", "p", "boom", "m", "missing", 5:
            show(builtins2, o, name, turn)
            show(get, o, name, turn)
        for c in Plain, WithMeta, (int, WithMeta), int, 5, (int, 5), object:
            show(check, o, c, turn)
            show(subclasses, o, c, turn)
# isinstance asks the object for its __class__ after each class that its type is not.
asked = []
class Says:
    def __init__(self, answer):
        self.answer = answer
    @property
    def __class__(self):
        asked.append(self.answer.__name__)
        return self.answer
class Derived(Says):
    pass
for turn in range(2):
    for o in Says(Plain), Derived(int), Derived(Plain):
        for c in (Says, int), (int, Says), (int, str), (str, Plain), (Plain, Says), (int, str, Says), (Derived, Says), (Says,), (int,), (), (int, 5), ((int, Says), str), Says, int, Plain:
            show(check, o, c, turn)
            print(asked)
            asked.clear()
# The caches do not outlive what they hold.
o = Plain(7)
for change in (lambda: None, lambda: setattr(Plain, "m", lambda self, x=1: ("new", x)), lambda: setattr(Plain, "a", property(lambda self: "property")),
               lambda: delattr(Plain, "a"), lambda: setattr(o, "m", lambda x=1: ("own", x)), lambda: delattr(o, "m"), lambda: delattr(o, "a"), lambda: delattr(Plain, "m")):
    change()
    for f in attr, meth, bound:
        show(f, o, 1)
        show(f, o, 2)
module.a = "changed"
show(attr, module, 1)
del module.a
show(attr, module, 1)
# Another object takes the name of a builtin.
def named(o, n):
    k = n * 2 + 1
    return k, type(o), id(o) if k > 100 else 0, isinstance(o, int), getattr(o, "real", None)
import builtins
real = builtins.getattr
show(named, 5, 1)
builtins.getattr = lambda *args: "a getattr of its own"
show(named, 5, 1)
builtins.getattr = real
show(named, 5, 1)
globals()["type"] = lambda o: "a type of its own"
show(named, 5, 1)
del globals()["type"]
show(named, 5, 1)
`,
	// Iterations over objects of which nothing is known: a list or a range runs no
	// Python code, a generator or an object of a class with an __iter__ or a
	// __getitem__ does, in each step. The program closes the generators that a loop
	// leaves in the middle: when the garbage collector finds them is not certain.
	"iterations": `
import sys
class Count:
    def __init__(self, n): self.n = n
    def __iter__(self): return self
    def __next__(self):
        if self.n == 0:
            raise StopIteration(self.n)
        self.n -= 1
        return self.n
class Items:
    def __getitem__(self, i):
        if i > 3:
            raise IndexError(i)
        return i * i
class Fails:
    def __iter__(self): raise ValueError("no iterator")
class Wrong:
    def __iter__(self): return 5
class Stops(StopIteration): pass
class Last:
    def __init__(self): self.i = 0
    def __iter__(self): return self
    def __next__(self):
        self.i += 1
        if self.i > 2:
            raise Stops("end")
        return self.i
def steps(n):
    try:
        for i in range(n):
            yield i
    finally:
        print("end of gen", n)
made = []
def gen(n):
    made.append(steps(n))
    return made[-1]
def raises(n):
    yield from range(n)
    raise KeyError(n)
def peeks(n):
    for i in range(n):
        yield sys._getframe(1).f_locals["s"] % 7
def pokes(n):
    for i in range(n):
        sys._getframe(1).f_locals["s"] = i * 100
        yield i
def grows(n):
    items = list(range(n))
    for x in items:
        if len(items) < 9:
            items.append(x)
        yield items
def total(a, n: int):
    exec("pass")
    s = n * 3 + n * 5 - n * 7
    for x in a:
        s = s + x
        if s > 1000:
            break
    else:
        s += 1
    return s, x
def nested(a, b, n: int):
    exec("pass")
    s = 0
    for x in a:
        for y in b():
            if y == 3:
                continue
            s += y * n
            if s > 60:
                break
        else:
            s += x
    return s, x, y
def comps(a, b, n: int):
    exec("pass")
    k = n * 3 + n * 5 - n * 7
    return [x * k for x in a()], {x: k for x in b() if x}, sorted({(x, y) for x in a() for y in b()}), sum(x for x in a())
def captured(a, n: int):
    exec("pass")
    k = n * 3 + n * 5 - n * 7
    fs = []
    for x in a:
        fs.append(lambda: x)
        k += x
    return k, [f() for f in fs]
def pairs(a, b):
    for x in a:
        for y in b():
            yield x * 10 + y
def show(f, *args):
    try:
        print(f.__name__, f(*args))
    except Exception as e:
        lines, t = [], e.__traceback__.tb_next
        while t:
            lines.append((t.tb_frame.f_code.co_name, t.tb_lineno))
            t = t.tb_next
        print(f.__name__, type(e).__name__, e, lines)
    while made:
        made.pop(0).close()
makers = [lambda: [1, 2], lambda: (1,), lambda: range(4), lambda: gen(5), lambda: Count(4), Items, lambda: {1: 2}, lambda: {1: 5}.values(), lambda: {3, 4},
          lambda: b"ab", lambda: "ab", lambda: raises(3), lambda: None, lambda: 5, Fails, Wrong, Last, lambda: iter([1, 2]), lambda: map(int, "123"),
          lambda: filter(None, [0, 1, 2]), lambda: zip([1], [2]), lambda: enumerate([4]), lambda: reversed([1, 2]), lambda: [], lambda: gen(0),
          lambda: iter(iter([1, 2, 3]).__next__, 3), lambda: gen(2000), lambda: 1 << 70, lambda: 2.5]
for turn in range(3):
    for make in makers:
        show(total, make(), turn + 1)
        show(captured, make(), turn + 1)
    for make in peeks, pokes:
        show(total, make(4), turn + 1)
    show(nested, gen(4), lambda: gen(5), turn + 1)
    show(nested, [1, 2, 3], lambda: Count(6), turn + 1)
    show(nested, Count(4), lambda: [1, 2, 3, 4], turn + 1)
    show(nested, gen(3), lambda: raises(2), turn + 1)
    show(nested, raises(2), lambda: [1], turn + 1)
    show(comps, lambda: gen(3), lambda: Count(3), turn + 1)
    show(comps, lambda: [1, 2], lambda: raises(2), turn + 1)
    show(comps, Items, lambda: (1, 2), turn + 1)
    print(list(pairs(gen(3), lambda: gen(2))), list(pairs([1, 2, 3], lambda: Count(3))), [len(x) for x in grows(4)])
# The step of a generator gives the code of the loop another name to read.
K = 1
def helper(x: int):
    return x + 1
def rebinds(n):
    global K, helper
    kept = helper
    for i in range(n):
        K = i * 10
        if i == n - 2:
            helper = lambda x: "another"
        yield i
        helper = kept
def reads(a, n: int):
    exec("pass")
    s, out = n * 3 + n * 5 - n * 7, []
    for x in a:
        s += K * n
        out.append(helper(x))
    return s, out
for turn in range(3):
    show(reads, rebinds(4), 2)
    show(reads, [1, 2, 3], 2)
# The loop of a parser, whose tokens a generator makes.
def tokens(n):
    for i in range(n):
        yield {"type": i % 3, "data": str(i)}
class Main:
    def __init__(self, n):
        self.n, self.seen = n, 0
    def normalized(self):
        for token in tokens(self.n):
            yield self.check(token)
    def check(self, token):
        return token
    def first(self, token):
        return None if token["data"] > "3" else {"type": 1, "data": "x"}
    def loop(self):
        exec("pass")
        out = []
        for token in self.normalized():
            new = token
            while new is not None:
                self.seen += 1
                kind = new["type"]
                if kind == 0:
                    new = self.first(new)
                elif kind == 1:
                    out.append(new["data"])
                    new = None
                else:
                    new = None
        return out, self.seen
print(Main(9).loop(), Main(0).loop(), Main(40).loop())
`,
	// Attributes that a class statement makes by a call of property, and that
	// methods of the class or of a base class store as if they were values.
	"properties": `
class Node:
    label = property(lambda self: "node " + str(self.value))
    def __init__(self, name):
        self.name = name
        self.value = 1
        self.hits = 0
    def both(self, n: int):
        exec("pass")
        k = n * 3 + n * 5 - n * 7 + n * 11
        return self.name, self.value, self.label, k
    def rename(self, name, n: int):
        exec("pass")
        k = n * 3 + n * 5 - n * 7 + n * 11
        self.name = name
        self.value = self.value + k
        return self.name, self.value
class Element(Node):
    def __init__(self, name):
        self._name = name
        self.value = 2
        self.hits = 0
    def _get(self):
        self.hits += 1
        return self._name.upper()
    def _set(self, name):
        self._name = name + "!"
    name = property(_get, _set)
class ReadOnly(Node):
    def __init__(self, name):
        self.value = 3
    name = property(lambda self: ("read only", self.value))
class Plain(Node):
    pass
class Special(Node):
    name = property()
    def __init__(self, name):
        self.value = 4
class Later(Node):
    name = property(lambda self: "replaced")
    name = "of the class"
    def __init__(self, name):
        self.value = 5
def names(nodes: list[Node], n: int):
    out = []
    for node in nodes:
        out.append((node.name, node.value * n))
        node.value += 1
    return out
def sums(nodes: list[Node], n: int):
    s = 0
    for node in nodes:
        for i in range(n):
            s += node.value * i + len(node.name)
    return s
def show(f, *args):
    try:
        print(f(*args))
    except Exception as e:
        lines, t = [], e.__traceback__.tb_next
        while t:
            lines.append((t.tb_frame.f_code.co_name, t.tb_lineno))
            t = t.tb_next
        print(type(e).__name__, e, lines)
nodes = [Node("a"), Element("b"), ReadOnly("c"), Plain("d"), Special("e"), Later("f")]
def all_of_them():
    for node in nodes:
        for turn in range(3):
            show(node.both, turn)
            show(node.rename, "n" + str(turn), turn)
    show(names, nodes[:4], 3)
    show(names, nodes, 3)
    show(sums, nodes[:2], 4)
    show(sums, nodes, 4)
    print([node.hits if hasattr(node, "hits") else None for node in nodes])
all_of_them()
del Element.name
all_of_them()
Plain.name = property(lambda self: "new")
Later.label = 5
all_of_them()
`,
	// Objects that are equal to themselves only, as items of lists and sets and as
	// keys of dicts, next to those of classes with an == or a hash of their own. No
	// group has both a Node, whose hash is its address, and two objects of one hash
	// that are not equal: the order of these in a set would depend on addresses.
	"identity": `
loud = True
class Node:
    def __init__(self, name):
        self.name = name
    def __repr__(self):
        return self.name
class Same(Node):
    def __eq__(self, other):
        if loud:
            print("==", self, other)
        return isinstance(other, Node) and self.name == other.name
    def __hash__(self):
        if loud:
            print("hash", self)
        return 7
class Unhashable(Node):
    __hash__ = None
class Empty(Node):
    def __bool__(self):
        print("bool", self)
        return False
class Str(str): pass
def index(items: list[Node], x):
    n = 0
    for i in range(len(items)):
        if items[i] == x:
            n += i + 1
    return n
def member(items: list[object], x, n: int):
    k = n * 2 + 1
    return k, x in items, x not in items
def count(items: list[object], x, n: int):
    k = n * 2 + 1
    return k, items.count(x), items.index(x) if x in items else -1
def seen(items: list[object], n: int):
    s = set()
    out = []
    for i in range(n):
        for x in items:
            if x in s:
                out.append(i)
            else:
                s.add(x)
    return len(s), out
def table(keys: list[object], n: int):
    d = {}
    for i in range(n):
        for k in keys:
            d[k] = d.get(k, 0) + i
    return [d[k] for k in keys], len(d)
def pairs(keys: list[object], n: int):
    d = {}
    for i in range(n):
        for k in keys:
            d[(k, i % 2)] = d.get((k, i % 2), 0) + 1
    return sorted(d.values()), len(d)
def drop(keys: list[object], n: int):
    d = {k: n for k in keys}
    e = dict(d)
    e.update(d)
    for k in keys:
        if k in d:
            del d[k]
    quiet(True)
    s = set(e) | set(e)
    for k in keys:
        s.discard(k)
    quiet(False)
    return len(d), len(e), len(s)
# The order of a set, and with it that of the comparisons, comes from the
# addresses of the objects, which differ from run to run.
def quiet(on: bool):
    global loud
    loud = not on
def truths(items: list[object]):
    return any(items), all(items)
def show(f, *args):
    try:
        print(f.__name__, f(*args))
    except Exception as e:
        lines, t = [], e.__traceback__.tb_next
        while t:
            lines.append((t.tb_frame.f_code.co_name, t.tb_lineno))
            t = t.tb_next
        print(f.__name__, type(e).__name__, e, lines)
a, b, c = Node("a"), Node("b"), Node("a")
chars = frozenset("ab")
groups = {
    "nodes": [a, b, c], "classes": [Node, Same, int, type], "functions": [index, len, member, "a".join],
    "mixed": [a, 1, "a", None, 2.5, True, (a, 1), Node, b"a", chars], "frozensets": [chars, frozenset("ab"), frozenset("b"), frozenset()],
    "same": [Same("a"), Same("b"), Same("a")], "same-node": [a, Same("a"), c], "unhashable": [a, Unhashable("u")], "empty": [Empty("e"), a], "strs": ["a", Str("a"), a],
}
def run(name):
    print("--", name)
    items = groups[name]
    for x in [items[-1], items[0], Node("new"), "a", 1]:
        show(index, items, x)
        show(member, items, x, 1)
        show(count, items, x, 1)
    show(seen, items, 2)
    show(table, items, 3)
    show(pairs, items, 3)
    show(drop, items, 1)
    show(truths, items)
for name in groups:
    run(name)
# A class gets an == of its own while the program runs, and loses it.
Node.__eq__ = lambda self, other: print("new ==", self, other) or self is other
show(member, groups["nodes"], c, 1)
show(seen, groups["nodes"], 2)
Node.__hash__ = lambda self: 1
run("nodes")
del Node.__eq__, Node.__hash__
run("nodes")
`,
	// The fields of named tuples, which are items of the tuple.
	"named-tuples": `
import collections
from typing import NamedTuple
class Counter:
    def __init__(self):
        self.hits = 0
    def hit(self, n: int):
        self.hits += n
        return self.hits
class Point(NamedTuple):
    x: int
    y: float = 2.5
    name: str = "p"
    def total(self, n: int):
        exec("pass")
        k = n * 3 + n * 5 - n * 7 + n * 11
        return self.x * k, self.y, self.name, self.double
    @property
    def double(self):
        return self.x * 2
class Outer(NamedTuple):
    counter: Counter
    point: Point
class WithDict(Point):
    pass
class Hidden(Point):
    __slots__ = ()
    y = "of the class"
    name = property(lambda self: "a property")
class Thief:
    x = Point.__dict__["x"]
    y = 1
    name = "thief"
def fields(p: Point, n: int):
    k = n * 3 + n * 5 - n * 7 + n * 11
    return p.x * 2 + k, p.y, p.name, p.x
def sums(points: list[Point], n: int):
    s = 0
    for p in points:
        for i in range(n):
            s += p.x * i + len(p.name)
    return s
def nested(o: Outer, n: int):
    s = 0
    for i in range(n):
        o.counter.hit(i)
        s += o.point.x + o.counter.hits
    return s, o.counter.hits, o.point.y
def put(p: Point, x: int):
    k = x * 3 + x * 5 - x * 7 + x * 11
    p.x = k
    return k
def unknown(o, n: int):
    k = n * 3 + n * 5 - n * 7 + n * 11
    return k, o.y, o.x
def show(f, *args):
    try:
        print(f(*args))
    except Exception as e:
        lines, t = [], e.__traceback__.tb_next
        while t:
            lines.append((t.tb_frame.f_code.co_name, t.tb_lineno))
            t = t.tb_next
        print(type(e).__name__, e, lines)
shadowed, stored = WithDict(5), WithDict(6, 7.5, "stored")
vars(shadowed)["x"] = "in the dict"
stored.other = 1
Named = collections.namedtuple("Named", "y x", defaults=[8])
points = [Point(1), Point(2, 3.5, "q"), Point("s", None, b"n"), shadowed, stored, Hidden(9), Point._make([1, 2, 3]), Point(1)._replace(x=4),
          tuple.__new__(Point, (1,)), tuple.__new__(Point, (1, 2, 3, 4)), Named(3), Thief(), None]
def all_of_them():
    for p in points:
        for turn in range(3):
            show(fields, p, turn)
            show(put, p, turn)
            show(unknown, p, turn)
            if isinstance(p, Point):
                show(p.total, turn)
    show(sums, points[:2], 3)
    show(sums, points[:6], 3)
    show(sums, points, 3)
    for turn in range(3):
        show(nested, Outer(Counter(), points[turn]), 3)
        show(nested, Outer(points[turn], Counter()), 3)
all_of_them()
x = Point.x
del Point.x
all_of_them()
Point.x = 7
all_of_them()
Point.x = property(lambda self: "a property")
all_of_them()
Point.x = Point.name
all_of_them()
Point.x = x
all_of_them()
`,
	// Names that a star import binds, or may bind.
	"star-import": `
import math, sys, types
source = types.ModuleType("source")
source.limit, source.scale, source.Kind = 10, (lambda x: x * 3), type("Kind", (), {"value": 4})
sys.modules["source"] = source
other = types.ModuleType("other")
other.helper, other.len, other.limit = (lambda x: ("helper of other", x)), (lambda x: "len of other"), 11
sys.modules["other"] = other
from source import *
from math import *
def helper(x):
    return "helper", x
class Local:
    def __init__(self, n: int):
        self.n = n
    def get(self):
        return self.n + limit
def uses(n: int):
    k = n * 2 + 1
    return k, limit + k, scale(k), Kind.value, Kind().value, floor(k / 2), len("abc"), helper(k), Local(k).get(), max(k, 2)
def missing(n: int):
    k = n * 2 + 1
    return k, nothing_has_this_name
def root(n: int):
    k = n * 2 + 1
    return k, math.sqrt(k)
print(uses(1), uses(2))
try:
    missing(1)
except NameError as e:
    print(e)
limit = 20
print(uses(1))
nothing_has_this_name = 5
print(missing(1))
from other import *
print(uses(1), uses(2))
del len, helper
try:
    uses(1)
except NameError as e:
    print(e)
helper = abs
print(uses(1))
third = types.ModuleType("third")
third.Local = type("Local", (), {"__init__": lambda self, n: setattr(self, "n", -n), "get": lambda self: ("a Local of third", self.n)})
sys.modules["third"] = third
from third import *
print(uses(1), uses(2))
fourth = types.ModuleType("fourth")
fourth.math = types.SimpleNamespace(sqrt=lambda x: ("a root of fourth", x))
sys.modules["fourth"] = fourth
print(root(4), root(12))
from fourth import *
print(root(4), root(12))
`,
	// Iterators and loops over anything.
	"iterators": `
def gen(n):
    for i in range(n):
        yield i, i * i
def pairs(n):
    t = 0
    for a, b in gen(n):
        t += a * b
    for i, x in enumerate("abc"):
        t += i
    for k, v in {1: 2, 3: 4}.items():
        t += k * v
    for x, y in zip([1, 2], (3.5, 4.5)):
        t += x * y
    for x in reversed([1, 2, 3]):
        t -= x
    for x in map(abs, [-1, -2]):
        t += x
    for x in {5}:
        t += x
    for x in b"ab":
        t += x
    return t
print(pairs(4))
def grows(n):
    items = [n]
    for x in items:
        if len(items) < 6:
            items.append(x + 1)
            print(items)
    return items
print(grows(1))
def anything(x, n):
    c = 0
    for y in x:
        for z in y:
            c += n
        else:
            c += 1
        if c > 20:
            break
    else:
        c = -c
    return c
print(anything([[1, 2], (3,), "abc", {4: 5}], 2), anything(["a" * 30, "b"], 1), anything([], 1), anything([range(3)] * 9, 2))
def truths(x, n: int):
    n *= 3
    if x:
        pass
    print(n)
    if not x or n > 5:
        ...
    return n
class Truth:
    def __bool__(self):
        print("asked")
        return True
print(truths(Truth(), 1), truths([], 2), truths("", 3))
def whiles(x, n):
    c = 0
    while x:
        c += x.pop() * n
        print(len(x), end=" ")
    return c
print(whiles([1, 2, 3], 2), whiles([], 1), whiles([1.5], 2))
def comps(n, seq):
    k = n * 2
    a = [x * k for x in seq if x]
    b = {x: k for x in seq}
    c = {x + k for x in range(n)}
    d = sum(x * n for x in seq)
    print(a, b, sorted(c), d)
    return k + d
print(comps(2, [1, 0, 3]), comps(3, (2.5,)))
`,
	// Comprehensions whose variable has the name of one that a function uses,
	// and with it the register of its cell.
	"captured": `
import sys
def function(x):
    g = lambda: x
    r = [x for x in "ab"]
    return x, g(), r
def condition(x):
    g = lambda: x
    return [x for x in range(5) if x % 2], {x: x for x in range(4) if x > 1}, {x for x in "a"}, x, g()
def nested(x):
    g = lambda: x
    return [[x for x in range(x)] for x in range(3)], [(x, [x for x in "a"]) for x in "bc"], x, g()
def two(x):
    g = lambda: x
    return [(x, y) for x in "ab" for y in [x + x]], [x for y in "ab" for x in y], x, g()
def own(x):
    r = [lambda: x for x in "ab"]
    return [f() for f in r], x
def both(x):
    g = lambda: x
    r = [lambda: x for x in "ab"]
    return [f() for f in r], x, g(), [x for x in "c"], x
def raises(x):
    g = lambda: x
    try:
        [1 // x for x in (1, 0)]
    except ZeroDivisionError:
        y = x, g()
    x = "new"
    return y, x, g()
def of_a_local(n: int) -> int:
    x = n * 2
    def g() -> int:
        return x
    total = sum([x for x in (1, 2, n)]) + len({x for x in (1, n)})
    return total + x + g()
def seen(x):
    g = lambda: x
    return [(sys._getframe().f_locals["x"], x) for x in "ab"], sys._getframe().f_locals["x"], x, g()
def written(x):
    g = lambda: x
    r = [(sys._getframe().f_locals.update({"x": x + "!"}), x)[1] for x in "ab"], x
    sys._getframe().f_locals["x"] = "new"
    return r, x, g()
def deleted(x):
    g = lambda: x
    del x
    r = [x for x in "ab"]
    for f in g, lambda: x:
        try:
            f()
        except NameError as e:
            r.append(str(e))
    return r
for i in range(5):
    print(function(i), condition("arg"), nested(i), two("arg"), own(i), both("arg"), raises(i), of_a_local(i), seen(i), written(i), deleted(i))
def around(x: int, n: int):
    g = lambda: x
    total = 0
    for i in range(n):
        total += x
        for y in [x * 2 for x in (i, i + 1)]:
            total += y + x
        x += len({x: i for x in "ab"})
        total += g()
    return total, x, g()
def around_raises(x: int, n: int):
    g = lambda: x
    bad = 0
    for i in range(n):
        try:
            [10 // x for x in (1, i % 5)]
        except ZeroDivisionError:
            bad += x + g()
        x += 1
    return bad, x, g()
def around_own(x: int, n: int):
    g = lambda: x
    total = 0
    for i in range(n):
        fs = [lambda: x for x in (i, i + 1)]
        total += fs[1]() * 2 + x + g()
        x += 1
    return total, x, g()
def around_written(x: int, n: int):
    g = lambda: x
    out = []
    for i in range(n):
        out.append([(sys._getframe().f_locals.update({"x": x + 1}), x)[1] for x in (i, 5)])
        sys._getframe().f_locals["x"] = x + i
        out.append(x + g())
    return out[-4:], x, g()
def around_deleted(n: int):
    x = 0
    g = lambda: x
    unbound = 0
    for i in range(n):
        x = i
        del x
        r = [x for x in (1, i)]
        try:
            unbound += g()
        except NameError:
            unbound += 1
    return unbound, r
def inside(x: int, n: int):
    g = lambda: x
    r = [x * 3 + g() for x in range(n)]
    d = {x: g() for x in range(n)}
    try:
        [n // (n - 1 - x) for x in range(n)]
    except ZeroDivisionError:
        x += 1
    return sum(r), len(d), d[n - 1], [x + 0.5 if x % 7 else str(x) for x in range(n)][-8:], x, g()
print(around(5, 40), around_raises(4, 40), around_own(2, 40), around_written(1, 40), around_deleted(40), inside(9, 40))
print(around(2.5, 40), around_raises(1.5, 40), around_own(2.5, 40), inside(1.5, 40))
`,
	// The same, where the code stops while the register has the variable of
	// the comprehension, or other code reads or writes it there, and where only
	// one of the paths that meet has the comprehension.
	"captured_stops": `
import sys
def poke(name, value):
    sys._getframe(1).f_locals[name] = value
def peek(name):
    return sys._getframe(1).f_locals.get(name, "none")
def overflow(x: int, big: int):
    g = lambda: x
    return [x * big for x in (1, 2, 3)], {x: x * big for x in (2, 3)}, x, g()
def nested(x: int, big: int):
    g = lambda: x
    return [[x * big for x in range(x)] + [x] for x in (1, 3)], x, g()
def two(x: int, y: int, big: int):
    g = lambda: (x, y)
    return [x * y * big for x in (1, 2) for y in (3, 4)], x, y, g()
def of_a_star(*x, big: int):
    g = lambda: x
    return [x * big for x in (1, 2)], x, g()
def deleted(x: int, big: int):
    g = lambda: x
    del x
    r = [x * big for x in (1, 2)]
    try:
        return r, x
    except NameError as e:
        return r, str(e)
def small(x: int, big: int) -> int:
    g = lambda: x
    r = [x * big for x in (1, 2)]
    return g() + x + r[1]
def calls(n: int, big: int):
    total = 0
    for i in range(n):
        total += small(i, big)
    return total
def finally_(x: int, zero: int):
    g = lambda: x
    try:
        try:
            return [1 // x for x in (1, zero)]
        finally:
            y = x, g()
    except ZeroDivisionError as e:
        return str(e), y, x, g()
def unbound(x: int):
    g = lambda: x
    try:
        return [y for y in (1, 2) if x for x in (3, 4)], g()
    except UnboundLocalError as e:
        return str(e), x, g()
class Left:
    def __init__(self, v):
        self.v = v
    def __add__(self, other):
        return self.v, other
    def __mul__(self, other):
        return self.v, other * 2
def operand(x: int, left: object, n: int):
    g = lambda: x
    total = 0
    for i in range(n):
        total += i * i
    return [left + x for x in (1, 2)], [left * x for x in (3, 4)], total, x, g()
def inside_locals(x: int):
    g = lambda: x
    return [locals()["x"] for x in (1, 2)], locals()["x"], g()
def peeked(x: int):
    g = lambda: x
    return [(peek("x"), x) for x in (1, 2)], [peek("x") for y in (1, 2) for x in range(y)], peek("x"), g()
def poked(x: int):
    g = lambda: x
    r = [(poke("x", x + 10), x)[1] for x in (1, 2)], x, g()
    poke("x", 50)
    return r, x, g()
def closure_after(x: int, c: bool):
    g = lambda: x
    r = None
    if c:
        r = [x for x in (1, 2)]
    h = lambda: x
    return r, h(), g()
def stop_after(x: int, c: bool, big: int):
    g = lambda: x
    r = None
    if c:
        r = [x for x in (1, 2)]
    t = big * big
    return r, t, x, g(), [x + 1 for x in (3, 4)], big * big * 2, x, g()
def in_a_loop(x: int, n: int, big: int):
    g = lambda: x
    r = []
    total = 0
    for i in range(n):
        if i % 2:
            r = [x + i for x in (1, 2)]
        h = lambda: x
        total += h() + big * i
    return r, total, x, g()
class Base:
    def name(self):
        return "Base", self.k
class Middle(Base):
    k = 3
    def attribute(self, others, big: int):
        g = lambda: self
        return [self.k * big for self in others], self.k, g() is self
    def supers(self, others):
        g = lambda: self
        return [super().name() for self in others], super().name(), g() is self
class Last(Middle):
    k = 5
big = 1 << 62
last = Last()
others = [Middle(), Last()]
def show(f, *args, **kwargs):
    try:
        r = f(*args, **kwargs)
    except Exception as e:
        r = repr(e)
    print(f.__name__, r)
for i in range(3):
    show(overflow, i, big)
    show(nested, i, big)
    show(two, i, 7, big)
    show(of_a_star, i, 2, big=big)
    show(deleted, i, big)
    show(calls, i + 2, big)
    show(finally_, i, 0)
    show(unbound, i + 1)
    show(operand, i, Left(9), 20)
    show(inside_locals, i)
    show(peeked, i)
    show(poked, i)
    show(last.attribute, others, big)
    show(last.supers, others)
    for c in True, False:
        show(closure_after, i, c)
        show(stop_after, i, c, big)
        show(stop_after, i, c, 3)
    show(in_a_loop, i, 6, 2)
    show(in_a_loop, i, 6, big)
`,
	// A local that is held in another way after a test, and that only the
	// frame has from then on.
	"tested": `
import types
def tested(p, n):
    s = 0
    for i in range(n):
        for j in range(n):
            s += i * j
    tz = p.get(0)
    p.update(a=n)
    if tz:
        return types.SimpleNamespace(this=s)
    return types.SimpleNamespace(that=s)
print(tested({0: True}, 30), tested({0: False}, 30), tested({0: None}, 30))
def raises(p, n):
    s = 0
    for i in range(n):
        for j in range(n):
            s += i * j
    tz = p.get(0)
    p.update(a=n)
    if tz:
        return types.SimpleNamespace(s)
    return s
for q in {0: True}, {0: None}:
    try:
        print(raises(q, 30))
    except TypeError as e:
        f = e.__traceback__.tb_next.tb_frame
        print(type(e).__name__, f.f_lineno, f.f_locals)
`,
	// Tests for None of what is no data: a class, a function, a module.
	"nones": `
import math
class C:
    pass
def helper(n):
    return n + 1
def straight(n: int):
    k = 0
    for i in range(n):
        k += i * 2
    if C is None:
        k = 2
    if helper is not None:
        k += 3
    if math is None or len is None:
        k += 5
    return k + (100 if C else 200) + (1000 if helper is None else 2000)
def looped(n: int):
    k = 0
    for i in range(n):
        if C is not None:
            k += i * 2
        if helper is None:
            k += 7
        elif math is not None and print is not None:
            k += helper(i)
        while C is None:
            k += 1
            break
        else:
            k += 11
    return k
print(straight(40), looped(40))
kept = C, helper
for name in "C", "helper":
    globals()[name] = None
    try:
        print(name, straight(40), looped(40))
    except TypeError as e:
        print(type(e).__name__, e, e.__traceback__.tb_next.tb_lineno)
C, helper = kept
print(straight(40), looped(40))
`,
}

// TestGenericPrograms runs genericPrograms with every function compiled, and
// again while a collector, signals, threads and switches of the thread disturb
// them; and as orochi-compile chooses.
func TestGenericPrograms(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a binary")
	}
	var programs []progrun.Program
	for name, src := range genericPrograms {
		programs = append(programs, progrun.Program{Name: name, Src: src})
	}
	for _, run := range []struct {
		every bool
		env   []string
	}{{true, nil}, {true, []string{"RT_DISTURB=all"}}, {false, nil}} {
		opts := scriptOptions(t, run.env)
		opts.Every = run.every
		results, err := progrun.Run(programs, opts)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range results {
			if r.Failure != progrun.Same {
				t.Errorf("%s (every: %t, %v): %s", r.Name, run.every, run.env, r.Explain())
			}
			if r.Entries == 0 {
				t.Errorf("%s: no compiled code ran", r.Name)
			}
			if run.every {
				t.Logf("%s: %d of %d functions, %d entries, %d stops", r.Name, r.Accepted, r.Functions, r.Entries, r.Stops)
			}
		}
	}
}
