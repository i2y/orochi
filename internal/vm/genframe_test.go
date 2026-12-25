package vm

import (
	"reflect"
	"testing"
	"unsafe"
)

// TestGenFramesWaitEmpty: a frame that waits for the next generator keeps
// nothing that a program can miss, and has nothing in it that the generator does
// not expect. A collection drops all of them.
func TestGenFramesWaitEmpty(t *testing.T) {
	g := newGILTest(t)
	if err := g.run(g.ts, `
import sys
sys.set_coroutine_origin_tracking_depth(2)
class Big: pass
async def leaf(x, *args, k=3):
    y = [x]; z = {'a': y}
    def f(): return y
    return f() + [k]
async def cleaned(x):
    try: return await leaf(x)
    finally: x = None
async def handles(x):
    try: raise KeyError(x)
    except KeyError as e: return await leaf(e)
async def deep(n, x):
    if n == 0: return await leaf(x) + await cleaned(x) + await handles(x)
    return await deep(n - 1, x)
async def many():
    for i in range(20): await deep(i, Big())
def drive(c):
    try: c.send(None)
    except StopIteration: pass
drive(many())
sys.set_coroutine_origin_tracking_depth(0)
drive(many())
def gen(n, x, k=2):
    y = [x, k]
    if n: yield from gen(n - 1, y)
    for i in range(n): yield i, lambda: y
def loops():
    for n in range(12):
        for x in gen(n, Big()): pass
        for x in (i for i in (n, n)): pass
loops()
`); err != "" {
		t.Fatal(err)
	}
	found := 0
	for size := range g.ts.genFree {
		free := &g.ts.genFree[size]
		for i, f := range free.frames {
			if i >= free.n {
				if f != nil {
					t.Errorf("size %d: an entry behind the last", size)
				}
				continue
			}
			found++
			for r, v := range f.localsplus[:cap(f.localsplus)] {
				if !v.IsNULL() {
					t.Errorf("size %d: register %d is not NULL", size, r)
				}
			}
			if int(genSizeOf[cap(f.localsplus)]) != size || int(f.genSize) != size+1 {
				t.Errorf("size %d: %d registers, genSize %d", size, cap(f.localsplus), f.genSize)
			}
			want := genFrame{}
			want.localsplus, want.genSize, want.instrPtr = f.localsplus, f.genSize, f.instrPtr
			if !reflect.DeepEqual(*f, want) {
				t.Errorf("size %d: %+v", size, *f)
			}
		}
	}
	if found < 10 && !framestressBuild { // whose sweeps drop them
		t.Errorf("%d frames wait", found)
	}
	if err := g.run(g.ts, "import gc; gc.collect()"); err != "" {
		t.Fatal(err)
	}
	for size := range g.ts.genFree {
		if n := g.ts.genFree[size].n; n != 0 {
			t.Errorf("size %d: %d frames wait after a collection", size, n)
		}
	}
}

// TestAwaitedCoroutineReuse: a coroutine that a program got hold of while
// another one awaited it stays what it was, whatever is awaited after it.
func TestAwaitedCoroutineReuse(t *testing.T) {
	checkSameAsCPython(t, `
import asyncio, functools, gc, inspect, sys, threading, types, weakref

@types.coroutine
def pause(value=None):
    return (yield value)

async def leaf(a, b=2, *args, **kw):
    x = await pause(a)
    return [a, b, args, sorted(kw), x]

async def other(*args):
    local = [args]
    await pause("other")
    return local

async def quick(n): return n
async def many(n=40):
    total = 0
    for i in range(n):
        total += await quick(i)
        total += len(await deep(i % 7))
    return total
async def deep(n): return [n] if n == 0 else [n] + await deep(n - 1)

def drive(coro, value="sent"):
    out = []
    try:
        x = coro.send(None)
        while True:
            out.append(x)
            x = coro.send(value)
    except StopIteration as e:
        out.append(("returned", e.value))
    return out

def show(what, c):
    print(what, c.__name__, c.__qualname__, c.cr_code.co_name, inspect.getcoroutinestate(c), c.cr_frame, c.cr_await)
    try:
        c.send(None)
    except RuntimeError as e:
        print("  ", e)

print(drive(many()), drive(many()))
print(drive(leaf(1, 5, 6, z=1)), drive(other(1, 2)))

# cr_await
async def outer(): return await leaf("a", c=3)
o = outer(); print(o.send(None)); held = o.cr_await
print(inspect.getcoroutinestate(held), held.cr_frame.f_locals["a"])
print(drive(many())); print(drive(o)); print(drive(many()), drive(other(3)))
show("cr_await", held)

# the awaitable of a generator based coroutine and of an async generator
@types.coroutine
def gen_outer(): return (yield from leaf("g"))
g = gen_outer(); g.send(None); held = g.gi_yieldfrom; drive(g); drive(many()); show("gi_yieldfrom", held)
async def agen():
    yield await leaf("ag")
ag = agen(); step = ag.asend(None); step.send(None); held = ag.ag_await
try: step.send(1)
except StopIteration as e: print(e.value)
drive(many()); show("ag_await", held)

# a weak reference to it
o = outer(); o.send(None); w = weakref.ref(o.cr_await); drive(o); drive(many()); gc.collect(); print(w())

# gc
o = outer(); o.send(None)
held = [r for r in gc.get_referents(o) if inspect.iscoroutine(r)]
print(len(held)); drive(o); drive(many())
for h in held: show("get_referents", h)

# frame objects and tracebacks
frames = []
async def shows(n):
    frames.append(sys._getframe())
    n += await quick(1)
    return n
async def calls_shows(): return [await shows(i) for i in range(3)]
print(drive(calls_shows())); drive(many())
print([f.f_locals for f in frames], [f.f_code.co_name for f in frames])
errors = []
async def fails(n):
    v = "value %d" % n
    try: 1 / 0
    except ZeroDivisionError as e: errors.append(e)
    return n
async def calls_fails(): return [await fails(i) for i in range(3)]
print(drive(calls_fails())); drive(many())
print([e.__traceback__.tb_frame.f_locals.get("v") for e in errors])

# a call that keeps the coroutine
cached = functools.lru_cache(leaf)
async def twice():
    a = await cached(1)
    try: b = await cached(1)
    except RuntimeError as e: b = str(e)
    return a, b
print(drive(twice()))
class Keeps:
    def __init__(self): self.kept = []
    def __call__(self, n):
        self.kept.append(quick(n)); return self.kept[-1]
class Meth:
    async def __call__(self, n): return await quick(n) + 1
    async def meth(self, n): return await quick(n) + 2
    async def __aenter__(self): return await quick("enter")
    async def __aexit__(self, *a): return await quick(a[0])
keeps = Keeps()
async def calls(m):
    r = [await keeps(i) for i in range(3)]
    r += [await m(i) for i in range(3)] + [await m.meth(i) for i in range(3)]
    f = m.meth
    r += [await f(1), await f(*[2]), await f(**{"n": 3}), await functools.partial(m, 5)()]
    async with m as e: r.append(e)
    return r
print(drive(calls(Meth()))); drive(many())
for k in keeps.kept: show("kept", k)

# variables
async def names():
    c = quick(1); r = await c; d = (e := quick(2)); r += await d
    return r, c, d, e
r, *cs = drive(names())[-1][1]; drive(many()); print(r)
for c in cs: show("variable", c)

# registered for finalization, with collections between
log = []
async def cleanup(n):
    try: return await pause(n)
    finally: log.append(n)
async def nested(n):
    async with Meth():
        try: r = await cleanup(n)
        finally: gc.collect()
        return r, await cleanup(n + 1)
print(drive(nested(1)), log)
a, b = nested(10), nested(20)
a.send(None); b.send(None); gc.collect(); a.send(1); b.send(2); print(drive(a), drive(b), log)
c = nested(30); c.send(None); c.close(); print(log)
drive(many()); c = nested(40); c.send(None); del c; gc.collect(); print(log[-1])

# a coroutine that starts anew is as new: its exception state, its name
async def handling():
    try: raise KeyError(1)
    except KeyError: return await inside()
async def inside(): return repr(sys.exception())
async def plain(): return repr(sys.exception())
async def both(): return await handling(), await plain(), await inside()
print(drive(both()), drive(both()))
async def renamed():
    c = sys._getframe().f_generator; c.__name__ = "new name"; return c
async def asks(): return await renamed(), await renamed()
x = drive(asks())[-1][1]; drive(many())
for c in x: show("f_generator", c)
print(drive(asks())[-1][1][0].__name__, renamed.__name__)

# tasks and threads
async def work(n):
    for i in range(5):
        await asyncio.sleep(0); n += await quick(i) + len(await deep(i))
    return n
async def main(): return await asyncio.gather(*(work(i) for i in range(30)))
print(asyncio.run(main()))
res = []
ts = [threading.Thread(target=lambda: res.append(asyncio.run(main()))) for _ in range(3)]
for t in ts: t.start()
for t in ts: t.join()
print(res[0] == res[1] == res[2], len(res))

# another thread, and the call graph of asyncio, look at the frames
def names_of(frame):
    out = []
    while frame: out.append(frame.f_code.co_name); frame = frame.f_back
    return out
seen = {}
go, looked = threading.Event(), threading.Event()
async def waits(n):
    if n: return await waits(n - 1) + await quick(n)
    go.set(); looked.wait(); return 0
async def waiting(): return await waits(3)
def body(): seen["result"] = drive(waiting()); seen["again"] = drive(many())
t = threading.Thread(target=body); t.start(); go.wait()
f = sys._current_frames()[t.ident]
while f.f_code.co_name != "waits": f = f.f_back
other_frames = [f, f.f_back, f.f_back.f_back]; gens = [f.f_generator for f in other_frames]
print(names_of(f)); looked.set(); t.join(); drive(many())
print(seen, [f.f_locals for f in other_frames])
for g in gens: show("_current_frames", g)
def clears(f):
    try: print("clear", f.clear(), f.f_locals)
    except RuntimeError as e: print("clear", e)
class Clears:
    async def __call__(self, n):
        clears(sys._getframe()); return await quick(n)
async def cleared(): return await Clears()(1), await Clears()(2)
print(drive(cleared()))
o = outer(); o.send(None); held = o.cr_await; f = held.cr_frame; clears(f); print(inspect.getcoroutinestate(held)); drive(many())
try: print(drive(o))
except RuntimeError as e: print(e)
async def frame_of_suspended():
    f = sys._getframe(); await pause(); return f.f_lineno - f.f_code.co_firstlineno
async def two(): return await frame_of_suspended(), await frame_of_suspended()
print(drive(two()))
graphs = []
def graph(fut): graphs.append(asyncio.capture_call_graph(fut))
async def sleeper(n, inner):
    if n: return await sleeper(n - 1, inner)
    return await inner
async def watched():
    loop = asyncio.get_running_loop(); inner = loop.create_future()
    t = asyncio.create_task(sleeper(4, inner), name="sleeper"); await asyncio.sleep(0)
    inner.add_done_callback(lambda f: graph(t)); graph(t); inner.set_result("done"); r = await t; graph(t)
    async def current(): return asyncio.capture_call_graph()
    async def twice(): return await current(), await current()
    graphs.extend(await twice()); await many(); return r
print(asyncio.run(watched()))
for g in graphs: print([(e.frame.f_code.co_name, e.frame.f_lineno) for e in g.call_stack])
print(asyncio.run(watched()), len(graphs), drive(many()))

# tracing sees the frames of all of them
events = []
def trace(frame, event, arg):
    events.append((event, frame.f_code.co_name, frame.f_lineno - frame.f_code.co_firstlineno)); return trace
sys.settrace(trace); r = drive(deep(3)); sys.settrace(None)
print(r, len(events), events[:6]); print(drive(many()))
`)
}

// TestLoopGeneratorReuse: a generator that a program got hold of while a for
// loop or a yield from ran it stays what it was, whatever runs after it.
func TestLoopGeneratorReuse(t *testing.T) {
	checkSameAsCPython(t, `
import gc, inspect, sys, threading, traceback, weakref
def count(n, *more):
    big = [n] * 3
    for i in range(n): yield i
    return big
def wide(n, a=1, b=2, c=3, d=4, e=5):
    f = g = h = i = j = k = a + b
    yield from count(n)
    yield f, g, h, i, j, k
def tree(d): 
    if d:
        yield from tree(d - 1)
        yield d
        yield from tree(d - 1)
class Node:
    def __init__(self, l, v, r): self.l, self.v, self.r = l, v, r
    def __iter__(self):
        if self.l: yield from self.l
        yield self.v
        if self.r: yield from self.r
def make(lo, hi):
    if lo >= hi: return None
    m = (lo + hi) // 2
    return Node(make(lo, m), m, make(m + 1, hi))
nodes = make(0, 40)
def many(n=12):
    out = []
    for i in range(n):
        for x in count(i % 4): out.append(x)
        for x in wide(i % 3): out.append(x)
        for x in tree(i % 5): out.append(x)
        for x in count(5):
            if x == 2: break
        else: out.append('else')
        for x in count(2):
            for y in count(2):
                if y: continue
                out.append((x, y))
        else: out.append('else')
    out.append([*nodes] == list(range(40)))
    for x in nodes: out.append(x)
    return out
first = many(); print(first, many() == first)

def show(what, g):
    print(what, g.__name__, g.__qualname__, g.gi_code.co_name, inspect.getgeneratorstate(g), g.gi_frame, g.gi_yieldfrom, list(g))

# the generator that runs, by its frame
held = []
def shows(n):
    f = sys._getframe()
    if n % 2: held.append(f.f_generator)
    yield n
    if not n % 2: held.append(f.f_generator)
def loop():
    for i in range(4):
        for x in shows(i): held.append((x, held[-1].gi_running if i % 2 else None))
    yield from shows(4)
print(list(loop())); many()
for g in held:
    if inspect.isgenerator(g): show('f_generator', g)
    else: print(g)
held.clear()
def caller():
    f = sys._getframe(1); held.append((f.f_code.co_name, f.f_generator, f)); return 1
def asks(n):
    local = [n]
    yield caller()
    yield local
def loop2():
    for i in range(3):
        for x in asks(i): pass
loop2(); many()
for name, g, f in held: show(name, g); print(f.f_locals)
held.clear()

# gi_yieldfrom, gc, a weak reference
def outer(n):
    yield from count(n)
    for x in count(n): yield x
    return 'outer'
for steps in (1, 4):
    o = outer(3)
    for i in range(steps): next(o)
    g = o.gi_yieldfrom
    refs = [r for r in gc.get_referents(o) if inspect.isgenerator(r)]
    w = weakref.ref(refs[0]) if refs else None
    print(g is None, len(refs), list(o)); many()
    if g is not None: show('gi_yieldfrom', g)
    for r in refs: show('get_referents', r)
    refs = g = r = None; gc.collect(); print(w and w())

# exceptions
errors = []
def fails(n):
    v = 'value %d' % n
    try:
        yield n
        raise KeyError(n)
    except KeyError as e: errors.append(e)
def raises(n):
    v = 'raises %d' % n
    yield n
    raise ValueError(n)
def loop3():
    for i in range(3):
        for x in fails(i): pass
        try:
            for x in raises(i): pass
        except ValueError as e: errors.append(e)
loop3(); many()
print([(e.args, [(f.f_code.co_name, f.f_locals.get('v')) for f, _ in traceback.walk_tb(e.__traceback__)]) for e in errors])
def handled(n):
    yield repr(sys.exception())
def loop4():
    for i in range(2):
        try: raise KeyError(i)
        except KeyError:
            for x in handled(i): print(x)
        for x in handled(i): print(x)
loop4()

# variables, a call that keeps it, a finally, close and throw
def names():
    g = count(2); a = [x for x in g]
    for x in (h := count(3)): a.append(x)
    return g, h, a
g, h, a = names(); many(); print(a); show('variable', g); show('walrus', h)
kept = []
def keeps(n): kept.append(count(n)); return kept[-1]
def loop5():
    for i in range(3):
        for x in keeps(i): pass
loop5(); many()
for g in kept: show('kept', g)
log = []
def cleans(n):
    try: yield from count(n)
    finally: log.append(n)
def loop6():
    for i in range(4):
        for x in cleans(i): pass
        for x in cleans(10 + i):
            if x == 1: gc.collect()
loop6(); print(log)
def renamed():
    g = sys._getframe().f_generator; g.__name__ = 'new name'; held.append(g); yield 1
def loop7():
    for x in renamed(): pass
    for x in renamed(): pass
    for x in handled(0): pass
loop7(); many(); print([g.__name__ for g in held], renamed.__name__); held.clear()

# threads, tracing
def body(out): out.append(many() == first)
out = []
ts = [threading.Thread(target=body, args=(out,)) for _ in range(4)]
for t in ts: t.start()
for t in ts: t.join()
print(out)
events = []
def trace(frame, event, arg):
    events.append((event, frame.f_code.co_name, frame.f_lineno - frame.f_code.co_firstlineno)); return trace
def traced(): return [x for x in range(2)], [x for x in tree(2)], sum(x for x in count(3))
sys.settrace(trace); r = traced(); sys.settrace(None); print(r, events)
print(many() == first)
`)
}

// TestGenSizes: genSizeOf agrees with what allocGenFrame makes, and each size
// fills one of Go's size classes, but for less than one register. Objects of more
// than 512 bytes have a header of 8 bytes.
func TestGenSizes(t *testing.T) {
	for n := range 80 {
		f := allocGenFrame(n)
		regs := f.localsplus
		if len(regs) != n || (n < len(genSizeOf)) != (f.genSize != 0) || f.genSize > genSizes {
			t.Fatalf("%d registers: %d of %d, genSize %d", n, len(regs), cap(regs), f.genSize)
		}
		if f.genSize == 0 {
			continue
		}
		if genSizeOf[n] != f.genSize-1 || genSizeOf[cap(regs)] != f.genSize-1 {
			t.Errorf("%d registers: the index %d, genSize %d, %d registers", n, genSizeOf[n], f.genSize, cap(regs))
		}
		size := int(unsafe.Sizeof(genFrame{})) + cap(regs)*int(unsafe.Sizeof(Value{}))
		if size > 512 {
			size += 8
		}
		if class := cap(append([]byte(nil), make([]byte, size)...)); class-size >= int(unsafe.Sizeof(Value{})) {
			t.Errorf("%d registers: %d bytes in a class of %d, which has room for more", cap(regs), size, class)
		}
	}
	if size := unsafe.Sizeof(PyGenObject{}); size != 64 {
		t.Errorf("a generator has %d bytes", size)
	}
}

// TestGenFrameHolders: what holds a generator or its frame across the end of the
// generator sees a finished one, or the frame as it was, whatever runs next.
func TestGenFrameHolders(t *testing.T) {
	checkSameAsCPython(t, `
import gc, inspect, sys, traceback, types, weakref

async def quick(n): return n
def count(n):
    for i in range(n): yield i
async def many():
    total = 0
    for i in range(40):
        total += await quick(i) + sum(count(i % 5)) + sum(x for x in range(i % 3))
    return total
def drive(c, value=None):
    try:
        while True: c.send(value)
    except StopIteration as e: return e.value
def show(g):
    kind = "cr" if inspect.iscoroutine(g) else "gi"
    print(g.__name__, getattr(g, kind + "_code").co_name, getattr(g, kind + "_frame") is None, getattr(g, kind + "_running"))
    try: print("  ", g.send(None))
    except (RuntimeError, StopIteration) as e: print("  ", type(e), e)
print(drive(many()))

# a jump that carries the coroutine on the stack to another await
held = []
async def jumps():
    a = 1
    held.append(await quick(a))
    held.append(await quick(a + 1))
    return a
def tracer(line):
    def trace(frame, event, arg):
        if event == "line" and frame.f_lineno == frame.f_code.co_firstlineno + line and not done:
            done.append(1)
            try: frame.f_lineno = frame.f_code.co_firstlineno + 1
            except ValueError as e: print(e)
        return trace
    return trace
for line in range(2, 5):
    done = []
    c = jumps(); sys.settrace(tracer(line))
    try: r = drive(c)
    finally: sys.settrace(None)
    print(line, r, held); drive(many())

# binding runs Python code, which makes and ends generators, and then fails
class Key(str):
    __hash__ = str.__hash__
    def __eq__(self, other):
        drive(many()); return str.__eq__(self, other)
async def takes(*, alpha, beta=2): return alpha, beta
def gives(*, alpha, beta=2): yield alpha, beta
async def binds():
    out = [await takes(**{Key("alpha"): 1}), await takes(**{Key("beta"): 1, Key("alpha"): 2})]
    for bad in ({Key("gamma"): 1}, {"alpha": 1, Key("gamma"): 3}, {Key("beta"): 1}):
        for f in takes, gives:
            try: await f(**bad)
            except TypeError as e: out.append(str(e))
    out += [list(gives(**{Key("alpha"): i})) for i in range(3)]
    return out
print(drive(binds())); print(drive(many()))
class Iter:
    def __iter__(self): drive(many()); raise KeyError("iter")
for i in range(3):
    try: (x for x in Iter())
    except KeyError as e: print(e, [f.name for f in traceback.extract_tb(e.__traceback__)])
print(drive(many()))

# frames that outlive the generator: tracebacks, sys._getframe(), f_generator
frames = []
def raises(n):
    x = [n]
    yield x
    raise ValueError(n)
async def araises(n):
    y = {n: n}
    await quick(n)
    raise ValueError(n)
for f in raises, araises:
    for i in range(3):
        try:
            g = f(i)
            while True: g.send(None)
        except ValueError as e:
            frames.append((e.__traceback__.tb_next.tb_frame, g))
        except StopIteration: pass
drive(many())
for f, g in frames: print(f.f_code.co_name, f.f_locals, f.f_lineno - f.f_code.co_firstlineno, f.f_back, f.f_generator); show(g)

def looks():
    f = sys._getframe(); yield f
    v = 1; yield f.f_generator
    v = 2; yield f.f_locals["v"], f.f_lineno - f.f_code.co_firstlineno
g = looks(); f = next(g)
print(f.f_generator is g, f.f_back, f.f_locals.keys(), next(g) is g, next(g), f.f_generator is g)
try: f.clear()
except RuntimeError as e: print(e)
g.close(); print(f.f_generator, f.f_locals.keys(), g.gi_frame); f.clear(); print(f.f_locals); drive(many())
g = looks(); f = next(g); w = weakref.ref(g); del g; gc.collect(); print(w(), f.f_generator, f.f_locals.keys())
del f; gc.collect(); drive(many())

# a generator whose frame object is made before it starts, or while it waits
g = count(3); f = g.gi_frame; print(f.f_generator is g, f.f_lineno - f.f_code.co_firstlineno, f.f_locals, next(g), f.f_locals, f.f_generator is g)
g2 = count(3); next(g2); f2 = g2.gi_frame; print(f2.f_generator is g2, f2 is g2.gi_frame, list(g2), g2.gi_frame, f2.f_generator, f2.f_locals)
print(list(g), f.f_generator, f.f_locals); drive(many()); print(f.f_locals, f2.f_locals)

# close() and throw() through a delegation, with frames that look at the outer ones
class Sub:
    def __init__(self, name): self.name = name
    def __iter__(self): return self
    def __next__(self): return self.name
    def look(self):
        f = sys._getframe(2); out = []
        while f: out.append((f.f_code.co_name, f.f_lineno - f.f_code.co_firstlineno, f.f_lasti >= 0, f.f_generator is not None)); f = f.f_back
        drive(many()); print(self.name, out[:3])
    def throw(self, *a): self.look(); raise a[0]
    def close(self): self.look()
def inner(s):
    try: yield from s
    except KeyError: yield "caught"
    finally: drive(many())
def outer(s): r = yield from inner(s); return r
g = outer(Sub("throw")); print(next(g), g.throw(KeyError()), g.gi_yieldfrom.__name__); held = g.gi_yieldfrom; print(list(g)); show(held); show(g)
g = outer(Sub("close")); print(next(g)); held = g.gi_yieldfrom; g.close(); show(held); show(g); drive(many())
class Closes:
    def __iter__(self): return self
    def __next__(self): return 1
    def throw(self, *a):
        for f in g.close, lambda: next(g), lambda: held.close():
            try: f()
            except ValueError as e: print(e)
        raise a[0]
g = outer(Closes()); next(g); held = g.gi_yieldfrom
try: print(g.throw(KeyError(1)))
except KeyError as e: print("KeyError", e)
show(held); g.close(); show(g); print(drive(many()))
`)
}

// TestGeneratorThatHoldsItself: a generator that was sent to itself, or finds
// itself in a variable, is finalized when the program drops it, and nothing that
// shows its variables shows anything else than itself.
func TestGeneratorThatHoldsItself(t *testing.T) {
	checkSameAsCPython(t, `
import gc, inspect, sys, types
log = []
def holds(tag):
    me = yield "first"
    try:
        while True:
            got = yield me is None or (me.__name__, inspect.getgeneratorstate(me))
            if got: me = got
    except KeyError: yield "caught", me.__name__
    finally: log.append((tag, me and me.__name__))
@types.coroutine
def pause(v): return (yield v)
async def coro(tag):
    me = await pause("first")
    try:
        while True: await pause(me.__qualname__)
    finally: log.append((tag, inspect.getcoroutinestate(me)))
def sub(tag):
    try: r = yield from holds(tag)
    finally: log.append(tag + " outer")
def shown():
    global log
    gc.collect(); print(log); log = []

# dropped after it was sent to itself
def drop(make, tag, *use):
    g = make(tag); next(g) if hasattr(g, "__next__") else g.send(None); g.send(g)
    for f in use: print(tag, f(g))
for make in holds, coro: drop(make, make.__name__)
shown()
drop(holds, "goes on", next, lambda g: g.send(None), lambda g: g.send(g), lambda g: next(iter(g)))
drop(holds, "state", inspect.getgeneratorstate, lambda g: g.gi_suspended, lambda g: g.gi_running, lambda g: g.gi_yieldfrom)
drop(holds, "referents", lambda g: sum(r is g for r in gc.get_referents(g)), next)
drop(holds, "loop", lambda g: [x for x, _ in zip(g, range(3))])
drop(coro, "coroutine", inspect.getcoroutinestate, lambda g: g.send(None), lambda g: g.cr_await.__name__)
shown()
drop(sub, "delegates", lambda g: g.send(None), lambda g: g.send(g.gi_yieldfrom), lambda g: g.gi_yieldfrom.gi_yieldfrom)
shown()

# closed, or run to its end
g = holds("closed"); next(g); g.send(g); g.close(); print(g.gi_frame); shown()
g = holds("caught"); next(g); g.send(g); print(g.throw(KeyError()), inspect.getgeneratorstate(g), list(g)); shown()
g = holds("thrown"); next(g); g.send(g)
try: g.throw(OSError())
except OSError as e: print("OSError")
print(inspect.getgeneratorstate(g)); del g; shown()

# collections in between
def later():
    g = holds("later"); next(g); gc.collect(); g.send(g); gc.collect(); print(next(g)); gc.collect(); print(g.send(g))
later(); shown()
def found():
    me = current
    try: yield me.__name__
    finally: log.append(("found", me.__name__))
current = found(); print(next(current)); current = None; shown()

# its frame shows it
g = holds("frame"); next(g); g.send(g); print(g.gi_frame.f_locals["me"] is g, next(g), g.gi_frame.f_locals["me"] is g); g.close(); shown()
`)
}

// TestClearedCoroutineRepr: the coroutine that frame.clear() warns of shows its
// own address, and no frame any more.
func TestClearedCoroutineRepr(t *testing.T) {
	checkSameAsCPython(t, `
import warnings
async def c(): pass
seen = []
def show(m):
    s = m.source
    seen.append((s is x, repr(s) == want, s.cr_frame, s.cr_running, s.cr_suspended))
warnings._showwarnmsg_impl = show
warnings.simplefilter("always")
for i in range(2):
    x = c(); want = repr(x); f = x.cr_frame
    f.clear()
    print(seen, repr(x) == want, x.cr_frame, x.cr_running, x.cr_suspended)
`)
}

// TestFrameOfInitReleases: the frame object of an __init__ that has ended holds
// the new object by its locals only, and releases it when it is cleared.
func TestFrameOfInitReleases(t *testing.T) {
	checkSameAsCPython(t, `
import gc
import sys
import traceback
import weakref


class Kept:
    def __init__(self):
        Kept.frame = sys._getframe()
        Kept.ref = weakref.ref(self)


class Deletes:
    def __init__(self):
        Deletes.frame = sys._getframe()
        Deletes.ref = weakref.ref(self)
        del self


class Raises:
    ended = 0

    def __init__(self):
        Raises.ref = weakref.ref(self)
        raise KeyError

    def __del__(self):
        Raises.ended += 1


def make(cls):
    try:
        cls()
    except KeyError as e:
        return e


def alive(cls):
    # Other calls take the registers of the one that made the object.
    x = [object() for _ in range(50)]
    y = [None] * 50
    del x, y
    gc.collect()
    gc.collect()
    return cls.ref() is not None


make(Kept)
print("a frame of __init__:", alive(Kept))
Kept.frame.clear()
print("cleared:", alive(Kept), Kept.frame.f_locals)
make(Deletes)
print("without self:", alive(Deletes), Deletes.frame.f_locals)
e = make(Raises)
print("a traceback:", alive(Raises), Raises.ended)
traceback.clear_frames(e.__traceback__)
print("clear_frames:", alive(Raises), Raises.ended)
del e
print("without the exception:", alive(Raises), Raises.ended)
`)
}
