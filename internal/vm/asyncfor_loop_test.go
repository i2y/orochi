package vm

import "testing"

// TestAsyncForInOneLoop compares the async for over async generators that SEND
// runs in the loop of the caller, where no asend() object exists until a
// program asks for it: the awaitable that a coroutine shows, two loops over one
// async generator, exceptions with their tracebacks, throw and close, frame
// objects, and the recursion limit.
func TestAsyncForInOneLoop(t *testing.T) {
	checkSameAsCPython(t, `
import gc, sys, traceback, types, warnings

@types.coroutine
def pause(v):
    return (yield v)

def names(tb):
    return [(f.name, f.lineno) for f in traceback.extract_tb(tb)]

def drive(co, sent=()):
    sent = list(sent)
    out = []
    v = None
    while True:
        try:
            if isinstance(v, BaseException):
                out.append(co.throw(v))
            else:
                out.append(co.send(v))
        except StopIteration as e:
            return out + [('return', e.value)]
        except BaseException as e:
            return out + [(type(e).__name__, str(e), names(e.__traceback__), type(e.__context__).__name__)]
        v = sent.pop(0) if sent else None

async def count(n):
    for i in range(n):
        yield i

async def waits(n):
    for i in range(n):
        try:
            got = await pause(('wait', i))
        except KeyError as e:
            got = repr(e)
        yield i, got

async def total(ag):
    out = []
    async for x in ag:
        out.append(x)
    return out

# Values, awaits between them, values that are sent, exceptions thrown there.
print(drive(total(count(5))))
print(drive(total(waits(3)), [None, 'a', 'b']))
print(drive(total(waits(3)), [None, KeyError('k'), 'b']))
print(drive(total(waits(3)), [None, ValueError('v')]))

# What a waiting coroutine shows.
def shown():
    ag = waits(3)
    co = total(ag)
    co.send(None)
    aw = co.cr_await
    print(type(aw).__name__, co.cr_await is aw, ag.ag_running, type(ag.ag_await).__name__)
    print(sorted(type(o).__name__ for o in gc.get_referents(co) if type(o).__name__.startswith('async_gen')))
    print(co.send('x'))
    print(type(co.cr_await).__name__, co.cr_await is aw)
    for f in lambda: aw.send(None), lambda: aw.throw(KeyError), aw.close:
        try:
            print(f())
        except BaseException as e:
            print(type(e).__name__, e)
    print(drive(co))
    print(ag.ag_running, ag.ag_frame)
shown()

# The awaitable goes on without the coroutine.
def apart():
    ag = waits(2)
    co = total(ag)
    co.send(None)
    aw = co.cr_await
    try:
        aw.send('from outside')
    except StopIteration as e:
        print(e.value)
    print(ag.ag_running)
    print(drive(co))
apart()

# Two loops over one async generator, one of them while it runs.
def two():
    ag = waits(3)
    a, b = total(ag), total(ag)
    print(a.send(None))
    print(drive(b))
    print(drive(a))
two()

async def itself():
    global me
    yield 1
    async for x in me:
        yield x
me = itself()
print(drive(total(me)))

# The end and the errors.
async def fails(n, exc):
    async for i in count(n):
        yield i
    raise exc

async def passes(ag, depth):
    if depth:
        async for x in passes(ag, depth - 1):
            yield x
    else:
        async for x in ag:
            yield x

async def caught(ag):
    out = []
    try:
        async for x in ag:
            out.append(x)
    except BaseException as e:
        return out, type(e).__name__, str(e), names(e.__traceback__), repr(sys.exception())
    else:
        return out, 'else', sys.exception()

for exc in ZeroDivisionError('z'), StopIteration(1), StopAsyncIteration(2), GeneratorExit():
    print(drive(caught(fails(2, exc))))
    print(drive(caught(passes(fails(1, exc), 3))))
    print(drive(total(passes(fails(1, exc), 2))))
print(drive(caught(passes(waits(2), 4)), [None, 'a', 'b']))

# An exception that is handled around the loop and in the generator.
async def handles():
    try:
        1 / 0
    except ZeroDivisionError:
        yield repr(sys.exception())
        yield repr(sys.exception())
    yield repr(sys.exception())

async def around():
    out = []
    try:
        raise KeyError('around')
    except KeyError:
        async for x in handles():
            out.append((x, repr(sys.exception())))
    out.append(sys.exception())
    return out
print(drive(around()))

# The end of a loop before that of its generator; asend, athrow and aclose
# between the steps.
async def between():
    ag = finishes()
    out = []
    async for x in ag:
        out.append(x)
        if x == 1:
            out.append(await ag.asend('sent'))
            out.append(await ag.athrow(KeyError('thrown')))
        if x == 4:
            break
    out.append(ag.ag_running)
    out.append(await ag.aclose())
    async for x in ag:
        out.append('no')
    return out

async def finishes():
    n = 0
    try:
        while True:
            n += 1
            try:
                got = yield n
                if got:
                    n = 10
            except KeyError as e:
                n = 2
    finally:
        await pause('finally')
        print('finished', n)
print(drive(between()))

# The awaitables that a program makes: used twice, by two coroutines, for a
# generator that has not started, that runs, that ends.
async def attempt(aw):
    try:
        return await aw
    except BaseException as e:
        return type(e).__name__, str(e), names(e.__traceback__)

async def echo():
    got = None
    while got != 'end':
        got = yield got
    await pause('echo')

async def objects():
    ag = echo()
    out = [await attempt(ag.asend('early')), ag.ag_running]
    aw = ag.asend(None)
    out += [await attempt(aw), await attempt(aw), await attempt(ag.asend(5)), await attempt(anext(ag))]
    aw = ag.__anext__()
    out += [await attempt(aw), await attempt(ag.asend('end')), ag.ag_running]
    out += [await attempt(anext(ag)), await attempt(anext(ag, 'default')), await attempt(ag.asend(1))]
    return out
print(drive(objects()))

def shared():
    ag = waits(3)
    aw = ag.asend(None)
    a, b = attempt(aw), attempt(aw)
    c = attempt(ag.asend(None))
    print(a.send(None), drive(c), a.cr_await is aw)
    print(drive(b, [None, 'from b']))
    print(drive(a))
shared()

class Steps:
    def __init__(self, ag):
        self.ag = ag
    def __aiter__(self):
        return self
    def __anext__(self):
        return self.ag.asend('step')
print(drive(total(Steps(count(3)))))
def started():
    ag = echo()
    drive(attempt(anext(ag)))
    n = 0
    async def three():
        nonlocal n
        async for x in Steps(ag):
            n += 1
            if n == 3:
                return x
    print(drive(three()), n)
started()

import contextlib
@contextlib.asynccontextmanager
async def manager(v):
    try:
        yield await pause(v)
    except KeyError as e:
        print('manager got', repr(e))
    finally:
        await pause('exit')
async def managed(exc):
    async with manager('enter') as x:
        await pause(x)
        if exc:
            raise exc
print(drive(managed(None)), drive(managed(KeyError(1)), [None, 'x']), drive(managed(ValueError(2)))[-1][:2])

# Frame objects of both, taken while they run and while they wait.
async def frames():
    f = sys._getframe()
    yield f.f_back.f_code.co_name, f is sys._getframe()
    yield f.f_lineno - f.f_code.co_firstlineno, sys._getframe(1).f_code.co_name
    await pause((f.f_back.f_back.f_code.co_name, f.f_back.f_locals['x']))
    yield 'last'
print(drive(total(frames())))

def lines():
    ag = count(3)
    co = total(ag)
    ag2 = waits(2)
    co2 = total(ag2)
    co2.send(None)
    f, g = ag2.ag_frame, co2.cr_frame
    print(f.f_lineno - f.f_code.co_firstlineno, g.f_lineno - g.f_code.co_firstlineno, f.f_back, g.f_back)
    print(drive(co2), f.f_locals.get('i'), drive(co))
lines()

# A chain that is deeper than the recursion limit.
def deep(n):
    old = sys.getrecursionlimit()
    sys.setrecursionlimit(200)
    try:
        r = drive(total(passes(count(1), n)))
    finally:
        sys.setrecursionlimit(old)
    return r if len(r[-1]) == 2 else (r[-1][0], r[-1][1])
print(deep(50), deep(1000))
r = drive(total(passes(count(3), 100)))
print(r)

# Closed in the middle.
def closed():
    with warnings.catch_warnings(record=True) as w:
        warnings.simplefilter('always')
        ag = waits(3)
        co = total(ag)
        co.send(None)
        print(co.close(), co.cr_running, ag.ag_running, ag.ag_frame)
    print([str(x.message) for x in w])
closed()

# async comprehensions and generator expressions.
async def comps():
    a = [x async for x in count(3)]
    b = {x: y async for x, y in waits(2)}
    c = [x async for x in (y * 2 async for y in count(4) if y % 2)]
    d = [(x, y) async for x in count(2) async for y in count(x + 1)]
    return a, b, c, d
print(drive(comps()))
`)
}

// TestAsyncForInOneLoopEvents compares the events of sys.settrace and
// sys.monitoring for async for loops, when they are on from the start and when
// the async generator or the loop puts them on or takes them off.
func TestAsyncForInOneLoopEvents(t *testing.T) {
	checkSameAsCPython(t, `
import sys, types

@types.coroutine
def pause(v):
    return (yield v)

def run(co):
    try:
        while True:
            co.send(None)
    except StopIteration as e:
        return e.value

events = []
def tracer(frame, event, arg):
    if frame.f_code.co_name in ('gen', 'loop', 'inner'):
        events.append((frame.f_code.co_name, event, frame.f_lineno - frame.f_code.co_firstlineno,
                       arg if type(arg) in (int, str, type(None)) else type(arg).__name__))
    return tracer

mon = sys.monitoring
TOOL = 3
NAMES = 'PY_START PY_RESUME PY_YIELD PY_RETURN PY_UNWIND PY_THROW RAISE EXCEPTION_HANDLED STOP_ITERATION LINE'.split()

def make(name):
    def callback(code, *args):
        if code.co_name in ('gen', 'loop', 'inner'):
            if name == 'LINE':
                args = (args[0] - code.co_firstlineno,)
            else:
                args = tuple(type(a).__name__ if not isinstance(a, int) else 'int' for a in args[1:])
            events.append((code.co_name, name) + args)
    return callback

def trace_on():
    f = sys._getframe(1)
    sys.settrace(tracer)
    while f:
        f.f_trace = tracer
        f = f.f_back

def trace_off():
    sys.settrace(None)

def mon_on():
    mon.use_tool_id(TOOL, 'test')
    mask = 0
    for n in NAMES:
        e = getattr(mon.events, n)
        mon.register_callback(TOOL, e, make(n))
        mask |= e
    mon.set_events(TOOL, mask)

def mon_off():
    mon.set_events(TOOL, 0)
    mon.free_tool_id(TOOL)

def nothing():
    pass

async def inner(n):
    for i in range(n):
        yield i

async def gen(first, second):
    yield 'a'
    first()
    yield 'b'
    await pause('p')
    yield 'c'
    async for x in inner(2):
        yield x
    second()
    yield 'd'
    yield 'e'

async def loop(first, second, at=None, then=nothing):
    async for x in gen(first, second):
        if x == at:
            then()
        y = x
    return y

for on, off in (trace_on, trace_off), (mon_on, mon_off):
    for args in (on, off), (nothing, nothing, 'a', on), (nothing, off, 'b', on), (on, nothing, 'e', off):
        events.clear()
        print(run(loop(*args)))
        if off not in args:
            off()
        print(len(events))
        for e in events:
            print(e)
    events.clear()
    on()
    print(run(loop(nothing, nothing)))
    off()
    for e in events:
        print(e)
`)
}

// TestAsyncForJump: a jump by f_lineno out of an async for that waits gives its
// awaitable to the expression that it goes into, and that is an asend() object.
func TestAsyncForJump(t *testing.T) {
	checkSameAsCPython(t, `
import gc, sys, types
@types.coroutine
def switch(v): return (yield v)
async def numbers(n):
    for i in range(n):
        await switch(("waits", i))
        yield i
got = []
async def loop(it):
    async for x in it:
        t = ("k".upper(),
             "l".upper())
        if type(t[0]) is not str: got.append(t[0]); return
line = loop.__code__.co_firstlineno + 3
def jump():
    got.clear()
    it = numbers(3); c = loop(it); c.send(None)
    done = []
    def trace(frame, event, arg):
        if frame.f_code is loop.__code__ and event == "call" and not done:
            done.append(1); frame.f_lineno = line; sys.settrace(None)
    sys.settrace(trace)
    try: c.send(None)
    except StopIteration: pass
    finally: sys.settrace(None)
    return it, got[0]
async def awaits(o): return await o
async def loops(o): return [x async for x in o]
def drive(c):
    out = []
    try:
        for i in range(20): out.append(c.send(None))
    except StopIteration as e: return out, e.value
    except BaseException as e: return out, type(e).__name__, str(e)
    finally: c.close()
it, o = jump(); print(type(o).__name__, o is it, o == it, len({o, it}), [type(r).__name__ for r in gc.get_referents(o)])
it, o = jump(); print(drive(awaits(o)))
it, o = jump(); print(drive(loops(o)))
it, o = jump(); print(drive(loops(it)))
it, o = jump(); print(o.send(None)); print(o.close())
`)
}
