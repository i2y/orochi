// Translates the core of Objects/bytesobject.c of CPython 3.14.6: the bytes
// type, its construction, repr, hash, comparison, sequence, mapping and
// buffer operations, PyBytes_Join and its iterator. orochi: the methods of
// bytes (and Objects/bytes_methods.c) come with the translation of
// stringlib (bytes_methods.go holds its join.h so far); the buffer protocol
// is in buffer.go.

package vm

import (
	"math"
	"strings"
	"unsafe"
)

// PyBytesObject is a bytes object.
type PyBytesObject struct {
	Object
	// obShash is the hash, or -1 until it is computed.
	obShash Py_hash_t
	// obSval holds the bytes.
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

// asBytes returns the bytes object v refers to.
func asBytes(v Value) *PyBytesObject { return cast[PyBytesObject](v.O) }

// PyBytes_AS_STRING returns the bytes of v.
func PyBytes_AS_STRING(v Value) string { return asBytes(v).obSval }

// PyBytes_GET_SIZE returns the length of v.
func PyBytes_GET_SIZE(v Value) int { return len(asBytes(v).obSval) }

// emptyBytes is the empty bytes object (CPython's
// Py_CONSTANT_EMPTY_BYTES).
var emptyBytes = &PyBytesObject{obShash: -1}

// characters holds the bytes objects of length 1.
var characters [256]*PyBytesObject

func init() {
	emptyBytes.ObType = &PyBytes_Type
	for i := range characters {
		characters[i] = &PyBytesObject{Object: Object{ObType: &PyBytes_Type}, obShash: -1, obSval: string([]byte{byte(i)})}
	}
}

// PyBytes_FromString returns a bytes object holding s (CPython's
// PyBytes_FromStringAndSize; a Go string carries its length).
func PyBytes_FromString(s string) Value {
	switch len(s) {
	case 0:
		return valueOf(emptyBytes)
	case 1:
		return valueOf(characters[s[0]])
	}
	return valueOf(&PyBytesObject{Object: Object{ObType: &PyBytes_Type}, obShash: -1, obSval: s})
}

// PyBytes_FromStringAndSize is PyBytes_FromString.
func PyBytes_FromStringAndSize(s string) Value { return PyBytes_FromString(s) }

// bytesFromSlice returns a bytes object that takes b, which the caller no
// longer changes.
func bytesFromSlice(b []byte) Value {
	if len(b) <= 1 {
		return PyBytes_FromString(string(b))
	}
	return PyBytes_FromString(unsafe.String(unsafe.SliceData(b), len(b)))
}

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

// PyBytesObject_SIZE is offsetof(PyBytesObject, ob_sval) + 1 of a 64-bit
// build (orochi: CPython's size, which __sizeof__ reports).
const PyBytesObject_SIZE = 33

// Return a reference to the immortal empty bytes string singleton.
func bytes_get_empty() Value {
	return valueOf(emptyBytes)
}

// newBytesObject returns a new bytes object (never a singleton) whose
// bytes are s.
func newBytesObject(s string) *PyBytesObject {
	return &PyBytesObject{Object: Object{ObType: &PyBytes_Type}, obShash: -1, obSval: s}
}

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
	b := make([]byte, size)
	op := newBytesObject(unsafe.String(unsafe.SliceData(b), size))
	return valueOf(op)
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

// bytesCopy is PyBytes_FromStringAndSize(str, size) where str points into
// the memory of another object (a string or a []byte): it copies the
// bytes, as C does.
func bytesCopy[S ~string | ~[]byte](s S) Value {
	size := len(s)
	if size == 1 {
		return valueOf(characters[s[0]])
	}
	if size == 0 {
		return bytes_get_empty()
	}
	b := make([]byte, size)
	copy(b, s)
	return valueOf(newBytesObject(unsafe.String(unsafe.SliceData(b), size)))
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
	if PyObject_GetBuffer(ts, obj, &view, PyBUF_SIMPLE) != 0 {
		return "", false
	}
	s := string(view.Buf[:view.Len])
	PyBuffer_Release(ts, &view)
	return s, true
}

// Py_hexdigits are the hexadecimal digits.
const Py_hexdigits = "0123456789abcdef"

// PyBytes_Repr returns the repr of the bytes object obj; with smartquotes
// it uses double quotes when the bytes contain single quotes but no double
// quotes.
func PyBytes_Repr(ts *ThreadState, obj Value, smartquotes bool) Value {
	s := asBytes(obj).obSval
	length := len(s)

	// Compute size of output string
	squotes, dquotes := 0, 0
	newsize := 3 // b''
	for i := 0; i < length; i++ {
		incr := 1
		switch s[i] {
		case '\'':
			squotes++
		case '"':
			dquotes++
		case '\\', '\t', '\n', '\r':
			incr = 2 // \C
		default:
			if s[i] < ' ' || s[i] >= 0x7f {
				incr = 4 // \xHH
			}
		}
		if newsize > math.MaxInt-incr {
			goto overflow
		}
		newsize += incr
	}
	{
		quote := byte('\'')
		if smartquotes && squotes != 0 && dquotes == 0 {
			quote = '"'
		}
		if squotes != 0 && quote == '\'' {
			if newsize > math.MaxInt-squotes {
				goto overflow
			}
			newsize += squotes
		}

		p := make([]byte, 0, newsize)
		p = append(p, 'b', quote)
		for i := 0; i < length; i++ {
			c := s[i]
			switch {
			case c == quote || c == '\\':
				p = append(p, '\\', c)
			case c == '\t':
				p = append(p, '\\', 't')
			case c == '\n':
				p = append(p, '\\', 'n')
			case c == '\r':
				p = append(p, '\\', 'r')
			case c < ' ' || c >= 0x7f:
				p = append(p, '\\', 'x', Py_hexdigits[(c&0xf0)>>4], Py_hexdigits[c&0xf])
			default:
				p = append(p, c)
			}
		}
		p = append(p, quote)
		return newStrData(unsafe.String(unsafe.SliceData(p), len(p)), PyUnicode_1BYTE_KIND, true).value()
	}

overflow:
	PyErr_SetString(ts, PyExc_OverflowError, "bytes object is too large to make repr")
	return NULL
}

// bytes_repr is repr(bytes).
func bytes_repr(ts *ThreadState, op Value) Value { return PyBytes_Repr(ts, op, true) }

// bytes_str is str(bytes), which warns under -b.
func bytes_str(ts *ThreadState, op Value) Value {
	if ts.interp.config.bytesWarning != 0 {
		if PyErr_WarnEx(ts, PyExc_BytesWarning, "str() on a bytes instance", 1) != 0 {
			return NULL
		}
	}
	return bytes_repr(ts, op)
}

// bytes_length is len(bytes).
func bytes_length(ts *ThreadState, self Value) int { return len(asBytes(self).obSval) }

// bytes_concat is bytes + other; it is also used by PyBytes_Concat.
func bytes_concat(ts *ThreadState, a, b Value) Value {
	va, okA := bytesLikeContents(ts, a)
	var vb string
	okB := false
	if okA {
		vb, okB = bytesLikeContents(ts, b)
	}
	if !okA || !okB {
		PyErr_Clear(ts)
		return PyErr_Format(ts, PyExc_TypeError, "can't concat %.100s to %.100s",
			Py_TYPE(b).TpName, Py_TYPE(a).TpName)
	}
	// Optimize end cases
	if len(va) == 0 && PyBytes_CheckExact(b) {
		return b
	}
	if len(vb) == 0 && PyBytes_CheckExact(a) {
		return a
	}
	if len(va) > math.MaxInt-len(vb) {
		return PyErr_NoMemory(ts)
	}
	return PyBytes_FromString(va + vb)
}

// bytes_repeat is bytes * n.
func bytes_repeat(ts *ThreadState, self Value, n int) Value {
	a := asBytes(self)
	if n < 0 {
		n = 0
	}
	// watch out for overflows: the size can overflow int, and the # of
	// bytes needed can overflow size_t
	if n > 0 && len(a.obSval) > math.MaxInt/n {
		PyErr_SetString(ts, PyExc_OverflowError, "repeated bytes are too long")
		return NULL
	}
	size := len(a.obSval) * n
	if size == len(a.obSval) && PyBytes_CheckExact(self) {
		return self
	}
	return PyBytes_FromString(strings.Repeat(a.obSval, n))
}

// _Py_bytes_contains is the in operator of bytes and bytearray: arg is an
// int in range(256) or a bytes-like object.
func _Py_bytes_contains(ts *ThreadState, str string, arg Value) int {
	ival := PyNumber_AsSsize_t(ts, arg, nil)
	if ival == -1 && PyErr_Occurred(ts) != nil {
		PyErr_Clear(ts)
		varg, ok := bytesLikeContents(ts, arg)
		if !ok {
			return -1
		}
		return b2i(strings.Contains(str, varg))
	}
	if ival < 0 || ival >= 256 {
		PyErr_SetString(ts, PyExc_ValueError, "byte must be in range(0, 256)")
		return -1
	}
	return b2i(strings.IndexByte(str, byte(ival)) >= 0)
}

// bytes_contains is the in operator of bytes.
func bytes_contains(ts *ThreadState, self, arg Value) int {
	return _Py_bytes_contains(ts, asBytes(self).obSval, arg)
}

// bytes_item is bytes[i].
func bytes_item(ts *ThreadState, self Value, i int) Value {
	a := asBytes(self)
	if i < 0 || i >= len(a.obSval) {
		PyErr_SetString(ts, PyExc_IndexError, "index out of range")
		return NULL
	}
	return MakeInt(int64(a.obSval[i]))
}

// bytes_richcompare compares bytes objects.
func bytes_richcompare(ts *ThreadState, aa, bb Value, op int) Value {
	// Make sure both arguments are strings.
	if !(PyBytes_Check(aa) && PyBytes_Check(bb)) {
		if ts.interp.config.bytesWarning != 0 && (op == Py_EQ || op == Py_NE) {
			if PyUnicode_Check(aa) || PyUnicode_Check(bb) {
				if PyErr_WarnEx(ts, PyExc_BytesWarning, "Comparison between bytes and string", 1) != 0 {
					return NULL
				}
			}
			if PyLong_Check(aa) || PyLong_Check(bb) {
				if PyErr_WarnEx(ts, PyExc_BytesWarning, "Comparison between bytes and int", 1) != 0 {
					return NULL
				}
			}
		}
		return Py_NotImplemented
	}
	a, b := asBytes(aa), asBytes(bb)
	if a == b {
		switch op {
		case Py_EQ, Py_LE, Py_GE:
			// a byte string is equal to itself
			return Py_True
		case Py_NE, Py_LT, Py_GT:
			return Py_False
		default:
			PyErr_BadArgument(ts)
			return NULL
		}
	} else if op == Py_EQ || op == Py_NE {
		eq := a.obSval == b.obSval
		return PyBool_FromLong(eq != (op == Py_NE))
	}
	c := strings.Compare(a.obSval[:min(len(a.obSval), len(b.obSval))], b.obSval[:min(len(a.obSval), len(b.obSval))])
	if c != 0 {
		return Py_RETURN_RICHCOMPARE(c, 0, op)
	}
	return Py_RETURN_RICHCOMPARE(len(a.obSval), len(b.obSval), op)
}

// bytes_hash is hash(bytes).
func bytes_hash(ts *ThreadState, self Value) Py_hash_t {
	a := asBytes(self)
	if a.obShash == -1 {
		// Can't fail
		a.obShash = Py_HashBuffer(&_Py_HashSecret, a.obSval)
	}
	return a.obShash
}

// bytes_subscript is bytes[index] and bytes[slice].
func bytes_subscript(ts *ThreadState, op, item Value) Value {
	self := asBytes(op)
	if _PyIndex_Check(item) {
		i := PyNumber_AsSsize_t(ts, item, PyExc_IndexError)
		if i == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		if i < 0 {
			i += len(self.obSval)
		}
		if i < 0 || i >= len(self.obSval) {
			PyErr_SetString(ts, PyExc_IndexError, "index out of range")
			return NULL
		}
		return MakeInt(int64(self.obSval[i]))
	} else if PySlice_Check(item) {
		var start, stop, step int
		if PySlice_Unpack(ts, item, &start, &stop, &step) < 0 {
			return NULL
		}
		slicelength := PySlice_AdjustIndices(len(self.obSval), &start, &stop, step)
		if slicelength <= 0 {
			return valueOf(emptyBytes)
		} else if start == 0 && step == 1 && slicelength == len(self.obSval) && PyBytes_CheckExact(op) {
			return op
		} else if step == 1 {
			return PyBytes_FromString(self.obSval[start : start+slicelength])
		}
		result := make([]byte, slicelength)
		for cur, i := start, 0; i < slicelength; cur, i = cur+step, i+1 {
			result[i] = self.obSval[cur]
		}
		return bytesFromSlice(result)
	}
	return PyErr_Format(ts, PyExc_TypeError, "byte indices must be integers or slices, not %.200s",
		Py_TYPE(item).TpName)
}

func bytes_buffer_getbuffer(ts *ThreadState, op Value, view *Py_buffer, flags int) int {
	self := asBytes(op)
	return PyBuffer_FillInfo(ts, view, op, unsafe.Slice(unsafe.StringData(self.obSval), len(self.obSval)),
		1, flags)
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

// bytes___bytes__ is bytes.__bytes__(): a copy for a subclass instance.
func bytes___bytes__(ts *ThreadState, self Value) Value {
	if PyBytes_CheckExact(self) {
		return self
	}
	return PyBytes_FromString(asBytes(self).obSval)
}

// bytes___getnewargs__ is bytes.__getnewargs__().
func bytes___getnewargs__(ts *ThreadState, self Value) Value {
	return PyTuple_Pack(PyBytes_FromString(asBytes(self).obSval))
}

// bytesNewParser parses the arguments of bytes().
var bytesNewParser = _PyArg_Parser{keywords: []string{"source", "encoding", "errors"}, fname: "bytes"}

// bytes_new is bytes.__new__.
func bytes_new(ts *ThreadState, t *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	var x, encodingObj, errorsObj Value
	var encoding, errors string
	haveEncoding, haveErrors := false, false
	if !_PyArg_UnpackKeywordsTo(ts, &bytesNewParser, args.ObItem, len(args.ObItem), kwargs, nil, 0, 3, 0,
		&x, &encodingObj, &errorsObj) {
		return NULL
	}
	if !encodingObj.IsNULL() {
		if !PyUnicode_Check(encodingObj) {
			_PyArg_BadArgument(ts, "bytes", "argument 'encoding'", "str", encodingObj)
			return NULL
		}
		s, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(encodingObj))
		if !ok {
			return NULL
		}
		if strings.IndexByte(s, 0) >= 0 {
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			return NULL
		}
		encoding, haveEncoding = s, true
	}
	if !errorsObj.IsNULL() {
		if !PyUnicode_Check(errorsObj) {
			_PyArg_BadArgument(ts, "bytes", "argument 'errors'", "str", errorsObj)
			return NULL
		}
		s, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(errorsObj))
		if !ok {
			return NULL
		}
		if strings.IndexByte(s, 0) >= 0 {
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			return NULL
		}
		errors, haveErrors = s, true
	}
	return bytes_new_impl(ts, t, x, encoding, haveEncoding, errors, haveErrors)
}

// bytes_new_impl makes a bytes object from x, encoded with encoding when
// one is given.
func bytes_new_impl(ts *ThreadState, t *TypeObject, x Value, encoding string, haveEncoding bool, errors string, haveErrors bool) Value {
	var bytes Value
	if x.IsNULL() {
		if haveEncoding || haveErrors {
			if haveEncoding {
				PyErr_SetString(ts, PyExc_TypeError, "encoding without a string argument")
			} else {
				PyErr_SetString(ts, PyExc_TypeError, "errors without a string argument")
			}
			return NULL
		}
		bytes = valueOf(emptyBytes)
	} else if haveEncoding {
		// Encode via the codec registry
		if !PyUnicode_Check(x) {
			PyErr_SetString(ts, PyExc_TypeError, "encoding without a string argument")
			return NULL
		}
		bytes = PyUnicode_AsEncodedString(ts, x, cstr(encoding), cstring{errors, haveErrors})
	} else if haveErrors {
		if PyUnicode_Check(x) {
			PyErr_SetString(ts, PyExc_TypeError, "string argument without an encoding")
		} else {
			PyErr_SetString(ts, PyExc_TypeError, "errors without a string argument")
		}
		return NULL
	} else if fn := _PyObject_LookupSpecial(ts, x, internedStr(ts, "__bytes__")); !fn.IsNULL() {
		// We'd like to call PyObject_Bytes here, but we need to check for
		// an integer argument before deferring to PyBytes_FromObject,
		// something PyObject_Bytes doesn't do.
		bytes = _PyObject_CallNoArgs(ts, fn)
		if bytes.IsNULL() {
			return NULL
		}
		if !PyBytes_Check(bytes) {
			return PyErr_Format(ts, PyExc_TypeError, "__bytes__ returned non-bytes (type %.200s)",
				Py_TYPE(bytes).TpName)
		}
	} else if PyErr_Occurred(ts) != nil {
		return NULL
	} else if PyUnicode_Check(x) {
		PyErr_SetString(ts, PyExc_TypeError, "string argument without an encoding")
		return NULL
	} else if _PyIndex_Check(x) {
		// Is it an integer?
		size := PyNumber_AsSsize_t(ts, x, PyExc_OverflowError)
		if size == -1 && PyErr_Occurred(ts) != nil {
			if !PyErr_ExceptionMatches(ts, PyExc_TypeError) {
				return NULL
			}
			PyErr_Clear(ts) // fall through
			bytes = PyBytes_FromObject(ts, x)
		} else {
			if size < 0 {
				PyErr_SetString(ts, PyExc_ValueError, "negative count")
				return NULL
			}
			bytes = bytesFromSlice(make([]byte, size))
		}
	} else {
		bytes = PyBytes_FromObject(ts, x)
	}
	if !bytes.IsNULL() && t != &PyBytes_Type {
		bytes = bytes_subtype_new(ts, t, bytes)
	}
	return bytes
}

// byteOf converts item to a byte value, raising ValueError out of
// range(256).
func byteOf(ts *ThreadState, item Value) (byte, bool) {
	value := PyNumber_AsSsize_t(ts, item, nil)
	if value == -1 && PyErr_Occurred(ts) != nil {
		return 0, false
	}
	if value < 0 || value >= 256 {
		PyErr_SetString(ts, PyExc_ValueError, "bytes must be in range(0, 256)")
		return 0, false
	}
	return byte(value), true
}

// _PyBytes_FromList makes bytes of the ints of the list x.
func _PyBytes_FromList(ts *ThreadState, x Value) Value {
	l := asList(x)
	str := make([]byte, 0, len(l.ObItem))
	for i := 0; i < len(l.ObItem); i++ {
		b, ok := byteOf(ts, l.ObItem[i])
		if !ok {
			return NULL
		}
		str = append(str, b)
	}
	return bytesFromSlice(str)
}

// _PyBytes_FromTuple makes bytes of the ints of the tuple x.
func _PyBytes_FromTuple(ts *ThreadState, x Value) Value {
	t := asTuple(x)
	str := make([]byte, len(t.ObItem))
	for i, item := range t.ObItem {
		b, ok := byteOf(ts, item)
		if !ok {
			return NULL
		}
		str[i] = b
	}
	return bytesFromSlice(str)
}

// _PyBytes_FromIterator makes bytes of the ints that the iterator it of x
// yields.
func _PyBytes_FromIterator(ts *ThreadState, it, x Value) Value {
	// For iterator version, create a bytes object and resize as needed
	size := PyObject_LengthHint(ts, x, 64)
	if size == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	str := make([]byte, 0, size)
	// Run the iterator to exhaustion
	for {
		// Get the next item
		item := PyIter_Next(ts, it)
		if item.IsNULL() {
			if PyErr_Occurred(ts) != nil {
				return NULL
			}
			break
		}
		// Interpret it as an int (__index__)
		b, ok := byteOf(ts, item)
		if !ok {
			return NULL
		}
		// Append the byte
		str = append(str, b)
	}
	return bytesFromSlice(str)
}

// PyBytes_FromObject makes bytes of x: a bytes-like object, or an iterable
// of ints in range(256).
func PyBytes_FromObject(ts *ThreadState, x Value) Value {
	if x.IsNULL() {
		PyErr_BadInternalCall(ts)
		return NULL
	}
	if PyBytes_CheckExact(x) {
		return x
	}
	// Use the modern buffer interface
	if PyObject_CheckBuffer(x) {
		s, ok := bytesLikeContents(ts, x)
		if !ok {
			return NULL
		}
		return PyBytes_FromString(s)
	}
	if PyList_CheckExact(x) {
		return _PyBytes_FromList(ts, x)
	}
	if PyTuple_CheckExact(x) {
		return _PyBytes_FromTuple(ts, x)
	}
	if !PyUnicode_Check(x) {
		it := PyObject_GetIter(ts, x)
		if !it.IsNULL() {
			return _PyBytes_FromIterator(ts, it, x)
		}
		if !PyErr_ExceptionMatches(ts, PyExc_TypeError) {
			return NULL
		}
	}
	return PyErr_Format(ts, PyExc_TypeError, "cannot convert '%.200s' object to bytes", Py_TYPE(x).TpName)
}

// bytes_subtype_new makes an instance of the bytes subclass t with the
// bytes of tmp.
func bytes_subtype_new(ts *ThreadState, t *TypeObject, tmp Value) Value {
	pnew := PyType_GenericAlloc(ts, t, len(asBytes(tmp).obSval))
	if !pnew.IsNULL() {
		b := asBytes(pnew)
		b.obSval = asBytes(tmp).obSval
		b.obShash = asBytes(tmp).obShash
	}
	return pnew
}

// PyObject_Bytes is bytes(v) for the bytes(), __bytes__ and buffer cases.
func PyObject_Bytes(ts *ThreadState, v Value) Value {
	if v.IsNULL() {
		return PyBytes_FromString("<NULL>")
	}
	if PyBytes_CheckExact(v) {
		return v
	}
	fn := _PyObject_LookupSpecial(ts, v, internedStr(ts, "__bytes__"))
	if !fn.IsNULL() {
		result := _PyObject_CallNoArgs(ts, fn)
		if result.IsNULL() {
			return NULL
		}
		if !PyBytes_Check(result) {
			return PyErr_Format(ts, PyExc_TypeError, "__bytes__ returned non-bytes (type %.200s)",
				Py_TYPE(result).TpName)
		}
		return result
	} else if PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyBytes_FromObject(ts, v)
}

// striterobject is iter(bytes).
type striterobject struct {
	Object
	itIndex int
	itSeq   *PyBytesObject // set to nil when iterator is exhausted
}

// striter_next returns the next byte as an int.
func striter_next(ts *ThreadState, op Value) Value {
	it := cast[striterobject](op.O)
	seq := it.itSeq
	if seq == nil {
		return NULL
	}
	if it.itIndex < len(seq.obSval) {
		c := seq.obSval[it.itIndex]
		it.itIndex++
		return MakeInt(int64(c))
	}
	it.itSeq = nil
	return NULL
}

// striter_len is the iterator's __length_hint__().
func striter_len(ts *ThreadState, op Value) Value {
	it := cast[striterobject](op.O)
	length := 0
	if it.itSeq != nil {
		length = len(it.itSeq.obSval) - it.itIndex
	}
	return MakeInt(int64(length))
}

// striter_reduce is the iterator's __reduce__().
func striter_reduce(ts *ThreadState, op Value) Value {
	iter := _PyEval_GetBuiltin(ts, internedStr(ts, "iter"))
	if iter.IsNULL() {
		return NULL
	}
	// _PyEval_GetBuiltin can invoke arbitrary code, call must be before
	// access of iterator pointers. see issue #101765
	it := cast[striterobject](op.O)
	if it.itSeq != nil {
		return PyTuple_Pack(iter, PyTuple_Pack(valueOf(it.itSeq)), MakeInt(int64(it.itIndex)))
	}
	return PyTuple_Pack(iter, PyTuple_Pack(emptyTuple.value()))
}

// striter_setstate is the iterator's __setstate__().
func striter_setstate(ts *ThreadState, op, state Value) Value {
	index := PyLong_AsSsize_t(ts, state)
	if index == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	it := cast[striterobject](op.O)
	if it.itSeq != nil {
		if index < 0 {
			index = 0
		} else if index > len(it.itSeq.obSval) {
			index = len(it.itSeq.obSval) // iterator exhausted
		}
		it.itIndex = index
	}
	return Py_None
}

// bytes_iter is iter(bytes).
func bytes_iter(ts *ThreadState, seq Value) Value {
	if !PyBytes_Check(seq) {
		PyErr_BadInternalCall(ts)
		return NULL
	}
	return valueOf(&striterobject{Object: Object{ObType: &PyBytesIter_Type}, itSeq: asBytes(seq)})
}

func init() {
	PyBytes_Type = TypeObject{
		TpName:      "bytes",
		TpBasicsize: 33,
		TpItemsize:  1,
		TpRepr:      bytes_repr,
		TpHash:      bytes_hash,
		TpStr:       bytes_str,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_BYTES_SUBCLASS | _Py_TPFLAGS_MATCH_SELF,
		TpDoc: "bytes(iterable_of_ints) -> bytes\n" +
			"bytes(string, encoding[, errors]) -> bytes\n" +
			"bytes(bytes_or_buffer) -> immutable copy of bytes_or_buffer\n" +
			"bytes(int) -> bytes object of size given by the parameter initialized with null bytes\n" +
			"bytes() -> empty bytes object\n" +
			"\n" +
			"Construct an immutable array of bytes from:\n" +
			"  - an iterable yielding integers in range(256)\n" +
			"  - a text string encoded using the specified encoding\n" +
			"  - any object implementing the buffer API.\n" +
			"  - an integer",
		TpRichcompare: bytes_richcompare,
		TpIter:        bytes_iter,
		TpMethods: []PyMethodDef{
			{MlName: "__getnewargs__", MlMeth: methNoargs(bytes___getnewargs__), MlFlags: METH_NOARGS},
			{MlName: "__bytes__", MlMeth: methNoargs(bytes___bytes__), MlFlags: METH_NOARGS,
				MlDoc: "Convert this value to exact type bytes."},
		},
		TpNew: bytes_new,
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
		layout: layoutOf[PyBytesObject](0),
	}
	PyBytesIter_Type = TypeObject{
		TpName:      "bytes_iterator",
		TpBasicsize: 32,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpIter:      PyObject_SelfIter,
		TpIternext:  striter_next,
		TpMethods: []PyMethodDef{
			{MlName: "__length_hint__", MlMeth: methNoargs(striter_len), MlFlags: METH_NOARGS,
				MlDoc: "Private method returning an estimate of len(list(it))."},
			{MlName: "__reduce__", MlMeth: methNoargs(striter_reduce), MlFlags: METH_NOARGS,
				MlDoc: "Return state information for pickling."},
			{MlName: "__setstate__", MlMeth: methO(striter_setstate), MlFlags: METH_O,
				MlDoc: "Set state information for unpickling."},
		},
		layout: layoutOf[striterobject](0),
	}
	registerStaticType(&PyBytes_Type)
	registerStaticType(&PyBytesIter_Type)
}
