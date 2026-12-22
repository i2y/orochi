//go:build darwin || linux

package vm

import "golang.org/x/sys/unix"

// open_file opens the file name, relative to the directory dir_fd
// (DEFAULT_DIR_FD: the current one), as openat does, and as Options.Sandbox
// allows in a sandbox: a Read entry, or a Write entry for the flags that
// write or create (sandbox.go). It releases the GIL while it does. The open
// of a FIFO waits for the other end, and that of a serial line for its
// carrier: it fails with EINTR when a signal or the cancellation of the Run
// of ts interrupts it (intr_call). The descriptor is closed when the thread
// ends as it takes the GIL (restore_or_close).
func open_file(ts *ThreadState, dir_fd int, name string, flags int, mode uint32) (fd int, err error) {
	fd = -1
	e := eintr_start_open(ts)
	_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
	defer func() { restore_or_close(_save, fd) }()
	if sb := ts.interp.sandbox; sb != nil {
		return sandbox_open_intr(ts, e, sb, name, flags, mode)
	}
	fd = intr_call(ts, e, intr_again, func() int {
		if dir_fd != DEFAULT_DIR_FD { // HAVE_OPENAT
			return posix_result_n[int](ts)(unix.Openat(dir_fd, name, flags, mode))
		}
		return posix_result_n[int](ts)(unix.Open(name, flags, mode))
	})
	if fd < 0 {
		return -1, unix.Errno(ts.errno)
	}
	return fd, nil
}
