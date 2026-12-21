//go:build !orochi_nossl

package vm

import "testing"

// The servername callback that runs is the one of the context the socket has
// when the ClientHello arrives (ssl->ctx in _servername_callback), whatever
// context installed the callback in OpenSSL's context, and the certificate is
// the one of that context (SSL_set_SSL_CTX).
//
// A HelloRetryRequest makes OpenSSL run the callback again for the second
// ClientHello; crypto/tls does not call GetConfigForClient for it, so the
// callbacks of such a handshake are left out.
func TestSSLServernameCallbackContextSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslGroupsPrelude+`
import gc

def mkctx(cert, cb=None):
    sc = _ssl._SSLContext(_ssl.PROTOCOL_TLS_SERVER)
    sc.load_cert_chain(os.path.join(base, cert))
    if cb:
        sc.sni_callback = cb
    return sc

def handshake_with(A, B, before=None, cgroups=None):
    cc = _ssl._SSLContext(_ssl.PROTOCOL_TLS_CLIENT)
    cc.check_hostname = False
    cc.verify_mode = _ssl.CERT_NONE
    if cgroups:
        cc.set_groups(cgroups)
    ci, co, si, so = _ssl.MemoryBIO(), _ssl.MemoryBIO(), _ssl.MemoryBIO(), _ssl.MemoryBIO()
    c = cc._wrap_bio(ci, co, False, 'localhost')
    s = A._wrap_bio(si, so, True)
    if before == 'switch':
        s.context = B
    elif before == 'drop':
        s.context = B
        s.context = A
    elif callable(before):
        before(s)
    for _ in range(20):
        for obj, outp, other, n in ((c, co, si, 'c'), (s, so, ci, 's')):
            try:
                obj.do_handshake()
            except _ssl.SSLWantReadError:
                pass
            except Exception as e:
                return type(e).__name__ + ' ' + str(e).split(' (')[0] + ' ' + n
            if outp.pending:
                other.write(outp.read(outp.pending))
    return len(c.getpeercert(True)), c.version(), s.context is B

log = []
def cbA(sock, name, ctx):
    log.append(('A', name, ctx is A, ctx is B, type(sock).__name__))
def cbA_switch(sock, name, ctx):
    log.append(('A switch', name, ctx is A, ctx is B))
    sock.context = B
def cbA_none(sock, name, ctx):
    log.append(('A none', name, ctx is A, ctx is B))
def cbB(sock, name, ctx):
    log.append(('B', name, ctx is A, ctx is B))
def cbB_fatal(sock, name, ctx):
    log.append(('B fatal', name))
    return _ssl.ALERT_DESCRIPTION_HANDSHAKE_FAILURE
def cbA_switch_drop(sock, name, ctx):
    global A
    log.append(('A drop', name, ctx is A))
    sock.context = B
    A = None
    gc.collect()

def scenario(label, fn):
    log.clear()
    try:
        r = fn()
    except BaseException as e:
        r = repr(e)
    print(label, r, log)

A = mkctx('keycert3.pem'); B = mkctx('keycertecc.pem')
scenario('plain', lambda: handshake_with(A, B))
A = mkctx('keycert3.pem', cbA); B = mkctx('keycertecc.pem')
scenario('A cb, B none, switched before', lambda: handshake_with(A, B, 'switch'))
scenario('A cb, B none, switched there and back', lambda: handshake_with(A, B, 'drop'))
A = mkctx('keycert3.pem'); B = mkctx('keycertecc.pem', cbB)
scenario('A none, B cb, switched before', lambda: handshake_with(A, B, 'switch'))
A = mkctx('keycert3.pem'); B = mkctx('keycertecc.pem')
scenario('both none, switched before', lambda: handshake_with(A, B, 'switch'))
A = mkctx('keycert3.pem', cbA_switch); B = mkctx('keycertecc.pem')
scenario('A switches to B', lambda: handshake_with(A, B))
A = mkctx('keycert3.pem', cbA_switch); B = mkctx('keycertecc.pem', cbB)
scenario('A switches to B with cb', lambda: handshake_with(A, B))
A = mkctx('keycert3.pem'); B = mkctx('keycertecc.pem')
scenario('cb set after wrap', lambda: handshake_with(A, B, lambda s: setattr(A, 'sni_callback', cbA)))
A = mkctx('keycert3.pem', cbA); B = mkctx('keycertecc.pem')
scenario('cb removed after wrap', lambda: handshake_with(A, B, lambda s: setattr(A, 'sni_callback', None)))
A = mkctx('keycert3.pem', cbA); B = mkctx('keycertecc.pem', cbB)
scenario('both cb, switched before', lambda: handshake_with(A, B, 'switch'))
A = mkctx('keycert3.pem', cbA); B = mkctx('keycertecc.pem', cbB_fatal)
scenario('B fatal, switched before', lambda: handshake_with(A, B, 'switch'))
A = mkctx('keycert3.pem', cbA_switch); B = mkctx('keycertecc.pem')
scenario('HRR, A switches to B', lambda: handshake_with(A, B, cgroups='*X25519:P-256') if A.set_groups('P-256') is None else None)
A = mkctx('keycert3.pem', cbA_switch_drop); A.set_groups('P-256'); B = mkctx('keycertecc.pem')
scenario('HRR, A switches to B and is collected', lambda: handshake_with(A, B, cgroups='*X25519:P-256'))
`)
}
