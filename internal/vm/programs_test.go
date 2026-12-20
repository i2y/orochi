package vm

import (
	"bytes"
	"errors"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// programDifferences are the known differences between orochi's and
// CPython's runs of the programs of testdata/programs, by file name, with
// their reasons. A program listed here is still run; the test fails if
// its output stops differing, so the entry can be removed.
var programDifferences = map[string]string{}

// TestPrograms runs each program of testdata/programs with orochi and
// with CPython, and compares their standard output, standard error and
// exit status.
func TestPrograms(t *testing.T) {
	python := cpython(t)
	files, err := filepath.Glob(filepath.Join("..", "..", "testdata", "programs", "*.py"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no programs in testdata/programs")
	}
	for _, file := range files {
		name := filepath.Base(file)
		t.Run(strings.TrimSuffix(name, ".py"), func(t *testing.T) {
			wantOut, wantErr, wantStatus := runProgramCPython(t, python, file)
			gotOut, gotErr, gotStatus := runProgramOrochi(file)
			same := gotOut == wantOut && gotErr == wantErr && gotStatus == wantStatus
			if reason, ok := programDifferences[name]; ok {
				if same {
					t.Errorf("%s now runs as in CPython; remove it from programDifferences (%s)", name, reason)
				}
				return
			}
			if !same {
				// Behavior that changed intentionally in 3.15 matches the
				// reference instead of the oracle while the tree is ported.
				if ref, ok := cpytest.Lookup315(); ok {
					refOut, refErr, refStatus := runProgramCPython(t, ref, file)
					if gotOut == refOut && gotErr == refErr && gotStatus == refStatus {
						return
					}
				}
			}
			if gotStatus != wantStatus {
				t.Errorf("exit status %d, want %d", gotStatus, wantStatus)
			}
			if gotOut != wantOut {
				t.Errorf("stdout differs:\n%s", lineDiff(gotOut, wantOut))
			}
			if gotErr != wantErr {
				t.Errorf("stderr differs:\n%s", lineDiff(gotErr, wantErr))
			}
		})
	}
}

// TestComparisonFastPathsSameAsCPython compares with CPython the direct
// small-int and exact-float comparisons of the comparison instructions:
// ordinary and fused-branch forms, exact large int and str comparisons that
// still take the exact-type slow path, int and float subclasses (including
// the reflected-operation rule), non-bool comparison results and their
// truth conversion, exceptions, and unsupported operand errors.
func TestComparisonFastPathsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import traceback

def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        tb = traceback.extract_tb(e.__traceback__)[-1]
        print(label, type(e).__name__, e, tb.lineno, tb.colno, tb.end_colno)

def ops(a, b):
    return (a < b, a <= b, a == b, a != b, a > b, a >= b)

def branches(a, b):
    out = []
    if a < b: out.append('lt')
    if a <= b: out.append('le')
    if a == b: out.append('eq')
    if a != b: out.append('ne')
    if a > b: out.append('gt')
    if a >= b: out.append('ge')
    return out

ints = [(-3, -3), (-3, 2), (2, -3), (0, 0), (2**63 - 1, 2**63 - 1),
        (2**63, 2**63), (-2**63, 2**63), (2**100, 2**100 + 1)]
for a, b in ints:
    show(('ops', repr(a), repr(b)), lambda a=a, b=b: ops(a, b))
    show(('branches', repr(a), repr(b)), lambda a=a, b=b: branches(a, b))

floats = [(0.0, -0.0), (1.5, 2.5), (float('nan'), float('nan')),
          (float('nan'), 1.0), (float('inf'), 1e100), (-float('inf'), 0.0)]
for a, b in floats:
    show(('float-ops', repr(a), repr(b)), lambda a=a, b=b: ops(a, b))
    show(('float-branches', repr(a), repr(b)), lambda a=a, b=b: branches(a, b))

mixed = [(1, 1.0), (2**100, 1.0), (1.0, 2**100), (float('nan'), 2**100),
         (2**100, float('nan'))]
for a, b in mixed:
    show(('mixed', repr(a), repr(b)), lambda a=a, b=b: ops(a, b))

for a, b in [('a', 'b'), ('a', 'a'), ((1, 2), (1, 3)), ([1], [2]), ({}, {})]:
    show(('exact', repr(a), repr(b)), lambda a=a, b=b: ops(a, b))

class Booly:
    def __init__(self, value, name):
        self.value = value
        self.name = name
    def __bool__(self):
        print('bool', self.name)
        if self.name == 'raise':
            raise ValueError('bool broke')
        return self.value
    def __repr__(self):
        return 'Booly(%r, %r)' % (self.value, self.name)

class I(int):
    def __lt__(self, other): print('I lt', int(self), other); return Booly(True, 'lt')
    def __le__(self, other): print('I le', int(self), other); return Booly(False, 'le')
    def __eq__(self, other): print('I eq', int(self), other); return Booly(True, 'eq')
    def __ne__(self, other): print('I ne', int(self), other); return Booly(False, 'ne')
    def __gt__(self, other): print('I gt', int(self), other); return Booly(True, 'gt')
    def __ge__(self, other): print('I ge', int(self), other); return Booly(False, 'ge')
    __hash__ = int.__hash__

class F(float):
    def __lt__(self, other): print('F lt', float(self), other); return Booly(True, 'flt')
    def __le__(self, other): print('F le', float(self), other); return Booly(False, 'fle')
    def __eq__(self, other): print('F eq', float(self), other); return Booly(True, 'feq')
    def __ne__(self, other): print('F ne', float(self), other); return Booly(False, 'fne')
    def __gt__(self, other): print('F gt', float(self), other); return Booly(True, 'fgt')
    def __ge__(self, other): print('F ge', float(self), other); return Booly(False, 'fge')

for x, y in [(I(1), 2), (1, I(2)), (I(1), I(2)), (F(1.5), 2.5), (1.5, F(2.5))]:
    show(('subclass ops', type(x).__name__, type(y).__name__), lambda x=x, y=y: ops(x, y))
    show(('subclass branches', type(x).__name__, type(y).__name__), lambda x=x, y=y: branches(x, y))

class Raises:
    def __lt__(self, other): raise RuntimeError('lt broke')

class BoolRaises:
    def __lt__(self, other): return Booly(True, 'raise')

show('comparison raises', lambda: 1 < Raises())
show('comparison raises left', lambda: Raises() < 1)
show('bool raises', lambda: branches(1, BoolRaises()))

for expr in ["1 < 'a'", "'a' < 1", "1.5 < 'a'", "[] < 1"]:
    show(('error', expr), lambda expr=expr: eval(expr))

def chained(x):
    return 0 < x < 3, 3 > x > 0, x < 2 < x

show('chained', lambda: (chained(1), chained(2), chained(4)))
`)
}

// TestCallLenFastPathSameAsCPython covers the direct exact-container
// length lookup of CALL_LEN, including exact-type results, subclasses and
// overrides that must leave the fast path, shadowing of the len name, and
// the error shapes owned by the generic call protocol.
func TestCallLenFastPathSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        print(label, type(e).__name__, e)

out = []
for i in range(5):
    out.append((len([1, 2]), len((1, 2, 3)), len('abcd'), len({'a': 1})))
print('exact', out)

class PlainList(list):
    pass

class LenList(list):
    def __len__(self):
        print('LenList len')
        return 99

class LenTuple(tuple):
    def __len__(self):
        print('LenTuple len')
        return 98

class LenStr(str):
    def __len__(self):
        print('LenStr len')
        return 97

class LenDict(dict):
    def __len__(self):
        print('LenDict len')
        return 96

for obj in [PlainList([1, 2, 3]), LenList([1, 2, 3]), LenTuple((1, 2)), LenStr('xy'), LenDict(a=1)]:
    show(('len', type(obj).__name__), lambda obj=obj: len(obj))

real_len = len
def fake_len(x):
    print('fake len')
    return 42

len = fake_len
print('shadowed', len([1, 2, 3]))
len = real_len
print('restored', len([1, 2, 3]))

show('no args', lambda: len())
show('two args', lambda: len([], []))
show('kwarg', lambda: len(x=[]))
show('object', lambda: len(object()))

class Negative:
    def __len__(self):
        return -1

class Huge:
    def __len__(self):
        return 2**70

class NonInt:
    def __len__(self):
        return '4'

for cls in [Negative, Huge, NonInt]:
    show(('bad len', cls.__name__), lambda cls=cls: len(cls()))
`)
}

// TestEvalFastPathsSameAsCPython covers the exact-type operations that
// the split eval loop runs without leaving evalFast: unary numeric
// operations, truth-tested branches, tuple/list indexing, sequence
// unpacking, and the GET_LEN/MatchMapping/MatchSequence operations of
// pattern matching. Subclasses and overrides must leave those fast paths.
func TestEvalFastPathsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        print(label, type(e).__name__, e)

def unary(v):
    return (+v, -v, ~v)

for v in [0, 1, -2, 2**63 - 1, -2**63, 2**80, 1.5, -0.0, float('nan')]:
    show(('unary', type(v).__name__, repr(v)), lambda v=v: unary(v))
show('unary float error', lambda: ~1.5)

class INeg(int):
    def __neg__(self):
        print('INeg neg')
        return 'custom neg'
    def __pos__(self):
        print('INeg pos')
        return 'custom pos'
    def __invert__(self):
        print('INeg invert')
        return 'custom invert'

class FNeg(float):
    def __neg__(self):
        print('FNeg neg')
        return 'custom float neg'

print('int subclass unary', +INeg(3), -INeg(3), ~INeg(3))
print('float subclass unary', -FNeg(1.5))

class TruthList(list):
    def __bool__(self):
        print('TruthList bool')
        return True

class LenTuple(tuple):
    def __len__(self):
        print('LenTuple len')
        return 1

def truth(v):
    if v:
        a = 'T'
    else:
        a = 'F'
    if not v:
        b = 'T'
    else:
        b = 'F'
    return a + b

values = [0, 1, -1, 0.0, -0.0, 1.5, '', 'x', [], [1], (), (1,), {}, {'a': 1}, None, True, False, TruthList([]), LenTuple()]
print('truth', [truth(v) for v in values])

class IndexList(list):
    def __getitem__(self, key):
        print('IndexList getitem', key)
        return 'list custom'

class IndexTuple(tuple):
    def __getitem__(self, key):
        print('IndexTuple getitem', key)
        return 'tuple custom'

items = [10, 20, 30]
tup = ('a', 'b', 'c')
print('indexes', items[0], items[-1], tup[1], tup[-2])
show('list index error', lambda: items[3])
show('tuple index error', lambda: tup[-4])
print('subclass indexes', IndexList([1, 2])[0], IndexTuple((1, 2))[-1])

def unpacks():
    a, b = (1, 2)
    c, d = [3, 4]
    return a, b, c, d
print('unpack', unpacks())
show('unpack tuple error', lambda: (lambda x, y: (x, y))(*(1,)))
def unpack_short():
    x, y = [1]
show('unpack list error', unpack_short)

def match_values(v):
    match v:
        case [x, y]:
            seq = ('two', x, y)
        case [x, y, *rest]:
            seq = ('more', x, y, rest)
        case _:
            seq = ('other',)
    match v:
        case {'a': x}:
            mp = ('map', x)
        case _:
            mp = ('not-map',)
    return seq, mp

for v in [[1, 2], [1, 2, 3], (1, 2), {'a': 5}, {'b': 6}, 'ab']:
    print('match', repr(v), match_values(v))
`)
}

func TestFrameLifetimePoppedFrames(t *testing.T) {
	checkSameAsCPython(t, `import sys, gc, weakref

sys.setrecursionlimit(8000)

class C: pass

def basic():
    def make():
        o = C()
        return weakref.ref(o)
    r = make()
    def check():
        gc.collect()
        return r()
    return check()
print('basic', basic())

def function_object():
    def make():
        def inner():
            pass
        return weakref.ref(inner)
    r = make()
    gc.collect()
    return r()
print('function', function_object())

holder = []
class InitC:
    def __init__(self):
        holder.append(weakref.ref(self))
def init_object():
    holder.clear()
    InitC()
    gc.collect()
    return holder[0]()
print('init', init_object())

def deep_object():
    def deep(n):
        if n == 0:
            return weakref.ref(C())
        return deep(n - 1)
    r = deep(5000)
    gc.collect()
    return r()
print('deep', deep_object())

def closure_object():
    def make():
        o = C()
        r = weakref.ref(o)
        def inner():
            return o
        return r
    r = make()
    gc.collect()
    return r()
print('closure-local', closure_object())

def closure_function():
    def make():
        o = C()
        def inner():
            return o
        return weakref.ref(inner)
    r = make()
    gc.collect()
    return r()
print('closure-function', closure_function())
`)
}

func TestFrameLifetimeSuspendedFrames(t *testing.T) {
	checkSameAsCPython(t, `import asyncio, gc, weakref

class C: pass
holder = []

def generator_dead_temp():
    def gen():
        holder.append(weakref.ref(C()))
        yield
    holder.clear()
    g = gen()
    next(g)
    gc.collect()
    answer = holder[0]()
    g.close()
    return answer
print('generator-dead-temp', generator_dead_temp())

def generator_live_local():
    def gen():
        o = C()
        holder.append(weakref.ref(o))
        yield
    holder.clear()
    g = gen()
    next(g)
    gc.collect()
    alive = holder[0]() is not None
    g.close()
    return alive
print('generator-live-local', generator_live_local())

class Awaitable:
    def __await__(self):
        yield

def coroutine_dead_temp():
    async def co():
        holder.append(weakref.ref(C()))
        await Awaitable()
    holder.clear()
    c = co()
    c.send(None)
    gc.collect()
    answer = holder[0]()
    c.close()
    return answer
print('coroutine-dead-temp', coroutine_dead_temp())

async def asyncgen_dead_temp():
    async def agen():
        holder.append(weakref.ref(C()))
        yield
    holder.clear()
    ag = agen()
    await ag.__anext__()
    gc.collect()
    answer = holder[0]()
    await ag.aclose()
    return answer
print('asyncgen-dead-temp', asyncio.run(asyncgen_dead_temp()))

class InitC:
    def __init__(self):
        holder.append(weakref.ref(self))

def yielded_input():
    def gen():
        yield InitC()
    holder.clear()
    g = gen()
    next(g)
    gc.collect()
    answer = holder[0]()
    g.close()
    return answer
print('yielded-input', yielded_input())

def suspension_temp():
    def gen():
        result = [InitC(), (yield)]
        return result
    holder.clear()
    g = gen()
    next(g)
    gc.collect()
    before = holder[0]() is not None
    try:
        g.send(2)
    except StopIteration as e:
        value = e.value
    else:
        value = 'missing'
    del value
    gc.collect()
    after = holder[0]()
    return before, after
print('suspension-temp', suspension_temp())
`)
}

func TestFrameLifetimeThreads(t *testing.T) {
	checkSameAsCPython(t, `import gc, threading, weakref

class C: pass
holder = []
started = threading.Event()
release = threading.Event()

def worker():
    holder.append(weakref.ref(C()))
    started.set()
    release.wait()

t = threading.Thread(target=worker)
t.start()
started.wait()
gc.collect()
print('thread-dead-temp', holder[0]())
release.set()
t.join()
`)
}

func TestFrameLifetimeIntrospection(t *testing.T) {
	checkSameAsCPython(t, `import sys, gc, weakref

class C: pass
holder = []

def getframe_lifetime():
    def make():
        o = C()
        holder.append(weakref.ref(o))
        return sys._getframe()
    holder.clear()
    f = make()
    gc.collect()
    before = holder[0]() is not None
    names = sorted(f.f_locals)
    f.clear()
    gc.collect()
    after = holder[0]()
    return before, names, after
print('getframe', getframe_lifetime())

def frame_clear_executing():
    try:
        sys._getframe().clear()
    except BaseException as e:
        return type(e).__name__, str(e)
    return 'no error'
print('frame-clear-executing', frame_clear_executing())

def traceback_lifetime():
    def raiseit():
        o = C()
        holder.append(weakref.ref(o))
        raise ValueError('traceback test')
    def capture():
        try:
            raiseit()
        except ValueError as e:
            return e.__traceback__
    holder.clear()
    tb = capture()
    gc.collect()
    before = holder[0]() is not None
    tb = None
    gc.collect()
    after = holder[0]()
    return before, after
print('traceback', traceback_lifetime())
`)
}

func TestAsyncioCFutureSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `import asyncio, _asyncio, contextvars, inspect

def show(label, f):
    try:
        print(label, 'ok', repr(f()))
    except BaseException as e:
        print(label, 'err', type(e).__name__, str(e))

async def main():
    loop = asyncio.get_running_loop()
    print('types', _asyncio.Future.__module__, _asyncio.Task.__module__, type(iter(_asyncio.Future(loop=loop))).__name__)
    print('mro', [c.__name__ for c in _asyncio.Task.__mro__])
    print('flags', _asyncio.Future.__flags__, _asyncio.Task.__flags__)
    print('generic', type(_asyncio.Future[int]).__name__, type(_asyncio.Task[int]).__name__)
    show('sig-future', lambda: str(inspect.signature(_asyncio.Future)))
    show('sig-task', lambda: str(inspect.signature(_asyncio.Task)))

    show('ctor-positional-loop', lambda: _asyncio.Future(loop))
    show('ctor-extra-positional', lambda: _asyncio.Future(loop=loop, x=1))
    f = _asyncio.Future(loop=loop)
    print('initial', f.done(), f.cancelled(), f._state, f.get_loop() is loop,
            f._callbacks is None, f._result is None, f._exception is None,
            f._cancel_message is None, f._asyncio_awaited_by is None)
    show('result-pending', f.result)
    show('exception-pending', f.exception)
    show('result-arg', lambda: f.result(1))
    show('exception-arg', lambda: f.exception(1))
    show('set-result-noarg', lambda: f.set_result())
    show('set-result-kw', lambda: f.set_result(result=1))
    show('set-exception-type', lambda: f.set_exception(1))
    show('blocking-delete', lambda: f.__delattr__('_asyncio_future_blocking'))

    f.set_result(('r', 1))
    print('finished', f.done(), f.cancelled(), f._state, f.result(), f.exception() is None,
            f._result, f._exception is None)
    show('set-again', lambda: f.set_result(2))

    e = ValueError('bad')
    f2 = _asyncio.Future(loop=loop)
    f2.set_exception(e)
    print('exception-done', f2.done(), f2.exception() is e, f2._exception is e, callable(f2.result))
    show('exception-result-raises', f2.result)

    f3 = _asyncio.Future(loop=loop)
    print('cancel', f3.cancel('why'), f3.cancel('again'), f3.done(), f3.cancelled(), f3._state, f3._cancel_message)
    show('cancelled-result', f3.result)
    show('cancelled-exception', f3.exception)

    calls = []
    f4 = _asyncio.Future(loop=loop)
    def cb1(fut): calls.append(('one', fut is f4, str(contextvars.copy_context().get(cv))))
    def cb2(fut): calls.append(('two', fut is f4, str(contextvars.copy_context().get(cv))))
    cv = contextvars.ContextVar('cv', default='d')
    f4.add_done_callback(cb1)
    token = cv.set('inner')
    f4.add_done_callback(cb2, context=contextvars.copy_context())
    cv.reset(token)
    print('callback-list', len(f4._callbacks), [x.__name__ for x, ctx in f4._callbacks])
    print('remove-missing', f4.remove_done_callback(lambda f: None))
    f4.set_result(None)
    await asyncio.sleep(0)
    await asyncio.sleep(0)
    print('callback-calls', calls)
    print('remove-existing-after', f4.remove_done_callback(cb1), f4._callbacks is None)

    class F(_asyncio.Future):
        pass
    uf = F.__new__(F)
    show('uninit-get-loop', uf.get_loop)
    show('uninit-done', uf.done)
    show('uninit-cancelled', uf.cancelled)
    show('uninit-result', uf.result)
    print('uninit-loop-attr', uf._loop is None)
    class CancelF(_asyncio.Future):
        def __init__(self, **kw):
            super().__init__(**kw)
            self.cancel_calls = 0
        def cancel(self, msg=None):
            self.cancel_calls += 1
            return super().cancel(msg)
    cf = CancelF(loop=loop)
    print('subclass-cancel', cf.cancel('x'), cf.cancel_calls, cf.cancelled())
    show('subclass-cancel-result', cf.result)
    await asyncio.sleep(0)

asyncio.run(main())
`)
}

func TestAsyncioCTaskSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `import asyncio, _asyncio, contextvars, re

def show(label, f):
    try:
        print(label, 'ok', re.sub(r'0x[0-9a-f]+', '0xADDR', repr(f())))
    except BaseException as e:
        print(label, 'err', type(e).__name__, str(e))

async def simple(value=1):
    return value

async def blocking():
    await asyncio.Future()

async def main():
    loop = asyncio.get_running_loop()
    c = simple()
    nt0 = _asyncio.Task(c)
    print('task-no-loop', type(nt0).__name__, nt0.get_loop() is loop)
    print('task-no-loop-result', await nt0)
    t = _asyncio.Task(simple(7), loop=loop, name=123)
    print('init', type(t).__name__, t.get_name(), t.get_coro().__class__.__name__,
            t.get_context() is not None, t.cancelling(), t.uncancel(), t._fut_waiter is None,
            t._must_cancel, t._log_destroy_pending)
    show('task-set-result', lambda: t.set_result(1))
    show('task-set-exception', lambda: t.set_exception(ValueError()))
    print('task-await', await t, t.done(), t.result())
    print('stack-done', len(t.get_stack()), t.get_stack(limit=1))
    show('get-stack-pos', lambda: t.get_stack(1))
    show('print-stack-badkw', lambda: t.print_stack(file=None, x=1))
    print('cancel-done', t.cancel('late'), t.cancelling())

    show('task-noncoro', lambda: _asyncio.Task(1, loop=loop))
    badc = simple()
    show('task-extra-arg', lambda: _asyncio.Task(badc, loop, None, None, False, 1))
    badc.close()

    v = contextvars.ContextVar('v', default='unset')
    v.set('outer')
    async def context_task():
        return v.get()
    print('context-copy', await _asyncio.Task(context_task(), loop=loop))
    ctx = contextvars.copy_context()
    v.set('changed')
    print('context-explicit', await _asyncio.Task(context_task(), loop=loop, context=ctx), v.get())

    wt = _asyncio.Task(blocking(), loop=loop, name='waiter')
    await asyncio.sleep(0)
    print('before-cancel', wt.done(), wt.cancelling(), type(wt._fut_waiter).__name__)
    print('cancel-pending', wt.cancel('stop'), wt.cancelling(), wt._cancel_message)
    try:
        await wt
    except BaseException as e:
        print('cancel-propagation', type(e).__name__, e.args)
    print('after-cancel', wt.done(), wt.cancelled(), wt.cancelling(), wt.uncancel(), wt.cancelling())

    class T(_asyncio.Task):
        def cancel(self, msg=None):
            count = getattr(self, 'cancel_count', 0) + 1
            self.cancel_count = count
            return super().cancel(msg)
    st = T(blocking(), loop=loop)
    await asyncio.sleep(0)
    print('subclass-cancel', st.cancel('sub'), st.cancel_count)
    try:
        await st
    except BaseException as e:
        print('subclass-cancel-exc', type(e).__name__, e.args)

    class DummyLoop:
        pass
    badc = simple()
    show('task-bad-loop', lambda: _asyncio.Task(badc, loop=DummyLoop()))
    badc.close()

    events = []
    async def eager_coro():
        events.append('eager-start')
        await asyncio.sleep(0)
        events.append('eager-finish')
        return 9
    old_factory = loop.get_task_factory()
    def factory(loop, coro, **kwargs):
        return _asyncio.Task(coro, loop=loop, eager_start=True, **kwargs)
    loop.set_task_factory(factory)
    try:
        et = asyncio.create_task(eager_coro())
        events.append('after-create')
        print('eager-events', events, et.done())
        print('eager-result', await et, events)
    finally:
        loop.set_task_factory(old_factory)

    class NonFuture:
        def __init__(self):
            self.inner = loop.create_future()
            self.blocking = True
            self.callbacks = []
            self.cancel_calls = []
        @property
        def _asyncio_future_blocking(self):
            return self.blocking
        @_asyncio_future_blocking.setter
        def _asyncio_future_blocking(self, value):
            self.blocking = value
        def add_done_callback(self, cb, *, context=None):
            self.callbacks.append((cb, context))
            self.inner.add_done_callback(cb, context=context)
        def get_loop(self):
            return loop
        def result(self):
            events.append('nonfuture-result')
            return self.inner.result()
        def done(self):
            return self.inner.done()
        def __await__(self):
            result = yield self
            return result
        def cancel(self, msg=None):
            self.cancel_calls.append(msg)
            return self.inner.cancel(msg)
    nf = NonFuture()
    async def wait_nonfuture():
        return await nf
    nt = asyncio.create_task(wait_nonfuture())
    await asyncio.sleep(0)
    loop.call_soon(nf.inner.set_result, 'nf')
    print('nonfuture', await nt, len(nf.callbacks), nf.cancel_calls)

    print('current-is-none-outside-tasks', asyncio.current_task() is not None)
    all_now = asyncio.all_tasks()
    print('all-tasks', len(all_now), nt in all_now, asyncio.current_task() in all_now)
    show('current-bad-loop', lambda: _asyncio.current_task(object()))
    show('all-bad-loop', lambda: _asyncio.all_tasks(object()))

asyncio.run(main())
`)
}

func TestAsyncioMachinerySameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `import asyncio, _asyncio, contextvars, gc, re

def clean(x):
    return re.sub(r'0x[0-9a-f]+', '0xADDR', repr(x))

def show(label, f):
    try:
        print(label, 'ok', clean(f()))
    except BaseException as e:
        print(label, 'err', type(e).__name__, str(e))

async def simple():
    return 'done'

async def blocking():
    await asyncio.Future()

print('running-outside', end=' ')
try:
    _asyncio.get_running_loop()
except BaseException as e:
    print(type(e).__name__, str(e))
print('private-running-outside', _asyncio._get_running_loop())
class L: pass
l0 = L()
print('set-running-none0', _asyncio._set_running_loop(l0))
print('private-running-dummy', _asyncio._get_running_loop() is l0)
print('set-running-none1', _asyncio._set_running_loop(None))
print('private-running-none', _asyncio._get_running_loop() is None)

async def main():
    loop = asyncio.get_running_loop()
    print('running-inside', _asyncio.get_running_loop() is loop, _asyncio._get_running_loop() is loop)
    print('get-event-loop', _asyncio.get_event_loop() is loop)
    cur = asyncio.current_task()
    def enter_current():
        try:
            _asyncio._enter_task(loop, cur)
        except RuntimeError as e:
            return type(e).__name__ + ":" + str(e).split(" while ")[0].split(" <")[0]
    print('enter-current', enter_current())
    other = _asyncio.Task(simple(), loop=loop)
    def leave_other():
        try:
            _asyncio._leave_task(loop, other)
        except RuntimeError as e:
            return type(e).__name__ + ":" + str(e).split(" while ")[0].split(" <")[0]
    print('leave-other', leave_other())
    swapped = _asyncio._swap_current_task(loop, other)
    print('swap-other', swapped is cur, asyncio.current_task() is other)
    restored = _asyncio._swap_current_task(loop, swapped)
    print('swap-restore', restored is other, asyncio.current_task() is cur)
    print('other-result', await other)

    f = loop.create_future()
    fi = iter(f)
    print('futureiter-type', type(fi).__name__, type(fi).__module__, iter(f) is not fi)
    print('futureiter-send', fi.send(None) is f)
    print('futureiter-throw-before-start', end=' ')
    try:
        fi.throw(ValueError('x'))
    except BaseException as e:
        print(type(e).__name__, str(e))
    print('futureiter-close', fi.close())
    f2 = loop.create_future()
    fi2 = iter(f2)
    fi2.send(None)
    f2.set_result('fr')
    print('futureiter-finish', end=' ')
    try:
        fi2.send(None)
    except BaseException as e:
        print(type(e).__name__, getattr(e, 'value', None))

    w1 = _asyncio.Task(blocking(), loop=loop, name='w1')
    w2 = _asyncio.Task(blocking(), loop=loop, name='w2')
    gate = loop.create_future()
    async def waiter():
        return await gate
    w3 = _asyncio.Task(waiter(), loop=loop, name='w3')
    w4 = _asyncio.Task(waiter(), loop=loop, name='w4')
    await asyncio.sleep(0)
    awaited = gate._asyncio_awaited_by
    print('awaited-by', len(awaited), w3 in awaited, w4 in awaited, w1 in awaited)
    show('add-awaited-type', lambda: _asyncio.future_add_to_awaited_by(gate, object()))
    show('discard-awaited-type', lambda: _asyncio.future_discard_from_awaited_by(gate, object()))
    print('discard-one', _asyncio.future_discard_from_awaited_by(gate, w3), len(gate._asyncio_awaited_by), w4 in gate._asyncio_awaited_by)
    print('discard-missing', _asyncio.future_discard_from_awaited_by(gate, w3), len(gate._asyncio_awaited_by))
    for task in (w1, w2, w3, w4):
        task.cancel()
    await asyncio.gather(w1, w2, w3, w4, return_exceptions=True)

    events = []
    async def instant():
        events.append('instant-run')
        return 5
    et = _asyncio.Task(instant(), loop=loop, eager_start=True)
    events.append('after-init')
    print('eager-instant', et.done(), et.result(), events)
    async def failfast():
        events.append('failfast-run')
        raise ValueError('eager bad')
    ft = _asyncio.Task(failfast(), loop=loop, eager_start=True)
    print('eager-error-ready', ft.done(), events)
    show('eager-error-result', ft.result)

    class FakeTask:
        def __init__(self):
            self._done = False
        def done(self):
            return self._done
        def get_loop(self):
            return loop
    fake = FakeTask()
    print('register-fake', _asyncio._register_task(fake))
    print('fake-in-all', fake in asyncio.all_tasks(), len(asyncio.all_tasks()))
    fake._done = True
    print('fake-done-in-all', fake in asyncio.all_tasks())
    fake._done = False
    print('unregister-fake', _asyncio._unregister_task(fake), fake in asyncio.all_tasks())
    print('eager-register-fake', _asyncio._register_eager_task(fake), fake in asyncio.all_tasks())
    print('eager-unregister-fake', _asyncio._unregister_eager_task(fake), fake in asyncio.all_tasks())
    show('register-int', lambda: _asyncio._register_task(1))
    show('register-eager-int', lambda: _asyncio._register_eager_task(1))
    show('unregister-int', lambda: _asyncio._unregister_task(1))
    print('unregister-eager-int', _asyncio._unregister_eager_task(1))

asyncio.run(main())
`)
}

func TestAsyncioThreadTaskListSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `import asyncio, _asyncio, threading

holder = []

def worker():
    loop = asyncio.new_event_loop()
    async def blocking():
        await asyncio.Future()
    task = loop.create_task(blocking(), name='foreign')
    holder.append((loop, task))

t = threading.Thread(target=worker)
t.start()
t.join()
loop, task = holder[0]
tasks = _asyncio.all_tasks(loop)
print('after-thread', task in tasks, len(tasks), _asyncio.current_task(loop) is None,
      task.done(), task.get_name(), task.cancelling())
print('cancel-foreign', task.cancel('foreign stop'), task.cancelling(), task._fut_waiter is None)
try:
    loop.run_until_complete(task)
except BaseException as e:
    print('foreign-result', type(e).__name__, e.args)
print('after-drain', task.done(), task.cancelled(), len(_asyncio.all_tasks(loop)), task.cancelling())
loop.close()
`)
}

func TestAsyncioSubclassConstructorSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `import asyncio,_asyncio
async def main():
 loop=asyncio.get_running_loop()
 class F(_asyncio.Future):
  def __init__(self,*args,**kwargs):
   print('F init',len(args),sorted(kwargs))
   super().__init__(*args,**kwargs)
 f=F(loop=loop)
 print('F made',type(f).__name__,f.get_loop() is loop)
 class N(_asyncio.Future):
  def __new__(cls,*args,**kwargs):
   print('N new',cls.__name__,len(args),sorted(kwargs))
   return super().__new__(cls)
 n=N(loop=loop)
 print('N made',type(n).__name__)
 async def co():return 1
 class T(_asyncio.Task):
  def __init__(self,*args,**kwargs):
   print('T init',len(args),sorted(kwargs))
   super().__init__(*args,**kwargs)
 t=T(co(),loop=loop,eager_start=True)
 print('T made',type(t).__name__,t.result())
 class NT(_asyncio.Task):
  def __new__(cls,*args,**kwargs):
   print('NT new',cls.__name__,len(args),sorted(kwargs))
   return super().__new__(cls)
 nt=NT(co(),loop=loop,eager_start=True)
 print('NT made',type(nt).__name__,nt.result())
asyncio.run(main())
`)
}

// runProgramCPython runs file with CPython and returns its standard
// output, standard error and exit status.
func runProgramCPython(t *testing.T, python, file string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(python, "-P", "-s", "-B", file)
	cmd.Env = cpytest.Env()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	status := 0
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("python3: %v", err)
		}
		status = exitErr.ExitCode()
	}
	return stdout.String(), stderr.String(), status
}

// runProgramOrochi runs file with orochi as the orochi command does and
// returns its standard output, standard error and exit status.
func runProgramOrochi(file string) (string, string, int) {
	var stdout, stderr bytes.Buffer
	status := Py_BytesMain([]string{"orochi", "-P", "-s", "-B", file}, strings.NewReader(""), &stdout, &stderr)
	return stdout.String(), stderr.String(), processExitStatus(status)
}

// processExitStatus is the exit status that a process exiting with status
// reports, as exit() truncates it: its low 8 bits on Unix, the whole
// 32-bit value on Windows.
func processExitStatus(status int) int {
	if runtime.GOOS == "windows" {
		return int(uint32(status))
	}
	return status & 0xff
}

// runOrochi runs the Python source src in-process as `orochi -P -s -B -c
// src` does, with an empty standard input, and returns its standard output,
// standard error and exit status. Compare with runCPythonFull.
func runOrochi(src string) (string, string, int) {
	var stdout, stderr bytes.Buffer
	status := Py_BytesMain([]string{"orochi", "-P", "-s", "-B", "-c", src}, strings.NewReader(""), &stdout, &stderr)
	return stdout.String(), stderr.String(), processExitStatus(status)
}

// runCPythonFull runs the Python source src with CPython 3.14 as
// `python3 -P -s -B -c src` and returns its standard output, standard error
// and exit status.
func runCPythonFull(t testing.TB, src string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(cpython(t), "-P", "-s", "-B", "-c", src)
	cmd.Env = cpytest.Env()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	status := 0
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("python3: %v", err)
		}
		status = exitErr.ExitCode()
	}
	return stdout.String(), stderr.String(), status
}

// checkSameAsCPython runs src with orochi and with CPython and fails the
// test when their standard output, standard error or exit status differ.
// While the tree is ported to 3.15, output that matches the configured
// 3.15 reference exactly is as good as the 3.14 oracle's.
func checkSameAsCPython(t *testing.T, src string) {
	t.Helper()
	wantOut, wantErr, wantStatus := runCPythonFull(t, src)
	gotOut, gotErr, gotStatus := runOrochi(src)
	if gotStatus == wantStatus && gotOut == wantOut && gotErr == wantErr {
		return
	}
	if matches315Reference(t, src, gotOut, gotErr, gotStatus) {
		return
	}
	if gotStatus != wantStatus {
		t.Errorf("exit status %d, want %d", gotStatus, wantStatus)
	}
	if gotOut != wantOut {
		t.Errorf("stdout differs:\n%s", lineDiff(gotOut, wantOut))
	}
	if gotErr != wantErr {
		t.Errorf("stderr differs:\n%s", lineDiff(gotErr, wantErr))
	}
}

// runCPython315Full is runCPythonFull with the CPython 3.15 interpreter.
func runCPython315Full(t testing.TB, src string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(cpytest.Path315(t), "-P", "-s", "-B", "-c", src)
	cmd.Env = cpytest.Env()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	status := 0
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("python3.15: %v", err)
		}
		status = exitErr.ExitCode()
	}
	return stdout.String(), stderr.String(), status
}

// checkSameAsCPython315 is checkSameAsCPython against CPython 3.15.
func checkSameAsCPython315(t *testing.T, src string) {
	t.Helper()
	wantOut, wantErr, wantStatus := runCPython315Full(t, src)
	gotOut, gotErr, gotStatus := runOrochi(src)
	if gotStatus != wantStatus {
		t.Errorf("exit status %d, want %d\nsource:\n%s", gotStatus, wantStatus, src)
	}
	if gotOut != wantOut {
		t.Errorf("stdout differs:\n%s\nsource:\n%s", lineDiff(gotOut, wantOut), src)
	}
	if gotErr != wantErr {
		t.Errorf("stderr differs:\n%s\nsource:\n%s", lineDiff(gotErr, wantErr), src)
	}
}

// lineDiff shows the first lines where got and want differ.
func lineDiff(got, want string) string {
	g := strings.Split(got, "\n")
	w := strings.Split(want, "\n")
	var b strings.Builder
	shown := 0
	for i := 0; i < len(g) || i < len(w); i++ {
		var gl, wl string
		if i < len(g) {
			gl = g[i]
		}
		if i < len(w) {
			wl = w[i]
		}
		if gl == wl {
			continue
		}
		b.WriteString("line ")
		b.WriteString(strconv.Itoa(i + 1))
		b.WriteString(":\n  got:  ")
		b.WriteString(gl)
		b.WriteString("\n  want: ")
		b.WriteString(wl)
		b.WriteString("\n")
		if shown++; shown == 10 {
			b.WriteString("...\n")
			break
		}
	}
	return b.String()
}

// TestAdaptiveSimplePythonCallSameAsCPython covers the adaptive simple
// Python call form: monomorphic hits, replacement at polymorphic sites,
// rebinding __code__, method calls whose self occupies the NULL slot,
// keyword calls that bypass it, argument shapes too general for the simple
// frame binder, tracebacks, recursion errors, and the cache's object
// lifetime.
func TestAdaptiveSimplePythonCallSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
def fa(x):
    return "fa" + str(x)
def fb(x):
    return "fb" + str(x)
class Callable:
    def __call__(self, x):
        return "cc" + str(x)

def driver(fn, n):
    out = []
    for i in range(n):
        out.append(fn(i))
    return out
print('mono', driver(fa, 5))
print('replace', driver(fb, 4), driver(Callable(), 3), driver(fa, 2))

def alternate(which):
    if which:
        fn = fa
    else:
        fn = fb
    return fn(7)
print('poly', [alternate(bool(i % 2)) for i in range(8)])

def orig(x):
    return "orig" + str(x)
def other(x, y=9):
    return "other" + str(x) + "," + str(y)
for i in range(5):
    orig(0)
print('code-before', orig(1))
orig.__code__ = other.__code__
try:
    print('code-onearg', orig(2))
except TypeError as e:
    print('code-onearg-error', type(e).__name__, e)
print('code-twoarg', orig(2, 3))

class C:
    def m(self, x):
        return self, x
c = C()
seen = []
for i in range(5):
    seen.append(c.m(i)[1])
print('method', seen)

def z0():
    return 0
def z1(a):
    return a + 1
def z2(a, b):
    return a - b
def z3(a, b, c):
    return a + b + c
acc = 0
for i in range(30):
    acc += z0() + z1(i) + z2(i, 3) + z3(i, 1, 2)
print('arity', acc)

def blowup(n):
    if n == 0:
        raise ValueError("deep")
    return blowup(n - 1)
def middle(n):
    return blowup(n)
def top():
    try:
        middle(5)
    except ValueError as e:
        import traceback
        return [f.name for f in traceback.extract_tb(e.__traceback__)]
print('traceback', top())

def bottomless(n):
    return bottomless(n + 1)
try:
    bottomless(0)
except RecursionError as e:
    print('recursion', type(e).__name__, str(e)[:30])

def defaulted(a, b=2):
    return a + b
def variadic(a, *rest):
    return a, rest
def kwonly(a, *, b):
    return a - b
print('general', [defaulted(i) for i in range(5)],
      variadic(1, 2, 3), kwonly(7, b=2))
print('keywords', driver(fn=lambda x: x, n=2), z2(10, b=4))

def cache_lifetime():
    import gc, weakref
    def outer():
        def inner():
            pass
        calls = []
        r = weakref.ref(inner, lambda ref: calls.append('dead'))
        for i in range(5):
            inner()
        return r, calls
    r, calls = outer()
    gc.collect()
    return r(), calls
print('cache-lifetime', cache_lifetime())
`)
}
