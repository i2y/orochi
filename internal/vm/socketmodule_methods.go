//go:build darwin || linux

// Translates the methods and the type of the socket objects of
// Modules/socketmodule.c of CPython 3.15.3 with
// Modules/clinic/socketmodule.c.h (see socketmodule.go).

package vm

import (
	"encoding/binary"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/unix"
)

type sock_accept_ctx struct {
	addrlen *socklen_t
	addrbuf *sock_addr_t
	result  SOCKET_T
	sock_call_eintr
}

func sock_accept_impl(ts *ThreadState, s *PySocketSockObject, data any) int {
	ctx := data.(*sock_accept_ctx)
	addr := ctx.addrbuf
	paddrlen := ctx.addrlen
	if HAVE_SOCKADDR_ALG {
		/* AF_ALG does not support accept() with addr and raises
		 * ECONNABORTED instead. */
		if s.sock_family == AF_ALG {
			addr = nil
			paddrlen = nil
			*ctx.addrlen = 0
		}
	}
	// orochi: a blocking socket waits until it is readable first, so that
	// a signal interrupts it (socketmodule_eintr.go). Another process that
	// accepts from it may be faster: then the call waits (intr_call).
	if sock_accept_wait(ts, ctx.e, get_sock_fd(s)) < 0 {
		ctx.result = INVALID_SOCKET
		return 0
	}
	if HAVE_ACCEPT4 {
		if atomic.LoadInt32(&accept4_works) != 0 {
			ctx.result = intr_call(ts, ctx.e, intr_again, func() int {
				return libc_accept4(ts, get_sock_fd(s), addr, paddrlen, SOCK_CLOEXEC)
			})
			if ctx.result == INVALID_SOCKET && atomic.LoadInt32(&accept4_works) == -1 {
				/* On Linux older than 2.6.28, accept4() fails with ENOSYS */
				atomic.StoreInt32(&accept4_works, int32(boolToInt(ts.errno != int(unix.ENOSYS))))
			}
		}
		if atomic.LoadInt32(&accept4_works) == 0 {
			ctx.result = intr_call(ts, ctx.e, intr_again, func() int {
				return libc_accept(ts, get_sock_fd(s), addr, paddrlen)
			})
		}
	} else {
		ctx.result = intr_call(ts, ctx.e, intr_again, func() int {
			return libc_accept(ts, get_sock_fd(s), addr, paddrlen)
		})
	}
	return boolToInt(ctx.result >= 0)
}

/* s._accept() -> (fd, address) */

func sock_accept(ts *ThreadState, self Value) Value {
	s := _PySocketSockObject_CAST(self)
	var addrbuf sock_addr_t
	var newfd SOCKET_T
	var addrlen socklen_t
	sock := NULL
	addr := NULL
	res := NULL
	var ctx sock_accept_ctx

	if getsockaddrlen(ts, s, &addrlen) == 0 {
		return NULL
	}
	// memset(&addrbuf, 0, addrlen): addrbuf is zero.

	if !IS_SELECTABLE(s) {
		return select_error(ts)
	}

	ctx.addrlen = &addrlen
	ctx.addrbuf = &addrbuf
	ctx.result = INVALID_SOCKET
	settleAccept(ts, int(get_sock_fd(s))) // orochi: dropped_files.go
	returned := false
	defer func() {
		if !returned {
			(&unownedFd{ts, ctx.result}).close()
		}
	}()
	if sock_call(ts, s, 0, sock_accept_impl, &ctx) < 0 {
		returned = true
		return NULL
	}
	newfd = ctx.result
	// orochi: the code's, held until accept returns (sandbox_fds.go).
	sandboxFdAddHeld(ts, newfd)
	defer sandboxFdDone(ts, newfd)

	if !HAVE_ACCEPT4 || atomic.LoadInt32(&accept4_works) == 0 {
		if _Py_set_inheritable(ts, newfd, 0, nil) < 0 {
			returned = true
			sandboxClose(ts, newfd)
			goto finally
		}
	}

	sock = PyLong_FromSocket_t(newfd)
	if sock.IsNULL() {
		returned = true
		sandboxClose(ts, newfd)
		goto finally
	}

	addr = makesockaddr(ts, get_sock_fd(s), &addrbuf,
		int(addrlen), s.sock_proto)
	if addr.IsNULL() {
		goto finally
	}

	res = PyTuple_Pack(sock, addr)

finally:
	returned = true
	return res
}

//doc:accept_doc

/* s.setblocking(flag) method.  Argument:
   False -- non-blocking mode; same as settimeout(0)
   True -- blocking mode; same as settimeout(None)
*/

func sock_setblocking(ts *ThreadState, self, arg Value) Value {
	var block int

	block = PyObject_IsTrue(ts, arg)
	if block < 0 {
		return NULL
	}

	s := _PySocketSockObject_CAST(self)
	if block != 0 {
		s.sock_timeout = _PyTime_FromSeconds(-1)
	} else {
		s.sock_timeout = _PyTime_FromSeconds(0)
	}
	if internal_setblocking(ts, s, block) == -1 {
		return NULL
	}
	return Py_None
}

//doc:setblocking_doc

/*
s.getblocking() method.

	Returns True if socket is in blocking mode,
	False if it is in non-blocking mode.
*/
func sock_getblocking(ts *ThreadState, self Value) Value {
	s := _PySocketSockObject_CAST(self)
	if s.sock_timeout != 0 {
		return Py_True
	} else {
		return Py_False
	}
}

//doc:getblocking_doc

func socket_parse_timeout(ts *ThreadState, timeout *PyTime_t, timeout_obj Value) int {
	overflow := 0

	if Is(timeout_obj, Py_None) {
		*timeout = _PyTime_FromSeconds(-1)
		return 0
	}

	if _PyTime_FromSecondsObject(ts, timeout,
		timeout_obj, _PyTime_ROUND_TIMEOUT) < 0 {
		return -1
	}

	if *timeout < 0 {
		PyErr_SetString(ts, PyExc_ValueError, "Timeout value out of range")
		return -1
	}

	if overflow != 0 {
		PyErr_SetString(ts, PyExc_OverflowError,
			"timeout doesn't fit into C timeval")
		return -1
	}

	return 0
}

/*
s.settimeout(timeout) method.  Argument:

	None -- no timeout, blocking mode; same as setblocking(True)
	0.0  -- non-blocking mode; same as setblocking(False)
	> 0  -- timeout mode; operations time out after timeout seconds
	< 0  -- illegal; raises an exception
*/
func sock_settimeout(ts *ThreadState, self, arg Value) Value {
	var timeout PyTime_t

	if socket_parse_timeout(ts, &timeout, arg) < 0 {
		return NULL
	}

	s := _PySocketSockObject_CAST(self)
	s.sock_timeout = timeout

	block := boolToInt(timeout < 0)
	/* Blocking mode for a Python socket object means that operations
	   like :meth:`recv` or :meth:`sendall` will block the execution of
	   the current thread until they are complete or aborted with a
	   `TimeoutError` or `socket.error` errors.  When timeout is `None`,
	   the underlying FD is in a blocking mode.  When timeout is a positive
	   number, the FD is in a non-blocking mode, and socket ops are
	   implemented with a `select()` call.

	   When timeout is 0.0, the FD is in a non-blocking mode.

	   This table summarizes all states in which the socket object and
	   its underlying FD can be:

	   ==================== ===================== ==============
	    `gettimeout()`       `getblocking()`       FD
	   ==================== ===================== ==============
	    ``None``             ``True``              blocking
	    ``0.0``              ``False``             non-blocking
	    ``> 0``              ``True``              non-blocking
	*/

	if internal_setblocking(ts, s, block) == -1 {
		return NULL
	}
	return Py_None
}

//doc:settimeout_doc

/*
s.gettimeout() method.

	Returns the timeout associated with a socket.
*/
func sock_gettimeout_impl(ts *ThreadState, self Value) Value {
	s := _PySocketSockObject_CAST(self)
	if s.sock_timeout < 0 {
		return Py_None
	} else {
		seconds := PyTime_AsSecondsDouble(s.sock_timeout)
		return PyFloat_FromDouble(seconds)
	}
}

func sock_gettimeout_method(ts *ThreadState, self Value) Value {
	return sock_gettimeout_impl(ts, self)
}

func sock_gettimeout_getter(ts *ThreadState, self Value, closure any) Value {
	return sock_gettimeout_impl(ts, self)
}

//doc:gettimeout_doc

/* s.setsockopt() method.
   With an integer third argument, sets an integer optval with optlen=4.
   With None as third argument and an integer fourth argument, set
   optval=NULL with unsigned int as optlen.
   With a string third argument, sets an option from a buffer;
   use optional built-in module 'struct' to encode the string.
*/

func sock_setsockopt(ts *ThreadState, self Value, args *TupleObject) Value {
	s := _PySocketSockObject_CAST(self)

	var level int
	var optname int
	var res int
	var buffer Py_buffer
	var flag int
	var optlen uint32
	var optval Value

	if !PyArg_ParseTuple(ts, args, "iiO|I:setsockopt",
		&level, &optname, &optval, &optlen) {
		return NULL
	}

	arglen := PyTuple_Size(ts, args.value())
	if arglen == 3 && Is(optval, Py_None) {
		PyErr_Format(ts, PyExc_TypeError,
			"setsockopt() requires 4 arguments when the third argument is None")
		return NULL
	}
	if arglen == 4 && !Is(optval, Py_None) {
		PyErr_Format(ts, PyExc_TypeError,
			"setsockopt() only takes 4 arguments when the third argument is None (got %T)",
			optval)
		return NULL
	}

	if HAVE_AF_VSOCK && s.sock_family == AF_VSOCK {
		if !PyIndex_Check(optval) {
			PyErr_Format(ts, PyExc_TypeError,
				"setsockopt() argument 3 for AF_VSOCK must be an int (got %T)",
				optval)
		}
		var vflag uint64 // Must be set width of 64 bits
		/* setsockopt(level, opt, flag) */
		if !PyArg_Parse(ts, optval, "K", &vflag) {
			return NULL
		}
		// level should always be set to AF_VSOCK
		res = libc_setsockopt(ts, get_sock_fd(s), level, optname,
			unsafe.Pointer(&vflag), uint32(unsafe.Sizeof(vflag)))
		goto done
	}

	/* setsockopt(level, opt, flag) */
	if PyIndex_Check(optval) {
		if !PyArg_Parse(ts, optval, "i", &flag) {
			return NULL
		}
		cflag := int32(flag)
		if ts.interp.sandbox != nil {
			// orochi: the options of a sandbox (sandbox_sockopt.go).
			if !sandbox_setsockopt(ts, s, level, optname, binary.NativeEndian.AppendUint32(nil, uint32(cflag))) {
				return NULL
			}
			goto done
		}
		res = libc_setsockopt(ts, get_sock_fd(s), level, optname,
			unsafe.Pointer(&cflag), uint32(unsafe.Sizeof(cflag)))
		goto done
	}

	/* setsockopt(level, opt, None, optlen) */
	if Is(optval, Py_None) {
		if ts.interp.sandbox != nil {
			// orochi: no option of a sandbox has a length alone.
			return sandboxForbid(ts)
		}
		// orochi: socklen_t is at least as wide as unsigned int.
		res = libc_setsockopt(ts, get_sock_fd(s), level, optname,
			nil, socklen_t(optlen))
		goto done
	}

	/* setsockopt(level, opt, buffer) */
	if PyObject_CheckBuffer(optval) {
		if !PyArg_Parse(ts, optval, "y*", &buffer) {
			return NULL
		}
		if ts.interp.sandbox != nil {
			// orochi: the options of a sandbox (sandbox_sockopt.go).
			ok := sandbox_setsockopt(ts, s, level, optname, buffer.Buf[:buffer.Len])
			PyBuffer_Release(ts, &buffer)
			if !ok {
				return NULL
			}
			goto done
		}
		res = libc_setsockopt(ts, get_sock_fd(s), level, optname, bufferPointer(buffer.Buf), uint32(buffer.Len))
		PyBuffer_Release(ts, &buffer)
		goto done
	}

	PyErr_Format(ts, PyExc_TypeError,
		"socket option should be int, bytes-like object or None (got %T)",
		optval)
	return NULL

done:
	// orochi: the SO_SNDLOWAT that a send read (sock_send_lowat) may have
	// changed.
	if level == unix.SOL_SOCKET && (optname == unix.SO_SNDLOWAT || optname == unix.SO_SNDBUF) {
		s.sndlowat.Store(0)
	}
	if res < 0 {
		return s.errorhandler(ts)
	}

	return Py_None
}

// bufferPointer returns the address of the memory of buf, or nil for an
// empty buffer.
func bufferPointer(buf []byte) unsafe.Pointer {
	if len(buf) == 0 {
		return nil
	}
	return unsafe.Pointer(unsafe.SliceData(buf))
}

//doc:setsockopt_doc

/* s.getsockopt() method.
   With two arguments, retrieves an integer option.
   With a third integer argument, retrieves a string buffer of that size;
   use optional built-in module 'struct' to decode the string. */

func sock_getsockopt(ts *ThreadState, self Value, args *TupleObject) Value {
	s := _PySocketSockObject_CAST(self)

	var level int
	var optname int
	var res int
	var buf Value
	var ibuflen int
	var flag int32
	var flagsize socklen_t

	if !PyArg_ParseTuple(ts, args, "ii|i:getsockopt",
		&level, &optname, &ibuflen) {
		return NULL
	}
	// orochi: C parses buflen, a socklen_t, with i.
	buflen := socklen_t(int32(ibuflen))

	if buflen == 0 {
		if HAVE_AF_VSOCK && s.sock_family == AF_VSOCK {
			var vflag uint64 // Must be set width of 64 bits
			flagsize = socklen_t(unsafe.Sizeof(vflag))
			res = libc_getsockopt(ts, get_sock_fd(s), level, optname,
				unsafe.Pointer(&vflag), &flagsize)
			if res < 0 {
				return s.errorhandler(ts)
			}
			return PyLong_FromUnsignedLong(vflag)
		}
		flagsize = socklen_t(unsafe.Sizeof(flag))
		if ts.interp.sandbox != nil {
			// orochi: the options of a sandbox (sandbox_sockopt.go).
			var value [4]byte
			if _, ok := sandbox_getsockopt(ts, s, level, optname, value[:]); !ok {
				return NULL
			}
			return PyLong_FromLong(int64(int32(binary.NativeEndian.Uint32(value[:]))))
		}
		res = libc_getsockopt(ts, get_sock_fd(s), level, optname,
			unsafe.Pointer(&flag), &flagsize)
		if res < 0 {
			return s.errorhandler(ts)
		}
		return PyLong_FromLong(int64(flag))
	}
	if HAVE_AF_VSOCK && s.sock_family == AF_VSOCK {
		PyErr_SetString(ts, PyExc_OSError,
			"getsockopt string buffer not allowed")
		return NULL
	}
	if buflen <= 0 || buflen > 1024 {
		PyErr_SetString(ts, PyExc_OSError,
			"getsockopt buflen out of range")
		return NULL
	}
	buf = PyBytes_FromStringAndSizeNULL(ts, int(buflen))
	if buf.IsNULL() {
		return NULL
	}
	if ts.interp.sandbox != nil {
		// orochi: the options of a sandbox (sandbox_sockopt.go).
		n, ok := sandbox_getsockopt(ts, s, level, optname, bytesData(buf))
		if !ok {
			return NULL
		}
		return sock_finish_bytes(ts, buf, n)
	}
	res = libc_getsockopt(ts, get_sock_fd(s), level, optname,
		bufferPointer(bytesData(buf)), &buflen)
	if res < 0 {
		return s.errorhandler(ts)
	}
	return sock_finish_bytes(ts, buf, int(buflen))
}

//doc:getsockopt_doc

/* s.bind(sockaddr) method */

func sock_bind(ts *ThreadState, self, addro Value) Value {
	defer sandboxUnpin(ts, len(ts.sandboxPins))
	s := _PySocketSockObject_CAST(self)
	var addrbuf sock_addr_t
	var addrlen int
	var res int

	if getsockaddrarg(ts, s, addro, &addrbuf, &addrlen, "bind") == 0 {
		return NULL
	}

	if PySys_Audit(ts, "socket.bind", self, addro) < 0 {
		return NULL
	}

	_save := PyEval_SaveThread(ts)
	if sb := ts.interp.sandbox; sb != nil {
		// orochi: an AF_UNIX path is checked again with the bind
		// (sandbox_socket.go).
		res = sandbox_bind(ts, sb, s, &addrbuf, addrlen)
	} else {
		res = libc_bind(ts, get_sock_fd(s), &addrbuf, socklen_t(addrlen))
	}
	PyEval_RestoreThread(_save)
	if res < 0 {
		return s.errorhandler(ts)
	}
	return Py_None
}

//doc:bind_doc

/* s.close() method.
   Set the file descriptor to -1 so operations tried subsequently
   will surely fail. */

/*[clinic input]
_socket.socket.close
    self as s: self(type="PySocketSockObject *")

close()

Close the socket.  It cannot be used after this call.
[clinic start generated code]*/

func _socket_socket_close_impl(ts *ThreadState, s *PySocketSockObject) Value {
	var fd SOCKET_T
	var res int

	fd = get_sock_fd(s)
	if fd != INVALID_SOCKET {
		set_sock_fd(s, INVALID_SOCKET)

		/* We do not want to retry upon EINTR: see
		   http://lwn.net/Articles/576478/ and
		   http://linux.derkeiler.com/Mailing-Lists/Kernel/2005-09/3000.html
		   for more details. */
		_save := PyEval_SaveThread(ts)
		res = sandboxClose(ts, fd) // orochi: libc_close (sandbox_fds.go)
		PyEval_RestoreThread(_save)
		/* bpo-30319: The peer can already have closed the connection.
		   Python ignores ECONNRESET on close(). */
		if res < 0 && ts.errno != ECONNRESET {
			return s.errorhandler(ts)
		}
	}
	finalizerRelease(valueOf(s), sock_finalize)
	return Py_None
}

func sock_detach(ts *ThreadState, self Value) Value {
	s := _PySocketSockObject_CAST(self)
	fd := get_sock_fd(s)
	set_sock_fd(s, INVALID_SOCKET)
	return PyLong_FromSocket_t(fd)
}

//doc:detach_doc

func sock_connect_impl(ts *ThreadState, s *PySocketSockObject, data any) int {
	var err int32
	size := socklen_t(unsafe.Sizeof(err))

	if libc_getsockopt(ts, get_sock_fd(s), unix.SOL_SOCKET, unix.SO_ERROR, unsafe.Pointer(&err), &size) != 0 {
		/* getsockopt() failed */
		return 0
	}

	if int(err) == int(unix.EISCONN) {
		return 1
	}
	if err != 0 {
		/* sock_call_ex() uses GET_SOCK_ERROR() to get the error code */
		SET_SOCK_ERROR(ts, int(err))
		return 0
	}
	return 1
}

/* Common functionality for socket.connect and socket.connect_ex.
 *
 * If *raise* is set:
 * - On success, return 0.
 * - On any failure, return -1 with an exception set.
 * If *raise* is zero:
 * - On success, return 0.
 * - On connect() failure, return errno (without an exception set)
 * - On other error, return -1 with an exception set.
 *
 *   Note that -1 is a valid errno value on some systems.
 */
func internal_connect(ts *ThreadState, s *PySocketSockObject, addr *sock_addr_t, addrlen int,
	raise bool) int {
	var res, err int
	var wait_connect bool

	for made := false; ; {
		// orochi: a signal interrupts the connect of a blocking socket, as
		// EINTR does in C (socketmodule_eintr.go).
		var e eintr
		if s.sock_timeout < 0 {
			if e = eintr_start_restartable(ts); !sock_connect_restarts {
				e = e.every()
			}
		} else if sock_made_blocking(ts, s) {
			e.cancel, e.stage, e.pre = cancel_wait(ts)
		}
		_save := PyEval_SaveThread(ts)
		res = intr_call(ts, e, intr_once, func() int {
			made = true
			return libc_connect(ts, get_sock_fd(s), addr, socklen_t(addrlen))
		})
		PyEval_RestoreThread(_save)
		if made {
			break
		}
		// A signal that came just before the call prevented it, so no
		// connection is under way: it starts after the handler.
		if PyErr_CheckSignals(ts) != 0 {
			return -1
		}
	}

	if res == 0 {
		/* connect() succeeded, the socket is connected */
		return 0
	}

	/* connect() failed */

	/* save error, PyErr_CheckSignals() can replace it */
	err = GET_SOCK_ERROR(ts)
	if CHECK_ERRNO(ts, EINTR) {
		if PyErr_CheckSignals(ts) != 0 {
			return -1
		}

		/* Issue #23618: when connect() fails with EINTR, the connection is
		   running asynchronously.

		   If the socket is blocking or has a timeout, wait until the
		   connection completes, fails or timed out using select(), and then
		   get the connection status using getsockopt(SO_ERROR).

		   If the socket is non-blocking, raise InterruptedError. The caller is
		   responsible to wait until the connection completes, fails or timed
		   out (it's the case in asyncio for example). */
		wait_connect = s.sock_timeout != 0 && IS_SELECTABLE(s)
	} else {
		wait_connect = s.sock_timeout > 0 && err == SOCK_INPROGRESS_ERR &&
			IS_SELECTABLE(s)
	}

	if !wait_connect {
		if raise {
			/* restore error, maybe replaced by PyErr_CheckSignals() */
			SET_SOCK_ERROR(ts, err)
			s.errorhandler(ts)
			return -1
		} else {
			return err
		}
	}

	if raise {
		/* socket.connect() raises an exception on error */
		if sock_call_ex(ts, s, 1, sock_connect_impl, nil,
			1, nil, s.sock_timeout) < 0 {
			return -1
		}
	} else {
		/* socket.connect_ex() returns the error code on error */
		if sock_call_ex(ts, s, 1, sock_connect_impl, nil,
			1, &err, s.sock_timeout) < 0 {
			return err
		}
	}
	return 0
}

/* s.connect(sockaddr) method */

func sock_connect(ts *ThreadState, self, addro Value) Value {
	defer sandboxUnpin(ts, len(ts.sandboxPins))
	s := _PySocketSockObject_CAST(self)
	var addrbuf sock_addr_t
	var addrlen int
	var res int

	if getsockaddrarg(ts, s, addro, &addrbuf, &addrlen, "connect") == 0 {
		return NULL
	}

	if PySys_Audit(ts, "socket.connect", self, addro) < 0 {
		return NULL
	}

	res = internal_connect(ts, s, &addrbuf, addrlen, true)
	if res < 0 {
		return NULL
	}

	return Py_None
}

//doc:connect_doc

/* s.connect_ex(sockaddr) method */

func sock_connect_ex(ts *ThreadState, self, addro Value) Value {
	defer sandboxUnpin(ts, len(ts.sandboxPins))
	s := _PySocketSockObject_CAST(self)
	var addrbuf sock_addr_t
	var addrlen int
	var res int

	if getsockaddrarg(ts, s, addro, &addrbuf, &addrlen, "connect_ex") == 0 {
		return NULL
	}

	if PySys_Audit(ts, "socket.connect", self, addro) < 0 {
		return NULL
	}

	res = internal_connect(ts, s, &addrbuf, addrlen, false)
	if res == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}

	return PyLong_FromLong(int64(res))
}

//doc:connect_ex_doc

/* s.fileno() method */

func sock_fileno(ts *ThreadState, self Value) Value {
	s := _PySocketSockObject_CAST(self)
	return PyLong_FromSocket_t(get_sock_fd(s))
}

//doc:fileno_doc

/* s.getsockname() method */

func sock_getsockname(ts *ThreadState, self Value) Value {
	s := _PySocketSockObject_CAST(self)
	var addrbuf sock_addr_t
	var res int
	var addrlen socklen_t

	if getsockaddrlen(ts, s, &addrlen) == 0 {
		return NULL
	}
	// memset(&addrbuf, 0, addrlen): addrbuf is zero.
	_save := PyEval_SaveThread(ts)
	res = libc_getsockname(ts, get_sock_fd(s), &addrbuf, &addrlen)
	PyEval_RestoreThread(_save)
	if res < 0 {
		return s.errorhandler(ts)
	}
	return makesockaddr(ts, get_sock_fd(s), &addrbuf, int(addrlen),
		s.sock_proto)
}

//doc:getsockname_doc

/* s.getpeername() method */

func sock_getpeername(ts *ThreadState, self Value) Value {
	s := _PySocketSockObject_CAST(self)
	var addrbuf sock_addr_t
	var res int
	var addrlen socklen_t

	if getsockaddrlen(ts, s, &addrlen) == 0 {
		return NULL
	}
	// memset(&addrbuf, 0, addrlen): addrbuf is zero.
	_save := PyEval_SaveThread(ts)
	res = libc_getpeername(ts, get_sock_fd(s), &addrbuf, &addrlen)
	PyEval_RestoreThread(_save)
	if res < 0 {
		return s.errorhandler(ts)
	}
	return makesockaddr(ts, get_sock_fd(s), &addrbuf, int(addrlen),
		s.sock_proto)
}

//doc:getpeername_doc

/* s.listen(n) method */

func sock_listen(ts *ThreadState, self Value, args *TupleObject) Value {
	s := _PySocketSockObject_CAST(self)
	/* We try to choose a default backlog high enough to avoid connection drops
	 * for common workloads, yet not too high to limit resource usage. */
	backlog := min(unix.SOMAXCONN, 128)
	var res int

	if !PyArg_ParseTuple(ts, args, "|i:listen", &backlog) {
		return NULL
	}

	if ts.interp.sandbox != nil {
		// orochi: the listen of a sandbox (sandbox_socket.go).
		if !sandbox_listen(ts, s, max(backlog, 0)) {
			return NULL
		}
		return Py_None
	}
	_save := PyEval_SaveThread(ts)
	/* To avoid problems on systems that don't allow a negative backlog
	 * (which doesn't make sense anyway) we force a minimum value of 0. */
	if backlog < 0 {
		backlog = 0
	}
	res = libc_listen(ts, get_sock_fd(s), backlog)
	PyEval_RestoreThread(_save)
	if res < 0 {
		return s.errorhandler(ts)
	}
	return Py_None
}

//doc:listen_doc

type sock_recv_ctx struct {
	cbuf   []byte
	len    int
	flags  int
	result int
	sock_call_eintr
}

func sock_recv_impl(ts *ThreadState, s *PySocketSockObject, data any) int {
	ctx := data.(*sock_recv_ctx)

	// orochi: a blocking socket waits so that a signal interrupts it
	// (socketmodule_eintr.go).
	ctx.result = sock_recv_intr(ts, ctx.e, get_sock_fd(s), ctx.flags, func(flags int) int {
		return libc_recv(ts, get_sock_fd(s), ctx.cbuf[:ctx.len], flags)
	})
	return boolToInt(ctx.result >= 0)
}

/*
 * This is the guts of the recv() and recv_into() methods, which reads into a
 * char buffer.  If you have any inc/dec ref to do to the objects that contain
 * the buffer, do it in the caller.  This function returns the number of bytes
 * successfully read.  If there was an error, it returns -1.  Note that it is
 * also possible that we return a number of bytes smaller than the request
 * bytes.
 */

func sock_recv_guts(ts *ThreadState, s *PySocketSockObject, cbuf []byte, len int, flags int) int {
	var ctx sock_recv_ctx

	if !IS_SELECTABLE(s) {
		select_error(ts)
		return -1
	}
	if len == 0 {
		/* If 0 bytes were requested, do nothing. */
		return 0
	}
	if !sandbox_recv(ts, flags) { // orochi: sandbox_socket.go
		return -1
	}

	ctx.cbuf = cbuf
	ctx.len = len
	ctx.flags = flags
	if sock_call(ts, s, 0, sock_recv_impl, &ctx) < 0 {
		return -1
	}

	return ctx.result
}

/* s.recv(nbytes [,flags]) method */

func sock_recv(ts *ThreadState, self Value, args *TupleObject) Value {
	s := _PySocketSockObject_CAST(self)

	var recvlen, outlen int
	flags := 0
	var buf Value

	if !PyArg_ParseTuple(ts, args, "n|i:recv", &recvlen, &flags) {
		return NULL
	}

	if recvlen < 0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"negative buffersize in recv")
		return NULL
	}
	if recvlen > sock_scratch_min && recvlen <= sock_scratch_size {
		return sock_recv_scratch(ts, s, recvlen, flags)
	}

	/* Allocate a new string. */
	buf = PyBytes_FromStringAndSizeNULL(ts, recvlen)
	if buf.IsNULL() {
		return NULL
	}

	/* Call the guts */
	outlen = sock_recv_guts(ts, s, bytesData(buf), recvlen, flags)
	if outlen < 0 {
		/* An error occurred, release the string and return an
		   error. */
		return NULL
	}
	return sock_finish_bytes(ts, buf, outlen)
}

// sock_scratch_size is the size of the memory that sock_recv_scratch receives
// into, that of a read of asyncio's transports, and sock_scratch_min the most
// that sock_recv receives into the memory of the result. From sock_direct_min
// on, a recv that follows a full one receives into the result too.
const (
	sock_scratch_size = 256 * 1024
	sock_scratch_min  = 1024
	sock_direct_min   = 64 * 1024
)

// sock_recv_scratch is sock_recv for a buffer that is larger than most of what
// arrives.
//
// orochi: C allocates recvlen bytes, which it does not clear, and gives back
// what recv did not fill. Go clears the memory, and what is left of it stays
// allocated until a collection: an event loop would clear 256 KiB for each
// request of 200 bytes, and collect garbage all the time. So the bytes go to
// memory that the calls of the interpreter share, one after the other, and the
// result gets a copy of those that recv has put there, and of nothing else.
//
// A stream of much data fills the buffer each time. After a recv that did, the
// next one receives into memory of its own, as in C, which the result keeps
// when it is nearly full.
func sock_recv_scratch(ts *ThreadState, s *PySocketSockObject, recvlen, flags int) Value {
	if s.recvFull && flags == 0 {
		b := make([]byte, recvlen)
		outlen := sock_recv_guts(ts, s, b, recvlen, flags)
		s.recvFull = outlen == recvlen
		if outlen < 0 {
			return NULL
		}
		if recvlen-outlen <= recvlen/8 {
			return bytesFromSlice(b[:outlen])
		}
		return bytesCopyNew(b[:outlen])
	}
	pool := &ts.interp.sockScratch
	scratch, _ := pool.Get().(*[sock_scratch_size]byte)
	if scratch == nil {
		scratch = new([sock_scratch_size]byte)
	}
	buf := NULL
	switch outlen := sock_recv_guts(ts, s, scratch[:recvlen], recvlen, flags); {
	case outlen > recvlen:
		PyErr_SetString(ts, PyExc_ValueError, "size larger than allocated size")
	case outlen >= 0:
		buf = bytesCopyNew(scratch[:outlen])
		s.recvFull = flags == 0 && outlen == recvlen && recvlen >= sock_direct_min
	}
	pool.Put(scratch)
	return buf
}

//doc:recv_doc

/* s.recv_into(buffer, [nbytes [,flags]]) method */

func sock_recv_into(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	kwlist := []string{"buffer", "nbytes", "flags"}
	s := _PySocketSockObject_CAST(self)

	flags := 0
	var pbuf Py_buffer
	var buf []byte
	var buflen, readlen, recvlen int

	/* Get the buffer's memory */
	if !PyArg_ParseTupleAndKeywords(ts, args, kwds, "w*|ni:recv_into", kwlist,
		&pbuf, &recvlen, &flags) {
		return NULL
	}
	buf = pbuf.Buf
	buflen = pbuf.Len

	if recvlen < 0 {
		PyBuffer_Release(ts, &pbuf)
		PyErr_SetString(ts, PyExc_ValueError,
			"negative buffersize in recv_into")
		return NULL
	}
	if recvlen == 0 {
		/* If nbytes was not specified, use the buffer's length */
		recvlen = buflen
	}

	/* Check if the buffer is large enough */
	if buflen < recvlen {
		PyBuffer_Release(ts, &pbuf)
		PyErr_SetString(ts, PyExc_ValueError,
			"buffer too small for requested bytes")
		return NULL
	}

	/* Call the guts */
	readlen = sock_recv_guts(ts, s, buf, recvlen, flags)
	if readlen < 0 {
		/* Return an error. */
		PyBuffer_Release(ts, &pbuf)
		return NULL
	}

	PyBuffer_Release(ts, &pbuf)
	/* Return the number of bytes read.  Note that we do not do anything
	   special here in the case that readlen < recvlen. */
	return PyLong_FromSsize_t(readlen)
}

//doc:recv_into_doc

type sock_recvfrom_ctx struct {
	cbuf    []byte
	len     int
	flags   int
	addrlen *socklen_t
	addrbuf *sock_addr_t
	result  int
	sock_call_eintr
}

func sock_recvfrom_impl(ts *ThreadState, s *PySocketSockObject, data any) int {
	ctx := data.(*sock_recvfrom_ctx)

	// orochi: a blocking socket waits so that a signal interrupts it
	// (socketmodule_eintr.go); each try starts from the length of the
	// address buffer.
	addrlen := *ctx.addrlen
	ctx.result = sock_recv_intr(ts, ctx.e, get_sock_fd(s), ctx.flags, func(flags int) int {
		*ctx.addrlen = addrlen
		clear(ctx.addrbuf.bytes()[:*ctx.addrlen])
		return libc_recvfrom(ts, get_sock_fd(s), ctx.cbuf[:ctx.len], flags,
			ctx.addrbuf, ctx.addrlen)
	})
	return boolToInt(ctx.result >= 0)
}

/*
 * This is the guts of the recvfrom() and recvfrom_into() methods, which reads
 * into a char buffer.  If you have any inc/def ref to do to the objects that
 * contain the buffer, do it in the caller.  This function returns the number
 * of bytes successfully read.  If there was an error, it returns -1.  Note
 * that it is also possible that we return a number of bytes smaller than the
 * request bytes.
 *
 * 'addr' is a return value for the address object.  Note that you must decref
 * it yourself.
 */
func sock_recvfrom_guts(ts *ThreadState, s *PySocketSockObject, cbuf []byte, len int, flags int,
	addr *Value) int {
	var addrbuf sock_addr_t
	var addrlen socklen_t
	var ctx sock_recvfrom_ctx

	*addr = NULL

	if getsockaddrlen(ts, s, &addrlen) == 0 {
		return -1
	}

	if !IS_SELECTABLE(s) {
		select_error(ts)
		return -1
	}
	if !sandbox_recv(ts, flags) { // orochi: sandbox_socket.go
		return -1
	}

	ctx.cbuf = cbuf
	ctx.len = len
	ctx.flags = flags
	ctx.addrbuf = &addrbuf
	ctx.addrlen = &addrlen
	if sock_call(ts, s, 0, sock_recvfrom_impl, &ctx) < 0 {
		return -1
	}

	*addr = makesockaddr(ts, get_sock_fd(s), &addrbuf, int(addrlen),
		s.sock_proto)
	if addr.IsNULL() {
		return -1
	}

	return ctx.result
}

/* s.recvfrom(nbytes [,flags]) method */

func sock_recvfrom(ts *ThreadState, self Value, args *TupleObject) Value {
	s := _PySocketSockObject_CAST(self)

	buf := NULL
	addr := NULL
	ret := NULL
	flags := 0
	var recvlen, outlen int

	if !PyArg_ParseTuple(ts, args, "n|i:recvfrom", &recvlen, &flags) {
		return NULL
	}

	if recvlen < 0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"negative buffersize in recvfrom")
		return NULL
	}

	buf = PyBytes_FromStringAndSizeNULL(ts, recvlen)
	if buf.IsNULL() {
		return NULL
	}

	outlen = sock_recvfrom_guts(ts, s, bytesData(buf),
		recvlen, flags, &addr)
	if outlen < 0 {
		goto finally
	}

	buf = sock_finish_bytes(ts, buf, outlen)
	if buf.IsNULL() {
		goto finally
	}

	ret = PyTuple_Pack(buf, addr)

finally:
	return ret
}

//doc:recvfrom_doc

/* s.recvfrom_into(buffer[, nbytes [,flags]]) method */

func sock_recvfrom_into(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	kwlist := []string{"buffer", "nbytes", "flags"}
	s := _PySocketSockObject_CAST(self)

	flags := 0
	var pbuf Py_buffer
	var buf []byte
	var readlen, buflen, recvlen int

	addr := NULL

	if !PyArg_ParseTupleAndKeywords(ts, args, kwds, "w*|ni:recvfrom_into",
		kwlist, &pbuf,
		&recvlen, &flags) {
		return NULL
	}
	buf = pbuf.Buf
	buflen = pbuf.Len

	if recvlen < 0 {
		PyBuffer_Release(ts, &pbuf)
		PyErr_SetString(ts, PyExc_ValueError,
			"negative buffersize in recvfrom_into")
		return NULL
	}
	if recvlen == 0 {
		/* If nbytes was not specified, use the buffer's length */
		recvlen = buflen
	} else if recvlen > buflen {
		PyBuffer_Release(ts, &pbuf)
		PyErr_SetString(ts, PyExc_ValueError,
			"nbytes is greater than the length of the buffer")
		return NULL
	}

	readlen = sock_recvfrom_guts(ts, s, buf, recvlen, flags, &addr)
	if readlen < 0 {
		PyBuffer_Release(ts, &pbuf)
		/* Return an error */
		return NULL
	}

	PyBuffer_Release(ts, &pbuf)
	/* Return the number of bytes read and the address.  Note that we do
	   not do anything special here in the case that readlen < recvlen. */
	return PyTuple_Pack(PyLong_FromSsize_t(readlen), addr)
}

//doc:recvfrom_into_doc

/*
The sendmsg() and recvmsg[_into]() methods require a working

	CMSG_LEN().  See the comment near get_CMSG_LEN().
*/
type sock_recvmsg_ctx struct {
	msg    *msghdr
	flags  int
	result int
	sock_call_eintr
}

func sock_recvmsg_impl(ts *ThreadState, s *PySocketSockObject, data any) int {
	ctx := data.(*sock_recvmsg_ctx)

	// orochi: a blocking socket waits so that a signal interrupts it
	// (socketmodule_eintr.go); each try starts from the lengths of the
	// buffers of the address and the ancillary data. darwin gives the
	// flags of the call back in msg_flags, without the MSG_DONTWAIT that
	// the wait adds.
	in := ctx.msg.Msghdr
	ctx.result = sock_recv_intr(ts, ctx.e, get_sock_fd(s), ctx.flags, func(flags int) int {
		ctx.msg.Namelen = in.Namelen
		ctx.msg.Controllen = in.Controllen
		ctx.msg.Flags = in.Flags
		n := libc_recvmsg(ts, get_sock_fd(s), &ctx.msg.Msghdr, flags)
		if flags != ctx.flags {
			ctx.msg.Flags &^= unix.MSG_DONTWAIT
		}
		return n
	})
	return boolToInt(ctx.result >= 0)
}

// iovec is a struct iovec over the Go slice of a buffer (orochi: the
// Py_buffer's memory, which the C library reads or writes).
type iovec = []byte

/*
 * Call recvmsg() with the supplied iovec structures, flags, and
 * ancillary data buffer size (controllen).  Returns the tuple return
 * value for recvmsg() or recvmsg_into(), with the first item provided
 * by the supplied makeval() function.  makeval() will be called with
 * the length read and makeval_data as arguments, and must return a
 * new reference (which will be decrefed if there is a subsequent
 * error).  On error, closes any file descriptors received via
 * SCM_RIGHTS.
 */
func sock_recvmsg_guts(ts *ThreadState, s *PySocketSockObject, iov []iovec,
	flags int, controllen int,
	makeval func(ts *ThreadState, received int, data any) Value, makeval_data any) Value {
	var addrbuf sock_addr_t
	var addrbuflen socklen_t
	var msg msghdr
	cmsg_list, retval := NULL, NULL
	var controlbuf []byte
	var cmsgh int
	var cmsgdatalen uint64
	var cmsg_status int
	var ctx sock_recvmsg_ctx
	var iovs []unix.Iovec
	var item, addrobj Value
	var ret int
	returned := false

	/* XXX: POSIX says that msg_name and msg_namelen "shall be
	   ignored" when the socket is connected (Linux fills them in
	   anyway for AF_UNIX sockets at least).  Normally msg_namelen
	   seems to be set to 0 if there's no address, but try to
	   initialize msg_name to something that won't be mistaken for a
	   real address if that doesn't happen. */
	if getsockaddrlen(ts, s, &addrbuflen) == 0 {
		return NULL
	}
	if !sandbox_recv(ts, flags) { // orochi: sandbox_socket.go
		return NULL
	}
	// memset(&addrbuf, 0, addrbuflen): addrbuf is zero.
	addrbuf.sa().Family = unix.AF_UNSPEC

	if controllen < 0 || controllen > SOCKLEN_T_LIMIT {
		PyErr_SetString(ts, PyExc_ValueError,
			"invalid ancillary data buffer length")
		return NULL
	}
	if controllen > 0 {
		if allocTooLarge(controllen) {
			return PyErr_NoMemory(ts)
		}
		controlbuf = make([]byte, controllen)
	}

	/* Make the system call. */
	if !IS_SELECTABLE(s) {
		select_error(ts)
		goto finally
	}

	iovs = make_iovecs(iov)
	msg.Name = (*byte)(unsafe.Pointer(&addrbuf))
	msg.Namelen = addrbuflen
	if len(iovs) > 0 {
		msg.Iov = &iovs[0]
	}
	msg.SetIovlen(len(iov))
	msg.control = controlbuf
	if controlbuf != nil {
		msg.Control = &controlbuf[0]
	}
	msg.SetControllen(controllen)

	ctx.msg = &msg
	ctx.flags = flags
	ctx.result = -1
	defer func() {
		if !returned && ctx.result >= 0 {
			// The thread ends (restore_or), and nobody else knows the
			// descriptors received.
			cmsg_fds(&msg, func(fd int) { unix.Close(fd) })
		}
	}()
	ret = sock_call(ts, s, 0, sock_recvmsg_impl, &ctx)
	returned = true
	if ret < 0 {
		goto finally
	}
	if ts.interp.sandbox != nil {
		// orochi: the descriptors received are the code's
		// (sandbox_fds.go).
		cmsg_fds(&msg, func(fd int) { sandboxFdAdd(ts, fd) })
	}

	/* Make list of (level, type, data) tuples from control messages. */
	cmsg_list = PyList_New(0).value()

	/* Check for empty ancillary data as old CMSG_FIRSTHDR()
	   implementations didn't do so. */
	cmsgh = -1
	if msg.controllen() > 0 {
		cmsgh = CMSG_FIRSTHDR(&msg)
	}
	for ; cmsgh != -1; cmsgh = CMSG_NXTHDR(&msg, cmsgh) {
		var bytes, tuple Value
		var tmp int

		cmsg_status = get_cmsg_data_len(&msg, cmsgh, &cmsgdatalen)
		if cmsg_status != 0 {
			if PyErr_WarnEx(ts, PyExc_RuntimeWarning,
				"received malformed or improperly-truncated "+
					"ancillary data", 1) == -1 {
				goto err_closefds
			}
		}
		if cmsg_status < 0 {
			break
		}
		if cmsgdatalen > uint64(maxSsize) {
			PyErr_SetString(ts, PyExc_OSError, "control message too long")
			goto err_closefds
		}

		data := CMSG_DATA(cmsgh)
		bytes = PyBytes_FromStringAndSize(string(msg.control[data : data+int(cmsgdatalen)]))
		h := msg.cmsg(cmsgh)
		tuple = PyTuple_Pack(PyLong_FromLong(int64(h.Level)),
			PyLong_FromLong(int64(h.Type)), bytes)
		tmp = PyList_Append(ts, cmsg_list, tuple)
		if tmp != 0 {
			goto err_closefds
		}

		if cmsg_status != 0 {
			break
		}
	}

	item = makeval(ts, ctx.result, makeval_data)
	if msg.Namelen > addrbuflen {
		addrobj = makesockaddr(ts, get_sock_fd(s), &addrbuf, int(addrbuflen), s.sock_proto)
	} else {
		addrobj = makesockaddr(ts, get_sock_fd(s), &addrbuf, int(msg.Namelen), s.sock_proto)
	}
	if item.IsNULL() || addrobj.IsNULL() {
		goto err_closefds
	}
	retval = PyTuple_Pack(item,
		cmsg_list,
		PyLong_FromLong(int64(msg.Flags)),
		addrobj)

finally:
	return retval

err_closefds:
	/* Close all descriptors coming from SCM_RIGHTS, so they don't leak. */
	// orochi: through the table of descriptors in a sandbox
	// (sandbox_fds.go).
	cmsg_fds(&msg, func(fd int) { sandboxClose(ts, fd) })
	goto finally
}

// cmsg_fds calls f with each descriptor of the SCM_RIGHTS control
// messages of msg: the loop of sock_recvmsg_guts's err_closefds.
func cmsg_fds(msg *msghdr, f func(fd int)) {
	var cmsgdatalen uint64
	cmsgh := -1
	if msg.controllen() > 0 {
		cmsgh = CMSG_FIRSTHDR(msg)
	}
	for ; cmsgh != -1; cmsgh = CMSG_NXTHDR(msg, cmsgh) {
		cmsg_status := get_cmsg_data_len(msg, cmsgh, &cmsgdatalen)
		if cmsg_status < 0 {
			break
		}
		h := msg.cmsg(cmsgh)
		if h.Level == unix.SOL_SOCKET &&
			h.Type == unix.SCM_RIGHTS {
			var numfds uint64
			numfds = cmsgdatalen / 4 // sizeof(int)
			fdp := CMSG_DATA(cmsgh)
			for ; numfds > 0; numfds-- {
				f(int(int32(binaryNativeUint32(msg.control[fdp:]))))
				fdp += 4
			}
		}
		if cmsg_status != 0 {
			break
		}
	}
}

// make_iovecs returns the struct iovec array of the buffers iov.
func make_iovecs(iov []iovec) []unix.Iovec {
	iovs := make([]unix.Iovec, len(iov))
	for i, b := range iov {
		if len(b) > 0 {
			iovs[i].Base = &b[0]
		}
		iovs[i].SetLen(len(b))
	}
	return iovs
}

func makeval_recvmsg(ts *ThreadState, received int, data any) Value {
	buf := data.(*Value)
	*buf = sock_finish_bytes(ts, *buf, received)
	return *buf
}

// sock_finish_bytes is PyBytesWriter_FinishWithSize for the bytes object buf
// that a call has filled: it returns the first size bytes, or NULL with an
// exception when size is more than buf has (with MSG_TRUNC, Linux gives the
// length of the whole datagram).
func sock_finish_bytes(ts *ThreadState, buf Value, size int) Value {
	if size > PyBytes_GET_SIZE(buf) {
		PyErr_SetString(ts, PyExc_ValueError, "size larger than allocated size")
		return NULL
	}
	if size != PyBytes_GET_SIZE(buf) && _PyBytes_Resize(ts, &buf, size) < 0 {
		return NULL
	}
	return buf
}

/* s.recvmsg(bufsize[, ancbufsize[, flags]]) method */

func sock_recvmsg(ts *ThreadState, self Value, args *TupleObject) Value {
	s := _PySocketSockObject_CAST(self)

	var bufsize, ancbufsize int
	flags := 0
	var iov [1]iovec
	buf, retval := NULL, NULL

	if !PyArg_ParseTuple(ts, args, "n|ni:recvmsg", &bufsize, &ancbufsize, &flags) {
		return NULL
	}

	if bufsize < 0 {
		PyErr_SetString(ts, PyExc_ValueError, "negative buffer size in recvmsg()")
		return NULL
	}
	if buf = PyBytes_FromStringAndSizeNULL(ts, bufsize); buf.IsNULL() {
		return NULL
	}
	iov[0] = bytesData(buf)

	/* Note that we're passing a pointer to *our pointer* to the bytes
	   object here (&buf); makeval_recvmsg() may incref the object, or
	   deallocate it and set our pointer to NULL. */
	retval = sock_recvmsg_guts(ts, s, iov[:], flags, ancbufsize,
		makeval_recvmsg, &buf)
	return retval
}

//doc:recvmsg_doc

func makeval_recvmsg_into(ts *ThreadState, received int, data any) Value {
	return PyLong_FromSsize_t(received)
}

/* s.recvmsg_into(buffers[, ancbufsize[, flags]]) method */

func sock_recvmsg_into(ts *ThreadState, self Value, args *TupleObject) Value {
	s := _PySocketSockObject_CAST(self)

	var ancbufsize int
	flags := 0
	var iovs []iovec
	var i, nitems, nbufs int
	var bufs []Py_buffer
	var buffers_arg, fast Value
	retval := NULL

	if !PyArg_ParseTuple(ts, args, "O|ni:recvmsg_into",
		&buffers_arg, &ancbufsize, &flags) {
		return NULL
	}

	if fast = PySequence_Tuple(ts, buffers_arg); fast.IsNULL() {
		PyErr_SetString(ts, PyExc_TypeError,
			"recvmsg_into() argument 1 must be an iterable")
		return NULL
	}
	nitems = len(PySequence_Fast_ITEMS(fast))
	if nitems > INT_MAX {
		PyErr_SetString(ts, PyExc_OSError, "recvmsg_into() argument 1 is too long")
		goto finally
	}

	/* Fill in an iovec for each item, and save the Py_buffer
	   structs to release afterwards. */
	if nitems > 0 {
		iovs = make([]iovec, nitems)
		bufs = make([]Py_buffer, nitems)
	}
	for ; nbufs < nitems; nbufs++ {
		if !PyArg_Parse(ts, PySequence_Fast_ITEMS(fast)[nbufs],
			"w*;recvmsg_into() argument 1 must be an iterable "+
				"of single-segment read-write buffers",
			&bufs[nbufs]) {
			goto finally
		}
		iovs[nbufs] = bufs[nbufs].Buf[:bufs[nbufs].Len]
	}
	retval = sock_recvmsg_guts(ts, s, iovs, flags, ancbufsize,
		makeval_recvmsg_into, nil)
finally:
	for i = 0; i < nbufs; i++ {
		PyBuffer_Release(ts, &bufs[i])
	}
	return retval
}

//doc:recvmsg_into_doc

type sock_send_ctx struct {
	buf    []byte
	len    int
	flags  int
	result int
	sock_call_eintr
}

func sock_send_impl(ts *ThreadState, s *PySocketSockObject, data any) int {
	ctx := data.(*sock_send_ctx)

	// orochi: a blocking socket waits so that a signal interrupts it
	// (socketmodule_eintr.go).
	ctx.result = sock_send_intr(ts, ctx.e, s, ctx.len, ctx.flags, false, func(off, n, flags int) int {
		return libc_send(ts, get_sock_fd(s), ctx.buf[off:off+n], flags)
	})
	return boolToInt(ctx.result >= 0)
}

/* s.send(data [,flags]) method */

// _socket_socket_send_impl is socket.send.
func _socket_socket_send_impl(ts *ThreadState, s *PySocketSockObject, pbuf *Py_buffer, flags int) Value {
	var ctx sock_send_ctx

	if !IS_SELECTABLE(s) {
		return select_error(ts)
	}
	if !sandbox_send(ts, flags) { // orochi: sandbox_socket.go
		return NULL
	}
	ctx.buf = pbuf.Buf
	ctx.len = pbuf.Len
	ctx.flags = flags
	if sock_call(ts, s, 1, sock_send_impl, &ctx) < 0 {
		return NULL
	}

	return PyLong_FromSsize_t(ctx.result)
}

// _socket_socket_send parses the arguments of socket.send (Argument Clinic).
func _socket_socket_send(ts *ThreadState, self Value, args []Value) Value {
	return_value := NULL
	var pbuf Py_buffer
	flags := 0
	nargs := len(args)

	if !_PyArg_CheckPositional(ts, "send", nargs, 1, 2) {
		goto exit
	}
	if PyObject_GetBuffer(ts, args[0], &pbuf, PyBUF_SIMPLE) != 0 {
		goto exit
	}
	if nargs < 2 {
		goto skip_optional
	}
	flags = PyLong_AsInt(ts, args[1])
	if flags == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
skip_optional:
	return_value = _socket_socket_send_impl(ts, _PySocketSockObject_CAST(self), &pbuf, flags)

exit:
	if !pbuf.Obj.IsNULL() {
		PyBuffer_Release(ts, &pbuf)
	}
	return return_value
}

//doc:send_doc

/* s.sendall(data [,flags]) method */

// _socket_socket_sendall_impl is socket.sendall.
func _socket_socket_sendall_impl(ts *ThreadState, s *PySocketSockObject, pbuf *Py_buffer, flags int) Value {
	var buf []byte
	var len_, n int
	var ctx sock_send_ctx
	has_timeout := s.sock_timeout > 0
	timeout := s.sock_timeout
	var deadline PyTime_t
	deadline_initialized := false
	res := NULL

	buf = pbuf.Buf
	len_ = pbuf.Len

	if !IS_SELECTABLE(s) {
		return select_error(ts)
	}
	if !sandbox_send(ts, flags) { // orochi: sandbox_socket.go
		return NULL
	}

	for {
		if has_timeout {
			if deadline_initialized {
				/* recompute the timeout */
				timeout = _PyDeadline_Get(deadline)
			} else {
				deadline_initialized = true
				deadline = _PyDeadline_Init(timeout)
			}

			if timeout <= 0 {
				PyErr_SetString(ts, PyExc_TimeoutError, "timed out")
				goto done
			}
		}

		ctx.buf = buf
		ctx.len = len_
		ctx.flags = flags
		if sock_call_ex(ts, s, 1, sock_send_impl, &ctx, 0, nil, timeout) < 0 {
			goto done
		}
		n = ctx.result

		buf = buf[n:]
		len_ -= n

		/* We must run our signal handlers before looping again.
		   send() can return a successful partial write when it is
		   interrupted, so we can't restrict ourselves to EINTR. */
		if PyErr_CheckSignals(ts) != 0 {
			goto done
		}
		if !(len_ > 0) {
			break
		}
	}

	res = Py_None

done:
	return res
}

// _socket_socket_sendall parses the arguments of socket.sendall (Argument Clinic).
func _socket_socket_sendall(ts *ThreadState, self Value, args []Value) Value {
	return_value := NULL
	var pbuf Py_buffer
	flags := 0
	nargs := len(args)

	if !_PyArg_CheckPositional(ts, "sendall", nargs, 1, 2) {
		goto exit
	}
	if PyObject_GetBuffer(ts, args[0], &pbuf, PyBUF_SIMPLE) != 0 {
		goto exit
	}
	if nargs < 2 {
		goto skip_optional
	}
	flags = PyLong_AsInt(ts, args[1])
	if flags == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
skip_optional:
	return_value = _socket_socket_sendall_impl(ts, _PySocketSockObject_CAST(self), &pbuf, flags)

exit:
	if !pbuf.Obj.IsNULL() {
		PyBuffer_Release(ts, &pbuf)
	}
	return return_value
}

//doc:sendall_doc

type sock_sendto_ctx struct {
	buf     []byte
	len     int
	flags   int
	addrlen int
	addrbuf *sock_addr_t
	result  int
	sock_call_eintr
}

func sock_sendto_impl(ts *ThreadState, s *PySocketSockObject, data any) int {
	ctx := data.(*sock_sendto_ctx)

	// orochi: a blocking socket waits so that a signal interrupts it
	// (socketmodule_eintr.go).
	ctx.result = sock_send_intr(ts, ctx.e, s, ctx.len, ctx.flags, false, func(off, n, flags int) int {
		return libc_sendto(ts, get_sock_fd(s), ctx.buf[off:off+n], flags,
			ctx.addrbuf, socklen_t(ctx.addrlen))
	})
	return boolToInt(ctx.result >= 0)
}

/* s.sendto(data, [flags,] sockaddr) method */

func sock_sendto(ts *ThreadState, self Value, args *TupleObject) Value {
	defer sandboxUnpin(ts, len(ts.sandboxPins))
	s := _PySocketSockObject_CAST(self)

	var pbuf Py_buffer
	var addro Value
	var arglen int
	var addrbuf sock_addr_t
	var addrlen, flags int
	var ctx sock_sendto_ctx

	flags = 0
	arglen = PyTuple_Size(ts, args.value())
	switch arglen {
	case 2:
		if !PyArg_ParseTuple(ts, args, "y*O:sendto", &pbuf, &addro) {
			return NULL
		}
	case 3:
		if !PyArg_ParseTuple(ts, args, "y*iO:sendto",
			&pbuf, &flags, &addro) {
			return NULL
		}
	default:
		PyErr_Format(ts, PyExc_TypeError,
			"sendto() takes 2 or 3 arguments (%zd given)",
			arglen)
		return NULL
	}

	if !IS_SELECTABLE(s) {
		PyBuffer_Release(ts, &pbuf)
		return select_error(ts)
	}

	// orochi: the flags in a sandbox (sandbox_socket.go).
	if !sandbox_send(ts, flags) || getsockaddrarg(ts, s, addro, &addrbuf, &addrlen, "sendto") == 0 {
		PyBuffer_Release(ts, &pbuf)
		return NULL
	}

	if PySys_Audit(ts, "socket.sendto", self, addro) < 0 {
		PyBuffer_Release(ts, &pbuf)
		return NULL
	}

	ctx.buf = pbuf.Buf
	ctx.len = pbuf.Len
	ctx.flags = flags
	ctx.addrlen = addrlen
	ctx.addrbuf = &addrbuf
	if sock_call(ts, s, 1, sock_sendto_impl, &ctx) < 0 {
		PyBuffer_Release(ts, &pbuf)
		return NULL
	}
	PyBuffer_Release(ts, &pbuf)

	return PyLong_FromSsize_t(ctx.result)
}

//doc:sendto_doc

/*
The sendmsg() and recvmsg[_into]() methods require a working

	CMSG_LEN().  See the comment near get_CMSG_LEN().
*/
type sock_sendmsg_ctx struct {
	msg    *msghdr
	flags  int
	result int
	sock_call_eintr
}

func sock_sendmsg_iovec(ts *ThreadState, s *PySocketSockObject, data_arg Value,
	msg *msghdr,
	databufsout *[]Py_buffer, ndatabufsout *int) int {
	var ndataparts, ndatabufs int
	result := -1
	var iovs []iovec
	data_fast := NULL
	var databufs []Py_buffer

	/* Fill in an iovec for each message part, and save the Py_buffer
	   structs to release afterwards. */
	data_fast = PySequence_Tuple(ts, data_arg)
	if data_fast.IsNULL() {
		PyErr_SetString(ts, PyExc_TypeError,
			"sendmsg() argument 1 must be an iterable")
		goto finally
	}

	ndataparts = len(PySequence_Fast_ITEMS(data_fast))
	if ndataparts > INT_MAX {
		PyErr_SetString(ts, PyExc_OSError, "sendmsg() argument 1 is too long")
		goto finally
	}

	if ndataparts > 0 {
		iovs = make([]iovec, ndataparts)
		databufs = make([]Py_buffer, ndataparts)
	}
	for ; ndatabufs < ndataparts; ndatabufs++ {
		if PyObject_GetBuffer(ts, PySequence_Fast_ITEMS(data_fast)[ndatabufs],
			&databufs[ndatabufs], PyBUF_SIMPLE) < 0 {
			goto finally
		}
		iovs[ndatabufs] = databufs[ndatabufs].Buf[:databufs[ndatabufs].Len]
	}
	result = 0
finally:
	if civs := make_iovecs(iovs); len(civs) > 0 {
		msg.Iov = &civs[0]
	}
	msg.SetIovlen(ndataparts)
	*databufsout = databufs
	*ndatabufsout = ndatabufs
	return result
}

func sock_sendmsg_impl(ts *ThreadState, s *PySocketSockObject, data any) int {
	ctx := data.(*sock_sendmsg_ctx)

	// orochi: a blocking socket waits so that a signal interrupts it
	// (socketmodule_eintr.go).
	ctx.result = sock_send_intr(ts, ctx.e, s, msghdr_size(ctx.msg), ctx.flags, ctx.msg.Controllen > 0, func(off, n, flags int) int {
		return libc_sendmsg(ts, get_sock_fd(s), sendmsg_from(ctx.msg, off, n), flags)
	})
	return boolToInt(ctx.result >= 0)
}

/* s.sendmsg(buffers[, ancdata[, flags[, address]]]) method */

// _socket_socket_sendmsg_impl is socket.sendmsg.
func _socket_socket_sendmsg_impl(ts *ThreadState, s *PySocketSockObject, data_arg, cmsg_arg Value, flags int, addr_arg Value) Value {
	defer sandboxUnpin(ts, len(ts.sandboxPins))

	var i, ndatabufs, ncmsgs, ncmsgbufs int
	var databufs []Py_buffer
	var addrbuf sock_addr_t
	var msg msghdr
	type cmsginfo struct {
		level int
		type_ int
		data  Py_buffer
	}
	var cmsgs []cmsginfo
	var controlbuf []byte
	var controllen, controllen_last uint64
	var addrlen int
	cmsg_fast, retval := NULL, NULL
	var ctx sock_sendmsg_ctx

	// memset(&msg, 0, sizeof(msg)): msg is zero.

	if !sandbox_send(ts, flags) { // orochi: sandbox_socket.go
		goto finally
	}
	/* Parse destination address. */
	if !addr_arg.IsNULL() && !Is(addr_arg, Py_None) {
		if getsockaddrarg(ts, s, addr_arg, &addrbuf, &addrlen,
			"sendmsg") == 0 {
			goto finally
		}
		if PySys_Audit(ts, "socket.sendmsg", valueOf(s), addr_arg) < 0 {
			return NULL
		}
		msg.Name = (*byte)(unsafe.Pointer(&addrbuf))
		msg.Namelen = socklen_t(addrlen)
	} else {
		if PySys_Audit(ts, "socket.sendmsg", valueOf(s), Py_None) < 0 {
			return NULL
		}
	}

	/* Fill in an iovec for each message part, and save the Py_buffer
	   structs to release afterwards. */
	if sock_sendmsg_iovec(ts, s, data_arg, &msg, &databufs, &ndatabufs) == -1 {
		goto finally
	}

	if cmsg_arg.IsNULL() {
		ncmsgs = 0
	} else {
		cmsg_fast = PySequence_Tuple(ts, cmsg_arg)
		if cmsg_fast.IsNULL() {
			PyErr_SetString(ts, PyExc_TypeError,
				"sendmsg() argument 2 must be an iterable")
			goto finally
		}
		ncmsgs = PyTuple_GET_SIZE(asTuple(cmsg_fast))
	}

	/* Save level, type and Py_buffer for each control message,
	   and calculate total size. */
	if ncmsgs > 0 {
		if ts.interp.sandbox != nil && !sandbox_sock_family(ts, s) {
			goto finally // orochi: sandbox_socket.go
		}
		cmsgs = make([]cmsginfo, ncmsgs)
	}
	controllen, controllen_last = 0, 0
	for ncmsgbufs < ncmsgs {
		var bufsize, space uint64
		item := PyTuple_GET_ITEM(asTuple(cmsg_fast), ncmsgbufs)

		if !PyArg_Parse(ts, item,
			"(iiy*):[sendmsg() ancillary data items]",
			&cmsgs[ncmsgbufs].level,
			&cmsgs[ncmsgbufs].type_,
			&cmsgs[ncmsgbufs].data) {
			goto finally
		}
		bufsize = uint64(cmsgs[ncmsgbufs].data.Len)
		ncmsgbufs++
		if ts.interp.sandbox != nil && !sandbox_allowed(ts, sandbox_cmsg_check(s.sock_family,
			cmsgs[ncmsgbufs-1].level, cmsgs[ncmsgbufs-1].type_)) {
			goto finally // orochi: sandbox_socket.go
		}

		if !get_CMSG_SPACE(bufsize, &space) {
			PyErr_SetString(ts, PyExc_OSError, "ancillary data item too large")
			goto finally
		}
		controllen += space
		if controllen > SOCKLEN_T_LIMIT || controllen < controllen_last {
			PyErr_SetString(ts, PyExc_OSError, "too much ancillary data")
			goto finally
		}
		controllen_last = controllen
	}

	/* Construct ancillary data block from control message info. */
	if ncmsgbufs > 0 {
		cmsgh := -1

		controlbuf = make([]byte, controllen)
		msg.control = controlbuf
		msg.Control = &controlbuf[0]
		msg.SetControllen(int(controllen))

		/* Need to zero out the buffer as a workaround for glibc's
		   CMSG_NXTHDR() implementation.  After getting the pointer to
		   the next header, it checks its (uninitialized) cmsg_len
		   member to see if the "message" fits in the buffer, and
		   returns NULL if it doesn't.  Zero-filling the buffer
		   ensures that this doesn't happen. */
		for i = 0; i < ncmsgbufs; i++ {
			var msg_len uint64
			data_len := uint64(cmsgs[i].data.Len)
			enough_space := false

			if i == 0 {
				cmsgh = CMSG_FIRSTHDR(&msg)
			} else {
				cmsgh = CMSG_NXTHDR(&msg, cmsgh)
			}
			if cmsgh == -1 {
				name := "CMSG_NXTHDR"
				if i == 0 {
					name = "CMSG_FIRSTHDR"
				}
				PyErr_Format(ts, PyExc_RuntimeError,
					"unexpected NULL result from %s()",
					name)
				goto finally
			}
			if !get_CMSG_LEN(data_len, &msg_len) {
				PyErr_SetString(ts, PyExc_RuntimeError,
					"item size out of range for CMSG_LEN()")
				goto finally
			}
			if cmsg_min_space(&msg, cmsgh, msg_len) {
				var space uint64

				msg.cmsg(cmsgh).SetLen(int(msg_len))
				if get_cmsg_data_space(&msg, cmsgh, &space) {
					enough_space = space >= data_len
				}
			}
			if !enough_space {
				PyErr_SetString(ts, PyExc_RuntimeError,
					"ancillary data does not fit in calculated "+
						"space")
				goto finally
			}
			msg.cmsg(cmsgh).Level = int32(cmsgs[i].level)
			msg.cmsg(cmsgh).Type = int32(cmsgs[i].type_)
			copy(msg.control[CMSG_DATA(cmsgh):], cmsgs[i].data.Buf[:data_len])
		}
	}

	/* Make the system call. */
	if !IS_SELECTABLE(s) {
		select_error(ts)
		goto finally
	}

	if sb := ts.interp.sandbox; sb != nil {
		// orochi: the descriptors sent are the code's, held until the
		// message is sent (sandbox_fds.go).
		var held []int
		bad := false
		cmsg_fds(&msg, func(fd int) {
			if bad {
				return
			}
			if !sb.fds.use(fd) {
				bad = true
				return
			}
			held = append(held, fd)
		})
		defer func() {
			for _, fd := range held {
				sb.fds.done(fd)
			}
		}()
		if bad {
			sandboxSetBadFd(ts)
			s.errorhandler(ts)
			goto finally
		}
	}

	ctx.msg = &msg
	ctx.flags = flags
	if sock_call(ts, s, 1, sock_sendmsg_impl, &ctx) < 0 {
		goto finally
	}

	retval = PyLong_FromSsize_t(ctx.result)

finally:
	for i = 0; i < ncmsgbufs; i++ {
		PyBuffer_Release(ts, &cmsgs[i].data)
	}
	for i = 0; i < ndatabufs; i++ {
		PyBuffer_Release(ts, &databufs[i])
	}
	return retval
}

// _socket_socket_sendmsg parses the arguments of socket.sendmsg (Argument Clinic).
func _socket_socket_sendmsg(ts *ThreadState, self Value, args []Value) Value {
	return_value := NULL
	var data_arg Value
	cmsg_arg := NULL
	flags := 0
	addr_arg := NULL
	nargs := len(args)

	if !_PyArg_CheckPositional(ts, "sendmsg", nargs, 1, 4) {
		goto exit
	}
	data_arg = args[0]
	if nargs < 2 {
		goto skip_optional
	}
	cmsg_arg = args[1]
	if nargs < 3 {
		goto skip_optional
	}
	flags = PyLong_AsInt(ts, args[2])
	if flags == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	if nargs < 4 {
		goto skip_optional
	}
	addr_arg = args[3]
skip_optional:
	return_value = _socket_socket_sendmsg_impl(ts, _PySocketSockObject_CAST(self), data_arg, cmsg_arg, flags, addr_arg)

exit:
	return return_value
}

//doc:sendmsg_doc

/* s.shutdown(how) method */

func sock_shutdown(ts *ThreadState, self, arg Value) Value {
	s := _PySocketSockObject_CAST(self)
	var how int
	var res int

	how = PyLong_AsInt(ts, arg)
	if how == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	if sandboxDeniesValue(ts, how, unix.SHUT_RD, unix.SHUT_WR, unix.SHUT_RDWR) { // orochi: sandbox.go
		return NULL
	}
	_save := PyEval_SaveThread(ts)
	res = libc_shutdown(ts, get_sock_fd(s), how)
	PyEval_RestoreThread(_save)
	if res < 0 {
		return s.errorhandler(ts)
	}
	return Py_None
}

//doc:shutdown_doc

/* List of methods for socket objects */

var sock_methods []PyMethodDef

/* SockObject members */
var sock_memberlist = []PyMemberDef{
	{Name: "family", Get: func(ts *ThreadState, obj Value) Value {
		return PyLong_FromLong(int64(int32(_PySocketSockObject_CAST(obj).sock_family)))
	}, Flags: Py_READONLY, ReadOnly: true, Doc: "the socket family"},
	{Name: "type", Get: func(ts *ThreadState, obj Value) Value {
		return PyLong_FromLong(int64(int32(_PySocketSockObject_CAST(obj).sock_type)))
	}, Flags: Py_READONLY, ReadOnly: true, Doc: "the socket type"},
	{Name: "proto", Get: func(ts *ThreadState, obj Value) Value {
		return PyLong_FromLong(int64(int32(_PySocketSockObject_CAST(obj).sock_proto)))
	}, Flags: Py_READONLY, ReadOnly: true, Doc: "the socket protocol"},
}

var sock_getsetlist = []PyGetSetDef{
	{Name: "timeout", Get: sock_gettimeout_getter, Doc: "the socket timeout"},
}

/* Deallocate a socket object in response to the last Py_DECREF().
   First close the file description. */

func sock_finalize(ts *ThreadState, self Value) {
	s := _PySocketSockObject_CAST(self)
	var fd SOCKET_T

	/* Save the current exception, if any. */
	exc := PyErr_GetRaisedException(ts)

	if get_sock_fd(s) != INVALID_SOCKET {
		// orochi: finalizerWarn (finalize_messages.go).
		finalizerWarn(ts, self, "unclosed %R", self, "Exception ignored while "+
			"finalizing socket %R")

		/* Only close the socket *after* logging the ResourceWarning warning
		   to allow the logger to call socket methods like
		   socket.getsockname(). If the socket is closed before, socket
		   methods fails with the EBADF error. */
		fd = get_sock_fd(s)
		set_sock_fd(s, INVALID_SOCKET)

		/* We do not want to retry upon EINTR: see sock_close() */
		_save := PyEval_SaveThread(ts)
		sandboxClose(ts, fd) // orochi: libc_close (sandbox_fds.go)
		PyEval_RestoreThread(_save)
	}

	/* Restore the saved exception. */
	PyErr_SetRaisedException(ts, exc)
}

// idleSocket reports whether the finalizer of o, a socket, does nothing, as the
// socket is closed or detached, or only closes it (registerFinalizerIdle): the text
// of its warning calls the __repr__ of the class, which must be this module's or
// that of socket.py.
func idleSocket(ts *ThreadState, o *Object) bool {
	if get_sock_fd(cast[PySocketSockObject](o)) == INVALID_SOCKET {
		return true
	}
	return (isFunc(o.ObType.TpRepr, sock_repr) || definesInLibrary(ts, o.ObType, "socket.py", "socket", "__repr__")) &&
		resourceWarningsIgnored(ts)
}

func sock_repr(ts *ThreadState, self Value) Value {
	s := _PySocketSockObject_CAST(self)
	var sock_fd int64
	/* On Windows, this test is needed because SOCKET_T is unsigned */
	if get_sock_fd(s) == INVALID_SOCKET {
		sock_fd = -1
	} else {
		sock_fd = int64(get_sock_fd(s))
	}
	return PyUnicode_FromFormat(ts,
		"<socket object, fd=%ld, family=%d, type=%d, proto=%d>",
		sock_fd, s.sock_family,
		s.sock_type,
		s.sock_proto)
}

/* Create a new, uninitialized socket object. */

func sock_new(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	var new Value

	new = PyType_GenericAlloc(ts, type_, 0)
	if !new.IsNULL() {
		s := _PySocketSockObject_CAST(new)
		set_sock_fd(s, INVALID_SOCKET)
		s.sock_timeout = _PyTime_FromSeconds(-1)
		s.errorhandler = set_error
	}
	return new
}

/* Initialize a new socket object. */

/*[clinic input]
_socket.socket.__init__ as sock_initobj
    family: int = -1
    type: int = -1
    proto: int = -1
    fileno as fdobj: object = NULL
[clinic start generated code]*/

func sock_initobj_impl(ts *ThreadState, self *PySocketSockObject, family, type_, proto int,
	fdobj Value) int {
	fd := INVALID_SOCKET
	state := find_module_state_by_def(ts, Py_TYPE(valueOf(self)))
	if state == nil {
		return -1
	}
	var atomic_flag_works *int32
	if HAVE_SOCK_CLOEXEC {
		atomic_flag_works = &sock_cloexec_works
	}

	{
		if PySys_Audit(ts, "socket.__new__",
			valueOf(self), family, type_, proto) < 0 {
			return -1
		}
	}

	if !fdobj.IsNULL() && !Is(fdobj, Py_None) {
		{
			fd = PyLong_AsSocket_t(ts, fdobj)
			if fd == -1 && PyErr_Occurred(ts) != nil {
				return -1
			}
			if fd < 0 {
				PyErr_SetString(ts, PyExc_ValueError, "negative file descriptor")
				return -1
			}
			if !sandboxFdKnown(ts, fd) {
				// orochi: a descriptor that is not the code's is, for it,
				// not open (sandbox_fds.go).
				sandboxSetBadFd(ts)
				set_error(ts)
				return -1
			}

			/* validate that passed file descriptor is valid and a socket. */
			var addrbuf sock_addr_t
			addrlen := socklen_t(unsafe.Sizeof(addrbuf))
			// memset(&addrbuf, 0, addrlen): addrbuf is zero.
			if libc_getsockname(ts, fd, &addrbuf, &addrlen) == 0 {
				if family == -1 {
					family = sockaddr_family(&addrbuf)
				}
				if ts.interp.sandbox != nil && (family != sockaddr_family(&addrbuf) || !sandbox_socket_family(family)) {
					// orochi: the families of a sandbox (sandbox_net.go).
					sandboxForbid(ts)
					return -1
				}
			} else if ts.interp.sandbox != nil {
				// orochi: a socket whose family the sandbox cannot see.
				sandboxForbid(ts)
				return -1
			} else {
				/* getsockname() is not supported for SOL_ALG on Linux. */
				if family == -1 || CHECK_ERRNO(ts, int(unix.EBADF)) || CHECK_ERRNO(ts, int(unix.ENOTSOCK)) {
					set_error(ts)
					return -1
				}
			}
			if ts.interp.sandbox != nil {
				// orochi: the types and protocols of a sandbox
				// (sandbox_socket.go): the socket's own, whatever the call
				// gives.
				if err := sandbox_socket_adopt(ts, fd, family); err != nil {
					sandboxRaise(ts, err, NULL)
					return -1
				}
			}
			if type_ == -1 {
				var tmp int32
				slen := socklen_t(unsafe.Sizeof(tmp))
				if libc_getsockopt(ts, fd, unix.SOL_SOCKET, unix.SO_TYPE,
					unsafe.Pointer(&tmp), &slen) == 0 {
					type_ = int(tmp)
				} else {
					set_error(ts)
					return -1
				}
			}
			if HAVE_SO_PROTOCOL {
				if proto == -1 {
					var tmp int32
					slen := socklen_t(unsafe.Sizeof(tmp))
					if libc_getsockopt(ts, fd, unix.SOL_SOCKET, SO_PROTOCOL,
						unsafe.Pointer(&tmp), &slen) == 0 {
						proto = int(tmp)
					} else {
						set_error(ts)
						return -1
					}
				}
			} else {
				proto = 0
			}
		}
	} else {
		/* No fd, default to AF_INET and SOCK_STREAM */
		if family == -1 {
			family = unix.AF_INET
		}
		if type_ == -1 {
			type_ = unix.SOCK_STREAM
		}
		if proto == -1 {
			proto = 0
		}
		if sb := ts.interp.sandbox; sb != nil {
			// orochi: the families, types and protocols of a sandbox
			// (sandbox_socket.go).
			if err := sandbox_socket_check(sb, family, type_, proto); err != nil {
				sandboxRaise(ts, err, NULL)
				return -1
			}
		}

		/* UNIX */
		collected := false
		opened := unownedFd{ts, INVALID_SOCKET}
		defer opened.close()
	again:
		_save := PyEval_SaveThread(ts)
		if HAVE_SOCK_CLOEXEC && atomic.LoadInt32(&sock_cloexec_works) != 0 {
			fd = libc_socket(ts, family, type_|SOCK_CLOEXEC, proto)
			if atomic.LoadInt32(&sock_cloexec_works) == -1 {
				if fd >= 0 {
					atomic.StoreInt32(&sock_cloexec_works, 1)
				} else if ts.errno == int(unix.EINVAL) {
					/* Linux older than 2.6.27 does not support SOCK_CLOEXEC */
					atomic.StoreInt32(&sock_cloexec_works, 0)
					fd = libc_socket(ts, family, type_, proto)
				}
			}
		} else {
			fd = libc_socket(ts, family, type_, proto)
		}
		restore_or_close(_save, fd)

		if fd == INVALID_SOCKET && !collected && collectDescriptors(ts) { // orochi: dropped_files.go
			collected = true
			goto again
		}
		if fd == INVALID_SOCKET {
			set_error(ts)
			return -1
		}
		opened.fd = fd
		// orochi: the code's, held until __init__ returns
		// (sandbox_fds.go).
		sandboxFdAddHeld(ts, fd)
		defer sandboxFdDone(ts, fd)

		if _Py_set_inheritable(ts, fd, 0, atomic_flag_works) < 0 {
			opened.taken()
			sandboxClose(ts, fd)
			return -1
		}
		opened.taken() // init_sockobject gives it to the socket first
	}
	if init_sockobject(ts, state, self, fd, family, type_, proto) == -1 {
		sandboxClose(ts, fd) // orochi: libc_close (sandbox_fds.go)
		return -1
	}

	return 0
}

/* Type object for socket objects. */

// sock_type is _socket.socket (CPython's sock_slots and sock_spec; see the
// header).
var sock_type TypeObject

//doc:sock_doc

/* Modules/clinic/socketmodule.c.h */

//doc:_socket_socket_close__doc__

func _socket_socket_close(ts *ThreadState, s Value) Value {
	return _socket_socket_close_impl(ts, _PySocketSockObject_CAST(s))
}

var sock_initobj_parser = _PyArg_Parser{
	keywords: []string{"family", "type", "proto", "fileno"},
	fname:    "socket",
}

func sock_initobj(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) int {
	return_value := -1
	var argsbuf [4]Value
	var fastargs []Value
	nargs := PyTuple_GET_SIZE(args)
	noptargs := nargs
	if kwargs != nil {
		noptargs += PyDict_GET_SIZE(kwargs)
	}
	family := -1
	type_ := -1
	proto := -1
	fdobj := NULL

	fastargs = _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &sock_initobj_parser,
		/*minpos*/ 0 /*maxpos*/, 4 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !fastargs[0].IsNULL() {
		family = PyLong_AsInt(ts, fastargs[0])
		if family == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		if noptargs--; noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !fastargs[1].IsNULL() {
		type_ = PyLong_AsInt(ts, fastargs[1])
		if type_ == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		if noptargs--; noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !fastargs[2].IsNULL() {
		proto = PyLong_AsInt(ts, fastargs[2])
		if proto == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		if noptargs--; noptargs == 0 {
			goto skip_optional_pos
		}
	}
	fdobj = fastargs[3]
skip_optional_pos:
	return_value = sock_initobj_impl(ts, _PySocketSockObject_CAST(self), family, type_, proto, fdobj)

exit:
	return return_value
}

func init() {
	sock_methods = []PyMethodDef{
		{MlName: "_accept", MlMeth: methNoargs(sock_accept), MlFlags: METH_NOARGS, MlDoc: accept_doc},
		{MlName: "bind", MlMeth: methO(sock_bind), MlFlags: METH_O, MlDoc: bind_doc},
		{MlName: "close", MlMeth: methNoargs(_socket_socket_close), MlFlags: METH_NOARGS, MlDoc: _socket_socket_close__doc__},
		{MlName: "connect", MlMeth: methO(sock_connect), MlFlags: METH_O, MlDoc: connect_doc},
		{MlName: "connect_ex", MlMeth: methO(sock_connect_ex), MlFlags: METH_O, MlDoc: connect_ex_doc},
		{MlName: "detach", MlMeth: methNoargs(sock_detach), MlFlags: METH_NOARGS, MlDoc: detach_doc},
		{MlName: "fileno", MlMeth: methNoargs(sock_fileno), MlFlags: METH_NOARGS, MlDoc: fileno_doc},
		{MlName: "getpeername", MlMeth: methNoargs(sock_getpeername), MlFlags: METH_NOARGS, MlDoc: getpeername_doc},
		{MlName: "getsockname", MlMeth: methNoargs(sock_getsockname), MlFlags: METH_NOARGS, MlDoc: getsockname_doc},
		{MlName: "getsockopt", MlMeth: methVarargs(sock_getsockopt), MlFlags: METH_VARARGS, MlDoc: getsockopt_doc},
		{MlName: "listen", MlMeth: methVarargs(sock_listen), MlFlags: METH_VARARGS, MlDoc: listen_doc},
		{MlName: "recv", MlMeth: methVarargs(sock_recv), MlFlags: METH_VARARGS, MlDoc: recv_doc},
		{
			MlName:  "recv_into",
			MlMeth:  methVarargsKw(sock_recv_into),
			MlFlags: METH_VARARGS | METH_KEYWORDS,
			MlDoc:   recv_into_doc,
		},
		{MlName: "recvfrom", MlMeth: methVarargs(sock_recvfrom), MlFlags: METH_VARARGS, MlDoc: recvfrom_doc},
		{
			MlName:  "recvfrom_into",
			MlMeth:  methVarargsKw(sock_recvfrom_into),
			MlFlags: METH_VARARGS | METH_KEYWORDS,
			MlDoc:   recvfrom_into_doc,
		},
		{MlName: "send", MlMeth: methFastcall(_socket_socket_send), MlFlags: METH_FASTCALL, MlDoc: socket_send_doc},
		{MlName: "sendall", MlMeth: methFastcall(_socket_socket_sendall), MlFlags: METH_FASTCALL, MlDoc: sendall_doc},
		{MlName: "sendto", MlMeth: methVarargs(sock_sendto), MlFlags: METH_VARARGS, MlDoc: sendto_doc},
		{MlName: "setblocking", MlMeth: methO(sock_setblocking), MlFlags: METH_O, MlDoc: setblocking_doc},
		{MlName: "getblocking", MlMeth: methNoargs(sock_getblocking), MlFlags: METH_NOARGS, MlDoc: getblocking_doc},
		{MlName: "settimeout", MlMeth: methO(sock_settimeout), MlFlags: METH_O, MlDoc: settimeout_doc},
		{
			MlName: "gettimeout", MlMeth: methNoargs(sock_gettimeout_method), MlFlags: METH_NOARGS,
			MlDoc: gettimeout_doc,
		},
		{MlName: "setsockopt", MlMeth: methVarargs(sock_setsockopt), MlFlags: METH_VARARGS, MlDoc: setsockopt_doc},
		{MlName: "shutdown", MlMeth: methO(sock_shutdown), MlFlags: METH_O, MlDoc: socket_shutdown_doc},
		{MlName: "recvmsg", MlMeth: methVarargs(sock_recvmsg), MlFlags: METH_VARARGS, MlDoc: recvmsg_doc},
		{MlName: "recvmsg_into", MlMeth: methVarargs(sock_recvmsg_into), MlFlags: METH_VARARGS, MlDoc: recvmsg_into_doc},
		{MlName: "sendmsg", MlMeth: methFastcall(_socket_socket_sendmsg), MlFlags: METH_FASTCALL, MlDoc: sendmsg_doc},
	}
	sock_methods = append(sock_methods, sock_methods_platform...)

	// sock_slots and sock_spec.
	sock_type = TypeObject{
		TpName:      "_socket.socket",
		specSlots:   true,
		TpBasicsize: socket_sizeof_PySocketSockObject,
		// Py_tp_dealloc and Py_tp_traverse: see the header.
		TpRepr:     sock_repr,
		TpDoc:      sock_doc,
		TpMethods:  sock_methods,
		TpMembers:  sock_memberlist,
		TpGetset:   sock_getsetlist,
		TpInit:     sock_initobj,
		TpNew:      sock_new,
		TpFinalize: sock_finalize,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_IMMUTABLETYPE,
		layout: layoutOf[PySocketSockObject](0),
	}
	registerStaticType(&sock_type)
	// orochi: a socket that is freed while open warns and is closed, and
	// one that is open at the interpreter's exit is too (finalize.go).
	registerFinalizerKind(sock_finalize, finOther)
	registerFinalizerIdle(sock_finalize, idleSocket)
}

// binaryNativeUint32 reads the C unsigned int at the start of b.
func binaryNativeUint32(b []byte) uint32 {
	return *(*uint32)(unsafe.Pointer(&b[0]))
}
