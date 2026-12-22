//go:build linux

package vm

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"golang.org/x/sys/unix"
)

// TestTtynameR checks ttyname_r, which os.getlogin uses: the name of the
// slave of a pseudo-terminal, also when it was opened with another name, and
// the errors of ttyname_r(3).
func TestTtynameR(t *testing.T) {
	master, slave, errno := posixOpenpty()
	if errno != 0 {
		t.Skipf("no pseudo-terminals: %v", unix.Errno(errno))
	}
	defer unix.Close(master)
	defer unix.Close(slave)
	n, err := unix.IoctlGetInt(master, unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join("/dev/pts", strconv.Itoa(n))
	if name, errno := ttyname_r(slave); name != want || errno != 0 {
		t.Errorf("ttyname_r of a slave: %q and %v, want %q", name, unix.Errno(errno), want)
	}

	// A name outside /dev: the link of /proc is then of no use.
	other := filepath.Join(t.TempDir(), "tty")
	if err := os.Symlink(want, other); err != nil {
		t.Fatal(err)
	}
	fd, err := unix.Open(other, unix.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	if name, errno := ttyname_r(fd); name != want || errno != 0 {
		t.Errorf("ttyname_r of a slave by another name: %q and %v, want %q", name, unix.Errno(errno), want)
	}

	null, err := unix.Open("/dev/null", unix.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(null)
	for fd, want := range map[int]unix.Errno{null: unix.ENOTTY, 9999: unix.EBADF, -1: unix.EBADF} {
		if name, errno := ttyname_r(fd); name != "" || unix.Errno(errno) != want {
			t.Errorf("ttyname_r(%d): %q and %v, want %v", fd, name, unix.Errno(errno), want)
		}
	}
}
