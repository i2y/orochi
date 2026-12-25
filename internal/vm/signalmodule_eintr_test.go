//go:build darwin || linux

package vm

import (
	"fmt"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// The tests of the interruption of the blocking calls of the main thread
// by signals (signalmodule_eintr.go), as EINTR interrupts them in C. Each
// program runs in a child of the test binary and in CPython (see
// checkSignalProgram): a handler that raises ends the call with its
// exception; one that returns runs while the call waits, and the call goes
// on until it is done (PEP 475). The interrupt argument of raising and
// counting, when it is not None, is that of signal.siginterrupt for the
// alarm: False gives its action SA_RESTART, so that the calls that C
// restarts then are not interrupted. eintrPrelude follows signalPrelude.
const eintrPrelude = `import threading
class Alarm(Exception):
    pass
armed = [0.0]
def boom(n, f):
    # The handler of raising's alarm, which comes 0.2 s after raising
    # began. An alarm of the timer of a counting before it can come after
    # that timer stopped, as raising begins: the handler returns for it.
    if time.monotonic() - armed[0] >= 0.1:
        raise Alarm('alarm')
def raising(label, f, *args, interrupt=None):
    # The alarm's handler raises while f(*args) waits.
    armed[0] = time.monotonic()
    signal.signal(signal.SIGALRM, boom)
    if interrupt is not None:
        signal.siginterrupt(signal.SIGALRM, interrupt)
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
def counting(label, f, *args, interrupt=None):
    # The alarm's handler returns, each 0.05 s, while f(*args) waits: it
    # runs during the wait, and the call goes on.
    del got[:]
    signal.signal(signal.SIGALRM, lambda n, f: got.append(n))
    if interrupt is not None:
        signal.siginterrupt(signal.SIGALRM, interrupt)
    signal.setitimer(signal.ITIMER_REAL, 0.05, 0.05)
    try:
        r = f(*args)
    finally:
        signal.setitimer(signal.ITIMER_REAL, 0)
        # A handler that returns, for an alarm that came before the timer
        # stopped (SIG_DFL would report it as a race).
        signal.signal(signal.SIGALRM, lambda n, f: None)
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

// TestSignalInterruptsSemLock checks the semaphores of multiprocessing, with
// and without a timeout. A wait whose timeout ends returns False though
// handlers ran.
func TestSignalInterruptsSemLock(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", eintrPrelude+`
import _multiprocessing
s = _multiprocessing.SemLock(1, 0, 1, '/orochi-eintr-%d' % posix.getpid(), True)
raising('semaphore', s.acquire)
raising('semaphore timeout', s.acquire, True, 10)
t = soon(s.release)
counting('semaphore', s.acquire)
t.join()
t = soon(s.release)
counting('semaphore timeout', s.acquire, True, 10)
t.join()
counting('semaphore timeout over', s.acquire, True, 0.3)
print(seen, len(got) > 0)
`)
}

// TestSignalInterruptsSelect checks the waits of the select module:
// select.select, the poll objects, kqueue.control and epoll.poll, and so
// the selectors and asyncio's loop. A wait whose timeout ends while the
// handler runs returns nothing.
func TestSignalInterruptsSelect(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", eintrPrelude+`
import os, select, selectors, asyncio
r, w = os.pipe()
def drain():
    os.read(r, 100)

raising('select', select.select, [r], [], [])
raising('select timeout', select.select, [r], [], [], 10)
raising('select write', select.select, [], [], [r], 10)
t = soon(os.write, w, b'x')
counting('select', lambda: select.select([r], [], []) == ([r], [], []))
t.join()
drain()
counting('select timeout', select.select, [r], [], [], 0.5)
print(seen)

del seen[:]
p = select.poll()
p.register(r, select.POLLIN)
raising('poll', p.poll)
raising('poll timeout', p.poll, 10000)
t = soon(os.write, w, b'x')
counting('poll', lambda: [(fd == r, ev) for fd, ev in p.poll()])
t.join()
drain()
counting('poll timeout', p.poll, 500)
raising('poll none', select.poll().poll)
print(seen)

del seen[:]
if hasattr(select, 'kqueue'):
    kq = select.kqueue()
    kq.control([select.kevent(r, select.KQ_FILTER_READ, select.KQ_EV_ADD)], 0)
    wait = lambda *a: [(ev.ident == r, ev.filter) for ev in kq.control(None, 1, *a)]
    ready = [(True, select.KQ_FILTER_READ)]
elif hasattr(select, 'epoll'):
    ep = select.epoll()
    ep.register(r, select.EPOLLIN)
    wait = lambda *a: [(fd == r, ev) for fd, ev in ep.poll(*a)]
    ready = [(True, select.EPOLLIN)]
raising('kqueue or epoll', wait)
raising('kqueue or epoll timeout', wait, 10)
t = soon(os.write, w, b'x')
counting('kqueue or epoll', lambda: wait() == ready)
t.join()
drain()
counting('kqueue or epoll timeout', wait, 0.5)
print(seen)

del seen[:]
sel = selectors.DefaultSelector()
sel.register(r, selectors.EVENT_READ)
raising('selector', sel.select)
t = soon(os.write, w, b'x')
counting('selector', lambda: [(key.fd == r, ev) for key, ev in sel.select()])
t.join()
drain()
print(seen)

async def idle():
    await asyncio.sleep(10)
# The loop is made before the alarm is set, so that the alarm comes during
# its wait and not while it is made, which can take longer than 0.2 s on a
# loaded machine.
with asyncio.Runner() as runner:
    runner.get_loop()
    raising('asyncio', runner.run, idle())
`)
}

// signalCallPrelude has a thread that sends a signal when the main thread is in a
// certain call. No program can see when a thread waits in the kernel, and a signal
// that comes just before the system call does not interrupt it. So send sends its
// signal again until the call is over, and a handler made by within does nothing when
// it runs outside of the call: it does not matter then when a signal comes.
const signalCallPrelude = `
main = _thread.get_ident()
class call:
    # The call of the main thread that the others wait for: the frame that
    # makes it and its line there.
    number, frame, line = 0, None, None
def begin():
    # The next line of the caller, the main thread, is the call.
    frame = sys._getframe(1)
    call.number, call.frame, call.line = call.number + 1, frame, frame.f_lineno + 1
def inside(frame, last):
    # Whether the main thread, which is in frame, waits in the call. last is
    # a list that the caller keeps for the next look.
    if call.frame is None or call.frame.f_lineno != call.line:
        return False
    if frame is call.frame:
        return True
    before = last[:]
    last[:] = frame, frame.f_lasti
    return before == last
def when_inside(f, *args):
    # Calls f(*args) in a thread once the main thread is in the next call.
    number = call.number + 1
    def run():
        last = []
        while not (call.number == number and inside(sys._current_frames()[main], last)):
            time.sleep(0.001)
        f(*args)
    _thread.start_new_thread(run, ())
def send(f, *args):
    # Calls f(*args) in a thread once the main thread is in the next call,
    # and again until that call is over.
    def run():
        number = call.number
        while call.number == number and call.frame.f_lineno == call.line:
            f(*args)
            time.sleep(0.01)
    when_inside(run)
def within(f):
    # A handler that calls f when it runs in the call.
    last = []
    return lambda signum, frame: inside(frame, last) and f(signum, frame)
`

// TestSignalWithoutInterruptFd: a signal interrupts the waits of a run that has no
// interrupt fd which they can watch: the program had so many descriptors at the
// first wait that select cannot watch the number, or it has all that there are.
func TestSignalWithoutInterruptFd(t *testing.T) {
	signalChildCheck()
	const prologue = signalCallPrelude + `
import resource, select
hard = resource.getrlimit(resource.RLIMIT_NOFILE)[1]
null = posix.open('/dev/null', posix.O_RDONLY)
r, w = posix.pipe()
p = select.poll()
p.register(r, select.POLLIN)
def raising(n, frame):
    raise KeyError(n)
signal.signal(signal.SIGUSR1, within(raising))
def interrupt():
    send(posix.kill, posix.getpid(), signal.SIGUSR1)
def waits():
    for args in ([r], [], []), ([r], [], [], 1000):
        interrupt()
        try:
            begin()
            select.select(*args)
        except KeyError as e:
            print('select', args[3:], e)
    for args in (), (1000000,):
        interrupt()
        try:
            begin()
            p.poll(*args)
        except KeyError as e:
            print('poll', args, e)
    interrupt()
    try:
        begin()
        posix.read(r, 1)
    except KeyError as e:
        print('read', e)
    ready = lambda *args: [len(fds) for fds in select.select(*args)]
    print(ready([r], [w], [r], 0.01), ready([r], [], [], 0.01), p.poll(10))
    posix.write(w, b'x')
    print(ready([r], [], []), len(p.poll()), posix.read(r, 1))
`
	for _, src := range []string{`
resource.setrlimit(resource.RLIMIT_NOFILE, (1200, hard))
many = [posix.dup(null) for i in range(1100)]
p.poll(1)
for fd in many:
    posix.close(fd)
waits()
`, `
resource.setrlimit(resource.RLIMIT_NOFILE, (64, hard))
many = []
while True:
    try:
        many.append(posix.dup(null))
    except OSError:
        break
waits()
`} {
		checkSignalProgram(t, "program", prologue+src)
	}
}

// TestCancelWithoutInterruptFd: the same for the end of the context of a Run.
func TestCancelWithoutInterruptFd(t *testing.T) {
	ts, cancel := newCancelTest(t)
	var p [2]int
	if err := unix.Pipe(p[:]); err != nil {
		t.Fatal(err)
	}
	defer unix.Close(p[0])
	defer unix.Close(p[1])
	e := eintr_start(ts)
	fds := []unix.PollFd{{Fd: int32(p[0]), Events: unix.POLLIN}}
	wait := func(timeout PyTime_t) (n int) {
		t.Helper()
		returns(t, func() {
			n = e.wait_without_fd(ts, timeout, func(left PyTime_t) int { return poll(ts, fds, wait_milliseconds(left)) })
		})
		return n
	}
	if n := wait(1000000); n != 0 {
		t.Errorf("a wait whose time is up returns %d", n)
	}
	hub, _ := e.pipe()
	go func() {
		for waits := false; !waits; time.Sleep(20 * time.Microsecond) {
			hub.mu.Lock()
			waits = hub.call.active
			hub.mu.Unlock()
		}
		cancel()
	}()
	if n := wait(-1); n != -1 || ts.errno != EINTR {
		t.Errorf("a wait that the end of the context interrupts returns %d, errno %d", n, ts.errno)
	}
	if n := wait(-1); n != -1 || ts.errno != EINTR {
		t.Errorf("a wait after it returns %d, errno %d", n, ts.errno)
	}
	if _, err := unix.Write(p[1], []byte("x")); err != nil {
		t.Fatal(err)
	}
	if n := wait(-1); n != 1 {
		t.Errorf("a wait for a descriptor that is ready returns %d after it, errno %d", n, ts.errno)
	}
}

// TestSignalInterruptFdClosed checks the interrupt fd of the run
// (signalmodule_eintr.go): its descriptors are not open for the program,
// which cannot find, read, write or close them. When os.dup2 puts files on
// their numbers they make way, the signals still end the waits, and they
// write nothing to the program's files.
func TestSignalInterruptFdClosed(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", eintrPrelude+`
import fcntl, os, select, stat
# The ends of the pipes that are open. For darwin a kqueue is a FIFO too, but
# one open for reading and writing: Go's runtime makes one when it first
# needs it, and must keep it.
def fds():
    found = set()
    for name in os.listdir('/dev/fd'):
        try:
            if stat.S_ISFIFO(os.fstat(int(name)).st_mode) and fcntl.fcntl(int(name), fcntl.F_GETFL) & os.O_ACCMODE != os.O_RDWR:
                found.add(int(name))
        except OSError:
            pass
    return found
def check(pipes):
    for pr, pw in pipes:
        os.set_blocking(pr, False)
        try:
            print('read', os.read(pr, 10))
        except BlockingIOError:
            print('empty')
r, w = os.pipe()
before = fds()
# The numbers that nothing has now. On Linux Go's runtime may have another
# descriptor: it keeps the CPU limit of its cgroup open for reading.
free = []
for fd in [*range(3, 64), *range(250, 270)]:
    try:
        os.fstat(fd)
    except OSError:
        free.append(fd)
select.select([r], [], [], 0.01)
print('new', fds() - before)
def errors(f, *args):
    got = set()
    for fd in free:
        try:
            f(fd, *args)
            got.add('no error')
        except OSError as e:
            got.add(e.errno)
    print(f.__name__, got)
for args in (os.read, 10), (os.write, b'x'), (os.fstat,), (os.set_blocking, False), (os.dup,), (os.close,):
    errors(*args)
os.closerange(max(free) - 1, max(free) + 1)
fr, fw = os.pipe()
os.set_blocking(fr, False)
taken = []
for fd in free:
    if fd not in (fr, fw):
        try:
            taken.append(os.dup2(fw, fd))
        except OSError:
            pass # a descriptor of the Go runtime
pipes = [(fr, fw)]
check(pipes)
raising('select on taken numbers', select.select, [r], [], [], 10)
check(pipes)
for fd in taken:
    os.close(fd)
pipes += [os.pipe() for i in range(2)]
signal.signal(signal.SIGALRM, lambda n, f: None)
signal.setitimer(signal.ITIMER_REAL, 0.05, 0.05)
time.sleep(0.3)
signal.setitimer(signal.ITIMER_REAL, 0)
check(pipes)
raising('select', select.select, [r], [], [], 10)
check(pipes)
raising('select again', select.select, [r], [], [], 10)
`)
}

// TestSignalInterruptsBySender checks which signals interrupt the waits
// of the main thread: one sent to the process (os.kill, kill from another
// process) or to the main thread (pthread_kill) does. One that another
// thread raises (raise_signal) runs its C handler on that thread, and
// _thread.interrupt_main sends no signal, so neither does: the wait goes
// on until its time is up, and the handler runs after it. The kernel gives
// a signal from another process to any thread that does not block it, now
// and then to the sending one, so that one blocks it.
func TestSignalInterruptsBySender(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", eintrPrelude+`
import os, select, subprocess
main = _thread.get_ident()
r, w = os.pipe()
def boom1(n, f):
    raise Alarm('usr1')
signal.signal(signal.SIGUSR1, boom1)
def outside():
    signal.pthread_sigmask(signal.SIG_BLOCK, {signal.SIGUSR1})
    subprocess.run(['/bin/sh', '-c', 'kill -USR1 %d' % os.getpid()])
senders = [
    ('interrupt_main', lambda: _thread.interrupt_main(signal.SIGUSR1)),
    ('raise_signal', lambda: signal.raise_signal(signal.SIGUSR1)),
    ('kill', lambda: os.kill(os.getpid(), signal.SIGUSR1)),
    ('pthread_kill', lambda: signal.pthread_kill(main, signal.SIGUSR1)),
    ('outside', outside),
]
lock = _thread.allocate_lock()
lock.acquire()
waits = [
    ('select', lambda: select.select([r], [], [], 1.5)),
    ('sleep', lambda: time.sleep(1.5)),
    ('lock', lambda: lock.acquire(True, 1.5)),
]
def later(send):
    time.sleep(0.2)
    send()
for wname, wait in waits:
    for sname, send in senders:
        t = threading.Thread(target=later, args=(send,))
        t.start()
        t0 = time.monotonic()
        try:
            wait()
            for i in range(100):
                pass
            outcome = 'not raised'
        except Alarm:
            outcome = 'raised'
        elapsed = time.monotonic() - t0
        t.join()
        print(wname, sname, outcome, 'early' if elapsed < 1 else 'after the wait', flush=True)
`)
}

// TestSignalInterruptsReadWrite checks the reads and writes of _Py_read
// and _Py_write: os.read, os.write, FileIO and input() on pipes. A signal
// whose action has SA_RESTART (siginterrupt False) does not interrupt
// them: its handler runs when the call returns (seen is False), while
// select and time.sleep, which C never restarts, are interrupted still.
func TestSignalInterruptsReadWrite(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", eintrPrelude+`
import os, select
r, w = os.pipe()
def fill():
    # Fills the pipe, so that a write blocks.
    os.set_blocking(w, False)
    try:
        while True:
            os.write(w, b'z' * 4096)
    except BlockingIOError:
        pass
    os.set_blocking(w, True)
def empty():
    os.set_blocking(r, False)
    try:
        while os.read(r, 65536):
            pass
    except BlockingIOError:
        pass
    os.set_blocking(r, True)
f = open(r, 'rb', buffering=0, closefd=False)
b = open(r, 'rb', closefd=False)
sys.stdin = open(r, closefd=False)

raising('os.read', os.read, r, 1)
raising('FileIO.read', f.read, 1)
raising('BufferedReader.read', b.read, 1)
raising('input', input)
fill()
raising('os.write', os.write, w, b'x')
raising('os.write true', os.write, w, b'x', interrupt=True)
empty()
raising('select false', select.select, [r], [], [], 10, interrupt=False)
raising('sleep false', time.sleep, 10, interrupt=False)

for interrupt in (None, True, False):
    print('siginterrupt', interrupt)
    del seen[:]
    t = soon(os.write, w, b'x')
    counting('os.read', os.read, r, 1, interrupt=interrupt)
    t.join()
    t = soon(os.write, w, b'y')
    counting('FileIO.read', f.read, 1, interrupt=interrupt)
    t.join()
    t = soon(os.write, w, b'line\n')
    counting('input', input, interrupt=interrupt)
    t.join()
    fill()
    t = soon(os.read, r, 65536)
    counting('os.write', os.write, w, b'x', interrupt=interrupt)
    t.join()
    empty()
    print(seen)
`)
}

// TestSignalInterruptsKernelCalls checks the calls that block in the kernel
// though no wait on a descriptor can tell it (intr_call): the writes that
// are larger than the room of a pipe or socket, which a signal ends with the
// count of the bytes written, whatever the SA_RESTART of its action; the
// open of a FIFO, flock, connect, a receive with MSG_WAITALL and a send with
// ancillary data.
func TestSignalInterruptsKernelCalls(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", eintrPrelude+`
import os, fcntl, socket, tempfile, shutil
r, w = os.pipe()
big = b'x' * (1 << 20)
def drain(fd=r):
    # The number of the bytes in the pipe.
    n = 0
    os.set_blocking(fd, False)
    try:
        while data := os.read(fd, 1 << 16):
            n += len(data)
    except BlockingIOError:
        pass
    os.set_blocking(fd, True)
    return n
f = open(w, 'wb', buffering=0, closefd=False)
b = open(w, 'wb', closefd=False)
t = open(w, 'w', encoding='ascii', closefd=False)
for interrupt in (None, True, False):
    print('siginterrupt', interrupt)
    raising('os.write', os.write, w, big, interrupt=interrupt)
    print(drain())
    counting('os.write', os.write, w, big, interrupt=interrupt)
    print(drain())
    counting('FileIO.write', f.write, big, interrupt=interrupt)
    print(drain())
    raising('BufferedWriter.write', b.write, big, interrupt=interrupt)
    print(drain())
    raising('TextIOWrapper.write', t.write, big.decode(), interrupt=interrupt)
    print(drain())
# A write that fits, and one that goes on until it is done.
print(os.write(w, big[:20000]), drain())
def reader(n):
    while n > 0:
        n -= len(os.read(r, 1 << 16))
rd = soon(reader, len(big))
counting('BufferedWriter.write', b.write, big)
b.flush()
rd.join()
print(drain())

d = tempfile.mkdtemp()
try:
    path = os.path.join(d, 'fifo')
    os.system('mkfifo ' + path)
    raising('os.open', os.open, path, os.O_RDONLY)
    raising('open', open, path, 'rb')
    raising('open write', open, path, 'wb')
    del seen[:]
    # The writer keeps the FIFO open until the reader has opened it: an open
    # that a signal interrupts as the writer comes is made again.
    opened = threading.Event()
    def other(flags):
        fd = os.open(path, flags)
        opened.wait()
        os.close(fd)
    def reads(open, *args):
        open(path, *args)
        opened.set()
    for interrupt in (None, False):
        opened.clear()
        t2 = soon(other, os.O_WRONLY)
        counting('os.open', reads, os.open, os.O_RDONLY, interrupt=interrupt)
        t2.join()
        opened.clear()
        t2 = soon(other, os.O_WRONLY)
        counting('open', reads, open, 'rb', interrupt=interrupt)
        t2.join()
    print(seen)

    fd1 = os.open(os.path.join(d, 'lock'), os.O_CREAT | os.O_RDWR)
    fd2 = os.open(os.path.join(d, 'lock'), os.O_RDWR)
    fcntl.flock(fd1, fcntl.LOCK_EX)
    raising('flock', fcntl.flock, fd2, fcntl.LOCK_EX)
    del seen[:]
    t2 = soon(fcntl.flock, fd1, fcntl.LOCK_UN)
    counting('flock', fcntl.flock, fd2, fcntl.LOCK_EX)
    t2.join()
    print(seen)
finally:
    shutil.rmtree(d)

one, two = socket.socketpair()
raising('os.write socket', os.write, one.fileno(), big)
print(0 < drain(two.fileno()) < len(big))
rights = [(socket.SOL_SOCKET, socket.SCM_RIGHTS, r.to_bytes(4, sys.byteorder))]
raising('sendmsg', one.sendmsg, [big], rights)
print(0 < drain(two.fileno()) < len(big))
one.send(b'abc')
raising('MSG_WAITALL', two.recv, 10, socket.MSG_WAITALL)

if sys.platform == 'darwin':
    # An address of the loopback network that no interface has.
    addr = ('127.0.0.2', 9)
else:
    # A server whose queue is full answers no more connections.
    server = socket.create_server(('127.0.0.1', 0), backlog=1)
    addr = server.getsockname()
    clients = []
    for i in range(30):
        c = socket.socket()
        c.setblocking(False)
        c.connect_ex(addr)
        clients.append(c)
    time.sleep(0.2)
c = socket.socket()
raising('connect', c.connect, addr)
`)
}

// TestSignalBeforeOpen checks the opening of files while signals come all the
// time: one that comes just before the system call prevents it, and the file
// is opened after the handler has run, not taken for descriptor 0.
func TestSignalBeforeOpen(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", `
import _io, os, tempfile
d = tempfile.mkdtemp()
path = os.path.join(d, 'file')
with open(path, 'w') as f:
    f.write('line\n' * 50)
count = 0
def handler(n, f):
    global count
    count += 1
signal.signal(signal.SIGALRM, handler)
def by_file(open, *args):
    with open(path, *args) as f:
        return f.fileno() > 2 and f.readline()
def by_fd(path):
    fd = os.open(path, os.O_RDONLY)
    try:
        return fd > 2 and os.read(fd, 5)
    finally:
        os.close(fd)
for label, f, *args in (('open', by_file, open), ('open rb', by_file, open, 'rb'), ('FileIO', by_file, _io.FileIO),
                        ('open_code', by_file, _io.open_code), ('os.open', by_fd, path)):
    got = set()
    n, begun, end = 0, count, time.monotonic() + 20
    signal.setitimer(signal.ITIMER_REAL, 0.0001, 0.0001)
    while n < 4000 or count - begun < 50 and time.monotonic() < end:
        got.add(f(*args))
        n += 1
    signal.setitimer(signal.ITIMER_REAL, 0)
    print(label, got, count - begun >= 50)
os.unlink(path)
os.rmdir(d)
`)
}

func init() {
	signalChildModes["before"] = signalBeforeWaitChild
}

// TestSignalBeforeWait checks which waits a signal interrupts that has tripped
// before the wait starts and whose handler has not run yet: those that it
// interrupts when it trips during the wait (signal_handler_trip), one for each
// trip. It leaves the waits of the parking lot alone, whose callers may not look
// at the signals, and a signal that another thread took interrupts nothing, nor
// does interrupt_main.
func TestSignalBeforeWait(t *testing.T) {
	signalChildCheck()
	out, errOut, end := signalRunChild(t, "before", "")
	want := `nothing: [] handled 0
SIGUSR1: [select read connect] handled 4
SIGUSR2 with SA_RESTART: [select connect] handled 4
both: [select read connect] handled 8
SIGUSR1 in another thread: [] handled 4
interrupt_main: [] handled 4
`
	if out != want || errOut != "" || end != "exit 0" {
		t.Errorf("got %q, %q, %s; want %q, \"\", exit 0", out, errOut, end, want)
	}
}

// signalBeforeWaitChild prints, for each way in which a signal trips, the waits
// that it interrupts when it comes before them, and how often its handler runs.
func signalBeforeWaitChild() {
	ts := signalStart()
	if PyRun_SimpleStringFlags(ts, []byte(`import _signal as signal
got = []
for s in signal.SIGUSR1, signal.SIGUSR2:
    signal.signal(s, lambda n, f: got.append(n))
signal.siginterrupt(signal.SIGUSR2, False)
def handled():
    print(' handled', len(got), flush=True)
    del got[:]
`), nil) != 0 {
		os.Exit(1)
	}
	state := sighub_state(ts.interp)
	trip := func(main bool, sigs ...unix.Signal) func() {
		return func() {
			sighub.mu.Lock()
			defer sighub.mu.Unlock()
			for _, sig := range sigs {
				signal_handler_trip(state, int(sig), main)
			}
		}
	}
	waits := []struct {
		name  string
		start func() eintr
	}{
		{"select", func() eintr { return eintr_start(ts) }},
		{"read", func() eintr { return eintr_start_restartable(ts) }},
		{"connect", func() eintr { return eintr_start_restartable(ts).every() }},
		{"lock", func() eintr { return eintr_start_lock(ts) }},
	}
	for _, c := range []struct {
		name string
		trip func()
	}{
		{"nothing", func() {}},
		{"SIGUSR1", trip(true, unix.SIGUSR1)},
		{"SIGUSR2 with SA_RESTART", trip(true, unix.SIGUSR2)},
		{"both", trip(true, unix.SIGUSR1, unix.SIGUSR2)},
		{"SIGUSR1 in another thread", trip(false, unix.SIGUSR1)},
		{"interrupt_main", func() { PyErr_SetInterruptEx(ts.interp, int(unix.SIGUSR1)) }},
	} {
		var ended []string
		for _, w := range waits {
			c.trip()
			if w.start().interrupted() {
				ended = append(ended, w.name)
			}
			if w.start().interrupted() {
				ended = append(ended, w.name+" again")
			}
			if PyErr_CheckSignals(ts) < 0 {
				os.Exit(1)
			}
			if w.start().interrupted() {
				ended = append(ended, w.name+" after the handler")
			}
		}
		fmt.Printf("%s: %v", c.name, ended)
		if PyRun_SimpleStringFlags(ts, []byte("handled()\n"), nil) != 0 {
			os.Exit(1)
		}
	}
	os.Exit(0)
}

// signalCallsPrelude defines calls(f, args, ...), which makes calls that look at no
// signal in between, as no Python code runs. interrupt_main trips a signal that
// interrupts no wait.
const signalCallsPrelude = `
import _signal, functools, operator, os, select, socket, threading
from _thread import interrupt_main
U1, U2 = signal.SIGUSR1, signal.SIGUSR2
seen = []
def calls(*fs):
    return list(map(operator.call, [functools.partial(*f) for f in fs]))
def noting(n, frame):
    seen.append(n)
def raising(n, frame):
    raise KeyError(n)
signal.signal(U1, raising)
signal.signal(U2, noting)
`

// TestSignalAfterHandlerRaised: the handler of a signal that came with one whose
// handler raises an exception runs soon after it, whatever ran the first.
func TestSignalAfterHandlerRaised(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", signalCallsPrelude+`
look = _signal.pthread_sigmask, signal.SIG_BLOCK, [] # C code that looks at the signals
for last in [look], []:
    try:
        calls((interrupt_main, U1), (interrupt_main, U2), *last)
    except KeyError as e:
        first = e
    for i in range(10):
        pass
    print(seen, first)
    seen.clear()
`)
}

// TestSignalBeforeConnect checks the connects of a blocking socket while
// signals come all the time: one that comes just before the system call
// prevents it, and the socket connects after the handler has run. It is not
// taken for a connect that a signal interrupted, which goes on by itself.
func TestSignalBeforeConnect(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", `
import os, socket, tempfile, threading
d = tempfile.mkdtemp()
os.chdir(d)
srv = socket.socket(socket.AF_UNIX)
srv.bind('s')
srv.listen(8)
def serve():
    for _ in range(3000):
        c, _ = srv.accept()
        c.sendall(c.recv(1))
        c.close()
t = threading.Thread(target=serve)
t.start()
count = 0
def handler(n, f):
    global count
    count += 1
signal.signal(signal.SIGALRM, handler)
got = {}
signal.setitimer(signal.ITIMER_REAL, 0.0001, 0.0001)
for i in range(3000):
    with socket.socket(socket.AF_UNIX) as s:
        if i % 2:
            s.connect('s')
        else:
            assert s.connect_ex('s') == 0
        s.sendall(b'x')
        r = s.recv(1)
    got[r] = got.get(r, 0) + 1
signal.setitimer(signal.ITIMER_REAL, 0)
t.join()
print(got, count > 0)
os.unlink('s')
os.rmdir(d)
`)
}

// TestSignalInterruptsSockets checks the calls of the blocking sockets
// (socketmodule_eintr.go) and the waits of the sockets with a timeout. A
// signal whose action has SA_RESTART (siginterrupt False) does not
// interrupt the calls of the blocking sockets: its handler runs when the
// call returns (seen is False), while the poll of a socket with a timeout
// is interrupted still. SO_RCVTIMEO ends a receive with EAGAIN.
func TestSignalInterruptsSockets(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", eintrPrelude+`
import socket, struct
a, b = socket.socketpair()
srv = socket.socket()
srv.bind(('127.0.0.1', 0))
srv.listen()
clients = []
def connect():
    clients.append(socket.create_connection(srv.getsockname()))
def fill():
    # Fills a, so that a send blocks; returns the number of bytes sent.
    a.setblocking(False)
    n = 0
    try:
        while True:
            n += a.send(b'z' * 4096)
    except BlockingIOError:
        pass
    a.setblocking(True)
    return n
def drain(n):
    # Reads exactly n bytes, and not those that a send makes once the
    # drain has made room for them.
    while n > 0:
        n -= len(b.recv(min(n, 65536)))
def drain_all():
    b.setblocking(False)
    try:
        while b.recv(65536):
            pass
    except BlockingIOError:
        pass
    b.setblocking(True)
def big(label, f):
    # A send larger than the room of the socket, which blocks once it has
    # sent what fits: the alarm, whose handler returns, ends it with the
    # count of the bytes sent.
    del got[:]
    signal.signal(signal.SIGALRM, lambda n, f: got.append(n))
    signal.setitimer(signal.ITIMER_REAL, 0.2)
    try:
        n = f(b'x' * 1000000)
    finally:
        signal.setitimer(signal.ITIMER_REAL, 0)
        signal.signal(signal.SIGALRM, lambda n, f: None)
    print(label, 'returned', 'some bytes' if 0 < n < 1000000 else n, got == [signal.SIGALRM])
    drain_all()

raising('recv', a.recv, 1)
raising('recv_into', a.recv_into, bytearray(1))
raising('recvfrom', a.recvfrom, 1)
raising('recvmsg', a.recvmsg, 1)
raising('accept', srv.accept)
n = fill()
raising('send', a.send, b'x')
raising('sendall', a.sendall, b'x' * 100000)
raising('sendmsg', a.sendmsg, [b'x'])
drain(n)
raising('sendall big', a.sendall, b'x' * 1000000)
drain_all()
big('send big', a.send)
big('sendmsg big', lambda d: a.sendmsg([d]))
a.settimeout(10)
raising('recv timeout false', a.recv, 1, interrupt=False)
a.settimeout(None)

for interrupt in (None, True, False):
    print('siginterrupt', interrupt)
    del seen[:]
    t = soon(b.send, b'x')
    counting('recv', a.recv, 1, interrupt=interrupt)
    t.join()
    t = soon(b.send, b'y')
    counting('recvfrom', lambda: a.recvfrom(1)[0], interrupt=interrupt)
    t.join()
    t = soon(b.send, b'z')
    counting('recvmsg', lambda: a.recvmsg(1)[0], interrupt=interrupt)
    t.join()
    t = soon(connect)
    counting('accept', lambda: srv.accept()[0].close(), interrupt=interrupt)
    t.join()
    n = fill()
    t = soon(drain, n)
    counting('send', a.send, b'x', interrupt=interrupt)
    t.join()
    drain(1)
    n = fill()
    t = soon(drain, n + 100000)
    counting('sendall', a.sendall, b'x' * 100000, interrupt=interrupt)
    t.join()
    print(seen)

a.setsockopt(socket.SOL_SOCKET, socket.SO_RCVTIMEO, struct.pack('ll', 0, 300000))
show('rcvtimeo', a.recv, 1)
`)
}

// TestSocketCallsThatFailAtOnce checks the calls of blocking sockets that
// the kernel fails at once instead of waiting: the sends of a stream
// socket that is not connected, whose socket is never writable, and the
// accept of a TCP socket that does not listen, which is never readable
// (darwin tells whether a TCP socket listens, not an AF_UNIX one). The
// waits that let a signal interrupt a call (socketmodule_eintr.go) must not
// wait for them; an alarm ends a call that waits.
func TestSocketCallsThatFailAtOnce(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", `
import errno, socket
def waited(signum, frame):
    raise TimeoutError('the call waited')
signal.signal(signal.SIGALRM, waited)
calls = [
    ('send', lambda s: s.send(b'x')),
    ('send large', lambda s: s.send(b'x' * 300000)),
    ('sendall', lambda s: s.sendall(b'x' * 300000)),
    ('sendmsg', lambda s: s.sendmsg([b'x'])),
]
inet = [('sendto', lambda s: s.sendto(b'x', ('127.0.0.1', 9))), ('accept', lambda s: s.accept())]
for family in (socket.AF_INET, socket.AF_UNIX):
    for label, call in calls + (inet if family == socket.AF_INET else []):
        with socket.socket(family, socket.SOCK_STREAM) as s:
            signal.alarm(5)
            try:
                call(s)
                print(family.name, label, 'returned')
            except OSError as e:
                print(family.name, label, type(e).__name__, errno.errorcode.get(e.errno))
            finally:
                signal.alarm(0)
`)
}

// TestSignalSendTimeoutEachWait checks the waits of a blocking send with
// SO_SNDTIMEO (sock_send_intr) to a reader that is slower than the send
// but quicker than the timeout: each wait of the send of a stream has the
// whole timeout, as darwin's sbwait takes it and linux's AF_UNIX stream
// takes it for each buffer, so the send sends all the bytes.
func TestSignalSendTimeoutEachWait(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", `
import socket, struct, threading
a, b = socket.socketpair()
a.setsockopt(socket.SOL_SOCKET, socket.SO_SNDBUF, 8192)
a.setsockopt(socket.SOL_SOCKET, socket.SO_SNDTIMEO, struct.pack('ll', 0, 500000))
N = 98304
def reader():
    while True:
        time.sleep(0.1)
        if not b.recv(8192):
            break
t = threading.Thread(target=reader)
t.start()
t0 = time.monotonic()
try:
    n = a.send(b'x' * N)
    print('sent all', n == N, 'waited longer than the timeout', time.monotonic() - t0 > 0.5)
finally:
    a.close()
    t.join()
`)
}

// TestSignalInterruptsWaitpid checks os.waitpid (waitpid_intr in
// posixmodule.go): for a child, for any child (-1) and for a stopped child
// (WUNTRACED). A signal whose action has SA_RESTART (siginterrupt False)
// does not interrupt it: its handler runs when the call returns (seen is
// False).
func TestSignalInterruptsWaitpid(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", eintrPrelude+`
import os, subprocess
def child():
    return subprocess.Popen(['/bin/sleep', '30'])
p = child()
raising('waitpid', os.waitpid, p.pid, 0)
raising('waitpid any', os.waitpid, -1, 0)
raising('waitpid untraced', os.waitpid, p.pid, os.WUNTRACED)
p.kill()
print(os.waitpid(p.pid, 0)[1])

for interrupt in (None, True, False):
    print('siginterrupt', interrupt)
    del seen[:]
    p = child()
    t = soon(p.kill)
    counting('waitpid', lambda: os.waitpid(p.pid, 0)[1], interrupt=interrupt)
    t.join()
    p = child()
    t = soon(p.kill)
    counting('waitpid any', lambda: os.waitpid(-1, 0) == (p.pid, 9), interrupt=interrupt)
    t.join()
    p = child()
    t = soon(os.kill, p.pid, signal.SIGSTOP)
    counting('waitpid untraced', lambda: os.WIFSTOPPED(os.waitpid(p.pid, os.WUNTRACED)[1]), interrupt=interrupt)
    t.join()
    p.kill()
    os.waitpid(p.pid, 0)
    print(seen)
`)
}

// TestSignalWaitWrongEnd checks that a read of a descriptor that is only
// open for writing, a write of one that is only open for reading, and both of
// a number that is not open, however high, fail at once in the thread that
// handles signals, which waits for the descriptor first.
func TestSignalWaitWrongEnd(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", `
import fcntl, os, pty
signal.signal(signal.SIGUSR1, lambda *args: None)
signal.alarm(20)
r, w = os.pipe()
show('read of the write end', os.read, w, 1)
show('write to the read end', os.write, r, b'x')
os.write(w, b'x' * 10)
show('write to the read end', os.write, r, b'x')
show('read of the write end', os.read, w, 1)
master, slave = pty.openpty()
if sys.platform == 'darwin':
    name = fcntl.fcntl(slave, fcntl.F_GETPATH, bytes(1024)).rstrip(b'\0')
else:
    name = os.readlink('/proc/self/fd/%d' % slave)
for flags in os.O_RDONLY, os.O_WRONLY:
    fd = os.open(name, flags | os.O_NOCTTY)
    show('terminal', os.write if flags == os.O_RDONLY else os.read, fd, b'x' if flags == os.O_RDONLY else 1)
for fd in [*range(20, 64), 200, 1000, 5000]:
    show('read of %d' % fd, os.read, fd, 1)
    show('write to %d' % fd, os.write, fd, b'x')
import socket
s = socket.socketpair()[0]
os.close(s.fileno())
show('recv', s.recv, 1)
s.detach()
`)
}
