package orochi

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSandboxNestedSocketCalls checks that a socket call goes to the path
// that the sandbox allowed when Python code that runs within the call makes
// another one and then opens files: the address of the first call names a
// descriptor, whose number no other file may get before the call ends.
func TestSandboxNestedSocketCalls(t *testing.T) {
	ro, rw := t.TempDir(), t.TempDir()
	for _, dir := range []string{ro, rw} {
		l, err := net.Listen("unix", filepath.Join(dir, "stream"))
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
	}
	other, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: filepath.Join(ro, "dgram"), Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()

	got := runSandboxed(t, Sandbox{Read: []string{ro}, Write: []string{rw}}, nil, map[string]string{"RO": ro, "RW": rw}, `
import socket
STREAM, DGRAM = socket.SOCK_STREAM, socket.SOCK_DGRAM
receiver = socket.socket(socket.AF_UNIX, DGRAM)
receiver.bind(RW + '/dgram')
receiver.setblocking(False)
within = None  # what the next audit event of a socket call runs

def hook(event, args):
    global within
    if within and event in ('socket.connect', 'socket.sendto', 'socket.sendmsg'):
        f, within = within, None
        f()
sys.addaudithook(hook)

def nested(kind):
    "another call with an address, then descriptors of a socket that only has a Read entry"
    def f():
        with socket.socket(socket.AF_UNIX, STREAM) as s:
            s.connect(RW + '/stream')
        for _ in range(4):
            opened.append(os.open(RO + '/' + kind, os.O_PATH))
        for _ in range(8):
            opened.append(os.dup(opened[0]))
    return f

def call(label, kind, f, hooked=True):
    global within, opened
    opened = []
    if hooked:
        within = nested('stream' if kind == STREAM else 'dgram')
    with socket.socket(socket.AF_UNIX, kind) as s:
        try:
            r = f(s)
            if kind == STREAM:
                r = r, s.getpeername() == RW + '/stream'
            else:
                r = r, receiver.recv(100)
        except OSError as e:
            r = type(e).__name__
    print(label, r, len(opened))
    for fd in opened:
        os.close(fd)

def parts():
    nested('dgram')()
    yield b'by '
    yield b'parts'

def denied(kind, f):
    with socket.socket(socket.AF_UNIX, kind) as s:
        try:
            print('denied', f(s))
        except OSError as e:
            print('denied', type(e).__name__)

call('connect', STREAM, lambda s: s.connect(RW + '/stream'))
call('connect_ex', STREAM, lambda s: s.connect_ex(RW + '/stream'))
call('sendto', DGRAM, lambda s: s.sendto(b'to', RW + '/dgram'))
call('sendmsg', DGRAM, lambda s: s.sendmsg([b'msg'], [], 0, RW + '/dgram'))
call('sendmsg parts', DGRAM, lambda s: s.sendmsg(parts(), [], 0, RW + '/dgram'), hooked=False)
denied(STREAM, lambda s: s.connect(RO + '/stream'))
denied(DGRAM, lambda s: s.sendto(b'to', RO + '/dgram'))
receiver.close()
`)
	checkLines(t, got, `
		connect (None, True) 12
		connect_ex (0, True) 12
		sendto (2, b'to') 12
		sendmsg (3, b'msg') 12
		sendmsg parts (8, b'by parts') 12
		denied PermissionError
		denied PermissionError`)

	// The calls have closed the descriptors that their addresses named. Others of
	// the process come and go, as what earlier tests left is closed.
	fds, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Fatal(err)
	}
	for _, fd := range fds {
		name, _ := os.Readlink("/proc/self/fd/" + fd.Name())
		if strings.HasPrefix(name, ro) || strings.HasPrefix(name, rw) {
			t.Errorf("a descriptor of %s is still open", name)
		}
	}
}
