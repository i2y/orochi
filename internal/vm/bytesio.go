//go:build darwin || linux

// Translates Modules/_io/bytesio.c of CPython 3.15.3, with the argument
// parsing of Modules/_io/clinic/bytesio.c.h before each function it parses
// for: _io.BytesIO, buffered binary I/O over an in-memory bytes buffer,
// and _io._BytesIOBuffer, the object whose buffer the memoryview of
// getbuffer() views.
//
// orochi: how this differs from CPython:
//   - The types are static types (see iomodule.go's header).
//   - The buffer is a bytes object, as in C, which bytesio writes into
//     while no one else refers to it. A bytes object holds a Go string
//     here, so bytesio makes its buffers itself (bytesio_bytes_new and
//     resize_unshared_buffer_lock_held, for C's PyBytes_FromStringAndSize(NULL, size)
//     and _PyBytes_Resize: the string is over the memory of a slice made
//     there) and writes through a slice over that memory (bytesio_mem),
//     only while the buffer is its own. Bytes it hands out are copies or
//     a buffer it no longer writes into.
//   - SHARED_BUF: C asks whether buf has references besides self->buf
//     (_PyObject_IsUniquelyReferenced). Go's collector counts none, so
//     bytesio marks the buffer shared when it hands buf out (getvalue(),
//     read(), __getstate__) or takes a bytes object it did not make
//     (__init__'s, the empty bytes object), and makes it its own again
//     by copying it (unshare_buffer_lock_held), as C does. So a buffer
//     stays shared after the other references go, where C would write
//     into it again: only __sizeof__ shows it, leaving the buffer out.
//   - bytesio_dealloc, bytesio_traverse, bytesio_clear,
//     bytesiobuf_traverse and bytesiobuf_dealloc are left out: there is
//     no reference counting or deallocation (see iobase.go's header). So
//     a memoryview of getbuffer() that is dropped without being released
//     keeps its BytesIO exported (memoryview's dealloc releases it in C):
//     the BytesIO cannot be resized or closed until the view is released
//     (release() or a with block).
//   - Past the bound of orochi's allocations (allocTooLarge), a new
//     buffer fails with MemoryError, as C's PyObject_Malloc does.
//   - bytesiobuf_getbuffer raises check_closed's ValueError for a closed
//     BytesIO, whose NULL buffer C dereferences.

package vm

import (
	"bytes"
	"reflect"
	"sync/atomic"
	"unsafe"
)

/*[clinic input]
module _io
class _io.BytesIO "bytesio *" "clinic_state()->PyBytesIO_Type"
[clinic start generated code]*/

// bytesio is an instance of _io.BytesIO.
type bytesio struct {
	Object
	buf         Value
	pos         int
	stringSize  int
	dict        *DictObject
	weakreflist *weakrefList
	exports     int64
	// orochi: views tracks the exports of the memoryviews of getbuffer()
	// (memoryview_exports.go).
	views memoryview_exports
	// orochi: scanCounts is the scan-mode bookkeeping of the exports
	// (memoryview_exports.go).
	scanCounts memoryview_counters
	// orochi: bufShared stands in for the reference count of buf (see
	// SHARED_BUF).
	bufShared bool
	// orochi: memCap is the size of the memory that the string of buf starts,
	// while the buffer is its own.
	memCap int
	// orochi: holders is what the search for dropped objects over the
	// BytesIO remembers (dropped.go).
	holders holderMark
}

func bytesio_CAST(op Value) *bytesio { return cast[bytesio](op.O) }

// bytesiobuf is an instance of _io._BytesIOBuffer.
type bytesiobuf struct {
	Object
	source *bytesio
}

func bytesiobuf_CAST(op Value) *bytesiobuf { return cast[bytesiobuf](op.O) }

// The bytesio object can be in three states:
//   - Py_REFCNT(buf) == 1, exports == 0.
//   - Py_REFCNT(buf) > 1.  exports == 0,
//     first modification or export causes the internal buffer copying.
//   - exports > 0.  Py_REFCNT(buf) == 1, any modifications are forbidden.

func check_closed(ts *ThreadState, self *bytesio) int {
	if self.buf.IsNULL() {
		PyErr_SetString(ts, PyExc_ValueError, "I/O operation on closed file.")
		return 1
	}
	return 0
}

func check_exports(ts *ThreadState, self *bytesio) int {
	if atomic.LoadInt64(&self.exports) > 0 {
		// orochi: a temporary getbuffer() view that CPython's reference
		// counts have released by now still counts here. Scan the running
		// frames and release the exports they do not hold, as the
		// bytearray's resize does (memoryview_settle_exports). This is the
		// registration the exporter list needs: without it a dropped
		// getbuffer() view locked the BytesIO forever.
		memoryview_settle_exports(ts, &self.scanCounts, &self.views, "BytesIO")
	}
	if atomic.LoadInt64(&self.exports) > 0 {
		PyErr_SetString(ts, PyExc_BufferError,
			"Existing exports of data: object cannot be re-sized")
		return 1
	}
	return 0
}

// C's CHECK_CLOSED(self) and CHECK_EXPORTS(self) return NULL when
// check_closed or check_exports fails: they are written out where C uses
// them.

// SHARED_BUF reports whether the buffer of self has references besides
// self->buf. orochi: C's !_PyObject_IsUniquelyReferenced(self->buf); see
// the header. An empty buffer is the empty bytes object, which is
// immortal: C never finds it uniquely referenced.
func SHARED_BUF(self *bytesio) bool {
	return self.bufShared || PyBytes_GET_SIZE(self.buf) == 0
}

// bytesio_mem is PyBytes_AS_STRING(buf) where bytesio reads or writes its
// buffer buf. orochi: a slice over the memory of the string of the bytes
// object, which bytesio writes into only while the buffer is its own: it
// made it (bytesio_bytes_new) and does not share it (!SHARED_BUF).
func bytesio_mem(buf Value) []byte {
	s := PyBytes_AS_STRING(buf)
	return unsafe.Slice(unsafe.StringData(s), len(s))
}

// bytesio_bytes_new is PyBytes_FromStringAndSize(NULL, size) (with
// _PyBytes_FromSize) for a buffer of bytesio: a bytes object of size
// bytes, which its maker fills in. orochi: its string is over the memory
// of a slice made here (zeroed, where C leaves it uninitialized), which
// bytesio writes into through bytesio_mem while the buffer is its own;
// past allocTooLarge's bound it fails with MemoryError, as C's
// PyObject_Malloc does.
func bytesio_bytes_new(ts *ThreadState, size int) Value {
	if size < 0 {
		PyErr_SetString(ts, PyExc_SystemError,
			"Negative size passed to PyBytes_FromStringAndSize")
		return NULL
	}
	if size == 0 {
		return PyBytes_FromString("") // bytes_get_empty()
	}
	// PyBytesObject_SIZE is 33 bytes on 64-bit platforms.
	if uint(size) > uint(maxSsize)-33 {
		PyErr_SetString(ts, PyExc_OverflowError,
			"byte string is too large")
		return NULL
	}
	if allocTooLarge(size) {
		return PyErr_NoMemory(ts)
	}
	mem := make([]byte, size)
	return valueOf(&PyBytesObject{Object: Object{ObType: &PyBytes_Type}, obShash: -1,
		obSval: unsafe.String(&mem[0], size)})
}

// resize_unshared_buffer_lock_held resizes the buffer of self, which is its
// own, as _PyBytes_ResizeKeepOnError does: on failure the old buffer stays, so
// the BytesIO is not closed by it (C's _PyBytes_Resize would leave NULL). C
// reallocates the bytes object. orochi: nothing else refers to it, so its string
// changes. New memory has room for half as much again, up to bytesioRoomMost
// bytes, so that many small writes do not copy what is there at each; the room
// is not part of the string, whose length is what sys.getsizeof sees.
func resize_unshared_buffer_lock_held(ts *ThreadState, self *bytesio, size int) int {
	old := PyBytes_GET_SIZE(self.buf)
	if size == old {
		return 0
	}
	if size <= 0 {
		if size < 0 {
			PyErr_BadInternalCall(ts)
			return -1
		}
		self.buf = PyBytes_FromString("") // bytes_get_empty()
		return 0
	}
	op := asBytes(self.buf)
	if size > self.memCap || size < self.memCap-self.memCap/8 && self.memCap > bytesioKeepMost {
		if allocTooLarge(size) {
			PyErr_NoMemory(ts)
			return -1
		}
		room := size
		if size > old && size <= bytesioRoomMost {
			room += max(size/2, 32)
		}
		mem := make([]byte, room)
		copy(mem, op.obSval)
		op.obSval = unsafe.String(&mem[0], room)
		self.memCap = room
	}
	op.obSval = unsafe.String(unsafe.StringData(op.obSval), size)
	return 0
}

const (
	bytesioRoomMost = 4 << 20 // the largest buffer that gets room to grow
	bytesioKeepMost = 256     // memory that a smaller buffer keeps
)

/*
Internal routine to get a line from the buffer of a BytesIO
object. Returns the length between the current position to the
next newline character.
*/
func scan_eol_lock_held(self *bytesio, len int) int {
	var start, maxlen int

	if self.pos >= self.stringSize {
		return 0
	}

	/* Move to the end of the line, up to the end of the string, s. */
	maxlen = self.stringSize - self.pos
	if len < 0 || len > maxlen {
		len = maxlen
	}

	if len != 0 {
		start = self.pos
		n := bytes.IndexByte(bytesio_mem(self.buf)[start:start+len], '\n') // memchr
		if n >= 0 {
			/* Get the length from the current position to the end of
			   the line. */
			len = n + 1
		}
	}

	return len
}

/*
Internal routine for detaching the shared buffer of BytesIO objects.
The caller should ensure that the 'size' argument is non-negative and
not lesser than self->string_size.  Returns 0 on success, -1 otherwise.
*/
func unshare_buffer_lock_held(ts *ThreadState, self *bytesio, size uint) int {
	var new_buf Value
	// orochi: C passes the size_t to PyBytes_FromStringAndSize's
	// Py_ssize_t, which the conversion makes negative past PY_SSIZE_T_MAX.
	new_buf = bytesio_bytes_new(ts, int(size))
	if new_buf.IsNULL() {
		return -1
	}
	copy(bytesio_mem(new_buf), bytesio_mem(self.buf)[:self.stringSize])
	self.buf = new_buf
	self.memCap = int(size)
	self.bufShared = false
	return 0
}

/*
Internal routine for changing the size of the buffer of BytesIO objects.
The caller should ensure that the 'size' argument is non-negative.  Returns
0 on success, -1 otherwise.
*/
func resize_buffer_lock_held(ts *ThreadState, self *bytesio, size uint) int {
	/* Here, unsigned types are used to avoid dealing with signed integer
	   overflow, which is undefined in C. */
	alloc := uint(PyBytes_GET_SIZE(self.buf))

	/* For simplicity, stay in the range of the signed type. Anyway, Python
	   doesn't allow strings to be longer than this. */
	if size > uint(maxSsize) {
		goto overflow
	}

	if size < alloc/2 {
		/* Major downsize; resize down to exact size. */
		alloc = size + 1
	} else if size < alloc {
		/* Within allocated size; quick exit */
		return 0
	} else if float64(size) <= float64(alloc)*1.125 {
		/* Moderate upsize; overallocate similar to list_resize() */
		if size < 9 {
			alloc = size + (size >> 3) + 3
		} else {
			alloc = size + (size >> 3) + 6
		}
	} else {
		/* Major upsize; resize up to exact size */
		alloc = size + 1
	}
	if alloc > uint(maxSsize) {
		goto overflow
	}

	if SHARED_BUF(self) {
		if unshare_buffer_lock_held(ts, self, alloc) < 0 {
			return -1
		}
	} else {
		// orochi: as for unshare_buffer_lock_held, the size_t becomes
		// _PyBytes_Resize's Py_ssize_t.
		if resize_unshared_buffer_lock_held(ts, self, int(alloc)) < 0 {
			return -1
		}
	}

	return 0

overflow:
	PyErr_SetString(ts, PyExc_OverflowError,
		"new buffer size too large")
	return -1
}

/*
Internal routine for writing a string of bytes to the buffer of a BytesIO
object. Returns the number of bytes written, or -1 on error.
Inlining is disabled because it's significantly decreases performance
of writelines() in PGO build.
*/
func write_bytes_lock_held(ts *ThreadState, self *bytesio, b Value) int {
	if PyBytes_CheckExact(b) { // orochi: without a view, which is an allocation
		return write_data_lock_held(ts, self, ucsSlice[uint8](PyBytes_AS_STRING(b)))
	}
	var buf Py_buffer
	if PyObject_GetBuffer(ts, b, &buf, PyBUF_CONTIG_RO) < 0 {
		return -1
	}
	len := write_data_lock_held(ts, self, buf.Buf[:buf.Len])
	PyBuffer_Release(ts, &buf)
	return len
}

// write_data_lock_held is write_bytes_lock_held with the bytes at hand.
func write_data_lock_held(ts *ThreadState, self *bytesio, data []byte) int {
	var endpos uint

	if check_closed(ts, self) != 0 || check_exports(ts, self) != 0 {
		return -1
	}

	if len(data) == 0 {
		return 0
	}

	endpos = uint(self.pos) + uint(len(data))
	if endpos > uint(PyBytes_GET_SIZE(self.buf)) {
		if resize_buffer_lock_held(ts, self, endpos) < 0 {
			return -1
		}
	} else if SHARED_BUF(self) {
		if unshare_buffer_lock_held(ts, self, max(endpos, uint(self.stringSize))) < 0 {
			return -1
		}
	}

	if self.pos > self.stringSize {
		// In case of overseek, pad with null bytes the buffer region between
		// the end of stream and the current position.
		//
		//   0   lo      string_size                           hi
		//   |   |<---used--->|<----------available----------->|
		//   |   |            <--to pad-->|<---to write--->    |
		//   0   buf                   position
		clear(bytesio_mem(self.buf)[self.stringSize:self.pos])
	}

	/* Copy the data to the internal buffer, overwriting some of the existing
	   data if self->pos < self->string_size. */
	copy(bytesio_mem(self.buf)[self.pos:], data)
	self.pos = int(endpos)

	/* Set the new length of the internal string if it has changed. */
	if uint(self.stringSize) < endpos {
		self.stringSize = int(endpos)
	}

	return len(data)
}

func bytesio_get_closed(ts *ThreadState, op Value, closure any) Value {
	var ret Value
	self := bytesio_CAST(op)
	if self.buf.IsNULL() {
		ret = Py_True
	} else {
		ret = Py_False
	}
	return ret
}

/*[clinic input]
@critical_section
_io.BytesIO.readable

Returns True if the IO object can be read.
[clinic start generated code]*/

func _io_BytesIO_readable(ts *ThreadState, self Value) Value {
	return _io_BytesIO_readable_impl(ts, bytesio_CAST(self))
}

func _io_BytesIO_readable_impl(ts *ThreadState, self *bytesio) Value {
	if check_closed(ts, self) != 0 {
		return NULL
	}
	return Py_True
}

/*[clinic input]
@critical_section
_io.BytesIO.writable

Returns True if the IO object can be written.
[clinic start generated code]*/

func _io_BytesIO_writable(ts *ThreadState, self Value) Value {
	return _io_BytesIO_writable_impl(ts, bytesio_CAST(self))
}

func _io_BytesIO_writable_impl(ts *ThreadState, self *bytesio) Value {
	if check_closed(ts, self) != 0 {
		return NULL
	}
	return Py_True
}

/*[clinic input]
@critical_section
_io.BytesIO.seekable

Returns True if the IO object can be seeked.
[clinic start generated code]*/

func _io_BytesIO_seekable(ts *ThreadState, self Value) Value {
	return _io_BytesIO_seekable_impl(ts, bytesio_CAST(self))
}

func _io_BytesIO_seekable_impl(ts *ThreadState, self *bytesio) Value {
	if check_closed(ts, self) != 0 {
		return NULL
	}
	return Py_True
}

/*[clinic input]
@critical_section
_io.BytesIO.flush

Does nothing.
[clinic start generated code]*/

func _io_BytesIO_flush(ts *ThreadState, self Value) Value {
	return _io_BytesIO_flush_impl(ts, bytesio_CAST(self))
}

func _io_BytesIO_flush_impl(ts *ThreadState, self *bytesio) Value {
	if check_closed(ts, self) != 0 {
		return NULL
	}
	return Py_None
}

/*[clinic input]
@critical_section
_io.BytesIO.getbuffer

    cls: defining_class
    /

Get a read-write view over the contents of the BytesIO object.
[clinic start generated code]*/

func _io_BytesIO_getbuffer(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	if builtinNargs(args, kwnames) != 0 || (kwnames != nil && len(kwnames.ObItem) != 0) {
		PyErr_SetString(ts, PyExc_TypeError, "getbuffer() takes no arguments")
		return NULL
	}
	return _io_BytesIO_getbuffer_impl(ts, bytesio_CAST(self), cls)
}

func _io_BytesIO_getbuffer_impl(ts *ThreadState, self *bytesio, cls *TypeObject) Value {
	state := get_io_state_by_cls(ts, cls)
	typ := state.PyBytesIOBuffer_Type
	var buf *bytesiobuf
	var view Value

	settleBytesIO(ts, self) // orochi: dropped_files.go
	if check_closed(ts, self) != 0 {
		return NULL
	}

	// type->tp_alloc(type, 0)
	op := PyType_GenericAlloc(ts, typ, 0)
	if op.IsNULL() {
		return NULL
	}
	buf = bytesiobuf_CAST(op)
	buf.source = self
	view = PyMemoryView_FromObject(ts, op)
	return view
}

/*[clinic input]
@critical_section
_io.BytesIO.getvalue

Retrieve the entire contents of the BytesIO object.
[clinic start generated code]*/

func _io_BytesIO_getvalue(ts *ThreadState, self Value) Value {
	return _io_BytesIO_getvalue_impl(ts, bytesio_CAST(self))
}

func _io_BytesIO_getvalue_impl(ts *ThreadState, self *bytesio) Value {
	settleBytesIO(ts, self) // orochi: dropped_files.go
	if check_closed(ts, self) != 0 {
		return NULL
	}
	if self.stringSize <= 1 || atomic.LoadInt64(&self.exports) > 0 {
		return PyBytes_FromStringAndSize(string(bytesio_mem(self.buf)[:self.stringSize]))
	}

	if self.stringSize != PyBytes_GET_SIZE(self.buf) {
		if SHARED_BUF(self) {
			if unshare_buffer_lock_held(ts, self, uint(self.stringSize)) < 0 {
				return NULL
			}
		} else {
			if resize_unshared_buffer_lock_held(ts, self, self.stringSize) < 0 {
				return NULL
			}
		}
	}
	// orochi: buf is handed out (see SHARED_BUF).
	self.bufShared = true
	return self.buf
}

/*[clinic input]
@critical_section
_io.BytesIO.isatty

Always returns False.

BytesIO objects are not connected to a TTY-like device.
[clinic start generated code]*/

func _io_BytesIO_isatty(ts *ThreadState, self Value) Value {
	return _io_BytesIO_isatty_impl(ts, bytesio_CAST(self))
}

func _io_BytesIO_isatty_impl(ts *ThreadState, self *bytesio) Value {
	if check_closed(ts, self) != 0 {
		return NULL
	}
	return Py_False
}

/*[clinic input]
@critical_section
_io.BytesIO.tell

Current file position, an integer.
[clinic start generated code]*/

func _io_BytesIO_tell(ts *ThreadState, self Value) Value {
	return _io_BytesIO_tell_impl(ts, bytesio_CAST(self))
}

func _io_BytesIO_tell_impl(ts *ThreadState, self *bytesio) Value {
	settleBytesIO(ts, self) // orochi: dropped_files.go
	if check_closed(ts, self) != 0 {
		return NULL
	}
	return PyLong_FromSsize_t(self.pos)
}

func read_bytes_lock_held(ts *ThreadState, self *bytesio, size int) Value {
	var output int

	if size > 1 &&
		self.pos == 0 && size == PyBytes_GET_SIZE(self.buf) &&
		atomic.LoadInt64(&self.exports) == 0 {
		self.pos += size
		// orochi: buf is handed out (see SHARED_BUF).
		self.bufShared = true
		return self.buf
	}

	/* gh-141311: Avoid undefined behavior when self->pos (limit PY_SSIZE_T_MAX)
	   is beyond the size of self->buf. Assert above validates size is always in
	   bounds. When self->pos is out of bounds calling code sets size to 0. */
	if size == 0 {
		return PyBytes_FromStringAndSize("")
	}

	output = self.pos
	self.pos += size
	return bytesCopy(bytesio_mem(self.buf)[output : output+size])
}

/*[clinic input]
@critical_section
_io.BytesIO.read
    size: Py_ssize_t(accept={int, NoneType}) = -1
    /

Read at most size bytes, returned as a bytes object.

If the size argument is negative, read until EOF is reached.
Return an empty bytes object at EOF.
[clinic start generated code]*/

func _io_BytesIO_read(ts *ThreadState, self Value, args []Value) Value {
	nargs := len(args)
	size := -1

	if !_PyArg_CheckPositional(ts, "read", nargs, 0, 1) {
		return NULL
	}
	if nargs < 1 {
		goto skip_optional
	}
	if _Py_convert_optional_to_ssize_t(ts, args[0], &size) == 0 {
		return NULL
	}
skip_optional:
	return _io_BytesIO_read_impl(ts, bytesio_CAST(self), size)
}

func _io_BytesIO_read_impl(ts *ThreadState, self *bytesio, size int) Value {
	var n int

	settleBytesIO(ts, self) // orochi: dropped_files.go
	if check_closed(ts, self) != 0 {
		return NULL
	}

	/* adjust invalid sizes */
	n = self.stringSize - self.pos
	if size < 0 || size > n {
		size = n
		if size < 0 {
			size = 0
		}
	}

	return read_bytes_lock_held(ts, self, size)
}

/*[clinic input]
@critical_section
_io.BytesIO.read1
    size: Py_ssize_t(accept={int, NoneType}) = -1
    /

Read at most size bytes, returned as a bytes object.

If the size argument is negative or omitted, read until EOF is
reached.  Return an empty bytes object at EOF.
[clinic start generated code]*/

func _io_BytesIO_read1(ts *ThreadState, self Value, args []Value) Value {
	nargs := len(args)
	size := -1

	if !_PyArg_CheckPositional(ts, "read1", nargs, 0, 1) {
		return NULL
	}
	if nargs < 1 {
		goto skip_optional
	}
	if _Py_convert_optional_to_ssize_t(ts, args[0], &size) == 0 {
		return NULL
	}
skip_optional:
	return _io_BytesIO_read1_impl(ts, bytesio_CAST(self), size)
}

func _io_BytesIO_read1_impl(ts *ThreadState, self *bytesio, size int) Value {
	return _io_BytesIO_read_impl(ts, self, size)
}

/*[clinic input]
@critical_section
_io.BytesIO.readline
    size: Py_ssize_t(accept={int, NoneType}) = -1
    /

Next line from the file, as a bytes object.

Retain newline.  A non-negative size argument limits the maximum
number of bytes to return (an incomplete line may be returned then).
Return an empty bytes object at EOF.
[clinic start generated code]*/

func _io_BytesIO_readline(ts *ThreadState, self Value, args []Value) Value {
	nargs := len(args)
	size := -1

	if !_PyArg_CheckPositional(ts, "readline", nargs, 0, 1) {
		return NULL
	}
	if nargs < 1 {
		goto skip_optional
	}
	if _Py_convert_optional_to_ssize_t(ts, args[0], &size) == 0 {
		return NULL
	}
skip_optional:
	return _io_BytesIO_readline_impl(ts, bytesio_CAST(self), size)
}

func _io_BytesIO_readline_impl(ts *ThreadState, self *bytesio, size int) Value {
	var n int

	settleBytesIO(ts, self) // orochi: dropped_files.go
	if check_closed(ts, self) != 0 {
		return NULL
	}

	n = scan_eol_lock_held(self, size)

	return read_bytes_lock_held(ts, self, n)
}

/*[clinic input]
@critical_section
_io.BytesIO.readlines
    size as arg: object = None
    /

List of bytes objects, each a line from the file.

Call readline() repeatedly and return a list of the lines so read.
The optional size argument, if given, is an approximate bound on the
total number of bytes in the lines returned.
[clinic start generated code]*/

func _io_BytesIO_readlines(ts *ThreadState, self Value, args []Value) Value {
	nargs := len(args)
	arg := Py_None

	if !_PyArg_CheckPositional(ts, "readlines", nargs, 0, 1) {
		return NULL
	}
	if nargs < 1 {
		goto skip_optional
	}
	arg = args[0]
skip_optional:
	return _io_BytesIO_readlines_impl(ts, bytesio_CAST(self), arg)
}

func _io_BytesIO_readlines_impl(ts *ThreadState, self *bytesio, arg Value) Value {
	var maxsize, size, n int
	var result, line Value
	var output int

	if check_closed(ts, self) != 0 {
		return NULL
	}

	if PyLong_Check(arg) {
		maxsize = PyLong_AsSsize_t(ts, arg)
		if maxsize == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
	} else if Is(arg, Py_None) {
		/* No size limit, by default. */
		maxsize = -1
	} else {
		return PyErr_Format(ts, PyExc_TypeError, "integer argument expected, got '%s'",
			Py_TYPE(arg).TpName)
	}

	size = 0
	result = valueOf(PyList_New(0))

	output = self.pos
	for {
		n = scan_eol_lock_held(self, -1)
		if n == 0 {
			break
		}
		self.pos += n
		line = PyBytes_FromStringAndSize(string(bytesio_mem(self.buf)[output : output+n]))
		if PyList_Append(ts, result, line) == -1 {
			return NULL
		}
		size += n
		if maxsize > 0 && size >= maxsize {
			break
		}
		output += n
	}
	return result
}

/*[clinic input]
@critical_section
_io.BytesIO.readinto
    buffer: Py_buffer(accept={rwbuffer})
    /

Read bytes into buffer.

Returns number of bytes read (0 for EOF), or None if the object
is set not to block and has no data to read.
[clinic start generated code]*/

func _io_BytesIO_readinto(ts *ThreadState, self Value, arg Value) Value {
	return_value := NULL
	var buffer Py_buffer

	if PyObject_GetBuffer(ts, arg, &buffer, PyBUF_WRITABLE) < 0 {
		_PyArg_BadArgument(ts, "readinto", "argument", "read-write bytes-like object", arg)
		goto exit
	}
	return_value = _io_BytesIO_readinto_impl(ts, bytesio_CAST(self), &buffer)

exit:
	/* Cleanup for buffer */
	if !buffer.Obj.IsNULL() {
		PyBuffer_Release(ts, &buffer)
	}

	return return_value
}

func _io_BytesIO_readinto_impl(ts *ThreadState, self *bytesio, buffer *Py_buffer) Value {
	var len, n int

	settleBytesIO(ts, self) // orochi: dropped_files.go
	if check_closed(ts, self) != 0 {
		return NULL
	}

	/* adjust invalid sizes */
	len = buffer.Len
	n = self.stringSize - self.pos
	if len > n {
		len = n
		if len < 0 {
			/* gh-141311: Avoid undefined behavior when self->pos (limit
			   PY_SSIZE_T_MAX) points beyond the size of self->buf. */
			return PyLong_FromSsize_t(0)
		}
	}

	copy(buffer.Buf[:len], bytesio_mem(self.buf)[self.pos:self.pos+len])
	self.pos += len

	return PyLong_FromSsize_t(len)
}

/*[clinic input]
@critical_section
_io.BytesIO.truncate
    size: object = None
    /

Truncate the file to at most size bytes.

Size defaults to the current file position, as returned by tell().
The current file position is unchanged.  Returns the new size.
[clinic start generated code]*/

func _io_BytesIO_truncate(ts *ThreadState, self Value, args []Value) Value {
	nargs := len(args)
	size := Py_None

	if !_PyArg_CheckPositional(ts, "truncate", nargs, 0, 1) {
		return NULL
	}
	if nargs < 1 {
		goto skip_optional
	}
	size = args[0]
skip_optional:
	return _io_BytesIO_truncate_impl(ts, bytesio_CAST(self), size)
}

func _io_BytesIO_truncate_impl(ts *ThreadState, self *bytesio, size Value) Value {
	settleBytesIO(ts, self) // orochi: dropped_files.go
	if check_closed(ts, self) != 0 {
		return NULL
	}
	if check_exports(ts, self) != 0 {
		return NULL
	}

	var new_size int

	if Is(size, Py_None) {
		new_size = self.pos
	} else {
		new_size = PyNumber_AsSsize_t(ts, size, PyExc_OverflowError)
		if new_size == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		if new_size < 0 {
			return PyErr_Format(ts, PyExc_ValueError,
				"negative size value %zd", new_size)
		}
		if check_closed(ts, self) != 0 {
			return NULL
		}
		if check_exports(ts, self) != 0 {
			return NULL
		}
	}

	if new_size < self.stringSize {
		old_string_size := self.stringSize
		self.stringSize = new_size
		if resize_buffer_lock_held(ts, self, uint(new_size)) < 0 {
			self.stringSize = old_string_size
			return NULL
		}
	}

	return PyLong_FromSsize_t(new_size)
}

func bytesio_iternext_lock_held(ts *ThreadState, op Value) Value {
	var n int
	self := bytesio_CAST(op)

	if check_closed(ts, self) != 0 {
		return NULL
	}

	n = scan_eol_lock_held(self, -1)

	if n == 0 {
		return NULL
	}

	return read_bytes_lock_held(ts, self, n)
}

func bytesio_iternext(ts *ThreadState, op Value) Value {
	settleBytesIO(ts, bytesio_CAST(op)) // orochi: dropped_files.go
	return bytesio_iternext_lock_held(ts, op)
}

/*[clinic input]
@critical_section
_io.BytesIO.seek
    pos: Py_ssize_t
    whence: int = 0
    /

Change stream position.

Seek to byte offset pos relative to position indicated by whence:
     0  Start of stream (the default).  pos should be >= 0;
     1  Current position - pos may be negative;
     2  End of stream - pos usually negative.
Returns the new absolute position.
[clinic start generated code]*/

func _io_BytesIO_seek(ts *ThreadState, self Value, args []Value) Value {
	nargs := len(args)
	var pos int
	whence := 0

	if !_PyArg_CheckPositional(ts, "seek", nargs, 1, 2) {
		return NULL
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args[0])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		pos = ival
	}
	if nargs < 2 {
		goto skip_optional
	}
	whence = PyLong_AsInt(ts, args[1])
	if whence == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
skip_optional:
	return _io_BytesIO_seek_impl(ts, bytesio_CAST(self), pos, whence)
}

func _io_BytesIO_seek_impl(ts *ThreadState, self *bytesio, pos int, whence int) Value {
	if _PyIter_CheckBounds(ts, 1) != 0 {
		return NULL
	}
	settleBytesIO(ts, self) // orochi: dropped_files.go
	if check_closed(ts, self) != 0 {
		return NULL
	}

	if pos < 0 && whence == 0 {
		return PyErr_Format(ts, PyExc_ValueError,
			"negative seek value %zd", pos)
	}

	/* whence = 0: offset relative to beginning of the string.
	   whence = 1: offset relative to current position.
	   whence = 2: offset relative the end of the string. */
	if whence == 1 {
		if pos > maxSsize-self.pos {
			PyErr_SetString(ts, PyExc_OverflowError,
				"new position too large")
			return NULL
		}
		pos += self.pos
	} else if whence == 2 {
		if pos > maxSsize-self.stringSize {
			PyErr_SetString(ts, PyExc_OverflowError,
				"new position too large")
			return NULL
		}
		pos += self.stringSize
	} else if whence != 0 {
		return PyErr_Format(ts, PyExc_ValueError,
			"invalid whence (%i, should be 0, 1 or 2)", whence)
	}

	if pos < 0 {
		pos = 0
	}
	self.pos = pos

	return PyLong_FromSsize_t(self.pos)
}

/*[clinic input]
@critical_section
_io.BytesIO.write
    b: object
    /

Write bytes to file.

Return the number of bytes written.
[clinic start generated code]*/

func _io_BytesIO_write(ts *ThreadState, self Value, b Value) Value {
	return _io_BytesIO_write_impl(ts, bytesio_CAST(self), b)
}

func _io_BytesIO_write_impl(ts *ThreadState, self *bytesio, b Value) Value {
	settleBytesIO(ts, self) // orochi: dropped_files.go
	n := write_bytes_lock_held(ts, self, b)
	if n >= 0 {
		return PyLong_FromSsize_t(n)
	}
	return NULL
}

/*[clinic input]
@critical_section
_io.BytesIO.writelines
    lines: object
    /

Write lines to the file.

Note that newlines are not added.  lines can be any iterable object
producing bytes-like objects.  This is equivalent to calling write()
for each element.
[clinic start generated code]*/

func _io_BytesIO_writelines(ts *ThreadState, self Value, lines Value) Value {
	return _io_BytesIO_writelines_impl(ts, bytesio_CAST(self), lines)
}

func _io_BytesIO_writelines_impl(ts *ThreadState, self *bytesio, lines Value) Value {
	var it, item Value

	settleBytesIO(ts, self) // orochi: dropped_files.go
	if check_closed(ts, self) != 0 {
		return NULL
	}

	it = PyObject_GetIter(ts, lines)
	if it.IsNULL() {
		return NULL
	}

	for {
		item = PyIter_Next(ts, it)
		if item.IsNULL() {
			break
		}
		ret := write_bytes_lock_held(ts, self, item)
		if ret < 0 {
			return NULL
		}
	}

	/* See if PyIter_Next failed */
	if PyErr_Occurred(ts) != nil {
		return NULL
	}

	return Py_None
}

/*[clinic input]
@critical_section
_io.BytesIO.close

Disable all I/O operations.
[clinic start generated code]*/

func _io_BytesIO_close(ts *ThreadState, self Value) Value {
	return _io_BytesIO_close_impl(ts, bytesio_CAST(self))
}

func _io_BytesIO_close_impl(ts *ThreadState, self *bytesio) Value {
	settleBytesIO(ts, self) // orochi: dropped_files.go
	if check_exports(ts, self) != 0 {
		return NULL
	}
	self.buf = NULL
	self.bufShared = false
	return Py_None
}

/* Pickling support.

   Note that only pickle protocol 2 and onward are supported since we use
   extended __reduce__ API of PEP 307 to make BytesIO instances picklable.

   Providing support for protocol < 2 would require the __reduce_ex__ method
   which is notably long-winded when defined properly.

   For BytesIO, the implementation would similar to one coded for
   object.__reduce_ex__, but slightly less general. To be more specific, we
   could call bytesio_getstate directly and avoid checking for the presence of
   a fallback __reduce__ method. However, we would still need a __newobj__
   function to use the efficient instance representation of PEP 307.
*/

func bytesio_getstate_lock_held(ts *ThreadState, op Value) Value {
	self := bytesio_CAST(op)
	initvalue := _io_BytesIO_getvalue_impl(ts, self)
	var dict Value
	var state Value

	if initvalue.IsNULL() {
		return NULL
	}
	if self.dict == nil {
		dict = Py_None
	} else {
		dict = PyDict_Copy(ts, self.dict.value())
		if dict.IsNULL() {
			return NULL
		}
	}

	// Py_BuildValue("(OnN)", initvalue, self->pos, dict)
	state = PyTuple_Pack(initvalue, PyLong_FromSsize_t(self.pos), dict)
	return state
}

func bytesio_getstate(ts *ThreadState, op Value) Value {
	return bytesio_getstate_lock_held(ts, op)
}

func bytesio_setstate_lock_held(ts *ThreadState, op Value, state Value) Value {
	var result Value
	var position_obj Value
	var dict Value
	var pos int
	self := bytesio_CAST(op)

	/* We allow the state tuple to be longer than 3, because we may need
	   someday to extend the object's state without breaking
	   backward-compatibility. */
	if !PyTuple_Check(state) || PyTuple_GET_SIZE(asTuple(state)) < 3 {
		return PyErr_Format(ts, PyExc_TypeError,
			"%.200s.__setstate__ argument should be 3-tuple, got %.200s",
			Py_TYPE(op).TpName, Py_TYPE(state).TpName)
	}
	if check_exports(ts, self) != 0 {
		return NULL
	}
	/* Reset the object to its default state. This is only needed to handle
	   the case of repeated calls to __setstate__. */
	self.stringSize = 0
	self.pos = 0

	/* Set the value of the internal buffer. If state[0] does not support the
	   buffer protocol, bytesio_write will raise the appropriate TypeError. */
	result = _io_BytesIO_write_impl(ts, self, PyTuple_GET_ITEM(asTuple(state), 0))
	if result.IsNULL() {
		return NULL
	}

	/* Set carefully the position value. Alternatively, we could use the seek
	   method instead of modifying self->pos directly to better protect the
	   object internal state against erroneous (or malicious) inputs. */
	position_obj = PyTuple_GET_ITEM(asTuple(state), 1)
	if !PyLong_Check(position_obj) {
		return PyErr_Format(ts, PyExc_TypeError,
			"second item of state must be an integer, not %.200s",
			Py_TYPE(position_obj).TpName)
	}
	pos = PyLong_AsSsize_t(ts, position_obj)
	if pos == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	if pos < 0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"position value cannot be negative")
		return NULL
	}
	self.pos = pos

	/* Set the dictionary of the instance variables. */
	dict = PyTuple_GET_ITEM(asTuple(state), 2)
	if !Is(dict, Py_None) {
		if !PyDict_Check(dict) {
			return PyErr_Format(ts, PyExc_TypeError,
				"third item of state should be a dict, got a %.200s",
				Py_TYPE(dict).TpName)
		}
		if self.dict != nil {
			/* Alternatively, we could replace the internal dictionary
			   completely. However, it seems more practical to just update it. */
			if PyDict_Update(ts, self.dict.value(), dict) < 0 {
				return NULL
			}
		} else {
			self.dict = asDict(dict)
		}
	}

	return Py_None
}

func bytesio_setstate(ts *ThreadState, op Value, state Value) Value {
	if _PyIter_CheckBounds(ts, 1) != 0 {
		return NULL
	}
	return bytesio_setstate_lock_held(ts, op, state)
}

func bytesio_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	var self *bytesio

	// type->tp_alloc(type, 0)
	op := PyType_GenericAlloc(ts, typ, 0)
	if op.IsNULL() {
		return NULL
	}
	self = bytesio_CAST(op)

	/* tp_alloc initializes all the fields to zero. So we don't have to
	   initialize them here. */

	self.buf = PyBytes_FromStringAndSize("") // (NULL, 0)
	if self.buf.IsNULL() {
		return PyErr_NoMemory(ts)
	}

	return op
}

/*[clinic input]
@critical_section
_io.BytesIO.__init__
    initial_bytes as initvalue: object(c_default="NULL") = b''

Buffered I/O implementation using an in-memory bytes buffer.
[clinic start generated code]*/

var _io_BytesIO___init___parser = _PyArg_Parser{
	keywords: []string{"initial_bytes"},
	fname:    "BytesIO",
}

// isBytesioCall reports whether vc is bytesio_vectorcall.
func isBytesioCall(vc vectorcallfunc) bool { return isFunc(vc, bytesio_vectorcall) }

// bytesio_vectorcall is type_call for BytesIO() and BytesIO(initial_bytes)
// (orochi: C has no tp_vectorcall here).
func bytesio_vectorcall(ts *ThreadState, callable Value, args []Value, kwnames *TupleObject) Value {
	if len(args) > 1 || kwnames != nil && len(kwnames.ObItem) != 0 {
		return callTupleDict(ts, type_call, callable, args, kwnames)
	}
	self := bytesio_new(ts, asType(callable), nil, nil)
	if self.IsNULL() {
		return NULL
	}
	initvalue := NULL
	if len(args) == 1 {
		initvalue = args[0]
	}
	if _io_BytesIO___init___impl(ts, bytesio_CAST(self), initvalue) < 0 {
		return NULL
	}
	return self
}

func _io_BytesIO___init__(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) int {
	return_value := -1
	var argsbuf [1]Value
	var fastargs []Value
	nargs := len(args.ObItem)
	noptargs := nargs
	if kwargs != nil {
		noptargs += PyDict_GET_SIZE(kwargs)
	}
	var initvalue Value

	fastargs = _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &_io_BytesIO___init___parser,
		/*minpos*/ 0 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	initvalue = fastargs[0]
skip_optional_pos:
	return_value = _io_BytesIO___init___impl(ts, bytesio_CAST(self), initvalue)
exit:
	return return_value
}

func _io_BytesIO___init___impl(ts *ThreadState, self *bytesio, initvalue Value) int {
	if atomic.LoadInt64(&self.exports) > 0 {
		// orochi: as check_exports.
		memoryview_settle_exports(ts, &self.scanCounts, &self.views, "BytesIO")
	}
	if atomic.LoadInt64(&self.exports) > 0 {
		PyErr_SetString(ts, PyExc_BufferError,
			"Existing exports of data: object cannot be re-sized")
		return -1
	}

	/* In case, __init__ is called multiple times. */
	self.stringSize = 0
	self.pos = 0
	last := ts.interp.fin.lastHolder
	self.holders = holderMark{seq: last, near: last} // orochi: dropped.go

	if !initvalue.IsNULL() && !Is(initvalue, Py_None) {
		if PyBytes_CheckExact(initvalue) {
			self.buf = initvalue
			// orochi: the caller refers to initvalue (see SHARED_BUF).
			self.bufShared = true
			self.stringSize = PyBytes_GET_SIZE(initvalue)
		} else {
			var res Value
			res = _io_BytesIO_write_impl(ts, self, initvalue)
			if res.IsNULL() {
				return -1
			}
			self.pos = 0
		}
	}

	return 0
}

func bytesio_sizeof_lock_held(ts *ThreadState, op Value) Value {
	self := bytesio_CAST(op)
	res := uint(Py_TYPE(op).TpBasicsize) // _PyObject_SIZE(Py_TYPE(self))
	if !self.buf.IsNULL() && !SHARED_BUF(self) {
		s := _PySys_GetSizeOf(ts, self.buf)
		if s == -1 {
			return NULL
		}
		res += uint(s)
	}
	return PyLong_FromSize_t(res)
}

func bytesio_sizeof(ts *ThreadState, op Value) Value {
	return bytesio_sizeof_lock_held(ts, op)
}

var bytesio_getsetlist = []PyGetSetDef{
	{Name: "closed", Get: bytesio_get_closed,
		Doc: "True if the file is closed."},
}

var bytesio_methods = []PyMethodDef{
	{MlName: "readable", MlMeth: methNoargs(_io_BytesIO_readable), MlFlags: METH_NOARGS, MlDoc: _io_BytesIO_readable__doc__},
	{MlName: "seekable", MlMeth: methNoargs(_io_BytesIO_seekable), MlFlags: METH_NOARGS, MlDoc: _io_BytesIO_seekable__doc__},
	{MlName: "writable", MlMeth: methNoargs(_io_BytesIO_writable), MlFlags: METH_NOARGS, MlDoc: _io_BytesIO_writable__doc__},
	{MlName: "close", MlMeth: methNoargs(_io_BytesIO_close), MlFlags: METH_NOARGS, MlDoc: _io_BytesIO_close__doc__},
	{MlName: "flush", MlMeth: methNoargs(_io_BytesIO_flush), MlFlags: METH_NOARGS, MlDoc: _io_BytesIO_flush__doc__},
	{MlName: "isatty", MlMeth: methNoargs(_io_BytesIO_isatty), MlFlags: METH_NOARGS, MlDoc: _io_BytesIO_isatty__doc__},
	{MlName: "tell", MlMeth: methNoargs(_io_BytesIO_tell), MlFlags: METH_NOARGS, MlDoc: _io_BytesIO_tell__doc__},
	{MlName: "write", MlMeth: methO(_io_BytesIO_write), MlFlags: METH_O, MlDoc: _io_BytesIO_write__doc__},
	{MlName: "writelines", MlMeth: methO(_io_BytesIO_writelines), MlFlags: METH_O, MlDoc: _io_BytesIO_writelines__doc__},
	{MlName: "read1", MlMeth: methFastcall(_io_BytesIO_read1), MlFlags: METH_FASTCALL, MlDoc: _io_BytesIO_read1__doc__},
	{MlName: "readinto", MlMeth: methO(_io_BytesIO_readinto), MlFlags: METH_O, MlDoc: _io_BytesIO_readinto__doc__},
	{MlName: "readline", MlMeth: methFastcall(_io_BytesIO_readline), MlFlags: METH_FASTCALL, MlDoc: _io_BytesIO_readline__doc__},
	{MlName: "readlines", MlMeth: methFastcall(_io_BytesIO_readlines), MlFlags: METH_FASTCALL, MlDoc: _io_BytesIO_readlines__doc__},
	{MlName: "read", MlMeth: methFastcall(_io_BytesIO_read), MlFlags: METH_FASTCALL, MlDoc: _io_BytesIO_read__doc__},
	{MlName: "getbuffer", MlMeth: methMethod(_io_BytesIO_getbuffer), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _io_BytesIO_getbuffer__doc__},
	{MlName: "getvalue", MlMeth: methNoargs(_io_BytesIO_getvalue), MlFlags: METH_NOARGS, MlDoc: _io_BytesIO_getvalue__doc__},
	{MlName: "seek", MlMeth: methFastcall(_io_BytesIO_seek), MlFlags: METH_FASTCALL, MlDoc: _io_BytesIO_seek__doc__},
	{MlName: "truncate", MlMeth: methFastcall(_io_BytesIO_truncate), MlFlags: METH_FASTCALL, MlDoc: _io_BytesIO_truncate__doc__},
	{MlName: "__getstate__", MlMeth: methNoargs(bytesio_getstate), MlFlags: METH_NOARGS},
	{MlName: "__setstate__", MlMeth: methO(bytesio_setstate), MlFlags: METH_O},
	{MlName: "__sizeof__", MlMeth: methNoargs(bytesio_sizeof), MlFlags: METH_NOARGS},
}

// orochi: __weaklistoffset__ and __dictoffset__, the members of
// bytesio_members, are tp_weaklistoffset and tp_dictoffset of the static
// type (see init), as PyType_FromMetaclass makes them.

// PyBytesIO_Type is _io.BytesIO (C's bytesio_spec).
var PyBytesIO_Type TypeObject

/*
 * Implementation of the small intermediate object used by getbuffer().
 * getbuffer() returns a memoryview over this object, which should make it
 * invisible from Python code.
 */

func bytesiobuf_getbuffer_lock_held(ts *ThreadState, op Value, view *Py_buffer, flags int) int {
	obj := bytesiobuf_CAST(op)
	b := obj.source

	// orochi: C goes on with the NULL buffer of a closed BytesIO.
	if check_closed(ts, b) != 0 {
		return -1
	}

	if atomic.LoadInt64(&b.exports) == 0 && SHARED_BUF(b) {
		if unshare_buffer_lock_held(ts, b, uint(b.stringSize)) < 0 {
			return -1
		}
	}

	/* cannot fail if view != NULL and readonly == 0 */
	_ = PyBuffer_FillInfo(ts, view, op,
		bytesio_mem(b.buf)[:b.stringSize],
		0, flags)
	atomic.AddInt64(&b.exports, 1)
	return 0
}

func bytesiobuf_getbuffer(ts *ThreadState, op Value, view *Py_buffer, flags int) int {
	if view == nil {
		PyErr_SetString(ts, PyExc_BufferError,
			"bytesiobuf_getbuffer: view==NULL argument is obsolete")
		return -1
	}

	var ret int
	ret = bytesiobuf_getbuffer_lock_held(ts, op, view, flags)
	return ret
}

func bytesiobuf_releasebuffer(ts *ThreadState, op Value, view *Py_buffer) {
	obj := bytesiobuf_CAST(op)
	b := obj.source
	atomic.AddInt64(&b.exports, -1)
}

// PyBytesIOBuffer_Type is _io._BytesIOBuffer (C's bytesiobuf_spec).
var PyBytesIOBuffer_Type TypeObject

// The buffer protocol.
var bytesIOBuffer_slots = TypeSlots{
	PyBufferProcs: PyBufferProcs{
		BfGetbuffer:     bytesiobuf_getbuffer,
		BfReleasebuffer: bytesiobuf_releasebuffer,
	},
}

func init() {
	gcPrivateFields[reflect.TypeOf(bytesio{})] = []string{"buf"}
	PyBytesIO_Type = TypeObject{
		TpName:      "_io.BytesIO",
		specSlots:   true,
		TpBasicsize: 64, // sizeof(bytesio)
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_IMMUTABLETYPE,
		TpDoc:            _io_BytesIO___init____doc__,
		TpIter:           PyObject_SelfIter,
		TpIternext:       bytesio_iternext,
		TpMethods:        bytesio_methods,
		TpGetset:         bytesio_getsetlist,
		TpInit:           _io_BytesIO___init__,
		TpNew:            bytesio_new,
		TpVectorcall:     bytesio_vectorcall,
		TpBase:           &PyBufferedIOBase_Type,
		TpDictoffset:     40, // offsetof(bytesio, dict)
		TpWeaklistoffset: 48, // offsetof(bytesio, weakreflist)
		layout:           layoutOfWeak(unsafe.Offsetof(bytesio{}.dict), func(o *bytesio) **weakrefList { return &o.weakreflist }),
	}
	registerStaticType(&PyBytesIO_Type)
	// orochi: closing a BytesIO frees its buffer and nothing else, so its
	// exact instances need no finalizer (finalize.go).
	finalizerExempt[&PyBytesIO_Type] = struct{}{}

	PyBytesIOBuffer_Type = TypeObject{
		TpName:      "_io._BytesIOBuffer",
		specSlots:   true,
		TpBasicsize: 24, // sizeof(bytesiobuf)
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_IMMUTABLETYPE | Py_TPFLAGS_DISALLOW_INSTANTIATION,
		TypeSlots: &bytesIOBuffer_slots,
		layout:    layoutOf[bytesiobuf](0),
	}
	registerStaticType(&PyBytesIOBuffer_Type)
	memoryview_register_exporter(bytesiobuf_releasebuffer, func(obj *Object) *memoryview_exports {
		return &cast[bytesiobuf](obj).source.views
	}, func(obj *Object) *memoryview_counters {
		self := cast[bytesiobuf](obj).source
		self.scanCounts.total = &self.exports
		return &self.scanCounts
	})
}

/* --- The documentation (Modules/_io/clinic/bytesio.c.h) -------------- */

const _io_BytesIO_readable__doc__ = "readable($self, /)\n" +
	"--\n" +
	"\n" +
	"Returns True if the IO object can be read."

const _io_BytesIO_writable__doc__ = "writable($self, /)\n" +
	"--\n" +
	"\n" +
	"Returns True if the IO object can be written."

const _io_BytesIO_seekable__doc__ = "seekable($self, /)\n" +
	"--\n" +
	"\n" +
	"Returns True if the IO object can be seeked."

const _io_BytesIO_flush__doc__ = "flush($self, /)\n" +
	"--\n" +
	"\n" +
	"Does nothing."

const _io_BytesIO_getbuffer__doc__ = "getbuffer($self, /)\n" +
	"--\n" +
	"\n" +
	"Get a read-write view over the contents of the BytesIO object."

const _io_BytesIO_getvalue__doc__ = "getvalue($self, /)\n" +
	"--\n" +
	"\n" +
	"Retrieve the entire contents of the BytesIO object."

const _io_BytesIO_isatty__doc__ = "isatty($self, /)\n" +
	"--\n" +
	"\n" +
	"Always returns False.\n" +
	"\n" +
	"BytesIO objects are not connected to a TTY-like device."

const _io_BytesIO_tell__doc__ = "tell($self, /)\n" +
	"--\n" +
	"\n" +
	"Current file position, an integer."

const _io_BytesIO_read__doc__ = "read($self, size=-1, /)\n" +
	"--\n" +
	"\n" +
	"Read at most size bytes, returned as a bytes object.\n" +
	"\n" +
	"If the size argument is negative, read until EOF is reached.\n" +
	"Return an empty bytes object at EOF."

const _io_BytesIO_read1__doc__ = "read1($self, size=-1, /)\n" +
	"--\n" +
	"\n" +
	"Read at most size bytes, returned as a bytes object.\n" +
	"\n" +
	"If the size argument is negative or omitted, read until EOF is\n" +
	"reached.  Return an empty bytes object at EOF."

const _io_BytesIO_readline__doc__ = "readline($self, size=-1, /)\n" +
	"--\n" +
	"\n" +
	"Next line from the file, as a bytes object.\n" +
	"\n" +
	"Retain newline.  A non-negative size argument limits the maximum\n" +
	"number of bytes to return (an incomplete line may be returned then).\n" +
	"Return an empty bytes object at EOF."

const _io_BytesIO_readlines__doc__ = "readlines($self, size=None, /)\n" +
	"--\n" +
	"\n" +
	"List of bytes objects, each a line from the file.\n" +
	"\n" +
	"Call readline() repeatedly and return a list of the lines so read.\n" +
	"The optional size argument, if given, is an approximate bound on the\n" +
	"total number of bytes in the lines returned."

const _io_BytesIO_readinto__doc__ = "readinto($self, buffer, /)\n" +
	"--\n" +
	"\n" +
	"Read bytes into buffer.\n" +
	"\n" +
	"Returns number of bytes read (0 for EOF), or None if the object\n" +
	"is set not to block and has no data to read."

const _io_BytesIO_truncate__doc__ = "truncate($self, size=None, /)\n" +
	"--\n" +
	"\n" +
	"Truncate the file to at most size bytes.\n" +
	"\n" +
	"Size defaults to the current file position, as returned by tell().\n" +
	"The current file position is unchanged.  Returns the new size."

const _io_BytesIO_seek__doc__ = "seek($self, pos, whence=0, /)\n" +
	"--\n" +
	"\n" +
	"Change stream position.\n" +
	"\n" +
	"Seek to byte offset pos relative to position indicated by whence:\n" +
	"     0  Start of stream (the default).  pos should be >= 0;\n" +
	"     1  Current position - pos may be negative;\n" +
	"     2  End of stream - pos usually negative.\n" +
	"Returns the new absolute position."

const _io_BytesIO_write__doc__ = "write($self, b, /)\n" +
	"--\n" +
	"\n" +
	"Write bytes to file.\n" +
	"\n" +
	"Return the number of bytes written."

const _io_BytesIO_writelines__doc__ = "writelines($self, lines, /)\n" +
	"--\n" +
	"\n" +
	"Write lines to the file.\n" +
	"\n" +
	"Note that newlines are not added.  lines can be any iterable object\n" +
	"producing bytes-like objects.  This is equivalent to calling write()\n" +
	"for each element."

const _io_BytesIO_close__doc__ = "close($self, /)\n" +
	"--\n" +
	"\n" +
	"Disable all I/O operations."

const _io_BytesIO___init____doc__ = "BytesIO(initial_bytes=b'')\n" +
	"--\n" +
	"\n" +
	"Buffered I/O implementation using an in-memory bytes buffer."
