//go:build darwin || linux

package vm

import "testing"

// recv after one that got all that it asked for: more of the same, less, one
// byte, nothing yet, the end, flags, and a signal while it waits.
func TestSocketRecvAfterFullSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import errno, signal, socket, threading, time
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
signal.signal(signal.SIGALRM, lambda *x: a.sendall(b'handler')); signal.setitimer(signal.ITIMER_REAL, .05); print(show(b.recv, N))
print(full(a, b))
def handler(*x): raise KeyError('handler')
signal.signal(signal.SIGALRM, handler); signal.setitimer(signal.ITIMER_REAL, .05); print(show(b.recv, N))
a.sendall(b'on'); print(show(b.recv, N))
print(full(a, b)); b.close(); print(show(b.recv, N))
`)
}
