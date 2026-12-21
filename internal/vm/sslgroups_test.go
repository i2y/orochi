//go:build !orochi_nossl

package vm

// Differential tests of the groups, signature algorithms and cipher suites
// of _ssl that CPython 3.15 added: get_sigalgs, _SSLContext.set_groups,
// get_groups, set_client_sigalgs, set_server_sigalgs, set_ciphersuites and
// the group, client_sigalg and server_sigalg of a connection.
//
// What differs on purpose from the reference build (CPython with OpenSSL
// 3.6.4) is left out of the programs: HAS_PSK_TLS13 is False because crypto/tls
// has no TLS-PSK (HAS_PSK is False too), and the signature algorithm of the
// peer is derived from its certificate where OpenSSL reads it from the
// handshake.

import "testing"

const sslGroupsPrelude = `import _ssl, os

base = '../../third_party/cpython-src/Lib/test/certdata'

def run(f, *a, **k):
    try:
        return repr(f(*a, **k))
    except BaseException as e:
        return type(e).__name__ + ': ' + str(e)

def pair(cert='keycert3.pem', cfg=None, client_cert=None):
    sc = _ssl._SSLContext(_ssl.PROTOCOL_TLS_SERVER)
    sc.load_cert_chain(os.path.join(base, cert))
    cc = _ssl._SSLContext(_ssl.PROTOCOL_TLS_CLIENT)
    cc.check_hostname = False
    cc.verify_mode = _ssl.CERT_NONE
    if client_cert:
        cc.load_cert_chain(os.path.join(base, client_cert))
        sc.verify_mode = _ssl.CERT_OPTIONAL
    if cfg:
        cfg(cc, sc)
    ci, co, si, so = _ssl.MemoryBIO(), _ssl.MemoryBIO(), _ssl.MemoryBIO(), _ssl.MemoryBIO()
    c = cc._wrap_bio(ci, co, False, 'localhost')
    s = sc._wrap_bio(si, so, True)
    return c, s, ci, co, si, so

def handshake(c, s, ci, co, si, so):
    cd = sd = False
    err = None
    for _ in range(100):
        for obj, outp, other, isc in ((c, co, si, True), (s, so, ci, False)):
            if not (cd if isc else sd):
                try:
                    obj.do_handshake()
                    if isc: cd = True
                    else: sd = True
                except _ssl.SSLWantReadError:
                    pass
                except _ssl.SSLError as e:
                    return False, ('client ' if isc else 'server ') + str(e).split(' (')[0]
            if outp.pending:
                other.write(outp.read(outp.pending))
        if cd and sd:
            break
    return cd and sd, None

def trial(label, cfg, **kw):
    try:
        c, s, ci, co, si, so = pair(cfg=cfg, **kw)
        ok, err = handshake(c, s, ci, co, si, so)
        if ok:
            print(label, c.version(), c.group(), s.group())
        else:
            print(label, err)
    except BaseException as e:
        print(label, type(e).__name__, e)
`

func TestSSLGetSigalgsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslGroupsPrelude+`
print(_ssl.get_sigalgs())
print(type(_ssl.get_sigalgs()), _ssl.get_sigalgs() is _ssl.get_sigalgs())
print(_ssl.get_sigalgs.__doc__, _ssl.get_sigalgs.__text_signature__, type(_ssl.get_sigalgs).__name__)
print(run(_ssl.get_sigalgs, 1))
print(run(_ssl.get_sigalgs, x=1))
print(type(_ssl.HAS_PSK_TLS13), _ssl.HAS_PSK_TLS13 in (True, False))
import ssl
print(ssl.get_sigalgs() == _ssl.get_sigalgs(), type(ssl.HAS_PSK_TLS13))
`)
}

func TestSSLSetGroupsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslGroupsPrelude+`
c = _ssl._SSLContext(_ssl.PROTOCOL_TLS_CLIENT)
print(c.get_groups())
print(c.get_groups(include_aliases=True))
print(c.get_groups(include_aliases=0) == c.get_groups(), c.get_groups(include_aliases=[1]) == c.get_groups(include_aliases=True))
print(run(c.get_groups, True))
print(run(c.get_groups, include_aliases=1, x=2))
print(run(c.get_groups, x=2))
print(c.get_groups is c.get_groups, c.get_groups.__doc__, c.get_groups.__text_signature__)
print(c.set_groups.__doc__, c.set_groups.__text_signature__)
for s in ['', 'x', 'X25519', 'x25519', 'secp256r1', 'P-256', 'prime256v1', 'prime192v1', 'secp192r1',
          'ffdhe2048:X25519', '-X25519', '*X25519', '?foo', '?', '*', '-', 'X25519:', ':X25519', 'X25519::P-256',
          '?X25519', '?-X25519', '-?X25519', '*?X25519', 'X25519MLKEM768', 'x25519mlkem768', 'MLKEM768',
          'secp256r1:secp384r1/X25519', 'X25519/P-256', 'X25519/', '/X25519', 'a/b', '?a/b', '?a/?b',
          'DEFAULT', 'default', '?DEFAULT', ' X25519 ', 'X25519 : P-256', 'X25519 P-256', 'X25519,P-256',
          'X25519:?bogus', 'bogus:X25519', '?bogus:X25519', 'K-163', 'B-571', 'P-521', 'x448', 'sect163k1',
          'brainpoolP256r1tls13', 'id-tc26-gost-3410-2012-256-paramSetA', 'secp256k1', 'x' * 60,
          'X25519:*P-256:P-384/*X25519:P-384']:
    print(repr(s), run(c.set_groups, s))
for a in [None, 1, b'X25519', ['X25519'], 'X25519\x00', object]:
    print(repr(a), run(c.set_groups, a))
print(run(c.set_groups))
print(run(c.set_groups, 'X25519', 'P-256'))
print(run(c.set_groups, grouplist='X25519'))
`)
}

func TestSSLGroupSelectionSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslGroupsPrelude+`
c, s, ci, co, si, so = pair()
print(run(c.group), run(s.group))
print(c.group.__doc__, c.group.__text_signature__, run(c.group, 1))
trial('default', None)
# 'secp256r1:X25519' is left out: OpenSSL's server takes a group the client sent a key
# share for, where crypto/tls takes the first of its own groups that the client supports
# and sends a HelloRetryRequest, which can choose another group.
for g in ['X25519', 'x25519', 'P-256', 'secp384r1', 'secp521r1', 'X25519MLKEM768', 'SecP256r1MLKEM768',
          '*X25519/P-256', 'DEFAULT']:
    trial('client ' + g, lambda cc, sc, g=g: cc.set_groups(g))
    trial('server ' + g, lambda cc, sc, g=g: sc.set_groups(g))
    trial('both ' + g, lambda cc, sc, g=g: (cc.set_groups(g), sc.set_groups(g)))
# 'MLKEM768' is left out: OpenSSL implements it, so a client sends it and the server finds
# no key share; crypto/tls does not, and the client fails before its ClientHello.
for g in ['', '?bogus', 'secp256k1', 'sect163k1', 'brainpoolP256r1']:
    trial('client ' + g, lambda cc, sc, g=g: cc.set_groups(g))
    trial('server ' + g, lambda cc, sc, g=g: sc.set_groups(g))
trial('disjoint', lambda cc, sc: (cc.set_groups('P-256'), sc.set_groups('P-384')))
trial('ecdh curve', lambda cc, sc: cc.set_ecdh_curve('prime256v1'))
trial('tls12 client', lambda cc, sc: (cc.set_groups('P-384'), setattr(cc, 'maximum_version', 0x303)))
trial('tls12 server', lambda cc, sc: (sc.set_groups('P-256'), setattr(cc, 'maximum_version', 0x303)))
`)
}
