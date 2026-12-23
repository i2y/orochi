package vm

import "testing"

// TestByteArrayTakesItsMemory: a bytearray that hands its memory to the bytes
// of take_bytes (asyncio's StreamReader does that with each piece that it
// reads) and the bytes have nothing in common afterwards.
func TestByteArrayTakesItsMemory(t *testing.T) {
	checkSameAsCPython(t, `
import random, zlib
rnd = random.Random(5)
def data(n): return rnd.randbytes(n)
def digest(b): return len(b), zlib.crc32(b)

for n in (0, 1, 2, 511, 512, 513, 1000, 4096, 70000, 262144):
    b = bytearray()
    first = data(n)
    b.extend(first)
    print(n, b == first, b.__alloc__())
    taken = b.take_bytes()
    print(type(taken) is bytes, taken == first, taken is first, len(b), b.__alloc__())
    b.extend(b'x' * n)
    b += b'yy'
    print(taken == first, digest(b), b.__alloc__())
    m = memoryview(b)
    for f in (lambda: b.take_bytes(), lambda: b.extend(b'z' * 600)):
        try: f()
        except BufferError as e: print(e)
    m.release()
    part = b.take_bytes(n)
    b[:] = b'0' * len(b)
    print(digest(part), bytes(b))

# an empty one with an export, and one that is its own argument
b = bytearray(); m = memoryview(b)
try: b.extend(data(1000))
except BufferError as e: print(e)
m.release()
b.extend(data(1000)); b.extend(b); print(digest(b))

# many steps
b, model, kept = bytearray(), b'', []
for i in range(4000):
    op = rnd.randrange(9)
    n = rnd.choice((0, 1, 7, 300, 511, 512, 600, 3000, 9000))
    if op <= 2:
        x = data(n); b.extend(x); model += x
    elif op == 3:
        x = data(n); b += x; model += x
    elif op == 4:
        n = min(n, len(b)); x = b.take_bytes(n); assert x == model[:n]; model = model[n:]
        kept.append((x, digest(x)))
    elif op == 5:
        x = b.take_bytes(); assert x == model; model = b''
        kept.append((x, digest(x)))
    elif op == 6:
        del b[:n]; model = model[n:]
    elif op == 7 and b:
        k = rnd.randrange(len(b)); b[k] = 7; model = model[:k] + b'\x07' + model[k + 1:]
    elif op == 8:
        b.clear(); model = b''
        if n: b.append(1); model = b'\x01'
    assert b == model
    if i % 500 == 0: print(i, digest(b))
print(all(digest(x) == d for x, d in kept), len(kept), hash(sum(d[1] for x, d in kept)))
`)
}

// TestSocketRecvSharedMemory: recv gives the bytes that arrived, whatever
// earlier calls received, in threads too.
func TestSocketRecvSharedMemory(t *testing.T) {
	checkSameAsCPython(t, `
import socket, threading, zlib
def pair():
    a, b = socket.socketpair()
    return a, b
a, b = pair()
got = []
for i, n in enumerate((60000, 5, 1, 2000, 17, 1024, 1025)):
    x = bytes([65 + i]) * n
    t = threading.Thread(target=a.sendall, args=(x,))
    t.start()
    r = b''
    while len(r) < n:
        r += b.recv((262144, 65536, 1025, 262145, 1024, 200000)[i % 6])
    t.join()
    got.append((r, x))
    print(n, r == x, type(r) is bytes)
print(all(r == x for r, x in got))
b.setblocking(False)
for n in (0, 1, 1024, 1025, 262144, 262145):
    try: print(n, b.recv(n))
    except BlockingIOError as e: print(n, 'would block', e.errno == 35 or e.errno == 11)
b.setblocking(True)
a.sendall(b'peeked')
print(b.recv(100000, socket.MSG_PEEK), b.recv(100000), len(b.recv(0)))
b.settimeout(0.01)
try: b.recv(65536)
except TimeoutError as e: print(e)
b.settimeout(None)
a.close(); print(b.recv(65536), b.recv(262144)); b.close()

def echo(seed, out):
    a, b = pair()
    total = 0
    for i in range(200):
        x = bytes([seed, i]) * (1 + (i * 37 + seed) % 900)
        a.sendall(x)
        r = b''
        while len(r) < len(x): r += b.recv(65536)
        if r != x: out.append(('differs', seed, i))
        total = zlib.crc32(r, total)
    out.append((seed, total))
    a.close(); b.close()
out = []
ts = [threading.Thread(target=echo, args=(s, out)) for s in range(8)]
for t in ts: t.start()
for t in ts: t.join()
print(sorted(out))
`)
}
