//go:build darwin || linux

package vm

import "testing"

// The tests of the interruption of the blocking calls of the main thread
// by signals (signalmodule_eintr.go), as EINTR interrupts them in C. Each
// program runs in a child of the test binary and in CPython (see
// checkSignalProgram): a handler that raises ends the call with its
// exception; one that returns runs while the call waits, and the call goes
// on until it is done (PEP 475). eintrPrelude follows signalPrelude.
const eintrPrelude = `import threading
class Alarm(Exception):
    pass
def boom(n, f):
    raise Alarm('alarm')
def raising(label, f, *args):
    # The alarm's handler raises while f(*args) waits.
    signal.signal(signal.SIGALRM, boom)
    signal.setitimer(signal.ITIMER_REAL, 0.2)
    t0 = time.monotonic()
    try:
        r = f(*args)
    except Alarm as e:
        print(label, 'raised', e, time.monotonic() - t0 < 4, flush=True)
    else:
        print(label, 'returned', r, flush=True)
    finally:
        signal.setitimer(signal.ITIMER_REAL, 0)
        signal.signal(signal.SIGALRM, signal.SIG_DFL)
got = []
def counting(label, f, *args):
    # The alarm's handler returns, each 0.05 s, while f(*args) waits: it
    # runs during the wait, and the call goes on.
    del got[:]
    signal.signal(signal.SIGALRM, lambda n, f: got.append(n))
    signal.setitimer(signal.ITIMER_REAL, 0.05, 0.05)
    try:
        r = f(*args)
    finally:
        signal.setitimer(signal.ITIMER_REAL, 0)
        signal.signal(signal.SIGALRM, signal.SIG_DFL)
    print(label, 'returned', r, flush=True)
seen = []
def soon(f, *args):
    # Calls f(*args) in a thread after 0.5 s, noting how many times the
    # alarm's handler has run in the main thread by then.
    def run():
        time.sleep(0.5)
        seen.append(len(got) > 0)
        f(*args)
    t = threading.Thread(target=run)
    t.start()
    return t
`

// TestSignalInterruptsLocks checks the waits of the parking lot (lock.go):
// the locks, the joins of threads, the events and conditions of threading,
// queue.Queue and _queue.SimpleQueue.
func TestSignalInterruptsLocks(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", eintrPrelude+`
import queue, _queue
lock = _thread.allocate_lock()
lock.acquire()
raising('lock', lock.acquire)
raising('lock timeout', lock.acquire, True, 10)
t = soon(lock.release)
counting('lock', lock.acquire)
t.join()
lock.release()
lock.acquire()
t = soon(lock.release)
counting('lock timeout', lock.acquire, True, 10)
t.join()
print(seen)

del seen[:]
rlock = threading.RLock()
held = threading.Event()
done = threading.Event()
def hold():
    with rlock:
        held.set()
        done.wait()
h = threading.Thread(target=hold)
h.start()
held.wait()
raising('rlock', rlock.acquire)
t = soon(done.set)
counting('rlock', rlock.acquire)
t.join()
rlock.release()
h.join()
print(seen)

del seen[:]
done = threading.Event()
h = threading.Thread(target=done.wait)
h.start()
raising('join', h.join)
raising('join timeout', h.join, 10)
t = soon(done.set)
counting('join', h.join)
t.join()
print(h.is_alive(), seen)

del seen[:]
ev = threading.Event()
raising('event', ev.wait)
raising('event timeout', ev.wait, 10)
t = soon(ev.set)
counting('event', ev.wait)
t.join()
cond = threading.Condition()
with cond:
    raising('condition', cond.wait)
print(seen)

del seen[:]
q = queue.Queue()
raising('queue', q.get)
raising('queue timeout', q.get, True, 10)
t = soon(q.put, 'item')
counting('queue', q.get)
t.join()
sq = _queue.SimpleQueue()
raising('simplequeue', sq.get)
raising('simplequeue timeout', sq.get, True, 10)
t = soon(sq.put, 'simple')
counting('simplequeue', sq.get)
t.join()
print(seen)
`)
}
