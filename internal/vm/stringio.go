//go:build darwin || linux

// Translates Modules/_io/stringio.c of CPython 3.15.3, with the argument
// parsing of Modules/_io/clinic/stringio.c.h before each function it parses
// for: _io.StringIO, the text stream over an in-memory buffer.
//
// orochi: how this differs from CPython:
//   - The type is a static type (see iomodule.go's header).
//   - stringio_traverse, stringio_clear and stringio_dealloc are left out:
//     there is no reference counting or deallocation.
//   - Critical sections are gone (orochi runs one thread at a time).
//   - The buffer, C's Py_UCS4 *buf of buf_size code points, is a []uint32
//     whose length is buf_size. PyMem_Realloc is a new slice that begins
//     with the code points of the old one (stringioRealloc), and it fails
//     with MemoryError past the bound of orochi's allocations
//     (allocTooLarge), as C's realloc fails: Go would end the process.
//   - Reading takes its pieces from a str (STATE_TEXT): that of the writer,
//     or the initial value. The first write or truncate after it copies the
//     contents to buf, where they stay, as C does before the first read.
//   - The macros CHECK_INITIALIZED, CHECK_CLOSED and ENSURE_REALIZED are
//     functions that report false with the exception set. The first two
//     are stringio_CHECK_INITIALIZED and stringio_CHECK_CLOSED, and
//     resize_buffer is stringio_resize_buffer: textio.c and bytesio.c have
//     static names of their own for them, and the package is one
//     namespace.
//   - __init__ reads newline as C's const char * of the str (textioCString
//     in textio.go): the string up to the str's first NUL.
//   - _stringio_readline does not store the NUL after the text it scans
//     (see _PyIO_find_line_ending in textio.go).

package vm

import "unsafe"

/* Implementation note: the buffer is always at least one character longer
   than the enclosed string, for proper functioning of _PyIO_find_line_ending.
*/

const (
	STATE_REALIZED     = 1
	STATE_ACCUMULATING = 2

	// STATE_TEXT is orochi's: the contents are the str text, which reading
	// takes its pieces from. C copies the contents to buf before it reads.
	STATE_TEXT = 3
)

/*[clinic input]
module _io
class _io.StringIO "stringio *" "clinic_state()->PyStringIO_Type"
[clinic start generated code]*/

// stringio is an instance of StringIO.
type stringio struct {
	Object
	buf         []uint32 // orochi: of length buf_size
	pos         int
	string_size int
	buf_size    uint

	/* The stringio object can be in two states: accumulating or realized.
	   In accumulating state, the internal buffer contains nothing and
	   the contents are given by the embedded _PyUnicodeWriter structure.
	   In realized state, the internal buffer is meaningful and the
	   _PyUnicodeWriter is destroyed.
	*/
	state  int
	writer *PyUnicodeWriter
	text   *StrObject // orochi: an exact str; nil but in STATE_TEXT

	// orochi: C's char flags are bools.
	ok            bool /* initialized? */
	closed        bool
	readuniversal bool
	readtranslate bool
	decoder       Value
	readnl        Value
	writenl       Value

	dict         *DictObject
	weakreflist  *weakrefList
	module_state *_PyIO_State
}

func stringio_CAST(op Value) *stringio { return cast[stringio](op.O) }

func stringio_CHECK_INITIALIZED(ts *ThreadState, self *stringio) bool {
	if !self.ok { // self->ok <= 0
		PyErr_SetString(ts, PyExc_ValueError,
			"I/O operation on uninitialized object")
		return false
	}
	return true
}

func stringio_CHECK_CLOSED(ts *ThreadState, self *stringio) bool {
	if self.closed {
		PyErr_SetString(ts, PyExc_ValueError,
			"I/O operation on closed file")
		return false
	}
	return true
}

func ENSURE_REALIZED(ts *ThreadState, self *stringio) bool {
	if realize(ts, self) < 0 {
		return false
	}
	return true
}

// stringioRealloc is PyMem_Realloc(buf, alloc * sizeof(Py_UCS4)): a buffer
// of alloc code points that begins with those of buf, or nil. orochi: nil
// past the bound of orochi's allocations (see allocTooLarge), where C's
// realloc fails.
func stringioRealloc(buf []uint32, alloc uint) []uint32 {
	if allocTooLarge(int(alloc * 4)) {
		return nil
	}
	new_buf := make([]uint32, alloc)
	copy(new_buf, buf)
	return new_buf
}

/* Internal routine for changing the size, in terms of characters, of the
   buffer of StringIO objects.  The caller should ensure that the 'size'
   argument is non-negative.  Returns 0 on success, -1 otherwise. */

// stringio_resize_buffer is stringio.c's resize_buffer.
func stringio_resize_buffer(ts *ThreadState, self *stringio, size uint) int {
	/* Here, unsigned types are used to avoid dealing with signed integer
	   overflow, which is undefined in C. */
	alloc := self.buf_size
	var new_buf []uint32

	/* Reserve one more char for line ending detection. */
	size = size + 1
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

	if alloc > ^uint(0)/4 { // PY_SIZE_MAX / sizeof(Py_UCS4)
		goto overflow
	}
	new_buf = stringioRealloc(self.buf, alloc)
	if new_buf == nil {
		PyErr_NoMemory(ts)
		return -1
	}
	self.buf_size = alloc
	self.buf = new_buf

	return 0

overflow:
	PyErr_SetString(ts, PyExc_OverflowError,
		"new buffer size too large")
	return -1
}

func make_intermediate(ts *ThreadState, self *stringio) Value {
	/* Create the new writer first: if this fails, the object keeps its
	   contents. orochi: C also shrinks the old writer here so that its
	   PyUnicodeWriter_Finish() cannot fail; the writer of orochi allocates
	   in Finish. */
	writer := PyUnicodeWriter_Create(ts, 0)
	if writer == nil {
		return NULL
	}

	intermediate := PyUnicodeWriter_Finish(ts, self.writer)
	self.writer = writer
	if intermediate.IsNULL() {
		/* The contents are lost, the new writer is empty. */
		self.string_size = 0
		return NULL
	}
	/* Without overallocation the writer shares the string. */
	writer.overallocate = false
	res := PyUnicodeWriter_WriteStr(ts, writer, intermediate)
	writer.overallocate = true
	if res != 0 {
		self.string_size = 0
		return NULL
	}
	return intermediate
}

// stringioReadable leaves the contents where the reading functions find them:
// in text or, once something was written to them there, in buf. It returns
// false with an exception set on error.
func stringioReadable(ts *ThreadState, self *stringio) bool {
	if self.state != STATE_ACCUMULATING {
		return true
	}
	text := PyUnicodeWriter_Finish(ts, self.writer)
	self.writer = nil
	if text.IsNULL() {
		/* The contents are lost, the object is empty. */
		self.setText(unicode_empty)
		return false
	}
	self.setText(asStr(text))
	return true
}

// setText makes text the contents.
func (self *stringio) setText(text *StrObject) {
	if text.ObType != &PyUnicode_Type {
		text = _PyUnicode_Copy(text)
	}
	self.state = STATE_TEXT
	self.text = text
	self.string_size = PyUnicode_GET_LENGTH(text)
}

// piece returns a new str of the contents from start to end. The state is not
// STATE_ACCUMULATING.
func (self *stringio) piece(ts *ThreadState, start, end int) Value {
	if self.state == STATE_TEXT {
		if start == 0 && end == self.string_size && end > 1 {
			return _PyUnicode_Copy(self.text).value()
		}
		if n := end - start; self.text.ascii && n > strInlineSize && n < self.string_size/2 {
			// A copy: PyUnicode_Substring shares the memory of the text,
			// which a few lines would keep.
			return newStrPiece(self.text.data[start:end], true).value()
		}
		return PyUnicode_Substring(self.text, start, end).value()
	}
	return PyUnicode_FromKindAndData(ts, PyUnicode_4BYTE_KIND, self.buf[start:end])
}

func realize(ts *ThreadState, self *stringio) int {
	var len int
	var intermediate Value

	if self.state == STATE_REALIZED {
		return 0
	}

	/* Allocate the internal buffer first: if this fails, the object stays
	   in the accumulating state and keeps its contents. orochi: C also
	   shrinks the writer here (shrink_writer); see make_intermediate. */
	if stringio_resize_buffer(ts, self, uint(self.string_size)) < 0 {
		return -1
	}
	if self.state == STATE_TEXT {
		intermediate = self.text.value()
		self.text = nil
	} else {
		intermediate = PyUnicodeWriter_Finish(ts, self.writer)
		self.writer = nil
	}
	self.state = STATE_REALIZED
	if intermediate.IsNULL() {
		/* The contents are lost, the internal buffer contains nothing. */
		self.string_size = 0
		return -1
	}

	/* Copy the intermediate string to the internal buffer. */
	len = PyUnicode_GET_LENGTH(asStr(intermediate))
	if PyUnicode_AsUCS4(ts, intermediate, self.buf[:len], 0) == nil {
		self.string_size = 0
		return -1
	}

	return 0
}

// stringioDecode returns obj, a str, with its newlines translated as self does
// for what is written, or NULL with an exception set.
func stringioDecode(ts *ThreadState, self *stringio, obj Value) Value {
	var decoded Value

	if !self.decoder.IsNULL() {
		decoded = _PyIncrementalNewlineDecoder_decode(ts,
			self.decoder, obj, 1 /* always final */)
	} else {
		decoded = obj
	}
	if !self.writenl.IsNULL() {
		translated := PyUnicode_Replace(ts,
			decoded, latin1['\n'].value(), self.writenl, -1) // _Py_LATIN1_CHR('\n')
		decoded = translated
	}
	return decoded
}

/* Internal routine for writing a whole PyUnicode object to the buffer of a
   StringIO object. Returns 0 on success, or -1 on error. */

func write_str(ts *ThreadState, self *stringio, obj Value) int {
	var len int

	decoded := obj
	if !self.decoder.IsNULL() || !self.writenl.IsNULL() {
		if decoded = stringioDecode(ts, self, obj); decoded.IsNULL() {
			return -1
		}
	}
	len = PyUnicode_GET_LENGTH(asStr(decoded))

	/* This overflow check is not strictly necessary. However, it avoids us to
	   deal with funky things like comparing an unsigned and a signed
	   integer. */
	if self.pos > maxSsize-len {
		PyErr_SetString(ts, PyExc_OverflowError,
			"new position too large")
		return -1
	}

	if self.state == STATE_ACCUMULATING {
		if self.string_size == self.pos {
			// gh-149046: Avoid PyUnicodeWriter_WriteStr() which calls str(obj)
			// on str subclasses
			if _PyUnicodeWriter_WriteStr(ts, self.writer, asStr(decoded)) != 0 {
				return -1
			}
			goto success
		}
	}
	if realize(ts, self) != 0 {
		return -1
	}

	if self.pos+len > self.string_size {
		if stringio_resize_buffer(ts, self, uint(self.pos+len)) < 0 {
			return -1
		}
	}

	if self.pos > self.string_size {
		// In case of overseek, pad with null bytes the buffer region between
		// the end of stream and the current position.
		//
		//   0   lo      string_size                           hi
		//   |   |<---used--->|<----------available----------->|
		//   |   |            <--to pad-->|<---to write--->    |
		//   0   buf                   position
		//
		clear(self.buf[self.string_size:self.pos]) // memset
	}

	/* Copy the data to the internal buffer, overwriting some of the
	   existing data if self->pos < self->string_size. */
	if PyUnicode_AsUCS4(ts, decoded,
		self.buf[self.pos:self.buf_size],
		0) == nil {
		return -1
	}

success:
	/* Set the new length of the internal string if it has changed. */
	self.pos += len
	if self.string_size < self.pos {
		self.string_size = self.pos
	}

	return 0
}

func _io_StringIO_getvalue(ts *ThreadState, self Value) Value {
	return _io_StringIO_getvalue_impl(ts, stringio_CAST(self))
}

/*[clinic input]
@critical_section
_io.StringIO.getvalue

Retrieve the entire contents of the object.
[clinic start generated code]*/

func _io_StringIO_getvalue_impl(ts *ThreadState, self *stringio) Value {
	if !stringio_CHECK_INITIALIZED(ts, self) {
		return NULL
	}
	if !stringio_CHECK_CLOSED(ts, self) {
		return NULL
	}
	if self.state == STATE_ACCUMULATING {
		return make_intermediate(ts, self)
	}
	return self.piece(ts, 0, self.string_size)
}

func _io_StringIO_tell(ts *ThreadState, self Value) Value {
	return _io_StringIO_tell_impl(ts, stringio_CAST(self))
}

/*[clinic input]
@critical_section
_io.StringIO.tell

Tell the current file position.
[clinic start generated code]*/

func _io_StringIO_tell_impl(ts *ThreadState, self *stringio) Value {
	if !stringio_CHECK_INITIALIZED(ts, self) {
		return NULL
	}
	if !stringio_CHECK_CLOSED(ts, self) {
		return NULL
	}
	return PyLong_FromSsize_t(self.pos)
}

func _io_StringIO_read(ts *ThreadState, self Value, args []Value) Value {
	size := -1

	if !_PyArg_CheckPositional(ts, "read", len(args), 0, 1) {
		return NULL
	}
	if len(args) < 1 {
		goto skip_optional
	}
	if _Py_convert_optional_to_ssize_t(ts, args[0], &size) == 0 {
		return NULL
	}
skip_optional:
	return _io_StringIO_read_impl(ts, stringio_CAST(self), size)
}

/*[clinic input]
@critical_section
_io.StringIO.read
    size: Py_ssize_t(accept={int, NoneType}) = -1
    /

Read at most size characters, returned as a string.

If the argument is negative or omitted, read until EOF
is reached. Return an empty string at EOF.
[clinic start generated code]*/

func _io_StringIO_read_impl(ts *ThreadState, self *stringio, size int) Value {
	var n int

	if !stringio_CHECK_INITIALIZED(ts, self) {
		return NULL
	}
	if !stringio_CHECK_CLOSED(ts, self) {
		return NULL
	}

	/* adjust invalid sizes */
	n = self.string_size - self.pos
	if size < 0 || size > n {
		size = n
		if size < 0 {
			size = 0
		}
	}

	/* Optimization for seek(0); read() */
	if self.state == STATE_ACCUMULATING && self.pos == 0 && size == n {
		result := make_intermediate(ts, self)
		if !result.IsNULL() {
			self.pos = self.string_size
		}
		return result
	}

	if !stringioReadable(ts, self) {
		return NULL
	}
	// orochi: C's output = self->buf + self->pos may point past the
	// buffer after a seek past the end, where size is 0.
	if size == 0 {
		return unicode_empty.value()
	}
	self.pos += size
	return self.piece(ts, self.pos-size, self.pos)
}

// stringioData returns the code points of buf as the data of a str of
// kind PyUnicode_4BYTE_KIND, sharing buf's memory (C passes the buffer
// as a char *).
func stringioData(buf []uint32) string {
	if len(buf) == 0 {
		return ""
	}
	return unsafe.String((*byte)(unsafe.Pointer(unsafe.SliceData(buf))), 4*len(buf))
}

/* Internal helper, used by stringio_readline and stringio_iternext */
func _stringio_readline(ts *ThreadState, self *stringio, limit int) Value {
	var start, end int // orochi: indexes into self.buf (C's pointers)
	var len, consumed int

	/* In case of overseek, return the empty string */
	if self.pos >= self.string_size {
		return unicode_empty.value() // Py_GetConstant(Py_CONSTANT_EMPTY_STR)
	}

	start = self.pos
	if limit < 0 || limit > self.string_size-self.pos {
		limit = self.string_size - self.pos
	}

	end = start + limit
	// orochi: C stores a NUL at *end, where _PyIO_find_line_ending stops,
	// and restores the code point after the call; _PyIO_find_line_ending
	// reads index end as that NUL itself (textioREAD), so the buffer is
	// left as it is.
	if self.state == STATE_TEXT {
		len = _PyIO_find_line_ending(
			self.readtranslate, self.readuniversal, self.readnl,
			PyUnicode_KIND(self.text), self.text.data, start, end, &consumed)
	} else {
		len = _PyIO_find_line_ending(
			self.readtranslate, self.readuniversal, self.readnl,
			PyUnicode_4BYTE_KIND, stringioData(self.buf), start, end, &consumed)
	}
	/* If we haven't found any line ending, we just return everything
	   (`consumed` is ignored). */
	if len < 0 {
		len = limit
	}
	self.pos += len
	return self.piece(ts, start, start+len)
}

func _io_StringIO_readline(ts *ThreadState, self Value, args []Value) Value {
	size := -1

	if !_PyArg_CheckPositional(ts, "readline", len(args), 0, 1) {
		return NULL
	}
	if len(args) < 1 {
		goto skip_optional
	}
	if _Py_convert_optional_to_ssize_t(ts, args[0], &size) == 0 {
		return NULL
	}
skip_optional:
	return _io_StringIO_readline_impl(ts, stringio_CAST(self), size)
}

/*[clinic input]
@critical_section
_io.StringIO.readline
    size: Py_ssize_t(accept={int, NoneType}) = -1
    /

Read until newline or EOF.

Returns an empty string if EOF is hit immediately.
[clinic start generated code]*/

func _io_StringIO_readline_impl(ts *ThreadState, self *stringio, size int) Value {
	if !stringio_CHECK_INITIALIZED(ts, self) {
		return NULL
	}
	if !stringio_CHECK_CLOSED(ts, self) {
		return NULL
	}
	if !stringioReadable(ts, self) {
		return NULL
	}

	return _stringio_readline(ts, self, size)
}

func stringio_iternext(ts *ThreadState, op Value) Value {
	var line Value
	self := stringio_CAST(op)

	if !stringio_CHECK_INITIALIZED(ts, self) {
		return NULL
	}
	if !stringio_CHECK_CLOSED(ts, self) {
		return NULL
	}
	if !stringioReadable(ts, self) {
		return NULL
	}

	if Py_IS_TYPE(op, self.module_state.PyStringIO_Type) {
		/* Skip method call overhead for speed */
		line = _stringio_readline(ts, self, -1)
	} else {
		/* XXX is subclassing StringIO really supported? */
		line = PyObject_CallMethodNoArgs(ts, op, _Py_ID.readline.value())
		if !line.IsNULL() && !PyUnicode_Check(line) {
			PyErr_Format(ts, PyExc_OSError,
				"readline() should have returned a str object, "+
					"not '%.200s'", Py_TYPE(line).TpName)
			return NULL
		}
	}

	if line.IsNULL() {
		return NULL
	}

	if PyUnicode_GET_LENGTH(asStr(line)) == 0 {
		/* Reached EOF */
		return NULL
	}

	return line
}

func _io_StringIO_truncate(ts *ThreadState, self Value, args []Value) Value {
	pos := Py_None

	if !_PyArg_CheckPositional(ts, "truncate", len(args), 0, 1) {
		return NULL
	}
	if len(args) < 1 {
		goto skip_optional
	}
	pos = args[0]
skip_optional:
	return _io_StringIO_truncate_impl(ts, stringio_CAST(self), pos)
}

/*[clinic input]
@critical_section
_io.StringIO.truncate
    pos: object = None
    /

Truncate size to pos.

The pos argument defaults to the current file position, as
returned by tell().  The current file position is unchanged.
Returns the new absolute position.
[clinic start generated code]*/

func _io_StringIO_truncate_impl(ts *ThreadState, self *stringio, pos Value) Value {
	if !stringio_CHECK_INITIALIZED(ts, self) {
		return NULL
	}
	if !stringio_CHECK_CLOSED(ts, self) {
		return NULL
	}

	var size int
	if Is(pos, Py_None) {
		size = self.pos
	} else {
		size = PyNumber_AsSsize_t(ts, pos, PyExc_OverflowError)
		if size == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		if size < 0 {
			PyErr_Format(ts, PyExc_ValueError,
				"negative pos value %zd", size)
			return NULL
		}
		/* __index__ may have closed or reinitialized the stream. */
		if !stringio_CHECK_INITIALIZED(ts, self) {
			return NULL
		}
		if !stringio_CHECK_CLOSED(ts, self) {
			return NULL
		}
	}

	if size < self.string_size {
		if !ENSURE_REALIZED(ts, self) {
			return NULL
		}
		if stringio_resize_buffer(ts, self, uint(size)) < 0 {
			return NULL
		}
		self.string_size = size
	}

	return PyLong_FromSsize_t(size)
}

func _io_StringIO_seek(ts *ThreadState, self Value, args []Value) Value {
	var pos int
	whence := 0

	if !_PyArg_CheckPositional(ts, "seek", len(args), 1, 2) {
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
	if len(args) < 2 {
		goto skip_optional
	}
	whence = PyLong_AsInt(ts, args[1])
	if whence == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
skip_optional:
	return _io_StringIO_seek_impl(ts, stringio_CAST(self), pos, whence)
}

/*[clinic input]
@critical_section
_io.StringIO.seek
    pos: Py_ssize_t
    whence: int = 0
    /

Change stream position.

Seek to character offset pos relative to position indicated by
whence:
    0  Start of stream (the default).  pos should be >= 0;
    1  Current position - pos must be 0;
    2  End of stream - pos must be 0.
Returns the new absolute position.
[clinic start generated code]*/

func _io_StringIO_seek_impl(ts *ThreadState, self *stringio, pos int, whence int) Value {
	if _PyIter_CheckBounds(ts, 1) != 0 {
		return NULL
	}
	if !stringio_CHECK_INITIALIZED(ts, self) {
		return NULL
	}
	if !stringio_CHECK_CLOSED(ts, self) {
		return NULL
	}

	if whence != 0 && whence != 1 && whence != 2 {
		PyErr_Format(ts, PyExc_ValueError,
			"Invalid whence (%i, should be 0, 1 or 2)", whence)
		return NULL
	} else if pos < 0 && whence == 0 {
		PyErr_Format(ts, PyExc_ValueError,
			"Negative seek position %zd", pos)
		return NULL
	} else if whence != 0 && pos != 0 {
		PyErr_SetString(ts, PyExc_OSError,
			"Can't do nonzero cur-relative seeks")
		return NULL
	}

	/* whence = 0: offset relative to beginning of the string.
	   whence = 1: no change to current position.
	   whence = 2: change position to end of file. */
	if whence == 1 {
		pos = self.pos
	} else if whence == 2 {
		pos = self.string_size
	}

	self.pos = pos

	return PyLong_FromSsize_t(self.pos)
}

func _io_StringIO_write(ts *ThreadState, self, obj Value) Value {
	return _io_StringIO_write_impl(ts, stringio_CAST(self), obj)
}

/*[clinic input]
@critical_section
_io.StringIO.write
    s as obj: object
    /

Write string to file.

Returns the number of characters written, which is always equal to
the length of the string.
[clinic start generated code]*/

func _io_StringIO_write_impl(ts *ThreadState, self *stringio, obj Value) Value {
	var size int

	if !stringio_CHECK_INITIALIZED(ts, self) {
		return NULL
	}
	if !PyUnicode_Check(obj) {
		PyErr_Format(ts, PyExc_TypeError, "string argument expected, got '%s'",
			Py_TYPE(obj).TpName)
		return NULL
	}
	if !stringio_CHECK_CLOSED(ts, self) {
		return NULL
	}
	size = PyUnicode_GET_LENGTH(asStr(obj))

	if size > 0 && write_str(ts, self, obj) < 0 {
		return NULL
	}

	return PyLong_FromSsize_t(size)
}

func _io_StringIO_close(ts *ThreadState, self Value) Value {
	return _io_StringIO_close_impl(ts, stringio_CAST(self))
}

/*[clinic input]
@critical_section
_io.StringIO.close

Close the IO object.

Attempting any further operation after the object is closed
will raise a ValueError.

This method has no effect if the file is already closed.
[clinic start generated code]*/

func _io_StringIO_close_impl(ts *ThreadState, self *stringio) Value {
	self.closed = true
	/* Free up some memory */
	self.text = nil
	if stringio_resize_buffer(ts, self, 0) < 0 {
		return NULL
	}
	PyUnicodeWriter_Discard(self.writer)
	self.writer = nil
	self.readnl = NULL
	self.writenl = NULL
	self.decoder = NULL
	return Py_None
}

func stringio_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	op := PyType_GenericAlloc(ts, typ, 0)
	if op.IsNULL() {
		return NULL
	}
	self := stringio_CAST(op)

	/* tp_alloc initializes all the fields to zero. So we don't have to
	   initialize them here. */

	// orochi: PyMem_Malloc(0), which cannot fail here.
	self.buf = []uint32{}

	return op
}

var _io_StringIO___init___parser = _PyArg_Parser{
	keywords: []string{"initial_value", "newline"},
	fname:    "StringIO",
}

// _io_StringIO___init__ is the argument parsing of StringIO.__init__().
func _io_StringIO___init__(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) int {
	var argsbuf [2]Value
	nargs := PyTuple_GET_SIZE(args)
	noptargs := nargs - 0
	if kwargs != nil {
		noptargs += PyDict_GET_SIZE(kwargs)
	}
	var value Value
	var newline_obj Value

	fastargs := _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &_io_StringIO___init___parser,
		0 /*minpos*/, 2 /*maxpos*/, 0 /*minkw*/, false /*varpos*/, argsbuf[:])
	if fastargs == nil {
		return -1
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !fastargs[0].IsNULL() {
		value = fastargs[0]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	newline_obj = fastargs[1]
skip_optional_pos:
	return _io_StringIO___init___impl(ts, stringio_CAST(self), value, newline_obj)
}

/*[clinic input]
_io.StringIO.__init__
    initial_value as value: object(c_default="NULL") = ''
    newline as newline_obj: object(c_default="NULL") = '\n'

Text I/O implementation using an in-memory buffer.

The initial_value argument sets the value of object.  The newline
argument is like the one of TextIOWrapper's constructor.
[clinic start generated code]*/

func _io_StringIO___init___impl(ts *ThreadState, self *stringio, value,
	newline_obj Value) int {
	nl := "\n"
	newline := &nl // C's const char *newline; nil is NULL
	var value_len int

	/* Parse the newline argument. We only want to allow unicode objects or
	   None. */
	if Is(newline_obj, Py_None) {
		newline = nil
	} else if !newline_obj.IsNULL() {
		if !PyUnicode_Check(newline_obj) {
			PyErr_Format(ts, PyExc_TypeError,
				"newline must be str or None, not %.200s",
				Py_TYPE(newline_obj).TpName)
			return -1
		}
		// PyUnicode_AsUTF8
		s, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(newline_obj))
		if !ok {
			return -1
		}
		s = textioCString(s)
		newline = &s
	}

	if newline != nil && *newline != "" &&
		*newline != "\n" &&
		*newline != "\r" &&
		*newline != "\r\n" {
		PyErr_Format(ts, PyExc_ValueError,
			"illegal newline value: %R", newline_obj)
		return -1
	}
	if !value.IsNULL() && !Is(value, Py_None) && !PyUnicode_Check(value) {
		PyErr_Format(ts, PyExc_TypeError,
			"initial_value must be str or None, not %.200s",
			Py_TYPE(value).TpName)
		return -1
	}

	self.ok = false

	PyUnicodeWriter_Discard(self.writer)
	self.writer = nil
	self.text = nil
	self.readnl = NULL
	self.writenl = NULL
	self.decoder = NULL

	if newline != nil {
		self.readnl = PyUnicode_FromString(*newline)
		if self.readnl.IsNULL() {
			return -1
		}
	}
	self.readuniversal = newline == nil || *newline == ""
	self.readtranslate = newline == nil
	/* If newline == "", we don't translate anything.
	   If newline == "\n" or newline == None, we translate to "\n", which is
	   a no-op.
	   (for newline == None, TextIOWrapper translates to os.linesep, but it
	   is pointless for StringIO)
	*/
	if newline != nil && *newline != "" && (*newline)[0] == '\r' {
		self.writenl = self.readnl
	}

	module_state := find_io_state_by_def(ts, Py_TYPE(valueOf(self)))
	if self.readuniversal {
		self.decoder = PyObject_CallFunctionObjArgs(ts,
			typeValue(module_state.PyIncrementalNewlineDecoder_Type),
			Py_None, PyBool_FromLong(self.readtranslate))
		if self.decoder.IsNULL() {
			return -1
		}
	}

	/* Now everything is set up, resize buffer to size of initial value,
	   and copy it */
	self.string_size = 0
	if !value.IsNULL() && !Is(value, Py_None) {
		value_len = PyUnicode_GET_LENGTH(asStr(value)) // PyUnicode_GetLength
	} else {
		value_len = 0
	}
	if value_len > 0 {
		/* This is a heuristic, for newline translation might change
		   the string length. */
		if stringio_resize_buffer(ts, self, 0) < 0 {
			return -1
		}
		self.pos = 0
		if value = stringioDecode(ts, self, value); value.IsNULL() {
			return -1
		}
		self.setText(asStr(value))
	} else {
		/* Empty stringio object, we can start by accumulating */
		if stringio_resize_buffer(ts, self, 0) < 0 {
			return -1
		}
		self.writer = PyUnicodeWriter_Create(ts, 0)
		if self.writer == nil {
			return -1
		}
		self.state = STATE_ACCUMULATING
	}
	self.pos = 0
	self.module_state = module_state
	self.closed = false
	self.ok = true
	return 0
}

/* Properties and pseudo-properties */

func _io_StringIO_readable(ts *ThreadState, self Value) Value {
	return _io_StringIO_readable_impl(ts, stringio_CAST(self))
}

/*[clinic input]
@critical_section
_io.StringIO.readable

Returns True if the IO object can be read.
[clinic start generated code]*/

func _io_StringIO_readable_impl(ts *ThreadState, self *stringio) Value {
	if !stringio_CHECK_INITIALIZED(ts, self) {
		return NULL
	}
	if !stringio_CHECK_CLOSED(ts, self) {
		return NULL
	}
	return Py_True
}

func _io_StringIO_writable(ts *ThreadState, self Value) Value {
	return _io_StringIO_writable_impl(ts, stringio_CAST(self))
}

/*[clinic input]
@critical_section
_io.StringIO.writable

Returns True if the IO object can be written.
[clinic start generated code]*/

func _io_StringIO_writable_impl(ts *ThreadState, self *stringio) Value {
	if !stringio_CHECK_INITIALIZED(ts, self) {
		return NULL
	}
	if !stringio_CHECK_CLOSED(ts, self) {
		return NULL
	}
	return Py_True
}

func _io_StringIO_seekable(ts *ThreadState, self Value) Value {
	return _io_StringIO_seekable_impl(ts, stringio_CAST(self))
}

/*[clinic input]
@critical_section
_io.StringIO.seekable

Returns True if the IO object can be seeked.
[clinic start generated code]*/

func _io_StringIO_seekable_impl(ts *ThreadState, self *stringio) Value {
	if !stringio_CHECK_INITIALIZED(ts, self) {
		return NULL
	}
	if !stringio_CHECK_CLOSED(ts, self) {
		return NULL
	}
	return Py_True
}

/* Pickling support.

   The implementation of __getstate__ is similar to the one for BytesIO,
   except that we also save the newline parameter. For __setstate__ and unlike
   BytesIO, we call __init__ to restore the object's state. Doing so allows us
   to avoid decoding the complex newline state while keeping the object
   representation compact.

   See comment in bytesio.c regarding why only pickle protocols and onward are
   supported.
*/

func _io_StringIO___getstate__(ts *ThreadState, self Value) Value {
	return _io_StringIO___getstate___impl(ts, stringio_CAST(self))
}

/*[clinic input]
@critical_section
_io.StringIO.__getstate__

[clinic start generated code]*/

func _io_StringIO___getstate___impl(ts *ThreadState, self *stringio) Value {
	initvalue := _io_StringIO_getvalue_impl(ts, self)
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

	readnl := self.readnl
	if readnl.IsNULL() {
		readnl = Py_None
	}
	// Py_BuildValue("(OOnN)", initvalue, readnl, self->pos, dict)
	state = PyTuple_Pack(initvalue, readnl, PyLong_FromSsize_t(self.pos), dict)
	return state
}

func _io_StringIO___setstate__(ts *ThreadState, self, state Value) Value {
	return _io_StringIO___setstate___impl(ts, stringio_CAST(self), state)
}

/*[clinic input]
@critical_section
_io.StringIO.__setstate__

    state: object
    /
[clinic start generated code]*/

func _io_StringIO___setstate___impl(ts *ThreadState, self *stringio, state Value) Value {
	if _PyIter_CheckBounds(ts, 1) != 0 {
		return NULL
	}
	var initarg Value
	var position_obj Value
	var dict Value
	var pos int

	if !stringio_CHECK_CLOSED(ts, self) {
		return NULL
	}

	/* We allow the state tuple to be longer than 4, because we may need
	   someday to extend the object's state without breaking
	   backward-compatibility. */
	if !PyTuple_Check(state) || PyTuple_GET_SIZE(asTuple(state)) < 4 {
		PyErr_Format(ts, PyExc_TypeError,
			"%.200s.__setstate__ argument should be 4-tuple, got %.200s",
			Py_TYPE(valueOf(self)).TpName, Py_TYPE(state).TpName)
		return NULL
	}

	/* Initialize the object's state. */
	initarg = PyTuple_GetSlice(ts, state, 0, 2)
	if initarg.IsNULL() {
		return NULL
	}
	if _io_StringIO___init__(ts, valueOf(self), asTuple(initarg), nil) < 0 {
		return NULL
	}

	/* Restore the buffer state. Even if __init__ did initialize the buffer,
	   we have to initialize it again since __init__ may translate the
	   newlines in the initial_value string. We clearly do not want that
	   because the string value in the state tuple has already been translated
	   once by __init__. So we do not take any chance and replace object's
	   buffer completely. */
	{
		item := PyTuple_GET_ITEM(asTuple(state), 0)
		if PyUnicode_Check(item) {
			// orochi: C copies the string to buf. An empty one leaves
			// the object accumulating.
			if PyUnicode_GET_LENGTH(asStr(item)) > 0 {
				self.setText(asStr(item))
			}
		} else {
			self.string_size = 0
		}
	}

	/* Set carefully the position value. Alternatively, we could use the seek
	   method instead of modifying self->pos directly to better protect the
	   object internal state against erroneous (or malicious) inputs. */
	position_obj = PyTuple_GET_ITEM(asTuple(state), 2)
	if !PyLong_Check(position_obj) {
		PyErr_Format(ts, PyExc_TypeError,
			"third item of state must be an integer, got %.200s",
			Py_TYPE(position_obj).TpName)
		return NULL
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
	dict = PyTuple_GET_ITEM(asTuple(state), 3)
	if !Is(dict, Py_None) {
		if !PyDict_Check(dict) {
			PyErr_Format(ts, PyExc_TypeError,
				"fourth item of state should be a dict, got a %.200s",
				Py_TYPE(dict).TpName)
			return NULL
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

func _io_StringIO_closed_get(ts *ThreadState, self Value, context any) Value {
	return _io_StringIO_closed_get_impl(ts, stringio_CAST(self))
}

/*[clinic input]
@critical_section
@getter
_io.StringIO.closed
[clinic start generated code]*/

func _io_StringIO_closed_get_impl(ts *ThreadState, self *stringio) Value {
	if !stringio_CHECK_INITIALIZED(ts, self) {
		return NULL
	}
	return PyBool_FromLong(self.closed)
}

func _io_StringIO_line_buffering_get(ts *ThreadState, self Value, context any) Value {
	return _io_StringIO_line_buffering_get_impl(ts, stringio_CAST(self))
}

/*[clinic input]
@critical_section
@getter
_io.StringIO.line_buffering
[clinic start generated code]*/

func _io_StringIO_line_buffering_get_impl(ts *ThreadState, self *stringio) Value {
	if !stringio_CHECK_INITIALIZED(ts, self) {
		return NULL
	}
	if !stringio_CHECK_CLOSED(ts, self) {
		return NULL
	}
	return Py_False
}

func _io_StringIO_newlines_get(ts *ThreadState, self Value, context any) Value {
	return _io_StringIO_newlines_get_impl(ts, stringio_CAST(self))
}

/*[clinic input]
@critical_section
@getter
_io.StringIO.newlines
[clinic start generated code]*/

func _io_StringIO_newlines_get_impl(ts *ThreadState, self *stringio) Value {
	if !stringio_CHECK_INITIALIZED(ts, self) {
		return NULL
	}
	if !stringio_CHECK_CLOSED(ts, self) {
		return NULL
	}
	if self.decoder.IsNULL() {
		return Py_None
	}
	return PyObject_GetAttr(ts, self.decoder, _Py_ID.newlines.value())
}

var stringio_methods = []PyMethodDef{
	{MlName: "close", MlMeth: methNoargs(_io_StringIO_close), MlFlags: METH_NOARGS, MlDoc: _io_StringIO_close__doc__},
	{MlName: "getvalue", MlMeth: methNoargs(_io_StringIO_getvalue), MlFlags: METH_NOARGS, MlDoc: _io_StringIO_getvalue__doc__},
	{MlName: "read", MlMeth: methFastcall(_io_StringIO_read), MlFlags: METH_FASTCALL, MlDoc: _io_StringIO_read__doc__},
	{MlName: "readline", MlMeth: methFastcall(_io_StringIO_readline), MlFlags: METH_FASTCALL, MlDoc: _io_StringIO_readline__doc__},
	{MlName: "tell", MlMeth: methNoargs(_io_StringIO_tell), MlFlags: METH_NOARGS, MlDoc: _io_StringIO_tell__doc__},
	{MlName: "truncate", MlMeth: methFastcall(_io_StringIO_truncate), MlFlags: METH_FASTCALL, MlDoc: _io_StringIO_truncate__doc__},
	{MlName: "seek", MlMeth: methFastcall(_io_StringIO_seek), MlFlags: METH_FASTCALL, MlDoc: _io_StringIO_seek__doc__},
	{MlName: "write", MlMeth: methO(_io_StringIO_write), MlFlags: METH_O, MlDoc: _io_StringIO_write__doc__},

	{MlName: "seekable", MlMeth: methNoargs(_io_StringIO_seekable), MlFlags: METH_NOARGS, MlDoc: _io_StringIO_seekable__doc__},
	{MlName: "readable", MlMeth: methNoargs(_io_StringIO_readable), MlFlags: METH_NOARGS, MlDoc: _io_StringIO_readable__doc__},
	{MlName: "writable", MlMeth: methNoargs(_io_StringIO_writable), MlFlags: METH_NOARGS, MlDoc: _io_StringIO_writable__doc__},

	{MlName: "__getstate__", MlMeth: methNoargs(_io_StringIO___getstate__), MlFlags: METH_NOARGS, MlDoc: _io_StringIO___getstate____doc__},
	{MlName: "__setstate__", MlMeth: methO(_io_StringIO___setstate__), MlFlags: METH_O, MlDoc: _io_StringIO___setstate____doc__},
}

var stringio_getset = []PyGetSetDef{
	{Name: "closed", Get: _io_StringIO_closed_get},
	{Name: "newlines", Get: _io_StringIO_newlines_get},
	/*  (following comments straight off of the original Python wrapper:)
	    XXX Cruft to support the TextIOWrapper API. This would only
	    be meaningful if StringIO supported the buffer attribute.
	    Hopefully, a better solution, than adding these pseudo-attributes,
	    will be found.
	*/
	{Name: "line_buffering", Get: _io_StringIO_line_buffering_get},
}

// orochi: the members __weaklistoffset__ and __dictoffset__ of C's
// stringio_members are tp_weaklistoffset and tp_dictoffset below
// (PyType_FromSpec takes them and makes no members of them).

var PyStringIO_Type TypeObject

func init() {
	PyStringIO_Type = TypeObject{
		TpName:      "_io.StringIO",
		specSlots:   true,
		TpBasicsize: 120, // sizeof(stringio)
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_IMMUTABLETYPE,
		TpDoc:            _io_StringIO___init____doc__,
		TpIternext:       stringio_iternext,
		TpMethods:        stringio_methods,
		TpGetset:         stringio_getset,
		TpBase:           &PyTextIOBase_Type,
		TpInit:           _io_StringIO___init__,
		TpNew:            stringio_new,
		TpDictoffset:     96,  // offsetof(stringio, dict)
		TpWeaklistoffset: 104, // offsetof(stringio, weakreflist)
		layout:           layoutOfWeak(unsafe.Offsetof(stringio{}.dict), func(o *stringio) **weakrefList { return &o.weakreflist }),
	}
	registerStaticType(&PyStringIO_Type)
	// orochi: closing a StringIO frees its buffer and nothing else, so
	// its exact instances need no finalizer (finalize.go).
	finalizerExempt[&PyStringIO_Type] = struct{}{}
}

/* --- The documentation (Modules/_io/stringio.c, clinic) -------------- */

const _io_StringIO_getvalue__doc__ = "getvalue($self, /)\n" +
	"--\n" +
	"\n" +
	"Retrieve the entire contents of the object."

const _io_StringIO_tell__doc__ = "tell($self, /)\n" +
	"--\n" +
	"\n" +
	"Tell the current file position."

const _io_StringIO_read__doc__ = "read($self, size=-1, /)\n" +
	"--\n" +
	"\n" +
	"Read at most size characters, returned as a string.\n" +
	"\n" +
	"If the argument is negative or omitted, read until EOF\n" +
	"is reached. Return an empty string at EOF."

const _io_StringIO_readline__doc__ = "readline($self, size=-1, /)\n" +
	"--\n" +
	"\n" +
	"Read until newline or EOF.\n" +
	"\n" +
	"Returns an empty string if EOF is hit immediately."

const _io_StringIO_truncate__doc__ = "truncate($self, pos=None, /)\n" +
	"--\n" +
	"\n" +
	"Truncate size to pos.\n" +
	"\n" +
	"The pos argument defaults to the current file position, as\n" +
	"returned by tell().  The current file position is unchanged.\n" +
	"Returns the new absolute position."

const _io_StringIO_seek__doc__ = "seek($self, pos, whence=0, /)\n" +
	"--\n" +
	"\n" +
	"Change stream position.\n" +
	"\n" +
	"Seek to character offset pos relative to position indicated by\n" +
	"whence:\n" +
	"    0  Start of stream (the default).  pos should be >= 0;\n" +
	"    1  Current position - pos must be 0;\n" +
	"    2  End of stream - pos must be 0.\n" +
	"Returns the new absolute position."

const _io_StringIO_write__doc__ = "write($self, s, /)\n" +
	"--\n" +
	"\n" +
	"Write string to file.\n" +
	"\n" +
	"Returns the number of characters written, which is always equal to\n" +
	"the length of the string."

const _io_StringIO_close__doc__ = "close($self, /)\n" +
	"--\n" +
	"\n" +
	"Close the IO object.\n" +
	"\n" +
	"Attempting any further operation after the object is closed\n" +
	"will raise a ValueError.\n" +
	"\n" +
	"This method has no effect if the file is already closed."

const _io_StringIO___init____doc__ = "StringIO(initial_value='', newline='\\n')\n" +
	"--\n" +
	"\n" +
	"Text I/O implementation using an in-memory buffer.\n" +
	"\n" +
	"The initial_value argument sets the value of object.  The newline\n" +
	"argument is like the one of TextIOWrapper's constructor."

const _io_StringIO_readable__doc__ = "readable($self, /)\n" +
	"--\n" +
	"\n" +
	"Returns True if the IO object can be read."

const _io_StringIO_writable__doc__ = "writable($self, /)\n" +
	"--\n" +
	"\n" +
	"Returns True if the IO object can be written."

const _io_StringIO_seekable__doc__ = "seekable($self, /)\n" +
	"--\n" +
	"\n" +
	"Returns True if the IO object can be seeked."

const _io_StringIO___getstate____doc__ = "__getstate__($self, /)\n" +
	"--\n" +
	"\n"

const _io_StringIO___setstate____doc__ = "__setstate__($self, state, /)\n" +
	"--\n" +
	"\n"
