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
class T(tuple):
    pass
class Idx:
    def __index__(self):
        return 3
for st in (1, (1,), (1, 2, 3), ('x', 2), (1, 'x'), (1, 2**70), (1, -1), [1, 2], [1], [1, 2, 3],
           'ab', b'ab', bytearray(b'ab'), None, T((1, 2)), (Idx(), Idx()), {1: 2, 3: 4}, range(2), (2**70, 1)):
    show(_thread.RLock()._acquire_restore, st)
`)
}

// TestPy315LockArgumentOrder checks the messages of acquire and of its
// synonym acquire_lock, whose arguments are all checked before the truth of
// blocking is taken, and the arguments that a subclass of RLock may take.
func TestPy315LockArgumentOrder(t *testing.T) {
	checkSameAsCPython(t, `
import _thread
def show(f, *a, **k):
    try:
        print(repr(f(*a, **k)))
    except BaseException as e:
        print(type(e).__name__, e)
class BadBool:
    def __bool__(self):
        raise ZeroDivisionError('bool')
class BadIndex:
    def __index__(self):
        raise ZeroDivisionError('index')
lk = _thread.lock()
rl = _thread.RLock()
for f in (lk.acquire, lk.acquire_lock, rl.acquire):
    print(f.__name__)
    show(f, 1, 2, 3)
    show(f, 1, 2, timeout=3)
    show(f, blocking=1, timeout=2, other=3)
    show(f, BadBool())
    show(f, BadBool(), blocking=1)
    show(f, BadBool(), other=1)
    show(f, BadBool(), 'x')
    show(f, 1, 'x')
    show(f, 1, None)
    show(f, timeout=BadIndex())
    show(f, timeout=-1.5)
    show(f, timeout=1e300)
    show(f, timeout=float('nan'))
    show(f, 0, 1)
    show(f, blocking=False, timeout=1)
    show(f, False, -1)
    show(f, '', timeout=-1)
    show(f, 0, 0)
    if f is not rl.acquire:
        show(f, True, 0.001)
        show(f, timeout=0)
        lk.release()
    show(f, timeout=1)
    if f is not rl.acquire:
        lk.release()
class Init(_thread.RLock):
    def __init__(self, *args, **kwargs):
        print('init', args, kwargs)
class New(_thread.RLock):
    pass
for cls in (Init, New):
    for args, kwargs in (((), {}), ((1, 2), {}), ((), {'a': 1}), ((1,), {'a': 1})):
        try:
            print(type(cls(*args, **kwargs)).__name__)
        except TypeError as e:
            print(e)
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

// TestPy315LockTypeDocs checks the docstrings and text signatures of every
// attribute of the lock and RLock types.
func TestPy315LockTypeDocs(t *testing.T) {
	checkSameAsCPython(t, `
import _thread
for tp in (type(_thread.allocate_lock()), _thread.RLock, _thread.LockType):
    print(tp.__module__, tp.__qualname__, tp.__doc__)
    for name in sorted(vars(tp)):
        if name == '__module__':
            continue
        v = vars(tp)[name]
        print(name, type(v).__name__, getattr(v, '__doc__', None), getattr(v, '__text_signature__', None))
print(_thread.allocate_lock.__doc__)
print(_thread.RLock.__new__.__doc__, _thread.RLock.__new__.__text_signature__)
`)
}

// TestPy315LockContention runs threads that contend for a lock and an RLock
// through with, acquire with a timeout and a Condition (which uses the
// RLock's _release_save and _acquire_restore), and checks the counts.
func TestPy315LockContention(t *testing.T) {
	checkSameAsCPython(t, `
import threading, _thread
lock = _thread.allocate_lock()
rlock = _thread.RLock()
cond = threading.Condition(rlock)
n = [0, 0, 0]
ready = [0]
def worker():
    for i in range(300):
        with lock:
            n[0] += 1
        with rlock:
            with rlock:
                n[1] += 1
        if lock.acquire(timeout=60):
            n[2] += 1
            lock.release()
def waiter():
    with cond:
        while not ready[0]:
            cond.wait(0.01)
ts = [threading.Thread(target=worker) for _ in range(4)]
ws = [threading.Thread(target=waiter) for _ in range(2)]
for t in ts + ws:
    t.start()
for t in ts:
    t.join()
with cond:
    ready[0] = 1
    cond.notify_all()
for t in ws:
    t.join()
print(n, lock.locked(), rlock._is_owned(), rlock._recursion_count())
`)
}

// TestPy315InterpretersArguments calls every function of _interpreters and
// _interpqueues with a matrix of wrong argument lists and keywords, and
// compares the exceptions: the clinic wrappers of 3.15 name the missing,
// extra, misplaced and mistyped arguments.
func TestPy315InterpretersArguments(t *testing.T) {
	checkSameAsCPython(t, `
import _interpreters, _interpqueues
class Idx:
    def __index__(self):
        return 77
argsets = [(), (1,), ('x',), (None,), (1, 2), (1, 2, 3), ('a', 'b'), (1, 'x'), ([],), ({},),
           (1, {}), (1, ()), (1, 'x', {}), (1, 'x', []), (1, print, (), {}), (1, print, [], {}),
           (1, print, (), []), (2**70,), (-1,), (Idx(),), (1.5,), (b'x',), (1, 2, 3, 4, 5, 6, 7)]
kwsets = [{}, {'id': 1}, {'restrict': True}, {'restrict': 'x'}, {'x': 1}, {'shared': {}},
          {'shared': 1}, {'reqrefs': True}, {'require_ready': True}, {'args': ()}, {'kwargs': {}},
          {'preserve_exc': True}, {'implieslink': True}, {'exc': None}, {'config': 'legacy'},
          {'unboxed': True}, {'maxsize': 1}, {'qid': 1}, {'obj': 1}]
skip = {'_register_heap_types', 'new_config', 'create', 'destroy', 'run_string', 'run_func',
        'exec', 'call', 'set___main___attrs', 'incref', 'decref', 'release', 'bind', 'put',
        'get', 'destroy', 'list_all', 'list_interpreters', 'new_config', 'capture_exception'}
n = 0
for mod in (_interpreters, _interpqueues):
    for name in sorted(dir(mod)):
        f = getattr(mod, name)
        if type(f).__name__ != 'builtin_function_or_method' or name.startswith('__'):
            continue
        if name in ('create', 'destroy', 'list_all', 'new_config', 'capture_exception', 'incref',
                    'decref', 'bind', 'release', 'put', 'get', 'set___main___attrs', 'exec',
                    'run_string', 'run_func', 'call', '_register_heap_types'):
            # these can act on the interpreter: only calls that fail the argument parsing
            argsets_here = [a for a in argsets if len(a) != 1 or a[0] in ('x', None, [], {}, b'x', 1.5)]
        else:
            argsets_here = argsets
        for a in argsets_here:
            for k in kwsets:
                if name == '_register_heap_types' and not k and not a:
                    continue
                try:
                    r = f(*a, **k)
                    out = 'ok ' + type(r).__name__
                except BaseException as e:
                    out = type(e).__name__ + ': ' + str(e)
                print(mod.__name__, name, len(a), sorted(k), out)
                n += 1
print(n)
`)
}

// TestPy315FaulthandlerArguments calls the functions of faulthandler with a
// matrix of argument lists and keywords, and dumps with max_threads values
// around the thread count, and compares errors and output.
func TestPy315FaulthandlerArguments(t *testing.T) {
	checkSameAsCPython(t, `
import faulthandler, sys, threading, signal, os, tempfile
class Idx:
    def __index__(self):
        return 2
f = tempfile.TemporaryFile('w+')
sys.stderr = tempfile.TemporaryFile('w+')
argsets = [(), (f,), (f, True), (f, False, True), (f, 1, 2, 3), (987,), ('x',), (None,), (f, 'x'),
           (f, True, True, 5), ([],), (987, f), (signal.SIGUSR1,), (f, 1, 2, 3, 4, 5)]
kwsets = [{}, {'file': f}, {'all_threads': False}, {'max_threads': 1}, {'max_threads': 0},
          {'max_threads': -1}, {'max_threads': Idx()}, {'max_threads': 2**70}, {'max_threads': 1.5},
          {'c_stack': False}, {'repeat': True}, {'exit': False}, {'chain': True}, {'x': 1},
          {'file': f, 'max_threads': None}, {'timeout': 1e6}, {'signum': 5}]
names = ['dump_traceback', 'dump_c_stack', 'enable', 'disable', 'is_enabled',
         'dump_traceback_later', 'cancel_dump_traceback_later', 'register', 'unregister']
for name in names:
    fn = getattr(faulthandler, name)
    for a in argsets:
        for k in kwsets:
            if name in ('dump_c_stack',):
                continue
            if a and a[0] == signal.SIGUSR1 and name not in ('register', 'unregister'):
                # A file for these: 10 on Linux, which may be a descriptor of
                # this process, such as an eventfd, where the dump waits.
                continue
            try:
                r = fn(*a, **k)
                out = 'ok ' + type(r).__name__
            except BaseException as e:
                out = type(e).__name__ + ': ' + str(e)
            print(name, len(a), sorted(k), out, file=sys.__stdout__)
            faulthandler.cancel_dump_traceback_later()
            faulthandler.disable()
            for s in (signal.SIGUSR1, signal.SIGUSR2, signal.SIGALRM):
                faulthandler.unregister(s)
f.close()
`)
}

// TestPy315FaulthandlerMaxThreadsDump checks the output of dump_traceback
// with max_threads below, at and above the number of threads.
func TestPy315FaulthandlerMaxThreadsDump(t *testing.T) {
	checkSameAsCPython(t, `
import faulthandler, sys, threading, re
ev = threading.Event()
def run():
    ev.wait()
ts = [threading.Thread(target=run, name='w%d' % i) for i in range(4)]
for t in ts:
    t.start()
def dump(**k):
    import tempfile
    with tempfile.TemporaryFile('w+') as f:
        faulthandler.dump_traceback(f, **k)
        f.seek(0)
        text = f.read()
    lines = [re.sub(r'(0x[0-9a-f]+|line \d+|File ".*", )', '', l) for l in text.splitlines()
             if l.startswith(('Thread', 'Current thread', '...'))]
    print(k, len(lines), [l.split(' ')[0] for l in lines], [l for l in lines if l.startswith('...')])
for mt in (0, 1, 2, 4, 5, 6, 100, -1, -5):
    dump(max_threads=mt)
dump(all_threads=False, max_threads=1)
dump(all_threads=False)
ev.set()
for t in ts:
    t.join()
`)
}
