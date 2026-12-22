//go:build !orochi_nossl

package vm

// Differential tests of _ssl over SSLObject and MemoryBIO. The programs use
// only localhost-independent memory transport and the certificates of
// CPython's test suite. Outputs avoid the implementation-dependent cipher
// ordering of crypto/tls and OpenSSL.

import (
	"crypto/tls"
	"runtime"
	"testing"
	"time"
)

const sslTestCertbase = "../../third_party/cpython-src/Lib/test/certdata"

const sslMemoryTestPrelude = `import ssl, os, gc, weakref
base = '../../third_party/cpython-src/Lib/test/certdata'
def contexts(version=None):
    sc = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    sc.load_cert_chain(os.path.join(base, 'keycert3.pem'))
    cc = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
    cc.check_hostname = False
    cc.verify_mode = ssl.CERT_NONE
    if version is not None:
        sc.minimum_version = sc.maximum_version = version
        cc.minimum_version = cc.maximum_version = version
    return cc, sc

def pair(version=None):
    cc, sc = contexts(version)
    ci, co, si, so = ssl.MemoryBIO(), ssl.MemoryBIO(), ssl.MemoryBIO(), ssl.MemoryBIO()
    c = cc.wrap_bio(ci, co, server_side=False, server_hostname='localhost')
    s = sc.wrap_bio(si, so, server_side=True)
    return c, s, ci, co, si, so

def pump(c, s, ci, co, si, so):
    cdone = sdone = False
    for step in range(200):
        for obj, outp, other, isclient in ((c, co, si, True), (s, so, ci, False)):
            if (isclient and not cdone) or (not isclient and not sdone):
                try:
                    obj.do_handshake()
                    if isclient: cdone = True
                    else: sdone = True
                except ssl.SSLWantReadError:
                    pass
            if outp.pending:
                other.write(outp.read(outp.pending))
        if cdone and sdone:
            return True
    return False

def show(label, f):
    try:
        print(label, 'OK', repr(f()))
    except Exception as e:
        print(label, 'EXC', type(e).__name__, str(e), repr(e.args))
`

func TestSSLMemoryBIOArgsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `import ssl
def show(label, f):
    try:
        print(label, 'OK', repr(f()))
    except Exception as e:
        print(label, 'EXC', type(e).__name__, str(e), repr(e.args))
show('ctor1', lambda: ssl.MemoryBIO(1))
show('ctorkw', lambda: ssl.MemoryBIO(x=1))
b = ssl.MemoryBIO()
for label, f in [
    ('readnone', lambda: b.read(None)),
    ('readstr', lambda: b.read('x')),
    ('readneg', lambda: b.read(-1)),
    ('read0', lambda: b.read(0)),
    ('readbig', lambda: b.read(2**70)),
    ('writeint', lambda: b.write(1)),
    ('writestr', lambda: b.write('x')),
    ('writebytes', lambda: b.write(b'x')),
    ('writemvslice', lambda: (lambda bb: (bb.write(memoryview(bytearray(b'abc'))[:2]), bb.pending, bb.read(10)))(ssl.MemoryBIO())),
    ('readafter', lambda: b.read(10)),
    ('eofwrite', lambda: (b.write_eof(), b.write(b'x'))),
    ('eofread', lambda: b.read(1)),
]:
    show(label, f)
print('final', b.pending, b.eof)
`)
}

func TestSSLObjectPreHandshakeSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslMemoryTestPrelude+`
c, s, ci, co, si, so = pair()
show('read0', lambda: c.read(0))
show('readneg', lambda: c.read(-1))
show('readbuf0', lambda: c.read(0, bytearray()))
show('readstr', lambda: c.read('x'))
show('readnonebuf', lambda: c.read(1, None))
show('writeempty', lambda: c.write(b''))
show('cipher', lambda: c.cipher())
show('version', lambda: c.version())
show('pending', lambda: c.pending())
show('compression', lambda: c.compression())
show('alpn', lambda: c.selected_alpn_protocol())
show('cb', lambda: c.get_channel_binding())
show('cbwrong', lambda: c.get_channel_binding('x'))
show('peer', lambda: c.getpeercert())
show('peerbin', lambda: c.getpeercert(True))
show('vchain', lambda: c.get_verified_chain())
show('shared', lambda: c.shared_ciphers())
print('sessiontype', type(c.session).__name__)
show('sessreuse', lambda: c.session_reused)
print('ctxsame', c.context is c.context)
show('owner', lambda: c.owner)
`)
}

func TestSSLMemoryHandshakeDataSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslMemoryTestPrelude+`
c, s, ci, co, si, so = pair(ssl.TLSVersion.TLSv1_2)
print('handshake', pump(c, s, ci, co, si, so))
print('meta', c.version(), s.version(), c.server_side, s.server_side, c.server_hostname, s.server_hostname)
print('peerkeys', sorted(c.getpeercert()), len(c.getpeercert(True)))
print('chains', len(c.get_verified_chain()), len(c.get_unverified_chain()), len(s.get_verified_chain()), len(s.get_unverified_chain()))
print('write', c.write(b'hello'))
si.write(co.read(co.pending))
print('beforefeed-pending', s.pending())
print('read2', s.read(2), s.pending())
print('readrest', s.read(10), s.pending())
print('writeback', s.write(b'xy'))
ci.write(so.read(so.pending))
buf = bytearray(b'ZZZZZ')
print('readbuf', c.read(5, buf), buf)
`)
}

func TestSSLMemoryReadSizeChangesSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslMemoryTestPrelude+`
c, s, ci, co, si, so = pair()
print('handshake', pump(c, s, ci, co, si, so))
c.write(b'hello')
try:
    s.read(5)
except Exception as e:
    print('first', type(e).__name__)
si.write(co.read(co.pending))
print('second2', s.read(2), s.pending())
print('third', s.read(10), s.pending())
`)
}

func TestSSLMemoryShutdownAndEOFSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslMemoryTestPrelude+`
c, s, ci, co, si, so = pair()
print('handshake', pump(c, s, ci, co, si, so))
for obj, outp, other, label in ((c, co, si, 'c'), (s, so, ci, 's')):
    for i in range(3):
        try:
            r = obj.unwrap()
            print(label, 'unwrap', i, r)
            break
        except ssl.SSLWantReadError:
            print(label, 'want', i)
        if outp.pending:
            other.write(outp.read(outp.pending))
# A clean close makes subsequent reads SSLZeroReturnError.
for obj, label in ((c, 'c'), (s, 's')):
    try:
        obj.read(1)
    except Exception as e:
        print(label, 'read', type(e).__name__, str(e), repr(e.args))
# A ragged EOF is SSLEOFError.
c, s, ci, co, si, so = pair()
print('handshake2', pump(c, s, ci, co, si, so))
si.write_eof()
try:
    s.read(1)
except Exception as e:
    print('ragged', type(e).__name__, str(e), repr(e.args))
`)
}

// After SSL_shutdown sent close_notify, SSL_read still returns the peer's
// data, while SSL_shutdown fails on it with APPLICATION_DATA_AFTER_CLOSE_NOTIFY
// and leaves the connection failed (rec_layer_s3.c, ssl3_read_bytes).
func TestSSLMemoryDataAfterCloseNotifySameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslMemoryTestPrelude+`
def unwrapped():
    c, s, ci, co, si, so = pair()
    pump(c, s, ci, co, si, so)
    try:
        s.unwrap()
    except ssl.SSLWantReadError:
        pass
    ci.write(so.read())
    return c, s, ci, co, si, so

def unwrap_after_data():
    c, s, ci, co, si, so = unwrapped()
    c.write(b'trailing')
    si.write(co.read())
    return s.unwrap()
show('unwrap after data', unwrap_after_data)

def read_after_unwrap():
    c, s, ci, co, si, so = unwrapped()
    c.write(b'trailing')
    c.write(b'more')
    si.write(co.read())
    out = [s.read(100), s.read(100)]
    try:
        s.read(100)
    except ssl.SSLWantReadError:
        out.append('want')
    c.unwrap()
    si.write(co.read())
    try:
        s.read(100)
    except ssl.SSLZeroReturnError:
        out.append('zero')
    out.append(s.unwrap())
    return out
show('read after unwrap', read_after_unwrap)

def eof_during_unwrap():
    c, s, ci, co, si, so = unwrapped()
    si.write_eof()
    return s.unwrap()
show('eof during unwrap', eof_during_unwrap)

def unread_data():
    c, s, ci, co, si, so = pair()
    pump(c, s, ci, co, si, so)
    c.write(b'0123456789')
    si.write(co.read())
    print('partial', s.read(3))
    return s.unwrap()
show('unread data', unread_data)

c, s, ci, co, si, so = unwrapped()
c.write(b'trailing')
si.write(co.read())
show('fail', s.unwrap)
show('read after failure', lambda: s.read(10))
show('write after failure', lambda: s.write(b'x'))
show('unwrap after failure', s.unwrap)
show('handshake after failure', s.do_handshake)
`)
}

func TestSSLDecodeCertSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `import ssl, os
base = '../../third_party/cpython-src/Lib/test/certdata'
for name in ('keycert3.pem', 'allsans.pem', 'idnsans.pem', 'nosan.pem', 'nokia.pem'):
    try:
        print(name, repr(ssl._ssl._test_decode_cert(os.path.join(base, name))))
    except Exception as e:
        print(name, type(e).__name__, str(e))
`)
}

func TestSSLVerificationErrorSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslMemoryTestPrelude+`
cc, sc = contexts()
sc.load_verify_locations(os.path.join(base, 'pycacert.pem'))
cc.verify_mode = ssl.CERT_REQUIRED
cc.load_verify_locations(os.path.join(base, 'pycacert.pem'))
# keycert.pem is self-signed; keycert3 with a wrong hostname is a hostname error.
for cert, host in (('keycert.pem', 'localhost'), ('keycert3.pem', 'wronghost')):
    sc = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    sc.load_cert_chain(os.path.join(base, cert))
    cc = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
    cc.verify_mode = ssl.CERT_REQUIRED
    cc.load_verify_locations(os.path.join(base, 'pycacert.pem'))
    ci, co, si, so = ssl.MemoryBIO(), ssl.MemoryBIO(), ssl.MemoryBIO(), ssl.MemoryBIO()
    c = cc.wrap_bio(ci, co, server_side=False, server_hostname=host)
    s = sc.wrap_bio(si, so, server_side=True)
    ce = se = None
    for step in range(100):
        for obj, outp, other, isclient in ((c, co, si, True), (s, so, ci, False)):
            try:
                obj.do_handshake()
            except ssl.SSLWantReadError:
                pass
            except Exception as e:
                if isclient: ce = e
                else: se = e
            if outp.pending:
                try: other.write(outp.read(outp.pending))
                except Exception: pass
        if ce and se: break
    print(cert, type(ce).__name__, str(ce), ce.verify_code, repr(ce.verify_message), ce.library, ce.reason)
    print(cert, 'server', type(se).__name__)
`)
}

func TestSSLSessionAndGCsameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslMemoryTestPrelude+`
c, s, ci, co, si, so = pair()
print('handshake', pump(c, s, ci, co, si, so))
sess = c.session
print('session0', type(sess).__name__, len(sess.id), sess.has_ticket, sess.ticket_lifetime_hint, sess.timeout)
print('eqhash', sess == c.session, end=' ')
try:
    hash(sess)
except Exception as e:
    print(type(e).__name__, str(e))
c.write(b'x'); si.write(co.read(co.pending)); s.read(1)
s.write(b'y'); ci.write(so.read(so.pending)); c.read(1)
sess = c.session
print('session1', len(sess.id), sess.has_ticket, sess.ticket_lifetime_hint, sess.timeout)
obj = contexts()[0].wrap_bio(ssl.MemoryBIO(), ssl.MemoryBIO())
ref = weakref.ref(obj)
low = obj._sslobj
print('owner', low.owner is obj)
del obj
gc.collect()
print('weakowner', ref() is None, low.owner)
`)
}

func TestSSLWrapBIOArgsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `import ssl
cc = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
cc.check_hostname = False
cc.verify_mode = ssl.CERT_NONE
sc = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
def mb(): return ssl.MemoryBIO()
def show(label, f):
    try:
        r = f()
        print(label, 'OK', type(r).__name__)
    except Exception as e:
        print(label, 'EXC', type(e).__name__, str(e))
for label, f in [
 ('noargs', lambda: cc._wrap_bio()),
 ('one', lambda: cc._wrap_bio(mb())),
 ('two', lambda: cc._wrap_bio(mb(), mb())),
 ('five', lambda: cc._wrap_bio(mb(), mb(), False, 'x', None)),
 ('badin', lambda: cc._wrap_bio(None, mb(), False)),
 ('badout', lambda: cc._wrap_bio(mb(), None, False)),
 ('badside', lambda: cc._wrap_bio(mb(), mb(), 'x')),
 ('badhnint', lambda: cc._wrap_bio(mb(), mb(), False, 1)),
 ('hnbytes', lambda: cc._wrap_bio(mb(), mb(), False, b'x')),
 ('hnunicode', lambda: cc._wrap_bio(mb(), mb(), False, 'é')),
 ('emptyhn', lambda: cc._wrap_bio(mb(), mb(), False, '')),
 ('dothn', lambda: cc._wrap_bio(mb(), mb(), False, '.x')),
 ('dup', lambda: cc._wrap_bio(mb(), mb(), False, server_side=False)),
 ('badkw', lambda: cc._wrap_bio(mb(), mb(), False, z=1)),
 ('serverclientctx', lambda: cc._wrap_bio(mb(), mb(), True)),
 ('clientserverctx', lambda: sc._wrap_bio(mb(), mb(), False)),
]: show(label, f)
`)
}

const sslOneByteProgram = sslMemoryTestPrelude + `
def pump1(c, s, ci, co, si, so):
    cdone = sdone = False
    for step in range(20000):
        for obj, outp, other, isclient in ((c, co, si, True), (s, so, ci, False)):
            if (isclient and not cdone) or (not isclient and not sdone):
                try:
                    obj.do_handshake()
                    if isclient: cdone = True
                    else: sdone = True
                except ssl.SSLWantReadError:
                    pass
            if outp.pending:
                other.write(outp.read(1))
        if cdone and sdone and not co.pending and not so.pending:
            return True
    return False

def feed1(outp, other):
    while outp.pending:
        other.write(outp.read(1))

for version in (ssl.TLSVersion.TLSv1_2, ssl.TLSVersion.TLSv1_3):
    c, s, ci, co, si, so = pair(version)
    print('handshake', version, pump1(c, s, ci, co, si, so), c.version(), s.version())
    print('cwrite', c.write(b'client'))
    feed1(co, si)
    print('sread', s.read(6))
    print('swrite', s.write(b'server'))
    feed1(so, ci)
    print('cread', c.read(6))
`

func TestSSLEngineOneByteFeedingSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslOneByteProgram)
}

func sslTestGoroutines() int {
	runtime.GC()
	for i := 0; i < 20; i++ {
		runtime.Gosched()
		time.Sleep(time.Millisecond)
	}
	return runtime.NumGoroutine()
}

// checkSSLGoroutines waits until no more goroutines run than before, which
// takes a moment on a busy machine: one that is about to end still counts.
// There can be fewer, as one that an earlier test left behind can end too.
func checkSSLGoroutines(t *testing.T, before int) {
	t.Helper()
	after := sslTestGoroutines()
	for deadline := time.Now().Add(10 * time.Second); after > before && time.Now().Before(deadline); {
		after = sslTestGoroutines()
	}
	if after > before {
		buf := make([]byte, 1<<20)
		t.Fatalf("goroutines before=%d after=%d\n%s", before, after, buf[:runtime.Stack(buf, true)])
	}
}

func TestSSLEngineLeavesNoGoroutine(t *testing.T) {
	// The first embedded interpreter can create long-lived runtime service
	// goroutines. Warm that baseline up, then measure complete handshakes.
	_, _, status := runOrochi("import ssl\n")
	if status != 0 {
		t.Fatalf("ssl import status %d", status)
	}
	before := sslTestGoroutines()
	out, errout, status := runOrochi(sslOneByteProgram + "\n" + sslSocketTestPrelude + `
cs, ss = socket_pair()
print('sockhandshake', threaded_handshake(cs, ss))
cs.write(b'x')
print('sockread', ss.read(1))
cs.close(); ss.close()
`)
	if status != 0 {
		t.Fatalf("status %d\nstdout:\n%s\nstderr:\n%s", status, out, errout)
	}
	checkSSLGoroutines(t, before)
}

// A server's handshake that reads the ClientHello while no call waits for
// it (written to the incoming BIO after do_handshake returned
// SSLWantReadError) asks for its sni_callback on the Python thread of the
// next call. When the SSL object is dropped instead, its cleanup closes the
// transport, and the handshake's goroutine must end rather than wait for
// the callback's answer.
func TestSSLSNIRequestOfDroppedObjectLeavesNoGoroutine(t *testing.T) {
	_, _, status := runOrochi("import ssl\n")
	if status != 0 {
		t.Fatalf("ssl import status %d", status)
	}
	before := sslTestGoroutines()
	out, errout, status := runOrochi(sslMemoryTestPrelude + `
import time
calls = []
def run():
    cc, sc = contexts()
    sc.sni_callback = lambda sslobj, name, ctx: calls.append(name)
    ci, co, si, so = ssl.MemoryBIO(), ssl.MemoryBIO(), ssl.MemoryBIO(), ssl.MemoryBIO()
    c = cc.wrap_bio(ci, co, server_hostname='localhost')
    s = sc.wrap_bio(si, so, server_side=True)
    for obj in (c, s):
        try:
            obj.do_handshake()
        except ssl.SSLWantReadError:
            pass
    si.write(co.read())
    time.sleep(0.2)
for i in range(3):
    run()
gc.collect()
print('callbacks', calls)
`)
	if status != 0 || out != "callbacks []\n" {
		t.Fatalf("status %d\nstdout:\n%s\nstderr:\n%s", status, out, errout)
	}
	checkSSLGoroutines(t, before)
}

const sslSocketTestPrelude = `import ssl, socket, os, threading, select
base = '../../third_party/cpython-src/Lib/test/certdata'
def sock_contexts():
    sc = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    sc.load_cert_chain(os.path.join(base, 'keycert3.pem'))
    cc = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
    cc.check_hostname = False
    cc.verify_mode = ssl.CERT_NONE
    return cc, sc

def socket_pair(make_version=None):
    cc, sc = sock_contexts()
    if make_version is not None:
        cc.minimum_version = cc.maximum_version = make_version
        sc.minimum_version = sc.maximum_version = make_version
    a, b = socket.socketpair()
    ss = sc.wrap_socket(b, server_side=True, do_handshake_on_connect=False)
    cs = cc.wrap_socket(a, server_hostname='localhost', do_handshake_on_connect=False)
    return cs, ss

def threaded_handshake(cs, ss):
    errors = []
    def server():
        try: ss.do_handshake()
        except Exception as e: errors.append(('server', type(e).__name__, str(e)))
    t = threading.Thread(target=server)
    t.start()
    try: cs.do_handshake()
    except Exception as e: errors.append(('client', type(e).__name__, str(e)))
    t.join(2)
    return errors, t.is_alive()

def show(label, f):
    try: print(label, 'OK', repr(f()))
    except Exception as e: print(label, 'EXC', type(e).__name__, str(e), repr(e.args))
`

func TestSSLSocketBlockingSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslSocketTestPrelude+`
cs, ss = socket_pair(ssl.TLSVersion.TLSv1_2)
print('handshake', threaded_handshake(cs, ss))
show('cwrite', lambda: cs.write(b'hello'))
print('sread', ss.read(5))
show('swrite', lambda: ss.write(b'world'))
print('cread', cs.read(5))
print('meta', cs.version(), ss.version(), cs.server_side, ss.server_side, cs.server_hostname, ss.server_hostname, cs.pending(), ss.pending())
print('peerkeys', sorted(cs.getpeercert()), len(cs.getpeercert(True)))
cs.close(); ss.close()
`)
}

func TestSSLSocketNonblockingAndTimeoutsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslSocketTestPrelude+`
cc, sc = sock_contexts()
a, b = socket.socketpair(); a.setblocking(False); b.setblocking(False)
ss = sc.wrap_socket(b, server_side=True, do_handshake_on_connect=False)
cs = cc.wrap_socket(a, server_hostname='localhost', do_handshake_on_connect=False)
cd = sd = False; seq = []
for i in range(1000):
    for obj, label in ((cs, 'c'), (ss, 's')):
        if (label == 'c' and cd) or (label == 's' and sd): continue
        try:
            obj.do_handshake(); seq.append(label + 'done')
            cd = cd or label == 'c'; sd = sd or label == 's'
        except ssl.SSLWantReadError: seq.append(label + 'r')
        except ssl.SSLWantWriteError: seq.append(label + 'w')
    if cd and sd: break
    select.select([cs, ss], [cs, ss], [], 0.01)
print('nonblock', cd, sd, ''.join(x[1] for x in seq), len(seq))
cs.close(); ss.close()

cc, sc = sock_contexts()
a, b = socket.socketpair(); a.settimeout(0.05)
cs = cc.wrap_socket(a, server_hostname='localhost', do_handshake_on_connect=False)
show('handtimeout', lambda: cs.do_handshake())
cs.close(); b.close()

cs, ss = socket_pair()
print('setup', threaded_handshake(cs, ss))
cs.settimeout(0.05)
show('readtimeout', lambda: cs.read(1))
cs.close(); ss.close()
`)
}

func TestSSLSocketWriteWouldBlockSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslSocketTestPrelude+`
cs, ss = socket_pair()
print('setup', threaded_handshake(cs, ss))
cs.setsockopt(socket.SOL_SOCKET, socket.SO_SNDBUF, 4096)
ss.setsockopt(socket.SOL_SOCKET, socket.SO_RCVBUF, 4096)
cs.setblocking(False)
data = b'x' * 65536
try:
    cs.write(data)
    print('nonblocking-write', 'completed')
except Exception as e:
    print('nonblocking-write', type(e).__name__, str(e))
cs.close(); ss.close()

cs, ss = socket_pair()
print('setup2', threaded_handshake(cs, ss))
cs.setsockopt(socket.SOL_SOCKET, socket.SO_SNDBUF, 4096)
ss.setsockopt(socket.SOL_SOCKET, socket.SO_RCVBUF, 4096)
cs.settimeout(0.05)
try:
    cs.write(data)
    print('timeout-write', 'completed')
except Exception as e:
    print('timeout-write', type(e).__name__, str(e), repr(e.args))
cs.close(); ss.close()
`)
}

func TestSSLSocketShutdownCleartextSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslSocketTestPrelude+`
cs, ss = socket_pair()
print('setup', threaded_handshake(cs, ss))
out = []
def server_unwrap():
    r = ss.unwrap()
    out.append(('unwrap', r is ss, ss.recv(3)))
t = threading.Thread(target=server_unwrap)
t.start()
rc = cs.unwrap()
print('cunwrap', rc is cs)
print('clearsend', cs.send(b'abc'))
t.join(2)
print('serverout', out, t.is_alive())
cs.close(); ss.close()
`)
}

func TestSSLSocketRaggedEOFSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslSocketTestPrelude+`
for suppress in (True, False):
    cc, sc = sock_contexts()
    listener = socket.socket()
    listener.bind(('127.0.0.1', 0))
    listener.listen()
    def server():
        raw, _ = listener.accept()
        server_ssl = sc.wrap_socket(raw, server_side=True)
        server_ssl.close()
        listener.close()
    t = threading.Thread(target=server)
    t.start()
    cs = cc.wrap_socket(socket.create_connection(listener.getsockname()), server_hostname='localhost', suppress_ragged_eofs=suppress)
    t.join(2)
    try:
        print('ragged', suppress, repr(cs.read(1)))
    except Exception as e:
        print('ragged', suppress, type(e).__name__, str(e), repr(e.args))
    cs.close()
`)
}

// sslHandshakeTestPrelude runs memory-BIO handshakes that may fail, and
// reports each side's outcome.
const sslHandshakeTestPrelude = `import ssl, os
base = '../../third_party/cpython-src/Lib/test/certdata'
CA = os.path.join(base, 'pycacert.pem')
SIGNED = os.path.join(base, 'keycert3.pem')

def server_context(cert=SIGNED):
    sc = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    sc.load_cert_chain(cert)
    return sc

def client_context():
    cc = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
    cc.load_verify_locations(CA)
    return cc

def outcome(e, detail):
    if e is None:
        return 'OK'
    if detail:
        return '%s %s' % (type(e).__name__, getattr(e, 'reason', None))
    return type(e).__name__

def handshake(cc, sc, hostname='localhost', detail=(False, True), wrapped=None):
    ci, co, si, so = ssl.MemoryBIO(), ssl.MemoryBIO(), ssl.MemoryBIO(), ssl.MemoryBIO()
    c = cc.wrap_bio(ci, co, server_hostname=hostname)
    s = sc.wrap_bio(si, so, server_side=True)
    if wrapped is not None:
        wrapped(c, s)
    errs = {}
    done = set()
    for step in range(60):
        for name, obj, outp, other in (('client', c, co, si), ('server', s, so, ci)):
            if name not in done:
                try:
                    obj.do_handshake()
                    done.add(name)
                except ssl.SSLWantReadError:
                    pass
                except Exception as e:
                    errs[name] = e
                    done.add(name)
            if outp.pending:
                other.write(outp.read())
        if len(done) == 2:
            break
    if 'client' not in errs:
        # TLS 1.3: the client finishes first; the server's verdict on the
        # client's certificate arrives with the next read.
        try:
            c.read(1)
        except ssl.SSLWantReadError:
            pass
        except Exception as e:
            errs['client'] = e
    return (outcome(errs.get('client'), detail[0]), outcome(errs.get('server'), detail[1]),
            c.version() if not errs else None)
`

// The servername callback switches the connection to another context. As
// SSL_set_SSL_CTX, that takes the new context's certificate, verify store,
// cipher list and ALPN protocols, but the verify mode and the protocol
// versions stay those of the context the socket was wrapped with.
func TestSSLSNIContextSwitchKeepsPolicySameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslHandshakeTestPrelude+`
for version in (ssl.TLSVersion.TLSv1_3, ssl.TLSVersion.TLSv1_2):
    for a_mode, b_mode in ((ssl.CERT_REQUIRED, ssl.CERT_NONE), (ssl.CERT_NONE, ssl.CERT_REQUIRED)):
        a, b = server_context(), server_context()
        a.verify_mode, b.verify_mode = a_mode, b_mode
        a.load_verify_locations(CA); b.load_verify_locations(CA)
        a.sni_callback = lambda obj, name, ctx: setattr(obj, 'context', b)
        cc = client_context()
        cc.maximum_version = version
        print(version.name, a_mode.name, b_mode.name, handshake(cc, a))

# The protocol versions stay those of the first context.
a, b = server_context(), server_context()
a.minimum_version = ssl.TLSVersion.TLSv1_3
a.sni_callback = lambda obj, name, ctx: setattr(obj, 'context', b)
cc = client_context()
cc.maximum_version = ssl.TLSVersion.TLSv1_2
print('minimum_version', handshake(cc, a, detail=(False, False)))

# The certificate, cipher list and ALPN protocols are the new context's.
a, b = server_context(os.path.join(base, 'keycert.pem')), server_context()
b.set_ciphers('ECDHE+AESGCM')
b.set_alpn_protocols(['b-proto'])
a.set_alpn_protocols(['a-proto'])
a.sni_callback = lambda obj, name, ctx: setattr(obj, 'context', b)
for ciphers in ('ECDHE-RSA-AES128-GCM-SHA256', 'ECDHE-RSA-CHACHA20-POLY1305'):
    cc = client_context()
    cc.maximum_version = ssl.TLSVersion.TLSv1_2
    cc.set_ciphers(ciphers)
    cc.set_alpn_protocols(['a-proto', 'b-proto'])
    ci, co, si, so = ssl.MemoryBIO(), ssl.MemoryBIO(), ssl.MemoryBIO(), ssl.MemoryBIO()
    c = cc.wrap_bio(ci, co, server_hostname='localhost')
    s = a.wrap_bio(si, so, server_side=True)
    result = None
    for step in range(30):
        for obj, outp, other in ((c, co, si), (s, so, ci)):
            try:
                obj.do_handshake()
            except ssl.SSLWantReadError:
                pass
            except ssl.SSLError as e:
                result = type(e).__name__
                break
            if outp.pending:
                other.write(outp.read())
        if result:
            break
    print(ciphers, result or (c.cipher()[0], c.selected_alpn_protocol(), s.selected_alpn_protocol(),
          c.getpeercert()['subject'][-1]))
`)
}

// Any result of the servername callback but None fails the handshake,
// ALERT_DESCRIPTION_CLOSE_NOTIFY (0) and False included.
func TestSSLSNICallbackIntResultIsFatalSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslHandshakeTestPrelude+`
for result in (None, 0, False, ssl.ALERT_DESCRIPTION_CLOSE_NOTIFY, ssl.ALERT_DESCRIPTION_ACCESS_DENIED, 2**40):
    sc = server_context()
    sc.sni_callback = lambda obj, name, ctx, result=result: result
    print(repr(result), handshake(client_context(), sc))
`)
}

// The protocol versions a connection enables are those between the
// context's minimum and maximum versions that its OP_NO_* options leave,
// as ssl_get_min_max_version computes them, and the errors when there is
// no version in common or none at all are OpenSSL's.
func TestSSLProtocolVersionOptionsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslHandshakeTestPrelude+`
import warnings
warnings.simplefilter('ignore')
def configure(ctx, mods):
    for m in mods:
        if m == 'no12': ctx.options |= ssl.OP_NO_TLSv1_2
        elif m == 'no13': ctx.options |= ssl.OP_NO_TLSv1_3
        elif m.startswith('min='): ctx.minimum_version = getattr(ssl.TLSVersion, m[4:])
        elif m.startswith('max='): ctx.maximum_version = getattr(ssl.TLSVersion, m[4:])
# detail: whether to show the client's and the server's reasons. A server
# that receives the client's protocol_version alert as its first record
# reports UNEXPECTED_MESSAGE in OpenSSL and the alert in crypto/tls.
for cm, sm, detail in [
        ([], [], (True, True)),
        (['no13'], [], (True, True)),
        ([], ['no13'], (True, True)),
        (['no13'], ['no13'], (True, True)),
        (['no12'], ['max=TLSv1_2'], (True, True)),
        (['min=MINIMUM_SUPPORTED', 'no12'], ['max=TLSv1_2'], (True, True)),
        (['min=TLSv1', 'no12'], ['max=TLSv1_2'], (True, True)),
        (['min=TLSv1_1', 'no12'], ['max=TLSv1_2'], (True, True)),
        (['max=TLSv1_2'], ['min=MINIMUM_SUPPORTED', 'no12'], (True, True)),
        (['min=TLSv1_3'], ['max=TLSv1_2'], (True, True)),
        (['max=TLSv1_2'], ['min=TLSv1_3'], (True, True)),
        (['min=MAXIMUM_SUPPORTED'], [], (True, True)),
        (['no12', 'no13'], [], (True, False)),
        (['max=TLSv1_1'], [], (True, False)),
        (['max=MINIMUM_SUPPORTED'], [], (True, False)),
        (['min=TLSv1_3', 'no13'], [], (True, False)),
        ([], ['no12', 'no13'], (True, True)),
        ([], ['max=TLSv1_1'], (True, True))]:
    cc, sc = client_context(), server_context()
    configure(cc, cm)
    configure(sc, sm)
    print(cm, sm, handshake(cc, sc, detail=detail))
`)
}

// TestSSLInsecureSuitesNeverEnabled checks that no cipher rule, the
// default context's (_DEFAULT_CIPHERS) included, enables a suite of
// tls.InsecureCipherSuites, and that the catalog marks exactly those.
func TestSSLInsecureSuitesNeverEnabled(t *testing.T) {
	insecure := map[uint16]string{}
	for _, s := range tls.InsecureCipherSuites() {
		insecure[s.ID] = s.Name
	}
	for _, c := range sslCipherCatalog {
		if _, bad := insecure[c.id]; c.goName != "" && bad != c.insecure {
			t.Errorf("%s: insecure is %v, crypto/tls says %v", c.name, c.insecure, bad)
		}
	}
	for _, rule := range []string{
		"@SECLEVEL=2:ECDH+AESGCM:ECDH+CHACHA20:ECDH+AES:DHE+AES:!aNULL:!eNULL:!aDSS:!SHA1:!AESCCM",
		"DEFAULT", "ALL", "ALL:@SECLEVEL=0", "AES128-SHA:AES256-SHA:AES128-SHA256",
		"ECDHE-RSA-AES128-SHA256:ECDHE-ECDSA-AES128-SHA256", "AES128-GCM-SHA256:AES256-GCM-SHA384",
	} {
		ids := sslCipherSuiteIDs(rule)
		for _, id := range ids {
			if name, bad := insecure[id]; bad {
				t.Errorf("%q enables %s", rule, name)
			}
		}
		for _, c := range sslSelectCiphers(rule) {
			if c.insecure {
				t.Errorf("%q lists %s", rule, c.name)
			}
		}
	}
}

// set_ciphers builds the cipher list as ssl_create_cipher_list does, from
// OpenSSL's whole cipher table: the aliases and their classes, '+' that
// only moves selected ciphers, '-' that puts ciphers back first, '!',
// @STRENGTH, the separators, and a list that selects nothing replacing
// the old one. get_ciphers shows the ciphers crypto/tls implements
// securely, in OpenSSL's order (the others are never enabled: see
// TestSSLInsecureSuitesNeverEnabled).
func TestSSLSetCiphersRulesSameAsCPython(t *testing.T) {
	requireRefOpenSSL(t, 3, 2, "cipher strings came to take IANA names, and to be accepted when they select no TLS 1.2 cipher (OpenSSL 3.0 and 3.1: No cipher can be selected)")
	checkSameAsCPython(t, sslHandshakeTestPrelude+`
import random
GO = ['ECDHE-ECDSA-AES256-GCM-SHA384', 'ECDHE-RSA-AES256-GCM-SHA384', 'ECDHE-ECDSA-AES128-GCM-SHA256',
      'ECDHE-RSA-AES128-GCM-SHA256', 'ECDHE-ECDSA-CHACHA20-POLY1305', 'ECDHE-RSA-CHACHA20-POLY1305',
      'ECDHE-ECDSA-AES128-SHA', 'ECDHE-RSA-AES128-SHA', 'ECDHE-ECDSA-AES256-SHA', 'ECDHE-RSA-AES256-SHA']
def names(ctx):
    return [GO.index(c['name']) for c in ctx.get_ciphers()
            if c['protocol'] != 'TLSv1.3' and c['name'] in GO]
def check(rule):
    ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
    try:
        ctx.set_ciphers(rule)
        print(repr(rule), ctx.security_level, names(ctx))
    except ssl.SSLError as e:
        print(repr(rule), 'SSLError', e.args, ctx.security_level, names(ctx))
print('default', names(ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)))
for rule in """DEFAULT
ALL
HIGH
MEDIUM
LOW
FIPS
AES
AES128
AES256
AESGCM
CHACHA20
CBC
ECDHE
EECDH
ECDH
kEECDH
kECDHE
kEDH
EDH
DHE
kDHE
DH
aECDSA
ECDSA
RSA
aRSA
kRSA
SHA
SHA1
SHA256
SHA384
SSLv3
TLSv1
TLSv1.0
TLSv1.2
COMPLEMENTOFDEFAULT
COMPLEMENTOFALL
eNULL
NULL
aNULL
rsa
ARSA
ecdhe
ECDH+AESGCM
AESGCM+ECDH
RSA+AESGCM
aRSA+AESGCM
ECDHE+SHA256
kRSA+SHA1
HIGH+TLSv1.2
TLSv1+TLSv1.2
AES128+AES256
ECDHE-RSA-AES128-GCM-SHA256+AES256
ECDHE-RSA-AES128-GCM-SHA256+AES128
AES128-SHA:ECDHE-RSA-AES256-GCM-SHA384
HIGH:+AES128-SHA
AES128-SHA:+ECDHE-RSA-AES128-GCM-SHA256
AES128-SHA:ECDHE-RSA-AES128-GCM-SHA256:+AES128-SHA
HIGH:-ECDHE-RSA-AES128-GCM-SHA256:-AES256-SHA:HIGH
HIGH:-AES256-SHA:-ECDHE-RSA-AES128-GCM-SHA256:HIGH
HIGH:!AES128-SHA:AES128-SHA
AES128-SHA:AES256-SHA:@STRENGTH
ECDHE-RSA-AES128-GCM-SHA256:ECDHE-RSA-AES256-SHA:ECDHE-RSA-CHACHA20-POLY1305:@STRENGTH
HIGH:@STRENGTH
ALL:+kRSA
ALL:+SHA1:+AES128
ALL:+RSA
ALL:-RSA
ALL:!RSA
ALL:!SHA256
ALL:+AESGCM
AES128-SHA;AES256-SHA
AES128-SHA AES256-SHA
AES128-SHA,AES256-SHA
AES128-SHA:DEFAULT
DEFAULT:!kRSA
DEFAULT@SECLEVEL=1
DEFAULT:@STRENGTH
TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256
TLS_RSA_WITH_AES_128_CBC_SHA:TLS_ECDHE_RSA_WITH_AES_256_CBC_SHA
FOO:AES128-SHA
FOO
AES128-SHA:@STRENGTH:+AES256
@STRENGTH
@SECLEVEL=0:AES128-SHA
-ALL:AES128-SHA
!ALL:AES128-SHA
AES128-SHA:!ALL
+HIGH
ECDH+AES:+SHA1
ECDH+AESGCM:ECDH+CHACHA20:ECDH+AES:DHE+AES:!aNULL:!eNULL:!aDSS:!SHA1:!AESCCM
ECDH+AES:ECDH+AESGCM
AES:-AESGCM:AESGCM
HIGH:-AES256:+AES128:AES256
ECDHE:+aECDSA
ECDHE:+ECDSA:+AES256
ECDHE-ECDSA-AES128-SHA:ECDHE-RSA-AES128-SHA:+ECDHE-ECDSA-AES128-SHA""".splitlines():
    check(rule)
tokens = ['ALL', 'HIGH', 'MEDIUM', 'FIPS', 'AES', 'AES128', 'AES256', 'AESGCM', 'AESCCM', 'AESCCM8', 'CHACHA20', 'CBC',
          'ECDHE', 'EECDH', 'ECDH', 'kECDHE', 'kRSA', 'RSA', 'aRSA', 'aECDSA', 'ECDSA', 'DHE', 'kDHE', 'EDH', 'aNULL', 'eNULL',
          'NULL', 'PSK', 'kPSK', 'SRP', 'CAMELLIA', 'ARIA', 'SHA', 'SHA1', 'SHA256', 'SHA384', 'MD5', 'SSLv3', 'TLSv1',
          'TLSv1.0', 'TLSv1.2', 'COMPLEMENTOFDEFAULT', 'COMPLEMENTOFALL', 'DEFAULT', 'aDSS', 'ADH', 'AECDH',
          'ECDHE-RSA-AES128-GCM-SHA256', 'ECDHE-ECDSA-AES256-SHA', 'AES128-SHA', 'AES256-SHA', 'AES128-GCM-SHA256',
          'TLS_RSA_WITH_AES_256_CBC_SHA', 'ECDHE-RSA-CHACHA20-POLY1305', 'DHE-RSA-AES128-GCM-SHA256', 'bogus', 'aes']
ops = ['', '', '', '-', '+', '!']
seps = [':', ':', ':', ',', ' ', ';']
rnd = random.Random(475)
rules = []
for i in range(250):
    n = rnd.randint(1, 6)
    parts = []
    for j in range(n):
        r = rnd.random()
        if r < 0.06:
            parts.append('@STRENGTH')
            continue
        if r < 0.08:
            parts.append('@SECLEVEL=%d' % rnd.randint(0, 6))
            continue
        t = rnd.choice(tokens)
        if rnd.random() < 0.25:
            t += '+' + rnd.choice(tokens)
        parts.append(rnd.choice(ops) + t)
    s = parts[0]
    for p in parts[1:]:
        s += rnd.choice(seps) + p
    rules.append(s)
for rule in rules:
    check(rule)
# A list with no cipher crypto/tls implements still allows TLS 1.3.
cc = client_context()
cc.set_ciphers('DHE-RSA-AES128-GCM-SHA256')
print('DHE only', names(cc), handshake(cc, server_context()))
`)
}

// The keylog callback writes each secret to the keylog file of the
// context the SSL object has at that moment: one set or reset after the
// object was made, or the context an sni_callback switched to.
func TestSSLKeylogFollowsContextSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslHandshakeTestPrelude+`
import tempfile, shutil
d = tempfile.mkdtemp()
def path(name):
    return os.path.join(d, name)
def labels(name):
    if not os.path.exists(path(name)):
        return None
    with open(path(name)) as f:
        return [line.split()[0] for line in f]
def tls12(ctx):
    ctx.maximum_version = ssl.TLSVersion.TLSv1_2
    return ctx
# Reset after the object was made, before the handshake.
cc = tls12(client_context())
cc.keylog_filename = path('a')
def reset(c, s):
    cc.keylog_filename = None
print('reset', handshake(cc, server_context(), wrapped=reset), labels('a'))
# Set after the object was made.
cc = tls12(client_context())
def set_later(c, s):
    cc.keylog_filename = path('b')
print('set later', handshake(cc, server_context(), wrapped=set_later), labels('b'))
# Replaced by another file.
cc = tls12(client_context())
cc.keylog_filename = path('c1')
def replace(c, s):
    cc.keylog_filename = path('c2')
print('replaced', handshake(cc, server_context(), wrapped=replace), labels('c1'), labels('c2'))
# The context an sni_callback switches to, with and without a keylog file.
for other_logs in (True, False):
    sa, sb = tls12(server_context()), tls12(server_context())
    sa.keylog_filename = path('sa%d' % other_logs)
    if other_logs:
        sb.keylog_filename = path('sb%d' % other_logs)
    def switch(sock, name, ctx):
        sock.context = sb
    sa.sni_callback = switch
    print('sni', other_logs, handshake(client_context(), sa), labels('sa%d' % other_logs), labels('sb%d' % other_logs))
    sa.keylog_filename = sb.keylog_filename = None
cc.keylog_filename = None
shutil.rmtree(d)
`)
}

// load_cert_chain puts the certificate and the key in the slots of their
// key types (ssl_set_cert, ssl_set_pkey): a key of the certificate's type
// that is not its key fails in SSL_CTX_use_PrivateKey_file with X509's
// KEY_VALUES_MISMATCH, and a key of another type, whose slot has no
// certificate, fails SSL_CTX_check_private_key with NO_CERTIFICATE_ASSIGNED.
// A key that matches the certificate of its own slot is accepted.
func TestSSLLoadCertChainKeyMismatchSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslMemoryTestPrelude+`
def p(n):
    return os.path.join(base, n)
def load(ctx, label, cert, key=None):
    try:
        ctx.load_cert_chain(p(cert), p(key) if key else None)
        print(label, 'OK')
    except Exception as e:
        print(label, type(e).__name__, e.args, e.library, e.reason)
for label, cert, key in (
        ('rsa cert, other rsa key', 'ssl_cert.pem', 'keycert2.pem'),
        ('rsa cert, ec key', 'ssl_cert.pem', 'keycertecc.pem'),
        ('ec cert, rsa key', 'keycertecc.pem', 'keycert.pem'),
        ('ec cert, other ec key', 'keycertecc.pem', 'leaf-missing-aki.keycert.pem'),
        ('rsa cert, its key', 'ssl_cert.pem', 'ssl_key.pem')):
    load(ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER), label, cert, key)
ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
load(ctx, 'rsa chain', 'keycert.pem')
load(ctx, 'ec chain', 'keycertecc.pem')
load(ctx, 'then rsa cert with the ec key', 'ssl_cert.pem', 'keycertecc.pem')
ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
load(ctx, 'ec cert with rsa key', 'keycertecc.pem', 'ssl_key.pem')
load(ctx, 'then the rsa cert alone', 'ssl_cert.pem', 'keycertecc.pem')
`)
}

// cipher() and shared_ciphers() give SSL_CIPHER_get_version, "TLSv1.0" for
// a cipher of TLS 1.0, while the description of get_ciphers() says
// "TLSv1", as SSL_CIPHER_description does.
func TestSSLCipherProtocolStringsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslMemoryTestPrelude+`
rule = 'ECDHE-RSA-AES128-SHA:ECDHE-RSA-AES256-GCM-SHA384:ECDHE-RSA-AES256-SHA'
c, s, ci, co, si, so = pair(ssl.TLSVersion.TLSv1_2)
c.context.set_ciphers(rule)
s.context.set_ciphers('ECDHE-RSA-AES128-SHA')
c, s = c.context.wrap_bio(ci, co, server_hostname='localhost'), s.context.wrap_bio(si, so, server_side=True)
print('handshake', pump(c, s, ci, co, si, so))
print('cipher', c.cipher(), s.cipher())
print('shared', s.shared_ciphers())
for d in c.context.get_ciphers():
    print(d['name'], d['protocol'], d['description'])
`)
}

// set_ecdh_curve takes the short name of an object (OBJ_sn2nid), else
// raises ValueError, and SSL_CTX_set1_groups then takes it only as a TLS
// group: another object fails with an SSLError without reason. The group
// becomes the context's only one: a client whose group it cannot offer
// fails before its ClientHello with NO_SUITABLE_GROUPS and an
// internal_error alert, and a server that shares no group with the client
// fails with NO_SUITABLE_KEY_SHARE.
func TestSSLSetECDHCurveSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, refLibsPrelude(t)+sslMemoryTestPrelude+`
names = ['prime256v1', 'secp256r1', 'P-256', 'secp384r1', 'secp521r1', 'X25519', 'x25519', 'X448',
         'secp224r1', 'brainpoolP256r1', 'secp256k1', 'prime192v1', 'sect163k1',
         'ffdhe2048', 'id-tc26-gost-3410-2012-256-paramSetA', 'sha256', 'SHA256', 'RSA', 'CN', 'ED25519',
         'prime239v1', 'secp112r1', 'UNDEF', '']
# OpenSSL 3.2 added the Brainpool groups of TLS 1.3 (REF_OPENSSL:
# cpythonlibs_test.go).
if REF_OPENSSL >= (3, 2):
    names.append('brainpoolP256r1tls13')
for n in names:
    ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
    try:
        ctx.set_ecdh_curve(n)
        print(repr(n), 'OK')
    except Exception as e:
        print(repr(n), type(e).__name__, e.args, getattr(e, 'library', None), getattr(e, 'reason', None))
def run(ccurve, scurve, version=None, show_server=True):
    cc, sc = contexts(version)
    if ccurve:
        cc.set_ecdh_curve(ccurve)
    if scurve:
        sc.set_ecdh_curve(scurve)
    ci, co, si, so = ssl.MemoryBIO(), ssl.MemoryBIO(), ssl.MemoryBIO(), ssl.MemoryBIO()
    c = cc.wrap_bio(ci, co, server_hostname='localhost')
    s = sc.wrap_bio(si, so, server_side=True)
    res = {}
    for i in range(10):
        for name, o, outp, other in (('client', c, co, si), ('server', s, so, ci)):
            if name in res:
                continue
            try:
                o.do_handshake()
                res[name] = 'ok %s' % o.version()
            except ssl.SSLWantReadError:
                pass
            except ssl.SSLError as e:
                res[name] = '%s %s' % (e.reason, outp.pending and outp.read(outp.pending).hex())
            if outp.pending:
                other.write(outp.read())
        if len(res) == 2 or not show_server and 'client' in res:
            break
    if not show_server:
        res.pop('server', None)
    print(ccurve, scurve, version, sorted(res.items()))
run('prime256v1', None)
run('X25519', 'X25519', ssl.TLSVersion.TLSv1_2)
run('secp384r1', 'secp384r1')
run('prime256v1', 'secp384r1')
run(None, 'secp224r1')
run('secp224r1', None, show_server=False)
run('brainpoolP256r1', None, show_server=False)
`)
}

// The end of the peer's records sets SSL_RECEIVED_SHUTDOWN without an
// error: a close_notify, also in the handshake, and with
// OP_IGNORE_UNEXPECTED_EOF an EOF of the transport. SSL_read then returns
// empty bytes (SSLZeroReturnError once unwrap sent close_notify), the handshake
// fails with SSLZeroReturnError, and unwrap reads no more.
func TestSSLIgnoreUnexpectedEOFSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslMemoryTestPrelude+`
import socket, threading
for version in (ssl.TLSVersion.TLSv1_2, ssl.TLSVersion.TLSv1_3):
    print('---', version)
    for opt in (ssl.OP_IGNORE_UNEXPECTED_EOF,):
        cc, sc = contexts(version)
        cc.options |= opt
        sc.options |= opt
        ci, co, si, so = ssl.MemoryBIO(), ssl.MemoryBIO(), ssl.MemoryBIO(), ssl.MemoryBIO()
        c = cc.wrap_bio(ci, co, server_hostname='localhost')
        s = sc.wrap_bio(si, so, server_side=True)
        print('established', pump(c, s, ci, co, si, so))
        ci.write_eof()
        show('read', lambda: c.read(5))
        show('read again', lambda: c.read(5))
        show('read into', lambda: c.read(5, bytearray(5)))
        show('write', lambda: c.write(b'x'))
        show('do_handshake', c.do_handshake)
        show('unwrap', c.unwrap)
        show('sent close_notify', lambda: co.pending > 0)
        show('read after unwrap', lambda: c.read(5))
        # The same EOF in the handshake, on either side.
        for side in ('client', 'server'):
            ci, co, si, so = ssl.MemoryBIO(), ssl.MemoryBIO(), ssl.MemoryBIO(), ssl.MemoryBIO()
            c = cc.wrap_bio(ci, co, server_hostname='localhost')
            s = sc.wrap_bio(si, so, server_side=True)
            obj, inp = (c, ci) if side == 'client' else (s, si)
            if side == 'client':
                show(side + ' hello', c.do_handshake)
            inp.write_eof()
            show(side + ' hs', obj.do_handshake)
            show(side + ' hs again', obj.do_handshake)
            show(side + ' read', lambda: obj.read(5))
            show(side + ' write', lambda: obj.write(b'x'))
            show(side + ' unwrap', obj.unwrap)
    # A close_notify from the server in place of its ServerHello.
    cc, sc = contexts(version)
    ci, co = ssl.MemoryBIO(), ssl.MemoryBIO()
    c = cc.wrap_bio(ci, co, server_hostname='localhost')
    show('hello', c.do_handshake)
    ci.write(bytes.fromhex('15030300020100'))
    show('close_notify hs', c.do_handshake)
    show('close_notify read', lambda: c.read(5))
# A socket whose peer shuts down without close_notify.
for opt in (0, ssl.OP_IGNORE_UNEXPECTED_EOF):
    cc, sc = contexts()
    cc.options |= opt
    a, b = socket.socketpair()
    server = []
    def serve():
        ss = sc.wrap_socket(a, server_side=True)
        ss.sendall(b'data')
        # Half-close the socket, without close_notify; keep it to read
        # what the client sends then.
        ss.shutdown(socket.SHUT_WR)
        server.append(ss)
    th = threading.Thread(target=serve)
    th.start()
    cs = cc.wrap_socket(b, server_hostname='localhost', suppress_ragged_eofs=False)
    th.join()
    show('socket recv', lambda: cs.recv(10))
    show('socket recv eof', lambda: cs.recv(10))
    if opt:
        show('socket recv again', lambda: cs.recv(10))
        show('socket unwrap', lambda: cs.unwrap() is not None)
        # The close_notify reached the socket.
        server[0].settimeout(5)
        show('server got', lambda: server[0].recv(100)[:1])
    cs.close()
    server[0].close()
`)
}

// A fatal error (SSLfatal) leaves the connection in init and in error: its
// next read, write and do_handshake fail with an SSLEOFError without
// reason, or, after a fatal alert of the peer (SSL_RECEIVED_SHUTDOWN), read
// returns empty bytes and the others fail with SSLZeroReturnError; unwrap
// fails with SHUTDOWN_WHILE_IN_INIT, version() is None and getpeercert()
// raises. cipher() keeps the session's cipher once it was set.
func TestSSLFatalErrorStateSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslMemoryTestPrelude+`
def kind(label, f):
    try:
        print(label, 'OK', repr(f()))
    except Exception as e:
        print(label, 'EXC', type(e).__name__)
def proto(o):
    c = o.cipher()
    return c and c[1]
def after(tag, o):
    show(tag + ' read', lambda: o.read(5))
    show(tag + ' read again', lambda: o.read(5))
    show(tag + ' write', lambda: o.write(b'x'))
    show(tag + ' do_handshake', o.do_handshake)
    show(tag + ' version', o.version)
    show(tag + ' cipher', lambda: proto(o))
    show(tag + ' getpeercert', o.getpeercert)
    show(tag + ' has unverified chain', lambda: len(o.get_unverified_chain()) > 0)
    show(tag + ' set session', lambda: setattr(o, 'session', None))
    show(tag + ' unwrap', o.unwrap)
def bios():
    return ssl.MemoryBIO(), ssl.MemoryBIO(), ssl.MemoryBIO(), ssl.MemoryBIO()
for version in (ssl.TLSVersion.TLSv1_2, ssl.TLSVersion.TLSv1_3):
    print('---', version)
    # An EOF without close_notify, after and in the handshake.
    c, s, ci, co, si, so = pair(version)
    print('established', pump(c, s, ci, co, si, so))
    ci.write_eof()
    after('eof', c)
    c, s, ci, co, si, so = pair(version)
    show('hello', c.do_handshake)
    ci.write_eof()
    show('eof in handshake', c.do_handshake)
    after('eof in handshake', c)
    # The client fails to verify the server; the server gets its alert.
    cc, sc = contexts(version)
    cc.verify_mode = ssl.CERT_REQUIRED
    ci, co, si, so = bios()
    c = cc.wrap_bio(ci, co, server_hostname='localhost')
    s = sc.wrap_bio(si, so, server_side=True)
    show('hello', c.do_handshake)
    si.write(co.read())
    show('server hello', s.do_handshake)
    ci.write(so.read())
    try:
        c.do_handshake()
    except ssl.SSLError as e:
        print('verify', type(e).__name__, e.reason)
    si.write(co.read())
    kind('alert', s.do_handshake)
    after('client', c)
    after('server', s)
    # The server rejects the client's certificate.
    cc, sc = contexts(version)
    cc.load_cert_chain(os.path.join(base, 'keycert.pem'))
    sc.verify_mode = ssl.CERT_REQUIRED
    sc.load_verify_locations(os.path.join(base, 'pycacert.pem'))
    ci, co, si, so = bios()
    c = cc.wrap_bio(ci, co, server_hostname='localhost')
    s = sc.wrap_bio(si, so, server_side=True)
    for i in range(4):
        for o, outp, other in ((c, co, si), (s, so, ci)):
            try:
                o.do_handshake()
            except ssl.SSLWantReadError:
                pass
            except ssl.SSLError as e:
                pass
            if outp.pending:
                other.write(outp.read())
    kind('rejected client read', lambda: c.read(5))
    after('rejected client', c)
    after('rejecting server', s)
    # A record that fails its MAC: the reader fails, the writer gets the alert.
    c, s, ci, co, si, so = pair(version)
    print('established', pump(c, s, ci, co, si, so))
    c.write(b'hello')
    rec = bytearray(co.read())
    rec[-1] ^= 1
    si.write(bytes(rec))
    kind('bad record', lambda: s.read(5))
    ci.write(so.read())
    kind('bad record alert', lambda: c.read(5))
    after('bad record server', s)
    after('bad record client', c)
`)
}

// A fatal alert from the peer fails with OpenSSL's reason for its number
// (SSL_AD_REASON_OFFSET plus the number), which an alert OpenSSL does not
// know has none of.
func TestSSLReceivedAlertReasonsSameAsCPython(t *testing.T) {
	requireRefOpenSSL(t, 3, 2, `the reasons of received alerts became "ssl/tls alert ..." (OpenSSL 3.0 and 3.1: "sslv3 alert ...")`)
	checkSameAsCPython(t, sslMemoryTestPrelude+`
for n in (1, 10, 20, 21, 22, 30, 40, 41, 42, 43, 44, 45, 46, 47, 48, 49, 50, 51, 60, 70, 71, 80,
          86, 90, 99, 100, 109, 110, 111, 112, 113, 114, 115, 116, 120, 121, 200, 255):
    cc, sc = contexts()
    ci, co = ssl.MemoryBIO(), ssl.MemoryBIO()
    c = cc.wrap_bio(ci, co, server_hostname='localhost')
    try:
        c.do_handshake()
    except ssl.SSLWantReadError:
        pass
    ci.write(bytes([21, 3, 3, 0, 2, 2, n]))
    try:
        c.do_handshake()
        print(n, 'OK')
    except ssl.SSLError as e:
        print(n, type(e).__name__, e.library, e.reason, e.args)
`)
}

// A record that fails its MAC fails in OpenSSL's record layer, which
// reports RECORD_LAYER_FAILURE, and the peer gets the bad_record_mac alert.
func TestSSLBadRecordMACSameAsCPython(t *testing.T) {
	requireRefOpenSSL(t, 3, 2, `the record layer was rewritten, with its errors, and the reasons of received alerts became "ssl/tls alert ..." (OpenSSL 3.0 and 3.1: DECRYPTION_FAILED_OR_BAD_RECORD_MAC, "sslv3 alert ...")`)
	checkSameAsCPython(t, sslMemoryTestPrelude+`
for version in (ssl.TLSVersion.TLSv1_2, ssl.TLSVersion.TLSv1_3):
    for where in ('data', 'header end'):
        c, s, ci, co, si, so = pair(version)
        print('established', pump(c, s, ci, co, si, so))
        c.write(b'hello')
        rec = bytearray(co.read())
        if where == 'data':
            rec[-1] ^= 1
        else:
            rec[5] ^= 1
        si.write(bytes(rec))
        show(where, lambda: s.read(5))
        ci.write(so.read())
        show(where + ' alert', lambda: c.read(5))
`)
}

// A handshake that SSL_read ran finishes the handshake for every call,
// also while that SSL_read waits for data: version() reports the protocol
// and a write writes.
func TestSSLHandshakeOfWaitingReadSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslMemoryTestPrelude+`
for version in (ssl.TLSVersion.TLSv1_2, ssl.TLSVersion.TLSv1_3):
    for reader in ('server', 'client'):
        cc, sc = contexts(version)
        ci, co, si, so = ssl.MemoryBIO(), ssl.MemoryBIO(), ssl.MemoryBIO(), ssl.MemoryBIO()
        c = cc.wrap_bio(ci, co, server_hostname='localhost')
        s = sc.wrap_bio(si, so, server_side=True)
        r = s if reader == 'server' else c
        for i in range(4):
            for o, outp, other in ((c, co, si), (s, so, ci)):
                try:
                    if o is r:
                        o.read(1)
                    else:
                        o.do_handshake()
                except ssl.SSLWantReadError:
                    pass
                if outp.pending:
                    other.write(outp.read())
        print(version, reader, 'version', r.version(), 'cipher', r.cipher() is not None)
        show('write', lambda: r.write(b'data'))
        (ci if r is s else si).write((so if r is s else co).read())
        show('peer read', lambda: (c if r is s else s).read(10))
`)
}

// The session statistics count each handshake once, whichever call runs
// it: connect or accept once it has a protocol version, connect_good or
// accept_good when it is done, a hit for a resumed session on either side
// and, on a client, a miss for a session the server did not resume.
func TestSSLSessionStatsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslMemoryTestPrelude+`
def stats(ctx):
    return {k: v for k, v in ctx.session_stats().items() if v and k != 'number'}
def run(cc, sc, session=None, start='handshake'):
    ci, co, si, so = ssl.MemoryBIO(), ssl.MemoryBIO(), ssl.MemoryBIO(), ssl.MemoryBIO()
    c = cc.wrap_bio(ci, co, server_hostname='localhost', session=session)
    s = sc.wrap_bio(si, so, server_side=True)
    for i in range(6):
        for o, outp, other in ((c, co, si), (s, so, ci)):
            try:
                if start == 'write' and o is c:
                    o.write(b'x')
                elif start == 'read' and o is s:
                    o.read(1)
                else:
                    o.do_handshake()
            except ssl.SSLWantReadError:
                pass
            except ssl.SSLError as e:
                print('error', e.reason)
            if outp.pending:
                other.write(outp.read())
    s.write(b'y')
    ci.write(so.read())
    c.read(1)
    return c
for version in (ssl.TLSVersion.TLSv1_2, ssl.TLSVersion.TLSv1_3):
    cc, sc = contexts(version)
    c = run(cc, sc)
    print(version, 'first', stats(cc), stats(sc))
    sess = c.session
    c = run(cc, sc, sess)
    print(version, 'resumed', c.session_reused, stats(cc), stats(sc))
    cc2, sc2 = contexts(version)
    c = run(cc, sc2, sess)
    print(version, 'not resumed', c.session_reused, stats(cc), stats(sc2))
    c = run(cc, sc, start='write')
    c = run(cc, sc, start='read')
    print(version, 'write and read', stats(cc), stats(sc))
cc, sc = contexts()
cc.minimum_version = ssl.TLSVersion.TLSv1_3
cc.maximum_version = ssl.TLSVersion.TLSv1_2
c = cc.wrap_bio(ssl.MemoryBIO(), ssl.MemoryBIO(), server_hostname='localhost')
show('no protocols', c.do_handshake)
print('no protocols', stats(cc))
`)
}

// The session getter wraps the SSL object's session in a new object on
// every call (SSL_get1_session), also for the session the setter
// installed. A resumed connection has the session the client offered,
// which in TLS 1.3 a new ticket replaces with a new session.
func TestSSLSessionObjectsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslMemoryTestPrelude+`
def hs(cc, sc, session=None, read=True):
    ci, co, si, so = ssl.MemoryBIO(), ssl.MemoryBIO(), ssl.MemoryBIO(), ssl.MemoryBIO()
    c = cc.wrap_bio(ci, co, server_hostname='localhost', session=session)
    s = sc.wrap_bio(si, so, server_side=True)
    if session is not None:
        print(' before: is', c.session is session, 'eq', c.session == session, 'again is', c.session is c.session)
    for i in range(4):
        for o, outp, other in ((c, co, si), (s, so, ci)):
            try:
                o.do_handshake()
            except ssl.SSLWantReadError:
                pass
            if outp.pending:
                other.write(outp.read())
    if read:
        s.write(b'y')
        ci.write(so.read())
        c.read(1)
    return c
for version in (ssl.TLSVersion.TLSv1_2, ssl.TLSVersion.TLSv1_3):
    cc, sc = contexts()
    sc.minimum_version = sc.maximum_version = version
    c = hs(cc, sc)
    sess = c.session
    print(version, 'first', sess.has_ticket, len(sess.id), 'is', c.session is sess, 'eq', c.session == sess)
    for read in (False, True):
        c2 = hs(cc, sc, sess, read)
        s2 = c2.session
        print(version, 'resumed', c2.session_reused, 'read', read, 'eq offered', s2 == sess,
              'ticket', s2.has_ticket, len(s2.id), 'hint', s2.ticket_lifetime_hint)
`)
}

// A TLS 1.2 server that issues a ticket for a new session gives it no id
// (ssl_generate_session_id); one with OP_NO_TICKET, a resumed one and a
// TLS 1.3 one have an id.
func TestSSLServerSessionIDSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslMemoryTestPrelude+`
def run(cc, sc, session=None):
    ci, co, si, so = ssl.MemoryBIO(), ssl.MemoryBIO(), ssl.MemoryBIO(), ssl.MemoryBIO()
    c = cc.wrap_bio(ci, co, server_hostname='localhost', session=session)
    s = sc.wrap_bio(si, so, server_side=True)
    for i in range(4):
        for o, outp, other in ((c, co, si), (s, so, ci)):
            try:
                o.do_handshake()
            except ssl.SSLWantReadError:
                pass
            if outp.pending:
                other.write(outp.read())
    s.write(b'y')
    ci.write(so.read())
    c.read(1)
    return c, s
for version in (ssl.TLSVersion.TLSv1_2, ssl.TLSVersion.TLSv1_3):
    for sopt in (0, ssl.OP_NO_TICKET):
        cc, sc = contexts(version)
        sc.options |= sopt
        c, s = run(cc, sc)
        print(version, sopt, 'server id', len(s.session.id))
        c, s = run(cc, sc, c.session)
        print(version, sopt, 'resumed', s.session_reused, 'server id', len(s.session.id))
`)
}

// A certificate loaded with no chain certificates is sent with the chain
// built from the context's verify store when the Certificate message is
// sent (ssl_add_cert_chain): the store of the context the SNI callback
// switched to, certificates loaded after the wrap, and a client's
// certificate too.
func TestSSLAutoChainSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslMemoryTestPrelude+`
ca = os.path.join(base, 'pycacert.pem')
def wrap(cc, sc):
    ci, co, si, so = ssl.MemoryBIO(), ssl.MemoryBIO(), ssl.MemoryBIO(), ssl.MemoryBIO()
    c = cc.wrap_bio(ci, co, server_hostname='localhost')
    s = sc.wrap_bio(si, so, server_side=True)
    return c, s, ci, co, si, so
for version in (ssl.TLSVersion.TLSv1_2, ssl.TLSVersion.TLSv1_3):
    for when in ('none', 'before', 'after'):
        cc, sc = contexts(version)
        if when == 'before':
            sc.load_verify_locations(ca)
        objs = wrap(cc, sc)
        if when == 'after':
            sc.load_verify_locations(ca)
        print(version, when, pump(*objs), len(objs[0].get_unverified_chain()))
    cc, sc = contexts(version)
    sc.verify_mode = ssl.CERT_REQUIRED
    sc.load_verify_locations(ca)
    cc.load_cert_chain(os.path.join(base, 'keycert3.pem'))
    cc.load_verify_locations(ca)
    objs = wrap(cc, sc)
    s = objs[1]
    print(version, 'client cert', pump(*objs), len(s.get_unverified_chain()), len(s.get_verified_chain()))
    cc, sc = contexts(version)
    other = contexts(version)[1]
    other.load_verify_locations(ca)
    def switch(sslobj, name, ctx):
        sslobj.context = other
    sc.sni_callback = switch
    objs = wrap(cc, sc)
    print(version, 'sni', pump(*objs), len(objs[0].get_unverified_chain()))
`)
}

// Data that arrives together with the peer's close_notify is read before the
// end of the stream, also after unwrap() has sent a close_notify of its own.
func TestSSLReadBeforeCloseNotifySameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslMemoryTestPrelude+`
for version in (ssl.TLSVersion.TLSv1_2, ssl.TLSVersion.TLSv1_3):
    for first in (True, False):
        for size in (1, 5, 100):
            cc, sc = contexts(version)
            ci, co, si, so = ssl.MemoryBIO(), ssl.MemoryBIO(), ssl.MemoryBIO(), ssl.MemoryBIO()
            c = cc.wrap_bio(ci, co, server_hostname='localhost')
            s = sc.wrap_bio(si, so, server_side=True)
            print(version, first, size, pump(c, s, ci, co, si, so))
            show('drain', lambda: c.read(1))
            s.write(b'hello')
            if first:
                show('unwrap', c.unwrap)
            show('peer unwrap', s.unwrap)
            ci.write(so.read())
            for i in range(7):
                show('read', lambda: c.read(size))
            show('unwrap', c.unwrap)
            show('write', lambda: c.write(b'x'))
    # A client that reads its own records.
    b = ssl.MemoryBIO()
    c = cc.wrap_bio(b, b, server_hostname='localhost')
    show('own hello', c.do_handshake)
`)
}
