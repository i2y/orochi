// os.memfd_create, os.eventfd, os.eventfd_read, os.eventfd_write, the
// timerfd functions and os.getrandom of Modules/posixmodule.c and
// Modules/clinic/posixmodule.c.h (3.15.3), which are linux's.
//
// orochi: the descriptors that they make are the code's in a sandbox, as
// those of os.pipe are (sandbox_fds.go).

package vm

import (
	"encoding/binary"
	"math"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The constants of the signatures (<sys/mman.h>, <sys/eventfd.h>,
// <sys/timerfd.h>).
const (
	MFD_CLOEXEC = unix.MFD_CLOEXEC
	EFD_CLOEXEC = unix.EFD_CLOEXEC
	TFD_CLOEXEC = unix.TFD_CLOEXEC
)

// new_fd is the result of a function that makes a descriptor: it calls fn
// without the GIL.
func new_fd(ts *ThreadState, fn func() (int, error)) Value {
	_save := PyEval_SaveThread(ts)
	fd := posix_result_n[int](ts)(fn())
	restore_or_close(_save, fd)
	if fd < 0 {
		return PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
	}
	sandboxFdAdd(ts, fd) // orochi: sandbox_fds.go
	return PyLong_FromLong(int64(fd))
}

// os_memfd_create_impl is os.memfd_create (HAVE_MEMFD_CREATE).
func os_memfd_create_impl(ts *ThreadState, module Value, name Value, flags uint32) Value {
	bytes := PyBytes_AS_STRING(name)
	// orochi: a sandbox has no memory of huge pages, as mmap has none there
	// (sandbox.go).
	if sandboxDeniesFlags(ts, int(flags), unix.MFD_CLOEXEC|unix.MFD_ALLOW_SEALING|unix.MFD_NOEXEC_SEAL|unix.MFD_EXEC) {
		return NULL
	}
	return new_fd(ts, func() (int, error) { return unix.MemfdCreate(bytes, int(flags)) })
}

// os_eventfd_impl is os.eventfd (HAVE_EVENTFD, EFD_CLOEXEC).
func os_eventfd_impl(ts *ThreadState, module Value, initval uint32, flags int) Value {
	if sandboxDeniesFlags(ts, flags, unix.EFD_CLOEXEC|unix.EFD_NONBLOCK|unix.EFD_SEMAPHORE) { // orochi: sandbox.go
		return NULL
	}
	/* initval is limited to uint32_t, internal counter is uint64_t */
	return new_fd(ts, func() (int, error) { return unix.Eventfd(uint(initval), flags) })
}

// os_eventfd_read_impl is os.eventfd_read.
func os_eventfd_read_impl(ts *ThreadState, module Value, fd int) Value {
	var buf [8]byte

	if !sandboxFdUse(ts, fd) { // orochi: sandbox_fds.go
		return NULL
	}
	defer sandboxFdDone(ts, fd)
	e := eintr_start_restartable(ts)
	_save := PyEval_SaveThread(ts)
	n := read_intr(ts, e, fd, buf[:])
	PyEval_RestoreThread(_save)
	if n != len(buf) {
		// orochi: a short read (fd is no eventfd) leaves errno as it was,
		// as in C.
		return PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
	}
	return PyLong_FromUnsignedLongLong(binary.NativeEndian.Uint64(buf[:]))
}

// os_eventfd_write_impl is os.eventfd_write. orochi: a signal interrupts
// the wait for a counter that is full.
func os_eventfd_write_impl(ts *ThreadState, module Value, fd int, value uint64) Value {
	var buf [8]byte
	binary.NativeEndian.PutUint64(buf[:], value)

	if !sandboxFdUse(ts, fd) { // orochi: sandbox_fds.go
		return NULL
	}
	defer sandboxFdDone(ts, fd)
	var e eintr
	if value != 0 && value != math.MaxUint64 { // 0 always has room, and 2**64-1 is an error
		e = eintr_start_restartable(ts)
	}
	_save := PyEval_SaveThread(ts)
	n := write_intr(ts, e, fd, buf[:])
	PyEval_RestoreThread(_save)
	if n != len(buf) {
		return PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
	}
	return Py_None
}

// build_itimerspec makes the tuple (value, interval) of curr_value in
// seconds.
func build_itimerspec(curr_value *unix.ItimerSpec) Value {
	seconds := func(t unix.Timespec) Value {
		return PyFloat_FromDouble(float64(t.Sec) + float64(float64(t.Nsec)*1e-9))
	}
	return tupleFromSlice([]Value{seconds(curr_value.Value), seconds(curr_value.Interval)}).value()
}

// build_itimerspec_ns makes the tuple (value, interval) of curr_value in
// nanoseconds.
func build_itimerspec_ns(ts *ThreadState, curr_value *unix.ItimerSpec) Value {
	var value, interval PyTime_t
	if _PyTime_FromTimespec(ts, &value, &timespec{time_t(curr_value.Value.Sec), int64(curr_value.Value.Nsec)}) < 0 {
		return NULL
	}
	if _PyTime_FromTimespec(ts, &interval, &timespec{time_t(curr_value.Interval.Sec), int64(curr_value.Interval.Nsec)}) < 0 {
		return NULL
	}
	return tupleFromSlice([]Value{PyLong_FromLongLong(int64(value)), PyLong_FromLongLong(int64(interval))}).value()
}

// os_timerfd_create_impl is os.timerfd_create (HAVE_TIMERFD_CREATE).
func os_timerfd_create_impl(ts *ThreadState, module Value, clockid int, flags int) Value {
	flags |= TFD_CLOEXEC // PEP 446: always create non-inheritable FD
	// orochi: not the clocks that wake a machine that sleeps (sandbox.go).
	if sandboxDeniesValue(ts, clockid, unix.CLOCK_REALTIME, unix.CLOCK_MONOTONIC, unix.CLOCK_BOOTTIME) ||
		sandboxDeniesFlags(ts, flags, unix.TFD_CLOEXEC|unix.TFD_NONBLOCK) {
		return NULL
	}
	return new_fd(ts, func() (int, error) { return unix.TimerfdCreate(clockid, flags) })
}

// timerfd_settime sets the timer of fd to initial and interval, returning
// 0 with what it was in *old_value, or -1 with an exception.
func timerfd_settime(ts *ThreadState, fd int, flags int, initial, interval PyTime_t, old_value *unix.ItimerSpec) int {
	var it_value, it_interval timespec
	// orochi: sandbox.go
	if sandboxDeniesFlags(ts, flags, unix.TFD_TIMER_ABSTIME|unix.TFD_TIMER_CANCEL_ON_SET) {
		return -1
	}
	if _PyTime_AsTimespec(ts, initial, &it_value) < 0 {
		PyErr_SetString(ts, PyExc_ValueError, "invalid initial value")
		return -1
	}
	if _PyTime_AsTimespec(ts, interval, &it_interval) < 0 {
		PyErr_SetString(ts, PyExc_ValueError, "invalid interval value")
		return -1
	}
	new_value := unix.ItimerSpec{
		Value:    unix.Timespec{Sec: int64(it_value.tv_sec), Nsec: it_value.tv_nsec},
		Interval: unix.Timespec{Sec: int64(it_interval.tv_sec), Nsec: it_interval.tv_nsec},
	}

	if !sandboxFdUse(ts, fd) { // orochi: sandbox_fds.go
		return -1
	}
	defer sandboxFdDone(ts, fd)
	_save := PyEval_SaveThread(ts)
	result := posix_result(ts, unix.TimerfdSettime(fd, flags, &new_value, old_value))
	PyEval_RestoreThread(_save)
	if result == -1 {
		PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
	}
	return result
}

// os_timerfd_settime_impl is os.timerfd_settime.
func os_timerfd_settime_impl(ts *ThreadState, module Value, fd int, flags int, initial_double, interval_double float64) Value {
	var initial, interval PyTime_t
	if _PyTime_FromSecondsDouble(ts, initial_double, _PyTime_ROUND_FLOOR, &initial) < 0 {
		return NULL
	}
	if _PyTime_FromSecondsDouble(ts, interval_double, _PyTime_ROUND_FLOOR, &interval) < 0 {
		return NULL
	}
	var old_value unix.ItimerSpec
	if timerfd_settime(ts, fd, flags, initial, interval, &old_value) < 0 {
		return NULL
	}
	return build_itimerspec(&old_value)
}

// os_timerfd_settime_ns_impl is os.timerfd_settime_ns.
func os_timerfd_settime_ns_impl(ts *ThreadState, module Value, fd int, flags int, initial, interval int64) Value {
	var old_value unix.ItimerSpec
	if timerfd_settime(ts, fd, flags, PyTime_t(initial), PyTime_t(interval), &old_value) < 0 {
		return NULL
	}
	return build_itimerspec_ns(ts, &old_value)
}

// timerfd_gettime gets the timer of fd, returning 0, or -1 with an
// exception.
func timerfd_gettime(ts *ThreadState, fd int, curr_value *unix.ItimerSpec) int {
	if !sandboxFdUse(ts, fd) { // orochi: sandbox_fds.go
		return -1
	}
	defer sandboxFdDone(ts, fd)
	_save := PyEval_SaveThread(ts)
	result := posix_result(ts, unix.TimerfdGettime(fd, curr_value))
	PyEval_RestoreThread(_save)
	if result == -1 {
		PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
	}
	return result
}

// os_timerfd_gettime_impl is os.timerfd_gettime.
func os_timerfd_gettime_impl(ts *ThreadState, module Value, fd int) Value {
	var curr_value unix.ItimerSpec
	if timerfd_gettime(ts, fd, &curr_value) < 0 {
		return NULL
	}
	return build_itimerspec(&curr_value)
}

// os_timerfd_gettime_ns_impl is os.timerfd_gettime_ns.
func os_timerfd_gettime_ns_impl(ts *ThreadState, module Value, fd int) Value {
	var curr_value unix.ItimerSpec
	if timerfd_gettime(ts, fd, &curr_value) < 0 {
		return NULL
	}
	return build_itimerspec_ns(ts, &curr_value)
}

// os_getrandom_impl is os.getrandom (HAVE_GETRANDOM_SYSCALL).
func os_getrandom_impl(ts *ThreadState, module Value, size int, flags int) Value {
	if size < 0 {
		ts.errno = int(unix.EINVAL)
		return posix_error(ts)
	}
	if sandboxDeniesFlags(ts, flags, unix.GRND_NONBLOCK|unix.GRND_RANDOM) { // orochi: sandbox.go
		return NULL
	}

	bytes := PyBytes_FromStringAndSizeNULL(ts, size)
	if bytes.IsNULL() {
		return NULL
	}

	var n int
	for {
		// orochi: the system call itself, as in C, with its errors for
		// flags; golang.org/x/sys/unix may use the vDSO's getrandom.
		var none [1]byte
		p := &none[0]
		if size > 0 {
			p = &bytesData(bytes)[0]
		}
		r, _, errno := unix.Syscall(unix.SYS_GETRANDOM, uintptr(unsafe.Pointer(p)), uintptr(size), uintptr(flags))
		if errno == unix.EINTR {
			if PyErr_CheckSignals(ts) < 0 {
				return NULL
			}

			/* getrandom() was interrupted by a signal: retry */
			continue
		}
		if errno != 0 {
			return PyErr_SetFromErrno(ts, PyExc_OSError, int(errno))
		}
		n = int(r)
		break
	}

	if n != size {
		_PyBytes_Resize(ts, &bytes, n)
	}
	return bytes
}

const os_memfd_create__doc__ = "memfd_create($module, /, name, flags=MFD_CLOEXEC)\n" +
	"--\n" +
	"\n"

var OS_MEMFD_CREATE_METHODDEF = PyMethodDef{MlName: "memfd_create", MlMeth: methFastcallKw(os_memfd_create), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_memfd_create__doc__}

var os_memfd_create_parser = _PyArg_Parser{keywords: []string{"name", "flags"}, fname: "memfd_create"}

// os_memfd_create parses the arguments of memfd_create (Argument Clinic).
func os_memfd_create(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value
	var argsbuf [2]Value
	noptargs := len(args) - 1 // nargs + len(kwnames) - 1
	var name Value
	var flags uint32 = MFD_CLOEXEC

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_memfd_create_parser,
		/*minpos*/ 1 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if PyUnicode_FSConverter(ts, args[0], &name) == 0 {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	{
		var buf [4]byte // sizeof(unsigned int)
		if !pyLong_AsNativeBytesUnsigned(ts, args[1], buf[:]) {
			goto exit
		}
		flags = uint32(nativeUint(buf[:]))
	}
skip_optional_pos:
	return_value = os_memfd_create_impl(ts, module, name, flags)

exit:
	return return_value
}

const os_eventfd__doc__ = "eventfd($module, /, initval, flags=EFD_CLOEXEC)\n" +
	"--\n" +
	"\n" +
	"Creates and returns an event notification file descriptor."

var OS_EVENTFD_METHODDEF = PyMethodDef{MlName: "eventfd", MlMeth: methFastcallKw(os_eventfd), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_eventfd__doc__}

var os_eventfd_parser = _PyArg_Parser{keywords: []string{"initval", "flags"}, fname: "eventfd"}

// os_eventfd parses the arguments of eventfd (Argument Clinic).
func os_eventfd(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value
	var argsbuf [2]Value
	noptargs := len(args) - 1 // nargs + len(kwnames) - 1
	var initval uint32
	flags := EFD_CLOEXEC

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_eventfd_parser,
		/*minpos*/ 1 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if _PyLong_UnsignedInt_Converter(ts, args[0], &initval) == 0 {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	flags = PyLong_AsInt(ts, args[1])
	if flags == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
skip_optional_pos:
	return_value = os_eventfd_impl(ts, module, initval, flags)

exit:
	return return_value
}

const os_eventfd_read__doc__ = "eventfd_read($module, /, fd)\n" +
	"--\n" +
	"\n" +
	"Read eventfd value"

var OS_EVENTFD_READ_METHODDEF = PyMethodDef{MlName: "eventfd_read", MlMeth: methFastcallKw(os_eventfd_read), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_eventfd_read__doc__}

var os_eventfd_read_parser = _PyArg_Parser{keywords: []string{"fd"}, fname: "eventfd_read"}

// os_eventfd_read parses the argument of eventfd_read (Argument Clinic).
func os_eventfd_read(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value
	var argsbuf [1]Value
	var fd int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_eventfd_read_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	fd = PyObject_AsFileDescriptor(ts, args[0])
	if fd < 0 {
		goto exit
	}
	return_value = os_eventfd_read_impl(ts, module, fd)

exit:
	return return_value
}

const os_eventfd_write__doc__ = "eventfd_write($module, /, fd, value)\n" +
	"--\n" +
	"\n" +
	"Write eventfd value."

var OS_EVENTFD_WRITE_METHODDEF = PyMethodDef{MlName: "eventfd_write", MlMeth: methFastcallKw(os_eventfd_write), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_eventfd_write__doc__}

var os_eventfd_write_parser = _PyArg_Parser{keywords: []string{"fd", "value"}, fname: "eventfd_write"}

// os_eventfd_write parses the arguments of eventfd_write (Argument Clinic).
func os_eventfd_write(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value
	var argsbuf [2]Value
	var fd int
	var value uint64

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_eventfd_write_parser,
		/*minpos*/ 2 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	fd = PyObject_AsFileDescriptor(ts, args[0])
	if fd < 0 {
		goto exit
	}
	if _PyLong_UnsignedLongLong_Converter(ts, args[1], &value) == 0 {
		goto exit
	}
	return_value = os_eventfd_write_impl(ts, module, fd, value)

exit:
	return return_value
}

const os_timerfd_create__doc__ = "timerfd_create($module, clockid, /, *, flags=0)\n" +
	"--\n" +
	"\n" +
	"Create and return a timer file descriptor.\n" +
	"\n" +
	"  clockid\n" +
	"    A valid clock ID constant as timer file descriptor.\n" +
	"\n" +
	"    time.CLOCK_REALTIME\n" +
	"    time.CLOCK_MONOTONIC\n" +
	"    time.CLOCK_BOOTTIME\n" +
	"  flags\n" +
	"    0 or a bit mask of os.TFD_NONBLOCK or os.TFD_CLOEXEC.\n" +
	"\n" +
	"    os.TFD_NONBLOCK\n" +
	"        If *TFD_NONBLOCK* is set as a flag, read doesn't blocks.\n" +
	"        If *TFD_NONBLOCK* is not set as a flag, read block until the timer fires.\n" +
	"\n" +
	"    os.TFD_CLOEXEC\n" +
	"        If *TFD_CLOEXEC* is set as a flag, enable the close-on-exec flag"

var OS_TIMERFD_CREATE_METHODDEF = PyMethodDef{MlName: "timerfd_create", MlMeth: methFastcallKw(os_timerfd_create), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_timerfd_create__doc__}

var os_timerfd_create_parser = _PyArg_Parser{keywords: []string{"", "flags"}, fname: "timerfd_create"}

// os_timerfd_create parses the arguments of timerfd_create (Argument Clinic).
func os_timerfd_create(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value
	var argsbuf [2]Value
	noptargs := len(args) - 1 // nargs + len(kwnames) - 1
	var clockid int
	flags := 0

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_timerfd_create_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	clockid = PyLong_AsInt(ts, args[0])
	if clockid == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	flags = PyLong_AsInt(ts, args[1])
	if flags == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
skip_optional_kwonly:
	return_value = os_timerfd_create_impl(ts, module, clockid, flags)

exit:
	return return_value
}

const os_timerfd_settime__doc__ = "timerfd_settime($module, fd, /, *, flags=0, initial=0.0, interval=0.0)\n" +
	"--\n" +
	"\n" +
	"Alter a timer file descriptor's internal timer in seconds.\n" +
	"\n" +
	"  fd\n" +
	"    A timer file descriptor.\n" +
	"  flags\n" +
	"    0 or a bit mask of TFD_TIMER_ABSTIME or TFD_TIMER_CANCEL_ON_SET.\n" +
	"  initial\n" +
	"    The initial expiration time, in seconds.\n" +
	"  interval\n" +
	"    The timer's interval, in seconds."

var OS_TIMERFD_SETTIME_METHODDEF = PyMethodDef{MlName: "timerfd_settime", MlMeth: methFastcallKw(os_timerfd_settime), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_timerfd_settime__doc__}

var os_timerfd_settime_parser = _PyArg_Parser{keywords: []string{"", "flags", "initial", "interval"}, fname: "timerfd_settime"}

// os_timerfd_settime parses the arguments of timerfd_settime (Argument Clinic).
func os_timerfd_settime(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value
	var argsbuf [4]Value
	noptargs := len(args) - 1 // nargs + len(kwnames) - 1
	var fd int
	flags := 0
	var initial_double float64
	var interval_double float64

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_timerfd_settime_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	fd = PyObject_AsFileDescriptor(ts, args[0])
	if fd < 0 {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if !args[1].IsNULL() {
		flags = PyLong_AsInt(ts, args[1])
		if flags == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !args[2].IsNULL() {
		if PyFloat_CheckExact(args[2]) {
			initial_double = PyFloat_AS_DOUBLE(args[2])
		} else {
			initial_double = PyFloat_AsDouble(ts, args[2])
			if initial_double == -1.0 && PyErr_Occurred(ts) != nil {
				goto exit
			}
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if PyFloat_CheckExact(args[3]) {
		interval_double = PyFloat_AS_DOUBLE(args[3])
	} else {
		interval_double = PyFloat_AsDouble(ts, args[3])
		if interval_double == -1.0 && PyErr_Occurred(ts) != nil {
			goto exit
		}
	}
skip_optional_kwonly:
	return_value = os_timerfd_settime_impl(ts, module, fd, flags, initial_double, interval_double)

exit:
	return return_value
}

const os_timerfd_settime_ns__doc__ = "timerfd_settime_ns($module, fd, /, *, flags=0, initial=0, interval=0)\n" +
	"--\n" +
	"\n" +
	"Alter a timer file descriptor's internal timer in nanoseconds.\n" +
	"\n" +
	"  fd\n" +
	"    A timer file descriptor.\n" +
	"  flags\n" +
	"    0 or a bit mask of TFD_TIMER_ABSTIME or TFD_TIMER_CANCEL_ON_SET.\n" +
	"  initial\n" +
	"    initial expiration timing in nanoseconds.\n" +
	"  interval\n" +
	"    interval for the timer in nanoseconds."

var OS_TIMERFD_SETTIME_NS_METHODDEF = PyMethodDef{MlName: "timerfd_settime_ns", MlMeth: methFastcallKw(os_timerfd_settime_ns), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_timerfd_settime_ns__doc__}

var os_timerfd_settime_ns_parser = _PyArg_Parser{keywords: []string{"", "flags", "initial", "interval"}, fname: "timerfd_settime_ns"}

// os_timerfd_settime_ns parses the arguments of timerfd_settime_ns (Argument Clinic).
func os_timerfd_settime_ns(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value
	var argsbuf [4]Value
	noptargs := len(args) - 1 // nargs + len(kwnames) - 1
	var fd int
	flags := 0
	var initial int64
	var interval int64

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_timerfd_settime_ns_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	fd = PyObject_AsFileDescriptor(ts, args[0])
	if fd < 0 {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if !args[1].IsNULL() {
		flags = PyLong_AsInt(ts, args[1])
		if flags == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !args[2].IsNULL() {
		initial = PyLong_AsLongLong(ts, args[2])
		if initial == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	interval = PyLong_AsLongLong(ts, args[3])
	if interval == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
skip_optional_kwonly:
	return_value = os_timerfd_settime_ns_impl(ts, module, fd, flags, initial, interval)

exit:
	return return_value
}

const os_timerfd_gettime__doc__ = "timerfd_gettime($module, fd, /)\n" +
	"--\n" +
	"\n" +
	"Return a tuple of a timer file descriptor's (next expiration, interval) in float seconds.\n" +
	"\n" +
	"  fd\n" +
	"    A timer file descriptor."

var OS_TIMERFD_GETTIME_METHODDEF = PyMethodDef{MlName: "timerfd_gettime", MlMeth: methO(os_timerfd_gettime), MlFlags: METH_O, MlDoc: os_timerfd_gettime__doc__}

// os_timerfd_gettime parses the argument of timerfd_gettime (Argument Clinic).
func os_timerfd_gettime(ts *ThreadState, module Value, arg Value) Value {
	var return_value Value
	var fd int

	fd = PyObject_AsFileDescriptor(ts, arg)
	if fd < 0 {
		goto exit
	}
	return_value = os_timerfd_gettime_impl(ts, module, fd)

exit:
	return return_value
}

const os_timerfd_gettime_ns__doc__ = "timerfd_gettime_ns($module, fd, /)\n" +
	"--\n" +
	"\n" +
	"Return a tuple of a timer file descriptor's (next expiration, interval) in nanoseconds.\n" +
	"\n" +
	"  fd\n" +
	"    A timer file descriptor."

var OS_TIMERFD_GETTIME_NS_METHODDEF = PyMethodDef{MlName: "timerfd_gettime_ns", MlMeth: methO(os_timerfd_gettime_ns), MlFlags: METH_O, MlDoc: os_timerfd_gettime_ns__doc__}

// os_timerfd_gettime_ns parses the argument of timerfd_gettime_ns (Argument Clinic).
func os_timerfd_gettime_ns(ts *ThreadState, module Value, arg Value) Value {
	var return_value Value
	var fd int

	fd = PyObject_AsFileDescriptor(ts, arg)
	if fd < 0 {
		goto exit
	}
	return_value = os_timerfd_gettime_ns_impl(ts, module, fd)

exit:
	return return_value
}

const os_getrandom__doc__ = "getrandom($module, /, size, flags=0)\n" +
	"--\n" +
	"\n" +
	"Obtain a series of random bytes."

var OS_GETRANDOM_METHODDEF = PyMethodDef{MlName: "getrandom", MlMeth: methFastcallKw(os_getrandom), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_getrandom__doc__}

var os_getrandom_parser = _PyArg_Parser{keywords: []string{"size", "flags"}, fname: "getrandom"}

// os_getrandom parses the arguments of getrandom (Argument Clinic).
func os_getrandom(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value
	var argsbuf [2]Value
	noptargs := len(args) - 1 // nargs + len(kwnames) - 1
	var size int
	flags := 0

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_getrandom_parser,
		/*minpos*/ 1 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args[0])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		size = ival
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	flags = PyLong_AsInt(ts, args[1])
	if flags == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
skip_optional_pos:
	return_value = os_getrandom_impl(ts, module, size, flags)

exit:
	return return_value
}
