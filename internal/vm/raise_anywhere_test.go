package vm

import "testing"

// raiseAnywhere runs each of its functions once for each event of its code, with
// a callback that raises there, and prints how the runs end. The handlers of the
// functions go on to raise more, so that the registers which a handler restores
// something from are read after an exception that no instruction raised.
const raiseAnywhere = `
import sys, threading, types

class Injected(Exception):
    pass

class CM:
    def __init__(self, out): self.out = out
    def __enter__(self): return self
    def __exit__(self, tp, e, tb):
        self.out.append(tp and tp.__name__)
        return tp is ZeroDivisionError
    async def __aenter__(self): return self
    async def __aexit__(self, tp, e, tb):
        await Suspend()
        self.out.append(tp and tp.__name__)
        return tp is ZeroDivisionError

class Suspend:
    def __await__(self): return (yield)

class AIter:
    def __init__(self, n): self.n = n
    def __aiter__(self): return self
    async def __anext__(self):
        await Suspend()
        self.n -= 1
        if self.n < 0: raise StopAsyncIteration
        return self.n

class Point:
    __match_args__ = 'x', 'y'
    def __init__(self, x, y): self.x, self.y = x, y

def name(e):
    return type(e).__name__, type(e.__context__).__name__

async def async_with(out):
    for i in 1, 2:
        try:
            async with CM(out) as a, CM(out):
                await Suspend()
                out.append(i)
                1 // 0
            {}['missing']
        except (KeyError, Injected) as e:
            out.append(name(e))
            try:
                await Suspend()
                raise LookupError
            except LookupError as f:
                out.append(name(f))
    return sys.exception()

async def async_for(out):
    try:
        async for i in AIter(2):
            try:
                out.append([j async for j in AIter(i) if j or i])
                async with CM(out):
                    raise ValueError(i)
            except (ValueError, Injected) as e:
                out.append(name(e))
                continue
        else:
            out.append('else')
        raise KeyError
    except (KeyError, Injected) as e:
        out.append(name(e))
    try:
        await Suspend()
        1 // 0
    except ZeroDivisionError as e:
        out.append(name(e))
    return sys.exception()

def comprehensions(out):
    x = 'kept'
    for i in 1, 0:
        try:
            r = [[x // i for x in (4, y)] for y in (2, 3) if y]
            s = {x: {x for x in 'a'} for x in 'b'}
            out.append((r, s))
        except (ZeroDivisionError, Injected) as e:
            out.append(name(e))
            try:
                [x for x in 1]
            except TypeError as f:
                out.append(name(f))
        out.append(x)
    return sys.exception()

def captured(out):
    x = 'kept'
    def get(): return x
    try:
        r = [(lambda: x) for x in 'ab']
        out.append([f() for f in r])
        [1 // x for x in (1, 0)]
    except (ZeroDivisionError, Injected) as e:
        out.append(name(e))
    out.append(get())
    return x

def groups(out):
    for i in 1, 2:
        try:
            try:
                raise ExceptionGroup('g', [ValueError(1), KeyError(2), OSError(3)])
            except* ValueError as e:
                out.append(len(e.exceptions))
                raise IndexError
            except* KeyError as e:
                out.append(len(e.exceptions))
        except* (OSError, IndexError) as e:
            out.append(len(e.exceptions))
            continue
        except* Injected as e:
            out.append(name(e))
            try:
                1 // 0
            except ZeroDivisionError as f:
                out.append(name(f))
    return sys.exception()

def matching(out):
    for s in {'a': 1, 'b': [1, 2]}, Point(1, 0), [1, (2, 3, 4)], 'x':
        try:
            match s:
                case {'a': 1, **rest}: out.append(rest)
                case Point(x, y) if x // y: out.append(x)
                case [a, (b, *c)] as d: out.append((a, b, c, d))
                case str() | int(): raise KeyError(s)
        except (KeyError, ZeroDivisionError, Injected) as e:
            out.append(name(e))
            try:
                match e:
                    case Injected(foo=1): pass
                    case Exception(args=[q]): out.append(q)
                    case _: raise LookupError
            except LookupError as f:
                out.append(name(f))
    return sys.exception()

def type_parameters(out):
    for i in 1, 0:
        try:
            def inner[T: (int, str), *Ts, **P](x: T = 1 // i, *, k: int = 2) -> T: return x
            class C[T]:
                y = [T.__name__ for _ in 'ab']
                def m(self): return __class__
            type A[K, V = int] = dict[K, V]
            out.append((inner(), C.y, C().m() is C, str(A[str].__value__)))
        except (ZeroDivisionError, Injected) as e:
            out.append(name(e))
            try:
                {}[i]
            except KeyError as f:
                out.append(name(f))
    return sys.exception()

def generator(out):
    try:
        while True:
            try:
                got = yield len(out)
                out.append(got)
                got = yield from (k for k in 'ab')
            except (KeyError, Injected) as e:
                out.append(name(e))
                try:
                    yield name(e)
                    1 // 0
                except ZeroDivisionError as f:
                    out.append(name(f))
                finally:
                    out.append(name(sys.exception()) if sys.exception() else None)
            except ValueError:
                return out.append('end')
    finally:
        out.append('finally')

def throwing(out):
    g = generator(out)
    out.append(g.send(None))
    for e in 1, KeyError, None, 2, KeyError, ValueError, None, ValueError:
        try:
            out.append(g.throw(e) if isinstance(e, type) else g.send(e))
        except (StopIteration, ValueError, Injected) as f:
            out.append(name(f))
    g.close()

def finals(out):
    def early(k):
        for i in 1, 2:
            with CM(out) as a:
                with CM(out):
                    try:
                        if k == i: return k
                        raise KeyError(k)
                    finally:
                        out.append('f')
                        if k == 3: return 'over'
    for k in 1, 2, 3:
        try:
            out.append(early(k))
        except (KeyError, Injected) as e:
            out.append(name(e))
            del e
            try:
                e
            except NameError as f:
                out.append(name(f))
    return sys.exception()

FUNCTIONS = async_with, async_for, comprehensions, captured, groups, matching, type_parameters, throwing, finals

def codes(code):
    yield code
    for c in code.co_consts:
        if isinstance(c, types.CodeType):
            yield from codes(c)

def drive(f, out):
    r = f(out)
    if hasattr(r, 'send'):
        try:
            while True: r.send(None)
        except StopIteration as e:
            return e.value
    return r

def one(f, n, run, seen):
    traced = set(codes(f.__code__))
    if f is throwing:
        traced |= set(codes(generator.__code__))
    out = []
    state = run(lambda: drive(f, out), traced, n)
    seen.add(repr((*state, out, sys.exception())))
    seen.done = state[1] is None

def runs(run, functions=FUNCTIONS, limit=3000):
    class Seen(set):
        done = False
    for f in functions:
        seen, n = Seen(), 0
        while not seen.done and n < limit:
            n += 1
            # A thread for each run: the handled exception of the last one is
            # not there.
            t = threading.Thread(target=one, args=(f, n, run, seen))
            t.start()
            t.join()
        print(f.__name__, len(seen), n < limit)
        for state in sorted(seen):
            print('   ', state)
`

// A trace function that raises before every instruction.
func TestTraceFunctionRaisesAnywhere(t *testing.T) {
	checkSameAsCPython(t, raiseAnywhere+`
def run(f, traced, n):
    count, line = 0, None
    def tracer(frame, event, arg):
        nonlocal count, line
        if frame.f_code not in traced:
            return None
        frame.f_trace_opcodes = True
        if event == 'opcode':
            count += 1
            if count == n:
                line = frame.f_lineno
                raise Injected
        return tracer
    sys.settrace(tracer)
    try:
        r = f()
    except BaseException as e:
        r = name(e)
    finally:
        sys.settrace(None)
    return r, line

runs(run)
`)
}

// A tool that raises in every event of the functions, a kind at a time.
func TestToolRaisesAnywhere(t *testing.T) {
	checkSameAsCPython(t, raiseAnywhere+`
M = sys.monitoring
E = M.events
GLOBAL = 'RAISE', 'RERAISE', 'EXCEPTION_HANDLED', 'PY_UNWIND', 'PY_THROW'

def tool(event):
    def run(f, traced, n):
        count, line = 0, None
        def callback(code, *args):
            nonlocal count, line
            if code in traced:
                count += 1
                if count == n:
                    line = code.co_name, count
                    M.set_events(3, 0)
                    for c in traced: M.set_local_events(3, c, 0)
                    raise Injected
        M.use_tool_id(3, 'test')
        for e in event:
            M.register_callback(3, getattr(E, e), callback)
        if event[0] in GLOBAL:
            M.set_events(3, sum(getattr(E, e) for e in event))
        else:
            for c in traced: M.set_local_events(3, c, sum(getattr(E, e) for e in event))
        try:
            r = f()
        except BaseException as e:
            r = name(e)
        finally:
            M.free_tool_id(3)
        return r, line
    return run

for event in (('LINE',), ('CALL', 'C_RETURN', 'C_RAISE'), ('PY_START',), ('PY_RESUME',), ('PY_RETURN',), ('PY_YIELD',),
              ('STOP_ITERATION',), *[(e,) for e in GLOBAL]):
    print(*event)
    runs(tool(event))
`)
}

// A comprehension whose variable has the name of one that a closure captures uses
// the register of its cell. Where a callback raises next to it, the variables have
// their cells again in the handler. CPython 3.14 does not do this, so the results
// are written out here.
func TestCapturedVariablesAfterRaiseNextToComprehension(t *testing.T) {
	out, errs, status := runOrochi(`
import sys, types, warnings
M = sys.monitoring
warnings.simplefilter('ignore', RuntimeWarning) # of coroutines that are never awaited

class Injected(Exception):
    pass

def one(x):
    g = lambda: x
    try:
        [1 // x for x in (1, 0)]
    except (Injected, ZeroDivisionError):
        return x, g()
    return x, g()

def two(x, y, z=3):
    g = lambda: (x, y)
    try:
        [(x, (lambda: y)(), z) for y, z, x in ((1, 2, 3), (4, 5, 6))]
        [x for x in 'ab' for y in 'cd']
    except Injected:
        return x, y, *g()
    return x, y, *g()

def loop(x, y):
    g = lambda: (x, y)
    for i in range(2):
        try:
            r = {x: y for x, *y in ('ab', 'cd')}
            for x in (x,):
                if i: r = [y for x in 'e' if [x for y in x]]
        except* Injected:
            y = y
    x, = x,
    return x, y, *g()

def write(x, y):
    g = lambda: (x, y)
    try:
        with open as y:
            pass
    except TypeError:
        pass
    try:
        [x for x in 'ab' for y in x]
    except Injected:
        x = 'x'
        del y
        y = 'y'
    return x.lower(), y.lower(), *g()

def generator(x):
    g = lambda: x
    yield
    try:
        [x for x in 'b']
        yield
    except (Injected, KeyError):
        yield x, g()
    yield x, g()

async def coroutine(x):
    class A:
        def __init__(self): self.n = 0
        def __aiter__(self): return self
        async def __anext__(self):
            self.n += 1
            if self.n == 3: raise StopAsyncIteration
            return self.n
    g = lambda: x
    try:
        [x async for x in A()]
    except Injected:
        return x, g()
    return x, g()

def codes(code):
    return [code, *(d for c in code.co_consts if isinstance(c, types.CodeType) for d in codes(c))]

def drive(f, args):
    r = f(*args)
    if hasattr(r, 'send'):
        try:
            while True:
                v = r.send(None)
                if v:
                    r.close() # not in the next run
                    return v
        except StopIteration as e:
            return e.value
    return r

def tool(event):
    def run(f, args, traced, n):
        count = 0
        def callback(code, *_):
            nonlocal count
            if code in traced:
                count += 1
                if count == n: raise Injected
        M.use_tool_id(3, 'test')
        M.register_callback(3, event, callback)
        if event < M.events.RAISE:
            for c in traced: M.set_local_events(3, c, event)
        else:
            M.set_events(3, event)
        try:
            return drive(f, args)
        except (Injected, ExceptionGroup):
            return 'out'
        finally:
            M.free_tool_id(3)
    return run

def trace(f, args, traced, n):
    count = 0
    def tracer(frame, event, arg):
        nonlocal count
        if frame.f_code not in traced: return None
        frame.f_trace_opcodes = True
        if event == 'opcode':
            count += 1
            if count == n: raise Injected
        return tracer
    sys.settrace(tracer)
    try:
        return drive(f, args)
    except (Injected, ExceptionGroup):
        return 'out'
    finally:
        sys.settrace(None)

E = M.events
EVENTS = (E.INSTRUCTION, E.LINE, E.JUMP, E.BRANCH_LEFT, E.BRANCH_RIGHT, E.STOP_ITERATION, E.PY_YIELD, E.PY_RESUME, E.PY_RETURN,
          E.CALL, E.RAISE, E.RERAISE, E.EXCEPTION_HANDLED, E.PY_UNWIND)
for f, *args in (one, 'X'), (two, 'X', 'Y'), (loop, 'X', 'Y'), (write, 'X', 'Y'), (generator, 'X'), (coroutine, 'X'):
    seen = {}
    for run in trace, *map(tool, EVENTS):
        for n in range(1, 400):
            r = run(f, args, [f.__code__], n)
            seen[r] = seen.get(r, 0) + 1
    print(f.__name__, *sorted(map(''.join, seen)))
`)
	const want = `one XX out
two XYXY out
loop XYXY out
write out xyXY xyxy
generator XX out
coroutine XX out
`
	if status != 0 || errs != "" || out != want {
		t.Errorf("status %d, stderr %s\nstdout %s", status, errs, out)
	}
}
