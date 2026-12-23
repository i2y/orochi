//go:build (darwin || linux) && !orochi_nossl

package vm

import "testing"

// Reads of a socket whose records come in parts: without blocking, with a
// timeout that ends in the middle of a record, and with a signal there.
func TestSSLSocketReadOfPartsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslSocketTestPrelude+`
import signal, threading, time
def through(version):
    # The server writes to BIOs, and the test passes its records on in parts.
    si, so = ssl.MemoryBIO(), ssl.MemoryBIO()
    ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER); ctx.load_cert_chain(os.path.join(base, 'keycert3.pem'))
    ctx.minimum_version = ctx.maximum_version = version
    s = ctx.wrap_bio(si, so, server_side=True)
    raw, a = socket.socketpair()
    cc = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT); cc.check_hostname = False; cc.verify_mode = ssl.CERT_NONE
    c = cc.wrap_socket(a, do_handshake_on_connect=False); c.setblocking(False); raw.setblocking(False)
    done = 0
    while done < 2:
        done = 0
        for f in (c.do_handshake, s.do_handshake):
            try: f(); done += 1
            except ssl.SSLWantReadError: pass
        try: si.write(raw.recv(65536))
        except BlockingIOError: pass
        if so.pending: raw.send(so.read())
    return s, so, raw, c
def show(f, *args):
    try: return f(*args)
    except Exception as e: return type(e).__name__, str(e)
for version in (ssl.TLSVersion.TLSv1_3, ssl.TLSVersion.TLSv1_2):
    s, so, raw, c = through(version)
    print(version.name, show(c.recv, 10))
    s.write(b'hello'); w = so.read()
    for i in range(0, len(w) - 1, 4): raw.send(w[i:min(i + 4, len(w) - 1)]); r = show(c.recv, 10)
    print(r, c.pending()); raw.send(w[-1:]); print(show(c.recv, 2), c.pending(), show(c.recv, 10), show(c.recv, 10))
    c.settimeout(.05)
    s.write(b'again'); w = so.read(); raw.send(w[:9])
    print(show(c.recv, 10), show(c.recv, 10)); raw.send(w[9:]); print(show(c.recv, 10))
    # The rest comes from a signal handler while a blocking recv waits.
    c.settimeout(None)
    s.write(b'signal'); w = so.read(); raw.send(w[:3])
    signal.signal(signal.SIGALRM, lambda *a: raw.send(w[3:]))
    signal.setitimer(signal.ITIMER_REAL, .05); print(show(c.recv, 10))
    s.write(b'raise'); w = so.read(); raw.send(w[:7])
    def handler(*a): raise KeyError('handler')
    signal.signal(signal.SIGALRM, handler)
    signal.setitimer(signal.ITIMER_REAL, .05); print(show(c.recv, 10))
    raw.send(w[7:]); m = bytearray(8); print(show(c.recv_into, m), m)
    # Large and small records by turns, and the end behind the last one.
    data = b''.join(bytes([i]) * (40000 if i % 3 else 10) for i in range(9)); got = bytearray()
    def send():
        for i in range(9): s.write(bytes([i]) * (40000 if i % 3 else 10))
        try: s.unwrap()
        except ssl.SSLWantReadError: pass
        raw.setblocking(True); raw.sendall(so.read())
    t = threading.Thread(target=send); t.start()
    while d := c.recv(100000): got += d
    t.join(); print(got == data, show(c.recv, 5), type(show(c.unwrap)).__name__)
    raw.close(); c.close()
`)
}
