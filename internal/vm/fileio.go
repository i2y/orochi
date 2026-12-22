//go:build darwin || linux

// Translates Modules/_io/fileio.c of CPython 3.15.3, with the argument
// parsing of Modules/_io/clinic/fileio.c.h before each function it parses
// for: _io.FileIO, raw binary I/O over a file descriptor, on darwin and
// linux.
//
// orochi: how this differs from CPython:
//   - The type is a static type (see iomodule.go's header).
//   - The system calls are golang.org/x/sys/unix's (open, close, lseek,
//     ftruncate), and isatty is fileutils_darwin.go's and
//     fileutils_linux.go's translation of the C libraries' isatty(3). C's
//     errno is ts.errno, which they set when they fail, as the C
//     libraries set errno; Python/fileutils.c's functions (_Py_read,
//     _Py_write, _Py_fstat_noraise, _Py_set_inheritable) set it too.
//   - fileio_traverse, fileio_clear and fileio_dealloc are left out: there
//     is no reference counting or deallocation (see iobase.go's header).
//     So a FileIO that is dropped while open closes its descriptor and
//     warns with ResourceWarning when Go's collector next runs (finalize.go
//     calls its tp_finalize), not at the moment the last reference goes.
//   - The Windows parts (wide file names, _wopen, O_BINARY, O_NOINHERIT,
//     _chsize_s) are left out.

package vm

import (
	"math"
	"unsafe"

	"golang.org/x/sys/unix"
)

/* Author: Daniel Stutzbach */

/*
 * Known likely problems:
 *
 * - Files larger then 2**32-1
 * - Files with unicode filenames
 * - Passing numbers greater than 2**32-1 when an integer is expected
 * - Making it work on Windows and other oddball platforms
 *
 * To Do:
 *
 * - autoconfify header file inclusion
 */

// SMALLCHUNK is BUFSIZ, or 8 KiB when BUFSIZ is smaller: 8 KiB on darwin
// (BUFSIZ 1024) and linux (BUFSIZ 8192).
const SMALLCHUNK = 8 * 1024

/*
Size at which a buffer is considered "large" and behavior should change to

	avoid excessive memory allocation
*/
const LARGE_BUFFER_CUTOFF_SIZE = 65536

/*[clinic input]
module _io
class _io.FileIO "fileio *" "clinic_state()->PyFileIO_Type"
[clinic start generated code]*/

// fileio is an instance of _io.FileIO.
type fileio struct {
	Object
	fd         int
	created    bool
	readable   bool
	writable   bool
	appending  bool
	seekable   int8 /* -1 means unknown */
	truncate   bool
	closefd    bool
	finalizing bool
	/* Stat result which was grabbed at file open, useful for optimizing common
	   File I/O patterns to be more efficient. This is only guidance / an
	   estimate, as it is subject to Time-Of-Check to Time-Of-Use (TOCTOU)
	   issues / bugs. Both the underlying file descriptor and file may be
	   modified outside of the fileio object / Python (ex. gh-90102, GH-121941,
	   gh-109523). */
	statAtopen *_Py_stat_struct
	// orochi: writer is the record of the file while it is open for writing
	// (dropped_files.go).
	writer      *fileWriter
	weakreflist *weakrefList
	dict        *DictObject
}

// PyFileIO_CAST is the fileio of op.
func PyFileIO_CAST(op Value) *fileio { return cast[fileio](op.O) }

// regular reports whether the stat result at open says that the file is a
// regular file. orochi: its reads and writes do not wait for it to be
// ready, as they do for the thread that handles signals (_Py_read_ex).
func (self *fileio) regular() bool {
	return self.statAtopen != nil && self.statAtopen.Mode&unix.S_IFMT == unix.S_IFREG
}

// _PyFileIO_closed reports (1) whether the FileIO self is closed.
func _PyFileIO_closed(self Value) int {
	return b2i(PyFileIO_CAST(self).fd < 0)
}

/*
Because this can call arbitrary code, it shouldn't be called when

	the refcount is 0 (that is, not directly from tp_dealloc unless
	the refcount has been temporarily re-incremented).
*/
func fileio_dealloc_warn(ts *ThreadState, op, source Value) Value {
	self := PyFileIO_CAST(op)
	if self.fd >= 0 && self.closefd {
		exc := PyErr_GetRaisedException(ts)
		// orochi: finalizerWarn (finalize_messages.go).
		finalizerWarn(ts, source, "unclosed file %R", op, "Exception ignored "+
			"while finalizing file %R")
		PyErr_SetRaisedException(ts, exc)
	}
	return Py_None
}

/* Returns 0 on success, -1 with exception set on failure. */
func internal_close(ts *ThreadState, self *fileio) int {
	err := 0
	save_errno := 0
	fileWriterClosed(ts, self) // orochi: dropped_files.go
	if self.fd >= 0 {
		fd := self.fd
		self.fd = -1
		/* fd is accessible and someone else may have closed it */
		sb := ts.interp.sandbox
		var e error
		_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
		if sb != nil {
			// orochi: through the table of descriptors, which the
			// number leaves first (sandbox_fds.go).
			e = sb.fds.closeWaiting(ts, fd)
		} else if hidden_fd(fd) {
			e = unix.EBADF // orochi: not open (runtime_fds.go)
		} else {
			e = cancel_close(ts, fd)
		}
		PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS
		if e != nil {
			err = -1
			save_errno = posix_errno(e)
		}
	}
	self.statAtopen = nil
	if err < 0 {
		ts.errno = save_errno
		PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
		return -1
	}
	return 0
}

/*[clinic input]
_io.FileIO.close

    cls: defining_class
    /

Close the file.

A closed file cannot be used for further I/O operations.  close()
may be called more than once without error.
[clinic start generated code]*/

func _io_FileIO_close(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	if builtinNargs(args, kwnames) != 0 || (kwnames != nil && len(kwnames.ObItem) != 0) {
		PyErr_SetString(ts, PyExc_TypeError, "close() takes no arguments")
		return NULL
	}
	return _io_FileIO_close_impl(ts, PyFileIO_CAST(self), cls)
}

func _io_FileIO_close_impl(ts *ThreadState, self *fileio, cls *TypeObject) Value {
	var res Value
	var rc int
	settleRawHolders(ts, self) // orochi: dropped_files.go
	state := get_io_state_by_cls(ts, cls)
	res = PyObject_CallMethodOneArg(ts, typeValue(state.PyRawIOBase_Type),
		_Py_ID.close.value(), valueOf(self))
	if !self.closefd {
		fileWriterClosed(ts, self) // orochi: dropped_files.go
		self.fd = -1
		finalizerRelease(valueOf(self), iobase_finalize)
		return res
	}

	var exc Value
	if res.IsNULL() {
		exc = PyErr_GetRaisedException(ts)
	}
	if self.finalizing {
		r := fileio_dealloc_warn(ts, valueOf(self), valueOf(self))
		if r.IsNULL() {
			PyErr_Clear(ts)
		}
	}
	rc = internal_close(ts, self)
	if res.IsNULL() {
		_PyErr_ChainExceptions1(ts, exc)
	}
	if rc < 0 {
		res = NULL
	}
	if self.fd < 0 {
		finalizerRelease(valueOf(self), iobase_finalize)
	}
	return res
}

func fileio_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	op := PyType_GenericAlloc(ts, typ, 0)
	if op.IsNULL() {
		return NULL
	}
	self := PyFileIO_CAST(op)

	self.fd = -1
	self.created = false
	self.readable = false
	self.writable = false
	self.appending = false
	self.seekable = -1
	self.truncate = false
	self.statAtopen = nil
	self.closefd = true
	self.weakreflist = nil
	return op
}

/*[clinic input]
_io.FileIO.__init__
    file as nameobj: object
    mode: str = "r"
    closefd: bool = True
    opener: object = None

Open a file.

The mode can be 'r' (default), 'w', 'x' or 'a' for reading,
writing, exclusive creation or appending.  The file will be created
if it doesn't exist when opened for writing or appending; it will be
truncated when opened for writing.  A FileExistsError will be raised
if it already exists when opened for creating.  Opening a file for
creating implies writing so this mode behaves in a similar way to
'w'.  Add a '+' to the mode to allow simultaneous reading and
writing.

A custom opener can be used by passing a callable as *opener*.
The underlying file descriptor for the file object is then obtained
by calling opener with (*name*, *flags*).  *opener* must return
an open file descriptor (passing os.open as *opener* results in
functionality similar to passing None).
[clinic start generated code]*/

var _io_FileIO___init___parser = _PyArg_Parser{
	keywords: []string{"file", "mode", "closefd", "opener"},
	fname:    "FileIO",
}

func _io_FileIO___init__(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) int {
	return_value := -1
	var argsbuf [4]Value
	var fastargs []Value
	nargs := len(args.ObItem)
	noptargs := nargs - 1
	if kwargs != nil {
		noptargs += PyDict_GET_SIZE(kwargs)
	}
	var nameobj Value
	mode := "r"
	closefd := 1
	opener := Py_None

	fastargs = _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &_io_FileIO___init___parser,
		/*minpos*/ 1 /*maxpos*/, 4 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	nameobj = fastargs[0]
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !fastargs[1].IsNULL() {
		if !_ioString(ts, "FileIO", "argument 'mode'", fastargs[1], &mode) {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !fastargs[2].IsNULL() {
		closefd = PyObject_IsTrue(ts, fastargs[2])
		if closefd < 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	opener = fastargs[3]
skip_optional_pos:
	return_value = _io_FileIO___init___impl(ts, PyFileIO_CAST(self), nameobj, mode, closefd, opener)
exit:
	return return_value
}

func _io_FileIO___init___impl(ts *ThreadState, self *fileio, nameobj Value, mode string,
	closefd int, opener Value) int {
	var name string
	var stringobj Value
	ret := 0
	rwa, plus := 0, 0
	flags := 0
	fd := -1
	fd_is_own := 0
	atomic_flag_works := &_Py_open_cloexec_works
	var fstat_result int
	var statAtopen *_Py_stat_struct
	var _save *ThreadState
	async_err := 0

	if self.fd >= 0 {
		if self.closefd {
			/* Have to close the existing file first. */
			if internal_close(ts, self) < 0 {
				return -1
			}
		} else {
			self.fd = -1
		}
	}

	if PyBool_Check(nameobj) {
		if PyErr_WarnEx(ts, PyExc_RuntimeWarning,
			"bool is used as a file descriptor", 1) != 0 {
			return -1
		}
	}
	fd = PyLong_AsInt(ts, nameobj)
	if fd < 0 {
		if PyErr_Occurred(ts) == nil {
			PyErr_SetString(ts, PyExc_ValueError,
				"negative file descriptor")
			return -1
		}
		PyErr_Clear(ts)
	}

	if fd < 0 {
		if PyUnicode_FSConverter(ts, nameobj, &stringobj) == 0 {
			return -1
		}
		name = PyBytes_AS_STRING(stringobj)
	}

	for i := 0; i < len(mode); i++ {
		switch mode[i] {
		case 'x':
			if rwa != 0 {
				goto bad_mode
			}
			rwa = 1
			self.created = true
			self.writable = true
			flags |= unix.O_EXCL | unix.O_CREAT
		case 'r':
			if rwa != 0 {
				goto bad_mode
			}
			rwa = 1
			self.readable = true
		case 'w':
			if rwa != 0 {
				goto bad_mode
			}
			rwa = 1
			self.writable = true
			self.truncate = true
			flags |= unix.O_CREAT | unix.O_TRUNC
		case 'a':
			if rwa != 0 {
				goto bad_mode
			}
			rwa = 1
			self.writable = true
			self.appending = true
			flags |= unix.O_APPEND | unix.O_CREAT
		case 'b':
		case '+':
			if plus != 0 {
				goto bad_mode
			}
			self.readable = true
			self.writable = true
			plus = 1
		default:
			PyErr_Format(ts, PyExc_ValueError,
				"invalid mode: %.200s", mode)
			goto error
		}
	}

	if rwa == 0 {
		goto bad_mode
	}

	if self.readable && self.writable {
		flags |= unix.O_RDWR
	} else if self.readable {
		flags |= unix.O_RDONLY
	} else {
		flags |= unix.O_WRONLY
	}

	flags |= unix.O_CLOEXEC

	if PySys_Audit(ts, "open", nameobj, PyUnicode_FromString(mode), MakeInt(int64(flags))) < 0 {
		goto error
	}

	if fd >= 0 {
		// orochi: a descriptor of the code, held until the end of
		// __init__; another is, for the code, not open: EBADF, as fstat's
		// below (sandbox_fds.go).
		if !sandboxFdUse(ts, fd) {
			goto error
		}
		defer sandboxFdDone(ts, fd)
		self.fd = fd
		self.closefd = closefd != 0
	} else {
		self.closefd = true
		if closefd == 0 {
			PyErr_SetString(ts, PyExc_ValueError,
				"Cannot use closefd=False with file name")
			goto error
		}

		// orochi: what the program dropped is written before the file is
		// truncated, and before it is read (dropped.go).
		settleDatabases(ts)
		if flags&unix.O_TRUNC != 0 && Is(opener, Py_None) {
			settlePath(ts, name)
		}

		ts.errno = 0
		if Is(opener, Py_None) {
			collected := false
			for {
				var nfd int
				var e error
				sb := ts.interp.sandbox
				intr := eintr_start_open(ts)
				_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
				if pfd, err, ours := programOpen(ts, name, flags); ours {
					// orochi: a file of the program in the binary
					// (program_files.go).
					if nfd, e = pfd, err; sb != nil && e == nil {
						sb.fds.addHeld(nfd)
						defer sb.fds.done(nfd)
					}
				} else if sb != nil {
					// orochi: a Read entry, or a Write entry for the modes
					// that write (sandbox.go).
					nfd, e = sandbox_open_intr(ts, intr, sb, name, flags, 0666)
					if e == nil {
						// The code's, held until the end of __init__
						// (sandbox_fds.go).
						sb.fds.addHeld(nfd)
						defer sb.fds.done(nfd)
					}
				} else {
					// orochi: a signal interrupts the open of a FIFO
					// (intr_call), as EINTR does in C.
					intr_call(ts, intr, intr_again, func() int {
						if nfd, e = unix.Open(name, flags, 0666); e != nil {
							ts.errno = posix_errno(e)
							return -1
						}
						return nfd
					})
				}
				if e != nil {
					nfd = -1
					ts.errno = posix_errno(e)
				}
				if sb == nil {
					restore_or_close(_save, nfd) // Py_END_ALLOW_THREADS
				} else {
					PyEval_RestoreThread(_save)
				}
				self.fd = nfd
				if self.fd < 0 && !collected && collectDescriptors(ts) { // orochi: dropped_files.go
					collected = true
					continue
				}
				if !(self.fd < 0 && ts.errno == int(unix.EINTR)) {
					break
				}
				if async_err = PyErr_CheckSignals(ts); async_err != 0 {
					break
				}
			}

			if async_err != 0 {
				goto error
			}

			if self.fd < 0 {
				PyErr_SetFromErrnoWithFilenameObject(ts, PyExc_OSError, ts.errno, nameobj)
				goto error
			}
		} else {
			/* the opener may clear the atomic flag */
			atomic_flag_works = nil

			// orochi: PyObject_CallFunction(opener, "Oi", nameobj,
			// flags) builds the arguments from its format.
			fdobj := PyObject_CallFunctionObjArgs(ts, opener, nameobj, MakeInt(int64(flags)))
			if fdobj.IsNULL() {
				goto error
			}
			if !PyLong_Check(fdobj) {
				PyErr_SetString(ts, PyExc_TypeError,
					"expected integer from opener")
				goto error
			}

			self.fd = PyLong_AsInt(ts, fdobj)
			if self.fd < 0 {
				if PyErr_Occurred(ts) == nil {
					/* The opener returned a negative but didn't set an
					   exception.  See issue #27066 */
					PyErr_Format(ts, PyExc_ValueError,
						"opener returned %d", self.fd)
				}
				goto error
			}
			// orochi: the opener's descriptor must be the code's, or the
			// file would own (and close) another; it is held until the end
			// of __init__ (sandbox_fds.go).
			if !sandboxFdUse(ts, self.fd) {
				self.fd = -1
				goto error
			}
			defer sandboxFdDone(ts, self.fd)
		}
		fd_is_own = 1

		if _Py_set_inheritable(ts, self.fd, 0, atomic_flag_works) < 0 {
			goto error
		}
	}

	// orochi: the result is a variable, as another thread may close self
	// meanwhile, which clears self.statAtopen.
	statAtopen = new(_Py_stat_struct)
	fd = self.fd
	_save = PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
	fstat_result = _Py_fstat_noraise(ts, fd, statAtopen)
	PyEval_RestoreThread(_save)                               // Py_END_ALLOW_THREADS
	if fstat_result == 0 && settleFile(ts, statAtopen, nil) { // orochi: dropped_files.go
		fstat_result = _Py_fstat_noraise(ts, fd, statAtopen)
	}
	if fstat_result == 0 {
		programFstat(ts, fd, statAtopen) // orochi: program_files.go
	}
	self.statAtopen = statAtopen
	if fstat_result < 0 {
		/* Tolerate fstat() errors other than EBADF.  See Issue #25717, where
		an anonymous file on a Virtual Box shared folder filesystem would
		raise ENOENT. */
		if ts.errno == int(unix.EBADF) {
			PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
			goto error
		}

		self.statAtopen = nil
	} else {
		/* On Unix, open will succeed for directories.
		   In Python, there should be no file objects referring to
		   directories, so we need a check.  */
		if statAtopen.Mode&unix.S_IFMT == unix.S_IFDIR {
			ts.errno = int(unix.EISDIR)
			PyErr_SetFromErrnoWithFilenameObject(ts, PyExc_OSError, ts.errno, nameobj)
			goto error
		}
	}

	if PyObject_SetAttr(ts, valueOf(self), _Py_ID.name.value(), nameobj) < 0 {
		goto error
	}

	if self.appending {
		/* For consistent behaviour, we explicitly seek to the
		   end of file (otherwise, it might be done only on the
		   first write()). */
		pos := portable_lseek(ts, self, NULL, 2, true)
		if pos.IsNULL() {
			goto error
		}
	}

	fileWriterOpened(ts, self) // orochi: dropped_files.go
	goto done

	// orochi: C's label bad_mode is inside the switch, where its first
	// goto is; Go cannot jump into a block, so it is here, before error.
bad_mode:
	PyErr_SetString(ts, PyExc_ValueError,
		"Must have exactly one of create/read/write/append "+
			"mode and at most one plus")
	goto error

error:
	ret = -1
	if fd_is_own == 0 {
		self.fd = -1
	}
	if self.fd >= 0 {
		exc := PyErr_GetRaisedException(ts)
		internal_close(ts, self)
		_PyErr_ChainExceptions1(ts, exc)
	}
	self.statAtopen = nil

done:
	return ret
}

func err_closed(ts *ThreadState) Value {
	PyErr_SetString(ts, PyExc_ValueError, "I/O operation on closed file")
	return NULL
}

func err_mode(ts *ThreadState, state *_PyIO_State, action string) Value {
	return PyErr_Format(ts, asType(state.unsupportedOperation),
		"File not open for %s", action)
}

/*[clinic input]
_io.FileIO.fileno

Return the underlying file descriptor (an integer).
[clinic start generated code]*/

func _io_FileIO_fileno(ts *ThreadState, self Value) Value {
	return _io_FileIO_fileno_impl(ts, PyFileIO_CAST(self))
}

func _io_FileIO_fileno_impl(ts *ThreadState, self *fileio) Value {
	if self.fd < 0 {
		return err_closed(ts)
	}
	return PyLong_FromLong(int64(self.fd))
}

/*[clinic input]
_io.FileIO.readable

True if file was opened in a read mode.
[clinic start generated code]*/

func _io_FileIO_readable(ts *ThreadState, self Value) Value {
	return _io_FileIO_readable_impl(ts, PyFileIO_CAST(self))
}

func _io_FileIO_readable_impl(ts *ThreadState, self *fileio) Value {
	if self.fd < 0 {
		return err_closed(ts)
	}
	return PyBool_FromLong(self.readable)
}

/*[clinic input]
_io.FileIO.writable

True if file was opened in a write mode.
[clinic start generated code]*/

func _io_FileIO_writable(ts *ThreadState, self Value) Value {
	return _io_FileIO_writable_impl(ts, PyFileIO_CAST(self))
}

func _io_FileIO_writable_impl(ts *ThreadState, self *fileio) Value {
	if self.fd < 0 {
		return err_closed(ts)
	}
	return PyBool_FromLong(self.writable)
}

/*[clinic input]
_io.FileIO.seekable

True if file supports random-access.
[clinic start generated code]*/

func _io_FileIO_seekable(ts *ThreadState, self Value) Value {
	return _io_FileIO_seekable_impl(ts, PyFileIO_CAST(self))
}

func _io_FileIO_seekable_impl(ts *ThreadState, self *fileio) Value {
	if self.fd < 0 {
		return err_closed(ts)
	}
	if self.seekable < 0 {
		/* portable_lseek() sets the seekable attribute */
		pos := portable_lseek(ts, self, NULL, unix.SEEK_CUR, false)
		if pos.IsNULL() {
			PyErr_Clear(ts)
		}
	}
	return PyBool_FromLong(self.seekable != 0)
}

/*[clinic input]
_io.FileIO.readinto
    cls: defining_class
    buffer: Py_buffer(accept={rwbuffer})
    /

Same as RawIOBase.readinto().
[clinic start generated code]*/

var _io_FileIO_readinto_parser = _PyArg_Parser{
	keywords: []string{""},
	fname:    "readinto",
}

func _io_FileIO_readinto(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	var buffer Py_buffer

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_io_FileIO_readinto_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if PyObject_GetBuffer(ts, args[0], &buffer, PyBUF_WRITABLE) < 0 {
		_PyArg_BadArgument(ts, "readinto", "argument 1", "read-write bytes-like object", args[0])
		goto exit
	}
	return_value = _io_FileIO_readinto_impl(ts, PyFileIO_CAST(self), cls, &buffer)
exit:
	/* Cleanup for buffer */
	if !buffer.Obj.IsNULL() {
		PyBuffer_Release(ts, &buffer)
	}
	return return_value
}

func _io_FileIO_readinto_impl(ts *ThreadState, self *fileio, cls *TypeObject, buffer *Py_buffer) Value {
	var n int
	var err int

	settleRead(ts, self) // orochi: dropped_files.go
	if self.fd < 0 {
		return err_closed(ts)
	}
	if !self.readable {
		state := get_io_state_by_cls(ts, cls)
		return err_mode(ts, state, "reading")
	}

	if !sandboxFdUse(ts, self.fd) { // orochi: sandbox_fds.go
		return NULL
	}
	defer sandboxFdDone(ts, self.fd)
	n = _Py_read_ex(ts, self.fd, buffer.Buf[:buffer.Len], self.regular())
	/* copy errno because PyBuffer_Release() can indirectly modify it */
	err = ts.errno

	if n == -1 {
		if err == int(unix.EAGAIN) {
			PyErr_Clear(ts)
			return Py_None
		}
		return NULL
	}

	return PyLong_FromSsize_t(n)
}

func new_buffersize(self *fileio, currentsize uint) uint {
	var addend uint

	/* Expand the buffer by an amount proportional to the current size,
	   giving us amortized linear-time behavior.  For bigger sizes, use a
	   less-than-double growth factor to avoid excessive allocation. */
	if currentsize > LARGE_BUFFER_CUTOFF_SIZE {
		addend = currentsize >> 3
	} else {
		addend = 256 + currentsize
	}
	if addend < SMALLCHUNK {
		/* Avoid tiny read() calls. */
		addend = SMALLCHUNK
	}
	return addend + currentsize
}

/*[clinic input]
_io.FileIO.readall

    cls: defining_class
    /

Read all data from the file, returned as bytes.

Reads until either there is an error or read() returns size 0
(indicates EOF).  If the file is already at EOF, returns an empty
bytes object.

In non-blocking mode, returns as much data as could be read before
EAGAIN.  If no data is available (EAGAIN is returned before bytes
are read) returns None.
[clinic start generated code]*/

func _io_FileIO_readall(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	if len(args) != 0 || (kwnames != nil && len(kwnames.ObItem) != 0) {
		PyErr_SetString(ts, PyExc_TypeError, "readall() takes no arguments")
		return NULL
	}
	return _io_FileIO_readall_impl(ts, PyFileIO_CAST(self), cls)
}

func _io_FileIO_readall_impl(ts *ThreadState, self *fileio, cls *TypeObject) Value {
	var pos, end Py_off_t
	// orochi: result is the memory of C's bytes object, which C fills in
	// and resizes (a bytes object is immutable here); it becomes the
	// bytes object at the end.
	var result []byte
	bytes_read := 0
	var n int
	var bufsize uint

	settleRead(ts, self) // orochi: dropped_files.go
	if self.fd < 0 {
		return err_closed(ts)
	}
	if !self.readable {
		state := get_io_state_by_cls(ts, cls)
		return err_mode(ts, state, "reading")
	}
	if !sandboxFdUse(ts, self.fd) { // orochi: sandbox_fds.go
		return NULL
	}
	defer sandboxFdDone(ts, self.fd)

	if self.statAtopen != nil && int64(self.statAtopen.Size) < int64(_PY_READ_MAX) {
		end = Py_off_t(self.statAtopen.Size)
	} else {
		end = -1
	}
	if end <= 0 {
		/* Use a default size and resize as needed. */
		bufsize = SMALLCHUNK
	} else {
		/* This is probably a real file. */
		if end > Py_off_t(_PY_READ_MAX-1) {
			bufsize = uint(_PY_READ_MAX)
		} else {
			/* In order to detect end of file, need a read() of at
			   least 1 byte which returns size 0. Oversize the buffer
			   by 1 byte so the I/O can be completed with two read()
			   calls (one for all data, one for EOF) without needing
			   to resize the buffer. */
			bufsize = uint(end) + 1
		}

		/* While a lot of code does open().read() to get the whole contents
		   of a file it is possible a caller seeks/reads a ways into the file
		   then calls readall() to get the rest, which would result in allocating
		   more than required. Guard against that for larger files where we expect
		   the I/O time to dominate anyways while keeping small files fast. */
		if bufsize > LARGE_BUFFER_CUTOFF_SIZE {
			fd := self.fd
			_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
			off, e := unix.Seek(fd, 0, unix.SEEK_CUR)
			PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS
			if e != nil {
				off = -1
				ts.errno = posix_errno(e)
			}
			pos = off

			if end >= pos && pos >= 0 && (end-pos) < Py_off_t(_PY_READ_MAX-1) {
				bufsize = uint(end-pos) + 1
			}
		}
	}

	// orochi: PyBytes_FromStringAndSize(NULL, bufsize), with its
	// errors (bufferedNewBytes in bufferedio.go).
	result = bufferedNewBytes(ts, int(bufsize))
	if result == nil {
		return NULL
	}

	for {
		if bytes_read >= int(bufsize) {
			bufsize = new_buffersize(self, uint(bytes_read))
			if bufsize > math.MaxInt || bufsize <= 0 {
				PyErr_SetString(ts, PyExc_OverflowError,
					"unbounded read returned more bytes "+
						"than a Python bytes object can hold")
				return NULL
			}

			if len(result) < int(bufsize) {
				// _PyBytes_Resize(&result, bufsize), whose realloc
				// fails past the bound of orochi's allocations
				// (allocTooLarge).
				if allocTooLarge(int(bufsize)) {
					PyErr_NoMemory(ts)
					return NULL
				}
				grown := make([]byte, bufsize)
				copy(grown, result)
				result = grown
			}
		}

		n = _Py_read_ex(ts, self.fd, result[bytes_read:bufsize], self.regular())

		if n == 0 {
			break
		}
		if n == -1 {
			if ts.errno == int(unix.EAGAIN) {
				PyErr_Clear(ts)
				if bytes_read > 0 {
					break
				}
				return Py_None
			}
			return NULL
		}
		bytes_read += n
	}

	if len(result) > bytes_read {
		// _PyBytes_Resize(&result, bytes_read): a bytes object of
		// exactly the bytes read.
		return PyBytes_FromStringAndSize(string(result[:bytes_read]))
	}
	return bytesFromSlice(result)
}

// read_size_first is the size from which read_size looks at the file.
const read_size_first = 1 << 20

// read_size is the size of the memory for a read of size bytes from fd.
// orochi: C allocates size bytes and shrinks the object afterwards, and the
// system gives only the pages that the read fills. In Go a large array can
// be cleared when it is made, and it counts for the pace of the collector,
// so a program that reads a short file with a size of gigabytes (as one
// that an archive names) would use that memory. So a large size becomes
// what one read can return: the rest of a regular file (at least
// read_size_first bytes, as the files of procfs have the size 0), or the
// room of a pipe.
func read_size(fd, size int) int {
	if size <= read_size_first {
		return size
	}
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil {
		return size
	}
	switch st.Mode & unix.S_IFMT {
	case unix.S_IFIFO:
		return read_size_first
	case unix.S_IFREG:
		pos, err := unix.Seek(fd, 0, unix.SEEK_CUR)
		if err != nil || pos < 0 {
			return size
		}
		return min(size, max(read_size_first, int(max(st.Size-pos, 0))))
	}
	return size
}

/*[clinic input]
_io.FileIO.read
    cls: defining_class
    size: Py_ssize_t(accept={int, NoneType}) = -1
    /

Read at most size bytes, returned as bytes.

If size is less than 0, read all bytes in the file making multiple
read calls.  See ``FileIO.readall``.

Attempts to make only one system call, retrying only per PEP 475
(EINTR).  This means less data may be returned than requested.

In non-blocking mode, returns None if no data is available.  Return
an empty bytes object at EOF.
[clinic start generated code]*/

var _io_FileIO_read_parser = _PyArg_Parser{
	keywords: []string{""},
	fname:    "read",
}

func _io_FileIO_read(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	size := -1

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_io_FileIO_read_parser,
		/*minpos*/ 0 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	if nargs < 1 {
		goto skip_optional_posonly
	}
	if _Py_convert_optional_to_ssize_t(ts, args[0], &size) == 0 {
		return NULL
	}
skip_optional_posonly:
	return _io_FileIO_read_impl(ts, PyFileIO_CAST(self), cls, size)
}

func _io_FileIO_read_impl(ts *ThreadState, self *fileio, cls *TypeObject, size int) Value {
	var n int

	if size >= 0 {
		settleRead(ts, self) // orochi: dropped_files.go
	}
	if self.fd < 0 {
		return err_closed(ts)
	}
	if !self.readable {
		state := get_io_state_by_cls(ts, cls)
		return err_mode(ts, state, "reading")
	}

	if size < 0 {
		return _io_FileIO_readall_impl(ts, self, cls)
	}

	if size > _PY_READ_MAX {
		size = _PY_READ_MAX
	}

	// orochi: C reads into the memory of a new bytes object, which is
	// immutable here: bytes is that memory, which becomes the bytes object
	// (PyBytes_FromStringAndSize(NULL, size) with its errors:
	// bufferedNewBytes in bufferedio.go).
	if !sandboxFdUse(ts, self.fd) { // orochi: sandbox_fds.go
		return NULL
	}
	defer sandboxFdDone(ts, self.fd)
	bytes := bufferedNewBytes(ts, read_size(self.fd, size))
	if bytes == nil {
		return NULL
	}
	n = _Py_read_ex(ts, self.fd, bytes, self.regular())
	if n == -1 {
		/* copy errno because Py_DECREF() can indirectly modify it */
		err := ts.errno
		if err == int(unix.EAGAIN) {
			PyErr_Clear(ts)
			return Py_None
		}
		return NULL
	}

	return bytesFromPart(bytes, n) // _PyBytes_Resize(&bytes, n)
}

/*[clinic input]
_io.FileIO.write
    cls: defining_class
    b: Py_buffer
    /

Write buffer b to file, return number of bytes written.

Only makes one system call, so not all of the data may be written.
The number of bytes actually written is returned.  In non-blocking
mode, returns None if the write would block.
[clinic start generated code]*/

var _io_FileIO_write_parser = _PyArg_Parser{
	keywords: []string{""},
	fname:    "write",
}

func _io_FileIO_write(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	var b Py_buffer

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_io_FileIO_write_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if PyObject_GetBuffer(ts, args[0], &b, PyBUF_SIMPLE) != 0 {
		goto exit
	}
	return_value = _io_FileIO_write_impl(ts, PyFileIO_CAST(self), cls, &b)
exit:
	/* Cleanup for b */
	if !b.Obj.IsNULL() {
		PyBuffer_Release(ts, &b)
	}
	return return_value
}

func _io_FileIO_write_impl(ts *ThreadState, self *fileio, cls *TypeObject, b *Py_buffer) Value {
	var n int
	var err int

	settleWrite(ts, self) // orochi: dropped_files.go
	if self.fd < 0 {
		return err_closed(ts)
	}
	if !self.writable {
		state := get_io_state_by_cls(ts, cls)
		return err_mode(ts, state, "writing")
	}

	if !sandboxFdUse(ts, self.fd) { // orochi: sandbox_fds.go
		return NULL
	}
	defer sandboxFdDone(ts, self.fd)
	n = _Py_write_ex(ts, self.fd, b.Buf[:b.Len], self.regular())
	/* copy errno because PyBuffer_Release() can indirectly modify it */
	err = ts.errno

	if n < 0 {
		if err == int(unix.EAGAIN) {
			PyErr_Clear(ts)
			return Py_None
		}
		return NULL
	}

	return PyLong_FromSsize_t(n)
}

/* XXX Windows support below is likely incomplete */

/* Cribbed from posix_lseek() */
func portable_lseek(ts *ThreadState, self *fileio, posobj Value, whence int, suppress_pipe_error bool) Value {
	var pos, res Py_off_t
	fd := self.fd

	/* Turn 0, 1, 2 into SEEK_{SET,CUR,END} */
	// orochi: they are SEEK_SET, SEEK_CUR and SEEK_END on darwin and
	// linux.

	if posobj.IsNULL() {
		pos = 0
	} else {
		// orochi: HAVE_LARGEFILE_SUPPORT is not defined where off_t and
		// long have 8 bytes: C calls PyLong_AsLong.
		pos = PyLong_AsLong(ts, posobj)
		if PyErr_Occurred(ts) != nil {
			return NULL
		}
	}

	if !sandboxFdUse(ts, fd) { // orochi: sandbox_fds.go
		return NULL
	}
	_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
	off, e := unix.Seek(fd, pos, whence)
	sandboxFdDone(ts, fd)       // before the GIL, at which the thread can end
	PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS
	if e != nil {
		off = -1
		ts.errno = posix_errno(e)
	}
	res = off

	if self.seekable < 0 {
		self.seekable = int8(b2i(res >= 0))
	}

	if res < 0 {
		if suppress_pipe_error && ts.errno == int(unix.ESPIPE) {
			res = 0
		} else {
			return PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
		}
	}

	return PyLong_FromLong(res)
}

/*[clinic input]
_io.FileIO.seek
    pos: object
    whence: int = 0
    /

Move to new file position and return the file position.

Argument offset is a byte count.  Optional argument whence defaults
to SEEK_SET or 0 (offset from start of file, offset should be >= 0);
other values are SEEK_CUR or 1 (move relative to current position,
positive or negative), and SEEK_END or 2 (move relative to end of
file, usually negative, although many platforms allow seeking beyond
the end of a file).

Note that not all file objects are seekable.
[clinic start generated code]*/

func _io_FileIO_seek(ts *ThreadState, self Value, args []Value) Value {
	nargs := len(args)
	var pos Value
	whence := 0

	if !_PyArg_CheckPositional(ts, "seek", nargs, 1, 2) {
		return NULL
	}
	pos = args[0]
	if nargs < 2 {
		goto skip_optional
	}
	whence = PyLong_AsInt(ts, args[1])
	if whence == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
skip_optional:
	return _io_FileIO_seek_impl(ts, PyFileIO_CAST(self), pos, whence)
}

func _io_FileIO_seek_impl(ts *ThreadState, self *fileio, pos Value, whence int) Value {
	settleRawHolders(ts, self) // orochi: dropped_files.go
	if self.fd < 0 {
		return err_closed(ts)
	}
	if sandboxDeniesWhence(ts, whence) { // orochi: sandbox_unix.go
		return NULL
	}

	return portable_lseek(ts, self, pos, whence, false)
}

/*[clinic input]
_io.FileIO.tell

Current file position.

Can raise OSError for non seekable files.
[clinic start generated code]*/

func _io_FileIO_tell(ts *ThreadState, self Value) Value {
	return _io_FileIO_tell_impl(ts, PyFileIO_CAST(self))
}

func _io_FileIO_tell_impl(ts *ThreadState, self *fileio) Value {
	settleRawHolders(ts, self) // orochi: dropped_files.go
	if self.fd < 0 {
		return err_closed(ts)
	}

	return portable_lseek(ts, self, NULL, 1, false)
}

/*[clinic input]
_io.FileIO.truncate
    cls: defining_class
    size as posobj: object = None
    /

Truncate the file to at most size bytes and return the truncated size.

Size defaults to the current file position, as returned by tell().
The current file position is changed to the value of size.
[clinic start generated code]*/

var _io_FileIO_truncate_parser = _PyArg_Parser{
	keywords: []string{""},
	fname:    "truncate",
}

func _io_FileIO_truncate(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	posobj := Py_None

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_io_FileIO_truncate_parser,
		/*minpos*/ 0 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	if nargs < 1 {
		goto skip_optional_posonly
	}
	posobj = args[0]
skip_optional_posonly:
	return _io_FileIO_truncate_impl(ts, PyFileIO_CAST(self), cls, posobj)
}

func _io_FileIO_truncate_impl(ts *ThreadState, self *fileio, cls *TypeObject, posobj Value) Value {
	var pos Py_off_t
	var ret int
	var fd int

	settleRawHolders(ts, self) // orochi: dropped_files.go
	fd = self.fd
	if fd < 0 {
		return err_closed(ts)
	}
	if !self.writable {
		state := get_io_state_by_cls(ts, cls)
		return err_mode(ts, state, "writing")
	}

	if Is(posobj, Py_None) {
		/* Get the current position. */
		posobj = portable_lseek(ts, self, NULL, 1, false)
		if posobj.IsNULL() {
			return NULL
		}
	}

	// orochi: PyLong_AsLong, as in portable_lseek.
	pos = PyLong_AsLong(ts, posobj)
	if PyErr_Occurred(ts) != nil {
		return NULL
	}

	if !sandboxFdUse(ts, fd) { // orochi: sandbox_fds.go
		return NULL
	}
	defer sandboxFdDone(ts, fd)
	if sandboxDeniesFdChange(ts, fd, sbFdChange) {
		// orochi: as os.ftruncate in a sandbox (sandbox.go).
		return NULL
	}

	_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
	ts.errno = 0
	ret = 0
	if e := unix.Ftruncate(fd, pos); e != nil {
		ret = -1
		ts.errno = posix_errno(e)
	}
	PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS

	if ret != 0 {
		PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
		return NULL
	}

	/* Since the file was truncated, its size at open is no longer accurate
	   as an estimate. Clear out the stat result, and rely on dynamic resize
	   code if a readall is requested. */
	if self.statAtopen != nil {
		self.statAtopen = nil
	}

	return posobj
}

func mode_string(self *fileio) string {
	if self.created {
		if self.readable {
			return "xb+"
		} else {
			return "xb"
		}
	}
	if self.appending {
		if self.readable {
			return "ab+"
		} else {
			return "ab"
		}
	} else if self.readable {
		if self.writable {
			if self.truncate {
				return "wb+"
			} else {
				return "rb+"
			}
		} else {
			return "rb"
		}
	} else {
		return "wb"
	}
}

func fileio_repr(ts *ThreadState, op Value) Value {
	self := PyFileIO_CAST(op)
	type_name := Py_TYPE(op).TpName

	if self.fd < 0 {
		return PyUnicode_FromFormat(ts, "<%.100s [closed]>", type_name)
	}

	var nameobj Value
	if PyObject_GetOptionalAttr(ts, op, _Py_ID.name.value(), &nameobj) < 0 {
		return NULL
	}
	closefd := "False"
	if self.closefd {
		closefd = "True"
	}
	var res Value
	if nameobj.IsNULL() {
		res = PyUnicode_FromFormat(ts,
			"<%.100s fd=%d mode='%s' closefd=%s>",
			type_name, self.fd, mode_string(self), closefd)
	} else {
		status := Py_ReprEnter(ts, op)
		res = NULL
		if status == 0 {
			res = PyUnicode_FromFormat(ts,
				"<%.100s name=%R mode='%s' closefd=%s>",
				type_name, nameobj, mode_string(self), closefd)
			Py_ReprLeave(ts, op)
		} else if status > 0 {
			PyErr_Format(ts, PyExc_RuntimeError,
				"reentrant call inside %.100s.__repr__", type_name)
		}
	}
	return res
}

/*[clinic input]
_io.FileIO.isatty

True if the file is connected to a TTY device.
[clinic start generated code]*/

func _io_FileIO_isatty(ts *ThreadState, self Value) Value {
	return _io_FileIO_isatty_impl(ts, PyFileIO_CAST(self))
}

func _io_FileIO_isatty_impl(ts *ThreadState, self *fileio) Value {
	var res int

	if self.fd < 0 {
		return err_closed(ts)
	}
	if !sandboxFdUse(ts, self.fd) { // orochi: sandbox_fds.go
		return NULL
	}
	fd := self.fd
	defer sandboxFdDone(ts, fd)
	_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
	res = isatty(ts, fd)
	PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS
	return PyBool_FromLong(res != 0)
}

/*
Checks whether the file is a TTY using an open-only optimization.

	TTYs are always character devices. If the interpreter knows a file is
	not a character device when it would call ``isatty``, can skip that
	call. Inside ``open()``  there is a fresh stat result that contains that
	information. Use the stat result to skip a system call. Outside of that
	context TOCTOU issues (the fd could be arbitrarily modified by
	surrounding code).
*/
func _io_FileIO_isatty_open_only(ts *ThreadState, op Value) Value {
	self := PyFileIO_CAST(op)
	if self.statAtopen != nil && self.statAtopen.Mode&unix.S_IFMT != unix.S_IFCHR {
		return Py_False
	}
	return _io_FileIO_isatty_impl(ts, self)
}

var fileio_methods = []PyMethodDef{
	{MlName: "read", MlMeth: methMethod(_io_FileIO_read), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _io_FileIO_read__doc__},
	{MlName: "readall", MlMeth: methMethod(_io_FileIO_readall), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _io_FileIO_readall__doc__},
	{MlName: "readinto", MlMeth: methMethod(_io_FileIO_readinto), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _io_FileIO_readinto__doc__},
	{MlName: "write", MlMeth: methMethod(_io_FileIO_write), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _io_FileIO_write__doc__},
	{MlName: "seek", MlMeth: methFastcall(_io_FileIO_seek), MlFlags: METH_FASTCALL, MlDoc: _io_FileIO_seek__doc__},
	{MlName: "tell", MlMeth: methNoargs(_io_FileIO_tell), MlFlags: METH_NOARGS, MlDoc: _io_FileIO_tell__doc__},
	{MlName: "truncate", MlMeth: methMethod(_io_FileIO_truncate), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _io_FileIO_truncate__doc__},
	{MlName: "close", MlMeth: methMethod(_io_FileIO_close), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _io_FileIO_close__doc__},
	{MlName: "seekable", MlMeth: methNoargs(_io_FileIO_seekable), MlFlags: METH_NOARGS, MlDoc: _io_FileIO_seekable__doc__},
	{MlName: "readable", MlMeth: methNoargs(_io_FileIO_readable), MlFlags: METH_NOARGS, MlDoc: _io_FileIO_readable__doc__},
	{MlName: "writable", MlMeth: methNoargs(_io_FileIO_writable), MlFlags: METH_NOARGS, MlDoc: _io_FileIO_writable__doc__},
	{MlName: "fileno", MlMeth: methNoargs(_io_FileIO_fileno), MlFlags: METH_NOARGS, MlDoc: _io_FileIO_fileno__doc__},
	{MlName: "isatty", MlMeth: methNoargs(_io_FileIO_isatty), MlFlags: METH_NOARGS, MlDoc: _io_FileIO_isatty__doc__},
	{MlName: "_isatty_open_only", MlMeth: methNoargs(_io_FileIO_isatty_open_only), MlFlags: METH_NOARGS},
	{MlName: "_dealloc_warn", MlMeth: methO(fileio_dealloc_warn), MlFlags: METH_O},
	{MlName: "__getstate__", MlMeth: methNoargs(_PyIOBase_cannot_pickle), MlFlags: METH_NOARGS},
}

/* 'closed' and 'mode' are attributes for backwards compatibility reasons. */

func fileio_get_closed(ts *ThreadState, op Value, closure any) Value {
	self := PyFileIO_CAST(op)
	return PyBool_FromLong(self.fd < 0)
}

func fileio_get_closefd(ts *ThreadState, op Value, closure any) Value {
	self := PyFileIO_CAST(op)
	return PyBool_FromLong(self.closefd)
}

func fileio_get_mode(ts *ThreadState, op Value, closure any) Value {
	self := PyFileIO_CAST(op)
	return PyUnicode_FromString(mode_string(self))
}

func fileio_get_blksize(ts *ThreadState, op Value, closure any) Value {
	self := PyFileIO_CAST(op)
	if self.statAtopen != nil && int64(self.statAtopen.Blksize) > 1 {
		return PyLong_FromLong(int64(self.statAtopen.Blksize))
	}
	return PyLong_FromLong(DEFAULT_BUFFER_SIZE)
}

var fileio_getsetlist = []PyGetSetDef{
	{Name: "closed", Get: fileio_get_closed, Doc: "True if the file is closed"},
	{Name: "closefd", Get: fileio_get_closefd,
		Doc: "True if the file descriptor will be closed by close()."},
	{Name: "mode", Get: fileio_get_mode, Doc: "String giving the file mode"},
	{Name: "_blksize", Get: fileio_get_blksize, Doc: "Stat st_blksize if available"},
}

// orochi: __weaklistoffset__ and __dictoffset__ of fileio_members are
// tp_weaklistoffset and tp_dictoffset of the static type (see init), as
// PyType_FromMetaclass makes them.
var fileio_members = []PyMemberDef{
	boolMember[fileio]("_finalizing", func(f *fileio) *bool { return &f.finalizing }, ""),
}

// PyFileIO_Type is _io.FileIO (C's fileio_spec).
var PyFileIO_Type TypeObject

func init() {
	PyFileIO_Type = TypeObject{
		TpName:      "_io.FileIO",
		specSlots:   true,
		TpBasicsize: 48, // sizeof(fileio)
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_IMMUTABLETYPE,
		TpRepr:           fileio_repr,
		TpDoc:            _io_FileIO___init____doc__,
		TpMethods:        fileio_methods,
		TpMembers:        fileio_members,
		TpGetset:         fileio_getsetlist,
		TpInit:           _io_FileIO___init__,
		TpNew:            fileio_new,
		TpBase:           &PyRawIOBase_Type,
		TpDictoffset:     40, // offsetof(fileio, dict)
		TpWeaklistoffset: 32, // offsetof(fileio, weakreflist)
		layout:           layoutOfWeak(unsafe.Offsetof(fileio{}.dict), func(o *fileio) **weakrefList { return &o.weakreflist }),
	}
	registerStaticType(&PyFileIO_Type)
}

/* --- The documentation (Modules/_io/clinic/fileio.c.h) --------------- */

const _io_FileIO_close__doc__ = "close($self, /)\n" +
	"--\n" +
	"\n" +
	"Close the file.\n" +
	"\n" +
	"A closed file cannot be used for further I/O operations.  close()\n" +
	"may be called more than once without error."

const _io_FileIO___init____doc__ = "FileIO(file, mode='r', closefd=True, opener=None)\n" +
	"--\n" +
	"\n" +
	"Open a file.\n" +
	"\n" +
	"The mode can be 'r' (default), 'w', 'x' or 'a' for reading,\n" +
	"writing, exclusive creation or appending.  The file will be created\n" +
	"if it doesn't exist when opened for writing or appending; it will be\n" +
	"truncated when opened for writing.  A FileExistsError will be raised\n" +
	"if it already exists when opened for creating.  Opening a file for\n" +
	"creating implies writing so this mode behaves in a similar way to\n" +
	"'w'.  Add a '+' to the mode to allow simultaneous reading and\n" +
	"writing.\n" +
	"\n" +
	"A custom opener can be used by passing a callable as *opener*.\n" +
	"The underlying file descriptor for the file object is then obtained\n" +
	"by calling opener with (*name*, *flags*).  *opener* must return\n" +
	"an open file descriptor (passing os.open as *opener* results in\n" +
	"functionality similar to passing None)."

const _io_FileIO_fileno__doc__ = "fileno($self, /)\n" +
	"--\n" +
	"\n" +
	"Return the underlying file descriptor (an integer)."

const _io_FileIO_readable__doc__ = "readable($self, /)\n" +
	"--\n" +
	"\n" +
	"True if file was opened in a read mode."

const _io_FileIO_writable__doc__ = "writable($self, /)\n" +
	"--\n" +
	"\n" +
	"True if file was opened in a write mode."

const _io_FileIO_seekable__doc__ = "seekable($self, /)\n" +
	"--\n" +
	"\n" +
	"True if file supports random-access."

const _io_FileIO_readinto__doc__ = "readinto($self, buffer, /)\n" +
	"--\n" +
	"\n" +
	"Same as RawIOBase.readinto()."

const _io_FileIO_readall__doc__ = "readall($self, /)\n" +
	"--\n" +
	"\n" +
	"Read all data from the file, returned as bytes.\n" +
	"\n" +
	"Reads until either there is an error or read() returns size 0\n" +
	"(indicates EOF).  If the file is already at EOF, returns an empty\n" +
	"bytes object.\n" +
	"\n" +
	"In non-blocking mode, returns as much data as could be read before\n" +
	"EAGAIN.  If no data is available (EAGAIN is returned before bytes\n" +
	"are read) returns None."

const _io_FileIO_read__doc__ = "read($self, size=-1, /)\n" +
	"--\n" +
	"\n" +
	"Read at most size bytes, returned as bytes.\n" +
	"\n" +
	"If size is less than 0, read all bytes in the file making multiple\n" +
	"read calls.  See ``FileIO.readall``.\n" +
	"\n" +
	"Attempts to make only one system call, retrying only per PEP 475\n" +
	"(EINTR).  This means less data may be returned than requested.\n" +
	"\n" +
	"In non-blocking mode, returns None if no data is available.  Return\n" +
	"an empty bytes object at EOF."

const _io_FileIO_write__doc__ = "write($self, b, /)\n" +
	"--\n" +
	"\n" +
	"Write buffer b to file, return number of bytes written.\n" +
	"\n" +
	"Only makes one system call, so not all of the data may be written.\n" +
	"The number of bytes actually written is returned.  In non-blocking\n" +
	"mode, returns None if the write would block."

const _io_FileIO_seek__doc__ = "seek($self, pos, whence=0, /)\n" +
	"--\n" +
	"\n" +
	"Move to new file position and return the file position.\n" +
	"\n" +
	"Argument offset is a byte count.  Optional argument whence defaults\n" +
	"to SEEK_SET or 0 (offset from start of file, offset should be >= 0);\n" +
	"other values are SEEK_CUR or 1 (move relative to current position,\n" +
	"positive or negative), and SEEK_END or 2 (move relative to end of\n" +
	"file, usually negative, although many platforms allow seeking beyond\n" +
	"the end of a file).\n" +
	"\n" +
	"Note that not all file objects are seekable."

const _io_FileIO_tell__doc__ = "tell($self, /)\n" +
	"--\n" +
	"\n" +
	"Current file position.\n" +
	"\n" +
	"Can raise OSError for non seekable files."

const _io_FileIO_truncate__doc__ = "truncate($self, size=None, /)\n" +
	"--\n" +
	"\n" +
	"Truncate the file to at most size bytes and return the truncated size.\n" +
	"\n" +
	"Size defaults to the current file position, as returned by tell().\n" +
	"The current file position is changed to the value of size."

const _io_FileIO_isatty__doc__ = "isatty($self, /)\n" +
	"--\n" +
	"\n" +
	"True if the file is connected to a TTY device."
