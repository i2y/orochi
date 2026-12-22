// The linux parts of posixmodule_sync_unix.go: lockf, os.fdatasync,
// os.posix_fallocate and os.posix_fadvise of Modules/posixmodule.c and
// Modules/clinic/posixmodule.c.h (3.15.3), which darwin does not have.

package vm

import "golang.org/x/sys/unix"

// lockf is lockf(3), written from the manual page: an interface to the
// locks of fcntl(2), for an exclusive lock of length bytes from the
// position of fd (before it for a negative length, up to the end of the
// file however it grows for 0). F_TEST fails when another process has a
// lock there, with EACCES (POSIX allows it and EAGAIN: this is what the
// call gives with glibc 2.41); fcntl does not report the locks of the
// process itself.
func lockf(fd int, command int, length int64) error {
	section := unix.Flock_t{Type: unix.F_WRLCK, Whence: unix.SEEK_CUR, Len: length}
	operation := unix.F_SETLK
	switch command {
	case unix_F_LOCK:
		operation = unix.F_SETLKW
	case unix_F_TLOCK:
	case unix_F_ULOCK:
		section.Type = unix.F_UNLCK
	case unix_F_TEST:
		operation = unix.F_GETLK
	default:
		return unix.EINVAL
	}
	err := unix.FcntlFlock(uintptr(fd), operation, &section)
	if err == nil && command == unix_F_TEST && section.Type != unix.F_UNLCK {
		return unix.EACCES
	}
	return err
}

// os_fdatasync_impl is os.fdatasync (HAVE_FDATASYNC).
func os_fdatasync_impl(ts *ThreadState, module Value, fd int) Value {
	if !sandboxFdUse(ts, fd) { // orochi: sandbox_fds.go
		return NULL
	}
	defer sandboxFdDone(ts, fd)
	return posix_fildes_fd(ts, fd, unix.Fdatasync)
}

// posix_fallocate is posix_fallocate(3), written from the manual page: the
// error is its result, and a file system without fallocate(2) has it
// emulated (posix_fallocate_write).
func posix_fallocate(e eintr, fd int, offset, length int64) error {
	err := unix.Fallocate(fd, 0, offset, length)
	if err == unix.EOPNOTSUPP {
		return posix_fallocate_write(e, fd, offset, length)
	}
	return err
}

// posix_fallocate_write is the emulation that posix_fallocate(3) describes:
// a byte written to each block of the range, which is the byte that the
// file has there, or zero beyond its end, then a last byte for the size.
// As the manual page says, it needs a descriptor open for reading and
// writing without O_APPEND (EBADF), and a byte that another process writes
// between the read and the write is lost. fallocate(2) has checked the
// range and the kind of the file before it said that it is not supported.
// It ends with EINTR when e interrupts it.
func posix_fallocate_write(e eintr, fd int, offset, length int64) error {
	if flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0); err != nil {
		return err
	} else if flags&unix.O_ACCMODE != unix.O_RDWR || flags&unix.O_APPEND != 0 {
		return unix.EBADF
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return err
	}
	block := max(int64(st.Blksize), 512)
	end := offset + length
	touch := func(at int64) error {
		var b [1]byte
		if at < st.Size {
			if _, err := unix.Pread(fd, b[:], at); err != nil {
				return err
			}
		}
		_, err := unix.Pwrite(fd, b[:], at)
		return err
	}
	for at := offset; at < end; at += block - at%block {
		if e.interrupted() {
			return unix.EINTR
		}
		if err := touch(at); err != nil {
			return err
		}
	}
	if end > st.Size {
		return touch(end - 1)
	}
	return nil
}

// os_posix_fallocate_impl is os.posix_fallocate (HAVE_POSIX_FALLOCATE).
func os_posix_fallocate_impl(ts *ThreadState, module Value, fd int, offset int64, length int64) Value {
	return posix_file_range(ts, fd, true, func(e eintr) error { return posix_fallocate(e, fd, offset, length) })
}

// os_posix_fadvise_impl is os.posix_fadvise (HAVE_POSIX_FADVISE).
func os_posix_fadvise_impl(ts *ThreadState, module Value, fd int, offset int64, length int64, advice int) Value {
	// orochi: sandbox.go
	if sandboxDeniesValue(ts, advice, unix.FADV_NORMAL, unix.FADV_RANDOM, unix.FADV_SEQUENTIAL,
		unix.FADV_WILLNEED, unix.FADV_DONTNEED, unix.FADV_NOREUSE) {
		return NULL
	}
	return posix_file_range(ts, fd, false, func(eintr) error { return unix.Fadvise(fd, offset, length, advice) })
}

// posix_file_range is the body that os.posix_fallocate and
// os.posix_fadvise share in C: it calls fn, whose error is the result of
// the C library function, again when a signal interrupts it. change says
// that fn changes the file of fd, for the sandbox. fn gets the
// interruption by the cancellation of the Run only (cancel.go): a signal
// does not interrupt the reads and writes of a file, and fn starts from the
// beginning when it is called again.
func posix_file_range(ts *ThreadState, fd int, change bool, fn func(e eintr) error) Value {
	var result int
	async_err := 0

	if !sandboxFdUse(ts, fd) { // orochi: sandbox_fds.go
		return NULL
	}
	defer sandboxFdDone(ts, fd)
	if sb := ts.interp.sandbox; sb != nil && change {
		// orochi: a change through a descriptor (sandbox.go).
		_save := PyEval_SaveThread(ts)
		result = posix_result(ts, sb.CheckFdChange(fd))
		PyEval_RestoreThread(_save)
		if result != 0 {
			return posix_error(ts)
		}
	}

	for {
		var e eintr
		e.cancel, e.stage, e.pre = cancel_wait(ts)
		_save := PyEval_SaveThread(ts)
		result = posix_result(ts, fn(e))
		PyEval_RestoreThread(_save)
		if !(result != 0 && ts.errno == EINTR) {
			break
		}
		if async_err = PyErr_CheckSignals(ts); async_err != 0 {
			break
		}
	}

	if result == 0 {
		return Py_None
	}

	if async_err != 0 {
		return NULL
	}

	return posix_error(ts)
}

const os_fdatasync__doc__ = "fdatasync($module, /, fd)\n" +
	"--\n" +
	"\n" +
	"Force write of fd to disk without forcing update of metadata."

var OS_FDATASYNC_METHODDEF = PyMethodDef{MlName: "fdatasync", MlMeth: methFastcallKw(os_fdatasync), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_fdatasync__doc__}

var os_fdatasync_parser = _PyArg_Parser{keywords: []string{"fd"}, fname: "fdatasync"}

// os_fdatasync parses the argument of fdatasync (Argument Clinic).
func os_fdatasync(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value
	var argsbuf [1]Value
	var fd int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_fdatasync_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	fd = PyObject_AsFileDescriptor(ts, args[0])
	if fd < 0 {
		goto exit
	}
	return_value = os_fdatasync_impl(ts, module, fd)

exit:
	return return_value
}

const os_posix_fallocate__doc__ = "posix_fallocate($module, fd, offset, length, /)\n" +
	"--\n" +
	"\n" +
	"Ensure a file has allocated at least a particular number of bytes on disk.\n" +
	"\n" +
	"Ensure that the file specified by fd encompasses a range of bytes\n" +
	"starting at offset bytes from the beginning and continuing for length\n" +
	"bytes."

var OS_POSIX_FALLOCATE_METHODDEF = PyMethodDef{MlName: "posix_fallocate", MlMeth: methFastcall(os_posix_fallocate), MlFlags: METH_FASTCALL, MlDoc: os_posix_fallocate__doc__}

// os_posix_fallocate parses the arguments of posix_fallocate (Argument Clinic).
func os_posix_fallocate(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	var return_value Value
	var fd int
	var offset int64
	var length int64

	if !_PyArg_CheckPositional(ts, "posix_fallocate", nargs, 3, 3) {
		goto exit
	}
	fd = PyLong_AsInt(ts, args[0])
	if fd == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	if Py_off_t_converter(ts, args[1], &offset) == 0 {
		goto exit
	}
	if Py_off_t_converter(ts, args[2], &length) == 0 {
		goto exit
	}
	return_value = os_posix_fallocate_impl(ts, module, fd, offset, length)

exit:
	return return_value
}

const os_posix_fadvise__doc__ = "posix_fadvise($module, fd, offset, length, advice, /)\n" +
	"--\n" +
	"\n" +
	"Announce an intention to access data in a specific pattern.\n" +
	"\n" +
	"Announce an intention to access data in a specific pattern, thus\n" +
	"allowing the kernel to make optimizations.\n" +
	"The advice applies to the region of the file specified by fd starting at\n" +
	"offset and continuing for length bytes.\n" +
	"advice is one of POSIX_FADV_NORMAL, POSIX_FADV_SEQUENTIAL,\n" +
	"POSIX_FADV_RANDOM, POSIX_FADV_NOREUSE, POSIX_FADV_WILLNEED, or\n" +
	"POSIX_FADV_DONTNEED."

var OS_POSIX_FADVISE_METHODDEF = PyMethodDef{MlName: "posix_fadvise", MlMeth: methFastcall(os_posix_fadvise), MlFlags: METH_FASTCALL, MlDoc: os_posix_fadvise__doc__}

// os_posix_fadvise parses the arguments of posix_fadvise (Argument Clinic).
func os_posix_fadvise(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	var return_value Value
	var fd int
	var offset int64
	var length int64
	var advice int

	if !_PyArg_CheckPositional(ts, "posix_fadvise", nargs, 4, 4) {
		goto exit
	}
	fd = PyLong_AsInt(ts, args[0])
	if fd == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	if Py_off_t_converter(ts, args[1], &offset) == 0 {
		goto exit
	}
	if Py_off_t_converter(ts, args[2], &length) == 0 {
		goto exit
	}
	advice = PyLong_AsInt(ts, args[3])
	if advice == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = os_posix_fadvise_impl(ts, module, fd, offset, length, advice)

exit:
	return return_value
}
