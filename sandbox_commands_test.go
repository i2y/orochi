//go:build darwin || linux

package orochi

import (
	"context"
	"os"
	"strconv"
	"testing"

	"github.com/i2y/orochi/stdlib"
)

// TestSandboxDescriptorCommands checks the commands of fcntl.fcntl and
// fcntl.ioctl that programs use, in a sandbox. TestSandboxCommands of
// internal/vm checks which others are refused.
func TestSandboxDescriptorCommands(t *testing.T) {
	rw := t.TempDir()
	host, err := os.Open(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	it := startTestInterpreter(t, func(o *Options) {
		o.Path, o.Stdlib = nil, stdlib.FS
		o.Sandbox = &Sandbox{Write: []string{rw}}
	})
	if err := it.Exec(context.Background(), "RW, HOST = "+pyStr(rw)+", "+strconv.Itoa(int(host.Fd()))+`
import array, errno, fcntl, os, pathlib, struct, sys, termios
r, w = os.pipe()
os.write(w, b'x' * 77)
f = os.open(RW + '/f', os.O_RDWR | os.O_CREAT)
os.write(f, b'y' * 88)
buf = array.array('i', [0])
assert fcntl.ioctl(r, termios.FIONREAD, buf) == 0 and buf[0] == 77
assert struct.unpack('i', fcntl.ioctl(r, termios.FIONREAD, bytes(4))) == (77,)
large = bytearray(2000)
assert fcntl.ioctl(r, termios.FIONREAD, large) == 0 and large[0] == 77
fcntl.ioctl(r, termios.FIONBIO, struct.pack('i', 1))
assert fcntl.fcntl(r, fcntl.F_GETFL) & os.O_NONBLOCK
fcntl.fcntl(r, fcntl.F_SETFL, 0)
assert not fcntl.fcntl(r, fcntl.F_GETFL) & os.O_NONBLOCK
fcntl.fcntl(r, fcntl.F_SETFD, 0)
assert fcntl.fcntl(r, fcntl.F_GETFD) == 0
fcntl.ioctl(r, termios.FIOCLEX)
assert fcntl.fcntl(r, fcntl.F_GETFD) == fcntl.FD_CLOEXEC
fd = fcntl.fcntl(r, fcntl.F_DUPFD_CLOEXEC, 100)
assert fd >= 100
os.close(fd)
fcntl.lockf(f, fcntl.LOCK_EX); fcntl.lockf(f, fcntl.LOCK_UN)
if sys.platform == 'darwin':
    lock = struct.pack('qqihh', 0, 0, 0, fcntl.F_WRLCK, 0)
    assert fcntl.fcntl(f, fcntl.F_GETPATH, bytes(1024)).rstrip(b'\0').endswith(b'/f')
    fcntl.fcntl(f, fcntl.F_FULLFSYNC); fcntl.fcntl(f, fcntl.F_NOCACHE, 1); fcntl.fcntl(f, fcntl.F_RDAHEAD, 0)
else:
    lock = struct.pack('hhllhh', fcntl.F_WRLCK, 0, 0, 0, 0, 0) # the example of the documentation
    assert fcntl.fcntl(r, fcntl.F_GETPIPE_SZ) > 0
    try:
        fcntl.ioctl(f, fcntl.FICLONE, HOST)
    except OSError as e:
        assert e.errno == errno.EBADF, e
    else:
        raise AssertionError('a descriptor of the program')
fcntl.fcntl(f, fcntl.F_SETLK, lock)
assert pathlib.Path(RW, 'f').copy(pathlib.Path(RW, 'g')).read_bytes() == b'y' * 88
`); err != nil {
		t.Errorf("%v\n%s", err, it.stderr.String())
	}
}
