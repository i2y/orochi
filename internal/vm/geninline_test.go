package vm

import "testing"

// Differential tests of the inline execution of exact generator and
// coroutine frames by SEND and FOR_ITER (ceval_loop.go). CPython 3.15 must
// print the same: values and returns, running/suspended state, yield-from
// and await links, frame chains, exception state, close/throw, and errors.
func TestInlineSendSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import types

def leaf():
    x = yield 'leaf0'
    y = yield ('leaf1', x)
    return ('leafret', y)

lg = leaf()
def mid():
    r = yield from lg
    yield ('midgot', r)

m = mid()
print('first', next(m))
print('state0', m.gi_yieldfrom is lg, m.gi_running, lg.gi_running,
      m.gi_suspended, lg.gi_suspended)
print('send1', m.send(10))
print('state1', m.gi_yieldfrom is lg, m.gi_running, lg.gi_running)
print('send2', m.send(20))
print('state2', m.gi_yieldfrom is lg)
try:
    next(m)
except StopIteration as e:
    print('outer-stop', e.value)
print('finished', m.gi_frame, lg.gi_frame, m.gi_running, lg.gi_running)

# types.coroutine marks a generator for the coroutine protocol without
# changing the generator object's exact type.
@types.coroutine
def decorated():
    value = yield 'wait'
    return ('decorated', value)
async def use_decorated(d):
    return ('used', await d)

d = decorated()
u = use_decorated(d)
print('decorated-first', u.send(None), type(d).__name__, u.cr_await is d)
try:
    u.send(33)
except StopIteration as e:
    print('decorated-stop', e.value)

# A receiver of any other type keeps the generic send path.
class Custom:
    def __init__(self):
        self.calls = []
    def send(self, value):
        self.calls.append(value)
        if len(self.calls) == 1:
            return 'custom-yield'
        raise StopIteration('custom-return')
    def __iter__(self):
        return self
    def __next__(self):
        return self.send(None)

def use_custom(c):
    r = yield from c
    yield ('custom-result', r)

c = Custom()
u = use_custom(c)
print('custom-first', next(u), c.calls)
print('custom-next', next(u), c.calls)
try:
    next(u)
except StopIteration as e:
    print('custom-stop', e.value)

# Exhausted exact generators fall back to the protocol and produce the
# same None result in yield-from.
def empty():
    if False:
        yield
    return 'empty-return'
e = empty()
try:
    next(e)
except StopIteration as stop:
    print('empty-first-stop', stop.value)
def reuse():
    a = yield from e
    b = yield from e
    yield (a, b)
r = reuse()
print('reuse', next(r))
try:
    next(r)
except StopIteration as e:
    print('reuse-stop', e.value)
`)
}

func TestInlineSendIntrospectionSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys, traceback

def leaf():
    yield 'before'
    names = []
    frame = sys._getframe()
    while frame is not None:
        names.append(frame.f_code.co_name)
        frame = frame.f_back
    yield names
    return 'done'

def middle():
    yield from leaf()

def outer():
    yield from middle()

o = outer()
print('first', next(o))
print('chain', next(o))
try:
    next(o)
except StopIteration as e:
    print('stop', e.value)

# Tracebacks span the chain in the same order.
def raising_leaf():
    yield 0
    raise KeyError('leafraise')
def raising_middle():
    yield from raising_leaf()
def raising_outer():
    try:
        yield from raising_middle()
    except KeyError as err:
        yield [(f.name, f.lineno) for f in traceback.extract_tb(err.__traceback__)]

r = raising_outer()
print('tb-first', next(r))
print('tb', next(r))
try:
    next(r)
except StopIteration as e:
    print('tb-stop', e.value)

# A frame object materialized while a generator is running survives the
# generator's completion with the same visible contents.
def owned_frame():
    frame = sys._getframe()
    yield frame
    return 'done-frame'
def frame_outer():
    yield from owned_frame()
fo = frame_outer()
fr = next(fo)
print('owned-running', fr.f_code.co_name, fr.f_back, list(fr.f_locals))
try:
    next(fo)
except StopIteration as e:
    print('owned-stop', e.value)
print('owned-after', fo.gi_frame, fr.f_code.co_name, fr.f_back, fr.f_lineno, list(fr.f_locals))
`)
}

func TestInlineSendExceptionsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys

def show(label, f):
    try:
        print(label, f())
    except BaseException as e:
        print(label, type(e).__name__, str(e))

def leaf():
    try:
        raise ValueError('leaf-e')
    except ValueError:
        print('leaf-before', type(sys.exception()).__name__, sys.exception())
        yield 'leaf-y'
        print('leaf-after', type(sys.exception()).__name__, sys.exception())
    return 'leaf-r'

def mid():
    try:
        raise LookupError('mid-e')
    except LookupError:
        r = yield from leaf()
        print('mid-resumed', type(sys.exception()).__name__, sys.exception())
        yield ('mid', r)

print('exclist', list(mid()))

# close() propagates through the suspended yield-from chain in order.
events = []
def close_leaf():
    try:
        yield 'close-y'
    finally:
        events.append('close-leaf')
def close_mid():
    try:
        yield from close_leaf()
    finally:
        events.append('close-mid')
cm = close_mid()
print('close-first', next(cm))
cm.close()
print('close-events', events, cm.gi_frame)

# throw() enters the leaf first; a leaf can catch, yield, and later return.
events = []
def throw_leaf():
    try:
        yield 'throw-y'
    except KeyError as e:
        events.append(('leaf-caught', str(e)))
        yield 'leaf-caught-y'
    finally:
        events.append('leaf-finally')
    return 'leaf-return'
def throw_mid():
    try:
        r = yield from throw_leaf()
        events.append(('mid-returned', r))
    finally:
        events.append('mid-finally')
    yield 'mid-after'
tm = throw_mid()
print('throw-first', next(tm))
show('throw', lambda: tm.throw(KeyError('x')))
print('throw-events1', events)
show('throw-next', lambda: next(tm))
print('throw-events2', events)
tm.close()
print('throw-events-close', events)

# Reentrant sends and iteration fail instead of entering the running frame.
def selfsend():
    yield from selfsend_g
selfsend_g = selfsend()
show('selfsend', lambda: next(selfsend_g))
show('selfsend-finished', lambda: next(selfsend_g))

selffor_g = None
def selffor():
    for x in selffor_g:
        yield x
selffor_g = selffor()
show('selffor', lambda: next(selffor_g))

# Nested yield-from recursion reaches CPython's Python recursion limit at
# the same externally visible places for clearly shallow and deep chains.
def chain(n):
    if n == 0:
        yield 0
        return 0
    r = yield from chain(n - 1)
    return r + 1

def depth(n):
    try:
        g = chain(n)
        next(g)
        return ('ok', n)
    except RecursionError:
        return ('recerr', n)
print('depths', depth(100), depth(1000))
`)
}

func TestInlineForIterSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys

def g(n):
    for i in range(n):
        yield i * 2
    return 'hidden-return'

print('list', list(g(4)))
print('empty', list(g(0)), list(g(0)))

def outer():
    yield from g(3)
print('nested', list(outer()))

# A return in FOR_ITER exits the loop without exposing StopIteration, and
# the caller's active exception state survives the inline generator.
def child():
    yield 'c0'
    yield 'c1'
    return 'cret'
def active_exception():
    try:
        raise ValueError('active')
    except ValueError:
        before = type(sys.exception()).__name__, str(sys.exception())
        seen = []
        for x in child():
            seen.append((x, type(sys.exception()).__name__, str(sys.exception())))
        after = type(sys.exception()).__name__, str(sys.exception())
        return before, seen, after
print('active-exc', active_exception())

# FOR_ITER of an already-running exact generator is an error; of an
# exhausted one it is just empty.
selffor_g = None
def selffor():
    for x in selffor_g:
        yield x
selffor_g = selffor()
try:
    next(selffor_g)
except Exception as e:
    print('reentrant', type(e).__name__, str(e))
def finite():
    yield 1
f = finite()
print('once', list(f), 'twice', list(f), f.gi_frame)

# Custom iterables and exact iterator implementations continue through
# their protocol methods.
class Iterator:
    def __init__(self):
        self.n = 0
    def __iter__(self):
        return self
    def __next__(self):
        self.n += 1
        if self.n == 3:
            raise StopIteration
        return ('custom', self.n)
print('custom', [x for x in Iterator()])
print('builtin', [x for x in iter([1, 2])], [x for x in iter(range(2))])
`)
}

func TestInlineGeneratorSweepSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import gc

# gc.collect sweeps the frames suspended at SEND. Their iterator and sent
# value registers must remain live for the next send.
def leaf():
    gc.collect()
    yield 'leaf-y'
    gc.collect()
    return 'leaf-r'
def outer():
    result = yield from leaf()
    yield ('outer', result)
o = outer()
print('first', next(o))
print('second', next(o))
try:
    next(o)
except StopIteration as e:
    print('stop', e.value)

# The same applies to an await chain.
class Wait:
    def __await__(self):
        value = yield 'wait'
        return value
async def coro_leaf():
    gc.collect()
    value = await Wait()
    gc.collect()
    return ('leaf', value)
async def coro_outer():
    result = await coro_leaf()
    return ('outer', result)
c = coro_outer()
print('coro-first', c.send(None))
try:
    c.send('x')
except StopIteration as e:
    print('coro-stop', e.value)

# And to FOR_ITER over a generator temporary.
def small():
    gc.collect()
    yield 1
    gc.collect()
    yield 2
print('for-temp', [x for x in small()])
`)
}

func TestInlineSendAsyncGeneratorStateSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
class Wait:
    def __await__(self):
        value = yield 'wait'
        return value
async def leaf():
    return await Wait()
async def agen():
    value = await leaf()
    yield ('ag', value)
    yield 'done'

def show(label, f):
    try:
        print(label, f())
    except BaseException as e:
        print(label, type(e).__name__, str(e))

ag = agen()
aw = ag.__anext__()
print('initial', type(ag).__name__, ag.ag_running, ag.ag_suspended, ag.ag_await, type(aw).__name__)
print('first', aw.send(None))
print('awaiting', ag.ag_running, ag.ag_suspended, type(ag.ag_await).__name__)
show('second', lambda: aw.send('x'))
print('afteryield', ag.ag_running, ag.ag_suspended, ag.ag_await)
show('close', lambda: ag.aclose().send(None))
print('closed', ag.ag_frame, ag.ag_running)
`)
}

func TestGeneratorAllocationSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import gc, weakref

def make_gen_function(n):
    lines = ['def f(a):']
    for i in range(n):
        lines.append('    x%d = a + %d' % (i, i))
    lines.append('    yield a')
    lines.append('    return %d' % n)
    ns = {}
    exec('\n'.join(lines), ns)
    return ns['f']

# Exercise frame storage in every small-inline size class and in a large
# external backing array. The class boundary itself is not observable, so
# the program prints only execution, closing and weak-reference behavior.
for n in (0, 1, 2, 4, 6, 8, 10, 12, 14, 16, 18, 20, 22, 24, 26, 30, 34, 45):
    f = make_gen_function(n)
    g = f(3)
    events = []
    wr = weakref.ref(g, lambda r, events=events: events.append('dead'))
    print('gen', n, next(g), g.close(), wr() is g)
    del g
    gc.collect()
    print('gen-dead', n, wr() is None, events)

# Argument binding happens in storage that is already part of the generator
# allocation. Cover simple positional binding, defaults, keyword calls and
# binding errors.
def bindgen(a, b=2, *args, c=4, **kw):
    yield (a, b, args, c, kw)
print('bind1', next(bindgen(1)))
print('bind2', next(bindgen(1, 3, 5, 6, c=7, d=8)))
try:
    bindgen()
except TypeError as e:
    print('bind-error1', str(e))
try:
    bindgen(1, unknown=2)
except TypeError as e:
    print('bind-error2', str(e))

def make_coro_function(n):
    lines = ['async def f(a):']
    for i in range(n):
        lines.append('    x%d = a + %d' % (i, i))
    lines.append('    return a + %d' % n)
    ns = {}
    exec('\n'.join(lines), ns)
    return ns['f']

for n in (0, 4, 10, 18, 24, 34):
    f = make_coro_function(n)
    c = f(2)
    try:
        c.send(None)
    except StopIteration as e:
        print('coro', n, e.value)
    print('coro-state', n, c.cr_frame, c.cr_running)
`)
}
