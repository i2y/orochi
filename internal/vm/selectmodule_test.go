//go:build darwin || linux

package vm

import "testing"

// selectPrelude defines the helpers of the select tests. Their output names
// the file descriptors (names, show), which differ between orochi and
// CPython: pipe makes a pipe whose ends are named, check prints what a call
// returns or the exception it raises, sel does so for select.select, pol
// for a poll object's poll, later writes a byte to a file descriptor from
// another thread after a delay, and F is an object with a fileno method.
const selectPrelude = `
import select, os, sys, time, _thread, _warnings
_warnings.filters.insert(0, ('error', None, RuntimeWarning, None, 0))
names = {}
def show(fd):
    return names.get(fd, fd) if type(fd) is int else fd
def pipe(n):
    r, w = os.pipe()
    names[r], names[w] = n + 'r', n + 'w'
    return r, w
def check(f, *args, **kw):
    try:
        r = f(*args, **kw)
    except Exception as e:
        print(type(e).__name__, e)
    else:
        print('ok', r)
def sel(*args):
    try:
        res = select.select(*args)
    except Exception as e:
        print(type(e).__name__, e)
    else:
        print(tuple([show(x) for x in l] for l in res))
def pol(p, *args):
    try:
        res = p.poll(*args)
    except Exception as e:
        print(type(e).__name__, e)
    else:
        print([(show(fd), ev) for fd, ev in res])
def later(fd, delay):
    done = _thread.allocate_lock()
    done.acquire()
    def run():
        try:
            time.sleep(delay)
            os.write(fd, b'x')
        finally:
            done.release()
    _thread.start_new_thread(run, ())
    return done
class F:
    def __init__(self, name, fd):
        self.name, self.fd = name, fd
    def fileno(self):
        return self.fd
    def __repr__(self):
        return self.name
`

// TestSelectModule compares the select module's names, constants, types and
// documentation with CPython's.
func TestSelectModule(t *testing.T) {
	checkSameAsCPython(t, selectPrelude+`
keys = [k for k in vars(select) if not k.startswith('__')]
print(keys)
print(select.error is OSError, select.__name__, repr(select.__doc__))
def describe(t):
    print('type', t.__name__, t.__qualname__, t.__module__, repr(t.__text_signature__))
    print(repr(t.__doc__))
    for a in sorted(vars(t)):
        if a == '__module__':
            continue
        d = vars(t)[a]
        print(' ', a, type(d).__name__, repr(getattr(d, '__doc__', None)), repr(getattr(d, '__text_signature__', None)))
for k in keys:
    v = getattr(select, k)
    if isinstance(v, int):
        print(k, v)
    elif v is OSError:
        print(k, 'OSError')
    elif isinstance(v, type):
        describe(v)
    else:
        print(k, type(v).__name__, v.__name__, v.__qualname__, v.__module__, repr(v.__text_signature__))
        print(repr(v.__doc__))
describe(type(select.poll()))
check(type(select.poll()))
for k in keys:
    v = getattr(select, k)
    if isinstance(v, type) and v is not OSError:
        try:
            class S(v):
                pass
        except TypeError as e:
            print(k, e)
`)
}

// TestSelectSelect checks select.select on pipes: the readiness of their
// ends, the sequences and objects it takes and returns, and the errors of
// its arguments and of the call.
func TestSelectSelect(t *testing.T) {
	checkSameAsCPython(t, selectPrelude+`
r, w = pipe('a')
sel([r], [w], [], 0)
sel([r], [w], [r, w], 0)
sel([], [], [], 0)
os.write(w, b'xy')
sel([r], [w], [], 0)
sel([r, w, r], [w, r, w], [w], 0)
sel((r,), (w,), (), 0)
sel(iter([r]), {w: 1}, set(), 0)
res = select.select([r] * 1024, [], [], 0)
print(len(res[0]), res[0] == [r] * 1024)
sel([r] * 1025, [], [], 0)
fr, fw = F('fr', r), F('fw', w)
res = select.select([fr, r], [fw], [], 0)
print([show(x) for x in res[0]], res[1], res[2], res[0][0] is fr, res[1][0] is fw)
class I:
    def __index__(self):
        return r
sel([I()], [], [], 0)

# The sequences may change while fileno() is called.
a = []
class M:
    def fileno(self):
        del a[-1]
        return w
a[:] = [M()] * 10
res = select.select([], a, [], 0)
print(len(res[1]), res[1] == a[:5])

# Elements.
sel(['x'], [], [], 0)
sel([], [1.5], [], 0)
sel([], [], [None], 0)
sel([-1], [], [], 0)
sel([2**31], [], [], 0)
sel([-2**31 - 1], [], [], 0)
sel([1024], [], [], 0)
sel([F('neg', -5)], [], [], 0)
sel([F('str', 'x')], [], [], 0)
sel([F('big', 2**40)], [], [], 0)
sel([True], [], [], 0)
class E:
    def fileno(self):
        raise ZeroDivisionError('fileno')
sel([E()], [], [], 0)
class N:
    fileno = 5
sel([N()], [], [], 0)
cr, cw = pipe('c')
os.close(cr)
os.close(cw)
sel([cr], [], [], 0)
sel([], [cw], [], 0)
sel([], [], [cr], 0)
# A closed descriptor inside the process's table is EBADF on macOS,
# where one beyond it is not. The table does not shrink, so growing it
# past 1023 first makes this deterministic (otherwise it depends on how
# many files the process has open).
grow = [os.dup(1) for _ in range(1100)]
for g in grow:
    os.close(g)
sel([1023], [], [], 0)

# Sequences.
sel(1, [], [], 0)
sel([], 1, [], 0)
sel([], [], 1, 0)
sel('ab', [], [], 0)
def gen():
    yield r
    raise TypeError('in gen')
sel(gen(), [], [], 0)
def gen2():
    yield r
    raise ValueError('in gen2')
sel([], [], gen2(), 0)

# Arguments.
check(select.select)
check(select.select, [], [])
check(select.select, [], [], [], 0, 1)
check(select.select, [], [], [], timeout=0)
os.close(r)
os.close(w)
`)
}

// TestSelectSelectTimeout checks the timeouts of select.select: none, zero,
// small ones that expire, a wait that another thread ends (the GIL is
// released), and the errors of the timeout.
func TestSelectSelectTimeout(t *testing.T) {
	checkSameAsCPython(t, selectPrelude+`
r, w = pipe('a')
for timeout in (0, 0.0, -0.0, 1e-9, 1e-6, False, 0.001):
    t0 = time.monotonic()
    sel([r], [], [], timeout)
    print(timeout, time.monotonic() - t0 < 60)
for timeout in (0.05, 1 / 16):
    t0 = time.monotonic()
    sel([r], [], [], timeout)
    dt = time.monotonic() - t0
    print(timeout, dt >= timeout - 0.01, dt < 60)
class I:
    def __index__(self):
        return 0
sel([r], [], [], I())
sel([], [w], [], None)
sel([], [w], [], True)
sel([], [w], [], 2**31)
sel([], [w], [], 2e8)

done = later(w, 0.05)
t0 = time.monotonic()
sel([r], [], [], None)
print(time.monotonic() - t0 < 60)
done.acquire()
os.read(r, 1)
done = later(w, 0.05)
t0 = time.monotonic()
sel([r], [], [], 3600)
print(time.monotonic() - t0 < 60)
done.acquire()
os.read(r, 1)

sel([], [], [], -1)
sel([], [], [], -1e-9)
sel([], [], [], -2**63)
sel([], [], [], float('nan'))
sel([], [], [], float('inf'))
sel([], [], [], float('-inf'))
sel([], [], [], 1e300)
sel([], [], [], 2**63)
sel([], [], [], 10**10)
sel([], [], [], 'x')
sel([], [], [], [])
sel([], [], [], 1j)
class FL:
    def __float__(self):
        return 0.0
sel([], [], [], FL())
class BadIndex:
    def __index__(self):
        raise ZeroDivisionError('index')
sel([], [], [], BadIndex())
os.close(r)
os.close(w)
`)
}

// TestSelectPoll checks poll objects on pipes: register, modify, unregister
// and poll, the events of each end, and the errors of their arguments.
func TestSelectPoll(t *testing.T) {
	checkSameAsCPython(t, selectPrelude+`
p = select.poll()
r, w = pipe('a')
print(p.register(r), p.register(w, select.POLLOUT))
pol(p, 0)
pol(p)
os.write(w, b'xy')
pol(p, 0)
print(p.modify(r, select.POLLOUT), p.modify(w, select.POLLIN))
pol(p, 0)
print(p.register(r, select.POLLIN | select.POLLRDNORM), p.register(w, select.POLLOUT | select.POLLWRNORM))
pol(p, 0)
print(p.register(r, select.POLLRDNORM), p.register(w, select.POLLWRNORM))
pol(p, 0)
print(p.register(r, select.POLLRDBAND | select.POLLPRI), p.register(w, select.POLLWRBAND))
pol(p, 0)
print(p.register(r, 0), p.register(w, 0))
pol(p, 0)
print(p.unregister(w), p.register(r))
pol(p, 0)
os.read(r, 2)
pol(p, 0)
for ev in ('POLLIN', 'POLLPRI', 'POLLOUT', 'POLLERR', 'POLLHUP', 'POLLNVAL',
           'POLLRDNORM', 'POLLRDBAND', 'POLLWRNORM', 'POLLWRBAND', 'POLLMSG', 'POLLRDHUP'):
    if hasattr(select, ev):
        q = select.poll()
        q.register(r, getattr(select, ev))
        q.register(w, getattr(select, ev))
        print(ev, end=' ')
        pol(q, 0)

# Hang-up, error and invalid descriptors.
r2, w2 = pipe('b')
q = select.poll()
q.register(r2)
os.close(w2)
pol(q, 0)
q.unregister(r2)
r3, w3 = pipe('c')
q.register(w3)
os.close(r3)
pol(q, 0)
q.unregister(w3)
os.close(w3)
os.close(r2)
q.register(r2)
pol(q, 0)
q.register(r2, 0)
pol(q, 0)
q.unregister(r2)

# Objects with fileno.
q = select.poll()
print(q.register(F('f', r), select.POLLIN), q.register(F('g', w)))
os.write(w, b'x')
pol(q, 0)
print(q.modify(F('f', r), select.POLLOUT))
pol(q, 0)
print(q.unregister(F('f', r)))
pol(q, 0)
os.read(r, 1)
class I:
    def __index__(self):
        return r
check(q.register, I())

# Errors.
check(q.modify, r, select.POLLIN)
try:
    q.unregister(r)
except KeyError as e:
    print('KeyError', e.args == (r,))
check(q.register, 'x')
check(q.register, -1)
check(q.register, 2**31)
check(q.register, F('neg', -3))
check(q.register, r, -1)
check(q.register, r, 65535)
check(q.unregister, r)
check(q.register, r, 65536)
check(q.register, r, 2**64)
check(q.register, r, 'x')
check(q.register, r, 1.5)
check(q.register, r, None)
check(q.modify, r, -1)
check(q.modify, r, 65536)
check(q.modify, 'x', 1)
check(q.modify, -1, 1)
check(q.unregister, 'x')
check(q.unregister, -1)
check(q.unregister, 2**31)
check(q.register)
check(q.register, r, 1, 2)
check(q.register, fd=r)
check(q.modify, r)
check(q.modify, r, 1, 2)
check(q.unregister)
check(q.unregister, r, 1)
check(q.poll, 1, 2)
check(q.poll, timeout=1)
check(select.poll, 1)
check(select.poll, a=1)
os.close(r)
os.close(w)
`)
}

// TestSelectPollTimeout checks the timeouts of poll objects: none, zero,
// small ones that expire, a wait that another thread ends (the GIL is
// released), a poll during another, and the errors of the timeout.
func TestSelectPollTimeout(t *testing.T) {
	checkSameAsCPython(t, selectPrelude+`
r, w = pipe('a')
p = select.poll()
p.register(r, select.POLLIN)
for timeout in (0, 0.0, -0.0, 0.5, 1e-9, False, 1):
    t0 = time.monotonic()
    pol(p, timeout)
    print(timeout, time.monotonic() - t0 < 60)
for timeout in (50, 62.5):
    t0 = time.monotonic()
    pol(p, timeout)
    dt = time.monotonic() - t0
    print(timeout, dt >= timeout / 1000 - 0.01, dt < 60)
q = select.poll()
q.register(w, select.POLLOUT)
for timeout in (None, -1, -1.5, -2**31, 2**31 - 1, -1e-9, True):
    pol(q, timeout)
for timeout in (2**31, -2**31 - 1, 2**63, 2.2e9, float('nan'), float('inf'), float('-inf'), 1e300, 'x', [], 1j):
    pol(q, timeout)
class I:
    def __index__(self):
        return 0
pol(q, I())
class FL:
    def __float__(self):
        return 0.0
pol(q, FL())

done = later(w, 0.05)
t0 = time.monotonic()
pol(p)
print(time.monotonic() - t0 < 60)
done.acquire()
os.read(r, 1)
done = later(w, 0.05)
t0 = time.monotonic()
pol(p, 3600000)
print(time.monotonic() - t0 < 60)
done.acquire()
os.read(r, 1)

# A poll while another thread polls the same object.
results = []
finished = _thread.allocate_lock()
finished.acquire()
def worker():
    try:
        while not results:
            try:
                results.append(p.poll())
            except RuntimeError:
                pass # the other thread polled
    finally:
        finished.release()
_thread.start_new_thread(worker, ())
while True:
    # Until the worker polls. It gets its turn in the sleep.
    try:
        p.poll(0)
    except RuntimeError as e:
        print(type(e).__name__, e)
        break
    time.sleep(0.001)
os.write(w, b'x')
finished.acquire()
print([(show(fd), ev) for fd, ev in results[0]])
pol(p, 0)
os.read(r, 1)
os.close(r)
os.close(w)
`)
}

// A timeout of kqueue.control that the kernel refuses is an OSError, and makes no changes; one that it takes ends with an event.
func TestSelectKqueueLongTimeout(t *testing.T) {
	checkSameAsCPython(t, `import os, select, threading
if hasattr(select, 'kqueue'):
    for timeout in (99999999, 100000000, 1e8 + 1, 1000000000, 9000000000, 9e9 + 0.5, 9223372036, 9223372037, 1e10, 2**62, 2**63):
        for change in (False, True):
            r, w = os.pipe()
            kq = select.kqueue()
            changes = [select.kevent(r)]
            if not change:
                kq.control(changes, 0)
                changes = None
            timer = threading.Timer(0.05, os.write, (w, b'x'))
            timer.start()
            try: print(timeout, change, len(kq.control(changes, 1, timeout)))
            except Exception as e: print(timeout, change, type(e).__name__, e)
            timer.join()
            print(len(kq.control(None, 5, 0)))
            kq.close()
            os.close(r)
            os.close(w)
`)
}

// select.poll waits for whole milliseconds with poll and for the timeout itself with ppoll.
func TestSelectPollResolution(t *testing.T) {
	checkSameAsCPython(t, `import os, select, sys, time
p = select.poll()
def wait(timeout):
    start = time.perf_counter()
    p.poll(timeout)
    return time.perf_counter() - start
if sys.platform == 'linux':
    # Until three waits in a row are shorter than the millisecond of poll. A busy machine can
    # need more of them, and a signal can end one that is longer.
    while not all([wait(0.01) < 0.0005 for _ in range(3)]): pass
    print('shorter')
else:
    print(min(wait(0.01) for _ in range(50)) >= 0.0005)
print(min(wait(1.5) for _ in range(5)) >= 0.0015)
r, w = os.pipe()
p.register(r)
os.write(w, b'x')
for timeout in (0, 0.0001, 1, 2**31 - 1, 2**31, 2**40, -0.0001, -1, -2**31, -2**31 - 1, -2**40, 2**63 // 10**6, 2**63, None):
    try: print(timeout, p.poll(timeout) == [(r, select.POLLIN)])
    except Exception as e: print(timeout, type(e).__name__, e)
os.close(r)
os.close(w)
`)
}
