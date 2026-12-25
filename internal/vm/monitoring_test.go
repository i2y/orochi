// Differential tests of sys.monitoring (Python/instrumentation.c) and of the
// legacy events layered on it (Python/legacy_tracing.c). Offsets of orochi's
// register bytecode are its own, so the programs print the lines, the order and
// the arguments of the events, not the offsets.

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

def groups():
    try:
        raise ExceptionGroup('g', [ValueError(1), KeyError(2)])
    except* ValueError as e:
        r = [str(e)]
    except* KeyError:
        r.append(2)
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

for f in handled, in_loop, in_with, in_finally, groups:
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

// The arguments, errors, signatures and docstrings of the functions.
func TestMonitoringFunctionArguments(t *testing.T) {
	checkSameAsCPython(t, `
import sys
mon = sys.monitoring
E = mon.events
def f(): pass
mon.use_tool_id(1, 'a')
code = f.__code__
for name, *args in [
    ('use_tool_id',), ('use_tool_id', 1), ('use_tool_id', 'a', 'b'), ('use_tool_id', 1.5, 'x'),
    ('use_tool_id', 9, 'x'), ('use_tool_id', 3, 5), ('use_tool_id', 1, 'x'), ('use_tool_id', True, 'x'),
    ('get_tool',), ('get_tool', 'x'), ('get_tool', 2**70), ('get_tool', 2**33), ('get_tool', -1), ('get_tool', 1), ('get_tool', 1, 2),
    ('register_callback', 1, 2), ('register_callback', 1, 3, None), ('register_callback', 1, 0, None),
    ('register_callback', 1, 1 << 20, None), ('register_callback', 1, -2**31, None), ('register_callback', 1, 2**31, None),
    ('register_callback', 6, 1, None), ('register_callback', 1, 'a', None),
    ('set_events', 1), ('set_events', 1, 1 << 19), ('set_events', 1, -1), ('set_events', 1, E.C_RETURN),
    ('set_events', 4, 1), ('set_events', 1, 'a'), ('set_events', 1, 2**40), ('get_events', 8), ('get_events',),
    ('set_local_events', 1, f, 1), ('set_local_events', 1, code, 1 << 19), ('set_local_events', 1, code, -1),
    ('set_local_events', 1, code, E.C_RAISE), ('set_local_events', 4, code, 1), ('set_local_events', 8, code, 1),
    ('set_local_events', 'a', f, 'b'), ('set_local_events', 8, f, 'b'), ('set_local_events', 8, f, 1),
    ('get_local_events', 8, code), ('get_local_events', 1, f), ('get_local_events', 1), ('get_local_events', 4, code),
    ('get_local_events', 'a', f), ('get_local_events', 9, f),
    ('restart_events', 1), ('_all_events', 1), ('clear_tool_id', 4), ('clear_tool_id', 7), ('free_tool_id', 8),
    ('free_tool_id', 'q'), ('free_tool_id',)]:
    try:
        print(name, len(args), getattr(mon, name)(*args))
    except Exception as e:
        print(name, len(args), type(e).__name__, e)
for name in sorted(vars(mon)):
    x = getattr(mon, name)
    if callable(x):
        print(name, repr(x.__doc__), x.__text_signature__)
        try: x(tool_id=1)
        except TypeError as e: print('  ', e)
print(mon.__doc__, mon.__name__, type(mon.DISABLE), sorted(vars(mon)))
`)
}

// DISABLE lasts until restart_events, also when another tool changes its
// events, and ends when the tool gives up the event and takes it again.
func TestMonitoringDisableLasts(t *testing.T) {
	checkSameAsCPythonExcept(t, map[string]struct{ got, reason string }{
		"('another tool, same event', 2)": {"('another tool, same event', 0)",
			"CPython fills the table of the tools of each line when a second tool asks for LINE, and so forgets the DISABLE of the first one"},
	}, `
import sys
mon = sys.monitoring
E = mon.events
def f():
    x = 1
    return x
n = 0
log = []
def cb(code, *args):
    global n
    if code is f.__code__:
        n += 1
    return mon.DISABLE
def show(what):
    global n
    log.append((what, n))
    n = 0
mon.use_tool_id(1, 'a')
mon.use_tool_id(2, 'b')
for event in (E.PY_START, E.LINE, E.PY_RETURN, E.INSTRUCTION):
    mon.register_callback(1, event, cb)
    mon.set_events(1, event)
    small = lambda: None
    def times():
        # INSTRUCTION events are counted by their being there: orochi has other instructions.
        global n
        f(); n = bool(n) if event == E.INSTRUCTION else n
    times(); show('first')
    times(); show('disabled')
    mon.restart_events()
    times(); show('restarted')
    times(); show('disabled')
    mon.set_events(2, E.PY_YIELD)
    times(); show('another tool')
    mon.set_events(2, E.PY_YIELD | event)
    times(); show('another tool, same event')
    mon.set_events(2, 0)
    times(); show('another tool off')
    mon.set_events(1, event)
    times(); show('set again')
    mon.set_events(1, event | E.PY_YIELD)
    times(); show('one more event')
    mon.restart_events()
    mon.set_events(2, E.PY_YIELD)
    times(); show('restart and change')
    mon.set_events(1, 0)
    times(); show('off')
    mon.set_events(1, event)
    times(); show('on')
    mon.set_events(1, 0)
    mon.set_events(2, 0)
    mon.register_callback(1, event, None)
for l in log:
    print(l)
log.clear()

# The same with local events.
mon.set_events(2, E.PY_YIELD)
mon.register_callback(1, E.LINE, cb)
mon.set_local_events(1, f.__code__, E.LINE)
f(); show('local first')
f(); show('local disabled')
mon.set_local_events(1, f.__code__, E.LINE)
f(); show('local set again')
mon.set_local_events(1, f.__code__, E.LINE | E.PY_YIELD)
f(); show('local one more')
mon.set_events(1, E.LINE)
f(); show('global too')
mon.set_local_events(1, f.__code__, 0)
f(); show('local off')
mon.set_events(1, 0)
f(); show('off')
mon.set_local_events(1, f.__code__, E.LINE)
f(); show('local on')
mon.free_tool_id(1)
f(); show('freed')
mon.use_tool_id(1, 'a')
mon.register_callback(1, E.LINE, cb)
f(); show('used again')
mon.set_local_events(1, f.__code__, E.LINE)
f(); show('used again, on')
for l in log:
    print(l)
`)
}

// register_callback of the legacy BRANCH event sets the callbacks of
// BRANCH_LEFT and BRANCH_RIGHT, and DISABLE from it disables both directions.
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
`)
}

// The argument of the c_ events of a method descriptor is the builtin method,
// and an error of the function turns tracing or profiling off with an audit
// event.
func TestLegacyProfileMethodDescriptors(t *testing.T) {
	checkSameAsCPython(t, `
import gc, sys
# The callbacks of importlib's module locks run now, not in the middle of the events.
gc.collect()
log = []
def show(x):
    r = repr(x)
    return r.split(' at 0x')[0]
def prof(frame, event, arg):
    if event[:2] == 'c_':
        log.append((event, show(arg), type(arg).__name__))
def calls():
    l = [3, 1]
    l.append(2)
    'a'.upper()
    str.upper('b')
    list.sort(l, key=len) if 0 else l.sort()
    int.from_bytes(b'a', 'big')
    bytes.fromhex('00')
    {}.get(1)
    dict.fromkeys([1])
    for f in (str.upper, list.append, len):
        try: f()
        except TypeError: pass
    try: str.upper(3)
    except TypeError: pass
    try: l.index(9)
    except ValueError: pass
    getattr(l, 'copy')()
    ' '.join(map(str, l))
    object().__repr__()
    (1).__add__(2)
sys.setprofile(prof)
calls()
sys.setprofile(None)
for x in log: print(x)

hooks = []
def hook(event, args):
    if event in ('sys.settrace', 'sys.setprofile'):
        hooks.append((event, args))
sys.addaudithook(hook)
def bad(frame, event, arg):
    raise KeyError(event)
def f():
    return 1
def g():
    for i in range(3): len('a')
for install, get in ((sys.settrace, sys.gettrace), (sys.setprofile, sys.getprofile)):
    for fn in (f, g):
        install(bad)
        try:
            fn()
        except KeyError as e:
            print(fn.__name__, repr(e), get())
        else:
            print('no error')
        install(None)
        print(hooks)
        hooks.clear()

# A hook that refuses the audit event: the trace function stays.
refuse = False
def refusing(event, args):
    if refuse and event in ('sys.settrace', 'sys.setprofile'):
        raise RuntimeError(event)
sys.addaudithook(refusing)
def quiet(frame, event, arg): pass
for install, get in ((sys.settrace, sys.gettrace), (sys.setprofile, sys.getprofile)):
    install(quiet)
    refuse = True
    try: install(None)
    except RuntimeError as e: print(e, get() is quiet)
    refuse = False
    install(None)
    print(get())
`)
}

// exceptionProbe records the exception events of a function, with the line of
// the frame, the exception and the functions in its traceback.
const exceptionProbe = `
import sys
mon = sys.monitoring
E = mon.events
log = []
def names(exc):
    r = []
    tb = exc.__traceback__
    while tb is not None:
        r.append((tb.tb_frame.f_code.co_name, tb.tb_lineno - tb.tb_frame.f_code.co_firstlineno))
        tb = tb.tb_next
    return [x for x in r if x[0] not in ('record', '<module>')]
def make(name):
    def callback(code, offset, exc):
        if code.co_filename == '<probe>':
            log.append((code.co_name, name, sys._getframe(1).f_lineno - code.co_firstlineno, repr(exc), names(exc)))
    return callback
def tracer(frame, event, arg):
    if frame.f_code.co_filename != '<probe>':
        return None
    if event == 'exception':
        log.append((frame.f_code.co_name, event, frame.f_lineno - frame.f_code.co_firstlineno, repr(arg[1]), names(arg[1]),
                    arg[2] is arg[1].__traceback__))
    return tracer
def run(fn, args):
    try:
        r = fn(*args)
        if hasattr(r, 'send'):
            r.send(None)
            while True: r.send(1)
    except Exception as e:
        log.append(('raised', repr(e)))
def record(fn, *args):
    mon.use_tool_id(3, 'probe')
    mask = 0
    for n in ('RAISE', 'RERAISE', 'PY_UNWIND', 'STOP_ITERATION', 'PY_THROW'):
        mon.register_callback(3, getattr(E, n), make(n))
        mask |= getattr(E, n)
    mon.set_events(3, mask)
    run(fn, args)
    mon.set_events(3, 0)
    mon.free_tool_id(3)
    print('==', fn.__name__, args)
    for x in log: print('  ', *x)
    log.clear()
    sys.settrace(tracer)
    run(fn, args)
    sys.settrace(None)
    for x in log: print('   trace', *x)
    log.clear()
exec(compile(src, '<probe>', 'exec'))
for f, *args in calls:
    record(globals()[f], *args)
`

// The StopIteration of yield from and await: STOP_ITERATION for a generator or
// a coroutine, with the arguments that its value gives it, and no event for
// another iterator, whose StopIteration is no exception of the frame.
func TestMonitoringSendEvents(t *testing.T) {
	checkSameAsCPython(t, `
src = '''
def gen(value):
    yield 1
    return value
class It:
    def __init__(self, value, fail=None):
        self.value, self.fail, self.n = value, fail, 0
    def __iter__(self): return self
    def __next__(self): return self.send(None)
    def send(self, x):
        self.n += 1
        if self.n > 1:
            if self.fail: raise self.fail
            raise StopIteration(self.value)
        return self.n
class Quiet:
    def __iter__(self): return iter([1])
class Aw:
    def __init__(self, it): self.it = it
    def __await__(self): return self.it
def delegate(value):
    x = yield from gen(value)
    return x
def iterator(*args):
    x = yield from It(*args)
    return x
def plain():
    yield from iter([1, 2])
    yield from (3,)
    yield from {4}
    yield from map(len, 'a')
    yield from Quiet()
async def coro(value):
    return value
async def awaits(value):
    x = await coro(value)
    y = await Aw(It(value))
    z = await Aw(gen(value))
    return x, y, z
async def agen():
    yield 1
    yield 2
async def loop():
    async for x in agen():
        await Aw(It(3))
    async with CM() as c:
        pass
    return [x async for x in agen()]
class CM:
    async def __aenter__(self): return 1
    async def __aexit__(self, *a): return None
'''
calls = []
for v in (None, 1, (), (1, 2), (3,), ValueError(4), StopIteration(5)):
    calls += [('delegate', v), ('iterator', v), ('awaits', v)]
calls += [('iterator', 1, KeyError(2)), ('iterator', 1, StopIteration), ('plain',), ('loop',)]
`+exceptionProbe)
}

// raise without an exception is a RERAISE event, and the traceback of an
// exception has the frame when the event of raising it comes.
func TestMonitoringRaiseEvents(t *testing.T) {
	checkSameAsCPython(t, `
src = '''
def inner(x):
    1 / x
def bare(x):
    try:
        inner(x)
    except ZeroDivisionError:
        raise
def bare_finally(x):
    try:
        try:
            inner(x)
        except ZeroDivisionError as e:
            raise
    finally:
        x = 1
def bare_nested(x):
    try:
        inner(x)
    except ZeroDivisionError:
        try:
            raise
        except ZeroDivisionError as e:
            raise e
def nothing():
    raise
def instance():
    raise KeyError(1)
def cause():
    try:
        raise KeyError(1) from ValueError(2)
    except KeyError as e:
        raise e from None
def wrong():
    raise 5
def through_with(x):
    with CM():
        inner(x)
    with CM():
        raise ValueError
def in_comp(x):
    return [1 / x for x in (1, x)]
def in_gen(x):
    return list(1 / x for x in (1, x))
def in_for():
    for x in Bad():
        pass
class CM:
    def __enter__(self): pass
    def __exit__(self, t, v, tb): return t is ZeroDivisionError
class Bad:
    def __iter__(self): return self
    def __next__(self): raise OSError(3)
'''
calls = [('bare', 0), ('bare', 1), ('bare_finally', 0), ('bare_nested', 0), ('nothing',), ('instance',), ('cause',),
         ('wrong',), ('through_with', 0), ('in_comp', 0), ('in_gen', 0), ('in_for',)]
`+exceptionProbe)
}

// The lines, branches and jumps of every kind of condition, loop, match and try
// statement are the ones of CPython's flow graph. The BRANCH and JUMP events print
// their own line only: a jump of CPython can land on an operation on the stack
// that orochi does not have, and the next LINE event shows where it goes.
func TestMonitoringBranchEvents(t *testing.T) {
	checkSameAsCPython(t, `
import sys
mon = sys.monitoring
E = mon.events
log = []
def start(f, events):
    first = f.__code__.co_firstlineno
    def record(name):
        def cb(code, offset, *args):
            line = sys._getframe(1).f_lineno
            log.append((name, None if line is None else line - first))
        return cb
    mon.use_tool_id(1, 'a')
    all = 0
    for name in events.split():
        event = getattr(E, name)
        all |= event
        if name == 'LINE':
            mon.register_callback(1, event, lambda code, line: log.append(('LINE', line - first)))
        else:
            mon.register_callback(1, event, record(name))
    mon.set_local_events(1, f.__code__, all)
def stop(f):
    mon.set_local_events(1, f.__code__, 0)
    mon.free_tool_id(1)
def show(f, *argss):
    for events in ('LINE BRANCH_LEFT BRANCH_RIGHT JUMP', 'JUMP', 'BRANCH_LEFT BRANCH_RIGHT'):
        for args in argss:
            start(f, events)
            try: r = f(*args)
            except Exception as e: r = repr(e)
            stop(f)
            print(f.__name__, events, args, r)
            for x in log: print('  ', *x)
            log.clear()

def chain_if(a, b, c):
    if a < b < c:
        x = 1
    elif not a < b <= c:
        x = 2
    else:
        x = 3
    while (a <
           b <
           c):
        a += 1
    return x
show(chain_if, (1, 2, 3), (3, 2, 1), (1, 2, 2))
def chain_value(a, b, c):
    x = a < b < c
    y = (a < b < c) and x
    z = [a < b < c < 9, a in (b, c) is False]
    return a < b < c
show(chain_value, (1, 2, 3), (3, 2, 1), (1, 2, 2))
def logic(a, b, c):
    if a and (b or not c) or c:
        x = a or b or c
    x = (a if b else c) or (b
        and c)
    return a and b or (not c and
        a)
show(logic, (1, 0, 0), (0, 1, 1), (0, 0, 0))
def loops(n):
    while True:
        n -= 1
        if n == 2: continue
        if n < 0: break
        for i in range(n):
            if i: break
        else:
            continue
        while n > 5: n -= 1
        else: n -= 1
    for x in (1, 2):
        pass
    return [x for x in range(3) if x if x != n]
show(loops, (3,), (8,))
def matching(x):
    match x:
        case 1 | 2:
            return 'small'
        case [a, b] if a > b:
            r = a
        case [a, (3 | 4) as b, *rest]:
            r = b
        case {'k': v, **rest}:
            r = v
        case int(real=r) | str(r):
            pass
        case _:
            r = None
    return r
show(matching, (1,), (2,), ([5, 4],), ([1, 4, 5],), ({'k': 3},), (7,), ('x',), (None,))
def trying(n):
    for i in range(n):
        try:
            if i == 0: continue
            if i == 1: raise ValueError
            if i == 2: raise KeyError
            if i == 3: return i
        except ValueError:
            pass
        except KeyError as e:
            break
        finally:
            n += 1
    try:
        raise ExceptionGroup('g', [ValueError(), KeyError()])
    except* ValueError:
        n += 1
    except* (KeyError, TypeError) as e:
        n += 2
    with open('/dev/null') as f:
        if n: return n
show(trying, (1,), (2,), (3,))
def constants(x):
    while 1:
        if 0: x = 3
        if not 0: x = 4
        if (1, 2): break
    if x is None: return 1
    if x is not None and not None: x += 1
    for i in [1, 2, 3]: x += 1
    for i in [x, x]: x += 1
    return x in {1, 2} or x in [3, x] or x if 1 else 2
show(constants, (3,))
`)
}

// The branches of async for, as events and in co_branches().
func TestMonitoringAsyncFor(t *testing.T) {
	checkSameAsCPython(t, `
import sys
mon = sys.monitoring
E = mon.events
async def gen():
    yield 1
    yield 2
class It:
    def __init__(self, n, error=None): self.n = n; self.error = error
    def __aiter__(self): return self
    async def __anext__(self):
        self.n -= 1
        if self.n < 0: raise self.error or StopAsyncIteration
        return self.n
async def loop(it):
    r = []
    async for x in it:
        if x == 7:
            r.pop()
            break
        r.append(x)
    else:
        r.append('else')
    async for x in \
        gen(): pass
    return r + [y async for y in gen() if y]
async def nested():
    async for x in gen():
        async for x in gen():
            await gen().__anext__()
def run(c):
    try: c.send(None)
    except StopIteration as e: return e.value
    except Exception as e: return repr(e)
for f in (loop, nested):
    lines = {o: line for s, e, line in f.__code__.co_lines() for o in range(s, e, 2)}
    first = f.__code__.co_firstlineno
    print(f.__name__, len(list(f.__code__.co_branches())),
          [(lines[a] - first, lines[b] - first) for a, b, c in f.__code__.co_branches()])
for f, *argss in (loop, (It(2),), (It(0),), (It(9),), (It(1, ValueError('x')),)), (nested, ()):
    for events in (E.BRANCH_LEFT, E.BRANCH_RIGHT, E.BRANCH_LEFT | E.BRANCH_RIGHT, E.LINE | E.BRANCH_LEFT | E.BRANCH_RIGHT | E.JUMP):
        for args in argss:
            log = []
            first = f.__code__.co_firstlineno
            mon.use_tool_id(1, 'a')
            for name in ('BRANCH_LEFT', 'BRANCH_RIGHT', 'JUMP', 'LINE'):
                mon.register_callback(1, getattr(E, name), lambda *a, n=name: log.append((n, sys._getframe(1).f_lineno - first)))
            seen = {}
            branches = {a: (b, c) for a, b, c in f.__code__.co_branches()}
            def left(code, src, dest):
                log.append(('BRANCH_LEFT', sys._getframe(1).f_lineno - first, src not in branches or branches[src][0] == dest))
            def right(code, src, dest):
                log.append(('BRANCH_RIGHT', sys._getframe(1).f_lineno - first, src not in branches or branches[src][1] == dest))
            mon.register_callback(1, E.BRANCH_LEFT, left)
            mon.register_callback(1, E.BRANCH_RIGHT, right)
            mon.set_local_events(1, f.__code__, events)
            if args and isinstance(args[0], It): args = (It(args[0].n, args[0].error),)
            print(f.__name__, events, run(f(*args)))
            mon.set_local_events(1, f.__code__, 0)
            mon.free_tool_id(1)
            for x in log: print('  ', *x)
# The callback of BRANCH is called for no async for, and DISABLE turns one direction off.
for name, events in ('BRANCH', E.BRANCH), ('BRANCH_LEFT', E.BRANCH_LEFT), ('BRANCH_RIGHT', E.BRANCH_RIGHT):
    n = 0
    def cb(*args):
        global n
        n += 1
        return mon.DISABLE
    mon.use_tool_id(1, 'a')
    mon.register_callback(1, getattr(E, name), cb)
    mon.set_local_events(1, nested.__code__, events)
    run(nested())
    print(name, n)
    mon.free_tool_id(1)
    mon.restart_events()
`)
}

// A line event fires when the instruction before is on another line, or has none:
// handlers, throw(), one-line statements and tools that turn LINE on in a call.
func TestLineEvents(t *testing.T) {
	checkSameAsCPython(t, `
import sys
mon = sys.monitoring
E = mon.events
class CM:
    def __init__(self, r): self.r = r
    def __enter__(self): return self
    def __exit__(self, *e): return self.r
def events(f, *args):
    first = f.__code__.co_firstlineno
    def rel(line): return None if line is None else line - first
    def run():
        try: return f(*args)
        except BaseException as e: return repr(e)
    log = []
    def trace(frame, event, arg):
        if frame.f_code is f.__code__:
            log.append((event, rel(frame.f_lineno)))
            return trace
    sys.settrace(trace)
    r = run()
    sys.settrace(None)
    print(f.__name__, r, 'settrace', *log)
    for names in ('LINE', 'LINE PY_START PY_RESUME PY_YIELD PY_RETURN PY_THROW PY_UNWIND RAISE RERAISE EXCEPTION_HANDLED'):
        log.clear()
        mon.use_tool_id(1, 'a')
        all = 0
        for name in names.split():
            def cb(code, *args, name=name):
                if code is f.__code__:
                    log.append((name, args[0] - first if name == 'LINE' else rel(sys._getframe(1).f_lineno)))
            event = getattr(E, name)
            mon.register_callback(1, event, cb)
            all |= event
        mon.set_events(1, all)
        r = run()
        mon.set_events(1, 0)
        mon.free_tool_id(1)
        print(f.__name__, r, len(names), *log)

def comprehension_raises(xs):
    try:
        return [1 / x
                for x in xs
                if x or 1]
    except ZeroDivisionError:
        pass
events(comprehension_raises, [1, 0])
def in_loop():
    r = 0
    for x in 1, 0, 2, 0:
        try: r += 1 / x
        except ZeroDivisionError: r += sum([1 / x for x in (1, 0)])
events(in_loop)
def one_line(n):
    while n: n -= 1
    for x in 1, 2: pass
    while 1: break
    with CM(0): pass
    with CM(1): 1 / 0
    with CM(1) as a, CM(0) as b: raise ValueError
    x = [y for y in range(3)]; del x
    try: raise ValueError
    except ValueError: pass
    finally: n = 1
    return n
events(one_line, 2)
def reraises(x):
    try:
        try:
            1 / x
        except ZeroDivisionError as e:
            raise
        finally:
            x = 1
    finally:
        x = 2
events(reraises, 0)
events(reraises, 1)
def with_reraise():
    with CM(0) as a, \
         CM(0) as b:
        x = 1
        raise ValueError(
            x)
events(with_reraise)
def g(log):
    with CM(0): yield 1
    try:
        yield 2
    except ValueError: yield 3
    while 1: yield 4
def drive(how):
    it = g([])
    r = [next(it)]
    try:
        if how == 1: it.throw(ValueError)
        r.append(next(it))
        r.append(it.throw(ValueError))
        r.append(next(it))
        r.append(next(it))
        if how == 2: it.throw(KeyError)
        if how == 3: it.close()
    except Exception as e: r.append(repr(e))
    it.close()
    return r
def driven(how):
    events_of(g, drive, how)
def events_of(code_of, f, *args):
    f2 = f
    class F:
        __name__ = f.__name__
        __code__ = code_of.__code__
        def __call__(self, *a): return f2(*a)
    events(F(), *args)
for how in range(4): driven(how)
def delegate(it):
    while 1: yield from it
def drive2(how):
    sub = g([])
    it = delegate(sub)
    r = [next(it), next(it)]
    try: r.append(it.throw([ValueError, KeyError, GeneratorExit][how]))
    except BaseException as e: r.append(repr(e))
    it.close(); sub.close()
    return r
for how in range(3): events_of(delegate, drive2, how)

# Events that a call in the frame turns on.
def middle(turn_on):
    x = 1; turn_on(); y = 2
    z = 3
    for i in range(2): turn_on(); z = i
    return z
code = middle.__code__
first = code.co_firstlineno
mon.use_tool_id(1, 'a')
for name in 'LINE', 'PY_RETURN', 'JUMP':
    log = []
    mon.register_callback(1, E.LINE, lambda c, line: log.append(line - first) if c is code else None)
    mon.register_callback(1, E.PY_RETURN, lambda c, o, v: log.append('return') if c is code else None)
    mon.set_local_events(1, code, 0)
    mon.set_events(1, 0)
    for on in (lambda: mon.set_events(1, E.LINE), lambda: mon.set_local_events(1, code, E.LINE),
               lambda: mon.set_events(1, getattr(E, name)), lambda: mon.set_events(1, E.LINE ^ mon.get_events(1))):
        log.clear()
        middle(on)
        mon.set_events(1, 0)
        mon.set_local_events(1, code, 0)
        print('middle', name, log)
mon.free_tool_id(1)
`)
}

// The error of the callback of a jump has the traceback of the jump, and the
// handler of the place that it goes to; a StopIteration of the callback of the
// return of a generator becomes a RuntimeError.
func TestMonitoringJumpErrors(t *testing.T) {
	checkSameAsCPython(t, `
# The error of the callback of a jump is one of the place that the jump goes to.
import sys, traceback
mon = sys.monitoring
E = mon.events
def f(n, xs):
    try:
        while n:
            n -= 1
            if n == 5: pass
            for x in xs:
                n = n
    except KeyError:
        return 'inside', n
    for x in xs: pass
    try:
        if n: pass
        return 'end'
    except KeyError:
        return 'last'
def chain(a, b, c):
    try:
        if a < b < c: x = 1
    except KeyError: return 'if'
    try:
        x = a < b < c
        return x
    except KeyError: return 'value'
async def agen():
    yield 1
async def loop():
    try:
        async for x in agen():
            pass
        else: x = 2
    except KeyError: return 'caught'
    return x
def run_loop():
    try: loop().send(None)
    except StopIteration as e: return e.value
for g, args in (f, (2, (1,))), (f, (0, (1, 2))), (f, (1, ())), (chain, (1, 2, 3)), (chain, (1, 2, 2)), (loop, ()):
    code = g.__code__
    first = code.co_firstlineno
    for name in ('JUMP', 'BRANCH_LEFT', 'BRANCH_RIGHT'):
        for k in range(6):
            n = 0
            log = []
            def cb(*a):
                global n
                n += 1
                if n == k + 1: raise KeyError(k)
            mon.use_tool_id(1, 'a')
            mon.register_callback(1, getattr(E, name), cb)
            mon.register_callback(1, E.RAISE, lambda c, o, e: log.append((c.co_name, repr(e), [x.tb_lineno - first for x in [e.__traceback__]])))
            mon.set_local_events(1, code, getattr(E, name))
            mon.set_events(1, E.RAISE)
            try: r = run_loop() if g is loop else g(*args)
            except KeyError as e: r = [(x.lineno - first, x.name) for x in traceback.extract_tb(e.__traceback__)][1:]
            mon.set_events(1, 0)
            mon.set_local_events(1, code, 0)
            mon.free_tool_id(1)
            print(g.__name__, args, name, k, n, r, [x for x in log if x[0] == g.__name__])
# A StopIteration of the callback of a return.
def gen():
    yield 1
def implicit():
    x = 1
def gen_return():
    yield 1
    return 2
async def coro(): pass
for g in gen, implicit, gen_return, coro:
    def cb(code, offset, value):
        raise StopIteration(3)
    mon.use_tool_id(1, 'a')
    mon.register_callback(1, E.PY_RETURN, cb)
    mon.set_local_events(1, g.__code__, E.PY_RETURN)
    try:
        r = g()
        if g is coro: r = r.send(None)
        elif r is not None: r = list(r)
    except Exception as e: r = repr(e), repr(e.__cause__)
    print(g.__name__, r)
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
        if frame.f_code is f.__code__:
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

// The POP_TOP that both paths of a statement like `a and f()` go to has no
// line: the statement after it on the same line gets a line event, and a trace
// function that f sets sees its opcode event without a line, so pdb.set_trace()
// in such a statement stops at the next one.
func TestStatementValueOfTwoPaths(t *testing.T) {
	checkSameAsCPython(t, `
import sys
def show(f, *args):
    log = []
    first = f.__code__.co_firstlineno
    def trace(frame, event, arg):
        if frame.f_code is f.__code__:
            log.append((event, frame.f_lineno and frame.f_lineno - first))
            if event == "opcode" and len(log) > 1 and log[-1] == log[-2]: log.pop()
        return trace
    def start():
        frame = sys._getframe(1)
        while frame.f_code is not f.__code__: frame = frame.f_back
        frame.f_trace = trace
        frame.f_trace_opcodes = True
        sys.settrace(trace)
    for first_call in int, start:
        log.clear()
        if first_call is int: sys.settrace(trace)
        try: r = f(first_call, *args)
        except Exception as e: r = repr(e)
        sys.settrace(None)
        print(f.__name__, *args, r, *log)
def a1(start, c):
    [1, 2] and start()
    a = 1
    return a
def a2(start, c):
    x = c and start()
    a = 1
    return a
def a3(start, c):
    start() if c else 0
    a = 1
def a4(start, c):
    x = (start() if c else
        0)
    a = 1
def a5(start, c):
    if c:
        start()
    a = 1
def a6(start, c):
    if c:
        start()
    else: start()
def a7(start, c):
    while c:
        c -= 1
        if c: start()
    return 3
def a8(start, c):
    (c or
     start())
    a = 1
def b1(start, c):
    c and start(); d = 1
    return d
def b2(start, c):
    c or start(); return 1
def b3(start, c):
    start() if c else 0; start()
def b4(start, c):
    while c:
        c -= 1; c and start()
def b5(start, c):
    1 < c < 3; start()
def b6(start, c):
    while c: c -= 1; c and start()
def b7(start, c):
    with memoryview(b""):
        c and start(); c or start()
    try: c and start()
    finally: c or start()
def b8(start, c):
    for i in range(c + 1): i or c and start()
    else: c and start(); c or start()
for f in a1, a2, a3, a4, a5, a6, a7, a8, b1, b2, b3, b4, b5, b6, b7, b8:
    for c in 0, 1, 2:
        show(f, c)
`)
}

// A callback at the start of a frame that turns LINE on gets the event of the
// first line, also when the whole code is on the line of its RESUME: pdb, which
// does so, ran a program of no lines again and again without a prompt.
func TestLineEventsTurnedOnInCallback(t *testing.T) {
	checkSameAsCPython(t, `
import sys
M = sys.monitoring; E = M.events
out = []
module = compile("", "module", "exec")
def one(): return 1
def two():
    x = 1
    return x
def gen():
    x = yield 1; x = yield 2
    yield 3
codes = {module: "module", one.__code__: "one", two.__code__: "two", gen.__code__: "gen"}
def on(name):
    def callback(code, offset, *args):
        if code in codes:
            out.append(name)
            M.set_local_events(3, code, E.LINE)
    return callback
def line(code, number):
    if code in codes:
        out.append(number - code.co_firstlineno)
M.use_tool_id(3, "test")
M.register_callback(3, E.LINE, line)
for event in "PY_START", "PY_RESUME", "PY_YIELD":
    M.register_callback(3, getattr(E, event), on(event))
    for code in codes:
        for _ in range(2):
            out.clear()
            M.set_events(3, getattr(E, event))
            if codes[code] == "module":
                exec(code, {})
            elif codes[code] == "gen":
                list(gen())
            else:
                globals()[codes[code]]()
            M.set_events(3, 0)
            print(event, codes[code], *out)
        M.set_local_events(3, code, 0)

# The first instruction of the code turns them on: it is on the line.
class X:
    @property
    def on(self):
        M.set_local_events(3, first.__code__, E.LINE)
def first(x): x.on; x.on
codes[first.__code__] = "first"
out.clear()
first(X())
print(*out)
M.free_tool_id(3)
`)
}

// A FOR_ITER over a generator ends with a STOP_ITERATION event, or with a RAISE
// event of a StopIteration with a value where FOR_ITER itself has events. (The
// loops run at least twice: CPython specializes FOR_ITER at its second run.)
func TestMonitoringForIterGenerator(t *testing.T) {
	checkSameAsCPython(t, `
import sys
M = sys.monitoring; E = M.events
def g(n, r, call=None, m=0):
    for i in range(n):
        if i == m and call: call()
        yield i
    return r
def one(n, r): 
    for x in g(n, r): pass
def two(n, r):
    for x in g(n, r):
        x += 1
    return x
def old(n, r):
    it = g(n, r)
    for x in it: pass
    for x in it: x = 9
def comp(n, r): return [x for x in g(n, r)]
def full(n, r): return sum(x for x in g(n, r))
def wrong(n, r):
    try:
        for x in g(n, r, lambda: 1 // 0, 1): pass
    except ZeroDivisionError: pass
fs = one, two, old, comp, full, wrong
names = {f.__name__ for f in fs} | {"<genexpr>"}
M.use_tool_id(3, "t")
out = []
def on(event):
    def f(code, offset, *args):
        if code.co_name in names: out.append((event, code.co_name, *(repr(a) for a in args if isinstance(a, BaseException))))
    M.register_callback(3, getattr(E, event), f)
for e in "STOP_ITERATION", "RAISE", "BRANCH_RIGHT": on(e)
def mon(events, f, *args):
    out.clear()
    M.set_events(3, events)
    try: f(*args)
    finally: M.set_events(3, 0)
    print(f.__name__, *args, *out)
def traced(f, *args):
    log = []
    def tr(fr, e, a):
        if fr.f_code is f.__code__: log.append((e, repr(a[1]) if e == "exception" else fr.f_lineno - f.__code__.co_firstlineno))
        return tr
    sys.settrace(tr)
    try: f(*args)
    finally: sys.settrace(None)
    print(f.__name__, *args, *log)
for events in E.STOP_ITERATION, E.RAISE, E.STOP_ITERATION | E.RAISE, E.STOP_ITERATION | E.RAISE | E.BRANCH_RIGHT:
    print(events)
    for f in fs:
        for n in 2, 3:
            for r in None, 5, (1, 2):
                mon(events, f, n, r)
for f in fs:
    for r in None, 5: traced(f, 3, r)

# The events begin while the generator runs, and a callback raises.
def late(events, r):
    out.clear()
    for x in g(3, r, lambda: M.set_events(3, events), 1): pass
    M.set_events(3, 0)
    print("late", *out)
names.add("late")
for events in E.STOP_ITERATION, E.STOP_ITERATION | E.BRANCH_RIGHT, E.RAISE:
    for r in None, 5: late(events, r)
def fail(code, offset, exc):
    if code.co_name in names: raise KeyError(repr(exc))
M.register_callback(3, E.STOP_ITERATION, fail)
for f in one, two, comp:
    try: mon(E.STOP_ITERATION, f, 2, 5)
    except KeyError as e:
        tb = e.__traceback__
        while tb.tb_frame.f_code is not f.__code__: tb = tb.tb_next
        print(f.__name__, repr(e), tb.tb_lineno - f.__code__.co_firstlineno)
M.free_tool_id(3)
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

// TestOpcodeTraceOfFunctionLeft: a function that had opcode events from a trace
// function (frame.f_trace_opcodes) and never runs again does not keep monitoring on,
// and with it the whole program slow, once no thread traces. The next trace function
// finds the opcode events of a generator that waited meanwhile.
func TestOpcodeTraceOfFunctionLeft(t *testing.T) {
	ts := newInitializedThreadState(t)
	run := func(src string) {
		t.Helper()
		if PyRun_SimpleStringFlags(ts, []byte(src), nil) != 0 {
			t.Fatal("the program failed")
		}
	}
	check := func(what string, want bool) {
		t.Helper()
		if ts.monitoringActive != want {
			t.Errorf("%s: monitoring is on: %v", what, !want)
		}
	}
	run(`
import sys
events = []
def tracer(frame, event, arg):
    frame.f_trace_opcodes = True
    events.append(event)
    return tracer
def once(): return 1
def gen():
    x = yield 1
    yield x
g = gen()
sys.settrace(tracer); once(); next(g); sys.settrace(None)
`)
	check("after the trace function", false)
	run("sys._getframe().f_trace_opcodes = True\n")
	check("with f_trace_opcodes and no trace function", false)
	run(`
def tracer(frame, event, arg):
    events.append(event)
    return tracer
events.clear()
sys.settrace(tracer); next(g); sys.settrace(None)
if 'opcode' not in events: raise Exception(events)
`)
	check("after the second trace function", false)
}

// TestOpcodeTraceEvents compares the events of trace functions with CPython's when
// functions keep or get frame.f_trace_opcodes while nothing traces.
func TestOpcodeTraceEvents(t *testing.T) {
	checkSameAsCPython(t, `
import sys
out = []
def tracer(frame, event, arg):
    if frame.f_code.co_filename != __file__: return None
    if SETS: frame.f_trace_opcodes = OPCODES
    name = frame.f_code.co_name
    if event != 'opcode': out.append((name, event, frame.f_lineno - frame.f_code.co_firstlineno))
    elif out[-1:] != [(name, 'opcode')]: out.append((name, 'opcode'))
    return tracer
def show(what):
    print(what, out)
    out.clear()
def once():
    x = 1
    return x
def gen():
    x = yield 1
    y = x
    y = yield 2
    y = yield 3
def on(): sys.settrace(tracer)
def off(): sys.settrace(None)

# A function with opcode events that runs again after the trace function has gone.
SETS = True
for OPCODES in (True, False):
    on(); once(); off(); once(); show(f'once {OPCODES}')
    on(); once(); off(); show(f'once again {OPCODES}')
# A generator that waits with opcode events while there is no trace function has them
# when the next one comes, unless its code has run meanwhile.
for between in (False, True):
    SETS = OPCODES = True
    g = gen()
    on(); next(g); off(); show('begun')
    SETS = False
    if between: next(gen())
    on(); next(g); next(g); off(); show(f'after {between}')
# f_trace_opcodes of a frame while nothing traces.
def sets():
    f = sys._getframe()
    f.f_trace = tracer
    f.f_trace_opcodes = True
    x = 1
    on()
    y = 2
    off()
    return f.f_trace_opcodes
print(sets()); show('set before')
def sets2():
    f = sys._getframe()
    f.f_trace = tracer
    x = 1
    f.f_trace_opcodes = True
    sys.settrace(tracer)
    y = 2
    sys.settrace(None)
    return f.f_trace_opcodes
print(sets2()); show('set here')
def helper():
    sys._getframe(1).f_trace_opcodes = True
    on()
def called():
    sys._getframe().f_trace = tracer
    helper()
    y = 2
    off()
called(); show('set by a callee')
`)
}
