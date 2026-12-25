//go:build (darwin || linux) && !orochi_nossl

package vm

// Differential tests of _ssl over real sockets: socket pairs and localhost
// TCP connections only.

import (
	"fmt"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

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

// The engine of a client writes its ClientHello and then waits for the
// ServerHello. When it does both after a pass of the pump sent the output
// there was, the pass sends the ClientHello before it reads the socket: a
// pass that read first waited for the answer to bytes that were not sent,
// so that both sides of a threaded handshake waited in recv for good, or
// until their timeout. The hook holds the ClientHello of each handshake
// until the first pass of its client's pump has sent the output there was,
// and that pass until the engine waits for the ServerHello.
func TestSSLSocketHandshakeOutputAfterFlushSameAsCPython(t *testing.T) {
	type client struct {
		once    sync.Once
		flushed chan struct{}
		wrote   atomic.Bool
	}
	var mu sync.Mutex
	clients := map[*sslEngine]*client{}
	clientOf := func(e *sslEngine) *client {
		mu.Lock()
		defer mu.Unlock()
		c := clients[e]
		if c == nil {
			c = &client{flushed: make(chan struct{})}
			clients[e] = c
		}
		return c
	}
	var raced atomic.Int32
	hook := func(where string, e *sslEngine) {
		if e.serverSide {
			return
		}
		c := clientOf(e)
		switch where {
		case "write":
			if c.wrote.Swap(true) {
				return
			}
			select {
			case <-c.flushed:
			case <-time.After(10 * time.Second):
			}
		case "read":
			c.once.Do(func() {
				close(c.flushed)
				for deadline := time.Now().Add(10 * time.Second); !e.inputUnchanged() && time.Now().Before(deadline); {
					time.Sleep(100 * time.Microsecond)
				}
				if e.inputUnchanged() && sslBIOLen(e.transport.outbio) != 0 {
					raced.Add(1)
				}
			})
		}
	}
	sslTestHookPump.Store(&hook)
	defer sslTestHookPump.Store(nil)
	checkSameAsCPython(t, sslSocketTestPrelude+`
for version in (ssl.TLSVersion.TLSv1_3, ssl.TLSVersion.TLSv1_2):
    cs, ss = socket_pair(version)
    # A pass that reads first waits for the ServerHello until this timeout.
    cs.settimeout(5)
    ss.settimeout(5)
    print(version.name, 'handshake', threaded_handshake(cs, ss))
    cs.sendall(b'ping')
    print(version.name, ss.recv(4))
    cs.close()
    ss.close()
`)
	if n := raced.Load(); n != 2 {
		t.Errorf("%d of 2 handshakes had the ClientHello written after the first pass sent the output", n)
	}
}

// sslTestHandshakeComplete reports whether the handshake of e is over.
func sslTestHandshakeComplete(e *sslEngine) bool {
	e.stateMu.Lock()
	defer e.stateMu.Unlock()
	return e.state.HandshakeComplete
}

// A read goes on while another thread writes, also when the record of the
// write comes into the outgoing BIO after the pass of the read has looked for
// output to send: the record is the writer's to send, and the read does not
// wait for room in the socket for it. The peer may read nothing before this
// side has read, and then there is never room: both waited for good, or until
// their timeout. Here the socket is full from the start, and the peer sends
// its record once the writer is about to put its own into the BIO, which the
// hook holds back until the read has looked.
func TestSSLSocketReadDuringWriteToFullSocketSameAsCPython(t *testing.T) {
	const limit = 10 * time.Second
	type pair struct{ writing, looked chan struct{} }
	var mu sync.Mutex
	var current *pair // that of client, the newest one
	var client *sslEngine
	pairOf := func(e *sslEngine) *pair {
		mu.Lock()
		defer mu.Unlock()
		if !e.serverSide && e != client {
			client = e
			current = &pair{writing: make(chan struct{}), looked: make(chan struct{})}
		}
		return current
	}
	closed := func(c chan struct{}) bool {
		select {
		case <-c:
			return true
		default:
			return false
		}
	}
	wait := func(c chan struct{}) {
		select {
		case <-c:
		case <-time.After(limit):
		}
	}
	var raced atomic.Int32
	hook := func(where string, e *sslEngine) {
		p := pairOf(e)
		if !sslTestHandshakeComplete(e) {
			return
		}
		switch {
		case where == "write" && e.serverSide:
			wait(p.writing)
		case where == "write":
			if !closed(p.writing) {
				close(p.writing)
				wait(p.looked)
			}
		case !e.serverSide && closed(p.writing) && !closed(p.looked) && !e.inputUnchanged():
			// A pass that does not read the socket, as the engine has
			// something to read already.
			close(p.looked)
			for deadline := time.Now().Add(limit); sslBIOLen(e.transport.outbio) == 0 && time.Now().Before(deadline); {
				time.Sleep(100 * time.Microsecond)
			}
			if sslBIOLen(e.transport.outbio) != 0 {
				raced.Add(1)
			}
		}
	}
	sslTestHookPump.Store(&hook)
	defer sslTestHookPump.Store(nil)
	checkSameAsCPython(t, sslSocketTestPrelude+`
import time
for version in (ssl.TLSVersion.TLSv1_3, ssl.TLSVersion.TLSv1_2):
    cs, ss = socket_pair(version)
    print(version.name, 'handshake', threaded_handshake(cs, ss))
    # Bytes that the peer never takes for records fill the socket.
    cs.setblocking(False)
    try:
        while True: os.write(cs.fileno(), bytes(4096))
    except BlockingIOError: pass
    cs.settimeout(30)
    results = {}
    def call(name, f):
        try: results[name] = f()
        except Exception as e: results[name] = type(e).__name__, str(e)
    reader = threading.Thread(target=call, args=('read', lambda: cs.recv(5)), daemon=True)
    writer = threading.Thread(target=call, args=('write', lambda: cs.sendall(b'z' * 10)), daemon=True)
    reader.start()
    writer.start()
    ss.sendall(b'hello')
    reader.join(5)
    print(version.name, 'reader alive', reader.is_alive(), 'writer alive', writer.is_alive(), results)
    ss.setblocking(False)
    while reader.is_alive() or writer.is_alive():
        try: os.read(ss.fileno(), 65536)
        except BlockingIOError: time.sleep(0.001)
    print(version.name, sorted(results.items()))
    cs.close()
    ss.close()
`)
	if n := raced.Load(); n != 2 {
		t.Errorf("%d of 2 reads had the writer's record in the BIO after they looked for output", n)
	}
}

// A large write returns when its records are in the socket, also when the
// goroutine that writes them puts them into the outgoing BIO and ends right
// after a pass of the pump has found that BIO empty: a write that returned
// then left them there, and the peer waited for them until this side used
// the connection again. The hook holds the goroutine back until the first
// pass has looked, and that pass until the operation has finished.
func TestSSLSocketWriteEndsAfterFlushSameAsCPython(t *testing.T) {
	type client struct {
		once   sync.Once
		looked chan struct{}
	}
	var clients sync.Map // *sslEngine to *client
	var raced atomic.Int32
	hook := func(where string, e *sslEngine) {
		if e.serverSide || !sslTestHandshakeComplete(e) {
			return
		}
		v, _ := clients.LoadOrStore(e, &client{looked: make(chan struct{})})
		c := v.(*client)
		if where == "write" {
			select {
			case <-c.looked:
			case <-time.After(10 * time.Second):
			}
			return
		}
		e.output.mu.Lock()
		op := e.output.op
		e.output.mu.Unlock()
		if op == nil {
			return // not a pass of a write
		}
		c.once.Do(func() {
			close(c.looked)
			select {
			case <-op.done:
				if sslBIOLen(e.transport.outbio) != 0 {
					raced.Add(1)
				}
			case <-time.After(10 * time.Second):
			}
		})
	}
	sslTestHookPump.Store(&hook)
	defer sslTestHookPump.Store(nil)
	checkSameAsCPython(t, sslSocketTestPrelude+`
for version in (ssl.TLSVersion.TLSv1_3, ssl.TLSVersion.TLSv1_2):
    cs, ss = socket_pair(version)
    print(version.name, 'handshake', threaded_handshake(cs, ss))
    cs.settimeout(10)
    ss.settimeout(3)
    got = []
    def read():
        n = 0
        try:
            while n < 100000: n += len(ss.recv(65536))
        except Exception as e: got.append((type(e).__name__, str(e)))
        got.append(n)
    t = threading.Thread(target=read)
    t.start()
    cs.sendall(b'x' * 100000)
    t.join()
    print(version.name, got)
    cs.close()
    ss.close()
`)
	if n := raced.Load(); n != 2 {
		t.Errorf("%d of 2 writes ended after the first pass looked for output", n)
	}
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
	requireRefOpenSSL(t, 3, 2, "the record layer was rewritten (OpenSSL 3.0 waits for the body of the first record)")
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

// Signals interrupt the pump's socket calls (EINTR): Go's preemption signal
// (SIGURG) or a process signal that the kernel delivers to the thread
// polling the socket. The hook makes each poll() of the pump wait 2 ms and
// fail with EINTR, as a stream of signals does, and every other send() and
// recv() of each socket fail with EINTR at once (of each: with one count for
// both sockets, a client and a server whose pumps loop in step can each get
// only the calls that fail, so that neither reads what the other sent). As
// _ssl.c does over OpenSSL's socket BIO
// (PEP 475), the pump runs the signal handlers, ends the call with the
// exception of one that raises, and otherwise waits again for the time that
// is left of the socket's timeout. CPython, which the hook does not touch,
// gets the signal of the second part in its poll() for real.
func TestSSLSocketEINTRSameAsCPython(t *testing.T) {
	var sends, recvs atomic.Int64
	// Dumps of the goroutines of the TLS code during orochi's run, which
	// starts with the hook's first call (CPython never calls it), for the
	// log of a failure: where a pump or an engine waits shows in them.
	var dumpMu sync.Mutex
	var dumps []string
	var startDumps sync.Once
	stopDumps := make(chan struct{})
	dumping := func() {
		for i := 1; i <= 6; i++ {
			select {
			case <-stopDumps:
				return
			case <-time.After(3 * time.Second):
			}
			buf := make([]byte, 1<<20)
			buf = buf[:runtime.Stack(buf, true)]
			dumpMu.Lock()
			dumps = append(dumps, fmt.Sprintf("after %d s:\n%s", 3*i, sslGoroutines(string(buf))))
			dumpMu.Unlock()
		}
	}
	var callsMu sync.Mutex
	calls := map[string]int{}
	hook := func(call string, fd int) bool {
		startDumps.Do(func() { go dumping() })
		switch call {
		case "poll":
			time.Sleep(2 * time.Millisecond)
			return true
		case "send":
			sends.Add(1)
		case "recv":
			recvs.Add(1)
		default:
			return false
		}
		callsMu.Lock()
		defer callsMu.Unlock()
		key := fmt.Sprint(call, fd)
		calls[key]++
		return calls[key]%2 == 1
	}
	sslTestHookEINTR.Store(&hook)
	defer sslTestHookEINTR.Store(nil)
	checkSameAsCPython(t, sslSocketTestPrelude+`
import time, signal
def nb_call(sock, f):
    while True:
        try:
            return f()
        except ssl.SSLWantReadError:
            select.select([sock], [], [], 5)
        except ssl.SSLWantWriteError:
            select.select([], [sock], [], 5)

def transfer(mode, timeout):
    cs, ss = socket_pair()
    ss.settimeout(10)
    cs.settimeout(timeout)
    report = []
    # The times of the steps, which a failure prints.
    t0 = time.monotonic()
    steps = []
    def step(name):
        steps.append((name, round(time.monotonic() - t0, 2)))
    def server():
        try:
            ss.do_handshake()
            step('server handshake')
            got = 0
            while got < 300000:
                d = ss.recv(65536)
                if not d:
                    break
                got += len(d)
            step('server received')
            ss.sendall(b's' * 200000)
            report.append(got)
        except Exception as e:
            step('server failed')
            report.append((type(e).__name__, str(e)))
            # Unblock the client at once instead of hanging the test.
            socket.socket.shutdown(ss, socket.SHUT_RDWR)
    t = threading.Thread(target=server)
    t.start()
    try:
        if timeout == 0:
            nb_call(cs, cs.do_handshake)
            data = b'c' * 300000
            sent = 0
            while sent < len(data):
                sent += nb_call(cs, lambda: cs.send(data[sent:]))
            got = 0
            while got < 200000:
                got += len(nb_call(cs, lambda: cs.recv(65536)))
        else:
            cs.do_handshake()
            step('client handshake')
            cs.sendall(b'c' * 300000)
            step('client sent')
            got = 0
            while got < 200000:
                d = cs.recv(65536)
                if not d:
                    break
                got += len(d)
        print(mode, 'client got', got, cs.version())
    except Exception as e:
        step('client failed')
        print(mode, 'client', type(e).__name__, e)
        socket.socket.shutdown(cs, socket.SHUT_RDWR)
    t.join(30)
    print(mode, 'server got', report)
    if any(name.endswith('failed') for name, _ in steps):
        print(mode, 'steps', steps)
    cs.close()
    ss.close()

for mode, timeout in (('blocking', None), ('timeout', 10.0), ('nonblocking', 0.0)):
    transfer(mode, timeout)

# A signal while recv() waits on a socket with a timeout: its handler runs
# then, and the recv goes on; a handler that raises ends the recv.
cs, ss = socket_pair()
print('handshake', threaded_handshake(cs, ss))
cs.settimeout(10)
def later():
    time.sleep(0.3)
    os.kill(os.getpid(), signal.SIGUSR1)
    time.sleep(0.4)
    ss.sendall(b'data')
hits = []
signal.signal(signal.SIGUSR1, lambda *a: hits.append(time.monotonic()))
th = threading.Thread(target=later)
th.start()
t0 = time.monotonic()
print('recv', cs.recv(10), 'handler ran', len(hits), 'while waiting', bool(hits) and hits[0] - t0 < 0.6)
th.join()
class Boom(Exception):
    pass
def boom(*a):
    raise Boom('boom')
signal.signal(signal.SIGUSR1, boom)
th = threading.Thread(target=later)
th.start()
try:
    print('recv', cs.recv(10))
except Boom as e:
    print('recv raised', type(e).__name__, e)
th.join()
signal.signal(signal.SIGUSR1, signal.SIG_IGN)
print('then recv', cs.recv(10))
# The timeout counts from the start of the call, whatever interrupts it.
cs.settimeout(0.5)
t0 = time.monotonic()
try:
    cs.recv(10)
except Exception as e:
    print('idle recv', type(e).__name__, e, 0.4 < time.monotonic() - t0 < 5)
cs.close()
ss.close()
`)
	close(stopDumps)
	if sends.Load() == 0 || recvs.Load() == 0 {
		t.Errorf("the hook saw %d sends and %d recvs", sends.Load(), recvs.Load())
	}
	if t.Failed() {
		dumpMu.Lock()
		for _, d := range dumps {
			t.Logf("the goroutines of the TLS code %s", d)
		}
		dumpMu.Unlock()
	}
}

// sslGoroutines keeps the goroutines of a dump of all of them that run
// the TLS code, each in its first 40 lines.
func sslGoroutines(dump string) string {
	var b strings.Builder
	for _, g := range strings.Split(dump, "\n\n") {
		if !strings.Contains(g, "/internal/vm.ssl") && !strings.Contains(g, "/internal/vm.(*ssl") && !strings.Contains(g, "crypto/tls.") {
			continue
		}
		lines := strings.Split(g, "\n")
		if len(lines) > 40 {
			lines = append(lines[:40], "\t...")
		}
		b.WriteString(strings.Join(lines, "\n"))
		b.WriteString("\n\n")
	}
	return b.String()
}

// An SSL_write during the handshake takes no data (ssl3_write_bytes runs
// the handshake first), so the call that retries it writes its own. The
// write operation, which can go on after its call returns, never reads the
// caller's buffer then: it wrote the bytes the buffer held when the
// handshake ended, which the caller had changed after the first call.
func TestSSLWriteRetryDuringHandshakeSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslSocketTestPrelude+`
# SSL_write in init runs the handshake and takes no data: the call that
# retries it after SSLWantReadError writes its own data, here not the
# buffer the first call had, which its caller changed meanwhile.
for version in (ssl.TLSVersion.TLSv1_2, ssl.TLSVersion.TLSv1_3):
    cs, ss = socket_pair(version)
    cs.setblocking(False)
    got = []
    def server():
        try:
            ss.do_handshake()
            got.append(ss.recv(100))
        except Exception as e:
            got.append((type(e).__name__, str(e)))
    first = bytearray(b'a' * 10)
    try:
        print('send', cs.send(first))
    except ssl.SSLWantReadError:
        print('send wants read')
    first[:] = b'x' * 10
    # The server begins only now: a server that answers while the first
    # call still runs lets that call end the handshake and send its data.
    t = threading.Thread(target=server)
    t.start()
    for i in range(100):
        select.select([cs], [], [], 5)
        try:
            print('send', cs.send(b'b' * 10))
            break
        except ssl.SSLWantReadError:
            pass
    t.join(10)
    print(version.name, 'server got', got)
    cs.close()
    ss.close()

# The same over memory BIOs: the server's flight completes the client's
# handshake before the retry, which still writes its own data.
for version in (ssl.TLSVersion.TLSv1_2, ssl.TLSVersion.TLSv1_3):
    cc, sc = sock_contexts()
    cc.minimum_version = cc.maximum_version = version
    sc.minimum_version = sc.maximum_version = version
    ci, co, si, so = ssl.MemoryBIO(), ssl.MemoryBIO(), ssl.MemoryBIO(), ssl.MemoryBIO()
    c = cc.wrap_bio(ci, co, server_hostname='localhost')
    s = sc.wrap_bio(si, so, server_side=True)
    first = bytearray(b'a' * 10)
    try:
        print('write', c.write(first))
    except ssl.SSLWantReadError:
        print('write wants read')
    first[:] = b'x' * 10
    sent = None
    for i in range(20):
        if co.pending:
            si.write(co.read())
        try:
            s.do_handshake()
        except ssl.SSLWantReadError:
            pass
        if so.pending:
            ci.write(so.read())
        if sent is None:
            try:
                sent = c.write(b'b' * 10)
                print('write', sent)
            except ssl.SSLWantReadError:
                pass
        if sent is not None and not co.pending:
            break
    try:
        print(version.name, 'server read', s.read(100))
    except Exception as e:
        print(version.name, 'server read', type(e).__name__, e)
`)
}

// SSL_read that times out says "The read operation timed out" also when it
// waited to send, as _ssl.c's read loop does: here SSL_read in init, whose
// ClientHello a full socket cannot take.
func TestSSLSocketTimeoutNamesTheCallSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslSocketTestPrelude+`
# SSL_read and SSL_write that time out say which call timed out, whatever
# they waited for: here a read, write or handshake in init, whose
# ClientHello the full socket cannot take.
for what in ('recv', 'send', 'do_handshake', 'read then send'):
    cc, sc = sock_contexts()
    a, b = socket.socketpair()
    a.setblocking(False)
    try:
        while True:
            a.send(b'x' * 65536)
    except BlockingIOError:
        pass
    cs = cc.wrap_socket(a, server_hostname='localhost', do_handshake_on_connect=False)
    cs.settimeout(0.3)
    try:
        if what == 'recv':
            cs.recv(10)
        elif what == 'send':
            cs.send(b'data')
        elif what == 'do_handshake':
            cs.do_handshake()
        else:
            try:
                cs.recv(10)
            except TimeoutError as e:
                print(what, 'recv', e)
            cs.send(b'data')
    except Exception as e:
        print(what, type(e).__name__, e)
    cs.close()
    b.close()
`)
}
