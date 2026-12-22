//go:build !orochi_nossl

package vm

import "testing"

const sslSPKIPrelude = sslGroupsPrelude

func TestSSLDistrustedSPKISameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslSPKIPrelude+`
import zipfile, tempfile
for mode in (_ssl.CERT_REQUIRED, _ssl.CERT_NONE):
    with tempfile.TemporaryDirectory() as tmp:
        with zipfile.ZipFile(os.path.join(base, 'distrusted.zip')) as z:
            z.extractall(tmp, pwd=b'Brave Sir Robin')
        d = os.path.join(tmp, 'distrusted')
        cc = _ssl._SSLContext(_ssl.PROTOCOL_TLS_CLIENT)
        sc = _ssl._SSLContext(_ssl.PROTOCOL_TLS_SERVER)
        cc.load_verify_locations(os.path.join(d, 'distrusted_root.pem'))
        sc.load_cert_chain(os.path.join(d, 'distrusted_keycert.pem'))
    cc.check_hostname = mode != _ssl.CERT_NONE
    cc.verify_mode = mode
    ci, co, si, so = _ssl.MemoryBIO(), _ssl.MemoryBIO(), _ssl.MemoryBIO(), _ssl.MemoryBIO()
    c = cc._wrap_bio(ci, co, False, 'localhost')
    s = sc._wrap_bio(si, so, True)
    try:
        for _ in range(20):
            for obj, outp, other in ((c, co, si), (s, so, ci)):
                try:
                    obj.do_handshake()
                except _ssl.SSLWantReadError:
                    pass
                if outp.pending:
                    other.write(outp.read(outp.pending))
        print(mode, 'handshake done', c.version() is not None)
    except _ssl.SSLCertVerificationError as e:
        print(mode, 'verify', e.verify_code, e.verify_message, str(e))
`)
}

// A server verifying the certificate of a client rejects a chain with a
// distrusted key the same way, in every verify mode that asks for one.
func TestSSLDistrustedSPKIClientCertSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslSPKIPrelude+`
import zipfile, tempfile
with tempfile.TemporaryDirectory() as tmp:
    with zipfile.ZipFile(os.path.join(base, 'distrusted.zip')) as z:
        z.extractall(tmp, pwd=b'Brave Sir Robin')
    d = os.path.join(tmp, 'distrusted')
    for mode in (_ssl.CERT_REQUIRED, _ssl.CERT_OPTIONAL, _ssl.CERT_NONE):
        sc = _ssl._SSLContext(_ssl.PROTOCOL_TLS_SERVER)
        sc.load_cert_chain(os.path.join(base, 'keycert3.pem'))
        sc.load_verify_locations(os.path.join(d, 'distrusted_root.pem'))
        sc.verify_mode = mode
        cc = _ssl._SSLContext(_ssl.PROTOCOL_TLS_CLIENT)
        cc.check_hostname = False
        cc.verify_mode = _ssl.CERT_NONE
        cc.load_cert_chain(os.path.join(d, 'distrusted_keycert.pem'))
        ci, co, si, so = _ssl.MemoryBIO(), _ssl.MemoryBIO(), _ssl.MemoryBIO(), _ssl.MemoryBIO()
        c = cc._wrap_bio(ci, co, False, 'localhost')
        s = sc._wrap_bio(si, so, True)
        res = []
        for _ in range(30):
            for obj, outp, other, n in ((c, co, si, 'c'), (s, so, ci, 's')):
                try:
                    obj.do_handshake()
                    res.append(n + ' done')
                except _ssl.SSLWantReadError:
                    pass
                except _ssl.SSLError as e:
                    res.append((n, type(e).__name__, getattr(e, 'verify_code', None), str(e)))
                    break
                if outp.pending:
                    other.write(outp.read(outp.pending))
            else:
                continue
            break
        print(mode, res[:4])
`)
}
