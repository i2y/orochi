//go:build !orochi_nossl && !windows

package vm

import "testing"

// A socket closed while a handshake waits for the peer: the signal handler
// runs between the SSL call and PySSL_select, which then finds the socket
// closed. Only the handshake wraps its message with the file and line
// (ERRSTR), where the other operations raise the bare text.
func TestSSLHandshakeSocketClosedSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import _ssl, socket, threading, time, signal
cc = _ssl._SSLContext(_ssl.PROTOCOL_TLS_CLIENT)
cc.check_hostname = False
cc.verify_mode = _ssl.CERT_NONE
main = threading.get_ident()
a, b = socket.socketpair()
a.settimeout(3600)
s = cc._wrap_socket(a, False, 'localhost')
closed = []
def handler(sig, frame):
    a.close()
    closed.append(1)
signal.signal(signal.SIGUSR1, handler)
def send():
    # The ClientHello is here: the handshake waits for the answer. A signal
    # right before the system call does not end its wait, so send it again.
    b.recv(1)
    while not closed:
        signal.pthread_kill(main, signal.SIGUSR1)
        time.sleep(0.001)
sender = threading.Thread(target=send)
sender.start()
try:
    s.do_handshake()
except BaseException as e:
    print(type(e).__name__, e.args, e.errno, str(e))
sender.join()
b.close()
`)
}
