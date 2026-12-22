//go:build darwin || linux

package vm

// run_close_descriptor closes the descriptor of o, an object of the ended
// run of ts, if it is a file or a socket that is open. What a buffered
// writer over the file still holds is lost.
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
	}
}
