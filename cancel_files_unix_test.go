//go:build darwin || linux

package orochi

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// TestRunCancelFileWaits checks that a context that is done interrupts the
// functions of os that wait for a pipe, a socket, a counter or the lock of a
// file, as TestRunCancelInterrupts does for the other waits.
func TestRunCancelFileWaits(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	// A lock that the locks of the process (os.lockf) wait for as for those
	// of another process: one of flock on darwin, and one of an open file
	// description on linux.
	name := filepath.Join(t.TempDir(), "locked")
	f, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if runtime.GOOS == "linux" {
		const F_OFD_SETLK = 37
		err = unix.FcntlFlock(f.Fd(), F_OFD_SETLK, &unix.Flock_t{Type: unix.F_WRLCK})
	} else {
		err = unix.Flock(int(f.Fd()), unix.LOCK_EX)
	}
	if err != nil {
		t.Fatal(err)
	}
	const prelude = `
import os, socket
def full(fd):
    os.set_blocking(fd, False)
    try:
        while True:
            os.write(fd, b'x' * 512)
    except BlockingIOError:
        pass
    os.set_blocking(fd, True)
r, w = os.pipe()
fr, fw = os.pipe()
full(fw)
a, b = socket.socketpair()
full(a.fileno())
`
	tests := []struct{ name, src string }{
		{"lockf", "f = os.open(" + pyStr(name) + ", os.O_RDWR)\nos.lockf(f, os.F_LOCK, 0)\n"},
		{"fcntl.lockf", "import fcntl\nf = os.open(" + pyStr(name) + ", os.O_RDWR)\nfcntl.lockf(f, fcntl.LOCK_EX)\n"},
		{"flock", "import fcntl\nf = [os.open(" + pyStr(name+"2") + ", os.O_RDWR | os.O_CREAT) for _ in range(2)]\nfcntl.flock(f[0], fcntl.LOCK_EX)\nfcntl.flock(f[1], fcntl.LOCK_EX)\n"},
		{"readv", "os.readv(r, [bytearray(1)])\n"},
		{"writev", "os.writev(fw, [b'x' * 512])\n"},
		{"writev more than the room", "os.writev(w, [b'x' * 512, b'x' * (1 << 20)])\n"},
		{"fcntl", "import fcntl, struct, sys\nf = os.open(" + pyStr(name) + ", os.O_RDWR)\n" +
			"flock = ('qqihh', 0, 0, 0, fcntl.F_WRLCK, 0) if sys.platform == 'darwin' else ('hhqqi', fcntl.F_WRLCK, 0, 0, 0, 0)\n" +
			"fcntl.fcntl(f, fcntl.F_SETLKW, struct.pack(*flock))\n"},
		{"os.open", "os.mkfifo(" + pyStr(name+"fifo1") + ")\nos.open(" + pyStr(name+"fifo1") + ", os.O_RDONLY)\n"},
		{"open", "os.mkfifo(" + pyStr(name+"fifo2") + ")\nopen(" + pyStr(name+"fifo2") + ", 'wb')\n"},
		{"accept", "s = socket.create_server(('127.0.0.1', 0))\ns.accept()\n"},
		{"sendfile", "f = os.open(" + pyStr(name) + ", os.O_RDWR)\nos.write(f, b'data')\nos.sendfile(a.fileno(), f, 0, 4)\n"},
	}
	if runtime.GOOS == "linux" {
		tests = append(tests, []struct{ name, src string }{
			{"preadv", "os.preadv(r, [bytearray(1)], -1)\n"},
			{"pwritev", "os.pwritev(fw, [b'x' * 512], -1)\n"},
			{"splice from", "os.splice(r, fw, 4)\n"},
			{"splice to", "os.write(w, b'data')\nos.splice(r, fw, 4)\n"},
			{"eventfd_read", "os.eventfd_read(os.eventfd(0))\n"},
			{"eventfd_write", "e = os.eventfd(0)\nos.eventfd_write(e, 2**64 - 2)\nos.eventfd_write(e, 1)\n"},
			{"eventfd_write more than the room", "e = os.eventfd(0)\nos.eventfd_write(e, 2**64 - 5)\nos.eventfd_write(e, 10)\n"},
			{"timerfd", "os.read(os.timerfd_create(1), 8)\n"},
		}...)
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err, after := runInterrupted(t, it, prelude+test.src, 100*time.Millisecond)
			checkInterrupted(t, err, context.Canceled)
			if after > 2*time.Second {
				t.Fatalf("Run returned %v after the cancel", after)
			}
		})
	}
}

// TestRunCancelSandboxOpen checks that a context that is done interrupts the
// open of a FIFO in a sandbox, which waits for a program that opens the
// other end.
func TestRunCancelSandboxOpen(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "fifo")
	if err := unix.Mkfifo(fifo, 0600); err != nil {
		t.Fatal(err)
	}
	it := startTestInterpreter(t, func(opts *Options) { opts.Sandbox = &Sandbox{Read: []string{testLib(t)}, Write: []string{dir}} })
	defer closeTestInterpreter(t, it)
	for _, src := range []string{
		"open(" + pyStr(fifo) + ", 'rb')\n",
		"import os\nos.open(" + pyStr(fifo) + ", os.O_WRONLY)\n",
	} {
		err, after := runInterrupted(t, it, src, 100*time.Millisecond)
		checkInterrupted(t, err, context.Canceled)
		if after > 2*time.Second {
			t.Fatalf("%s: Run returned %v after the cancel", src, after)
		}
	}
	// The sandbox opens files as before.
	if s := evalString(t, it, "str(open("+pyStr(filepath.Join(dir, "file"))+", 'w').write('text'))"); s != "4" {
		t.Fatalf("write returned %s", s)
	}
}
