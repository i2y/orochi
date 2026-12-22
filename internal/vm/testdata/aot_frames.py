# What a program can see of its frames while they run: the frames, their
# lines and variables, events of trace functions and of sys.monitoring, the
# code objects, the moment of finalizers and warnings, the order of
# exceptions. Every part runs a loop at the module level and in functions and
# generators.
import dis
import gc
import marshal
import signal
import sys
import threading
import traceback
import types
import warnings
import weakref


def where(depth=1, n=6):
    """The callers, with their lines and positions."""
    out = []
    f = sys._getframe(depth)
    while f is not None and len(out) < n:
        co = f.f_code
        out.append((co.co_name, f.f_lineno, list(co.co_positions())[f.f_lasti // 2]))
        f = f.f_back
    return out


def shown(d):
    return {k: v for k, v in d.items() if not k.startswith("__") and type(v) in (int, str, list, tuple, type(None))}


# ---- lines and variables of the callers
def lines(n):
    total = 0
    for i in range(n):
        for j in (i,
                  i + 1):
            total += j
            if i == j:
                print("lines", where(), sorted(shown(sys._getframe().f_locals).items()))
        else:
            total -= 1
    return total


def gen_lines(n):
    for i in range(n):
        x = yield i, where()
        if x:
            print("sent", x, sys._getframe().f_locals)


print(lines(3))
g = gen_lines(4)
for item in g:
    print(item, g.gi_frame.f_lineno, g.gi_frame.f_locals, g.gi_running, g.gi_suspended)
    if item[0] == 1:
        print(g.send("s"), g.gi_yieldfrom)
print(g.gi_frame)
for i in range(3):
    if i == 1:
        print("module", where(), i)


# ---- f_locals written by a function that the loop calls
def poke(name, value, depth=1):
    sys._getframe(depth).f_locals[name] = value


def poked(n):
    i = total = 0
    while i < n:
        total += i
        i += 1
        if i == 3:
            poke("i", 7)
        if i == 9:
            poke("total", "x")
            total += "y"
            poke("n", 0)
    return i, total, n


def poked_for(n):
    seen = []
    for i in range(n):
        poke("i", i * 10)
        seen.append(i)
        poke("extra", i)
        seen.append(sys._getframe().f_locals.get("extra"))
    return seen


def poked_cell(n):
    c = 0

    def inner():
        return c
    for i in range(n):
        poke("c", i + 100)
        c += inner()
    return c, inner()


print(poked(12), poked_for(3), poked_cell(3))
for i in range(4):
    if i == 1:
        poke("i", 50)
        globals()["new_name"] = i
    if i == 2:
        print(new_name, i)
        del new_name


# ---- trace and profile functions that come and go while a loop runs
events = []


def tracer(frame, event, arg):
    if frame.f_code.co_filename != __file__ or frame.f_code.co_name in ("start", "stop", "where"):
        return None
    events.append((event, frame.f_code.co_name, frame.f_lineno, arg if type(arg) in (int, type(None)) else type(arg).__name__))
    return tracer


def start(kind):
    if kind == "trace":
        sys._getframe(1).f_trace = tracer
        sys.settrace(tracer)
    else:
        sys.setprofile(tracer)


def stop():
    sys.settrace(None)
    sys._getframe(1).f_trace = None
    sys.setprofile(None)


def leaf(x):
    return x + 1


def traced(kind, n):
    out = 0
    for i in range(n):
        out = leaf(out)
        if i == 2:
            start(kind)
        try:
            if i % 2:
                raise KeyError(i)
        except KeyError as e:
            out += len(e.args)
        if i == 5:
            stop()
    return out


for kind in "trace", "profile":
    for f in traced, lambda kind, n: [leaf(x) for x in range(n) if x != 1 or start(kind)] + [stop()]:
        events.clear()
        print(kind, f(kind, 8))
        stop()
        print(events)
events.clear()
for i in range(6):
    leaf(i)
    if i == 2:
        start("trace")
    if i == 4:
        stop()
print(events)


# A trace function that jumps.
def jumping(frame, event, arg):
    if event == "line" and frame.f_code.co_name == "jumped" and frame.f_locals.get("i") == 2 and frame.f_locals["n"]:
        frame.f_locals["n"] = 0
        frame.f_lineno = frame.f_code.co_firstlineno + 6
    return jumping


def jumped(n):
    out = []
    for i in range(5):
        if i == 1:
            sys.settrace(jumping); sys._getframe().f_trace = jumping
        out.append(i)
        out.append(-i)
        out.append(i * 2)
    sys.settrace(None)
    return out


print(jumped(5))


# ---- sys.monitoring turned on and off by what the loop calls
def monitored(n):
    m = sys.monitoring
    seen = []
    tool = 3
    m.use_tool_id(tool, "test")
    codes = {}

    def note(what):
        def f(code, *args):
            if code.co_name == "watched":
                seen.append((what, *[a if type(a) is int else type(a).__name__ for a in args]))
        return f
    for name in "LINE", "JUMP", "BRANCH_LEFT", "BRANCH_RIGHT", "PY_START", "PY_RETURN", "CALL", "RAISE", "EXCEPTION_HANDLED":
        codes[name] = m.register_callback(tool, getattr(m.events, name), note(name))

    def switch(on):
        m.set_events(tool, (m.events.LINE | m.events.JUMP | m.events.PY_RETURN | m.events.RAISE | m.events.CALL) if on else 0)

    def watched(n):
        t = 0
        for i in range(n):
            if i == 2:
                switch(True)
            t += leaf(i)
            if i == 4:
                switch(False)
        return t
    print(watched(n), len(seen))
    print(seen)
    m.free_tool_id(tool)


monitored(7)


# ---- the code object of the running loop
def own_code(n):
    co = sys._getframe().f_code
    out = set()
    for i in range(n):
        ops = [(x.opname, x.arg) for x in dis.get_instructions(co)]
        out.add((co.co_code, hash(co) == hash(co.replace()), co == co.replace(), marshal.loads(marshal.dumps(co)) == co, "JUMP_BACKWARD" in dict(ops)))
    return len(out), [x[1:] for x in out], len(dis.Bytecode(own_code).dis()) > 100


print(own_code(4), own_code(4))


# ---- warnings and finalizers at their moment
async def coro():
    pass


def discarded(n):
    for i in range(n):
        coro()
        print("after", i)
        c = coro()
        c.close()


warnings.simplefilter("always")
warnings.showwarning = lambda message, *args: print("warning:", message, args[2])
discarded(2)
for i in range(2):
    coro()
    print("module after", i)


def warned(n):
    for i in range(n):
        warnings.warn("here", stacklevel=2)


for i in range(2):
    warned(2)


class Node:
    pass


def dropped(n):
    alive = []
    for i in range(n):
        x = Node()
        x.me = x
        alive.append(weakref.ref(x))
        x = None
        if i == n - 1:
            gc.collect()
    return [r() is None for r in alive]


print(dropped(4))


# ---- exceptions and their context
def handlers(n):
    log = []
    try:
        raise ValueError("outer")
    except ValueError:
        for i in range(n):
            log.append(repr(sys.exception()))
            try:
                try:
                    if i % 3 == 0:
                        [][i]
                    elif i % 3 == 1:
                        raise KeyError(i) from None
                    else:
                        continue
                except IndexError as e:
                    log.append(repr(e.__context__))
                    raise RuntimeError(i)
                finally:
                    log.append(("finally", i, repr(sys.exception())))
            except Exception as e:
                log.append((repr(e), repr(e.__context__), repr(e.__cause__), e.__suppress_context__))
                log.append([f.lineno for f in traceback.extract_tb(e.__traceback__)])
            else:
                log.append("else")
        else:
            log.append(repr(sys.exception()))
    log.append(repr(sys.exception()))
    return log


for line in handlers(5):
    print(line)


def groups(n):
    out = []
    for i in range(n):
        try:
            raise ExceptionGroup("g", [ValueError(i), TypeError(i), OSError(i)][:i + 1])
        except* ValueError as e:
            out.append(("v", e.exceptions))
        except* TypeError as e:
            out.append(("t", e.exceptions))
            if i == 2:
                try:
                    raise
                except ExceptionGroup as again:
                    out.append(repr(again))
    return out


try:
    groups(3)
except ExceptionGroup as e:
    print(repr(e), traceback.extract_tb(e.__traceback__)[-1].lineno)


class Manager:
    def __init__(self, log, swallow): self.log, self.swallow = log, swallow
    def __enter__(self): self.log.append("enter"); return self
    def __exit__(self, t, v, tb): self.log.append(("exit", t and t.__name__, tb and tb.tb_lineno)); return self.swallow


def managed(n):
    log = []
    for i in range(n):
        with Manager(log, True) as a, Manager(log, i % 2) as b:
            if i == 1:
                continue
            if i == 3:
                break
            log.append(10 // (i - 2))
        log.append("next")
    else:
        log.append("never")
    return log


print(managed(5))


# ---- the depth at which recursion ends
def deep(n, how):
    try:
        for _ in range(1):
            if how == "call":
                return deep(n + 1, how)
            if how == "map":
                return next(map(deep, [n + 1], [how]))
            if how == "sort":
                return sorted([n + 1], key=lambda x: deep(x, how)) and len(str(n))
            if how == "gen":
                return next(deep(n + 1, how) for _ in "a")
            if how == "prop":
                return Deep(n + 1).value
            if how == "item":
                return Deep(n + 1)["x"]
            if how == "class":
                return Deeper(n + 1).n
    except RecursionError as e:
        return n, str(e)


class Deep:
    def __init__(self, n): self.n = n
    @property
    def value(self): return deep(self.n, "prop")
    def __getitem__(self, key): return deep(self.n, "item")


class Deeper:
    def __init__(self, n): self.n = deep(n, "class")


limit = sys.getrecursionlimit()
sys.setrecursionlimit(80)
for how in "call", "map", "gen", "prop", "item":
    print(how, deep(0, how))
print(deep(0, "class")[1])  # CPython counts a frame of its own for __init__
sys.setrecursionlimit(limit)


# ---- signals and threads
def signalled(n):
    got = []
    signal.signal(signal.SIGUSR1, lambda sig, frame: got.append((frame.f_code.co_name, frame.f_locals["i"])))
    for i in range(n):
        if i % 2:
            signal.raise_signal(signal.SIGUSR1)
    signal.signal(signal.SIGUSR1, signal.SIG_DFL)
    return got


print(signalled(5))


def handler_raises(n):
    def handler(sig, frame): raise TimeoutError(frame.f_locals["i"])
    signal.signal(signal.SIGUSR1, handler)
    out = []
    for i in range(n):
        try:
            if i == 2:
                signal.raise_signal(signal.SIGUSR1)
            out.append(i)
        except TimeoutError as e:
            out.append(repr(e))
    signal.signal(signal.SIGUSR1, signal.SIG_DFL)
    return out


print(handler_raises(4))


def worker(n, out):
    t = 0
    for i in range(n):
        t += i
    out.append(t)


interval = sys.getswitchinterval()
sys.setswitchinterval(1e-5)
results = []
threads = [threading.Thread(target=worker, args=(20000, results)) for _ in range(4)]
for t in threads:
    t.start()
frames = sys._current_frames()
print(threading.get_ident() in frames)
for t in threads:
    t.join()
sys.setswitchinterval(interval)
print(results)


# ---- a generator that is closed, thrown into and dropped inside its loop
def resumed(log):
    for i in range(10):
        try:
            got = yield i
            log.append(got)
        except KeyError as e:
            log.append(("caught", e.args, where(n=1)))
        except GeneratorExit:
            log.append(("exit", i))
            raise
        finally:
            log.append("finally")


log = []
g = resumed(log)
print(next(g), g.send(1), g.throw(KeyError("k")), g.close(), log)
log.clear()
g = resumed(log)
next(g)
del g
gc.collect()
print(log)
print(list(zip(range(3), resumed([]))))


# ---- instructions that stand in loops of code of other kinds
class AIter:
    def __init__(self, n): self.n = n
    def __aiter__(self): return self
    async def __anext__(self):
        if self.n == 0:
            raise StopAsyncIteration
        self.n -= 1
        return self.n


class AManager:
    def __init__(self, log): self.log = log
    async def __aenter__(self): self.log.append("aenter"); return 5
    async def __aexit__(self, *args): self.log.append(("aexit", args[0])); return True


async def coroutine(n):
    log = []
    for i in range(n):
        async for x in AIter(i):
            log.append(x)
        else:
            log.append("else")
        async with AManager(log) as five:
            log.append(five)
            if i == 1:
                raise KeyError(i)
        log.append([y async for y in AIter(i)])
    return log


def answered(i):
    got = yield i
    return got, "returned"


def delegating(n):
    for i in range(n):
        r = yield from range(i)
        r = yield from answered(r)
        yield r
    r = yield from resumed([])


def run(coro):
    try:
        coro.send(None)
    except StopIteration as e:
        return e.value


def classes(n):
    out = []
    free = 1
    for i in range(n):
        class Body:
            total = 0
            for j in range(3):
                total += free + j
                locals()["free"] = j
            here: int = total
            inner = [free for _ in "ab"]
        out.append((Body.total, Body.free, Body.inner, Body.__annotations__, free))
        free += i
    return out


def sliced(xs, n):
    for i in range(n):
        xs[i:] = xs[i:]
        xs[i:i + 1] = [i, i]
        xs[:-i] += xs[i:]
        del xs[i:i + 2]
    return xs, +n, +len(xs), [not not x for x in xs]


print(run(coroutine(3)))
g = delegating(3)
print(next(g), g.send(1), next(g), next(g), g.send(2), next(g), next(g), next(g), next(g), next(g), g.throw(KeyError("d")), g.send(3))
g.close()
print(classes(3), sliced([5, 6, 7, 8], 3))
annotated = {}
exec("""from __future__ import annotations
for i in range(2):
    x: int = i
    y: undefined
    class A:
        z: also_undefined = i
print(__annotations__, A.__annotations__, x)
""", annotated)
exec("""for i in range(3):
    if i: z: int = i
    y: int
print(__annotate__(1), z)
""", {})
type_params = []
for i in range(1, 3):
    def generic[T: int, *Ts, **P](x: T, *args: Ts) -> T: return x
    class Generic[T = str]: attr: T
    type Alias[T] = list[T]
    type_params.append((generic.__type_params__, Generic.__type_params__, Alias.__value__, generic(i)))
print(type_params)
print([t"{i!r:>{i}}" for i in range(2)][1].interpolations)


# ---- a loop whose iterator others use too, and one that changes its list
def shared(n):
    it = iter(range(n))
    out = []
    for x in it:
        out.append((x, next(it, None)))
        if x == 4:
            it.__setstate__(8)
    return out


def growing():
    xs, out = [1, 2, 3], []
    for x in xs:
        out.append(x)
        if len(xs) < 6:
            xs.append(x * 10)
        elif x == 10:
            del xs[:4]
    return out, xs


def changing():
    d = dict.fromkeys(range(5))
    try:
        for k in d:
            if k == 3:
                d["new"] = 1
    except RuntimeError as e:
        return str(e), k


print(shared(12), growing(), changing())


def slow_names(n):
    global counted
    counted = 0
    for i in range(n):
        counted += i
        if i == 2:
            del counted
            try:
                counted
            except NameError as e:
                print(e)
            counted = 10
        import math as m, os.path
        from os import path as p, sep
        assert p is os.path, "message"
    return counted, m.pi > 3, sep


print(slow_names(5))
