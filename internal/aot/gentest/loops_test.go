package gentest_test

import (
	"testing"

	"github.com/i2y/orochi/internal/aot/gentest/progrun"
)

// loopPrograms are programs whose loops the interpreter enters while it runs
// the code around them.
var loopPrograms = map[string]string{
	// The variables of a module are read and written by other code while the
	// loop has them.
	"names": `
total = 0
count: int = 0
def bump():
    global total
    total += 1000
for i in range(50):
    total += i
    if i % 10 == 9:
        bump()
        count += 1
print(total, count, i)
total = 5
for i in range(30):
    total += 1
    if i == 20:
        globals()["total"] = "text"
        break
print(total, i)
value = 1
seen = []
for i in range(40):
    value += 1
    if i == 25:
        globals()["value"] = 2.5
    if i % 13 == 0:
        seen.append(value)
print(value, seen)
`,
	// The end of a loop leaves its variable as it is, also when the loop had no
	// item at all: the value is one from before it, of another type or none.
	"ends": `
def inner(rows):
    x, out = "before", []
    for row in rows:
        for x in row:
            pass
        out.append(x)
    return out, x
print(inner([[], [1, 2], [], (3,), []]))
def ranges(n):
    x, s = -1, 0
    for i in range(n):
        for x in range(i % 3):
            s += x
        s += x
        if i % 5 == 4:
            x = 100
    return s, x, i
print(ranges(20), ranges(1))
def types(n):
    x, out = 0.5, 0
    for i in range(n):
        for x in range(i - n + 2):
            out += 1
        out += x
    return out, x
print(types(1), types(10))
def none(n):
    s = 0
    for i in range(n):
        for x in range(i - 3):
            s += x
        try:
            s += x
        except NameError as e:
            s -= 1
    return s, i
print(none(3), none(9))
def items(rows, d):
    x, s = 7, 0
    for row in rows:
        try:
            x = row[1]
            x = d[x]
        except (IndexError, KeyError) as e:
            s += x
        for x in d.items():
            s += x[1]
        x = s
    return s, x
print(items([[1, 2], [3], [4, 5]], {2: 3, 6: 7}))
last = "none"
for i in range(30):
    for last in range(i % 4 - 1):
        pass
    if i % 7 == 0:
        print(i, last, end=" ")
print(last)
`,
	// A name goes away, comes back and has no value at first.
	"deleted": `
late = 0
for i in range(20):
    if i == 10:
        del late
    try:
        late += 1
    except NameError as e:
        print(i, e)
        late = 100
    if i > 5:
        after = i * 2
    else:
        first = i
print(late, after, first)
for i in range(12):
    x = i
    if i % 3 == 2:
        del x
    try:
        print(x, end=" ")
    except NameError as e:
        print(type(e).__name__, e)
`,
	// A signal handler at the end of a call whose result is for a local finds the
	// old value of it, also after it has raised, and the result replaces what the
	// handler writes there.
	"results": `
import signal, time
seen = set()
hits = 0
def handler(sig, frame):
    global hits
    if frame is None or frame.f_code not in codes or frame.f_lineno != frame.f_code.co_firstlineno + 4:
        return
    hits += 1
    seen.add(frame.f_locals["k"])
    if hits % 3 == 1:
        frame.f_locals["k"] = 1000
    elif hits % 3 == 2:
        raise ValueError
def plain(n):
    s = 0
    for i in range(n):
        k = -1
        k = abs(i - 5)
        s += k
    return s
def steps(n):
    s = 0
    for i in range(n):
        k = -1
        k = abs(i - 5)
        s += k
    yield s
def frame_of(e, code):
    tb = e.__traceback__
    while tb.tb_frame.f_code is not code:
        tb = tb.tb_next
    return tb.tb_frame
codes = [plain.__code__, steps.__code__]
def run(call, code):
    global hits
    hits, raised, wrong = 0, 0, set()
    end = time.monotonic() + 20
    while hits < 60 and time.monotonic() < end:
        try:
            r = call(20000)
            if r != 199890030:
                wrong.add(r)
        except ValueError as e:
            raised += 1
            seen.add(frame_of(e, code).f_locals["k"])
    print(hits >= 60, raised >= 20, wrong, seen)
if hasattr(signal, "setitimer"):
    signal.signal(signal.SIGALRM, handler)
    signal.setitimer(signal.ITIMER_REAL, 0.0003, 0.0003)
    run(plain, plain.__code__)
    run(lambda n: next(steps(n)), steps.__code__)
    signal.setitimer(signal.ITIMER_REAL, 0)
`,
	// Exceptions out of typed and of generic instructions, to handlers in the
	// loop, around it and in the caller.
	"handlers": `
import sys
def inside(items):
    out = []
    n = 0
    for x in items:
        n += 1
        try:
            out.append(100 // x)
        except ZeroDivisionError as e:
            out.append(str(e))
        except TypeError as e:
            out.append((n, type(e).__name__, e.__traceback__.tb_lineno))
        finally:
            n += 1
    return out, n
print(inside([1, 2, 0, 4, "a", 3.0, 0.0, 7]))
def around(items):
    n = 0
    try:
        for x in items:
            n += 1
            n += 10 // x
    except ZeroDivisionError:
        return n, sys.exc_info()[2].tb_lineno
    return n, None
print(around([1, 2, 5, 0, 1]), around([3, 4]))
def through(items):
    n = 0
    for x in items:
        n += 1
        n += items[n * x]
    return n
try:
    through([0, 0, 1, 5, 2])
except IndexError as e:
    tb = e.__traceback__.tb_next
    print(e, tb.tb_lineno, sorted(tb.tb_frame.f_locals.items()))
class Ctx:
    def __init__(self, log): self.log = log
    def __enter__(self): self.log.append("in"); return self
    def __exit__(self, t, v, tb): self.log.append(t and t.__name__); return t is KeyError
def withs(n):
    log = []
    s = 0
    for i in range(n):
        with Ctx(log):
            s += i
            if i == 3:
                raise KeyError(i)
            if i == 5:
                continue
            if i == 7:
                break
        s += 100
    return s, log
print(withs(10))
`,
	// Iterators that other code shares with the loop.
	"iterators": `
def shared(it, other):
    out = []
    n = 0
    for x in it:
        n += x
        if x % 4 == 0:
            out.append(next(other, None))
    return out, n
r = iter(range(20))
print(shared(r, r), next(r, "end"))
items = list(range(20))
it = iter(items)
print(shared(it, it), it.__length_hint__())
def grow(items):
    n = 0
    for x in items:
        n += 1
        if x < 6:
            items.append(x + 3)
    return n, items
print(grow([1, 2, 3, 4]))
def clear(items):
    n = 0
    for x in items:
        n += x
        if n > 5:
            items.clear()
    return n
print(clear([1, 2, 3, 4]))
top = iter(range(12))
for a in top:
    b = next(top)
    print(a, b, end="; ")
print(list(top))
`,
	// A loop that is left for good: nothing in the code reads its iterator any
	// more, but whoever else has it goes on from where the loop has come.
	"left": `
def until(it, most):
    n = 0
    for x in it:
        n += x * x
        if n > most:
            break
    return n
def first(it, most):
    n = 0
    for x in it:
        n += x * x
        if n > most:
            return x
    return None
def fails(it, most):
    n = 0
    for x in it:
        n += x * x
        if n > most:
            raise ValueError(x)
for make in range, lambda n: list(range(n)), lambda n: tuple(range(n)), lambda n: "0123456789" * n, lambda n: bytes(range(n)):
    for f in until, first, fails:
        it = iter(make(40))
        try:
            print(f(it, 500), next(it, "end"), it.__length_hint__())
            print(f(it, 5000), next(it, "end"), it.__length_hint__())
            print(f(it, 10 ** 9), next(it, "end"))
        except (TypeError, ValueError) as e:
            print(type(e), e, next(it, "end"), it.__length_hint__())
xs = [3, 1, 4, 1, 5, 9, 2, 6, 5, 3, 5]
it = iter(xs)
total = 0
for x in it:
    total += x
    if total > 20:
        break
print(total, x, list(it))
def nested(rows, stop):
    n = 0
    its = [iter(row) for row in rows]
    for it in its:
        for x in it:
            n += x
            if n % stop == 0:
                break
    return n, [list(it) for it in its]
print(nested([list(range(i, i + 9)) for i in range(6)], 7))
`,
	// Generators, whose frames compiled code cannot have, and closures, whose
	// cells the loop reads through the frame.
	"generators": `
def pairs(n):
    a = 0
    for i in range(n):
        a += i
        if a % 7 == 0:
            got = yield a
            if got:
                a += got
    return a
def drain(g):
    out = []
    x = next(g, None)
    while x is not None:
        out.append(x)
        try:
            x = g.send(len(out))
        except StopIteration as e:
            out.append(("end", e.value))
            break
    return out
print(drain(pairs(60)))
def quiet(n):
    s = 0
    for i in range(n):
        for j in range(i):
            s += i * j
    yield s
    for i in range(n):
        s -= i
    yield s
print(list(quiet(30)))
def counter():
    n = 0
    k = 1.5
    def add(m):
        nonlocal n, k
        for i in range(m):
            n += i
            k *= 1.01
        return n
    return add, lambda: (n, k)
add, get = counter()
print(add(10), add(20), get())
def cells(n):
    t = 0
    fs = []
    for i in range(n):
        t += i
        fs.append(lambda: (i, t))
    return [f() for f in fs][-2:]
print(cells(9))
async def co(n):
    s = 0
    for i in range(n):
        s += i
    return s
c = co(100)
try:
    c.send(None)
except StopIteration as e:
    print(e.value)
`,
	// Variables that a function inside has too: the loop reads and writes them,
	// and so does the inner function that it calls, with values of other types,
	// and del takes them away.
	"captured": `
def own(n):
    total = 0
    limit = n * 2
    for i in range(n):
        if i < limit:
            total += i * limit
    return total, (lambda: (total, limit))()
print(own(20))
def shared(n):
    total = 0
    seen = []
    def add(x):
        nonlocal total
        total += x
        seen.append(total)
        return total % 3
    s = 0
    for i in range(n):
        s += add(i)
        total += 1
        s += len(seen)
    return s, total, seen[-3:]
print(shared(25))
def turns(n):
    v = 1
    def change(i):
        nonlocal v
        v = "text" if i == 7 else None if i == 11 else 2.5 if i == 13 else i
    out = []
    for i in range(n):
        change(i)
        if v is None:
            out.append("none")
        elif isinstance(v, str):
            out.append(v + "!")
        else:
            out.append(v * 2)
    return out
print(turns(16))
def gone(n):
    v = 5
    def drop():
        nonlocal v
        del v
    s = 0
    try:
        for i in range(n):
            s += v
            if i == 6:
                drop()
    except NameError as e:
        return s, i, str(e)
    return s, (lambda: v)()
print(gone(5), gone(9))
def last(n):
    fs = []
    for i in range(n):
        k = i * i
        if i % 4 == 0:
            fs.append(lambda: i + k)
    return [f() for f in fs]
print(last(10))
def some(rows, most):
    n = 0
    for row in rows:
        if any(x > most for x in row):
            n += len(row)
        most += 1
    return n, most
print(some([[1, 2, 3], [9, 9], [4], [0]], 3))
def early(n):
    s = 0
    for i in range(n):
        if i > 2:
            s += late
        elif i == 2:
            late = 10
    return s, lambda: late
print(early(6)[0])
def unset(n):
    s = 0
    try:
        for i in range(n):
            s += i
            if i == 4:
                s += late
    except NameError as e:
        return s, str(e)
    late = 1
    return s, lambda: late
print(unset(3)[0], unset(8))
class Base:
    def step(self, i):
        return i
class Derived(Base):
    def step(self, i):
        return super().step(i) + 1
    def run(self, n):
        s = 0
        for i in range(n):
            s += super().step(i) * self.step(i)
        return s, __class__.__name__
print(Derived().run(12))
def deep(n):
    a = 1
    def mid(m):
        b = 2
        def low(k):
            nonlocal a, b
            for i in range(k):
                a += b
                b += i
            return a
        t = 0
        for i in range(m):
            t += low(i) + b
        return t, b
    r = 0
    for i in range(n):
        r += mid(i)[0] + a
    return r, a
print(deep(6))
`,
	// Other code reads and writes the locals of the loop's frame.
	"frames": `
import sys
def peek():
    f = sys._getframe(1)
    return dict((k, v) for k, v in f.f_locals.items() if type(v) in (int, float, str, bool)), f.f_lineno
def poke(**kw):
    sys._getframe(1).f_locals.update(kw)
def run(n):
    s = 0
    h = 0.5
    out = []
    for i in range(n):
        s += i
        h *= 2.0
        if i % 5 == 4:
            out.append(peek())
        if i == 6:
            poke(s=1000)
        if i == 9:
            poke(h="text")
        if i == 10:
            out.append(h)
            h = 1.0
    return s, h, out
print(run(17))
lines = []
def tracer(frame, event, arg):
    if frame.f_code.co_name == "traced":
        lines.append((event, frame.f_lineno - frame.f_code.co_firstlineno, frame.f_locals.get("i")))
    return tracer
def traced(n):
    s = 0
    for i in range(n):
        s += i
        if i == 3:
            sys.settrace(tracer)
            sys._getframe().f_trace = tracer
        if i == 6:
            sys.settrace(None)
            sys._getframe().f_trace = None
    return s
print(traced(12), lines)
`,
	// Values that change their types, ints that need more than 64 bits, and
	// values of several types where paths meet.
	"kinds": `
def mixed(items, flag):
    last = None
    s = 0
    for x in items:
        if flag:
            last = x
        elif s > 3:
            last = "many"
        else:
            last = 1.5
        s += 1
        if last is not None and s % 3 == 0:
            print(last, end=" ")
    return last, s
print(mixed([1, 2.5, "a", None, True, 3, 4], True), mixed([1] * 7, False))
def big(n):
    p = 1
    out = []
    for i in range(n):
        p *= 3
        if i % 16 == 15:
            out.append(p)
    return out
print(big(100))
def types(n):
    x = 1
    for i in range(n):
        if i == 4: x = x + 0.5
        elif i == 8: x = str(x)
        elif i == 12: x = [x]
        elif i == 16: x = 7
        elif i < 8 or i > 16: x = x + 1
    return x
print([types(n) for n in (3, 6, 10, 14, 25)])
def nested(rows):
    t = 0.0
    n = 0
    for row in rows:
        for x in row:
            for k in range(3):
                t += x * k
                n += 1
        if not row:
            n -= 100
    return t, n
print(nested([[1.0, 2.0], [], [3.5], (4.0, 5.0), [1, 2]]))
def containers(n):
    d = {}
    s = set()
    q = []
    for i in range(n):
        d[i % 5] = d.get(i % 5, 0) + i
        s.add(i // 3)
        q.append((i, str(i)))
        if i in s and i % 4 == 0:
            q.pop()
    return d, sorted(s), q[-3:], [k for k, v in d.items() if v % 2], f"{n:>4}"
print(containers(23))
def comps(n):
    out = 0
    for i in range(n):
        out += sum([i * j for j in range(3)])
        j = i
        out += len({k: j for k in range(i)})
    return out, j
print(comps(12))
`,
	// Iterators of strs, bytes and bytearrays, of the loop and inside it, that
	// other code sees or that end early.
	"text": `
def vowels(s: str) -> int:
    n = 0
    for c in s:
        if c in "aeiou":
            n += 1
    return n
print(vowels("the quick brown fox jumps over the lazy dog \u00e9\u3042" * 5))
def pairs(words: list[str]) -> dict[str, int]:
    out: dict[str, int] = {}
    for w in words:
        last = ""
        for c in w:
            if c == ".":
                break
            out[last + c] = out.get(last + c, 0) + 1
            last = c
    return out
print(pairs(["abab", "", "a.b", "\U0001f600ab", "abc"] * 4))
def total(b: bytes, more: bytearray) -> int:
    t = 0
    for x in b:
        for y in more:
            t += x * y
        if t > 100000:
            more.append(1)
    return t
print(total(bytes(range(60)), bytearray(b"abc")))
import sys
def look(s: str, b: bytes) -> list:
    out = []
    for c in s:
        for x in b:
            out.append((c, x))
            if x == 98:
                it = iter(c)
                out.append(next(it))
        out.append(sys._getframe().f_locals["c"])
    return out
print(look("xyz", b"abc") * 2)
text = "module level"
n = 0
for c in text * 4:
    n = n * 3 % 1009 + ord(c)
    for x in text.encode():
        n ^= x
print(n, c, x)
`,
	// Loops over the interpreter's iterators, which it enters at any item: of
	// dicts, sets and views, enumerate, zip and reversed, also of one that
	// other code has, or that changes.
	"steps": `
d = {"k%d" % i: i for i in range(30)}
xs = [i * 3 for i in range(25)]
ys = tuple(range(40))
n = 0
for k in d:
    n += len(k)
for v in d.values():
    n = n * 3 % 1000003 + v
for k, v in d.items():
    n += v * len(k)
for i, x in enumerate(xs):
    n = n * 5 % 1000003 + i * x
for i, x in enumerate(ys, 100):
    n += i - x
for x, y in zip(xs, ys):
    n = n * 7 % 1000003 + x * y
for x, y, z in zip(xs, ys, ys):
    n += x * y - z
for x in reversed(xs):
    n = n * 3 % 1000003 + x
for t in enumerate(xs):
    n += t[0] + t[1]
print(n)
s = {i * 7 for i in range(30)}
for x in s:
    n += x
print(n, k, v, i, x, y, z, t)
def shared(xs: list[int], ys: list[int]):
    e = enumerate(xs)
    out = 0
    for i, x in e:
        out += i * x
        if i % 5 == 4:
            j, y = next(e, (0, 0))
            out += 1000 * j + y
    q = zip(xs, ys)
    for x, y in q:
        out = out * 3 % 1000003 + x * y
        if x == 21:
            break
    return out, list(q), list(e)
print(shared(xs, xs[::-1]))
def grow(d: dict[str, int], at: int):
    n = 0
    try:
        for k, v in d.items():
            n += v
            if v == at:
                d["new"] = n
    except RuntimeError as e:
        return n, str(e)
    return n
print(grow(dict(d), 20), grow(dict(d), 99))
def nested(d: dict[str, int], xs: list[int]):
    n = 0
    for k, v in d.items():
        for i, x in enumerate(xs):
            n += i * x + v
        for x in reversed(xs):
            if x < v:
                break
            n -= 1
    return n
print(nested(d, xs))
mixed = {1: "a", "b": 2.5, None: (1, 2)}
for turn in range(12):
    for k, v in mixed.items():
        n += k == "b"
        w = v
print(n, w)
`,
	// Tests of which both ways lead to the next instruction.
	"sameway": `
def f(c: str | None, d):
    x = 0
    for i in range(30):
        if (c or 2.0): x = i
        if (d or "text"): x += 1
        while d or 1:
            break
    return x
class T:
    def __bool__(self):
        print("bool")
        return False
print(f("a", 1), f(None, None), f("", []), f("", T()))
`,
	// Items of arrays, and stores of values that they take and refuse.
	"arrays": `
from array import array
class Row(array):
    def __getitem__(self, i):
        return "row"
    def __setitem__(self, i, v):
        print("set", i, v)
def fill(a, xs, n):
    for i in range(n):
        a[i % len(a)] = xs[i % len(xs)]
        a[-1] = a[i % len(a)]
    return a
def total(a, n):
    t = 0
    for i in range(n):
        t += a[i % len(a)] * 2
    return t
def step(a, i, v):
    x = a[i]
    a[i] = v
    return x, a[i]
for code in "bBhHiIlLqQfd":
    a = array(code, range(1, 9))
    print(fill(a, [3, 4, 5], 30), total(a, 30))
    for v in [7, True, 1.5, 200, 2**31, -2**31 - 1, 2**63, "x", None]:
        for i in [0, -8, 8, -9, 2**70]:
            try:
                print(step(a, i, v), end=" ")
            except (TypeError, OverflowError, IndexError) as e:
                print(type(e).__name__, e, end=" ")
    print(a)
u = array("w", "text")
print(step(u, 1, "a"), step(u, -1, "b"), u)
print(step(Row("d", [1, 2]), 0, 5.5))
empty = array("d")
try:
    print(step(empty, 0, 1.0))
except IndexError as e:
    print(e)
view = memoryview(array("d", [1.0, 2.0]))
print(step(view.obj, 1, float("nan")), view[1])
`,
	// Loops that end in their first turn, whose variables nothing reads.
	"unread": `
def first(n: int) -> int:
    i = n
    while i > 0:
        i -= 1
        for j in range(0, 4, 2):
            break
        1
    return i
def second(xs: list, n: int):
    out = []
    while n > 0:
        n -= 1
        for x in xs:
            break
        for i, x in enumerate(xs):
            break
        for a, b in zip(xs, xs):
            break
        for c in "text":
            break
        for k in {"a": 1}.items():
            break
        y = n * 2
        out.append(n)
    return out, x, i, a, b, c, k
print(first(30), second([1, 2.5, "s"], 20))
for q in range(30):
    for w in range(q):
        break
    for z in [q, q]:
        break
print(q, w, z)
`,
	// The variables of a module through the dict of its globals: in the loop,
	// through a value of which nothing is known, in the functions that the
	// loop calls, and through an iterator.
	"globals": `
space: dict = globals()
total = 0
turns = 0
def same(v): return v
def peek() -> int:
    return space["total"]
def poke(n: int) -> None:
    space["total"] = n
def put(d: dict, key: str, n: int) -> int:
    old = d[key]
    d[key] = n
    return old
def has(d: dict, key: str) -> bool:
    return key in d
for i in range(40):
    total += i
    space["total"] = space["total"] + 1
    total += 2
print(total)
for i in range(40):
    total += peek() % 7
    poke(total + 3)
    total += 1
print(total)
for i in range(40):
    turns += 1
    total += put(space, "turns", i) + turns
print(total, turns)
hidden = same(space)
for i in range(40):
    total += i
    hidden["total"] = hidden["total"] - 1
    total += hidden["i"] + ("total" in hidden)
    total += put(hidden, "turns", total % 5) + turns
print(total, turns)
import sys
module = sys.modules[__name__]
module.total = total
def reads(m): return m.total
def stores(m, n):
    m.total = n
for i in range(30):
    total += i
    module.total = module.total + 1
    total += reads(module)% 11
    stores(module, total + 2)
    total += getattr(module, "turns") % 3
    setattr(module, "total", total + 5)
    turns += 1
print(total, turns)
def biggest(d):
    n = 0
    for key, x in d.items():
        if key == "total":
            n = x
    return n
for i in range(20):
    total += i
    turns += biggest(space) % 5
    for key, x in zip(space.keys(), space.values()):
        if key == "total" and x != total:
            print("old value", i, x, total)
        if len(key) > 50:
            break
    for j, (key, x) in enumerate(list(hidden.items())):
        turns += key == "total" and x == total
print(total, turns)
k = v = None
for i in range(20):
    total += i
    for k, v in same(space).items():
        if k == "total" and v != total:
            print("old value", i, v, total)
for i in range(20):
    total += has(space, "total") + len(space) * 0
    if i == 11:
        del space["turns"]
        space["turns"] = "gone"
print(total, turns)
`,
	// Operations on objects of which nothing is known, on values that they do
	// without other code and on those whose methods run.
	"unknown": `
class Num:
    def __init__(self, v): self.v = v
    def __add__(self, o): return Num(self.v + (o.v if isinstance(o, Num) else o))
    __radd__ = __add__
    def __lt__(self, o): return self.v < (o.v if isinstance(o, Num) else o)
    def __bool__(self): return self.v % 2 == 1
    def __getitem__(self, i): return self.v * i
    def __setitem__(self, i, x): self.v = i
    def __iter__(self): return iter([self.v, Num(self.v)])
    def __repr__(self): return f"Num({self.v})"
def work(rows, table, keys):
    out = []
    seen = set()
    acc = 0
    for r in rows:
        try:
            acc = acc + r
            if r < 5:
                out.append(acc)
            if r:
                out.append(table[r])
            table[r] = acc
        except (TypeError, IndexError, KeyError) as e:
            out.append(type(e).__name__)
        for k in keys:
            seen.add(k)
            out.append(k)
    return out, table, len(seen), acc
print(work([1, 2.5, True, 2**70, 3], [10, 20, 30, 40], (1, 2)))
print(work([1, 2, 3, 1, -1], [10, 20, 30, 40], "ab"))
print(work([1, 7, 2**64, 1.0, 9], {1: 2, 7: 3}, {1, 2}))
print(work([1, 2, 3], Num(5), Num(6)))
print(work([Num(1), Num(2)], {}, [1.0, 1, True]))
print(work(["a", 1], {}, []))
class P:
    kind = "class"
    def __init__(self, x): self.x = x
    def twice(self): return self.x + self.x
class Q(P):
    @property
    def y(self): return self.x * 3
    def twice(self): return self.x
class S:
    __slots__ = ("x", "twice")
def attrs(ps):
    out = []
    for p in ps:
        out.append(p.x)
        out.append(p.twice())
        try:
            out.append(p.y)
        except AttributeError as e:
            out.append(str(e))
        p.x = p.x + 1
        if len(out) == 30:
            P.twice = lambda self: "new"
    return out
s = S()
s.x, s.twice = 4, lambda: "slot"
o = P(1)
o.twice = lambda: "own"
print(attrs([P(1), Q(2), P(1.5), s, o, P("s")] * 4))
class Node:
    def __init__(self, value, next):
        self.value = value
        self.next = next
def chain(node, n):
    out = []
    for i in range(n):
        node.extra = i
        out.append(node.value)
        out.append(node.extra)
        del node.extra
        try:
            out.append(node.extra)
        except AttributeError as e:
            out.append(str(e))
        node = node.next
        if node is None:
            return out
    return out
print(chain(Node(1, Node(2.5, Node("s", Node(None, None)))), 9))
def follow(t: list[int], u: list, n: int):
    i = 0
    out = []
    for _ in range(n):
        i = t[i]
        out.append(i)
        j = u[i % 4]
        j = u[j] if isinstance(j, int) else j
        out.append(j)
    return out
print(follow([3, 0, 1, 2], [1, 2, "x", 0], 9))
try:
    print(follow([3, "one", 1, 1], [1, 2, "x", 0], 9))
except TypeError as e:
    print(e)
g = globals()
top = 0
def anything(v): return v
d = anything(g)
for i in range(30):
    top = top + i
    d["top"] = d["top"] * 2
    top += anything(1)
print(top)
it = iter([1, 2, 3, 4, 5, 6])
got = []
for a in it:
    got.append((a, next(it, None)))
print(got)
def shrink(xs, n):
    out = []
    for x in xs:
        out.append(x)
        if n and x % 3 == 0:
            xs.append(x + 1)
            n -= 1
        elif x == 5:
            xs.pop()
    return out
print(shrink([3, 6, 5, 9, 1], 4))
def grows(d):
    n = 0
    for k in d:
        n += 1
        if n == 3:
            d[object] = 1
    return n
try:
    print(grows({i: i for i in range(5)}))
except RuntimeError as e:
    print(e)
`,
	// Variables in cells: read and stored in a loop, by the functions in it,
	// and by functions made in it.
	"cells": `
def counter(n: int):
    total = 0
    def add(k: int) -> int:
        nonlocal total
        total += k
        return total
    s = 0
    for i in range(n):
        s += add(i) + total
        total -= 1
    return s, total
print(counter(50))
def makers(n: int) -> list:
    out = []
    for i in range(n):
        k = i * 2
        def f(x: int) -> int:
            return x + k + i
        out.append(f)
        k += f(1)
    return [f(j) for j, f in enumerate(out)]
print(makers(20))
def outer(n: int) -> int:
    base = 3
    def inner(m: int) -> int:
        t = 0
        for i in range(m):
            t += i * base
            if i == 7:
                t += sum(base + j for j in range(4))
        return t
    s = 0
    for i in range(n):
        base = i % 5
        s += inner(i)
    return s
print(outer(30))
def late(n: int):
    seen = []
    def get():
        return v
    for i in range(n):
        try:
            seen.append(get())
        except NameError as e:
            seen.append(type(e).__name__)
        if i == 3:
            v = i
        elif i == 9:
            v = "nine"
        elif i == 12:
            del v
    return seen
print(late(15))
`,
	// Module variables that the functions called in a loop read and store.
	"variables": `
import __main__ as me
count = 0
step = 1
kind = 0
seen = []
def bump(n: int) -> int:
    global count
    count = count + n * step
    return count
def read() -> int:
    return count * 2 + step
def twice(n: int) -> int:
    return bump(n) + bump(n) - read()
def turn(n: int) -> None:
    global kind
    kind = n if n % 7 else "seven"
t = 0
for i in range(40):
    count += 1
    t += bump(i)
    if i % 5 == 0:
        step = i // 5
    t += read() + count
print(t, count, step, i)
for i in range(30):
    count -= 3
    t += twice(i) - count
    me.count += 1
    t += me.count + count
print(t, count)
for i in range(30):
    turn(i)
    seen.append(kind)
    if i % 11 == 0:
        kind = i
print(seen, kind)
def inside(n: int) -> int:
    global count, step
    s = 0
    for i in range(n):
        count += i
        s += twice(i) + count
        step = i % 4
        s += read()
    return s
print(inside(50), count, step)
big = 1
g: dict = globals()
for i in range(30):
    big += i
    g["big"] = g["big"] * 2
    big += len(g) > 5
print(big, "big" in g)
def grow() -> None:
    global big
    big = big * 3
for i in range(60):
    grow()
    big += 1
print(big)
def fail(n: int) -> int:
    global count
    count = n
    return 10 // (n - 25)
try:
    for i in range(50):
        count += 100
        t += fail(i) + count
except ZeroDivisionError:
    print(t, count, i)
`,
	// Functions that only loops call, by the values of names with several
	// assignments, and that stop.
	"rebound": `
def wide():
    v = 2 ** 70
    return v
def add(a: int, b: int) -> int:
    return a + b
def product(a, b):
    return a * b
def swap():
    global wide, add, product
    wide, add, product = add, product, wide
total = 0
for i in range(20):
    total += wide() % 1000
    total += add(2**63 - 10 + i, i) % 1000
    try:
        total += product(i, None if i % 7 == 3 else i)
    except TypeError as e:
        print(i, e, e.__traceback__.tb_next.tb_frame.f_code.co_name, e.__traceback__.tb_next.tb_frame.f_locals)
print(total)
swap()
for i in range(20):
    total += wide(2**63 - 10 + i, i) % 1000
    total += add(2**40 + i, 2**40) % 1000
    total += product() % 1000
print(total)
`,
	// Names that a class body, exec and functions with other globals have.
	"scopes": `
class Body:
    s = 0
    for i in range(20):
        s += i
    n = [i for i in range(3)]
print(Body.s, Body.i, Body.n)
code = """
s = 0
for i in range(25):
    s += i
"""
env = {}
exec(code, env)
print(env["s"], env["i"])
exec(code, {}, env)
print(env["s"], env["i"])
def f(n):
    s = 0
    for i in range(n):
        s += factor
    return s
factor = 3
print(f(20))
g = type(f)(f.__code__, {"factor": 2.5, "range": range})
print(g(20), f(4))
factor = "x"
try:
    f(3)
except TypeError as e:
    print(e)
factor = 2
print(f(10))
import builtins
def lens(items):
    n = 0
    for x in items:
        n += len(x)
    return n
print(lens(["a", "bb", ""]))
old = builtins.len
builtins.len = lambda x: 10
print(lens(["a", "bb", ""]))
builtins.len = old
print(lens(["a", "bb", ""]))
len = lambda x: 7
print(lens(["a", "bb", ""]))
`,
}

// TestLoopPrograms runs loopPrograms, and again while a collector, signals,
// threads and switches of the thread disturb them.
func TestLoopPrograms(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a binary")
	}
	var programs []progrun.Program
	for name, src := range loopPrograms {
		programs = append(programs, progrun.Program{Name: name, Src: src})
	}
	for _, env := range [][]string{nil, {"RT_DISTURB=all"}} {
		for _, r := range runScripts(t, programs, env...) {
			if r.Failure != progrun.Same {
				t.Errorf("%s (%v): %s", r.Name, env, r.Explain())
			}
			if r.Entries == 0 {
				t.Errorf("%s: no compiled code ran", r.Name)
			}
		}
	}
}
