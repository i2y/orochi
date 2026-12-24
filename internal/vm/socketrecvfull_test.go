//go:build darwin || linux

package vm

import "testing"

// signalledPrelude has signalled(do, f, *args), the call f(*args) of the main
// thread with signals while it waits: the handler of the first one calls do.
const signalledPrelude = `
import signal, sys, threading, time
def call(f, *args):
    return f(*args)
def inside():
    # Whether the main thread is in the line of call: other threads run there only while f waits.
    frame = sys._current_frames()[threading.main_thread().ident]
    return frame.f_code is call.__code__ and frame.f_lineno == frame.f_code.co_firstlineno + 1
def signalled(do, f, *args):
    ran = []
    def handler(*x):
        if not ran:
            ran.append(1)
            do()
    def send():
        # Again until the handler has run: a signal right before the system call does not end its wait.
        while not ran:
            if inside(): signal.pthread_kill(threading.main_thread().ident, signal.SIGALRM)
            time.sleep(.001)
    signal.signal(signal.SIGALRM, handler)
    sender = threading.Thread(target=send); sender.start()
    try: return call(f, *args)
    finally: sender.join()
`

// recv after one that got all that it asked for: more of the same, less, one
// byte, nothing yet, the end, flags, and a signal while it waits.
func TestSocketRecvAfterFullSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, signalledPrelude+`
import errno, socket
N = 65536
def pair():
    a, b = socket.socketpair()
    for s in (a, b):
        s.setsockopt(socket.SOL_SOCKET, socket.SO_SNDBUF, 400000); s.setsockopt(socket.SOL_SOCKET, socket.SO_RCVBUF, 400000)
    return a, b
def show(f, *args):
    try: r = f(*args)
    except Exception as e: return type(e).__name__, str(e)
    return (len(r), r[:3], r[-3:], hash(r) == hash(bytes(bytearray(r)))) if isinstance(r, bytes) else r
def full(a, b, k=2):
    for i in range(k):
        a.sendall(bytes([i]) * N)
        r = b''
        while len(r) < N: r += b.recv(N - len(r))
    a.sendall(b'f' * N); return len(b.recv(N))
for size in (N, N - 1, N - N // 8, N - N // 8 - 1, N // 2, 1000, 2, 1, N):
    a, b = pair(); a.sendall(b'a' * N + b'b' * N); print(show(b.recv, N), show(b.recv, N))
    a.sendall(bytes(range(256)) * (size // 256) + b'xyz'[:size % 256] if size % 256 < 4 else b'q' * size)
    r = b.recv(N); print(size, show(lambda: r), type(r).__name__)
    a.sendall(b'then'); print(show(b.recv, N)); a.close(); print(show(b.recv, N), show(b.recv, N)); b.close()
# Bytes of a full recv stay what they are when the next ones come.
a, b = pair(); kept = []
for i in range(12):
    a.sendall(bytes([i]) * N); kept.append(b.recv(N))
print([k == bytes([i]) * N for i, k in enumerate(kept)])
# The end behind a full piece.
a.sendall(b'z' * N); a.close(); print(show(b.recv, N), show(b.recv, N), show(b.recv, N)); b.close()
# Flags.
a, b = pair(); print(full(a, b)); a.sendall(b'peek' + b'k' * N)
print(show(b.recv, N, socket.MSG_PEEK), show(b.recv, N, socket.MSG_PEEK), show(b.recv, N), show(b.recv, N))
print(full(a, b))
def later(): time.sleep(.05); a.sendall(b'2' * 30000); time.sleep(.05); a.sendall(b'3' * (N - 30000))
t = threading.Thread(target=later); t.start(); print(show(b.recv, N, socket.MSG_WAITALL)); t.join()
# Without blocking, with a timeout, and sizes that are no buffer.
print(full(a, b)); b.setblocking(False)
print(show(b.recv, N), show(b.recv, N), show(b.recv, -1), show(b.recv, 0)); a.sendall(b'more'); print(show(b.recv, N))
print(full(a, b)); b.settimeout(.02); print(show(b.recv, N), show(b.recv, N)); a.sendall(b'after'); print(show(b.recv, N))
# A signal while recv waits: its handler writes, or raises.
b.settimeout(None); print(full(a, b))
print(show(signalled, lambda: a.sendall(b'handler'), b.recv, N))
print(full(a, b))
def fails(): raise KeyError('handler')
print(show(signalled, fails, b.recv, N))
a.sendall(b'on'); print(show(b.recv, N))
print(full(a, b)); b.close(); print(show(b.recv, N))
`)
}
