//go:build darwin || linux

package vm

import (
	"testing"

	"golang.org/x/sys/unix"
)

// TestSandboxFdsAfterClose checks a descriptor that a thread was opening
// while the table was closed: the end of the thread's operation closes it.
func TestSandboxFdsAfterClose(t *testing.T) {
	var p [2]int
	if err := unix.Pipe(p[:]); err != nil {
		t.Fatal(err)
	}
	defer unix.Close(p[1])
	fds := sandboxFds{m: map[int]*sandboxFd{}}
	fds.closeAll()
	fds.addHeld(p[0])
	if fds.has(p[0]) {
		t.Error("the code may use it")
	}
	fds.done(p[0])
	if _, err := unix.FcntlInt(uintptr(p[0]), unix.F_GETFD, 0); err != unix.EBADF {
		unix.Close(p[0])
		t.Errorf("F_GETFD: %v, want EBADF", err)
	}
}
