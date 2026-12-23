package vm

import (
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
)

// TestCallGeneratorSite: the site of a call of generator functions takes the
// form for them, whichever function it is.
func TestCallGeneratorSite(t *testing.T) {
	g := newGILTest(t)
	if err := g.run(g.ts, `
def gen(a, b=2): yield a, b
async def coro(a): return a
async def agen(a): yield a
def lam(f, *args):
    return f(1)
for i in range(4):
    for f in (gen, coro, agen, gen):
        x = lam(f)
        x.aclose().close() if f is agen else x.close()
async def outer(n):
    s = 0
    for i in range(n): s += await coro(i)
    return s
def genexp(n):
    s = 0
    for i in range(n): s += sum(x for x in (1, 2, i))
    return s
assert genexp(10) == 75
x = outer(10)
try: x.send(None)
except StopIteration as e: assert e.value == 45
`); err != "" {
		t.Fatal(err)
	}
	for _, name := range []string{"lam", "outer", "genexp"} {
		code := asFunction(g.get(name)).funcCode
		if framestressBuild && code.coInline == nil {
			continue // it drops the caches at each function that is new
		}
		found := false
		for pc := range code.code {
			if code.code[pc].Op == bytecode.OpCallNative && cacheAt(code, pc).kind == cacheCallPyGen {
				found = true
			}
		}
		if !found {
			t.Errorf("%s has no call of cacheCallPyGen", name)
		}
	}
}

// TestCallGenerator: calls of generator, coroutine and async generator
// functions do what CPython's do, with the arguments they need, in a frame that
// a traceback and a finalizer see, and when the function changes.
func TestCallGenerator(t *testing.T) {
	src := `
import gc, sys, types, warnings
def gen(a, b=2, *args, k=3, **kw):
    yield a, b, args, k, kw
    return a
async def coro(a, b=2, *args, k=3, **kw): return a, b, args, k, kw
async def agen(a, b=2, *args, k=3, **kw): yield a, b, args, k, kw
def run(x):
    if isinstance(x, types.GeneratorType): return list(x)
    if isinstance(x, types.AsyncGeneratorType): x = x.__anext__()
    try: x.send(None)
    except StopIteration as e: return e.value
def closure(n):
    def g(a): yield a + n
    async def c(a):
        def inner(): return a + n
        return inner()
    return g, c
class C:
    def g(self, a): yield self.x, a
    async def c(self, a): return self.x, a
    @classmethod
    async def k(cls, a): return cls.__name__, a
    async def __call__(self, a): return 'called', a
    x = 5
o = C()
def calls(f):
    for args in ((1,), (1, 2), (1, 2, 3, 4)):
        for i in range(4): x = run(f(*args))
        print(x)
    for i in range(6):
        r = run(f(i)), run(f(i, i)), run(f(i, i, i))
    print(r)
    for i in range(6):
        try: f()
        except TypeError as e: x = str(e), e.__traceback__.tb_next
    print(x)
for f in (gen, coro, agen): calls(f)
for i in range(6):
    g, c = closure(i)
    print(run(g(1)), run(c(1)), run(o.g(i)), run(o.c(i)), run(C.k(i)), run(o(i)), run(C.g(o, i)))
print([run(x for x in range(i)) for i in range(5)])

# generator expressions, whose first iterable can run anything
class Iterable:
    def __init__(self, n, do=None): self.n, self.do = n, do
    def __iter__(self):
        f = sys._getframe(1)
        seen_by.append((f.f_code.co_name, f.f_lineno - f.f_code.co_firstlineno))
        if self.do: self.do()
        return iter(range(self.n))
seen_by = []
def fails_iter(): raise KeyError('iter')
def genexps(items):
    out = []
    for it in items:
        try: out.append([(x, y) for x, y in ((a, len(out)) for a in it)])
        except Exception as e:
            tb, lines = e.__traceback__, []
            while tb: lines.append((tb.tb_frame.f_code.co_name, tb.tb_lineno - tb.tb_frame.f_code.co_firstlineno)); tb = tb.tb_next
            out.append((type(e).__name__, str(e), lines))
    return out
print(genexps([[1, 2], (3,), 5, range(2), Iterable(2), None, Iterable(1, fails_iter), {4: 5}, Iterable(1, gc.collect), 'ab']), seen_by)
seen_by.clear()
in_iter = []
def tracing(frame, event, arg):
    in_iter.append((frame.f_code.co_name, event, frame.f_lineno - frame.f_code.co_firstlineno)); return tracing
print(genexps([[1], Iterable(1, lambda: sys.settrace(tracing)), [2], Iterable(1, lambda: sys.settrace(None)), [3]]), in_iter)
sys.settrace(None); in_iter.clear()
def exceeds(n): return exceeds(n + 1) if n < 10**6 else 0
print(genexps([[1], Iterable(1, lambda: exceeds(0)), [2]])[1][:2])
async def agenexp(n): return [x async for x in (y async for y in agen(n))], [x for x in (await coro(i) for i in ()) ] if n else 0
try: print(run(agenexp(0)))
except TypeError as e: print(e)
def noasync(x): return (y async for y in x)
for x in ([1], None, 5):
    for i in range(3):
        try: noasync(x)
        except TypeError as e: r = str(e)
    print(r)

# await
async def inner(i):
    f = sys._getframe()
    return i, f.f_back.f_code.co_name, f.f_lineno - f.f_code.co_firstlineno
async def fails(i):
    if i > 3: raise ValueError(i)
    return i
async def deep(i): return await inner(i), await o.c(i), await C.k(i), await o(i)
async def outer():
    r = [await inner(i) for i in range(5)]
    for i in range(6):
        try: r.append(await fails(i))
        except ValueError as e:
            tb, names = e.__traceback__, []
            while tb: names.append((tb.tb_frame.f_code.co_name, tb.tb_lineno - tb.tb_frame.f_code.co_firstlineno)); tb = tb.tb_next
            r.append(names)
    for i in range(4): r.append(await deep(i))
    try: await inner()
    except TypeError as e: r.append(str(e))
    return r
print(run(outer()))
@types.coroutine
def pause(x): return (yield x)
async def waits(i):
    try: return await pause(i)
    finally: seen.append(i)
seen = []
async def outer2():
    for i in range(6): seen.append(await waits(i))
c = outer2()
print([c.send(None if not i else i * 10) for i in range(4)], seen)
inner_coro = c.cr_await
print(inner_coro.__name__, inner_coro.cr_frame.f_lineno - inner_coro.cr_frame.f_code.co_firstlineno, inner_coro.cr_await.__name__)
try: c.throw(KeyError('k'))
except KeyError as e: print('KeyError', e, seen)
try: inner_coro.send(None)
except RuntimeError as e: print(e)

# another function, another code, and no function at the same site
def site(f, a): return f(a)
def site2(f): return f()
def plain(a): return [a]
for f in (gen, gen, coro, plain, agen, len, gen, coro, C, gen, coro):
    try: x = site(f, 1)
    except TypeError as e: print(e)
    else: print(type(x).__name__, run(x) if hasattr(x, 'close') else 0)
def one(a): yield 'one', a
def two(a): return 'two', a
for i in range(5): run(site(one, i))
code = one.__code__
one.__code__ = two.__code__; print(site(one, 1), site(one, 2))
one.__code__ = code; print(run(site(one, 1)))
async def notcoro():
    for f in (coro, coro, coro, gen, plain, coro):
        try: print(await f(1))
        except TypeError as e: print(e)
run(notcoro())

# a function of module code with an await
import ast
top = types.FunctionType(compile('x = await coro(1)\ny = [await coro(i) for i in range(2)]', 'top', 'exec', ast.PyCF_ALLOW_TOP_LEVEL_AWAIT), {'coro': coro})
for i in range(5): run(site2(top))
print(top.__globals__['x'], top.__globals__['y'])

# what nobody awaits
with warnings.catch_warnings(record=True) as w:
    warnings.simplefilter('always')
    def drop(): coro(1)
    for i in range(5): drop(); gc.collect()
    print([str(x.message) for x in w])

# hooks
events = []
def hook(frame, event, arg):
    events.append((frame.f_code.co_name, event))
    return hook
async def traced():
    for i in range(2): await coro(i)
    g = gen(1)
    r = next(g)
    g.close() # CPython closes one that is dropped at once
    return r
for f in (sys.settrace, sys.setprofile):
    x = traced(); f(hook); run(x); f(None)
    print(events); events.clear()
E = sys.monitoring.events
sys.monitoring.use_tool_id(3, 'test')
for e in ('CALL', 'PY_START', 'PY_RETURN', 'PY_YIELD', 'C_RETURN'):
    if e != 'C_RETURN':
        sys.monitoring.register_callback(3, getattr(E, e), lambda code, *a, e=e: events.append((e, code.co_name)))
sys.monitoring.set_events(3, E.CALL | E.PY_START | E.PY_RETURN | E.PY_YIELD)
run(traced())
sys.monitoring.set_events(3, 0)
sys.monitoring.free_tool_id(3)
print(events)
sys.set_coroutine_origin_tracking_depth(2)
def origin(): return coro(1)
for i in range(4): x = origin(); o2 = x.cr_origin; x.close()
print([(n, f) for _, n, f in o2])
sys.set_coroutine_origin_tracking_depth(0)
`
	checkSameAsCPython(t, strings.TrimLeft(src, "\n"))
}

// TestIterGenerator: GET_ITER and GET_YIELD_FROM_ITER of an object whose class
// has a generator function as its __iter__ (iterGenerator), and of those whose
// __iter__ is something else.
func TestIterGenerator(t *testing.T) {
	checkSameAsCPython(t, `
import sys, types, weakref, gc
def run(o):
    out = []
    for i in range(2):
        try:
            for x in o: out.append(x)
            def g(): return (yield from o)
            out.extend(g())
            out.append([x for x in o])
        except Exception as e:
            tb, names = e.__traceback__, []
            while tb: names.append(tb.tb_frame.f_code.co_name); tb = tb.tb_next
            out.append((type(e).__name__, str(e), names))
    return out
class A:
    n = 3
    def __iter__(self):
        for i in range(self.n): yield i
        return 'end'
class B(A): n = 2
class C(list):
    def __iter__(self): yield from reversed(self)
class D(dict):
    def __iter__(self): yield len(self); yield from super().__iter__()
def two(self, k=5): yield k
def more(self, k): yield k
def many(*args): yield len(args)
def kwonly(self, *, k=7): yield k
def plain(self): return iter('ab')
def no(self): return 5
@types.coroutine
def cor(self): yield 'coroutine'
async def agen(self): yield 1
for o in A(), B(), C('abc'), D(a=1, b=2): print(type(o).__name__, run(o))
for f in two, more, many, kwonly, plain, no, cor, agen, None, 5, staticmethod(lambda: iter('s')), staticmethod(many), classmethod(two), A.__iter__, C.__iter__, property(lambda self: lambda: iter('p')):
    o = type('X', (), {'__iter__': f, 'n': 1, '__reversed__': lambda self: 'r'})()
    print(getattr(f, '__name__', type(f).__name__), run(o))
# another function while it runs, on the class and on its base
a, b = A(), B(); print(run(b))
A.__iter__ = two; print(run(a), run(b))
B.__iter__ = more; print(run(b)); del B.__iter__
del A.__iter__; print(run(b))
A.__getitem__ = lambda self, i: [7, 8][i]; print(run(b))
a.__iter__ = lambda: iter('no'); print(run(a))
# closures, cells, a finally that a collection finds
def closure(k):
    class E:
        def __iter__(self):
            f = lambda: (self.v, k)
            try: yield f; yield f()
            finally: log.append(k)
        v = 1
    return E()
log = []
e = closure(9); print([x if type(x) is tuple else x() for x in e], log)
for x in e: break
gc.collect(); print(log)
# hooks
events = []
def trace(frame, event, arg):
    events.append((event, frame.f_code.co_name)); return trace
class F:
    def __iter__(self): yield 1; yield 2
for on in sys.settrace, sys.setprofile:
    on(trace)
    for x in F(): pass
    on(None); print(events); events.clear()
E, T = sys.monitoring.events, 3
sys.monitoring.use_tool_id(T, 'test')
for e in ('PY_START', 'PY_RESUME', 'PY_YIELD', 'PY_RETURN', 'CALL', 'STOP_ITERATION'):
    sys.monitoring.register_callback(T, getattr(E, e), lambda code, *a, e=e: events.append((e, code.co_name)))
sys.monitoring.set_events(T, E.PY_START | E.PY_RESUME | E.PY_YIELD | E.PY_RETURN | E.CALL | E.STOP_ITERATION)
for x in F(): pass
sys.monitoring.set_events(T, 0); sys.monitoring.free_tool_id(T); print(events)
`)
}
