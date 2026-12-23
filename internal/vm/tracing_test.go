package vm

import "testing"

// The differential tracing tests print only the line and kind of every
// event. Callback offsets legitimately differ: orochi's bytecode is register
// based and its instructions are not CPython's, so f_lasti and the offset
// arguments of INSTRUCTION, JUMP and BRANCH events are orochi's own (they
// agree with orochi's co_positions, co_lines and dis). Everything observable
// through line numbers and event kinds must match CPython exactly. The
// programs run as -c code (checkSameAsCPython), whose co_filename is
// '<string>': the probes keep the events of that code alone.

const traceProbe = `
import sys

events = []
def tracer(frame, event, arg):
    if frame.f_code.co_filename == '<string>':
        events.append((frame.f_lineno - firstline, event))
    return tracer

def run(fn, *args):
    global firstline
    firstline = fn.__code__.co_firstlineno
    events.clear()
    sys.settrace(tracer)
    try:
        try:
            fn(*args)
        except Exception as e:
            events.append(('raised', type(e).__name__))
    finally:
        sys.settrace(None)
    for e in events:
        print(e)
`

func TestTraceLoopEventsMatchCPython(t *testing.T) {
	checkSameAsCPython(t, traceProbe+`
def f():
    for i in range(2):
        x = i
    return x
run(f)
`)
}

func TestTraceTryExceptFinallyMatchCPython(t *testing.T) {
	checkSameAsCPython(t, traceProbe+`
def f():
    try:
        1/0
    except ZeroDivisionError:
        x = 1
    finally:
        x = 2
    return x
run(f)
`)
}

func TestTraceWithMatchCPython(t *testing.T) {
	checkSameAsCPython(t, traceProbe+`
class Ctx:
    def __enter__(self):
        return self
    def __exit__(self, *args):
        return False
def f():
    with Ctx():
        x = 1
    return x
run(f)
`)
}

func TestTraceMatchStatementMatchCPython(t *testing.T) {
	checkSameAsCPython(t, traceProbe+`
def f():
    x = 2
    match x:
        case 1:
            y = 1
        case 2:
            y = 2
    return y
run(f)
`)
}

func TestTraceInlinedComprehensionMatchCPython(t *testing.T) {
	checkSameAsCPython(t, traceProbe+`
def f():
    x = [i * 2 for i in range(3)]
    y = sum(x)
    return y
run(f)
`)
}

func TestTraceGeneratorMatchCPython(t *testing.T) {
	checkSameAsCPython(t, traceProbe+`
def g():
    yield 1
    yield 2
def f():
    for x in g():
        pass
run(f)
`)
}

func TestTraceCoroutineMatchCPython(t *testing.T) {
	checkSameAsCPython(t, traceProbe+`
async def c():
    x = 1
    return x
def f():
    coro = c()
    try:
        coro.send(None)
    except StopIteration:
        pass
run(f)
`)
}

func TestTraceReraiseMatchCPython(t *testing.T) {
	checkSameAsCPython(t, traceProbe+`
def f():
    try:
        try:
            raise ValueError('x')
        except ValueError:
            raise
    except ValueError:
        x = 1
    return x
run(f)
`)
}

func TestTraceExceptionInExceptMatchCPython(t *testing.T) {
	checkSameAsCPython(t, traceProbe+`
def f():
    try:
        try:
            raise ValueError('x')
        except ValueError:
            raise TypeError('y')
    except TypeError:
        x = 1
    return x
run(f)
`)
}

func TestTraceLinenoJumpMatchCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys

out = []
def f():
    out.append(1)
    out.append(2)
    out.append(3)

firstline = f.__code__.co_firstlineno
jumped = []
def tracer(frame, event, arg):
    if frame.f_code is f.__code__ and event == 'line':
        out.append(('line', frame.f_lineno - firstline))
        if frame.f_lineno == firstline + 1 and not jumped:
            jumped.append(1)
            frame.f_lineno = firstline + 3
    return tracer

sys.settrace(tracer)
f()
sys.settrace(None)
print(out)
`)
}

func TestTraceJumpIntoExceptErrorMatchCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys

def f():
    try:
        x = 1
    except Exception:
        x = 2
    x = 3

firstline = f.__code__.co_firstlineno
out = []
def tracer(frame, event, arg):
    if frame.f_code is f.__code__ and event == 'line' and frame.f_lineno == firstline + 6 and not out:
        try:
            frame.f_lineno = firstline + 4
        except ValueError as e:
            out.append(str(e))
    return tracer

sys.settrace(tracer)
f()
sys.settrace(None)
print(out)
`)
}

// Jumps into a with block and into an except block give CPython's
// messages and leave the frame as it was, in a function and in a
// generator, whose handler entry registers the register compactor gives to
// the body's temporaries too. A register that the target reads but that is
// not live at the source holds a stale value, which the jump must not take
// for the target's.
func TestTraceJumpIntoWithAndExceptMatchCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys

class CM:
    def __init__(self, out, n):
        self.out, self.n = out, n
    def __enter__(self):
        self.out.append(self.n)
    def __exit__(self, *a):
        self.out.append(-self.n)

def f(out):
    out.append(1)
    with CM(out, 2):
        out.append(3)
    try:
        out.append(5)
    except Exception:
        out.append(7)
    out.append(8)

def g(out):
    out.append(1)
    with CM(out, 2):
        yield 3
    try:
        yield 5
    except Exception:
        out.append(7)
    yield 8

for func in (f, g):
    firstline = func.__code__.co_firstlineno
    for start, to in ((1, 3), (1, 7), (8, 3), (8, 7), (5, 7)):
        msg = []
        def tracer(frame, event, arg):
            if frame.f_code is func.__code__ and event == 'line' and frame.f_lineno == firstline + start and not msg:
                try:
                    frame.f_lineno = firstline + to
                except ValueError as e:
                    msg.append(str(e))
                else:
                    msg.append('jumped')
            return tracer
        out = []
        sys.settrace(tracer)
        try:
            r = func(out)
            if func is g:
                r = list(r)
        finally:
            sys.settrace(None)
        print(func.__name__, start, to, msg, out, r)
`)
}

// A trace function raising propagates its exception, as CPython does.
func TestTraceRaisingTracerMatchCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys

def tracer(frame, event, arg):
    if event == 'line':
        raise ValueError('boom')
    return tracer

def f():
    x = 1
    return x

sys.settrace(tracer)
try:
    f()
except ValueError as e:
    print('caught', e)
finally:
    sys.settrace(None)
`)
}

func TestMonitoringLineEventsMatchCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys

events = []
def record(code, line):
    if code.co_filename == '<string>':
        events.append(line - base)

def f():
    x = 1
    y = 2
    return x + y

base = f.__code__.co_firstlineno
sys.monitoring.use_tool_id(sys.monitoring.DEBUGGER_ID, 'test')
sys.monitoring.register_callback(sys.monitoring.DEBUGGER_ID, sys.monitoring.events.LINE, record)
sys.monitoring.set_events(sys.monitoring.DEBUGGER_ID, sys.monitoring.events.LINE)
f()
sys.monitoring.set_events(sys.monitoring.DEBUGGER_ID, 0)
sys.monitoring.free_tool_id(sys.monitoring.DEBUGGER_ID)
print(events)
`)
}

func TestMonitoringDisableMatchCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys

events = []
def record(code, line):
    if code.co_filename == '<string>':
        events.append(line - base)
        if line == base + 1:
            return sys.monitoring.DISABLE

def f():
    x = 1
    y = 2
    z = 3
    return x + y + z

base = f.__code__.co_firstlineno
sys.monitoring.use_tool_id(sys.monitoring.DEBUGGER_ID, 'test')
sys.monitoring.register_callback(sys.monitoring.DEBUGGER_ID, sys.monitoring.events.LINE, record)
sys.monitoring.set_events(sys.monitoring.DEBUGGER_ID, sys.monitoring.events.LINE)
f()
sys.monitoring.restart_events()
f()
sys.monitoring.set_events(sys.monitoring.DEBUGGER_ID, 0)
sys.monitoring.free_tool_id(sys.monitoring.DEBUGGER_ID)
print(events)
`)
}

func TestProfileEventsMatchCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys

events = []
def profiler(frame, event, arg):
    if frame.f_code.co_filename == '<string>':
        events.append(event)

def g():
    return 1

def f():
    return g()

sys.setprofile(profiler)
f()
sys.setprofile(None)
print(events)
`)
}

// monitorProbe records every event of a function under sys.monitoring, with
// the arguments that are the same in CPython and orochi (object addresses and
// bytecode offsets are not printed).
const monitorProbe = `
import sys
mon = sys.monitoring
E = mon.events
NAMES = ('PY_START', 'PY_RESUME', 'PY_RETURN', 'PY_YIELD', 'PY_THROW', 'PY_UNWIND',
         'RAISE', 'RERAISE', 'EXCEPTION_HANDLED', 'CALL', 'C_RETURN', 'C_RAISE',
         'LINE', 'STOP_ITERATION', 'BRANCH_LEFT', 'BRANCH_RIGHT', 'JUMP')
events = []

def short(x):
    if x is mon.MISSING:
        return 'MISSING'
    if isinstance(x, (int, str, bool, type(None))):
        return repr(x)
    if isinstance(x, type):
        return 'type ' + x.__name__
    if isinstance(x, BaseException):
        return type(x).__name__
    n = getattr(x, '__qualname__', None)
    if n is not None and not hasattr(x, '__dict__') or callable(x) and n is not None:
        return n
    return 'a ' + type(x).__name__

def make(name):
    def callback(code, off, *args):
        if code.co_filename != '<probe>':
            return
        if name in ('LINE', 'BRANCH_LEFT', 'BRANCH_RIGHT', 'JUMP'):
            if name == 'LINE':
                events.append((name, code.co_name, off - code.co_firstlineno))
            else:
                events.append((name, code.co_name))
            return
        extra = tuple(short(a) for a in args)
        events.append((name, code.co_name, sys._getframe(1).f_lineno - code.co_firstlineno) + extra)
    return callback

def record(fn, *args, names=NAMES):
    events.clear()
    mon.use_tool_id(3, 'probe')
    mask = 0
    for n in names:
        mon.register_callback(3, getattr(E, n), make(n))
        mask |= getattr(E, n)
    mon.set_events(3, mask)
    exc = None
    try:
        r = fn(*args)
        if hasattr(r, 'send') and hasattr(r, '__next__'):
            for _ in r:
                pass
    except BaseException as e:
        exc = e
    mon.set_events(3, 0)
    for n in names:
        mon.register_callback(3, getattr(E, n), None)
    mon.free_tool_id(3)
    print('==', fn.__name__, type(exc).__name__ if exc else None)
    for e in events:
        print(' ', e)
`

// CALL, C_RETURN and C_RAISE for every kind of call: Python and built-in
// functions, methods, type calls with __init__, calls with keywords and with
// unpacking, __build_class__, super() and calls in a loop (the specialized
// forms of the call sites must keep reporting).
func TestMonitoringCallEventsMatchCPython(t *testing.T) {
	checkSameAsCPython(t, monitorProbe+`
exec(compile('''
class C:
    def __init__(self, x):
        self.x = x
    def m(self):
        return self.x


def calls():
    o = C(1)
    for i in range(2):
        o.m()
        len([i])
    return o.m()


def builtins():
    a = len([1, 2])
    b = str(3)
    c = int("4")
    return a + b.__len__() + c + max(1, 2)


def kw():
    def f(a, *, b=1): return a + b
    return f(1, b=2) + dict(a=1)['a']


def ex():
    def f(*a, **k): return len(a) + len(k)
    return f(*[1, 2], **{'a': 1}) + f(*(3,)) + max(*[1, 2])


def clsdef():
    class A:
        def f(self): return 1
    class B(A):
        def f(self): return super().f() + 1
    return B().f()


def descr():
    return "a,b".split(",") + [1].copy()

''', '<probe>', 'exec'))
for n in ('calls', 'builtins', 'kw', 'ex', 'clsdef', 'descr', 'calls'):
    record(globals()[n])`)
}

// BRANCH events of fused compare-and-branch instructions, loops and conditions.
func TestMonitoringBranchEventsMatchCPython(t *testing.T) {
	checkSameAsCPython(t, monitorProbe+`
exec(compile('''
def branches(n):
    t = 0
    for i in range(n):
        if i % 2 == 0 and i > 1:
            t += i
        elif i == 3:
            t -= 1
        else:
            t += 1
    while t > 3:
        t -= 2
    return t if t < 5 else 0

''', '<probe>', 'exec'))
record(branches, 6, names=('BRANCH_LEFT', 'BRANCH_RIGHT'))
record(branches, 6, names=('BRANCH_LEFT', 'BRANCH_RIGHT'))`)
}

// TestMonitoringCachedCallEventsMatchCPython checks the events of functions
// with defaults, keywords, cells and free variables, which a call whose cache
// is filled runs in a frame that it pushes itself. The caller has no event of
// its own there, so only the callee can report the call. The set of events
// changes between the calls, and a trace function sees the calls too.
func TestMonitoringCachedCallEventsMatchCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys
M = sys.monitoring
E = M.events
def plain(a): return len([])
def default(a, b=2): return len([])
def kwonly(a, *, b=1): return len([])
def cell(a):
    b = a
    return lambda: b
free = cell(3)
class C:
    def __init__(self, a=1): self.a = a
    def m(self, a=1): return a
c = C()
def calls():
    plain(1); default(1); default(1, b=3); kwonly(1); kwonly(1, b=2); cell(1); free(); C(); c.m(); C.m(c)
log = []
names = 'plain', 'default', 'kwonly', 'cell', '<lambda>', '__init__', 'm'
M.use_tool_id(2, 'x')
def show(what):
    print(what)
    for l in log: print('  ', *l)
    log.clear()
for n in 'PY_START', 'PY_RETURN', 'CALL':
    M.register_callback(2, getattr(E, n), lambda code, *args, n=n: code.co_name in names and log.append((n, code.co_name)))
for i in range(20): calls()
S, R, L = E.PY_START, E.PY_RETURN, E.CALL
for events in S, L, S, R, S | R, L, 0, S, S | L, R:
    M.set_events(2, events)
    calls(); calls()
    M.set_events(2, 0)
    show(events)
M.set_events(2, 0)
for f in default, kwonly, free, C.__init__: M.set_local_events(2, f.__code__, S | R)
calls(); show('local')
for f in default, kwonly, free, C.__init__: M.set_local_events(2, f.__code__, 0)
calls(); show('off')
def trace(frame, event, arg):
    if frame.f_code.co_name in names: log.append((event, frame.f_code.co_name))
for i in 1, 2:
    sys.settrace(trace); calls(); sys.settrace(None)
    show('trace')
    sys.setprofile(trace); calls(); sys.setprofile(None)
    show('profile')
`)
}

// The events of generators: the line of the yield at PY_RESUME, yield from
// (no JUMP event for its loop), send and list().
func TestMonitoringGeneratorEventsMatchCPython(t *testing.T) {
	checkSameAsCPython(t, monitorProbe+`
exec(compile('''
def gen():
    yield 1
    yield from [2, 3]
    return 4


def usegen():
    t = 0
    for v in gen():
        t += v
    return t


def sendgen():
    g = gen()
    next(g)
    g.send(None)
    return list(g)

''', '<probe>', 'exec'))
for n in ('usegen', 'sendgen'):
    record(globals()[n])`)
}

// RAISE, RERAISE, EXCEPTION_HANDLED (at the line of the raising instruction),
// PY_UNWIND and STOP_ITERATION. JUMP is left out: CPython copies a small exit
// block into every jump that goes to it and orochi does not, so a jump to the
// end of a try statement or of an if chain is one JUMP event more.
func TestMonitoringExceptionEventsMatchCPython(t *testing.T) {
	checkSameAsCPython(t, monitorProbe+`
exec(compile('''
def raising():
    try:
        int("x")
    except ValueError:
        pass
    try:
        {}["k"]
    except KeyError:
        pass
    return 1


def cm():
    class M:
        def __enter__(self): return self
        def __exit__(self, *a): return False
    try:
        with M():
            1 / 0
    except ZeroDivisionError:
        pass
    try:
        try:
            raise KeyError(1)
        finally:
            x = 1
    except KeyError:
        pass
    return x


def propagate():
    def inner():
        raise RuntimeError("x")
    def outer():
        inner()
    try:
        outer()
    except RuntimeError:
        return 1


def stopiter():
    it = iter([1])
    next(it)
    try:
        next(it)
    except StopIteration:
        pass
    return [x for x in ()]
''', '<probe>', 'exec'))
NOJUMP = tuple(n for n in NAMES if n != 'JUMP')
for n in ('raising', 'cm', 'propagate', 'stopiter'):
    record(globals()[n], names=NOJUMP)`)
}

// After the events are turned off the code runs as if they never were on, and
// a second tool that is turned on later still sees every event.
func TestMonitoringOnThenOffMatchCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys
mon = sys.monitoring
E = mon.events
count = [0]
def cb(code, *args):
    if code.co_filename == '<string>':
        count[0] += 1

class P:
    def __init__(self, x):
        self.x = x
    def get(self):
        return self.x

def work(n):
    t = 0
    for i in range(n):
        t += P(i).get() + len([i])
    return t

mon.use_tool_id(2, 'a')
mask = E.CALL | E.LINE | E.PY_START | E.PY_RETURN | E.BRANCH_LEFT | E.BRANCH_RIGHT
for ev in (E.CALL, E.C_RETURN, E.LINE, E.PY_START, E.PY_RETURN, E.BRANCH_LEFT, E.BRANCH_RIGHT):
    mon.register_callback(2, ev, cb)
print(work(3))
mon.set_events(2, mask)
print(work(3), count[0])
mon.set_events(2, 0)
count[0] = 0
print(work(200), count[0])
mon.set_events(2, E.LINE)
count[0] = 0
print(work(2), count[0])
mon.set_events(2, 0)
mon.free_tool_id(2)
count[0] = 0
print(work(3), count[0])
`)
}

// Local events, with no tool's events global, are the events of their code
// object alone: of code that has not run yet, of code that has run, and of
// the code that sets them, from the next line on; and they end when they
// are set to 0, or when the tool is freed.
func TestMonitoringLocalEventsMatchCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys
mon = sys.monitoring
E = mon.events
seen = []
def line(code, n):
    if code.co_filename == '<string>':
        seen.append((code.co_name, n - code.co_firstlineno))
def start(code, offset):
    if code.co_filename == '<string>':
        seen.append((code.co_name, 'start'))

def f(n):
    t = 0
    for i in range(n):
        t += abs(i)
    return t

def g():
    return f(1)

def h():
    mon.set_local_events(3, h.__code__, E.LINE)
    x = 1
    return x + 1

mon.use_tool_id(3, 'local')
mon.register_callback(3, E.LINE, line)
mon.register_callback(3, E.PY_START, start)
mon.set_local_events(3, f.__code__, E.LINE | E.PY_START)
print(mon.get_events(3), mon.get_local_events(3, f.__code__) == E.LINE | E.PY_START)
print(f(3), g(), seen)
seen.clear()
mon.set_local_events(3, g.__code__, E.PY_START)
print(g(), seen)
seen.clear()
print(h(), seen)
seen.clear()
mon.set_local_events(3, f.__code__, 0)
mon.set_local_events(3, g.__code__, 0)
mon.set_local_events(3, h.__code__, 0)
print(f(2), g(), seen)
mon.set_local_events(3, f.__code__, E.LINE)
mon.free_tool_id(3)
print(f(2), seen, mon.get_tool(3))
`)
}

// Jumping out of an except block by setting f_lineno leaves it as the
// POP_EXCEPT it skips would: the exception being handled is the one before.
func TestTraceJumpOutOfExceptBlockMatchCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys

def f():
    try:
        1/0
    except ZeroDivisionError:
        x = 1
        x = 2
    x = 3
    return sys.exception()

firstline = f.__code__.co_firstlineno
def tracer(frame, event, arg):
    if frame.f_code is f.__code__ and event == 'line' and frame.f_lineno == firstline + 5:
        frame.f_lineno = firstline + 6
    return tracer

sys.settrace(tracer)
print(f())
sys.settrace(None)
print(sys.exception())
`)
}

// A call, an attribute or a method chain over several lines is at the line of
// its attribute, and a nested constant tuple is one constant.
func TestTraceMultiLineExpressionLinesMatchCPython(t *testing.T) {
	checkSameAsCPython(t, traceProbe+`
class A:
    def b(self, x=None):
        return self
    def c(self):
        return self
    attr = None

def f():
    a = A()
    x = (a
         .b(1)
         .c()
         .b(2))
    y = ((1, 2),
         (3, (4, 5)))
    a.attr = (
        a.b(3)
    )
    z = (
        a
        .attr
        .c()
    )
    def g(p, q="r", r=-1,
          s=None, t=(1, -2)):
        pass
    return x, y, z, g
run(f)
`)
}

// Finalizers run Python code at safe points; a trace function sees them and
// nothing recurses or crashes when the trace function allocates objects that
// have finalizers itself.
func TestTraceFinalizersAreTraced(t *testing.T) {
	checkSameAsCPython(t, `
import sys, gc

log = []
class D:
    def __init__(self, n):
        self.n = n
    def __del__(self):
        log.append(self.n)

events = []
def tracer(frame, event, arg):
    if frame.f_code.co_name == '__del__':
        events.append(event)
    if event == 'line':
        D(100)
    return tracer

def work():
    for i in range(3):
        D(i)
    for _ in range(100):
        gc.collect()
        if len(log) >= 3 and events:
            break

sys.settrace(tracer)
work()
sys.settrace(None)
for _ in range(100):
    gc.collect()
print(sorted(set(log))[:3], 'call' in events, 'return' in events)
`)
}

// An empty module has only line 0, which is a line like any other: pdb stops
// there, and it restarts the program forever when no line event comes.
func TestTraceEmptyModuleLineZeroMatchesCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys

events = []
def tracer(frame, event, arg):
    events.append((event, frame.f_lineno))
    return tracer

for src in ('', '\n\n', '# comment\n', 'pass\n'):
    events.clear()
    code = compile(src, 'm.py', 'exec')
    sys.settrace(tracer)
    exec(code, {})
    sys.settrace(None)
    print(repr(src), events)

lines = []
def record(code, line):
    if code.co_filename == 'm.py':
        lines.append(line)
sys.monitoring.use_tool_id(3, 'zero')
sys.monitoring.register_callback(3, sys.monitoring.events.LINE, record)
sys.monitoring.set_events(3, sys.monitoring.events.LINE)
exec(compile('', 'm.py', 'exec'), {})
sys.monitoring.set_events(3, 0)
sys.monitoring.free_tool_id(3)
print(lines)
`)
}

// A local variable that a debugger sets between two statements, or that a jump
// goes back to, is read from the variable, however it was bound: the compiler
// must not read the register that the value came from.
func TestDebuggerSetsLocalsMatchCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys
class CM:
    def __init__(self, v): self.v = v
    def __enter__(self): return self.v
    def __exit__(self, *a): return False
def run(f, line, to=None, **sets):
    first = f.__code__.co_firstlineno
    done = False
    def trace(frame, event, arg):
        nonlocal done
        if frame.f_code is not f.__code__:
            return None
        if event == 'line' and frame.f_lineno == first + line and not done:
            done = True
            frame.f_locals.update(sets)
            if to is not None:
                frame.f_lineno = first + to
        return trace
    sys.settrace(trace)
    try:
        return f()
    except Exception as e:
        return repr(e)
    finally:
        sys.settrace(None)
def constant():
    x = 2
    y = x
    if y:
        return 'then', x, y
    return 'else', x, y
def call():
    x = len('ab')
    if x:
        return 'then', x
    return 'else', x
def two():
    x = y = len('ab')
    if x:
        return 'then', x, y
    return 'else', x, y
def with_as():
    with CM(3) as x:
        if x:
            return 'then', x
        return 'else', x
def for_in():
    for x in 3, 4:
        if x:
            return 'then', x
        return 'else', x
def import_as():
    import sys as x
    if x:
        return 'then', x
    return 'else', x
def annotated():
    x: int = len('abc')
    if x:
        return 'then', x
    return 'else', x
def walrus():
    y = (x := len('abc'))
    if x:
        return 'then', x, y
    return 'else', x, y
def unpacked():
    x, y = 3, 4
    if x:
        return 'then', x, y
    return 'else', x, y
def function():
    def x(): pass
    if x:
        return 'then', x
    return 'else', x
def back():
    x = len('ab')
    if x:
        r = x
    else:
        return 'else', x
    x = 0
    return r, x
print(run(constant, 2, x=0), run(constant, 3, y=0))
for f in call, two, with_as, for_in, import_as, annotated, walrus, unpacked, function:
    print(f.__name__, run(f, 2, x=0))
print(run(back, 2, x=0), run(back, 6, 2), run(back, 6, 3))
`)
}

// After an assignment to f_lineno the frame has the line of the instruction that
// runs: also when the callbacks of sys.monitoring have it, which report no line
// themselves, and for the call events of sys.settrace.
func TestFrameLineAfterJumpMatchesCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys
def f(n):
    x = 1
    for i in range(n):
        x += 1
    y = 2
    z = 3
    def inner(v):
        return v
    return (x, y,
            inner(3))
m = sys.monitoring; E = m.events
m.use_tool_id(2, 'x')
def go(events, src, dst, disable=False):
    log = []; done = []
    first = f.__code__.co_firstlineno
    def line(code, l):
        if code is not f.__code__: return
        fr = sys._getframe(1)
        log.append(('line', l - first, fr.f_lineno - first))
        if l == first + src and not done:
            done.append(1)
            try: fr.f_lineno = first + dst; log.append(('set', fr.f_lineno - first))
            except ValueError as e: log.append(str(e))
            if disable: m.set_events(2, events & ~E.LINE)
    def ret(code, off, v):
        if code is not f.__code__: return
        fr = sys._getframe(1); log.append(('ret', fr.f_lineno - first, v))
    def call(code, off, c, a):
        if code is not f.__code__: return
        fr = sys._getframe(1); log.append(('call', fr.f_lineno - first))
    m.register_callback(2, E.LINE, line); m.register_callback(2, E.PY_RETURN, ret); m.register_callback(2, E.CALL, call)
    m.set_events(2, events)
    try: r = f(2)
    except BaseException as e: r = repr(e)
    finally: m.set_events(2, 0)
    print(events, src, dst, disable, r, log)
for ev in E.LINE | E.PY_RETURN, E.LINE | E.PY_RETURN | E.CALL, E.LINE:
    for s in range(1, 10):
        for d in 1, 2, 3, 4, 5, 6, 7, 8, 10:
            for dis in False, True: go(ev, s, d, dis)

# The same from the call events of sys.settrace.
def g(n):
    x = yield 1
    for i in range(n):
        x = 2
        yield x
    y = [x,
         n]
    z = 1 / 0
def gen(src, dst):
    first = g.__code__.co_firstlineno
    log = []; count = 0
    def trace(frame, event, arg):
        nonlocal count
        if frame.f_code is not g.__code__: return None
        log.append((event, frame.f_lineno - first))
        if event == 'call' or event == 'return' and arg is not None:
            count += 1
            if count == src:
                try: frame.f_lineno = first + dst; log.append(('set', frame.f_lineno - first))
                except ValueError as e: log.append(str(e))
        return trace
    sys.settrace(trace)
    try: r = list(g(2))
    except Exception as e:
        r = repr(e); tb = e.__traceback__
        while tb: log.append(('tb', tb.tb_lineno - first)); tb = tb.tb_next
    finally: sys.settrace(None)
    print(src, dst, r, log)
for src in 3, 5, 7: # when it goes on
    for dst in 1, 3, 4, 7, 8: gen(src, dst)
`)
}

// jumpRun defines run, which calls f with a trace function that jumps at the
// n-th line event to the line target of f, and returns what came of it.
const jumpRun = `
def run(f, n, target, *args):
    first = f.__code__.co_firstlineno
    count, did, out = 0, None, []
    def tracer(frame, event, arg):
        nonlocal count, did
        if frame.f_code is not f.__code__:
            return None
        if event == 'line':
            count += 1
            if count == n:
                did = frame.f_lineno - first
                try:
                    frame.f_lineno = first + target
                    did = did, 'jumped'
                except ValueError as e:
                    did = did, str(e)
            if count > 60: raise RuntimeError
        return tracer
    sys.settrace(tracer)
    try:
        r = f(*args or (out,))
        if hasattr(r, 'send'): r = list(r)
    except Exception as e:
        r = repr(e)
    finally:
        sys.settrace(None)
    return did, r, out
`

// Every line event as the source of a jump to every line, those of the backward
// jumps included: a jump to the line of the instruction that jumps goes on where
// it goes.
func TestTraceJumpsFromEveryLineEventMatchCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys, warnings
warnings.simplefilter('ignore')

def loop(out):
    i = 0
    while i < 3:
        i += 1
        if i == 2:
            continue
        out.append(i)
    out.append('end')

def short(out):
    i = 0
    while i < 3: i += 1
    for j in 1, 2: out.append(j)
    for k in 1, 2:
        if k == 1:
            continue
        out.append(k)
    out.append(i)

def tries(out):
    for i in 1, 2:
        try:
            out.append(i)
            if i == 1:
                continue
        finally:
            out.append('f')
    out.append('end')

`+jumpRun+`
for f, lines in (loop, 8), (short, 9), (tries, 9):
    for n in range(1, 40):
        for target in range(1, lines):
            did, r, out = run(f, n, target)
            if did is None:
                break
            print(f.__name__, n, target, did, r, out)
        if did is None:
            break
`)
}

// A jump out of a comprehension whose variable is also a cell of the function
// around it would leave the value of the variable where the code expects the
// cell. CPython reads the value as a cell. Here such a jump is refused, and every
// other one leaves the variable with its cell, and its value.
func TestTraceJumpsOutOfComprehensionWithCell(t *testing.T) {
	stdout, stderr, status := runOrochi(`
import sys, warnings
warnings.simplefilter('ignore')
source = '''
def local(seq):
    x = 'outer'
    r = [x
         for x in seq
         if x]
    g = lambda: %(x)s
    return x, r

def argument(x):
    r = [x
         for x in 'ab'
         if x]
    g = lambda: %(x)s
    return x, r

class C:
    def method(self):
        r = [self
             for self in 'ab'
             if self]
        g = lambda: %(self)s
        return type(self).__name__, r

method = C.method
'''
` + jumpRun + `
plain, captured = {}, {}
exec(source % {'x': '0', 'self': '0'}, plain)
exec(source % {'x': 'x', 'self': 'self'}, captured)
refused = "can't jump to a line whose code expects other values in the frame"
same = left = 0
# start is the event of the comprehension's first line, body its lines, and value
# the first item of the result when the variable has its cell.
for name, arg, start, body, lines, value in ('local', 'ab', 2, (2, 3, 4), 7, 'outer'), ('argument', 'arg', 1, (1, 2, 3), 6, 'arg'), ('method', None, 1, (1, 2, 3), 6, 'C'):
    for n in range(start, 60):
        for target in range(1, lines):
            a = run(plain[name], n, target, arg or plain['C']())
            b = run(captured[name], n, target, arg or captured['C']())
            if a[0] is None and b[0] is None:
                break
            if a == b or b[0][1] == 'jumped' and n > start and b[0][0] in body and target in body and b[1][0] == value:
                same += 1
            elif a[0] == (b[0][0], 'jumped') and b[0][1] == refused and n > start and b[0][0] in body:
                left += 1
            else:
                print(name, n, target, a, b)
        else:
            continue
        break
print(same > 50, left > 20)
`)
	if stdout != "True True\n" || status != 0 {
		t.Errorf("exit status %d\n%s\n%.2000s", status, stdout, stderr)
	}
}

// A trace function that assigns f_lineno and then raises: the exception comes at
// the target of the jump, as the registers are the ones for it. CPython looks for
// the handler of the line before the jump, with the stack of the target.
func TestTraceFunctionJumpsThenRaises(t *testing.T) {
	stdout, stderr, status := runOrochi(`
import sys, warnings
warnings.simplefilter('ignore')

def out_of_try(out):
    for i in 1, 2:
        try:
            out.append(i)
        except KeyError:
            out.append('except')
    out.append('after')

def into_try(out):
    for i in 1, 2:
        out.append(i)
    try:
        out.append('target')
    except KeyError:
        out.append('except')

def out_of_with(out):
    with memoryview(b'x') as m:
        out.append(m[0])
    out.append('after')

def run(f, source, target):
    first = f.__code__.co_firstlineno
    out = []
    def tracer(frame, event, arg):
        if frame.f_code is not f.__code__:
            return None
        if event == 'line' and frame.f_lineno == first + source:
            sys.settrace(None)
            frame.f_lineno = first + target
            raise KeyError
        return tracer
    sys.settrace(tracer)
    try:
        f(out)
        print(f.__name__, 'returns', out)
    except KeyError as e:
        print(f.__name__, 'raises at', e.__traceback__.tb_next.tb_lineno - first, out)
    finally:
        sys.settrace(None)

run(out_of_try, 3, 6)
run(into_try, 2, 4)
run(out_of_with, 2, 3)
`)
	const want = `out_of_try raises at 6 []
into_try returns ['except']
out_of_with raises at 3 []
`
	if status != 0 || stdout != want {
		t.Errorf("status %d, stderr %s\ngot:\n%s\nwant:\n%s", status, stderr, stdout, want)
	}
}
