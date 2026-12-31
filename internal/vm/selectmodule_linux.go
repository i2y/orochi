// The linux parts of selectmodule.go: the epoll objects (HAVE_EPOLL, with
// HAVE_EPOLL_CREATE1) of Modules/selectmodule.c and
// Modules/clinic/selectmodule.c.h of CPython 3.15.3; the constants that
// _select_exec adds, from the headers of linux (<limits.h>, <poll.h> and
// <sys/epoll.h> with _GNU_SOURCE), the same on x86-64 and arm64; and the
// C library's select, which here is written from the description of
// select(2) and of the system call pselect6 that it is made with.
//
// orochi: how this differs from CPython:
//   - The epoll control fd of an epoll object is in a pyEpoll_fds of its
//     own, which a Go cleanup closes when the object is collected
//     (selectmodule.go's header), where pyepoll_dealloc closes it.
//   - epoll_create1, epoll_ctl and epoll_wait are golang.org/x/sys/unix's
//     system calls; its epoll_wait is the system call epoll_pwait with no
//     signal mask, which the C library's epoll_wait makes where there is no
//     system call epoll_wait (arm64), with the same results.
//   - Py_BuildValue("iI", ...) builds the tuple itself.

package vm

import (
	"encoding/binary"
	"math"
	"runtime"
	"unsafe"

	"golang.org/x/sys/unix"
)

// PIPE_BUF is <linux/limits.h>'s: the number of bytes that a write to a
// pipe writes atomically.
const PIPE_BUF = 4096

// INFTIM: the <poll.h> of linux does not define it; the poll of
// select_poll_poll_impl takes the -1 of the #else branch.
const INFTIM = -1

// HAVE_PPOLL: linux has ppoll(2), so 3.15's select.poll.poll takes the
// ppoll path: no int range check of the milliseconds, and the wait is of
// the full timeout, in nanoseconds (poll_time).
const HAVE_PPOLL = true

// poll_time is the C library's ppoll without a signal mask: poll with the
// timeout in nanoseconds, negative for none.
func poll_time(ts *ThreadState, fds []unix.PollFd, timeout PyTime_t) int {
	var tsp *unix.Timespec
	if timeout >= 0 {
		t := unix.NsecToTimespec(int64(timeout))
		tsp = &t
	}
	n, err := unix.Ppoll(fds, tsp, nil)
	if err != nil {
		ts.errno = posix_errno(err)
		return -1
	}
	return n
}

// The macros of <poll.h>.
const (
	// events that a caller can ask for, and that revents reports
	POLLIN  = 0x001 // data to read
	POLLPRI = 0x002 // urgent data to read
	POLLOUT = 0x004 // writing does not block

	// the XPG4.2 refinements
	POLLRDNORM = 0x040 // normal data to read
	POLLRDBAND = 0x080 // priority data to read
	POLLWRNORM = 0x100 // writing normal data does not block
	POLLWRBAND = 0x200 // writing priority data does not block

	// linux's additions
	POLLMSG   = 0x400
	POLLRDHUP = 0x2000

	// reported in revents whether asked for or not
	POLLERR  = 0x008 // error condition
	POLLHUP  = 0x010 // hung up
	POLLNVAL = 0x020 // the descriptor is not open
)

// select_poll_constants are the constants of <poll.h> that _select_exec
// adds (ADD_INT), in its order.
var select_poll_constants = []select_constant{
	{"POLLIN", POLLIN},
	{"POLLPRI", POLLPRI},
	{"POLLOUT", POLLOUT},
	{"POLLERR", POLLERR},
	{"POLLHUP", POLLHUP},
	{"POLLNVAL", POLLNVAL},
	{"POLLRDNORM", POLLRDNORM},
	{"POLLRDBAND", POLLRDBAND},
	{"POLLWRNORM", POLLWRNORM},
	{"POLLWRBAND", POLLWRBAND},
	{"POLLMSG", POLLMSG},
	/* Kernel 2.6.17+ */
	{"POLLRDHUP", POLLRDHUP},
}

// The macros of <sys/epoll.h>.
const (
	EPOLL_CLOEXEC = 02000000 // flag of epoll_create1

	EPOLLIN        = 0x001
	EPOLLPRI       = 0x002
	EPOLLOUT       = 0x004
	EPOLLRDNORM    = 0x040
	EPOLLRDBAND    = 0x080
	EPOLLWRNORM    = 0x100
	EPOLLWRBAND    = 0x200
	EPOLLMSG       = 0x400
	EPOLLERR       = 0x008
	EPOLLHUP       = 0x010
	EPOLLRDHUP     = 0x2000
	EPOLLEXCLUSIVE = 1 << 28
	EPOLLWAKEUP    = 1 << 29
	EPOLLONESHOT   = 1 << 30
	EPOLLET        = 1 << 31

	// the operations of epoll_ctl
	EPOLL_CTL_ADD = 1 // register a descriptor
	EPOLL_CTL_DEL = 2 // remove a descriptor
	EPOLL_CTL_MOD = 3 // change the events of a descriptor
)

// epoll_create1 behaves as the C function epoll_create1: a new epoll
// instance, or -1 with ts.errno set.
func epoll_create1(ts *ThreadState, flags int) int {
	fd, err := unix.EpollCreate1(flags)
	if err != nil {
		ts.errno = posix_errno(err)
		return -1
	}
	return fd
}

// epoll_ctl behaves as the C function epoll_ctl: 0, or -1 with ts.errno
// set.
func epoll_ctl(ts *ThreadState, epfd int, op int, fd int, event *unix.EpollEvent) int {
	// orochi: both are descriptors of the code (sandbox_fds.go).
	if !sandboxFdHold(ts, epfd) {
		return -1
	}
	defer sandboxFdDone(ts, epfd)
	held, ok := sandboxFdWatch(ts, fd)
	if !ok {
		return -1
	}
	if held {
		defer sandboxFdDone(ts, fd)
	}
	return posix_result(ts, unix.EpollCtl(epfd, op, fd, event))
}

// epoll_wait behaves as the C function epoll_wait: the number of events
// placed in events, or -1 with ts.errno set. orochi: see the header.
func epoll_wait(ts *ThreadState, epfd int, events []unix.EpollEvent, maxevents int, timeout int) int {
	n, err := unix.EpollWait(epfd, events[:maxevents], timeout)
	if err != nil {
		ts.errno = posix_errno(err)
		return -1
	}
	return n
}

// epoll_wait_intr is epoll_wait for a wait that e interrupts: one system call,
// as in C, that a signal ends (intr_call in signalmodule_eintr.go). It fails
// with EINTR when a signal came and there are no events. When it is made
// again, since a signal of Go's runtime ended it, it waits for the time that
// remains. timeout is in milliseconds, negative for none. The threads that are
// about to run do so before it waits (gil_lets_others_run).
func epoll_wait_intr(ts *ThreadState, e eintr, epfd int, events []unix.EpollEvent, maxevents int, timeout int) int {
	// orochi: a descriptor of the code, held during the wait
	// (sandbox_fds.go).
	if !sandboxFdHold(ts, epfd) {
		return -1
	}
	defer sandboxFdDone(ts, epfd)
	if timeout == 0 {
		return epoll_wait(ts, epfd, events, maxevents, timeout)
	}
	var deadline PyTime_t
	if timeout > 0 {
		deadline = _PyDeadline_Init(PyTime_t(timeout) * 1000000)
	}
	remains := func() int {
		if timeout < 0 {
			return timeout
		}
		return int(_PyTime_AsMilliseconds(max(_PyDeadline_Get(deadline), 0), _PyTime_ROUND_CEILING))
	}
	again := false
	if gil_lets_others_run(ts) {
		// They can have caused an event.
		if n := epoll_wait(ts, epfd, events, maxevents, 0); n > 0 || n < 0 && ts.errno != EINTR {
			return n
		}
		ts.errno = 0
		again = true
	}
	if e.none() {
		if again {
			timeout = remains()
		}
		return epoll_wait(ts, epfd, events, maxevents, timeout)
	}
	return intr_call(ts, e, intr_wait, func() int {
		wait := timeout
		if again {
			wait = remains()
		}
		interrupted := e.interrupted()
		if interrupted {
			wait = 0
		}
		ts.errno = 0
		n := epoll_wait(ts, epfd, events, maxevents, wait)
		if n == 0 && interrupted {
			ts.errno = EINTR
			n = -1
		}
		again = true
		return n
	})
}

/* --- Modules/selectmodule.c ------------------------------------------- */

// _selectstate_kqueue holds the fields of _selectstate of HAVE_KQUEUE,
// which is not defined.
type _selectstate_kqueue struct{}

// select_poll_is_broken is false: __APPLE__ is not defined.
func select_poll_is_broken() bool {
	return false
}

/* **************************************************************************
 *                      epoll interface for Linux 2.6
 *
 * Written by Christian Heimes
 * Inspired by Twisted's _epoll.pyx and select.poll()
 */

// pyEpoll_fds holds the epoll control fd of an epoll object. orochi: see
// the header.
type pyEpoll_fds struct {
	epfd int // SOCKET epfd; /* epoll control file descriptor */
	// sb is the sandbox of the interpreter, whose table of descriptors
	// holds epfd (sandbox_fds.go), or nil.
	sb *Sandbox
}

// pyEpoll_Object is an epoll object.
type pyEpoll_Object struct {
	Object
	*pyEpoll_fds // epfd, the epoll control file descriptor
}

func pyEpoll_Object_CAST(op Value) *pyEpoll_Object { return cast[pyEpoll_Object](op.O) }

func pyepoll_err_closed(ts *ThreadState) Value {
	PyErr_SetString(ts, PyExc_ValueError, "I/O operation on closed epoll object")
	return NULL
}

func pyepoll_internal_close(ts *ThreadState, self *pyEpoll_Object) int {
	save_errno := 0
	if self.epfd >= 0 {
		epfd := self.epfd
		self.epfd = -1
		_save := PyEval_SaveThread(ts)
		if sandboxClose(ts, epfd) < 0 { // orochi: libc_close (sandbox_fds.go)
			save_errno = ts.errno
		}
		PyEval_RestoreThread(_save)
	}
	return save_errno
}

// pyepoll_cleanup stands for pyepoll_dealloc when an epoll object is
// collected: it closes the epoll control fd that fds holds. orochi: see
// the header; it runs outside Python, on the goroutine of Go's cleanups.
func pyepoll_cleanup(fds *pyEpoll_fds) {
	if fds.epfd >= 0 {
		epfd := fds.epfd
		fds.epfd = -1
		if fds.sb != nil {
			fds.sb.fds.close(epfd) // orochi: sandbox_fds.go
		} else {
			unix.Close(epfd)
		}
	}
}

func newPyEpoll_Object(ts *ThreadState, type_ *TypeObject, sizehint int, fd int) Value {
	var self *pyEpoll_Object
	self = cast[pyEpoll_Object](PyType_GenericAlloc(ts, type_, 0).O) // epoll_alloc(type, 0)
	self.pyEpoll_fds = &pyEpoll_fds{}                                // orochi: see the header
	opened := unownedFd{ts, -1}
	defer opened.close()

	if fd == -1 {
		_save := PyEval_SaveThread(ts)
		self.epfd = epoll_create1(ts, EPOLL_CLOEXEC) // HAVE_EPOLL_CREATE1
		restore_or_close(_save, self.epfd)
		if self.epfd < 0 && collectDescriptors(ts) { // orochi: dropped_files.go
			self.epfd = epoll_create1(ts, EPOLL_CLOEXEC)
		}
		opened.fd = self.epfd
		sandboxFdAdd(ts, self.epfd) // orochi: the code's (sandbox_fds.go)
	} else if !sandboxFdKnown(ts, fd) {
		// orochi: fromfd of a descriptor that is not the code's, which
		// is, for it, not open (sandbox_fds.go).
		self.epfd = -1
		sandboxSetBadFd(ts)
	} else {
		self.epfd = fd
	}
	self.sb = ts.interp.sandbox
	if self.epfd < 0 {
		PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
		return NULL // Py_DECREF(self): pyepoll_dealloc has no fd to close
	}

	// HAVE_EPOLL_CREATE1: no _Py_set_inheritable.
	_ = sizehint

	// orochi: see the header. opened gives the descriptor up before the clean-up gets
	// it: a panic in between would otherwise close it twice, the second time when the
	// number can be that of another file.
	opened.taken()
	runtime.AddCleanup(self, guarded_cleanup(ts, pyepoll_cleanup), self.pyEpoll_fds)

	return valueOf(self)
}

/*[clinic input]
@classmethod
select.epoll.__new__

    sizehint: int = -1
      The expected number of events to be registered.  It must be positive,
      or -1 to use the default.  It is only used on older systems where
      epoll_create1() is not available; otherwise it has no effect (though its
      value is still checked).
    flags: int = 0
      Deprecated and completely ignored.  However, when supplied, its value
      must be 0 or select.EPOLL_CLOEXEC, otherwise OSError is raised.

Returns an epolling object.
[clinic start generated code]*/

func select_epoll_impl(ts *ThreadState, type_ *TypeObject, sizehint int, flags int) Value {
	if sizehint == -1 {
		sizehint = FD_SETSIZE - 1
	} else if sizehint <= 0 {
		PyErr_SetString(ts, PyExc_ValueError, "negative sizehint")
		return NULL
	}

	// HAVE_EPOLL_CREATE1
	if flags != 0 && flags != EPOLL_CLOEXEC {
		PyErr_SetString(ts, PyExc_OSError, "invalid flags")
		return NULL
	}

	return newPyEpoll_Object(ts, type_, sizehint, -1)
}

/*[clinic input]
@critical_section
select.epoll.close

Close the epoll control file descriptor.

Further operations on the epoll object will raise an exception.
[clinic start generated code]*/

func select_epoll_close_impl(ts *ThreadState, self *pyEpoll_Object) Value {
	err := pyepoll_internal_close(ts, self)
	if err != 0 {
		ts.errno = err
		PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
		return NULL
	}
	return Py_None
}

func pyepoll_get_closed(ts *ThreadState, op Value, closure any) Value {
	self := pyEpoll_Object_CAST(op)
	if self.epfd < 0 {
		return Py_True
	}
	return Py_False
}

/*[clinic input]
select.epoll.fileno

Return the epoll control file descriptor.
[clinic start generated code]*/

func select_epoll_fileno_impl(ts *ThreadState, self *pyEpoll_Object) Value {
	if self.epfd < 0 {
		return pyepoll_err_closed(ts)
	}
	return PyLong_FromLong(int64(self.epfd))
}

/*[clinic input]
@classmethod
select.epoll.fromfd

    fd: int
    /

Create an epoll object from a given control fd.
[clinic start generated code]*/

func select_epoll_fromfd_impl(ts *ThreadState, type_ *TypeObject, fd int) Value {
	s_fd := fd // (SOCKET)fd
	return newPyEpoll_Object(ts, type_, FD_SETSIZE-1, s_fd)
}

// sandbox_epoll_events are the events and flags that a sandbox allows, those
// of epoll_ctl(2) but EPOLLWAKEUP, which keeps the machine from sleeping.
const sandbox_epoll_events = EPOLLIN | EPOLLPRI | EPOLLOUT | EPOLLRDNORM | EPOLLRDBAND | EPOLLWRNORM | EPOLLWRBAND |
	EPOLLMSG | EPOLLERR | EPOLLHUP | EPOLLRDHUP | EPOLLEXCLUSIVE | EPOLLONESHOT | EPOLLET

func pyepoll_internal_ctl(ts *ThreadState, epfd int, op int, fd int, events uint32) Value {
	var ev unix.EpollEvent // struct epoll_event
	var result int

	if epfd < 0 {
		return pyepoll_err_closed(ts)
	}

	switch op {
	case EPOLL_CTL_ADD, EPOLL_CTL_MOD:
		if sandboxDeniesFlags(ts, int(events), sandbox_epoll_events) { // orochi: sandbox.go
			return NULL
		}
		ev.Events = events
		ev.Fd = int32(fd) // ev.data.fd
		_save := PyEval_SaveThread(ts)
		result = epoll_ctl(ts, epfd, op, fd, &ev)
		PyEval_RestoreThread(_save)
	case EPOLL_CTL_DEL:
		/* In kernel versions before 2.6.9, the EPOLL_CTL_DEL
		 * operation required a non-NULL pointer in event, even
		 * though this argument is ignored. */
		_save := PyEval_SaveThread(ts)
		result = epoll_ctl(ts, epfd, op, fd, &ev)
		PyEval_RestoreThread(_save)
	default:
		result = -1
		ts.errno = int(unix.EINVAL)
	}

	if result < 0 {
		PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
		return NULL
	}
	return Py_None
}

/*[clinic input]
select.epoll.register

    fd: fildes
      the target file descriptor of the operation
    eventmask: unsigned_int(c_default="EPOLLIN | EPOLLPRI | EPOLLOUT", bitwise=True) = select.EPOLLIN | select.EPOLLPRI | select.EPOLLOUT
      a bit set composed of the various EPOLL constants

Registers a new fd or raises an OSError if the fd is already registered.

The epoll interface supports all file descriptors that support poll.
[clinic start generated code]*/

func select_epoll_register_impl(ts *ThreadState, self *pyEpoll_Object, fd int, eventmask uint32) Value {
	return pyepoll_internal_ctl(ts, self.epfd, EPOLL_CTL_ADD, fd, eventmask)
}

/*[clinic input]
select.epoll.modify

    fd: fildes
      the target file descriptor of the operation
    eventmask: unsigned_int(bitwise=True)
      a bit set composed of the various EPOLL constants

Modify event mask for a registered file descriptor.
[clinic start generated code]*/

func select_epoll_modify_impl(ts *ThreadState, self *pyEpoll_Object, fd int, eventmask uint32) Value {
	return pyepoll_internal_ctl(ts, self.epfd, EPOLL_CTL_MOD, fd, eventmask)
}

/*[clinic input]
select.epoll.unregister

    fd: fildes
      the target file descriptor of the operation

Remove a registered file descriptor from the epoll object.
[clinic start generated code]*/

func select_epoll_unregister_impl(ts *ThreadState, self *pyEpoll_Object, fd int) Value {
	return pyepoll_internal_ctl(ts, self.epfd, EPOLL_CTL_DEL, fd, 0)
}

/*[clinic input]
select.epoll.poll

    timeout as timeout_obj: object = None
      the maximum time to wait in seconds (with fractions);
      a timeout of None or -1 makes poll wait indefinitely
    maxevents: int = -1
      the maximum number of events returned; -1 means no limit

Wait for events on the epoll file descriptor.

Returns a list containing any descriptors that have events to
report, as a list of (fd, events) 2-tuples.
[clinic start generated code]*/

func select_epoll_poll_impl(ts *ThreadState, self *pyEpoll_Object, timeout_obj Value,
	maxevents int) Value {
	var nfds, i int
	var elist *ListObject
	var etuple Value
	var evs []unix.EpollEvent // struct epoll_event *evs = NULL
	var timeout, ms, deadline PyTime_t = -1, -1, 0

	if self.epfd < 0 {
		return pyepoll_err_closed(ts)
	}

	if !Is(timeout_obj, Py_None) {
		/* epoll_wait() has a resolution of 1 millisecond, round towards
		   infinity to wait at least timeout seconds. */
		if _PyTime_FromSecondsObject(ts, &timeout, timeout_obj,
			_PyTime_ROUND_TIMEOUT) < 0 {
			if PyErr_ExceptionMatches(ts, PyExc_TypeError) {
				PyErr_Format(ts, PyExc_TypeError,
					"timeout must be a real number or None, not %T",
					timeout_obj)
			}
			return NULL
		}

		ms = _PyTime_AsMilliseconds(timeout, _PyTime_ROUND_CEILING)
		if ms < INT_MIN || ms > INT_MAX {
			PyErr_SetString(ts, PyExc_OverflowError, "timeout is too large")
			return NULL
		}
		/* epoll_wait(2) treats all arbitrary negative numbers the same
		   for the timeout argument, but -1 is the documented way to block
		   indefinitely in the epoll_wait(2) documentation, so we set ms
		   to -1 if the value of ms is a negative number.

		   Note that we didn't use INFTIM here since it's non-standard and
		   isn't available under Linux. */
		if ms < 0 {
			ms = -1
		}

		if timeout >= 0 {
			deadline = _PyDeadline_Init(timeout)
		}
	}

	if maxevents == -1 {
		maxevents = FD_SETSIZE - 1
	} else if maxevents < 1 {
		PyErr_Format(ts, PyExc_ValueError,
			"maxevents must be greater than 0, got %d",
			maxevents)
		return NULL
	}

	if allocTooLarge(maxevents * int(unsafe.Sizeof(unix.EpollEvent{}))) { // orochi: memlimit.go
		PyErr_NoMemory(ts)
		return NULL
	}
	evs = make([]unix.EpollEvent, maxevents) // PyMem_New(struct epoll_event, maxevents)

	for {
		// orochi: a signal interrupts the wait (signalmodule_eintr.go).
		e := eintr_start(ts)
		_save := PyEval_SaveThreadToWait(ts)
		ts.errno = 0
		nfds = epoll_wait_intr(ts, e, self.epfd, evs, maxevents, int(ms))
		PyEval_RestoreThread(_save)

		if ts.errno != EINTR {
			break
		}

		/* poll() was interrupted by a signal */
		if PyErr_CheckSignals(ts) != 0 {
			goto error
		}

		if timeout >= 0 {
			timeout = _PyDeadline_Get(deadline)
			if timeout < 0 {
				nfds = 0
				break
			}
			ms = _PyTime_AsMilliseconds(timeout, _PyTime_ROUND_CEILING)
			/* retry epoll_wait() with the recomputed timeout */
		}
	}

	if nfds < 0 {
		PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
		goto error
	}

	elist = PyList_New(nfds)

	for i = 0; i < nfds; i++ {
		etuple = PyTuple_Pack(PyLong_FromLong(int64(evs[i].Fd)),
			PyLong_FromUnsignedLong(uint64(evs[i].Events))) // Py_BuildValue("iI", ...)
		PyList_SET_ITEM(elist, i, etuple)
	}

error:
	if elist == nil {
		return NULL
	}
	return elist.value()
}

/*[clinic input]
select.epoll.__enter__

[clinic start generated code]*/

func select_epoll___enter___impl(ts *ThreadState, self *pyEpoll_Object) Value {
	if self.epfd < 0 {
		return pyepoll_err_closed(ts)
	}

	return valueOf(self)
}

/*[clinic input]
select.epoll.__exit__

    exc_type:  object = None
    exc_value: object = None
    exc_tb:    object = None
    /

[clinic start generated code]*/

func select_epoll___exit___impl(ts *ThreadState, self *pyEpoll_Object, exc_type Value,
	exc_value Value, exc_tb Value) Value {
	// orochi: state->close in C (see selectmodule.go's header).
	return PyObject_CallMethodObjArgs(ts, valueOf(self), _Py_ID.close.value())
}

var pyepoll_getsetlist = []PyGetSetDef{
	{Name: "closed", Get: pyepoll_get_closed,
		Doc: "True if the epoll handler is closed"},
}

const pyepoll_doc = "select.epoll(sizehint=-1, flags=0)\n" +
	"\n" +
	"Returns an epolling object\n" +
	"\n" +
	"sizehint must be a positive integer or -1 for the default size. The\n" +
	"sizehint is used to optimize internal data structures. It doesn't limit\n" +
	"the maximum number of monitored events."

/* --- Modules/clinic/selectmodule.c.h ---------------------------------- */

const select_epoll__doc__ = "epoll(sizehint=-1, flags=0)\n" +
	"--\n" +
	"\n" +
	"Returns an epolling object.\n" +
	"\n" +
	"  sizehint\n" +
	"    The expected number of events to be registered.  It must be positive,\n" +
	"    or -1 to use the default.  It is only used on older systems where\n" +
	"    epoll_create1() is not available; otherwise it has no effect (though its\n" +
	"    value is still checked).\n" +
	"  flags\n" +
	"    Deprecated and completely ignored.  However, when supplied, its value\n" +
	"    must be 0 or select.EPOLL_CLOEXEC, otherwise OSError is raised."

var select_epoll__parser = _PyArg_Parser{
	keywords: []string{"sizehint", "flags"},
	fname:    "epoll",
}

// select_epoll is the tp_new of select.epoll: the clinic wrapper of
// select.epoll.__new__.
func select_epoll(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	return_value := NULL
	var argsbuf [2]Value
	var fastargs []Value
	nargs := len(args.ObItem) // PyTuple_GET_SIZE(args)
	noptargs := nargs - 0
	if kwargs != nil {
		noptargs += PyDict_GET_SIZE(kwargs)
	}
	sizehint := -1
	flags := 0

	fastargs = _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &select_epoll__parser,
		0 /*minpos*/, 2 /*maxpos*/, 0 /*minkw*/, false /*varpos*/, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !fastargs[0].IsNULL() {
		sizehint = PyLong_AsInt(ts, fastargs[0])
		if sizehint == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	flags = PyLong_AsInt(ts, fastargs[1])
	if flags == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
skip_optional_pos:
	return_value = select_epoll_impl(ts, type_, sizehint, flags)

exit:
	return return_value
}

const select_epoll_close__doc__ = "close($self, /)\n" +
	"--\n" +
	"\n" +
	"Close the epoll control file descriptor.\n" +
	"\n" +
	"Further operations on the epoll object will raise an exception."

func select_epoll_close(ts *ThreadState, self Value) Value {
	return_value := NULL

	return_value = select_epoll_close_impl(ts, pyEpoll_Object_CAST(self))

	return return_value
}

const select_epoll_fileno__doc__ = "fileno($self, /)\n" +
	"--\n" +
	"\n" +
	"Return the epoll control file descriptor."

func select_epoll_fileno(ts *ThreadState, self Value) Value {
	return select_epoll_fileno_impl(ts, pyEpoll_Object_CAST(self))
}

const select_epoll_fromfd__doc__ = "fromfd($type, fd, /)\n" +
	"--\n" +
	"\n" +
	"Create an epoll object from a given control fd."

func select_epoll_fromfd(ts *ThreadState, type_ Value, arg Value) Value {
	return_value := NULL
	var fd int

	fd = PyLong_AsInt(ts, arg)
	if fd == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = select_epoll_fromfd_impl(ts, asType(type_), fd)

exit:
	return return_value
}

const select_epoll_register__doc__ = "register($self, /, fd,\n" +
	"         eventmask=select.EPOLLIN | select.EPOLLPRI | select.EPOLLOUT)\n" +
	"--\n" +
	"\n" +
	"Registers a new fd or raises an OSError if the fd is already registered.\n" +
	"\n" +
	"  fd\n" +
	"    the target file descriptor of the operation\n" +
	"  eventmask\n" +
	"    a bit set composed of the various EPOLL constants\n" +
	"\n" +
	"The epoll interface supports all file descriptors that support poll."

var select_epoll_register__parser = _PyArg_Parser{
	keywords: []string{"fd", "eventmask"},
	fname:    "register",
}

func select_epoll_register(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [2]Value
	noptargs := len(args) - 1 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 1
	var fd int
	var eventmask uint32 = EPOLLIN | EPOLLPRI | EPOLLOUT

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &select_epoll_register__parser,
		1 /*minpos*/, 2 /*maxpos*/, 0 /*minkw*/, false /*varpos*/, argsbuf[:])
	if args == nil {
		goto exit
	}
	fd = PyObject_AsFileDescriptor(ts, args[0])
	if fd < 0 {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	{
		var buf [4]byte
		if !pyLong_AsNativeBytesUnsigned(ts, args[1], buf[:]) {
			goto exit
		}
		eventmask = binary.NativeEndian.Uint32(buf[:])
	}
skip_optional_pos:
	return_value = select_epoll_register_impl(ts, pyEpoll_Object_CAST(self), fd, eventmask)

exit:
	return return_value
}

const select_epoll_modify__doc__ = "modify($self, /, fd, eventmask)\n" +
	"--\n" +
	"\n" +
	"Modify event mask for a registered file descriptor.\n" +
	"\n" +
	"  fd\n" +
	"    the target file descriptor of the operation\n" +
	"  eventmask\n" +
	"    a bit set composed of the various EPOLL constants"

var select_epoll_modify__parser = _PyArg_Parser{
	keywords: []string{"fd", "eventmask"},
	fname:    "modify",
}

func select_epoll_modify(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [2]Value
	var fd int
	var eventmask uint32

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &select_epoll_modify__parser,
		2 /*minpos*/, 2 /*maxpos*/, 0 /*minkw*/, false /*varpos*/, argsbuf[:])
	if args == nil {
		goto exit
	}
	fd = PyObject_AsFileDescriptor(ts, args[0])
	if fd < 0 {
		goto exit
	}
	{
		var buf [4]byte
		if !pyLong_AsNativeBytesUnsigned(ts, args[1], buf[:]) {
			goto exit
		}
		eventmask = binary.NativeEndian.Uint32(buf[:])
	}
	return_value = select_epoll_modify_impl(ts, pyEpoll_Object_CAST(self), fd, eventmask)

exit:
	return return_value
}

const select_epoll_unregister__doc__ = "unregister($self, /, fd)\n" +
	"--\n" +
	"\n" +
	"Remove a registered file descriptor from the epoll object.\n" +
	"\n" +
	"  fd\n" +
	"    the target file descriptor of the operation"

var select_epoll_unregister__parser = _PyArg_Parser{
	keywords: []string{"fd"},
	fname:    "unregister",
}

func select_epoll_unregister(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	var fd int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &select_epoll_unregister__parser,
		1 /*minpos*/, 1 /*maxpos*/, 0 /*minkw*/, false /*varpos*/, argsbuf[:])
	if args == nil {
		goto exit
	}
	fd = PyObject_AsFileDescriptor(ts, args[0])
	if fd < 0 {
		goto exit
	}
	return_value = select_epoll_unregister_impl(ts, pyEpoll_Object_CAST(self), fd)

exit:
	return return_value
}

const select_epoll_poll__doc__ = "poll($self, /, timeout=None, maxevents=-1)\n" +
	"--\n" +
	"\n" +
	"Wait for events on the epoll file descriptor.\n" +
	"\n" +
	"  timeout\n" +
	"    the maximum time to wait in seconds (with fractions);\n" +
	"    a timeout of None or -1 makes poll wait indefinitely\n" +
	"  maxevents\n" +
	"    the maximum number of events returned; -1 means no limit\n" +
	"\n" +
	"Returns a list containing any descriptors that have events to\n" +
	"report, as a list of (fd, events) 2-tuples."

var select_epoll_poll__parser = _PyArg_Parser{
	keywords: []string{"timeout", "maxevents"},
	fname:    "poll",
}

func select_epoll_poll(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [2]Value
	noptargs := len(args) - 0 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 0
	timeout_obj := Py_None
	maxevents := -1

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &select_epoll_poll__parser,
		0 /*minpos*/, 2 /*maxpos*/, 0 /*minkw*/, false /*varpos*/, argsbuf[:])
	if args == nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[0].IsNULL() {
		timeout_obj = args[0]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	maxevents = PyLong_AsInt(ts, args[1])
	if maxevents == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
skip_optional_pos:
	return_value = select_epoll_poll_impl(ts, pyEpoll_Object_CAST(self), timeout_obj, maxevents)

exit:
	return return_value
}

const select_epoll___enter____doc__ = "__enter__($self, /)\n" +
	"--\n" +
	"\n"

func select_epoll___enter__(ts *ThreadState, self Value) Value {
	return select_epoll___enter___impl(ts, pyEpoll_Object_CAST(self))
}

const select_epoll___exit____doc__ = "__exit__($self, exc_type=None, exc_value=None, exc_tb=None, /)\n" +
	"--\n" +
	"\n"

func select_epoll___exit__(ts *ThreadState, self Value, args []Value) Value {
	return_value := NULL
	exc_type := Py_None
	exc_value := Py_None
	exc_tb := Py_None
	nargs := len(args)

	if !_PyArg_CheckPositional(ts, "__exit__", nargs, 0, 3) {
		goto exit
	}
	if nargs < 1 {
		goto skip_optional
	}
	exc_type = args[0]
	if nargs < 2 {
		goto skip_optional
	}
	exc_value = args[1]
	if nargs < 3 {
		goto skip_optional
	}
	exc_tb = args[2]
skip_optional:
	return_value = select_epoll___exit___impl(ts, pyEpoll_Object_CAST(self), exc_type, exc_value, exc_tb)

exit:
	return return_value
}

/* --- Modules/selectmodule.c ------------------------------------------- */

var pyepoll_methods = []PyMethodDef{
	{MlName: "fromfd", MlMeth: methO(select_epoll_fromfd), MlFlags: METH_O | METH_CLASS, MlDoc: select_epoll_fromfd__doc__},
	{MlName: "close", MlMeth: methNoargs(select_epoll_close), MlFlags: METH_NOARGS, MlDoc: select_epoll_close__doc__},
	{MlName: "fileno", MlMeth: methNoargs(select_epoll_fileno), MlFlags: METH_NOARGS, MlDoc: select_epoll_fileno__doc__},
	{MlName: "modify", MlMeth: methFastcallKw(select_epoll_modify), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: select_epoll_modify__doc__},
	{MlName: "register", MlMeth: methFastcallKw(select_epoll_register), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: select_epoll_register__doc__},
	{MlName: "unregister", MlMeth: methFastcallKw(select_epoll_unregister), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: select_epoll_unregister__doc__},
	{MlName: "poll", MlMeth: methFastcallKw(select_epoll_poll), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: select_epoll_poll__doc__},
	{MlName: "__enter__", MlMeth: methNoargs(select_epoll___enter__), MlFlags: METH_NOARGS, MlDoc: select_epoll___enter____doc__},
	{MlName: "__exit__", MlMeth: methFastcall(select_epoll___exit__), MlFlags: METH_FASTCALL, MlDoc: select_epoll___exit____doc__},
}

// pyEpoll_Type is select.epoll (C's pyEpoll_Type_spec; orochi: a static
// type, see selectmodule.go's header).
var pyEpoll_Type TypeObject

// _select_exec_platform is the #ifdef HAVE_EPOLL block of _select_exec.
func _select_exec_platform(ts *ThreadState, m Value, state *_selectstate) int {
	state.pyEpoll_Type = &pyEpoll_Type
	if PyModule_AddType(ts, m, state.pyEpoll_Type) < 0 {
		return -1
	}

	for _, c := range select_epoll_constants {
		if PyModule_AddIntConstant(ts, m, c.name, c.value) < 0 { // ADD_INT
			return -1
		}
	}
	return 0
}

// select_epoll_constants are the constants that _select_exec adds
// (ADD_INT) for epoll, in its order.
var select_epoll_constants = []select_constant{
	{"EPOLLIN", EPOLLIN},
	{"EPOLLOUT", EPOLLOUT},
	{"EPOLLPRI", EPOLLPRI},
	{"EPOLLERR", EPOLLERR},
	{"EPOLLHUP", EPOLLHUP},
	/* Kernel 2.6.17 */
	{"EPOLLRDHUP", EPOLLRDHUP},
	{"EPOLLET", EPOLLET},
	/* Kernel 2.6.2+ */
	{"EPOLLONESHOT", EPOLLONESHOT},
	{"EPOLLEXCLUSIVE", EPOLLEXCLUSIVE},

	{"EPOLLRDNORM", EPOLLRDNORM},
	{"EPOLLRDBAND", EPOLLRDBAND},
	{"EPOLLWRNORM", EPOLLWRNORM},
	{"EPOLLWRBAND", EPOLLWRBAND},
	{"EPOLLMSG", EPOLLMSG},
	/* Kernel 3.5+ */
	{"EPOLLWAKEUP", EPOLLWAKEUP},

	{"EPOLL_CLOEXEC", EPOLL_CLOEXEC},
}

func init() {
	// pyEpoll_Type_slots and pyEpoll_Type_spec. Py_tp_dealloc
	// (pyepoll_dealloc) is pyepoll_cleanup (see the header).
	pyEpoll_Type = TypeObject{
		TpName:      "select.epoll",
		TpBasicsize: 24, // sizeof(pyEpoll_Object)
		TpFlags:     Py_TPFLAGS_DEFAULT,
		TpDoc:       pyepoll_doc,
		TpGetattro:  PyObject_GenericGetAttr,
		TpGetset:    pyepoll_getsetlist,
		TpMethods:   pyepoll_methods,
		TpNew:       select_epoll,
		layout:      layoutOf[pyEpoll_Object](0),
		// The spec sets Py_tp_getattro, so the heap type has the wrapper
		// __getattribute__ in its dict.
		specSlots: true,
	}
	registerStaticType(&pyEpoll_Type)
}

// libc_select is select(2) by the system call pselect6 without a signal
// mask: the number of ready descriptors, or -1 with ts.errno set, which
// leaves the sets as they were. A tv_usec of a second or more counts as
// observed with the C library's; a negative field, or a tv_usec whose
// nanoseconds overflow, is EINVAL. orochi: timeout keeps its value, where
// linux's select stores the time left: the callers know their deadline.
func libc_select(ts *ThreadState, nfds int, readfds, writefds, exceptfds *fd_set, timeout *timeval) int {
	var t unix.Timespec
	var tp *unix.Timespec
	if timeout != nil {
		sec, usec := timeout.tv_sec, timeout.tv_usec
		if sec < 0 || usec < 0 || usec > math.MaxInt64/1000 {
			ts.errno = int(unix.EINVAL)
			return -1
		}
		t.Sec = min(sec, math.MaxInt64-usec/1000000) + usec/1000000
		t.Nsec = usec % 1000000 * 1000
		tp = &t
	}
	n, _, errno := unix.Syscall6(unix.SYS_PSELECT6, uintptr(nfds),
		uintptr(unsafe.Pointer(readfds)), uintptr(unsafe.Pointer(writefds)),
		uintptr(unsafe.Pointer(exceptfds)), uintptr(unsafe.Pointer(tp)), 0)
	if errno != 0 {
		ts.errno = int(errno)
		return -1
	}
	return int(n)
}
