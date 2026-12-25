//go:build darwin || linux

package vm

import "testing"

// TestIdleRunFinalizes checks that what the program dropped is finalized
// while it waits, when nothing else would make Go's collector run: each
// wait here is for what a finalizer does. The finalizers run on a thread
// that the program knows, and the waits go on with the time that remains.
func TestIdleRunFinalizes(t *testing.T) {
	signalChildCheck()
	const prelude = `
import os, select, selectors, socket, subprocess, threading, weakref
class Closer:
    def __init__(self, fd):
        self.fd = fd
    def __del__(self):
        os.close(self.fd)
        threads.append(not isinstance(threading.current_thread(), threading._DummyThread))
threads = []
def dropped():
    r, w = os.pipe()
    Closer(w)
    return r
`
	const end = `
print(all(threads), len(threads))
`
	checkSignalProgram(t, "program", prelude+`
show('read', lambda: os.read(dropped(), 1))
def file():
    r, w = os.pipe()
    f = open(w, 'wb')
    f.write(b'buffered')
    del f
    return open(r, 'rb').read()
show('file', file)
def buffered(use):
    # A finalizer in Python code closes the other end of a buffered file, and
    # one that has the file itself waits for the end of the call.
    r, w = os.pipe()
    f = open(r, 'rb')
    use(f, Closer(w))
    return f.read()
show('buffered', buffered, lambda f, c: None)
class Holder:
    def __init__(self, f):
        self.f = f
    def __del__(self):
        ended.append(self.f.read(1))
ended = []
def holder():
    r, w = os.pipe()
    f = open(r, 'rb')
    Closer(w); Holder(f)
    return f.read()
show('holder', holder)
while not ended:
    time.sleep(0.05)
print(ended)
def sock():
    a, b = socket.socketpair()
    del b
    return a.recv(1)
show('socket', sock)
def sock_timeout():
    a, b = socket.socketpair()
    a.settimeout(60)
    del b
    return a.recv(1)
show('socket with a timeout', sock_timeout)
def selecting():
    r = dropped()
    return select.select([r], [], [], 60) == ([r], [], [])
show('select', selecting)
def polling():
    p = select.poll()
    p.register(dropped(), select.POLLIN)
    return len(p.poll(60000))
show('poll', polling)
def selector():
    s = selectors.DefaultSelector()
    s.register(dropped(), selectors.EVENT_READ)
    return len(s.select(60))
show('selector', selector)
def in_thread(wait):
    r = dropped()
    got = []
    t = threading.Thread(target=lambda: got.append(os.read(r, 1)))
    t.start()
    wait(t)
    return got
show('join', lambda: in_thread(lambda t: t.join()))
show('join with a timeout', lambda: in_thread(lambda t: t.join(60)))
def wait_event():
    e = threading.Event()
    class C:
        def __del__(self):
            e.set()
    C()
    return e.wait(60)
show('event', wait_event)
def callback():
    e = threading.Event()
    class C:
        pass
    c = C()
    r = weakref.ref(c, lambda r: e.set())
    del c
    return e.wait(60)
show('weakref callback', callback)
def child():
    p = subprocess.Popen(['/bin/cat'], stdin=subprocess.PIPE)
    w = Closer(os.dup(p.stdin.fileno()))
    p.stdin.close()
    del w
    return p.wait()
show('waitpid', child)
def sleeping():
    # The finalizer does not end the sleep, the exception of the handler of the
    # alarm that it sets does.
    ran = []
    class C:
        def __del__(self):
            ran.append(time.monotonic())
            signal.setitimer(signal.ITIMER_REAL, 1, 1)
    class Stop(Exception):
        pass
    def stop(n, frame):
        if frame.f_code is sleeping.__code__ and len(ran) == 1:
            ran.append(time.monotonic())
            raise Stop
    signal.signal(signal.SIGALRM, stop)
    try:
        C()
        time.sleep(3600)
    except Stop:
        return ran[1] - ran[0] >= 0.9
    finally:
        signal.setitimer(signal.ITIMER_REAL, 0)
        signal.signal(signal.SIGALRM, signal.SIG_DFL)
show('sleep', sleeping)
def whole_sleep():
    dropped()
    t0 = time.monotonic()
    time.sleep(1)
    return time.monotonic() - t0 >= 1
show('whole sleep', whole_sleep)
def chain():
    # Each finalizer drops the next object.
    e = threading.Event()
    class C:
        def __init__(self, n):
            self.next = [C(n - 1)] if n else None
        def __del__(self):
            if self.next is None:
                e.set()
            else:
                self.next.clear()
    C(3)
    return e.wait(60)
show('chain', chain)
`+end)
	checkSignalProgram(t, "program", prelude+`
def write():
    # A call that does something is not cut short.
    r, w = os.pipe()
    data = b'x' * (1 << 20)
    def reader():
        time.sleep(0.8)
        n = 0
        while n < len(data):
            n += len(os.read(r, 1 << 16))
    t = threading.Thread(target=reader)
    t.start()
    dropped()
    n = os.write(w, data)
    t.join()
    return n == len(data)
show('write', write)
main = threading.get_ident()
def call(f, *args):
    return f(*args)
def called():
    # Returns once the main thread has released the GIL in the function in C that
    # it calls with call().
    line = call.__code__.co_firstlineno + 1
    while True:
        frame = sys._current_frames()[main]
        if frame.f_code is call.__code__ and frame.f_lineno == line:
            return
        time.sleep(0.001)
def restarted():
    # The handler of a signal with SA_RESTART runs after the call, whatever
    # finalizers run meanwhile.
    seen = []
    signal.signal(signal.SIGUSR1, lambda n, f: seen.append('handler'))
    signal.siginterrupt(signal.SIGUSR1, False)
    r, w = os.pipe()
    def sender():
        called()
        os.kill(os.getpid(), signal.SIGUSR1)
        threading.Timer(0.8, lambda: (seen.append('write'), os.write(w, b'x'))).start()
    dropped()
    threading.Thread(target=sender).start()
    return call(os.read, r, 1), seen
show('restarted', restarted)
def send():
    # The count of a send that waits is not cut short.
    a, b = socket.socketpair()
    a.setsockopt(socket.SOL_SOCKET, socket.SO_SNDBUF, 8192)
    n = 1 << 18
    def reader():
        time.sleep(0.8)
        got = 0
        while got < n:
            got += len(b.recv(1 << 16))
    t = threading.Thread(target=reader)
    t.start()
    dropped()
    sent = a.send(b'x' * n)
    a.sendall(b'x' * (n - sent))
    t.join()
    return sent == n
show('send', send)
def pausing():
    # The finalizer does not end the pause, the alarm that it sets does.
    ran = []
    class C:
        def __del__(self):
            ran.append(time.monotonic())
            signal.setitimer(signal.ITIMER_REAL, 1, 1) # again when one comes before the pause
    signal.signal(signal.SIGALRM, lambda n, f: None)
    signal.alarm(120)
    C()
    signal.pause()
    signal.setitimer(signal.ITIMER_REAL, 0)
    return ran[0] < time.monotonic() - 0.2
show('pause', pausing)
def uninterrupted(*wait):
    # A signal that does not interrupt a wait in C does not do so because of
    # finalizers either: its handler runs after the wait.
    ran = []
    signal.signal(signal.SIGUSR1, lambda n, f: ran.append(time.monotonic()))
    class C:
        pass
    def sender():
        called()
        _thread.interrupt_main(signal.SIGUSR1)
        for i in range(5):
            c = C()
            weakref.finalize(c, int)
            del c
            time.sleep(0.2)
    t0 = time.monotonic()
    t = threading.Thread(target=sender)
    t.start()
    call(*wait)
    for i in range(100):
        pass
    t.join()
    return ran[0] - t0 >= 1.4
lock = _thread.allocate_lock()
lock.acquire()
show('uninterrupted select', uninterrupted, select.select, [], [], [], 1.5)
show('uninterrupted sleep', uninterrupted, time.sleep, 1.5)
show('uninterrupted lock', uninterrupted, lock.acquire, True, 1.5)
`+end)
}

// TestIdleRunCallOutput checks that a program that waits for the end of a file that a
// function dropped finds it, whatever register the result of the waiting call goes to:
// until the call returns, the register can still hold the file, which the function
// left in the memory of the frame.
func TestIdleRunCallOutput(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", `
import functools, os, select, threading, time
def last(*args): return args[-1]
def read(r, n=1, *, x=2): return os.read(r, n)
class Reader:
    def __init__(self, r): self.got = os.read(r, 1)
class Item:
    def __getitem__(self, r): return os.read(r, 1)
    def __add__(self, r): return os.read(r, 1)
    def __call__(self, r): return os.read(r, 1)
item = Item()
def gen(r): yield os.read(r, 1)
def dropped(fds):
    r, w = os.pipe()
    a = b = c = d = e = f = g = h = i = j = k = l = m = n = o = p = open(w, 'wb', buffering=0)
    fds.append(r)
forms = '''os.read(fds.pop(), 1)
read(fds.pop())
read(fds.pop(), x=3)
read(*fds, **{'x': 4})
next(gen(fds.pop()))
max(map(lambda r: os.read(r, 1), fds))
min(fds, key=lambda r: os.read(r, 1)) and b""
open(fds.pop(), 'rb').read()
functools.partial(read, x=5)(fds.pop())
Reader(fds.pop()).got
item[fds.pop()]
item + fds.pop()
item(fds.pop())
select.select(fds, [], [])[2] or b""
eval('os.read(fds.pop(), 1)', globals(), {'fds': fds})'''.splitlines()
threads, got = [], []
for form in forms:
    for k in range(8):
        ns = dict(globals())
        exec(f"""def wait(fds): return last({'0, ' * k}{form})
def run():
    fds = []
    dropped(fds)
    got.append(wait(fds))""", ns)
        threads.append(threading.Thread(target=ns['run'], name=f'{form} {k}', daemon=True))
for t in threads:
    t.start()
end = time.monotonic() + 60 # only a failure waits so long
for t in threads:
    t.join(max(end - time.monotonic(), 0))
print(len(threads), [t.name for t in threads if t.is_alive()], set(got))
`)
}
