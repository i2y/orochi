//go:build darwin || linux

package vm

import "testing"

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
