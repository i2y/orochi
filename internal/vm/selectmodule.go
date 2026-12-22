//go:build darwin || linux

// Translates Modules/selectmodule.c and Modules/clinic/selectmodule.c.h of
// CPython 3.14.6: the select module, with select() and poll objects here,
// kqueue and kevent objects (HAVE_KQUEUE) in selectmodule_darwin.go, epoll
// objects (HAVE_EPOLL) in selectmodule_linux.go. Those files also hold
// what the platforms' headers and C libraries give the module: the
// constants and the C library's select.
//
// orochi: how this differs from CPython, and what is left out:
//   - /dev/poll (HAVE_SYS_DEVPOLL_H: select.devpoll and its type) is left
//     out: darwin and linux have no <sys/devpoll.h>. The Windows parts
//     (MS_WINDOWS, SOCKET_ERROR, WSAGetLastError) are left out with
//     Windows: the module is built on darwin and linux only (the build
//     constraint above), as orochi has no sockets on Windows, where
//     CPython's select works on sockets only.
//   - errno is the field errno of the thread state, ts.errno, as in
//     fileutils.go and posixmodule.go: the C library functions (libc_select
//     and poll here, those of selectmodule_darwin.go and
//     selectmodule_linux.go) set it where C's set errno.
//   - Py_BEGIN_ALLOW_THREADS and Py_END_ALLOW_THREADS are
//     PyEval_SaveThread and PyEval_RestoreThread (ceval_gil.go). The
//     critical sections of the Argument Clinic wrappers and of the kqueue
//     tracking disappear.
//   - A signal interrupts the waits of the main thread as EINTR does in C,
//     though Go's runtime takes the signals (signalmodule_eintr.go): before
//     it releases the GIL, a wait takes the interruption (eintr_start), and
//     waits with libc_select_intr, poll_intr, epoll_wait_intr or
//     kevent_intr, which watch the run's interrupt fd too and fail with
//     EINTR when a signal tripped and no descriptor is ready. The code of
//     CPython then handles EINTR.
//   - The types (select.poll, select.epoll, select.kqueue, select.kevent)
//     are static types, shared by all interpreters (registerStaticType), as
//     posix's are (posixmodule.go). CPython 3.14 makes them heap types per
//     module object with PyType_FromModuleAndSpec, which orochi does not
//     have. So their __flags__ lack Py_TPFLAGS_HEAPTYPE, __module__ is not
//     in their __dict__, and they are immutable, where CPython's (without
//     Py_TPFLAGS_IMMUTABLETYPE) take new attributes.
//   - The module state (_selectstate) is one per interpreter, made by the
//     first _select_exec of the interpreter, not one per module object:
//     get_select_state and _selectstate_by_type return it. It also holds
//     the module whose exec made it, where C calls PyType_GetModule
//     (kqueue_tracking_add, kqueue_tracking_remove).
//   - The objects that own a file descriptor (epoll and kqueue objects)
//     keep it in a struct of its own (pyEpoll_fds, kqueue_queue_fds), so
//     that a Go cleanup (runtime.AddCleanup) can close it when the object
//     is collected: orochi has no deallocators, and finalizers are not
//     called (DESIGN.md, "Finalization"). pyepoll_dealloc and
//     kqueue_queue_finalize close the descriptor in C.
//   - fd_set is golang.org/x/sys/unix's FdSet, whose Set, IsSet and Zero
//     are FD_SET, FD_ISSET and FD_ZERO; struct pollfd is its PollFd.
//   - PyObject_DelAttrString(m, "poll") is PyObject_DelAttr with the str.
package vm

import (
	"golang.org/x/sys/unix"
)

/* select - Module containing unix select(2) call.
   Under Unix, the file descriptors are small integers.
   Under Win32, select only exists for sockets, and sockets may
   have any value except INVALID_SOCKET.
*/

// fd_set is <sys/select.h>'s fd_set.
type fd_set = unix.FdSet

// _selectstate is the state of the select module.
type _selectstate struct {
	close               Value
	poll_Type           *TypeObject
	devpoll_Type        *TypeObject
	pyEpoll_Type        *TypeObject
	_selectstate_kqueue // HAVE_KQUEUE: the fields of selectmodule_darwin.go

	// orochi: module is the select module whose exec made the state (see
	// the header).
	module Value
}

// selectStates holds the select state of each interpreter. orochi: see
// the header.
var selectStates = NewInterpSlot[_selectstate]()

// get_select_state returns the state of the select module of the
// interpreter of ts (orochi: see the header), or nil before the module
// is made.
func get_select_state(ts *ThreadState, module Value) *_selectstate {
	return selectStates.Get(ts)
}

// _selectstate_by_type returns the state of the select module that
// defines type_: C's get_select_state(PyType_GetModule(type)). orochi:
// the state of the interpreter of ts (see the header).
func _selectstate_by_type(ts *ThreadState, type_ *TypeObject) *_selectstate {
	return get_select_state(ts, NULL)
}

// set_select_state makes state the state of the select module of the
// interpreter of ts, unless it has one, and returns the one it has.
// orochi: see the header.
func set_select_state(ts *ThreadState, state *_selectstate) *_selectstate {
	if prev := selectStates.Get(ts); prev != nil {
		return prev
	}
	selectStates.Set(ts, state)
	return state
}

/*[clinic input]
module select
class select.poll "pollObject *" "_selectstate_by_type(type)->poll_Type"
class select.devpoll "devpollObject *" "_selectstate_by_type(type)->devpoll_Type"
class select.epoll "pyEpoll_Object *" "_selectstate_by_type(type)->pyEpoll_Type"
class select.kqueue "kqueue_queue_Object *" "_selectstate_by_type(type)->kqueue_queue_Type"
[clinic start generated code]*/

/* list of Python objects and their file descriptor */
type pylist struct {
	obj      Value /* owned reference */
	fd       int   // SOCKET
	sentinel int   /* -1 == sentinel */
}

// reap_obj drops the objects of fd2obj and empties it.
func reap_obj(fd2obj *[FD_SETSIZE + 1]pylist) {
	for i := 0; i < FD_SETSIZE+1 && fd2obj[i].sentinel >= 0; i++ {
		fd2obj[i].obj = NULL
	}
	fd2obj[0].sentinel = -1
}

// returns -1 and sets the Python exception if an error occurred, otherwise
// returns a number >= 0
func seq2set(ts *ThreadState, seq Value, set *fd_set, fd2obj *[FD_SETSIZE + 1]pylist) int {
	max := -1
	var index uint = 0
	var fast_seq Value
	var o Value

	fd2obj[0].obj = NULL /* set list to zero size */
	set.Zero()

	fast_seq = PySequence_Fast(ts, seq, "arguments 1-3 must be sequences")
	if fast_seq.IsNULL() {
		return -1
	}

	// orochi: the items are read again for each index, as C's
	// PySequence_Fast_GET_SIZE and PySequence_Fast_GET_ITEM do: a list's
	// fileno() methods may change it.
	for i := 0; i < len(PySequence_Fast_ITEMS(fast_seq)); i++ {
		var v int // SOCKET

		/* any intervening fileno() calls could decr this refcnt */
		if o = PySequence_Fast_ITEMS(fast_seq)[i]; o.IsNULL() {
			goto finally
		}

		v = PyObject_AsFileDescriptor(ts, o)
		if v == -1 {
			goto finally
		}

		/* !_MSC_VER */
		if !_PyIsSelectable_fd(v) {
			PyErr_SetString(ts, PyExc_ValueError,
				"filedescriptor out of range in select()")
			goto finally
		}
		if v > max {
			max = v
		}
		set.Set(v)

		/* add object and its file descriptor to the list */
		if index >= FD_SETSIZE {
			PyErr_SetString(ts, PyExc_ValueError,
				"too many file descriptors in select()")
			goto finally
		}
		// orochi: a descriptor of the code, held until select returns
		// (sandbox_fds.go, select_fds_done).
		if !sandboxFdUse(ts, v) {
			goto finally
		}
		fd2obj[index].obj = o
		fd2obj[index].fd = v
		fd2obj[index].sentinel = 0
		index++
		fd2obj[index].sentinel = -1
	}
	return max + 1

finally:
	return -1
}

// returns NULL and sets the Python exception if an error occurred
func set2list(ts *ThreadState, set *fd_set, fd2obj *[FD_SETSIZE + 1]pylist) Value {
	var i, j, count int
	var list *ListObject
	var o Value
	var fd int // SOCKET

	for j = 0; fd2obj[j].sentinel >= 0; j++ {
		if set.IsSet(fd2obj[j].fd) {
			count++
		}
	}
	list = PyList_New(count)

	i = 0
	for j = 0; fd2obj[j].sentinel >= 0; j++ {
		fd = fd2obj[j].fd
		if set.IsSet(fd) {
			o = fd2obj[j].obj
			fd2obj[j].obj = NULL
			/* transfer ownership */
			if PyList_SetItem(ts, list.value(), i, o) < 0 {
				goto finally
			}

			i++
		}
	}
	return list.value()
finally:
	return NULL
}

/*[clinic input]
select.select

    rlist: object
    wlist: object
    xlist: object
    timeout as timeout_obj: object = None
    /

Wait until one or more file descriptors are ready for some kind of I/O.
[clinic start generated code]*/

func select_select_impl(ts *ThreadState, module Value, rlist Value, wlist Value,
	xlist Value, timeout_obj Value) Value {
	/* XXX: All this should probably be implemented as follows:
	 * - find the highest descriptor we're interested in
	 * - add one
	 * - that's the size
	 * See: Stevens, APitUE, $12.5.1
	 */
	var rfd2obj [FD_SETSIZE + 1]pylist
	var wfd2obj [FD_SETSIZE + 1]pylist
	var efd2obj [FD_SETSIZE + 1]pylist
	rfd2obj[0].sentinel = -1
	wfd2obj[0].sentinel = -1
	efd2obj[0].sentinel = -1
	if ts.interp.sandbox != nil {
		return select_sandboxed(ts, rlist, wlist, xlist, timeout_obj, &rfd2obj, &wfd2obj, &efd2obj)
	}
	return select_lists(ts, rlist, wlist, xlist, timeout_obj, &rfd2obj, &wfd2obj, &efd2obj)
}

// select_sandboxed is select_lists in a sandbox. orochi: the holds of seq2set
// end in a deferred call, as the thread can end in the wait or in a fileno
// method (runtime_end.go). When select_lists returns, the lists are empty.
func select_sandboxed(ts *ThreadState, rlist, wlist, xlist, timeout_obj Value,
	rfd2obj, wfd2obj, efd2obj *[FD_SETSIZE + 1]pylist) Value {
	defer func() {
		select_fds_done(ts, rfd2obj)
		select_fds_done(ts, wfd2obj)
		select_fds_done(ts, efd2obj)
	}()
	return select_lists(ts, rlist, wlist, xlist, timeout_obj, rfd2obj, wfd2obj, efd2obj)
}

// select_lists is the rest of select_select_impl. (Its lists are not
// variables that a deferred function uses: Go clears those twice, 73 KB.)
func select_lists(ts *ThreadState, rlist, wlist, xlist, timeout_obj Value,
	rfd2obj, wfd2obj, efd2obj *[FD_SETSIZE + 1]pylist) Value {
	ret := NULL
	var ifdset, ofdset, efdset fd_set
	var tv timeval
	var tvp *timeval
	var imax, omax, emax, max int
	var n int
	var timeout, deadline PyTime_t = 0, 0

	if Is(timeout_obj, Py_None) {
		tvp = nil
	} else {
		if _PyTime_FromSecondsObject(ts, &timeout, timeout_obj,
			_PyTime_ROUND_TIMEOUT) < 0 {
			if PyErr_ExceptionMatches(ts, PyExc_TypeError) {
				PyErr_SetString(ts, PyExc_TypeError,
					"timeout must be a float or None")
			}
			return NULL
		}

		if _PyTime_AsTimeval(ts, timeout, &tv, _PyTime_ROUND_TIMEOUT) == -1 {
			return NULL
		}
		if tv.tv_sec < 0 {
			PyErr_SetString(ts, PyExc_ValueError, "timeout must be non-negative")
			return NULL
		}
		tvp = &tv
	}

	/* Convert iterables to fd_sets, and get maximum fd number
	 * propagates the Python exception set in seq2set()
	 */
	if imax = seq2set(ts, rlist, &ifdset, rfd2obj); imax < 0 {
		goto finally
	}
	if omax = seq2set(ts, wlist, &ofdset, wfd2obj); omax < 0 {
		goto finally
	}
	if emax = seq2set(ts, xlist, &efdset, efd2obj); emax < 0 {
		goto finally
	}

	max = imax
	if omax > max {
		max = omax
	}
	if emax > max {
		max = emax
	}

	if tvp != nil {
		deadline = _PyDeadline_Init(timeout)
	}

	for {
		var ip, op, ep *fd_set
		if imax != 0 {
			ip = &ifdset
		}
		if omax != 0 {
			op = &ofdset
		}
		if emax != 0 {
			ep = &efdset
		}
		// orochi: a signal interrupts the wait (signalmodule_eintr.go).
		e := eintr_start(ts)
		_save := PyEval_SaveThread(ts)
		ts.errno = 0
		n = libc_select_intr(ts, e,
			max,
			ip,
			op,
			ep,
			tvp)
		PyEval_RestoreThread(_save)

		if ts.errno != EINTR {
			break
		}

		/* select() was interrupted by a signal */
		if PyErr_CheckSignals(ts) != 0 {
			goto finally
		}

		if tvp != nil {
			timeout = _PyDeadline_Get(deadline)
			if timeout < 0 {
				/* bpo-35310: lists were unmodified -- clear them explicitly */
				ifdset.Zero()
				ofdset.Zero()
				efdset.Zero()
				n = 0
				break
			}
			_PyTime_AsTimeval_clamp(timeout, &tv, _PyTime_ROUND_CEILING)
			/* retry select() with the recomputed timeout */
		}
	}

	if n < 0 {
		PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
	} else {
		/* any of these three calls can raise an exception.  it's more
		   convenient to test for this after all three calls... but
		   is that acceptable?
		*/
		rlist = set2list(ts, &ifdset, rfd2obj)
		wlist = set2list(ts, &ofdset, wfd2obj)
		xlist = set2list(ts, &efdset, efd2obj)
		if PyErr_Occurred(ts) != nil {
			ret = NULL
		} else {
			ret = PyTuple_Pack(rlist, wlist, xlist)
		}
	}

finally:
	select_fds_done(ts, rfd2obj)
	select_fds_done(ts, wfd2obj)
	select_fds_done(ts, efd2obj)
	reap_obj(rfd2obj)
	reap_obj(wfd2obj)
	reap_obj(efd2obj)
	return ret
}

// select_fds_done ends the holds of seq2set on the descriptors of fd2obj
// in a sandbox (sandbox_fds.go).
func select_fds_done(ts *ThreadState, fd2obj *[FD_SETSIZE + 1]pylist) {
	if ts.interp.sandbox == nil {
		return
	}
	for i := 0; i < FD_SETSIZE+1 && fd2obj[i].sentinel >= 0; i++ {
		sandboxFdDone(ts, fd2obj[i].fd)
	}
}

/*
 * poll() support
 */

// pollObject is a polling object of poll().
type pollObject struct {
	Object
	dict         Value
	ufd_uptodate int
	ufd_len      int
	ufds         []unix.PollFd // struct pollfd *
	poll_running int
}

func pollObject_CAST(op Value) *pollObject { return cast[pollObject](op.O) }

// poll is the C library's poll: the number of descriptors of fds with
// events, or -1 with ts.errno set. orochi: golang.org/x/sys/unix's Poll,
// which calls the C library's poll on darwin and makes the system call
// ppoll on linux, with the timeout as a timespec and no signal mask, as
// glibc's poll does where there is no system call poll (arm64); on x86-64
// glibc makes the system call poll, whose results are the same.
func poll(ts *ThreadState, fds []unix.PollFd, timeout int) int {
	n, err := unix.Poll(fds, timeout)
	if err != nil {
		ts.errno = posix_errno(err)
		return -1
	}
	return n
}

/* Update the malloc'ed array of pollfds to match the dictionary
   contained within a pollObject.  Return 1 on success, 0 on an error.
*/

func update_ufd_array(ts *ThreadState, self *pollObject) int {
	var i, pos int
	var key, value Value

	self.ufd_len = PyDict_GET_SIZE(asDict(self.dict))
	self.ufds = make([]unix.PollFd, self.ufd_len) // PyMem_RESIZE

	i, pos = 0, 0
	for PyDict_Next(self.dict, &pos, &key, &value) {
		/* Never overflow */
		self.ufds[i].Fd = int32(PyLong_AsLong(ts, key))
		self.ufds[i].Events = int16(uint16(PyLong_AsLong(ts, value)))
		i++
	}
	self.ufd_uptodate = 1
	return 1
}

/*[clinic input]
@critical_section
select.poll.register

    fd: fildes
      either an integer, or an object with a fileno() method returning an int
    eventmask: unsigned_short(c_default="POLLIN | POLLPRI | POLLOUT") = select.POLLIN | select.POLLPRI | select.POLLOUT
      an optional bitmask describing the type of events to check for
    /

Register a file descriptor with the polling object.
[clinic start generated code]*/

func select_poll_register_impl(ts *ThreadState, self *pollObject, fd int, eventmask uint16) Value {
	var key, value Value
	var err int

	/* Add entry to the internal dictionary: the key is the
	   file descriptor, and the value is the event mask. */
	key = PyLong_FromLong(int64(fd))
	value = PyLong_FromLong(int64(eventmask))
	err = PyDict_SetItem(ts, self.dict, key, value)
	if err < 0 {
		return NULL
	}

	self.ufd_uptodate = 0

	return Py_None
}

/*[clinic input]
@critical_section
select.poll.modify

    fd: fildes
      either an integer, or an object with a fileno() method returning
      an int
    eventmask: unsigned_short
      a bitmask describing the type of events to check for
    /

Modify an already registered file descriptor.
[clinic start generated code]*/

func select_poll_modify_impl(ts *ThreadState, self *pollObject, fd int, eventmask uint16) Value {
	var key, value Value
	var err int

	/* Modify registered fd */
	key = PyLong_FromLong(int64(fd))
	err = PyDict_Contains(ts, self.dict, key)
	if err < 0 {
		return NULL
	}
	if err == 0 {
		ts.errno = ENOENT
		PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
		return NULL
	}
	value = PyLong_FromLong(int64(eventmask))
	err = PyDict_SetItem(ts, self.dict, key, value)
	if err < 0 {
		return NULL
	}

	self.ufd_uptodate = 0

	return Py_None
}

/*[clinic input]
@critical_section
select.poll.unregister

    fd: fildes
    /

Remove a file descriptor being tracked by the polling object.
[clinic start generated code]*/

func select_poll_unregister_impl(ts *ThreadState, self *pollObject, fd int) Value {
	var key Value

	/* Check whether the fd is already in the array */
	key = PyLong_FromLong(int64(fd))

	if PyDict_DelItem(ts, self.dict, key) == -1 {
		/* This will simply raise the KeyError set by PyDict_DelItem
		   if the file descriptor isn't registered. */
		return NULL
	}

	self.ufd_uptodate = 0

	return Py_None
}

/*[clinic input]
@critical_section
select.poll.poll

    timeout as timeout_obj: object = None
      The maximum time to wait in milliseconds, or else None (or a negative
      value) to wait indefinitely.
    /

Polls the set of registered file descriptors.

Returns a list containing any descriptors that have events or errors
to report, as a list of (fd, event) 2-tuples.
[clinic start generated code]*/

func select_poll_poll_impl(ts *ThreadState, self *pollObject, timeout_obj Value) Value {
	var result_list *ListObject
	var poll_result, i, j int
	var value *TupleObject
	var num Value
	var timeout, ms, deadline PyTime_t = -1, -1, 0
	async_err := 0

	if !Is(timeout_obj, Py_None) {
		if _PyTime_FromMillisecondsObject(ts, &timeout, timeout_obj,
			_PyTime_ROUND_TIMEOUT) < 0 {
			if PyErr_ExceptionMatches(ts, PyExc_TypeError) {
				PyErr_SetString(ts, PyExc_TypeError,
					"timeout must be an integer or None")
			}
			return NULL
		}

		ms = _PyTime_AsMilliseconds(timeout, _PyTime_ROUND_TIMEOUT)
		if ms < INT_MIN || ms > INT_MAX {
			PyErr_SetString(ts, PyExc_OverflowError, "timeout is too large")
			return NULL
		}

		if timeout >= 0 {
			deadline = _PyDeadline_Init(timeout)
		}
	}

	/* On some OSes, typically BSD-based ones, the timeout parameter of the
	   poll() syscall, when negative, must be exactly INFTIM, where defined,
	   or -1. See issue 31334. */
	if ms < 0 {
		ms = INFTIM
	}

	/* Avoid concurrent poll() invocation, issue 8865 */
	if self.poll_running != 0 {
		PyErr_SetString(ts, PyExc_RuntimeError,
			"concurrent poll() invocation")
		return NULL
	}

	/* Ensure the ufd array is up to date */
	if self.ufd_uptodate == 0 {
		if update_ufd_array(ts, self) == 0 {
			return NULL
		}
	}

	self.poll_running = 1

	/* call poll() */
	async_err = 0
	for {
		// orochi: a signal interrupts the wait (signalmodule_eintr.go).
		e := eintr_start(ts)
		_save := PyEval_SaveThread(ts)
		ts.errno = 0
		if ts.interp.sandbox != nil {
			// orochi: sandbox_fds.go.
			poll_result = sandbox_poll(ts, e, self.ufds[:self.ufd_len], int(ms))
		} else {
			poll_result = poll_intr(ts, e, self.ufds[:self.ufd_len], int(ms))
		}
		PyEval_RestoreThread(_save)

		if ts.errno != EINTR {
			break
		}

		/* poll() was interrupted by a signal */
		if PyErr_CheckSignals(ts) != 0 {
			async_err = 1
			break
		}

		if timeout >= 0 {
			timeout = _PyDeadline_Get(deadline)
			if timeout < 0 {
				poll_result = 0
				break
			}
			ms = _PyTime_AsMilliseconds(timeout, _PyTime_ROUND_CEILING)
			/* retry poll() with the recomputed timeout */
		}
	}

	self.poll_running = 0

	if poll_result < 0 {
		if async_err == 0 {
			PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
		}
		return NULL
	}

	/* build the result list */

	result_list = PyList_New(poll_result)

	for i, j = 0, 0; j < poll_result; j++ {
		/* skip to the next fired descriptor */
		for self.ufds[i].Revents == 0 {
			i++
		}
		/* if we hit a NULL return, set value to NULL
		   and break out of loop; code at end will
		   clean up result_list */
		value = PyTuple_New(2)
		num = PyLong_FromLong(int64(self.ufds[i].Fd))
		PyTuple_SET_ITEM(value, 0, num)

		/* The &0xffff is a workaround for AIX.  'revents'
		   is a 16-bit short, and IBM assigned POLLNVAL
		   to be 0x8000, so the conversion to int results
		   in a negative number. See SF bug #923315. */
		num = PyLong_FromLong(int64(self.ufds[i].Revents) & 0xffff)
		PyTuple_SET_ITEM(value, 1, num)
		PyList_SET_ITEM(result_list, j, value.value())
		i++
	}
	return result_list.value()
}

// newPollObject makes a polling object.
func newPollObject(ts *ThreadState, module Value) *pollObject {
	var self *pollObject
	self = &pollObject{Object: Object{ObType: get_select_state(ts, module).poll_Type}} // PyObject_New
	/* ufd_uptodate is a Boolean, denoting whether the
	   array pointed to by ufds matches the contents of the dictionary. */
	self.ufd_uptodate = 0
	self.ufds = nil
	self.poll_running = 0
	self.dict = PyDict_New()
	return self
}

/*[clinic input]
select.poll

Returns a polling object.

This object supports registering and unregistering file descriptors, and
then polling them for I/O events.
[clinic start generated code]*/

func select_poll_impl(ts *ThreadState, module Value) Value {
	return valueOf(newPollObject(ts, module))
}

/* ************************************************************************ */

/* --- Modules/clinic/selectmodule.c.h ---------------------------------- */

const select_select__doc__ = "select($module, rlist, wlist, xlist, timeout=None, /)\n" +
	"--\n" +
	"\n" +
	"Wait until one or more file descriptors are ready for some kind of I/O.\n" +
	"\n" +
	"The first three arguments are iterables of file descriptors to be waited\n" +
	"for:\n" +
	"rlist -- wait until ready for reading\n" +
	"wlist -- wait until ready for writing\n" +
	"xlist -- wait for an \"exceptional condition\"\n" +
	"If only one kind of condition is required, pass [] for the other lists.\n" +
	"\n" +
	"A file descriptor is either a socket or file object, or a small integer\n" +
	"gotten from a fileno() method call on one of those.\n" +
	"\n" +
	"The optional 4th argument specifies a timeout in seconds; it may be\n" +
	"a floating-point number to specify fractions of seconds.  If it is absent\n" +
	"or None, the call will never time out.\n" +
	"\n" +
	"The return value is a tuple of three lists corresponding to the first\n" +
	"three arguments; each contains the subset of the corresponding file\n" +
	"descriptors that are ready.\n" +
	"\n" +
	"*** IMPORTANT NOTICE ***\n" +
	"On Windows, only sockets are supported; on Unix, all file\n" +
	"descriptors can be used."

// select_select is the clinic wrapper of select.select.
func select_select(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	var rlist Value
	var wlist Value
	var xlist Value
	timeout_obj := Py_None
	nargs := len(args)

	if !_PyArg_CheckPositional(ts, "select", nargs, 3, 4) {
		goto exit
	}
	rlist = args[0]
	wlist = args[1]
	xlist = args[2]
	if nargs < 4 {
		goto skip_optional
	}
	timeout_obj = args[3]
skip_optional:
	return_value = select_select_impl(ts, module, rlist, wlist, xlist, timeout_obj)

exit:
	return return_value
}

const select_poll_register__doc__ = "register($self, fd,\n" +
	"         eventmask=select.POLLIN | select.POLLPRI | select.POLLOUT, /)\n" +
	"--\n" +
	"\n" +
	"Register a file descriptor with the polling object.\n" +
	"\n" +
	"  fd\n" +
	"    either an integer, or an object with a fileno() method returning an int\n" +
	"  eventmask\n" +
	"    an optional bitmask describing the type of events to check for"

// select_poll_register is the clinic wrapper of select.poll.register.
func select_poll_register(ts *ThreadState, self Value, args []Value) Value {
	return_value := NULL
	var fd int
	var eventmask uint16 = POLLIN | POLLPRI | POLLOUT
	nargs := len(args)

	if !_PyArg_CheckPositional(ts, "register", nargs, 1, 2) {
		goto exit
	}
	fd = PyObject_AsFileDescriptor(ts, args[0])
	if fd < 0 {
		goto exit
	}
	if nargs < 2 {
		goto skip_optional
	}
	if _PyLong_UnsignedShort_Converter(ts, args[1], &eventmask) == 0 {
		goto exit
	}
skip_optional:
	return_value = select_poll_register_impl(ts, pollObject_CAST(self), fd, eventmask)

exit:
	return return_value
}

const select_poll_modify__doc__ = "modify($self, fd, eventmask, /)\n" +
	"--\n" +
	"\n" +
	"Modify an already registered file descriptor.\n" +
	"\n" +
	"  fd\n" +
	"    either an integer, or an object with a fileno() method returning\n" +
	"    an int\n" +
	"  eventmask\n" +
	"    a bitmask describing the type of events to check for"

// select_poll_modify is the clinic wrapper of select.poll.modify.
func select_poll_modify(ts *ThreadState, self Value, args []Value) Value {
	return_value := NULL
	var fd int
	var eventmask uint16
	nargs := len(args)

	if !_PyArg_CheckPositional(ts, "modify", nargs, 2, 2) {
		goto exit
	}
	fd = PyObject_AsFileDescriptor(ts, args[0])
	if fd < 0 {
		goto exit
	}
	if _PyLong_UnsignedShort_Converter(ts, args[1], &eventmask) == 0 {
		goto exit
	}
	return_value = select_poll_modify_impl(ts, pollObject_CAST(self), fd, eventmask)

exit:
	return return_value
}

const select_poll_unregister__doc__ = "unregister($self, fd, /)\n" +
	"--\n" +
	"\n" +
	"Remove a file descriptor being tracked by the polling object."

// select_poll_unregister is the clinic wrapper of select.poll.unregister.
func select_poll_unregister(ts *ThreadState, self Value, arg Value) Value {
	return_value := NULL
	var fd int

	fd = PyObject_AsFileDescriptor(ts, arg)
	if fd < 0 {
		goto exit
	}
	return_value = select_poll_unregister_impl(ts, pollObject_CAST(self), fd)

exit:
	return return_value
}

const select_poll_poll__doc__ = "poll($self, timeout=None, /)\n" +
	"--\n" +
	"\n" +
	"Polls the set of registered file descriptors.\n" +
	"\n" +
	"  timeout\n" +
	"    The maximum time to wait in milliseconds, or else None (or a negative\n" +
	"    value) to wait indefinitely.\n" +
	"\n" +
	"Returns a list containing any descriptors that have events or errors\n" +
	"to report, as a list of (fd, event) 2-tuples."

// select_poll_poll is the clinic wrapper of select.poll.poll.
func select_poll_poll(ts *ThreadState, self Value, args []Value) Value {
	return_value := NULL
	timeout_obj := Py_None
	nargs := len(args)

	if !_PyArg_CheckPositional(ts, "poll", nargs, 0, 1) {
		goto exit
	}
	if nargs < 1 {
		goto skip_optional
	}
	timeout_obj = args[0]
skip_optional:
	return_value = select_poll_poll_impl(ts, pollObject_CAST(self), timeout_obj)

exit:
	return return_value
}

const select_poll__doc__ = "poll($module, /)\n" +
	"--\n" +
	"\n" +
	"Returns a polling object.\n" +
	"\n" +
	"This object supports registering and unregistering file descriptors, and\n" +
	"then polling them for I/O events."

// select_poll is the clinic wrapper of select.poll.
func select_poll(ts *ThreadState, module Value) Value {
	return select_poll_impl(ts, module)
}

/* --- Modules/selectmodule.c ------------------------------------------- */

var poll_methods = []PyMethodDef{
	{MlName: "register", MlMeth: methFastcall(select_poll_register), MlFlags: METH_FASTCALL, MlDoc: select_poll_register__doc__},
	{MlName: "modify", MlMeth: methFastcall(select_poll_modify), MlFlags: METH_FASTCALL, MlDoc: select_poll_modify__doc__},
	{MlName: "unregister", MlMeth: methO(select_poll_unregister), MlFlags: METH_O, MlDoc: select_poll_unregister__doc__},
	{MlName: "poll", MlMeth: methFastcall(select_poll_poll), MlFlags: METH_FASTCALL, MlDoc: select_poll_poll__doc__},
}

// poll_Type is select.poll, the type of polling objects (C's
// poll_Type_spec; orochi: a static type, see the header).
var poll_Type TypeObject

/* ************************************************************************ */

var select_methods = []PyMethodDef{
	{MlName: "select", MlMeth: methFastcall(select_select), MlFlags: METH_FASTCALL, MlDoc: select_select__doc__},
	{MlName: "poll", MlMeth: methNoargs(select_poll), MlFlags: METH_NOARGS, MlDoc: select_poll__doc__},
}

const select_module_doc = "This module supports asynchronous I/O on multiple file descriptors.\n" +
	"\n" +
	"*** IMPORTANT NOTICE ***\n" +
	"On Windows, only sockets are supported; on Unix, all file descriptors."

// _select_exec is the Py_mod_exec slot of the select module. orochi:
// __APPLE__'s check of poll is select_poll_is_broken, and the #ifdef
// blocks of HAVE_EPOLL (linux) and HAVE_KQUEUE (darwin) are
// _select_exec_platform, of selectmodule_linux.go and
// selectmodule_darwin.go.
func _select_exec(ts *ThreadState, m Value) int {
	state := set_select_state(ts, &_selectstate{module: m})

	state.close = PyUnicode_InternFromString(ts, "close").value()
	if PyModule_AddObjectRef(ts, m, "error", typeValue(PyExc_OSError)) < 0 {
		return -1
	}

	// ADD_INT(PIPE_BUF): HAVE_BROKEN_PIPE_BUF is not defined.
	if PyModule_AddIntConstant(ts, m, "PIPE_BUF", PIPE_BUF) < 0 {
		return -1
	}

	// HAVE_POLL, and HAVE_BROKEN_POLL is not defined.
	if select_poll_is_broken() { // __APPLE__: select_have_broken_poll()
		if PyObject_DelAttr(ts, m, PyUnicode_FromString("poll")) == -1 {
			PyErr_Clear(ts)
		}
	} else {
		state.poll_Type = &poll_Type

		for _, c := range select_poll_constants {
			if PyModule_AddIntConstant(ts, m, c.name, c.value) < 0 {
				return -1
			}
		}
	}

	// HAVE_SYS_DEVPOLL_H is not defined.

	if _select_exec_platform(ts, m, state) < 0 {
		return -1
	}

	return 0
}

// select_constant is a constant of the select module (ADD_INT,
// ADD_INT_CONST).
type select_constant struct {
	name  string
	value int64
}

// selectmodule is the definition of the select module.
var selectmodule = PyModuleDef{
	MName:    "select",
	MDoc:     select_module_doc,
	MMethods: select_methods,
	MExec:    _select_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit_select makes the select module.
func PyInit_select(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &selectmodule)
}

func init() {
	// poll_Type_slots and poll_Type_spec. Py_tp_dealloc (poll_dealloc)
	// only frees memory.
	poll_Type = TypeObject{
		TpName:      "select.poll",
		TpBasicsize: 48, // sizeof(pollObject)
		TpMethods:   poll_methods,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_DISALLOW_INSTANTIATION,
		layout:      layoutOf[pollObject](0),
	}
	registerStaticType(&poll_Type)

	PyImport_AppendInittab("select", PyInit_select)
}

// sandbox_poll is poll_intr for the code of a sandbox (sandbox_fds.go): a
// number that is not the code's is not polled and has the event POLLNVAL,
// as the kernel reports a descriptor that is not open (and poll then does
// not wait); the code's descriptors are held during the wait.
func sandbox_poll(ts *ThreadState, e eintr, fds []unix.PollFd, timeout int) int {
	sb := ts.interp.sandbox
	var held, bad []int
	numbers := make([]int32, len(fds))
	for i := range fds {
		numbers[i] = fds[i].Fd
		fds[i].Revents = 0
		if fds[i].Fd < 0 {
			continue // poll ignores a negative number
		}
		if sb.fds.use(int(fds[i].Fd)) {
			held = append(held, int(fds[i].Fd))
		} else {
			bad = append(bad, i)
			fds[i].Fd = -1
		}
	}
	if len(bad) > 0 {
		timeout = 0
	}
	n := poll_intr(ts, e, fds, timeout)
	for _, fd := range held {
		sb.fds.done(fd)
	}
	for i := range fds {
		fds[i].Fd = numbers[i]
	}
	if n < 0 {
		return n
	}
	for _, i := range bad {
		fds[i].Revents = unix.POLLNVAL
		n++
	}
	return n
}
