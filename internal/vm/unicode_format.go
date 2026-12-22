// Translates the parts of Objects/unicodeobject.c of CPython 3.14.6 that
// build strings: _PyUnicodeWriter (the PyUnicodeWriter API),
// PyUnicode_FromFormat, PyUnicode_Join, PyUnicode_IsIdentifier and
// PyObject_ASCII.
//
// orochi: PyUnicode_FromFormat takes Go values (see its comment).

package vm

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
	"unsafe"
)

// PyUnicodeWriter builds a str: C's _PyUnicodeWriter, which the public
// PyUnicodeWriter API wraps. Its zero value is a writer that
// _PyUnicodeWriter_Init has initialized.
//
// orochi: min_char is always 127, the value _PyUnicodeWriter_Init gives it
// and that nothing changes. The functions take the thread state for their
// errors: every write can fail, as the buffer can pass the memory limit of
// the Run. The decoders of the CJK codecs have no thread state: they write
// with that of the field ts.
type PyUnicodeWriter struct {
	// buffer is the str being written, of size code points, or, in
	// readonly mode, the str written as is; nil until something is
	// written.
	buffer *StrObject
	// data is PyUnicode_DATA(buffer).
	data []byte
	// kind is buffer's kind, or 0 when there is no buffer or in readonly
	// mode.
	kind int
	// maxchar is PyUnicode_MAX_CHAR_VALUE(buffer).
	maxchar rune
	// size is the length of buffer, or 0 in readonly mode.
	size int
	// pos is the number of code points written.
	pos int
	// min_length is the minimum length of the buffer when it is
	// allocated or resized.
	min_length int
	// overallocate, when set, makes the buffer larger than needed.
	overallocate bool
	// readonly is set when buffer is a str written as is, which is never
	// changed.
	readonly bool

	// capacity is the number of code points the memory of buffer holds
	// (orochi: see _PyUnicodeWriter_PrepareInternal).
	capacity int

	// ts is the thread state of a writer that the CJK codecs write to
	// (orochi).
	ts *ThreadState
}

// _PyUnicodeWriter_Update loads the fields that describe writer.buffer.
func _PyUnicodeWriter_Update(writer *PyUnicodeWriter) {
	writer.maxchar = PyUnicode_MAX_CHAR_VALUE(writer.buffer)
	writer.data = PyUnicode_DATA(writer.buffer)

	if !writer.readonly {
		writer.kind = int(writer.buffer.kind)
		writer.size = PyUnicode_GET_LENGTH(writer.buffer)
	} else {
		// use a value smaller than PyUnicode_1BYTE_KIND() so
		// _PyUnicodeWriter_PrepareKind() will copy the buffer.
		writer.kind = 0

		// Copy-on-write mode: set buffer size to 0 so
		// _PyUnicodeWriter_Prepare() will copy (and enlarge) the buffer on
		// next write.
		writer.size = 0
	}
}

// _PyUnicodeWriter_Init makes writer empty.
func _PyUnicodeWriter_Init(writer *PyUnicodeWriter) {
	*writer = PyUnicodeWriter{}
	// ASCII is the bare minimum (min_char = 127)
}

// PyUnicodeWriter_Create returns a writer with room for length code points.
//
// orochi: C takes the writer from a freelist. This function is small
// enough for the compiler to inline it, so that the writer of a caller
// that does not keep it past its return (most callers: they finish or
// discard it) lives in the caller's frame, which costs what C's freelist
// does; unicodeWriterCreatePrepare is the rest of C's function, which an
// empty writer (length 0) does not need.
func PyUnicodeWriter_Create(ts *ThreadState, length int) *PyUnicodeWriter {
	writer := &PyUnicodeWriter{}
	if length != 0 {
		return unicodeWriterCreatePrepare(ts, writer, length)
	}
	writer.overallocate = true
	return writer
}

// unicodeWriterCreatePrepare returns writer, an empty writer, ready for
// length code points, as PyUnicodeWriter_Create does, or nil with an
// exception set.
func unicodeWriterCreatePrepare(ts *ThreadState, writer *PyUnicodeWriter, length int) *PyUnicodeWriter {
	if length < 0 {
		PyErr_SetString(ts, PyExc_ValueError, "length must be positive")
		return nil
	}
	if _PyUnicodeWriter_Prepare(ts, writer, length, 127) < 0 {
		PyUnicodeWriter_Discard(writer)
		return nil
	}
	writer.overallocate = true
	return writer
}

// PyUnicodeWriter_Discard drops what writer wrote.
func PyUnicodeWriter_Discard(writer *PyUnicodeWriter) {
	if writer == nil {
		return
	}
	_PyUnicodeWriter_Dealloc(writer)
}

// _PyUnicodeWriter_Prepare makes writer able to take length more code
// points up to maxchar (C's macro of the same name). It returns 0, or -1
// with an exception set.
func _PyUnicodeWriter_Prepare(ts *ThreadState, writer *PyUnicodeWriter, length int, maxchar rune) int {
	if maxchar <= writer.maxchar && length <= writer.size-writer.pos {
		return 0
	}
	if length == 0 {
		return 0
	}
	return _PyUnicodeWriter_PrepareInternal(ts, writer, length, maxchar)
}

// OVERALLOCATE_FACTOR is how much _PyUnicodeWriter_PrepareInternal
// overallocates: by 1/OVERALLOCATE_FACTOR (CPython's value outside
// Windows).
const OVERALLOCATE_FACTOR = 4

// _PyUnicodeWriter_PrepareInternal grows or widens writer's buffer so that
// it takes length more code points up to maxchar.
//
// orochi: where C reallocs the buffer (resize_compact), the buffer grows
// within the memory it has (capacity), as realloc often does in place; new
// memory holds at least twice what was written, so that a writer without
// overallocate does not copy what it has written on each write. The
// buffer's length (size) is C's.
func _PyUnicodeWriter_PrepareInternal(ts *ThreadState, writer *PyUnicodeWriter, length int, maxchar rune) int {
	if length > maxSsize-writer.pos {
		PyErr_NoMemory(ts)
		return -1
	}
	newlen := writer.pos + length

	maxchar = max(maxchar, 127) // writer->min_char

	if writer.buffer == nil {
		if writer.overallocate && newlen <= (maxSsize-newlen/OVERALLOCATE_FACTOR) {
			// overallocate to limit the number of realloc()
			newlen += newlen / OVERALLOCATE_FACTOR
		}
		if newlen < writer.min_length {
			newlen = writer.min_length
		}

		buffer := PyUnicode_New(ts, newlen, maxchar)
		if buffer == nil {
			return -1
		}
		writer.buffer = buffer
		writer.capacity = writerCapacity(buffer, newlen)
	} else if newlen > writer.size {
		if writer.overallocate && newlen <= (maxSsize-newlen/OVERALLOCATE_FACTOR) {
			// overallocate to limit the number of realloc()
			newlen += newlen / OVERALLOCATE_FACTOR
		}
		if newlen < writer.min_length {
			newlen = writer.min_length
		}

		if maxchar > writer.maxchar || writer.readonly {
			// resize + widen
			maxchar = max(maxchar, writer.maxchar)
			newbuffer := writerNewBuffer(ts, writer, newlen, maxchar)
			if newbuffer == nil {
				return -1
			}
			_PyUnicode_FastCopyCharacters(newbuffer, 0, writer.buffer, 0, writer.pos)
			writer.readonly = false
			writer.buffer = newbuffer
		} else {
			newbuffer := writerResize(ts, writer, newlen)
			if newbuffer == nil {
				return -1
			}
			writer.buffer = newbuffer
		}
	} else if maxchar > writer.maxchar {
		newbuffer := writerNewBuffer(ts, writer, writer.size, maxchar)
		if newbuffer == nil {
			return -1
		}
		_PyUnicode_FastCopyCharacters(newbuffer, 0, writer.buffer, 0, writer.pos)
		writer.buffer = newbuffer
	}
	_PyUnicodeWriter_Update(writer)
	return 0
}

// writerNewBuffer returns a new buffer of newlen code points up to maxchar
// for writer, whose memory holds at least twice what writer has written,
// and sets writer.capacity to it.
func writerNewBuffer(ts *ThreadState, writer *PyUnicodeWriter, newlen int, maxchar rune) *StrObject {
	capacity := newlen
	if capacity < 2*writer.pos && writer.pos <= maxSsize/8 {
		capacity = 2 * writer.pos
	}
	buffer := PyUnicode_New(ts, capacity, maxchar)
	if buffer == nil {
		return nil
	}
	if capacity != newlen {
		buffer.data = buffer.data[:newlen*int(buffer.kind)]
	}
	writer.capacity = writerCapacity(buffer, capacity)
	return buffer
}

// writerCapacity returns the number of code points that the memory of
// buffer, a str just made with capacity code points, holds: those of the
// inline storage of the object when its code units are there (see
// newStrAlloc), as realloc grows a block in place up to its size class.
func writerCapacity(buffer *StrObject, capacity int) int {
	if n := len(buffer.inlineData) * 8 / int(buffer.kind); n > capacity &&
		unsafe.StringData(buffer.data) == (*byte)(unsafe.Pointer(&buffer.inlineData[0])) {
		return n
	}
	return capacity
}

// writerResize returns writer's buffer with newlen code points: within its
// memory when that holds them, else copied to new memory (C's
// resize_compact of the buffer, which nothing else refers to).
func writerResize(ts *ThreadState, writer *PyUnicodeWriter, newlen int) *StrObject {
	buffer := writer.buffer
	kind := int(buffer.kind)
	struct_size := sizeofPyCompactUnicodeObject
	if PyUnicode_IS_ASCII(buffer) {
		struct_size = sizeofPyASCIIObject
	}
	if newlen > ((maxSsize-struct_size)/kind - 1) {
		PyErr_NoMemory(ts)
		return nil
	}
	if newlen <= writer.capacity {
		buffer.data = unsafe.String(unsafe.StringData(buffer.data), newlen*kind)
		return buffer
	}
	// The buffer gets new memory, as resize_compact gives a str new memory
	// (C's realloc keeps the object's header with its data): nothing else
	// refers to the buffer. The memory holds at least twice what writer
	// has written (see writerNewBuffer).
	capacity := newlen
	if capacity < 2*writer.pos && writer.pos <= maxSsize/8 {
		capacity = 2 * writer.pos
	}
	// orochi: the failure of PyObject_Realloc (see allocTooLarge).
	if allocTooLarge(struct_size + (capacity+1)*kind) {
		PyErr_NoMemory(ts)
		return nil
	}
	data := unicodeAlloc(capacity, kind)
	copy(unsafe.Slice(unsafe.StringData(data), len(data)), buffer.data[:writer.pos*kind])
	buffer.data = data[:newlen*kind]
	writer.capacity = capacity
	return buffer
}

// _PyUnicodeWriter_PrepareKind makes writer's buffer of kind kind or wider
// (C's macro of the same name).
func _PyUnicodeWriter_PrepareKind(ts *ThreadState, writer *PyUnicodeWriter, kind int) int {
	if kind <= writer.kind {
		return 0
	}
	return _PyUnicodeWriter_PrepareKindInternal(ts, writer, kind)
}

// _PyUnicodeWriter_PrepareKindInternal widens writer's buffer to kind.
func _PyUnicodeWriter_PrepareKindInternal(ts *ThreadState, writer *PyUnicodeWriter, kind int) int {
	var maxchar rune
	switch kind {
	case PyUnicode_1BYTE_KIND:
		maxchar = 0xff
	case PyUnicode_2BYTE_KIND:
		maxchar = 0xffff
	default:
		maxchar = MAX_UNICODE
	}
	return _PyUnicodeWriter_PrepareInternal(ts, writer, 0, maxchar)
}

// _PyUnicodeWriter_WriteChar writes the code point ch.
func _PyUnicodeWriter_WriteChar(ts *ThreadState, writer *PyUnicodeWriter, ch rune) int {
	if _PyUnicodeWriter_Prepare(ts, writer, 1, ch) < 0 {
		return -1
	}
	PyUnicode_WRITE(writer.kind, writer.data, writer.pos, ch)
	writer.pos++
	return 0
}

// PyUnicodeWriter_WriteChar writes the code point ch, which must be in
// range(0x110000).
func PyUnicodeWriter_WriteChar(ts *ThreadState, writer *PyUnicodeWriter, ch rune) int {
	if ch < 0 || ch > MAX_UNICODE {
		PyErr_SetString(ts, PyExc_ValueError, "character must be in range(0x110000)")
		return -1
	}
	return _PyUnicodeWriter_WriteChar(ts, writer, ch)
}

// _PyUnicodeWriter_WriteStr writes the str str.
func _PyUnicodeWriter_WriteStr(ts *ThreadState, writer *PyUnicodeWriter, str *StrObject) int {
	length := PyUnicode_GET_LENGTH(str)
	if length == 0 {
		return 0
	}
	maxchar := PyUnicode_MAX_CHAR_VALUE(str)
	if maxchar > writer.maxchar || length > writer.size-writer.pos {
		if writer.buffer == nil && !writer.overallocate {
			writer.readonly = true
			writer.buffer = str
			_PyUnicodeWriter_Update(writer)
			writer.pos += length
			return 0
		}
		if _PyUnicodeWriter_PrepareInternal(ts, writer, length, maxchar) == -1 {
			return -1
		}
	}
	_PyUnicode_FastCopyCharacters(writer.buffer, writer.pos, str, 0, length)
	writer.pos += length
	return 0
}

// PyUnicodeWriter_WriteStr writes str(obj). As C does, an exact int is
// formatted straight into the writer (C's _PyLong_FormatWriter).
func PyUnicodeWriter_WriteStr(ts *ThreadState, writer *PyUnicodeWriter, obj Value) int {
	if Py_TYPE(obj) == &PyUnicode_Type {
		return _PyUnicodeWriter_WriteStr(ts, writer, asStr(obj))
	}
	if Py_TYPE(obj) == &PyLong_Type {
		return long_to_decimal_string_internal(ts, obj, nil, writer, nil)
	}
	str := PyObject_Str(ts, obj)
	if str.IsNULL() {
		return -1
	}
	return _PyUnicodeWriter_WriteStr(ts, writer, asStr(str))
}

// PyUnicodeWriter_WriteRepr writes repr(obj), or "<NULL>" for NULL. An
// exact int is formatted straight into the writer, as in C.
func PyUnicodeWriter_WriteRepr(ts *ThreadState, writer *PyUnicodeWriter, obj Value) int {
	if obj.IsNULL() {
		return _PyUnicodeWriter_WriteASCIIString(ts, writer, "<NULL>")
	}
	if Py_TYPE(obj) == &PyLong_Type {
		return long_to_decimal_string_internal(ts, obj, nil, writer, nil)
	}
	repr := PyObject_Repr(ts, obj)
	if repr.IsNULL() {
		return -1
	}
	return _PyUnicodeWriter_WriteStr(ts, writer, asStr(repr))
}

// _PyUnicodeWriter_WriteSubstring writes str[start:end].
func _PyUnicodeWriter_WriteSubstring(ts *ThreadState, writer *PyUnicodeWriter, str *StrObject, start, end int) int {
	if start == 0 && end == PyUnicode_GET_LENGTH(str) {
		return _PyUnicodeWriter_WriteStr(ts, writer, str)
	}

	length := end - start
	if length == 0 {
		return 0
	}

	var maxchar rune
	if PyUnicode_MAX_CHAR_VALUE(str) > writer.maxchar {
		maxchar = _PyUnicode_FindMaxChar(str, start, end)
	} else {
		maxchar = writer.maxchar
	}
	if _PyUnicodeWriter_Prepare(ts, writer, length, maxchar) < 0 {
		return -1
	}

	_PyUnicode_FastCopyCharacters(writer.buffer, writer.pos, str, start, length)
	writer.pos += length
	return 0
}

// PyUnicodeWriter_WriteSubstring writes str[start:end], checking its
// arguments.
func PyUnicodeWriter_WriteSubstring(ts *ThreadState, writer *PyUnicodeWriter, str Value, start, end int) int {
	if !PyUnicode_Check(str) {
		PyErr_Format(ts, PyExc_TypeError, "expect str, not %T", str)
		return -1
	}
	if start < 0 || start > end {
		PyErr_Format(ts, PyExc_ValueError, "invalid start argument")
		return -1
	}
	if end > PyUnicode_GET_LENGTH(asStr(str)) {
		PyErr_Format(ts, PyExc_ValueError, "invalid end argument")
		return -1
	}
	return _PyUnicodeWriter_WriteSubstring(ts, writer, asStr(str), start, end)
}

// _PyUnicodeWriter_WriteASCIIString writes the ASCII string ascii.
func _PyUnicodeWriter_WriteASCIIString(ts *ThreadState, writer *PyUnicodeWriter, ascii string) int {
	length := len(ascii)
	if length == 0 {
		return 0
	}

	if writer.buffer == nil && !writer.overallocate {
		str := _PyUnicode_FromASCII(ascii)
		writer.readonly = true
		writer.buffer = str
		_PyUnicodeWriter_Update(writer)
		writer.pos += length
		return 0
	}

	if _PyUnicodeWriter_Prepare(ts, writer, length, 127) == -1 {
		return -1
	}

	switch writer.kind {
	case PyUnicode_1BYTE_KIND:
		copy(writer.data[writer.pos:], ascii)
	default:
		for i := 0; i < length; i++ {
			PyUnicode_WRITE(writer.kind, writer.data, writer.pos+i, rune(ascii[i]))
		}
	}

	writer.pos += length
	return 0
}

// PyUnicodeWriter_WriteASCII writes the ASCII string str.
func PyUnicodeWriter_WriteASCII(ts *ThreadState, writer *PyUnicodeWriter, str string) int {
	return _PyUnicodeWriter_WriteASCIIString(ts, writer, str)
}

// PyUnicodeWriter_WriteUTF8 writes the UTF-8 string str, raising
// UnicodeDecodeError when it is not valid UTF-8 (then nothing is written).
func PyUnicodeWriter_WriteUTF8(ts *ThreadState, writer *PyUnicodeWriter, str string) int {
	old_pos := writer.pos
	res := unicode_decode_utf8_writer(ts, writer, str, _Py_ERROR_STRICT, cstring{}, nil)
	if res < 0 {
		writer.pos = old_pos
	}
	return res
}

// PyUnicodeWriter_DecodeUTF8Stateful writes the UTF-8 string str decoded
// with the error handler errors; with consumed, an incomplete sequence at
// the end is left out and *consumed is set to the bytes decoded.
func PyUnicodeWriter_DecodeUTF8Stateful(ts *ThreadState, writer *PyUnicodeWriter, str string, errors cstring, consumed *int) int {
	old_pos := writer.pos
	res := unicode_decode_utf8_writer(ts, writer, str, _Py_ERROR_UNKNOWN, errors, consumed)
	if res < 0 {
		writer.pos = old_pos
		if consumed != nil {
			*consumed = 0
		}
	}
	return res
}

// _PyUnicodeWriter_WriteLatin1String writes the Latin-1 bytes str.
func _PyUnicodeWriter_WriteLatin1String(ts *ThreadState, writer *PyUnicodeWriter, str string) int {
	maxchar := ucs1lib_find_max_char(ucsSlice[uint8](str))
	if _PyUnicodeWriter_Prepare(ts, writer, len(str), maxchar) == -1 {
		return -1
	}
	unicode_write_cstr(writer.buffer, writer.pos, str)
	writer.pos += len(str)
	return 0
}

// unicode_write_cstr copies the ASCII or Latin-1 bytes str into unicode at
// index (without checking the kind's maximum).
func unicode_write_cstr(unicode *StrObject, index int, str string) {
	kind := int(unicode.kind)
	data := PyUnicode_DATA(unicode)
	if kind == PyUnicode_1BYTE_KIND {
		copy(data[index:], str)
		return
	}
	for i := 0; i < len(str); i++ {
		PyUnicode_WRITE(kind, data, index+i, rune(str[i]))
	}
}

// _PyUnicodeWriter_Finish returns the str written and empties writer.
func _PyUnicodeWriter_Finish(ts *ThreadState, writer *PyUnicodeWriter) Value {
	if writer.pos == 0 {
		_PyUnicodeWriter_Dealloc(writer)
		return unicode_empty.value()
	}

	str := writer.buffer
	readonly := writer.readonly
	pos := writer.pos
	*writer = PyUnicodeWriter{}

	if readonly {
		return str.value()
	}

	if PyUnicode_GET_LENGTH(str) != pos {
		str = resize_compact(ts, str, pos)
		if str == nil {
			return NULL
		}
	}
	return unicode_result(str).value()
}

// PyUnicodeWriter_Finish returns the str written.
func PyUnicodeWriter_Finish(ts *ThreadState, writer *PyUnicodeWriter) Value {
	return _PyUnicodeWriter_Finish(ts, writer)
}

// _PyUnicodeWriter_Dealloc drops writer's buffer.
func _PyUnicodeWriter_Dealloc(writer *PyUnicodeWriter) {
	*writer = PyUnicodeWriter{}
}

// The methods below are the writer API that the other files of the
// package use: each is the function of its comment.

// Len returns the number of code points written.
func (w *PyUnicodeWriter) Len() int { return w.pos }

// WriteChar writes the code point ch (_PyUnicodeWriter_WriteChar).
func (w *PyUnicodeWriter) WriteChar(ts *ThreadState, ch rune) int {
	return _PyUnicodeWriter_WriteChar(ts, w, ch)
}

// WriteASCII writes the ASCII string s (_PyUnicodeWriter_WriteASCIIString).
func (w *PyUnicodeWriter) WriteASCII(ts *ThreadState, s string) int {
	return _PyUnicodeWriter_WriteASCIIString(ts, w, s)
}

// WriteUTF8 writes the generalized UTF-8 string s (lone surrogates encoded
// on their own). orochi: unlike PyUnicodeWriter_WriteUTF8, it does not check
// s; Go code uses it for strings it made.
func (w *PyUnicodeWriter) WriteUTF8(ts *ThreadState, s string) int {
	if isASCIIString(s) {
		return w.WriteASCII(ts, s)
	}
	return w.WriteStr(ts, unicodeFromString(s))
}

// WriteStr writes the str s (_PyUnicodeWriter_WriteStr).
func (w *PyUnicodeWriter) WriteStr(ts *ThreadState, s *StrObject) int {
	return _PyUnicodeWriter_WriteStr(ts, w, s)
}

// WriteSubstring writes s[start:end] (_PyUnicodeWriter_WriteSubstring).
func (w *PyUnicodeWriter) WriteSubstring(ts *ThreadState, s *StrObject, start, end int) int {
	return _PyUnicodeWriter_WriteSubstring(ts, w, s, start, end)
}

// WriteObjStr writes str(obj) (PyUnicodeWriter_WriteStr).
func (w *PyUnicodeWriter) WriteObjStr(ts *ThreadState, obj Value) int {
	return PyUnicodeWriter_WriteStr(ts, w, obj)
}

// WriteRepr writes repr(obj) (PyUnicodeWriter_WriteRepr).
func (w *PyUnicodeWriter) WriteRepr(ts *ThreadState, obj Value) int {
	return PyUnicodeWriter_WriteRepr(ts, w, obj)
}

// fill writes n copies of ch.
func (w *PyUnicodeWriter) fill(ts *ThreadState, n int, ch rune) int {
	if n <= 0 {
		return 0
	}
	if _PyUnicodeWriter_Prepare(ts, w, n, ch) < 0 {
		return -1
	}
	_PyUnicode_FastFill(w.buffer, w.pos, n, ch)
	w.pos += n
	return 0
}

// Finish returns the str written (_PyUnicodeWriter_Finish).
func (w *PyUnicodeWriter) Finish(ts *ThreadState) Value { return _PyUnicodeWriter_Finish(ts, w) }

// Discard drops what was written (_PyUnicodeWriter_Dealloc).
func (w *PyUnicodeWriter) Discard() { _PyUnicodeWriter_Dealloc(w) }

// isASCIIString reports whether every byte of s is ASCII.
func isASCIIString(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// The flags of a printf-style conversion (Include/internal/pycore_format.h),
// for PyUnicode_FromFormat and the % operator of str and bytes.
const (
	F_LJUST = 1 << 0
	F_SIGN  = 1 << 1
	F_BLANK = 1 << 2
	F_ALT   = 1 << 3
	F_ZERO  = 1 << 4
)

// The size modifiers of PyUnicode_FromFormat's integer conversions.
const (
	F_LONG = 1 + iota
	F_LONGLONG
	F_SIZE
	F_PTRDIFF
	F_INTMAX
)

// PyUnicode_FromFormat returns the str format makes of args, as C's
// PyUnicode_FromFormat does. orochi: args are Go values: any integer for
// %c and the integer conversions (whatever their size modifier), a string
// (generalized UTF-8) for %s, a Value or *StrObject for %U, a Value and a
// string for %V, a Value for %S, %R, %A and %T, a Value or *TypeObject for
// %N, and an int for a width or precision of '*'.
func PyUnicode_FromFormat(ts *ThreadState, format string, args ...any) Value {
	var w PyUnicodeWriter
	if unicode_from_format(ts, &w, format, args) < 0 {
		return NULL
	}
	return w.Finish(ts)
}

// unicode_from_format writes what format makes of args to w.
func unicode_from_format(ts *ThreadState, w *PyUnicodeWriter, format string, args []any) int {
	// _PyUnicodeWriter_WriteASCIIString() below requires the format string
	// to be encoded to ASCII.
	for i := 0; i < len(format); i++ {
		if format[i] > 127 {
			PyErr_Format(ts, PyExc_ValueError,
				"PyUnicode_FromFormatV() expects an ASCII-encoded format string, got a non-ASCII byte: 0x%02x",
				int(format[i]))
			return -1
		}
	}
	va := &argsCursor{ptrs: args}
	for f := 0; f < len(format); {
		if format[f] == '%' {
			f = unicode_fromformat_arg(ts, w, format, f, va)
			if f < 0 {
				return -1
			}
		} else {
			n := strings.IndexByte(format[f:], '%')
			if n < 0 {
				n = len(format) - f
			}
			if w.WriteASCII(ts, format[f:f+n]) < 0 {
				return -1
			}
			f += n
		}
	}
	return 0
}

// unicode_fromformat_write_str writes str padded to width and cut to
// precision (-1 for neither).
func unicode_fromformat_write_str(ts *ThreadState, w *PyUnicodeWriter, str *StrObject, width, precision, flags int) int {
	length := PyUnicode_GET_LENGTH(str)
	if (precision == -1 || precision >= length) && width <= length {
		return w.WriteStr(ts, str)
	}
	if precision != -1 {
		length = min(precision, length)
	}
	fill := max(width-length, 0)
	if fill != 0 && flags&F_LJUST == 0 {
		if w.fill(ts, fill, ' ') < 0 {
			return -1
		}
	}
	if w.WriteSubstring(ts, str, 0, length) < 0 {
		return -1
	}
	if fill != 0 && flags&F_LJUST != 0 {
		return w.fill(ts, fill, ' ')
	}
	return 0
}

// unicode_fromformat_write_utf8 writes the UTF-8 string str as %s does.
func unicode_fromformat_write_utf8(ts *ThreadState, w *PyUnicodeWriter, str string, width, precision, flags int) int {
	length := len(str)
	if i := strings.IndexByte(str, 0); i >= 0 {
		length = i // C stops at the NUL
	}
	stateful := false
	if precision != -1 && precision <= length {
		length = precision
		// The input string is not NUL-terminated. If it ends with an
		// incomplete UTF-8 sequence, truncate the string just before it.
		// Incomplete sequences in the middle and sequences which cannot be
		// valid prefixes are still treated as errors and replaced with
		// \xfffd.
		stateful = true
	}
	unicode := decodeUTF8Replace(ts, str[:length], stateful)
	if unicode == nil {
		return -1
	}
	return unicode_fromformat_write_str(ts, w, unicode, width, -1, flags)
}

// decodeUTF8Replace decodes the UTF-8 s with the "replace" error handler:
// each maximal invalid subpart becomes U+FFFD. When stateful, an
// incomplete sequence at the end is dropped. It returns nil with an
// exception set when there is no memory. orochi: the part of
// PyUnicode_DecodeUTF8Stateful that PyUnicode_FromFormat uses; the codec
// comes with the codecs.
func decodeUTF8Replace(ts *ThreadState, s string, stateful bool) *StrObject {
	if utf8.ValidString(s) {
		return unicodeFromString(s)
	}
	var w PyUnicodeWriter
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r != utf8.RuneError || size > 1 {
			if w.WriteChar(ts, r) < 0 {
				return nil
			}
			i += size
			continue
		}
		// The length of the maximal subpart of an ill-formed sequence.
		n := maximalSubpart(s[i:])
		if stateful && i+n == len(s) && n < utf8SeqLen(s[i]) && n > 0 {
			break
		}
		if w.WriteChar(ts, 0xfffd) < 0 {
			return nil
		}
		i += max(n, 1)
	}
	return asStr(w.Finish(ts))
}

// utf8SeqLen returns the length of the sequence the lead byte b starts, or
// 0 when it starts none.
func utf8SeqLen(b byte) int {
	switch {
	case b < 0x80:
		return 1
	case 0xc2 <= b && b <= 0xdf:
		return 2
	case 0xe0 <= b && b <= 0xef:
		return 3
	case 0xf0 <= b && b <= 0xf4:
		return 4
	}
	return 0
}

// maximalSubpart returns the length of the maximal subpart of the
// ill-formed sequence at the start of s (at least 1 byte).
func maximalSubpart(s string) int {
	b := s[0]
	n := utf8SeqLen(b)
	if n == 0 {
		return 1
	}
	lo, hi := byte(0x80), byte(0xbf)
	switch b {
	case 0xe0:
		lo = 0xa0
	case 0xed:
		hi = 0x9f
	case 0xf0:
		lo = 0x90
	case 0xf4:
		hi = 0x8f
	}
	i := 1
	for ; i < n && i < len(s); i++ {
		c := s[i]
		if i == 1 {
			if c < lo || c > hi {
				break
			}
		} else if c < 0x80 || c > 0xbf {
			break
		}
	}
	return i
}

// formatInt returns the integer v (any Go integer type) as a C integer
// conversion conv with the size modifier sizemod prints it.
func formatInt(v any, conv byte, sizemod int) string {
	var i int64
	var u uint64
	unsigned := false
	switch x := v.(type) {
	case int:
		i = int64(x)
	case int8:
		i = int64(x)
	case int16:
		i = int64(x)
	case int32:
		i = int64(x)
	case int64:
		i = x
	case uint:
		u, unsigned = uint64(x), true
	case uint8:
		u, unsigned = uint64(x), true
	case uint16:
		u, unsigned = uint64(x), true
	case uint32:
		u, unsigned = uint64(x), true
	case uint64:
		u, unsigned = x, true
	case uintptr:
		u, unsigned = uint64(x), true
	default:
		panic(fmt.Sprintf("orochi: PyUnicode_FromFormat: %%%c of a %T", conv, v))
	}
	if conv == 'd' || conv == 'i' {
		if unsigned {
			return strconv.FormatUint(u, 10)
		}
		if sizemod == 0 {
			i = int64(int32(i))
		}
		return strconv.FormatInt(i, 10)
	}
	if !unsigned {
		// C converts the argument to the unsigned type of its size.
		if sizemod == 0 {
			u = uint64(uint32(i))
		} else {
			u = uint64(i)
		}
	}
	switch conv {
	case 'o':
		return strconv.FormatUint(u, 8)
	case 'x':
		return strconv.FormatUint(u, 16)
	case 'X':
		return strings.ToUpper(strconv.FormatUint(u, 16))
	}
	return strconv.FormatUint(u, 10)
}

// toInt returns the Go integer v as an int.
func toInt(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case int32:
		return int(x)
	case int64:
		return int(x)
	case uint8:
		return int(x)
	case uint32:
		return int(x)
	case uint64:
		return int(x)
	}
	panic(fmt.Sprintf("orochi: PyUnicode_FromFormat: integer argument of a %T", v))
}

// strArg returns the str argument of %U.
func strArg(v any) *StrObject {
	switch x := v.(type) {
	case *StrObject:
		return x
	case Value:
		return asStr(x)
	}
	panic(fmt.Sprintf("orochi: PyUnicode_FromFormat: %%U of a %T", v))
}

// unicode_fromformat_arg writes the conversion at format[f], which is '%',
// and returns the index after it, or -1 with an exception set.
func unicode_fromformat_arg(ts *ThreadState, w *PyUnicodeWriter, format string, f int, va *argsCursor) int {
	p := f
	f++
	if formatAt(format, f) == '%' {
		if w.WriteChar(ts, '%') < 0 {
			return -1
		}
		return f + 1
	}

	// Parse flags. Example: "%-i" => flags=F_LJUST.
	flags := 0
flagsLoop:
	for {
		switch formatAt(format, f) {
		case '-':
			flags |= F_LJUST
		case '0':
			flags |= F_ZERO
		case '#':
			flags |= F_ALT
		default:
			break flagsLoop
		}
		f++
	}

	// parse the width.precision part, e.g. "%2.5s" => width=2, precision=5
	width := -1
	if formatAt(format, f) == '*' {
		width = toInt(va.next())
		if width < 0 {
			flags |= F_LJUST
			width = -width
		}
		f++
	} else if c := formatAt(format, f); '0' <= c && c <= '9' {
		width = int(c - '0')
		f++
		for c := formatAt(format, f); '0' <= c && c <= '9'; c = formatAt(format, f) {
			if width > (math.MaxInt-int(c-'0'))/10 {
				PyErr_SetString(ts, PyExc_ValueError, "width too big")
				return -1
			}
			width = width*10 + int(c-'0')
			f++
		}
	}
	precision := -1
	if formatAt(format, f) == '.' {
		f++
		if formatAt(format, f) == '*' {
			precision = toInt(va.next())
			if precision < 0 {
				precision = -2
			}
			f++
		} else if c := formatAt(format, f); '0' <= c && c <= '9' {
			precision = int(c - '0')
			f++
			for c := formatAt(format, f); '0' <= c && c <= '9'; c = formatAt(format, f) {
				if precision > (math.MaxInt-int(c-'0'))/10 {
					PyErr_SetString(ts, PyExc_ValueError, "precision too big")
					return -1
				}
				precision = precision*10 + int(c-'0')
				f++
			}
		}
	}

	sizemod := 0
	switch formatAt(format, f) {
	case 'l':
		if formatAt(format, f+1) == 'l' {
			sizemod = F_LONGLONG
			f += 2
		} else {
			sizemod = F_LONG
			f++
		}
	case 'z':
		sizemod = F_SIZE
		f++
	case 't':
		sizemod = F_PTRDIFF
		f++
	case 'j':
		sizemod = F_INTMAX
		f++
	}

	invalid := func() int {
		PyErr_Format(ts, PyExc_SystemError, "invalid format string: %s", format[p:])
		return -1
	}
	conv := formatAt(format, f)
	switch conv {
	case 'd', 'i', 'o', 'u', 'x', 'X':
	case 'c', 'p':
		if sizemod != 0 || width >= 0 || precision >= 0 {
			return invalid()
		}
	case 's', 'V':
		if sizemod != 0 && sizemod != F_LONG {
			return invalid()
		}
	default:
		if sizemod != 0 {
			return invalid()
		}
	}

	switch conv {
	case 'c':
		ordinal := toInt(va.next())
		if ordinal < 0 || ordinal > 0x10ffff {
			PyErr_SetString(ts, PyExc_OverflowError, "character argument not in range(0x110000)")
			return -1
		}
		if w.WriteChar(ts, rune(ordinal)) < 0 {
			return -1
		}

	case 'd', 'i', 'o', 'u', 'x', 'X':
		buffer := formatInt(va.next(), conv, sizemod)
		sign := 0
		if buffer[0] == '-' {
			sign = 1
		}
		l := len(buffer) - sign
		precision = max(precision, l)
		width = max(width, precision+sign)
		if flags&F_ZERO != 0 && flags&F_LJUST == 0 {
			precision = width - sign
		}
		spacepad := max(width-precision-sign, 0)
		zeropad := max(precision-l, 0)
		if spacepad != 0 && flags&F_LJUST == 0 {
			if w.fill(ts, spacepad, ' ') < 0 {
				return -1
			}
		}
		if sign != 0 {
			if w.WriteChar(ts, '-') < 0 {
				return -1
			}
		}
		if zeropad != 0 {
			if w.fill(ts, zeropad, '0') < 0 {
				return -1
			}
		}
		if w.WriteASCII(ts, buffer[sign:]) < 0 {
			return -1
		}
		if spacepad != 0 && flags&F_LJUST != 0 {
			if w.fill(ts, spacepad, ' ') < 0 {
				return -1
			}
		}

	case 'p':
		// %p is ill-defined: ensure leading 0x.
		number := unicode_fromformat_pointer(va.next())
		if !strings.HasPrefix(number, "0x") {
			number = "0x" + number
		}
		if w.WriteASCII(ts, number) < 0 {
			return -1
		}

	case 's':
		s := va.next().(string)
		if unicode_fromformat_write_utf8(ts, w, s, width, precision, flags) < 0 {
			return -1
		}

	case 'U':
		if unicode_fromformat_write_str(ts, w, strArg(va.next()), width, precision, flags) == -1 {
			return -1
		}

	case 'V':
		obj := va.next().(Value)
		str := va.next().(string)
		if !obj.IsNULL() {
			if unicode_fromformat_write_str(ts, w, asStr(obj), width, precision, flags) == -1 {
				return -1
			}
		} else if unicode_fromformat_write_utf8(ts, w, str, width, precision, flags) < 0 {
			return -1
		}

	case 'S', 'R', 'A':
		obj := va.next().(Value)
		var str Value
		switch conv {
		case 'S':
			str = PyObject_Str(ts, obj)
		case 'R':
			str = PyObject_Repr(ts, obj)
		default:
			str = PyObject_ASCII(ts, obj)
		}
		if str.IsNULL() {
			return -1
		}
		if unicode_fromformat_write_str(ts, w, asStr(str), width, precision, flags) == -1 {
			return -1
		}

	case 'T', 'N':
		var t *TypeObject
		arg := va.next()
		if conv == 'T' {
			t = Py_TYPE(arg.(Value))
		} else {
			switch x := arg.(type) {
			case *TypeObject:
				t = x
			case Value:
				if !PyType_Check(x) {
					PyErr_SetString(ts, PyExc_TypeError, "%N argument must be a type")
					return -1
				}
				t = asType(x)
			}
		}
		sep := '.'
		if flags&F_ALT != 0 {
			sep = ':'
		}
		typeName := _PyType_GetFullyQualifiedName(ts, t, sep)
		if typeName.IsNULL() {
			return -1
		}
		if unicode_fromformat_write_str(ts, w, asStr(typeName), width, precision, flags) == -1 {
			return -1
		}

	default:
		return invalid()
	}
	return f + 1
}

// _PyUnicode_Copy returns a new exact str equal to the str unicode
// (Objects/unicodeobject.c).
func _PyUnicode_Copy(unicode *StrObject) *StrObject {
	var length int

	length = PyUnicode_GET_LENGTH(unicode)
	if length == 0 {
		// PyUnicode_New(0, ...) returns the empty string.
		return unicode_empty
	}
	// orochi: the code units of a str never change once it is made, so
	// the copy shares them (C's PyUnicode_New and memcpy).
	return newStrData(unicode.data, unicode.kind, unicode.ascii)
}

// PyUnicode_EqualToUTF8 reports whether the str v equals the UTF-8 string
// s.
func PyUnicode_EqualToUTF8(v Value, s string) bool {
	str := asStr(v)
	if str.ascii {
		return str.data == s
	}
	if !utf8.ValidString(s) {
		return false
	}
	return PyUnicode_AsUTF8(str) == s
}

// PyObject_ASCII returns ascii(v): repr(v) with its non-ASCII code points
// escaped (Objects/object.c).
func PyObject_ASCII(ts *ThreadState, v Value) Value {
	var repr, ascii, res Value

	repr = PyObject_Repr(ts, v)
	if repr.IsNULL() {
		return NULL
	}

	if PyUnicode_IS_ASCII(asStr(repr)) {
		return repr
	}

	// repr is guaranteed to be a PyUnicode object by PyObject_Repr
	ascii = _PyUnicode_AsASCIIString(ts, repr, cstr("backslashreplace"))
	if ascii.IsNULL() {
		return NULL
	}

	res = PyUnicode_DecodeASCII(ts,
		PyBytes_AS_STRING(ascii),
		cstring{})

	return res
}

// internedStr returns the interned str of s, which is valid UTF-8: CPython's
// &_Py_ID(s) and &_Py_STR(s).
func internedStr(ts *ThreadState, s string) *StrObject {
	return PyUnicode_InternFromString(ts, s)
}

// unicode_fromformat_pointer formats the argument of %p, which is a Value
// or a Go pointer, as C's sprintf("%p") does. orochi: a Value has the
// address that id() gives it (builtin_id_of): an int or a float held in
// the value, which has no object, is (x << 4) | 1 or (bits << 4) | 5, here
// cut to 64 bits.
func unicode_fromformat_pointer(arg any) string {
	switch p := arg.(type) {
	case nil:
		return "0x0"
	case Value:
		switch {
		case p.isSmallInt():
			return fmt.Sprintf("0x%x", uint64(p.smallInt())<<idTagShift|idTagInt)
		case p.isInlineFloat():
			return fmt.Sprintf("0x%x", p.N<<idTagShift|idTagFloat)
		}
		return fmt.Sprintf("%p", p.O)
	}
	return fmt.Sprintf("%p", arg)
}
