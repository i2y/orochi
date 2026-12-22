//go:build (darwin || linux) && !orochi_nossl

package vm

import "testing"

const sslReentryPrologue = `
import os, socket, ssl, threading, time
base = '../../third_party/cpython-src/Lib/test/certdata'
sc = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
sc.load_cert_chain(os.path.join(base, 'keycert3.pem'))
cc = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
cc.check_hostname = False
cc.verify_mode = ssl.CERT_NONE
def step(f, *args):
    try:
        return 'ok', f(*args)
    except ssl.SSLError as e:
        return type(e).__name__, str(e)
def shake(s, c):
    todo = [c, s]
    for _ in range(10):
        for o in list(todo):
            if step(o.do_handshake)[0] != 'SSLWantReadError':
                todo.remove(o)
    return not todo
`

// TestSSLSharedIncomingBIO reads one incoming MemoryBIO with several
// SSLObjects: each of them raises SSLWantReadError when it is empty, also
// when another one waited for it before.
func TestSSLSharedIncomingBIO(t *testing.T) {
	checkChildSameAsCPython(t, sslReentryPrologue+`
a, b = ssl.MemoryBIO(), ssl.MemoryBIO()
objs = [sc.wrap_bio(a, b, server_side=True) for _ in range(4)]
for _ in range(3):
    print({step(o.do_handshake)[0] for o in objs})
    a.write(b'\x16')
    print({step(o.do_handshake)[0] for o in reversed(objs)})
a.write_eof()
print('SSLWantReadError' in {step(o.do_handshake)[0] for o in objs})
`)
}
