// Translates from Objects/unicodeobject.c and Objects/stringlib/codecs.h of
// CPython 3.15.3: PyUnicode_AsEncodedString, PyUnicode_FromEncodedObject
// and PyUnicode_Decode, which run UTF-8, UTF-16, UTF-32, ASCII and Latin-1
// directly and the other codecs through the codec registry (codecs.go);
// the UTF-8, ASCII and Latin-1 codecs; the error handling of the codecs
// (_Py_GetErrorHandler, the exceptions and the calls of the error
// handlers); and the file system codec. The other codecs are in
// unicode_codecs2.go.
//
// orochi: the UTF-8, ASCII and Latin-1 codecs are written more
// freely than the other translations (the encoders append to a []byte
// where C's write into a _PyBytesWriter; see utf8_encoder).
// A const char *encoding or errors that may be NULL is a cstring
// (cstring.go).

package vm

import (
	"strconv"
	"strings"
	"unsafe"
)

// Py_UNICODE_REPLACEMENT_CHARACTER is U+FFFD, the official REPLACEMENT
// CHARACTER (Include/cpython/unicodeobject.h).
const Py_UNICODE_REPLACEMENT_CHARACTER rune = 0xFFFD

// _Py_error_handler names the built-in error handlers.
type _Py_error_handler int

const (
	_Py_ERROR_UNKNOWN _Py_error_handler = iota
	_Py_ERROR_STRICT
	_Py_ERROR_SURROGATEESCAPE
	_Py_ERROR_REPLACE
	_Py_ERROR_IGNORE
	_Py_ERROR_BACKSLASHREPLACE
	_Py_ERROR_SURROGATEPASS
	_Py_ERROR_XMLCHARREFREPLACE
	_Py_ERROR_OTHER
)

// _Py_GetErrorHandler returns the built-in error handler errors names
// (NULL is strict).
func _Py_GetErrorHandler(errors cstring) _Py_error_handler {
	if errors.isNULL() || errors.s == "strict" {
		return _Py_ERROR_STRICT
	}
	switch errors.s {
	case "surrogateescape":
		return _Py_ERROR_SURROGATEESCAPE
	case "replace":
		return _Py_ERROR_REPLACE
	case "ignore":
		return _Py_ERROR_IGNORE
	case "backslashreplace":
		return _Py_ERROR_BACKSLASHREPLACE
	case "surrogatepass":
		return _Py_ERROR_SURROGATEPASS
	case "xmlcharrefreplace":
		return _Py_ERROR_XMLCHARREFREPLACE
	}
	return _Py_ERROR_OTHER
}

// _Py_normalize_encoding normalizes an encoding name like
// encodings.normalize_encoding(): each run of characters other than ASCII
// letters, digits and dots becomes one underscore, leading ones dropped,
// and it lowercases the letters when to_lower is true. As C's loop, it
// stops at a NUL. It returns false when the result has more than maxLen
// bytes.
func _Py_normalize_encoding(encoding string, maxLen int, to_lower bool) (string, bool) {
	lower := make([]byte, 0, maxLen)
	punct := false
	for i := 0; i < len(encoding); i++ {
		c := encoding[i]
		if c == 0 {
			break
		}
		if Py_ISALNUM(c) || c == '.' {
			if punct && len(lower) != 0 {
				if len(lower) == maxLen {
					return "", false
				}
				lower = append(lower, '_')
			}
			punct = false
			if len(lower) == maxLen {
				return "", false
			}
			if to_lower {
				c = Py_TOLOWER(c)
			}
			lower = append(lower, c)
		} else {
			punct = true
		}
	}
	return string(lower), true
}

// Py_ISALNUM reports whether c is an ASCII letter or digit.
func Py_ISALNUM(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9'
}

// Py_TOLOWER lowercases the ASCII letter c.
func Py_TOLOWER(c byte) byte {
	if 'A' <= c && c <= 'Z' {
		return c + ('a' - 'A')
	}
	return c
}

// Py_TOUPPER uppercases the ASCII letter c.
func Py_TOUPPER(c byte) byte {
	if 'a' <= c && c <= 'z' {
		return c - ('a' - 'A')
	}
	return c
}

// PyUnicode_AsEncodedString encodes the str unicode with encoding (NULL is
// UTF-8) and the error handler errors (NULL is strict): UTF-8, UTF-16,
// UTF-32, ASCII and Latin-1 directly, the other codecs through the codec
// registry (_PyCodec_EncodeText).
func PyUnicode_AsEncodedString(ts *ThreadState, unicode Value, encoding, errors cstring) Value {
	var v Value

	if !PyUnicode_Check(unicode) {
		PyErr_BadArgument(ts)
		return NULL
	}

	if unicode_check_encoding_errors(ts, encoding, errors) < 0 {
		return NULL
	}

	if encoding.isNULL() {
		return _PyUnicode_AsUTF8String(ts, unicode, errors)
	}

	/* Shortcuts for common default encodings */
	switch encodingOf(encoding.s) {
	case encodingUTF8:
		return _PyUnicode_AsUTF8String(ts, unicode, errors)
	case encodingUTF16:
		return _PyUnicode_EncodeUTF16(ts, unicode, errors, 0)
	case encodingUTF32:
		return _PyUnicode_EncodeUTF32(ts, unicode, errors, 0)
	case encodingASCII:
		return _PyUnicode_AsASCIIString(ts, unicode, errors)
	case encodingLatin1:
		return _PyUnicode_AsLatin1String(ts, unicode, errors)
	}

	/* Encode via the codec registry */
	v = _PyCodec_EncodeText(ts, unicode, encoding, errors)
	if v.IsNULL() {
		return NULL
	}

	/* The normal path */
	if PyBytes_Check(v) {
		return v
	}

	/* If the codec returns a buffer, raise a warning and convert to bytes */
	if PyByteArray_Check(v) {
		if PyErr_WarnFormat(ts, PyExc_RuntimeWarning, 1,
			"encoder %s returned bytearray instead of bytes; "+
				"use codecs.encode() to encode to arbitrary types",
			encoding.s) != 0 {
			return NULL
		}
		return PyBytes_FromStringAndSize(string(PyByteArray_AS_STRING(v)[:PyByteArray_GET_SIZE(v)]))
	}

	PyErr_Format(ts, PyExc_TypeError,
		"'%.400s' encoder returned '%.400s' instead of 'bytes'; "+
			"use codecs.encode() to encode to arbitrary types",
		encoding.s,
		Py_TYPE(v).TpName)
	return NULL
}

// _PyUnicode_AsUTF8String encodes unicode to UTF-8.
func _PyUnicode_AsUTF8String(ts *ThreadState, unicode Value, errors cstring) Value {
	return unicode_encode_utf8(ts, unicode, _Py_ERROR_UNKNOWN, errors)
}

// PyUnicode_AsUTF8String encodes unicode to UTF-8, strictly.
func PyUnicode_AsUTF8String(ts *ThreadState, unicode Value) Value {
	return _PyUnicode_AsUTF8String(ts, unicode, cstring{})
}

// unicode_encode_utf8 encodes unicode to UTF-8, passing its runs of
// surrogates to the error handler.
func unicode_encode_utf8(ts *ThreadState, unicode Value, error_handler _Py_error_handler,
	errors cstring) Value {
	if !PyUnicode_Check(unicode) {
		PyErr_BadArgument(ts)
		return NULL
	}

	// orochi: PyUnicode_UTF8(unicode) is the data of an ASCII string, the
	// only one that keeps its UTF-8 (see unicode_fill_utf8).
	if s := asStr(unicode); PyUnicode_IS_ASCII(s) {
		if s.isPart() && copyFits(len(s.data)) {
			return bytesCopy(s.data) // bytes have no note of more memory
		}
		return PyBytes_FromStringAndSize(s.data)
	}

	if end, ok := encodeUTF8(asStr(unicode)); ok {
		return bytesFromSlice(end)
	}
	end, ok := utf8_encoder(ts, asStr(unicode), error_handler, errors)
	if !ok {
		return NULL
	}
	// _PyBytesWriter_Finish(&writer, end), which puts the bytes in an
	// object of their size
	return bytesCopy(end)
}

// unicode_fill_utf8 encodes unicode, which is not ASCII, to UTF-8 with the
// strict error handler: a run of surrogates raises UnicodeEncodeError
// ("surrogates not allowed") over the whole run. It returns 0, or -1 with
// the exception set. orochi: C keeps the UTF-8 in the object
// (PyUnicode_SET_UTF8), where PyUnicode_UTF8 then finds it; a str of
// orochi keeps the UTF-8 of an ASCII string only (its data), so this
// returns the UTF-8 in *utf8, and the next call makes it again.
func unicode_fill_utf8(ts *ThreadState, unicode *StrObject, utf8 *string) int {
	// assert(!PyUnicode_IS_ASCII(unicode))
	if end, ok := encodeUTF8(unicode); ok {
		*utf8 = unsafe.String(unsafe.SliceData(end), len(end))
		return 0
	}
	end, ok := utf8_encoder(ts, unicode, _Py_ERROR_STRICT, cstring{})
	if !ok {
		return -1
	}
	*utf8 = string(end) // memcpy(cache, start, len)
	return 0
}

// utf8_encoder is STRINGLIB(utf8_encoder) of Objects/stringlib/codecs.h,
// for the three kinds of unicode (ucs1lib_, ucs2lib_ and
// ucs4lib_utf8_encoder): it encodes the code points of unicode to UTF-8
// and passes each run of surrogates to the error handler error_handler
// (_Py_GetErrorHandler(errors) when it is _Py_ERROR_UNKNOWN). orochi: it
// appends to a []byte, made with the capacity C's _PyBytesWriter_Alloc
// asks for, where C writes into a _PyBytesWriter (so it keeps no
// overallocate flag and no min_size), and returns the bytes and true, or
// nil and false where C returns NULL.
func utf8_encoder(ts *ThreadState, unicode *StrObject, error_handler _Py_error_handler,
	errors cstring) ([]byte, bool) {
	kind := int(unicode.kind)
	data := unicode.data
	size := PyUnicode_GET_LENGTH(unicode)
	var i int // index into data of next input character
	var error_handler_obj Value
	var exc Value
	var rep Value
	var max_char_size int
	switch kind {
	case PyUnicode_1BYTE_KIND:
		max_char_size = 2
	case PyUnicode_2BYTE_KIND:
		max_char_size = 3
	default: // PyUnicode_4BYTE_KIND
		max_char_size = 4
	}

	// assert(size >= 0)
	if size > maxSsize/max_char_size {
		/* integer overflow */
		PyErr_NoMemory(ts)
		return nil, false
	}

	// _PyBytesWriter_Alloc(writer, size * max_char_size): its bytes object
	// fails with MemoryError past allocTooLarge (_PyBytes_FromSize).
	if allocTooLarge(PyBytesObject_SIZE + size*max_char_size) {
		PyErr_NoMemory(ts)
		return nil, false
	}
	p := make([]byte, 0, size*max_char_size)

	for i = 0; i < size; {
		ch := PyUnicode_READ(kind, data, i)
		i++

		if ch < 0x80 {
			/* Encode ASCII */
			p = append(p, byte(ch))
		} else if kind == PyUnicode_1BYTE_KIND || ch < 0x0800 {
			/* Encode Latin-1 */
			p = append(p, byte(0xc0|(ch>>6)), byte(0x80|(ch&0x3f)))
		} else if Py_UNICODE_IS_SURROGATE(ch) {
			var startpos, endpos, newpos int
			var k int
			if error_handler == _Py_ERROR_UNKNOWN {
				error_handler = _Py_GetErrorHandler(errors)
			}

			startpos = i - 1
			endpos = startpos + 1

			for (endpos < size) && Py_UNICODE_IS_SURROGATE(PyUnicode_READ(kind, data, endpos)) {
				endpos++
			}

			switch error_handler {
			case _Py_ERROR_REPLACE:
				for k = startpos; k < endpos; k++ { // memset(p, '?', endpos - startpos)
					p = append(p, '?')
				}
				fallthrough
			case _Py_ERROR_IGNORE:
				i += (endpos - startpos - 1)

			case _Py_ERROR_SURROGATEPASS:
				for k = startpos; k < endpos; k++ {
					ch = PyUnicode_READ(kind, data, k)
					p = append(p, byte(0xe0|(ch>>12)), byte(0x80|((ch>>6)&0x3f)), byte(0x80|(ch&0x3f)))
				}
				i += (endpos - startpos - 1)

			case _Py_ERROR_BACKSLASHREPLACE:
				p = backslashreplace(ts, p, unicode, startpos, endpos, (size-endpos)*max_char_size)
				if p == nil {
					return nil, false
				}
				i += (endpos - startpos - 1)

			case _Py_ERROR_XMLCHARREFREPLACE:
				p = xmlcharrefreplace(ts, p, unicode, startpos, endpos, (size-endpos)*max_char_size)
				if p == nil {
					return nil, false
				}
				i += (endpos - startpos - 1)

			case _Py_ERROR_SURROGATEESCAPE:
				for k = startpos; k < endpos; k++ {
					ch = PyUnicode_READ(kind, data, k)
					if !(0xDC80 <= ch && ch <= 0xDCFF) {
						break
					}
					p = append(p, byte(ch&0xff))
				}
				if k >= endpos {
					i += (endpos - startpos - 1)
					break
				}
				startpos = k
				// assert(startpos < endpos)
				fallthrough
			default:
				rep = unicode_encode_call_errorhandler(ts,
					errors, &error_handler_obj, "utf-8", "surrogates not allowed",
					unicode, &exc, startpos, endpos, &newpos)
				if rep.IsNULL() {
					return nil, false // goto error
				}

				// orochi: _PyBytesWriter_Prepare, with room for the characters
				// that are left.
				p = bytesRoom(ts, p, replacementSize(rep)+(size-newpos)*max_char_size)
				if p == nil {
					return nil, false
				}
				if PyBytes_Check(rep) {
					p = append(p, PyBytes_AS_STRING(rep)...)
				} else {
					/* rep is unicode */
					if !PyUnicode_IS_ASCII(asStr(rep)) {
						raise_encode_exception(ts, &exc, "utf-8", unicode,
							startpos, endpos,
							"surrogates not allowed")
						return nil, false // goto error
					}

					p = append(p, asStr(rep).data...)
				}

				i = newpos
			}
		} else if kind == PyUnicode_2BYTE_KIND || ch < 0x10000 {
			p = append(p, byte(0xe0|(ch>>12)), byte(0x80|((ch>>6)&0x3f)), byte(0x80|(ch&0x3f)))
		} else { /* ch >= 0x10000 */
			// assert(ch <= MAX_UNICODE)
			/* Encode UCS4 Unicode ordinals */
			p = append(p, byte(0xf0|(ch>>18)), byte(0x80|((ch>>12)&0x3f)),
				byte(0x80|((ch>>6)&0x3f)), byte(0x80|(ch&0x3f)))
		}
	}

	return p, true
}

// replacementSize is the number of bytes of rep, the bytes or the ASCII str that
// an error handler of an encoder returned.
func replacementSize(rep Value) int {
	if PyBytes_Check(rep) {
		return PyBytes_GET_SIZE(rep)
	}
	return PyUnicode_GET_LENGTH(asStr(rep))
}

// backslashreplace appends the \x, \u or \U escapes of the code points
// start to end of s to p and leaves room for rest more bytes. It returns nil with
// MemoryError set when there is not enough memory.
func backslashreplace(ts *ThreadState, p []byte, s *StrObject, start, end, rest int) []byte {
	for i := start; i < end; i++ {
		if p = bytesRoom(ts, p, 10); p == nil {
			return nil
		}
		ch := PyUnicode_READ(int(s.kind), s.data, i)
		switch {
		case ch < 0x100:
			p = append(p, '\\', 'x', Py_hexdigits[(ch>>4)&0xf], Py_hexdigits[ch&0xf])
		case ch < 0x10000:
			p = append(p, '\\', 'u', Py_hexdigits[(ch>>12)&0xf], Py_hexdigits[(ch>>8)&0xf],
				Py_hexdigits[(ch>>4)&0xf], Py_hexdigits[ch&0xf])
		default:
			p = append(p, '\\', 'U', '0', '0', Py_hexdigits[(ch>>20)&0xf], Py_hexdigits[(ch>>16)&0xf],
				Py_hexdigits[(ch>>12)&0xf], Py_hexdigits[(ch>>8)&0xf], Py_hexdigits[(ch>>4)&0xf], Py_hexdigits[ch&0xf])
		}
	}
	return bytesRoom(ts, p, rest)
}

// xmlcharrefreplace appends the XML character references (&#N;) of the
// code points start to end of s to p, as backslashreplace does.
func xmlcharrefreplace(ts *ThreadState, p []byte, s *StrObject, start, end, rest int) []byte {
	for i := start; i < end; i++ {
		if p = bytesRoom(ts, p, 10); p == nil {
			return nil
		}
		p = append(p, '&', '#')
		p = strconv.AppendInt(p, int64(PyUnicode_READ(int(s.kind), s.data, i)), 10)
		p = append(p, ';')
	}
	return bytesRoom(ts, p, rest)
}

// unicode_encode_ucs1 encodes unicode to Latin-1 (limit 256) or ASCII
// (limit 128).
func unicode_encode_ucs1(ts *ThreadState, unicode Value, errors cstring, limit rune) Value {
	s := asStr(unicode)
	encoding, reason := "ascii", "ordinal not in range(128)"
	if limit == 256 {
		encoding, reason = "latin-1", "ordinal not in range(256)"
	}
	errorHandler := _Py_ERROR_UNKNOWN
	var error_handler_obj Value
	var exc Value
	size := PyUnicode_GET_LENGTH(s)
	if size == 0 {
		return valueOf(emptyBytes)
	}
	if largeRefused(ts, size) {
		return NULL
	}
	str := make([]byte, 0, size) // always with room for the characters that are left
	for pos := 0; pos < size; {
		ch := PyUnicode_READ(int(s.kind), s.data, pos)
		// can we encode this?
		if ch < limit {
			str = append(str, byte(ch))
			pos++
			continue
		}
		// startpos for collecting unencodable chars
		collstart := pos
		collend := collstart + 1
		// find all unecodable characters
		for collend < size && PyUnicode_READ(int(s.kind), s.data, collend) >= limit {
			collend++
		}
		// cache callback name lookup (if not done yet, i.e. it's the first
		// error)
		if errorHandler == _Py_ERROR_UNKNOWN {
			errorHandler = _Py_GetErrorHandler(errors)
		}

		switch errorHandler {
		case _Py_ERROR_STRICT:
			raise_encode_exception(ts, &exc, encoding, s, collstart, collend, reason)
			return NULL

		case _Py_ERROR_REPLACE:
			for k := collstart; k < collend; k++ { // memset
				str = append(str, '?')
			}
			fallthrough
		case _Py_ERROR_IGNORE:
			pos = collend

		case _Py_ERROR_BACKSLASHREPLACE:
			str = backslashreplace(ts, str, s, collstart, collend, size-collend)
			if str == nil {
				return NULL
			}
			pos = collend

		case _Py_ERROR_XMLCHARREFREPLACE:
			str = xmlcharrefreplace(ts, str, s, collstart, collend, size-collend)
			if str == nil {
				return NULL
			}
			pos = collend

		case _Py_ERROR_SURROGATEESCAPE:
			i := collstart
			for ; i < collend; i++ {
				ch = PyUnicode_READ(int(s.kind), s.data, i)
				if ch < 0xdc80 || 0xdcff < ch {
					// Not a UTF-8b surrogate
					break
				}
				str = append(str, byte(ch-0xdc00))
				pos++
			}
			if i >= collend {
				break
			}
			collstart = pos
			fallthrough
		default:
			var newpos int
			rep := unicode_encode_call_errorhandler(ts, errors, &error_handler_obj,
				encoding, reason, s, &exc,
				collstart, collend, &newpos)
			if rep.IsNULL() {
				return NULL
			}

			str = bytesRoom(ts, str, replacementSize(rep)+size-newpos)
			if str == nil {
				return NULL
			}
			if PyBytes_Check(rep) {
				// Directly copy bytes result to output.
				str = append(str, PyBytes_AS_STRING(rep)...)
			} else {
				r := asStr(rep)
				if limit == 256 && PyUnicode_KIND(r) != PyUnicode_1BYTE_KIND ||
					limit != 256 && !PyUnicode_IS_ASCII(r) {
					// Not all characters are smaller than limit
					raise_encode_exception(ts, &exc, encoding, s,
						collstart, collend, reason)
					return NULL
				}
				str = append(str, r.data...)
			}

			pos = newpos
		}
	}
	return bytesFromSlice(str)
}

// _PyUnicode_AsLatin1String encodes unicode to Latin-1.
func _PyUnicode_AsLatin1String(ts *ThreadState, unicode Value, errors cstring) Value {
	if !PyUnicode_Check(unicode) {
		PyErr_BadArgument(ts)
		return NULL
	}
	// Fast path: if it is a one-byte string, construct bytes object
	// directly.
	if s := asStr(unicode); s.kind == PyUnicode_1BYTE_KIND {
		return PyBytes_FromString(s.data)
	}
	// Non-Latin-1 characters present. Defer to above function to raise
	// the exception.
	return unicode_encode_ucs1(ts, unicode, errors, 256)
}

// _PyUnicode_AsASCIIString encodes unicode to ASCII.
func _PyUnicode_AsASCIIString(ts *ThreadState, unicode Value, errors cstring) Value {
	if !PyUnicode_Check(unicode) {
		PyErr_BadArgument(ts)
		return NULL
	}
	// Fast path: if it is an ASCII-only string, construct bytes object
	// directly. Else defer to above function to raise the exception.
	if s := asStr(unicode); s.ascii {
		return PyBytes_FromString(s.data)
	}
	return unicode_encode_ucs1(ts, unicode, errors, 128)
}

// --- Decoding ---------------------------------------------------------------

// PyUnicode_FromEncodedObject decodes the bytes-like object obj with
// encoding and errors (see PyUnicode_Decode).
func PyUnicode_FromEncodedObject(ts *ThreadState, obj Value, encoding, errors cstring) Value {
	if obj.IsNULL() {
		PyErr_BadInternalCall(ts)
		return NULL
	}

	/* Decoding bytes objects is the most common case and should be fast */
	if PyBytes_Check(obj) {
		if PyBytes_GET_SIZE(obj) == 0 {
			if unicode_check_encoding_errors(ts, encoding, errors) < 0 {
				return NULL
			}
			return unicode_empty.value()
		}
		return PyUnicode_Decode(ts,
			PyBytes_AS_STRING(obj),
			encoding, errors)
	}

	if PyUnicode_Check(obj) {
		PyErr_SetString(ts, PyExc_TypeError,
			"decoding str is not supported")
		return NULL
	}

	return unicodeFromEncodedBuffer(ts, obj, encoding, errors)
}

// unicodeFromEncodedBuffer is the rest of PyUnicode_FromEncodedObject: obj
// is neither a bytes nor a str. orochi: it is a function of its own so that
// the Py_buffer, which escapes to the heap when its address is passed on,
// is not allocated to decode a bytes, the common case.
func unicodeFromEncodedBuffer(ts *ThreadState, obj Value, encoding, errors cstring) Value {
	var buffer Py_buffer
	var v Value

	/* Retrieve a bytes buffer view through the PEP 3118 buffer interface */
	if PyObject_GetBuffer(ts, obj, &buffer, PyBUF_SIMPLE) < 0 {
		PyErr_Format(ts, PyExc_TypeError,
			"decoding to str: need a bytes-like object, %.80s found",
			Py_TYPE(obj).TpName)
		return NULL
	}

	if buffer.Len == 0 {
		PyBuffer_Release(ts, &buffer)
		if unicode_check_encoding_errors(ts, encoding, errors) < 0 {
			return NULL
		}
		return unicode_empty.value()
	}

	v = PyUnicode_Decode(ts, string(buffer.Buf[:buffer.Len]), encoding, errors)
	PyBuffer_Release(ts, &buffer)
	return v
}

// PyUnicode_Decode decodes the bytes s with encoding and the error handler
// errors: UTF-8, UTF-16, UTF-32, ASCII and Latin-1 directly, the other
// codecs through the codec registry (_PyCodec_DecodeText).
func PyUnicode_Decode(ts *ThreadState, s string, encoding, errors cstring) Value {
	var buffer, unicode Value

	if unicode_check_encoding_errors(ts, encoding, errors) < 0 {
		return NULL
	}

	if len(s) == 0 {
		return unicode_empty.value()
	}

	if encoding.isNULL() {
		return PyUnicode_DecodeUTF8Stateful(ts, s, errors, nil)
	}

	/* Shortcuts for common default encodings */
	switch encodingOf(encoding.s) {
	case encodingUTF8:
		return PyUnicode_DecodeUTF8Stateful(ts, s, errors, nil)
	case encodingUTF16:
		return PyUnicode_DecodeUTF16(ts, s, errors, nil)
	case encodingUTF32:
		return PyUnicode_DecodeUTF32(ts, s, errors, nil)
	case encodingASCII:
		return PyUnicode_DecodeASCII(ts, s, errors)
	case encodingLatin1:
		return PyUnicode_DecodeLatin1(ts, s, errors)
	}

	/* Decode via the codec registry */
	var info Py_buffer // orochi: here, as it escapes to the heap
	if PyBuffer_FillInfo(ts, &info, NULL, []byte(s), 1, PyBUF_FULL_RO) < 0 {
		return NULL
	}
	buffer = PyMemoryView_FromBuffer(ts, &info)
	if buffer.IsNULL() {
		return NULL
	}
	unicode = _PyCodec_DecodeText(ts, buffer, encoding, errors)
	if unicode.IsNULL() {
		return NULL
	}
	if !PyUnicode_Check(unicode) {
		PyErr_Format(ts, PyExc_TypeError,
			"'%.400s' decoder returned '%.400s' instead of 'str'; "+
				"use codecs.decode() to decode to arbitrary types",
			encoding.s,
			Py_TYPE(unicode).TpName)
		return NULL
	}
	return unicode_result(asStr(unicode)).value()
}

// make_decode_exception creates the UnicodeDecodeError of the bytes
// input[startpos:endpos], or updates *exceptionObject to them.
func make_decode_exception(ts *ThreadState, exceptionObject *Value, encoding string, input string, startpos, endpos int, reason string) {
	if exceptionObject.IsNULL() {
		*exceptionObject = PyUnicodeDecodeError_Create(ts,
			encoding, input, startpos, endpos, reason)
	} else {
		if PyUnicodeDecodeError_SetStart(ts, *exceptionObject, startpos) != 0 {
			goto onError
		}
		if PyUnicodeDecodeError_SetEnd(ts, *exceptionObject, endpos) != 0 {
			goto onError
		}
		if PyUnicodeDecodeError_SetReason(ts, *exceptionObject, reason) != 0 {
			goto onError
		}
	}
	return

onError:
	*exceptionObject = NULL // Py_CLEAR(*exceptionObject)
}

// --- Encoding error handling (Objects/unicodeobject.c) ----------------------

// make_encode_exception creates the UnicodeEncodeError of the code points
// unicode[startpos:endpos], or updates *exceptionObject to them.
func make_encode_exception(ts *ThreadState, exceptionObject *Value, encoding string, unicode *StrObject,
	startpos, endpos int, reason string) {
	if exceptionObject.IsNULL() {
		*exceptionObject = PyObject_CallFunctionObjArgs(ts, typeValue(PyExc_UnicodeEncodeError),
			PyUnicode_FromString(encoding), unicode.value(), PyLong_FromSsize_t(startpos),
			PyLong_FromSsize_t(endpos), PyUnicode_FromString(reason))
	} else {
		if PyUnicodeEncodeError_SetStart(ts, *exceptionObject, startpos) != 0 {
			goto onError
		}
		if PyUnicodeEncodeError_SetEnd(ts, *exceptionObject, endpos) != 0 {
			goto onError
		}
		if PyUnicodeEncodeError_SetReason(ts, *exceptionObject, reason) != 0 {
			goto onError
		}
		return
	onError:
		*exceptionObject = NULL // Py_CLEAR(*exceptionObject)
	}
}

// raise_encode_exception raises a UnicodeEncodeError.
func raise_encode_exception(ts *ThreadState, exceptionObject *Value, encoding string, unicode *StrObject,
	startpos, endpos int, reason string) {
	make_encode_exception(ts, exceptionObject,
		encoding, unicode, startpos, endpos, reason)
	if !exceptionObject.IsNULL() {
		PyCodec_StrictErrors(ts, *exceptionObject)
	}
}

// unicode_encode_call_errorhandler is the error handling callback helper:
// it builds the arguments, calls the callback and checks the arguments,
// puts the result into newpos and returns the replacement string (a str or
// bytes).
func unicode_encode_call_errorhandler(ts *ThreadState, errors cstring,
	errorHandler *Value,
	encoding, reason string,
	unicode *StrObject, exceptionObject *Value,
	startpos, endpos int,
	newpos *int) Value {
	const argparse = "On;encoding error handler must return (str/bytes, int) tuple"
	var len int
	var restuple Value
	var resunicode Value

	if errorHandler.IsNULL() {
		*errorHandler = PyCodec_LookupError(ts, errors)
		if errorHandler.IsNULL() {
			return NULL
		}
	}

	len = PyUnicode_GET_LENGTH(unicode)

	make_encode_exception(ts, exceptionObject,
		encoding, unicode, startpos, endpos, reason)
	if exceptionObject.IsNULL() {
		return NULL
	}

	restuple = PyObject_CallOneArg(ts, *errorHandler, *exceptionObject)
	if restuple.IsNULL() {
		return NULL
	}
	if !PyTuple_Check(restuple) {
		PyErr_SetString(ts, PyExc_TypeError, argparse[3:])
		return NULL
	}
	if !PyArg_ParseTuple(ts, asTuple(restuple), argparse,
		&resunicode, newpos) {
		return NULL
	}
	if !PyUnicode_Check(resunicode) && !PyBytes_Check(resunicode) {
		PyErr_SetString(ts, PyExc_TypeError, argparse[3:])
		return NULL
	}
	if *newpos < 0 {
		*newpos = len + *newpos
	}
	if *newpos < 0 || *newpos > len {
		PyErr_Format(ts, PyExc_IndexError, "position %zd from error handler out of bounds", *newpos)
		return NULL
	}
	return resunicode
}

// unicode_decode_call_errorhandler_writer calls the error handler errors
// (looked up once into *errorHandler) on the bytes *input[*startinpos:
// *endinpos] that encoding cannot decode, writes the replacement it returns
// to writer and moves *inptr to the position it returns.
func unicode_decode_call_errorhandler_writer(ts *ThreadState, errors cstring, errorHandler *Value,
	encoding, reason string, input *string, startinpos, endinpos *int, exceptionObject *Value, inptr *int,
	writer *PyUnicodeWriter) int {
	const argparse = "decoding error handler must return (str, int) tuple"

	if errorHandler.IsNULL() {
		*errorHandler = PyCodec_LookupError(ts, errors)
		if errorHandler.IsNULL() {
			return -1
		}
	}

	make_decode_exception(ts, exceptionObject, encoding, *input, *startinpos, *endinpos, reason)
	if exceptionObject.IsNULL() {
		return -1
	}

	restuple := PyObject_CallOneArg(ts, *errorHandler, *exceptionObject)
	if restuple.IsNULL() {
		return -1
	}
	if !PyTuple_Check(restuple) {
		PyErr_SetString(ts, PyExc_TypeError, argparse)
		return -1
	}
	var repunicode Value
	var newpos int
	if !PyArg_ParseTuple(ts, asTuple(restuple), "Un;"+argparse, &repunicode, &newpos) {
		return -1
	}

	// Copy back the bytes variables, which might have been modified by the
	// callback
	inputobj := PyUnicodeDecodeError_GetObject(ts, *exceptionObject)
	if inputobj.IsNULL() {
		return -1
	}
	remain := len(*input) - *endinpos
	*input = PyBytes_AS_STRING(inputobj)
	insize := len(*input)

	if newpos < 0 {
		newpos = insize + newpos
	}
	if newpos < 0 || newpos > insize {
		PyErr_Format(ts, PyExc_IndexError, "position %zd from error handler out of bounds", newpos)
		return -1
	}

	need_to_grow := false
	replen := PyUnicode_GET_LENGTH(asStr(repunicode))
	if replen > 1 {
		writer.min_length += replen - 1
		need_to_grow = true
	}
	new_inptr := newpos
	if insize-new_inptr > remain {
		// We don't know the decoding algorithm here so we make the worst
		// assumption that one byte decodes to one unicode character. If
		// unfortunately one byte could decode to more unicode characters,
		// the decoder may write out-of-bound then. Is it possible for the
		// algorithms using this function?
		writer.min_length += insize - new_inptr - remain
		need_to_grow = true
	}
	if need_to_grow {
		writer.overallocate = true
		if _PyUnicodeWriter_Prepare(ts, writer, writer.min_length-writer.pos,
			PyUnicode_MAX_CHAR_VALUE(asStr(repunicode))) == -1 {
			return -1
		}
	}
	if _PyUnicodeWriter_WriteStr(ts, writer, asStr(repunicode)) == -1 {
		return -1
	}

	*endinpos = newpos
	*inptr = new_inptr
	return 0
}

// IS_CONTINUATION_BYTE reports whether ch is 10xxxxxx.
func IS_CONTINUATION_BYTE(ch rune) bool { return ch >= 0x80 && ch < 0xC0 }

// ucslib_utf8_decode decodes the UTF-8 s[*inptr:end] into dest from *outpos, a
// buffer of code units holding code points up to maxChar
// (STRINGLIB_MAX_CHAR: 0x7f for asciilib), until the end (it returns 0),
// a code point dest cannot hold (it returns it, consumed), or an error: 1
// for an invalid start byte, 2, 3 or 4 for an invalid continuation byte
// after 1, 2 or 3 bytes; *inptr and *outpos are moved past what was
// decoded. An incomplete sequence at the end also returns 0, with *inptr
// at it (stringlib/codecs.h).
func ucslib_utf8_decode[T ucs](s string, inptr *int, end int, dest []T, outpos *int, maxChar rune) rune {
	var ch rune
	i := *inptr
	p := *outpos
	for i < end {
		ch = rune(s[i])

		if ch < 0x80 {
			// orochi: without C's word-at-a-time fast path for runs of
			// ASCII characters.
			i++
			dest[p] = T(ch)
			p++
			continue
		}

		if ch < 0xE0 {
			// \xC2\x80-\xDF\xBF -- 0080-07FF
			if ch < 0xC2 {
				// invalid sequence
				// \x80-\xBF -- continuation byte
				// \xC0-\xC1 -- fake 0000-007F
				ch = 1 // InvalidStart
				goto Return
			}
			if end-i < 2 {
				// unexpected end of data: the caller will decide whether
				// it's an error or not
				break
			}
			ch2 := rune(s[i+1])
			if !IS_CONTINUATION_BYTE(ch2) {
				// invalid continuation byte
				ch = 2 // InvalidContinuation1
				goto Return
			}
			ch = (ch << 6) + ch2 - ((0xC0 << 6) + 0x80)
			i += 2
			if maxChar <= 0x007F || (maxChar < 0x07FF && ch > maxChar) {
				// Out-of-range
				goto Return
			}
			dest[p] = T(ch)
			p++
			continue
		}

		if ch < 0xF0 {
			// \xE0\xA0\x80-\xEF\xBF\xBF -- 0800-FFFF
			if end-i < 3 {
				// unexpected end of data: the caller will decide whether
				// it's an error or not
				if end-i < 2 {
					break
				}
				ch2 := rune(s[i+1])
				if !IS_CONTINUATION_BYTE(ch2) || (ch2 < 0xA0 && ch == 0xE0 || ch2 >= 0xA0 && ch == 0xED) {
					// for clarification see comments below
					ch = 2 // InvalidContinuation1
					goto Return
				}
				break
			}
			ch2 := rune(s[i+1])
			ch3 := rune(s[i+2])
			if !IS_CONTINUATION_BYTE(ch2) {
				// invalid continuation byte
				ch = 2 // InvalidContinuation1
				goto Return
			}
			if ch == 0xE0 {
				if ch2 < 0xA0 {
					// invalid sequence
					// \xE0\x80\x80-\xE0\x9F\xBF -- fake 0000-0800
					ch = 2 // InvalidContinuation1
					goto Return
				}
			} else if ch == 0xED && ch2 >= 0xA0 {
				// Decoding UTF-8 sequences in range \xED\xA0\x80-\xED\xBF\xBF
				// will result in surrogates in range D800-DFFF. Surrogates are
				// not valid UTF-8 so they are rejected.
				// See https://www.unicode.org/versions/Unicode5.2.0/ch03.pdf
				// (table 3-7) and http://www.rfc-editor.org/rfc/rfc3629.txt
				ch = 2 // InvalidContinuation1
				goto Return
			}
			if !IS_CONTINUATION_BYTE(ch3) {
				// invalid continuation byte
				ch = 3 // InvalidContinuation2
				goto Return
			}
			ch = (ch << 12) + (ch2 << 6) + ch3 - ((0xE0 << 12) + (0x80 << 6) + 0x80)
			i += 3
			if maxChar <= 0x07FF || (maxChar < 0xFFFF && ch > maxChar) {
				// Out-of-range
				goto Return
			}
			dest[p] = T(ch)
			p++
			continue
		}

		if ch < 0xF5 {
			// \xF0\x90\x80\x80-\xF4\x8F\xBF\xBF -- 10000-10FFFF
			if end-i < 4 {
				// unexpected end of data: the caller will decide whether
				// it's an error or not
				if end-i < 2 {
					break
				}
				ch2 := rune(s[i+1])
				if !IS_CONTINUATION_BYTE(ch2) || (ch2 < 0x90 && ch == 0xF0 || ch2 >= 0x90 && ch == 0xF4) {
					// for clarification see comments below
					ch = 2 // InvalidContinuation1
					goto Return
				}
				if end-i < 3 {
					break
				}
				ch3 := rune(s[i+2])
				if !IS_CONTINUATION_BYTE(ch3) {
					ch = 3 // InvalidContinuation2
					goto Return
				}
				break
			}
			ch2 := rune(s[i+1])
			ch3 := rune(s[i+2])
			ch4 := rune(s[i+3])
			if !IS_CONTINUATION_BYTE(ch2) {
				// invalid continuation byte
				ch = 2 // InvalidContinuation1
				goto Return
			}
			if ch == 0xF0 {
				if ch2 < 0x90 {
					// invalid sequence
					// \xF0\x80\x80\x80-\xF0\x8F\xBF\xBF -- fake 0000-FFFF
					ch = 2 // InvalidContinuation1
					goto Return
				}
			} else if ch == 0xF4 && ch2 >= 0x90 {
				// invalid sequence
				// \xF4\x90\x80\x80- -- 110000- overflow
				ch = 2 // InvalidContinuation1
				goto Return
			}
			if !IS_CONTINUATION_BYTE(ch3) {
				// invalid continuation byte
				ch = 3 // InvalidContinuation2
				goto Return
			}
			if !IS_CONTINUATION_BYTE(ch4) {
				// invalid continuation byte
				ch = 4 // InvalidContinuation3
				goto Return
			}
			ch = (ch << 18) + (ch2 << 12) + (ch3 << 6) + ch4 - ((0xF0 << 18) + (0x80 << 12) + (0x80 << 6) + 0x80)
			i += 4
			if maxChar <= 0xFFFF || (maxChar < 0x10FFFF && ch > maxChar) {
				// Out-of-range
				goto Return
			}
			dest[p] = T(ch)
			p++
			continue
		}
		ch = 1 // InvalidStart
		goto Return
	}
	ch = 0
Return:
	*inptr = i
	*outpos = p
	return ch
}

// ascii_decode copies the ASCII bytes at the start of s to dest and returns
// how many there are.
func ascii_decode(s string, dest []byte) int {
	pos := find_first_nonascii(s)
	copy(dest, s[:pos])
	return pos
}

// utf8_count_codepoints returns the number of code points of the UTF-8 s
// (the number of bytes that do not continue a sequence).
func utf8_count_codepoints(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		if c := s[i]; c < 0x80 || c >= 0xC0 {
			n++
		}
	}
	return n
}

// unicode_decode_utf8_impl decodes the UTF-8 starts[s:end] into writer
// with the error handler errors (error_handler, once known); with
// consumed, an incomplete sequence at the end is left for the next call
// and *consumed is set to the bytes decoded.
func unicode_decode_utf8_impl(ts *ThreadState, writer *PyUnicodeWriter, starts string, s, end int,
	error_handler _Py_error_handler, errors cstring, consumed *int) int {
	var startinpos, endinpos int
	errmsg := ""
	var error_handler_obj Value
	var exc Value

	for s < end {
		var ch rune
		kind := writer.kind

		if kind == PyUnicode_1BYTE_KIND {
			if PyUnicode_IS_ASCII(writer.buffer) {
				ch = ucslib_utf8_decode(starts, &s, end, writer.data, &writer.pos, 0x7f)
			} else {
				ch = ucslib_utf8_decode(starts, &s, end, writer.data, &writer.pos, 0xff)
			}
		} else if kind == PyUnicode_2BYTE_KIND {
			ch = ucslib_utf8_decode(starts, &s, end, unsafe.Slice((*uint16)(unsafe.Pointer(unsafe.SliceData(writer.data))), len(writer.data)/2), &writer.pos, 0xffff)
		} else {
			ch = ucslib_utf8_decode(starts, &s, end, unsafe.Slice((*uint32)(unsafe.Pointer(unsafe.SliceData(writer.data))), len(writer.data)/4), &writer.pos, MAX_UNICODE)
		}

		switch ch {
		case 0:
			if s == end || consumed != nil {
				goto End
			}
			errmsg = "unexpected end of data"
			startinpos = s
			endinpos = end
		case 1:
			errmsg = "invalid start byte"
			startinpos = s
			endinpos = startinpos + 1
		case 2, 3, 4:
			if ch == 2 && consumed != nil && starts[s] == 0xED && end-s == 2 &&
				starts[s+1] >= 0xA0 && starts[s+1] <= 0xBF {
				// Truncated surrogate code in range D800-DFFF
				goto End
			}
			errmsg = "invalid continuation byte"
			startinpos = s
			endinpos = startinpos + int(ch) - 1
		default:
			// ch doesn't fit into kind, so change the buffer kind to write
			// the character
			if _PyUnicodeWriter_WriteChar(ts, writer, ch) < 0 {
				return -1
			}
			continue
		}

		if error_handler == _Py_ERROR_UNKNOWN {
			error_handler = _Py_GetErrorHandler(errors)
		}

		switch error_handler {
		case _Py_ERROR_IGNORE:
			s += endinpos - startinpos

		case _Py_ERROR_REPLACE:
			if _PyUnicodeWriter_WriteChar(ts, writer, 0xfffd) < 0 {
				return -1
			}
			s += endinpos - startinpos

		case _Py_ERROR_SURROGATEESCAPE:
			if _PyUnicodeWriter_PrepareKind(ts, writer, PyUnicode_2BYTE_KIND) < 0 {
				return -1
			}
			for i := startinpos; i < endinpos; i++ {
				ch = rune(starts[i])
				PyUnicode_WRITE(writer.kind, writer.data, writer.pos, ch+0xdc00)
				writer.pos++
			}
			s += endinpos - startinpos

		default:
			if unicode_decode_call_errorhandler_writer(ts, errors, &error_handler_obj,
				"utf-8", errmsg, &starts, &startinpos, &endinpos, &exc, &s, writer) != 0 {
				return -1
			}
			end = len(starts)

			if _PyUnicodeWriter_Prepare(ts, writer, end-s, 127) < 0 {
				return -1
			}
		}
	}

End:
	if consumed != nil {
		*consumed = s
	}
	return 0
}

// unicode_decode_utf8 decodes the UTF-8 s with the error handler errors
// (error_handler, when known).
func unicode_decode_utf8(ts *ThreadState, s string, error_handler _Py_error_handler, errors cstring, consumed *int) Value {
	size := len(s)
	if size == 0 {
		if consumed != nil {
			*consumed = 0
		}
		return unicode_empty.value()
	}

	// ASCII is equivalent to the first 128 ordinals in Unicode.
	if size == 1 && s[0] < 128 {
		if consumed != nil {
			*consumed = 1
		}
		return latin1[s[0]].value()
	}

	// I don't know this check is necessary or not. But there is a test
	// case that requires size=PY_SSIZE_T_MAX cause MemoryError.
	if maxSsize-sizeofPyCompactUnicodeObject < size {
		return PyErr_NoMemory(ts)
	}

	pos := find_first_nonascii(s)
	if pos == size { // fast path: ASCII string.
		if consumed != nil {
			*consumed = size
		}
		if size <= strInlineSize {
			return newStrPiece(s, true).value()
		}
		return newStrData(s, PyUnicode_1BYTE_KIND, true).value()
	}
	if s[pos] >= 0xc2 {
		// orochi: UTF-8 without errors, the usual case.
		if u := decodeUTF8(ts, s); u != nil {
			if consumed != nil {
				*consumed = size
			}
			return u.value()
		}
	}

	maxchr := rune(127)
	maxsize := size

	ch := s[pos]
	// error handler other than strict may remove/replace the invalid byte.
	// consumed != NULL allows 1~3 bytes remainings.
	// 0x80 <= ch < 0xc2 is invalid start byte that cause UnicodeDecodeError.
	// otherwise: check the input and decide the maxchr and maxsize to reduce
	// reallocation and copy.
	if error_handler == _Py_ERROR_STRICT && consumed == nil && ch >= 0xc2 {
		// we only calculate the number of codepoints and don't determine
		// the exact maxchr.
		maxsize = utf8_count_codepoints(s)
		if ch < 0xc4 { // latin1
			maxchr = 0xff
		} else if ch < 0xf0 { // ucs2
			maxchr = 0xffff
		} else { // ucs4
			maxchr = 0x10ffff
		}
	}
	u := PyUnicode_New(ts, maxsize, maxchr)
	if u == nil {
		return NULL
	}

	// Use _PyUnicodeWriter after fast path is failed.
	var writer PyUnicodeWriter
	_PyUnicodeWriter_InitWithBuffer(&writer, u)
	si := 0
	if maxchr <= 255 {
		copy(PyUnicode_1BYTE_DATA(u), s[:pos])
		si += pos
		writer.pos = pos
	}

	if unicode_decode_utf8_impl(ts, &writer, s, si, size, error_handler, errors, consumed) < 0 {
		_PyUnicodeWriter_Dealloc(&writer)
		return NULL
	}
	return _PyUnicodeWriter_Finish(ts, &writer)
}

// _PyUnicodeWriter_InitWithBuffer makes writer write over buffer, a str
// just made with PyUnicode_New.
func _PyUnicodeWriter_InitWithBuffer(writer *PyUnicodeWriter, buffer *StrObject) {
	*writer = PyUnicodeWriter{}
	writer.buffer = buffer
	_PyUnicodeWriter_Update(writer)
	writer.min_length = writer.size
	writer.capacity = writer.size
}

// unicode_decode_utf8_writer decodes the UTF-8 s into writer (used by
// PyUnicodeWriter_WriteUTF8).
func unicode_decode_utf8_writer(ts *ThreadState, writer *PyUnicodeWriter, s string,
	error_handler _Py_error_handler, errors cstring, consumed *int) int {
	size := len(s)
	if size == 0 {
		if consumed != nil {
			*consumed = 0
		}
		return 0
	}

	// fast path: try ASCII string.
	if _PyUnicodeWriter_Prepare(ts, writer, size, 127) < 0 {
		return -1
	}

	si := 0
	if writer.kind == PyUnicode_1BYTE_KIND {
		decoded := ascii_decode(s, writer.data[writer.pos:])
		writer.pos += decoded

		if decoded == size {
			if consumed != nil {
				*consumed = size
			}
			return 0
		}
		si += decoded
	}

	return unicode_decode_utf8_impl(ts, writer, s, si, size, error_handler, errors, consumed)
}

// PyUnicode_DecodeUTF8Stateful decodes the UTF-8 s with the error handler
// errors (NULL for strict); with consumed, an incomplete sequence at the
// end is left out and *consumed is set to the bytes decoded.
func PyUnicode_DecodeUTF8Stateful(ts *ThreadState, s string, errors cstring, consumed *int) Value {
	error_handler := _Py_ERROR_UNKNOWN
	if errors.isNULL() {
		error_handler = _Py_ERROR_STRICT
	}
	return unicode_decode_utf8(ts, s, error_handler, errors, consumed)
}

// PyUnicode_DecodeUTF8 decodes the UTF-8 s with the error handler errors.
func PyUnicode_DecodeUTF8(ts *ThreadState, s string, errors cstring) Value {
	return PyUnicode_DecodeUTF8Stateful(ts, s, errors, nil)
}

// PyUnicode_DecodeUTF8Bytes is PyUnicode_DecodeUTF8 of bytes that the str
// must not share, such as the input of an unpickler, which can change.
// orochi: unicode_decode_utf8 makes the str of an ASCII Go string share
// it, so such callers copied the bytes to a Go string first. This makes
// the str of ASCII bytes as C's unicode_decode_utf8 does, PyUnicode_New
// and a copy, which is one allocation for a short str (see newStrAlloc),
// and copies the bytes to a Go string for the other cases.
func PyUnicode_DecodeUTF8Bytes(ts *ThreadState, b []byte, errors cstring) Value {
	size := len(b)
	if size > 1 && size <= maxSsize-sizeofPyCompactUnicodeObject &&
		find_first_nonascii(unsafe.String(unsafe.SliceData(b), size)) == size { // fast path: ASCII string.
		u := PyUnicode_New(ts, size, 127)
		if u == nil {
			return NULL
		}
		copy(PyUnicode_1BYTE_DATA(u), b)
		return u.value()
	}
	return PyUnicode_DecodeUTF8(ts, string(b), errors)
}

// PyUnicode_DecodeLatin1 decodes the Latin-1 s.
func PyUnicode_DecodeLatin1(ts *ThreadState, s string, errors cstring) Value {
	// Latin-1 is equivalent to the first 256 ordinals in Unicode.
	return _PyUnicode_FromUCS1(ucsSlice[uint8](s)).value()
}

// PyUnicode_DecodeASCII decodes the ASCII s with the error handler errors.
func PyUnicode_DecodeASCII(ts *ThreadState, s string, errors cstring) Value {
	starts := s
	e := len(s)
	var error_handler_obj Value
	var exc Value
	error_handler := _Py_ERROR_UNKNOWN
	size := len(s)

	if size == 0 {
		return unicode_empty.value()
	}

	// ASCII is equivalent to the first 128 ordinals in Unicode.
	if size == 1 && s[0] < 128 {
		return latin1[s[0]].value()
	}

	// Shortcut for simple case
	u := PyUnicode_New(ts, size, 127)
	if u == nil {
		return NULL
	}
	outpos := ascii_decode(s, PyUnicode_DATA(u))
	if outpos == size {
		return u.value()
	}

	var writer PyUnicodeWriter
	_PyUnicodeWriter_InitWithBuffer(&writer, u)
	writer.pos = outpos

	si := outpos
	kind := writer.kind
	data := writer.data
	var startinpos, endinpos int

	for si < e {
		c := starts[si]
		if c < 128 {
			PyUnicode_WRITE(kind, data, writer.pos, rune(c))
			writer.pos++
			si++
			continue
		}

		// byte outsize range 0x00..0x7f: call the error handler

		if error_handler == _Py_ERROR_UNKNOWN {
			error_handler = _Py_GetErrorHandler(errors)
		}

		switch error_handler {
		case _Py_ERROR_REPLACE, _Py_ERROR_SURROGATEESCAPE:
			// Fast-path: the error handler only writes one character, but
			// we may switch to UCS2 at the first write
			if _PyUnicodeWriter_PrepareKind(ts, &writer, PyUnicode_2BYTE_KIND) < 0 {
				_PyUnicodeWriter_Dealloc(&writer)
				return NULL
			}
			kind = writer.kind
			data = writer.data

			if error_handler == _Py_ERROR_REPLACE {
				PyUnicode_WRITE(kind, data, writer.pos, 0xfffd)
			} else {
				PyUnicode_WRITE(kind, data, writer.pos, rune(c)+0xdc00)
			}
			writer.pos++
			si++

		case _Py_ERROR_IGNORE:
			si++

		default:
			startinpos = si
			endinpos = startinpos + 1
			if unicode_decode_call_errorhandler_writer(ts, errors, &error_handler_obj,
				"ascii", "ordinal not in range(128)", &starts, &startinpos, &endinpos, &exc, &si,
				&writer) != 0 {
				_PyUnicodeWriter_Dealloc(&writer)
				return NULL
			}
			e = len(starts)
			kind = writer.kind
			data = writer.data
		}
	}
	return _PyUnicodeWriter_Finish(ts, &writer)
}

// --- File system encoding -------------------------------------------------

// _Py_unicode_fs_codec is the codec of file names of an interpreter
// (Include/internal/pycore_interp_structs.h), which init_fs_codec sets.
type _Py_unicode_fs_codec struct {
	encoding      string // Filesystem encoding (encoded to UTF-8)
	utf8          bool   // encoding=="utf-8"?
	errors        cstring
	error_handler _Py_error_handler
}

// PyUnicode_DecodeFSDefault decodes the file name s.
func PyUnicode_DecodeFSDefault(ts *ThreadState, s string) Value {
	return PyUnicode_DecodeFSDefaultAndSize(ts, s)
}

// PyUnicode_DecodeFSDefaultAndSize decodes the file name s with the file
// system codec.
func PyUnicode_DecodeFSDefaultAndSize(ts *ThreadState, s string) Value {
	fs_codec := &ts.interp.fs_codec
	if fs_codec.utf8 {
		return unicode_decode_utf8(ts, s,
			fs_codec.error_handler,
			fs_codec.errors,
			nil)
	} else if fs_codec.encoding != "" {
		return PyUnicode_Decode(ts, s,
			cstr(fs_codec.encoding),
			fs_codec.errors)
	}
	/* Before _PyUnicode_InitEncodings() is called, the Python codec
	   machinery is not ready and so cannot be used:
	   use mbstowcs() in this case. */
	errors := early_fs_errors(ts)
	if fs_encoding_is_utf8(ts) {
		return unicode_decode_utf8(ts, s, _Py_GetErrorHandler(errors), errors, nil)
	}
	return unicode_decode_locale(ts, s, _Py_GetErrorHandler(errors), 0)
}

// PyUnicode_EncodeFSDefault encodes the str unicode with the file system
// codec.
func PyUnicode_EncodeFSDefault(ts *ThreadState, unicode Value) Value {
	fs_codec := &ts.interp.fs_codec
	if fs_codec.utf8 {
		return unicode_encode_utf8(ts, unicode,
			fs_codec.error_handler,
			fs_codec.errors)
	} else if fs_codec.encoding != "" {
		return PyUnicode_AsEncodedString(ts, unicode,
			cstr(fs_codec.encoding),
			fs_codec.errors)
	}
	/* Before _PyUnicode_InitEncodings() is called, the Python codec
	   machinery is not ready and so cannot be used:
	   use wcstombs() in this case. */
	errors := early_fs_errors(ts)
	if fs_encoding_is_utf8(ts) {
		return unicode_encode_utf8(ts, unicode, _Py_GetErrorHandler(errors), errors)
	}
	return unicode_encode_locale(ts, unicode, _Py_GetErrorHandler(errors), 0)
}

// early_fs_errors is config->filesystem_errors, for the file names before
// the codec is set. orochi: an interpreter made without a configuration has
// CPython's default.
func early_fs_errors(ts *ThreadState) cstring {
	if errors := ts.interp.config.FilesystemErrors; errors != nil {
		return cstr(*errors)
	}
	if MS_WINDOWS {
		return cstr("surrogatepass")
	}
	return cstr("surrogateescape")
}

// Py_CLEANUP_SUPPORTED is the result of a converter of PyArg_Parse* that
// supports the cleanup call (Include/modsupport.h).
const Py_CLEANUP_SUPPORTED = 0x20000

// PyUnicode_FSConverter is the converter of a file name argument to
// bytes: it stores the bytes in *addr, a *Value, and returns
// Py_CLEANUP_SUPPORTED, or returns 0 with an exception set. A NULL arg
// releases *addr. addr is a void * as in C, so that the converter is one
// of PyArg_Parse's "O&".
func PyUnicode_FSConverter(ts *ThreadState, arg Value, addr any) int {
	var path Value
	var output Value
	var size int
	var data string

	if arg.IsNULL() {
		*addr.(*Value) = NULL
		return 1
	}
	path = PyOS_FSPath(ts, arg)
	if path.IsNULL() {
		return 0
	}
	if PyBytes_Check(path) {
		output = path
	} else { // PyOS_FSPath() guarantees its returned value is bytes or str.
		output = PyUnicode_EncodeFSDefault(ts, path)
		if output.IsNULL() {
			return 0
		}
	}

	size = PyBytes_GET_SIZE(output)
	data = PyBytes_AS_STRING(output)
	if strings.IndexByte(data[:size], 0) >= 0 { // (size_t)size != strlen(data)
		PyErr_SetString(ts, PyExc_ValueError, "embedded null byte")
		return 0
	}
	*addr.(*Value) = output
	return Py_CLEANUP_SUPPORTED
}

// PyUnicode_FSDecoder is the converter of a file name argument to str: it
// stores the str in *addr and returns Py_CLEANUP_SUPPORTED, or returns 0
// with an exception set. A NULL arg releases *addr.
func PyUnicode_FSDecoder(ts *ThreadState, arg Value, addr *Value) int {
	if arg.IsNULL() {
		*addr = NULL
		return 1
	}

	path := PyOS_FSPath(ts, arg)
	if path.IsNULL() {
		return 0
	}

	output := NULL
	if PyUnicode_Check(path) {
		output = path
	} else if PyBytes_Check(path) {
		output = PyUnicode_DecodeFSDefaultAndSize(ts, PyBytes_AS_STRING(path))
		if output.IsNULL() {
			return 0
		}
	} else {
		PyErr_Format(ts, PyExc_TypeError,
			"path should be string, bytes, or os.PathLike, not %.200s",
			Py_TYPE(arg).TpName)
		return 0
	}

	o := asStr(output)
	if findchar(o.data, PyUnicode_KIND(o),
		PyUnicode_GET_LENGTH(o), 0, 1) >= 0 {
		PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
		return 0
	}
	*addr = output
	return Py_CLEANUP_SUPPORTED
}

// PyOS_FSPath returns the file system representation of path: path itself
// when it is a str or bytes, else what its __fspath__ returns
// (Modules/posixmodule.c; orochi: here because PyUnicode_FSConverter and
// PyUnicode_FSDecoder need it before the posix module exists).
func PyOS_FSPath(ts *ThreadState, path Value) Value {
	// For error message reasons, this function is manually inlined in
	// path_converter().
	var fn, self Value
	var path_repr Value

	if PyUnicode_Check(path) || PyBytes_Check(path) {
		return path
	}

	if lookupSpecialUnbound(ts, _Py_ID.__fspath__, path, &fn, &self) <= 0 || Is(fn, Py_None) {
		// orochi: C's NULL here is also an error that the lookup raised,
		// which this TypeError replaces, as in C.
		return PyErr_Format(ts, PyExc_TypeError,
			"expected str, bytes or os.PathLike object, "+
				"not %.200s",
			_PyType_Name(Py_TYPE(path)))
	}

	path_repr = callSpecialMethod(ts, fn, self, NULL)
	if path_repr.IsNULL() {
		return NULL
	}

	if !(PyUnicode_Check(path_repr) || PyBytes_Check(path_repr)) {
		PyErr_Format(ts, PyExc_TypeError,
			"expected %.200s.__fspath__() to return str or bytes, "+
				"not %.200s", _PyType_Name(Py_TYPE(path)),
			_PyType_Name(Py_TYPE(path_repr)))
		return NULL
	}

	return path_repr
}
