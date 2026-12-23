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

import (
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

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

// needsOpenSSL35 skips a test of what OpenSSL 3.5 added, or changed since 3.0,
// where CPython is linked with an older one, as on Ubuntu 24.04.
func needsOpenSSL35(t *testing.T) {
	t.Helper()
	cpytest.Needs(t, "import ssl, sys; sys.exit(ssl.OPENSSL_VERSION_INFO < (3, 5))", "OpenSSL 3.5")
}

func TestSSLGetSigalgsSameAsCPython(t *testing.T) {
	needsOpenSSL35(t)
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
	needsOpenSSL35(t)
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
	needsOpenSSL35(t)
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

func TestSSLSetSigalgsSameAsCPython(t *testing.T) {
	needsOpenSSL35(t)
	checkSameAsCPython(t, sslGroupsPrelude+`
c = _ssl._SSLContext(_ssl.PROTOCOL_TLS_SERVER)
for m in ('set_client_sigalgs', 'set_server_sigalgs'):
    f = getattr(c, m)
    print(m, f.__doc__, f.__text_signature__)
    for s in ['', 'x', 'ed25519', 'ED25519', 'ed448', 'ECDSA+SHA256', 'ecdsa+sha256', 'RSA+SHA256', 'SHA256+RSA',
              'rsa_pss_rsae_sha256', 'RSA-PSS+SHA256', 'PSS+SHA256', 'pss+sha256', 'RSA-PSS+SHA1', 'RSA-PSS+SHA224',
              'ECDSA+SHA256:ed25519', 'ed25519:', ':ed25519', 'ed25519::ed448', 'ed25519:x', '?x', '?x:ed25519', '?ed25519',
              '??ed25519', '?', 'x:?ed25519', 'ecdsa_secp256r1_sha256', 'ecdsa_secp256r1_sha384', 'ecdsa_secp256r1_sha256 ',
              ' ed25519', 'ed25519 : ed448', 'ed25519 ed448', 'ECDSA+SHA1', 'ECDSA+SHA224', 'ECDSA+SHA384', 'ECDSA+SHA512',
              'ECDSA+SHA-256', 'ECDSA+SHA3-256', 'ECDSA+MD5', 'RSA+SHA1', 'DSA+SHA1', 'DSA+SHA512', 'RSA+RIPEMD160',
              'EdDSA+SHA256', 'ED25519+SHA256', 'ed25519+', '+SHA256', 'ECDSA+', 'RSA+SHA256+SHA1', 'ECDSA',
              'SHA256', '0x0403', 'mldsa44', 'MLDSA65', 'mldsa87', 'gostr34102012_256', 'rsa_pkcs1_md5_sha1',
              'rsa_pkcs1_sha1', 'rsa_pkcs1_sha224', 'rsa_pss_pss_sha384', 'ecdsa_brainpoolP256r1tls13_sha256',
              'ecdsa_brainpoolP256r1_sha256', 'dsa_sha256', 'ecdsa_sha1', 'ecdsa_sha224', 'RSA+SHA256:RSA-PSS+SHA384',
              'A' * 70, 'RSA+SHA256:?bogus', 'ECDSA+SHA384:?x:ed448', ':'.join(['ed25519'] * 40)]:
        print(m, repr(s)[:40], run(f, s))
    for a in [None, 1, b'ed25519', ['ed25519'], 'ed25519\x00', object]:
        print(m, repr(a), run(f, a))
    print(m, run(f))
    print(m, run(f, 'ed25519', 'ed448'))
    print(m, run(f, sigalgslist='ed25519'))
`)
}

func TestSSLSigalgHandshakeSameAsCPython(t *testing.T) {
	needsOpenSSL35(t)
	// The signature algorithm of the peer is read from the handshake by OpenSSL and derived
	// from the peer's certificate here, so these use the default preferences of the peer.
	// A server context's set_client_sigalgs and a client context's set_server_sigalgs
	// act on what the other endpoint signs with, which crypto/tls cannot be told, so
	// only the restrictions of the endpoint's own signature are tried.
	checkSameAsCPython(t, sslGroupsPrelude+`
def sigtrial(label, cfg, cert='keycert3.pem', client_cert=None, peers=False):
    try:
        c, s, ci, co, si, so = pair(cfg=cfg, cert=cert, client_cert=client_cert)
        print(label, run(c.server_sigalg), run(c.client_sigalg), run(s.server_sigalg), run(s.client_sigalg))
        ok, err = handshake(c, s, ci, co, si, so)
        if ok and peers:
            print(label, c.version(), run(c.server_sigalg), run(c.client_sigalg), run(s.server_sigalg), run(s.client_sigalg))
        elif ok:
            # what each endpoint signed with: the client's client_sigalg, the server's server_sigalg
            print(label, c.version(), run(c.client_sigalg), run(s.server_sigalg))
        else:
            print(label, err)
    except BaseException as e:
        print(label, type(e).__name__, e)

c, s, ci, co, si, so = pair()
print(c.client_sigalg.__doc__, c.client_sigalg.__text_signature__, run(c.client_sigalg, 1))
print(c.server_sigalg.__doc__, c.server_sigalg.__text_signature__, run(c.server_sigalg, 1))
sigtrial('default rsa', None, peers=True)
sigtrial('default ecc', None, cert='keycertecc.pem', peers=True)
for sa in ['rsa_pss_rsae_sha384', 'RSA-PSS+SHA512', 'rsa_pss_rsae_sha256:rsa_pss_rsae_sha512', 'ed25519', 'ECDSA+SHA256',
           'rsa_pkcs1_sha256', 'ed448', 'rsa_pss_rsae_sha256']:
    sigtrial('server ctx set_server_sigalgs, rsa server ' + sa, lambda cc, sc, sa=sa: sc.set_server_sigalgs(sa))
    sigtrial('client ctx set_client_sigalgs, rsa server ' + sa, lambda cc, sc, sa=sa: cc.set_client_sigalgs(sa))
sigtrial('server ecc', lambda cc, sc: sc.set_server_sigalgs('ecdsa_secp384r1_sha384'), cert='keycertecc.pem')
for sa in ['rsa_pss_rsae_sha384', 'rsa_pss_rsae_sha256:rsa_pss_rsae_sha512', 'RSA-PSS+SHA512']:
    sigtrial('client cert client_sigalgs ' + sa, lambda cc, sc, sa=sa: cc.set_client_sigalgs(sa), client_cert='keycert3.pem')
    sigtrial('client cert server_sigalgs ' + sa, lambda cc, sc, sa=sa: cc.set_server_sigalgs(sa), client_cert='keycert3.pem')
sigtrial('client cert ecc', None, client_cert='keycertecc.pem', peers=True)
`)
}

func TestSSLSetCiphersuitesSameAsCPython(t *testing.T) {
	needsOpenSSL35(t)
	// A TLS 1.2 name or a signalling suite in the list is left out: OpenSSL keeps it in
	// get_ciphers. crypto/tls picks the TLS 1.3 suite itself, so no handshake is compared.
	checkSameAsCPython(t, sslGroupsPrelude+`
def names(c):
    return [x['name'] for x in c.get_ciphers() if x['protocol'] == 'TLSv1.3']
c = _ssl._SSLContext(_ssl.PROTOCOL_TLS_CLIENT)
print(c.set_ciphersuites.__doc__, c.set_ciphersuites.__text_signature__)
print(names(c))
for s in ['', 'x', 'TLS_AES_128_GCM_SHA256', 'TLS_AES_128_GCM_SHA256:TLS_CHACHA20_POLY1305_SHA256',
          'TLS_AES_128_GCM_SHA256:bad', 'ECDHE-RSA-AES128-GCM-SHA256', 'TLS_AES_128_CCM_SHA256',
          'TLS_AES_128_CCM_8_SHA256:TLS_AES_128_GCM_SHA256', 'TLS_AES_256_GCM_SHA384:', ':TLS_AES_128_GCM_SHA256',
          '!TLS_AES_128_GCM_SHA256', 'tls_aes_128_gcm_sha256', 'TLS_SHA256_SHA256', 'TLS_SHA384_SHA384',
          'TLS_AES_128_GCM_SHA256 ', ' TLS_AES_128_GCM_SHA256', 'TLS_AES_128_GCM_SHA256,TLS_AES_256_GCM_SHA384',
          'TLS_AES_128_GCM_SHA256 TLS_AES_256_GCM_SHA384', 'TLS_AES_128_GCM_SHA256:TLS_AES_128_GCM_SHA256',
          'A' * 100 + ':TLS_AES_128_GCM_SHA256', 'TLS_RSA_WITH_AES_128_CBC_SHA', 'TLS_FALLBACK_SCSV']:
    print(repr(s)[:50], run(c.set_ciphersuites, s), names(c))
for a in [None, 1, b'x', ['x'], 'TLS_AES_128_GCM_SHA256\x00']:
    print(repr(a), run(c.set_ciphersuites, a))
c.set_ciphersuites('TLS_AES_128_CCM_SHA256:TLS_SHA256_SHA256:TLS_AES_128_CCM_8_SHA256:TLS_SHA384_SHA384')
print([d for d in c.get_ciphers() if d['protocol'] == 'TLSv1.3'])
`)
}

func TestSSLKTLSAndSendfileSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslGroupsPrelude+`
c, s, ci, co, si, so = pair()
print(handshake(c, s, ci, co, si, so))
for m in ('uses_ktls_for_send', 'uses_ktls_for_recv', 'sendfile'):
    f = getattr(c, m)
    print(m, f.__doc__, f.__text_signature__)
print(run(c.uses_ktls_for_send), run(c.uses_ktls_for_recv), run(c.uses_ktls_for_send, 1))
print(run(c.sendfile, 0, 0, 10))
print(run(c.sendfile, 0, 0, 10, 0))
print(run(c.sendfile))
print(run(c.sendfile, 0, 0, 1, 0, 0))
for a in [('x', 0, 1), (0, 'x', 1), (0, 0, 'x'), (0, 0, -1), (0, 2**70, 1), (2**40, 0, 1), (0, 0, 1, 2**40), (0, 0, 1, 'x')]:
    print(a, run(c.sendfile, *a))
`)
}

func TestSSLDeleteAttributesSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslGroupsPrelude+`
ctx = _ssl._SSLContext(_ssl.PROTOCOL_TLS_SERVER)
sock = ctx._wrap_bio(_ssl.MemoryBIO(), _ssl.MemoryBIO(), True)
class C(_ssl._SSLContext): pass
sub = C(_ssl.PROTOCOL_TLS_SERVER)
for name in ['verify_mode', 'verify_flags', 'minimum_version', 'maximum_version', 'num_tickets', 'options',
             '_host_flags', 'check_hostname', 'sni_callback', 'keylog_filename', '_msg_callback']:
    def d(o=ctx, name=name): delattr(o, name)
    print(name, run(d), run(d, sub) if False else run(lambda: delattr(sub, name)))
for name in ['context', 'owner', 'session']:
    print(name, run(lambda: delattr(sock, name)))
f = lambda *a: None
ctx._msg_callback = f
print(run(setattr, ctx, '_msg_callback', 1), ctx._msg_callback is f)
print(run(setattr, ctx, '_msg_callback', None), ctx._msg_callback)
`)
}

func TestSSLSocketGoneSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslGroupsPrelude+`
import socket, gc
def mk():
    cc = _ssl._SSLContext(_ssl.PROTOCOL_TLS_CLIENT)
    cc.check_hostname = False
    cc.verify_mode = _ssl.CERT_NONE
    a, b = socket.socketpair()
    return cc._wrap_socket(a, False, 'localhost'), a, b
for mode in ('close', 'detach', 'gc'):
    for op in ('do_handshake', 'read', 'write', 'shutdown', 'pending', 'getpeercert', 'cipher', 'version'):
        s, a, b = mk()
        if mode == 'close':
            a.close()
        elif mode == 'detach':
            a.detach()
        else:
            del a
            gc.collect()
        args = {'read': (1,), 'write': (b'x',)}.get(op, ())
        print(mode, op, run(getattr(s, op), *args))
`)
}

func TestSSLSendfileSocketSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslGroupsPrelude+`
import socket, gc
cc = _ssl._SSLContext(_ssl.PROTOCOL_TLS_CLIENT)
cc.check_hostname = False
cc.verify_mode = _ssl.CERT_NONE
def show(label, f, *a):
    try:
        f(*a)
    except BaseException as e:
        print(label, type(e).__name__, e.args, e.errno, str(e))
bio = cc._wrap_bio(_ssl.MemoryBIO(), _ssl.MemoryBIO(), False, 'localhost')
show('bio', bio.sendfile, 0, 0, 10)
for mode in ('open', 'close', 'detach', 'gc', 'timeout'):
    a, b = socket.socketpair()
    s = cc._wrap_socket(a, False, 'localhost')
    if mode == 'close':
        a.close()
    elif mode == 'detach':
        a.detach()
    elif mode == 'gc':
        del a
        gc.collect()
    elif mode == 'timeout':
        a.settimeout(0.2)
    show(mode, s.sendfile, 0, 0, 10)
`)
}
