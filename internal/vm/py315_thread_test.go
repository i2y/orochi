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

// TestPy315AsyncioEagerTaskContext checks that an eager task whose context
// is not a Context, or is already entered, leaves the loop usable: the
// failed task is neither current nor registered, and the next task runs.
func TestPy315AsyncioEagerTaskContext(t *testing.T) {
	checkSameAsCPython(t, `
import asyncio, contextvars, _asyncio
async def coro():
    pass
async def main():
    ctx = contextvars.copy_context()
    def inside():
        c = coro()
        try:
            _asyncio.Task(c, loop=loop, context=ctx, eager_start=True)
        except RuntimeError as e:
            print('RuntimeError', str(e).split(' ')[0])
        finally:
            c.close()
    ctx.run(inside)
    c = coro()
    try:
        _asyncio.Task(c, loop=loop, context='not a context', eager_start=True)
    except TypeError as e:
        print('TypeError', e)
    finally:
        c.close()
    print(_asyncio.current_task() is asyncio.current_task())
    await asyncio.sleep(0)
    async def second():
        return 5
    print(await _asyncio.Task(second(), loop=loop))
    print(len(_asyncio.all_tasks(loop)))
loop = asyncio.new_event_loop()
try:
    loop.run_until_complete(_asyncio.Task(main(), loop=loop))
finally:
    loop.close()
# the loop argument None resolves to the running loop for eager_start
async def third():
    async def inner():
        return 7
    t = _asyncio.Task(inner(), loop=None, eager_start=True)
    print(t.done(), t.result())
asyncio.run(third())
`)
}

// TestPy315AsyncioFutureIterClosed checks that a closed or thrown-into
// FutureIter ends the iteration with StopIteration, and that deleting a
// future's attributes reports the descriptor's message.
func TestPy315AsyncioFutureIterClosed(t *testing.T) {
	checkSameAsCPython(t, `
import asyncio, _asyncio
loop = asyncio.new_event_loop()
f = _asyncio.Future(loop=loop)
it = f.__await__()
print(type(it).__name__)
it.close()
for _ in range(2):
    try:
        print(next(it))
    except BaseException as e:
        print(type(e).__name__, e)
    try:
        print(it.send(None))
    except BaseException as e:
        print(type(e).__name__, e)
it = f.__await__()
try:
    it.throw(ValueError('boom'))
except BaseException as e:
    print(type(e).__name__, e)
try:
    next(it)
except BaseException as e:
    print(type(e).__name__, e)
for name in ('_asyncio_future_blocking', '_log_traceback', '_cancel_message'):
    try:
        delattr(f, name)
    except BaseException as e:
        print(type(e).__name__, e)
class F(_asyncio.Future):
    def __init__(self):
        pass
g = F()
for name in ('_asyncio_future_blocking', '_log_traceback', '_cancel_message'):
    try:
        delattr(g, name)
    except BaseException as e:
        print(type(e).__name__, e)
try:
    f.__init__(loop=loop)
except BaseException as e:
    print(type(e).__name__, e)
loop.close()
`)
}

// TestPy315LockAtFinalization checks that acquiring a locked Lock or RLock
// in a finalizer at interpreter shutdown, when no thread can release it,
// raises PythonFinalizationError instead of hanging.
func TestPy315LockAtFinalization(t *testing.T) {
	checkSameAsCPython(t, `
import threading, time
for kind in ('Lock', 'RLock'):
    lock = getattr(threading, kind)()
    started = threading.Event()
    def loop(lock=lock, kind=kind, started=started):
        if kind == 'RLock':
            lock.acquire()
        with lock:
            started.set()
            while True:
                time.sleep(1)
    thr = threading.Thread(target=loop, daemon=True)
    thr.start()
    started.wait()
    globals()['lock_' + kind] = lock
    globals()['thr_' + kind] = thr
uncontested = {k: getattr(threading, k)() for k in ('Lock', 'RLock')}
class Cycle:
    def __init__(self):
        self.self_ref = self
    def __del__(self):
        for kind in ('Lock', 'RLock'):
            uncontested[kind].acquire()
            if kind == 'RLock':
                uncontested[kind].acquire()
            try:
                globals()['lock_' + kind].acquire()
            except PythonFinalizationError as e:
                print(kind, 'PythonFinalizationError', e)
            try:
                with globals()['lock_' + kind]:
                    pass
            except PythonFinalizationError as e:
                print(kind, 'with', e)
# the cycle is collected by the GC that runs at finalization
Cycle()
`)
}

// TestPy315ThreadShutdownInterrupted checks that an exception raised while
// _thread._shutdown() joins a thread propagates out of it.
func TestPy315ThreadShutdownInterrupted(t *testing.T) {
	checkSameAsCPython(t, `
import _thread, threading, signal
ev = threading.Event()
t = threading.Thread(target=ev.wait)
t.start()
def handler(*a):
    raise ZeroDivisionError('interrupted')
signal.signal(signal.SIGALRM, handler)
signal.setitimer(signal.ITIMER_REAL, 0.1)
try:
    _thread._shutdown()
except BaseException as e:
    print(type(e).__name__, e)
ev.set()
t.join()
print(_thread._shutdown())
`)
}

// TestPy315LockAcquireArguments checks the argument errors and the results
// of lock.acquire and RLock.acquire with every combination of blocking and
// timeout, and of the __enter__ and __exit__ methods.
func TestPy315LockAcquireArguments(t *testing.T) {
	checkSameAsCPython(t, `
import _thread
def show(f, *a, **k):
    try:
        print(repr(f(*a, **k)))
    except BaseException as e:
        print(type(e).__name__, e)
for make in (_thread.allocate_lock, _thread.RLock):
    lk = make()
    for a, k in [((), {}), ((False,), {}), ((True, 0.01), {}), ((False, 1), {}),
                 ((), {'timeout': -2}), ((), {'timeout': 1e30}), ((), {'timeout': 'x'}),
                 ((), {'timeout': float('nan')}), ((1, 2, 3), {}), ((), {'x': 1}),
                 ((True,), {'blocking': True}), (([],), {}), ((), {'blocking': None}),
                 ((0, -1), {}), ((), {'timeout': 0}), ((), {'timeout': -1})]:
        show(lk.acquire, *a, **k)
        if make is _thread.allocate_lock and lk.locked():
            lk.release()
        else:
            while True:
                try:
                    lk.release()
                except RuntimeError:
                    break
    show(lk.acquire_lock if hasattr(lk, 'acquire_lock') else lk.acquire, False)
    show(lk.release)
    show(lk.__enter__)
    show(lk.__exit__, None, None, None)
    with lk:
        print(lk.locked())
    print(lk.locked())
`)
}
