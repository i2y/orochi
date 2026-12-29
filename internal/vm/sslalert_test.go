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

// TestSSLServerWithoutCertificate tests the version, the error and the alert of
// a server that has no certificate, or gets one, or loses it, in the servername
// callback or by a new context.
func TestSSLServerWithoutCertificate(t *testing.T) {
	checkSameAsCPython(t, sslAlertPrelude+`
def server(versions, cert=False):
    sc = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    sc.minimum_version, sc.maximum_version = versions
    if cert:
        sc.load_cert_chain(base + 'keycert3.pem')
    return sc

# What is done to the context sc of the server, and the context that the
# server's object gets before the handshake.
def nothing(sc, versions):
    pass
def callback(sc, versions):
    sc.sni_callback = lambda s, name, ctx: None
def callback_other(sc, versions):
    new = server(versions)
    sc.sni_callback = lambda s, name, ctx: setattr(s, 'context', new)
def callback_cert(sc, versions):
    new = server(versions, True)
    sc.sni_callback = lambda s, name, ctx: setattr(s, 'context', new)
def replaced(sc, versions):
    return server(versions)
def replaced_cert(sc, versions):
    return server(versions, True)
def callback_replaced(sc, versions):
    callback(sc, versions)
    return server(versions)
def replaced_callback(sc, versions):
    new = server(versions)
    callback(new, versions)
    return new
def verifies(sc, versions):
    sc.verify_mode = ssl.CERT_REQUIRED
def alpn(sc, versions):
    sc.set_alpn_protocols(['h2'])

class Context:
    """A server context whose objects get the context new after they are made."""
    def __init__(self, sc, new):
        self.sc, self.new = sc, new
    def wrap_bio(self, *args, **kwargs):
        s = self.sc.wrap_bio(*args, **kwargs)
        if self.new is not None:
            s.context = self.new
        return s

ranges = (V2, V3), (V2, V2), (V3, V3)
for versions in ranges:
    for client in ranges:
        for cert in False, True:
            for change in (nothing, callback, callback_other, callback_cert, replaced, replaced_cert, callback_replaced,
                           replaced_callback, verifies, alpn):
                for name in 'localhost', None:
                    print(*(v.name for v in versions + client), 'certificate' if cert else 'none', change.__name__, name)
                    sc = server(versions, cert)
                    cc = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
                    cc.check_hostname = False
                    cc.verify_mode = ssl.CERT_NONE
                    cc.minimum_version, cc.maximum_version = client
                    cc.set_alpn_protocols(['http/1.1'])
                    handshake(cc, Context(sc, change(sc, versions)), name)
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

// TestSSLFirstAlert tests an alert that is the first record a client reads:
// over sockets, and from a memory BIO that gets it in pieces or cut off.
func TestSSLFirstAlert(t *testing.T) {
	needsOpenSSL35(t)
	checkSameAsCPython(t, sslAlertPrelude+`
import socket, threading
def over_socket(label, cc, sc):
    a, b = socket.socketpair()
    a.settimeout(60)
    b.settimeout(60)
    errors = []
    def server():
        try:
            sc.wrap_socket(b, server_side=True).close()
        except ssl.SSLError as e:
            errors.append(e.reason)
        b.close()
    t = threading.Thread(target=server)
    t.start()
    try:
        cc.wrap_socket(a, server_hostname='localhost').close()
        r = 'ok'
    except OSError as e:
        r = type(e).__name__, e.args[0], e.reason, str(e).split(' (_ssl')[0]
    t.join()
    a.close()
    print(label, r, errors)

for version in V2, V3:
    cc, sc = contexts(version)
    cc.set_ecdh_curve('prime256v1')
    sc.set_ecdh_curve('secp384r1')
    over_socket('curves', cc, sc)
    for result in 0, 256, ssl.ALERT_DESCRIPTION_CLOSE_NOTIFY, ssl.ALERT_DESCRIPTION_UNRECOGNIZED_NAME, None:
        cc, sc = contexts(version)
        sc.sni_callback = lambda sock, name, ctx: result
        over_socket(result, cc, sc)

for alert in b'\x15\x03\x03\0\2\2\0', b'\x15\x03\x03\0\2\2\x28', b'\x15\x03\x03\0\2\1\0', b'\x15\x03\x01\0\2\2\x46':
    for size in 1, 2, 5, 6, 7:
        for end in 7, 6, 5, 4:
            cc, sc = contexts(V3)
            i, o = ssl.MemoryBIO(), ssl.MemoryBIO()
            c = cc.wrap_bio(i, o, server_hostname='localhost')
            results = []
            def step():
                try:
                    c.do_handshake()
                except ssl.SSLWantReadError:
                    results.append('want read')
                except ssl.SSLError as e:
                    results.append((type(e).__name__, e.args[0], e.reason))
                    return True
            step()
            for n in range(0, end, size):
                i.write(alert[n:min(n + size, end)])
                if step(): break
            else:
                i.write_eof()
                step()
            print(alert, size, end, results)
`)
}

// TestSSLFirstAlertLength tests a first record that is an alert of another
// length than two bytes, which a client refuses without waiting for more, and
// one of any length that a server gets.
func TestSSLFirstAlertLength(t *testing.T) {
	checkSameAsCPython(t, sslAlertPrelude+`
import socket
records = [b'\x15\x03\x03\0' + bytes([len(body)]) + body
           for body in (b'', b'\2', b'\2\x28\0', b'\2\x28\2\x28', b'\2\x28', b'\1\0', b'\2\0')]
# One of two bytes that is not complete is waited for, by a server too.
for record in records + [b'\x15\x03\x03\0\2', b'\x15\x03\x03\0\2\2']:
    for version in V2, V3:
        for server_side in False, True:
            cc, sc = contexts(version)
            i, o = ssl.MemoryBIO(), ssl.MemoryBIO()
            x = (sc if server_side else cc).wrap_bio(i, o, server_side=server_side)
            i.write(record)
            result = []
            for _ in range(2):
                try:
                    x.do_handshake()
                except ssl.SSLWantReadError:
                    o.read()
                    result.append('want read')
                except ssl.SSLError as e:
                    out = o.read()
                    result.append((type(e).__name__, e.args[0], e.reason, out[-7:] if out[-7:-5] + out[-4:-2] == b'\x15\x03\0\2' else ''))
                    break
            print(record, version.name, server_side, result)

# Over a socket the peer sends nothing after the record.
a, b = socket.socketpair()
a.settimeout(60)
b.sendall(b'\x15\x03\x03\0\0')
try:
    contexts(V3)[0].wrap_socket(a)
except OSError as e:
    print(type(e).__name__, e.reason)
a.close()
b.close()
`)
}
