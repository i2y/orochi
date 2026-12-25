package vm

import "testing"

// TestResultStoredAfterPendingWork checks what a signal handler that runs at the
// end of a CALL, and a callback of the branch into the body of a loop, see: the
// variable has its old value, and the result, which only the evaluation stack
// has in C, holds its export of a buffer.
func TestResultStoredAfterPendingWork(t *testing.T) {
	checkSameAsCPython(t, `
import _thread, functools, operator, signal, sys

# C functions that ask for the signal handler and then give value, and a view of
# b that nothing else refers to: the handler runs at the end of their CALL.
def interrupted(value):
    return functools.partial(next, map(operator.itemgetter(1), zip(map(_thread.interrupt_main, [signal.SIGINT]), [value])))
def views(b):
    return map(memoryview, map(operator.itemgetter(1), zip(map(_thread.interrupt_main, [signal.SIGINT]), [b])))

def with_handler(handler, f, *args):
    old = signal.signal(signal.SIGINT, handler)
    try: return f(*args)
    finally: signal.signal(signal.SIGINT, old or signal.SIG_DFL)  # None: the handler of an earlier test

def resizer(b, log):
    def resize(*_):
        try: b.append(1); log.append('resized')
        except BufferError as e: log.append(str(e))
    return resize

def call(f):
    r = f()
    return bytes(r)
def call_ex(f, args=()):
    r = f(*args)
    return bytes(r)
def call_method(it):
    r = it.__next__()
    return bytes(r)
def call_dropped(calls):
    for f in calls:
        r = f(); r = None

for i in range(20):  # the calls are specialized
    b = bytearray(b'abc'); log = []
    print(with_handler(resizer(b, log), call, functools.partial(next, views(b))), log)
    b = bytearray(b'abc'); log = []
    print(with_handler(resizer(b, log), call_ex, functools.partial(next, views(b))), log)
    b = bytearray(b'abc'); log = []
    print(with_handler(resizer(b, log), call_method, views(b)), log)
    # The view of the call before is gone, and its export with it.
    b = bytearray(b'abc'); log = []
    with_handler(resizer(b, log), call_dropped, [functools.partial(memoryview, b), interrupted(5)])
    print(log)

def loop(it):
    for x in it:
        y = bytes(x); x = None
    return y

mon = sys.monitoring
b = bytearray(b'abc'); log = []
resize = resizer(b, log)
mon.use_tool_id(3, 'test')
mon.register_callback(3, mon.events.BRANCH_LEFT, lambda code, src, dest: resize() if code is loop.__code__ else None)
mon.set_events(3, mon.events.BRANCH_LEFT)
r = loop(map(memoryview, [b]))
mon.set_events(3, 0)
mon.free_tool_id(3)
print(r, log)
`)
}
