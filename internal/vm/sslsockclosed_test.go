//go:build !orochi_nossl && !windows

package vm

import "testing"

// A socket closed while a handshake waits for the peer: the signal handler
// runs between the SSL call and PySSL_select, which then finds the socket
// closed. Only the handshake wraps its message with the file and line
// (ERRSTR), where the other operations raise the bare text.
func TestSSLHandshakeSocketClosedSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import _ssl, socket, threading, signal
cc = _ssl._SSLContext(_ssl.PROTOCOL_TLS_CLIENT)
cc.check_hostname = False
cc.verify_mode = _ssl.CERT_NONE
main = threading.get_ident()
a, b = socket.socketpair()
a.settimeout(5.0)
s = cc._wrap_socket(a, False, 'localhost')
def handler(sig, frame):
    a.close()
signal.signal(signal.SIGUSR1, handler)
timer = threading.Timer(0.3, lambda: signal.pthread_kill(main, signal.SIGUSR1))
timer.start()
try:
    s.do_handshake()
except BaseException as e:
    print(type(e).__name__, e.args, e.errno, str(e))
timer.join()
b.close()
`)
}
