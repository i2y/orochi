//go:build (darwin || linux) && !orochi_nossl

package vm

import "testing"

// TestSSLSocketReadersTimeOut reads one SSLSocket that has a timeout from
// several threads: each of them times out. With CPython one can get another
// error, as OpenSSL's objects are not for several threads at once.
func TestSSLSocketReadersTimeOut(t *testing.T) {
	checkChild(t, sslReentryPrologue+`
x, y = socket.socketpair()
done = threading.Event()
def server():
    with sc.wrap_socket(x, server_side=True):
        done.wait()
t = threading.Thread(target=server)
t.start()
c = cc.wrap_socket(y, server_hostname='localhost')
c.settimeout(.02)
def read():
    n = 0
    for _ in range(30):
        try:
            c.recv(10)
        except TimeoutError:
            n += 1
    counts.append(n)
counts = []
readers = [threading.Thread(target=read) for _ in range(4)]
for r in readers:
    r.start()
for r in readers:
    r.join()
print(counts)
done.set()
t.join()
c.close()
`, "[30, 30, 30, 30]\n", "", 0)
}
