//go:build darwin || linux

// The raw binary stream below the standard streams of an embedding that
// gives PyConfig a Go io.Reader or io.Writer rather than an *os.File.
// create_stdio (pylifecycle_stdio_unix.go) wraps it in the real
// _io.BufferedReader or _io.BufferedWriter and _io.TextIOWrapper.
//
// orochi: CPython's standard streams always have a file descriptor and
// their raw stream is _io.FileIO. This type is the raw stream for
// orochi's embedded streams, which have none. Like FileIO, it is a
// subclass of _io._RawIOBase that implements the methods the buffered
// and text layers use itself, and io.RawIOBase knows it by registration:
// it is registered with each ABC that FileIO is registered with, so with
// io.RawIOBase when io.py registers FileIO (abcCompanions, abcmodule.go).

package vm

import (
	"errors"
	"io"
	"syscall"
	"unsafe"
)

// stdioRawIO is the raw stream of an embedded standard stream.
type stdioRawIO struct {
	Object
	dict *DictObject

	r io.Reader
	w io.Writer

	closed bool

	// weaklist is the list of the stream's weak references:
	// tp_weaklistoffset, which the type inherits from _io.RawIOBase.
	weaklist *weakrefList
}

// stdioRawIO_Type is the type of stdioRawIO.
var stdioRawIO_Type TypeObject

func init() {
	abcCompanions[&PyFileIO_Type] = append(abcCompanions[&PyFileIO_Type], &stdioRawIO_Type)
}

// asStdioRawIO returns the stream op refers to.
func asStdioRawIO(op Value) *stdioRawIO { return cast[stdioRawIO](op.O) }

// newStdioRawIO returns a raw stream over r or w.
func newStdioRawIO(ts *ThreadState, r io.Reader, w io.Writer) Value {
	op := PyType_GenericAlloc(ts, &stdioRawIO_Type, 0)
	if op.IsNULL() {
		return NULL
	}
	self := asStdioRawIO(op)
	self.r = r
	self.w = w
	return op
}

// stdioRaw_error returns the OSError of a failed Go read or write.
func stdioRaw_error(ts *ThreadState, err error) Value {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return PyErr_SetFromErrno(ts, PyExc_OSError, int(errno))
	}
	PyErr_SetString(ts, PyExc_OSError, err.Error())
	return NULL
}

// stdioRaw_unsupported raises io.UnsupportedOperation(message).
func stdioRaw_unsupported(ts *ThreadState, message string) Value {
	return iobase_unsupported(ts, _PyIO_GetState(ts), message)
}

// stdioRaw_checkOpen returns false with the closed-file exception when
// the stream is closed.
func stdioRaw_checkOpen(ts *ThreadState, self *stdioRawIO) bool {
	if self.closed {
		err_closed(ts)
		return false
	}
	return true
}

func stdioRaw_readinto(ts *ThreadState, op, arg Value) Value {
	self := asStdioRawIO(op)
	if !stdioRaw_checkOpen(ts, self) {
		return NULL
	}
	if self.r == nil {
		return stdioRaw_unsupported(ts, "File or stream is not readable.")
	}
	var buffer Py_buffer
	if PyObject_GetBuffer(ts, arg, &buffer, PyBUF_WRITABLE) < 0 {
		return NULL
	}
	defer PyBuffer_Release(ts, &buffer)
	if buffer.Len == 0 {
		return MakeInt(0)
	}
	n, err := self.r.Read(buffer.Buf[:buffer.Len])
	if err != nil && err != io.EOF {
		return stdioRaw_error(ts, err)
	}
	return PyLong_FromSsize_t(n)
}

func stdioRaw_write(ts *ThreadState, op, arg Value) Value {
	self := asStdioRawIO(op)
	if !stdioRaw_checkOpen(ts, self) {
		return NULL
	}
	if self.w == nil {
		return stdioRaw_unsupported(ts, "File or stream is not writable.")
	}
	var buffer Py_buffer
	if PyObject_GetBuffer(ts, arg, &buffer, PyBUF_SIMPLE) < 0 {
		return NULL
	}
	defer PyBuffer_Release(ts, &buffer)
	n, err := self.w.Write(buffer.Buf[:buffer.Len])
	if err != nil {
		return stdioRaw_error(ts, err)
	}
	return PyLong_FromSsize_t(n)
}

func stdioRaw_read(ts *ThreadState, op Value, args []Value) Value {
	self := asStdioRawIO(op)
	if !stdioRaw_checkOpen(ts, self) {
		return NULL
	}
	if self.r == nil {
		return stdioRaw_unsupported(ts, "File or stream is not readable.")
	}
	size := -1
	if len(args) > 1 {
		PyErr_Format(ts, PyExc_TypeError, "read() takes at most 1 argument (%d given)", len(args))
		return NULL
	}
	if len(args) == 1 {
		size = PyLong_AsSsize_t(ts, args[0])
		if size == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
	}
	var data []byte
	var err error
	if size < 0 {
		data, err = io.ReadAll(self.r)
	} else {
		data = make([]byte, size)
		var n int
		n, err = self.r.Read(data)
		data = data[:n]
	}
	if err != nil && err != io.EOF {
		return stdioRaw_error(ts, err)
	}
	return PyBytes_FromStringAndSize(string(data))
}

func stdioRaw_readable(ts *ThreadState, op Value) Value {
	return PyBool_FromLong(asStdioRawIO(op).r != nil)
}

func stdioRaw_writable(ts *ThreadState, op Value) Value {
	return PyBool_FromLong(asStdioRawIO(op).w != nil)
}

func stdioRaw_seekable(ts *ThreadState, op Value) Value { return Py_False }

func stdioRaw_isatty(ts *ThreadState, op Value) Value { return Py_False }

func stdioRaw_fileno(ts *ThreadState, op Value) Value {
	return stdioRaw_unsupported(ts, "fileno")
}

func stdioRaw_seek(ts *ThreadState, op Value, args []Value) Value {
	return stdioRaw_unsupported(ts, "seek")
}

func stdioRaw_tell(ts *ThreadState, op Value) Value {
	return stdioRaw_unsupported(ts, "seek")
}

func stdioRaw_truncate(ts *ThreadState, op Value, args []Value) Value {
	return stdioRaw_unsupported(ts, "truncate")
}

func stdioRaw_flush(ts *ThreadState, op Value) Value {
	self := asStdioRawIO(op)
	if !stdioRaw_checkOpen(ts, self) {
		return NULL
	}
	if flusher, ok := self.w.(interface{ Flush() error }); ok {
		if err := flusher.Flush(); err != nil {
			return stdioRaw_error(ts, err)
		}
	}
	return Py_None
}

func stdioRaw_close(ts *ThreadState, op Value) Value {
	asStdioRawIO(op).closed = true
	// As FileIO's close: the finalizer of a closed stream has nothing to
	// do.
	finalizerRelease(op, iobase_finalize)
	return Py_None
}

func stdioRaw_closed_get(ts *ThreadState, op Value, closure any) Value {
	return PyBool_FromLong(asStdioRawIO(op).closed)
}

func init() {
	stdioRawIO_Type = TypeObject{
		TpName:      "orochi.stdioRawIO",
		TpBasicsize: int(unsafe.Sizeof(stdioRawIO{})),
		TpGetattro:  PyObject_GenericGetAttr,
		TpSetattro:  PyObject_GenericSetAttr,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_DISALLOW_INSTANTIATION | Py_TPFLAGS_IMMUTABLETYPE,
		TpDoc: "Raw binary stream of an embedded standard stream.",
		TpMethods: []PyMethodDef{
			{MlName: "readinto", MlMeth: methO(stdioRaw_readinto), MlFlags: METH_O},
			{MlName: "readinto1", MlMeth: methO(stdioRaw_readinto), MlFlags: METH_O},
			{MlName: "read", MlMeth: methFastcall(stdioRaw_read), MlFlags: METH_FASTCALL},
			{MlName: "read1", MlMeth: methFastcall(stdioRaw_read), MlFlags: METH_FASTCALL},
			{MlName: "write", MlMeth: methO(stdioRaw_write), MlFlags: METH_O},
			{MlName: "readable", MlMeth: methNoargs(stdioRaw_readable), MlFlags: METH_NOARGS},
			{MlName: "writable", MlMeth: methNoargs(stdioRaw_writable), MlFlags: METH_NOARGS},
			{MlName: "seekable", MlMeth: methNoargs(stdioRaw_seekable), MlFlags: METH_NOARGS},
			{MlName: "isatty", MlMeth: methNoargs(stdioRaw_isatty), MlFlags: METH_NOARGS},
			{MlName: "fileno", MlMeth: methNoargs(stdioRaw_fileno), MlFlags: METH_NOARGS},
			{MlName: "seek", MlMeth: methFastcall(stdioRaw_seek), MlFlags: METH_FASTCALL},
			{MlName: "tell", MlMeth: methNoargs(stdioRaw_tell), MlFlags: METH_NOARGS},
			{MlName: "truncate", MlMeth: methFastcall(stdioRaw_truncate), MlFlags: METH_FASTCALL},
			{MlName: "flush", MlMeth: methNoargs(stdioRaw_flush), MlFlags: METH_NOARGS},
			{MlName: "close", MlMeth: methNoargs(stdioRaw_close), MlFlags: METH_NOARGS},
		},
		TpBase: &PyRawIOBase_Type,
		TpGetset: []PyGetSetDef{
			{Name: "closed", Get: stdioRaw_closed_get, Doc: "True if the file is closed"},
		},
		TpDictoffset: int(unsafe.Offsetof(stdioRawIO{}.dict)),
		layout: layoutOfWeak(unsafe.Offsetof(stdioRawIO{}.dict),
			func(o *stdioRawIO) **weakrefList { return &o.weaklist }),
	}
	registerStaticType(&stdioRawIO_Type)
}
