//go:build !orochi_nossl

package vm

import "testing"

// A server's get_unverified_chain lists the peer certificate and the chain
// the client sent, but only the peer certificate once a ticket resumed the
// session (the session stores that certificate alone).
func TestSSLUnverifiedChainResumedSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslGroupsPrelude+`
def mk(sc, cc, session=None):
    ci, co, si, so = _ssl.MemoryBIO(), _ssl.MemoryBIO(), _ssl.MemoryBIO(), _ssl.MemoryBIO()
    c = cc._wrap_bio(ci, co, False, 'localhost', session=session)
    s = sc._wrap_bio(si, so, True)
    return c, s, ci, co, si, so

def hs(c, s, ci, co, si, so):
    cd = sd = False
    for _ in range(50):
        for obj, outp, other, isc in ((c, co, si, True), (s, so, ci, False)):
            try:
                obj.do_handshake()
                if isc: cd = True
                else: sd = True
            except _ssl.SSLWantReadError:
                pass
            if outp.pending:
                other.write(outp.read(outp.pending))
        if cd and sd:
            break
    # the client reads the session ticket
    for _ in range(3):
        for obj, outp, other in ((s, so, ci), (c, co, si)):
            try:
                obj.read(1)
            except _ssl.SSLWantReadError:
                pass
            if outp.pending:
                other.write(outp.read(outp.pending))

def sizes(x):
    return None if x is None else [len(c.public_bytes()) for c in x]

for maxv in (0x304, 0x303):
    for chain, verify in ((True, _ssl.CERT_OPTIONAL), (True, _ssl.CERT_REQUIRED), (False, _ssl.CERT_OPTIONAL), (False, _ssl.CERT_NONE)):
        sc = _ssl._SSLContext(_ssl.PROTOCOL_TLS_SERVER)
        sc.load_cert_chain(os.path.join(base, 'keycert3.pem'))
        sc.load_verify_locations(os.path.join(base, 'pycacert.pem'))
        sc.verify_mode = verify
        cc = _ssl._SSLContext(_ssl.PROTOCOL_TLS_CLIENT)
        cc.check_hostname = False
        cc.verify_mode = _ssl.CERT_NONE
        cc.maximum_version = maxv
        if chain:
            # the client builds the chain from its store: its certificate and the CA
            cc.load_verify_locations(os.path.join(base, 'pycacert.pem'))
            cc.load_cert_chain(os.path.join(base, 'keycert3.pem'))
        for label, session in (('first', None), ('resumed', 'again')):
            if session:
                session = first.session
            c, s, *rest = mk(sc, cc, session)
            hs(c, s, *rest)
            if not session:
                first = c
            print(maxv, chain, verify, label, c.version(), s.session_reused,
                  sizes(s.get_unverified_chain()), sizes(c.get_unverified_chain()),
                  s.get_verified_chain() is None, c.get_verified_chain() is None)
`)
}
