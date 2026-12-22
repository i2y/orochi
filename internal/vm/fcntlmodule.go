//go:build darwin || linux

// Translates Modules/fcntlmodule.c and Modules/clinic/fcntlmodule.c.h of
// CPython 3.15.3: the fcntl module. fcntlmodule_darwin.go and
// fcntlmodule_linux.go hold what the platforms' headers and C libraries
// give it: the constants of all_ins and the C library's fcntl and ioctl.
//
// orochi: how this differs from CPython:
//   - errno is the field errno of the thread state, ts.errno, as in
//     fileutils.go and posixmodule.go: fcntl, ioctl and flock (in
//     fcntlmodule_darwin.go and fcntlmodule_linux.go) set it where the C
//     library sets errno.
//   - Py_BEGIN_ALLOW_THREADS and Py_END_ALLOW_THREADS are
//     PyEval_SaveThread and PyEval_RestoreThread (ceval_gil.go).
//   - C's fcntl and ioctl take their third argument through varargs, an
//     int or a pointer. Go has a function for each: fcntl and fcntl_ptr,
//     ioctl and ioctl_ptr. The pointers point to Go memory (the arrays buf
//     of fcntl_fcntl_impl and fcntl_ioctl_impl, a struct flock, the memory
//     of a buffer), which the call keeps in place.
//   - fcntl_PyArg_Parse does what PyArg_Parse(arg, "I", &int_arg) and
//     PyArg_Parse(arg, "i", &int_arg) do (convertitem and vgetargs1's
//     error for its one argument); the "s*" unit of PyArg_Parse is
//     getargs.go's own.
//   - The calls that can wait, for a lock (fcntl with F_SETLKW, flock,
//     lockf) or for a device (ioctl, such as TIOCDRAIN of a terminal), are
//     made with intr_call (signalmodule_eintr.go), so that a signal
//     interrupts them as EINTR does in C.
//   - all_ins adds the constants of fcntl_all_ins_constants, the macros of
//     the #ifdef blocks of all_ins that the platform's headers define, in
//     their order (PyModule_AddIntMacro is PyModule_AddIntConstant). C's
//     guard and all_ins are fcntl_guard and fcntl_all_ins, module_doc is
//     fcntl_module_doc: other files of the package use those names.
//   - The module is built on darwin and linux only (the build constraint
//     above): CPython has no fcntl module on Windows.

package vm

import (
	"bytes"
	"encoding/binary"
	"unsafe"

	"golang.org/x/sys/unix"
)

/* fcntl module */

// GUARDSZ is the size of fcntl_guard.
const GUARDSZ = 8

// NUL followed by random bytes.
var fcntl_guard = [GUARDSZ]byte{0x00, 0xfa, 0x69, 0xc4, 0x67, 0xa3, 0x6c, 0x58}

// HAVE_FLOCK and HAVE_LARGEFILE_SUPPORT are pyconfig.h's for darwin and
// linux: both have flock, and off_t is no larger than long.
const (
	HAVE_FLOCK             = true
	HAVE_LARGEFILE_SUPPORT = false
)

// fcntl_PyArg_Parse is PyArg_Parse(arg, format, ptrs...) for a format of
// one unit that getargs.go converts ("I", "i"): vgetargs1 with
// FLAG_COMPAT, whose min and max are 1. orochi: see the header.
func fcntl_PyArg_Parse(ts *ThreadState, arg Value, format string, ptrs ...any) bool {
	var levels [32]int
	pos := 0
	msg := convertitem(ts, arg, format, &pos, &argsCursor{ptrs: ptrs}, levels[:])
	if msg == "" {
		return true
	}
	seterror(ts, levels[0], msg, levels[1:], "", false, "", false)
	return false
}

/*[clinic input]
module fcntl
[clinic start generated code]*/

// fcntl.fcntl
//
//	fd: fildes
//	cmd as code: int
//	arg: object(c_default='NULL') = 0
//	/
//
// Perform the operation cmd on file descriptor fd.
func fcntl_fcntl_impl(ts *ThreadState, module Value, fd int, code int, arg Value) Value {
	var ret int
	async_err := 0

	auditArg := arg
	if auditArg.IsNULL() {
		auditArg = Py_None
	}
	if PySys_Audit(ts, "fcntl.fcntl", fd, code, auditArg) < 0 {
		return NULL
	}
	if !sandboxFdUse(ts, fd) { // orochi: sandbox_fds.go
		return NULL
	}
	defer sandboxFdDone(ts, fd)
	var cmd sbCommand
	if ts.interp.sandbox != nil {
		cmd = sandboxFcntl(code)
		if sandboxDeniesFdChange(ts, fd, cmd.class) {
			// orochi: a change of the file, or signals (sandbox.go).
			return NULL
		}
	}

	if arg.IsNULL() || PyIndex_Check(arg) {
		if !sandboxArgument(ts, cmd, sbArgNumber) { // orochi: sandbox_unix.go
			return NULL
		}
		var int_arg uint32 = 0
		if !arg.IsNULL() {
			var buf [4]byte
			if !pyLong_AsNativeBytesUnsigned(ts, arg, buf[:]) {
				return NULL
			}
			int_arg = binary.NativeEndian.Uint32(buf[:])
		}

		for {
			_save := PyEval_SaveThread(ts)
			ret = fcntl(ts, fd, code, int(int32(int_arg)))
			if code == unix.F_DUPFD || code == unix.F_DUPFD_CLOEXEC {
				restore_or_close(_save, ret)
			} else {
				PyEval_RestoreThread(_save)
			}
			if !(ret == -1 && ts.errno == EINTR) {
				break
			}
			if async_err = PyErr_CheckSignals(ts); async_err != 0 {
				break
			}
		}
		if ret < 0 {
			if async_err == 0 {
				return PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
			}
			return NULL
		}
		if code == unix.F_DUPFD || code == unix.F_DUPFD_CLOEXEC {
			sandboxFdAdd(ts, ret) // orochi: the code's (sandbox_fds.go)
		}
		return PyLong_FromLong(int64(ret))
	}
	if PyUnicode_Check(arg) || PyObject_CheckBuffer(arg) {
		var view Py_buffer
		const FCNTL_BUFSZ = 1024
		/* argument plus NUL byte plus guard to detect a buffer overflow */
		var buf [FCNTL_BUFSZ + GUARDSZ]byte

		if !PyArg_Parse(ts, arg, "s*", &view) {
			return NULL
		}
		len_ := view.Len
		if !sandboxArgument(ts, cmd, len_) { // orochi: sandbox_unix.go
			PyBuffer_Release(ts, &view)
			return NULL
		}
		if len_ <= FCNTL_BUFSZ {
			copyBuffer(buf[:len_], view.Buf[:len_])
			copy(buf[len_:], fcntl_guard[:])
			PyBuffer_Release(ts, &view)

			for {
				e := eintr_start_restartable(ts)
				ts.lockFd = fd + 1
				_save := PyEval_SaveThread(ts)
				ret = intr_call(ts, e, intr_again, func() int { return fcntl_ptr(ts, fd, code, unsafe.Pointer(&buf[0])) })
				PyEval_RestoreThread(_save)
				ts.lockFd = 0
				if !(ret == -1 && ts.errno == EINTR) {
					break
				}
				if async_err = PyErr_CheckSignals(ts); async_err != 0 {
					break
				}
			}
			if ret < 0 {
				if async_err == 0 {
					return PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
				}
				return NULL
			}
			if !bytes.Equal(buf[len_:len_+GUARDSZ], fcntl_guard[:]) {
				PyErr_SetString(ts, PyExc_SystemError,
					"Possible stack corruption in fcntl() due to "+
						"buffer overflow. "+
						"Provide an argument of sufficient size as "+
						"determined by the operation.")
				return NULL
			}
			return PyBytes_FromStringAndSize(string(buf[:len_]))
		}

		// CPython 3.15 uses a PyBytesWriter for an argument larger than
		// FCNTL_BUFSZ: no length limit, with the writer's trailing NUL as
		// the overflow check.
		large := make([]byte, len_+1)
		copyBuffer(large[:len_], view.Buf[:len_])
		PyBuffer_Release(ts, &view)
		for {
			e := eintr_start_restartable(ts)
			ts.lockFd = fd + 1
			_save := PyEval_SaveThread(ts)
			ret = intr_call(ts, e, intr_again, func() int { return fcntl_ptr(ts, fd, code, unsafe.Pointer(&large[0])) })
			PyEval_RestoreThread(_save)
			ts.lockFd = 0
			if !(ret == -1 && ts.errno == EINTR) {
				break
			}
			if async_err = PyErr_CheckSignals(ts); async_err != 0 {
				break
			}
		}
		if ret < 0 {
			if async_err == 0 {
				return PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
			}
			return NULL
		}
		if large[len_] != 0 {
			PyErr_SetString(ts, PyExc_SystemError,
				"Memory corruption in fcntl() due to "+
					"buffer overflow. "+
					"Provide an argument of sufficient size as "+
					"determined by the operation.")
			return NULL
		}
		return PyBytes_FromStringAndSize(string(large[:len_]))
	}
	return PyErr_Format(ts, PyExc_TypeError,
		"fcntl() argument 3 must be an integer, "+
			"a bytes-like object, or a string, not %T",
		arg)
}

// fcntl.ioctl
//
//	fd: fildes
//	request as code: unsigned_long(bitwise=True)
//	arg: object(c_default='NULL') = 0
//	mutate_flag as mutate_arg: bool = True
//	/
//
// Perform the operation request on file descriptor fd.
func fcntl_ioctl_impl(ts *ThreadState, module Value, fd int, code uint64, arg Value,
	mutate_arg int) Value {
	/* We use the unsigned non-checked 'I' format for the 'code' parameter
	   because the system expects it to be a 32bit bit field value
	   regardless of it being passed as an int or unsigned long on
	   various platforms.  See the termios.TIOCSWINSZ constant across
	   platforms for an example of this.

	   If any of the 64bit platforms ever decide to use more than 32bits
	   in their unsigned long ioctl codes this will break and need
	   special casing based on the platform being built on.
	*/
	var ret int
	async_err := 0

	auditArg := arg
	if auditArg.IsNULL() {
		auditArg = Py_None
	}
	if PySys_Audit(ts, "fcntl.ioctl", fd, PyLong_FromUnsignedLong(code), auditArg) < 0 {
		return NULL
	}
	if !sandboxFdUse(ts, fd) { // orochi: sandbox_fds.go
		return NULL
	}
	defer sandboxFdDone(ts, fd)
	var cmd sbCommand
	if ts.interp.sandbox != nil {
		cmd = sandboxIoctl(code)
		if sandboxDeniesFdChange(ts, fd, cmd.class) {
			// orochi: a change of the file or the device, or the input of a
			// terminal (sandbox.go).
			return NULL
		}
	}

	if arg.IsNULL() || PyIndex_Check(arg) {
		if !sandboxArgument(ts, cmd, sbArgNumber) { // orochi: sandbox_unix.go
			return NULL
		}
		int_arg := 0
		if !arg.IsNULL() {
			if !fcntl_PyArg_Parse(ts, arg, "i", &int_arg) {
				return NULL
			}
		}
		if ts.interp.sandbox != nil && cmd.arg == sbArgFd {
			// orochi: the second descriptor is the code's too (sandbox_fds.go).
			if !sandboxFdUse(ts, int_arg) {
				return NULL
			}
			defer sandboxFdDone(ts, int_arg)
		}

		for {
			e := eintr_start_restartable(ts)
			_save := PyEval_SaveThread(ts)
			ret = intr_call(ts, e, intr_again, func() int { return ioctl(ts, fd, code, int_arg) })
			PyEval_RestoreThread(_save)
			if !(ret == -1 && ts.errno == EINTR) {
				break
			}
			if async_err = PyErr_CheckSignals(ts); async_err != 0 {
				break
			}
		}
		if ret < 0 {
			if async_err == 0 {
				return PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
			}
			return NULL
		}
		return PyLong_FromLong(int64(ret))
	}
	if PyUnicode_Check(arg) || PyObject_CheckBuffer(arg) {
		var view Py_buffer
		const IOCTL_BUFSZ = 1024
		/* argument plus NUL byte plus guard to detect a buffer overflow */
		var buf [IOCTL_BUFSZ + GUARDSZ]byte
		if mutate_arg != 0 && !PyBytes_Check(arg) && !PyUnicode_Check(arg) {
			if PyObject_GetBuffer(ts, arg, &view, PyBUF_WRITABLE) == 0 {
				len_ := view.Len
				if !sandboxArgument(ts, cmd, len_) { // orochi: sandbox_unix.go
					PyBuffer_Release(ts, &view)
					return NULL
				}
				// orochi: ptr is the memory of the buffer, or buf;
				// copied says which (C compares ptr with buf).
				var ptr unsafe.Pointer
				copied := false
				if len_ <= IOCTL_BUFSZ {
					copyBuffer(buf[:len_], view.Buf[:len_])
					copy(buf[len_:], fcntl_guard[:])
					ptr = unsafe.Pointer(&buf[0])
					copied = true
				} else {
					ptr = unsafe.Pointer(&view.Buf[0])
				}
				for {
					e := eintr_start_restartable(ts)
					_save := PyEval_SaveThread(ts)
					ret = intr_call(ts, e, intr_again, func() int { return ioctl_ptr(ts, fd, code, ptr) })
					PyEval_RestoreThread(_save)
					if !(ret == -1 && ts.errno == EINTR) {
						break
					}
					if async_err = PyErr_CheckSignals(ts); async_err != 0 {
						break
					}
				}
				if ret < 0 {
					if async_err == 0 {
						PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
					}
					PyBuffer_Release(ts, &view)
					return NULL
				}
				if copied {
					copyBuffer(view.Buf[:len_], buf[:len_])
				}
				PyBuffer_Release(ts, &view)
				if copied && !bytes.Equal(buf[len_:len_+GUARDSZ], fcntl_guard[:]) {
					PyErr_SetString(ts, PyExc_SystemError,
						"Possible stack corruption in ioctl() due to "+
							"buffer overflow. "+
							"Provide a writable buffer argument of "+
							"sufficient size as determined by "+
							"the operation.")
					return NULL
				}
				return PyLong_FromLong(int64(ret))
			}
			if !PyErr_ExceptionMatches(ts, PyExc_BufferError) {
				return NULL
			}
			PyErr_Clear(ts)
		}

		if !PyArg_Parse(ts, arg, "s*", &view) {
			return NULL
		}
		len_ := view.Len
		if !sandboxArgument(ts, cmd, len_) { // orochi: sandbox_unix.go
			PyBuffer_Release(ts, &view)
			return NULL
		}
		if len_ <= IOCTL_BUFSZ {
			copyBuffer(buf[:len_], view.Buf[:len_])
			copy(buf[len_:], fcntl_guard[:])
			PyBuffer_Release(ts, &view)

			for {
				e := eintr_start_restartable(ts)
				_save := PyEval_SaveThread(ts)
				ret = intr_call(ts, e, intr_again, func() int { return ioctl_ptr(ts, fd, code, unsafe.Pointer(&buf[0])) })
				PyEval_RestoreThread(_save)
				if !(ret == -1 && ts.errno == EINTR) {
					break
				}
				if async_err = PyErr_CheckSignals(ts); async_err != 0 {
					break
				}
			}
			if ret < 0 {
				if async_err == 0 {
					return PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
				}
				return NULL
			}
			if !bytes.Equal(buf[len_:len_+GUARDSZ], fcntl_guard[:]) {
				PyErr_SetString(ts, PyExc_SystemError,
					"Possible stack corruption in ioctl() due to "+
						"buffer overflow. "+
						"Provide an argument of sufficient size as "+
						"determined by the operation.")
				return NULL
			}
			return PyBytes_FromStringAndSize(string(buf[:len_]))
		}

		// As in fcntl_fcntl_impl: CPython 3.15 uses a PyBytesWriter for
		// an argument larger than IOCTL_BUFSZ, with no length limit.
		large := make([]byte, len_+1)
		copyBuffer(large[:len_], view.Buf[:len_])
		PyBuffer_Release(ts, &view)
		for {
			e := eintr_start_restartable(ts)
			_save := PyEval_SaveThread(ts)
			ret = intr_call(ts, e, intr_again, func() int { return ioctl_ptr(ts, fd, code, unsafe.Pointer(&large[0])) })
			PyEval_RestoreThread(_save)
			if !(ret == -1 && ts.errno == EINTR) {
				break
			}
			if async_err = PyErr_CheckSignals(ts); async_err != 0 {
				break
			}
		}
		if ret < 0 {
			if async_err == 0 {
				return PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
			}
			return NULL
		}
		if large[len_] != 0 {
			PyErr_SetString(ts, PyExc_SystemError,
				"Memory corruption in ioctl() due to "+
					"buffer overflow. "+
					"Provide an argument of sufficient size as "+
					"determined by the operation.")
			return NULL
		}
		return PyBytes_FromStringAndSize(string(large[:len_]))
	}
	return PyErr_Format(ts, PyExc_TypeError,
		"ioctl() argument 3 must be an integer, "+
			"a bytes-like object, or a string, not %T",
		arg)
}

// fcntl.flock
//
//	fd: fildes
//	operation as code: int
//	/
//
// Perform the lock operation on file descriptor fd.
func fcntl_flock_impl(ts *ThreadState, module Value, fd int, code int) Value {
	var ret int
	async_err := 0

	if PySys_Audit(ts, "fcntl.flock", fd, code) < 0 {
		return NULL
	}
	if !sandboxFdUse(ts, fd) { // orochi: sandbox_fds.go
		return NULL
	}
	defer sandboxFdDone(ts, fd)
	if sandboxDeniesValue(ts, code&^LOCK_NB, LOCK_SH, LOCK_EX, LOCK_UN) { // orochi: sandbox.go
		return NULL
	}

	if HAVE_FLOCK {
		if flockDropped(ts, fd, code) { // orochi: dropped_files.go
			return Py_None
		}
		for {
			e := eintr_start_restartable(ts)
			ts.lockFd = fd + 1
			_save := PyEval_SaveThread(ts)
			ret = intr_call(ts, e, intr_again, func() int { return flock(ts, fd, code) })
			PyEval_RestoreThread(_save)
			ts.lockFd = 0
			if !(ret == -1 && ts.errno == EINTR) {
				break
			}
			if async_err = PyErr_CheckSignals(ts); async_err != 0 {
				break
			}
		}
	} else {
		var l flock_t
		if code == LOCK_UN {
			l.Type = F_UNLCK
		} else if code&LOCK_SH != 0 {
			l.Type = F_RDLCK
		} else if code&LOCK_EX != 0 {
			l.Type = F_WRLCK
		} else {
			PyErr_SetString(ts, PyExc_ValueError,
				"unrecognized flock argument")
			return NULL
		}
		l.Whence, l.Start, l.Len = 0, 0, 0
		cmd := F_SETLKW
		if code&LOCK_NB != 0 {
			cmd = F_SETLK
		}
		for {
			e := eintr_start_restartable(ts)
			ts.lockFd = fd + 1
			_save := PyEval_SaveThread(ts)
			ret = intr_call(ts, e, intr_again, func() int { return fcntl_ptr(ts, fd, cmd, unsafe.Pointer(&l)) })
			PyEval_RestoreThread(_save)
			ts.lockFd = 0
			if !(ret == -1 && ts.errno == EINTR) {
				break
			}
			if async_err = PyErr_CheckSignals(ts); async_err != 0 {
				break
			}
		}
	} /* HAVE_FLOCK */
	if ret < 0 {
		if async_err == 0 {
			return PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
		}
		return NULL
	}
	return Py_None
}

// fcntl.lockf
//
//	fd: fildes
//	cmd as code: int
//	len as lenobj: object(c_default='NULL') = 0
//	start as startobj: object(c_default='NULL') = 0
//	whence: int = 0
//	/
//
// A wrapper around the fcntl() locking calls.
func fcntl_lockf_impl(ts *ThreadState, module Value, fd int, code int, lenobj Value,
	startobj Value, whence int) Value {
	var ret int
	async_err := 0

	lenArg, startArg := lenobj, startobj
	if lenArg.IsNULL() {
		lenArg = Py_None
	}
	if startArg.IsNULL() {
		startArg = Py_None
	}
	if PySys_Audit(ts, "fcntl.lockf", fd, code, lenArg, startArg, whence) < 0 {
		return NULL
	}
	if !sandboxFdUse(ts, fd) { // orochi: sandbox_fds.go
		return NULL
	}
	defer sandboxFdDone(ts, fd)
	if sandboxDeniesValue(ts, whence, unix.SEEK_SET, unix.SEEK_CUR, unix.SEEK_END) { // orochi: sandbox.go
		return NULL
	}

	{
		var l flock_t
		if code == LOCK_UN {
			l.Type = F_UNLCK
		} else if code&LOCK_SH != 0 {
			l.Type = F_RDLCK
		} else if code&LOCK_EX != 0 {
			l.Type = F_WRLCK
		} else {
			PyErr_SetString(ts, PyExc_ValueError,
				"unrecognized lockf argument")
			return NULL
		}
		l.Start, l.Len = 0, 0
		if !startobj.IsNULL() {
			if !HAVE_LARGEFILE_SUPPORT {
				l.Start = PyLong_AsLong(ts, startobj)
			} else if PyLong_Check(startobj) {
				l.Start = PyLong_AsLongLong(ts, startobj)
			} else {
				l.Start = PyLong_AsLong(ts, startobj)
			}
			if PyErr_Occurred(ts) != nil {
				return NULL
			}
		}
		if !lenobj.IsNULL() {
			if !HAVE_LARGEFILE_SUPPORT {
				l.Len = PyLong_AsLong(ts, lenobj)
			} else if PyLong_Check(lenobj) {
				l.Len = PyLong_AsLongLong(ts, lenobj)
			} else {
				l.Len = PyLong_AsLong(ts, lenobj)
			}
			if PyErr_Occurred(ts) != nil {
				return NULL
			}
		}
		l.Whence = int16(whence)
		cmd := F_SETLKW
		if code&LOCK_NB != 0 {
			cmd = F_SETLK
		}
		for {
			e := eintr_start_restartable(ts)
			ts.lockFd = fd + 1
			_save := PyEval_SaveThread(ts)
			ret = intr_call(ts, e, intr_again, func() int { return fcntl_ptr(ts, fd, cmd, unsafe.Pointer(&l)) })
			PyEval_RestoreThread(_save)
			ts.lockFd = 0
			if !(ret == -1 && ts.errno == EINTR) {
				break
			}
			if async_err = PyErr_CheckSignals(ts); async_err != 0 {
				break
			}
		}
	}
	if ret < 0 {
		if async_err == 0 {
			return PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
		}
		return NULL
	}
	return Py_None
}

/* --- Modules/clinic/fcntlmodule.c.h ---------------------------------- */

const fcntl_fcntl__doc__ = "fcntl($module, fd, cmd, arg=0, /)\n" +
	"--\n" +
	"\n" +
	"Perform the operation cmd on file descriptor fd.\n" +
	"\n" +
	"The values used for cmd are operating system dependent, and are\n" +
	"available as constants in the fcntl module, using the same names as used\n" +
	"in the relevant C header files.  The argument arg is optional, and\n" +
	"defaults to 0; it may be an integer, a bytes-like object or a string.\n" +
	"If arg is given as a string, it will be encoded to binary using the\n" +
	"UTF-8 encoding.\n" +
	"\n" +
	"If the arg given is an integer or if none is specified, the result value\n" +
	"is an integer corresponding to the return value of the fcntl() call in\n" +
	"the C code.\n" +
	"\n" +
	"If arg is given as a bytes-like object, the return value of fcntl() is a\n" +
	"bytes object of that length, containing the resulting value put in the\n" +
	"arg buffer by the operating system."

// fcntl_fcntl is the clinic wrapper of fcntl.fcntl.
func fcntl_fcntl(ts *ThreadState, module Value, args []Value) Value {
	var return_value Value
	var fd int
	var code int
	var arg Value
	nargs := len(args)

	if !_PyArg_CheckPositional(ts, "fcntl", nargs, 2, 3) {
		goto exit
	}
	fd = PyObject_AsFileDescriptor(ts, args[0])
	if fd < 0 {
		goto exit
	}
	code = PyLong_AsInt(ts, args[1])
	if code == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	if nargs < 3 {
		goto skip_optional
	}
	arg = args[2]
skip_optional:
	return_value = fcntl_fcntl_impl(ts, module, fd, code, arg)

exit:
	return return_value
}

const fcntl_ioctl__doc__ = "ioctl($module, fd, request, arg=0, mutate_flag=True, /)\n" +
	"--\n" +
	"\n" +
	"Perform the operation request on file descriptor fd.\n" +
	"\n" +
	"The values used for request are operating system dependent, and are\n" +
	"available as constants in the fcntl or termios library modules, using\n" +
	"the same names as used in the relevant C header files.\n" +
	"\n" +
	"The argument arg is optional, and defaults to 0; it may be an integer, a\n" +
	"bytes-like object or a string.  If arg is given as a string, it will be\n" +
	"encoded to binary using the UTF-8 encoding.\n" +
	"\n" +
	"If the arg given is an integer or if none is specified, the result value\n" +
	"is an integer corresponding to the return value of the ioctl() call in\n" +
	"the C code.\n" +
	"\n" +
	"If the argument is a mutable buffer (such as a bytearray) and the\n" +
	"mutate_flag argument is true (default) then the buffer is (in effect)\n" +
	"passed to the operating system and changes made by the OS will be\n" +
	"reflected in the contents of the buffer after the call has returned.\n" +
	"The return value is the integer returned by the ioctl() system call.\n" +
	"\n" +
	"If the argument is a mutable buffer and the mutable_flag argument is\n" +
	"false, the behavior is as if an immutable buffer had been passed.\n" +
	"\n" +
	"If the argument is an immutable buffer then a copy of the buffer is\n" +
	"passed to the operating system and the return value is a bytes object of\n" +
	"the same length containing whatever the operating system put in the\n" +
	"buffer."

// fcntl_ioctl is the clinic wrapper of fcntl.ioctl.
func fcntl_ioctl(ts *ThreadState, module Value, args []Value) Value {
	var return_value Value
	var fd int
	var code uint64
	var arg Value
	mutate_arg := 1
	nargs := len(args)

	if !_PyArg_CheckPositional(ts, "ioctl", nargs, 2, 4) {
		goto exit
	}
	fd = PyObject_AsFileDescriptor(ts, args[0])
	if fd < 0 {
		goto exit
	}
	if !PyIndex_Check(args[1]) {
		_PyArg_BadArgument(ts, "ioctl", "argument 2", "int", args[1])
		goto exit
	}
	{
		var buf [8]byte
		if !pyLong_AsNativeBytesUnsigned(ts, args[1], buf[:]) {
			goto exit
		}
		code = binary.NativeEndian.Uint64(buf[:])
	}
	if nargs < 3 {
		goto skip_optional
	}
	arg = args[2]
	if nargs < 4 {
		goto skip_optional
	}
	mutate_arg = PyObject_IsTrue(ts, args[3])
	if mutate_arg < 0 {
		goto exit
	}
skip_optional:
	return_value = fcntl_ioctl_impl(ts, module, fd, code, arg, mutate_arg)

exit:
	return return_value
}

const fcntl_flock__doc__ = "flock($module, fd, operation, /)\n" +
	"--\n" +
	"\n" +
	"Perform the lock operation on file descriptor fd.\n" +
	"\n" +
	"See the Unix manual page for flock(2) for details (On some systems, this\n" +
	"function is emulated using fcntl())."

// fcntl_flock is the clinic wrapper of fcntl.flock.
func fcntl_flock(ts *ThreadState, module Value, args []Value) Value {
	var return_value Value
	var fd int
	var code int
	nargs := len(args)

	if !_PyArg_CheckPositional(ts, "flock", nargs, 2, 2) {
		goto exit
	}
	fd = PyObject_AsFileDescriptor(ts, args[0])
	if fd < 0 {
		goto exit
	}
	code = PyLong_AsInt(ts, args[1])
	if code == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = fcntl_flock_impl(ts, module, fd, code)

exit:
	return return_value
}

const fcntl_lockf__doc__ = "lockf($module, fd, cmd, len=0, start=0, whence=0, /)\n" +
	"--\n" +
	"\n" +
	"A wrapper around the fcntl() locking calls.\n" +
	"\n" +
	"fd is the file descriptor of the file to lock or unlock, and operation\n" +
	"is one of the following values:\n" +
	"\n" +
	"    LOCK_UN - unlock\n" +
	"    LOCK_SH - acquire a shared lock\n" +
	"    LOCK_EX - acquire an exclusive lock\n" +
	"\n" +
	"When operation is LOCK_SH or LOCK_EX, it can also be bitwise ORed with\n" +
	"LOCK_NB to avoid blocking on lock acquisition.  If LOCK_NB is used and\n" +
	"the lock cannot be acquired, an OSError will be raised and the exception\n" +
	"will have an errno attribute set to EACCES or EAGAIN (depending on the\n" +
	"operating system -- for portability, check for either value).\n" +
	"\n" +
	"len is the number of bytes to lock, with the default meaning to lock to\n" +
	"EOF.  start is the byte offset, relative to whence, to that the lock\n" +
	"starts.  whence is as with fileobj.seek(), specifically:\n" +
	"\n" +
	"    0 - relative to the start of the file (SEEK_SET)\n" +
	"    1 - relative to the current buffer position (SEEK_CUR)\n" +
	"    2 - relative to the end of the file (SEEK_END)"

// fcntl_lockf is the clinic wrapper of fcntl.lockf.
func fcntl_lockf(ts *ThreadState, module Value, args []Value) Value {
	var return_value Value
	var fd int
	var code int
	var lenobj Value
	var startobj Value
	whence := 0
	nargs := len(args)

	if !_PyArg_CheckPositional(ts, "lockf", nargs, 2, 5) {
		goto exit
	}
	fd = PyObject_AsFileDescriptor(ts, args[0])
	if fd < 0 {
		goto exit
	}
	code = PyLong_AsInt(ts, args[1])
	if code == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	if nargs < 3 {
		goto skip_optional
	}
	lenobj = args[2]
	if nargs < 4 {
		goto skip_optional
	}
	startobj = args[3]
	if nargs < 5 {
		goto skip_optional
	}
	whence = PyLong_AsInt(ts, args[4])
	if whence == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
skip_optional:
	return_value = fcntl_lockf_impl(ts, module, fd, code, lenobj, startobj, whence)

exit:
	return return_value
}

/* --- Modules/fcntlmodule.c ------------------------------------------- */

/* List of functions */

var fcntl_methods = []PyMethodDef{
	{MlName: "fcntl", MlMeth: methFastcall(fcntl_fcntl), MlFlags: METH_FASTCALL, MlDoc: fcntl_fcntl__doc__},
	{MlName: "ioctl", MlMeth: methFastcall(fcntl_ioctl), MlFlags: METH_FASTCALL, MlDoc: fcntl_ioctl__doc__},
	{MlName: "flock", MlMeth: methFastcall(fcntl_flock), MlFlags: METH_FASTCALL, MlDoc: fcntl_flock__doc__},
	{MlName: "lockf", MlMeth: methFastcall(fcntl_lockf), MlFlags: METH_FASTCALL, MlDoc: fcntl_lockf__doc__},
}

const fcntl_module_doc = "This module performs file control and I/O control on file\n" +
	"descriptors.  It is an interface to the fcntl() and ioctl() Unix\n" +
	"routines.  File descriptors can be obtained with the fileno() method of\n" +
	"a file or socket object."

/* Module initialisation */

// fcntl_all_ins adds the constants of the platform to the module m.
// orochi: see the header.
func fcntl_all_ins(ts *ThreadState, m Value) int {
	for _, c := range fcntl_all_ins_constants {
		if PyModule_AddIntConstant(ts, m, c.name, c.value) != 0 {
			return -1
		}
	}
	return 0
}

// fcntl_exec is the Py_mod_exec slot of the fcntl module.
func fcntl_exec(ts *ThreadState, module Value) int {
	if fcntl_all_ins(ts, module) < 0 {
		return -1
	}
	return 0
}

// fcntlmodule is the definition of the fcntl module.
var fcntlmodule = PyModuleDef{
	MName:    "fcntl",
	MDoc:     fcntl_module_doc,
	MMethods: fcntl_methods,
	MExec:    fcntl_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit_fcntl makes the fcntl module.
func PyInit_fcntl(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &fcntlmodule)
}

func init() {
	PyImport_AppendInittab("fcntl", PyInit_fcntl)
}
