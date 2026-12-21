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
