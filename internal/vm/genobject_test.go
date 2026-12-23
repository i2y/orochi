package vm

// Differential tests of generators, coroutines and asynchronous generators
// (genobject.go).

import "testing"

// TestThrowIntoUnstartedGenerator checks throw() into a generator that has
// not started: the exception is raised before the first RESUME, where no
// handler covers it, so StopIteration comes out as it is.
func TestThrowIntoUnstartedGenerator(t *testing.T) {
	checkSameAsCPython(t, `
import inspect, sys

def show(label, f):
    try:
        print(label, 'ok', repr(f()))
    except BaseException as e:
        tb = e.__traceback__.tb_next.tb_next
        lines = []
        while tb is not None:
            lines.append((tb.tb_frame.f_code.co_name, tb.tb_lineno - tb.tb_frame.f_code.co_firstlineno))
            tb = tb.tb_next
        print(label, 'err', repr(e), repr(e.__cause__), repr(e.__context__), lines)

def gen():
    try:
        yield 1
    except BaseException as e:
        print('not reached', e)

async def coro():
    try:
        pass
    except BaseException as e:
        print('not reached', e)

async def agen():
    try:
        yield 1
    except BaseException as e:
        print('not reached', e)

def drive(aw):
    return aw.send(None)

for exc in (StopIteration, StopIteration(3), StopAsyncIteration, StopAsyncIteration(4), GeneratorExit, ValueError('v')):
    g = gen()
    show('gen', lambda: g.throw(exc))
    print(inspect.getgeneratorstate(g), g.gi_frame)
    show('next', lambda: next(g))
    x = (i for i in [1])
    show('genexpr', lambda: x.throw(exc))
    c = coro()
    show('coro', lambda: c.throw(exc))
    print(inspect.getcoroutinestate(c))
    w = coro().__await__()
    show('wrapper', lambda: w.throw(exc))
    a = agen()
    show('agen', lambda: drive(a.athrow(exc)))
    print(inspect.getasyncgenstate(a))

# A generator that started converts them.
for exc in (StopIteration, StopIteration(3)):
    g = (i for i in [1])
    next(g)
    show('started', lambda: g.throw(exc))

mon = sys.monitoring
mon.use_tool_id(1, 'test')
names = ['PY_THROW', 'PY_UNWIND', 'RAISE', 'RERAISE', 'EXCEPTION_HANDLED', 'PY_START', 'PY_RESUME']
log = []
mask = 0
for name in names:
    event = getattr(mon.events, name)
    mask |= event
    def callback(code, *args, name=name):
        if code.co_name == 'gen':
            tb = args[1].__traceback__ if len(args) > 1 and isinstance(args[1], BaseException) else None
            log.append((name, [repr(a) for a in args[1:]], tb and (tb.tb_next or tb).tb_frame.f_code.co_name))
    mon.register_callback(1, event, callback)
mon.set_events(1, mask)
for exc in (StopIteration, ValueError):
    try:
        gen().throw(exc)
    except exc:
        pass
mon.set_events(1, 0)
mon.free_tool_id(1)
for entry in log:
    print(entry)

log = []
def trace(frame, event, arg):
    if frame.f_code.co_name == 'gen':
        log.append((event, frame.f_lineno - frame.f_code.co_firstlineno, arg and (repr(arg[:2]), arg[2] and arg[2].tb_frame.f_code.co_name)))
    return trace
g = gen()
sys.settrace(trace)
try:
    g.throw(StopIteration)
except StopIteration:
    pass
sys.settrace(None)
for entry in log:
    print(entry)
`)
}

// TestAsyncComprehensionStopAsyncIteration covers a StopAsyncIteration that
// the target, a condition or the element of an asynchronous comprehension
// raises: only that of __anext__ ends the iteration.
func TestAsyncComprehensionStopAsyncIteration(t *testing.T) {
	checkSameAsCPython(t, `
import types
class Target:
    def __init__(self, exc): self.exc = exc
    def __setitem__(self, key, value): raise self.exc
class BadIter:
    def __iter__(self): raise StopAsyncIteration(42)
class Item:
    def __bool__(self): raise StopAsyncIteration('bool')
    def __hash__(self): raise StopAsyncIteration('hash')
    def __call__(self): raise StopAsyncIteration('call')
async def source(*items):
    for i in items:
        yield i
async def one(x): return x
class Ends:
    'An asynchronous iterator that ends in __anext__ or in its await.'
    def __init__(self, how): self.how = how; self.n = 0
    def __aiter__(self): return self
    def __anext__(self):
        self.n += 1
        if self.n > 2 and self.how == 'anext': raise StopAsyncIteration
        return self.get()
    async def get(self):
        if self.n > 2: raise StopAsyncIteration
        return self.n
def run(coro):
    try:
        coro.send(None)
    except StopIteration as e:
        return e.value
    except BaseException as e:
        c = e.__cause__
        return type(e).__name__, e.args, type(c).__name__, c and c.args
stop = StopAsyncIteration(1)
async def a1(): return [0 async for Target(stop)[0] in source(1, 2)]
async def a2(): return {0 async for Target(ValueError(3))[0] in source(1, 2)}
async def a3(): return [0 async for i, j in source(BadIter())]
async def a4(): return [0 async for i in source(1, Item()) if i]
async def a5(): return {i async for i in source(1, Item())}
async def a6(): return {i: 1 async for i in source(1, Item())}
async def a7(): return [i() async for i in source(int, Item())]
async def a8(): return [j async for i in source(1, 2) async for j in source(i, i)]
async def a9(): return [j async for i in source(1, 2) for j in BadIter()]
async def b1(): return [x async for i in source((0 async for Target(stop)[0] in source(1))) async for x in i]
async def b2(): return [await one(i) async for i in Ends('anext')], [i async for i in Ends('await')]
async def b3(): return [x async for i in Ends('await') async for x in Ends('anext')]
async def b4():
    r = []
    async for i in source(1, 2):
        r.append([i async for i in source(3, 4) if i > r.__len__()])
    return r
async def b5():
    try:
        return [i() async for i in source(int, Item())]
    except StopAsyncIteration as e:
        return 'caught', e.args
async def b6(): return [i() async for i in source(int, Item())], [i() async for i in source(int, Item())]
for f in a1, a2, a3, a4, a5, a6, a7, a8, a9, b1, b2, b3, b4, b5, b6:
    for i in range(2):
        print(f.__name__, run(f()))
`)
}

// A StopIteration that was made without its __init__ has no value. Where one
// comes out of throw() or next(), it ends yield from, await, async with and async
// for with None. CPython has a NULL there, and crashes when the program uses it.
func TestStopIterationWithoutInit(t *testing.T) {
	stdout, stderr, status := runOrochi(`
class Quiet(StopIteration):
    def __init__(self, *args): pass

class Delegate:
    def __init__(self, make, first): self.make, self.first = make, first
    def __iter__(self): return self
    __await__ = __iter__
    def __next__(self):
        if self.first: raise self.make()
        return 'suspended'
    def throw(self, *args): raise self.make()

class Async:
    def __init__(self, *args): self.args = args
    async def __aenter__(self): return self
    def __aexit__(self, *args): return Delegate(*self.args)
    def __aiter__(self): return self
    def __anext__(self): return Delegate(*self.args)

def yield_from(*args):
    x = yield from Delegate(*args)
    return type(x), [x]

async def awaits(*args):
    x = await Delegate(*args)
    return type(x), [x]

async def async_with(*args):
    async with Async(*args):
        raise KeyError('not suppressed')

async def async_for(*args):
    async for x in Async(*args):
        return type(x), [x]

for make in lambda: StopIteration.__new__(StopIteration), Quiet:
    for f in yield_from, awaits, async_with, async_for:
        for first in True, False:
            c = f(make, first)
            try:
                print(f.__name__, first, c.send(None))
                c.throw(ValueError)
            except StopIteration as e:
                print(f.__name__, first, e.value)
            except KeyError as e:
                print(f.__name__, first, repr(e))
`)
	const each = `yield_from True (<class 'NoneType'>, [None])
yield_from False suspended
yield_from False (<class 'NoneType'>, [None])
awaits True (<class 'NoneType'>, [None])
awaits False suspended
awaits False (<class 'NoneType'>, [None])
async_with True KeyError('not suppressed')
async_with False suspended
async_with False KeyError('not suppressed')
async_for True (<class 'NoneType'>, [None])
async_for False suspended
async_for False (<class 'NoneType'>, [None])
`
	if stdout != each+each || status != 0 {
		t.Errorf("status %d, stderr %s\ngot:\n%s", status, stderr, stdout)
	}
}
