//go:build darwin || linux

package vm

import (
	"strconv"
	"testing"
)

// TestPosixFileWaits compares the calls that wait for a descriptor or a
// lock when a signal comes: the exception of the handler ends them, and
// when the handler raises none they go on, or fail with EINTR.
func TestPosixFileWaits(t *testing.T) {
	checkSameAsCPython(t, `
import fcntl, os, signal, struct, subprocess, sys, tempfile
PYTHON = `+strconv.Quote(cpython(t))+`
class Handled(Exception):
    pass
def wait(label, call):
    for raises in (True, False):
        calls = []
        # Each alarm is set by the one before, and none comes after the last:
        # one from a timer with an interval could come in the finally below.
        def handler(signum, frame):
            calls.append(signum)
            if raises or len(calls) == 3:
                raise Handled
            signal.setitimer(signal.ITIMER_REAL, 0.05)
        signal.signal(signal.SIGALRM, handler)
        signal.setitimer(signal.ITIMER_REAL, 0.05)
        try:
            result = call()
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
fcntl.lockf(fd, fcntl.LOCK_EX)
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
        wait('fcntl.lockf', lambda: fcntl.lockf(fd, fcntl.LOCK_SH, 2, 1))
        other = os.open(name + '2', os.O_RDWR)
        wait('flock', lambda: fcntl.flock(other, fcntl.LOCK_EX))
        lock = struct.pack('qqihh', 0, 1, 0, fcntl.F_WRLCK, 0) if sys.platform == 'darwin' else struct.pack('hhqqi4x', fcntl.F_WRLCK, 0, 0, 1, 0)
        wait('fcntl.fcntl', lambda: fcntl.fcntl(fd, fcntl.F_SETLKW, lock))
        wait('read', lambda: os.read(r, 3))
        wait('write', lambda: os.write(fw, b'x' * 300))
    finally:
        signal.signal(signal.SIGALRM, old)
        child.communicate(b'\n')
    # The locks of the child are free now.
    print(fcntl.fcntl(fd, fcntl.F_SETLKW, lock) == lock, fcntl.lockf(fd, fcntl.LOCK_EX), fcntl.flock(other, fcntl.LOCK_EX), fcntl.flock(other, fcntl.LOCK_SH))
    for x in (fd, other, r, w, fr, fw):
        os.close(x)
`)
}

// TestPosixFileFailsAtOnce compares the reads and writes of the thread that
// handles signals with descriptors that are never ready for them: they fail
// at once and do not wait.
func TestPosixFileFailsAtOnce(t *testing.T) {
	checkSameAsCPython(t, `
import os, signal, socket
class Waits(Exception):
    pass
def handler(signum, frame):
    raise Waits
old = signal.signal(signal.SIGALRM, handler)
def show(label, call, *args):
    signal.setitimer(signal.ITIMER_REAL, 2)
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
    show(label + ' readinto', os.readinto, readable, bytearray(1))
    show(label + ' write', os.write, writable, b'x')
signal.signal(signal.SIGALRM, old)
for x in (r, w, fr, fw):
    os.close(x)
stream.close()
listening.close()
`)
}
