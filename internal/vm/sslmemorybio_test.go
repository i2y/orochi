//go:build !orochi_nossl

package vm

import "testing"

const sslMemoryBIOPrelude = `
import ssl, warnings
warnings.simplefilter('ignore')
base = '../../third_party/cpython-src/Lib/test/certdata/'
S = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER); S.load_cert_chain(base + 'keycert3.pem')
C = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT); C.load_verify_locations(base + 'pycacert.pem')
def pair(S=S, C=C):
    # The outgoing BIO of each side is the incoming one of the other.
    a, b = ssl.MemoryBIO(), ssl.MemoryBIO()
    s = S.wrap_bio(a, b, server_side=True); c = C.wrap_bio(b, a, server_hostname='localhost')
    return a, b, s, c
def show(f, *args):
    try: return f(*args)
    except Exception as e: return type(e).__name__, str(e)
def handshake(s, c):
    r = []
    for _ in range(4):
        for name, o in (('C', c), ('S', s)):
            x = show(o.do_handshake)
            r.append((name, x if x is None else x[0]))
    return r
`

func TestSSLSharedMemoryBIOSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslMemoryBIOPrelude+`
a, b, s, c = pair()
print(handshake(s, c)[-2:], s.version(), c.version())
for i in range(3):
    print(c.write(b'x' * 20), s.read(5), s.pending(), s.read(100), show(s.read, 1))
    print(s.write(b'yz'), c.read(), show(c.read))
print(show(c.unwrap)[0], show(s.unwrap), show(c.unwrap))
`)
}

func TestSSLHandshakeAfterReadSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslMemoryBIOPrelude+`
a, b, s, c = pair()
handshake(s, c)
for o in (s, c):
    # The read wants input; the handshake is done all the same.
    print(show(o.read), show(o.do_handshake), show(o.read), show(o.do_handshake))
c.write(b'abc'); print(s.do_handshake(), s.read(), s.do_handshake())
`)
}

func TestSSLWriteAfterWriteEOFSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslMemoryBIOPrelude+`
a, b, s, c = pair()
handshake(s, c)
a.write_eof()
print(a.eof, show(a.write, b'x'))
print(show(c.write, b'abc'), show(s.read), a.pending, a.eof)
`)
}

func TestSSLGetGroupsVersionsSameAsCPython(t *testing.T) {
	needsOpenSSL35(t)
	checkSameAsCPython(t, sslMemoryBIOPrelude+`
V = ssl.TLSVersion
for lo in (None, V.MINIMUM_SUPPORTED, V.TLSv1, V.TLSv1_2, V.TLSv1_3, V.MAXIMUM_SUPPORTED):
    for hi in (None, V.MINIMUM_SUPPORTED, V.TLSv1_1, V.TLSv1_2, V.TLSv1_3, V.MAXIMUM_SUPPORTED):
        c = ssl.SSLContext(ssl.PROTOCOL_TLS)
        if lo is not None: c.minimum_version = lo
        if hi is not None: c.maximum_version = hi
        print(lo, hi, c.get_groups(), c.get_groups(include_aliases=True))
`)
}

func TestSSLFixedVersionContextSameAsCPython(t *testing.T) {
	needsOpenSSL35(t)
	checkSameAsCPython(t, sslMemoryBIOPrelude+`
S2 = ssl.SSLContext(ssl.PROTOCOL_TLSv1_2); S2.load_cert_chain(base + 'keycert3.pem')
print(S2.minimum_version, S2.maximum_version, len(S2.get_groups()))
print(show(setattr, S2, 'minimum_version', ssl.TLSVersion.TLSv1_2))
a, b, s, c = pair(S2)
print(handshake(s, c)[-2:], s.version(), c.version())
`)
}

// CPython has PROTOCOL_TLSv1 and PROTOCOL_TLSv1_1 when its OpenSSL has the
// methods of these versions.
func TestSSLProtocolConstants(t *testing.T) {
	got, errout, _ := runOrochi(`
import ssl, _ssl
print(ssl.HAS_TLSv1, ssl.HAS_TLSv1_1, [n for m in (ssl, _ssl) for n in dir(m) if n.startswith('PROTOCOL_TLSv1')])
`)
	if want := "False False ['PROTOCOL_TLSv1_2', 'PROTOCOL_TLSv1_2']\n"; got != want || errout != "" {
		t.Errorf("got %q, stderr %q, want %q", got, errout, want)
	}
}

func TestSSLLoadErrorsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslMemoryBIOPrelude+`
def pwd(): print('called'); return 'somepass'
def err(f, *args):
    try: return f(*args)
    except Exception as e: return type(e).__name__, str(e), e.errno, e.filename, getattr(e, 'reason', None)
# The chain is loaded before the key file is opened.
for cert in ('ssl_key.pem', 'badcert.pem', 'ssl_cert.pem', 'nonexist'):
    for key in ('nonexist', 'nonexist2', '', 'ssl_key.passwd.pem', 'badkey.pem'):
        print(cert, key, err(S.load_cert_chain, base + cert, base + key, pwd))
print(err(S.load_dh_params, base + 'keycert.pem'))
`)
}
