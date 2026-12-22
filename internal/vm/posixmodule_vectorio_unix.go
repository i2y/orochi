//go:build darwin || linux

// The reads and writes of posixmodule.go with several buffers and at an
// offset: os.readv, os.writev, os.pwrite, os.preadv and os.pwritev of
// Modules/posixmodule.c and Modules/clinic/posixmodule.c.h (3.15.3). The
// calls with an offset and flags (preadv2 and pwritev2, which only linux
// has) are in posixmodule_vectorio_darwin.go and
// posixmodule_vectorio_linux.go.
//
// orochi: an iovec is the slice of the buffer that it describes, and
// golang.org/x/sys/unix makes the array of struct iovec that the system
// call takes. readv and writev wait for the descriptor as os.read and
// os.write do (signalmodule_eintr.go), so that a signal interrupts them.
// The calls with an offset work on files that can seek, which do not wait;
// but preadv2 and pwritev2 take the offset -1 for the position of the file
// (readv(2)), and with it they read and write pipes and sockets, and wait
// for them.

package vm

import (
	"unsafe"

	"golang.org/x/sys/unix"
)

// iov_setup gets the buffers of the cnt items of the sequence seq: their
// memory (the iovecs) and the buffers, for iov_cleanup, with ok false and
// an exception when it fails.
func iov_setup(ts *ThreadState, seq Value, cnt int, typ int) (iov [][]byte, buf []Py_buffer, ok bool) {
	// orochi: the arrays grow with the items got; a count whose arrays
	// have no room in memory fails before the first item, as in C.
	const size = int(unsafe.Sizeof(unix.Iovec{}) + unsafe.Sizeof(Py_buffer{}))
	if cnt > maxSsize/size || allocTooLarge(cnt*size) {
		PyErr_NoMemory(ts)
		return nil, nil, false
	}
	for i := range cnt {
		item := PySequence_GetItem(ts, seq, i)
		if item.IsNULL() {
			goto fail
		}
		buf = append(buf, Py_buffer{})
		if PyObject_GetBuffer(ts, item, &buf[i], typ) == -1 {
			buf = buf[:i]
			goto fail
		}
		iov = append(iov, buf[i].Buf[:buf[i].Len])
	}
	return iov, buf, true

fail:
	iov_cleanup(ts, buf)
	return nil, nil, false
}

// iov_cleanup releases the buffers of iov_setup.
func iov_cleanup(ts *ThreadState, buf []Py_buffer) {
	for i := range buf {
		PyBuffer_Release(ts, &buf[i])
	}
}

// iov_size returns the number of bytes of the buffers of iov.
func iov_size(iov [][]byte) int {
	size := 0
	for _, b := range iov {
		size += len(b)
	}
	return size
}

// iov_waits reports whether a call with the buffers of iov, an offset and
// flags waits for its descriptor: one at the position of the file.
func iov_waits(iov [][]byte, offset int64, flags int) bool {
	return HAVE_PREADV2 && offset == -1 && flags&RWF_NOWAIT == 0 && iov_size(iov) != 0
}

// os_readv_impl is os.readv (HAVE_READV): the number of bytes read, or -1
// with an exception.
func os_readv_impl(ts *ThreadState, module Value, fd int, buffers Value) int {
	var cnt, n int
	async_err := 0

	if !PySequence_Check(buffers) {
		PyErr_SetString(ts, PyExc_TypeError,
			"readv() arg 2 must be a sequence")
		return -1
	}

	cnt = PySequence_Size(ts, buffers)
	if cnt < 0 {
		return -1
	}

	iov, buf, ok := iov_setup(ts, buffers, cnt, PyBUF_WRITABLE)
	if !ok {
		return -1
	}
	defer iov_cleanup(ts, buf)

	if !sandboxFdUse(ts, fd) { // orochi: sandbox_fds.go
		return -1
	}
	defer sandboxFdDone(ts, fd)
	wait := iov_size(iov) != 0
	for {
		var e eintr
		if wait {
			e = eintr_start_restartable(ts)
		}
		_save := PyEval_SaveThread(ts)
		n = fd_call_intr(ts, e, fd, unix.POLLIN, func() int { return posix_result_n[int](ts)(unix.Readv(fd, iov)) })
		PyEval_RestoreThread(_save)
		if !(n < 0 && ts.errno == EINTR) {
			break
		}
		if async_err = PyErr_CheckSignals(ts); async_err != 0 {
			break
		}
	}

	if n < 0 {
		if async_err == 0 {
			posix_error(ts)
		}
		return -1
	}

	return n
}

// os_preadv_impl is os.preadv (HAVE_PREADV, HAVE_PREADV2): the number of
// bytes read, or -1 with an exception.
func os_preadv_impl(ts *ThreadState, module Value, fd int, buffers Value, offset int64, flags int) int {
	var cnt, n int
	async_err := 0

	if !PySequence_Check(buffers) {
		PyErr_SetString(ts, PyExc_TypeError,
			"preadv() arg 2 must be a sequence")
		return -1
	}

	cnt = PySequence_Size(ts, buffers)
	if cnt < 0 {
		return -1
	}

	if !HAVE_PREADV2 && flags != 0 {
		argument_unavailable_error(ts, "preadv2", "flags")
		return -1
	}

	if sandboxDeniesFlags(ts, flags, sandbox_rwf_flags) { // orochi: sandbox.go
		return -1
	}

	iov, buf, ok := iov_setup(ts, buffers, cnt, PyBUF_WRITABLE)
	if !ok {
		return -1
	}
	defer iov_cleanup(ts, buf)

	if !sandboxFdUse(ts, fd) { // orochi: sandbox_fds.go
		return -1
	}
	defer sandboxFdDone(ts, fd)
	wait := iov_waits(iov, offset, flags)
	for {
		var e eintr
		if wait {
			e = eintr_start_restartable(ts)
		}
		_save := PyEval_SaveThread(ts)
		n = fd_call_intr(ts, e, fd, unix.POLLIN, func() int { return posix_result_n[int](ts)(preadv2(fd, iov, offset, flags)) })
		PyEval_RestoreThread(_save)
		if !(n < 0 && ts.errno == EINTR) {
			break
		}
		if async_err = PyErr_CheckSignals(ts); async_err != 0 {
			break
		}
	}

	if n < 0 {
		if async_err == 0 {
			posix_error(ts)
		}
		return -1
	}

	return n
}

// os_writev_impl is os.writev (HAVE_WRITEV): the number of bytes written,
// or -1 with an exception.
func os_writev_impl(ts *ThreadState, module Value, fd int, buffers Value) int {
	var cnt, result int
	async_err := 0

	if !PySequence_Check(buffers) {
		PyErr_SetString(ts, PyExc_TypeError,
			"writev() arg 2 must be a sequence")
		return -1
	}
	cnt = PySequence_Size(ts, buffers)
	if cnt < 0 {
		return -1
	}

	iov, buf, ok := iov_setup(ts, buffers, cnt, PyBUF_SIMPLE)
	if !ok {
		return -1
	}
	defer iov_cleanup(ts, buf)

	if !sandboxFdUse(ts, fd) { // orochi: sandbox_fds.go
		return -1
	}
	defer sandboxFdDone(ts, fd)
	wait := iov_size(iov) != 0
	size := iov_size(iov)
	for {
		var e eintr
		if wait {
			e = eintr_start_restartable(ts)
		}
		_save := PyEval_SaveThread(ts)
		result = fd_write_intr(ts, e, fd, size, func() int { return posix_result_n[int](ts)(unix.Writev(fd, iov)) })
		PyEval_RestoreThread(_save)
		if !(result < 0 && ts.errno == EINTR) {
			break
		}
		if async_err = PyErr_CheckSignals(ts); async_err != 0 {
			break
		}
	}

	if result < 0 && async_err == 0 {
		posix_error(ts)
	}

	return result
}

// os_pwrite_impl is os.pwrite (HAVE_PWRITE): the number of bytes written,
// or -1 with an exception.
func os_pwrite_impl(ts *ThreadState, module Value, fd int, buffer *Py_buffer, offset int64) int {
	var size int
	async_err := 0

	if !sandboxFdUse(ts, fd) { // orochi: sandbox_fds.go
		return -1
	}
	defer sandboxFdDone(ts, fd)
	for {
		_save := PyEval_SaveThread(ts)
		size = posix_result_n[int](ts)(unix.Pwrite(fd, buffer.Buf[:buffer.Len], offset))
		PyEval_RestoreThread(_save)
		if !(size < 0 && ts.errno == EINTR) {
			break
		}
		if async_err = PyErr_CheckSignals(ts); async_err != 0 {
			break
		}
	}

	if size < 0 && async_err == 0 {
		posix_error(ts)
	}
	return size
}

// os_pwritev_impl is os.pwritev (HAVE_PWRITEV, HAVE_PWRITEV2): the number
// of bytes written, or -1 with an exception.
func os_pwritev_impl(ts *ThreadState, module Value, fd int, buffers Value, offset int64, flags int) int {
	var cnt, result int
	async_err := 0

	if !PySequence_Check(buffers) {
		PyErr_SetString(ts, PyExc_TypeError,
			"pwritev() arg 2 must be a sequence")
		return -1
	}

	cnt = PySequence_Size(ts, buffers)
	if cnt < 0 {
		return -1
	}

	if !HAVE_PWRITEV2 && flags != 0 {
		argument_unavailable_error(ts, "pwritev2", "flags")
		return -1
	}
	if sandboxDeniesFlags(ts, flags, sandbox_rwf_flags) { // orochi: sandbox.go
		return -1
	}

	iov, buf, ok := iov_setup(ts, buffers, cnt, PyBUF_SIMPLE)
	if !ok {
		return -1
	}
	defer iov_cleanup(ts, buf)

	if !sandboxFdUse(ts, fd) { // orochi: sandbox_fds.go
		return -1
	}
	defer sandboxFdDone(ts, fd)
	wait := iov_waits(iov, offset, flags)
	size := iov_size(iov)
	for {
		var e eintr
		if wait {
			e = eintr_start_restartable(ts)
		}
		_save := PyEval_SaveThread(ts)
		result = fd_write_intr(ts, e, fd, size, func() int { return posix_result_n[int](ts)(pwritev2(fd, iov, offset, flags)) })
		PyEval_RestoreThread(_save)
		if !(result < 0 && ts.errno == EINTR) {
			break
		}
		if async_err = PyErr_CheckSignals(ts); async_err != 0 {
			break
		}
	}

	if result < 0 {
		if async_err == 0 {
			posix_error(ts)
		}
		result = -1
	}

	return result
}

const os_readv__doc__ = "readv($module, fd, buffers, /)\n" +
	"--\n" +
	"\n" +
	"Read from a file descriptor fd into an iterable of buffers.\n" +
	"\n" +
	"The buffers should be mutable buffers accepting bytes.\n" +
	"readv will transfer data into each buffer until it is full\n" +
	"and then move on to the next buffer in the sequence to hold\n" +
	"the rest of the data.\n" +
	"\n" +
	"readv returns the total number of bytes read,\n" +
	"which may be less than the total capacity of all the buffers."

var OS_READV_METHODDEF = PyMethodDef{MlName: "readv", MlMeth: methFastcall(os_readv), MlFlags: METH_FASTCALL, MlDoc: os_readv__doc__}

// os_readv parses the arguments of readv (Argument Clinic).
func os_readv(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	var return_value Value
	var fd int
	var buffers Value
	var _return_value int

	if !_PyArg_CheckPositional(ts, "readv", nargs, 2, 2) {
		goto exit
	}
	fd = PyLong_AsInt(ts, args[0])
	if fd == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	buffers = args[1]
	_return_value = os_readv_impl(ts, module, fd, buffers)
	if _return_value == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyLong_FromSsize_t(_return_value)

exit:
	return return_value
}

const os_preadv__doc__ = "preadv($module, fd, buffers, offset, flags=0, /)\n" +
	"--\n" +
	"\n" +
	"Reads from a file descriptor into a number of mutable bytes-like objects.\n" +
	"\n" +
	"Combines the functionality of readv() and pread().  As readv(), it will\n" +
	"transfer data into each buffer until it is full and then move on to the\n" +
	"next buffer in the sequence to hold the rest of the data.  Its fourth\n" +
	"argument, specifies the file offset at which the input operation is to\n" +
	"be performed.  It will return the total number of bytes read (which can\n" +
	"be less than the total capacity of all the objects).\n" +
	"\n" +
	"The flags argument contains a bitwise OR of zero or more of the\n" +
	"following flags:\n" +
	"\n" +
	"- RWF_HIPRI\n" +
	"- RWF_NOWAIT\n" +
	"- RWF_DONTCACHE\n" +
	"\n" +
	"Using non-zero flags requires Linux 4.6 or newer."

var OS_PREADV_METHODDEF = PyMethodDef{MlName: "preadv", MlMeth: methFastcall(os_preadv), MlFlags: METH_FASTCALL, MlDoc: os_preadv__doc__}

// os_preadv parses the arguments of preadv (Argument Clinic).
func os_preadv(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	var return_value Value
	var fd int
	var buffers Value
	var offset int64
	flags := 0
	var _return_value int

	if !_PyArg_CheckPositional(ts, "preadv", nargs, 3, 4) {
		goto exit
	}
	fd = PyLong_AsInt(ts, args[0])
	if fd == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	buffers = args[1]
	if Py_off_t_converter(ts, args[2], &offset) == 0 {
		goto exit
	}
	if nargs < 4 {
		goto skip_optional
	}
	flags = PyLong_AsInt(ts, args[3])
	if flags == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
skip_optional:
	_return_value = os_preadv_impl(ts, module, fd, buffers, offset, flags)
	if _return_value == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyLong_FromSsize_t(_return_value)

exit:
	return return_value
}

const os_writev__doc__ = "writev($module, fd, buffers, /)\n" +
	"--\n" +
	"\n" +
	"Iterate over buffers, and write the contents of each to a file descriptor.\n" +
	"\n" +
	"Returns the total number of bytes written.\n" +
	"buffers must be a sequence of bytes-like objects."

var OS_WRITEV_METHODDEF = PyMethodDef{MlName: "writev", MlMeth: methFastcall(os_writev), MlFlags: METH_FASTCALL, MlDoc: os_writev__doc__}

// os_writev parses the arguments of writev (Argument Clinic).
func os_writev(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	var return_value Value
	var fd int
	var buffers Value
	var _return_value int

	if !_PyArg_CheckPositional(ts, "writev", nargs, 2, 2) {
		goto exit
	}
	fd = PyLong_AsInt(ts, args[0])
	if fd == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	buffers = args[1]
	_return_value = os_writev_impl(ts, module, fd, buffers)
	if _return_value == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyLong_FromSsize_t(_return_value)

exit:
	return return_value
}

const os_pwrite__doc__ = "pwrite($module, fd, buffer, offset, /)\n" +
	"--\n" +
	"\n" +
	"Write bytes to a file descriptor starting at a particular offset.\n" +
	"\n" +
	"Write buffer to fd, starting at offset bytes from the beginning of\n" +
	"the file.  Returns the number of bytes written.  Does not change the\n" +
	"current file offset."

var OS_PWRITE_METHODDEF = PyMethodDef{MlName: "pwrite", MlMeth: methFastcall(os_pwrite), MlFlags: METH_FASTCALL, MlDoc: os_pwrite__doc__}

// os_pwrite parses the arguments of pwrite (Argument Clinic).
func os_pwrite(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	var return_value Value
	var fd int
	var buffer Py_buffer
	var offset int64
	var _return_value int

	if !_PyArg_CheckPositional(ts, "pwrite", nargs, 3, 3) {
		goto exit
	}
	fd = PyLong_AsInt(ts, args[0])
	if fd == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	if PyObject_GetBuffer(ts, args[1], &buffer, PyBUF_SIMPLE) != 0 {
		goto exit
	}
	if Py_off_t_converter(ts, args[2], &offset) == 0 {
		goto exit
	}
	_return_value = os_pwrite_impl(ts, module, fd, &buffer, offset)
	if _return_value == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyLong_FromSsize_t(_return_value)

exit:
	/* Cleanup for buffer */
	if !buffer.Obj.IsNULL() {
		PyBuffer_Release(ts, &buffer)
	}
	return return_value
}

const os_pwritev__doc__ = "pwritev($module, fd, buffers, offset, flags=0, /)\n" +
	"--\n" +
	"\n" +
	"Writes the contents of bytes-like objects to a file descriptor at a given offset.\n" +
	"\n" +
	"Combines the functionality of writev() and pwrite(). All buffers must be\n" +
	"a sequence of bytes-like objects.  Buffers are processed in array order.\n" +
	"Entire contents of first buffer is written before proceeding to second,\n" +
	"and so on. The operating system may set a limit (sysconf() value\n" +
	"SC_IOV_MAX) on the number of buffers that can be used.\n" +
	"This function writes the contents of each object to the file descriptor\n" +
	"and returns the total number of bytes written.\n" +
	"\n" +
	"The flags argument contains a bitwise OR of zero or more of the\n" +
	"following flags:\n" +
	"\n" +
	"- RWF_DSYNC\n" +
	"- RWF_SYNC\n" +
	"- RWF_APPEND\n" +
	"- RWF_DONTCACHE\n" +
	"- RWF_ATOMIC\n" +
	"\n" +
	"Using non-zero flags requires Linux 4.7 or newer."

var OS_PWRITEV_METHODDEF = PyMethodDef{MlName: "pwritev", MlMeth: methFastcall(os_pwritev), MlFlags: METH_FASTCALL, MlDoc: os_pwritev__doc__}

// os_pwritev parses the arguments of pwritev (Argument Clinic).
func os_pwritev(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	var return_value Value
	var fd int
	var buffers Value
	var offset int64
	flags := 0
	var _return_value int

	if !_PyArg_CheckPositional(ts, "pwritev", nargs, 3, 4) {
		goto exit
	}
	fd = PyLong_AsInt(ts, args[0])
	if fd == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	buffers = args[1]
	if Py_off_t_converter(ts, args[2], &offset) == 0 {
		goto exit
	}
	if nargs < 4 {
		goto skip_optional
	}
	flags = PyLong_AsInt(ts, args[3])
	if flags == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
skip_optional:
	_return_value = os_pwritev_impl(ts, module, fd, buffers, offset, flags)
	if _return_value == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyLong_FromSsize_t(_return_value)

exit:
	return return_value
}
