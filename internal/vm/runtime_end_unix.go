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

// run_has_descriptor reports whether run_close_descriptor closes something.
func run_has_descriptor(o Value) bool {
	switch {
	case PyObject_TypeCheck(o, &PyFileIO_Type):
		return PyFileIO_CAST(o).fd >= 0 && PyFileIO_CAST(o).closefd
	case PyObject_TypeCheck(o, &sock_type):
		return get_sock_fd(_PySocketSockObject_CAST(o)) != INVALID_SOCKET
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
		if fd := get_sock_fd(s); fd != INVALID_SOCKET {
			set_sock_fd(s, INVALID_SOCKET)
			sandboxClose(ts, fd)
		}
	case isFunc(o.O.ObType.TpFinalize, ScandirIterator_finalize):
		iterator := ScandirIterator_CAST(o)
		iterator.closed.Store(true)
		ScandirIterator_release(iterator)
	}
}
