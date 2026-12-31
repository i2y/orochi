// The darwin parts of selectmodule.go: the kqueue and kevent objects
// (HAVE_KQUEUE) and the check of poll (__APPLE__) of Modules/selectmodule.c
// and Modules/clinic/selectmodule.c.h of CPython 3.15.3; the constants
// that _select_exec adds, from the headers of darwin (<sys/syslimits.h>,
// <poll.h>, <sys/event.h> of the macOS SDK); and the C library's select
// kevent and kevent64, called through trampolines (selectmodule_darwin.s),
// as golang.org/x/sys/unix calls the C library. select is
// select$DARWIN_EXTSN, which CPython calls, as it is built with
// _DARWIN_C_SOURCE.
//
// orochi: how this differs from CPython:
//   - struct kevent is struct_kevent, whose udata is an integer, as Go's
//     collector must not see the integers that udata holds as pointers.
//   - A kqueue object calls kevent64 where C calls kevent: only that can look
//     at a queue without a wait. A kevent with a timeout of zero puts the
//     thread to sleep for a moment (15 us) when the queue is empty, and an
//     event loop makes that call at each turn that has something to do. The
//     kernel lets a queue be used with one of the two only, the one that came
//     first, and refuses the other (EINVAL). So an object goes over to the
//     other one when its own is refused, and that of fromfd, whose queue
//     belongs to somebody else, begins with kevent.
//   - The kqueue control fd of a kqueue object is in a kqueue_queue_fds of
//     its own, which a Go cleanup closes when the object is collected
//     (selectmodule.go's header), and which the list of the kqueue objects
//     with an open fd (kqueue_open_list) holds, so that the list does not
//     keep the objects alive; C's list holds borrowed references, and
//     kqueue_queue_finalize removes the object. A mutex of the state
//     guards the list, which the cleanups change from another goroutine;
//     the critical sections of the module (kqueue_tracking_add,
//     kqueue_tracking_remove) are otherwise left out, as in CPython's
//     builds with the GIL.
//   - The members of kevent objects are PyMember_GetOne and
//     PyMember_SetOne (Python/structmember.c) for their types, over the
//     fields of struct_kevent (kqueue_event_member_*).
//   - The failures of newKqueue_Object that drop the new object
//     (Py_DECREF(self)) call kqueue_queue_finalize, which its deallocation
//     calls in C.
//   - Py_BuildValue("{sO}", ...) builds the dict itself.
//   - kqueue_tracking_after_fork is registered with posix.register_at_fork
//     but never called: orochi does not fork (posixmodule.go).

package vm

import (
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// PIPE_BUF is <sys/syslimits.h>'s: the number of bytes that a write to a
// pipe writes atomically.
const PIPE_BUF = 512

// INFTIM is <poll.h>'s: an infinite timeout of poll().
const INFTIM = -1

// HAVE_PPOLL: macOS has no ppoll(2); select.poll.poll keeps the poll path.
const HAVE_PPOLL = false

// poll_time is poll with the timeout in nanoseconds, rounded up to the
// milliseconds of poll, negative for none.
func poll_time(ts *ThreadState, fds []unix.PollFd, timeout PyTime_t) int {
	if timeout < 0 {
		return poll(ts, fds, INFTIM)
	}
	return poll(ts, fds, int(min(_PyTime_AsMilliseconds(timeout, _PyTime_ROUND_CEILING), INT_MAX)))
}

// The macros of <poll.h>.
const (
	POLLIN     = 0x0001 /* any readable data available */
	POLLPRI    = 0x0002 /* OOB/Urgent readable data */
	POLLOUT    = 0x0004 /* file descriptor is writeable */
	POLLRDNORM = 0x0040 /* non-OOB/URG data available */
	POLLWRNORM = POLLOUT
	POLLRDBAND = 0x0080 /* OOB/Urgent readable data */
	POLLWRBAND = 0x0100 /* OOB/Urgent data can be written */
	POLLERR    = 0x0008 /* some poll error occurred */
	POLLHUP    = 0x0010 /* file descriptor was "hung up" */
	POLLNVAL   = 0x0020 /* requested events "invalid" */
)

// select_poll_constants are the constants of <poll.h> that _select_exec
// adds (ADD_INT), in its order: darwin has no POLLMSG and no POLLRDHUP.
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
}

// The macros of <sys/event.h>.
const (
	EVFILT_READ   = -1
	EVFILT_WRITE  = -2
	EVFILT_AIO    = -3 /* attached to aio requests */
	EVFILT_VNODE  = -4 /* attached to vnodes */
	EVFILT_PROC   = -5 /* attached to struct proc */
	EVFILT_SIGNAL = -6 /* attached to struct proc */
	EVFILT_TIMER  = -7 /* timers */

	/* actions */
	EV_ADD     = 0x0001 /* add event to kq (implies enable) */
	EV_DELETE  = 0x0002 /* delete event from kq */
	EV_ENABLE  = 0x0004 /* enable event */
	EV_DISABLE = 0x0008 /* disable event (not reported) */

	/* flags */
	EV_ONESHOT = 0x0010 /* only report one occurrence */
	EV_CLEAR   = 0x0020 /* clear event state after reporting */

	EV_SYSFLAGS = 0xF000 /* reserved by system */
	EV_FLAG1    = 0x2000 /* filter-specific flag */

	/* returned values */
	EV_EOF   = 0x8000 /* EOF detected */
	EV_ERROR = 0x4000 /* error, data contains errno */

	NOTE_LOWAT = 0x00000001 /* low water mark */

	NOTE_DELETE = 0x00000001 /* vnode was removed */
	NOTE_WRITE  = 0x00000002 /* data contents changed */
	NOTE_EXTEND = 0x00000004 /* size increased */
	NOTE_ATTRIB = 0x00000008 /* attributes changed */
	NOTE_LINK   = 0x00000010 /* link count changed */
	NOTE_RENAME = 0x00000020 /* vnode was renamed */
	NOTE_REVOKE = 0x00000040 /* vnode access was revoked */

	NOTE_EXIT      = 0x80000000         /* process exited */
	NOTE_FORK      = 0x40000000         /* process forked */
	NOTE_EXEC      = 0x20000000         /* process exec'd */
	NOTE_PDATAMASK = 0x000fffff         /* mask for signal & exit status */
	NOTE_PCTRLMASK = ^int32(0x000fffff) // (~NOTE_PDATAMASK), an int

	NOTE_TRACK    = 0x00000001 /* follow across forks */
	NOTE_TRACKERR = 0x00000002 /* could not track child */
	NOTE_CHILD    = 0x00000004 /* am a child process */
)

// struct_kevent is <sys/event.h>'s struct kevent64_s: struct kevent, and ext.
// orochi: udata, a void * in C, is an integer (see the header).
type struct_kevent struct {
	ident  uint64    /* identifier for this event */
	filter int16     /* filter for event */
	flags  uint16    /* general flags */
	fflags uint32    /* filter-specific flags */
	data   int64     /* filter-specific data */
	udata  uint64    /* opaque user data identifier */
	ext    [2]uint64 /* filter-specific extensions */
}

// struct_kevent32 is <sys/event.h>'s struct kevent.
type struct_kevent32 struct {
	ident  uint64
	filter int16
	flags  uint16
	fflags uint32
	data   int64
	udata  uint64
}

// KEVENT_FLAG_IMMEDIATE is <sys/event.h>'s flag of kevent64: an immediate timeout.
const KEVENT_FLAG_IMMEDIATE = 0x000001

// EV_SET is <sys/event.h>'s EV_SET.
func EV_SET(kevp *struct_kevent, a uint64, b int16, c uint16, d uint32, e int64, f uint64) {
	kevp.ident = a
	kevp.filter = b
	kevp.flags = c
	kevp.fflags = d
	kevp.data = e
	kevp.udata = f
}

// The C library functions called through trampolines
// (selectmodule_darwin.s), with posix_syscall6 (posixmodule_darwin.go) and
// select_syscall9.

//go:linkname select_syscall9 syscall.syscall9
func select_syscall9(fn, a1, a2, a3, a4, a5, a6, a7, a8, a9 uintptr) (r1, r2 uintptr, err syscall.Errno)

var select_select_trampoline_addr uintptr

//go:cgo_import_dynamic select_libc_select select$DARWIN_EXTSN "/usr/lib/libSystem.B.dylib"

var select_kevent_trampoline_addr uintptr

//go:cgo_import_dynamic select_libc_kevent kevent "/usr/lib/libSystem.B.dylib"

var select_kevent64_trampoline_addr uintptr

//go:cgo_import_dynamic select_libc_kevent64 kevent64 "/usr/lib/libSystem.B.dylib"

// libc_select is the C library's select: the number of ready descriptors,
// or -1 with ts.errno set. orochi: timeout, a struct timeval of pytime.go,
// is passed as darwin's, whose tv_usec is an int.
func libc_select(ts *ThreadState, nfds int, readfds, writefds, exceptfds *fd_set, timeout *timeval) int {
	var tv unix.Timeval
	var tvp *unix.Timeval
	if timeout != nil {
		tv.Sec = timeout.tv_sec
		tv.Usec = int32(timeout.tv_usec)
		tvp = &tv
	}
	r1, _, errno := posix_syscall6(select_select_trampoline_addr, uintptr(nfds),
		uintptr(unsafe.Pointer(readfds)), uintptr(unsafe.Pointer(writefds)),
		uintptr(unsafe.Pointer(exceptfds)), uintptr(unsafe.Pointer(tvp)), 0)
	if int32(r1) == -1 {
		ts.errno = int(errno)
		return -1
	}
	return int(int32(r1))
}

// kevent_intr is kevent for a wait that e interrupts: one system call, as in
// C, that a signal ends (intr_call in signalmodule_eintr.go). It fails with
// EINTR when a signal came and there are no events. When it is made again,
// since a signal of Go's runtime ended it, it waits for the time that remains
// and makes no changes: a kevent that a signal interrupts has made them. The
// threads that are about to run do so before it waits (gil_lets_others_run).
func kevent_intr(ts *ThreadState, e eintr, kq int, old *atomic.Bool, changelist []struct_kevent, nchanges int,
	eventlist []struct_kevent, nevents int, timeout *timespec) int {
	var zero timespec
	if nevents == 0 || timeout != nil && *timeout == zero {
		return kevent(ts, kq, old, changelist, nchanges, eventlist, nevents, timeout)
	}
	var deadline PyTime_t
	if timeout != nil {
		var t PyTime_t
		_ = pytime_fromtimespec(ts, &t, timeout, false)
		deadline = _PyDeadline_Init(t)
	}
	remains := func() *timespec {
		if timeout == nil {
			return nil
		}
		var left timespec
		_ = _PyTime_AsTimespec(ts, max(_PyDeadline_Get(deadline), 0), &left)
		return &left
	}
	again := false
	if nchanges == 0 && gil_lets_others_run(ts) {
		// They can have caused an event.
		if n := kevent(ts, kq, old, nil, 0, eventlist, nevents, &zero); n > 0 || n < 0 && ts.errno != EINTR {
			return n
		}
		ts.errno = 0
		again = true
	}
	if e.none() {
		if again {
			timeout = remains()
		}
		return kevent(ts, kq, old, changelist, nchanges, eventlist, nevents, timeout)
	}
	return intr_call(ts, e, intr_wait, func() int {
		wait := timeout
		if again {
			wait = remains()
		}
		interrupted := e.interrupted()
		if interrupted {
			wait = &zero
		}
		ts.errno = 0
		n := kevent(ts, kq, old, changelist, nchanges, eventlist, nevents, wait)
		if n == 0 && interrupted {
			ts.errno = EINTR
			n = -1
		}
		if again = n < 0 && ts.errno == EINTR; again {
			changelist, nchanges = nil, 0
		}
		return n
	})
}

// kevent is the C library's kevent: the number of events placed in
// eventlist, or -1 with ts.errno set. orochi: it is kevent64, or kevent when
// old is set (see the header). When the kernel answers EINVAL the other one is
// called. That is safe when the values of the program are the reason: the
// queue is of one of the two kinds, so one of the calls made no changes, and
// the answer is EINVAL again.
func kevent(ts *ThreadState, kq int, old *atomic.Bool, changelist []struct_kevent, nchanges int,
	eventlist []struct_kevent, nevents int, timeout *timespec) int {
	kind := old.Load()
	n := kevent_call(ts, kq, kind, changelist, nchanges, eventlist, nevents, timeout)
	if n < 0 && ts.errno == int(unix.EINVAL) {
		n = kevent_call(ts, kq, !kind, changelist, nchanges, eventlist, nevents, timeout)
		if n >= 0 || ts.errno != int(unix.EINVAL) {
			old.Store(!kind)
		}
	}
	return n
}

// kevent_call calls kevent64, or kevent when old is set. The lists are slices;
// an empty one is passed as NULL, where C passes NULL or a block of no events,
// which the kernel does not read.
func kevent_call(ts *ThreadState, kq int, old bool, changelist []struct_kevent, nchanges int,
	eventlist []struct_kevent, nevents int, timeout *timespec) int {
	var chl, evl unsafe.Pointer
	if len(changelist) > 0 {
		chl = unsafe.Pointer(&changelist[0])
	}
	if len(eventlist) > 0 {
		evl = unsafe.Pointer(&eventlist[0])
	}
	var tsp unix.Timespec
	var ptsp *unix.Timespec
	if timeout != nil {
		tsp.Sec = timeout.tv_sec
		tsp.Nsec = timeout.tv_nsec
		ptsp = &tsp
	}
	var r1 uintptr
	var errno syscall.Errno
	if old {
		if nchanges > 0 {
			changes := make([]struct_kevent32, nchanges)
			for i, c := range changelist[:nchanges] {
				changes[i] = struct_kevent32{c.ident, c.filter, c.flags, c.fflags, c.data, c.udata}
			}
			chl = unsafe.Pointer(&changes[0])
		}
		r1, _, errno = posix_syscall6(select_kevent_trampoline_addr, uintptr(kq),
			uintptr(chl), uintptr(nchanges), uintptr(evl), uintptr(nevents),
			uintptr(unsafe.Pointer(ptsp)))
		if n := int(int32(r1)); n > 0 {
			// The kernel wrote the shorter events into eventlist; they
			// move apart from the last one on.
			events := unsafe.Slice((*struct_kevent32)(evl), n)
			for i := n - 1; i >= 0; i-- {
				c := events[i]
				eventlist[i] = struct_kevent{ident: c.ident, filter: c.filter, flags: c.flags,
					fflags: c.fflags, data: c.data, udata: c.udata}
			}
		}
	} else {
		var flags uintptr
		if timeout != nil && tsp == (unix.Timespec{}) {
			flags, ptsp = KEVENT_FLAG_IMMEDIATE, nil
		}
		r1, _, errno = select_syscall9(select_kevent64_trampoline_addr, uintptr(kq),
			uintptr(chl), uintptr(nchanges), uintptr(evl), uintptr(nevents), flags,
			uintptr(unsafe.Pointer(ptsp)), 0, 0)
	}
	if int32(r1) == -1 {
		ts.errno = int(errno)
		return -1
	}
	return int(int32(r1))
}

// kqueue is the C library's kqueue: a new kernel event queue, or -1 with
// ts.errno set.
func kqueue(ts *ThreadState) int {
	fd, err := unix.Kqueue()
	if err != nil {
		ts.errno = posix_errno(err)
		return -1
	}
	return fd
}

/* --- Modules/selectmodule.c ------------------------------------------- */

// _selectstate_kqueue holds the fields of _selectstate of HAVE_KQUEUE.
type _selectstate_kqueue struct {
	kqueue_event_Type           *TypeObject
	kqueue_queue_Type           *TypeObject
	kqueue_tracking_initialized bool
	*_kqueue_tracking
}

// _kqueue_tracking is the part of the state that a kqueue object's cleanup holds. It
// is a value of its own, as the types of the state refer to the module, and an
// interpreter that ends without clearing its modules would stay in memory with the
// kqueue objects that they refer to.
type _kqueue_tracking struct {
	kqueue_open_list _kqueue_list

	// orochi: kqueue_open_list_mutex guards kqueue_open_list (see the
	// header).
	kqueue_open_list_mutex sync.Mutex
}

// Linked list to track kqueue objects with an open fd, so
// that we can invalidate them at fork;
type _kqueue_list_item struct {
	obj  *kqueue_queue_fds // orochi: see the header
	next *_kqueue_list_item
}

type _kqueue_list = *_kqueue_list_item

// On some systems poll() sets errno on invalid file descriptors. We test
// for this at runtime because this bug may be fixed or introduced between
// OS releases.
func select_have_broken_poll() int {
	var poll_test int
	var filedes [2]int

	poll_struct := [1]unix.PollFd{{Fd: 0, Events: POLLIN | POLLPRI | POLLOUT, Revents: 0}}

	/* Create a file descriptor to make invalid */
	if unix.Pipe(filedes[:]) != nil {
		return 1
	}
	poll_struct[0].Fd = int32(filedes[0])
	unix.Close(filedes[0])
	unix.Close(filedes[1])
	var ts ThreadState // orochi: errno is not read
	poll_test = poll(&ts, poll_struct[:], 0)
	if poll_test < 0 {
		return 1
	} else if poll_test == 0 && poll_struct[0].Revents != POLLNVAL {
		return 1
	}
	return 0
}

// select_poll_is_broken is the check of _select_exec on __APPLE__.
func select_poll_is_broken() bool {
	return select_have_broken_poll() != 0
}

/* **************************************************************************
 *                      kqueue interface for BSD
 *
 * Copyright (c) 2000 Doug White, 2006 James Knight, 2007 Christian Heimes
 * All rights reserved.
 *
 * Redistribution and use in source and binary forms, with or without
 * modification, are permitted provided that the following conditions
 * are met:
 * 1. Redistributions of source code must retain the above copyright
 *    notice, this list of conditions and the following disclaimer.
 * 2. Redistributions in binary form must reproduce the above copyright
 *    notice, this list of conditions and the following disclaimer in the
 *    documentation and/or other materials provided with the distribution.
 *
 * THIS SOFTWARE IS PROVIDED BY THE AUTHOR AND CONTRIBUTORS AS IS AND
 * ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT LIMITED TO, THE
 * IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR A PARTICULAR PURPOSE
 * ARE DISCLAIMED.  IN NO EVENT SHALL THE AUTHOR OR CONTRIBUTORS BE LIABLE
 * FOR ANY DIRECT, INDIRECT, INCIDENTAL, SPECIAL, EXEMPLARY, OR CONSEQUENTIAL
 * DAMAGES (INCLUDING, BUT NOT LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS
 * OR SERVICES; LOSS OF USE, DATA, OR PROFITS; OR BUSINESS INTERRUPTION)
 * HOWEVER CAUSED AND ON ANY THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT
 * LIABILITY, OR TORT (INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY
 * OUT OF THE USE OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF
 * SUCH DAMAGE.
 */

const kqueue_event_doc = "kevent(ident, filter=KQ_FILTER_READ, flags=KQ_EV_ADD, fflags=0, data=0, udata=0)\n" +
	"\n" +
	"This object is the equivalent of the struct kevent for the C API.\n" +
	"\n" +
	"See the kqueue manpage for more detailed information about the meaning\n" +
	"of the arguments.\n" +
	"\n" +
	"One minor note: while you might hope that udata could store a\n" +
	"reference to a python object, it cannot, because it is impossible to\n" +
	"keep a proper reference count of the object once it's passed into the\n" +
	"kernel. Therefore, I have restricted it to only storing an integer.  I\n" +
	"recommend ignoring it and simply using the 'ident' field to key off\n" +
	"of. You could also set up a dictionary on the python side to store a\n" +
	"udata->object mapping."

// kqueue_event_Object is a kevent object.
type kqueue_event_Object struct {
	Object
	e struct_kevent
}

func kqueue_event_Object_CAST(op Value) *kqueue_event_Object {
	return cast[kqueue_event_Object](op.O)
}

func kqueue_event_Check(op Value, state *_selectstate) bool {
	return PyObject_TypeCheck(op, state.kqueue_event_Type)
}

// kqueue_queue_fds holds the kqueue control fd of a kqueue object.
// orochi: see the header.
type kqueue_queue_fds struct {
	kqfd int // SOCKET kqfd; /* kqueue control fd */
	// old is set when the queue is used with kevent, not with kevent64
	// (see the header).
	old atomic.Bool
	// sb is the sandbox of the interpreter, whose table of descriptors
	// holds kqfd (sandbox_fds.go), or nil.
	sb *Sandbox
}

// kqueue_queue_Object is a kqueue object.
type kqueue_queue_Object struct {
	Object
	*kqueue_queue_fds // kqfd, the kqueue control fd
}

func kqueue_queue_Object_CAST(op Value) *kqueue_queue_Object {
	return cast[kqueue_queue_Object](op.O)
}

/*
 * kevent is not standard and its members vary across BSDs.
 */

/* Unfortunately, we can't store python objects in udata, because
 * kevents in the kernel can be removed without warning, which would
 * forever lose the refcount on the object stored with it.
 */

// kqueue_event_members: ident and udata are T_UINTPTRT (Py_T_ULONGLONG),
// filter FILTER_TYPE (Py_T_SHORT), flags FLAGS_TYPE (Py_T_USHORT), data
// DATA_TYPE (T_INTPTRT, Py_T_LONGLONG).
var kqueue_event_members = []PyMemberDef{
	kqueue_event_member_ulonglong("ident", func(s *kqueue_event_Object) *uint64 { return &s.e.ident }),
	kqueue_event_member_short("filter", func(s *kqueue_event_Object) *int16 { return &s.e.filter }),
	kqueue_event_member_ushort("flags", func(s *kqueue_event_Object) *uint16 { return &s.e.flags }),
	kqueue_event_member_uint("fflags", func(s *kqueue_event_Object) *uint32 { return &s.e.fflags }),
	kqueue_event_member_longlong("data", func(s *kqueue_event_Object) *int64 { return &s.e.data }),
	kqueue_event_member_ulonglong("udata", func(s *kqueue_event_Object) *uint64 { return &s.e.udata }),
}

// kqueue_event_member_set_check is what PyMember_SetOne checks before the
// type of a member.
func kqueue_event_member_set_check(ts *ThreadState, v Value) int {
	if v.IsNULL() {
		PyErr_SetString(ts, PyExc_TypeError,
			"can't delete numeric/char attribute")
		return -1
	}
	return 0
}

// kqueue_event_member_warn is structmember.c's WARN.
func kqueue_event_member_warn(ts *ThreadState, msg string) int {
	if PyErr_WarnEx(ts, PyExc_RuntimeWarning, msg, 1) < 0 {
		return -1
	}
	return 0
}

// kqueue_event_member_short is a member of type Py_T_SHORT.
func kqueue_event_member_short(name string, field func(*kqueue_event_Object) *int16) PyMemberDef {
	return PyMemberDef{
		Name: name,
		Get: func(ts *ThreadState, obj Value) Value {
			return PyLong_FromLong(int64(*field(kqueue_event_Object_CAST(obj))))
		},
		Set: func(ts *ThreadState, obj, v Value) int {
			if kqueue_event_member_set_check(ts, v) < 0 {
				return -1
			}
			long_val := PyLong_AsLong(ts, v)
			if long_val == -1 && PyErr_Occurred(ts) != nil {
				return -1
			}
			*field(kqueue_event_Object_CAST(obj)) = int16(long_val)
			if long_val > math.MaxInt16 || long_val < math.MinInt16 {
				return kqueue_event_member_warn(ts, "Truncation of value to short")
			}
			return 0
		},
	}
}

// kqueue_event_member_ushort is a member of type Py_T_USHORT.
func kqueue_event_member_ushort(name string, field func(*kqueue_event_Object) *uint16) PyMemberDef {
	return PyMemberDef{
		Name: name,
		Get: func(ts *ThreadState, obj Value) Value {
			return PyLong_FromUnsignedLong(uint64(*field(kqueue_event_Object_CAST(obj))))
		},
		Set: func(ts *ThreadState, obj, v Value) int {
			if kqueue_event_member_set_check(ts, v) < 0 {
				return -1
			}
			long_val := PyLong_AsLong(ts, v)
			if long_val == -1 && PyErr_Occurred(ts) != nil {
				return -1
			}
			*field(kqueue_event_Object_CAST(obj)) = uint16(long_val)
			if long_val > math.MaxUint16 || long_val < 0 {
				return kqueue_event_member_warn(ts, "Truncation of value to unsigned short")
			}
			return 0
		},
	}
}

// kqueue_event_member_uint is a member of type Py_T_UINT.
func kqueue_event_member_uint(name string, field func(*kqueue_event_Object) *uint32) PyMemberDef {
	return PyMemberDef{
		Name: name,
		Get: func(ts *ThreadState, obj Value) Value {
			return PyLong_FromUnsignedLong(uint64(*field(kqueue_event_Object_CAST(obj))))
		},
		Set: func(ts *ThreadState, obj, v Value) int {
			if kqueue_event_member_set_check(ts, v) < 0 {
				return -1
			}
			/* XXX: For compatibility, accept negative int values
			   as well. */
			v = _PyNumber_Index(ts, v)
			if v.IsNULL() {
				return -1
			}
			if _PyLong_IsNegative(v) {
				long_val := PyLong_AsLong(ts, v)
				if long_val == -1 && PyErr_Occurred(ts) != nil {
					return -1
				}
				*field(kqueue_event_Object_CAST(obj)) = uint32(uint64(long_val))
				return kqueue_event_member_warn(ts, "Writing negative value into unsigned field")
			} else {
				ulong_val := PyLong_AsUnsignedLong(ts, v)
				if ulong_val == math.MaxUint64 && PyErr_Occurred(ts) != nil {
					return -1
				}
				*field(kqueue_event_Object_CAST(obj)) = uint32(ulong_val)
				if ulong_val > math.MaxUint32 {
					return kqueue_event_member_warn(ts, "Truncation of value to unsigned int")
				}
			}
			return 0
		},
	}
}

// kqueue_event_member_longlong is a member of type Py_T_LONGLONG.
func kqueue_event_member_longlong(name string, field func(*kqueue_event_Object) *int64) PyMemberDef {
	return PyMemberDef{
		Name: name,
		Get: func(ts *ThreadState, obj Value) Value {
			return PyLong_FromLongLong(*field(kqueue_event_Object_CAST(obj)))
		},
		Set: func(ts *ThreadState, obj, v Value) int {
			if kqueue_event_member_set_check(ts, v) < 0 {
				return -1
			}
			value := PyLong_AsLongLong(ts, v)
			if value == -1 && PyErr_Occurred(ts) != nil {
				return -1
			}
			*field(kqueue_event_Object_CAST(obj)) = value
			return 0
		},
	}
}

// kqueue_event_member_ulonglong is a member of type Py_T_ULONGLONG.
func kqueue_event_member_ulonglong(name string, field func(*kqueue_event_Object) *uint64) PyMemberDef {
	return PyMemberDef{
		Name: name,
		Get: func(ts *ThreadState, obj Value) Value {
			return PyLong_FromUnsignedLongLong(*field(kqueue_event_Object_CAST(obj)))
		},
		Set: func(ts *ThreadState, obj, v Value) int {
			if kqueue_event_member_set_check(ts, v) < 0 {
				return -1
			}
			v = _PyNumber_Index(ts, v)
			if v.IsNULL() {
				return -1
			}
			if _PyLong_IsNegative(v) {
				long_val := PyLong_AsLong(ts, v)
				if long_val == -1 && PyErr_Occurred(ts) != nil {
					return -1
				}
				*field(kqueue_event_Object_CAST(obj)) = uint64(long_val)
				return kqueue_event_member_warn(ts, "Writing negative value into unsigned field")
			} else {
				ulonglong_val := PyLong_AsUnsignedLongLong(ts, v)
				if ulonglong_val == math.MaxUint64 && PyErr_Occurred(ts) != nil {
					return -1
				}
				*field(kqueue_event_Object_CAST(obj)) = ulonglong_val
			}
			return 0
		},
	}
}

func kqueue_event_repr(ts *ThreadState, op Value) Value {
	s := kqueue_event_Object_CAST(op)
	return PyUnicode_FromFormat(ts,
		"<select.kevent ident=%zu filter=%d flags=0x%x fflags=0x%x "+
			"data=0x%llx udata=%s>",
		uint64(s.e.ident), int(s.e.filter), uint32(s.e.flags),
		uint32(s.e.fflags), int64(s.e.data), kqueue_event_udata_p(s.e.udata))
}

// kqueue_event_udata_p is the %p of udata, as darwin's sprintf formats a
// void *. orochi: PyUnicode_FromFormat's %p takes a pointer.
func kqueue_event_udata_p(udata uint64) string {
	const digits = "0123456789abcdef"
	var buf [18]byte
	i := len(buf)
	for {
		i--
		buf[i] = digits[udata&0xf]
		udata >>= 4
		if udata == 0 {
			break
		}
	}
	i--
	buf[i] = 'x'
	i--
	buf[i] = '0'
	return string(buf[i:])
}

var kqueue_event_init_kwlist = []string{"ident", "filter", "flags", "fflags",
	"data", "udata"}

const kqueue_event_init_fmt = "O|" +
	"h" /* FILTER_FMT_UNIT */ + "H" /* FLAGS_FMT_UNIT */ + "I" /* FFLAGS_FMT_UNIT */ + "L" /* DATA_FMT_UNIT */ +
	"K" /* UINTPTRT_FMT_UNIT */ + ":kevent"

func kqueue_event_init(ts *ThreadState, op Value, args *TupleObject, kwds *DictObject) int {
	var pfd Value

	self := kqueue_event_Object_CAST(op)
	EV_SET(&self.e, 0, EVFILT_READ, EV_ADD, 0, 0, 0) /* defaults */

	if !PyArg_ParseTupleAndKeywords(ts, args, kwds, kqueue_event_init_fmt, kqueue_event_init_kwlist,
		&pfd, &self.e.filter,
		&self.e.flags, &self.e.fflags,
		&self.e.data, &self.e.udata) {
		return -1
	}

	if PyIndex_Check(pfd) {
		bytes := PyLong_AsNativeBytes(ts, pfd,
			unsafe.Slice((*byte)(unsafe.Pointer(&self.e.ident)), unsafe.Sizeof(self.e.ident)),
			Py_ASNATIVEBYTES_NATIVE_ENDIAN|
				Py_ASNATIVEBYTES_ALLOW_INDEX|
				Py_ASNATIVEBYTES_REJECT_NEGATIVE|
				Py_ASNATIVEBYTES_UNSIGNED_BUFFER)
		if bytes < 0 {
			return -1
		}
		if uint64(bytes) > uint64(unsafe.Sizeof(self.e.ident)) {
			PyErr_SetString(ts, PyExc_OverflowError,
				"Python int too large for C kqueue event identifier")
			return -1
		}
	} else {
		self.e.ident = uint64(PyObject_AsFileDescriptor(ts, pfd))
		if PyErr_Occurred(ts) != nil {
			return -1
		}
	}
	return 0
}

// kqueue_event_CMP is CMP(a, b) of kqueue_event_richcompare: -1, 1, or 0
// for the next comparison.
func kqueue_event_CMP[T int16 | uint16 | uint32 | int64 | uint64](a, b T) int {
	if a != b {
		if a < b {
			return -1
		}
		return 1
	}
	return 0
}

func kqueue_event_richcompare(ts *ThreadState, lhs, rhs Value, op int) Value {
	var result int
	s := kqueue_event_Object_CAST(lhs)
	state := _selectstate_by_type(Py_TYPE(lhs))

	if !kqueue_event_Check(rhs, state) {
		return Py_NotImplemented
	}
	o := kqueue_event_Object_CAST(rhs) // fast cast

	result = kqueue_event_CMP(s.e.ident, o.e.ident)
	if result == 0 {
		result = kqueue_event_CMP(s.e.filter, o.e.filter)
	}
	if result == 0 {
		result = kqueue_event_CMP(s.e.flags, o.e.flags)
	}
	if result == 0 {
		result = kqueue_event_CMP(s.e.fflags, o.e.fflags)
	}
	if result == 0 {
		result = kqueue_event_CMP(s.e.data, o.e.data)
	}
	if result == 0 {
		result = kqueue_event_CMP(int64(s.e.udata), int64(o.e.udata)) // (intptr_t)
	}

	return Py_RETURN_RICHCOMPARE(result, 0, op)
}

// kqueue_event_Type_spec is the spec of select.kevent.
var kqueue_event_Type_spec = PyType_Spec{
	name:      "select.kevent",
	basicsize: 48, // sizeof(kqueue_event_Object)
	flags:     Py_TPFLAGS_DEFAULT,
	slots: func(t *TypeObject) {
		t.TpDoc = kqueue_event_doc
		t.TpInit = kqueue_event_init
		t.TpMembers = kqueue_event_members
		t.TpNew = PyType_GenericNew
		t.TpRepr = kqueue_event_repr
		t.TpRichcompare = kqueue_event_richcompare
	},
	layout: layoutOf[kqueue_event_Object](0),
}

func kqueue_queue_err_closed(ts *ThreadState) Value {
	PyErr_SetString(ts, PyExc_ValueError, "I/O operation on closed kqueue object")
	return NULL
}

func kqueue_tracking_after_fork(ts *ThreadState, module Value) Value {
	state := get_select_state(module)
	state.kqueue_open_list_mutex.Lock() // orochi: see the header
	item := state.kqueue_open_list
	state.kqueue_open_list = nil
	for item != nil {
		// Safety: we hold the GIL, and references are removed from this list
		// before the object is deallocated.
		obj := item.obj
		obj.kqfd = -1
		next := item.next
		item = next
	}
	state.kqueue_open_list_mutex.Unlock()
	return Py_None
}

var kqueue_tracking_after_fork_def = PyMethodDef{
	MlName: "kqueue_tracking_after_fork", MlMeth: methNoargs(kqueue_tracking_after_fork),
	MlFlags: METH_NOARGS, MlDoc: "Invalidate open select.kqueue objects after fork.",
}

func kqueue_tracking_init(ts *ThreadState, module Value) {
	state := get_select_state(module)
	// Register a callback to invalidate kqueues with open fds after fork.
	register_at_fork, cb, kwargs, result := NULL, NULL, NULL, NULL
	var args *TupleObject
	register_at_fork = PyImport_ImportModuleAttrString(ts, "posix",
		"register_at_fork")
	if register_at_fork.IsNULL() {
		goto finally
	}
	cb = PyCFunction_NewEx(&kqueue_tracking_after_fork_def, module, NULL) // PyCFunction_New
	if cb.IsNULL() {
		goto finally
	}
	args = PyTuple_New(0)
	kwargs = PyDict_New() // Py_BuildValue("{sO}", "after_in_child", cb)
	if PyDict_SetItem(ts, kwargs, PyUnicode_FromString("after_in_child"), cb) < 0 {
		goto finally
	}
	result = PyObject_Call(ts, register_at_fork, args, asDict(kwargs))

finally:
	if PyErr_Occurred(ts) != nil {
		// There are a few reasons registration can fail, especially if someone
		// touched posix.register_at_fork. But everything else still works so
		// instead of raising we issue a warning and move along.
		exc := PyErr_GetRaisedException(ts)
		exctype := typeValue(Py_TYPE(exc))
		PyErr_WarnFormat(ts, PyExc_RuntimeWarning, 1,
			"An exception of type %S was raised while registering an "+
				"after-fork handler for select.kqueue objects: %S", exctype, exc)
	}
	_ = result
	state.kqueue_tracking_initialized = true
}

func kqueue_tracking_add_lock_held(state *_selectstate, self *kqueue_queue_Object) int {
	item := new(_kqueue_list_item) // PyMem_New(_kqueue_list_item, 1)
	item.obj = self.kqueue_queue_fds
	state.kqueue_open_list_mutex.Lock() // orochi: see the header
	item.next = state.kqueue_open_list
	state.kqueue_open_list = item
	state.kqueue_open_list_mutex.Unlock()
	return 0
}

func kqueue_tracking_add(ts *ThreadState, state *_selectstate, self *kqueue_queue_Object) int {
	var ret int
	module := Py_TYPE(valueOf(self)).HtModule.value() // PyType_GetModule(Py_TYPE(self))
	if !state.kqueue_tracking_initialized {
		kqueue_tracking_init(ts, module)
	}
	ret = kqueue_tracking_add_lock_held(state, self)
	return ret
}

// kqueue_tracking_remove_lock_held removes self, the kqueue_queue_fds of
// a kqueue object (orochi: see the header), from the list; the caller
// holds kqueue_open_list_mutex.
func kqueue_tracking_remove_lock_held(state *_kqueue_tracking, self *kqueue_queue_fds) {
	listptr := &state.kqueue_open_list
	for *listptr != nil {
		item := *listptr
		if item.obj == self {
			*listptr = item.next
			return
		}
		listptr = &item.next
	}
	// The item should be in the list when we remove it,
	// and it should only be removed once at close time.
	// assert(0);
}

func kqueue_tracking_remove(state *_selectstate, self *kqueue_queue_Object) {
	state.kqueue_open_list_mutex.Lock()
	defer state.kqueue_open_list_mutex.Unlock() // orochi: see the header
	kqueue_tracking_remove_lock_held(state._kqueue_tracking, self.kqueue_queue_fds)
}

func kqueue_queue_internal_close(ts *ThreadState, self *kqueue_queue_Object) int {
	save_errno := 0
	if self.kqfd >= 0 {
		kqfd := self.kqfd
		self.kqfd = -1
		state := _selectstate_by_type(Py_TYPE(valueOf(self)))
		kqueue_tracking_remove(state, self)
		_save := PyEval_SaveThread(ts)
		if sandboxClose(ts, kqfd) < 0 { // orochi: libc_close (sandbox_fds.go)
			save_errno = ts.errno
		}
		PyEval_RestoreThread(_save)
	}
	return save_errno
}

// kqueue_queue_cleanup stands for kqueue_queue_finalize when a kqueue
// object is collected: it closes the kqueue control fd that fds holds and
// removes it from the list of state. orochi: see the header; it runs
// outside Python, on the goroutine of Go's cleanups.
func kqueue_queue_cleanup(c kqueue_queue_cleanup_arg) {
	kqfd := -1
	with_lock(&c.state.kqueue_open_list_mutex, func() {
		if kqfd = c.fds.kqfd; kqfd >= 0 {
			c.fds.kqfd = -1
			kqueue_tracking_remove_lock_held(c.state, c.fds)
		}
	})
	if kqfd >= 0 {
		if c.fds.sb != nil {
			c.fds.sb.fds.close(kqfd) // orochi: sandbox_fds.go
		} else {
			unix.Close(kqfd)
		}
	}
}

// kqueue_queue_cleanup_arg is what kqueue_queue_cleanup needs of a kqueue
// object.
type kqueue_queue_cleanup_arg struct {
	fds   *kqueue_queue_fds
	state *_kqueue_tracking
}

func newKqueue_Object(ts *ThreadState, type_ *TypeObject, fd int) Value {
	var self *kqueue_queue_Object
	self = cast[kqueue_queue_Object](PyType_GenericAlloc(ts, type_, 0).O) // queue_alloc(type, 0)
	self.kqueue_queue_fds = &kqueue_queue_fds{}                           // orochi: see the header
	opened := unownedFd{ts, -1}
	defer opened.close()

	if fd == -1 {
		_save := PyEval_SaveThread(ts)
		self.kqfd = kqueue(ts)
		restore_or_close(_save, self.kqfd)
		if self.kqfd < 0 && collectDescriptors(ts) { // orochi: dropped_files.go
			self.kqfd = kqueue(ts)
		}
		opened.fd = self.kqfd
		// orochi: the code's, held until the object is made
		// (sandbox_fds.go).
		sandboxFdAddHeld(ts, self.kqfd)
		defer sandboxFdDone(ts, self.kqfd)
	} else if !sandboxFdKnown(ts, fd) {
		// orochi: fromfd of a descriptor that is not the code's, which
		// is, for it, not open (sandbox_fds.go).
		self.kqfd = -1
		sandboxSetBadFd(ts)
	} else {
		self.kqfd = fd
		self.old.Store(true)
	}
	self.sb = ts.interp.sandbox
	if self.kqfd < 0 {
		PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
		kqueue_queue_finalize(ts, valueOf(self)) // Py_DECREF(self)
		return NULL
	}

	if fd == -1 {
		if _Py_set_inheritable(ts, self.kqfd, 0, nil) < 0 {
			opened.taken()
			kqueue_queue_finalize(ts, valueOf(self)) // Py_DECREF(self)
			return NULL
		}
	}

	state := _selectstate_by_type(type_)
	if kqueue_tracking_add(ts, state, self) < 0 {
		opened.taken()
		kqueue_queue_finalize(ts, valueOf(self)) // Py_DECREF(self)
		return NULL
	}

	// orochi: see the header. opened gives the descriptor up before the clean-up gets
	// it: a panic in between would otherwise close it twice, the second time when the
	// number can be that of another file.
	opened.taken()
	runtime.AddCleanup(self, guarded_cleanup(ts, kqueue_queue_cleanup),
		kqueue_queue_cleanup_arg{fds: self.kqueue_queue_fds, state: state._kqueue_tracking})

	return valueOf(self)
}

/*[clinic input]
@classmethod
select.kqueue.__new__

Kqueue syscall wrapper.

For example, to start watching a socket for input:
>>> kq = kqueue()
>>> sock = socket()
>>> sock.connect((host, port))
>>> kq.control([kevent(sock, KQ_FILTER_WRITE, KQ_EV_ADD)], 0)

To wait one second for it to become writeable:
>>> kq.control(None, 1, 1000)

To stop listening:
>>> kq.control([kevent(sock, KQ_FILTER_WRITE, KQ_EV_DELETE)], 0)
[clinic start generated code]*/

func select_kqueue_impl(ts *ThreadState, type_ *TypeObject) Value {
	return newKqueue_Object(ts, type_, -1)
}

func kqueue_queue_finalize(ts *ThreadState, op Value) {
	self := kqueue_queue_Object_CAST(op)
	error_ := PyErr_GetRaisedException(ts)
	_ = kqueue_queue_internal_close(ts, self)
	PyErr_SetRaisedException(ts, error_)
}

/*[clinic input]
@critical_section
select.kqueue.close

Close the kqueue control file descriptor.

Further operations on the kqueue object will raise an exception.
[clinic start generated code]*/

func select_kqueue_close_impl(ts *ThreadState, self *kqueue_queue_Object) Value {
	err := kqueue_queue_internal_close(ts, self)
	if err != 0 {
		ts.errno = err
		PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
		return NULL
	}
	return Py_None
}

func kqueue_queue_get_closed(ts *ThreadState, op Value, closure any) Value {
	self := kqueue_queue_Object_CAST(op)
	if self.kqfd < 0 {
		return Py_True
	}
	return Py_False
}

/*[clinic input]
select.kqueue.fileno

Return the kqueue control file descriptor.
[clinic start generated code]*/

func select_kqueue_fileno_impl(ts *ThreadState, self *kqueue_queue_Object) Value {
	if self.kqfd < 0 {
		return kqueue_queue_err_closed(ts)
	}
	return PyLong_FromLong(int64(self.kqfd))
}

/*[clinic input]
@classmethod
select.kqueue.fromfd

    fd: int
    /

Create a kqueue object from a given control fd.
[clinic start generated code]*/

func select_kqueue_fromfd_impl(ts *ThreadState, type_ *TypeObject, fd int) Value {
	s_fd := fd // (SOCKET)fd

	return newKqueue_Object(ts, type_, s_fd)
}

/*[clinic input]
select.kqueue.control

    changelist: object
        Must be an iterable of kevent objects describing the changes to be made
        to the kernel's watch list or None.
    maxevents: int
        The maximum number of events that the kernel will return.
    timeout as otimeout: object = None
        The maximum time to wait in seconds, or else None to wait forever.
        This accepts non-integers for smaller timeouts, too.
    /

Calls the kernel kevent function.
[clinic start generated code]*/

func select_kqueue_control_impl(ts *ThreadState, self *kqueue_queue_Object, changelist Value,
	maxevents int, otimeout Value) Value {
	gotevents := 0
	nchanges := 0
	i := 0
	seq, ei := NULL, NULL
	var result *ListObject
	var evl []struct_kevent // struct kevent *evl = NULL
	var chl []struct_kevent // struct kevent *chl = NULL
	var timeoutspec timespec
	var ptimeoutspec *timespec
	var timeout, deadline PyTime_t = 0, 0
	state := _selectstate_by_type(Py_TYPE(valueOf(self)))

	if self.kqfd < 0 {
		return kqueue_queue_err_closed(ts)
	}

	if maxevents < 0 {
		PyErr_Format(ts, PyExc_ValueError,
			"Length of eventlist must be 0 or positive, got %d",
			maxevents)
		return NULL
	}

	if Is(otimeout, Py_None) {
		ptimeoutspec = nil
	} else {
		if _PyTime_FromSecondsObject(ts, &timeout,
			otimeout, _PyTime_ROUND_TIMEOUT) < 0 {
			if PyErr_ExceptionMatches(ts, PyExc_TypeError) {
				PyErr_Format(ts, PyExc_TypeError,
					"timeout must be a real number or None, not %T",
					otimeout)
			}
			return NULL
		}

		if _PyTime_AsTimespec(ts, timeout, &timeoutspec) == -1 {
			return NULL
		}

		if timeoutspec.tv_sec < 0 {
			PyErr_SetString(ts, PyExc_ValueError,
				"timeout must be positive or None")
			return NULL
		}
		ptimeoutspec = &timeoutspec
	}

	if !Is(changelist, Py_None) {
		seq = PySequence_Fast(ts, changelist, "changelist is not iterable")
		if seq.IsNULL() {
			return NULL
		}
		if len(PySequence_Fast_ITEMS(seq)) > INT_MAX {
			PyErr_SetString(ts, PyExc_OverflowError,
				"changelist is too long")
			goto error
		}
		nchanges = len(PySequence_Fast_ITEMS(seq))

		chl = make([]struct_kevent, nchanges) // PyMem_New(struct kevent, nchanges)
		state := _selectstate_by_type(Py_TYPE(valueOf(self)))
		for i = 0; i < nchanges; i++ {
			ei = PySequence_Fast_ITEMS(seq)[i]
			if !kqueue_event_Check(ei, state) {
				PyErr_SetString(ts, PyExc_TypeError,
					"changelist must be an iterable of "+
						"select.kevent objects")
				goto error
			}
			chl[i] = kqueue_event_Object_CAST(ei).e
		}
		seq = NULL
	}

	/* event list */
	if maxevents != 0 {
		if allocTooLarge(maxevents * int(unsafe.Sizeof(struct_kevent{}))) { // orochi: memlimit.go
			PyErr_NoMemory(ts)
			goto error
		}
		evl = make([]struct_kevent, maxevents) // PyMem_New(struct kevent, maxevents)
	}

	if ptimeoutspec != nil {
		deadline = _PyDeadline_Init(timeout)
	}

	if ts.interp.sandbox != nil {
		// orochi: the queue and the descriptors of the changes are the
		// code's, held until kevent returns (sandbox_fds.go).
		release, err := sandbox_kevent_hold(ts, self.kqfd, chl[:nchanges])
		if err != nil {
			sandboxRaise(ts, err, NULL)
			goto error
		}
		defer release()
	}

	for {
		// orochi: a signal interrupts the wait (signalmodule_eintr.go).
		e := eintr_start(ts)
		_save := PyEval_SaveThreadToWait(ts)
		ts.errno = 0
		gotevents = kevent_intr(ts, e, self.kqfd, &self.old, chl, nchanges,
			evl, maxevents, ptimeoutspec)
		PyEval_RestoreThread(_save)

		if ts.errno != EINTR {
			break
		}

		/* kevent() was interrupted by a signal */
		if PyErr_CheckSignals(ts) != 0 {
			goto error
		}

		if ptimeoutspec != nil {
			timeout = _PyDeadline_Get(deadline)
			if timeout < 0 {
				gotevents = 0
				break
			}
			if _PyTime_AsTimespec(ts, timeout, &timeoutspec) == -1 {
				goto error
			}
			/* retry kevent() with the recomputed timeout */
		}
	}

	if gotevents == -1 {
		PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
		goto error
	}

	result = PyList_New(gotevents)

	for i = 0; i < gotevents; i++ {
		var ch *kqueue_event_Object

		ch = &kqueue_event_Object{Object: Object{ObType: state.kqueue_event_Type}} // PyObject_New
		ch.e = evl[i]
		PyList_SET_ITEM(result, i, valueOf(ch))
	}
	return result.value()

error:
	_ = seq
	return NULL
}

var kqueue_queue_getsetlist = []PyGetSetDef{
	{Name: "closed", Get: kqueue_queue_get_closed, Doc: "True if the kqueue handler is closed"},
}

/* --- Modules/clinic/selectmodule.c.h ---------------------------------- */

const select_kqueue__doc__ = "kqueue()\n" +
	"--\n" +
	"\n" +
	"Kqueue syscall wrapper.\n" +
	"\n" +
	"For example, to start watching a socket for input:\n" +
	">>> kq = kqueue()\n" +
	">>> sock = socket()\n" +
	">>> sock.connect((host, port))\n" +
	">>> kq.control([kevent(sock, KQ_FILTER_WRITE, KQ_EV_ADD)], 0)\n" +
	"\n" +
	"To wait one second for it to become writeable:\n" +
	">>> kq.control(None, 1, 1000)\n" +
	"\n" +
	"To stop listening:\n" +
	">>> kq.control([kevent(sock, KQ_FILTER_WRITE, KQ_EV_DELETE)], 0)"

// select_kqueue is the tp_new of select.kqueue: the clinic wrapper of
// select.kqueue.__new__.
func select_kqueue(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	return_value := NULL
	base_tp := _selectstate_by_type(type_).kqueue_queue_Type

	if (type_ == base_tp || isFunc(type_.TpInit, base_tp.TpInit)) &&
		!_PyArg_NoPositional(ts, "kqueue", args) {
		goto exit
	}
	if (type_ == base_tp || isFunc(type_.TpInit, base_tp.TpInit)) &&
		!_PyArg_NoKeywords(ts, "kqueue", kwargs) {
		goto exit
	}
	return_value = select_kqueue_impl(ts, type_)

exit:
	return return_value
}

const select_kqueue_close__doc__ = "close($self, /)\n" +
	"--\n" +
	"\n" +
	"Close the kqueue control file descriptor.\n" +
	"\n" +
	"Further operations on the kqueue object will raise an exception."

func select_kqueue_close(ts *ThreadState, self Value) Value {
	return_value := NULL

	return_value = select_kqueue_close_impl(ts, kqueue_queue_Object_CAST(self))

	return return_value
}

const select_kqueue_fileno__doc__ = "fileno($self, /)\n" +
	"--\n" +
	"\n" +
	"Return the kqueue control file descriptor."

func select_kqueue_fileno(ts *ThreadState, self Value) Value {
	return select_kqueue_fileno_impl(ts, kqueue_queue_Object_CAST(self))
}

const select_kqueue_fromfd__doc__ = "fromfd($type, fd, /)\n" +
	"--\n" +
	"\n" +
	"Create a kqueue object from a given control fd."

func select_kqueue_fromfd(ts *ThreadState, type_ Value, arg Value) Value {
	return_value := NULL
	var fd int

	fd = PyLong_AsInt(ts, arg)
	if fd == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = select_kqueue_fromfd_impl(ts, asType(type_), fd)

exit:
	return return_value
}

const select_kqueue_control__doc__ = "control($self, changelist, maxevents, timeout=None, /)\n" +
	"--\n" +
	"\n" +
	"Calls the kernel kevent function.\n" +
	"\n" +
	"  changelist\n" +
	"    Must be an iterable of kevent objects describing the changes to be made\n" +
	"    to the kernel's watch list or None.\n" +
	"  maxevents\n" +
	"    The maximum number of events that the kernel will return.\n" +
	"  timeout\n" +
	"    The maximum time to wait in seconds, or else None to wait forever.\n" +
	"    This accepts non-integers for smaller timeouts, too."

func select_kqueue_control(ts *ThreadState, self Value, args []Value) Value {
	return_value := NULL
	var changelist Value
	var maxevents int
	otimeout := Py_None
	nargs := len(args)

	if !_PyArg_CheckPositional(ts, "control", nargs, 2, 3) {
		goto exit
	}
	changelist = args[0]
	maxevents = PyLong_AsInt(ts, args[1])
	if maxevents == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	if nargs < 3 {
		goto skip_optional
	}
	otimeout = args[2]
skip_optional:
	return_value = select_kqueue_control_impl(ts, kqueue_queue_Object_CAST(self), changelist, maxevents, otimeout)

exit:
	return return_value
}

/* --- Modules/selectmodule.c ------------------------------------------- */

var kqueue_queue_methods = []PyMethodDef{
	{MlName: "fromfd", MlMeth: methO(select_kqueue_fromfd), MlFlags: METH_O | METH_CLASS, MlDoc: select_kqueue_fromfd__doc__},
	{MlName: "close", MlMeth: methNoargs(select_kqueue_close), MlFlags: METH_NOARGS, MlDoc: select_kqueue_close__doc__},
	{MlName: "fileno", MlMeth: methNoargs(select_kqueue_fileno), MlFlags: METH_NOARGS, MlDoc: select_kqueue_fileno__doc__},
	{MlName: "control", MlMeth: methFastcall(select_kqueue_control), MlFlags: METH_FASTCALL, MlDoc: select_kqueue_control__doc__},
}

// kqueue_queue_Type_spec is the spec of select.kqueue.
var kqueue_queue_Type_spec = PyType_Spec{
	name:      "select.kqueue",
	basicsize: 24, // sizeof(kqueue_queue_Object)
	flags:     Py_TPFLAGS_DEFAULT,
	slots: func(t *TypeObject) {
		t.TpDoc = select_kqueue__doc__
		t.TpGetset = kqueue_queue_getsetlist
		t.TpMethods = kqueue_queue_methods
		t.TpNew = select_kqueue
		t.TpFinalize = kqueue_queue_finalize
	},
	layout: layoutOf[kqueue_queue_Object](0),
}

// _select_exec_platform is the #ifdef HAVE_KQUEUE block of _select_exec.
func _select_exec_platform(ts *ThreadState, m Value, state *_selectstate) int {
	state._kqueue_tracking = new(_kqueue_tracking) // kqueue_open_list = NULL

	state.kqueue_event_Type = PyType_FromModuleAndSpec(ts, m, &kqueue_event_Type_spec, nil)
	if state.kqueue_event_Type == nil || PyModule_AddType(ts, m, state.kqueue_event_Type) < 0 {
		return -1
	}

	state.kqueue_queue_Type = PyType_FromModuleAndSpec(ts, m, &kqueue_queue_Type_spec, nil)
	if state.kqueue_queue_Type == nil || PyModule_AddType(ts, m, state.kqueue_queue_Type) < 0 {
		return -1
	}

	for _, c := range select_kqueue_constants {
		if PyModule_AddIntConstant(ts, m, c.name, c.value) < 0 { // ADD_INT_CONST
			return -1
		}
	}
	return 0
}

// select_kqueue_constants are the constants that _select_exec adds
// (ADD_INT_CONST) for kqueue, in its order, as darwin's <sys/event.h>
// defines them: there is no EVFILT_NETDEV.
var select_kqueue_constants = []select_constant{
	/* event filters */
	{"KQ_FILTER_READ", EVFILT_READ},
	{"KQ_FILTER_WRITE", EVFILT_WRITE},
	{"KQ_FILTER_AIO", EVFILT_AIO},
	{"KQ_FILTER_VNODE", EVFILT_VNODE},
	{"KQ_FILTER_PROC", EVFILT_PROC},
	{"KQ_FILTER_SIGNAL", EVFILT_SIGNAL},
	{"KQ_FILTER_TIMER", EVFILT_TIMER},

	/* event flags */
	{"KQ_EV_ADD", EV_ADD},
	{"KQ_EV_DELETE", EV_DELETE},
	{"KQ_EV_ENABLE", EV_ENABLE},
	{"KQ_EV_DISABLE", EV_DISABLE},
	{"KQ_EV_ONESHOT", EV_ONESHOT},
	{"KQ_EV_CLEAR", EV_CLEAR},

	{"KQ_EV_SYSFLAGS", EV_SYSFLAGS},
	{"KQ_EV_FLAG1", EV_FLAG1},

	{"KQ_EV_EOF", EV_EOF},
	{"KQ_EV_ERROR", EV_ERROR},

	/* READ WRITE filter flag */
	{"KQ_NOTE_LOWAT", NOTE_LOWAT},

	/* VNODE filter flags  */
	{"KQ_NOTE_DELETE", NOTE_DELETE},
	{"KQ_NOTE_WRITE", NOTE_WRITE},
	{"KQ_NOTE_EXTEND", NOTE_EXTEND},
	{"KQ_NOTE_ATTRIB", NOTE_ATTRIB},
	{"KQ_NOTE_LINK", NOTE_LINK},
	{"KQ_NOTE_RENAME", NOTE_RENAME},
	{"KQ_NOTE_REVOKE", NOTE_REVOKE},

	/* PROC filter flags  */
	{"KQ_NOTE_EXIT", NOTE_EXIT},
	{"KQ_NOTE_FORK", NOTE_FORK},
	{"KQ_NOTE_EXEC", NOTE_EXEC},
	{"KQ_NOTE_PCTRLMASK", int64(NOTE_PCTRLMASK)},
	{"KQ_NOTE_PDATAMASK", NOTE_PDATAMASK},

	{"KQ_NOTE_TRACK", NOTE_TRACK},
	{"KQ_NOTE_CHILD", NOTE_CHILD},
	{"KQ_NOTE_TRACKERR", NOTE_TRACKERR},
}

func init() {
	registerFinalizerKind(kqueue_queue_finalize, finOther)
	registerFinalizerIdle(kqueue_queue_finalize, func(*ThreadState, *Object) bool { return true }) // it closes the descriptor
}

// EVFILT_USER and EVFILT_EXCEPT are <sys/event.h>'s filters of a user
// event and of the exceptional conditions of a descriptor.
const (
	EVFILT_USER   = unix.EVFILT_USER
	EVFILT_EXCEPT = unix.EVFILT_EXCEPT
)

// sandbox_kevent_hold holds kq and the descriptors of the changes chl for
// a kevent of the code of a sandbox (sandbox_fds.go): the filters of a
// descriptor (read, write, vnode, except) take one of the code's, and the
// filters whose identifier is not a descriptor of the process are those
// of a timer, of a user event and of a signal; the others (a process, a
// Mach port, the file systems, the memory) and unknown flags are refused
// (sandbox_kevent_check). It returns the function that ends the holds.
func sandbox_kevent_hold(ts *ThreadState, kq int, chl []struct_kevent) (func(), error) {
	sb := ts.interp.sandbox
	var held []int
	release := func() {
		for _, fd := range held {
			sb.fds.done(fd)
		}
	}
	hold := func(fd int) bool {
		if !sb.fds.use(fd) {
			return false
		}
		held = append(held, fd)
		return true
	}
	if !hold(kq) {
		return release, errSandboxBadFd
	}
	for i := range chl {
		if err := sandbox_kevent_check(&chl[i]); err != nil {
			release()
			return nil, err
		}
		switch chl[i].filter {
		case EVFILT_READ, EVFILT_WRITE, EVFILT_VNODE, EVFILT_EXCEPT:
			if chl[i].ident > math.MaxInt32 ||
				!(chl[i].filter == EVFILT_READ && host_port_fd(ts, int(chl[i].ident))) && !hold(int(chl[i].ident)) {
				release()
				return nil, errSandboxBadFd
			}
		}
		if sb.record != nil { // a test, see sandboxRecords
			sb.record(uint64(chl[i].fflags)<<16 | uint64(chl[i].flags))
			release()
			return nil, unix.EINVAL
		}
	}
	return release, nil
}

// sandbox_kevent_check is the check of a change kev that the code of a
// sandbox makes: nil when its filter, its flags and the flags of the filter
// are ones of kqueue(2) that the sandbox allows. The bits of EV_SYSFLAGS,
// which an event that the system reported can have, are cleared, as is what
// the system does not use to delete an event.
func sandbox_kevent_check(kev *struct_kevent) error {
	kev.flags &^= EV_SYSFLAGS
	if kev.flags&(EV_ADD|EV_DELETE) == EV_DELETE {
		kev.fflags = 0
	}
	const flags = EV_ADD | EV_DELETE | EV_ENABLE | EV_DISABLE | EV_ONESHOT | EV_CLEAR | unix.EV_RECEIPT
	var fflags uint32
	switch kev.filter {
	case EVFILT_READ, EVFILT_WRITE:
		fflags = NOTE_LOWAT
	case EVFILT_EXCEPT:
		fflags = unix.NOTE_OOB
	case EVFILT_VNODE:
		fflags = NOTE_DELETE | NOTE_WRITE | NOTE_EXTEND | NOTE_ATTRIB | NOTE_LINK | NOTE_RENAME | NOTE_REVOKE | unix.NOTE_FUNLOCK
	case EVFILT_SIGNAL:
	case EVFILT_TIMER:
		fflags = unix.NOTE_SECONDS | unix.NOTE_USECONDS | unix.NOTE_NSECONDS | unix.NOTE_MACHTIME | unix.NOTE_ABSOLUTE |
			unix.NOTE_LEEWAY | unix.NOTE_CRITICAL | unix.NOTE_BACKGROUND
	case EVFILT_USER:
		// The control bits and those that the code defines (<sys/event.h>).
		fflags = unix.NOTE_TRIGGER | unix.NOTE_FFCTRLMASK | unix.NOTE_FFLAGSMASK
	default:
		return errSandboxForbidden
	}
	if kev.flags&^flags != 0 || kev.fflags&^fflags != 0 {
		return errSandboxForbidden
	}
	return nil
}
