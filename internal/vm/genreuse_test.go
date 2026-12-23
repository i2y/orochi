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
			if genSizeOf(cap(frame.localsplus)) != size || int(gen.giSize) != size+1 {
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
