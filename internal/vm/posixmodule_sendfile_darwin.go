// os.sendfile of Modules/posixmodule.c and Modules/clinic/posixmodule.c.h
// (3.15.3) on darwin, whose sendfile(2) sends headers and trailers too.

package vm

import (
	"math"
	"unsafe"

	"golang.org/x/sys/unix"
)

var posix_sendfile_trampoline_addr uintptr

//go:cgo_import_dynamic posix_libc_sendfile sendfile "/usr/lib/libSystem.B.dylib"

// sf_hdtr is struct sf_hdtr of <sys/socket.h>.
type sf_hdtr struct {
	headers  *unix.Iovec
	hdr_cnt  int32
	trailers *unix.Iovec
	trl_cnt  int32
}

// iovecs makes the array of struct iovec of the buffers of iov_setup: NULL
// for none.
func iovecs(iov [][]byte) *unix.Iovec {
	if len(iov) == 0 {
		return nil
	}
	v := make([]unix.Iovec, len(iov))
	for i, b := range iov {
		if len(b) > 0 {
			v[i].Base = &b[0]
			v[i].SetLen(len(b))
		}
	}
	return &v[0]
}

// os_sendfile_impl is os.sendfile (HAVE_SENDFILE, __APPLE__).
func os_sendfile_impl(ts *ThreadState, module Value, out_fd int, in_fd int, offset int64,
	sbytes int64, headers Value, trailers Value, flags int) Value {
	var ret int
	var sf sf_hdtr
	async_err := 0

	if sbytes < 0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"count cannot be negative")
		return NULL
	}
	if sandboxDeniesFlags(ts, flags, 0) { // orochi: darwin has no flags (sandbox.go)
		return NULL
	}

	if !headers.IsNULL() {
		if !PySequence_Check(headers) {
			PyErr_SetString(ts, PyExc_TypeError,
				"sendfile() headers must be a sequence")
			return NULL
		}
		i := PySequence_Size(ts, headers)
		if i < 0 {
			return NULL
		}
		if i > math.MaxInt32 {
			PyErr_SetString(ts, PyExc_OverflowError,
				"sendfile() header is too large")
			return NULL
		}
		if i > 0 {
			sf.hdr_cnt = int32(i)
			iov, hbuf, ok := iov_setup(ts, headers, i, PyBUF_SIMPLE)
			if !ok {
				return NULL
			}
			defer iov_cleanup(ts, hbuf)
			sf.headers = iovecs(iov)
			for _, b := range iov {
				blen := int64(len(b))
				if sbytes >= math.MaxInt64-blen {
					PyErr_SetString(ts, PyExc_OverflowError,
						"sendfile() header is too large")
					return NULL
				}
				sbytes += blen
			}
		}
	}
	if !trailers.IsNULL() {
		if !PySequence_Check(trailers) {
			PyErr_SetString(ts, PyExc_TypeError,
				"sendfile() trailers must be a sequence")
			return NULL
		}
		i := PySequence_Size(ts, trailers)
		if i < 0 {
			return NULL
		}
		if i > math.MaxInt32 {
			PyErr_SetString(ts, PyExc_OverflowError,
				"sendfile() trailer is too large")
			return NULL
		}
		if i > 0 {
			sf.trl_cnt = int32(i)
			iov, tbuf, ok := iov_setup(ts, trailers, i, PyBUF_SIMPLE)
			if !ok {
				return NULL
			}
			defer iov_cleanup(ts, tbuf)
			sf.trailers = iovecs(iov)
		}
	}

	// orochi: both are descriptors of the code (sandbox_fds.go).
	if !sandboxFdUse(ts, in_fd) {
		return NULL
	}
	defer sandboxFdDone(ts, in_fd)
	if !sandboxFdUse(ts, out_fd) {
		return NULL
	}
	defer sandboxFdDone(ts, out_fd)

	for size := sbytes; ; {
		// orochi: the call that a signal interrupted before it sent anything
		// left 0 in sbytes, which means all that is left of the file; C
		// calls it again with that.
		sbytes = size
		e := eintr_start_restartable(ts)
		_save := PyEval_SaveThread(ts)
		if fd_wait_intr(ts, e, out_fd, unix.POLLOUT) < 0 {
			ret = -1
		} else {
			// orochi: it ends with the count of the bytes that it sent when
			// a signal interrupts it after some, where C calls it again and
			// sends these twice.
			ret = intr_call(ts, e, intr_partial, func() int {
				_, _, errno := posix_syscall6(posix_sendfile_trampoline_addr, uintptr(in_fd), uintptr(out_fd),
					uintptr(offset), uintptr(unsafe.Pointer(&sbytes)), uintptr(unsafe.Pointer(&sf)), uintptr(flags))
				if errno != 0 && (errno != unix.EINTR || sbytes == 0) {
					return posix_result(ts, errno)
				}
				return 0
			})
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
		if (ts.errno == int(unix.EAGAIN) || ts.errno == int(unix.EBUSY)) && sbytes != 0 {
			// some data has been sent
			return PyLong_FromLongLong(sbytes)
			// if no data has been sent, the upper application is supposed
			// to retry on EAGAIN or EBUSY
		}
		if async_err == 0 {
			posix_error(ts)
		}
		return NULL
	}
	return PyLong_FromLongLong(sbytes)
}

const os_sendfile__doc__ = "sendfile($module, /, out_fd, in_fd, offset, count, headers=(),\n" +
	"         trailers=(), flags=0)\n" +
	"--\n" +
	"\n" +
	"Copy count bytes from file descriptor in_fd to file descriptor out_fd."

var OS_SENDFILE_METHODDEF = PyMethodDef{MlName: "sendfile", MlMeth: methFastcallKw(os_sendfile), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: os_sendfile__doc__}

var os_sendfile_parser = _PyArg_Parser{keywords: []string{"out_fd", "in_fd", "offset", "count", "headers", "trailers", "flags"}, fname: "sendfile"}

// os_sendfile parses the arguments of sendfile (Argument Clinic).
func os_sendfile(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value
	var argsbuf [7]Value
	noptargs := len(args) - 4 // nargs + len(kwnames) - 4
	var out_fd int
	var in_fd int
	var offset int64
	var sbytes int64
	var headers Value
	var trailers Value
	flags := 0

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &os_sendfile_parser,
		/*minpos*/ 4 /*maxpos*/, 7 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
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
	if Py_off_t_converter(ts, args[2], &offset) == 0 {
		goto exit
	}
	if Py_off_t_converter(ts, args[3], &sbytes) == 0 {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[4].IsNULL() {
		headers = args[4]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !args[5].IsNULL() {
		trailers = args[5]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	flags = PyLong_AsInt(ts, args[6])
	if flags == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
skip_optional_pos:
	return_value = os_sendfile_impl(ts, module, out_fd, in_fd, offset, sbytes, headers, trailers, flags)

exit:
	return return_value
}
