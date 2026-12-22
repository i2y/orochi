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
