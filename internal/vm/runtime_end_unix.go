//go:build darwin || linux

package vm

import "golang.org/x/sys/unix"

// restore_or_close is PyEval_RestoreThread after fds were opened (-1: not):
// when the thread ends there, it closes them (restore_or).
func restore_or_close(ts *ThreadState, fds ...int) {
	restore_or(ts, func() {
		for _, fd := range fds {
			if fd >= 0 {
				unix.Close(fd)
			}
		}
	})
}

// unownedFd is a descriptor that the thread of ts has just opened and that no
// object has yet, or -1. The deferred call of close closes it when the thread ends
// before an object has it, by a mistake in orochi's own code for one.
type unownedFd struct {
	ts *ThreadState
	fd int
}

func (u *unownedFd) close() {
	if u.fd < 0 {
		return
	}
	if sb := u.ts.interp.sandbox; sb != nil && !sb.fds.has(u.fd) {
		unix.Close(u.fd) // the sandbox does not know it yet
	} else {
		sandboxClose(u.ts, u.fd)
	}
}

// taken is called when an object has the descriptor, or when it is closed.
func (u *unownedFd) taken() { u.fd = -1 }

// sock_has_fd reports whether s has a descriptor: the number of a socket that
// sock_new has not finished is 0, which is the host's.
func sock_has_fd(s *PySocketSockObject) bool {
	return s.errorhandler != nil && get_sock_fd(s) != INVALID_SOCKET
}

// run_has_descriptor reports whether run_close_descriptor closes something.
func run_has_descriptor(o Value) bool {
	switch {
	case PyObject_TypeCheck(o, &PyFileIO_Type):
		return PyFileIO_CAST(o).fd >= 0 && PyFileIO_CAST(o).closefd
	case PyObject_TypeCheck(o, &sock_type):
		return sock_has_fd(_PySocketSockObject_CAST(o))
	}
	return isFunc(o.O.ObType.TpFinalize, ScandirIterator_finalize) && !ScandirIterator_CAST(o).closed.Load()
}

// run_close_descriptor closes the descriptor of o, an object of the ended
// run of ts, if it is a file, a socket or an iterator of a directory that is
// open. What a buffered writer over the file still holds is lost.
func run_close_descriptor(ts *ThreadState, o Value) {
	switch {
	case PyObject_TypeCheck(o, &PyFileIO_Type):
		self := PyFileIO_CAST(o)
		if fd := self.fd; fd >= 0 && self.closefd {
			self.fd = -1
			sandboxClose(ts, fd)
		}
	case PyObject_TypeCheck(o, &sock_type):
		s := _PySocketSockObject_CAST(o)
		if fd := get_sock_fd(s); sock_has_fd(s) {
			set_sock_fd(s, INVALID_SOCKET)
			sandboxClose(ts, fd)
		}
	case isFunc(o.O.ObType.TpFinalize, ScandirIterator_finalize):
		iterator := ScandirIterator_CAST(o)
		iterator.closed.Store(true)
		ScandirIterator_release(iterator)
	}
}
