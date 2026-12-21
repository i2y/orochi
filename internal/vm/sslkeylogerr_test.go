//go:build !orochi_nossl && !windows

package vm

import "testing"

// A keylog file whose writes fail (a FIFO whose reader has closed): the
// failed flush leaves an entry in OpenSSL's error queue, and the next SSL
// call that returns without completing raises it as SSLError "[BIO] system
// lib". What empties the queue differs by handshake and side, so the
// handshake and the calls after it run for TLS 1.2 and 1.3 with the file on
// either side, with the calls of both sides in two orders.
func TestSSLKeylogFlushErrorSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslGroupsPrelude+`
import tempfile, subprocess

def show(name, f, *a):
    try:
        r = f(*a)
        print(name, 'ok', repr(r)[:12])
    except BaseException as e:
        print(name, type(e).__name__, e.args[0], str(e).split(' (_ssl')[0], getattr(e, 'library', None))

def run(maxv, side, order):
    d = tempfile.mkdtemp()
    fifo = os.path.join(d, 'keylog')
    subprocess.run(['mkfifo', fifo], check=True)
    rd = os.open(fifo, os.O_RDONLY | os.O_NONBLOCK)
    sc = _ssl._SSLContext(_ssl.PROTOCOL_TLS_SERVER)
    sc.load_cert_chain(os.path.join(base, 'keycert3.pem'))
    cc = _ssl._SSLContext(_ssl.PROTOCOL_TLS_CLIENT)
    cc.check_hostname = False
    cc.verify_mode = _ssl.CERT_NONE
    cc.maximum_version = maxv
    (sc if side == 's' else cc).keylog_filename = fifo
    os.close(rd)
    ci, co, si, so = _ssl.MemoryBIO(), _ssl.MemoryBIO(), _ssl.MemoryBIO(), _ssl.MemoryBIO()
    c = cc._wrap_bio(ci, co, False, 'localhost')
    s = sc._wrap_bio(si, so, True)
    def pump():
        if co.pending:
            si.write(co.read(co.pending))
        if so.pending:
            ci.write(so.read(so.pending))
    print('==', hex(maxv), side, order)
    for _ in range(3):
        show('c.hs', c.do_handshake)
        pump()
        show('s.hs', s.do_handshake)
        pump()
    for _ in range(2):
        if order == 'sc':
            show('s.read', s.read, 1)
            show('s.write', s.write, b'x')
            pump()
            show('c.read', c.read, 1)
        else:
            show('c.read', c.read, 1)
            show('s.read', s.read, 1)
            show('s.write', s.write, b'x')
        pump()
    os.unlink(fifo)
    os.rmdir(d)

for maxv in (0x304, 0x303):
    for side in ('s', 'c'):
        for order in ('sc', 'cs'):
            run(maxv, side, order)
`)
}
