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
