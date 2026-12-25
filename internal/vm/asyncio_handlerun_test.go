package vm

import (
	"context"
	"encoding/hex"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/bytecode"
)

// TestHandleRunHash compares handleRunHash with the standard library, and
// checks that the loop's call of Handle._run is one of callHandle, for the
// handles of a loop, its timers and those of other threads.
func TestHandleRunHash(t *testing.T) {
	g := newGILTest(t)
	if err := g.run(g.ts, `
import asyncio, marshal
from asyncio import base_events, events
# as it comes from a .pyc file, and has not run
events.Handle._run.__code__ = marshal.loads(memoryview(marshal.dumps(events.Handle._run.__code__)))
run = events.Handle._run
once = base_events.BaseEventLoop._run_once
Handle, TimerHandle = events.Handle, events.TimerHandle
async def main():
    for i in range(5): await asyncio.sleep(0)
    await asyncio.sleep(1e-6)
    await asyncio.sleep(1e-6)
asyncio.run(main())
`); err != "" {
		t.Fatal(err)
	}
	checkSite := func() {
		t.Helper()
		once, sites := asFunction(g.get("once")).funcCode, 0
		if framestressBuild && once.coInline == nil {
			return // it drops the caches
		}
		for pc := range once.code {
			if in := &once.code[pc]; in.Op == bytecode.OpCallNative && cacheAt(once, pc).kind == cacheCallHandle {
				sites++
			}
		}
		if sites != 1 {
			t.Errorf("%d calls of _run_once are those of callHandle", sites)
		}
	}
	checkSite()
	if err := g.run(g.ts, `
loop = asyncio.new_event_loop()
loop.call_soon_threadsafe(int); loop.call_soon_threadsafe(loop.stop); loop.run_forever()
loop.close()
asyncio.run(main())
`); err != "" {
		t.Fatal(err)
	}
	checkSite()
	code := asFunction(g.get("run")).funcCode
	sum, ok := AOTCodeHash(code)
	if got := hex.EncodeToString(sum[:]); !ok || got != handleRunHash {
		t.Fatalf("Handle._run has the hash %s: read it and callHandle again, then change handleRunHash", got)
	}
	h := g.ts.interp.handleRun
	if h == nil || h.code != code {
		t.Fatalf("callHandle does not know Handle._run: %+v", h)
	}
	calls := 0
	for pc := range code.code {
		if code.code[pc].Op.Base() == bytecode.OpCallEx {
			calls++
		}
	}
	if calls != 1 {
		t.Errorf("Handle._run has %d calls with unpacked arguments", calls)
	}
	tags := map[uint32]bool{h.types[0].tag: true, h.types[1].tag: true}
	if !tags[asType(g.get("Handle")).TpVersionTag] || !tags[asType(g.get("TimerHandle")).TpVersionTag] || tags[0] {
		t.Errorf("callHandle does not know the classes of the handles: %+v", h)
	}
}

// handleRunPrelude has a site that runs handles, warm for those of asyncio.
const handleRunPrelude = `
import asyncio, contextvars, gc, logging, sys, traceback, warnings, weakref
logging.getLogger('asyncio').addHandler(logging.NullHandler()); logging.getLogger('asyncio').propagate = False
from asyncio import events
Handle = events.Handle
loop = asyncio.new_event_loop()
var = contextvars.ContextVar('var', default=0)
def handler(loop, context):
    e = context['exception']
    print('  handler', sorted(context), type(e).__name__, str(e).split(' object at ')[0], [(f.name, f.lineno if f.name == '_run' else 0) for f in traceback.extract_tb(e.__traceback__)])
loop.set_exception_handler(handler)
def new(f, *args, cls=Handle, context=None): return cls(f, args, loop, context)
def site(h): return h._run()
def warm():
    for i in range(20): site(new(int))
def run(name, h):
    warm()
    try: print(name, site(h))
    except BaseException as e: print(name, type(e).__name__, str(e).split(' object at ')[0], [f.name for f in traceback.extract_tb(e.__traceback__)])
def stack(): return [(f.f_code.co_name, f.f_lineno if f.f_code.co_name == '_run' else 0, f.f_lasti > 0) for f in frames(sys._getframe(1))]
def frames(f):
    while f: yield f; f = f.f_back
def raises(e): raise e
`

// TestHandleRun: a handle runs as its _run does.
func TestHandleRun(t *testing.T) {
	checkSameAsCPython(t, handleRunPrelude+`
got = []
run('no arguments', new(lambda: got.append(1)))
run('arguments', new(lambda *a: got.append(a), 1, 2, 3))
run('a C function', new(got.append, 4))
run('a class', new(dict, [(1, 2)]))
print(got)
for e in ValueError(1), SystemExit(2), KeyboardInterrupt(3), GeneratorExit(4), StopIteration(5), asyncio.CancelledError(6), BaseExceptionGroup('g', [ValueError()]):
    run('raises', new(raises, e))
run('wrong arguments', new(raises))
run('not callable', new(3))
run('the exception handler raises', new(raises, ValueError(7)))

# the contexts
c = contextvars.copy_context(); c.run(var.set, 5)
run('context', new(lambda: (got.append(var.get()), var.set(6)), context=c)); print(got[-1], c[var], var.get())
run('entered', new(lambda: run('inner', new(int, context=c)), context=c))
c.run(run, 'entered outside', new(int, context=c))
run('the same handle in itself', (hs := [new(lambda: site(hs[0]), context=c)])[0])

# handles that are not as they were made
def changed(name, value):
    h = new(got.append, 8)
    if value is None: delattr(h, name)
    else: setattr(h, name, value)
    run(f'{name} {type(value).__name__}', h)
for name in '_callback', '_args', '_context': changed(name, None)
changed('_args', [9]); print(got[-1]); changed('_args', iter([10])); print(got[-1]); changed('_args', 11)
changed('_context', 12); changed('_callback', len)
class Ctx:
    def run(self, *a): print('  a context of its own', len(a))
changed('_context', Ctx())
h = new(got.append, 13); h.cancel(); run('cancelled', h)

# other classes and functions
class Sub(Handle): pass
class Prop(Handle):
    @property
    def _callback(self): return lambda *a: got.append(('property', a))
    @_callback.setter
    def _callback(self, v): pass
class Own(Handle):
    def _run(self): got.append('own'); return 'own'
class Super(Handle):
    def _run(self): super()._run(); return 'super'
class Get(Handle):
    def __getattribute__(self, name):
        if name == '_args': return ('from __getattribute__',)
        return super().__getattribute__(name)
class Gen(Handle):
    def _run(self): yield 1
class More(Handle):
    def _run(self, *more): return more
class Slots(Handle): __slots__ = ('a', '_args', 'b')
for cls in Sub, Prop, Own, Super, Get, More, Slots: run(cls.__name__, new(got.append, 14, cls=cls)); print(got[-1])
warm(); print(type(site(new(int, cls=Gen))).__name__)
run('timer', events.TimerHandle(0, got.append, (15,), loop)); print(got[-1])
run('threadsafe', new(got.append, 16, cls=events._ThreadSafeHandle)); print(got[-1])
class Duck:
    def __init__(self): self._run = lambda: 'duck'
run('duck', Duck())
Sub._args = ('class attribute',); run('modified', new(got.append, 17, cls=Sub)); print(got[-1])
orig = Handle._run
def replaced(self): got.append('replaced'); return orig(self)
Handle._run = replaced; run('replaced', new(got.append, 18)); print(got[-2:]); Handle._run = orig
code = orig.__code__
orig.__code__ = (lambda self: 'other code').__code__; run('code', new(got.append, 19)); print(got[-1]); orig.__code__ = code
run('as before', new(got.append, 20)); print(got[-1])
def deep(n): return deep(n - 1) if n else site(new(deep2, 20))
def deep2(n): return deep2(n - 1) if n else got.append('deep')
def fits(n):
    try: deep(n)
    except RecursionError: return False
    return True
loop.set_exception_handler(lambda loop, context: got.append(type(context['exception']).__name__))
warm(); sys.setrecursionlimit(150); r = [fits(n) for n in range(80, 150)]; sys.setrecursionlimit(1000)
print(True in r, False in r, 'RecursionError' in got, got.count('deep') > 5)
loop.close()
`)
}

// TestHandleRunFrame: a callback finds the frame of _run on the stack, as it
// is in the call, and what it sets for the frame holds for the rest of it.
func TestHandleRunFrame(t *testing.T) {
	checkSameAsCPython(t, handleRunPrelude+`
import _thread, signal
kept = []
def keeps():
    f = sys._getframe(1); kept.append(f)
    print('  ', f.f_code.co_qualname, f.f_lineno, f.f_lasti, sorted(f.f_locals), f.f_locals['self']._callback is keeps, f.f_back.f_code.co_name)
run('stack', new(lambda: print(stack())))
run('frame', new(keeps)); f = kept.pop(); print(f.f_lineno, f.f_locals, f.f_back is None)
def raising(): keeps(); raise ValueError('kept')
def keeps2(): kept.append(sys._getframe(1)); raise ValueError('kept')
run('frame and exception', new(keeps2)); f = kept.pop(); print(f.f_lineno, f.f_locals)
def clears():
    try: sys._getframe(1).clear()
    except RuntimeError as e: print('  ', e)
run('clear', new(clears))
def warns(): warnings.warn('here', stacklevel=2)
with warnings.catch_warnings(record=True) as w:
    warnings.simplefilter('always'); run('warning', new(warns)); print([(x.filename.rpartition('/')[2], x.lineno) for x in w])

# a trace or a profile function, or a tool, that the callback sets
gc.collect()  # else callbacks of importlib, for the locks of the modules above, can be among the events
def tracer(events):
    def trace(frame, event, arg):
        if frame.f_code.co_filename.endswith('events.py'): events.append((frame.f_code.co_name, event, frame.f_lineno))
        return trace
    return trace
def traces(how, local):
    t = tracer(seen)
    if local: sys._getframe(1).f_trace = t
    how(t)
for how in sys.settrace, sys.setprofile:
    for local in False, True:
        seen = []; run('sets ' + how.__name__, new(traces, how, local)); how(None); print(local, seen)
        seen = []; warm(); how(tracer(seen)); site(new(int)); how(None); print(local, seen)
mon = sys.monitoring; mon.use_tool_id(3, 'test'); seen = []
for name in 'PY_START', 'PY_RETURN', 'LINE', 'C_RETURN', 'CALL', 'PY_UNWIND', 'RAISE':
    mon.register_callback(3, getattr(mon.events, name), lambda code, *a, name=name: seen.append((name, a[0] if name in ('LINE', 'PY_START') else 0)) if code is Handle._run.__code__ else None)
every = mon.events.PY_START | mon.events.PY_RETURN | mon.events.LINE | mon.events.CALL | mon.events.PY_UNWIND | mon.events.RAISE
run('sets events', new(mon.set_events, 3, every)); print(seen); seen.clear()
site(new(int)); print(seen); mon.set_events(3, 0); seen.clear()
run('sets local events', new(mon.set_local_events, 3, Handle._run.__code__, every)); print(seen); seen.clear()
site(new(int)); site(new(raises, ValueError(1))); print(seen); seen.clear()
mon.set_local_events(3, Handle._run.__code__, 0); site(new(int)); print(seen); mon.free_tool_id(3)

# a signal that comes in the callback
def on_signal(n, frame): print('  signal in', frame.f_code.co_name); raise error
old = signal.signal(signal.SIGINT, on_signal)
for error in ValueError('signal'), KeyboardInterrupt('signal'): run('signal', new(_thread.interrupt_main))
signal.signal(signal.SIGINT, old)

# what a handle held goes with it
class Big:
    def __call__(self): pass
def dies(f):
    b = Big(); h = new(b) if f is None else new(f, b); refs = weakref.ref(b), weakref.ref(h)
    try: site(h)
    except SystemExit: pass
    del b, h; gc.collect(); return [r() for r in refs]
warm(); loop.set_exception_handler(lambda loop, context: None)
def leaves(b): raise SystemExit
print(dies(None), dies(lambda b: None), dies(leaves), dies(len))

# in the loop
loop.set_exception_handler(handler)
async def inner(): print(stack()); warnings.warn('task', stacklevel=3)
async def main():
    for i in range(20): await asyncio.sleep(0)
    await inner()
    await asyncio.sleep(1e-6); print(stack()); loop.call_soon(raises, ValueError('in the loop')); loop.call_soon_threadsafe(lambda: print(stack()))
    await asyncio.sleep(0); await asyncio.sleep(0)
with warnings.catch_warnings(record=True) as w:
    warnings.simplefilter('always'); loop.run_until_complete(main()); print([(x.filename.rpartition('/')[2], x.lineno) for x in w])
with warnings.catch_warnings(): warnings.simplefilter('ignore'); loop.set_debug(True); loop.run_until_complete(main())
loop.close()
`)
}

// TestHandleRunRegisters: while a callback runs, the frame of _run holds
// nothing that an earlier frame has left in its registers.
func TestHandleRunRegisters(t *testing.T) {
	g := newGILTest(t)
	ran := 0
	callback := PyCFunction_NewEx(&PyMethodDef{MlName: "callback", MlFlags: METH_NOARGS, MlMeth: methNoargs(func(ts *ThreadState, self Value) Value {
		ran++
		frame := ts.currentFrame
		code := cast[PyCodeObject](frame.fExecutable)
		if code.coQualname.goString() != "Handle._run" || code.code[frame.instrPtr].Op.Base() != bytecode.OpCallEx {
			t.Errorf("the callback runs in %s at %d", code.coQualname.goString(), frame.instrPtr)
			return Py_None
		}
		liveness := code.liveness()
		for r := code.coNlocalsplus; r < len(frame.localsplus); r++ {
			if v := frame.localsplus[r]; liveness.frameRegisterHeld(frame.instrPtr, r) && Is(v, g.get("stale")) {
				t.Errorf("register %d is live and holds what was there before", r)
			}
		}
		return Py_None
	})}, NULL, NULL)
	if PyDict_SetItemString(g.ts, g.globals, "callback", callback) < 0 {
		t.Fatal(formatExceptionForPanic(g.ts))
	}
	if err := g.run(g.ts, handleRunPrelude+"warm()\nstale = []\nh = new(callback)\n"); err != "" {
		t.Fatal(err)
	}
	chunk := g.ts.datastack
	for i := chunk.top; i < min(chunk.top+200, len(chunk.data)); i++ {
		chunk.data[i] = g.get("stale")
		chunk.dirty = max(chunk.dirty, i+1)
	}
	if PyObject_Vectorcall(g.ts, g.get("site"), []Value{g.get("h")}, nil).IsNULL() {
		t.Fatal(formatExceptionForPanic(g.ts))
	}
	if ran != 1 {
		t.Errorf("the callback ran %d times", ran)
	}
}

// TestHandleRunCancelled: the end of the context in a callback raises in the program
// after _run, and at the frame of _run when the grace has ended. It leaves the frames
// and the recursion count as they were.
func TestHandleRunCancelled(t *testing.T) {
	for _, c := range []struct {
		grace time.Duration
		stage uint32 // that the callback waits for
		where string
	}{{time.Hour, cancelSoft, "goes_on"}, {time.Nanosecond, cancelHard, "_run"}} {
		g := newGILTest(t)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		stop := PyCFunction_NewEx(&PyMethodDef{MlName: "stop", MlFlags: METH_NOARGS, MlMeth: methNoargs(func(ts *ThreadState, self Value) Value {
			cancel()
			for ts.cancel.stage.Load() != c.stage || ts.evalBreakerBits.Load()&_PY_CANCEL_BIT == 0 {
				time.Sleep(time.Millisecond)
			}
			return Py_None
		})}, NULL, NULL)
		if PyDict_SetItemString(g.ts, g.globals, "stop", stop) < 0 {
			t.Fatal(formatExceptionForPanic(g.ts))
		}
		if err := g.run(g.ts, handleRunPrelude+"def goes_on(): after.append(1)\nwarm()\nafter = []\nh = new(stop)\n"); err != "" {
			t.Fatal(err)
		}
		frame, depth, top := g.ts.currentFrame, g.ts.pyRecursionRemaining, g.ts.datastack.top
		PyThreadState_WatchContext(g.ts, ctx, c.grace)
		watch := PyThreadState_Cancellation(g.ts)
		if !PyRun_StringFlags(g.ts, []byte("site(h); goes_on()"), Py_file_input, g.globals, g.globals, nil).IsNULL() {
			t.Error("the program ended")
		}
		watch.Release()
		PyThreadState_UnwatchContext(g.ts)
		exc := PyErr_GetRaisedException(g.ts)
		if exc.IsNULL() || !Is(typeValue(Py_TYPE(exc)), typeValue(PyExc_KeyboardInterrupt)) {
			t.Fatalf("raised: %v", exc)
		}
		tb := asTraceback(PyException_GetTraceback(exc))
		for tb.tbNext != nil {
			tb = tb.tbNext
		}
		if where := PyFrame_GetCode(tb.tbFrame).coName.goString(); where != c.where {
			t.Errorf("a grace of %v: raised in %s, want %s", c.grace, where, c.where)
		}
		if g.ts.currentFrame != frame || g.ts.pyRecursionRemaining != depth || g.ts.datastack.top != top {
			t.Errorf("the frame, the recursion count or the registers are not those from before: %d and %d, %d and %d", g.ts.pyRecursionRemaining, depth, g.ts.datastack.top, top)
		}
		if n := len(asList(g.get("after")).ObItem); n != 0 {
			t.Error("the program went on")
		}
	}
}

// TestHandleRunFillTwice: the __eq__ of a key, which the lookup of a slot of a class runs,
// calls _run for an object of another class. Each has the callback of its own slots.
func TestHandleRunFillTwice(t *testing.T) {
	checkSameAsCPython(t, handleRunPrelude+`
class Key(str):
    def __hash__(self): return hash('_args')
    def __eq__(self, other):
        global inner
        if h := inner: inner = None; site(h)
        return self is other
inner, got = None, []
names = '_callback', '_args', '_context'
def make(name, slots, keys=()):
    h = type(name, (), {'__slots__': slots, '_run': Handle._run, **dict(keys)})()
    h._callback, h._args, h._context = got.append, (name,), contextvars.copy_context()
    return h
warnings.simplefilter('ignore')
# The slots are in the order of the names: those of wide are the last ones of 29.
wide, keyed = make('wide', (*'ABCDEFGHIJKLMNOPQRSTUVWXYZ', *names)), make('keyed', names, [(Key('other'), 0)])
for n in range(3):
    warm()
    type(wide).changed = type(keyed).changed = n # no lookup in the two is cached
    inner = wide
    site(keyed); site(keyed); site(wide)
    print(got); got.clear()
`)
}
