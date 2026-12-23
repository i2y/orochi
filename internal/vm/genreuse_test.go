package vm

import (
	"reflect"
	"testing"
)

// TestFinishedCoroutineIsZero: a finished coroutine that waits for the next
// call keeps nothing that a program can miss, and has nothing in it that the
// next one does not expect.
func TestFinishedCoroutineIsZero(t *testing.T) {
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
		for i, gen := range free.gens {
			if i >= free.n {
				if gen != nil {
					t.Errorf("size %d: an entry behind the last", size)
				}
				continue
			}
			found++
			frame := &gen.giIframe
			for r, v := range frame.localsplus[:cap(frame.localsplus)] {
				if !v.IsNULL() {
					t.Errorf("size %d: register %d is not NULL", size, r)
				}
			}
			if int(genSizeOf[cap(frame.localsplus)]) != size || int(gen.giSize) != size+1 {
				t.Errorf("size %d: %d registers, giSize %d", size, cap(frame.localsplus), gen.giSize)
			}
			// What init, setGenerator and _PyFrame_Initialize fill, but for
			// references.
			want := PyGenObject{Object: gen.Object, giSize: gen.giSize, giFrameState: gen.giFrameState}
			want.giIframe.localsplus, want.giIframe.instrPtr, want.giIframe.owner = frame.localsplus, frame.instrPtr, frame.owner
			if !reflect.DeepEqual(*gen, want) {
				t.Errorf("size %d: %+v", size, *gen)
			}
		}
	}
	if found < 10 {
		t.Errorf("%d finished coroutines wait", found)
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

// TestGenSizes: genSizeOf agrees with what genAlloc makes.
func TestGenSizes(t *testing.T) {
	for n := range 80 {
		gen := genAlloc(n)
		regs := gen.giIframe.localsplus
		if len(regs) != n || (n < len(genSizeOf)) != (gen.giSize != 0) || gen.giSize > genSizes {
			t.Fatalf("%d registers: %d of %d, giSize %d", n, len(regs), cap(regs), gen.giSize)
		}
		if gen.giSize == 0 {
			continue
		}
		if genSizeOf[n] != gen.giSize-1 || genSizeOf[cap(regs)] != gen.giSize-1 {
			t.Errorf("%d registers: the index %d, giSize %d, %d registers", n, genSizeOf[n], gen.giSize, cap(regs))
		}
	}
}
