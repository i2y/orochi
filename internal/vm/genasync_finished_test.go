package vm

import "testing"

// TestAsyncgenFinishedLeavesLoop: an async generator that has finished is not
// among those that the event loop closes at its end, however it finished, and
// one that is left open is.
func TestAsyncgenFinishedLeavesLoop(t *testing.T) {
	checkSameAsCPython(t, `
import asyncio, gc, sys, weakref

log = []
async def count(n, name="count"):
    try:
        for i in range(n):
            await asyncio.sleep(0)
            yield i
    finally:
        log.append((name, "ends"))

async def fails():
    yield 1
    raise ValueError("inside")

async def exhausted():
    return [x async for x in count(3)]
async def by_error():
    try:
        async for x in fails(): pass
    except ValueError as e: return str(e)
async def by_break():
    g = count(3)
    async for x in g: break
    await g.aclose()
    try: await g.__anext__()
    except StopAsyncIteration: return "stopped"
async def closed_first():
    g = count(3)
    await g.aclose()
    await g.aclose()
async def by_athrow():
    g = count(3)
    await g.__anext__()
    try: await g.athrow(KeyError("in"))
    except KeyError as e: return repr(e)
async def by_athrow_first():
    g = count(3)
    try: await g.athrow(KeyError("first"))
    except KeyError as e: return repr(e)
async def by_exit():
    g = count(3)
    await g.asend(None)
    try: await g.athrow(GeneratorExit)
    except GeneratorExit as e: return repr(e)
async def by_cancel():
    async def forever():
        yield 1
        await asyncio.sleep(1000)
    async def reads():
        async for x in forever(): pass
    t = asyncio.create_task(reads())
    for i in range(4): await asyncio.sleep(0)
    t.cancel()
    try: await t
    except asyncio.CancelledError: return "cancelled"
async def nested():
    async def outer():
        async for x in count(2, "inner"): yield x
    return [x async for x in outer()]

def left(loop): return len(loop._asyncgens)

async def each():
    loop = asyncio.get_running_loop()
    for f in (exhausted, by_error, by_break, closed_first, by_athrow, by_athrow_first, by_exit, by_cancel, nested):
        print(f.__name__, await f(), left(loop), log)
        log.clear()
asyncio.run(each())

# the tasks that the end of a loop makes, and the numbers of the next ones
tasks = []
def factory(loop, coro, **kw):
    tasks.append(getattr(coro, "__qualname__", type(coro).__name__))
    return asyncio.Task(coro, loop=loop, **kw)
async def many():
    asyncio.get_running_loop().set_task_factory(factory)
    for i in range(50): await exhausted()
async def name(): return asyncio.current_task().get_name()
first = asyncio.run(name())
asyncio.run(many())
second = asyncio.run(name())
print(tasks, int(second.split("-")[1]) - int(first.split("-")[1]))

# left open: the end of the loop closes them
opened = []
async def leaves(n):
    for i in range(n):
        g = count(5, f"open {i}")
        await g.__anext__()
        opened.append(g)
        await exhausted()
    log.clear()
    return left(asyncio.get_running_loop())
print(asyncio.run(leaves(4)), sorted(log), [g.ag_frame for g in opened])
log.clear(); opened.clear()

# dropped while open: the hook of the loop closes them
async def drops():
    async def one():
        async for x in count(5, "dropped"): break
    await one()
    gc.collect()
    for i in range(4): await asyncio.sleep(0)
    return left(asyncio.get_running_loop())
print(asyncio.run(drops()), log)
log.clear()

# a loop with a __dict__ that is a dict, and one with hooks of its own
class Loop(asyncio.SelectorEventLoop):
    def _asyncgen_firstiter_hook(self, agen):
        log.append(("first", agen.__name__)); super()._asyncgen_firstiter_hook(agen)
async def attrs():
    loop = asyncio.get_running_loop()
    for i in range(60): setattr(loop, f"attr{i}", i)
    vars(loop)["more"] = 1
    print(await exhausted(), left(loop), log)
with asyncio.Runner(loop_factory=Loop) as r: r.run(attrs())
log.clear()
class Loop(asyncio.SelectorEventLoop):
    def _asyncgen_finalizer_hook(self, agen):
        log.append(("last", agen.__name__)); super()._asyncgen_finalizer_hook(agen)
async def own():
    await exhausted(); await drops()
    print(log)
with asyncio.Runner(loop_factory=Loop) as r: r.run(own())
log.clear()

# another set of the program keeps a finished one that something refers to
async def others():
    mine, held = weakref.WeakSet(), count(2)
    mine.add(held)
    r = weakref.ref(held, lambda r: log.append("gone"))
    async for x in held: mine.add(held)
    print(len(mine), held in mine, r() is held, log)
    del held
    gc.collect()
    print(len(mine), r(), log)
asyncio.run(others())
`)
}

// TestAsyncgenHooksOfProgram: the hooks that a program sets with
// sys.set_asyncgen_hooks, as trio does, get the generators that CPython's get.
func TestAsyncgenHooksOfProgram(t *testing.T) {
	checkSameAsCPython(t, `
import gc, sys, types, weakref
log = []
class Run:
    def __init__(self): self.alive, self.foreign = weakref.WeakSet(), set()
    def firstiter(self, agen):
        log.append(("first", agen.__name__)); self.alive.add(agen)
    def finalizer(self, agen):
        log.append(("dropped", agen.__name__, agen.ag_frame is not None))
        self.alive.discard(agen)
        try: agen.aclose().send(None)
        except StopIteration: log.append("closed")
@types.coroutine
def pause(): yield
async def gen(n):
    try:
        for i in range(n): yield i
    finally: log.append("finally")
async def uses(n, stop):
    async for x in gen(n):
        if x == stop: break
def drive(c):
    try:
        while True: c.send(None)
    except StopIteration: pass
run = Run()
sys.set_asyncgen_hooks(run.firstiter, run.finalizer)
drive(uses(3, None)); gc.collect(); print(log, len(run.alive)); log.clear()
drive(uses(3, 1)); gc.collect(); print(log, len(run.alive)); log.clear()
held = gen(2); drive(held.__anext__())
def step(a):
    try: a.send(None)
    except StopIteration as e: return e.value
print(step(held.__anext__()), held in run.alive, len(run.alive))
del held
gc.collect(); print(log, len(run.alive)); log.clear()
sys.set_asyncgen_hooks(None, None)
drive(uses(3, 1)); gc.collect(); print(log)
`)
}

// TestAsyncgenWeakSetWhileIterated: a WeakSet and other weak references that
// get an async generator while it is iterated lose it when it is dropped,
// before and after it finishes, and after a collection has seen it.
func TestAsyncgenWeakSetWhileIterated(t *testing.T) {
	checkSameAsCPython(t, `
import gc, sys, weakref
log = []
async def gen(n):
    for i in range(n): yield i
def step(a):
    try: a.__anext__().send(None)
    except StopIteration as e: return e.value
    except StopAsyncIteration: return "end"
def show(what, *sets):
    gc.collect()
    print(what, *map(len, sets), log)
    log.clear()

alive, both, keys = weakref.WeakSet(), weakref.WeakSet(), weakref.WeakKeyDictionary()
def one(steps, collect=False, name=None):
    a = gen(2)
    step(a)
    alive.add(a); both.add(a); keys[a] = 1
    r = weakref.ref(a, lambda r, name=name: log.append(name)) if name else None
    if collect: gc.collect()
    for i in range(steps): step(a)
    assert a in alive and a in both and a in keys
    return a, r
for collect in (False, True):
    for steps in (0, 1, 2, 3):
        held = one(steps, collect)
        print(len(alive), len(both), len(keys))
        del held
        show(("dropped", steps, collect), alive, both, keys)
        held = one(steps, collect, "called")
        r = held[1]
        del held
        show(("dropped with a callback", steps, collect), alive, both, keys)
        print(r())

# many at once
held = [one(i % 4) for i in range(300)]
show("open", alive, both, keys)
del held[::2]
show("half", alive, both, keys)
for a, r in held:
    while step(a) != "end": pass
show("ended", alive, both, keys)
held.clear(); del a, r
show("gone", alive, both, keys)

# the first iteration, by a hook
sys.set_asyncgen_hooks(firstiter=alive.add)
held = [gen(1) for i in range(200)]
print([step(a) for a in held[:100]] == [0] * 100, len(alive))
print({step(a) for a in held[:50]}, len(alive))
del held[:25]
show("some", alive)
del held[50:]
show("more", alive)
held.clear()
show("all", alive)
`)
}
