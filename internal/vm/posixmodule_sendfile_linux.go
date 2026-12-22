// os.sendfile, os.copy_file_range and os.splice of Modules/posixmodule.c
// and Modules/clinic/posixmodule.c.h (3.15.3) on linux.

package vm

import "golang.org/x/sys/unix"

// posix_transfer is the loop that os.sendfile, os.copy_file_range and
// os.splice share in C: it calls fn, which copies from the descriptor src
// to dst, again when a signal interrupts it, and returns the number of
// bytes copied. orochi: wait, when it is not nil, is the wait of fn for the
// descriptors (sendfile_wait, splice_wait).
func posix_transfer(ts *ThreadState, src, dst int, wait func(e eintr) int, fn func() (int, error)) Value {
	var ret int
	async_err := 0

	// orochi: both are descriptors of the code (sandbox_fds.go).
	if !sandboxFdUse(ts, src) {
		return NULL
	}
	defer sandboxFdDone(ts, src)
	if !sandboxFdUse(ts, dst) {
		return NULL
	}
	defer sandboxFdDone(ts, dst)

	for {
		e := eintr_start_restartable(ts)
		_save := PyEval_SaveThread(ts)
		if wait == nil {
			e = eintr{}
		}
		if !e.none() && wait(e) < 0 {
			ret = -1
		} else {
			ret = intr_call(ts, e, intr_partial, func() int { return posix_result_n[int](ts)(fn()) })
		}
		PyEval_RestoreThread(_save)
		if !(ret < 0 && ts.errno == EINTR) {
			break
		}
		if async_err = PyErr_CheckSignals(ts); async_err != 0 {
			break
		}
	}
	if ret < 0 {
		if async_err == 0 {
			return posix_error(ts)
		}
		return NULL
	}
	return PyLong_FromSsize_t(ret)
}

// fd_type is the type of the file of fd (unix.S_IFIFO, unix.S_IFSOCK), or 0
// for one without a type (an eventfd) or an error.
func fd_type(fd int) uint32 {
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil {
		return 0
	}
	return st.Mode & unix.S_IFMT
}

// sendfile_wait is the wait of sendfile(2) from src to dst, which e
// interrupts: it returns 0 when the call may go on, or -1 with ts.errno
// EINTR. The calls that fail at once do not wait. By experiment (linux
// 6.19), sendfile first waits for room when dst is a pipe, takes no pipe as
// src, and a socket for a pipe only.
func sendfile_wait(ts *ThreadState, e eintr, src, dst int) int {
	if fd_ready_now(ts, src, unix.POLLIN) && fd_ready_now(ts, dst, unix.POLLOUT) ||
		!fd_opens(src, unix.POLLIN) || !fd_opens(dst, unix.POLLOUT) {
		return 0
	}
	from := fd_type(src)
	if fd_type(dst) == unix.S_IFIFO {
		return transfer_wait_pipe(ts, e, src, dst, from == unix.S_IFSOCK)
	}
	if from == unix.S_IFIFO || from == unix.S_IFSOCK {
		return 0
	}
	return fd_wait_intr(ts, e, dst, unix.POLLOUT)
}

// transfer_wait_pipe is the wait of a call that copies from src to the pipe
// dst: for the room in the pipe, and then for src when wait_src is true. A
// pipe in non-blocking mode makes the whole call one that does not block.
func transfer_wait_pipe(ts *ThreadState, e eintr, src, dst int, wait_src bool) int {
	if !fd_blocks(dst) {
		return 0
	}
	if fd_wait_intr(ts, e, dst, unix.POLLOUT) < 0 {
		return -1
	}
	if !wait_src {
		return 0
	}
	return fd_wait_intr(ts, e, src, unix.POLLIN)
}

// splice_wait is sendfile_wait for splice(2), one of whose descriptors is a
// pipe; nonblock says that the flags have SPLICE_F_NONBLOCK. By experiment,
// that flag is about the pipes only, and so is the non-blocking mode of a
// pipe that is dst, or of either of two pipes, for the whole call.
func splice_wait(ts *ThreadState, e eintr, src, dst int, nonblock bool) int {
	readable := fd_ready_now(ts, src, unix.POLLIN)
	if readable && fd_ready_now(ts, dst, unix.POLLOUT) ||
		!fd_opens(src, unix.POLLIN) || !fd_opens(dst, unix.POLLOUT) {
		return 0
	}
	from, to := fd_type(src), fd_type(dst)
	switch {
	case from == unix.S_IFIFO && to == unix.S_IFIFO:
		if nonblock || !fd_blocks(src) || !fd_blocks(dst) {
			return 0
		}
	case from == unix.S_IFIFO:
		if !readable && (nonblock || !fd_blocks(src)) {
			return 0
		}
	case to == unix.S_IFIFO:
		if nonblock {
			return 0
		}
		return transfer_wait_pipe(ts, e, src, dst, from == unix.S_IFSOCK || from == unix.S_IFCHR)
	default:
		return 0
	}
	if fd_wait_intr(ts, e, src, unix.POLLIN) < 0 {
		return -1
	}
	return fd_wait_intr(ts, e, dst, unix.POLLOUT)
}

// posix_offset converts the offset argument obj of os.copy_file_range and
// os.splice, None or an int: ok is false with an exception.
func posix_offset(ts *ThreadState, obj Value) (offset *int64, ok bool) {
	if Is(obj, Py_None) {
		return nil, true
	}
	offset = new(int64)
	if Py_off_t_converter(ts, obj, offset) == 0 {
		return nil, false
	}
	return offset, true
}

// os_sendfile_impl is os.sendfile (HAVE_SENDFILE).
func os_sendfile_impl(ts *ThreadState, module Value, out_fd int, in_fd int, offobj Value, count int) Value {
	offset, ok := posix_offset(ts, offobj)
	if !ok {
		return NULL
	}
	var wait func(e eintr) int
	if count != 0 {
		wait = func(e eintr) int { return sendfile_wait(ts, e, in_fd, out_fd) }
	}
	return posix_transfer(ts, in_fd, out_fd, wait, func() (int, error) {
		return unix.Sendfile(out_fd, in_fd, offset, count)
	})
}

// os_copy_file_range_impl is os.copy_file_range (HAVE_COPY_FILE_RANGE).
func os_copy_file_range_impl(ts *ThreadState, module Value, src int, dst int, count int, offset_src Value, offset_dst Value) Value {
	/* The flags argument is provided to allow
	 * for future extensions and currently must be to 0. */
	const flags = 0

	p_offset_src, ok := posix_offset(ts, offset_src)
	if !ok {
		return NULL
	}
	p_offset_dst, ok := posix_offset(ts, offset_dst)
	if !ok {
		return NULL
	}
	return posix_transfer(ts, src, dst, nil, func() (int, error) {
		return unix.CopyFileRange(src, p_offset_src, dst, p_offset_dst, count, flags)
	})
}

// os_splice_impl is os.splice (HAVE_SPLICE).
func os_splice_impl(ts *ThreadState, module Value, src int, dst int, count int, offset_src Value, offset_dst Value, flags uint32) Value {
	p_offset_src, ok := posix_offset(ts, offset_src)
	if !ok {
		return NULL
	}
	p_offset_dst, ok := posix_offset(ts, offset_dst)
	if !ok {
		return NULL
	}
	// orochi: sandbox.go
	if sandboxDeniesFlags(ts, int(flags), unix.SPLICE_F_MOVE|unix.SPLICE_F_NONBLOCK|unix.SPLICE_F_MORE) {
		return NULL
	}
	var wait func(e eintr) int
	if count != 0 {
		wait = func(e eintr) int { return splice_wait(ts, e, src, dst, flags&unix.SPLICE_F_NONBLOCK != 0) }
	}
	return posix_transfer(ts, src, dst, wait, func() (int, error) {
		n, err := unix.Splice(src, p_offset_src, dst, p_offset_dst, count, int(flags))
		return int(n), err
	})
}

const os_sendfile__doc__ = "sendfile($module, /, out_fd, in_fd, offset, count)\n" +
	"--\n" +
	"\n" +
	"Copy count bytes from file descriptor in_fd to file descriptor out_fd."

var OS_SENDFILE_METHODDEF = PyMethodDef{MlName: "sendfile", MlMeth: methFastcallKw(os_sendfile), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_sendfile__doc__}

var os_sendfile_parser = _PyArg_Parser{keywords: []string{"out_fd", "in_fd", "offset", "count"}, fname: "sendfile"}

// os_sendfile parses the arguments of sendfile (Argument Clinic).
func os_sendfile(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value
	var argsbuf [4]Value
	var out_fd int
	var in_fd int
	var offobj Value
	var count int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_sendfile_parser,
		/*minpos*/ 4 /*maxpos*/, 4 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	out_fd = PyLong_AsInt(ts, args[0])
	if out_fd == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	in_fd = PyLong_AsInt(ts, args[1])
	if in_fd == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	offobj = args[2]
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args[3])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		count = ival
		if count < 0 {
			PyErr_SetString(ts, PyExc_ValueError,
				"count cannot be negative")
			goto exit
		}
	}
	return_value = os_sendfile_impl(ts, module, out_fd, in_fd, offobj, count)

exit:
	return return_value
}

const os_copy_file_range__doc__ = "copy_file_range($module, /, src, dst, count, offset_src=None,\n" +
	"                offset_dst=None)\n" +
	"--\n" +
	"\n" +
	"Copy count bytes from one file descriptor to another.\n" +
	"\n" +
	"  src\n" +
	"    Source file descriptor.\n" +
	"  dst\n" +
	"    Destination file descriptor.\n" +
	"  count\n" +
	"    Number of bytes to copy.\n" +
	"  offset_src\n" +
	"    Starting offset in src.\n" +
	"  offset_dst\n" +
	"    Starting offset in dst.\n" +
	"\n" +
	"If offset_src is None, then src is read from the current position;\n" +
	"respectively for offset_dst."

var OS_COPY_FILE_RANGE_METHODDEF = PyMethodDef{MlName: "copy_file_range", MlMeth: methFastcallKw(os_copy_file_range), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_copy_file_range__doc__}

var os_copy_file_range_parser = _PyArg_Parser{keywords: []string{"src", "dst", "count", "offset_src", "offset_dst"}, fname: "copy_file_range"}

// os_copy_file_range parses the arguments of copy_file_range (Argument Clinic).
func os_copy_file_range(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value
	var argsbuf [5]Value
	noptargs := len(args) - 3 // nargs + len(kwnames) - 3
	var src int
	var dst int
	var count int
	offset_src := Py_None
	offset_dst := Py_None

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_copy_file_range_parser,
		/*minpos*/ 3 /*maxpos*/, 5 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	src = PyLong_AsInt(ts, args[0])
	if src == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	dst = PyLong_AsInt(ts, args[1])
	if dst == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args[2])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		count = ival
		if count < 0 {
			PyErr_SetString(ts, PyExc_ValueError,
				"count cannot be negative")
			goto exit
		}
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[3].IsNULL() {
		offset_src = args[3]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	offset_dst = args[4]
skip_optional_pos:
	return_value = os_copy_file_range_impl(ts, module, src, dst, count, offset_src, offset_dst)

exit:
	return return_value
}

const os_splice__doc__ = "splice($module, /, src, dst, count, offset_src=None, offset_dst=None,\n" +
	"       flags=0)\n" +
	"--\n" +
	"\n" +
	"Transfer count bytes from one pipe to a descriptor or vice versa.\n" +
	"\n" +
	"  src\n" +
	"    Source file descriptor.\n" +
	"  dst\n" +
	"    Destination file descriptor.\n" +
	"  count\n" +
	"    Number of bytes to copy.\n" +
	"  offset_src\n" +
	"    Starting offset in src.\n" +
	"  offset_dst\n" +
	"    Starting offset in dst.\n" +
	"  flags\n" +
	"    Flags to modify the semantics of the call.\n" +
	"\n" +
	"If offset_src is None, then src is read from the current position;\n" +
	"respectively for offset_dst. The offset associated to the file\n" +
	"descriptor that refers to a pipe must be None."

var OS_SPLICE_METHODDEF = PyMethodDef{MlName: "splice", MlMeth: methFastcallKw(os_splice), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_splice__doc__}

var os_splice_parser = _PyArg_Parser{keywords: []string{"src", "dst", "count", "offset_src", "offset_dst", "flags"}, fname: "splice"}

// os_splice parses the arguments of splice (Argument Clinic).
func os_splice(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value
	var argsbuf [6]Value
	noptargs := len(args) - 3 // nargs + len(kwnames) - 3
	var src int
	var dst int
	var count int
	offset_src := Py_None
	offset_dst := Py_None
	var flags uint32

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_splice_parser,
		/*minpos*/ 3 /*maxpos*/, 6 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	src = PyLong_AsInt(ts, args[0])
	if src == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	dst = PyLong_AsInt(ts, args[1])
	if dst == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args[2])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		count = ival
		if count < 0 {
			PyErr_SetString(ts, PyExc_ValueError,
				"count cannot be negative")
			goto exit
		}
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[3].IsNULL() {
		offset_src = args[3]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !args[4].IsNULL() {
		offset_dst = args[4]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if _PyLong_UnsignedInt_Converter(ts, args[5], &flags) == 0 {
		goto exit
	}
skip_optional_pos:
	return_value = os_splice_impl(ts, module, src, dst, count, offset_src, offset_dst, flags)

exit:
	return return_value
}
