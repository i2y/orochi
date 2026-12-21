// Differential tests of the thread, faulthandler, asyncio, queue and
// interpreter modules of CPython 3.15: every program runs with orochi and
// with the CPython 3.15 reference; standard output, standard error and exit
// status must match.

package vm

import "testing"

// TestPy315ThreadLocks checks the 3.15 signatures and errors of the lock
// and RLock methods: __enter__ takes no argument, __exit__ exactly three,
// the constructors take none, and _acquire_restore parses its state.
func TestPy315ThreadLocks(t *testing.T) {
	checkSameAsCPython(t, `
import _thread
def show(f, *a, **k):
    try:
        print(repr(f(*a, **k)))
    except BaseException as e:
        print(type(e).__name__, e)
for make in (_thread.allocate_lock, _thread.RLock):
    lk = make()
    for name in ('__enter__', '__exit__', 'acquire', 'release', 'locked'):
        m = getattr(lk, name, None)
        print(name, m and m.__doc__, m and m.__text_signature__)
    show(lk.__enter__, 1)
    show(lk.__enter__)
    show(lk.__exit__)
    lk.release()
    show(lk.__exit__, 1, 2)
    show(lk.__exit__, None, None, None)
    show(lk.__exit__, 1, 2, 3, 4)
show(_thread.RLock, 1)
show(_thread.RLock, a=1)
show(_thread.lock, 1)
for st in (1, (1,), (1, 2, 3), ('x', 2), (1, 'x'), (1, 2**70), (1, -1)):
    show(_thread.RLock()._acquire_restore, st)
`)
}

// TestPy315QueueSizeof checks SimpleQueue.__sizeof__, which 3.15 adds.
func TestPy315QueueSizeof(t *testing.T) {
	checkSameAsCPython(t, `
import _queue
q = _queue.SimpleQueue()
print(q.__sizeof__.__doc__, q.__sizeof__.__text_signature__)
base = q.__sizeof__()
print(base)
for i in range(40):
    q.put(i)
print(q.__sizeof__())
`)
}

// TestPy315AsyncioClearCaches checks _asyncio._clear_caches and the
// messages of the attributes of futures and tasks that cannot be deleted.
func TestPy315AsyncioClearCaches(t *testing.T) {
	checkSameAsCPython(t, `
import _asyncio, asyncio, contextvars
print(_asyncio._clear_caches())
print(_asyncio._clear_caches.__doc__)
loop = asyncio.new_event_loop()
f = _asyncio.Future(loop=loop)
def show(fn):
    try:
        print(repr(fn()))
    except BaseException as e:
        print(type(e).__name__, e)
def d1(): del f._asyncio_future_blocking
def d2(): del f._log_traceback
def d3(): del f._cancel_message
show(d1); show(d2); show(d3)
show(lambda: f.__init__(loop=loop))
async def c(): pass
co = c()
show(lambda: _asyncio.Task(co, loop=loop, context=1))
co.close()
loop.close()
`)
}

// TestPy315FaulthandlerMaxThreads checks the max_threads argument that 3.15
// adds to dump_traceback, enable, dump_traceback_later and register.
func TestPy315FaulthandlerMaxThreads(t *testing.T) {
	checkSameAsCPython(t, `
import faulthandler, sys
def show(fn, *a, **k):
    try:
        print(repr(fn(*a, **k)))
    except BaseException as e:
        print(type(e).__name__, e)
for name in ('dump_traceback', 'enable', 'dump_traceback_later', 'register'):
    f = getattr(faulthandler, name)
    print(name, f.__text_signature__)
show(faulthandler.dump_traceback, max_threads='x')
show(faulthandler.dump_traceback, sys.stdout, True, 5, 6)
show(faulthandler.enable, max_threads='x')
show(faulthandler.enable, max_threads=2**70)
show(faulthandler.dump_traceback_later, 10, max_threads='x')
show(faulthandler.register, 10, max_threads='x')
show(hasattr, faulthandler, '_read_null')
`)
}

// TestPy315InterpretersSignatures checks the text signatures, docstrings
// and argument errors of the functions of _interpreters and _interpqueues.
func TestPy315InterpretersSignatures(t *testing.T) {
	checkSameAsCPython(t, `
import _interpreters, _interpqueues
for mod in (_interpreters, _interpqueues):
    for name in sorted(dir(mod)):
        f = getattr(mod, name)
        if type(f).__name__ == 'builtin_function_or_method':
            print(mod.__name__, name, f.__text_signature__, repr(f.__doc__))
def show(fn, *a, **k):
    try:
        print(repr(fn(*a, **k)))
    except BaseException as e:
        print(type(e).__name__, e)
show(_interpreters.create, 1, 2)
show(_interpreters.destroy)
show(_interpreters.exec, 1)
show(_interpreters.exec, 1, 'x', shared=1)
show(_interpreters.run_string, 1, b'x')
show(_interpreters.call, 1, print, args=[])
show(_interpreters.is_shareable)
show(_interpreters.whence)
`)
}
