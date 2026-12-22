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
// functions of fcntl that wait for the lock of a file, as
// TestRunCancelInterrupts does for the other waits.
func TestRunCancelFileWaits(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	// A lock that the locks of the process (fcntl.lockf) wait for as for those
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
	tests := []struct{ name, src string }{
		{"fcntl.lockf", "import fcntl\nf = os.open(" + pyStr(name) + ", os.O_RDWR)\nfcntl.lockf(f, fcntl.LOCK_EX)\n"},
		{"flock", "import fcntl\nf = [os.open(" + pyStr(name+"2") + ", os.O_RDWR | os.O_CREAT) for _ in range(2)]\nfcntl.flock(f[0], fcntl.LOCK_EX)\nfcntl.flock(f[1], fcntl.LOCK_EX)\n"},
		{"fcntl", "import fcntl, struct, sys\nf = os.open(" + pyStr(name) + ", os.O_RDWR)\n" +
			"lock = struct.pack('qqihh', 0, 0, 0, fcntl.F_WRLCK, 0) if sys.platform == 'darwin' else struct.pack('hhqqi4x', fcntl.F_WRLCK, 0, 0, 0, 0)\n" +
			"fcntl.fcntl(f, fcntl.F_SETLKW, lock)\n"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err, after := runInterrupted(t, it, "import os\n"+test.src, 100*time.Millisecond)
			checkInterrupted(t, err, context.Canceled)
			if after > 2*time.Second {
				t.Fatalf("Run returned %v after the cancel", after)
			}
		})
	}
}
