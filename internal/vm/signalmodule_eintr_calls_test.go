//go:build darwin || linux

package vm

import (
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// TestSignalInterruptsBusyCalls checks the calls that wait in the kernel
// although their descriptor was ready: another process took what there was,
// or there was less room than the call needs (intr_call).
func TestSignalInterruptsBusyCalls(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", eintrPrelude+"python = "+pyStr(cpytest.Command(t).Path)+`
import os, socket, subprocess, tempfile
def drain(fd):
    n = 0
    os.set_blocking(fd, False)
    try:
        while data := os.read(fd, 1 << 16):
            n += len(data)
    except BlockingIOError:
        pass
    os.set_blocking(fd, True)
    return n

r, w = os.pipe()
big = [b'x' * 1000, b'y' * (1 << 20)]
size = sum(map(len, big))
raising('writev', os.writev, w, big, ready=lambda: not writable(w))
print(0 < drain(r) < size)
counting('writev', lambda: 0 < os.writev(w, big) < size)
print(0 < drain(r) < size)

one, two = socket.socketpair()
with tempfile.TemporaryFile() as f:
    f.write(b'z' * (1 << 22))
    f.flush()
    def sendfile():
        # Sends until a call does not end by itself.
        sent = 0
        while sent < 1 << 22:
            sent += os.sendfile(one.fileno(), f.fileno(), sent, (1 << 22) - sent)
    raising('sendfile', sendfile, ready=lambda: not writable(one))
print(0 < drain(two.fileno()) < 1 << 22)

# Two more readers of a pipe, and two more servers of a socket, which take
# what the main thread waits for.
other = '''
import os, socket, sys
fd = int(sys.argv[1])
print('ready', flush=True)
if sys.argv[2] == 'read':
    while os.read(fd, 1) != b'q':
        pass
else:
    s = socket.socket(fileno=fd)
    while s.accept()[0].recv(1) != b'q':
        pass
'''
def others(fd, what):
    procs = [subprocess.Popen([python, '-S', '-c', other, str(fd), what], pass_fds=[fd], stdout=subprocess.PIPE) for _ in range(2)]
    for p in procs:
        p.stdout.readline()
    return procs
def feed(send, times):
    for i in range(times):
        send(b'a')
        time.sleep(0.1 / times)
def stop(procs, send):
    for p in procs:
        while p.poll() is None:
            send(b'q')
            time.sleep(0.01)
def forever(f, *args):
    while True:
        f(*args)
def contended(label, send, f, *args, times=200):
    results = set()
    for i in range(5):
        th = threading.Thread(target=feed, args=(send, times))
        th.start()
        # Once nothing more is sent, the call that waits does not end.
        alarms(boom, ready=lambda: not th.is_alive())
        try:
            begin()
            forever(f, *args)
        except Alarm as e:
            results.add(str(e))
        no_alarms()
        th.join()
    print(label, results, flush=True)
procs = others(r, 'read')
contended('read', lambda b: os.write(w, b), os.read, r, 1)
contended('readv', lambda b: os.write(w, b), os.readv, r, [bytearray(1)])
stop(procs, lambda b: os.write(w, b))
server = socket.create_server(('127.0.0.1', 0), backlog=128)
def connect(b):
    with socket.create_connection(server.getsockname()) as c:
        c.send(b)
procs = others(server.fileno(), 'accept')
# Each connection takes a port of the machine for a while.
contended('accept', connect, lambda: server.accept()[0].close(), times=100)
stop(procs, connect)

if hasattr(os, 'eventfd'):
    # Ready for writing, with room for 3.
    e = os.eventfd(5)
    os.eventfd_write(e, 2**64 - 2 - 5 - 3)
    raising('eventfd_write', os.eventfd_write, e, 10)
    print(os.eventfd_read(e))
`)
}

// TestSignalLockfDeadlock checks that the kernel knows that os.lockf waits:
// of two processes that wait for each other's locks, the second fails with
// EDEADLK. That is the other one, which goes on once this thread is in its
// call, or this one when it has not yet come to the system call.
func TestSignalLockfDeadlock(t *testing.T) {
	checkChildSameAsCPython(t, "python = "+pyStr(cpytest.Command(t).Path)+`
import errno, os, subprocess, sys, tempfile, threading, time
other = '''
import errno, os, sys
fd = os.open(sys.argv[1], os.O_RDWR)
os.lseek(fd, 1, 0)
os.lockf(fd, os.F_LOCK, 1)
print('ready', flush=True)
sys.stdin.readline()
os.lseek(fd, 0, 0)
try:
    os.lockf(fd, os.F_LOCK, 1)
    print('locked')
except OSError as e:
    print(errno.errorcode[e.errno])
'''
with tempfile.TemporaryDirectory() as d:
    path = os.path.join(d, 'lock')
    with open(path, 'wb') as f:
        f.write(b'ab')
    fd = os.open(path, os.O_RDWR)
    os.lockf(fd, os.F_LOCK, 1)
    p = subprocess.Popen([python, '-S', '-c', other, path], stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True)
    print(p.stdout.readline())
    os.lseek(fd, 1, 0)
    def lock():
        try:
            os.lockf(fd, os.F_LOCK, 1)
            result = 'locked'
        except OSError as e:
            result = errno.errorcode[e.errno]
        os.close(fd)
        return result
    main = threading.get_ident()
    def go():
        frame = None
        while frame is None or frame.f_code is not lock.__code__ or frame.f_lineno != frame.f_code.co_firstlineno + 2:
            time.sleep(0.001)
            frame = sys._current_frames()[main]
        p.stdin.write('go\n')
        p.stdin.flush()
    t = threading.Thread(target=go)
    t.start()
    result = lock()
    t.join()
    print(sorted([result, p.communicate()[0].strip()]))
`)
}
