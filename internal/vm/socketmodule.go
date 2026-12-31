//go:build darwin || linux

// Translates Modules/socketmodule.c and Modules/socketmodule.h of CPython
// 3.15.3 with Modules/clinic/socketmodule.c.h: the built-in module
// _socket, which the socket module wraps: the socket type, socket
// addresses, the timeouts (sock_call_ex), the module functions (name
// resolution, conversions of addresses and byte orders, interface names,
// the default timeout) and the constants. socketmodule_methods.go holds
// the methods of the socket type, socketmodule_funcs.go the module
// functions and socket_exec.
//
// orochi: how this differs from CPython:
//   - Only darwin and linux, whose C code unifdef leaves when it removes
//     the branches of Windows, the BSDs, Solaris, AIX, Cygwin, Android,
//     Bluetooth (HAVE_BLUETOOTH_H, which needs a library that linux does
//     not have by default) and Hyper-V; the platform files hold what
//     pyconfig.h and the headers of the platform say:
//     socketmodule_darwin.go (with the trampolines of
//     socketmodule_darwin.s), socketmodule_linux.go. On other systems,
//     Windows included, there is no _socket module yet.
//   - The C library functions that the module calls (socket calls, name
//     resolution, inet_pton...) are libc_X functions of the platform files
//     with C's arguments in Go's terms: they return what C's do, set
//     ts.errno where C's set errno, and take Go memory (a sock_addr_t and
//     its length for a struct sockaddr *, a []byte for a buffer). Where
//     golang.org/x/sys/unix has the function with C's behavior the
//     platform files call it; otherwise darwin calls libSystem through
//     trampolines and linux makes the system call. Name resolution is the
//     C library's in CPython: darwin calls libSystem's functions (see
//     socketmodule_darwin.go); linux, whose static Go programs cannot call
//     the C library, resolves names as glibc does, with the name service
//     switch over /etc/hosts and Go's DNS client (see
//     socketmodule_linux_nss.go and socketmodule_linux_gai.go).
//   - The C structures that the C library returns (struct addrinfo lists,
//     struct hostent, struct servent, struct protoent, struct
//     if_nameindex arrays) come back as Go copies (addrinfo, hostent...),
//     which the platform files make before they free C's (freeaddrinfo,
//     if_freenameindex): the module frees nothing.
//   - A pointer into a buffer is an int offset into the Go slice of the
//     buffer, -1 for NULL (struct cmsghdr pointers into msg_control).
//   - The families that the platform has besides AF_INET, AF_INET6 and
//     AF_UNIX (linux: AF_NETLINK, AF_QIPCRTR, AF_VSOCK, AF_RDS, AF_PACKET,
//     AF_TIPC, AF_CAN, AF_ALG; darwin: PF_SYSTEM) are in the platform
//     files: the switches of makesockaddr, getsockaddrarg and
//     getsockaddrlen hand them over in their default branches
//     (makesockaddr_platform, getsockaddrarg_platform,
//     getsockaddrlen_platform), which end with C's default branch. The
//     AF_INET branch of getsockaddrarg is getsockaddrarg_inet, which
//     linux's AF_RDS calls (C falls through).
//   - The socket type is a static type, shared by all interpreters
//     (registerStaticType), with CPython's name, slots, flags, size and
//     docstring, as for the types of _struct (see structmodule.go). The
//     module state (the type, herror, gaierror and the default timeout) is
//     one per interpreter, made when it is first needed (socket_get_state): a
//     socket object's methods, whose static type cannot lead to its module
//     (find_module_state_by_def), find the state of its interpreter. So a
//     second _socket module object of an interpreter has the same exceptions
//     and the same default timeout, where CPython makes new ones.
//   - Py_BEGIN_ALLOW_THREADS and Py_END_ALLOW_THREADS are PyEval_SaveThread
//     and PyEval_RestoreThread. The thread state is the goroutine's, so the
//     C library wrappers set ts.errno with the GIL released.
//   - The C API capsule (CAPI, PySocketModule_APIObject), which _ssl
//     imports, holds a Go struct.
//   - sock_finalize, the type's tp_finalize, is called by finalize.go when
//     Go finds a socket unreachable and when the interpreter exits (not
//     when the last reference goes), so a dropped socket is closed and
//     reported with a ResourceWarning at the next collection.

package vm

import (
	"encoding/binary"
	"sync"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/unix"
)

/* Socket module header file */

/* Python module and C API name */
const (
	PySocket_MODULE_NAME  = "_socket"
	PySocket_CAPI_NAME    = "CAPI"
	PySocket_CAPSULE_NAME = PySocket_MODULE_NAME + "." + PySocket_CAPI_NAME
)

/* Abstract the socket file descriptor type */

// socket_sizeof_PySocketSockObject is sizeof(PySocketSockObject) on the
// 64-bit platforms: PyObject_HEAD, four ints, the errorhandler pointer,
// the PyTime_t timeout and the state pointer.
const socket_sizeof_PySocketSockObject = 56

// SOCKET_T is the type of a socket file descriptor: C's int.
type SOCKET_T = int

// socklen_t is <sys/socket.h>'s socklen_t.
type socklen_t = uint32

// PyLong_FromSocket_t returns the int of the file descriptor fd.
func PyLong_FromSocket_t(fd SOCKET_T) Value { return PyLong_FromLong(int64(fd)) }

// PyLong_AsSocket_t returns the file descriptor of the int fd: C's
// (SOCKET_T)PyLong_AsLong(fd), which truncates a long to an int.
func PyLong_AsSocket_t(ts *ThreadState, fd Value) SOCKET_T {
	return SOCKET_T(int32(PyLong_AsLong(ts, fd)))
}

/* Socket address */

// sock_addr_t is the socket address union: big enough and aligned for
// every struct sockaddr_* of the platform. Its size is that of its
// struct sockaddr_storage member, the largest on darwin and linux (128
// bytes); its members are the views below.
type sock_addr_t struct {
	storage [128 / 8]uint64
}

// sa is the struct sockaddr member.
func (a *sock_addr_t) sa() *unix.RawSockaddr { return (*unix.RawSockaddr)(unsafe.Pointer(a)) }

// in is the struct sockaddr_in member.
func (a *sock_addr_t) in() *unix.RawSockaddrInet4 {
	return (*unix.RawSockaddrInet4)(unsafe.Pointer(a))
}

// in6 is the struct sockaddr_in6 member.
func (a *sock_addr_t) in6() *unix.RawSockaddrInet6 {
	return (*unix.RawSockaddrInet6)(unsafe.Pointer(a))
}

// un is the struct sockaddr_un member.
func (a *sock_addr_t) un() *unix.RawSockaddrUnix {
	return (*unix.RawSockaddrUnix)(unsafe.Pointer(a))
}

// bytes returns the memory of the union.
func (a *sock_addr_t) bytes() []byte {
	return unsafe.Slice((*byte)(unsafe.Pointer(a)), unsafe.Sizeof(*a))
}

// sockaddr_family returns the sa_family of the address addr.
func sockaddr_family(addr *sock_addr_t) int { return int(addr.sa().Family) }

// The object holding a socket.  It holds some extra information,
// like the address family, which is used to decode socket address
// arguments properly.
type PySocketSockObject struct {
	Object
	sock_fd      atomic.Int32                /* Socket file descriptor */
	sock_family  int                         /* Address family, e.g., AF_INET */
	sock_type    int                         /* Socket type, e.g., SOCK_STREAM */
	sock_proto   int                         /* Protocol type, usually 0 */
	errorhandler func(ts *ThreadState) Value /* Error handler; checks
	   errno, returns NULL and
	   sets a Python exception */
	sock_timeout PyTime_t /* Operation timeout in seconds;
	   0.0 means non-blocking */
	state *socket_state
	// orochi: sndlowat is the SO_SNDLOWAT of the socket as a blocking send
	// in chunks read it (darwin: sock_send_lowat), 0 until then and after
	// setsockopt sets SO_SNDLOWAT or SO_SNDBUF, which bounds it.
	sndlowat atomic.Int32
	// orochi: recvFull is whether the last recv got all of the many bytes
	// that it asked for, so that the next one is likely to get as many
	// (sock_recv_scratch).
	recvFull bool
}

/* --- C API ----------------------------------------------------*/

/* C API for usage by other Python modules.
 * Always add new things to the end for binary compatibility. */
type PySocketModule_APIObject struct {
	Sock_Type     *TypeObject
	error         Value
	timeout_error Value
}

/* Lock to allow python interpreter to continue, but only allow one
   thread to be in gethostbyname or getaddrinfo */

/* Convert "sock_addr_t *" to "struct sockaddr *". */

/*
 * Constants for getnameinfo()
 */
const (
	NI_MAXHOST = 1025
	NI_MAXSERV = 32
)

const INVALID_SOCKET = -1

// INADDR_NONE is <netinet/in.h>'s INADDR_NONE, 0xffffffff.
const INADDR_NONE = 0xffffffff

// socket_state is the state of the _socket module (orochi: one per
// interpreter, see the header).
type socket_state struct {
	/* The sock_type variable contains pointers to various functions,
	   some of which call new_sockobject(), which uses sock_type, so
	   there has to be a circular reference. */
	sock_type *TypeObject

	/* Global variable holding the exception type for errors detected
	   by this module (but not argument type or memory errors, etc.). */
	socket_herror   Value
	socket_gaierror Value

	/* Default timeout for new sockets */
	defaulttimeout atomic.Int64
}

/* accept4() is available on Linux 2.6.28+ and glibc 2.10 */
var accept4_works int32 = -1

/* socket() and socketpair() fail with EINVAL on Linux kernel older
 * than 2.6.27 if SOCK_CLOEXEC flag is set in the socket type. */
var sock_cloexec_works int32 = -1

// set_sock_fd sets the file descriptor of s.
func set_sock_fd(s *PySocketSockObject, fd SOCKET_T) {
	s.sock_fd.Store(int32(fd))
}

// get_sock_fd returns the file descriptor of s.
func get_sock_fd(s *PySocketSockObject) SOCKET_T {
	return SOCKET_T(s.sock_fd.Load())
}

// _PySocketSockObject_CAST returns the socket object op.
func _PySocketSockObject_CAST(op Value) *PySocketSockObject {
	return cast[PySocketSockObject](op.O)
}

// get_module_state returns the state of the module object mod.
func get_module_state(mod Value) *socket_state {
	return asModule(mod).mdState.(*socket_state)
}

// socketStates holds the state of each interpreter's _socket module
// (orochi: see the header).
var socketStates = NewInterpSlot[socket_state]()

// socket_get_state returns the state of the _socket module of the
// interpreter of ts, making it the first time with the type and the
// exceptions, which socket_exec makes in C. orochi: see the header.
func socket_get_state(ts *ThreadState) *socket_state {
	if state := socketStates.Get(ts); state != nil {
		return state
	}
	state := &socket_state{sock_type: &sock_type}
	state.defaulttimeout.Store(_PYTIME_FROMSECONDS(-1))

	state.socket_herror = PyErr_NewException(ts, "socket.herror", typeValue(PyExc_OSError), nil)
	if !state.socket_herror.IsNULL() {
		state.socket_gaierror = PyErr_NewException(ts, "socket.gaierror", typeValue(PyExc_OSError), nil)
	}
	if state.socket_herror.IsNULL() || state.socket_gaierror.IsNULL() {
		// orochi: C makes the state when the module is imported; here a method
		// of a static type can be the first to need it. The caller fails with
		// the exception that making the class raised, and the next one tries
		// again.
		return nil
	}

	if prev := socketStates.Get(ts); prev != nil {
		// Another thread made the state first.
		return prev
	}
	socketStates.Set(ts, state)
	return state
}

// find_module_state_by_def returns the state of the module of the type
// type_. orochi: C finds the module with PyType_GetModuleByDef; the type
// is static, so this is the state of the interpreter's module (see the
// header).
func find_module_state_by_def(ts *ThreadState, type_ *TypeObject) *socket_state {
	return socket_get_state(ts)
}

// _PyLong_UInt16_Converter and _PyLong_UInt32_Converter are longobject.go's.

// NET_IFINDEX is an interface index: unsigned int (HAVE_IF_NAMEINDEX).
type NET_IFINDEX = uint32

// _PyLong_NetIfindex_Converter is _PyLong_UnsignedInt_Converter.
func _PyLong_NetIfindex_Converter(ts *ThreadState, obj Value, ptr *NET_IFINDEX) int {
	return _PyLong_UnsignedInt_Converter(ts, obj, ptr)
}

/* XXX There's a problem here: *static* functions are not supposed to have
   a Py prefix (or use CapitalizedWords).  Later... */

/*
Largest value to try to store in a socklen_t (used when handling

	ancillary data).  POSIX requires socklen_t to hold at least
	(2**31)-1 and recommends against storing larger values, but
	socklen_t was originally int in the BSD interface, so to be on the
	safe side we use the smaller of (2**31)-1 and INT_MAX.
*/
const SOCKLEN_T_LIMIT = 0x7fffffff

/* Instead of select(), we'll use poll() since poll() works on any fd. */
func IS_SELECTABLE(s *PySocketSockObject) bool { return true }

/* Can we call select() with this socket without a buffer overrun? */

// select_error raises the error of a socket that select() cannot watch.
func select_error(ts *ThreadState) Value {
	PyErr_SetString(ts, PyExc_OSError, "unable to select on socket")
	return NULL
}

// CHECK_ERRNO reports whether errno is expected.
func CHECK_ERRNO(ts *ThreadState, expected int) bool { return ts.errno == expected }

// GET_SOCK_ERROR returns errno.
func GET_SOCK_ERROR(ts *ThreadState) int { return ts.errno }

// SET_SOCK_ERROR sets errno.
func SET_SOCK_ERROR(ts *ThreadState, err int) { ts.errno = err }

const (
	SOCK_TIMEOUT_ERR    = EWOULDBLOCK
	SOCK_INPROGRESS_ERR = EINPROGRESS
)

/* Convenience function to raise an error according to errno
   and return a NULL pointer from a function. */

func set_error(ts *ThreadState) Value {
	return PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
}

// set_herror raises socket.herror for the h_errno h_error.
func set_herror(ts *ThreadState, state *socket_state, h_error int) Value {
	v := PyTuple_Pack(PyLong_FromLong(int64(h_error)), PyUnicode_DecodeLocale(ts, hstrerror(h_error), cstr("surrogateescape")))
	if !v.IsNULL() {
		PyErr_SetObject(ts, asType(state.socket_herror), v)
	}
	return NULL
}

// set_gaierror raises socket.gaierror for the getaddrinfo error error.
func set_gaierror(ts *ThreadState, state *socket_state, error int) Value {
	/* EAI_SYSTEM is not available on Windows XP. */
	if error == EAI_SYSTEM {
		return set_error(ts)
	}

	v := PyTuple_Pack(PyLong_FromLong(int64(error)), PyUnicode_DecodeLocale(ts, gai_strerror(error), cstr("surrogateescape")))
	if !v.IsNULL() {
		PyErr_SetObject(ts, asType(state.socket_gaierror), v)
	}
	return NULL
}

/*
Function to perform the setting of socket blocking mode

	internally. block = (1 | 0).
*/
func internal_setblocking(ts *ThreadState, s *PySocketSockObject, block int) int {
	result := -1

	_save := PyEval_SaveThread(ts)
	block = boolToInt(block == 0)
	if libc_ioctl_FIONBIO(ts, get_sock_fd(s), int32(block)) == -1 {
		goto done
	}
	result = 0

done:
	PyEval_RestoreThread(_save)

	if result != 0 {
		PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
	}

	return result
}

// boolToInt is marshal_code.go's (orochi: one Go function for all of
// the package).

// internal_select waits until s is writable (writing) or readable, at
// most interval: it returns 1 on timeout, -1 on error (errno set) and 0
// when the socket is ready.
func internal_select(ts *ThreadState, s *PySocketSockObject, writing int, interval PyTime_t,
	connect int) int {
	var n int
	var pollfd [1]unix.PollFd
	var ms PyTime_t

	/* must be called with a thread state */

	/* Error condition is for output only */

	/* Guard against closed socket */
	if get_sock_fd(s) == INVALID_SOCKET {
		return 0
	}
	// orochi: a descriptor of the code, held during the wait, so that a
	// close by another thread does not let the number go to the host
	// while it is polled (sandbox_fds.go).
	if !sandboxFdHold(ts, get_sock_fd(s)) {
		return -1
	}
	defer sandboxFdDone(ts, get_sock_fd(s))

	/* Prefer poll, if available, since you can poll() any fd
	 * which can't be done with select(). */
	pollfd[0].Fd = int32(get_sock_fd(s))
	if writing != 0 {
		pollfd[0].Events = unix.POLLOUT
	} else {
		pollfd[0].Events = unix.POLLIN
	}
	if connect != 0 {
		/* On Windows, the socket becomes writable on connection success,
		   but a connection failure is notified as an error. On POSIX, the
		   socket becomes writable on connection success or on connection
		   failure. */
		pollfd[0].Events |= unix.POLLERR
	}

	/* s->sock_timeout is in seconds, timeout in ms */
	ms = _PyTime_AsMilliseconds(interval, _PyTime_ROUND_CEILING)
	if ms > INT_MAX {
		ms = INT_MAX
	}

	/* On some OSes, typically BSD-based ones, the timeout parameter of the
	   poll() syscall, when negative, must be exactly INFTIM, where defined,
	   or -1. See issue 37811. */
	if ms < 0 {
		ms = socket_INFTIM
	}

	// orochi: a signal interrupts the wait of the thread that handles
	// signals as EINTR interrupts poll in C, which never restarts it, so
	// every signal does (signalmodule_eintr.go).
	e := eintr_start(ts)
	_save := PyEval_SaveThreadToWait(ts)
	n = poll_intr(ts, e, pollfd[:], int(ms))
	PyEval_RestoreThread(_save)

	if n < 0 {
		return -1
	}
	if n == 0 {
		return 1
	}
	return 0
}

/*
Call a socket function.

	On error, raise an exception and return -1 if err is set, or fill err and
	return -1 otherwise. If a signal was received and the signal handler raised
	an exception, return -1, and set err to -1 if err is set.

	On success, return 0, and set err to 0 if err is set.

	If the socket has a timeout, wait until the socket is ready before calling
	the function: wait until the socket is writable if writing is nonzero, wait
	until the socket received data otherwise.

	If the socket function is interrupted by a signal (failed with EINTR): retry
	the function, except if the signal handler raised an exception (PEP 475).

	When the function is retried, recompute the timeout using a monotonic clock.

	sock_call_ex() must be called with the GIL held. The socket function is
	called with the GIL released.
*/
func sock_call_ex(ts *ThreadState, s *PySocketSockObject,
	writing int,
	sock_func func(ts *ThreadState, s *PySocketSockObject, data any) int,
	data any,
	connect int,
	err *int,
	timeout PyTime_t) int {
	has_timeout := timeout > 0
	var deadline PyTime_t
	deadline_initialized := false
	var res int

	/* sock_call() must be called with a thread state. */

	/* outer loop to retry select() when select() is interrupted by a signal
	   or to retry select()+sock_func() on false positive (see above) */
	for {
		/* For connect(), poll even for blocking socket. The connection
		   runs asynchronously. */
		if has_timeout || connect != 0 {
			if has_timeout {
				var interval PyTime_t

				if deadline_initialized {
					/* recompute the timeout */
					interval = _PyDeadline_Get(deadline)
				} else {
					deadline_initialized = true
					deadline = _PyDeadline_Init(timeout)
					interval = timeout
				}

				if interval >= 0 {
					res = internal_select(ts, s, writing, interval, connect)
				} else {
					res = 1
				}
			} else {
				res = internal_select(ts, s, writing, timeout, connect)
			}

			if res == -1 {
				if err != nil {
					*err = GET_SOCK_ERROR(ts)
				}

				if CHECK_ERRNO(ts, EINTR) {
					/* select() was interrupted by a signal */
					if PyErr_CheckSignals(ts) != 0 {
						if err != nil {
							*err = -1
						}
						return -1
					}

					/* retry select() */
					continue
				}

				/* select() failed */
				s.errorhandler(ts)
				return -1
			}

			if res == 1 {
				if err != nil {
					*err = SOCK_TIMEOUT_ERR
				} else {
					PyErr_SetString(ts, PyExc_TimeoutError, "timed out")
				}
				return -1
			}

			/* the socket is ready */
		}

		/* inner loop to retry sock_func() when sock_func() is interrupted
		   by a signal */
		for {
			// orochi: the call of a blocking socket of the thread that
			// handles signals waits so that a signal whose action has no
			// SA_RESTART interrupts it, as EINTR interrupts it in C
			// (socketmodule_eintr.go).
			// orochi: it holds the descriptor meanwhile (sandbox_fds.go); one
			// that the code may not use has no wait, and the call fails.
			fd := get_sock_fd(s)
			held := sandboxFdHold(ts, fd)
			if c, ok := data.(sock_eintr_setter); ok {
				var e eintr
				if !held {
				} else if !has_timeout && connect == 0 && s.sock_timeout < 0 {
					e = eintr_start_restartable(ts)
				} else if sock_made_blocking(ts, s) {
					e.cancel, e.stage, e.pre = cancel_wait(ts)
				}
				c.set_eintr(e)
			}
			save := PyEval_SaveThread
			if writing == 0 && timeout < 0 {
				save = PyEval_SaveThreadToWait
			}
			_save := save(ts)
			res = sock_func(ts, s, data)
			if held {
				// Before the GIL, at which the thread can end.
				sandboxFdDone(ts, fd)
			}
			PyEval_RestoreThread(_save)

			if res != 0 {
				/* sock_func() succeeded */
				if err != nil {
					*err = 0
				}
				return 0
			}

			if err != nil {
				*err = GET_SOCK_ERROR(ts)
			}

			if !CHECK_ERRNO(ts, EINTR) {
				break
			}

			/* sock_func() was interrupted by a signal */
			if PyErr_CheckSignals(ts) != 0 {
				if err != nil {
					*err = -1
				}
				return -1
			}

			/* retry sock_func() */
		}

		if s.sock_timeout > 0 &&
			(CHECK_ERRNO(ts, EWOULDBLOCK) || CHECK_ERRNO(ts, EAGAIN)) {
			/* False positive: sock_func() failed with EWOULDBLOCK or EAGAIN.

			   For example, select() could indicate a socket is ready for
			   reading, but the data then discarded by the OS because of a
			   wrong checksum.

			   Loop on select() to recheck for socket readiness. */
			continue
		}

		/* sock_func() failed */
		if err == nil {
			s.errorhandler(ts)
		}
		/* else: err was already set before */
		return -1
	}
}

func sock_call(ts *ThreadState, s *PySocketSockObject,
	writing int,
	func_ func(ts *ThreadState, s *PySocketSockObject, data any) int,
	data any) int {
	return sock_call_ex(ts, s, writing, func_, data, 0, nil, s.sock_timeout)
}

/* Initialize a new socket object. */

func init_sockobject(ts *ThreadState, state *socket_state, s *PySocketSockObject,
	fd SOCKET_T, family, type_, proto int) int {
	// orochi: C sets it last, and crashes when another thread uses a socket
	// that internal_setblocking below, which lets it run, is still making.
	s.state = state
	set_sock_fd(s, fd)
	s.errorhandler = set_error // orochi: set with the descriptor (sock_has_fd)
	s.sock_family = family

	s.sock_type = type_

	/* It's possible to pass SOCK_NONBLOCK and SOCK_CLOEXEC bit flags
	   on some OSes as part of socket.type.  We want to reset them here,
	   to make socket.type be set to the same value on all platforms.
	   Otherwise, simple code like 'if sock.type == SOCK_STREAM' is
	   not portable.
	*/
	if HAVE_SOCK_NONBLOCK {
		s.sock_type = s.sock_type &^ SOCK_NONBLOCK
	}
	if HAVE_SOCK_CLOEXEC {
		s.sock_type = s.sock_type &^ SOCK_CLOEXEC
	}

	s.sock_proto = proto

	if HAVE_SOCK_NONBLOCK && type_&SOCK_NONBLOCK != 0 {
		s.sock_timeout = 0
	} else {
		s.sock_timeout = state.defaulttimeout.Load()
		if s.sock_timeout >= 0 {
			if internal_setblocking(ts, s, 0) == -1 {
				return -1
			}
		}
	}
	ts.interp.fin.noteSocket(ts, &s.Object) // orochi: dropped.go
	return 0
}

/* Create a new socket object.
   This just creates the object and initializes it.
   If the creation fails, return NULL and set an exception (implicit
   in NEWOBJ()). */

// orochi: opened has fd until the socket has it.
func new_sockobject(ts *ThreadState, state *socket_state, fd SOCKET_T, family, type_,
	proto int, opened *unownedFd) *PySocketSockObject {
	tp := state.sock_type
	obj := PyType_GenericAlloc(ts, tp, 0)
	if obj.IsNULL() {
		return nil
	}
	s := _PySocketSockObject_CAST(obj)
	opened.taken()
	if init_sockobject(ts, state, s, fd, family, type_, proto) == -1 {
		return nil
	}
	return s
}

/*
Lock to allow python interpreter to continue, but only allow one

	thread to be in gethostbyname or getaddrinfo
*/
var netdb_lock sync.Mutex

// sock_made_blocking reports whether the calls of s, a socket with a timeout
// or in non-blocking mode, wait in the kernel all the same on the thread of
// a Run that can be cancelled: another object of the same socket can put the
// open file in blocking mode.
func sock_made_blocking(ts *ThreadState, s *PySocketSockObject) bool {
	return ts.cancel != nil && s.sock_timeout >= 0 && fd_blocks(get_sock_fd(s))
}

// sock_lookup makes call, a lookup of a name, which waits until the
// resolver answers or gives up, with the GIL released. orochi: the
// cancellation of the Run of ts interrupts it, while the lookup goes on by
// itself (cancel_call); then it returns false with the exception set. call
// takes the thread state to use: one with the interpreter of ts and an errno
// of its own when the lookup can outlive this call. A lookup that must have
// mu, which others hold for as long as theirs last, waits for it first.
func sock_lookup[T any](ts *ThreadState, mu *sync.Mutex, call func(ts *ThreadState) T) (T, bool) {
	var e eintr
	e.cancel, e.stage, e.pre = cancel_wait(ts)
	own := ts
	if e.cancel != nil {
		own = &ThreadState{interp: ts.interp}
	}
	var r T
	end := cancelCallNotMade
	_save := PyEval_SaveThreadToWait(ts)
	if mu == nil {
		r, end = cancel_call(ts, e, func() T { return call(own) })
	} else if cancel_lock(ts, e, mu) {
		r, end = cancel_call(ts, e, func() T {
			defer mu.Unlock()
			return call(own)
		})
		if end == cancelCallNotMade {
			mu.Unlock()
		}
	}
	PyEval_RestoreThread(_save)
	if end != cancelCallMade {
		PyErr_CheckSignals(ts)
		return r, false
	}
	ts.errno = own.errno
	return r, true
}

// sock_getaddrinfo is libc_getaddrinfo as a sock_lookup.
func sock_getaddrinfo(ts *ThreadState, node, service cstring, hints addrinfo) ([]addrinfo, int, bool) {
	type result struct {
		res   []addrinfo
		error int
	}
	r, ok := sock_lookup(ts, nil, func(ts *ThreadState) result {
		res, error := libc_getaddrinfo(ts, node, service, &hints)
		return result{res, error}
	})
	return r.res, r.error, ok
}

// sock_gethost makes call, a lookup of the netdb library, as a sock_lookup:
// one at a time (netdb_lock) where the library has no reentrant functions.
func sock_gethost(ts *ThreadState, call func(ts *ThreadState) (hostent, int)) (hostent, int, bool) {
	type result struct {
		h     hostent
		error int
	}
	var mu *sync.Mutex
	if USE_GETHOSTBYNAME_LOCK {
		mu = &netdb_lock
	}
	r, ok := sock_lookup(ts, mu, func(ts *ThreadState) result {
		h, error := call(ts)
		return result{h, error}
	})
	return r.h, r.error, ok
}

/* Convert a string specifying a host name or one of a few symbolic
   names to a numeric IP address.  This usually calls gethostbyname()
   to do the work; the names "" and "<broadcast>" are special.
   Return the length (IPv4 should be 4 bytes), or negative if
   an error occurred; then an exception is raised. */

func setipaddr(ts *ThreadState, state *socket_state, name string, addr_ret *sock_addr_t,
	addr_ret_size int, af int) int {
	var hints addrinfo
	var res []addrinfo
	var error int

	// memset((void *) addr_ret, '\0', sizeof(*addr_ret)): addr_ret is a
	// struct sockaddr *.
	clear(addr_ret.bytes()[:unsafe.Sizeof(unix.RawSockaddr{})])
	if name == "" {
		var siz int
		hints = addrinfo{}
		hints.ai_family = af
		hints.ai_socktype = unix.SOCK_DGRAM /*dummy*/
		hints.ai_flags = AI_PASSIVE
		var ok bool
		if res, error, ok = sock_getaddrinfo(ts, cstring{}, cstr("0"), hints); !ok {
			return -1
		}
		/* We assume that those thread-unsafe getaddrinfo() versions
		   *are* safe regarding their return value, ie. that a
		   subsequent call to getaddrinfo() does not destroy the
		   outcome of the first call. */
		if error != 0 {
			res = nil // no-op, remind us that it is invalid; gh-100795
			set_gaierror(ts, state, error)
			return -1
		}
		switch res[0].ai_family {
		case unix.AF_INET:
			siz = 4
		case unix.AF_INET6:
			siz = 16
		default:
			PyErr_SetString(ts, PyExc_OSError,
				"unsupported address family")
			return -1
		}
		if len(res) > 1 {
			PyErr_SetString(ts, PyExc_OSError,
				"wildcard resolved to multiple address")
			return -1
		}
		if int(res[0].ai_addrlen) < addr_ret_size {
			addr_ret_size = int(res[0].ai_addrlen)
		}
		copy(addr_ret.bytes()[:addr_ret_size], res[0].ai_addr.bytes())
		return siz
	}
	/* special-case broadcast - inet_addr() below can return INADDR_NONE for
	 * this */
	if name == "255.255.255.255" ||
		name == "<broadcast>" {
		if af != unix.AF_INET && af != unix.AF_UNSPEC {
			PyErr_SetString(ts, PyExc_OSError,
				"address family mismatched")
			return -1
		}
		sin := addr_ret.in()
		*sin = unix.RawSockaddrInet4{}
		sin.Family = unix.AF_INET
		sockaddr_in_set_len(sin)
		sin.Addr = [4]byte{0xff, 0xff, 0xff, 0xff} // INADDR_BROADCAST
		return 4                                   // sizeof(sin->sin_addr)
	}

	/* avoid a name resolution in case of numeric address */
	/* check for an IPv4 address */
	if af == unix.AF_UNSPEC || af == unix.AF_INET {
		sin := addr_ret.in()
		*sin = unix.RawSockaddrInet4{}
		if libc_inet_pton(ts, unix.AF_INET, name, sin.Addr[:]) > 0 {
			sin.Family = unix.AF_INET
			sockaddr_in_set_len(sin)
			return 4
		}
	}
	/* check for an IPv6 address - if the address contains a scope ID, we
	 * fallback to getaddrinfo(), which can handle translation from interface
	 * name to interface index */
	if (af == unix.AF_UNSPEC || af == unix.AF_INET6) && !socket_containsByte(name, '%') {
		sin := addr_ret.in6()
		*sin = unix.RawSockaddrInet6{}
		if libc_inet_pton(ts, unix.AF_INET6, name, sin.Addr[:]) > 0 {
			sin.Family = unix.AF_INET6
			sockaddr_in6_set_len(sin)
			return 16
		}
	}

	/* perform a name resolution */
	sb := ts.interp.sandbox
	if sb != nil && !sb.AllowsName(name) {
		// orochi: the resolution reaches the network (sandbox_net.go).
		sb.note(SandboxRefusedNet, name)
		sandboxRaise(ts, errSandboxDenied, PyUnicode_FromString(name))
		return -1
	}
	hints = addrinfo{}
	hints.ai_family = af
	var ok bool
	if res, error, ok = sock_getaddrinfo(ts, cstr(name), cstring{}, hints); !ok {
		return -1
	}
	if error != 0 {
		res = nil // no-op, remind us that it is invalid; gh-100795
		set_gaierror(ts, state, error)
		return -1
	}
	if sb != nil {
		sb.Learn(name, sandbox_addrinfo_addrs(res[:1]))
	}
	if int(res[0].ai_addrlen) < addr_ret_size {
		addr_ret_size = int(res[0].ai_addrlen)
	}
	copy(addr_ret.bytes()[:addr_ret_size], res[0].ai_addr.bytes())
	switch sockaddr_family(addr_ret) {
	case unix.AF_INET:
		return 4
	case unix.AF_INET6:
		return 16
	default:
		PyErr_SetString(ts, PyExc_OSError, "unknown address family")
		return -1
	}
}

// socket_containsByte is C's strchr(s, c) != NULL for a byte that is not NUL.
func socket_containsByte(s string, c byte) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == 0 {
			return false
		}
		if s[i] == c {
			return true
		}
	}
	return false
}

// htons, ntohs, htonl and ntohl convert between the byte orders of the
// host and of the network (<arpa/inet.h>'s).
func htons(x uint16) uint16 {
	var b [2]byte
	binary.BigEndian.PutUint16(b[:], x)
	return binary.NativeEndian.Uint16(b[:])
}

func ntohs(x uint16) uint16 { return htons(x) }

func htonl(x uint32) uint32 {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], x)
	return binary.NativeEndian.Uint32(b[:])
}

func ntohl(x uint32) uint32 { return htonl(x) }

/* Convert IPv4 sockaddr to a Python str. */

func make_ipv4_addr(ts *ThreadState, addr *unix.RawSockaddrInet4) Value {
	buf, ok := libc_inet_ntop(ts, unix.AF_INET, addr.Addr[:], INET_ADDRSTRLEN)
	if !ok {
		PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
		return NULL
	}
	return PyUnicode_FromString(buf)
}

/* Convert IPv6 sockaddr to a Python str. */

func make_ipv6_addr(ts *ThreadState, addr *unix.RawSockaddrInet6) Value {
	buf, ok := libc_inet_ntop(ts, unix.AF_INET6, addr.Addr[:], INET6_ADDRSTRLEN)
	if !ok {
		PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
		return NULL
	}
	return PyUnicode_FromString(buf)
}

// INET_ADDRSTRLEN and INET6_ADDRSTRLEN are <netinet/in.h>'s sizes of the
// buffers of inet_ntop (with the NUL).
const (
	INET_ADDRSTRLEN  = 16
	INET6_ADDRSTRLEN = 46
)

func unicode_fsdecode(ts *ThreadState, arg string) Value {
	return PyUnicode_DecodeFSDefault(ts, arg)
}

// cstringAt returns the NUL-terminated string at the start of b (all of b
// when it has no NUL).
func cstringAt(b []byte) string {
	for i, c := range b {
		if c == 0 {
			return string(b[:i])
		}
	}
	return string(b)
}

// int8sToBytes returns the bytes of the C chars b.
func int8sToBytes(b []int8) []byte {
	return unsafe.Slice((*byte)(unsafe.Pointer(unsafe.SliceData(b))), len(b))
}

/* Create an object representing the given socket address,
   suitable for passing it back to bind(), connect() etc.
   The family field of the sockaddr structure is inspected
   to determine what kind of address it really is. */

/*ARGSUSED*/
func makesockaddr(ts *ThreadState, sockfd SOCKET_T, addr *sock_addr_t, addrlen int, proto int) Value {
	if addrlen == 0 {
		/* No address -- may be recvfrom() from known socket */
		return Py_None
	}

	switch sockaddr_family(addr) {

	case unix.AF_INET:
		a := addr.in()
		addrobj := make_ipv4_addr(ts, a)
		ret := NULL
		if !addrobj.IsNULL() {
			ret = PyTuple_Pack(addrobj, PyLong_FromLong(int64(ntohs(a.Port))))
		}
		return ret

	case unix.AF_UNIX:
		a := addr.un()
		path := int8sToBytes(a.Path[:])
		if socket_linux {
			linuxaddrlen := addrlen - unix_sun_path_offset
			if linuxaddrlen > 0 && path[0] == 0 { /* Linux abstract namespace */
				// orochi: at most the rest of the union, which C reads
				// past.
				b := addr.bytes()[unix_sun_path_offset:]
				return PyBytes_FromStringAndSize(string(b[:min(linuxaddrlen, len(b))]))
			}
		}
		/* regular NULL-terminated string */
		// orochi: a path that fills sun_path ends at the end of the
		// union, whose bytes after it are zero (C reads on to the NUL).
		return unicode_fsdecode(ts, cstringAt(addr.bytes()[unix_sun_path_offset:]))

	case unix.AF_INET6:
		a := addr.in6()
		addrobj := make_ipv6_addr(ts, a)
		ret := NULL
		if !addrobj.IsNULL() {
			ret = PyTuple_Pack(addrobj,
				PyLong_FromLong(int64(ntohs(a.Port))),
				PyLong_FromUnsignedLong(uint64(ntohl(a.Flowinfo))),
				PyLong_FromUnsignedLong(uint64(a.Scope_id)))
		}
		return ret

	/* More cases here... */

	default:
		// orochi: the families of the platform and C's default branch
		// (see the header).
		return makesockaddr_platform(ts, sockfd, addr, addrlen, proto)
	}
}

// makesockaddr_default is the default branch of makesockaddr.
func makesockaddr_default(addr *sock_addr_t) Value {
	/* If we don't know the address family, don't raise an
	   exception -- return it as an (int, bytes) tuple. */
	sa := addr.sa()
	return PyTuple_Pack(PyLong_FromLong(int64(sa.Family)),
		PyBytes_FromStringAndSize(string(int8sToBytes(sa.Data[:]))))
}

/*
Helper for getsockaddrarg: bypass IDNA for ASCII-only host names

	(in particular, numeric IP addresses).
*/
type maybe_idna struct {
	obj Value
	buf string
}

func idna_cleanup(data *maybe_idna) {
	data.obj = NULL
}

// idna_converter is the converter (O&) of a host name: it stores the bytes
// of the name in arg (a *maybe_idna); a NULL obj cleans up.
func idna_converter(ts *ThreadState, obj Value, arg any) int {
	data := arg.(*maybe_idna)
	var obj2 Value
	if obj.IsNULL() {
		idna_cleanup(data)
		return 1
	}
	data.obj = NULL
	if PyBytes_Check(obj) {
		data.buf = PyBytes_AS_STRING(obj)
	} else if PyByteArray_Check(obj) {
		data.buf = string(PyByteArray_AS_STRING(obj))
	} else if PyUnicode_Check(obj) {
		if PyUnicode_IS_COMPACT_ASCII(asStr(obj)) {
			data.buf = string(PyUnicode_DATA(asStr(obj)))
		} else {
			obj2 = PyUnicode_AsEncodedString(ts, obj, cstr("idna"), cstring{})
			if obj2.IsNULL() {
				PyErr_SetString(ts, PyExc_TypeError, "encoding of hostname failed")
				return 0
			}
			data.obj = obj2
			data.buf = PyBytes_AS_STRING(obj2)
		}
	} else {
		PyErr_Format(ts, PyExc_TypeError, "str, bytes or bytearray expected, not %s",
			Py_TYPE(obj).TpName)
		return 0
	}
	if containsNUL(data.buf) {
		data.obj = NULL
		PyErr_SetString(ts, PyExc_TypeError, "host name must not contain null character")
		return 0
	}
	return Py_CLEANUP_SUPPORTED
}

// containsNUL reports whether s has a NUL byte (C's strlen(s) != len).
func containsNUL(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == 0 {
			return true
		}
	}
	return false
}

/* Parse a socket address argument according to the socket object's
   address family.  Return 1 if the address was in the proper format,
   0 of not.  The address is returned through addr_ret, its length
   through len_ret. */

func getsockaddrarg(ts *ThreadState, s *PySocketSockObject, args Value,
	addrbuf *sock_addr_t, len_ret *int, caller string) int {
	if ts.interp.sandbox == nil {
		return getsockaddrarg_parse(ts, s, args, addrbuf, len_ret, caller)
	}
	// orochi: in a sandbox, every method that takes an address checks it
	// here (sandbox_net.go, sandbox_unix.go), and closes what the address
	// names when it returns (sandboxUnpin).
	if getsockaddrarg_parse(ts, s, args, addrbuf, len_ret, caller) == 0 {
		return 0
	}
	return sandbox_sockaddr(ts, s, args, addrbuf, len_ret, caller)
}

// getsockaddrarg_parse is getsockaddrarg of C: the address args in the
// family of s.
func getsockaddrarg_parse(ts *ThreadState, s *PySocketSockObject, args Value,
	addrbuf *sock_addr_t, len_ret *int, caller string) int {
	switch s.sock_family {
	case unix.AF_UNIX:
		var path Py_buffer
		retval := 0

		/* PEP 383.  Not using PyUnicode_FSConverter since we need to
		   allow embedded nulls on Linux. */
		if PyUnicode_Check(args) {
			if args = PyUnicode_EncodeFSDefault(ts, args); args.IsNULL() {
				return 0
			}
		}
		if !PyArg_Parse(ts, args, "y*", &path) {
			return retval
		}

		addr := addrbuf.un()
		sun_path := int8sToBytes(addr.Path[:])
		if socket_linux && (path.Len == 0 || path.Buf[0] == 0) {
			/* Linux abstract namespace extension:
			   - Empty address auto-binding to an abstract address
			   - Address that starts with null byte */
			if path.Len > len(sun_path) {
				PyErr_SetString(ts, PyExc_OSError,
					"AF_UNIX path too long")
				goto unix_out
			}

			*len_ret = path.Len + unix_sun_path_offset
		} else {
			/* regular NULL-terminated string */
			if path.Len >= len(sun_path) {
				PyErr_SetString(ts, PyExc_OSError,
					"AF_UNIX path too long")
				goto unix_out
			}

			sun_path[path.Len] = 0

			/* including the tailing NUL */
			*len_ret = path.Len + unix_sun_path_offset + 1
		}
		addr.Family = sa_family_t(s.sock_family)
		copy(sun_path, path.Buf[:path.Len])

		retval = 1
	unix_out:
		PyBuffer_Release(ts, &path)
		return retval

	case unix.AF_INET:
		return getsockaddrarg_inet(ts, s, args, addrbuf, len_ret, caller)

	case unix.AF_INET6:
		var host maybe_idna
		var port, result int
		var flowinfo, scope_id uint32
		if !PyTuple_Check(args) {
			PyErr_Format(ts,
				PyExc_TypeError,
				"%s(): AF_INET6 address must be tuple, not %.500s",
				caller, Py_TYPE(args).TpName)
			return 0
		}
		if !PyArg_ParseTuple(ts, asTuple(args),
			"O&i|II;AF_INET6 address must be a tuple "+
				"(host, port[, flowinfo[, scopeid]])",
			idna_converter, &host, &port, &flowinfo,
			&scope_id) {
			if PyErr_ExceptionMatches(ts, PyExc_OverflowError) {
				PyErr_Format(ts, PyExc_OverflowError,
					"%s(): port must be 0-65535.", caller)
			}
			return 0
		}
		addr := addrbuf.in6()
		*addr = unix.RawSockaddrInet6{}
		result = setipaddr(ts, s.state, host.buf, addrbuf,
			unix.SizeofSockaddrInet6, unix.AF_INET6)
		idna_cleanup(&host)
		if result < 0 {
			return 0
		}
		if port < 0 || port > 0xffff {
			PyErr_Format(ts,
				PyExc_OverflowError,
				"%s(): port must be 0-65535.", caller)
			return 0
		}
		if flowinfo > 0xfffff {
			PyErr_Format(ts,
				PyExc_OverflowError,
				"%s(): flowinfo must be 0-1048575.", caller)
			return 0
		}
		addr.Family = sa_family_t(s.sock_family)
		addr.Port = htons(uint16(int16(port)))
		addr.Flowinfo = htonl(flowinfo)
		addr.Scope_id = scope_id
		*len_ret = unix.SizeofSockaddrInet6
		return 1

	/* More cases here... */

	default:
		// orochi: the families of the platform and C's default branch
		// (see the header).
		return getsockaddrarg_platform(ts, s, args, addrbuf, len_ret, caller)
	}
}

// getsockaddrarg_inet is the AF_INET branch of getsockaddrarg (see the
// header).
func getsockaddrarg_inet(ts *ThreadState, s *PySocketSockObject, args Value,
	addrbuf *sock_addr_t, len_ret *int, caller string) int {
	var host maybe_idna
	var port, result int
	if !PyTuple_Check(args) {
		PyErr_Format(ts,
			PyExc_TypeError,
			"%s(): AF_INET address must be tuple, not %.500s",
			caller, Py_TYPE(args).TpName)
		return 0
	}
	if !PyArg_ParseTuple(ts, asTuple(args),
		"O&i;AF_INET address must be a pair "+
			"(host, port)",
		idna_converter, &host, &port) {
		if PyErr_ExceptionMatches(ts, PyExc_OverflowError) {
			PyErr_Format(ts, PyExc_OverflowError,
				"%s(): port must be 0-65535.", caller)
		}
		return 0
	}
	addr := addrbuf.in()
	*addr = unix.RawSockaddrInet4{}
	result = setipaddr(ts, s.state, host.buf, addrbuf,
		unix.SizeofSockaddrInet4, unix.AF_INET)
	idna_cleanup(&host)
	if result < 0 {
		return 0
	}
	if port < 0 || port > 0xffff {
		PyErr_Format(ts,
			PyExc_OverflowError,
			"%s(): port must be 0-65535.", caller)
		return 0
	}
	addr.Family = unix.AF_INET
	addr.Port = htons(uint16(int16(port)))
	*len_ret = unix.SizeofSockaddrInet4
	return 1
}

// getsockaddrarg_default is the default branch of getsockaddrarg.
func getsockaddrarg_default(ts *ThreadState, caller string) int {
	PyErr_Format(ts, PyExc_OSError, "%s(): bad family", caller)
	return 0
}

/* Get the address length according to the socket object's address family.
   Return 1 if the family is known, 0 otherwise.  The length is returned
   through len_ret. */

func getsockaddrlen(ts *ThreadState, s *PySocketSockObject, len_ret *socklen_t) int {
	switch s.sock_family {
	case unix.AF_UNIX:
		*len_ret = unix.SizeofSockaddrUnix
		return 1

	case unix.AF_INET:
		*len_ret = unix.SizeofSockaddrInet4
		return 1

	case unix.AF_INET6:
		*len_ret = unix.SizeofSockaddrInet6
		return 1

	/* More cases here... */

	default:
		// orochi: the families of the platform and C's default branch
		// (see the header).
		return getsockaddrlen_platform(ts, s, len_ret)
	}
}

// getsockaddrlen_default is the default branch of getsockaddrlen.
func getsockaddrlen_default(ts *ThreadState) int {
	PyErr_SetString(ts, PyExc_OSError, "getsockaddrlen: bad family")
	return 0
}

/* Support functions for the sendmsg() and recvmsg[_into]() methods.
   Currently, these methods are only compiled if the RFC 2292/3542
   CMSG_LEN() macro is available.  Older systems seem to have used
   sizeof(struct cmsghdr) + (length) where CMSG_LEN() is used now, so
   it may be possible to define CMSG_LEN() that way if it's not
   provided.  Some architectures might need extra padding after the
   cmsghdr, however, and CMSG_LEN() would have to take account of
   this. */

// CMSG_LEN and CMSG_SPACE are <sys/socket.h>'s macros.
func CMSG_LEN(length uint64) uint64   { return uint64(unix.CmsgLen(0)) + length }
func CMSG_SPACE(length uint64) uint64 { return uint64(unix.CmsgSpace(int(length))) }

/*
If length is in range, set *result to CMSG_LEN(length) and return

	true; otherwise, return false.
*/
func get_CMSG_LEN(length uint64, result *uint64) bool {
	var tmp uint64

	if length > (SOCKLEN_T_LIMIT - CMSG_LEN(0)) {
		return false
	}
	tmp = CMSG_LEN(length)
	if tmp > SOCKLEN_T_LIMIT || tmp < length {
		return false
	}
	*result = tmp
	return true
}

/*
If length is in range, set *result to CMSG_SPACE(length) and return

	true; otherwise, return false.
*/
func get_CMSG_SPACE(length uint64, result *uint64) bool {
	var tmp uint64

	/* Use CMSG_SPACE(1) here in order to take account of the padding
	   necessary before *and* after the data. */
	if length > (SOCKLEN_T_LIMIT - CMSG_SPACE(1)) {
		return false
	}
	tmp = CMSG_SPACE(length)
	if tmp > SOCKLEN_T_LIMIT || tmp < length {
		return false
	}
	*result = tmp
	return true
}

// msghdr is a struct msghdr whose msg_control is the Go slice control
// (orochi: a struct cmsghdr pointer into it is an offset, -1 for NULL).
type msghdr struct {
	unix.Msghdr
	control []byte
}

// controllen is msg_controllen.
func (msg *msghdr) controllen() uint64 { return uint64(msg.Controllen) }

// cmsg returns the struct cmsghdr at the offset cmsgh.
func (msg *msghdr) cmsg(cmsgh int) *unix.Cmsghdr {
	return (*unix.Cmsghdr)(unsafe.Pointer(&msg.control[cmsgh]))
}

// CMSG_FIRSTHDR is <sys/socket.h>'s macro: the offset of the first header,
// or -1.
func CMSG_FIRSTHDR(msg *msghdr) int {
	if msg.controllen() >= unix.SizeofCmsghdr && msg.control != nil {
		return 0
	}
	return -1
}

// CMSG_DATA is <sys/socket.h>'s macro: the offset of the data of the
// header at the offset cmsgh.
func CMSG_DATA(cmsgh int) int { return cmsgh + unix.CmsgLen(0) }

/*
Return true iff msg->msg_controllen is valid, cmsgh is a valid

	pointer in msg->msg_control with at least "space" bytes after it,
	and its cmsg_len member inside the buffer.
*/
func cmsg_min_space(msg *msghdr, cmsgh int, space uint64) bool {
	var cmsg_offset uint64
	cmsg_len_end := uint64(unsafe.Offsetof(unix.Cmsghdr{}.Len) +
		unsafe.Sizeof(unix.Cmsghdr{}.Len))

	/* Note that POSIX allows msg_controllen to be of signed type. */
	if cmsgh == -1 || msg.control == nil {
		return false
	}
	/* Note that POSIX allows msg_controllen to be of a signed type. This is
	   annoying under OS X as it's unsigned there and so it triggers a
	   tautological comparison warning under Clang when compared against 0.
	   Since the check is valid on other platforms, silence the warning under
	   Clang. */
	if space < cmsg_len_end {
		space = cmsg_len_end
	}
	cmsg_offset = uint64(cmsgh)
	return cmsg_offset <= ^uint64(0)-space &&
		cmsg_offset+space <= msg.controllen()
}

/*
If pointer CMSG_DATA(cmsgh) is in buffer msg->msg_control, set

	*space to number of bytes following it in the buffer and return
	true; otherwise, return false.  Assumes cmsgh, msg->msg_control and
	msg->msg_controllen are valid.
*/
func get_cmsg_data_space(msg *msghdr, cmsgh int, space *uint64) bool {
	var data_offset uint64

	data_offset = uint64(CMSG_DATA(cmsgh))
	if data_offset > msg.controllen() {
		return false
	}
	*space = msg.controllen() - data_offset
	return true
}

/*
If cmsgh is invalid or not contained in the buffer pointed to by

	msg->msg_control, return -1.  If cmsgh is valid and its associated
	data is entirely contained in the buffer, set *data_len to the
	length of the associated data and return 0.  If only part of the
	associated data is contained in the buffer but cmsgh is otherwise
	valid, set *data_len to the length contained in the buffer and
	return 1.
*/
func get_cmsg_data_len(msg *msghdr, cmsgh int, data_len *uint64) int {
	var space, cmsg_data_len uint64

	if !cmsg_min_space(msg, cmsgh, CMSG_LEN(0)) ||
		uint64(msg.cmsg(cmsgh).Len) < CMSG_LEN(0) {
		return -1
	}
	cmsg_data_len = uint64(msg.cmsg(cmsgh).Len) - CMSG_LEN(0)
	if !get_cmsg_data_space(msg, cmsgh, &space) {
		return -1
	}
	if space >= cmsg_data_len {
		*data_len = cmsg_data_len
		return 0
	}
	*data_len = space
	return 1
}

// addrinfo is a struct addrinfo (orochi: a Go copy of C's, whose list
// is the slice that libc_getaddrinfo returns; ai_canonname is NULL when
// its ok is false).
type addrinfo struct {
	ai_flags     int
	ai_family    int
	ai_socktype  int
	ai_protocol  int
	ai_addrlen   socklen_t
	ai_canonname cstring
	ai_addr      *sock_addr_t
}

// hostent is a struct hostent (orochi: a Go copy of C's).
type hostent struct {
	h_name      string
	h_aliases   []string
	h_addrtype  int
	h_length    int
	h_addr_list [][]byte
}

// servent is a struct servent (orochi: a Go copy of C's); s_port is in
// the network byte order.
type servent struct {
	s_name    string
	s_aliases []string
	s_port    int
	s_proto   string
}

// protoent is a struct protoent (orochi: a Go copy of C's).
type protoent struct {
	p_name    string
	p_aliases []string
	p_proto   int
}

// if_nameindex_t is a struct if_nameindex (orochi: a Go copy of C's).
type if_nameindex_t struct {
	if_index uint32
	if_name  string
}
