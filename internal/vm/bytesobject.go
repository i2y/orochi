// Translates Objects/bytesobject.c of CPython 3.15.3, with the Argument
// Clinic code of Objects/clinic/bytesobject.c.h before the functions it
// parses for: the bytes type and its iterator, the PyBytes_* C API
// (construction, PyBytes_FromFormat, bytes % args, PyBytes_DecodeEscape,
// PyBytes_Repr, PyBytes_Concat, _PyBytes_Resize, PyBytes_Join, ...), the
// _PyBytesWriter and the methods of bytes. The methods that bytes shares
// with bytearray (Objects/bytes_methods.c and the stringlib templates) are
// in bytes_methods.go, the hexadecimal formatting of Python/pystrhex.c in
// pystrhex.go and the buffer protocol in buffer.go.
//
// orochi: the bytes of a bytes object are a Go string (obSval), which is
// immutable as bytes are. Where C fills in a new object
// (PyBytes_FromStringAndSize(NULL, size) and _PyBytes_FromSize), the
// string is over a fresh []byte (unsafe.String), and the code that made
// the object writes through bytesData before anything else sees it, as
// C's code writes through PyBytes_AS_STRING. Where C copies bytes out of
// another object (PyBytes_FromStringAndSize(str, size)), Go copies them
// too (bytesCopy), so that a small result does not keep a large object's
// memory alive; the Go API that other files use (PyBytes_FromString,
// PyBytes_FromStringAndSize, bytesFromSlice) takes a string or slice that
// nothing changes and keeps it. C's allocation of a huge object fails with
// MemoryError; here an allocation past allocTooLarge (unicodeobject.go)
// raises it. bytearray (bytearrayobject.go) uses _PyBytes_FormatEx, whose
// format is a []byte so that it can be the bytes of a bytearray, and the
// writer with use_bytearray. Left out:
// bytes_alloc (tp_alloc; bytes_subtype_new uses PyType_GenericAlloc, which
// orochi's types share) and the deallocation of the iterator (Go's
// collector).

package vm

import (
	"bytes"
	"encoding/binary"
	"math"
	"strconv"
	"strings"
	"unsafe"
)

// PyBytesObject is a bytes object.
type PyBytesObject struct {
	Object
	// obShash is the hash of the byte string or -1 if not computed yet.
	obShash Py_hash_t
	// obSval holds the bytes (C's ob_sval and ob_size; orochi: no
	// terminating NUL).
	obSval string
}

// PyBytes_Type is bytes.
var PyBytes_Type TypeObject

// PyBytesIter_Type is the type of iter(bytes).
var PyBytesIter_Type TypeObject

// PyBytes_Check reports whether v is a bytes object.
func PyBytes_Check(v Value) bool {
	return PyType_FastSubclass(Py_TYPE(v), Py_TPFLAGS_BYTES_SUBCLASS)
}

// PyBytes_CheckExact reports whether v is an exact bytes object.
func PyBytes_CheckExact(v Value) bool { return Py_IS_TYPE(v, &PyBytes_Type) }

// asBytes returns the bytes object v refers to (C's _PyBytes_CAST).
func asBytes(v Value) *PyBytesObject { return cast[PyBytesObject](v.O) }

// PyBytes_AS_STRING returns the bytes of v.
func PyBytes_AS_STRING(v Value) string { return asBytes(v).obSval }

// PyBytes_GET_SIZE returns the length of v.
func PyBytes_GET_SIZE(v Value) int { return len(asBytes(v).obSval) }

// bytesData returns the bytes of the bytes object v as a []byte over its
// memory (nil when it is empty). orochi: this is C's PyBytes_AS_STRING
// for writing: only the code that has just made v with _PyBytes_FromSize
// or PyBytes_FromStringAndSizeNULL writes through it, before anything else
// refers to v (C's rule for the bytes it lets the caller fill in).
func bytesData(v Value) []byte {
	s := asBytes(v).obSval
	if len(s) == 0 {
		return nil
	}
	return unsafe.Slice(unsafe.StringData(s), len(s))
}

/* PyBytesObject_SIZE gives the basic size of a bytes object; any memory allocation
   for a bytes object of length n should request PyBytesObject_SIZE + n bytes.

   Using PyBytesObject_SIZE instead of sizeof(PyBytesObject) saves
   3 or 7 bytes per bytes object allocation on a typical system.
*/

// PyBytesObject_SIZE is offsetof(PyBytesObject, ob_sval) + 1 of a 64-bit
// build (orochi: CPython's size, which __sizeof__ reports).
const PyBytesObject_SIZE = 33

// emptyBytes is the empty bytes object (CPython's EMPTY,
// Py_CONSTANT_EMPTY_BYTES).
var emptyBytes = &PyBytesObject{obShash: -1}

// characters holds the bytes objects of length 1 (CPython's CHARACTERS).
var characters [256]*PyBytesObject

func init() {
	emptyBytes.ObType = &PyBytes_Type
	for i := range characters {
		characters[i] = &PyBytesObject{Object: Object{ObType: &PyBytes_Type}, obShash: -1, obSval: string([]byte{byte(i)})}
	}
}

// CHARACTER returns the bytes object of the single byte ch.
func CHARACTER(ch byte) *PyBytesObject { return characters[ch] }

// Return a reference to the immortal empty bytes string singleton.
func bytes_get_empty() Value {
	return valueOf(emptyBytes)
}

func set_ob_shash(a *PyBytesObject, hash Py_hash_t) {
	a.obShash = hash
}

func get_ob_shash(a *PyBytesObject) Py_hash_t {
	return a.obShash
}

// newBytesObject returns a new bytes object (never a singleton) whose
// bytes are s.
func newBytesObject(s string) *PyBytesObject {
	return &PyBytesObject{Object: Object{ObType: &PyBytes_Type}, obShash: -1, obSval: s}
}

// A bytesWith is a bytes object with room for its bytes, so that up to
// bytesInlineMost of them are one allocation with it: of the size classes of
// Go's allocator from 48 to 256 bytes.
type bytesWith[T any] struct {
	PyBytesObject
	_ T
}

const (
	bytesHeader     = int(unsafe.Sizeof(PyBytesObject{}))
	bytesInlineMost = 256 - bytesHeader
)

// newBytesAlloc returns a new bytes object of size bytes, all 0, for the
// caller to fill in.
func newBytesAlloc(size int) *PyBytesObject {
	var op *PyBytesObject
	switch n := size + bytesHeader; {
	case n <= 48:
		op = &new(bytesWith[[2]uint64]).PyBytesObject
	case n <= 64:
		op = &new(bytesWith[[4]uint64]).PyBytesObject
	case n <= 80:
		op = &new(bytesWith[[6]uint64]).PyBytesObject
	case n <= 96:
		op = &new(bytesWith[[8]uint64]).PyBytesObject
	case n <= 128:
		op = &new(bytesWith[[12]uint64]).PyBytesObject
	case n <= 160:
		op = &new(bytesWith[[16]uint64]).PyBytesObject
	case n <= 192:
		op = &new(bytesWith[[20]uint64]).PyBytesObject
	case n <= 256:
		op = &new(bytesWith[[28]uint64]).PyBytesObject
	default:
		return newBytesObject(unsafe.String(unsafe.SliceData(make([]byte, size)), size))
	}
	op.ObType = &PyBytes_Type
	op.obShash = -1
	op.obSval = unsafe.String((*byte)(unsafe.Add(unsafe.Pointer(op), bytesHeader)), size)
	return op
}

/*
   For PyBytes_FromString(), the parameter 'str' points to a null-terminated
   string containing exactly 'size' bytes.

   For PyBytes_FromStringAndSize(), the parameter 'str' is
   either NULL or else points to a string containing at least 'size' bytes.
   For PyBytes_FromStringAndSize(), the string in the 'str' parameter does
   not have to be null-terminated.  (Therefore it is safe to construct a
   substring by calling 'PyBytes_FromStringAndSize(origstring, substrlen)'.)
   If 'str' is NULL then PyBytes_FromStringAndSize() will allocate 'size+1'
   bytes (setting the last byte to the null terminating character) and you can
   fill in the data yourself.  If 'str' is non-NULL then the resulting
   PyBytes object must be treated as immutable and you must not fill in nor
   alter the data yourself, since the strings may be shared.

   The PyObject member 'op->ob_size', which denotes the number of "extra
   items" in a variable-size object, will contain the number of bytes
   allocated for string data, not counting the null terminating character.
   It is therefore equal to the 'size' parameter (for
   PyBytes_FromStringAndSize()) or the length of the string in the 'str'
   parameter (for PyBytes_FromString()).
*/

// _PyBytes_FromSize returns a new bytes object of size zero bytes, which
// the caller may fill in through bytesData, or the empty singleton.
//
// orochi: Go zeroes every allocation, so use_calloc changes nothing; an
// allocation past allocTooLarge raises MemoryError, as C's failed
// allocation does.
func _PyBytes_FromSize(ts *ThreadState, size int, use_calloc int) Value {
	if size == 0 {
		return bytes_get_empty()
	}

	if uint(size) > uint(maxSsize)-PyBytesObject_SIZE {
		PyErr_SetString(ts, PyExc_OverflowError,
			"byte string is too large")
		return NULL
	}

	// Inline PyObject_NewVar
	if allocTooLarge(PyBytesObject_SIZE + size) {
		return PyErr_NoMemory(ts)
	}
	return valueOf(newBytesAlloc(size))
}

// PyBytes_FromStringAndSizeNULL is C's PyBytes_FromStringAndSize(NULL,
// size): a new bytes object of size bytes for the caller to fill in
// through bytesData (the empty singleton for size 0).
func PyBytes_FromStringAndSizeNULL(ts *ThreadState, size int) Value {
	if size < 0 {
		PyErr_SetString(ts, PyExc_SystemError,
			"Negative size passed to PyBytes_FromStringAndSize")
		return NULL
	}
	if size == 0 {
		return bytes_get_empty()
	}

	return _PyBytes_FromSize(ts, size, 0)
}

// PyBytes_FromStringAndSize returns a bytes object holding s: the
// singleton of a single byte, the empty singleton, or a new object.
// orochi: this is C's PyBytes_FromStringAndSize with a non-NULL str of
// len(s) bytes; the object keeps s, which no one changes, where C copies
// it (see bytesCopy).
func PyBytes_FromStringAndSize(s string) Value {
	size := len(s)
	if size == 1 {
		return valueOf(CHARACTER(s[0]))
	}
	if size == 0 {
		return bytes_get_empty()
	}
	return valueOf(newBytesObject(s))
}

// PyBytes_FromString returns a bytes object holding s (orochi: C stops at
// the first NUL of str; a Go string carries its length, so this is
// PyBytes_FromStringAndSize).
func PyBytes_FromString(s string) Value {
	return PyBytes_FromStringAndSize(s)
}

// A bytesArg is the memory of a bytes-like argument of a method (orochi's own):
// that of an exact bytes object itself, which needs no view, as nothing changes
// it, or that of a view.
type bytesArg struct {
	data []byte
	obj  Value // the object that has the memory
	view *Py_buffer
}

// get sets a to the memory of v. It returns false with an exception set when v
// is not bytes-like.
func (a *bytesArg) get(ts *ThreadState, v Value) bool {
	if PyBytes_CheckExact(v) {
		a.data, a.obj = ucsSlice[uint8](PyBytes_AS_STRING(v)), v
		return true
	}
	view := new(Py_buffer)
	if PyObject_GetBuffer(ts, v, view, PyBUF_SIMPLE) != 0 {
		return false
	}
	a.data, a.obj, a.view = view.Buf[:view.Len], view.Obj, view
	return true
}

// release ends the use of the memory.
func (a *bytesArg) release(ts *ThreadState) {
	if a.view != nil {
		PyBuffer_Release(ts, a.view)
	}
}

// bytesCopy is PyBytes_FromStringAndSize(str, size) where str points into
// the memory of another object (a string or a []byte): it copies the
// bytes, as C does.
func bytesCopy[S ~string | ~[]byte](s S) Value {
	size := len(s)
	if size == 1 {
		return valueOf(CHARACTER(s[0]))
	}
	if size == 0 {
		return bytes_get_empty()
	}
	op := newBytesAlloc(size)
	copy(unsafe.Slice(unsafe.StringData(op.obSval), size), s)
	return valueOf(op)
}

// bytesCopyNew is PyBytes_FromStringAndSize(NULL, len(s)) followed by a
// copy of s: like bytesCopy, but a one-byte result is a new object, not the
// singleton, as _PyBytes_FromBuffer's is in C (only a non-NULL str of size 1
// gives PyBytes_FromStringAndSize the cached character).
func bytesCopyNew[S ~string | ~[]byte](s S) Value {
	if len(s) == 1 {
		return valueOf(newBytesObject(string([]byte{s[0]})))
	}
	return bytesCopy(s)
}

// bytesFromSlice returns a bytes object that takes b, which the caller no
// longer changes (the singletons for zero and one bytes). It is a copy when it
// would keep more than twice its size, unless the memory limit is against it.
func bytesFromSlice(b []byte) Value {
	if len(b) <= 1 || cap(b) > 256 && len(b) < cap(b)/2 && copyFits(len(b)) {
		return bytesCopy(b)
	}
	return PyBytes_FromStringAndSize(unsafe.String(unsafe.SliceData(b), len(b)))
}

// bytesFromPart returns a bytes object of the first n bytes of b, which the
// caller no longer uses: C's _PyBytes_Resize of a new object to a smaller
// size. It copies them unless most of b is used, as the object would keep
// all of b.
func bytesFromPart(b []byte, n int) Value {
	if len(b)-n > len(b)/8 {
		return PyBytes_FromStringAndSize(string(b[:n]))
	}
	return bytesFromSlice(b[:n])
}

// bytesLikeContents returns the bytes of obj, a bytes-like object, or
// raises TypeError as PyObject_GetBuffer does. orochi: a shortcut for
// the callers in other files that want the bytes as a string
// (PyObject_GetBuffer with PyBUF_SIMPLE, the bytes, then PyBuffer_Release):
// a bytes object gives its own string; the bytes of any other exporter,
// whose memory may change, are copied before the buffer is released.
func bytesLikeContents(ts *ThreadState, obj Value) (string, bool) {
	if PyBytes_Check(obj) {
		return asBytes(obj).obSval, true
	}
	var view Py_buffer
	if getSimpleBuffer(ts, obj, &view) != 0 {
		return "", false
	}
	s, ok := copiedString(ts, view.Buf[:view.Len])
	releaseSimpleBuffer(ts, &view)
	return s, ok
}

// Py_hexdigits are the hexadecimal digits.
const Py_hexdigits = "0123456789abcdef"

// PyBytes_FromFormat returns the bytes that format makes of args, as C's
// PyBytes_FromFormatV does. orochi: args are Go values, as for
// PyUnicode_FromFormat (unicode_format.go): any Go integer for %c, %d, %u,
// %i and %x (with the l and z flags), a string for %s (which ends at its
// first NUL, as a C string does) and an object or pointer for %p. The
// format also ends at its first NUL.
func PyBytes_FromFormat(ts *ThreadState, format string, args ...any) Value {
	if n := strings.IndexByte(format, 0); n >= 0 {
		format = format[:n]
	}
	va := &argsCursor{ptrs: args}
	var s int
	var f, p int
	var prec int
	var longflag int
	var size_tflag int
	/* Longest 64-bit formatted numbers:
	   - "18446744073709551615\0" (21 bytes)
	   - "-9223372036854775808\0" (21 bytes)
	   Decimal takes the most space (it isn't enough for octal.)

	   Longest 64-bit pointer representation:
	   "0xffffffffffffffff\0" (19 bytes). */
	// orochi: buffer is a Go string, which formatInt (unicode_format.go)
	// makes as C's sprintf does.
	var buffer string
	var writer _PyBytesWriter

	// at returns *f, the byte at i of the format, or its terminating NUL.
	at := func(i int) byte {
		if i < len(format) {
			return format[i]
		}
		return 0
	}

	_PyBytesWriter_Init(&writer)

	s = _PyBytesWriter_Alloc(ts, &writer, len(format))
	if s < 0 {
		return NULL
	}
	writer.overallocate = 1

	// WRITE_BYTES writes str; on an error the caller goes to error.
	// orochi: C's macro does the goto itself.
	WRITE_BYTES := func(str string) bool {
		s = _PyBytesWriter_WriteBytes(ts, &writer, s, str)
		return s >= 0
	}

	for f = 0; at(f) != 0; f++ {
		if at(f) != '%' {
			_PyBytesWriter_AsString(&writer)[s] = at(f)
			s++
			continue
		}

		p = f
		f++

		// ignore the width (ex: 10 in "%10s")
		for Py_ISDIGIT(at(f)) {
			f++
		}

		// parse the precision (ex: 10 in "%.10s")
		prec = 0
		if at(f) == '.' {
			f++
			for ; Py_ISDIGIT(at(f)); f++ {
				prec = (prec * 10) + int(at(f)-'0')
			}
		}

		for at(f) != 0 && at(f) != '%' && !Py_ISALPHA(at(f)) {
			f++
		}

		/* handle the long flag ('l'), but only for %ld and %lu.
		   others can be added when necessary. */
		longflag = 0
		if at(f) == 'l' && (at(f+1) == 'd' || at(f+1) == 'u') {
			longflag = 1
			f++
		}

		// handle the size_t flag ('z').
		size_tflag = 0
		if at(f) == 'z' && (at(f+1) == 'd' || at(f+1) == 'u') {
			size_tflag = 1
			f++
		}

		/* subtract bytes preallocated for the format string
		   (ex: 2 for "%s") */
		writer.min_size -= (f - p + 1)

		switch at(f) {
		case 'c':
			c := toInt(va.next())
			if c < 0 || c > 255 {
				PyErr_SetString(ts, PyExc_OverflowError,
					"PyBytes_FromFormatV(): %c format "+
						"expects an integer in range [0; 255]")
				goto error
			}
			writer.min_size++
			_PyBytesWriter_AsString(&writer)[s] = byte(c)
			s++

		case 'd':
			if longflag != 0 {
				buffer = formatInt(va.next(), 'd', F_LONG)
			} else if size_tflag != 0 {
				buffer = formatInt(va.next(), 'd', F_SIZE)
			} else {
				buffer = formatInt(va.next(), 'd', 0)
			}
			if !WRITE_BYTES(buffer) {
				goto error
			}

		case 'u':
			if longflag != 0 {
				buffer = formatInt(va.next(), 'u', F_LONG)
			} else if size_tflag != 0 {
				buffer = formatInt(va.next(), 'u', F_SIZE)
			} else {
				buffer = formatInt(va.next(), 'u', 0)
			}
			if !WRITE_BYTES(buffer) {
				goto error
			}

		case 'i':
			buffer = formatInt(va.next(), 'i', 0)
			if !WRITE_BYTES(buffer) {
				goto error
			}

		case 'x':
			buffer = formatInt(va.next(), 'x', 0)
			if !WRITE_BYTES(buffer) {
				goto error
			}

		case 's':
			var i int

			str := va.next().(string)
			if n := strings.IndexByte(str, 0); n >= 0 {
				str = str[:n]
			}
			if prec <= 0 {
				i = len(str)
			} else {
				i = 0
				for i < prec && i < len(str) {
					i++
				}
			}
			s = _PyBytesWriter_WriteBytes(ts, &writer, s, str[:i])
			if s < 0 {
				goto error
			}

		case 'p':
			// %p is ill-defined:  ensure leading 0x.
			// orochi: unicode_fromformat_pointer (unicode_format.go)
			// formats it with the leading 0x.
			buffer = unicode_fromformat_pointer(va.next())
			if !WRITE_BYTES(buffer) {
				goto error
			}

		case '%':
			writer.min_size++
			_PyBytesWriter_AsString(&writer)[s] = '%'
			s++

		default:
			if at(f) == 0 {
				// fix min_size if we reached the end of the format string
				writer.min_size++
			}

			// invalid format string: copy unformatted string and exit
			if !WRITE_BYTES(format[p:]) {
				goto error
			}
			return _PyBytesWriter_Finish(ts, &writer, s)
		}
	}

	return _PyBytesWriter_Finish(ts, &writer, s)

error:
	_PyBytesWriter_Dealloc(&writer)
	return NULL
}

// PyBytes_FromFormatV is PyBytes_FromFormat (orochi: Go has no va_list).
func PyBytes_FromFormatV(ts *ThreadState, format string, vargs []any) Value {
	return PyBytes_FromFormat(ts, format, vargs...)
}

/* Helpers for formatstring */

// bytesFormatError is CPython 3.15's FORMAT_ERROR: the error of a format
// argument, prefixed by the mapping key when there is one, by the argument
// index when the arguments are a tuple, and by "format argument" alone for
// a single argument.
func bytesFormatError(ts *ThreadState, exc *TypeObject, key Value, argidx int,
	format string, args ...any) {
	if !key.IsNULL() {
		args = append([]any{key}, args...)
		PyErr_Format(ts, exc, "format argument %R: "+format, args...)
	} else if argidx >= 0 {
		args = append([]any{argidx}, args...)
		PyErr_Format(ts, exc, "format argument %zd: "+format, args...)
	} else {
		PyErr_Format(ts, exc, "format argument: "+format, args...)
	}
}

func getnextarg(ts *ThreadState, args Value, arglen int, p_argidx *int, allowone int) Value {
	argidx := *p_argidx
	if argidx < arglen {
		*p_argidx++
		if arglen >= 0 {
			return PyTuple_GetItem(ts, args, argidx)
		} else if allowone != 0 {
			return args
		}
	}
	got := arglen
	if arglen < 0 {
		got = 1
	}
	PyErr_Format(ts, PyExc_TypeError,
		"not enough arguments for format string (got %zd)", got)
	return NULL
}

/* Returns a new reference to a PyBytes object, or NULL on failure. */

// bytes_formatfloat formats the float v (C's static formatfloat; orochi:
// renamed, as str has its own). With a writer, it writes the result at
// str and returns the position after it; otherwise it stores a new bytes
// object in *p_result and returns str. It returns -1 on error.
func bytes_formatfloat(ts *ThreadState, v Value, argidx int, key Value, flags int, prec int, typ byte,
	p_result *Value, writer *_PyBytesWriter, str int) int {
	var p string
	var result Value
	var x float64
	var length int
	dtoa_flags := 0

	x = PyFloat_AsDouble(ts, v)
	if x == -1.0 && PyErr_Occurred(ts) != nil {
		if PyErr_ExceptionMatches(ts, PyExc_TypeError) {
			bytesFormatError(ts, PyExc_TypeError, key, argidx,
				"%%%c requires a real number, not %T",
				int(typ), v)
		}
		return -1
	}

	if prec < 0 {
		prec = 6
	}

	if flags&F_ALT != 0 {
		dtoa_flags |= Py_DTSF_ALT
	}
	p, ok := PyOS_double_to_string(ts, x, typ, prec, dtoa_flags, nil)

	if !ok {
		return -1
	}

	length = len(p)
	if writer != nil {
		str = _PyBytesWriter_Prepare(ts, writer, str, length)
		if str < 0 {
			return -1
		}
		copy(_PyBytesWriter_AsString(writer)[str:], p)
		str += length
		return str
	}

	result = PyBytes_FromStringAndSize(p)
	*p_result = result
	return str
}

func formatlong(ts *ThreadState, v Value, argidx int, key Value, flags int, prec int, typ byte) Value {
	var result, iobj Value
	if PyLong_Check(v) {
		return _PyUnicode_FormatLong(ts, v, flags&F_ALT != 0, prec, rune(typ))
	}
	if PyNumber_Check(v) {
		// make sure number is a type of integer for o, x, and X
		if typ == 'o' || typ == 'x' || typ == 'X' {
			iobj = _PyNumber_Index(ts, v)
		} else {
			iobj = PyNumber_Long(ts, v)
		}
		if !iobj.IsNULL() {
			result = _PyUnicode_FormatLong(ts, iobj, flags&F_ALT != 0, prec, rune(typ))
			return result
		}
		if !PyErr_ExceptionMatches(ts, PyExc_TypeError) {
			return NULL
		}
	}
	required := "a real number"
	if typ == 'o' || typ == 'x' || typ == 'X' {
		required = "an integer"
	}
	bytesFormatError(ts, PyExc_TypeError, key, argidx,
		"%%%c requires %s, not %T",
		int(typ), required, v)
	return NULL
}

// byte_converter stores in *p the byte that arg (an int in range(256), or
// a bytes or bytearray object of one byte) stands for. It returns 0 with
// an exception set on error.
func byte_converter(ts *ThreadState, arg Value, argidx int, key Value, p *byte) int {
	if PyBytes_Check(arg) {
		if PyBytes_GET_SIZE(arg) != 1 {
			bytesFormatError(ts, PyExc_TypeError, key, argidx,
				"%%c requires an integer in range(256) or "+
					"a single byte, not a bytes object of length %zd",
				PyBytes_GET_SIZE(arg))
			return 0
		}
		*p = PyBytes_AS_STRING(arg)[0]
		return 1
	} else if PyByteArray_Check(arg) {
		if PyByteArray_GET_SIZE(arg) != 1 {
			bytesFormatError(ts, PyExc_TypeError, key, argidx,
				"%%c requires an integer in range(256) or "+
					"a single byte, not a bytearray object of length %zd",
				PyByteArray_GET_SIZE(arg))
			return 0
		}
		*p = PyByteArray_AS_STRING(arg)[0]
		return 1
	} else if PyIndex_Check(arg) {
		// orochi: PyLong_AsLongAndOverflow calls __index__ itself in C.
		iobj := _PyNumber_Index(ts, arg)
		if iobj.IsNULL() {
			return 0
		}
		ival, _ := PyLong_AsLongAndOverflow(iobj)
		if !(0 <= ival && ival <= 255) {
			// this includes an overflow in converting to C long
			bytesFormatError(ts, PyExc_OverflowError, key, argidx,
				"%%c argument not in range(256)%s", "")
			return 0
		}
		*p = byte(ival)
		return 1
	}
	bytesFormatError(ts, PyExc_TypeError, key, argidx,
		"%%c requires an integer in range(256) or a single byte, not %T",
		arg)
	return 0
}

// bytes_format_obj returns the object whose bytes %b and %s of v format, with
// those bytes in *pbuf.
//
// orochi: C's static format_obj, renamed, as str has its own. For a
// bytearray, *pbuf is a copy of its bytes where C points into them;
// nothing runs between this call and the copy of *pbuf into the result,
// so the bytes are the same.
func bytes_format_obj(ts *ThreadState, v Value, argidx int, key Value, pbuf *string) Value {
	var fn, result Value
	// is it a bytes object?
	if PyBytes_Check(v) {
		*pbuf = PyBytes_AS_STRING(v)
		return v
	}
	if PyByteArray_Check(v) {
		*pbuf = string(PyByteArray_AS_STRING(v))
		return v
	}
	// does it support __bytes__?
	fn = _PyObject_LookupSpecial(ts, v, _Py_ID.__bytes__)
	if !fn.IsNULL() {
		result = _PyObject_CallNoArgs(ts, fn)
		if result.IsNULL() {
			return NULL
		}
		if !PyBytes_Check(result) {
			PyErr_Format(ts, PyExc_TypeError,
				"%T.__bytes__() must return a bytes, not %T",
				v, result)
			return NULL
		}
		*pbuf = PyBytes_AS_STRING(result)
		return result
	} else if PyErr_Occurred(ts) != nil {
		return NULL
	}
	// does it support buffer protocol?
	if PyObject_CheckBuffer(v) {
		// maybe we can avoid making a copy of the buffer object here?
		result = _PyBytes_FromBuffer(ts, v)
		if result.IsNULL() {
			return NULL
		}
		*pbuf = PyBytes_AS_STRING(result)
		return result
	}
	bytesFormatError(ts, PyExc_TypeError, key, argidx,
		"%%b requires a bytes-like object, "+
			"or an object that implements __bytes__, not %T",
		v)
	return NULL
}

// fmt%(v1,v2,...) is roughly equivalent to sprintf(fmt, v1, v2, ...)

// _PyBytes_FormatEx returns the bytes object (with use_bytearray, the
// bytearray) that the format, of format_len bytes, makes of args.
//
// orochi: positions in the format (fmt) and in the writer's buffer (res)
// are offsets. The format is a []byte, which is the memory of the
// bytearray for bytearray % args (bytearray_mod exports it while this
// runs, as in C) and a view of the string of the bytes object for bytes %
// args. The format reads as 0 past format_len, as C reads the NUL that
// ends the bytes of a bytes or bytearray object. C's char is signed
// on the platforms CPython's results come from (macOS on arm64, x86-64),
// so where C stores *fmt in the int c, a byte from 0x80 up is negative;
// where it stores Py_CHARMASK(*fmt), it is not.
func _PyBytes_FormatEx(ts *ThreadState, format []byte, format_len int,
	args Value, use_bytearray int) Value {
	var fmt int
	var res int
	var arglen, argidx int
	var fmtcnt int
	var dict Value
	var key Value
	var writer _PyBytesWriter

	// at is *(format + i).
	at := func(i int) byte {
		if i < format_len {
			return format[i]
		}
		return 0
	}

	if args.IsNULL() {
		PyErr_BadInternalCall(ts)
		return NULL
	}
	fmt = 0
	fmtcnt = format_len

	_PyBytesWriter_Init(&writer)
	writer.use_bytearray = use_bytearray

	res = _PyBytesWriter_Alloc(ts, &writer, fmtcnt)
	if res < 0 {
		return NULL
	}
	if use_bytearray == 0 {
		writer.overallocate = 1
	}

	if PyTuple_Check(args) {
		arglen = PyTuple_GET_SIZE(asTuple(args))
		argidx = 0
	} else {
		arglen = -1
		argidx = -2
	}
	if Py_TYPE(args).MpSubscript != nil &&
		!PyTuple_Check(args) && !PyBytes_Check(args) && !PyUnicode_Check(args) &&
		!PyByteArray_Check(args) {
		dict = args
	}

	for {
		fmtcnt--
		if fmtcnt < 0 {
			break
		}
		if at(fmt) != '%' {
			var length int
			var pos int

			pos = bytes.IndexByte(format[fmt+1:fmt+1+fmtcnt], '%')
			if pos >= 0 {
				length = pos + 1
			} else {
				length = fmtcnt + 1
			}

			copy(_PyBytesWriter_AsString(&writer)[res:], format[fmt:fmt+length])
			res += length
			fmt += length
			fmtcnt -= (length - 1)
		} else {
			/* Got a format specifier */
			flags := 0
			width := -1
			prec := -1
			c := 0
			var fill byte
			var v Value
			var temp Value
			var pbuf string
			var sign int
			length := 0
			var onechar byte /* For byte_converter() */
			var alloc int

			fmt++
			if at(fmt) == '%' {
				_PyBytesWriter_AsString(&writer)[res] = '%'
				res++
				fmt++
				fmtcnt--
				continue
			}
			key = NULL // Py_CLEAR(key)
			fmtstart := fmt
			if at(fmt) == '(' {
				var keystart int
				var keylen int
				pcount := 1

				if dict.IsNULL() {
					PyErr_Format(ts, PyExc_TypeError,
						"format requires a mapping, not %T",
						args)
					goto error
				}
				fmt++
				fmtcnt--
				keystart = fmt
				/* Skip over balanced parentheses */
				for pcount > 0 {
					fmtcnt--
					if fmtcnt < 0 {
						break
					}
					if at(fmt) == ')' {
						pcount--
					} else if at(fmt) == '(' {
						pcount++
					}
					fmt++
				}
				keylen = fmt - keystart - 1
				if fmtcnt < 0 || pcount > 0 {
					PyErr_Format(ts, PyExc_ValueError,
						"stray %% or incomplete format key "+
							"at position %zd",
						fmtstart-1)
					goto error
				}
				key = bytesCopy(format[keystart : keystart+keylen])
				if key.IsNULL() {
					goto error
				}
				args = PyObject_GetItem(ts, dict, key)
				if args.IsNULL() {
					goto error
				}
				arglen = -3
				argidx = -4
			} else {
				if arglen < -1 {
					PyErr_Format(ts, PyExc_ValueError,
						"format requires a parenthesised mapping key "+
							"at position %zd",
						fmtstart-1)
					goto error
				}
			}

			/* Parse flags. Example: "%+i" => flags=F_SIGN. */
			for {
				fmtcnt--
				if fmtcnt < 0 {
					break
				}
				c = int(int8(at(fmt)))
				fmt++
				switch c {
				case '-':
					flags |= F_LJUST
					continue
				case '+':
					flags |= F_SIGN
					continue
				case ' ':
					flags |= F_BLANK
					continue
				case '#':
					flags |= F_ALT
					continue
				case '0':
					flags |= F_ZERO
					continue
				}
				break
			}

			/* Parse width. Example: "%10s" => width=10 */
			if c == '*' {
				if arglen < -1 {
					PyErr_Format(ts, PyExc_ValueError,
						"* cannot be used with a parenthesised mapping key "+
							"at position %zd",
						fmtstart-1)
					goto error
				}
				v = getnextarg(ts, args, arglen, &argidx, 0)
				if v.IsNULL() {
					goto error
				}
				if !PyLong_Check(v) {
					bytesFormatError(ts, PyExc_TypeError, key, argidx,
						"* requires int, not %T", v)
					goto error
				}
				width = PyLong_AsSsize_t(ts, v)
				if width == -1 && PyErr_Occurred(ts) != nil {
					if PyErr_ExceptionMatches(ts, PyExc_OverflowError) {
						bytesFormatError(ts, PyExc_OverflowError, key, argidx,
							"too big for width%s", "")
					}
					goto error
				}
				if width < 0 {
					if width == math.MinInt {
						bytesFormatError(ts, PyExc_OverflowError, key, argidx,
							"too big for width%s", "")
						goto error
					}
					flags |= F_LJUST
					width = -width
				}
				fmtcnt--
				if fmtcnt >= 0 {
					c = int(int8(at(fmt)))
					fmt++
				}
			} else if c >= 0 && Py_ISDIGIT(byte(c)) {
				width = c - '0'
				for {
					fmtcnt--
					if fmtcnt < 0 {
						break
					}
					c = int(at(fmt)) // Py_CHARMASK(*fmt++)
					fmt++
					if !Py_ISDIGIT(byte(c)) {
						break
					}
					if width > (maxSsize-(c-'0'))/10 {
						PyErr_Format(ts, PyExc_ValueError,
							"width too big at position %zd",
							fmtstart-1)
						goto error
					}
					width = width*10 + (c - '0')
				}
			}

			/* Parse precision. Example: "%.3f" => prec=3 */
			if c == '.' {
				prec = 0
				fmtcnt--
				if fmtcnt >= 0 {
					c = int(int8(at(fmt)))
					fmt++
				}
				if c == '*' {
					if arglen < -1 {
						PyErr_Format(ts, PyExc_ValueError,
							"* cannot be used with a parenthesised mapping key "+
								"at position %zd",
							fmtstart-1)
						goto error
					}
					v = getnextarg(ts, args, arglen, &argidx, 0)
					if v.IsNULL() {
						goto error
					}
					if !PyLong_Check(v) {
						bytesFormatError(ts, PyExc_TypeError, key, argidx,
							"* requires int, not %T", v)
						goto error
					}
					prec = PyLong_AsInt(ts, v)
					if prec == -1 && PyErr_Occurred(ts) != nil {
						if PyErr_ExceptionMatches(ts, PyExc_OverflowError) {
							bytesFormatError(ts, PyExc_OverflowError, key, argidx,
								"too big for precision%s", "")
						}
						goto error
					}
					if prec < 0 {
						prec = 0
					}
					fmtcnt--
					if fmtcnt >= 0 {
						c = int(int8(at(fmt)))
						fmt++
					}
				} else if c >= 0 && Py_ISDIGIT(byte(c)) {
					prec = c - '0'
					for {
						fmtcnt--
						if fmtcnt < 0 {
							break
						}
						c = int(at(fmt)) // Py_CHARMASK(*fmt++)
						fmt++
						if !Py_ISDIGIT(byte(c)) {
							break
						}
						if prec > (math.MaxInt32-(c-'0'))/10 {
							PyErr_Format(ts, PyExc_ValueError,
								"precision too big at position %zd",
								fmtstart-1)
							goto error
						}
						prec = prec*10 + (c - '0')
					}
				}
			} /* prec */
			if fmtcnt >= 0 {
				if c == 'h' || c == 'l' || c == 'L' {
					fmtcnt--
					if fmtcnt >= 0 {
						c = int(int8(at(fmt)))
						fmt++
					}
				}
			}
			if fmtcnt < 0 {
				PyErr_Format(ts, PyExc_ValueError,
					"stray %% at position %zd",
					fmtstart-1)
				goto error
			}
			v = getnextarg(ts, args, arglen, &argidx, 1)
			if v.IsNULL() {
				goto error
			}

			if fmtcnt == 0 {
				/* last write: disable writer overallocation */
				writer.overallocate = 0
			}

			sign = 0
			fill = ' '
			switch c {
			case 'r', 'a':
				// %r is only for 2/3 code; 3 only code should use %a
				temp = PyObject_ASCII(ts, v)
				if temp.IsNULL() {
					goto error
				}
				pbuf = asStr(temp).data // PyUnicode_1BYTE_DATA of an ASCII str
				length = PyUnicode_GET_LENGTH(asStr(temp))
				if prec >= 0 && length > prec {
					length = prec
				}

			case 's', 'b':
				// %s is only for 2/3 code; 3 only code should use %b
				temp = bytes_format_obj(ts, v, argidx, key, &pbuf)
				if temp.IsNULL() {
					goto error
				}
				length = len(pbuf)
				if prec >= 0 && length > prec {
					length = prec
				}

			case 'i', 'd', 'u', 'o', 'x', 'X':
				if PyLong_CheckExact(v) &&
					width == -1 && prec == -1 &&
					flags&(F_SIGN|F_BLANK) == 0 &&
					c != 'X' {
					/* Fast path */
					alternate := flags & F_ALT
					var base int

					switch c {
					default:
						panic("unreachable") // Py_UNREACHABLE()
					case 'd', 'i', 'u':
						base = 10
					case 'o':
						base = 8
					case 'x', 'X':
						base = 16
					}

					/* Fast path */
					writer.min_size -= 2 /* size preallocated for "%d" */
					if v.isSmallInt() && alternate == 0 {
						var buf [24]byte
						res = _PyBytesWriter_WriteBytes(ts, &writer, res, strconv.AppendInt(buf[:0], v.smallInt(), base))
						if res < 0 {
							goto error
						}
						continue
					}
					// orochi: _PyLong_FormatBytesWriter of longobject_format.go
					// gives the digits, which go to the writer as C's does
					// (_PyBytesWriter_Prepare of their length, then the
					// copy).
					digits := _PyLong_FormatBytesWriter(ts, nil, v, base, alternate != 0)
					if digits == nil {
						goto error
					}
					res = _PyBytesWriter_WriteBytes(ts, &writer, res, digits)
					if res < 0 {
						goto error
					}
					continue
				}

				temp = formatlong(ts, v, argidx, key, flags, prec, byte(c))
				if temp.IsNULL() {
					goto error
				}
				pbuf = asStr(temp).data // PyUnicode_1BYTE_DATA of an ASCII str
				length = PyUnicode_GET_LENGTH(asStr(temp))
				sign = 1
				if flags&F_ZERO != 0 {
					fill = '0'
				}

			case 'e', 'E', 'f', 'F', 'g', 'G':
				if width == -1 && prec == -1 &&
					flags&(F_SIGN|F_BLANK) == 0 {
					/* Fast path */
					writer.min_size -= 2 /* size preallocated for "%f" */
					res = bytes_formatfloat(ts, v, argidx, key, flags, prec, byte(c), nil, &writer, res)
					if res < 0 {
						goto error
					}
					continue
				}

				if bytes_formatfloat(ts, v, argidx, key, flags, prec, byte(c), &temp, nil, res) < 0 {
					goto error
				}
				pbuf = PyBytes_AS_STRING(temp)
				length = PyBytes_GET_SIZE(temp)
				sign = 1
				if flags&F_ZERO != 0 {
					fill = '0'
				}

			case 'c':
				length = byte_converter(ts, v, argidx, key, &onechar)
				if length == 0 {
					goto error
				}
				if width == -1 {
					/* Fast path */
					_PyBytesWriter_AsString(&writer)[res] = onechar
					res++
					continue
				}
				pbuf = string([]byte{onechar}) // C's pbuf = &onechar

			default:
				if Py_ISALPHA(byte(c)) && c >= 0 {
					PyErr_Format(ts, PyExc_ValueError,
						"unsupported format %%%c at position %zd",
						c, fmtstart-1)
				} else if c == '\'' {
					PyErr_Format(ts, PyExc_ValueError,
						"stray %% at position %zd or unexpected "+
							"format character \"'\" "+
							"at position %zd",
						fmtstart-1,
						fmt-1)
				} else if c >= 32 && c < 127 {
					PyErr_Format(ts, PyExc_ValueError,
						"stray %% at position %zd or unexpected "+
							"format character '%c' "+
							"at position %zd",
						fmtstart-1,
						c, fmt-1)
				} else {
					PyErr_Format(ts, PyExc_ValueError,
						"stray %% at position %zd or unexpected "+
							"format character with code 0x%02x "+
							"at position %zd",
						fmtstart-1,
						c&0xff, // Py_CHARMASK(c)
						fmt-1)
				}
				goto error
			}

			if sign != 0 {
				if pbuf[0] == '-' || pbuf[0] == '+' {
					sign = int(pbuf[0])
					pbuf = pbuf[1:]
					length--
				} else if flags&F_SIGN != 0 {
					sign = '+'
				} else if flags&F_BLANK != 0 {
					sign = ' '
				} else {
					sign = 0
				}
			}
			if width < length {
				width = length
			}

			alloc = width
			if sign != 0 && length == width {
				alloc++
			}
			/* 2: size preallocated for %s */
			if alloc > 2 {
				res = _PyBytesWriter_Prepare(ts, &writer, res, alloc-2)
				if res < 0 {
					goto error
				}
			}
			{
				buf := _PyBytesWriter_AsString(&writer)

				/* Write the sign if needed */
				if sign != 0 {
					if fill != ' ' {
						buf[res] = byte(sign)
						res++
					}
					if width > length {
						width--
					}
				}

				/* Write the numeric prefix for "x", "X" and "o" formats
				   if the alternate form is used.
				   For example, write "0x" for the "%#x" format. */
				if flags&F_ALT != 0 && (c == 'o' || c == 'x' || c == 'X') {
					if fill != ' ' {
						buf[res] = pbuf[0]
						buf[res+1] = pbuf[1]
						res += 2
						pbuf = pbuf[2:]
					}
					width -= 2
					if width < 0 {
						width = 0
					}
					length -= 2
				}

				/* Pad left with the fill character if needed */
				if width > length && flags&F_LJUST == 0 {
					for i := range width - length {
						buf[res+i] = fill
					}
					res += (width - length)
					width = length
				}

				/* If padding with spaces: write sign if needed and/or numeric
				   prefix if the alternate form is used */
				if fill == ' ' {
					if sign != 0 {
						buf[res] = byte(sign)
						res++
					}
					if flags&F_ALT != 0 && (c == 'o' || c == 'x' || c == 'X') {
						buf[res] = pbuf[0]
						buf[res+1] = pbuf[1]
						res += 2
						pbuf = pbuf[2:]
					}
				}

				/* Copy bytes */
				copy(buf[res:res+length], pbuf[:length])
				res += length

				/* Pad right with the fill character if needed */
				if width > length {
					for i := range width - length {
						buf[res+i] = ' '
					}
					res += (width - length)
				}
			}

			if !dict.IsNULL() && (argidx < arglen) {
				PyErr_SetString(ts, PyExc_TypeError,
					"not all arguments converted during bytes formatting")
				goto error
			}
		} /* '%' */
	} /* until end */

	if argidx < arglen && dict.IsNULL() {
		required := argidx
		got := arglen
		if arglen < 0 {
			required = 0
			got = 1
		}
		PyErr_Format(ts, PyExc_TypeError,
			"not all arguments converted during bytes formatting "+
				"(required %zd, got %zd)",
			required, got)
		goto error
	}

	return _PyBytesWriter_Finish(ts, &writer, res)

error:
	_PyBytesWriter_Dealloc(&writer)
	return NULL
}

/* Unescape a backslash-escaped string. */

// _PyBytes_DecodeEscape2 returns the bytes that the escape sequences of s
// stand for, as in a bytes literal; errors (NULL is "strict") says what
// to do with an invalid \x escape. It stores in *first_invalid_escape_char
// the value of the first escape that is not valid in a bytes literal and
// in *first_invalid_escape_ptr its offset in s, or -1 and -1 (C's NULL)
// when there is none.
func _PyBytes_DecodeEscape2(ts *ThreadState, s string,
	errors cstring,
	first_invalid_escape_char *int,
	first_invalid_escape_ptr *int) Value {
	var c int
	var p int
	var end int
	var writer _PyBytesWriter
	length := len(s)
	si := 0 // orochi: C's pointer s is the offset si into s

	_PyBytesWriter_Init(&writer)

	p = _PyBytesWriter_Alloc(ts, &writer, length)
	if p < 0 {
		return NULL
	}
	writer.overallocate = 1

	*first_invalid_escape_char = -1
	*first_invalid_escape_ptr = -1

	end = length
	for si < end {
		if s[si] != '\\' {
			_PyBytesWriter_AsString(&writer)[p] = s[si]
			p++
			si++
			continue
		}

		si++
		if si == end {
			PyErr_SetString(ts, PyExc_ValueError,
				"Trailing \\ in string")
			goto failed
		}

		{
			buf := _PyBytesWriter_AsString(&writer)
			ch := s[si]
			si++
			switch ch {
			/* XXX This assumes ASCII! */
			case '\n':
			case '\\':
				buf[p] = '\\'
				p++
			case '\'':
				buf[p] = '\''
				p++
			case '"':
				buf[p] = '"'
				p++
			case 'b':
				buf[p] = '\b'
				p++
			case 'f':
				buf[p] = '\014' /* FF */
				p++
			case 't':
				buf[p] = '\t'
				p++
			case 'n':
				buf[p] = '\n'
				p++
			case 'r':
				buf[p] = '\r'
				p++
			case 'v':
				buf[p] = '\013' /* VT */
				p++
			case 'a':
				buf[p] = '\007' /* BEL, not classic C */
				p++
			case '0', '1', '2', '3', '4', '5', '6', '7':
				c = int(s[si-1] - '0')
				if si < end && '0' <= s[si] && s[si] <= '7' {
					c = (c << 3) + int(s[si]-'0')
					si++
					if si < end && '0' <= s[si] && s[si] <= '7' {
						c = (c << 3) + int(s[si]-'0')
						si++
					}
				}
				if c > 0377 {
					if *first_invalid_escape_char == -1 {
						*first_invalid_escape_char = c
						/* Back up 3 chars, since we've already incremented s. */
						*first_invalid_escape_ptr = si - 3
					}
				}
				buf[p] = byte(c)
				p++
			case 'x':
				if si+1 < end {
					var digit1, digit2 int
					digit1 = int(_PyLong_DigitValue[s[si]])
					digit2 = int(_PyLong_DigitValue[s[si+1]])
					if digit1 < 16 && digit2 < 16 {
						buf[p] = byte((digit1 << 4) + digit2)
						p++
						si += 2
						break
					}
				}
				/* invalid hexadecimal digits */

				if errors.isNULL() || errors.s == "strict" {
					PyErr_Format(ts, PyExc_ValueError,
						"invalid \\x escape at position %zd",
						si-2)
					goto failed
				}
				if errors.s == "replace" {
					buf[p] = '?'
					p++
				} else if errors.s == "ignore" {
					/* do nothing */
				} else {
					PyErr_Format(ts, PyExc_ValueError,
						"decoding error; unknown "+
							"error handling code: %.400s",
						errors.s)
					goto failed
				}
				/* skip \x */
				if si < end && Py_ISXDIGIT(s[si]) {
					si++ /* and a hexdigit */
				}

			default:
				if *first_invalid_escape_char == -1 {
					*first_invalid_escape_char = int(s[si-1])
					/* Back up one char, since we've already incremented s. */
					*first_invalid_escape_ptr = si - 1
				}
				buf[p] = '\\'
				p++
				si--
			}
		}
	}

	return _PyBytesWriter_Finish(ts, &writer, p)

failed:
	_PyBytesWriter_Dealloc(&writer)
	return NULL
}

// PyBytes_DecodeEscape is _PyBytes_DecodeEscape2 warning with a
// DeprecationWarning about the first invalid escape sequence. unicode and
// recode_encoding are not used.
func PyBytes_DecodeEscape(ts *ThreadState, s string,
	errors cstring,
	unicode int,
	recode_encoding cstring) Value {
	var first_invalid_escape_char int
	var first_invalid_escape_ptr int
	result := _PyBytes_DecodeEscape2(ts, s, errors,
		&first_invalid_escape_char,
		&first_invalid_escape_ptr)
	if result.IsNULL() {
		return NULL
	}
	if first_invalid_escape_char != -1 {
		if first_invalid_escape_char > 0xff {
			if PyErr_WarnFormat(ts, PyExc_DeprecationWarning, 1,
				"b\"\\%o\" is an invalid octal escape sequence. "+
					"Such sequences will not work in the future. ",
				first_invalid_escape_char) < 0 {
				return NULL
			}
		} else {
			if PyErr_WarnFormat(ts, PyExc_DeprecationWarning, 1,
				"b\"\\%c\" is an invalid escape sequence. "+
					"Such sequences will not work in the future. ",
				first_invalid_escape_char) < 0 {
				return NULL
			}
		}
	}
	return result
}

/* -------------------------------------------------------------------- */
/* object api */

// PyBytes_Size returns the length of the bytes object op, or -1 with
// TypeError for another object.
func PyBytes_Size(ts *ThreadState, op Value) int {
	if !PyBytes_Check(op) {
		PyErr_Format(ts, PyExc_TypeError,
			"expected bytes, %.200s found", Py_TYPE(op).TpName)
		return -1
	}
	return len(asBytes(op).obSval)
}

// PyBytes_AsString returns the bytes of the bytes object op, or false
// with TypeError for another object. orochi: C returns a pointer to them
// (NULL on error).
func PyBytes_AsString(ts *ThreadState, op Value) (string, bool) {
	if !PyBytes_Check(op) {
		PyErr_Format(ts, PyExc_TypeError,
			"expected bytes, %.200s found", Py_TYPE(op).TpName)
		return "", false
	}
	return asBytes(op).obSval, true
}

// PyBytes_AsStringAndSize stores the bytes of the bytes object obj in *s
// and their length in *len; with len nil, it raises ValueError when the
// bytes hold a NUL. It returns 0, or -1 with an exception set.
func PyBytes_AsStringAndSize(ts *ThreadState, obj Value,
	s *string,
	len *int) int {
	if s == nil {
		PyErr_BadInternalCall(ts)
		return -1
	}

	if !PyBytes_Check(obj) {
		PyErr_Format(ts, PyExc_TypeError,
			"expected bytes, %.200s found", Py_TYPE(obj).TpName)
		return -1
	}

	*s = PyBytes_AS_STRING(obj)
	if len != nil {
		*len = PyBytes_GET_SIZE(obj)
	} else if strings.IndexByte(*s, 0) >= 0 { // strlen(*s) != PyBytes_GET_SIZE(obj)
		PyErr_SetString(ts, PyExc_ValueError,
			"embedded null byte")
		return -1
	}
	return 0
}

/* -------------------------------------------------------------------- */
/* Methods */

// The stringlib instance of bytes (C's STRINGLIB_GET_EMPTY,
// stringlib/stringdefs.h and STRINGLIB_MUTABLE 0, then the stringlib
// headers) is bytesStringlib in bytes_methods.go.

// _PyBytes_Find returns offset plus the index of the first needle in
// haystack, or -1. orochi: the lengths of the C arguments are those of
// the slices.
func _PyBytes_Find(haystack []byte, needle []byte, offset int) int {
	len_haystack := len(haystack)
	len_needle := len(needle)
	// Extra checks because stringlib_find accesses haystack[len_haystack].
	if len_needle == 0 {
		return offset
	}
	if len_needle > len_haystack {
		return -1
	}
	res := ucslib_find(haystack[:len_haystack-1], needle, offset)
	if res == -1 {
		last_align := len_haystack - len_needle
		if string(haystack[last_align:]) == string(needle) {
			return offset + last_align
		}
	}
	return res
}

// _PyBytes_ReverseFind returns offset plus the index of the last needle in
// haystack, or -1.
func _PyBytes_ReverseFind(haystack []byte, needle []byte, offset int) int {
	return ucslib_rfind(haystack, needle, offset)
}

// PyBytes_Repr returns the repr of the bytes object obj; with smartquotes
// it uses double quotes when the bytes contain single quotes but no double
// quotes.
func PyBytes_Repr(ts *ThreadState, obj Value, smartquotes int) Value {
	op := asBytes(obj)
	return _Py_bytes_repr(ts, op.obSval, len(op.obSval), smartquotes, "bytes")
}

// _Py_bytes_repr is the shared bytes representation of CPython 3.15's
// bytesobject.c. classname is for the overflow error.
func _Py_bytes_repr[S ~string | ~[]byte](ts *ThreadState, data S, length int, smartquotes int, classname string) Value {
	var i int
	var newsize, squotes, dquotes int
	var v *StrObject
	var quote byte
	var p []byte
	var pi int

	/* Compute size of output string */
	squotes, dquotes = 0, 0
	newsize = 3 /* b'' */
	for i = 0; i < length; i++ {
		incr := 1
		switch data[i] {
		case '\'':
			squotes++
		case '"':
			dquotes++
		case '\\', '\t', '\n', '\r':
			incr = 2 /* \C */
		default:
			if data[i] < ' ' || data[i] >= 0x7f {
				incr = 4 /* \xHH */
			}
		}
		if newsize > maxSsize-incr {
			goto overflow
		}
		newsize += incr
	}
	quote = '\''
	if smartquotes != 0 && squotes != 0 && dquotes == 0 {
		quote = '"'
	}
	if squotes != 0 && quote == '\'' {
		if newsize > maxSsize-squotes {
			goto overflow
		}
		newsize += squotes
	}

	v = PyUnicode_New(ts, newsize, 127)
	if v == nil {
		return NULL
	}
	p = PyUnicode_1BYTE_DATA(v)

	p[pi], p[pi+1] = 'b', quote
	pi += 2
	for i = 0; i < length; i++ {
		c := data[i]
		if c == quote || c == '\\' {
			p[pi], p[pi+1] = '\\', c
			pi += 2
		} else if c == '\t' {
			p[pi], p[pi+1] = '\\', 't'
			pi += 2
		} else if c == '\n' {
			p[pi], p[pi+1] = '\\', 'n'
			pi += 2
		} else if c == '\r' {
			p[pi], p[pi+1] = '\\', 'r'
			pi += 2
		} else if c < ' ' || c >= 0x7f {
			p[pi] = '\\'
			p[pi+1] = 'x'
			p[pi+2] = Py_hexdigits[(c&0xf0)>>4]
			p[pi+3] = Py_hexdigits[c&0xf]
			pi += 4
		} else {
			p[pi] = c
			pi++
		}
	}
	p[pi] = quote
	return v.value()

overflow:
	PyErr_Format(ts, PyExc_OverflowError,
		"%s object is too large to make repr", classname)
	return NULL
}

func bytes_repr(ts *ThreadState, op Value) Value {
	return PyBytes_Repr(ts, op, 1)
}

func bytes_str(ts *ThreadState, op Value) Value {
	if _Py_GetConfig(ts).BytesWarning != 0 {
		if PyErr_WarnEx(ts, PyExc_BytesWarning,
			"str() on a bytes instance", 1) != 0 {
			return NULL
		}
	}
	return bytes_repr(ts, op)
}

func bytes_length(ts *ThreadState, self Value) int {
	a := asBytes(self)
	return len(a.obSval)
}

/* This is also used by PyBytes_Concat() */
func bytes_concat(ts *ThreadState, a, b Value) Value {
	var result Value

	// The exact immutable and mutable byte arrays expose contiguous memory
	// without a Py_buffer. Taking it directly keeps the common concatenation
	// from allocating the two buffer structs that PyObject_GetBuffer makes
	// escape; other exporters take the full protocol below.
	if PyBytes_CheckExact(a) && PyBytes_CheckExact(b) {
		as := PyBytes_AS_STRING(a)
		bs := PyBytes_AS_STRING(b)
		if len(as) == 0 {
			return b
		}
		if len(bs) == 0 {
			return a
		}
		if len(as) > maxSsize-len(bs) {
			return PyErr_NoMemory(ts)
		}
		size := len(as) + len(bs)
		if allocTooLarge(PyBytesObject_SIZE + size) {
			return PyErr_NoMemory(ts)
		}
		op := newBytesAlloc(size)
		out := unsafe.Slice(unsafe.StringData(op.obSval), size)
		copy(out, as)
		copy(out[len(as):], bs)
		return valueOf(op)
	}
	// Only the exact types: a subclass of either may define __buffer__
	// (PEP 688), whose buffer the full protocol below uses in place of
	// the object's own bytes.
	if PyBytes_CheckExact(a) && PyByteArray_CheckExact(b) {
		as := PyBytes_AS_STRING(a)
		bb := PyByteArray_AS_STRING(b)
		if len(bb) == 0 {
			return a
		}
		if len(as) > maxSsize-len(bb) {
			return PyErr_NoMemory(ts)
		}
		result = PyBytes_FromStringAndSizeNULL(ts, len(as)+len(bb))
		if !result.IsNULL() {
			out := bytesData(result)
			copy(out, as)
			copy(out[len(as):], bb)
		}
		return result
	}

	return bytes_concat_slow(ts, a, b)
}

func bytes_concat_slow(ts *ThreadState, a, b Value) Value {
	var va, vb Py_buffer
	var result Value

	va.Len = -1
	vb.Len = -1
	if getSimpleBuffer(ts, a, &va) != 0 ||
		getSimpleBuffer(ts, b, &vb) != 0 {
		PyErr_Format(ts, PyExc_TypeError, "can't concat %.100s to %.100s",
			Py_TYPE(b).TpName, Py_TYPE(a).TpName)
		goto done
	}

	/* Optimize end cases */
	if va.Len == 0 && PyBytes_CheckExact(b) {
		result = b
		goto done
	}
	if vb.Len == 0 && PyBytes_CheckExact(a) {
		result = a
		goto done
	}

	if va.Len > maxSsize-vb.Len {
		PyErr_NoMemory(ts)
		goto done
	}

	result = PyBytes_FromStringAndSizeNULL(ts, va.Len+vb.Len)
	if !result.IsNULL() {
		copy(bytesData(result), va.Buf[:va.Len])
		copy(bytesData(result)[va.Len:], vb.Buf[:vb.Len])
	}

done:
	if va.Len != -1 {
		releaseSimpleBuffer(ts, &va)
	}
	if vb.Len != -1 {
		releaseSimpleBuffer(ts, &vb)
	}
	return result
}

func bytes_repeat(ts *ThreadState, self Value, n int) Value {
	a := asBytes(self)
	if n < 0 {
		n = 0
	}
	/* watch out for overflows:  the size can overflow int,
	 * and the # of bytes needed can overflow size_t
	 */
	if n > 0 && len(a.obSval) > maxSsize/n {
		PyErr_SetString(ts, PyExc_OverflowError,
			"repeated bytes are too long")
		return NULL
	}
	size := len(a.obSval) * n
	if size == len(a.obSval) && PyBytes_CheckExact(self) {
		return self
	}
	nbytes := uint(size)
	if nbytes+PyBytesObject_SIZE <= nbytes {
		PyErr_SetString(ts, PyExc_OverflowError,
			"repeated bytes are too long")
		return NULL
	}
	// orochi: PyObject_Malloc fails past allocTooLarge; the object is
	// always a new one, an empty one too.
	if allocTooLarge(PyBytesObject_SIZE + size) {
		return PyErr_NoMemory(ts)
	}
	op := newBytesAlloc(size)
	b := unsafe.Slice(unsafe.StringData(op.obSval), size)
	if len(a.obSval) != 1 || a.obSval[0] != 0 { // new memory is 0
		_PyBytes_Repeat(b, size, a.obSval, len(a.obSval))
	}

	return valueOf(op)
}

func bytes_contains(ts *ThreadState, self, arg Value) int {
	return _Py_bytes_contains(ts, ucsSlice[uint8](PyBytes_AS_STRING(self)), arg)
}

func bytes_item(ts *ThreadState, self Value, i int) Value {
	a := asBytes(self)
	if i < 0 || i >= len(a.obSval) {
		PyErr_SetString(ts, PyExc_IndexError, "index out of range")
		return NULL
	}
	return _PyLong_FromUnsignedChar(a.obSval[i])
}

// _PyLong_FromUnsignedChar returns the small int i.
func _PyLong_FromUnsignedChar(i byte) Value { return MakeInt(int64(i)) }

func bytes_compare_eq(a, b *PyBytesObject) int {
	var cmp int
	var length int

	length = len(a.obSval)
	if len(b.obSval) != length {
		return 0
	}

	// orochi: C compares the first bytes before the memcmp, reading the
	// NUL that ends an empty object; two empty objects are equal either
	// way.
	if length > 0 && a.obSval[0] != b.obSval[0] {
		return 0
	}

	cmp = strings.Compare(a.obSval, b.obSval)
	return b2i(cmp == 0)
}

func bytes_richcompare(ts *ThreadState, aa, bb Value, op int) Value {
	/* Make sure both arguments are strings. */
	if !(PyBytes_Check(aa) && PyBytes_Check(bb)) {
		if _Py_GetConfig(ts).BytesWarning != 0 && (op == Py_EQ || op == Py_NE) {
			if PyUnicode_Check(aa) || PyUnicode_Check(bb) {
				if PyErr_WarnEx(ts, PyExc_BytesWarning,
					"Comparison between bytes and string", 1) != 0 {
					return NULL
				}
			}
			if PyLong_Check(aa) || PyLong_Check(bb) {
				if PyErr_WarnEx(ts, PyExc_BytesWarning,
					"Comparison between bytes and int", 1) != 0 {
					return NULL
				}
			}
		}
		return Py_NotImplemented
	}

	a := asBytes(aa)
	b := asBytes(bb)
	if a == b {
		switch op {
		case Py_EQ, Py_LE, Py_GE:
			/* a byte string is equal to itself */
			return Py_True
		case Py_NE, Py_LT, Py_GT:
			return Py_False
		default:
			PyErr_BadArgument(ts)
			return NULL
		}
	} else if op == Py_EQ || op == Py_NE {
		eq := bytes_compare_eq(a, b)
		if op == Py_NE {
			eq ^= 1
		}
		return PyBool_FromLong(eq != 0)
	} else {
		len_a := len(a.obSval)
		len_b := len(b.obSval)
		min_len := min(len_a, len_b)
		var c int
		if min_len > 0 {
			c = int(a.obSval[0]) - int(b.obSval[0])
			if c == 0 {
				c = strings.Compare(a.obSval[:min_len], b.obSval[:min_len])
			}
		} else {
			c = 0
		}
		if c != 0 {
			return Py_RETURN_RICHCOMPARE(c, 0, op)
		}
		return Py_RETURN_RICHCOMPARE(len_a, len_b, op)
	}
}

func bytes_hash(ts *ThreadState, self Value) Py_hash_t {
	a := asBytes(self)
	hash := get_ob_shash(a)
	if hash == -1 {
		/* Can't fail */
		hash = Py_HashBuffer(&_Py_HashSecret, a.obSval)
		set_ob_shash(a, hash)
	}
	return hash
}

// bytes_slice returns the n bytes of op from start on, which are in range.
func bytes_slice(op Value, start, n int) Value {
	if n <= 0 {
		return bytes_get_empty() // Py_GetConstant(Py_CONSTANT_EMPTY_BYTES)
	}
	if n == PyBytes_GET_SIZE(op) && PyBytes_CheckExact(op) {
		return op
	}
	return bytesCopy(PyBytes_AS_STRING(op)[start : start+n])
}

func bytes_subscript(ts *ThreadState, op Value, item Value) Value {
	self := asBytes(op)
	if _PyIndex_Check(item) {
		i := PyNumber_AsSsize_t(ts, item, PyExc_IndexError)
		if i == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		if i < 0 {
			i += PyBytes_GET_SIZE(op)
		}
		if i < 0 || i >= PyBytes_GET_SIZE(op) {
			PyErr_SetString(ts, PyExc_IndexError,
				"index out of range")
			return NULL
		}
		return _PyLong_FromUnsignedChar(self.obSval[i])
	} else if PySlice_Check(item) {
		var start, stop, step, slicelength, i int
		var cur int
		var source_buf string
		var result_buf []byte
		var result Value

		if PySlice_Unpack(ts, item, &start, &stop, &step) < 0 {
			return NULL
		}
		slicelength = PySlice_AdjustIndices(PyBytes_GET_SIZE(op), &start,
			&stop, step)

		if slicelength <= 0 || step == 1 {
			return bytes_slice(op, start, slicelength)
		} else {
			source_buf = PyBytes_AS_STRING(op)
			result = PyBytes_FromStringAndSizeNULL(ts, slicelength)
			if result.IsNULL() {
				return NULL
			}

			result_buf = bytesData(result)
			for cur, i = start, 0; i < slicelength; cur, i = cur+step, i+1 {
				result_buf[i] = source_buf[cur]
			}

			return result
		}
	} else {
		PyErr_Format(ts, PyExc_TypeError,
			"byte indices must be integers or slices, not %.200s",
			Py_TYPE(item).TpName)
		return NULL
	}
}

func bytes_buffer_getbuffer(ts *ThreadState, op Value, view *Py_buffer, flags int) int {
	self := asBytes(op)
	return PyBuffer_FillInfo(ts, view, op, unsafe.Slice(unsafe.StringData(self.obSval), len(self.obSval)),
		1, flags)
}

const bytes___bytes____doc__ = "__bytes__($self, /)\n" +
	"--\n" +
	"\n" +
	"Convert this value to exact type bytes."

func bytes___bytes__(ts *ThreadState, self Value) Value {
	return bytes___bytes___impl(ts, self)
}

func bytes___bytes___impl(ts *ThreadState, self Value) Value {
	if PyBytes_CheckExact(self) {
		return self
	} else {
		return bytesCopy(asBytes(self).obSval)
	}
}

// orochi: C's static do_xstrip, do_strip and do_argstrip, renamed with a
// bytes_ prefix, as str has its own; LEFTSTRIP, RIGHTSTRIP and BOTHSTRIP
// are those of unicode_methods.go (the same values).

const bytes_split__doc__ = "split($self, /, sep=None, maxsplit=-1)\n" +
	"--\n" +
	"\n" +
	"Return a list of the sections in the bytes, using sep as the delimiter.\n" +
	"\n" +
	"  sep\n" +
	"    The delimiter according which to split the bytes.\n" +
	"    None (the default value) means split on ASCII whitespace\n" +
	"    characters (space, tab, return, newline, formfeed, vertical tab).\n" +
	"  maxsplit\n" +
	"    Maximum number of splits to do.\n" +
	"    -1 (the default value) means no limit."

var bytes_split_parser = _PyArg_Parser{keywords: []string{"sep", "maxsplit"}, fname: "split"}

func bytes_split(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	return bytes_split_args(ts, self, args, kwnames, &bytes_split_parser, bytes_split_impl)
}

// bytes_split_args is the Argument Clinic code of bytes.split and
// bytes.rsplit (orochi: C has a generated copy for each, which differ in
// the parser and the impl).
func bytes_split_args(ts *ThreadState, self Value, args []Value, kwnames *TupleObject,
	_parser *_PyArg_Parser, impl func(ts *ThreadState, self, sep Value, maxsplit int) Value) Value {
	var return_value Value
	var argsbuf [2]Value
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	noptargs := len(args) - 0
	sep := Py_None
	maxsplit := -1

	if kwnames == nil && nargs <= 1 {
		// orochi: the usual calls, without the parser.
		if nargs == 1 {
			sep = args[0]
		}
		return impl(ts, self, sep, maxsplit)
	}

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, _parser,
		/*minpos*/ 0 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[0].IsNULL() {
		sep = args[0]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args[1])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		maxsplit = ival
	}
skip_optional_pos:
	return_value = impl(ts, self, sep, maxsplit)

exit:
	return return_value
}

func bytes_split_impl(ts *ThreadState, self Value, sep Value, maxsplit int) Value {
	s := ucsSlice[uint8](PyBytes_AS_STRING(self))

	if maxsplit < 0 {
		maxsplit = maxSsize
	}
	if Is(sep, Py_None) {
		return stringlib_split_whitespace[bytesStringlib](ts, self, s, maxsplit)
	}
	if PyBytes_CheckExact(sep) { // orochi: without a view, which is an allocation
		if sub := PyBytes_AS_STRING(sep); len(sub) == 1 {
			return bytesSplitChar(ts, self, s, sub[0], maxsplit)
		}
		return stringlib_split[bytesStringlib](ts, self, s, ucsSlice[uint8](PyBytes_AS_STRING(sep)), maxsplit)
	}
	var vsub Py_buffer
	var list Value
	if getSimpleBuffer(ts, sep, &vsub) != 0 {
		return NULL
	}

	list = stringlib_split[bytesStringlib](ts, self, s, vsub.Buf[:vsub.Len], maxsplit)
	releaseSimpleBuffer(ts, &vsub)
	return list
}

// bytesSplitChar is stringlib_split_char[bytesStringlib], whose pieces are
// made without a call through the dictionary of the generic function.
func bytesSplitChar(ts *ThreadState, self Value, s []byte, ch byte, maxcount int) Value {
	list := PyList_New(PREALLOC_SIZE(maxcount))
	count := 0
	for {
		n := -1
		if count < maxcount {
			n = bytes.IndexByte(s, ch)
		}
		var sub Value
		switch {
		case n >= 0:
			sub = bytesCopy(s[:n])
		case count == 0 && PyBytes_CheckExact(self):
			sub = self
		default:
			sub = bytesCopy(s)
		}
		if count < MAX_PREALLOC {
			PyList_SET_ITEM(list, count, sub)
		} else if PyList_Append(ts, list.value(), sub) != 0 {
			return NULL
		}
		count++
		if n < 0 {
			break
		}
		s = s[n+1:]
	}
	FIX_PREALLOC_SIZE(list, count)
	return list.value()
}

const bytes_partition__doc__ = "partition($self, sep, /)\n" +
	"--\n" +
	"\n" +
	"Partition the bytes into three parts using the given separator.\n" +
	"\n" +
	"This will search for the separator sep in the bytes.  If the\n" +
	"separator is found, returns a 3-tuple containing the part before the\n" +
	"separator, the separator itself, and the part after it.\n" +
	"\n" +
	"If the separator is not found, returns a 3-tuple containing the\n" +
	"original bytes object and two empty bytes objects."

func bytes_partition(ts *ThreadState, self Value, arg Value) Value {
	var sep bytesArg
	if !sep.get(ts, arg) {
		return NULL
	}
	return_value := bytes_partition_impl(ts, self, &sep)
	sep.release(ts)
	return return_value
}

func bytes_partition_impl(ts *ThreadState, self Value, sep *bytesArg) Value {
	return stringlib_partition[bytesStringlib](ts,
		self,
		ucsSlice[uint8](PyBytes_AS_STRING(self)),
		sep.obj, sep.data,
	)
}

const bytes_rpartition__doc__ = "rpartition($self, sep, /)\n" +
	"--\n" +
	"\n" +
	"Partition the bytes into three parts using the given separator.\n" +
	"\n" +
	"This will search for the separator sep in the bytes, starting at the\n" +
	"end.  If the separator is found, returns a 3-tuple containing the\n" +
	"part before the separator, the separator itself, and the part after\n" +
	"it.\n" +
	"\n" +
	"If the separator is not found, returns a 3-tuple containing two\n" +
	"empty bytes objects and the original bytes object."

func bytes_rpartition(ts *ThreadState, self Value, arg Value) Value {
	var sep bytesArg
	if !sep.get(ts, arg) {
		return NULL
	}
	return_value := bytes_rpartition_impl(ts, self, &sep)
	sep.release(ts)
	return return_value
}

func bytes_rpartition_impl(ts *ThreadState, self Value, sep *bytesArg) Value {
	return stringlib_rpartition[bytesStringlib](ts,
		self,
		ucsSlice[uint8](PyBytes_AS_STRING(self)),
		sep.obj, sep.data,
	)
}

const bytes_rsplit__doc__ = "rsplit($self, /, sep=None, maxsplit=-1)\n" +
	"--\n" +
	"\n" +
	"Return a list of the sections in the bytes, using sep as the delimiter.\n" +
	"\n" +
	"  sep\n" +
	"    The delimiter according which to split the bytes.\n" +
	"    None (the default value) means split on ASCII whitespace\n" +
	"    characters (space, tab, return, newline, formfeed, vertical tab).\n" +
	"  maxsplit\n" +
	"    Maximum number of splits to do.\n" +
	"    -1 (the default value) means no limit.\n" +
	"\n" +
	"Splitting is done starting at the end of the bytes and working to\n" +
	"the front."

var bytes_rsplit_parser = _PyArg_Parser{keywords: []string{"sep", "maxsplit"}, fname: "rsplit"}

func bytes_rsplit(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	return bytes_split_args(ts, self, args, kwnames, &bytes_rsplit_parser, bytes_rsplit_impl)
}

func bytes_rsplit_impl(ts *ThreadState, self Value, sep Value, maxsplit int) Value {
	s := ucsSlice[uint8](PyBytes_AS_STRING(self))

	if maxsplit < 0 {
		maxsplit = maxSsize
	}
	if Is(sep, Py_None) {
		return stringlib_rsplit_whitespace[bytesStringlib](ts, self, s, maxsplit)
	}
	if PyBytes_CheckExact(sep) { // orochi: without a view, which is an allocation
		return stringlib_rsplit[bytesStringlib](ts, self, s, ucsSlice[uint8](PyBytes_AS_STRING(sep)), maxsplit)
	}
	var vsub Py_buffer
	var list Value
	if getSimpleBuffer(ts, sep, &vsub) != 0 {
		return NULL
	}

	list = stringlib_rsplit[bytesStringlib](ts, self, s, vsub.Buf[:vsub.Len], maxsplit)
	releaseSimpleBuffer(ts, &vsub)
	return list
}

const bytes_join__doc__ = "join($self, iterable_of_bytes, /)\n" +
	"--\n" +
	"\n" +
	"Concatenate any number of bytes objects.\n" +
	"\n" +
	"The bytes whose method is called is inserted in between each pair.\n" +
	"\n" +
	"The result is returned as a new bytes object.\n" +
	"\n" +
	"Example: b'.'.join([b'ab', b'pq', b'rs']) -> b'ab.pq.rs'."

func bytes_join(ts *ThreadState, self Value, iterable_of_bytes Value) Value {
	return bytes_join_impl(ts, self, iterable_of_bytes)
}

func bytes_join_impl(ts *ThreadState, self Value, iterable_of_bytes Value) Value {
	return stringlib_bytes_join[bytesStringlib](ts, self, iterable_of_bytes)
}

// PyBytes_Join returns the bytes objects and bytes-like objects of
// iterable joined by sep.
func PyBytes_Join(ts *ThreadState, sep, iterable Value) Value {
	if sep.IsNULL() {
		PyErr_BadInternalCall(ts)
		return NULL
	}
	if !PyBytes_Check(sep) {
		PyErr_Format(ts, PyExc_TypeError,
			"sep: expected bytes, got %T", sep)
		return NULL
	}

	return stringlib_bytes_join[bytesStringlib](ts, sep, iterable)
}

const bytes_find__doc__ = "find($self, sub[, start[, end]], /)\n" +
	"--\n" +
	"\n" +
	"Return the lowest index in B where subsection 'sub' is found, such that 'sub' is contained within B[start,end].\n" +
	"\n" +
	"  start\n" +
	"    Optional start position. Default: start of the bytes.\n" +
	"  end\n" +
	"    Optional stop position. Default: end of the bytes.\n" +
	"\n" +
	"Return -1 on failure."

// bytes_find_args is the Argument Clinic code of bytes.find, index, rfind,
// rindex and count (orochi: C has a generated copy for each, which differ
// in the name and the impl).
func bytes_find_args(ts *ThreadState, self Value, args []Value, name string,
	impl func(ts *ThreadState, self, sub Value, start, end int) Value) Value {
	var return_value Value
	var sub Value
	start := 0
	end := maxSsize
	nargs := len(args)

	if !_PyArg_CheckPositional(ts, name, nargs, 1, 3) {
		goto exit
	}
	sub = args[0]
	if nargs < 2 {
		goto skip_optional
	}
	if !_PyEval_SliceIndex(ts, args[1], &start) {
		goto exit
	}
	if nargs < 3 {
		goto skip_optional
	}
	if !_PyEval_SliceIndex(ts, args[2], &end) {
		goto exit
	}
skip_optional:
	return_value = impl(ts, self, sub, start, end)

exit:
	return return_value
}

func bytes_find(ts *ThreadState, self Value, args []Value) Value {
	if len(args) == 1 && PyBytes_CheckExact(args[0]) {
		return PyLong_FromSsize_t(find_exact_bytes(ucsSlice[uint8](PyBytes_AS_STRING(self)), args[0], 0, maxSsize, +1))
	}
	return bytes_find_args(ts, self, args, "find", bytes_find_impl)
}

func bytes_find_impl(ts *ThreadState, self Value, sub Value, start int,
	end int) Value {
	return _Py_bytes_find(ts, ucsSlice[uint8](PyBytes_AS_STRING(self)),
		sub, start, end)
}

const bytes_index__doc__ = "index($self, sub[, start[, end]], /)\n" +
	"--\n" +
	"\n" +
	"Return the lowest index in B where subsection 'sub' is found, such that 'sub' is contained within B[start,end].\n" +
	"\n" +
	"  start\n" +
	"    Optional start position. Default: start of the bytes.\n" +
	"  end\n" +
	"    Optional stop position. Default: end of the bytes.\n" +
	"\n" +
	"Raise ValueError if the subsection is not found."

func bytes_index(ts *ThreadState, self Value, args []Value) Value {
	return bytes_find_args(ts, self, args, "index", bytes_index_impl)
}

func bytes_index_impl(ts *ThreadState, self Value, sub Value, start int,
	end int) Value {
	return _Py_bytes_index(ts, ucsSlice[uint8](PyBytes_AS_STRING(self)),
		sub, start, end)
}

const bytes_rfind__doc__ = "rfind($self, sub[, start[, end]], /)\n" +
	"--\n" +
	"\n" +
	"Return the highest index in B where subsection 'sub' is found, such that 'sub' is contained within B[start,end].\n" +
	"\n" +
	"  start\n" +
	"    Optional start position. Default: start of the bytes.\n" +
	"  end\n" +
	"    Optional stop position. Default: end of the bytes.\n" +
	"\n" +
	"Return -1 on failure."

func bytes_rfind(ts *ThreadState, self Value, args []Value) Value {
	return bytes_find_args(ts, self, args, "rfind", bytes_rfind_impl)
}

func bytes_rfind_impl(ts *ThreadState, self Value, sub Value, start int,
	end int) Value {
	return _Py_bytes_rfind(ts, ucsSlice[uint8](PyBytes_AS_STRING(self)),
		sub, start, end)
}

const bytes_rindex__doc__ = "rindex($self, sub[, start[, end]], /)\n" +
	"--\n" +
	"\n" +
	"Return the highest index in B where subsection 'sub' is found, such that 'sub' is contained within B[start,end].\n" +
	"\n" +
	"  start\n" +
	"    Optional start position. Default: start of the bytes.\n" +
	"  end\n" +
	"    Optional stop position. Default: end of the bytes.\n" +
	"\n" +
	"Raise ValueError if the subsection is not found."

func bytes_rindex(ts *ThreadState, self Value, args []Value) Value {
	return bytes_find_args(ts, self, args, "rindex", bytes_rindex_impl)
}

func bytes_rindex_impl(ts *ThreadState, self Value, sub Value, start int,
	end int) Value {
	return _Py_bytes_rindex(ts, ucsSlice[uint8](PyBytes_AS_STRING(self)),
		sub, start, end)
}

func bytes_do_xstrip(ts *ThreadState, self Value, striptype int, sepobj Value) Value {
	var vsep bytesArg
	s := PyBytes_AS_STRING(self)
	length := PyBytes_GET_SIZE(self)
	var sep []byte
	var i, j int

	if !vsep.get(ts, sepobj) {
		return NULL
	}
	sep = vsep.data

	i = 0
	if striptype != RIGHTSTRIP {
		for i < length && bytes.IndexByte(sep, s[i]) >= 0 {
			i++
		}
	}

	j = length
	if striptype != LEFTSTRIP {
		for {
			j--
			if !(j >= i && bytes.IndexByte(sep, s[j]) >= 0) {
				break
			}
		}
		j++
	}

	vsep.release(ts)

	if i == 0 && j == length && PyBytes_CheckExact(self) {
		return self
	} else {
		return bytesCopy(s[i:j])
	}
}

func bytes_do_strip(ts *ThreadState, self Value, striptype int) Value {
	s := PyBytes_AS_STRING(self)
	length := PyBytes_GET_SIZE(self)
	var i, j int

	i = 0
	if striptype != RIGHTSTRIP {
		for i < length && Py_ISSPACE(s[i]) {
			i++
		}
	}

	j = length
	if striptype != LEFTSTRIP {
		for {
			j--
			if !(j >= i && Py_ISSPACE(s[j])) {
				break
			}
		}
		j++
	}

	if i == 0 && j == length && PyBytes_CheckExact(self) {
		return self
	} else {
		return bytesCopy(s[i:j])
	}
}

func bytes_do_argstrip(ts *ThreadState, self Value, striptype int, bytes Value) Value {
	if !Is(bytes, Py_None) {
		return bytes_do_xstrip(ts, self, striptype, bytes)
	}
	return bytes_do_strip(ts, self, striptype)
}

// bytes_strip_args is the Argument Clinic code of bytes.strip, lstrip and
// rstrip (orochi: C has a generated copy for each, which differ in the
// name and the impl).
func bytes_strip_args(ts *ThreadState, self Value, args []Value, name string,
	impl func(ts *ThreadState, self, bytes Value) Value) Value {
	var return_value Value
	bytes := Py_None
	nargs := len(args)

	if !_PyArg_CheckPositional(ts, name, nargs, 0, 1) {
		goto exit
	}
	if nargs < 1 {
		goto skip_optional
	}
	bytes = args[0]
skip_optional:
	return_value = impl(ts, self, bytes)

exit:
	return return_value
}

const bytes_strip__doc__ = "strip($self, bytes=None, /)\n" +
	"--\n" +
	"\n" +
	"Strip leading and trailing bytes contained in the argument.\n" +
	"\n" +
	"If the argument is omitted or None, strip leading and trailing ASCII\n" +
	"whitespace."

func bytes_strip(ts *ThreadState, self Value, args []Value) Value {
	return bytes_strip_args(ts, self, args, "strip", bytes_strip_impl)
}

func bytes_strip_impl(ts *ThreadState, self Value, bytes Value) Value {
	return bytes_do_argstrip(ts, self, BOTHSTRIP, bytes)
}

const bytes_lstrip__doc__ = "lstrip($self, bytes=None, /)\n" +
	"--\n" +
	"\n" +
	"Strip leading bytes contained in the argument.\n" +
	"\n" +
	"If the argument is omitted or None, strip leading  ASCII whitespace."

func bytes_lstrip(ts *ThreadState, self Value, args []Value) Value {
	return bytes_strip_args(ts, self, args, "lstrip", bytes_lstrip_impl)
}

func bytes_lstrip_impl(ts *ThreadState, self Value, bytes Value) Value {
	return bytes_do_argstrip(ts, self, LEFTSTRIP, bytes)
}

const bytes_rstrip__doc__ = "rstrip($self, bytes=None, /)\n" +
	"--\n" +
	"\n" +
	"Strip trailing bytes contained in the argument.\n" +
	"\n" +
	"If the argument is omitted or None, strip trailing ASCII whitespace."

func bytes_rstrip(ts *ThreadState, self Value, args []Value) Value {
	return bytes_strip_args(ts, self, args, "rstrip", bytes_rstrip_impl)
}

func bytes_rstrip_impl(ts *ThreadState, self Value, bytes Value) Value {
	return bytes_do_argstrip(ts, self, RIGHTSTRIP, bytes)
}

const bytes_count__doc__ = "count($self, sub[, start[, end]], /)\n" +
	"--\n" +
	"\n" +
	"Return the number of non-overlapping occurrences of subsection 'sub' in bytes B[start:end].\n" +
	"\n" +
	"  start\n" +
	"    Optional start position. Default: start of the bytes.\n" +
	"  end\n" +
	"    Optional stop position. Default: end of the bytes."

func bytes_count(ts *ThreadState, self Value, args []Value) Value {
	return bytes_find_args(ts, self, args, "count", bytes_count_impl)
}

func bytes_count_impl(ts *ThreadState, self Value, sub Value, start int,
	end int) Value {
	return _Py_bytes_count(ts, ucsSlice[uint8](PyBytes_AS_STRING(self)),
		sub, start, end)
}

const bytes_translate__doc__ = "translate($self, table, /, delete=b'')\n" +
	"--\n" +
	"\n" +
	"Return a copy with each character mapped by the given translation table.\n" +
	"\n" +
	"  table\n" +
	"    Translation table, which must be a bytes object of length 256.\n" +
	"\n" +
	"All characters occurring in the optional argument delete are\n" +
	"removed.  The remaining characters are mapped through the given\n" +
	"translation table."

var bytes_translate_parser = _PyArg_Parser{keywords: []string{"", "delete"}, fname: "translate"}

func bytes_translate(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	var return_value Value
	var argsbuf [2]Value
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	noptargs := len(args) - 1
	var table Value
	var deletechars Value

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &bytes_translate_parser,
		/*minpos*/ 1 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	table = args[0]
	if noptargs == 0 {
		goto skip_optional_pos
	}
	deletechars = args[1]
skip_optional_pos:
	return_value = bytes_translate_impl(ts, self, table, deletechars)

exit:
	return return_value
}

func bytes_translate_impl(ts *ThreadState, self Value, table Value,
	deletechars Value) Value {
	var input string
	var output []byte
	// orochi: a Py_buffer that an object fills is allocated on the heap, so
	// only an argument that is not a bytes object has one.
	var table_view, del_table_view *Py_buffer
	var table_chars []byte
	input_obj := self
	var del_table_chars []byte
	var inlen, tablen int
	dellen := 0
	var result Value
	var out int

	if PyBytes_Check(table) {
		table_chars = ucsSlice[uint8](PyBytes_AS_STRING(table))
		tablen = PyBytes_GET_SIZE(table)
	} else if Is(table, Py_None) {
		table_chars = nil
		tablen = 256
	} else {
		table_view = new(Py_buffer)
		if PyObject_GetBuffer(ts, table, table_view, PyBUF_SIMPLE) != 0 {
			return NULL
		}
		table_chars = table_view.Buf[:table_view.Len]
		tablen = table_view.Len
	}

	if tablen != 256 {
		PyErr_SetString(ts, PyExc_ValueError,
			"translation table must be 256 characters long")
		bytes_translate_release(ts, table_view)
		return NULL
	}

	if !deletechars.IsNULL() {
		if PyBytes_Check(deletechars) {
			del_table_chars = ucsSlice[uint8](PyBytes_AS_STRING(deletechars))
			dellen = PyBytes_GET_SIZE(deletechars)
		} else {
			del_table_view = new(Py_buffer)
			if PyObject_GetBuffer(ts, deletechars, del_table_view, PyBUF_SIMPLE) != 0 {
				bytes_translate_release(ts, table_view)
				return NULL
			}
			del_table_chars = del_table_view.Buf[:del_table_view.Len]
			dellen = del_table_view.Len
		}
	} else {
		del_table_chars = nil
		dellen = 0
	}

	inlen = PyBytes_GET_SIZE(input_obj)
	result = PyBytes_FromStringAndSizeNULL(ts, inlen)
	if result.IsNULL() {
		bytes_translate_release(ts, del_table_view)
		bytes_translate_release(ts, table_view)
		return NULL
	}
	output = bytesData(result)
	input = PyBytes_AS_STRING(input_obj)

	if dellen == 0 && table_chars != nil {
		/* If no deletions are required, use faster code */
		// orochi: a table of a known size and an output of the length of
		// the input need no check of the indexes, and 8 bytes are read and
		// written at once.
		tbl := (*[256]byte)(table_chars)
		src, i := ucsSlice[uint8](input), 0
		for ; i <= len(src)-8 && i <= len(output)-8; i += 8 {
			w := binary.LittleEndian.Uint64(src[i:])
			binary.LittleEndian.PutUint64(output[i:], uint64(tbl[byte(w)])|uint64(tbl[byte(w>>8)])<<8|
				uint64(tbl[byte(w>>16)])<<16|uint64(tbl[byte(w>>24)])<<24|
				uint64(tbl[byte(w>>32)])<<32|uint64(tbl[byte(w>>40)])<<40|
				uint64(tbl[byte(w>>48)])<<48|uint64(tbl[w>>56])<<56)
		}
		for ; i < len(src); i++ {
			output[i] = tbl[src[i]]
		}
		/* Check if anything changed (for returning original object) */
		/* We save this check until the end so that the compiler will */
		/* unroll the loop above leading to MUCH faster code. */
		if PyBytes_CheckExact(input_obj) && string(output) == input {
			result = input_obj
		}
		bytes_translate_release(ts, del_table_view)
		bytes_translate_release(ts, table_view)
		return result
	}

	// orochi: C puts the table and a mark for the deleted characters into one
	// table of 256 ints. Here the marks are a table of their own, so that
	// a short input does not pay for a copy of the table. Only the table
	// of a buffer is copied: releasing one buffer can run Python code
	// (__release_buffer__) that writes to the other, so each is read and
	// released in turn, as in C.
	var tbl *[256]byte
	if table_chars != nil {
		tbl = (*[256]byte)(table_chars)
	}
	if table_view != nil {
		copied := *tbl
		tbl = &copied
		PyBuffer_Release(ts, table_view)
	}
	var deleted [256]bool
	for _, c := range del_table_chars {
		deleted[c] = true
	}
	bytes_translate_release(ts, del_table_view)

	if tbl == nil {
		for i := 0; i < len(input); i++ {
			if c := input[i]; !deleted[c] {
				output[out] = c
				out++
			}
		}
	} else {
		for i := 0; i < len(input); i++ {
			if c := input[i]; !deleted[c] {
				output[out] = tbl[c]
				out++
			}
		}
	}

	if out == inlen && PyBytes_CheckExact(input_obj) && string(output) == input {
		return input_obj
	}
	/* Fix the size of the resulting byte string */
	if inlen > 0 {
		_PyBytes_Resize(ts, &result, out)
	}
	return result
}

// bytes_translate_release releases view, if there is one.
func bytes_translate_release(ts *ThreadState, view *Py_buffer) {
	if view != nil {
		PyBuffer_Release(ts, view)
	}
}

const bytes_maketrans__doc__ = "maketrans(frm, to, /)\n" +
	"--\n" +
	"\n" +
	"Return a translation table usable for the bytes or bytearray translate method.\n" +
	"\n" +
	"The returned table will be one where each byte in frm is mapped to\n" +
	"the byte at the same position in to.\n" +
	"\n" +
	"The bytes objects frm and to must be of the same length."

func bytes_maketrans(ts *ThreadState, null Value, args []Value) Value {
	var return_value Value
	var frm, to Py_buffer
	nargs := len(args)

	if !_PyArg_CheckPositional(ts, "maketrans", nargs, 2, 2) {
		goto exit
	}
	if getSimpleBuffer(ts, args[0], &frm) != 0 {
		goto exit
	}
	if getSimpleBuffer(ts, args[1], &to) != 0 {
		goto exit
	}
	return_value = bytes_maketrans_impl(ts, &frm, &to)

exit:
	/* Cleanup for frm */
	if !frm.Obj.IsNULL() {
		releaseSimpleBuffer(ts, &frm)
	}
	/* Cleanup for to */
	if !to.Obj.IsNULL() {
		releaseSimpleBuffer(ts, &to)
	}

	return return_value
}

func bytes_maketrans_impl(ts *ThreadState, frm *Py_buffer, to *Py_buffer) Value {
	return _Py_bytes_maketrans(ts, frm, to)
}

const bytes_replace__doc__ = "replace($self, old, new, /, count=-1)\n" +
	"--\n" +
	"\n" +
	"Return a copy with all occurrences of substring old replaced by new.\n" +
	"\n" +
	"  count\n" +
	"    Maximum number of occurrences to replace.\n" +
	"    -1 (the default value) means replace all occurrences.\n" +
	"\n" +
	"If count is given, only the first count occurrences are replaced.\n" +
	"If count is not specified or -1, then all occurrences are replaced."

var bytes_replace_parser = _PyArg_Parser{keywords: []string{"", "", "count"}, fname: "replace"}

func bytes_replace(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	var return_value Value
	var old, new bytesArg
	count := -1
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	noptargs := len(args) - 2
	var argsbuf [3]Value

	if kwnames == nil && len(args) >= 2 && len(args) <= 3 {
		copy(argsbuf[:], args)
	} else if !_PyArg_UnpackKeywordsTo(ts, &bytes_replace_parser, args, nargs, nil, kwnames,
		2, 3, 0, &argsbuf[0], &argsbuf[1], &argsbuf[2]) {
		goto exit
	}
	if !old.get(ts, argsbuf[0]) {
		goto exit
	}
	if !new.get(ts, argsbuf[1]) {
		goto exit
	}
	if noptargs != 0 {
		ival := -1
		iobj := _PyNumber_Index(ts, argsbuf[2])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		count = ival
	}
	return_value = bytes_replace_impl(ts, self, &old, &new, count)

exit:
	old.release(ts)
	new.release(ts)

	return return_value
}

func bytes_replace_impl(ts *ThreadState, self Value, old, new *bytesArg,
	count int) Value {
	return stringlib_replace[bytesStringlib](ts, self,
		old.data,
		new.data, count)
}

/** End DALKE **/

const bytes_removeprefix__doc__ = "removeprefix($self, prefix, /)\n" +
	"--\n" +
	"\n" +
	"Return a bytes object with the given prefix string removed if present.\n" +
	"\n" +
	"If the bytes starts with the prefix string, return\n" +
	"bytes[len(prefix):].  Otherwise, return a copy of the original\n" +
	"bytes."

func bytes_removeprefix(ts *ThreadState, self Value, arg Value) Value {
	var prefix bytesArg
	if !prefix.get(ts, arg) {
		return NULL
	}
	return_value := bytes_removeprefix_impl(ts, self, &prefix)
	prefix.release(ts)
	return return_value
}

func bytes_removeprefix_impl(ts *ThreadState, self Value, prefix *bytesArg) Value {
	self_start := PyBytes_AS_STRING(self)
	self_len := PyBytes_GET_SIZE(self)
	prefix_start := prefix.data
	prefix_len := len(prefix.data)

	if self_len >= prefix_len &&
		prefix_len > 0 &&
		self_start[:prefix_len] == string(prefix_start[:prefix_len]) {
		return bytesCopy(self_start[prefix_len:self_len])
	}

	if PyBytes_CheckExact(self) {
		return self
	}

	return bytesCopy(self_start[:self_len])
}

const bytes_removesuffix__doc__ = "removesuffix($self, suffix, /)\n" +
	"--\n" +
	"\n" +
	"Return a bytes object with the given suffix string removed if present.\n" +
	"\n" +
	"If the bytes ends with the suffix string and that suffix is not\n" +
	"empty, return bytes[:-len(prefix)].  Otherwise, return a copy of the\n" +
	"original bytes."

func bytes_removesuffix(ts *ThreadState, self Value, arg Value) Value {
	var suffix bytesArg
	if !suffix.get(ts, arg) {
		return NULL
	}
	return_value := bytes_removesuffix_impl(ts, self, &suffix)
	suffix.release(ts)
	return return_value
}

func bytes_removesuffix_impl(ts *ThreadState, self Value, suffix *bytesArg) Value {
	self_start := PyBytes_AS_STRING(self)
	self_len := PyBytes_GET_SIZE(self)
	suffix_start := suffix.data
	suffix_len := len(suffix.data)

	if self_len >= suffix_len &&
		suffix_len > 0 &&
		self_start[self_len-suffix_len:self_len] == string(suffix_start[:suffix_len]) {
		return bytesCopy(self_start[:self_len-suffix_len])
	}

	if PyBytes_CheckExact(self) {
		return self
	}

	return bytesCopy(self_start[:self_len])
}

const bytes_startswith__doc__ = "startswith($self, prefix[, start[, end]], /)\n" +
	"--\n" +
	"\n" +
	"Return True if the bytes starts with the specified prefix, False otherwise.\n" +
	"\n" +
	"  prefix\n" +
	"    A bytes or a tuple of bytes to try.\n" +
	"  start\n" +
	"    Optional start position. Default: start of the bytes.\n" +
	"  end\n" +
	"    Optional stop position. Default: end of the bytes."

func bytes_startswith(ts *ThreadState, self Value, args []Value) Value {
	return bytes_find_args(ts, self, args, "startswith", bytes_startswith_impl)
}

func bytes_startswith_impl(ts *ThreadState, self Value, subobj Value,
	start int, end int) Value {
	return _Py_bytes_startswith(ts, ucsSlice[uint8](PyBytes_AS_STRING(self)),
		subobj, start, end)
}

const bytes_endswith__doc__ = "endswith($self, suffix[, start[, end]], /)\n" +
	"--\n" +
	"\n" +
	"Return True if the bytes ends with the specified suffix, False otherwise.\n" +
	"\n" +
	"  suffix\n" +
	"    A bytes or a tuple of bytes to try.\n" +
	"  start\n" +
	"    Optional start position. Default: start of the bytes.\n" +
	"  end\n" +
	"    Optional stop position. Default: end of the bytes."

func bytes_endswith(ts *ThreadState, self Value, args []Value) Value {
	return bytes_find_args(ts, self, args, "endswith", bytes_endswith_impl)
}

func bytes_endswith_impl(ts *ThreadState, self Value, subobj Value, start int,
	end int) Value {
	return _Py_bytes_endswith(ts, ucsSlice[uint8](PyBytes_AS_STRING(self)),
		subobj, start, end)
}

const bytes_decode__doc__ = "decode($self, /, encoding='utf-8', errors='strict')\n" +
	"--\n" +
	"\n" +
	"Decode the bytes using the codec registered for encoding.\n" +
	"\n" +
	"  encoding\n" +
	"    The encoding with which to decode the bytes.\n" +
	"  errors\n" +
	"    The error handling scheme to use for the handling of decoding\n" +
	"    errors.  The default is 'strict' meaning that decoding errors\n" +
	"    raise a UnicodeDecodeError.  Other possible values are 'ignore'\n" +
	"    and 'replace' as well as any other name registered with\n" +
	"    codecs.register_error that can handle UnicodeDecodeErrors."

var bytes_decode_parser = _PyArg_Parser{keywords: []string{"encoding", "errors"}, fname: "decode"}

func bytes_decode(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	var return_value Value
	var argsbuf [2]Value
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	noptargs := len(args) - 0
	var encoding cstring // NULL
	var errors cstring   // NULL

	if kwnames == nil && len(args) == 0 {
		return bytes_decode_impl(ts, self, encoding, errors)
	}
	if kwnames != nil || nargs > 2 { // orochi: the usual calls need no parser
		args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &bytes_decode_parser,
			/*minpos*/ 0 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
		if args == nil {
			goto exit
		}
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[0].IsNULL() {
		if !arg_as_cstr(ts, "decode", "argument 'encoding'", args[0], &encoding) {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !arg_as_cstr(ts, "decode", "argument 'errors'", args[1], &errors) {
		goto exit
	}
skip_optional_pos:
	return_value = bytes_decode_impl(ts, self, encoding, errors)

exit:
	return return_value
}

func bytes_decode_impl(ts *ThreadState, self Value, encoding cstring,
	errors cstring) Value {
	return PyUnicode_FromEncodedObject(ts, self, encoding, errors)
}

const bytes_splitlines__doc__ = "splitlines($self, /, keepends=False)\n" +
	"--\n" +
	"\n" +
	"Return a list of the lines in the bytes, breaking at line boundaries.\n" +
	"\n" +
	"Line breaks are not included in the resulting list unless keepends\n" +
	"is given and true."

var bytes_splitlines_parser = _PyArg_Parser{keywords: []string{"keepends"}, fname: "splitlines"}

func bytes_splitlines(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	var return_value Value
	var argsbuf [1]Value
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	noptargs := len(args) - 0
	keepends := 0

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &bytes_splitlines_parser,
		/*minpos*/ 0 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	keepends = PyObject_IsTrue(ts, args[0])
	if keepends < 0 {
		goto exit
	}
skip_optional_pos:
	return_value = bytes_splitlines_impl(ts, self, keepends)

exit:
	return return_value
}

func bytes_splitlines_impl(ts *ThreadState, self Value, keepends int) Value {
	return stringlib_splitlines[bytesStringlib](ts,
		self, ucsSlice[uint8](PyBytes_AS_STRING(self)),
		keepends,
	)
}

const bytes_fromhex__doc__ = "fromhex($type, string, /)\n" +
	"--\n" +
	"\n" +
	"Create a bytes object from a string of hexadecimal numbers.\n" +
	"\n" +
	"Spaces between two numbers are accepted.\n" +
	"Example: bytes.fromhex('B9 01EF') -> b'\\\\xb9\\\\x01\\\\xef'."

func bytes_fromhex(ts *ThreadState, typ Value, string Value) Value {
	return bytes_fromhex_impl(ts, asType(typ), string)
}

func bytes_fromhex_impl(ts *ThreadState, typ *TypeObject, string Value) Value {
	result := _PyBytes_FromHex(ts, string, 0)
	if typ != &PyBytes_Type && !result.IsNULL() {
		result = PyObject_CallOneArg(ts, typeValue(typ), result)
	}
	return result
}

// bytesFromHexDigits returns the bytes object of the pairs of hexadecimal digits
// in s, or nil when s has another character.
func bytesFromHexDigits(s string) *PyBytesObject {
	if len(s) == 2 { // a shared object, which the caller makes
		return nil
	}
	op := newBytesAlloc(len(s) / 2)
	b := unsafe.Slice(unsafe.StringData(op.obSval), len(s)/2)
	for i := range b {
		top, bot := _PyLong_DigitValue[s[2*i]], _PyLong_DigitValue[s[2*i+1]]
		if top|bot >= 16 {
			return nil
		}
		b[i] = byte(top<<4 | bot)
	}
	return op
}

// _PyBytes_FromHex returns the bytes (with use_bytearray, the bytearray)
// that the hexadecimal digits of string, a str or bytes-like object,
// spell; whitespace may come before each pair of digits.
//
// orochi: C reads the byte after a str or a buffer when the last digit
// has no partner (and goes on through whitespace there): the NUL that
// ends a str or a bytes object, and for other exporters whatever comes
// next in their memory. Here the bytes after Len of the buffer's Buf are
// read as C reads them, and past Buf, or the str, the byte is 0.
func _PyBytes_FromHex(ts *ThreadState, string Value, use_bytearray int) Value {
	var buf int
	var hexlen, invalid_char int
	var top, bot uint
	var str []byte // the memory from C's start
	var si, end int
	var writer _PyBytesWriter
	var view Py_buffer
	view.Obj = NULL

	// at is str[i], or 0 past the memory str holds.
	at := func(i int) byte {
		if i < len(str) {
			return str[i]
		}
		return 0
	}

	_PyBytesWriter_Init(&writer)
	writer.use_bytearray = use_bytearray

	if PyUnicode_Check(string) {
		u := asStr(string)
		hexlen = PyUnicode_GET_LENGTH(u)

		if !PyUnicode_IS_ASCII(u) {
			data := u.data
			kind := PyUnicode_KIND(u)
			var i int

			/* search for the first non-ASCII character */
			for i = 0; i < hexlen; i++ {
				if PyUnicode_READ(kind, data, i) >= 128 {
					break
				}
			}
			invalid_char = i
			goto error
		}

		if use_bytearray == 0 && hexlen&1 == 0 && hexlen != 0 {
			// orochi: digits only, which is what fromhex mostly gets, go
			// straight to the result.
			if op := bytesFromHexDigits(u.data); op != nil {
				return valueOf(op)
			}
		}
		str = PyUnicode_1BYTE_DATA(u)
	} else if PyObject_CheckBuffer(string) {
		if getSimpleBuffer(ts, string, &view) != 0 {
			return NULL
		}
		hexlen = view.Len
		str = view.Buf
	} else {
		PyErr_Format(ts, PyExc_TypeError,
			"fromhex() argument must be str or bytes-like, not %T",
			string)
		return NULL
	}

	/* This overestimates if there are spaces */
	buf = _PyBytesWriter_Alloc(ts, &writer, hexlen/2)
	if buf < 0 {
		goto release_buffer
	}

	si = 0
	end = hexlen
	for si < end {
		/* skip over spaces in the input */
		if Py_ISSPACE(at(si)) {
			for {
				si++
				if si >= end {
					goto done
				}
				if !Py_ISSPACE(at(si)) {
					break
				}
			}
		}

		top = uint(_PyLong_DigitValue[at(si)])
		if top >= 16 {
			invalid_char = si
			goto error
		}
		si++
		if si >= end {
			invalid_char = -1
			goto error
		}

		bot = uint(_PyLong_DigitValue[at(si)])
		if bot >= 16 {
			invalid_char = si
			goto error
		}
		si++

		_PyBytesWriter_AsString(&writer)[buf] = byte((top << 4) + bot)
		buf++
	}

done:
	if !view.Obj.IsNULL() {
		releaseSimpleBuffer(ts, &view)
	}
	return _PyBytesWriter_Finish(ts, &writer, buf)

error:
	if invalid_char == -1 {
		PyErr_SetString(ts, PyExc_ValueError,
			"fromhex() arg must contain an even number of hexadecimal digits")
	} else {
		PyErr_Format(ts, PyExc_ValueError,
			"non-hexadecimal number found in "+
				"fromhex() arg at position %zd", invalid_char)
	}
	_PyBytesWriter_Dealloc(&writer)

release_buffer:
	if !view.Obj.IsNULL() {
		releaseSimpleBuffer(ts, &view)
	}
	return NULL
}

const bytes_hex__doc__ = "hex($self, /, sep=<unrepresentable>, bytes_per_sep=1)\n" +
	"--\n" +
	"\n" +
	"Create a string of hexadecimal numbers from a bytes object.\n" +
	"\n" +
	"  sep\n" +
	"    An optional single character or byte to separate hex bytes.\n" +
	"  bytes_per_sep\n" +
	"    How many bytes between separators.  Positive values count from\n" +
	"    the right, negative values count from the left.\n" +
	"\n" +
	"Example:\n" +
	">>> value = b'\\xb9\\x01\\xef'\n" +
	">>> value.hex()\n" +
	"'b901ef'\n" +
	">>> value.hex(':')\n" +
	"'b9:01:ef'\n" +
	">>> value.hex(':', 2)\n" +
	"'b9:01ef'\n" +
	">>> value.hex(':', -2)\n" +
	"'b901:ef'"

var bytes_hex_parser = _PyArg_Parser{keywords: []string{"sep", "bytes_per_sep"}, fname: "hex"}

func bytes_hex(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	var return_value Value
	var argsbuf [2]Value
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	noptargs := len(args) - 0
	var sep Value
	bytes_per_sep := 1

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &bytes_hex_parser,
		/*minpos*/ 0 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[0].IsNULL() {
		sep = args[0]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args[1])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		bytes_per_sep = ival
	}
skip_optional_pos:
	return_value = bytes_hex_impl(ts, self, sep, bytes_per_sep)

exit:
	return return_value
}

func bytes_hex_impl(ts *ThreadState, self Value, sep Value, bytes_per_sep int) Value {
	argbuf := ucsSlice[uint8](PyBytes_AS_STRING(self))
	return _Py_strhex_with_sep(ts, argbuf, sep, bytes_per_sep)
}

func bytes_getnewargs(ts *ThreadState, op Value) Value {
	v := asBytes(op)
	return PyTuple_Pack(bytesCopy(v.obSval)) // Py_BuildValue("(y#)", ...)
}

func bytes_mod(ts *ThreadState, self Value, arg Value) Value {
	if !PyBytes_Check(self) {
		return Py_NotImplemented
	}
	return _PyBytes_FormatEx(ts, ucsSlice[uint8](PyBytes_AS_STRING(self)), PyBytes_GET_SIZE(self),
		arg, 0)
}

// The methods of bytes, in the order of bytes_methods.
var bytes_methods = []PyMethodDef{
	{MlName: "__getnewargs__", MlMeth: methNoargs(bytes_getnewargs), MlFlags: METH_NOARGS},
	{MlName: "__bytes__", MlMeth: methNoargs(bytes___bytes__), MlFlags: METH_NOARGS, MlDoc: bytes___bytes____doc__},
	{MlName: "capitalize", MlMeth: methNoargs(stringlib_capitalize[bytesStringlib]), MlFlags: METH_NOARGS,
		MlDoc: _Py_capitalize__doc__},
	{MlName: "center", MlMeth: methFastcall(stringlib_center[bytesStringlib]), MlFlags: METH_FASTCALL, MlDoc: stringlib_center__doc__},
	{MlName: "count", MlMeth: methFastcall(bytes_count), MlFlags: METH_FASTCALL, MlDoc: bytes_count__doc__},
	{MlName: "decode", MlMeth: methFastcallKw(bytes_decode), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: bytes_decode__doc__},
	{MlName: "endswith", MlMeth: methFastcall(bytes_endswith), MlFlags: METH_FASTCALL, MlDoc: bytes_endswith__doc__},
	{MlName: "expandtabs", MlMeth: methFastcallKw(stringlib_expandtabs[bytesStringlib]), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: stringlib_expandtabs__doc__},
	{MlName: "find", MlMeth: methFastcall(bytes_find), MlFlags: METH_FASTCALL, MlDoc: bytes_find__doc__},
	{MlName: "fromhex", MlMeth: methO(bytes_fromhex), MlFlags: METH_O | METH_CLASS, MlDoc: bytes_fromhex__doc__},
	{MlName: "hex", MlMeth: methFastcallKw(bytes_hex), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: bytes_hex__doc__},
	{MlName: "index", MlMeth: methFastcall(bytes_index), MlFlags: METH_FASTCALL, MlDoc: bytes_index__doc__},
	{MlName: "isalnum", MlMeth: methNoargs(stringlib_isalnum[bytesStringlib]), MlFlags: METH_NOARGS,
		MlDoc: _Py_isalnum__doc__},
	{MlName: "isalpha", MlMeth: methNoargs(stringlib_isalpha[bytesStringlib]), MlFlags: METH_NOARGS,
		MlDoc: _Py_isalpha__doc__},
	{MlName: "isascii", MlMeth: methNoargs(stringlib_isascii[bytesStringlib]), MlFlags: METH_NOARGS,
		MlDoc: _Py_isascii__doc__},
	{MlName: "isdigit", MlMeth: methNoargs(stringlib_isdigit[bytesStringlib]), MlFlags: METH_NOARGS,
		MlDoc: _Py_isdigit__doc__},
	{MlName: "islower", MlMeth: methNoargs(stringlib_islower[bytesStringlib]), MlFlags: METH_NOARGS,
		MlDoc: _Py_islower__doc__},
	{MlName: "isspace", MlMeth: methNoargs(stringlib_isspace[bytesStringlib]), MlFlags: METH_NOARGS,
		MlDoc: _Py_isspace__doc__},
	{MlName: "istitle", MlMeth: methNoargs(stringlib_istitle[bytesStringlib]), MlFlags: METH_NOARGS,
		MlDoc: _Py_istitle__doc__},
	{MlName: "isupper", MlMeth: methNoargs(stringlib_isupper[bytesStringlib]), MlFlags: METH_NOARGS,
		MlDoc: _Py_isupper__doc__},
	{MlName: "join", MlMeth: methO(bytes_join), MlFlags: METH_O, MlDoc: bytes_join__doc__},
	{MlName: "ljust", MlMeth: methFastcall(stringlib_ljust[bytesStringlib]), MlFlags: METH_FASTCALL, MlDoc: stringlib_ljust__doc__},
	{MlName: "lower", MlMeth: methNoargs(stringlib_lower[bytesStringlib]), MlFlags: METH_NOARGS, MlDoc: _Py_lower__doc__},
	{MlName: "lstrip", MlMeth: methFastcall(bytes_lstrip), MlFlags: METH_FASTCALL, MlDoc: bytes_lstrip__doc__},
	{MlName: "maketrans", MlMeth: methFastcall(bytes_maketrans), MlFlags: METH_FASTCALL | METH_STATIC, MlDoc: bytes_maketrans__doc__},
	{MlName: "partition", MlMeth: methO(bytes_partition), MlFlags: METH_O, MlDoc: bytes_partition__doc__},
	{MlName: "replace", MlMeth: methFastcallKw(bytes_replace), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: bytes_replace__doc__},
	{MlName: "removeprefix", MlMeth: methO(bytes_removeprefix), MlFlags: METH_O, MlDoc: bytes_removeprefix__doc__},
	{MlName: "removesuffix", MlMeth: methO(bytes_removesuffix), MlFlags: METH_O, MlDoc: bytes_removesuffix__doc__},
	{MlName: "rfind", MlMeth: methFastcall(bytes_rfind), MlFlags: METH_FASTCALL, MlDoc: bytes_rfind__doc__},
	{MlName: "rindex", MlMeth: methFastcall(bytes_rindex), MlFlags: METH_FASTCALL, MlDoc: bytes_rindex__doc__},
	{MlName: "rjust", MlMeth: methFastcall(stringlib_rjust[bytesStringlib]), MlFlags: METH_FASTCALL, MlDoc: stringlib_rjust__doc__},
	{MlName: "rpartition", MlMeth: methO(bytes_rpartition), MlFlags: METH_O, MlDoc: bytes_rpartition__doc__},
	{MlName: "rsplit", MlMeth: methFastcallKw(bytes_rsplit), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: bytes_rsplit__doc__},
	{MlName: "rstrip", MlMeth: methFastcall(bytes_rstrip), MlFlags: METH_FASTCALL, MlDoc: bytes_rstrip__doc__},
	{MlName: "split", MlMeth: methFastcallKw(bytes_split), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: bytes_split__doc__},
	{MlName: "splitlines", MlMeth: methFastcallKw(bytes_splitlines), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: bytes_splitlines__doc__},
	{MlName: "startswith", MlMeth: methFastcall(bytes_startswith), MlFlags: METH_FASTCALL, MlDoc: bytes_startswith__doc__},
	{MlName: "strip", MlMeth: methFastcall(bytes_strip), MlFlags: METH_FASTCALL, MlDoc: bytes_strip__doc__},
	{MlName: "swapcase", MlMeth: methNoargs(stringlib_swapcase[bytesStringlib]), MlFlags: METH_NOARGS,
		MlDoc: _Py_swapcase__doc__},
	{MlName: "title", MlMeth: methNoargs(stringlib_title[bytesStringlib]), MlFlags: METH_NOARGS, MlDoc: _Py_title__doc__},
	{MlName: "translate", MlMeth: methFastcallKw(bytes_translate), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: bytes_translate__doc__},
	{MlName: "upper", MlMeth: methNoargs(stringlib_upper[bytesStringlib]), MlFlags: METH_NOARGS, MlDoc: _Py_upper__doc__},
	{MlName: "zfill", MlMeth: methO(stringlib_zfill[bytesStringlib]), MlFlags: METH_O, MlDoc: stringlib_zfill__doc__},
}

var bytes_new_parser = _PyArg_Parser{keywords: []string{"source", "encoding", "errors"}, fname: "bytes"}

// bytes_vectorcall is bytes(x) without the argument tuple of tp_new: the
// no-keyword, at most one positional argument forms call bytes_new_impl
// directly; anything else repacks and takes the slow path.
func bytes_vectorcall(ts *ThreadState, callable Value, args []Value, kwnames *TupleObject) Value {
	typ := asType(callable)
	if kwnames == nil || len(kwnames.ObItem) == 0 {
		if len(args) == 0 {
			return bytes_new_impl(ts, typ, NULL, cstring{}, cstring{})
		}
		if len(args) == 1 {
			return bytes_new_impl(ts, typ, args[0], cstring{}, cstring{})
		}
	}
	return callTupleDict(ts, type_call, callable, args, kwnames)
}

func bytes_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	var return_value Value
	var argsbuf [3]Value
	var fastargs []Value
	nargs := PyTuple_GET_SIZE(args)
	noptargs := nargs - 0
	if kwargs != nil {
		noptargs += PyDict_GET_SIZE(kwargs)
	}
	var x Value
	var encoding cstring // NULL
	var errors cstring   // NULL

	fastargs = _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &bytes_new_parser,
		/*minpos*/ 0 /*maxpos*/, 3 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !fastargs[0].IsNULL() {
		x = fastargs[0]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !fastargs[1].IsNULL() {
		if !arg_as_cstr(ts, "bytes", "argument 'encoding'", fastargs[1], &encoding) {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !arg_as_cstr(ts, "bytes", "argument 'errors'", fastargs[2], &errors) {
		goto exit
	}
skip_optional_pos:
	return_value = bytes_new_impl(ts, typ, x, encoding, errors)

exit:
	return return_value
}

// bytes_new_impl is bytes(x, encoding, errors) for the type typ (bytes or
// a subclass).
func bytes_new_impl(ts *ThreadState, typ *TypeObject, x Value, encoding cstring,
	errors cstring) Value {
	var bytes Value
	var fn Value
	var size int

	if x.IsNULL() {
		if !encoding.isNULL() || !errors.isNULL() {
			msg := "errors without a string argument"
			if !encoding.isNULL() {
				msg = "encoding without a string argument"
			}
			PyErr_SetString(ts, PyExc_TypeError, msg)
			return NULL
		}
		bytes = PyBytes_FromStringAndSizeNULL(ts, 0)
	} else if !encoding.isNULL() {
		/* Encode via the codec registry */
		if !PyUnicode_Check(x) {
			PyErr_SetString(ts, PyExc_TypeError,
				"encoding without a string argument")
			return NULL
		}
		bytes = PyUnicode_AsEncodedString(ts, x, encoding, errors)
	} else if !errors.isNULL() {
		msg := "errors without a string argument"
		if PyUnicode_Check(x) {
			msg = "string argument without an encoding"
		}
		PyErr_SetString(ts, PyExc_TypeError, msg)
		return NULL
	} else if PyByteArray_CheckExact(x) || PyMemoryView_Check(x) {
		// bytearray and memoryview are immutable types, so they never
		// gain a __bytes__ method and the lookup below always misses
		// them; neither is index-like, so they reach PyBytes_FromObject.
		bytes = PyBytes_FromObject(ts, x)
	} else if fn = _PyObject_LookupSpecial(ts, x, _Py_ID.__bytes__); !fn.IsNULL() {
		/* We'd like to call PyObject_Bytes here, but we need to check for an
		   integer argument before deferring to PyBytes_FromObject, something
		   PyObject_Bytes doesn't do. */
		bytes = _PyObject_CallNoArgs(ts, fn)
		if bytes.IsNULL() {
			return NULL
		}
		if !PyBytes_Check(bytes) {
			PyErr_Format(ts, PyExc_TypeError,
				"%T.__bytes__() must return a bytes, not %T",
				x, bytes)
			return NULL
		}
	} else if PyErr_Occurred(ts) != nil {
		return NULL
	} else if PyUnicode_Check(x) {
		PyErr_SetString(ts, PyExc_TypeError,
			"string argument without an encoding")
		return NULL
	} else if _PyIndex_Check(x) {
		/* Is it an integer? */
		size = PyNumber_AsSsize_t(ts, x, PyExc_OverflowError)
		if size == -1 && PyErr_Occurred(ts) != nil {
			if !PyErr_ExceptionMatches(ts, PyExc_TypeError) {
				return NULL
			}
			PyErr_Clear(ts) /* fall through */
			bytes = PyBytes_FromObject(ts, x)
		} else {
			if size < 0 {
				PyErr_SetString(ts, PyExc_ValueError, "negative count")
				return NULL
			}
			bytes = _PyBytes_FromSize(ts, size, 1)
		}
	} else {
		bytes = PyBytes_FromObject(ts, x)
	}

	if !bytes.IsNULL() && typ != &PyBytes_Type {
		bytes = bytes_subtype_new(ts, typ, bytes)
	}

	return bytes
}

func _PyBytes_FromBuffer(ts *ThreadState, x Value) Value {
	// orochi: C 3.15.3 fills a PyBytesWriter and finishes it with
	// PyBytes_FromStringAndSize(small_buffer, size) for a result of up to
	// 256 bytes, so a result of one byte is the cached character, as
	// bytesCopy returns it.
	if PyByteArray_CheckExact(x) {
		return bytesCopy(PyByteArray_AS_STRING(x))
	}
	if PyMemoryView_Check(x) {
		mv := _PyMemoryView_CAST(x)
		if CHECK_RELEASED(ts, mv) {
			return NULL
		}
		src := &mv.view
		if len(src.Buf) >= src.Len && PyBuffer_IsContiguous(src, 'C') {
			return bytesCopy(src.Buf[:src.Len])
		}
	}
	return bytesFromView(ts, x)
}

// bytesFromView is the rest of _PyBytes_FromBuffer. orochi: a function of its
// own, so that the cases above do not allocate its view, whose address goes
// through a slot.
func bytesFromView(ts *ThreadState, x Value) Value {
	var new Value
	var view Py_buffer

	if PyObject_GetBuffer(ts, x, &view, PyBUF_FULL_RO) < 0 {
		return NULL
	}

	if view.Len == 1 {
		// the writer's small buffer: the result is the cached character
		var small [1]byte
		if PyBuffer_ToContiguous(ts, small[:], &view, 1, 'C') < 0 {
			goto fail
		}
		PyBuffer_Release(ts, &view)
		return bytesCopy(small[:])
	}
	new = PyBytes_FromStringAndSizeNULL(ts, view.Len)
	if new.IsNULL() {
		goto fail
	}
	if PyBuffer_ToContiguous(ts, bytesData(new),
		&view, view.Len, 'C') < 0 {
		goto fail
	}
	PyBuffer_Release(ts, &view)
	return new

fail:
	PyBuffer_Release(ts, &view)
	return NULL
}

func _PyBytes_FromList(ts *ThreadState, x Value) Value {
	var i int
	size := PyList_GET_SIZE(asList(x))
	var value int
	var str int
	var writer _PyBytesWriter

	_PyBytesWriter_Init(&writer)
	str = _PyBytesWriter_Alloc(ts, &writer, size)
	if str < 0 {
		return NULL
	}
	writer.overallocate = 1
	size = writer.allocated

	for i = 0; i < PyList_GET_SIZE(asList(x)); i++ {
		item := _PyList_GetItemRef(asList(x), i)
		if item.IsNULL() {
			goto error
		}
		value = PyNumber_AsSsize_t(ts, item, nil)
		if value == -1 && PyErr_Occurred(ts) != nil {
			goto error
		}

		if value < 0 || value >= 256 {
			PyErr_SetString(ts, PyExc_ValueError,
				"bytes must be in range(0, 256)")
			goto error
		}

		if i >= size {
			str = _PyBytesWriter_Resize(ts, &writer, str, size+1)
			if str < 0 {
				return NULL
			}
			size = writer.allocated
		}
		_PyBytesWriter_AsString(&writer)[str] = byte(value)
		str++
	}
	return _PyBytesWriter_Finish(ts, &writer, str)

error:
	_PyBytesWriter_Dealloc(&writer)
	return NULL
}

func _PyBytes_FromTuple(ts *ThreadState, x Value) Value {
	var bytes Value
	var i int
	size := PyTuple_GET_SIZE(asTuple(x))
	var value int
	var str []byte
	var item Value

	bytes = PyBytes_FromStringAndSizeNULL(ts, size)
	if bytes.IsNULL() {
		return NULL
	}
	str = bytesData(bytes)

	for i = 0; i < size; i++ {
		item = PyTuple_GET_ITEM(asTuple(x), i)
		value = PyNumber_AsSsize_t(ts, item, nil)
		if value == -1 && PyErr_Occurred(ts) != nil {
			goto error
		}

		if value < 0 || value >= 256 {
			PyErr_SetString(ts, PyExc_ValueError,
				"bytes must be in range(0, 256)")
			goto error
		}
		str[i] = byte(value)
	}
	if size == 1 {
		// orochi: C 3.15.3 finishes a PyBytesWriter, whose result of one
		// byte is the cached character.
		return bytesCopy(str[:1])
	}
	return bytes

error:
	return NULL
}

func _PyBytes_FromIterator(ts *ThreadState, it Value, x Value) Value {
	var str int
	var i, size int
	var writer _PyBytesWriter

	/* For iterator version, create a bytes object and resize as needed */
	size = PyObject_LengthHint(ts, x, 64)
	if size == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}

	_PyBytesWriter_Init(&writer)
	str = _PyBytesWriter_Alloc(ts, &writer, size)
	if str < 0 {
		return NULL
	}
	writer.overallocate = 1
	size = writer.allocated

	/* Run the iterator to exhaustion */
	for i = 0; ; i++ {
		var item Value
		var value int

		/* Get the next item */
		item = PyIter_Next(ts, it)
		if item.IsNULL() {
			if PyErr_Occurred(ts) != nil {
				goto error
			}
			break
		}

		/* Interpret it as an int (__index__) */
		value = PyNumber_AsSsize_t(ts, item, nil)
		if value == -1 && PyErr_Occurred(ts) != nil {
			goto error
		}

		/* Range check */
		if value < 0 || value >= 256 {
			PyErr_SetString(ts, PyExc_ValueError,
				"bytes must be in range(0, 256)")
			goto error
		}

		/* Append the byte */
		if i >= size {
			str = _PyBytesWriter_Resize(ts, &writer, str, size+1)
			if str < 0 {
				return NULL
			}
			size = writer.allocated
		}
		_PyBytesWriter_AsString(&writer)[str] = byte(value)
		str++
	}

	return _PyBytesWriter_Finish(ts, &writer, str)

error:
	_PyBytesWriter_Dealloc(&writer)
	return NULL
}

// PyBytes_FromObject returns bytes(x) for an object x that supports the
// buffer protocol or is an iterable of ints in range(256).
func PyBytes_FromObject(ts *ThreadState, x Value) Value {
	var it, result Value

	if x.IsNULL() {
		PyErr_BadInternalCall(ts)
		return NULL
	}

	if PyBytes_CheckExact(x) {
		return x
	}

	/* Use the modern buffer interface */
	if PyObject_CheckBuffer(x) {
		return _PyBytes_FromBuffer(ts, x)
	}

	if PyList_CheckExact(x) {
		return _PyBytes_FromList(ts, x)
	}

	if PyTuple_CheckExact(x) {
		return _PyBytes_FromTuple(ts, x)
	}

	if !PyUnicode_Check(x) {
		it = PyObject_GetIter(ts, x)
		if !it.IsNULL() {
			result = _PyBytes_FromIterator(ts, it, x)
			return result
		}
		if !PyErr_ExceptionMatches(ts, PyExc_TypeError) {
			return NULL
		}
	}

	PyErr_Format(ts, PyExc_TypeError,
		"cannot convert '%.200s' object to bytes",
		Py_TYPE(x).TpName)
	return NULL
}

// orochi: bytes_alloc (the tp_alloc of bytes, PyType_GenericAlloc that
// sets ob_shash to -1) is left out: TypeObject has no tp_alloc, and
// bytes_subtype_new, which makes the instances of subclasses, sets
// ob_shash itself.
func bytes_subtype_new(ts *ThreadState, typ *TypeObject, tmp Value) Value {
	var pnew Value
	var n int

	n = PyBytes_GET_SIZE(tmp)
	pnew = PyType_GenericAlloc(ts, typ, n) // type->tp_alloc(type, n)
	if !pnew.IsNULL() {
		// orochi: the new object shares the bytes of tmp, which never
		// change, where C copies them.
		asBytes(pnew).obSval = PyBytes_AS_STRING(tmp)
		set_ob_shash(asBytes(pnew),
			get_ob_shash(asBytes(tmp)))
	}
	return pnew
}

const bytes_doc = "bytes(iterable_of_ints) -> bytes\n" +
	"bytes(string, encoding[, errors]) -> bytes\n" +
	"bytes(bytes_or_buffer) -> immutable copy of bytes_or_buffer\n" +
	"bytes(int) -> bytes object of size given by the parameter initialized with null bytes\n" +
	"bytes() -> empty bytes object\n" +
	"\n" +
	"Construct an immutable array of bytes from:\n" +
	"  - an iterable yielding integers in range(256)\n" +
	"  - a text string encoded using the specified encoding\n" +
	"  - any object implementing the buffer API.\n" +
	"  - an integer"

// PyBytes_Concat replaces *pv with *pv + w; on error it sets *pv to NULL.
//
// orochi: C resizes *pv in place when it holds the only reference to an
// exact bytes object (_PyObject_IsUniquelyReferenced); Go cannot know
// that, so it always takes the path of a shared object (bytes_concat),
// which gives the same bytes.
func PyBytes_Concat(ts *ThreadState, pv *Value, w Value) {
	if pv.IsNULL() {
		return
	}
	if w.IsNULL() {
		*pv = NULL
		return
	}

	{
		/* Multiple references, need to create new object */
		var v Value
		v = bytes_concat(ts, *pv, w)
		*pv = v
	}
}

// PyBytes_ConcatAndDel is PyBytes_Concat (orochi: there is no reference
// to w to drop).
func PyBytes_ConcatAndDel(ts *ThreadState, pv *Value, w Value) {
	PyBytes_Concat(ts, pv, w)
}

/* The following function breaks the notion that bytes are immutable:
   it changes the size of a bytes object.  You can think of it
   as creating a new bytes object and destroying the old one, only
   more efficiently.
   Note that if there's not enough memory to resize the bytes object, the
   original bytes object at *pv is deallocated, *pv is set to NULL, an "out of
   memory" exception is set, and -1 is returned.  Else (on success) 0 is
   returned, and the value in *pv may or may not be the same as on input.
   As always, an extra byte is allocated for a trailing \0 byte (newsize
   does *not* include that), and a trailing \0 byte is stored.
*/

// _PyBytes_Resize changes the size of the bytes object *pv to newsize.
//
// orochi: Go cannot know whether *pv holds the only reference to the
// object (_PyObject_IsUniquelyReferenced), and its bytes are an immutable
// string, so it always takes the path of C's PyObject_Realloc: *pv becomes
// a new object (never a singleton) with the first min(oldsize, newsize)
// bytes, the rest zero, and the hash not computed. The callers hold the
// only reference, as C's realloc path requires.
func _PyBytes_Resize(ts *ThreadState, pv *Value, newsize int) int {
	var v Value
	var sv *PyBytesObject
	v = *pv
	if !PyBytes_Check(v) || newsize < 0 {
		*pv = NULL
		PyErr_BadInternalCall(ts)
		return -1
	}
	oldsize := PyBytes_GET_SIZE(v)
	if oldsize == newsize {
		/* return early if newsize equals to v->ob_size */
		return 0
	}
	if oldsize == 0 {
		*pv = _PyBytes_FromSize(ts, newsize, 0)
		if pv.IsNULL() {
			return -1
		}
		return 0
	}
	if newsize == 0 {
		*pv = bytes_get_empty()
		return 0
	}

	if newsize > maxSsize-PyBytesObject_SIZE {
		*pv = NULL
		PyErr_SetString(ts, PyExc_OverflowError,
			"byte string is too large")
		return -1
	}

	// PyObject_Realloc(v, PyBytesObject_SIZE + newsize)
	if allocTooLarge(PyBytesObject_SIZE + newsize) {
		*pv = NULL
		PyErr_NoMemory(ts)
		return -1
	}
	b := make([]byte, newsize)
	copy(b, PyBytes_AS_STRING(v))
	if PyBytes_CheckExact(v) {
		sv = newBytesObject("")
	} else {
		// an instance of the subclass, with its layout
		sv = asBytes(PyType_GenericAlloc(ts, Py_TYPE(v), newsize))
	}
	sv.obSval = unsafe.String(unsafe.SliceData(b), newsize)
	*pv = valueOf(sv)
	set_ob_shash(sv, -1) /* invalidate cached hash value */
	return 0
}

// PyObject_Bytes is bytes(v) for the bytes(), __bytes__ and buffer cases
// (Objects/object.c; orochi: here, with the rest of bytes).
func PyObject_Bytes(ts *ThreadState, v Value) Value {
	var result, fn Value

	if v.IsNULL() {
		return PyBytes_FromString("<NULL>")
	}

	if PyBytes_CheckExact(v) {
		return v
	}

	fn = _PyObject_LookupSpecial(ts, v, _Py_ID.__bytes__)
	if !fn.IsNULL() {
		result = _PyObject_CallNoArgs(ts, fn)
		if result.IsNULL() {
			return NULL
		}
		if !PyBytes_Check(result) {
			PyErr_Format(ts, PyExc_TypeError,
				"%T.__bytes__() must return a bytes, not %T",
				v, result)
			return NULL
		}
		return result
	} else if PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyBytes_FromObject(ts, v)
}

/*********************** Bytes Iterator ****************************/

type striterobject struct {
	Object
	itIndex int
	itSeq   *PyBytesObject /* Set to NULL when iterator is exhausted */
}

func striter_next(ts *ThreadState, op Value) Value {
	it := cast[striterobject](op.O)
	var seq *PyBytesObject

	seq = it.itSeq
	if seq == nil {
		return NULL
	}

	if it.itIndex < len(seq.obSval) {
		c := seq.obSval[it.itIndex]
		it.itIndex++
		return _PyLong_FromUnsignedChar(c)
	}

	it.itSeq = nil
	return NULL
}

func striter_len(ts *ThreadState, op Value) Value {
	it := cast[striterobject](op.O)
	length := 0
	if it.itSeq != nil {
		length = len(it.itSeq.obSval) - it.itIndex
	}
	return PyLong_FromSsize_t(length)
}

// orochi: length_hint_doc, reduce_doc and setstate_doc, which C defines
// in each file that uses them, are setobject.go's and rangeobject.go's.

func striter_reduce(ts *ThreadState, op Value) Value {
	iter := _PyEval_GetBuiltin(ts, _Py_ID.iter)
	if iter.IsNULL() {
		return NULL // Py_BuildValue("N...", NULL, ...)
	}

	/* _PyEval_GetBuiltin can invoke arbitrary code,
	 * call must be before access of iterator pointers.
	 * see issue #101765 */
	it := cast[striterobject](op.O)
	if it.itSeq != nil {
		return PyTuple_Pack(iter, PyTuple_Pack(valueOf(it.itSeq)), PyLong_FromSsize_t(it.itIndex))
	} else {
		return PyTuple_Pack(iter, PyTuple_Pack(emptyTuple.value()))
	}
}

func striter_setstate(ts *ThreadState, op Value, state Value) Value {
	if _PyIter_CheckBounds(ts, 1) != 0 {
		return NULL
	}
	index := PyLong_AsSsize_t(ts, state)
	if index == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	it := cast[striterobject](op.O)
	if it.itSeq != nil {
		if index < 0 {
			index = 0
		} else if index > len(it.itSeq.obSval) {
			index = len(it.itSeq.obSval) /* iterator exhausted */
		}
		it.itIndex = index
	}
	return Py_None
}

var striter_methods = []PyMethodDef{
	{MlName: "__length_hint__", MlMeth: methNoargs(striter_len), MlFlags: METH_NOARGS, MlDoc: length_hint_doc},
	{MlName: "__reduce__", MlMeth: methNoargs(striter_reduce), MlFlags: METH_NOARGS, MlDoc: reduce_doc},
	{MlName: "__setstate__", MlMeth: methO(striter_setstate), MlFlags: METH_O, MlDoc: setstate_doc},
}

func bytes_iter(ts *ThreadState, seq Value) Value {
	var it *striterobject

	if !PyBytes_Check(seq) {
		PyErr_BadInternalCall(ts)
		return NULL
	}
	it = &striterobject{Object: Object{ObType: &PyBytesIter_Type}}
	it.itIndex = 0
	it.itSeq = asBytes(seq)
	return valueOf(it)
}

/* _PyBytesWriter API */

// orochi: OVERALLOCATE_FACTOR, which C defines for bytesobject.c and
// unicodeobject.c alike (4 outside Windows, where the writers overallocate
// by 25%), is unicode_format.go's.

// _PyBytesWriter builds a bytes object (or a bytearray) of a size not
// known in advance (Include/internal/pycore_bytesobject.h). orochi:
// C's pointer str into the buffer is the offset of its byte, and -1 is
// NULL.
type _PyBytesWriter struct {
	/* bytes, bytearray or NULL (when the small buffer is used) */
	buffer Value

	/* Number of allocated size. */
	allocated int

	/* Minimum number of allocated bytes,
	   incremented by _PyBytesWriter_Prepare() */
	min_size int

	/* If non-zero, use a bytearray instead of a bytes object for buffer. */
	use_bytearray int

	/* If non-zero, overallocate the buffer (default: 0).
	   This flag must be zero if use_bytearray is non-zero. */
	overallocate int

	/* Stack buffer */
	use_small_buffer int
	small_buffer     [512]byte
}

// _PyBytesWriter_Init initializes writer.
func _PyBytesWriter_Init(writer *_PyBytesWriter) {
	/* Set all attributes before small_buffer to 0 */
	writer.buffer = NULL
	writer.allocated = 0
	writer.min_size = 0
	writer.use_bytearray = 0
	writer.overallocate = 0
	writer.use_small_buffer = 0
}

// _PyBytesWriter_Dealloc releases the buffer of writer.
func _PyBytesWriter_Dealloc(writer *_PyBytesWriter) {
	writer.buffer = NULL
}

// _PyBytesWriter_AsString returns the memory of writer's buffer, all
// writer.allocated bytes of it (C's pointer to its start).
func _PyBytesWriter_AsString(writer *_PyBytesWriter) []byte {
	if writer.use_small_buffer != 0 {
		return writer.small_buffer[:]
	} else if writer.use_bytearray != 0 {
		return PyByteArray_AS_STRING(writer.buffer)
	} else {
		return bytesData(writer.buffer)
	}
}

// _PyBytesWriter_GetSize returns the number of bytes written before str.
func _PyBytesWriter_GetSize(writer *_PyBytesWriter, str int) int {
	return str
}

// _PyBytesWriter_Resize grows the buffer of writer to size bytes (more
// when overallocating) and returns the position str in it, or -1 with an
// exception set.
func _PyBytesWriter_Resize(ts *ThreadState, writer *_PyBytesWriter, str int, size int) int {
	var allocated, pos int

	allocated = size
	if writer.overallocate != 0 &&
		allocated <= (maxSsize-allocated/OVERALLOCATE_FACTOR) {
		/* overallocate to limit the number of realloc() */
		allocated += allocated / OVERALLOCATE_FACTOR
	}

	pos = _PyBytesWriter_GetSize(writer, str)
	if writer.use_small_buffer == 0 {
		if writer.use_bytearray != 0 {
			if PyByteArray_Resize(ts, writer.buffer, allocated) != 0 {
				goto error
			}
			/* writer->allocated can be smaller than writer->buffer->ob_alloc,
			   but we cannot use ob_alloc because bytes may need to be moved
			   to use the whole buffer. bytearray uses an internal optimization
			   to avoid moving or copying bytes when bytes are removed at the
			   beginning (ex: del bytearray[:1]). */
		} else {
			if _PyBytes_Resize(ts, &writer.buffer, allocated) != 0 {
				goto error
			}
		}
	} else {
		/* convert from stack buffer to bytes object buffer */
		if writer.use_bytearray != 0 {
			writer.buffer = PyByteArray_FromStringAndSize(ts, nil, allocated)
		} else {
			writer.buffer = PyBytes_FromStringAndSizeNULL(ts, allocated)
		}
		if writer.buffer.IsNULL() {
			goto error
		}

		if pos != 0 {
			var dest []byte
			if writer.use_bytearray != 0 {
				dest = PyByteArray_AS_STRING(writer.buffer)
			} else {
				dest = bytesData(writer.buffer)
			}
			copy(dest[:pos], writer.small_buffer[:pos])
		}

		writer.use_small_buffer = 0
	}
	writer.allocated = allocated

	str = pos
	return str

error:
	_PyBytesWriter_Dealloc(writer)
	return -1
}

// _PyBytesWriter_Prepare makes room in writer's buffer for size more
// bytes after str and returns the position str in it, or -1 with an
// exception set.
func _PyBytesWriter_Prepare(ts *ThreadState, writer *_PyBytesWriter, str int, size int) int {
	var new_min_size int

	if size == 0 {
		/* nothing to do */
		return str
	}

	if writer.min_size > maxSsize-size {
		PyErr_NoMemory(ts)
		_PyBytesWriter_Dealloc(writer)
		return -1
	}
	new_min_size = writer.min_size + size

	if new_min_size > writer.allocated {
		str = _PyBytesWriter_Resize(ts, writer, str, new_min_size)
	}

	writer.min_size = new_min_size
	return str
}

/* Allocate the buffer to write size bytes.
   Return the pointer to the beginning of buffer data.
   Raise an exception and return NULL on error. */

// _PyBytesWriter_Alloc makes the buffer of writer for size bytes and
// returns the position of its start, or -1 with an exception set. It is
// called once per writer.
func _PyBytesWriter_Alloc(ts *ThreadState, writer *_PyBytesWriter, size int) int {
	writer.use_small_buffer = 1
	writer.allocated = len(writer.small_buffer)
	return _PyBytesWriter_Prepare(ts, writer, 0, size)
}

// _PyBytesWriter_Finish returns the bytes object (or bytearray) of the
// bytes written before str, or NULL with an exception set.
func _PyBytesWriter_Finish(ts *ThreadState, writer *_PyBytesWriter, str int) Value {
	var size int
	var result Value

	size = _PyBytesWriter_GetSize(writer, str)
	if size == 0 && writer.use_bytearray == 0 {
		writer.buffer = NULL
		/* Get the empty byte string singleton */
		result = PyBytes_FromStringAndSizeNULL(ts, 0)
	} else if writer.use_small_buffer != 0 {
		if writer.use_bytearray != 0 {
			result = PyByteArray_FromStringAndSize(ts, writer.small_buffer[:size], size)
		} else {
			result = bytesCopy(writer.small_buffer[:size])
		}
	} else {
		result = writer.buffer
		writer.buffer = NULL

		if size != writer.allocated {
			if writer.use_bytearray != 0 {
				if PyByteArray_Resize(ts, result, size) != 0 {
					return NULL
				}
			} else {
				if _PyBytes_Resize(ts, &result, size) != 0 {
					return NULL
				}
			}
		}
	}
	return result
}

// _PyBytesWriter_WriteBytes writes bytes at str in writer's buffer and
// returns the position after them, or -1 with an exception set.
func _PyBytesWriter_WriteBytes[S ~string | ~[]byte](ts *ThreadState, writer *_PyBytesWriter, ptr int,
	bytes S) int {
	str := ptr
	size := len(bytes)

	str = _PyBytesWriter_Prepare(ts, writer, str, size)
	if str < 0 {
		return -1
	}

	copy(_PyBytesWriter_AsString(writer)[str:str+size], bytes)
	str += size

	return str
}

// _PyBytes_Repeat fills dest[:len_dest] with repeats of src[:len_src],
// which may be dest itself.
func _PyBytes_Repeat[S ~string | ~[]byte](dest []byte, len_dest int,
	src S, len_src int) {
	if len_dest == 0 {
		return
	}
	if len_src == 1 && len_dest <= 32 {
		c := src[0]
		for i := range dest[:len_dest] {
			dest[i] = c
		}
		return
	}
	copy(dest[:len_src], src[:len_src]) // a no-op when src is dest
	copied := len_src
	for copied < len_dest {
		bytes_to_copy := min(copied, len_dest-copied)
		copy(dest[copied:copied+bytes_to_copy], dest[:bytes_to_copy])
		copied += bytes_to_copy
	}
}

var bytes_slots = TypeSlots{
	PyNumberMethods: PyNumberMethods{
		NbRemainder: bytes_mod,
	},
	PySequenceMethods: PySequenceMethods{
		SqLength:   bytes_length,
		SqConcat:   bytes_concat,
		SqRepeat:   bytes_repeat,
		SqItem:     bytes_item,
		SqContains: bytes_contains,
	},
	PyMappingMethods: PyMappingMethods{
		MpLength:    bytes_length,
		MpSubscript: bytes_subscript,
	},
	PyBufferProcs: PyBufferProcs{
		BfGetbuffer: bytes_buffer_getbuffer,
	},
}

func init() {
	PyBytes_Type = TypeObject{
		TpName:      "bytes",
		TpBasicsize: PyBytesObject_SIZE,
		TpItemsize:  1, // sizeof(char)
		TpRepr:      bytes_repr,
		TypeSlots:   &bytes_slots,
		TpHash:      bytes_hash,
		TpStr:       bytes_str,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE |
			Py_TPFLAGS_BYTES_SUBCLASS |
			_Py_TPFLAGS_MATCH_SELF,
		TpDoc:         bytes_doc,
		TpRichcompare: bytes_richcompare,
		TpIter:        bytes_iter,
		TpMethods:     bytes_methods,
		TpNew:         bytes_new,
		TpVectorcall:  bytes_vectorcall,
		layout:        layoutOf[PyBytesObject](0),
	}
	PyBytesIter_Type = TypeObject{
		fastIter:    fastIterBytes,
		TpName:      "bytes_iterator",
		TpBasicsize: 32, // sizeof(striterobject)
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpIter:      PyObject_SelfIter,
		TpIternext:  striter_next,
		TpMethods:   striter_methods,
		layout:      layoutOf[striterobject](0),
	}
	registerStaticType(&PyBytes_Type)
	registerStaticType(&PyBytesIter_Type)
}
