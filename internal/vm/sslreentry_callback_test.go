//go:build (darwin || linux) && !orochi_nossl

package vm

import "testing"

// TestSSLHandshakeInServernameCallback calls do_handshake() from the
// servername callback of the same object. The handshake goes on after it;
// with OpenSSL, a write of the server raises SSLEOFError then.
func TestSSLHandshakeInServernameCallback(t *testing.T) {
	checkChildSameAsCPython(t, sslReentryPrologue+`
log = []
def callback(sslobj, name, ctx):
    log.append(name)
    log.append(step(sslobj.do_handshake))
sc.sni_callback = callback
a, b = ssl.MemoryBIO(), ssl.MemoryBIO()
s, c = sc.wrap_bio(a, b, server_side=True), cc.wrap_bio(b, a, server_hostname='localhost')
print(shake(s, c), log)
`)
	checkChild(t, sslReentryPrologue+`
log = []
def callback(sslobj, name, ctx):
    log.append(name)
    log.append(step(sslobj.do_handshake)[0])
sc.sni_callback = callback
x, y = socket.socketpair()
def server():
    with sc.wrap_socket(x, server_side=True) as s:
        s.sendall(b'hello')
t = threading.Thread(target=server)
t.start()
with cc.wrap_socket(y, server_hostname='localhost') as c:
    print(c.recv(5), log)
t.join()
`, "b'hello' ['localhost', 'SSLError']\n", "", 0)
}

// TestSSLWriteInServernameCallback writes to an object from its servername
// callback. OpenSSL sends the data before the ServerHello, in the clear, and
// the client gives up; orochi takes no data, and the handshake goes on.
func TestSSLWriteInServernameCallback(t *testing.T) {
	checkChild(t, sslReentryPrologue+`
log = []
def callback(sslobj, name, ctx):
    log.append(step(sslobj.write, b'x')[0])
sc.sni_callback = callback
a, b = ssl.MemoryBIO(), ssl.MemoryBIO()
s, c = sc.wrap_bio(a, b, server_side=True), cc.wrap_bio(b, a, server_hostname='localhost')
print(shake(s, c), log)
print(s.write(b'x'), c.read(5))
`, "True ['SSLWantReadError']\n1 b'x'\n", "", 0)
}
