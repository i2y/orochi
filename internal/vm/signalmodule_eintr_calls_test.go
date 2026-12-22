//go:build darwin || linux

package vm

import (
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// TestSignalInterruptsBusyCalls checks the calls that wait in the kernel
// although their descriptor was ready, as another process took what there
// was (intr_call).
func TestSignalInterruptsBusyCalls(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", eintrPrelude+"python = "+pyStr(cpytest.Command(t).Path)+`
import os, socket, subprocess
r, w = os.pipe()
# Two more readers of a pipe, and two more servers of a socket, which take
# what the main thread waits for.
other = '''
import os, socket, sys
fd = int(sys.argv[1])
if sys.argv[2] == 'read':
    while os.read(fd, 1) != b'q':
        pass
else:
    s = socket.socket(fileno=fd)
    while s.accept()[0].recv(1) != b'q':
        pass
'''
def others(fd, what):
    return [subprocess.Popen([python, '-S', '-c', other, str(fd), what], pass_fds=[fd]) for _ in range(2)]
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
        signal.signal(signal.SIGALRM, boom)
        armed[0] = 0
        signal.setitimer(signal.ITIMER_REAL, 0.5)
        try:
            forever(f, *args)
        except Alarm as e:
            results.add(str(e))
        th.join()
    signal.signal(signal.SIGALRM, signal.SIG_DFL)
    print(label, results, flush=True)
procs = others(r, 'read')
contended('read', lambda b: os.write(w, b), os.read, r, 1)
stop(procs, lambda b: os.write(w, b))
server = socket.create_server(('127.0.0.1', 0), backlog=128)
def connect(b):
    with socket.create_connection(server.getsockname()) as c:
        c.send(b)
procs = others(server.fileno(), 'accept')
# Each connection takes a port of the machine for a while.
contended('accept', connect, lambda: server.accept()[0].close(), times=100)
stop(procs, connect)
`)
}
