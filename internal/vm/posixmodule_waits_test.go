//go:build darwin || linux

package vm

import (
	"runtime"
	"strconv"
	"testing"
)

// TestPosixVectorIOBuffers compares what readv and writev do with their
// buffers: another thread that resizes or releases one during the call,
// objects with __buffer__, a sequence that says that it has more items than
// memory has room for.
func TestPosixVectorIOBuffers(t *testing.T) {
	checkPosixProgram(t, `
import array, mmap, sys, threading, time
r, w = posix.pipe()
def during(label, b, touch, after=True):
    result = []
    def read():
        buffers = [b]
        result.append(posix.readv(r, buffers))
    thread = threading.Thread(target=read)
    thread.start()
    # In that line the thread gives up the GIL only in readv.
    while True:
        frame = sys._current_frames()[thread.ident]
        if frame.f_code is read.__code__ and frame.f_lineno == read.__code__.co_firstlineno + 2:
            break
        time.sleep(0.001)
    del frame
    show(label, touch)
    posix.write(w, b'data')
    thread.join()
    print(label, result, bytes(memoryview(b)[:6]))
    if after:
        show(label + ' after', touch)
b = bytearray(8)
during('append', b, lambda: b.append(1))
c = bytearray(8)
during('delete', c, lambda: c.__delitem__(slice(2, 8)))
a = array.array('b', [0] * 8)
during('array', a, lambda: a.append(1))
m = memoryview(bytearray(8))
during('release', m, m.release, False)
mm = mmap.mmap(-1, 4096)
during('mmap', mm, mm.close, False)

two = bytearray(4)
posix.write(w, b'abcdefgh')
show('the same twice', lambda: (posix.readv(r, [two, two]), two))
class Buffer:
    def __init__(self, data):
        self.data, self.log = data, []
    def __buffer__(self, flags):
        self.log.append(flags)
        return memoryview(self.data)
    def __release_buffer__(self, view):
        self.log.append('release')
one = Buffer(bytearray(4))
posix.write(w, b'data')
show('__buffer__', lambda: (posix.readv(r, [one]), one.data, one.log))
ro = Buffer(b'data')
show('__buffer__ read-only', posix.readv, r, [ro])
print(ro.log)
first = Buffer(bytearray(4))
show('the second fails', posix.readv, r, [first, 1])
print(first.log)
many = [Buffer(b'%d,' % i) for i in range(40)]
show('many', lambda: (posix.writev(w, many), posix.read(r, 1000), {tuple(b.log) for b in many}))

class Long:
    def __init__(self, n):
        self.n, self.got = n, 0
    def __len__(self):
        return self.n
    def __getitem__(self, i):
        self.got += 1
        raise IndexError('no item')
for n in (2**63 - 1, 2**62, 2**59, 2**50, 2**47):
    for name, args in (('writev', ()), ('readv', ()), ('pwritev', (0,)), ('preadv', (0,))):
        items = Long(n)
        show('%s of %d' % (name, n), getattr(posix, name), w, items, *args)
        print(items.got)
posix.close(r)
posix.close(w)
`, nil)
}

// TestPosixFileWaits compares the calls that wait for a descriptor or a
// lock when a signal comes: the exception of the handler ends them, and
// when the handler raises none they go on, or fail with EINTR.
func TestPosixFileWaits(t *testing.T) {
	checkChildSameAsCPython(t, `
import fcntl, os, signal, subprocess, sys, tempfile
PYTHON = `+strconv.Quote(cpython(t))+`
class Handled(Exception):
    pass
def wait(label, call, *args):
    here, line = sys._getframe(), None
    for raises in (True, False):
        calls = []
        # Only the alarms that come in the call count: in its line the handler
        # runs in the call, or as it returns.
        def handler(signum, frame):
            if frame is not here or frame.f_lineno != line:
                return
            calls.append(signum)
            if raises or len(calls) == 3:
                raise Handled
        signal.signal(signal.SIGALRM, handler)
        signal.setitimer(signal.ITIMER_REAL, 0.05, 0.05)
        try:
            line = here.f_lineno + 1
            result = call(*args)
        except (Handled, OSError) as e:
            result = type(e).__name__, getattr(e, 'errno', None)
        finally:
            signal.setitimer(signal.ITIMER_REAL, 0)
        print(label, raises, result, len(calls))
def full():
    r, w = os.pipe()
    os.set_blocking(w, False)
    try:
        while True:
            os.write(w, b'x' * 512)
    except BlockingIOError:
        pass
    os.set_blocking(w, True)
    return r, w
CHILD = '''
import fcntl, os, sys
fd = os.open(sys.argv[1], os.O_RDWR)
os.lockf(fd, os.F_LOCK, 0)
fd = os.open(sys.argv[1] + '2', os.O_RDWR | os.O_CREAT)
fcntl.flock(fd, fcntl.LOCK_EX)
print('locked', flush=True)
sys.stdin.readline()
'''
old = signal.getsignal(signal.SIGALRM)
with tempfile.TemporaryDirectory() as d:
    name = os.path.join(d, 'f')
    fd = os.open(name, os.O_RDWR | os.O_CREAT)
    os.write(fd, b'data')
    r, w = os.pipe()
    fr, fw = full()
    child = subprocess.Popen([PYTHON, '-c', CHILD, name], env={}, stdin=subprocess.PIPE, stdout=subprocess.PIPE)
    try:
        assert child.stdout.readline() == b'locked\n'
        wait('lockf', os.lockf, fd, os.F_LOCK, 0)
        wait('fcntl.lockf', fcntl.lockf, fd, fcntl.LOCK_SH, 2, 1)
        other = os.open(name + '2', os.O_RDWR)
        wait('flock', fcntl.flock, other, fcntl.LOCK_EX)
        wait('readv', os.readv, r, [bytearray(3)])
        wait('writev', os.writev, fw, [b'x' * 300, b'y' * 300])
        if sys.platform == 'linux':
            wait('preadv', os.preadv, r, [bytearray(3)], -1)
            wait('pwritev', os.pwritev, fw, [b'x' * 300], -1)
            wait('sendfile', os.sendfile, fw, fd, 0, 4)
            wait('splice from', os.splice, r, fd, 4)
            wait('splice to', os.splice, fd, fw, 4, 0)
            event = os.eventfd(0)
            wait('eventfd_read', os.eventfd_read, event)
            os.eventfd_write(event, 2**64 - 2)
            wait('eventfd_write', os.eventfd_write, event, 1)
            print(os.eventfd_read(event) == 2**64 - 2)
            os.write(w, b'hello')
            b = bytearray(3)
            print(os.preadv(r, [b], -1), b, os.pwritev(w, [b'a', b'b'], -1), os.read(r, 10))
    finally:
        signal.signal(signal.SIGALRM, old)
        child.communicate(b'\n')
    # The locks of the child are free now.
    print(os.lockf(fd, os.F_LOCK, 0), fcntl.lockf(fd, fcntl.LOCK_EX), fcntl.flock(other, fcntl.LOCK_EX), fcntl.flock(other, fcntl.LOCK_SH))
    for x in (fd, other, r, w, fr, fw) + ((event,) if sys.platform == 'linux' else ()):
        os.close(x)
`)
}

// TestPosixFileFailsAtOnce compares the reads and writes of the thread that
// handles signals with descriptors that are never ready for them, or not
// open: they fail at once and do not wait.
func TestPosixFileFailsAtOnce(t *testing.T) {
	checkSameAsCPython(t, `
import os, signal, socket, sys
class Waits(Exception):
    pass
def handler(signum, frame):
    raise Waits
old = signal.signal(signal.SIGALRM, handler)
def show(label, call, *args):
    signal.setitimer(signal.ITIMER_REAL, 60)
    try:
        result = call(*args)
    except (Waits, OSError) as e:
        result = type(e).__name__, getattr(e, 'errno', None)
    finally:
        signal.setitimer(signal.ITIMER_REAL, 0)
    print(label, result)
r, w = os.pipe()
fr, fw = os.pipe()
os.set_blocking(fw, False)
try:
    while True:
        os.write(fw, b'x' * 512)
except BlockingIOError:
    pass
os.set_blocking(fw, True)
stream = socket.socket()
listening = socket.socket()
listening.bind(('127.0.0.1', 0))
listening.listen()
for label, readable, writable in (('empty', w, r), ('full', fw, fr), ('stream', stream.fileno(), stream.fileno()), ('listening', listening.fileno(), listening.fileno())):
    show(label + ' read', os.read, readable, 1)
    show(label + ' readv', os.readv, readable, [bytearray(1)])
    show(label + ' readinto', os.readinto, readable, bytearray(1))
    show(label + ' write', os.write, writable, b'x')
    show(label + ' writev', os.writev, writable, [b'x'])
    if sys.platform == 'linux':
        show(label + ' preadv', os.preadv, readable, [bytearray(1)], -1)
        show(label + ' pwritev', os.pwritev, writable, [b'x'], -1)
for fd in (200, 1000, 1023, 1024, 5000, 2**31 - 1, -1):
    show('closed %d read' % fd, os.read, fd, 1)
    show('closed %d readv' % fd, os.readv, fd, [bytearray(1)])
    show('closed %d write' % fd, os.write, fd, b'x')
    show('closed %d writev' % fd, os.writev, fd, [b'x'])
show('empty read of 0', os.read, w, 0)
show('empty write of 0', os.write, r, b'')
signal.signal(signal.SIGALRM, old)
for x in (r, w, fr, fw):
    os.close(x)
stream.close()
listening.close()
`)
}

// TestPosixTransferWaits compares which calls of splice and sendfile wait
// for a pipe or a socket that is empty or full, and which fail at once, for
// each combination of their non-blocking modes and SPLICE_F_NONBLOCK.
func TestPosixTransferWaits(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("linux only")
	}
	checkSameAsCPython(t, `
import os, signal, socket, sys, tempfile
class Waits(Exception):
    pass
line = here = None
def handler(signum, frame):
    # For the alarms that come in the call.
    if frame is here and frame.f_lineno == line:
        raise Waits
old = signal.signal(signal.SIGALRM, handler)
def call(label, f, *args, **kwargs):
    global line, here
    here = sys._getframe()
    signal.setitimer(signal.ITIMER_REAL, 0.1, 0.1)
    try:
        line = here.f_lineno + 1
        result = f(*args, **kwargs)
    except (Waits, OSError) as e:
        result = type(e).__name__, getattr(e, 'errno', None)
    finally:
        signal.setitimer(signal.ITIMER_REAL, 0)
    print(label, result)
def make(kind):
    if kind == 'pipe':
        return os.pipe()
    a, b = socket.socketpair()
    return a.detach(), b.detach()
def fill(fd):
    os.set_blocking(fd, False)
    try:
        while True:
            os.write(fd, b'x' * 512)
    except BlockingIOError:
        pass
def close(*fds):
    for fd in fds:
        os.close(fd)
with tempfile.TemporaryFile() as f:
    f.write(b'x' * 100)
    f.flush()
    f = f.fileno()
    for sk, dk in (('pipe', 'pipe'), ('pipe', 'sock'), ('sock', 'pipe'), ('sock', 'sock')):
        for data in (False, True):
            for full in (False, True):
                for sb in (True, False):
                    for db in (True, False):
                        for name in ('splice', 'splice nonblock', 'sendfile'):
                            sr, sw = make(sk)
                            dr, dw = make(dk)
                            if data:
                                os.write(sw, b'hello')
                            if full:
                                fill(dw)
                            os.set_blocking(sr, sb)
                            os.set_blocking(dw, db)
                            label = name, sk, dk, data, full, sb, db
                            if name == 'sendfile':
                                call(label, os.sendfile, dw, sr, None, 5)
                            else:
                                call(label, os.splice, sr, dw, 5, flags=os.SPLICE_F_NONBLOCK if name != 'splice' else 0)
                            close(sr, sw, dr, dw)
    for kind in ('pipe', 'sock'):
        for full in (False, True):
            for blocking in (True, False):
                r, w = make(kind)
                if full:
                    fill(w)
                os.set_blocking(w, blocking)
                call(('splice file', kind, full, blocking), os.splice, f, w, 5, offset_src=0)
                call(('sendfile file', kind, full, blocking), os.sendfile, w, f, 0, 5)
                call(('copy_file_range', kind, full, blocking), os.copy_file_range, f, w, 5, offset_src=0)
                close(r, w)
        for blocking in (True, False):
            r, w = make(kind)
            os.set_blocking(r, blocking)
            call(('splice to file', kind, blocking), os.splice, r, f, 5)
            call(('sendfile to file', kind, blocking), os.sendfile, f, r, None, 5)
            close(w)
            call(('splice at the end', kind, blocking), os.splice, r, f, 5)
            close(r)
    r, w = os.pipe()
    event = os.eventfd(0)
    call('splice eventfd', os.splice, event, w, 8)
    call('sendfile eventfd', os.sendfile, w, event, None, 8)
    call('splice to the read end', os.splice, r, r, 8)
    call('splice from the write end', os.splice, w, w, 8)
    call('sendfile to the read end', os.sendfile, r, f, 0, 8)
    close(r, w, event)
signal.signal(signal.SIGALRM, old)
`)
}
