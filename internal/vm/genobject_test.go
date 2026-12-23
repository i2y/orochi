package vm

// Differential tests of generators, coroutines and asynchronous generators
// (genobject.go).

import "testing"

// TestThrowIntoUnstartedGenerator checks throw() into a generator that has
// not started: the exception is raised before the first RESUME, where no
// handler covers it, so StopIteration comes out as it is.
func TestThrowIntoUnstartedGenerator(t *testing.T) {
	checkSameAsCPython(t, `
import sys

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
    print(g.gi_state, g.gi_frame)
    show('next', lambda: next(g))
    x = (i for i in [1])
    show('genexpr', lambda: x.throw(exc))
    c = coro()
    show('coro', lambda: c.throw(exc))
    print(c.cr_state)
    w = coro().__await__()
    show('wrapper', lambda: w.throw(exc))
    a = agen()
    show('agen', lambda: drive(a.athrow(exc)))
    print(a.ag_state)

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

// TestYieldFromSequence checks gi_yieldfrom of a yield from over the types
// that need no iterator object: it is the sequence itself.
func TestYieldFromSequence(t *testing.T) {
	checkSameAsCPython(t, `
def gen(x):
    return (yield from x)

class L(list):
    pass
class T(tuple):
    pass
class S(str):
    pass
class B(bytes):
    pass

values = [[1, 2], (1, 2), 'ab', '\u3042b', b'ab', bytearray(b'ab'), range(2), {1: 2}, {1},
          L([1, 2]), T((1, 2)), S('ab'), B(b'ab'), iter([1, 2]), iter((1, 2)), iter('ab'), iter(b'ab')]
for v in values:
    g = gen(v)
    print(type(v).__name__, g.gi_yieldfrom, next(g), end=' ')
    print(type(g.gi_yieldfrom).__name__, g.gi_yieldfrom is v)
    try:
        g.send(3)
    except AttributeError as e:
        print(e, type(e.obj).__name__, e.name)
    print(g.gi_yieldfrom)
    g = gen(v)
    try:
        next(g)
        g.throw(KeyError('k'))
    except (KeyError, StopIteration) as e:
        print(repr(e))
    print(g.gi_yieldfrom)

g = gen([1, 2])
print(list(g), g.gi_yieldfrom)
g = gen([1, 2])
next(g)
g.close()
print(g.gi_yieldfrom)
seq = [1]
g = gen(seq)
print(next(g))
seq.append(2)
print(next(g), g.gi_yieldfrom is seq)
seq.clear()
print(g.gi_yieldfrom, next(g, 'end'))
`)
}

// TestYieldFromSequenceReferents checks that gc.get_referents of a generator
// in a yield from over a list, tuple, str or bytes object finds the object
// itself, and leaves the other values of the frame as they are.
func TestYieldFromSequenceReferents(t *testing.T) {
	checkSameAsCPython(t, `
import gc

def gen(x):
    return (yield from x)

def nested(x):
    for i in range(1, 3):
        with memoryview(b'z'):
            yield from x

def kept(x):
    return [1, 1.5, True, (yield from x)]

for v in ([1, 2], (1, [2]), [], ()):
    for f in (gen, nested, kept):
        g = f(v)
        next(g, None)
        found = gc.get_referents(g)
        print(f.__name__, v, any(o is v for o in found[1:]),
              sorted({type(o).__name__ for o in found if 'iterator' in type(o).__name__}))
g = gen(iter([1, 2]))
next(g)
print([type(o).__name__ for o in gc.get_referents(g)][-2:])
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
