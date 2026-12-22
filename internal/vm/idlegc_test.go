//go:build darwin || linux

package vm

import "testing"

// TestIdleRunFinalizes checks that what the program dropped is finalized
// while it waits, when nothing else would make Go's collector run: each
// wait here is for what a finalizer does. The finalizers run on a thread
// that the program knows, and the waits go on with the time that remains.
func TestIdleRunFinalizes(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", `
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
    # On a busy machine the collection comes later (idle_cost), and may find
    # the objects of two sleeps then: each has its own list.
    for seconds in 1.5, 6, 25:
        ran = []
        class C:
            def __del__(self, ran=ran):
                ran.append(time.monotonic())
        C()
        t0 = time.monotonic()
        time.sleep(seconds)
        end = time.monotonic()
        if ran and ran[0] < end - 0.2:
            return end - t0 >= seconds, len(ran)
show('sleep', sleeping)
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
def restarted():
    # The handler of a signal with SA_RESTART runs after the call, whatever
    # finalizers run meanwhile.
    seen = []
    signal.signal(signal.SIGUSR1, lambda n, f: seen.append('handler'))
    signal.siginterrupt(signal.SIGUSR1, False)
    r, w = os.pipe()
    def sender():
        os.kill(os.getpid(), signal.SIGUSR1)
        threading.Timer(0.8, lambda: (seen.append('write'), os.write(w, b'x'))).start()
    threading.Timer(0.1, sender).start()
    dropped()
    return os.read(r, 1), seen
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
            signal.alarm(1)
    signal.signal(signal.SIGALRM, lambda n, f: None)
    signal.alarm(60)
    C()
    signal.pause()
    return ran[0] < time.monotonic() - 0.2
show('pause', pausing)
def uninterrupted(wait):
    # A signal that does not interrupt a wait in C does not do so because of
    # finalizers either: its handler runs after the wait.
    ran = []
    signal.signal(signal.SIGUSR1, lambda n, f: ran.append(time.monotonic()))
    class C:
        pass
    def sender():
        _thread.interrupt_main(signal.SIGUSR1)
        for i in range(5):
            c = C()
            weakref.finalize(c, int)
            del c
            time.sleep(0.2)
    t0 = time.monotonic()
    t = threading.Timer(0.05, sender)
    t.start()
    wait()
    for i in range(100):
        pass
    t.join()
    return ran[0] - t0 >= 1.4
lock = _thread.allocate_lock()
lock.acquire()
show('uninterrupted select', uninterrupted, lambda: select.select([], [], [], 1.5))
show('uninterrupted sleep', uninterrupted, lambda: time.sleep(1.5))
show('uninterrupted lock', uninterrupted, lambda: lock.acquire(True, 1.5))
print(all(threads), len(threads))
`)
}
