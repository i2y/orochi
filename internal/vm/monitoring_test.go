package vm

import "testing"

// A callback of EXCEPTION_HANDLED that raises unwinds from the start of the
// handler, whose clean-up then restores the handled exception that the
// handler did not save: orochi restored what an unset register held, so
// that sys.exc_info() returned some other object, and the next exception
// that had it as its context crashed the interpreter.
func TestMonitoringExceptionHandledCallbackRaises(t *testing.T) {
	checkSameAsCPython(t, `
import sys

EVENT = sys.monitoring.events.EXCEPTION_HANDLED
sys.monitoring.use_tool_id(3, "test")

class Callback:
    def __init__(self):
        self.raised = False
    def __call__(self, *args):
        if not self.raised:
            self.raised = True
            raise OSError(42)

class CM:
    def __enter__(self):
        pass
    def __exit__(self, *args):
        print("exit", args[0], sys.exc_info()[0])

def not_matched():
    a = "local"
    try:
        raise KeyError(1)
    except ValueError as e:
        print("not here")

def matched():
    a = "local"
    try:
        raise KeyError(1)
    except KeyError as e:
        print("not here")

def in_with():
    a = "local"
    with CM():
        if a:
            raise KeyError(1)

def in_handler():
    try:
        raise TypeError(2)
    except TypeError:
        try:
            matched()
        finally:
            print("finally", sys.exc_info()[1])

def stop():
    try:
        next(iter([]))
    except StopIteration as e:
        print("stop", repr(e.__context__))

for f in not_matched, matched, in_with, in_handler:
    print(f.__name__)
    sys.monitoring.register_callback(3, EVENT, Callback())
    sys.monitoring.set_events(3, EVENT)
    try:
        f()
    except BaseException as e:
        sys.monitoring.set_events(3, 0)
        print(repr(e))
    sys.monitoring.set_events(3, 0)
    print(sys.exc_info())
    stop()
`)
}

// A thread that ends with a trace and a profile function is not counted any
// more: once the other threads have none, no code stops for their events.
func TestTraceFunctionsOfEndedThreads(t *testing.T) {
	ts := newInitializedThreadState(t)
	if PyRun_SimpleStringFlags(ts, []byte(`
import sys, _thread
def target():
    sys.settrace(lambda *args: None)
    sys.setprofile(lambda *args: None)
handles = [_thread.start_joinable_thread(target) for _ in range(3)]
for h in handles: h.join()
sys.settrace(None)
sys.setprofile(None)
`), nil) != 0 {
		t.Fatal("the program failed")
	}
	if tracing, profiling := ts.interp.sysTracingThreads, ts.interp.sysProfilingThreads; tracing != 0 || profiling != 0 {
		t.Errorf("%d threads trace and %d profile after they ended", tracing, profiling)
	}
	if ts.monitoringActive {
		t.Error("the code still stops for monitoring events")
	}
}

// register_callback of the legacy BRANCH event sets the callbacks of
// BRANCH_LEFT and BRANCH_RIGHT, set_events and set_local_events take it for both
// events, and DISABLE from the callback disables the direction of the event.
func TestMonitoringLegacyBranch(t *testing.T) {
	checkSameAsCPython(t, `
import sys
mon = sys.monitoring
E = mon.events
mon.use_tool_id(1, 'a')
def one(*a): return 1
def two(*a): return 2
def reg(event, fn):
    return getattr(mon.register_callback(1, event, fn), '__name__', None)
print(reg(E.BRANCH, one), reg(E.BRANCH, two), reg(E.BRANCH_LEFT, one), reg(E.BRANCH_RIGHT, None))
print(reg(E.BRANCH, one), reg(E.BRANCH, None), reg(E.BRANCH_LEFT, None), reg(E.BRANCH_RIGHT, None))
print(reg(E.BRANCH, one), reg(E.BRANCH_RIGHT, two), reg(E.BRANCH, None), reg(E.BRANCH_RIGHT, None))

def branches(x, n=4):
    z = None
    for i in range(n):
        if x:
            y = 1
        else:
            y = 2
        x = not x
        while y > 2:
            y -= 1
        z = y if x is None else i
        z = y if x is not None and y else i
    return z

log = []
def line_of(code, offset):
    for start, end, line in code.co_lines():
        if start <= offset < end:
            return line
def make(result):
    def callback(code, src, dst):
        if code is branches.__code__:
            log.append((line_of(code, src) - code.co_firstlineno, line_of(code, dst) - code.co_firstlineno))
        return result
    return callback
def run(what, events, *args):
    log.clear()
    mon.set_local_events(1, branches.__code__, events)
    branches(*args)
    print(what, log)
    log.clear()
    branches(*args)
    print('   again', log)
    log.clear()
    branches(not args[0], *args[1:])
    print('   other way', log)
    mon.set_local_events(1, branches.__code__, 0)
    branches(0, 1)
for result in (None, mon.DISABLE):
    mon.register_callback(1, E.BRANCH, make(result))
    for args in [(1,), (0,), (1, 1), (0, 0)]:
        run((result is None, args), E.BRANCH, *args)
    # One direction alone: the handler takes a branch that is not itself
    # instrumented for a disabled one.
    run('left', E.BRANCH_LEFT, 1)
    run('right', E.BRANCH_RIGHT, 1)
    run('left and line', E.BRANCH_LEFT | E.LINE, 1)
    # The callback of one direction replaces the handler there.
    mon.register_callback(1, E.BRANCH_LEFT, make(None))
    run('mixed', E.BRANCH, 1)
mon.register_callback(1, E.BRANCH, lambda *a: 1/0)
mon.set_local_events(1, branches.__code__, E.BRANCH)
try:
    branches(1)
except ZeroDivisionError as e:
    print(e)

mon.register_callback(1, E.BRANCH, None)
# BRANCH is no local event, but stands for two of them.
for events in 1 << 18, 1 << 18 | E.LINE, 1 << 16, 1 << 16 | E.CALL, 1 << 15 | 1 << 16 | E.CALL, 1 << 11, 1 << 19, -1, E.RAISE, E.BRANCH | E.RAISE:
    for f in lambda: mon.set_local_events(1, branches.__code__, events), lambda: mon.set_events(1, events):
        try: print(events, f(), mon.get_local_events(1, branches.__code__), mon.get_events(1))
        except ValueError as e: print(events, e)
mon.free_tool_id(1)
`)
}

// The first opcode event after a call that sets the trace function is on the line
// of the call: pdb.set_trace() stops there.
func TestOpcodeEventAfterCall(t *testing.T) {
	checkSameAsCPython(t, `
# The first opcode event after a call that sets the trace function.
import sys
def show(f, *args):
    log = []
    first = f.__code__.co_firstlineno
    def trace(frame, event, arg):
        # The POP_TOP that both ways of x and f() reach has no line, and is no
        # instruction of orochi.
        if frame.f_code is f.__code__ and frame.f_lineno:
            log.append((event, frame.f_lineno and frame.f_lineno - first))
            if event == 'opcode' and len(log) > 1 and log[-1] == log[-2]: log.pop()
            frame.f_trace_opcodes = True
        return trace
    def start():
        frame = sys._getframe(1)
        while frame.f_code is not f.__code__: frame = frame.f_back
        frame.f_trace = trace
        frame.f_trace_opcodes = True
        sys.settrace(trace)
    try: r = f(start, *args)
    except Exception as e: r = repr(e)
    sys.settrace(None)
    print(f.__name__, r, *log)
def statement(start):
    x = 1
    start()
    y = 2
    return y
show(statement)
def stored(start):
    x = start()
    y = 2
show(stored)
def last(start):
    if 1:
        start()
show(last)
def keywords(start):
    max(1, 2, key=lambda x: start() or x)
    (lambda *a, **k: start())(*[1], **{})
    return 1
show(keywords)
def loop(start):
    for i in range(2):
        start()
    while i < 3:
        i += 1; start()
show(loop)
def used(start):
    return [start(),
            start()]
show(used)
def trying(start):
    try:
        start()
    except ValueError: pass
    try:
        start(); 1 / 0
    except ZeroDivisionError: start()
    finally: start()
show(trying)
def both(start):
    x = []
    x and start(); y = 1
    y and start()
    y = 2
    x or start()
    y = 3
    (y and
     start())
    y = 4
    if y: start()
    y = 5
    if y and x is not None:
        start()
    y = 6
    y and (x or start())
    return y
show(both)
def raising(start):
    def bad(frame, event, arg):
        if event == 'opcode': raise KeyError(frame.f_lineno - raising.__code__.co_firstlineno)
        return bad
    def go():
        f = sys._getframe(1)
        f.f_trace = bad; f.f_trace_opcodes = True
        sys.settrace(bad)
    try:
        go()
    except KeyError as e: return 'caught', e.args, e.__traceback__.tb_lineno - raising.__code__.co_firstlineno
    return 'not caught'
print(raising(None))
`)
}

// A trace function that raises before an instruction, at every instruction of
// functions with handlers: the clean-up of a handler whose first instruction
// did not run restores the handled exception that CPython restores. Each run
// has a thread of its own, whose handled exception nobody else sees.
func TestTraceFunctionRaisesAtEveryInstruction(t *testing.T) {
	checkSameAsCPython(t, `
import sys, threading

class CM:
    def __enter__(self):
        return self
    def __exit__(self, *args):
        return args[0] is ZeroDivisionError

def handled():
    text = ','.join(['%s' % k for k in 'abc'])
    try:
        1 // 0
    except Exception as e:
        r = [text, str(e)]
        return r

def in_loop():
    for i in 'ab':
        text = [i, [i], (i, 'x')]
        try:
            1 // 0
        except Exception as e:
            r = text
            continue
    return r

def in_with():
    text = [len(x) for x in ('ab', 'c')]
    with CM() as cm:
        if text:
            1 // 0
    return text

def in_finally():
    try:
        try:
            1 // 0
        finally:
            r = [str(k) for k in (1, 2)]
    except ZeroDivisionError:
        return r

def run(f, n):
    count = 0
    line = None
    def tracer(frame, event, arg):
        nonlocal count, line
        if frame.f_code is not f.__code__:
            return None
        frame.f_trace_opcodes = True
        if event == 'opcode':
            count += 1
            line = frame.f_lineno
            if count == n:
                raise KeyError('from the tracer')
        return tracer
    sys.settrace(tracer)
    try:
        r = f()
    except BaseException as e:
        r = e
    finally:
        sys.settrace(None)
    return r, line, count >= n

def one(f, n, seen):
    r, line, more = run(f, n)
    ctx = r.__context__ if isinstance(r, BaseException) else None
    exc = sys.exception()
    if line is not None:
        line -= f.__code__.co_firstlineno
    seen.add((repr(r), str(line), repr(ctx), repr(exc)))
    if not more:
        seen.done = True

class Seen(set):
    done = False

for f in handled, in_loop, in_with, in_finally:
    print(f.__name__)
    seen, n = Seen(), 0
    while not seen.done and n < 1000:
        n += 1
        t = threading.Thread(target=one, args=(f, n, seen))
        t.start()
        t.join()
    for state in sorted(seen):
        print('   ', *state)
`)
}
