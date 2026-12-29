//go:build darwin || linux

// The parts of the descriptors of a sandbox (sandbox_fds.go) that use the
// system calls of darwin and linux.

package vm

import "golang.org/x/sys/unix"

// stdioDescriptorIsTerminal reports whether fd is a terminal.
func stdioDescriptorIsTerminal(fd int) bool {
	_, err := unix.IoctlGetWinsize(fd, unix.TIOCGWINSZ)
	return err == nil
}

// sandboxFdClose closes fd for the code of ts, whose interpreter has a
// sandbox, through its table (close), and sets ts.errno for an error.
// It returns 0, or -1 with ts.errno set (the posix_result convention).
func sandboxFdClose(ts *ThreadState, fd int) int {
	return posix_result(ts, ts.interp.sandbox.fds.closeWaiting(ts, fd))
}

// closeWaiting is close for a close that the code of ts makes itself, which
// waits for a socket with SO_LINGER (cancel_close). The caller has released
// the GIL.
func (t *sandboxFds) closeWaiting(ts *ThreadState, fd int) error {
	now, err := t.take(fd)
	if now {
		return cancel_close(ts, fd)
	}
	return err
}

// sandboxDupFd is _Py_dup of fd, a descriptor that the code passed, for
// the interpreter's own use (the copy that fdopendir takes for listdir and
// scandir): the copy is not the code's, and does not enter the table.
func sandboxDupFd(ts *ThreadState, fd int) int {
	if !sandboxFdUse(ts, fd) {
		return -1
	}
	defer sandboxFdDone(ts, fd)
	return _Py_dup(ts, fd)
}

// sandboxClose closes fd, a descriptor of the code, for the interpreter
// of ts: through the table of its sandbox, or with libc_close without
// one, which leaves the descriptors of the Go runtime and of orochi's
// interrupt fds open (runtime_fds.go). It returns 0, or -1 with ts.errno set.
func sandboxClose(ts *ThreadState, fd int) int {
	if ts.interp.sandbox != nil {
		return sandboxFdClose(ts, fd)
	}
	if hidden_fd(fd) {
		sandboxSetBadFd(ts)
		return -1
	}
	return libc_close(ts, fd)
}
