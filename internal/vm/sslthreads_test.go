//go:build (darwin || linux) && !orochi_nossl

package vm

import "testing"

// Threads that share an SSLSocket or an SSLObject: what sendall() accepted arrives, recv() of a blocking socket waits for data, and a call without
// input returns although others wait too. (CPython's own result depends on the timing of the threads, so the output is checked here.)
func TestSSLThreadsShareObject(t *testing.T) {
	stdout, stderr, status := runOrochi(`import ssl, socket, threading, os, sys
CERT = os.environ.get('CERT') or '../../third_party/cpython-src/Lib/test/certdata/keycert.pem'
srv = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER); srv.load_cert_chain(CERT)
cli = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT); cli.check_hostname = False; cli.verify_mode = ssl.CERT_NONE
def run(size, count, threads=4):
    a, b = socket.socketpair()
    received = bytearray()
    def server():
        with srv.wrap_socket(b, server_side=True) as s:
            while data := s.recv(65536): received.extend(data)
    t = threading.Thread(target=server); t.start()
    s = cli.wrap_socket(a)
    errors = []
    def writer(c):
        try:
            for _ in range(count): s.sendall(c * size)
        except Exception as e: errors.append(e)
    ts = [threading.Thread(target=writer, args=(bytes([65 + i]),)) for i in range(threads)]
    for x in ts: x.start()
    for x in ts: x.join()
    s.shutdown(socket.SHUT_WR); t.join(); s.close()
    print(size, [received.count(65 + i) - size * count for i in range(threads)], errors)
for size, count in ((1, 500), (100, 500), (5000, 100), (100000, 10)): run(size, count)
# Threads that read the same socket: the data goes to one of them, and none of them sees SSLWantReadError.
def read(threads):
    a, b = socket.socketpair()
    def server():
        with srv.wrap_socket(b, server_side=True) as s:
            for i in range(2000): s.sendall(b'%04d' % i)
    t = threading.Thread(target=server); t.start()
    s = cli.wrap_socket(a, suppress_ragged_eofs=True)
    got, errors = [], []
    def reader():
        try:
            while data := s.recv(4): got.append(data)
        except Exception as e: errors.append(e)
    ts = [threading.Thread(target=reader) for _ in range(threads)]
    for x in ts: x.start()
    for x in ts: x.join()
    t.join(); s.close()
    print(sorted(got) == [b'%04d' % i for i in range(2000)], errors)
read(1); read(4)
# Threads that use an SSLObject without input: each of them returns.
def memory():
    o = cli.wrap_bio(ssl.MemoryBIO(), ssl.MemoryBIO())
    def use(f):
        for _ in range(300):
            try: f()
            except ssl.SSLWantReadError: pass
    ts = [threading.Thread(target=use, args=(f,), daemon=True) for f in (o.do_handshake, lambda: o.write(b'x'), o.do_handshake, lambda: o.write(b'y'))]
    for x in ts: x.start()
    for x in ts: x.join(20)
    print([x.is_alive() for x in ts])
memory()
`)
	want := "1 [0, 0, 0, 0] []\n100 [0, 0, 0, 0] []\n5000 [0, 0, 0, 0] []\n100000 [0, 0, 0, 0] []\nTrue []\nTrue []\n[False, False, False, False]\n"
	if stdout != want || status != 0 {
		t.Errorf("status %d\n%s\n%s", status, stdout, stderr)
	}
}
