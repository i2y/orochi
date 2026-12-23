package vm

import "testing"

// TestAsyncFor compares async for over async generators, and their
// awaitables, with CPython: values that are exceptions or tuples, awaits
// inside, errors, awaitables closed or used again, and tracing.
func TestAsyncFor(t *testing.T) {
	checkSameAsCPython(t, `
import sys, types

@types.coroutine
def pause(v):
    return (yield v)

def run(co):
    out = []
    try:
        v = co.send(None)
        while True:
            out.append(v)
            v = co.send(len(out))
    except StopIteration as e:
        out.append(('return', e.value))
    except BaseException as e:
        out.append((type(e).__name__, str(e), type(e.__context__).__name__, type(e.__cause__).__name__))
    return out

async def values():
    for v in 1, None, (1, 2), (), StopIteration(3), ValueError('v'), StopIteration, [4]:
        yield v

async def awaits():
    for i in range(3):
        x = await pause(('p', i))
        got = yield x
        print('got', got)
    await pause('last')

async def fails(exc):
    yield 1
    raise exc

async def loop(ag):
    n = []
    async for x in ag:
        n.append(repr(x))
    else:
        n.append('else')
    return n

async def comp(ag):
    return [repr(x) async for x in ag], sys.exc_info()

async def handled(ag):
    try:
        raise KeyError('k')
    except KeyError:
        async for x in ag:
            pass
        return repr(sys.exc_info()[1])

for mk in values, awaits, lambda: fails(ValueError('a')), lambda: fails(StopIteration(1)), lambda: fails(StopAsyncIteration(2)), lambda: fails(GeneratorExit()):
    for f in loop, comp, handled:
        print(run(f(mk())))

async def sends():
    ag = awaits()
    out = [await ag.asend(None), await ag.asend('s1'), await ag.__anext__()]
    a = ag.__anext__()
    try:
        await a
    except StopAsyncIteration as e:
        out.append(repr(e))
    try:
        await a
    except RuntimeError as e:
        out.append(repr(e))
    return out
print(run(sends()))

# By hand: the awaitable gives a StopIteration.
ag = values()
for i in range(9):
    a = ag.__anext__()
    try:
        next(a)
    except BaseException as e:
        print(type(e).__name__, getattr(e, 'value', None))
    try:
        a.send(None)
    except RuntimeError as e:
        print(e)

# Two at once, and one that is closed while it runs.
async def both():
    ag = awaits()
    a, b = ag.__anext__(), ag.__anext__()
    print(a.send(None))
    try:
        async for x in ag: pass
    except RuntimeError as e:
        print(e)
    try:
        await b
    except RuntimeError as e:
        print(e)
    try:
        a.send('x')
    except StopIteration as e:
        return e.value
print(run(both()))

async def closer():
    try:
        box[0].close()
    except BaseException as e:
        print('close', type(e).__name__, e)
    yield 1
    yield 2
async def closed():
    ag = closer()
    box[:] = [ag.__anext__()]
    r = await box[0]
    print(r, ag.ag_running)
    try:
        await box[0]
    except RuntimeError as e:
        print(e)
    return [x async for x in ag]
box = []
print(run(closed()))

events = []
def tracer(frame, event, arg):
    if frame.f_code.co_name in ('values', 'loop'):
        events.append((frame.f_code.co_name, event, frame.f_lineno - frame.f_code.co_firstlineno))
    return tracer
sys.settrace(tracer)
run(loop(values()))
sys.settrace(None)
print(events)
`)
}
