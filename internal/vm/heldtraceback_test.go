package vm

import (
	"maps"
	"testing"
)

// TestHeldTraceback looks at handled exceptions in every way that shows their
// traceback, from handlers that do not use the exception themselves.
func TestHeldTraceback(t *testing.T) {
	checkSameAsCPython(t, `
import sys, traceback

def tb(e):
    out = []
    t = e.__traceback__
    while t is not None:
        out.append((t.tb_frame.f_code.co_name, t.tb_lineno - t.tb_frame.f_code.co_firstlineno, sorted(k for k in t.tb_frame.f_locals)))
        t = t.tb_next
    c = e.__context__
    return type(e).__name__, str(e), out, tb(c) if c is not None else None

d = {}
def look(): return tb(sys.exception())
def info(): return tb(sys.exc_info()[1])
def quiet(k):
    try: return d[k]
    except KeyError: return None
def seen(k):
    a = 1
    try:
        d[k]
    except KeyError:
        return look(), quiet(k), look(), info()
def seen_later(k):
    try:
        d[k]
    except (IndexError, KeyError):
        for i in range(3): quiet(i)
        x = [quiet(i) for i in range(2)]
        return look()
def bare(k):
    try: d[k]
    except: return look()
def again(k):
    try: d[k]
    except KeyError: raise
def other(k):
    try: d[k]
    except KeyError: raise ValueError(k)
def other_from(k):
    try: d[k]
    except KeyError: raise ValueError(k) from None
def builtin_other(k):
    try: d[k]
    except KeyError: return [][k]
def nomatch(k):
    try: d[k]
    except IndexError: return 1
def nomatch2(k):
    try: d[k]
    except IndexError: return 1
    except (TypeError, ValueError): return 2
def nested(k):
    try: d[k]
    except KeyError:
        try: [][k]
        except IndexError:
            a = look()
        b = look()
        try: d.nothing
        except AttributeError: pass
        return a, b, look()
def final(k):
    try: d[k]
    finally: print("final", look())
def final2(k):
    try:
        try: d[k]
        finally: quiet(k)
    except KeyError: return look()
def named(k):
    try: d[k]
    except KeyError as e: return tb(e)
def loop():
    r = []
    for i in range(4):
        try: d[i]
        except KeyError:
            if i == 2: r.append(look()); continue
            if i == 3: break
        else: r.append(0)
    return r, sys.exception()
def gen(k):
    try: d[k]
    except KeyError:
        yield look()
        yield look()
def ingen(k):
    try: [][k]
    except IndexError:
        g = gen(k)
        a = next(g), look(), next(g)
        for x in g: pass
        return a, look()
def gen2():
    yield quiet(1)
    try: [][1]
    except IndexError: yield seen(2)
    yield look() if sys.exception() else None
def resumed():
    g = gen(1); next(g)
    try: [][2]
    except IndexError:
        list(g)
        return look()
def stored():
    e = KeyError("kept")
    for i in range(2):
        try: raise e
        except KeyError: pass
    return tb(e)
def call_stored():
    e = KeyError("in call")
    def f(): raise e
    for i in range(2):
        try: f()
        except KeyError: pass
    return tb(e)
class P:
    @property
    def x(self): return d[1]
    def __getattr__(self, n): raise AttributeError(n)
def prop():
    try: P().x
    except KeyError: return look()
def attr():
    try: P().y
    except AttributeError: return look()
def fmt(k):
    try: d[k]
    except KeyError: return traceback.format_exc().count("\n")
def stop():
    try: next(iter([]))
    except StopIteration: return look()
def conv():
    try: int("x")
    except ValueError: return look()
def frames():
    try: d[1]
    except KeyError:
        f = sys._getframe()
        return look(), sys.exception().__traceback__.tb_frame is f
def deep(n):
    try: d[n]
    except KeyError: return deep(n - 1) if n else look()
def from_gen(k):
    def g():
        yield quiet(k), seen(k)
        try: [][k]
        except IndexError:
            yield quiet(k), seen(k), nested(k), look()
            yield look()
    return list(g()), list(g())
def suspended(k):
    g = gen(k)
    try: d[k]
    except KeyError:
        next(g)
        a = look()
        for x in g: pass
        return a, look(), quiet(k), look()
def twice(k):
    try: d[k]
    except KeyError: pass
    f = sys._getframe()
    try: d[k + 1]
    except KeyError: a = look()
    try: d[k + 2]
    except KeyError: pass
    try: raise ValueError(k)
    except ValueError: return a, look(), f is sys._getframe()
def gen_quiet(k):
    try: d[k]
    except KeyError: pass
    yield 1
    try: d[k]
    except KeyError: a = look()
    yield a
    try: d[k]
    except KeyError: b = quiet(k), list(gen(k)), look()
    yield b, sys.exception()
    try: d[k]
    except KeyError: x = 1
    try: [][k]
    except IndexError: yield look(), quiet(k), look()
    for i in range(3):
        try: d[i]
        except KeyError: continue
def in_gen(k):
    try: d[k]
    except KeyError:
        a = [(x, look()) for x in gen_quiet(k)]
        return a, look()
async def co(k):
    try: d[k]
    except KeyError: a = look()
    try: d[k]
    except KeyError: b = await co2(k); c = look()
    return a, b, c
async def co2(k):
    try: [][k]
    except IndexError: pass
    return look()
def run_co(k):
    try: co(k).send(None)
    except StopIteration as e: return e.value
def withs(k):
    class M:
        def __enter__(self): return self
        def __exit__(self, *a): print("exit", tb(a[1])); return True
    with M(): d[k]
    return sys.exception()
def dead(k):
    try:
        try: d[k]
        except KeyError: undefined_name
    except NameError: return look()
for r in range(3):
    for f in quiet, seen, seen_later, bare, again, other, other_from, builtin_other, nomatch, nomatch2, nested, final, final2, named, ingen, fmt, deep, from_gen, suspended, twice, in_gen, run_co, withs, dead:
        try: print(f.__name__, f(5))
        except Exception as e: print(f.__name__, "raised", tb(e))
        assert sys.exception() is None
    for f in loop, resumed, stored, call_stored, prop, attr, stop, conv, frames:
        print(f.__name__, f())
    print(list(gen2()))

seen_events = []
def trace(frame, event, arg):
    if event == "exception": seen_events.append((frame.f_code.co_name, arg[0].__name__, arg[2] is not None and arg[2].tb_lineno - frame.f_code.co_firstlineno))
    return trace
sys.settrace(trace)
quiet(1); seen(2); nested(3)
sys.settrace(None)
print(seen_events)
def start():
    try: d[1]
    except KeyError:
        sys.settrace(trace); quiet(2); sys.settrace(None)
        return look()
print(start())
`)
}

// TestHeldTracebackThreads handles exceptions in several threads at once.
func TestHeldTracebackThreads(t *testing.T) {
	checkSameAsCPython(t, `
import threading, sys
def f(d, k):
    try: return d[k]
    except KeyError: return sys.exception().__traceback__.tb_lineno
print(f({}, 1), f({}, 2))
def run():
    for i in range(2000):
        try: {}[i]
        except KeyError: pass
        try: [][i]
        except (KeyError, IndexError): r.append(sys.exception().__traceback__.tb_lasti >= 0)
r = []
ts = [threading.Thread(target=run) for i in range(3)]
for t in ts: t.start()
for t in ts: t.join()
print(len(r), all(r))
`)
}

// TestHeldTracebackFrames leaves quiet handlers by exceptions of callees, steps
// generators and coroutines that have quiet handlers of their own inside them,
// and looks at the handled exception from another thread.
func TestHeldTracebackFrames(t *testing.T) {
	checkSameAsCPython(t, `
import sys, threading, traceback
def lines(e):
    out = []
    while e is not None:
        out.append((type(e).__name__, str(e), [(f.name, f.lineno) for f in traceback.extract_tb(e.__traceback__)]))
        e = e.__context__
    return out
def callee(n):
    if n == 0: raise ValueError('callee')
    try: return {}[n]
    except KeyError: return callee(n - 1)
def ends(d):
    try: return d[1]
    except KeyError: callee(2)
def ends_quietly(d):
    try: return d[1]
    except KeyError: return [][3]
def gen(d, n):
    for i in range(n):
        try: d[i]
        except KeyError: x = i
        yield x
        try: d[-i - 1]
        except KeyError: yield sys.exception() is not None, lines(sys.exception())
def steps(d, g):
    out = []
    try: d['outer']
    except KeyError:
        out.append(next(g)); out.append(next(g))
    out.append(sys.exception())
    try: d['shown']
    except KeyError:
        out.append(next(g)); out.append(lines(sys.exception())); out.append(next(g)); out.append(lines(sys.exception()))
    return out
class Aw:
    def __await__(self): return (yield 1)
async def co(d):
    try: d['co']
    except KeyError: r = 5
    try: d['wait']
    except KeyError: r = await Aw()
    return lines(sys.exception()), r
def drive(d):
    c = co(d); out = []
    try: d['drive']
    except KeyError: out.append(c.send(None))
    try: d['again']
    except KeyError:
        try: c.send(7)
        except StopIteration as e: out.append(e.value)
        out.append(lines(sys.exception()))
    return out
def thrown(d):
    g = gen(d, 2); next(g); next(g)
    try: d['thrown']
    except KeyError:
        try: g.throw(ValueError('in'))
        except ValueError as e: return lines(e)
for i in range(4):
    for f in ends, ends_quietly:
        try: f({})
        except Exception as e: print(lines(e))
        print(sys.exception())
    print(steps({}, gen({}, 5)))
    print(drive({}))
    print(thrown({}))
on, stop = threading.Event(), threading.Event()
def other(d):
    try: d['other']
    except KeyError: on.set(); stop.wait()
    try: d['ended']
    except KeyError: pass
for i in range(4):
    t = threading.Thread(target=other, args=({},)); t.start(); on.wait()
    print(lines(sys._current_exceptions()[t.ident]))
    stop.set(); t.join(); on.clear(); stop.clear()
`)
}

// TestBuiltinExceptionFields looks at the exceptions that the interpreter makes
// without a call of their class.
func TestBuiltinExceptionFields(t *testing.T) {
	checkSameAsCPython(t, `
import pickle
class C: __slots__ = ("a",)
class D: pass
class M(AttributeError): pass
class G:
    def __getattr__(self, n): raise M(n)
class H:
    def __getattr__(self, n): raise AttributeError
def show(f):
    try: f()
    except Exception as e:
        try: p = pickle.loads(pickle.dumps(e)).args
        except Exception as x: p = type(x).__name__
        print(type(e).__name__, e.args, repr(e), str(e), e.__dict__, getattr(e, "name", 0), type(getattr(e, "obj", 0)).__name__, getattr(e, "value", 0), e.__context__, e.__cause__, e.__suppress_context__, p)
def store(o): o.zz = 1
def drop(o): del o.zz
for o in C(), D(), G(), H(), D, 5, "s", {}, len, None:
    show(lambda: o.zz); show(lambda: o.a); show(lambda: store(o) if o is not D else None); show(lambda: drop(o)); show(lambda: getattr(o, "zz"))
import sys
show(lambda: sys.zz)
show(lambda: next(iter([])))
show(lambda: iter([]).__next__())
show(lambda: {}[1]); show(lambda: {}[(1, 2)]); show(lambda: {}[()]); show(lambda: {}[None]); show(lambda: {}.pop("x")); show(lambda: set().pop()); show(lambda: {1}.remove((1, 2)))
show(lambda: [][1]); show(lambda: ()[1]); show(lambda: ""[1]); show(lambda: [].index(4)); show(lambda: int("x")); show(lambda: 1 + ""); show(lambda: 1 / 0)
show(lambda: nothing)
def gen():
    if 0: yield
    return (1, 2)
show(lambda: next(gen()))
`)
}

// TestHeldTracebackGenerator: the handler of a function that a generator calls
// works on the exception state of the generator, and nothing of it is kept once
// the handler has ended: the dropped generator and its variables go.
func TestHeldTracebackGenerator(t *testing.T) {
	checkSameAsCPython(t, `
import gc, types, weakref

class Obj: pass

def handled():
    try:
        {}["x"]
    except KeyError:
        pass

def calls(o):
    handled()
    yield 1

async def awaits(o):
    handled()
    await wait()

@types.coroutine
def wait():
    yield

def handles(o):
    try:
        {}["x"]
    except KeyError:
        pass
    yield 1

def ends(o):
    try:
        {}["x"]
    except KeyError:
        return 5

async def coro(o):
    try:
        {}["x"]
    except KeyError:
        pass
    return o

def dropped(f):
    o = Obj()
    it = f(o)
    try: it.send(None)
    except StopIteration as e: print(type(e.value))
    return weakref.ref(o), weakref.ref(it)

for f in (calls, awaits, handles, ends, coro):
    refs = dropped(f)
    gc.collect()
    print(f.__name__, [r() is None for r in refs])

# a handler in a generator that a handler outside waits for
def outer():
    try:
        {}["a"]
    except KeyError:
        for i in handles(1): pass
        list(ends(1))
        try: {}["b"]
        except KeyError: pass
        raise

for i in range(3):
    try: outer()
    except KeyError as e:
        tb = e.__traceback__
        print(e, e.__context__, tb.tb_lineno, tb.tb_next.tb_lineno, tb.tb_next.tb_next)
`)
}

// TestHeldTracebackInnerHandler counts the frame objects that exceptions make whose
// handler has a try statement of its own and stands in another one: none, whichever
// way it ends, unless somebody looks.
func TestHeldTracebackInnerHandler(t *testing.T) {
	g := newGILTest(t)
	calls, made := 0, map[string]int{}
	note := PyCFunction_NewEx(&PyMethodDef{MlName: "note", MlFlags: METH_NOARGS, MlMeth: methNoargs(func(ts *ThreadState, self Value) Value {
		frame := ts.currentFrame
		calls++
		if frame.frameObj != nil {
			made[cast[PyCodeObject](frame.fExecutable).coName.goString()]++
		}
		return Py_None
	})}, NULL, NULL)
	if PyDict_SetItemString(g.ts, g.globals, "note", note) < 0 {
		t.Fatal(formatExceptionForPanic(g.ts))
	}
	if err := g.run(g.ts, `
import sys
class Obj: name = 5
def lookup(cur, names):
    try:
        for name in names:
            try: cur = cur[name]
            except (TypeError, KeyError, IndexError):
                try: cur = getattr(cur, name)
                except (TypeError, AttributeError):
                    if name == "never": raise
                    try: cur = cur[int(name)]
                    except (IndexError, ValueError, KeyError, TypeError): raise LookupError(name)
    except Exception as e:
        cur = str(e)
    note()
    return cur
def leaves(how):
    try:
        for i in range(3):
            try: {}[i]
            except KeyError:
                try: i + 1
                except TypeError: raise
                if how == "break": break
                if how == "continue": continue
                if how == "return": note(); return i
    except ValueError: pass
    note()
def looks():
    try:
        try: {}[1]
        except KeyError:
            try: tb = sys.exception().__traceback__
            except AttributeError: pass
    except ValueError: pass
    note()
for i in range(3):
    assert lookup(Obj(), ["name"]) == 5
    assert lookup({"a": Obj()}, ["a", "name"]) == 5
    for how in "break", "continue", "return", "end": leaves(how)
    looks()
`); err != "" {
		t.Fatal(err)
	}
	if want := map[string]int{"looks": 3}; calls != 3*7 || !maps.Equal(made, want) {
		t.Errorf("%d calls, frame objects made in %v, want them in %v", calls, made, want)
	}
}

// TestHeldTracebackInnerEnds looks at the exception of a handler, and at what follows
// it, when a handler inside it has ended in each way that there is, and when a trace
// function raises where a handler ends.
func TestHeldTracebackInnerEnds(t *testing.T) {
	checkSameAsCPython(t, `
import sys
def tb(e):
    if e is None: return None
    out, t = [], e.__traceback__
    while t is not None:
        out.append((t.tb_frame.f_code.co_name, t.tb_lineno - t.tb_frame.f_code.co_firstlineno, sorted(t.tb_frame.f_locals)))
        t = t.tb_next
    return type(e).__name__, str(e), out, e.__suppress_context__, tb(e.__cause__), tb(e.__context__)
def look(): log.append(tb(sys.exception()))
def nolook(): pass
log = []
def by_exception(d, show):
    try:
        try: d["outer"]
        except KeyError:
            try: d["inner"]
            except KeyError: [][7]
    except IndexError: show()
    show()
def by_raise(d, show):
    try:
        try: d["outer"]
        except KeyError:
            try: d["inner"]
            except KeyError: raise ValueError("new")
    except ValueError: show()
    show()
def by_raise_from(d, show):
    try:
        try: d["outer"]
        except KeyError:
            try: d["inner"]
            except KeyError: raise ValueError("new") from None
    except ValueError: show()
def by_bare_raise(d, show):
    try:
        try: d["outer"]
        except KeyError:
            try: d["inner"]
            except KeyError: raise
    except KeyError: show()
    show()
def by_outer_bare_raise(d, show):
    try:
        try: d["outer"]
        except KeyError:
            try: d["inner"]
            except KeyError: pass
            raise
    except KeyError: show()
def by_break(d, show):
    try:
        for i in range(3):
            try: d["outer"]
            except KeyError:
                for j in range(3):
                    try: d["inner"]
                    except KeyError: break
                show()
                break
        show()
    except IndexError: pass
def by_continue(d, show):
    try:
        for i in range(2):
            try: d["outer"]
            except KeyError:
                for j in range(2):
                    try: d["inner"]
                    except KeyError: continue
                show()
                continue
        show()
    except IndexError: pass
def by_return(d, show):
    try:
        try: d["outer"]
        except KeyError:
            try: d["inner"]
            except KeyError: return show()
    except IndexError: pass
def by_return_in_loop(d, show):
    try:
        for i in range(2):
            try: d["outer"]
            except KeyError:
                try: d["inner"]
                except KeyError: pass
                show()
                return i
    finally: show()
def by_end(d, show):
    try:
        try: d["outer"]
        except KeyError:
            try: d["inner"]
            except KeyError: show()
            show()
        show()
        [][8]
    except IndexError: show()
def by_no_match(d, show):
    try:
        try: d["outer"]
        except KeyError:
            try: d["inner"]
            except IndexError: pass
    except KeyError: show()
def by_finally(d, show):
    try:
        try: d["outer"]
        except KeyError:
            try: d["inner"]
            finally: show()
    except KeyError: show()
def by_with(d, show):
    class C:
        def __enter__(self): return self
        def __exit__(self, *e): show(); return True
    try:
        try: d["outer"]
        except KeyError:
            with C(): d["inner"]
            show()
    except IndexError: pass
def three(d, show):
    try:
        try: d[1]
        except KeyError:
            try: d[2]
            except KeyError:
                try: d[3]
                except KeyError:
                    try: d[4]
                    except KeyError: [][5]
    except IndexError: show()
    show()
def gen(d, show):
    try:
        try: d["outer"]
        except KeyError:
            try: d["inner"]
            except KeyError: show()
            show()
        yield 1
        [][9]
    except IndexError: show()
    yield 2
def by_gen(d, show): log.append(list(gen(d, show)))
def by_gen_inside(d, show):
    try:
        try: d["caller"]
        except KeyError:
            try: by_gen(d, show)
            except IndexError: pass
            show()
    except IndexError: pass
ways = [f for n, f in list(globals().items()) if n.startswith("by_")] + [three]
def run(f, show):
    del log[:]
    try: r = f({}, show)
    except Exception as e: r = tb(e)
    print(f.__name__, show.__name__, r, log, sys.exception())
for i in range(3):
    for f in ways:
        for show in nolook, look:
            run(f, show)
            try: {}["around"]
            except KeyError: run(f, show)

# a trace function that raises at the lines where handlers end
class Stop(Exception): pass
def ends(d, how, on):
    try:
        for i in range(2):
            try: d["outer"]
            except KeyError:
                try: d["inner"]
                except KeyError: pass
                on()
                if how == 1:
                    break
                if how == 2:
                    continue
                if how == 3:
                    return "returned"
        x = 1
    except Stop: look()
    look()
def inner_ends(d, how, on):
    try:
        try: d["outer"]
        except KeyError:
            for i in range(2):
                try: d["inner"]
                except KeyError:
                    on()
                    if how == 1:
                        break
                    if how == 2:
                        continue
                    if how == 3:
                        return "returned"
            look()
    except Stop: look()
    look()
def traced(f, how, line, early):
    def local(frame, event, arg):
        if event == "line" and frame.f_lineno - frame.f_code.co_firstlineno == line: raise Stop(line)
        return local
    def on():
        if not early:
            sys._getframe(1).f_trace = local
            sys.settrace(lambda *a: None)
    del log[:]
    if early: sys.settrace(lambda frame, event, arg: local if frame.f_code is f.__code__ else None)
    try: r = f({}, how, on)
    except Stop as e: r = tb(e)
    finally: sys.settrace(None)
    print(f.__name__, how, line, early, r, log, sys.exception())
for f in ends, inner_ends:
    for early in False, True:
        for how in 1, 2, 3:
            for line in range(1, 19): traced(f, how, line, early)
`)
}

// TestHeldTracebackSuspendable looks at the exceptions that generators, coroutines and
// asynchronous generators handle themselves, which are in the exception state of the
// generator: from the handler, through the generator and when it is closed, thrown into,
// dropped or used again.
func TestHeldTracebackSuspendable(t *testing.T) {
	checkSameAsCPython(t, `
import asyncio, gc, sys, threading, types, weakref
def tb(e):
    if e is None: return None
    out, t = [], e.__traceback__
    while t is not None:
        out.append((t.tb_frame.f_code.co_name, t.tb_lineno - t.tb_frame.f_code.co_firstlineno, sorted(t.tb_frame.f_locals)))
        t = t.tb_next
    return type(e).__name__, str(e), out, tb(e.__context__)
log = []
def nolook(): pass
def look(): log.append(tb(sys.exception()))
def through():
    for g in running: log.append([tb(e) for e in gc.get_referents(g) if isinstance(e, BaseException)])
def raises():
    try: [][1]
    except IndexError: {}["in a callee"]
def raises_quietly():
    try: raises()
    except KeyError: pass
running = []
def gen(d, show):
    try: d["first"]
    except KeyError: show()
    x = yield 1
    try:
        try: d["second"]
        except KeyError:
            try: d["third"]
            except KeyError: show()
            show()
    except IndexError: pass
    yield 2
    try: d["fourth"]
    except KeyError:
        show()
        return 5
def closed(d, show):
    try: yield 1
    except GeneratorExit: show()
    show()
def finally_closed(d, show):
    try: yield 1
    finally: show()
def thrown(d, show):
    for i in range(3):
        try: yield i
        except ValueError: show()
        except KeyError:
            show()
            break
        show()
    yield "end"
def delegating(d, show):
    try:
        yield from gen(d, show)
        d["after"]
    except KeyError: show()
def escapes(d, show):
    yield 1
    try: d["held"]
    except KeyError:
        show()
        raises()
def stops(d, show):
    yield 1
    try: d["held"]
    except KeyError: raise StopIteration(3)
@types.coroutine
def wait(): return (yield "waits")
async def co(d, show):
    try: d["co"]
    except KeyError: show()
    r = await wait()
    try: d["co again"]
    except KeyError:
        show()
        return r
async def agen(d, show):
    try: d["agen"]
    except KeyError: show()
    yield 1
    try: yield 2
    except GeneratorExit:
        show()
        raise
    finally: show()
def start(f, show, *args):
    g = f({}, show); running[:] = [g]
    return g
def steps(f, show):
    g = start(f, show); out = []
    while True:
        try: out.append(g.send(None))
        except StopIteration as e: return out, e.value
        except Exception as e: return out, tb(e)
def close(f, show):
    g = start(f, show); next(g); g.close()
def throw(f, show):
    g = start(f, show); out = [next(g)]
    for e in ValueError, ValueError("made"), KeyError, ValueError:
        try: out.append(g.throw(e))
        except BaseException as x: out.append(tb(x))
    return out
def drop(f, show):
    g = start(f, show); next(g); r = weakref.ref(g)
    del running[:], g
    gc.collect()
    return r() is None
async def asyncs(show):
    out = [await asyncio.gather(*[child(i, show) for i in range(3)])]
    a = start(agen, show)
    async for x in a:
        out.append(x)
        if x == 2: break
    await a.aclose()
    a = start(agen, show); await anext(a)
    try: await a.athrow(ValueError)
    except ValueError as e: out.append(tb(e))
    try: await asyncio.wait_for(asyncio.sleep(10), 0)
    except TimeoutError: show()
    return out
async def child(i, show):
    try: {}[i]
    except KeyError: show()
    await asyncio.sleep(0)
    try:
        try: {}[-i]
        except KeyError: raises_quietly(); show()
    except IndexError: pass
    return i
def in_handler(f, *args):
    try: {}["around"]
    except KeyError:
        r = f(*args)
        look()
        return r
def run(f, *args):
    del log[:]
    print(f.__name__, [getattr(a, "__name__", a) for a in args], f(*args), log, sys.exception())
for i in range(3):
    for show in nolook, look, through, raises_quietly:
        for f in run, lambda *a: run(in_handler, *a):
            for g in gen, delegating, escapes, stops, co: f(steps, g, show)
            for g in closed, finally_closed, thrown: f(close, g, show)
            for g in closed, finally_closed, thrown: f(throw, g, show)
            for g in closed, finally_closed, gen: f(drop, g, show)
        del log[:]
        print(asyncio.run(asyncs(show)), log)

# seen from another thread, and by a trace function
on, off = threading.Event(), threading.Event()
def waits(): on.set(); off.wait()
def other(): list(gen({}, waits))
for i in range(2):
    t = threading.Thread(target=other); t.start(); on.wait()
    print(tb(sys._current_exceptions()[t.ident]))
    off.set(); t.join(); on.clear(); off.clear()
seen = []
def trace(frame, event, arg):
    if event == "exception": seen.append((frame.f_code.co_name, arg[0].__name__, tb(sys.exception())))
    return trace
def begin(): sys.settrace(trace); sys._getframe(1).f_trace = trace
for show in nolook, begin:
    sys.settrace(trace if show is nolook else None)
    try: list(gen({}, show)); list(delegating({}, show))
    finally: sys.settrace(None)
    print(seen); del seen[:]
`)
}
