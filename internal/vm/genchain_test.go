package vm

import "testing"

// TestGeneratorChain: values that go up and down through generators that only
// pass them on (yield from, await) leave every one of them as CPython does: its
// state, its frame, the exception that it handles, and what a throw, a close, a
// hook, the recursion limit or a signal finds in between.
func TestGeneratorChain(t *testing.T) {
	checkSameAsCPython(t, `
import gc, inspect, sys, traceback, types
def leaf(n):
    for i in range(n):
        x = yield i
        if x is not None: log.append(('leaf got', x))
    return 'end'
def mid(n, k):
    if k == 0: return (yield from leaf(n))
    r = yield from mid(n, k - 1)
    log.append((k, r))
    return r + str(k)
log = []
def state(g):
    out = []
    while g is not None and inspect.isgenerator(g):
        f = g.gi_frame
        out.append((inspect.getgeneratorstate(g)[4:], f and f.f_lineno - f.f_code.co_firstlineno, f and f.f_back, g.gi_running))
        g = g.gi_yieldfrom
    return out
g = mid(4, 3)
print(state(g))
print(next(g), state(g)); print(g.send('a'), g.send('b'), state(g)); print(list(g), log, state(g)); log.clear()

# values of many kinds, and what an outer generator does between
def outer(k):
    for i in range(3):
        try: log.append((yield from mid(2, k)))
        finally: log.append(i)
        yield 'between'
g = outer(4); print(list(g), log); log.clear()
g = outer(2); print([g.send(None if not i else i) for i in range(9)], log); log.clear()

# throw and close at each depth
class Err(Exception): pass
def guard(k, catch):
    try:
        if k == 0: yield from (x for x in 'abc'); yield from [1, 2]
        else: yield from guard(k - 1, catch)
    except Err as e:
        log.append((k, 'caught', len(traceback.extract_tb(e.__traceback__))))
        if k != catch: raise
        yield 'handled'
    finally: log.append((k, 'finally', sys.exception() is not None))
    yield 'after', k
for catch in range(-1, 4):
    g = guard(3, catch); got = [next(g), next(g)]
    try: got.append(g.throw(Err())); got += list(g)
    except Err as e: got.append([f.name for f in traceback.extract_tb(e.__traceback__)])
    print(got, log); log.clear()
g = guard(3, None); next(g); g.close(); print(log, state(g)); log.clear()

# the exception that is handled around a yield from
def handling(k):
    try: raise Err(k)
    except Err:
        if k: yield from handling(k - 1)
        else:
            for i in range(3): yield sys.exception().args
        log.append(sys.exception().args)
g = handling(4)
try: raise KeyError
except KeyError:
    print(list(g), log, repr(sys.exception())); log.clear()

# one that runs already, one that another has exhausted, one that is shared
def shares(g): yield 'first'; yield from g
s = leaf(6); a, b = shares(s), shares(s)
print([next(a), next(b), next(a), next(b), next(a), next(b), next(s)], list(a), list(b))
def own():
    yield 1
    try: yield from me
    except ValueError as e: yield str(e)
me = own(); print(list(me))
class It:
    def __init__(self): self.n = 0
    def __iter__(self): return self
    def __next__(self):
        self.n += 1
        if self.n > 3: raise StopIteration('it')
        log.append([f.name for f in traceback.extract_stack()[1:]])
        return self.n
def over(k): return (yield from It()) if k == 0 else (yield from over(k - 1))
print(list(over(3)), log); log.clear()

# frames that were looked at, while they wait and while they run
def looks(k):
    if k: yield from looks(k - 1)
    else:
        for i in range(3): yield [f.f_code.co_name for f in frames()]
def frames():
    f = sys._getframe(1)
    while f: yield f; f = f.f_back
g = looks(3); x = [next(g)]; fs = []; h = g
while h: fs.append(h.gi_frame); h = h.gi_yieldfrom
x += list(g); print(x, [f.f_back for f in fs], [f.f_locals.get('k') for f in fs])

# the recursion limit, and what is left of it
def deep(k):
    if k: yield from deep(k - 1)
    else: yield 0; yield 1; yield 2
def build(k):
    # a chain that is made from its end: no recursion to make it
    def link(g): yield from g
    g = deep(0)
    for i in range(k): g = link(g)
    return g
def depth(n=0):
    try: return depth(n + 1)
    except RecursionError: return n
before = depth()
print(list(build(300)), list(deep(300)))
g = deep(5000)
try: next(g)
except RecursionError as e: print('RecursionError', state(g))
g = build(300); print(next(g)); print(next(g)); g.close()
print(depth() == before)

# coroutines
@types.coroutine
def pause(x): return (yield x)
async def co(k):
    if k: return await co(k - 1)
    return [await pause(i) for i in range(4)]
c = co(5); print([c.send(None if not i else i * i) for i in range(4)], c.cr_running, c.cr_await.cr_await.__name__)
try: c.send('last')
except StopIteration as e: print(e.value)
async def agen(k):
    for i in range(2): yield await co(k)
async def use(): return [x async for x in agen(3)]
c = use(); print([c.send(None if not i else i) for i in range(8)])
try: c.send(8)
except StopIteration as e: print(e.value)

# hooks that come and go in the middle
events = []
def hook(frame, event, arg):
    events.append((frame.f_code.co_name, event)); return hook
for on in (sys.settrace, sys.setprofile):
    g = mid(3, 2); next(g); on(hook); next(g); on(None); print(next(g), events); events.clear()
E, T = sys.monitoring.events, 3
sys.monitoring.use_tool_id(T, 'test')
for e in ('PY_START', 'PY_RESUME', 'PY_YIELD', 'PY_RETURN'):
    sys.monitoring.register_callback(T, getattr(E, e), lambda code, *a, e=e: events.append((e, code.co_name)))
g = mid(4, 2); next(g)
sys.monitoring.set_local_events(T, mid.__code__, E.PY_RESUME | E.PY_YIELD); next(g)
sys.monitoring.set_local_events(T, mid.__code__, 0); next(g); print(events); events.clear()
sys.monitoring.set_events(T, E.PY_START | E.PY_RESUME | E.PY_YIELD | E.PY_RETURN); print(next(g), next(g, None))
sys.monitoring.set_events(T, 0); sys.monitoring.free_tool_id(T); print(events)

# dropped in the middle
def fin(k):
    try: yield from (fin(k - 1) if k else iter([1, 2, 3]))
    finally: log.append(k)
g = fin(4); next(g); next(g); del g; gc.collect(); print(sorted(log))
`)
}
