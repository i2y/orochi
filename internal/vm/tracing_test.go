package vm

import "testing"

// The differential tracing tests print only the line and kind of every
// event. Callback offsets legitimately differ: orochi's bytecode is register
// based and its instructions are not CPython's, so f_lasti and the offset
// arguments of INSTRUCTION, JUMP and BRANCH events are orochi's own (they
// agree with orochi's co_positions, co_lines and dis). Everything observable
// through line numbers and event kinds must match CPython exactly.

const traceProbe = `
import sys

events = []
def tracer(frame, event, arg):
    if frame.f_code.co_filename == '<test>':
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
    if code.co_filename == '<test>':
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
    if code.co_filename == '<test>':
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
    if frame.f_code.co_filename == '<test>':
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
