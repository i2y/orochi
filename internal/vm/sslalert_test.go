//go:build !orochi_nossl

package vm

import "testing"

const sslAlertPrelude = `import ssl, sys, os
sys.unraisablehook = lambda u: print('  unraisable', type(u.exc_value).__name__, u.err_msg.split(' at 0x')[0])
base = '../../third_party/cpython-src/Lib/test/certdata/'

def handshake(cc, sc, name='localhost'):
    ci, co, si, so = (ssl.MemoryBIO() for _ in range(4))
    c = cc.wrap_bio(ci, co, server_hostname=name)
    s = sc.wrap_bio(si, so, server_side=True)
    ended = {}
    for _ in range(10):
        for who, obj, out, other in ('client', c, co, si), ('server', s, so, ci):
            if who not in ended:
                try:
                    obj.do_handshake()
                    ended[who] = 'ok'
                except ssl.SSLWantReadError:
                    pass
                except ssl.SSLError as e:
                    ended[who] = type(e).__name__, e.reason
            data = out.read()
            if data:
                other.write(data)
    print('  client', ended.get('client'), 'server', ended.get('server'))

def contexts(version, cert='keycert3.pem'):
    sc = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    sc.load_cert_chain(base + cert)
    cc = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
    cc.check_hostname = False
    cc.verify_mode = ssl.CERT_NONE
    sc.maximum_version = version
    return cc, sc

V2, V3 = ssl.TLSVersion.TLSv1_2, ssl.TLSVersion.TLSv1_3
`

// TestSSLServernameCallbackAlert tests the alert that a client gets for each
// kind of failure of the servername callback.
func TestSSLServernameCallbackAlert(t *testing.T) {
	checkSameAsCPython(t, sslAlertPrelude+`
for version in V2, V3:
    for result in list(range(0, 130)) + [255, 256, 296, -1, 2**32 + 49, 2**70, True, 'text', 1.5, KeyError('x')]:
        # OpenSSL reads a fatal close_notify as a warning in TLS 1.2 only.
        if result is not True and result == 0:
            continue
        print(version.name, repr(result))
        cc, sc = contexts(version)
        def callback(sock, name, ctx):
            if isinstance(result, Exception):
                raise result
            return result
        sc.sni_callback = callback
        handshake(cc, sc)
`)
}

// TestSSLVerifyAlert tests the alert for a certificate that fails the
// verification in a TLS 1.2 handshake.
func TestSSLVerifyAlert(t *testing.T) {
	checkSameAsCPython(t, sslAlertPrelude+`
def client(label, cert, ca, name='localhost', flags=0, crl=None):
    print('client verifies', label)
    cc, sc = contexts(V2, cert)
    cc.check_hostname = True
    cc.verify_mode = ssl.CERT_REQUIRED
    if ca:
        cc.load_verify_locations(base + ca)
    if crl:
        cc.load_verify_locations(base + crl)
    cc.verify_flags |= flags
    handshake(cc, sc, name)

client('no ca', 'keycert3.pem', None)
client('self-signed', 'keycert.pem', None)
client('ok', 'keycert3.pem', 'pycacert.pem')
client('hostname', 'keycert3.pem', 'pycacert.pem', 'example.org')
client('ip address', 'keycert3.pem', 'pycacert.pem', '127.0.0.1')
client('no crl', 'keycert3.pem', 'pycacert.pem', flags=ssl.VERIFY_CRL_CHECK_LEAF)
client('crl', 'keycert3.pem', 'pycacert.pem', flags=ssl.VERIFY_CRL_CHECK_LEAF, crl='revocation.crl')

def server(label, cert, ca, flags=0):
    print('server verifies', label)
    cc, sc = contexts(V2)
    if cert:
        cc.load_cert_chain(base + cert)
    sc.verify_mode = ssl.CERT_REQUIRED
    if ca:
        sc.load_verify_locations(base + ca)
    sc.verify_flags |= flags
    handshake(cc, sc)

server('ok', 'keycert3.pem', 'pycacert.pem')
server('no ca', 'keycert3.pem', 'keycert.pem')
server('self-signed', 'keycert2.pem', 'pycacert.pem')
server('no crl', 'keycert3.pem', 'pycacert.pem', ssl.VERIFY_CRL_CHECK_LEAF)
`)
}
