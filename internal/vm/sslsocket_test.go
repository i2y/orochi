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
