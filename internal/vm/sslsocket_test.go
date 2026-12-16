//go:build (darwin || linux) && !orochi_nossl

package vm

// Differential tests of _ssl over real sockets: socket pairs and localhost
// TCP connections only.

import "testing"

// A reader thread blocked in recv() while the main thread sends, against an
// echo server (GH-137583's shape). Each side's records must reach the socket
// once and in order; a reader that also sent the writer's records corrupted
// the stream with bad_record_mac.
func TestSSLSocketReaderThreadAndWriterSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslSocketTestPrelude+`
import time
def run(version, total, chunk):
    cs, ss = socket_pair(version)
    print('handshake', threaded_handshake(cs, ss))
    ss.settimeout(10)  # a broken stream fails the echo side instead of hanging
    errors = []
    def fail(who, e, sock):
        errors.append((who, type(e).__name__))
        # Unblock the other threads at once instead of hanging the test.
        try: socket.socket.shutdown(sock, socket.SHUT_RDWR)
        except OSError: pass
    def echo():
        try:
            while True:
                d = ss.recv(65536)
                if not d:
                    break
                ss.sendall(d)
        except Exception as e:
            fail('echo', e, ss)
    got = []
    def reader():
        n = 0
        try:
            while n < total:
                d = cs.recv(65536)
                if not d:
                    break
                n += len(d)
        except Exception as e:
            fail('reader', e, cs)
        got.append(n)
    te = threading.Thread(target=echo, daemon=True)
    tr = threading.Thread(target=reader, daemon=True)
    te.start(); tr.start()
    time.sleep(0.05)  # the reader is parked in recv()
    try:
        for i in range(0, total, chunk):
            cs.sendall(b'z' * chunk)
    except Exception as e:
        fail('writer', e, cs)
    tr.join(30)
    print(version.name, 'reader alive', tr.is_alive(), 'got', got, 'errors', errors)
    cs.close()
    te.join(30)
    print(version.name, 'echo alive', te.is_alive())
    ss.close()
for version in (ssl.TLSVersion.TLSv1_3, ssl.TLSVersion.TLSv1_2):
    run(version, 1000000, 50000)
    run(version, 20000, 10)
`)
}

// A read or write that times out leaves the connection as it was: its
// version, cipher and peer certificate stay, and a write that timed out
// completes when it is retried.
func TestSSLSocketTimeoutKeepsStateSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslSocketTestPrelude+`
import threading
for version in (ssl.TLSVersion.TLSv1_3, ssl.TLSVersion.TLSv1_2):
    cs, ss = socket_pair(version)
    print('handshake', threaded_handshake(cs, ss))
    def describe(label):
        print(label, cs.version(), cs.cipher()[1], len(cs.getpeercert(True)), cs.session_reused)
    describe('before')
    cs.settimeout(0.2)
    show('recv', lambda: cs.recv(10))
    describe('after recv timeout')
    total = 0
    chunk = b'x' * 65536
    try:
        while True:
            total += cs.send(chunk)
    except Exception as e:
        print('send', type(e).__name__, str(e))
    describe('after send timeout')
    got = []
    def drain():
        ss.settimeout(10)
        n = 0
        while n < total + len(chunk):
            n += len(ss.recv(65536))
        got.append(n)
        ss.sendall(b'pong')
    reader = threading.Thread(target=drain)
    reader.start()
    cs.settimeout(10)
    print('retry', cs.send(chunk))
    reader.join()
    print('received', got == [total + len(chunk)], cs.recv(4))
    describe('after')
    cs.close(); ss.close()
`)
}

// SSL_read does not send the records of an SSL_write that timed out or
// would block: OpenSSL keeps them for the retry of the write. So a read
// after a write timed out returns what the peer sent, and the retried
// write sends the rest.
func TestSSLSocketReadAfterWriteTimeoutSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslSocketTestPrelude+`
import threading, time
for version in (ssl.TLSVersion.TLSv1_3, ssl.TLSVersion.TLSv1_2):
    for blocking in (True, False):
        cs, ss = socket_pair(version)
        threaded_handshake(cs, ss)
        cs.settimeout(0.2)
        chunk = b'x' * 65536
        total = 0
        try:
            while True:
                total += cs.send(chunk)
        except Exception as e:
            print(version.name, blocking, 'send', type(e).__name__, str(e))
        ss.sendall(b'pong')
        if not blocking:
            cs.setblocking(False)
            time.sleep(0.1)
        show('recv', lambda: cs.recv(4))
        got = []
        def drain():
            ss.settimeout(10)
            n = 0
            while n < total + len(chunk):
                n += len(ss.recv(65536))
            got.append(n)
        reader = threading.Thread(target=drain)
        reader.start()
        cs.settimeout(10)
        print('retry', cs.send(chunk))
        reader.join()
        print('received', got == [total + len(chunk)])
        cs.close(); ss.close()
`)
}

// OpenSSL checks the header of the first record before it reads the body,
// so a peer that does not speak TLS, such as a server sending a plaintext
// banner or a client sending an HTTP request, fails the handshake at once,
// with the reason of tls_default_validate_record_header, whether the
// record comes from a socket or a memory BIO.
func TestSSLFirstRecordHeaderSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslSocketTestPrelude+`
import time
def records(data):
    out = []
    while len(data) >= 5:
        n = 5 + (data[3] << 8 | data[4])
        out.append(data[:n])
        data = data[n:]
    return out
def sent_after(b, skip):
    # What the side under test sent, less its first 'skip' records.
    b.settimeout(5)
    data = b''
    while True:
        try:
            d = b.recv(65536)
        except OSError:
            break
        if not d:
            break
        data += d
    return [r.hex() for r in records(data)[skip:]]
cc, sc = sock_contexts()
for banner in [b'220 smtp.example.com ESMTP ready\r\n', b'HTTP/1.1 400 Bad Request\r\n\r\n',
               b'\x16\x02\x00\x00\x05hello', b'\x17\x03\x03\x00\x02hi', b'\x16\x03\x03\x40\x01']:
    a, b = socket.socketpair()
    b.sendall(banner)
    a.settimeout(3)
    cs = cc.wrap_socket(a, server_hostname='localhost', do_handshake_on_connect=False)
    t0 = time.monotonic()
    try:
        cs.do_handshake()
        r = 'OK'
    except (ssl.SSLError, OSError) as e:
        r = '%s %s' % (type(e).__name__, getattr(e, 'reason', e))
    fast = time.monotonic() - t0 < 2
    cs.close()
    print('client', banner[:5], r, fast, sent_after(b, 1))
    b.close()
for request in [b'GET / HTTP/1.1\r\nHost: x\r\n\r\n', b'CONNECT x:443 HTTP/1.1\r\n\r\n', b'PUT /x HTTP/1.1\r\n\r\n',
                b'hello world\r\n', b'\x16\x03\x01\x40\x01', b'\x14\x03\x01\x00\x01\x01']:
    a, b = socket.socketpair()
    b.sendall(request)
    a.settimeout(3)
    ss = sc.wrap_socket(a, server_side=True, do_handshake_on_connect=False)
    t0 = time.monotonic()
    try:
        ss.do_handshake()
        r = 'OK'
    except (ssl.SSLError, OSError) as e:
        r = '%s %s' % (type(e).__name__, getattr(e, 'reason', e))
    fast = time.monotonic() - t0 < 2
    ss.close()
    print('server', request[:5], r, fast, sent_after(b, 0))
    b.close()
# A memory BIO that receives the header a few bytes at a time.
inc, out = ssl.MemoryBIO(), ssl.MemoryBIO()
obj = cc.wrap_bio(inc, out, server_hostname='localhost')
for chunk in [b'', b'22', b'0 s']:
    inc.write(chunk)
    try:
        obj.do_handshake()
        print('bio OK')
    except ssl.SSLError as e:
        print('bio', repr(chunk), type(e).__name__, e.reason)
`)
}
