package vm

import (
	"encoding/hex"
	"testing"
)

// TestCallSoonStockHashes compares callSoonFuncs with the standard library,
// and checks that a loop gets its handles without the methods.
func TestCallSoonStockHashes(t *testing.T) {
	g := newGILTest(t)
	if err := g.run(g.ts, `
import asyncio
from asyncio import base_events, events
L = base_events.BaseEventLoop
funcs = [L.call_soon, L._call_soon, L._check_closed, L.get_debug, events.Handle.__init__]
loop = asyncio.new_event_loop()
f = loop.create_future()
f.add_done_callback(print)
f.set_result(1)
handle = loop._ready.pop()
module = events
import _asyncio
`); err != "" {
		t.Fatal(err)
	}
	for i, f := range asList(g.get("funcs")).ObItem {
		code := asFunction(f).funcCode
		sum, ok := AOTCodeHash(code)
		if got := hex.EncodeToString(sum[:]); !ok || got != callSoonFuncs[i].hash || code.coQualname.goString() != callSoonFuncs[i].qualname {
			t.Errorf("%s has the hash %s: read it and callSoonStock again, then change callSoonFuncs", code.coQualname.goString(), got)
		}
	}
	state := get_asyncio_state(g.ts, g.get("_asyncio"))
	if state.callSoon.loopTag == 0 || state.callSoon.shape == nil {
		t.Errorf("callSoonStock did not take the loop: %+v", state.callSoon)
	}
	if err := g.run(g.ts, "loop.close()"); err != "" {
		t.Fatal(err)
	}
}

// TestCallSoonStock: the handles that _asyncio makes are those of
// loop.call_soon, and the methods run when a program can tell.
func TestCallSoonStock(t *testing.T) {
	checkSameAsCPython(t, `
import asyncio, collections, contextvars, gc, sys, weakref
from asyncio import base_events, events
Base = base_events.BaseEventLoop
var = contextvars.ContextVar('var', default=0)
log = []
def cb(f): log.append((f.result(), var.get()))
def new(cls=asyncio.SelectorEventLoop): return cls()
def done(loop, value=1, callback=cb, n=1):
    f = loop.create_future()
    for i in range(n): f.add_done_callback(callback)
    f.set_result(value)
    return f
def turn(loop):
    loop.call_soon(loop.stop, context=contextvars.copy_context()); loop.run_forever()

# a handle
loop = new()
var.set(5)
f = done(loop, 'x', n=3)
h = loop._ready[0]
print(len(loop._ready), type(h) is events.Handle, h._callback is cb, h._args == (f,), h._loop is loop, h._cancelled, h._repr,
      h._source_traceback, type(h.get_context()), h.get_context()[var], h.cancelled())
print(repr(h)[:18], h.__slots__ == events.Handle.__slots__, hasattr(h, '__dict__'))
r = weakref.ref(h); print(r() is h)
h2 = loop.call_soon(cb, f)
print({k: type(getattr(h, k)) is type(getattr(h2, k)) for k in ('_callback', '_args', '_cancelled', '_loop', '_source_traceback', '_repr', '_context')})
h.cancel(); print(h._callback, h._args, h.cancelled()); h2.cancel()
var.set(6)
turn(loop); print(log); log.clear()
h._args = 1; h._repr = 'r'; print(repr(h))
del h; gc.collect(); print(r())

# tasks
async def steps(n):
    for i in range(n): await asyncio.sleep(0)
    return var.get()
async def several(): return await asyncio.gather(*[steps(i) for i in range(5)])
print(loop.run_until_complete(steps(3)), loop.run_until_complete(several()))

# what a program changes
def show(what, loop, value=1):
    try: done(loop, value)
    except Exception as e: print(what, type(e).__name__, e)
    else:
        if not loop._closed: turn(loop)
        print(what, log)
    log.clear()
def noting(name, f):
    def wrapper(*args, **kw):
        log.append((name, len(args), sorted(kw)))
        return f(*args, **kw)
    return wrapper
for name in ('call_soon', '_call_soon', '_check_closed', 'get_debug'):
    orig = getattr(Base, name)
    setattr(Base, name, noting(name, orig)); show(('class', name), loop)
    setattr(Base, name, orig); show(('class again', name), loop)
    setattr(loop, name, noting(name, getattr(loop, name))); show(('loop', name), loop)
    delattr(loop, name); show(('loop again', name), loop)
    class Sub(asyncio.SelectorEventLoop): pass
    setattr(Sub, name, noting('sub ' + name, orig))
    other = new(Sub); show(('subclass', name), other); other.close()
code = Base.get_debug.__code__
Base.get_debug.__code__ = (lambda self: log.append('replaced')).__code__; show('code', loop)
Base.get_debug.__code__ = code; show('code again', loop)
init = events.Handle.__init__
events.Handle.__init__ = noting('init', init); show('init', loop)
events.Handle.__init__ = init; show('init again', loop)
class Handle(events.Handle):
    def __init__(self, *args): log.append('mine'); super().__init__(*args)
orig = events.Handle
events.Handle = Handle; show('Handle', loop)
events.Handle = orig; show('Handle again', loop)
events.Handle.__setattr__ = lambda self, k, v: (log.append(k), object.__setattr__(self, k, v))[1]
show('setattr', loop)
del events.Handle.__setattr__
show('setattr again', loop)
class Attr(asyncio.SelectorEventLoop):
    def __getattribute__(self, name):
        if name == 'call_soon': log.append('looked up')
        return super().__getattribute__(name)
other = new(Attr); show('getattribute', other); other.close()
class Prop(asyncio.SelectorEventLoop):
    @property
    def _debug(self): log.append('debug?'); return False
    @_debug.setter
    def _debug(self, value): pass
other = new(Prop); log.clear(); show('property', other); other.close()

# defaults, the module events, more of the class Handle, the dict and the class of the loop
Base.call_soon.__kwdefaults__ = {'context': 5}; Base.call_soon.__defaults__ = (1, 2); show('defaults', loop)
Base.call_soon.__kwdefaults__ = {'context': None}; Base.call_soon.__defaults__ = None; show('defaults again', loop)
init.__defaults__ = (7,); show('defaults of Handle', loop); init.__defaults__ = None; show('no default', loop); init.__defaults__ = (None,)
import types
def with_events(what, module):
    # the loop itself runs with its own
    if module is None: del base_events.events
    else: base_events.events = module
    try: done(loop)
    except Exception as e: print(what, type(e).__name__, e)
    base_events.events = events
    turn(loop); print(what, log); log.clear(); show('events again', loop)
with_events('namespace', types.SimpleNamespace(Handle=Handle))
other_events = types.ModuleType('events'); other_events.Handle = Handle
with_events('another module', other_events); with_events('no events', None)
for i in range(200): setattr(base_events, f'name{i}', i); setattr(events, f'name{i}', i)
show('larger modules', loop)
slot = events.Handle._repr
events.Handle._repr = property(lambda self: None, lambda self, v: log.append(('_repr', v))); show('slot', loop)
events.Handle._repr = slot; show('slot again', loop)
events.Handle.more = 1; show('attribute of Handle', loop); del events.Handle.more
vars(loop)['call_soon'] = noting('dict', loop.call_soon); show('dict', loop); del vars(loop)['call_soon']; show('dict again', loop)
d = loop.__dict__; loop.__dict__ = dict(d); show('new dict', loop); loop.__dict__ = d; show('old dict', loop)
class Mine(asyncio.SelectorEventLoop):
    def _call_soon(self, *args): log.append('mine'); return super()._call_soon(*args)
cls = type(loop); loop.__class__ = Mine; show('class of the loop', loop); loop.__class__ = cls; show('class again', loop)
class Slots(asyncio.SelectorEventLoop): __slots__ = ('more', '_debug2')
class Getattr(asyncio.SelectorEventLoop):
    def __getattr__(self, name): log.append(name); raise AttributeError(name)
for c in Slots, Getattr:
    other = new(c); log.clear(); show(c.__name__, other); other.set_debug(True); log.clear(); done(other)
    print(other._ready[-1]._source_traceback is None); turn(other); log.clear(); other.close(); show('closed', other)
copied = types.FunctionType(Base._call_soon.__code__, {'events': types.SimpleNamespace(Handle=Handle)})
orig = Base._call_soon; Base._call_soon = copied; show('same code, other globals', loop); Base._call_soon = orig; show('again', loop)
copied = types.FunctionType(orig.__code__, vars(base_events)); Base._call_soon = copied; show('a copy', loop); Base._call_soon = orig

# the state of the loop
loop._ready = collections.deque(maxlen=1); done(loop, 1, n=3); print(len(loop._ready))
class Deque(collections.deque):
    def append(self, x): log.append('append'); super().append(x)
loop._ready = Deque(); show('deque', loop)
loop._ready = collections.deque(); show('deque again', loop)
for i in range(40): setattr(loop, f'more{i}', i)
show('many attributes', loop)
loop.close(); show('closed', loop)
loop = new()
loop.set_debug(True)
done(loop); h = loop._ready[-1]; print(h._source_traceback is not None, h._source_traceback[-1].name)
turn(loop); loop.set_debug(False); log.clear(); show('no debug', loop)

loop._debug = 0; show('debug 0', loop); loop._debug = 1; done(loop); print(loop._ready[-1]._source_traceback is None); turn(loop); log.clear()
loop._debug = False; loop._closed = 0; show('closed 0', loop); loop._closed = False
del loop._ready
try: done(loop)
except AttributeError as e: print(e)
loop._ready = collections.deque(); show('ready again', loop)
import contextvars as cv
ctx = cv.Context(); f = loop.create_future(); f.add_done_callback(cb, context=ctx); f.set_result('own'); print(loop._ready[-1].get_context() is ctx)
f = loop.create_future(); f.set_result('none'); f.add_done_callback(cb, context=None); print(type(loop._ready[-1].get_context()))
for h in list(loop._ready): h2 = h.cancelled()
turn(loop); print(log); log.clear()

# another thread, in debug mode and not
import threading
def in_thread(debug):
    out = []
    def body():
        try: done(loop, 'thread'); out.append(len(loop._ready))
        except Exception as e: out.append((type(e).__name__, str(e)))
    async def main():
        t = threading.Thread(target=body); t.start(); t.join(); return out
    loop.set_debug(debug)
    try: return loop.run_until_complete(main())
    finally: loop.set_debug(False)
print(in_thread(False), in_thread(True)); loop._ready.clear(); log.clear()

# tracing sees the methods
def names(set_hook):
    seen = []
    def hook(frame, event, arg):
        if event == 'call' and frame.f_code.co_filename.endswith('events.py'): seen.append(frame.f_code.co_name)
    f = loop.create_future(); f.add_done_callback(cb)
    set_hook(hook)
    f.set_result(1)
    set_hook(None)
    loop._ready.clear()
    return seen
print(names(sys.settrace), [n for n in dict.fromkeys(names(sys.setprofile))])
E, T = sys.monitoring.events, 3
seen = []
sys.monitoring.use_tool_id(T, 'test')
sys.monitoring.register_callback(T, E.PY_START, lambda code, pc: seen.append(code.co_qualname))
sys.monitoring.set_local_events(T, Base._call_soon.__code__, E.PY_START)
done(loop); print(seen)
sys.monitoring.set_local_events(T, Base._call_soon.__code__, 0)
sys.monitoring.set_events(T, E.PY_START); seen.clear(); done(loop); sys.monitoring.set_events(T, 0); print(seen)
sys.monitoring.free_tool_id(T)
seen.clear(); done(loop); print(seen, len(loop._ready))
loop._ready.clear(); loop.close()

# loops of several classes in turn
class A(asyncio.SelectorEventLoop): pass
class B(asyncio.SelectorEventLoop):
    def call_soon(self, *args, **kw): log.append('B'); return super().call_soon(*args, **kw)
loops = [new(), new(A), new(B)]
for i in range(6): show(i, loops[i % 3], i)
for x in loops: x.close()

# loops that are not asyncio's, as uvloop's
class Other(asyncio.AbstractEventLoop):
    def __init__(self): self._ready, self._closed, self._debug = collections.deque(), False, False
    def create_future(self): return asyncio.Future(loop=self)
    def get_debug(self): return self._debug
    def call_soon(self, callback, *args, context=None):
        log.append(('other', len(args), type(context).__name__)); h = events.Handle(callback, args, self, context); self._ready.append(h); return h
class Borrowed(Other):
    call_soon, _call_soon, _check_closed, get_debug = Base.call_soon, Base._call_soon, Base._check_closed, Base.get_debug
class Slotted(Borrowed):
    __slots__ = ('_ready', '_closed', '_debug')
for c in Other, Borrowed, Slotted:
    for i in range(2):
        loop = c(); done(loop, c.__name__)
        while loop._ready: loop._ready.popleft()._run()
        print(log); log.clear()
        loop._closed = True
        try: done(loop); print(len(loop._ready))
        except RuntimeError as e: print(e)
        log.clear()

# handles of a class with a dict, and of one with the same slots
loop = new(); Stock = events.Handle
for ns in {}, {'__slots__': ()}, {'__slots__': ('more',)}:
    events.Handle = type('Handle', (Stock,), ns); done(loop)
    h = loop._ready[-1]; print(type(h) is events.Handle, hasattr(h, '__dict__'), hasattr(type(h), 'more')); events.Handle = Stock; show('Handle', loop)

# the profiler counts the calls
import cProfile, pstats
pr = cProfile.Profile(); pr.enable(); done(loop); done(loop); pr.disable(); turn(loop); log.clear()
stats = pstats.Stats(pr).stats
print(sorted((k[2], v[0]) for k, v in stats.items() if k[0].endswith('events.py')))

# a class of loops goes away
class Gone(asyncio.SelectorEventLoop): pass
loop.close(); loop = new(Gone); show('Gone', loop); loop.close(); r = weakref.ref(Gone); r2 = weakref.ref(loop); del Gone, loop; gc.collect(); print(r(), r2())

# __new__, last: without it again the class refuses the arguments, in CPython too
loop = new(); show('stock', loop)
events.Handle.__new__ = lambda cls, *args: (log.append('new'), object.__new__(cls))[1]; show('new', loop)
del events.Handle.__new__; show('new again', loop)
loop.close()
`)
}
