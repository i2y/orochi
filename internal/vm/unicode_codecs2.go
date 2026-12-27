// Translates the codecs of Objects/unicodeobject.c of CPython 3.15.3 that
// unicode_codecs.go does not have: UTF-7, UTF-32, UTF-16 (with the
// UTF-16 and UTF-32 functions of Objects/stringlib/codecs.h),
// unicode-escape, raw-unicode-escape and charmap (with the EncodingMap
// type); the public Latin-1 and ASCII encoders, PyUnicode_GetDefaultEncoding,
// the deprecated PyUnicode_AsDecodedObject, PyUnicode_AsDecodedUnicode,
// PyUnicode_AsEncodedObject and PyUnicode_AsEncodedUnicode, and
// unicode_check_encoding_errors; with the surrogate functions of
// Include/cpython/unicodeobject.h.
//
// orochi: how this differs from CPython:
//   - C's const char *s with its size is a Go string, and a pointer into it
//     (s, q, e, starts) is an index of the string; a const char *encoding
//     or errors that may be NULL is a cstring (cstring.go).
//   - The decoders write with _PyUnicodeWriter_WriteChar where C uses
//     _PyUnicodeWriter_WriteCharInline, which does the same.
//   - The UTF-16 and UTF-32 encoders build the bytes in a []byte whose code
//     units are stored in the machine's byte order (binary.NativeEndian), as
//     C stores them through unsigned short and uint32_t pointers.
//   - The MBCS and code page codecs (MS_WINDOWS) are left out. The locale
//     codecs (PyUnicode_DecodeLocale, PyUnicode_EncodeLocale) are in
//     fileutils.go.

package vm

import (
	"encoding/binary"
	"math"
	"strconv"
	"sync/atomic"
	"unsafe"
)

/* --- Include/cpython/unicodeobject.h: surrogates ------------------------ */

// Py_UNICODE_IS_HIGH_SURROGATE reports whether ch is a high surrogate.
func Py_UNICODE_IS_HIGH_SURROGATE(ch rune) bool { return 0xD800 <= ch && ch <= 0xDBFF }

// Py_UNICODE_IS_LOW_SURROGATE reports whether ch is a low surrogate.
func Py_UNICODE_IS_LOW_SURROGATE(ch rune) bool { return 0xDC00 <= ch && ch <= 0xDFFF }

// Py_UNICODE_JOIN_SURROGATES joins two surrogate characters and returns a
// single Py_UCS4 value.
func Py_UNICODE_JOIN_SURROGATES(high, low rune) rune {
	return 0x10000 + (((high & 0x03FF) << 10) | (low & 0x03FF))
}

// Py_UNICODE_HIGH_SURROGATE returns the high surrogate of ch: the top 10
// bits added to 0xD800. The character must be in the range
// [U+10000; U+10ffff].
func Py_UNICODE_HIGH_SURROGATE(ch rune) rune { return 0xD800 - (0x10000 >> 10) + (ch >> 10) }

// Py_UNICODE_LOW_SURROGATE returns the low surrogate of ch: the bottom 10
// bits added to 0xDC00. The character must be in the range
// [U+10000; U+10ffff].
func Py_UNICODE_LOW_SURROGATE(ch rune) rune { return 0xDC00 + (ch & 0x3FF) }

// ucsData returns the bytes data of a writer as code units of type T,
// sharing its memory (C's (Py_UCS2 *)writer->data and
// (Py_UCS4 *)writer->data).
func ucsData[T ucs](data []byte) []T {
	if len(data) == 0 {
		return nil
	}
	var t T
	return unsafe.Slice((*T)(unsafe.Pointer(unsafe.SliceData(data))), len(data)/int(unsafe.Sizeof(t)))
}

// kindDataUnits returns the first n code units of the data of kind kind
// as the []uint8, []uint16 or []uint32 that PyUnicode_FromKindAndData
// takes (C passes the data pointer and n).
func kindDataUnits(kind int, data []byte, n int) any {
	switch kind {
	case PyUnicode_1BYTE_KIND:
		return data[:n]
	case PyUnicode_2BYTE_KIND:
		return ucsData[uint16](data)[:n]
	}
	return ucsData[uint32](data)[:n]
}

/* --- unicode_check_encoding_errors -------------------------------------- */

// unicode_check_encoding_errors checks, in development mode (-X dev), that
// the codec encoding and the error handler errors exist, as the functions
// that take them would only find out on an error. It returns 0, or -1 with
// an exception set.
func unicode_check_encoding_errors(ts *ThreadState, encoding, errors cstring) int {
	if encoding.isNULL() && errors.isNULL() {
		return 0
	}

	interp := ts.interp
	/* In release mode, only check in development mode (-X dev) */
	if _PyInterpreterState_GetConfig(interp).DevMode == 0 {
		return 0
	}

	/* Avoid calling _PyCodec_Lookup() and PyCodec_LookupError() before the
	   codec registry is ready: before_PyUnicode_InitEncodings() is called. */
	// orochi: C tests interp->unicode.fs_codec.encoding, which
	// _PyUnicode_InitEncodings sets after _PyCodec_InitRegistry has
	// imported encodings; orochi's fs_codec is fixed (unicode_codecs.go),
	// so the test is whether _PyCodec_InitRegistry has run (codecs.go).
	if interp.codecs.encodings_imported == 0 {
		return 0
	}

	/* Disable checks during Python finalization. For example, it allows to
	   call _PyObject_Dump() during finalization for debugging purpose. */
	if _PyInterpreterState_GetFinalizing(interp) != nil {
		return 0
	}

	if !encoding.isNULL() &&
		// Fast path for the most common built-in encodings. Even if the codec
		// is cached, _PyCodec_Lookup() decodes the bytes string from UTF-8 to
		// create a temporary Unicode string (the key in the cache).
		encoding.s != "utf-8" &&
		encoding.s != "utf8" &&
		encoding.s != "ascii" {
		handler := _PyCodec_Lookup(ts, encoding)
		if handler.IsNULL() {
			return -1
		}
	}

	if !errors.isNULL() &&
		// Fast path for the most common built-in error handlers.
		errors.s != "strict" &&
		errors.s != "ignore" &&
		errors.s != "replace" &&
		errors.s != "surrogateescape" &&
		errors.s != "surrogatepass" {
		handler := PyCodec_LookupError(ts, errors)
		if handler.IsNULL() {
			return -1
		}
	}
	return 0
}

/* --- Decoding and encoding through the codec registry ------------------- */

// PyUnicode_AsDecodedObject decodes the str unicode with the codec
// encoding (NULL: the default encoding) through the codec registry.
// Deprecated: it warns.
func PyUnicode_AsDecodedObject(ts *ThreadState, unicode Value, encoding, errors cstring) Value {
	if !PyUnicode_Check(unicode) {
		PyErr_BadArgument(ts)
		return NULL
	}

	if PyErr_WarnEx(ts, PyExc_DeprecationWarning,
		"PyUnicode_AsDecodedObject() is deprecated "+
			"and will be removed in 3.15; "+
			"use PyCodec_Decode() to decode from str", 1) < 0 {
		return NULL
	}

	if encoding.isNULL() {
		encoding = cstr(PyUnicode_GetDefaultEncoding())
	}

	/* Decode via the codec registry */
	return PyCodec_Decode(ts, unicode, encoding, errors)
}

// PyUnicode_AsDecodedUnicode decodes the str unicode to a str with the
// codec encoding through the codec registry. Deprecated: it warns.
func PyUnicode_AsDecodedUnicode(ts *ThreadState, unicode Value, encoding, errors cstring) Value {
	var v Value

	if !PyUnicode_Check(unicode) {
		PyErr_BadArgument(ts)
		goto onError
	}

	if PyErr_WarnEx(ts, PyExc_DeprecationWarning,
		"PyUnicode_AsDecodedUnicode() is deprecated "+
			"and will be removed in 3.15; "+
			"use PyCodec_Decode() to decode from str to str", 1) < 0 {
		return NULL
	}

	if encoding.isNULL() {
		encoding = cstr(PyUnicode_GetDefaultEncoding())
	}

	/* Decode via the codec registry */
	v = PyCodec_Decode(ts, unicode, encoding, errors)
	if v.IsNULL() {
		goto onError
	}
	if !PyUnicode_Check(v) {
		PyErr_Format(ts, PyExc_TypeError,
			"'%.400s' decoder returned '%.400s' instead of 'str'; "+
				"use codecs.decode() to decode to arbitrary types",
			encoding.s,
			Py_TYPE(unicode).TpName)
		goto onError
	}
	return unicode_result(asStr(v)).value()

onError:
	return NULL
}

// PyUnicode_AsEncodedObject encodes the str unicode with the codec
// encoding through the codec registry. Deprecated: it warns.
func PyUnicode_AsEncodedObject(ts *ThreadState, unicode Value, encoding, errors cstring) Value {
	var v Value

	if !PyUnicode_Check(unicode) {
		PyErr_BadArgument(ts)
		goto onError
	}

	if PyErr_WarnEx(ts, PyExc_DeprecationWarning,
		"PyUnicode_AsEncodedObject() is deprecated "+
			"and will be removed in 3.15; "+
			"use PyUnicode_AsEncodedString() to encode from str to bytes "+
			"or PyCodec_Encode() for generic encoding", 1) < 0 {
		return NULL
	}

	if encoding.isNULL() {
		encoding = cstr(PyUnicode_GetDefaultEncoding())
	}

	/* Encode via the codec registry */
	v = PyCodec_Encode(ts, unicode, encoding, errors)
	if v.IsNULL() {
		goto onError
	}
	return v

onError:
	return NULL
}

// PyUnicode_AsEncodedUnicode encodes the str unicode to a str with the
// codec encoding through the codec registry. Deprecated: it warns.
func PyUnicode_AsEncodedUnicode(ts *ThreadState, unicode Value, encoding, errors cstring) Value {
	var v Value

	if !PyUnicode_Check(unicode) {
		PyErr_BadArgument(ts)
		goto onError
	}

	if PyErr_WarnEx(ts, PyExc_DeprecationWarning,
		"PyUnicode_AsEncodedUnicode() is deprecated "+
			"and will be removed in 3.15; "+
			"use PyCodec_Encode() to encode from str to str", 1) < 0 {
		return NULL
	}

	if encoding.isNULL() {
		encoding = cstr(PyUnicode_GetDefaultEncoding())
	}

	/* Encode via the codec registry */
	v = PyCodec_Encode(ts, unicode, encoding, errors)
	if v.IsNULL() {
		goto onError
	}
	if !PyUnicode_Check(v) {
		PyErr_Format(ts, PyExc_TypeError,
			"'%.400s' encoder returned '%.400s' instead of 'str'; "+
				"use codecs.encode() to encode to arbitrary types",
			encoding.s,
			Py_TYPE(v).TpName)
		goto onError
	}
	return v

onError:
	return NULL
}

// PyUnicode_GetDefaultEncoding returns the name of the default encoding.
func PyUnicode_GetDefaultEncoding() string {
	return "utf-8"
}

/* --- UTF-7 Codec -------------------------------------------------------- */

/* See RFC2152 for details.  We encode conservatively and decode liberally. */

/* Three simple macros defining base-64. */

// IS_BASE64 reports whether c is a base-64 character.
func IS_BASE64(c rune) bool {
	return (c >= 'A' && c <= 'Z') ||
		(c >= 'a' && c <= 'z') ||
		(c >= '0' && c <= '9') ||
		c == '+' || c == '/'
}

// FROM_BASE64 returns the base-64 value of c, given that c is a base-64
// character.
func FROM_BASE64(c rune) uint64 {
	switch {
	case c >= 'A' && c <= 'Z':
		return uint64(c - 'A')
	case c >= 'a' && c <= 'z':
		return uint64(c - 'a' + 26)
	case c >= '0' && c <= '9':
		return uint64(c - '0' + 52)
	case c == '+':
		return 62
	}
	return 63
}

// TO_BASE64 returns the base-64 character of the bottom 6 bits of n.
func TO_BASE64(n uint64) byte {
	return "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"[n&0x3f]
}

// DECODE_DIRECT reports whether this byte encountered in a UTF-7 string
// should be decoded as itself. We are permissive on decoding; the only
// ASCII byte not decoding to itself is the + which begins a base64 string.
func DECODE_DIRECT(c rune) bool {
	return c <= 127 && c != '+'
}

/* The UTF-7 encoder treats ASCII characters differently according to
 * whether they are Set D, Set O, Whitespace, or special (i.e. none of
 * the above).  See RFC2152.  This array identifies these different
 * sets:
 * 0 : "Set D"
 *     alphanumeric and '(),-./:?
 * 1 : "Set O"
 *     !"#$%&*;<=>@[]^_`{|}
 * 2 : "whitespace"
 *     ht nl cr sp
 * 3 : special (must be base64 encoded)
 *     everything else (i.e. +\~ and non-printing codes 0-8 11-12 14-31 127)
 */

var utf7_category = [128]byte{
	/* nul soh stx etx eot enq ack bel bs  ht  nl  vt  np  cr  so  si  */
	3, 3, 3, 3, 3, 3, 3, 3, 3, 2, 2, 3, 3, 2, 3, 3,
	/* dle dc1 dc2 dc3 dc4 nak syn etb can em  sub esc fs  gs  rs  us  */
	3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3,
	/* sp   !   "   #   $   %   &   '   (   )   *   +   ,   -   .   /  */
	2, 1, 1, 1, 1, 1, 1, 0, 0, 0, 1, 3, 0, 0, 0, 0,
	/*  0   1   2   3   4   5   6   7   8   9   :   ;   <   =   >   ?  */
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 0,
	/*  @   A   B   C   D   E   F   G   H   I   J   K   L   M   N   O  */
	1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	/*  P   Q   R   S   T   U   V   W   X   Y   Z   [   \   ]   ^   _  */
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 3, 1, 1, 1,
	/*  `   a   b   c   d   e   f   g   h   i   j   k   l   m   n   o  */
	1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	/*  p   q   r   s   t   u   v   w   x   y   z   {   |   }   ~  del */
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 1, 3, 3,
}

// ENCODE_DIRECT reports whether this character should be encoded as
// itself. The answer depends on whether we are encoding set O as itself,
// and also on whether we are encoding whitespace as itself. RFC2152 makes
// it clear that the answers to these questions vary between applications,
// so this code needs to be flexible.
func ENCODE_DIRECT(c rune, directO, directWS bool) bool {
	return c < 128 && c > 0 &&
		((utf7_category[c] == 0) ||
			(directWS && (utf7_category[c] == 2)) ||
			(directO && (utf7_category[c] == 1)))
}

// PyUnicode_DecodeUTF7 decodes the UTF-7 s.
func PyUnicode_DecodeUTF7(ts *ThreadState, s string, errors cstring) Value {
	return PyUnicode_DecodeUTF7Stateful(ts, s, errors, nil)
}

/* The decoder.  The only state we preserve is our read position,
 * i.e. how many characters we have consumed.  So if we end in the
 * middle of a shift sequence we have to back off the read position
 * and the output to the beginning of the sequence, otherwise we lose
 * all the shift state (seen bits, number of bits seen, high
 * surrogate). */

// PyUnicode_DecodeUTF7Stateful decodes the UTF-7 s; with consumed, a shift
// sequence at the end is left for the next call and *consumed is set to
// the bytes decoded.
//
// orochi: C's goto restart, which goes back into the loop after the
// error handler of an unterminated shift sequence, is the continue of the
// outer loop.
func PyUnicode_DecodeUTF7Stateful(ts *ThreadState, s string, errors cstring, consumed *int) Value {
	starts := s
	var startinpos int
	var endinpos int
	var e int
	var writer PyUnicodeWriter
	errmsg := ""
	inShift := 0
	var shiftOutStart int
	var base64bits uint = 0
	var base64buffer uint64 = 0
	var surrogate rune = 0
	var errorHandler Value
	var exc Value
	size := len(s)
	si := 0 // C's s

	if size == 0 {
		if consumed != nil {
			*consumed = 0
		}
		return unicode_empty.value()
	}

	/* Start off assuming it's all ASCII. Widen later as necessary. */
	_PyUnicodeWriter_Init(&writer)
	writer.min_length = size

	shiftOutStart = 0
	e = size

	for {
		for si < e {
			var ch rune
			// restart:
			ch = rune(starts[si])

			if inShift != 0 { /* in a base-64 section */
				if IS_BASE64(ch) { /* consume a base-64 character */
					base64buffer = (base64buffer << 6) | FROM_BASE64(ch)
					base64bits += 6
					si++
					if base64bits >= 16 {
						/* we have enough bits for a UTF-16 value */
						outCh := rune(base64buffer >> (base64bits - 16))
						base64bits -= 16
						base64buffer &= (1 << base64bits) - 1 /* clear high bits */
						if surrogate != 0 {
							/* expecting a second surrogate */
							if Py_UNICODE_IS_LOW_SURROGATE(outCh) {
								ch2 := Py_UNICODE_JOIN_SURROGATES(surrogate, outCh)
								if _PyUnicodeWriter_WriteChar(ts, &writer, ch2) < 0 {
									goto onError
								}
								surrogate = 0
								continue
							} else {
								if _PyUnicodeWriter_WriteChar(ts, &writer, surrogate) < 0 {
									goto onError
								}
								surrogate = 0
							}
						}
						if Py_UNICODE_IS_HIGH_SURROGATE(outCh) {
							/* first surrogate */
							surrogate = outCh
						} else {
							if _PyUnicodeWriter_WriteChar(ts, &writer, outCh) < 0 {
								goto onError
							}
						}
					}
				} else { /* now leaving a base-64 section */
					inShift = 0
					if base64bits > 0 { /* left-over bits */
						if base64bits >= 6 {
							/* We've seen at least one base-64 character */
							si++
							errmsg = "partial character in shift sequence"
							goto utf7Error
						} else {
							/* Some bits remain; they should be zero */
							if base64buffer != 0 {
								si++
								errmsg = "non-zero padding bits in shift sequence"
								goto utf7Error
							}
						}
					}
					if surrogate != 0 && DECODE_DIRECT(ch) {
						if _PyUnicodeWriter_WriteChar(ts, &writer, surrogate) < 0 {
							goto onError
						}
					}
					surrogate = 0
					if ch == '-' {
						/* '-' is absorbed; other terminating
						   characters are preserved */
						si++
					}
				}
			} else if ch == '+' {
				startinpos = si
				si++                             /* consume '+' */
				if si < e && starts[si] == '-' { /* '+-' encodes '+' */
					si++
					if _PyUnicodeWriter_WriteChar(ts, &writer, '+') < 0 {
						goto onError
					}
				} else if si < e && !IS_BASE64(rune(starts[si])) {
					si++
					errmsg = "ill-formed sequence"
					goto utf7Error
				} else { /* begin base64-encoded section */
					inShift = 1
					surrogate = 0
					shiftOutStart = writer.pos
					base64bits = 0
					base64buffer = 0
				}
			} else if DECODE_DIRECT(ch) { /* character decodes as itself */
				si++
				if _PyUnicodeWriter_WriteChar(ts, &writer, ch) < 0 {
					goto onError
				}
			} else {
				startinpos = si
				si++
				errmsg = "unexpected special character"
				goto utf7Error
			}
			continue
		utf7Error:
			endinpos = si
			if unicode_decode_call_errorhandler_writer(ts,
				errors, &errorHandler,
				"utf7", errmsg,
				&starts, &startinpos, &endinpos, &exc, &si,
				&writer) != 0 {
				goto onError
			}
			e = len(starts)
		}

		/* end of string */

		if inShift != 0 && consumed == nil { /* in shift sequence, no more to follow */
			/* if we're in an inconsistent state, that's an error */
			inShift = 0
			if surrogate != 0 ||
				(base64bits >= 6) ||
				(base64bits > 0 && base64buffer != 0) {
				endinpos = size
				if unicode_decode_call_errorhandler_writer(ts,
					errors, &errorHandler,
					"utf7", "unterminated shift sequence",
					&starts, &startinpos, &endinpos, &exc, &si,
					&writer) != 0 {
					goto onError
				}
				e = len(starts)
				if si < e {
					continue // goto restart
				}
			}
		}
		break
	}

	/* return state */
	if consumed != nil {
		if inShift != 0 {
			*consumed = startinpos
			if writer.pos != shiftOutStart && writer.maxchar > 127 {
				result := PyUnicode_FromKindAndData(ts,
					writer.kind, kindDataUnits(writer.kind, writer.data, shiftOutStart))
				_PyUnicodeWriter_Dealloc(&writer)
				return result
			}
			writer.pos = shiftOutStart /* back off output */
		} else {
			*consumed = si
		}
	}

	return _PyUnicodeWriter_Finish(ts, &writer)

onError:
	_PyUnicodeWriter_Dealloc(&writer)
	return NULL
}

// _PyUnicode_EncodeUTF7 encodes the str str to UTF-7, encoding the
// characters of Set O (base64SetO) and the whitespace (base64WhiteSpace)
// in base 64 when asked to. errors is not used: UTF-7 encodes every
// character.
func _PyUnicode_EncodeUTF7(ts *ThreadState, str Value,
	base64SetO int,
	base64WhiteSpace int,
	errors cstring) Value {
	var kind int
	var data string
	var len_ int
	var out []byte // C's v and out
	inShift := 0
	var i int
	var base64bits uint = 0
	var base64buffer uint64 = 0

	u := asStr(str)
	kind = PyUnicode_KIND(u)
	data = u.data
	len_ = PyUnicode_GET_LENGTH(u)

	if len_ == 0 {
		return PyBytes_FromStringAndSize("")
	}

	/* It might be possible to tighten this worst case */
	if len_ > maxSsize/8 {
		return PyErr_NoMemory(ts)
	}
	// orochi: a large output grows from the length of the str, as the worst case
	// is far from the usual one and would count against the memory limit. The 8
	// bytes more are those that the loop asks for before the last character.
	if len_*8 < memLargeAlloc {
		out = make([]byte, 0, len_*8)
	} else if out = bytesRoom(ts, nil, len_+8); out == nil {
		return NULL
	}

	for i = 0; i < len_; i++ {
		// A character takes 7 bytes at most: '+' and the 6 of two surrogates.
		if out = bytesRoom(ts, out, 8); out == nil {
			return NULL
		}
		ch := PyUnicode_READ(kind, data, i)

		if inShift != 0 {
			if ENCODE_DIRECT(ch, base64SetO == 0, base64WhiteSpace == 0) {
				/* shifting out */
				if base64bits != 0 { /* output remaining bits */
					out = append(out, TO_BASE64(base64buffer<<(6-base64bits)))
					base64buffer = 0
					base64bits = 0
				}
				inShift = 0
				/* Characters not in the BASE64 set implicitly unshift the sequence
				   so no '-' is required, except if the character is itself a '-' */
				if IS_BASE64(ch) || ch == '-' {
					out = append(out, '-')
				}
				out = append(out, byte(ch))
			} else {
				goto encode_char
			}
		} else { /* not in a shift sequence */
			if ch == '+' {
				out = append(out, '+')
				out = append(out, '-')
			} else if ENCODE_DIRECT(ch, base64SetO == 0, base64WhiteSpace == 0) {
				out = append(out, byte(ch))
			} else {
				out = append(out, '+')
				inShift = 1
				goto encode_char
			}
		}
		continue
	encode_char:
		if ch >= 0x10000 {
			/* code first surrogate */
			base64bits += 16
			base64buffer = (base64buffer << 16) | uint64(Py_UNICODE_HIGH_SURROGATE(ch))
			for base64bits >= 6 {
				out = append(out, TO_BASE64(base64buffer>>(base64bits-6)))
				base64bits -= 6
			}
			/* prepare second surrogate */
			ch = Py_UNICODE_LOW_SURROGATE(ch)
		}
		base64bits += 16
		base64buffer = (base64buffer << 16) | uint64(ch)
		for base64bits >= 6 {
			out = append(out, TO_BASE64(base64buffer>>(base64bits-6)))
			base64bits -= 6
		}
	}
	if out = bytesRoom(ts, out, 2); out == nil {
		return NULL
	}
	if base64bits != 0 {
		out = append(out, TO_BASE64(base64buffer<<(6-base64bits)))
	}
	if inShift != 0 {
		out = append(out, '-')
	}
	return bytesFromSlice(out)
}

/* --- Objects/stringlib/codecs.h: UTF-16 and UTF-32 ---------------------- */

// ucslib_utf16_decode decodes the UTF-16 s[*inptr:e] into dest from
// *outpos, a buffer of code units holding code points up to
// STRINGLIB_MAX_CHAR (0x7f for asciilib), until the end or a code point
// dest cannot hold, which it returns, consumed; else it returns 0 at the
// end (with an odd byte left at most), 1 for a high surrogate at the end
// (consumed), 2 for a lone low surrogate and 3 for a high surrogate
// without a low one (both consumed). *inptr and *outpos are moved past
// what was decoded.
//
// orochi: C instantiates it per kind (asciilib_utf16_decode,
// ucs1lib_..., ucs2lib_..., ucs4lib_...). Its fast path reads a C long of
// 8 bytes (SIZEOF_LONG and ALIGNOF_LONG of the 64-bit builds) from an
// aligned position, as C does.
func ucslib_utf16_decode[T ucs](s string, inptr *int, e int,
	dest []T, outpos *int,
	native_ordering int, STRINGLIB_MAX_CHAR rune) rune {
	const SIZEOF_LONG = 8
	const ALIGNOF_LONG = 8
	var t T
	STRINGLIB_SIZEOF_CHAR := int(unsafe.Sizeof(t))
	/* The pattern for constructing UCS2-repeated masks. */
	const UCS2_REPEAT_MASK uint64 = 0x0001000100010001
	/* The mask for fast checking. */
	var FAST_CHAR_MASK uint64
	if STRINGLIB_SIZEOF_CHAR == 1 {
		/* The mask for fast checking of whether a C 'long' contains a
		   non-ASCII or non-Latin1 UTF16-encoded characters. */
		FAST_CHAR_MASK = UCS2_REPEAT_MASK * uint64(0xFFFF&^STRINGLIB_MAX_CHAR)
	} else {
		/* The mask for fast checking of whether a C 'long' may contain
		   UTF16-encoded surrogate characters. This is an efficient heuristic,
		   assuming that non-surrogate characters with a code point >= 0x8000 are
		   rare in most input.
		*/
		FAST_CHAR_MASK = UCS2_REPEAT_MASK * 0x8000
	}
	/* The mask for fast byte-swapping. */
	const STRIPPED_MASK = UCS2_REPEAT_MASK * 0x00FF
	/* Swap bytes. */
	SWAB := func(value uint64) uint64 {
		return ((value >> 8) & STRIPPED_MASK) |
			((value & STRIPPED_MASK) << 8)
	}

	var ch rune
	q := *inptr
	p := *outpos
	/* Offsets from q for retrieving byte pairs in the right order. */
	var ihi, ilo int
	if PY_LITTLE_ENDIAN != 0 {
		ihi, ilo = b2i(native_ordering != 0), b2i(native_ordering == 0)
	} else {
		ihi, ilo = b2i(native_ordering == 0), b2i(native_ordering != 0)
	}
	e--

	for q < e {
		var ch2 rune
		/* First check for possible aligned read of a C 'long'. Unaligned
		   reads are more expensive, better to defer to another iteration. */
		if (uintptr(unsafe.Pointer(unsafe.StringData(s)))+uintptr(q))%ALIGNOF_LONG == 0 {
			/* Fast path for runs of in-range non-surrogate chars. */
			_q := q
			for _q+SIZEOF_LONG <= e {
				block := *(*uint64)(unsafe.Add(unsafe.Pointer(unsafe.StringData(s)), _q))
				if native_ordering != 0 {
					/* Can use buffer directly */
					if block&FAST_CHAR_MASK != 0 {
						break
					}
				} else {
					/* Need to byte-swap */
					if block&SWAB(FAST_CHAR_MASK) != 0 {
						break
					}
					if STRINGLIB_SIZEOF_CHAR == 1 {
						block >>= 8
					} else {
						block = SWAB(block)
					}
				}
				if PY_LITTLE_ENDIAN != 0 {
					dest[p+0] = T(block & 0xFFFF)
					dest[p+1] = T((block >> 16) & 0xFFFF)
					dest[p+2] = T((block >> 32) & 0xFFFF)
					dest[p+3] = T(block >> 48)
				} else {
					dest[p+0] = T(block >> 48)
					dest[p+1] = T((block >> 32) & 0xFFFF)
					dest[p+2] = T((block >> 16) & 0xFFFF)
					dest[p+3] = T(block & 0xFFFF)
				}
				_q += SIZEOF_LONG
				p += SIZEOF_LONG / 2
			}
			q = _q
			if q >= e {
				break
			}
		}

		ch = rune(s[q+ihi])<<8 | rune(s[q+ilo])
		q += 2
		if !Py_UNICODE_IS_SURROGATE(ch) {
			if STRINGLIB_SIZEOF_CHAR < 2 {
				if ch > STRINGLIB_MAX_CHAR {
					/* Out-of-range */
					goto Return
				}
			}
			dest[p] = T(ch)
			p++
			continue
		}

		/* UTF-16 code pair: */
		if !Py_UNICODE_IS_HIGH_SURROGATE(ch) {
			goto IllegalEncoding
		}
		if q >= e {
			goto UnexpectedEnd
		}
		ch2 = rune(s[q+ihi])<<8 | rune(s[q+ilo])
		q += 2
		if !Py_UNICODE_IS_LOW_SURROGATE(ch2) {
			goto IllegalSurrogate
		}
		ch = Py_UNICODE_JOIN_SURROGATES(ch, ch2)
		if STRINGLIB_SIZEOF_CHAR < 4 {
			/* Out-of-range */
			goto Return
		}
		dest[p] = T(ch)
		p++
	}
	ch = 0
Return:
	*inptr = q
	*outpos = p
	return ch
UnexpectedEnd:
	ch = 1
	goto Return
IllegalEncoding:
	ch = 2
	goto Return
IllegalSurrogate:
	ch = 3
	goto Return
}

// store16 stores the code unit ch at the unit index o of *v in the
// machine's byte order (C's store through an unsigned short pointer).
// orochi: where C would store past the end of the bytes object (an error
// handler that moves back over characters outside the BMP, which C does
// not reserve room for), *v grows.
func store16(v *[]byte, o int, ch uint16) {
	if 2*o+2 > len(*v) {
		*v = append(*v, make([]byte, 2*o+2-len(*v))...)
	}
	binary.NativeEndian.PutUint16((*v)[2*o:], ch)
}

// store32 is store16 for the uint32_t code units of UTF-32.
func store32(v *[]byte, o int, ch uint32) {
	if 4*o+4 > len(*v) {
		*v = append(*v, make([]byte, 4*o+4-len(*v))...)
	}
	binary.NativeEndian.PutUint32((*v)[4*o:], ch)
}

// storeBytes copies b to *v from the byte offset off (C's memcpy of a
// bytes replacement), growing *v as store16 does.
func storeBytes(v *[]byte, off int, b string) {
	if off+len(b) > len(*v) {
		*v = append(*v, make([]byte, off+len(b)-len(*v))...)
	}
	copy((*v)[off:], b)
}

// ucslib_utf16_encode encodes the len_ code units in to UTF-16 code units
// stored in *v from the unit index *outptr, in the machine's byte order
// (native_ordering) or the other. It returns the number of code units
// encoded: all of them, or fewer when it stops at a surrogate
// (STRINGLIB_MAX_CHAR >= 0x10000 for ucs4lib).
//
// orochi: C instantiates it per kind (ucs1lib_utf16_encode,
// ucs2lib_utf16_encode, ucs4lib_utf16_encode; not for asciilib).
func ucslib_utf16_encode[T ucs](in []T,
	len_ int,
	v *[]byte, outptr *int,
	native_ordering int) int {
	var t T
	STRINGLIB_SIZEOF_CHAR := int(unsafe.Sizeof(t))
	out := *outptr
	inp := 0
	end := len_
	if STRINGLIB_SIZEOF_CHAR == 1 {
		if native_ordering != 0 {
			unrolled_end := len_ &^ 3 // _Py_SIZE_ROUND_DOWN(len, 4)
			for inp < unrolled_end {
				store16(v, out+0, uint16(in[inp+0]))
				store16(v, out+1, uint16(in[inp+1]))
				store16(v, out+2, uint16(in[inp+2]))
				store16(v, out+3, uint16(in[inp+3]))
				inp += 4
				out += 4
			}
			for inp < end {
				store16(v, out, uint16(in[inp]))
				out++
				inp++
			}
		} else {
			SWAB2 := func(CH uint16) uint16 { return CH << 8 } /* high byte is zero */
			unrolled_end := len_ &^ 3
			for inp < unrolled_end {
				store16(v, out+0, SWAB2(uint16(in[inp+0])))
				store16(v, out+1, SWAB2(uint16(in[inp+1])))
				store16(v, out+2, SWAB2(uint16(in[inp+2])))
				store16(v, out+3, SWAB2(uint16(in[inp+3])))
				inp += 4
				out += 4
			}
			for inp < end {
				ch := rune(in[inp])
				inp++
				store16(v, out, SWAB2(uint16(ch)))
				out++
			}
		}
		*outptr = out
		return len_
	}
	STRINGLIB_MAX_CHAR := rune(0xFFFF)
	if STRINGLIB_SIZEOF_CHAR == 4 {
		STRINGLIB_MAX_CHAR = MAX_UNICODE
	}
	if native_ordering != 0 {
		if STRINGLIB_MAX_CHAR < 0x10000 {
			unrolled_end := len_ &^ 3
			for inp < unrolled_end {
				/* check if any character is a surrogate character */
				if ((rune(in[inp+0])^0xd800)&
					(rune(in[inp+1])^0xd800)&
					(rune(in[inp+2])^0xd800)&
					(rune(in[inp+3])^0xd800))&0xf800 == 0 {
					break
				}
				store16(v, out+0, uint16(in[inp+0]))
				store16(v, out+1, uint16(in[inp+1]))
				store16(v, out+2, uint16(in[inp+2]))
				store16(v, out+3, uint16(in[inp+3]))
				inp += 4
				out += 4
			}
		}
		for inp < end {
			var ch rune
			ch = rune(in[inp])
			inp++
			if ch < 0xd800 {
				store16(v, out, uint16(ch))
				out++
			} else if ch < 0xe000 {
				/* reject surrogate characters (U+D800-U+DFFF) */
				goto fail
			} else if STRINGLIB_MAX_CHAR >= 0x10000 && ch >= 0x10000 {
				store16(v, out+0, uint16(Py_UNICODE_HIGH_SURROGATE(ch)))
				store16(v, out+1, uint16(Py_UNICODE_LOW_SURROGATE(ch)))
				out += 2
			} else {
				store16(v, out, uint16(ch))
				out++
			}
		}
	} else {
		SWAB2 := func(CH uint16) uint16 { return (CH << 8) | (CH >> 8) }
		if STRINGLIB_MAX_CHAR < 0x10000 {
			unrolled_end := len_ &^ 3
			for inp < unrolled_end {
				/* check if any character is a surrogate character */
				if ((rune(in[inp+0])^0xd800)&
					(rune(in[inp+1])^0xd800)&
					(rune(in[inp+2])^0xd800)&
					(rune(in[inp+3])^0xd800))&0xf800 == 0 {
					break
				}
				store16(v, out+0, SWAB2(uint16(in[inp+0])))
				store16(v, out+1, SWAB2(uint16(in[inp+1])))
				store16(v, out+2, SWAB2(uint16(in[inp+2])))
				store16(v, out+3, SWAB2(uint16(in[inp+3])))
				inp += 4
				out += 4
			}
		}
		for inp < end {
			ch := rune(in[inp])
			inp++
			if ch < 0xd800 {
				store16(v, out, SWAB2(uint16(ch)))
				out++
			} else if ch < 0xe000 {
				/* reject surrogate characters (U+D800-U+DFFF) */
				goto fail
			} else if STRINGLIB_MAX_CHAR >= 0x10000 && ch >= 0x10000 {
				ch1 := uint16(Py_UNICODE_HIGH_SURROGATE(ch))
				ch2 := uint16(Py_UNICODE_LOW_SURROGATE(ch))
				store16(v, out+0, SWAB2(ch1))
				store16(v, out+1, SWAB2(ch2))
				out += 2
			} else {
				store16(v, out, SWAB2(uint16(ch)))
				out++
			}
		}
	}
	*outptr = out
	return len_
fail:
	*outptr = out
	return len_ - (end - inp + 1)
}

// STRINGLIB_SWAB4 returns ch as a uint32_t with its bytes swapped.
func STRINGLIB_SWAB4[T ucs](ch T) uint32 {
	word := uint32(ch)
	switch unsafe.Sizeof(ch) {
	case 1:
		/* high bytes are zero */
		return word << 24
	case 2:
		/* high bytes are zero */
		return ((word & 0x00FF) << 24) | ((word & 0xFF00) << 8)
	}
	return word>>24 | (word>>8)&0xFF00 | (word<<8)&0xFF0000 | word<<24 // _Py_bswap32
}

// ucslib_utf32_encode encodes the len_ code units in to UTF-32 code units
// stored in *v from the unit index *outptr, in the machine's byte order
// (native_ordering) or the other. It returns the number of code units
// encoded: all of them, or fewer when it stops at a surrogate.
//
// orochi: C instantiates it per kind (ucs1lib_utf32_encode,
// ucs2lib_utf32_encode, ucs4lib_utf32_encode).
func ucslib_utf32_encode[T ucs](in []T,
	len_ int,
	v *[]byte, outptr *int,
	native_ordering int) int {
	var t T
	STRINGLIB_SIZEOF_CHAR := int(unsafe.Sizeof(t))
	out := *outptr
	inp := 0
	end := len_
	if native_ordering != 0 {
		unrolled_end := len_ &^ 3 // _Py_SIZE_ROUND_DOWN(len, 4)
		for inp < unrolled_end {
			if STRINGLIB_SIZEOF_CHAR > 1 {
				/* check if any character is a surrogate character */
				if ((uint32(in[inp+0])^0xd800)&
					(uint32(in[inp+1])^0xd800)&
					(uint32(in[inp+2])^0xd800)&
					(uint32(in[inp+3])^0xd800))&0xf800 == 0 {
					break
				}
			}
			store32(v, out+0, uint32(in[inp+0]))
			store32(v, out+1, uint32(in[inp+1]))
			store32(v, out+2, uint32(in[inp+2]))
			store32(v, out+3, uint32(in[inp+3]))
			inp += 4
			out += 4
		}
		for inp < end {
			var ch rune
			ch = rune(in[inp])
			inp++
			if STRINGLIB_SIZEOF_CHAR > 1 {
				if Py_UNICODE_IS_SURROGATE(ch) {
					/* reject surrogate characters (U+D800-U+DFFF) */
					goto fail
				}
			}
			store32(v, out, uint32(ch))
			out++
		}
	} else {
		unrolled_end := len_ &^ 3
		for inp < unrolled_end {
			if STRINGLIB_SIZEOF_CHAR > 1 {
				/* check if any character is a surrogate character */
				if ((uint32(in[inp+0])^0xd800)&
					(uint32(in[inp+1])^0xd800)&
					(uint32(in[inp+2])^0xd800)&
					(uint32(in[inp+3])^0xd800))&0xf800 == 0 {
					break
				}
			}
			store32(v, out+0, STRINGLIB_SWAB4(in[inp+0]))
			store32(v, out+1, STRINGLIB_SWAB4(in[inp+1]))
			store32(v, out+2, STRINGLIB_SWAB4(in[inp+2]))
			store32(v, out+3, STRINGLIB_SWAB4(in[inp+3]))
			inp += 4
			out += 4
		}
		for inp < end {
			ch := in[inp]
			inp++
			if STRINGLIB_SIZEOF_CHAR > 1 {
				if Py_UNICODE_IS_SURROGATE(rune(ch)) {
					/* reject surrogate characters (U+D800-U+DFFF) */
					goto fail
				}
			}
			store32(v, out, STRINGLIB_SWAB4(ch))
			out++
		}
	}
	*outptr = out
	return len_
fail:
	*outptr = out
	return len_ - (end - inp + 1)
}

/* --- UTF-32 Codec ------------------------------------------------------- */

// PyUnicode_DecodeUTF32 decodes the UTF-32 s; *byteorder (when byteorder
// is not nil) gives the byte order (-1 little endian, 1 big endian, 0 the
// BOM's or the native one) and is set to the one found.
func PyUnicode_DecodeUTF32(ts *ThreadState, s string,
	errors cstring,
	byteorder *int) Value {
	return PyUnicode_DecodeUTF32Stateful(ts, s, errors, byteorder, nil)
}

// PyUnicode_DecodeUTF32Stateful is PyUnicode_DecodeUTF32 that, with
// consumed, leaves an incomplete code unit at the end for the next call
// and sets *consumed to the bytes decoded.
func PyUnicode_DecodeUTF32Stateful(ts *ThreadState, s string,
	errors cstring,
	byteorder *int,
	consumed *int) Value {
	starts := s
	var startinpos int
	var endinpos int
	var writer PyUnicodeWriter
	var q, e int
	var le int
	bo := 0 /* assume native ordering by default */
	var encoding string
	errmsg := ""
	var errorHandler Value
	var exc Value
	size := len(s)

	q = 0
	e = q + size

	if byteorder != nil {
		bo = *byteorder
	}

	/* Check for BOM marks (U+FEFF) in the input and adjust current
	   byte order setting accordingly. In native mode, the leading BOM
	   mark is skipped, in all other modes, it is copied to the output
	   stream as-is (giving a ZWNBSP character). */
	if bo == 0 && size >= 4 {
		bom := uint32(starts[q+3])<<24 | uint32(starts[q+2])<<16 | uint32(starts[q+1])<<8 | uint32(starts[q])
		if bom == 0x0000FEFF {
			bo = -1
			q += 4
		} else if bom == 0xFFFE0000 {
			bo = 1
			q += 4
		}
		if byteorder != nil {
			*byteorder = bo
		}
	}

	if q == e {
		if consumed != nil {
			*consumed = size
		}
		return unicode_empty.value()
	}

	if PY_LITTLE_ENDIAN == 0 { // WORDS_BIGENDIAN
		le = b2i(bo < 0)
	} else {
		le = b2i(bo <= 0)
	}
	if le != 0 {
		encoding = "utf-32-le"
	} else {
		encoding = "utf-32-be"
	}

	_PyUnicodeWriter_Init(&writer)
	writer.min_length = (e - q + 3) / 4
	if _PyUnicodeWriter_Prepare(ts, &writer, writer.min_length, 127) == -1 {
		goto onError
	}

	for {
		var ch uint32 = 0
		maxch := uint32(PyUnicode_MAX_CHAR_VALUE(writer.buffer))

		if e-q >= 4 {
			kind := writer.kind
			data := writer.data
			last := e - 4
			pos := writer.pos
			if le != 0 {
				for {
					ch = uint32(starts[q+3])<<24 | uint32(starts[q+2])<<16 | uint32(starts[q+1])<<8 | uint32(starts[q])
					if ch > maxch {
						break
					}
					if kind != PyUnicode_1BYTE_KIND &&
						Py_UNICODE_IS_SURROGATE(rune(ch)) {
						break
					}
					PyUnicode_WRITE(kind, data, pos, rune(ch))
					pos++
					q += 4
					if !(q <= last) {
						break
					}
				}
			} else {
				for {
					ch = uint32(starts[q])<<24 | uint32(starts[q+1])<<16 | uint32(starts[q+2])<<8 | uint32(starts[q+3])
					if ch > maxch {
						break
					}
					if kind != PyUnicode_1BYTE_KIND &&
						Py_UNICODE_IS_SURROGATE(rune(ch)) {
						break
					}
					PyUnicode_WRITE(kind, data, pos, rune(ch))
					pos++
					q += 4
					if !(q <= last) {
						break
					}
				}
			}
			writer.pos = pos
		}

		if Py_UNICODE_IS_SURROGATE(rune(ch)) {
			errmsg = "code point in surrogate code point range(0xd800, 0xe000)"
			startinpos = q
			endinpos = startinpos + 4
		} else if ch <= maxch {
			if q == e || consumed != nil {
				break
			}
			/* remaining bytes at the end? (size should be divisible by 4) */
			errmsg = "truncated data"
			startinpos = q
			endinpos = e
		} else {
			if ch < 0x110000 {
				if _PyUnicodeWriter_WriteChar(ts, &writer, rune(ch)) < 0 {
					goto onError
				}
				q += 4
				continue
			}
			errmsg = "code point not in range(0x110000)"
			startinpos = q
			endinpos = startinpos + 4
		}

		/* The remaining input chars are ignored if the callback
		   chooses to skip the input */
		if unicode_decode_call_errorhandler_writer(ts,
			errors, &errorHandler,
			encoding, errmsg,
			&starts, &startinpos, &endinpos, &exc, &q,
			&writer) != 0 {
			goto onError
		}
		e = len(starts)
	}

	if consumed != nil {
		*consumed = q
	}

	return _PyUnicodeWriter_Finish(ts, &writer)

onError:
	_PyUnicodeWriter_Dealloc(&writer)
	return NULL
}

// _PyUnicode_EncodeUTF32 encodes the str str to UTF-32: little endian
// (byteorder -1), big endian (1), or with a BOM in the native order (0).
func _PyUnicode_EncodeUTF32(ts *ThreadState, str Value,
	errors cstring,
	byteorder int) Value {
	var kind int
	var len_ int
	var v []byte
	var out int
	var native_ordering int
	if PY_LITTLE_ENDIAN != 0 {
		native_ordering = b2i(byteorder <= 0)
	} else {
		native_ordering = b2i(byteorder >= 0)
	}
	var encoding string
	var nsize, pos int
	var errorHandler Value
	var exc Value
	var rep Value
	var u *StrObject

	if !PyUnicode_Check(str) {
		PyErr_BadArgument(ts)
		return NULL
	}
	u = asStr(str)
	kind = PyUnicode_KIND(u)
	len_ = PyUnicode_GET_LENGTH(u)

	if len_ > maxSsize/4-b2i(byteorder == 0) {
		return PyErr_NoMemory(ts)
	}
	nsize = len_ + b2i(byteorder == 0)
	if largeRefused(ts, nsize*4) {
		return NULL
	}
	v = make([]byte, nsize*4)

	/* output buffer is 4-bytes aligned */
	if byteorder == 0 {
		store32(&v, out, 0xFEFF)
		out++
	}
	if len_ == 0 {
		goto done
	}

	if byteorder == -1 {
		encoding = "utf-32-le"
	} else if byteorder == 1 {
		encoding = "utf-32-be"
	} else {
		encoding = "utf-32"
	}

	if kind == PyUnicode_1BYTE_KIND {
		ucslib_utf32_encode(PyUnicode_1BYTE_DATA(u), len_, &v, &out, native_ordering)
		goto done
	}

	pos = 0
	for pos < len_ {
		var newpos, repsize, moreunits int

		if kind == PyUnicode_2BYTE_KIND {
			pos += ucslib_utf32_encode(PyUnicode_2BYTE_DATA(u)[pos:], len_-pos,
				&v, &out, native_ordering)
		} else {
			pos += ucslib_utf32_encode(PyUnicode_4BYTE_DATA(u)[pos:], len_-pos,
				&v, &out, native_ordering)
		}
		if pos == len_ {
			break
		}

		rep = unicode_encode_call_errorhandler(ts,
			errors, &errorHandler,
			encoding, "surrogates not allowed",
			u, &exc, pos, pos+1, &newpos)
		if rep.IsNULL() {
			goto error
		}

		if PyBytes_Check(rep) {
			repsize = PyBytes_GET_SIZE(rep)
			if repsize&3 != 0 {
				raise_encode_exception(ts, &exc, encoding,
					u, pos, pos+1,
					"surrogates not allowed")
				goto error
			}
			moreunits = repsize / 4
		} else {
			repsize = PyUnicode_GET_LENGTH(asStr(rep))
			moreunits = repsize
			if !PyUnicode_IS_ASCII(asStr(rep)) {
				raise_encode_exception(ts, &exc, encoding,
					u, pos, pos+1,
					"surrogates not allowed")
				goto error
			}
		}
		moreunits += pos - newpos
		pos = newpos

		/* four bytes are reserved for each surrogate */
		if moreunits > 0 {
			if moreunits >= (maxSsize-len(v))/4 {
				/* integer overflow */
				PyErr_NoMemory(ts)
				goto error
			}
			if v = bytesRoom(ts, v, 4*moreunits); v == nil {
				goto error
			}
			v = append(v, make([]byte, 4*moreunits)...) // _PyBytes_Resize
		}

		if PyBytes_Check(rep) {
			storeBytes(&v, 4*out, PyBytes_AS_STRING(rep)) // memcpy
			out += repsize / 4
		} else /* rep is unicode */ {
			ucslib_utf32_encode(PyUnicode_1BYTE_DATA(asStr(rep)), repsize,
				&v, &out, native_ordering)
		}

		rep = NULL // Py_CLEAR
	}

	/* Cut back to size actually needed. This is necessary for, for example,
	   encoding of a string containing isolated surrogates and the 'ignore'
	   handler is used. */
	nsize = out * 4
	if nsize != len(v) {
		v = v[:nsize]
	}
done:
	return bytesFromSlice(v)
error:
	return NULL
}

// PyUnicode_AsUTF32String encodes the str unicode to UTF-32 with a BOM.
func PyUnicode_AsUTF32String(ts *ThreadState, unicode Value) Value {
	return _PyUnicode_EncodeUTF32(ts, unicode, cstring{}, 0)
}

/* --- UTF-16 Codec ------------------------------------------------------- */

// PyUnicode_DecodeUTF16 decodes the UTF-16 s; *byteorder (when byteorder
// is not nil) gives the byte order (-1 little endian, 1 big endian, 0 the
// BOM's or the native one) and is set to the one found.
func PyUnicode_DecodeUTF16(ts *ThreadState, s string,
	errors cstring,
	byteorder *int) Value {
	return PyUnicode_DecodeUTF16Stateful(ts, s, errors, byteorder, nil)
}

// PyUnicode_DecodeUTF16Stateful is PyUnicode_DecodeUTF16 that, with
// consumed, leaves an incomplete code unit or surrogate pair at the end
// for the next call and sets *consumed to the bytes decoded.
func PyUnicode_DecodeUTF16Stateful(ts *ThreadState, s string,
	errors cstring,
	byteorder *int,
	consumed *int) Value {
	starts := s
	var startinpos int
	var endinpos int
	var writer PyUnicodeWriter
	var q, e int
	bo := 0 /* assume native ordering by default */
	var native_ordering int
	errmsg := ""
	var errorHandler Value
	var exc Value
	var encoding string
	size := len(s)

	q = 0
	e = q + size

	if byteorder != nil {
		bo = *byteorder
	}

	/* Check for BOM marks (U+FEFF) in the input and adjust current
	   byte order setting accordingly. In native mode, the leading BOM
	   mark is skipped, in all other modes, it is copied to the output
	   stream as-is (giving a ZWNBSP character). */
	if bo == 0 && size >= 2 {
		bom := rune(starts[q+1])<<8 | rune(starts[q])
		if bom == 0xFEFF {
			q += 2
			bo = -1
		} else if bom == 0xFFFE {
			q += 2
			bo = 1
		}
		if byteorder != nil {
			*byteorder = bo
		}
	}

	if q == e {
		if consumed != nil {
			*consumed = size
		}
		return unicode_empty.value()
	}

	if PY_LITTLE_ENDIAN != 0 {
		native_ordering = b2i(bo <= 0)
		if bo <= 0 {
			encoding = "utf-16-le"
		} else {
			encoding = "utf-16-be"
		}
	} else {
		native_ordering = b2i(bo >= 0)
		if bo >= 0 {
			encoding = "utf-16-be"
		} else {
			encoding = "utf-16-le"
		}
	}

	/* Note: size will always be longer than the resulting Unicode
	   character count normally.  Error handler will take care of
	   resizing when needed. */
	_PyUnicodeWriter_Init(&writer)
	writer.min_length = (e - q + 1) / 2
	if _PyUnicodeWriter_Prepare(ts, &writer, writer.min_length, 127) == -1 {
		goto onError
	}

	for {
		var ch rune = 0
		if e-q >= 2 {
			kind := writer.kind
			if kind == PyUnicode_1BYTE_KIND {
				if PyUnicode_IS_ASCII(writer.buffer) {
					ch = ucslib_utf16_decode(starts, &q, e,
						writer.data, &writer.pos,
						native_ordering, 0x7f)
				} else {
					ch = ucslib_utf16_decode(starts, &q, e,
						writer.data, &writer.pos,
						native_ordering, 0xff)
				}
			} else if kind == PyUnicode_2BYTE_KIND {
				ch = ucslib_utf16_decode(starts, &q, e,
					ucsData[uint16](writer.data), &writer.pos,
					native_ordering, 0xffff)
			} else {
				ch = ucslib_utf16_decode(starts, &q, e,
					ucsData[uint32](writer.data), &writer.pos,
					native_ordering, MAX_UNICODE)
			}
		}

		switch ch {
		case 0:
			/* remaining byte at the end? (size should be even) */
			if q == e || consumed != nil {
				goto End
			}
			errmsg = "truncated data"
			startinpos = q
			endinpos = e
			/* The remaining input chars are ignored if the callback
			   chooses to skip the input */
		case 1:
			q -= 2
			if consumed != nil {
				goto End
			}
			errmsg = "unexpected end of data"
			startinpos = q
			endinpos = e
		case 2:
			errmsg = "illegal encoding"
			startinpos = q - 2
			endinpos = startinpos + 2
		case 3:
			errmsg = "illegal UTF-16 surrogate"
			startinpos = q - 4
			endinpos = startinpos + 2
		default:
			if _PyUnicodeWriter_WriteChar(ts, &writer, ch) < 0 {
				goto onError
			}
			continue
		}

		if unicode_decode_call_errorhandler_writer(ts,
			errors,
			&errorHandler,
			encoding, errmsg,
			&starts,
			&startinpos,
			&endinpos,
			&exc,
			&q,
			&writer) != 0 {
			goto onError
		}
		e = len(starts)
	}

End:
	if consumed != nil {
		*consumed = q
	}

	return _PyUnicodeWriter_Finish(ts, &writer)

onError:
	_PyUnicodeWriter_Dealloc(&writer)
	return NULL
}

// _PyUnicode_EncodeUTF16 encodes the str str to UTF-16: little endian
// (byteorder -1), big endian (1), or with a BOM in the native order (0).
func _PyUnicode_EncodeUTF16(ts *ThreadState, str Value,
	errors cstring,
	byteorder int) Value {
	var kind int
	var len_ int
	var v []byte
	var out int
	var pairs int
	var native_ordering int
	if PY_LITTLE_ENDIAN == 0 { // PY_BIG_ENDIAN
		native_ordering = b2i(byteorder >= 0)
	} else {
		native_ordering = b2i(byteorder <= 0)
	}
	var encoding string
	var nsize, pos int
	var errorHandler Value
	var exc Value
	var rep Value
	var u *StrObject

	if !PyUnicode_Check(str) {
		PyErr_BadArgument(ts)
		return NULL
	}
	u = asStr(str)
	kind = PyUnicode_KIND(u)
	len_ = PyUnicode_GET_LENGTH(u)

	pairs = 0
	if kind == PyUnicode_4BYTE_KIND {
		for _, ch := range PyUnicode_4BYTE_DATA(u) {
			if ch >= 0x10000 {
				pairs++
			}
		}
	}
	if len_ > maxSsize/2-pairs-b2i(byteorder == 0) {
		return PyErr_NoMemory(ts)
	}
	nsize = len_ + pairs + b2i(byteorder == 0)
	if largeRefused(ts, nsize*2) {
		return NULL
	}
	v = make([]byte, nsize*2)

	/* output buffer is 2-bytes aligned */
	if byteorder == 0 {
		store16(&v, out, 0xFEFF)
		out++
	}
	if len_ == 0 {
		goto done
	}

	if kind == PyUnicode_1BYTE_KIND {
		ucslib_utf16_encode(PyUnicode_1BYTE_DATA(u), len_, &v, &out, native_ordering)
		goto done
	}

	if byteorder < 0 {
		encoding = "utf-16-le"
	} else if byteorder > 0 {
		encoding = "utf-16-be"
	} else {
		encoding = "utf-16"
	}

	pos = 0
	for pos < len_ {
		var newpos, repsize, moreunits int

		if kind == PyUnicode_2BYTE_KIND {
			pos += ucslib_utf16_encode(PyUnicode_2BYTE_DATA(u)[pos:], len_-pos,
				&v, &out, native_ordering)
		} else {
			pos += ucslib_utf16_encode(PyUnicode_4BYTE_DATA(u)[pos:], len_-pos,
				&v, &out, native_ordering)
		}
		if pos == len_ {
			break
		}

		rep = unicode_encode_call_errorhandler(ts,
			errors, &errorHandler,
			encoding, "surrogates not allowed",
			u, &exc, pos, pos+1, &newpos)
		if rep.IsNULL() {
			goto error
		}

		if PyBytes_Check(rep) {
			repsize = PyBytes_GET_SIZE(rep)
			if repsize&1 != 0 {
				raise_encode_exception(ts, &exc, encoding,
					u, pos, pos+1,
					"surrogates not allowed")
				goto error
			}
			moreunits = repsize / 2
		} else {
			repsize = PyUnicode_GET_LENGTH(asStr(rep))
			moreunits = repsize
			if !PyUnicode_IS_ASCII(asStr(rep)) {
				raise_encode_exception(ts, &exc, encoding,
					u, pos, pos+1,
					"surrogates not allowed")
				goto error
			}
		}
		moreunits += pos - newpos
		pos = newpos

		/* two bytes are reserved for each surrogate */
		if moreunits > 0 {
			if moreunits >= (maxSsize-len(v))/2 {
				/* integer overflow */
				PyErr_NoMemory(ts)
				goto error
			}
			if v = bytesRoom(ts, v, 2*moreunits); v == nil {
				goto error
			}
			v = append(v, make([]byte, 2*moreunits)...) // _PyBytes_Resize
		}

		if PyBytes_Check(rep) {
			storeBytes(&v, 2*out, PyBytes_AS_STRING(rep)) // memcpy
			out += repsize / 2
		} else /* rep is unicode */ {
			ucslib_utf16_encode(PyUnicode_1BYTE_DATA(asStr(rep)), repsize,
				&v, &out, native_ordering)
		}

		rep = NULL // Py_CLEAR
	}

	/* Cut back to size actually needed. This is necessary for, for example,
	encoding of a string containing isolated surrogates and the 'ignore' handler
	is used. */
	nsize = out * 2
	if nsize != len(v) {
		v = v[:nsize]
	}
done:
	return bytesFromSlice(v)
error:
	return NULL
}

// PyUnicode_AsUTF16String encodes the str unicode to UTF-16 with a BOM.
func PyUnicode_AsUTF16String(ts *ThreadState, unicode Value) Value {
	return _PyUnicode_EncodeUTF16(ts, unicode, cstring{}, 0)
}

// _Py_unicode_state is the state of str that each interpreter has
// (Include/internal/pycore_interp_structs.h; the field unicode of
// Interpreter). orochi: it has ucnhash_capi alone: the codec of file names
// (fs_codec) is fixed (unicode_codecs.go's fs_codec), and the identifiers
// of _Py_Identifier (ids) are not translated. C's _PyUnicode_Fini sets
// ucnhash_capi to NULL for the next initialization of the interpreter,
// which in orochi is a new Interpreter (pycore_create_interpreter).
type _Py_unicode_state struct {
	ucnhash_capi atomic.Pointer[_PyUnicode_Name_CAPI]
}

// _PyUnicode_GetNameCAPI returns the name C API of the unicodedata module,
// the pointer of its capsule PyUnicodeData_CAPSULE_NAME, which it imports
// the first time and keeps in the interpreter; or nil with an exception
// set when the import fails, which the next call tries again.
func _PyUnicode_GetNameCAPI(ts *ThreadState) *_PyUnicode_Name_CAPI {
	interp := ts.interp // _PyInterpreterState_GET()
	var ucnhash_capi *_PyUnicode_Name_CAPI

	ucnhash_capi = interp.unicode.ucnhash_capi.Load()
	if ucnhash_capi == nil {
		if p := PyCapsule_Import(ts,
			PyUnicodeData_CAPSULE_NAME, 1); p != nil {
			ucnhash_capi = p.(*_PyUnicode_Name_CAPI) // (_PyUnicode_Name_CAPI *)
		}

		// It's fine if we overwrite the value here. It's always the same value.
		interp.unicode.ucnhash_capi.Store(ucnhash_capi)
	}
	return ucnhash_capi
}

/* --- Unicode Escape Codec ----------------------------------------------- */

// WRITE_ASCII_CHAR is the macro of the escape decoders that writes the
// ASCII character ch, for which writer has room.
func WRITE_ASCII_CHAR(writer *PyUnicodeWriter, ch rune) {
	PyUnicode_WRITE(writer.kind, writer.data, writer.pos, ch)
	writer.pos++
}

// WRITE_CHAR is the macro of the escape decoders that writes the code
// point ch. orochi: it returns -1 with an exception set where the macro
// goes to onError, else 0.
func WRITE_CHAR(ts *ThreadState, writer *PyUnicodeWriter, ch rune) int {
	if ch <= writer.maxchar {
		PyUnicode_WRITE(writer.kind, writer.data, writer.pos, ch)
		writer.pos++
	} else if _PyUnicodeWriter_WriteChar(ts, writer, ch) < 0 {
		return -1
	}
	return 0
}

// writer_room_for_rest is C's assert(end - s <= writer.size - writer.pos)
// after the error handler of the escape decoders, with rest the end - s of
// the assert: it makes room for rest more characters where the assert
// does not hold. It returns 0, or -1 with an exception set.
//
// orochi: the assert fails where a replacement is longer than the bytes
// it replaces and the rest of the input decodes to a character per byte,
// as min_length, which the escape decoders set to end - s + writer.pos
// before unicode_decode_call_errorhandler_writer adds replen - 1 to it,
// is one character short: CPython (a release build) then writes the last
// character into the code unit of the str's terminating NUL, which
// orochi's strs do not have.
func writer_room_for_rest(ts *ThreadState, writer *PyUnicodeWriter, rest int) int {
	if rest <= writer.size-writer.pos {
		return 0
	}
	return _PyUnicodeWriter_Prepare(ts, writer, rest, 127)
}

// _PyUnicode_DecodeUnicodeEscapeInternal2 decodes the unicode-escape s;
// with consumed, an incomplete escape at the end is left for the next
// call and *consumed is set to the bytes decoded. *first_invalid_escape_char
// is set to the first invalid escape's character (an octal value past 0o377
// or the byte after the backslash), or -1, and *first_invalid_escape_ptr to
// its position in s, or -1 (C's NULL) if there is none or an error handler
// has run.
//
// orochi: C's first_invalid_escape_ptr is a pointer into s, set only while
// starts is s: after the error handler runs, starts is the buffer of the
// UnicodeDecodeError's object, a copy of s (unicode_codecs.go's
// make_decode_exception may share s's memory, so the test is whether a
// handler has run).
func _PyUnicode_DecodeUnicodeEscapeInternal2(ts *ThreadState, s string,
	errors cstring,
	consumed *int,
	first_invalid_escape_char *int,
	first_invalid_escape_ptr *int) Value {
	starts := s
	handler_ran := false // starts != initial_starts
	var writer PyUnicodeWriter
	var end int
	var errorHandler Value
	var exc Value
	var ucnhash_capi *_PyUnicode_Name_CAPI
	size := len(s)
	si := 0 // C's s

	// so we can remember if we've seen an invalid escape char or not
	*first_invalid_escape_char = -1
	*first_invalid_escape_ptr = -1

	if size == 0 {
		if consumed != nil {
			*consumed = 0
		}
		return unicode_empty.value()
	}
	/* Escaped strings will always be longer than the resulting
	   Unicode string, so we start with size here and then reduce the
	   length after conversion to the true value.
	   (but if the error callback returns a long replacement string
	   we'll have to allocate more space) */
	_PyUnicodeWriter_Init(&writer)
	writer.min_length = size
	if _PyUnicodeWriter_Prepare(ts, &writer, size, 127) < 0 {
		goto onError
	}

	end = si + size
	for si < end {
		c := starts[si]
		si++
		var ch uint32
		var count int
		var message string
		var startinpos int

		/* Non-escape characters are interpreted as Unicode ordinals */
		if c != '\\' {
			if WRITE_CHAR(ts, &writer, rune(c)) < 0 {
				goto onError
			}
			continue
		}

		startinpos = si - 1
		/* \ - Escapes */
		if si >= end {
			message = "\\ at end of string"
			goto incomplete
		}
		c = starts[si]
		si++

		switch c {

		/* \x escapes */
		case '\n':
			continue
		case '\\':
			WRITE_ASCII_CHAR(&writer, '\\')
			continue
		case '\'':
			WRITE_ASCII_CHAR(&writer, '\'')
			continue
		case '"':
			WRITE_ASCII_CHAR(&writer, '"')
			continue
		case 'b':
			WRITE_ASCII_CHAR(&writer, '\b')
			continue
		/* FF */
		case 'f':
			WRITE_ASCII_CHAR(&writer, '\014')
			continue
		case 't':
			WRITE_ASCII_CHAR(&writer, '\t')
			continue
		case 'n':
			WRITE_ASCII_CHAR(&writer, '\n')
			continue
		case 'r':
			WRITE_ASCII_CHAR(&writer, '\r')
			continue
		/* VT */
		case 'v':
			WRITE_ASCII_CHAR(&writer, '\013')
			continue
		/* BEL, not classic C */
		case 'a':
			WRITE_ASCII_CHAR(&writer, '\007')
			continue

		/* \OOO (octal) escapes */
		case '0', '1', '2', '3',
			'4', '5', '6', '7':
			ch = uint32(c - '0')
			if si < end && '0' <= starts[si] && starts[si] <= '7' {
				ch = (ch << 3) + uint32(starts[si]) - '0'
				si++
				if si < end && '0' <= starts[si] && starts[si] <= '7' {
					ch = (ch << 3) + uint32(starts[si]) - '0'
					si++
				}
			}
			if ch > 0377 {
				if *first_invalid_escape_char == -1 {
					*first_invalid_escape_char = int(ch)
					if !handler_ran {
						/* Back up 3 chars, since we've already incremented s. */
						*first_invalid_escape_ptr = si - 3
					}
				}
			}
			if WRITE_CHAR(ts, &writer, rune(ch)) < 0 {
				goto onError
			}
			continue

		/* hex escapes */
		/* \xXX */
		/* \uXXXX */
		/* \UXXXXXXXX */
		// orochi: the cases 'x' and 'u' set count and message and go to
		// hexescape, in case 'U': here the three share the case.
		case 'x', 'u', 'U':
			switch c {
			case 'x':
				count = 2
				message = "truncated \\xXX escape"
			case 'u':
				count = 4
				message = "truncated \\uXXXX escape"
			default:
				count = 8
				message = "truncated \\UXXXXXXXX escape"
			}
			// hexescape:
			for ch = 0; count != 0; si, count = si+1, count-1 {
				if si >= end {
					goto incomplete
				}
				c = starts[si]
				ch <<= 4
				if c >= '0' && c <= '9' {
					ch += uint32(c - '0')
				} else if c >= 'a' && c <= 'f' {
					ch += uint32(c - ('a' - 10))
				} else if c >= 'A' && c <= 'F' {
					ch += uint32(c - ('A' - 10))
				} else {
					goto error
				}
			}

			/* when we get here, ch is a 32-bit unicode character */
			if ch > MAX_UNICODE {
				message = "illegal Unicode character"
				goto error
			}

			if WRITE_CHAR(ts, &writer, rune(ch)) < 0 {
				goto onError
			}
			continue

		/* \N{name} */
		case 'N':
			ucnhash_capi = _PyUnicode_GetNameCAPI(ts)
			if ucnhash_capi == nil {
				PyErr_SetString(ts,
					PyExc_UnicodeError,
					"\\N escapes not supported (can't load unicodedata module)",
				)
				goto onError
			}

			message = "malformed \\N character escape"
			if si >= end {
				goto incomplete
			}
			if starts[si] == '{' {
				si++
				start := si
				/* look for the closing brace */
				for si < end && starts[si] != '}' {
					si++
				}
				if si >= end {
					goto incomplete
				}
				namelen := si - start
				if namelen != 0 {
					/* found a name.  look it up in the unicode database */
					si++
					ch = 0xffffffff /* in case 'getcode' messes up */
					// orochi: getcode stores the code point in a rune, ch
					// is a Py_UCS4.
					code := rune(ch)
					if namelen <= math.MaxInt32 &&
						ucnhash_capi.getcode(starts[start:], namelen,
							&code, 0) != 0 {
						ch = uint32(code)
						// assert(ch <= MAX_UNICODE)
						if WRITE_CHAR(ts, &writer, rune(ch)) < 0 {
							goto onError
						}
						continue
					}
					message = "unknown Unicode character name"
				}
			}
			goto error

		default:
			if *first_invalid_escape_char == -1 {
				*first_invalid_escape_char = int(c)
				if !handler_ran {
					/* Back up one char, since we've already incremented s. */
					*first_invalid_escape_ptr = si - 1
				}
			}
			WRITE_ASCII_CHAR(&writer, '\\')
			if WRITE_CHAR(ts, &writer, rune(c)) < 0 {
				goto onError
			}
			continue
		}

	incomplete:
		if consumed != nil {
			*consumed = startinpos
			break
		}
	error:
		endinpos := si
		writer.min_length = end - si + writer.pos
		if unicode_decode_call_errorhandler_writer(ts,
			errors, &errorHandler,
			"unicodeescape", message,
			&starts, &startinpos, &endinpos, &exc, &si,
			&writer) != 0 {
			goto onError
		}
		end = len(starts)
		handler_ran = true
		if writer_room_for_rest(ts, &writer, end-si) < 0 {
			goto onError
		}
	}

	return _PyUnicodeWriter_Finish(ts, &writer)

onError:
	_PyUnicodeWriter_Dealloc(&writer)
	return NULL
}

// _PyUnicode_DecodeUnicodeEscapeStateful is
// _PyUnicode_DecodeUnicodeEscapeInternal2 that warns about the first
// invalid escape with a DeprecationWarning.
func _PyUnicode_DecodeUnicodeEscapeStateful(ts *ThreadState, s string,
	errors cstring,
	consumed *int) Value {
	var first_invalid_escape_char int
	var first_invalid_escape_ptr int
	result := _PyUnicode_DecodeUnicodeEscapeInternal2(ts, s, errors,
		consumed,
		&first_invalid_escape_char,
		&first_invalid_escape_ptr)
	if result.IsNULL() {
		return NULL
	}
	if first_invalid_escape_char != -1 {
		if first_invalid_escape_char > 0xff {
			if PyErr_WarnFormat(ts, PyExc_DeprecationWarning, 1,
				"\"\\%o\" is an invalid octal escape sequence. "+
					"Such sequences will not work in the future. ",
				first_invalid_escape_char) < 0 {
				return NULL
			}
		} else {
			if PyErr_WarnFormat(ts, PyExc_DeprecationWarning, 1,
				"\"\\%c\" is an invalid escape sequence. "+
					"Such sequences will not work in the future. ",
				first_invalid_escape_char) < 0 {
				return NULL
			}
		}
	}
	return result
}

// PyUnicode_DecodeUnicodeEscape decodes the unicode-escape s.
func PyUnicode_DecodeUnicodeEscape(ts *ThreadState, s string,
	errors cstring) Value {
	return _PyUnicode_DecodeUnicodeEscapeStateful(ts, s, errors, nil)
}

/* Return a Unicode-Escape string version of the Unicode object. */

// escapedSize returns the number of bytes that PyUnicode_AsUnicodeEscapeString
// makes of u, or PyUnicode_AsRawUnicodeEscapeString with raw.
func escapedSize(u *StrObject, raw bool) int {
	kind, data := PyUnicode_KIND(u), u.data
	size := 0
	for i := range PyUnicode_GET_LENGTH(u) {
		switch ch := PyUnicode_READ(kind, data, i); {
		case ch >= 0x10000:
			size += 10
		case ch >= 0x100:
			size += 6
		case raw || ch >= ' ' && ch < 127 && ch != '\\':
			size++
		case ch == '\\' || ch == '\t' || ch == '\n' || ch == '\r':
			size += 2
		default:
			size += 4
		}
	}
	return size
}

// PyUnicode_AsUnicodeEscapeString encodes the str unicode to
// unicode-escape.
func PyUnicode_AsUnicodeEscapeString(ts *ThreadState, unicode Value) Value {
	var i, len_ int
	var kind int
	var data string
	var expandsize int

	/* Initial allocation is based on the longest-possible character
	   escape.

	   For UCS1 strings it's '\xxx', 4 bytes per source character.
	   For UCS2 strings it's '\uxxxx', 6 bytes per source character.
	   For UCS4 strings it's '\U00xxxxxx', 10 bytes per source character.
	*/

	if !PyUnicode_Check(unicode) {
		PyErr_BadArgument(ts)
		return NULL
	}

	u := asStr(unicode)
	len_ = PyUnicode_GET_LENGTH(u)
	if len_ == 0 {
		return PyBytes_FromStringAndSize("")
	}

	kind = PyUnicode_KIND(u)
	data = u.data
	/* 4 byte characters can take up 10 bytes, 2 byte characters can take up 6
	   bytes, and 1 byte characters 4. */
	expandsize = kind*2 + 2
	if len_ > maxSsize/expandsize {
		return PyErr_NoMemory(ts)
	}
	size := expandsize * len_
	if size >= memLargeAlloc && allocTooLarge(size) {
		// orochi: there may be enough memory for the size that it takes, as the
		// worst case is far from the usual one.
		size = escapedSize(u, false)
		if largeRefused(ts, size) {
			return NULL
		}
	}
	p := make([]byte, 0, size)

	for i = 0; i < len_; i++ {
		ch := PyUnicode_READ(kind, data, i)

		/* U+0000-U+00ff range */
		if ch < 0x100 {
			if ch >= ' ' && ch < 127 {
				if ch != '\\' {
					/* Copy printable US ASCII as-is */
					p = append(p, byte(ch))
				} else {
					/* Escape backslashes */
					p = append(p, '\\')
					p = append(p, '\\')
				}
			} else if ch == '\t' {
				/* Map special whitespace to '\t', \n', '\r' */
				p = append(p, '\\')
				p = append(p, 't')
			} else if ch == '\n' {
				p = append(p, '\\')
				p = append(p, 'n')
			} else if ch == '\r' {
				p = append(p, '\\')
				p = append(p, 'r')
			} else {
				/* Map non-printable US ASCII and 8-bit characters to '\xHH' */
				p = append(p, '\\')
				p = append(p, 'x')
				p = append(p, Py_hexdigits[(ch>>4)&0x000F])
				p = append(p, Py_hexdigits[ch&0x000F])
			}
		} else if ch < 0x10000 {
			/* U+0100-U+ffff range: Map 16-bit characters to '\uHHHH' */
			p = append(p, '\\')
			p = append(p, 'u')
			p = append(p, Py_hexdigits[(ch>>12)&0x000F])
			p = append(p, Py_hexdigits[(ch>>8)&0x000F])
			p = append(p, Py_hexdigits[(ch>>4)&0x000F])
			p = append(p, Py_hexdigits[ch&0x000F])
		} else {
			/* U+010000-U+10ffff range: Map 21-bit characters to '\U00HHHHHH' */

			/* Make sure that the first two digits are zero */
			p = append(p, '\\')
			p = append(p, 'U')
			p = append(p, '0')
			p = append(p, '0')
			p = append(p, Py_hexdigits[(ch>>20)&0x0000000F])
			p = append(p, Py_hexdigits[(ch>>16)&0x0000000F])
			p = append(p, Py_hexdigits[(ch>>12)&0x0000000F])
			p = append(p, Py_hexdigits[(ch>>8)&0x0000000F])
			p = append(p, Py_hexdigits[(ch>>4)&0x0000000F])
			p = append(p, Py_hexdigits[ch&0x0000000F])
		}
	}

	return bytesFromSlice(p)
}

/* --- Raw Unicode Escape Codec ------------------------------------------- */

// _PyUnicode_DecodeRawUnicodeEscapeStateful decodes the raw-unicode-escape
// s; with consumed, an incomplete escape at the end is left for the next
// call and *consumed is set to the bytes decoded.
func _PyUnicode_DecodeRawUnicodeEscapeStateful(ts *ThreadState, s string,
	errors cstring,
	consumed *int) Value {
	starts := s
	var writer PyUnicodeWriter
	var end int
	var errorHandler Value
	var exc Value
	size := len(s)
	si := 0 // C's s

	if size == 0 {
		if consumed != nil {
			*consumed = 0
		}
		return unicode_empty.value()
	}

	/* Escaped strings will always be longer than the resulting
	   Unicode string, so we start with size here and then reduce the
	   length after conversion to the true value. (But decoding error
	   handler might have to resize the string) */
	_PyUnicodeWriter_Init(&writer)
	writer.min_length = size
	if _PyUnicodeWriter_Prepare(ts, &writer, size, 127) < 0 {
		goto onError
	}

	end = si + size
	for si < end {
		c := starts[si]
		si++
		var ch uint32
		var count int
		var message string
		var startinpos int

		/* Non-escape characters are interpreted as Unicode ordinals */
		if c != '\\' || (si >= end && consumed == nil) {
			if WRITE_CHAR(ts, &writer, rune(c)) < 0 {
				goto onError
			}
			continue
		}

		startinpos = si - 1
		/* \ - Escapes */
		if si >= end {
			// Set message to silent compiler warning.
			// Actually it is never used.
			message = "\\ at end of string"
			goto incomplete
		}

		c = starts[si]
		si++
		if c == 'u' {
			count = 4
			message = "truncated \\uXXXX escape"
		} else if c == 'U' {
			count = 8
			message = "truncated \\UXXXXXXXX escape"
		} else {
			PyUnicode_WRITE(writer.kind, writer.data, writer.pos, '\\')
			writer.pos++
			if WRITE_CHAR(ts, &writer, rune(c)) < 0 {
				goto onError
			}
			continue
		}

		/* \uHHHH with 4 hex digits, \U00HHHHHH with 8 */
		for ch = 0; count != 0; si, count = si+1, count-1 {
			if si >= end {
				goto incomplete
			}
			c = starts[si]
			ch <<= 4
			if c >= '0' && c <= '9' {
				ch += uint32(c - '0')
			} else if c >= 'a' && c <= 'f' {
				ch += uint32(c - ('a' - 10))
			} else if c >= 'A' && c <= 'F' {
				ch += uint32(c - ('A' - 10))
			} else {
				goto error
			}
		}
		if ch > MAX_UNICODE {
			message = "\\Uxxxxxxxx out of range"
			goto error
		}
		if WRITE_CHAR(ts, &writer, rune(ch)) < 0 {
			goto onError
		}
		continue

	incomplete:
		if consumed != nil {
			*consumed = startinpos
			break
		}
	error:
		endinpos := si
		writer.min_length = end - si + writer.pos
		if unicode_decode_call_errorhandler_writer(ts,
			errors, &errorHandler,
			"rawunicodeescape", message,
			&starts, &startinpos, &endinpos, &exc, &si,
			&writer) != 0 {
			goto onError
		}
		end = len(starts)
		if writer_room_for_rest(ts, &writer, end-si) < 0 {
			goto onError
		}
	}
	return _PyUnicodeWriter_Finish(ts, &writer)

onError:
	_PyUnicodeWriter_Dealloc(&writer)
	return NULL
}

// PyUnicode_DecodeRawUnicodeEscape decodes the raw-unicode-escape s.
func PyUnicode_DecodeRawUnicodeEscape(ts *ThreadState, s string,
	errors cstring) Value {
	return _PyUnicode_DecodeRawUnicodeEscapeStateful(ts, s, errors, nil)
}

// PyUnicode_AsRawUnicodeEscapeString encodes the str unicode to
// raw-unicode-escape.
func PyUnicode_AsRawUnicodeEscapeString(ts *ThreadState, unicode Value) Value {
	var expandsize, pos int
	var kind int
	var data string
	var len_ int

	if !PyUnicode_Check(unicode) {
		PyErr_BadArgument(ts)
		return NULL
	}
	u := asStr(unicode)
	kind = PyUnicode_KIND(u)
	data = u.data
	len_ = PyUnicode_GET_LENGTH(u)
	if kind == PyUnicode_1BYTE_KIND {
		return PyBytes_FromStringAndSize(data)
	}

	/* 4 byte characters can take up 10 bytes, 2 byte characters can take up 6
	   bytes, and 1 byte characters 4. */
	expandsize = kind*2 + 2

	if len_ > maxSsize/expandsize {
		return PyErr_NoMemory(ts)
	}
	size := expandsize * len_
	if size >= memLargeAlloc && allocTooLarge(size) {
		// orochi: there may be enough memory for the size that it takes, as the
		// worst case is far from the usual one.
		size = escapedSize(u, true)
		if largeRefused(ts, size) {
			return NULL
		}
	}
	p := make([]byte, 0, size)

	for pos = 0; pos < len_; pos++ {
		ch := PyUnicode_READ(kind, data, pos)

		/* U+0000-U+00ff range: Copy 8-bit characters as-is */
		if ch < 0x100 {
			p = append(p, byte(ch))
		} else if ch < 0x10000 {
			/* U+0100-U+ffff range: Map 16-bit characters to '\uHHHH' */
			p = append(p, '\\')
			p = append(p, 'u')
			p = append(p, Py_hexdigits[(ch>>12)&0xf])
			p = append(p, Py_hexdigits[(ch>>8)&0xf])
			p = append(p, Py_hexdigits[(ch>>4)&0xf])
			p = append(p, Py_hexdigits[ch&15])
		} else {
			/* U+010000-U+10ffff range: Map 32-bit characters to '\U00HHHHHH' */
			p = append(p, '\\')
			p = append(p, 'U')
			p = append(p, '0')
			p = append(p, '0')
			p = append(p, Py_hexdigits[(ch>>20)&0xf])
			p = append(p, Py_hexdigits[(ch>>16)&0xf])
			p = append(p, Py_hexdigits[(ch>>12)&0xf])
			p = append(p, Py_hexdigits[(ch>>8)&0xf])
			p = append(p, Py_hexdigits[(ch>>4)&0xf])
			p = append(p, Py_hexdigits[ch&15])
		}
	}

	return bytesFromSlice(p)
}

/* --- Latin-1 Codec ------------------------------------------------------ */

// PyUnicode_AsLatin1String encodes the str unicode to Latin-1, strictly.
func PyUnicode_AsLatin1String(ts *ThreadState, unicode Value) Value {
	return _PyUnicode_AsLatin1String(ts, unicode, cstring{})
}

/* --- 7-bit ASCII Codec -------------------------------------------------- */

// PyUnicode_AsASCIIString encodes the str unicode to ASCII, strictly.
func PyUnicode_AsASCIIString(ts *ThreadState, unicode Value) Value {
	return _PyUnicode_AsASCIIString(ts, unicode, cstring{})
}

/* --- Character Mapping Codec -------------------------------------------- */

// charmap_decode_string decodes s into writer with the decoding table
// mapping, a str of the code points of the bytes (U+FFFE for none).
func charmap_decode_string(ts *ThreadState, s string,
	mapping *StrObject,
	errors cstring,
	writer *PyUnicodeWriter) int {
	starts := s
	var e int
	var startinpos, endinpos int
	var errorHandler, exc Value
	var maplen int
	var mapkind int
	var mapdata string
	var x rune
	var ch byte
	si := 0 // C's s

	maplen = PyUnicode_GET_LENGTH(mapping)
	mapdata = mapping.data
	mapkind = PyUnicode_KIND(mapping)

	e = si + len(s)

	if mapkind == PyUnicode_1BYTE_KIND && maplen >= 256 {
		/* fast-path for cp037, cp500 and iso8859_1 encodings. iso8859_1
		 * is disabled in encoding aliases, latin1 is preferred because
		 * its implementation is faster. */
		mapdata_ucs1 := ucsSlice[uint8](mapdata)
		outdata := writer.data
		maxchar := writer.maxchar

		for si < e {
			ch = starts[si]
			x = rune(mapdata_ucs1[ch])
			if x > maxchar {
				if _PyUnicodeWriter_Prepare(ts, writer, 1, 0xff) == -1 {
					goto onError
				}
				maxchar = writer.maxchar
				outdata = writer.data
			}
			outdata[writer.pos] = byte(x)
			writer.pos++
			si++
		}
		return 0
	}

	for si < e {
		if mapkind == PyUnicode_2BYTE_KIND && maplen >= 256 {
			outkind := writer.kind
			mapdata_ucs2 := ucsSlice[uint16](mapdata)
			if outkind == PyUnicode_1BYTE_KIND {
				outdata := writer.data
				maxchar := writer.maxchar
				for si < e {
					ch = starts[si]
					x = rune(mapdata_ucs2[ch])
					if x > maxchar {
						goto Error
					}
					outdata[writer.pos] = byte(x)
					writer.pos++
					si++
				}
				break
			} else if outkind == PyUnicode_2BYTE_KIND {
				outdata := ucsData[uint16](writer.data)
				for si < e {
					ch = starts[si]
					x = rune(mapdata_ucs2[ch])
					if x == 0xFFFE {
						goto Error
					}
					outdata[writer.pos] = uint16(x)
					writer.pos++
					si++
				}
				break
			}
		}
		ch = starts[si]

		if int(ch) < maplen {
			x = PyUnicode_READ(mapkind, mapdata, int(ch))
		} else {
			x = 0xfffe /* invalid value */
		}
	Error:
		if x == 0xfffe {
			/* undefined mapping */
			startinpos = si
			endinpos = startinpos + 1
			if unicode_decode_call_errorhandler_writer(ts,
				errors, &errorHandler,
				"charmap", "character maps to <undefined>",
				&starts, &startinpos, &endinpos, &exc, &si,
				writer) != 0 {
				goto onError
			}
			e = len(starts)
			continue
		}

		if _PyUnicodeWriter_WriteChar(ts, writer, x) < 0 {
			goto onError
		}
		si++
	}
	return 0

onError:
	return -1
}

// charmap_decode_mapping decodes s into writer with the decoding table
// mapping, a mapping of the byte values to ints, str or None.
func charmap_decode_mapping(ts *ThreadState, s string,
	mapping Value,
	errors cstring,
	writer *PyUnicodeWriter) int {
	starts := s
	var e int
	var startinpos, endinpos int
	var errorHandler, exc Value
	var ch byte
	var key, item Value
	var rc int
	si := 0 // C's s

	e = si + len(s)

	for si < e {
		ch = starts[si]

		/* Get mapping (char ordinal -> integer, Unicode char or None) */
		key = PyLong_FromLong(int64(ch))
		if key.IsNULL() {
			goto onError
		}

		rc = PyMapping_GetOptionalItem(ts, mapping, key, &item)
		if rc == 0 {
			/* No mapping found means: mapping is undefined. */
			goto Undefined
		}
		if item.IsNULL() {
			if PyErr_ExceptionMatches(ts, PyExc_LookupError) {
				/* No mapping found means: mapping is undefined. */
				PyErr_Clear(ts)
				goto Undefined
			} else {
				goto onError
			}
		}

		/* Apply mapping */
		if Is(item, Py_None) {
			goto Undefined
		}
		if PyLong_Check(item) {
			value := PyLong_AsLong(ts, item)
			if value == 0xFFFE {
				goto Undefined
			}
			if value < 0 || value > MAX_UNICODE {
				PyErr_Format(ts, PyExc_TypeError,
					"character mapping must be in range(0x%lx)",
					uint64(MAX_UNICODE)+1)
				goto onError
			}

			if _PyUnicodeWriter_WriteChar(ts, writer, rune(value)) < 0 {
				goto onError
			}
		} else if PyUnicode_Check(item) {
			if PyUnicode_GET_LENGTH(asStr(item)) == 1 {
				value := PyUnicode_READ_CHAR(asStr(item), 0)
				if value == 0xFFFE {
					goto Undefined
				}
				if _PyUnicodeWriter_WriteChar(ts, writer, value) < 0 {
					goto onError
				}
			} else {
				writer.overallocate = true
				if _PyUnicodeWriter_WriteStr(ts, writer, asStr(item)) == -1 {
					goto onError
				}
			}
		} else {
			/* wrong return value */
			PyErr_SetString(ts, PyExc_TypeError,
				"character mapping must return integer, None or str")
			goto onError
		}
		item = NULL // Py_CLEAR
		si++
		continue

	Undefined:
		/* undefined mapping */
		item = NULL // Py_CLEAR
		startinpos = si
		endinpos = startinpos + 1
		if unicode_decode_call_errorhandler_writer(ts,
			errors, &errorHandler,
			"charmap", "character maps to <undefined>",
			&starts, &startinpos, &endinpos, &exc, &si,
			writer) != 0 {
			goto onError
		}
		e = len(starts)
	}
	return 0

onError:
	return -1
}

// PyUnicode_DecodeCharmap decodes s with the decoding table mapping (a str
// or a mapping; NULL: Latin-1).
func PyUnicode_DecodeCharmap(ts *ThreadState, s string,
	mapping Value,
	errors cstring) Value {
	var writer PyUnicodeWriter
	size := len(s)

	/* Default to Latin-1 */
	if mapping.IsNULL() {
		return PyUnicode_DecodeLatin1(ts, s, errors)
	}

	if size == 0 {
		return unicode_empty.value()
	}
	_PyUnicodeWriter_Init(&writer)
	writer.min_length = size
	if _PyUnicodeWriter_Prepare(ts, &writer, writer.min_length, 127) == -1 {
		goto onError
	}

	if PyUnicode_CheckExact(mapping) {
		if charmap_decode_string(ts, s, asStr(mapping), errors, &writer) < 0 {
			goto onError
		}
	} else {
		if charmap_decode_mapping(ts, s, mapping, errors, &writer) < 0 {
			goto onError
		}
	}
	return _PyUnicodeWriter_Finish(ts, &writer)

onError:
	_PyUnicodeWriter_Dealloc(&writer)
	return NULL
}

/* Charmap encoding: the lookup table */

// encoding_map is the object PyUnicode_BuildEncodingMap makes: a
// three-level trie from the code points of the BMP to the bytes.
// orochi: C's flexible array member level23 is a slice.
type encoding_map struct {
	Object
	level1         [32]byte
	count2, count3 int
	level23        []byte
}

// sizeof_encoding_map is sizeof(struct encoding_map) in CPython's 64-bit
// builds: the object header, level1, count2, count3 and the first byte of
// level23, padded to 64 bytes.
const sizeof_encoding_map = 64

// EncodingMap_size_impl returns the size (in bytes) of this object.
func EncodingMap_size_impl(self *encoding_map) Value {
	return PyLong_FromLong(int64((sizeof_encoding_map - 1) + 16*self.count2 +
		128*self.count3))
}

// EncodingMap_size is the argument parsing of EncodingMap.size().
func EncodingMap_size(ts *ThreadState, self Value) Value {
	return EncodingMap_size_impl(cast[encoding_map](self.O))
}

// EncodingMap_size__doc__ is the doc of EncodingMap.size().
const EncodingMap_size__doc__ = "size($self, /)\n" +
	"--\n" +
	"\n" +
	"Return the size (in bytes) of this object."

// EncodingMapType is the type of the encoding maps.
var EncodingMapType TypeObject

func init() {
	EncodingMapType = TypeObject{
		TpName:      "EncodingMap",
		TpBasicsize: sizeof_encoding_map,
		/* methods */
		TpFlags: Py_TPFLAGS_DEFAULT,
		TpMethods: []PyMethodDef{
			{MlName: "size", MlMeth: methNoargs(EncodingMap_size), MlFlags: METH_NOARGS,
				MlDoc: EncodingMap_size__doc__},
		},
		layout: layoutOf[encoding_map](0),
	}
	registerStaticType(&EncodingMapType)
}

// PyUnicode_BuildEncodingMap returns the encoding map of the decoding
// table str (the code points of the bytes 0 to 255): an EncodingMap, or a
// dict from the code points to the bytes when a trie cannot hold it.
func PyUnicode_BuildEncodingMap(ts *ThreadState, str Value) Value {
	var mresult *encoding_map
	var i int
	need_dict := 0
	var level1 [32]byte
	var level2 [512]byte
	var mlevel1, mlevel2, mlevel3 []byte
	count2, count3 := 0, 0
	var kind int
	var data string
	var length int
	var ch rune

	if !PyUnicode_Check(str) || PyUnicode_GET_LENGTH(asStr(str)) == 0 {
		PyErr_BadArgument(ts)
		return NULL
	}
	kind = PyUnicode_KIND(asStr(str))
	data = asStr(str).data
	length = min(PyUnicode_GET_LENGTH(asStr(str)), 256)
	for k := range level1 { // memset
		level1[k] = 0xFF
	}
	for k := range level2 { // memset
		level2[k] = 0xFF
	}

	/* If there isn't a one-to-one mapping of NULL to \0,
	   or if there are non-BMP characters, we need to use
	   a mapping dictionary. */
	if PyUnicode_READ(kind, data, 0) != 0 {
		need_dict = 1
	}
	for i = 1; i < length; i++ {
		var l1, l2 int
		ch = PyUnicode_READ(kind, data, i)
		if ch == 0 || ch > 0xFFFF {
			need_dict = 1
			break
		}
		if ch == 0xFFFE {
			/* unmapped character */
			continue
		}
		l1 = int(ch >> 11)
		l2 = int(ch >> 7)
		if level1[l1] == 0xFF {
			level1[l1] = byte(count2)
			count2++
		}
		if level2[l2] == 0xFF {
			level2[l2] = byte(count3)
			count3++
		}
	}

	if count2 >= 0xFF || count3 >= 0xFF {
		need_dict = 1
	}

	if need_dict != 0 {
		result := PyDict_New()
		for i = 0; i < length; i++ {
			c := PyUnicode_READ(kind, data, i)
			key := PyLong_FromLong(int64(c))
			value := PyLong_FromLong(int64(i))
			rc := PyDict_SetItem(ts, result, key, value)
			if rc < 0 {
				return NULL
			}
		}
		return result
	}

	/* Create a three-level trie */
	mresult = &encoding_map{Object: Object{ObType: &EncodingMapType}}
	mresult.level23 = make([]byte, 16*count2+128*count3)
	mresult.count2 = count2
	mresult.count3 = count3
	mlevel1 = mresult.level1[:]
	mlevel2 = mresult.level23[:16*count2]
	mlevel3 = mresult.level23[16*count2:]
	copy(mlevel1, level1[:])
	for k := range mlevel2 { // memset
		mlevel2[k] = 0xFF
	}
	// memset(mlevel3, 0, 128*count3): make zeroes it.
	count3 = 0
	for i = 1; i < length; i++ {
		var o1, o2, o3, i2, i3 int
		ch := PyUnicode_READ(kind, data, i)
		if ch == 0xFFFE {
			/* unmapped character */
			continue
		}
		o1 = int(ch >> 11)
		o2 = int(ch>>7) & 0xF
		i2 = 16*int(mlevel1[o1]) + o2
		if mlevel2[i2] == 0xFF {
			mlevel2[i2] = byte(count3)
			count3++
		}
		o3 = int(ch & 0x7F)
		i3 = 128*int(mlevel2[i2]) + o3
		mlevel3[i3] = byte(i)
	}
	return valueOf(mresult)
}

// encoding_map_lookup returns the byte the encoding map mapping maps c
// to, or -1.
func encoding_map_lookup(c rune, mapping Value) int {
	map_ := cast[encoding_map](mapping.O)
	l1 := int(c >> 11)
	l2 := int(c>>7) & 0xF
	l3 := int(c & 0x7F)
	var i int

	if c > 0xFFFF {
		return -1
	}
	if c == 0 {
		return 0
	}
	/* level 1*/
	i = int(map_.level1[l1])
	if i == 0xFF {
		return -1
	}
	/* level 2*/
	i = int(map_.level23[16*i+l2])
	if i == 0xFF {
		return -1
	}
	/* level 3 */
	i = int(map_.level23[16*map_.count2+128*i+l3])
	if i == 0 {
		return -1
	}
	return i
}

// charmapencode_lookup looks up the character in the mapping.
// On success, return PyLong, PyBytes or None (if the character can't be found).
// If the result is PyLong, put its value in replace.
// On error, return NULL.
func charmapencode_lookup(ts *ThreadState, c rune, mapping Value, replace *byte) Value {
	w := PyLong_FromLong(int64(c))
	var x Value

	rc := PyMapping_GetOptionalItem(ts, mapping, w, &x)
	if rc == 0 {
		/* No mapping found means: mapping is undefined. */
		return Py_None
	}
	if x.IsNULL() {
		if PyErr_ExceptionMatches(ts, PyExc_LookupError) {
			/* No mapping found means: mapping is undefined. */
			PyErr_Clear(ts)
			return Py_None
		} else {
			return NULL
		}
	} else if Is(x, Py_None) {
		return x
	} else if PyLong_Check(x) {
		value := PyLong_AsLong(ts, x)
		if value < 0 || value > 255 {
			PyErr_SetString(ts, PyExc_TypeError,
				"character mapping must be in range(256)")
			return NULL
		}
		*replace = byte(value)
		return x
	} else if PyBytes_Check(x) {
		return x
	} else {
		/* wrong return value */
		PyErr_Format(ts, PyExc_TypeError,
			"character mapping must return integer, bytes or None, not %.400s",
			Py_TYPE(x).TpName)
		return NULL
	}
}

// charmapencode_resize grows the output *outobj to requiredsize bytes or
// more. It returns -1 with MemoryError set when there is not enough memory.
// orochi: the output is a []byte whose length is the size of C's
// bytes object.
func charmapencode_resize(ts *ThreadState, outobj *[]byte, requiredsize int) int {
	outsize := len(*outobj)
	/* exponentially overallocate to minimize reallocations */
	if requiredsize < 2*outsize {
		requiredsize = 2 * outsize
	}
	buf := bytesRoom(ts, *outobj, requiredsize-outsize)
	if buf == nil {
		return -1
	}
	*outobj = append(buf, make([]byte, requiredsize-outsize)...) // _PyBytes_Resize
	return 0
}

type charmapencode_result int

const (
	enc_SUCCESS charmapencode_result = iota
	enc_FAILED
	enc_EXCEPTION
)

// charmapencode_output: lookup the character, put the result in the output
// string and adjust various state variables. Resize the output bytes
// object if not enough space is available. Return a new reference to the
// object that was put in the output buffer, or Py_None, if the mapping was
// undefined (in which case no character was written) or NULL, if a
// reallocation error occurred. The caller must decref the result.
// orochi: the comment is C's, which predates the charmapencode_result
// that the function returns: enc_SUCCESS, enc_FAILED (undefined) or
// enc_EXCEPTION.
func charmapencode_output(ts *ThreadState, c rune, mapping Value,
	outobj *[]byte, outpos *int) charmapencode_result {
	var rep Value
	var replace byte
	outsize := len(*outobj)

	if Py_IS_TYPE(mapping, &EncodingMapType) {
		res := encoding_map_lookup(c, mapping)
		requiredsize := *outpos + 1
		if res == -1 {
			return enc_FAILED
		}
		if outsize < requiredsize {
			if charmapencode_resize(ts, outobj, requiredsize) != 0 {
				return enc_EXCEPTION
			}
		}
		(*outobj)[*outpos] = byte(res)
		*outpos++
		return enc_SUCCESS
	}

	rep = charmapencode_lookup(ts, c, mapping, &replace)
	if rep.IsNULL() {
		return enc_EXCEPTION
	} else if Is(rep, Py_None) {
		return enc_FAILED
	} else {
		if PyLong_Check(rep) {
			requiredsize := *outpos + 1
			if outsize < requiredsize {
				if charmapencode_resize(ts, outobj, requiredsize) != 0 {
					return enc_EXCEPTION
				}
			}
			(*outobj)[*outpos] = replace
			*outpos++
		} else {
			repchars := PyBytes_AS_STRING(rep)
			repsize := PyBytes_GET_SIZE(rep)
			requiredsize := *outpos + repsize
			if outsize < requiredsize {
				if charmapencode_resize(ts, outobj, requiredsize) != 0 {
					return enc_EXCEPTION
				}
			}
			copy((*outobj)[*outpos:], repchars)
			*outpos += repsize
		}
	}
	return enc_SUCCESS
}

// charmap_encoding_error handles an error in PyUnicode_EncodeCharmap.
// Return 0 on success, -1 on error.
func charmap_encoding_error(ts *ThreadState,
	unicode *StrObject, inpos *int, mapping Value,
	exceptionObject *Value,
	error_handler *_Py_error_handler, error_handler_obj *Value, errors cstring,
	res *[]byte, respos *int) int {
	var repunicode Value /* initialize to prevent gcc warning */
	var size, repsize int
	var newpos int
	var kind int
	var data string
	var index int
	/* startpos for collecting unencodable chars */
	collstartpos := *inpos
	collendpos := *inpos + 1
	var collpos int
	encoding := "charmap"
	reason := "character maps to <undefined>"
	var x charmapencode_result
	var ch rune
	var val int

	size = PyUnicode_GET_LENGTH(unicode)
	/* find all unencodable characters */
	for collendpos < size {
		var rep Value
		var replace byte
		if Py_IS_TYPE(mapping, &EncodingMapType) {
			ch = PyUnicode_READ_CHAR(unicode, collendpos)
			val = encoding_map_lookup(ch, mapping)
			if val != -1 {
				break
			}
			collendpos++
			continue
		}

		ch = PyUnicode_READ_CHAR(unicode, collendpos)
		rep = charmapencode_lookup(ts, ch, mapping, &replace)
		if rep.IsNULL() {
			return -1
		} else if !Is(rep, Py_None) {
			break
		}
		collendpos++
	}
	/* cache callback name lookup
	 * (if not done yet, i.e. it's the first error) */
	if *error_handler == _Py_ERROR_UNKNOWN {
		*error_handler = _Py_GetErrorHandler(errors)
	}

	switch *error_handler {
	case _Py_ERROR_STRICT:
		raise_encode_exception(ts, exceptionObject, encoding, unicode, collstartpos, collendpos, reason)
		return -1

	case _Py_ERROR_REPLACE:
		for collpos = collstartpos; collpos < collendpos; collpos++ {
			x = charmapencode_output(ts, '?', mapping, res, respos)
			if x == enc_EXCEPTION {
				return -1
			} else if x == enc_FAILED {
				raise_encode_exception(ts, exceptionObject, encoding, unicode, collstartpos, collendpos, reason)
				return -1
			}
		}
		fallthrough
	case _Py_ERROR_IGNORE:
		*inpos = collendpos

	case _Py_ERROR_XMLCHARREFREPLACE:
		/* generate replacement (temporarily (mis)uses p) */
		for collpos = collstartpos; collpos < collendpos; collpos++ {
			buffer := "&#" + strconv.Itoa(int(PyUnicode_READ_CHAR(unicode, collpos))) + ";"
			for cp := 0; cp < len(buffer); cp++ {
				x = charmapencode_output(ts, rune(buffer[cp]), mapping, res, respos)
				if x == enc_EXCEPTION {
					return -1
				} else if x == enc_FAILED {
					raise_encode_exception(ts, exceptionObject, encoding, unicode, collstartpos, collendpos, reason)
					return -1
				}
			}
		}
		*inpos = collendpos

	default:
		repunicode = unicode_encode_call_errorhandler(ts, errors, error_handler_obj,
			encoding, reason, unicode, exceptionObject,
			collstartpos, collendpos, &newpos)
		if repunicode.IsNULL() {
			return -1
		}
		if PyBytes_Check(repunicode) {
			/* Directly copy bytes result to output. */
			outsize := len(*res)
			var requiredsize int
			repsize = PyBytes_GET_SIZE(repunicode)
			requiredsize = *respos + repsize
			if requiredsize > outsize {
				/* Make room for all additional bytes. */
				if charmapencode_resize(ts, res, requiredsize) != 0 {
					return -1
				}
			}
			copy((*res)[*respos:], PyBytes_AS_STRING(repunicode))
			*respos += repsize
			*inpos = newpos
			break
		}
		/* generate replacement  */
		repsize = PyUnicode_GET_LENGTH(asStr(repunicode))
		data = asStr(repunicode).data
		kind = PyUnicode_KIND(asStr(repunicode))
		for index = 0; index < repsize; index++ {
			repch := PyUnicode_READ(kind, data, index)
			x = charmapencode_output(ts, repch, mapping, res, respos)
			if x == enc_EXCEPTION {
				return -1
			} else if x == enc_FAILED {
				raise_encode_exception(ts, exceptionObject, encoding, unicode, collstartpos, collendpos, reason)
				return -1
			}
		}
		*inpos = newpos
	}
	return 0
}

// _PyUnicode_EncodeCharmap encodes the str unicode with the encoding map
// mapping (an EncodingMap or a mapping of the code points to ints, bytes or
// None; NULL: Latin-1).
func _PyUnicode_EncodeCharmap(ts *ThreadState, unicode Value,
	mapping Value,
	errors cstring) Value {
	/* output object */
	var res []byte
	/* current input position */
	inpos := 0
	var size int
	/* current output position */
	respos := 0
	var error_handler_obj Value
	var exc Value
	error_handler := _Py_ERROR_UNKNOWN
	var data string
	var kind int

	u := asStr(unicode)
	size = PyUnicode_GET_LENGTH(u)
	data = u.data
	kind = PyUnicode_KIND(u)

	/* Default to Latin-1 */
	if mapping.IsNULL() {
		return unicode_encode_ucs1(ts, unicode, errors, 256)
	}

	/* allocate enough for a simple encoding without
	   replacements, if we need more, we'll resize */
	if largeRefused(ts, size) {
		return NULL
	}
	res = make([]byte, size)
	if size == 0 {
		return PyBytes_FromStringAndSize("")
	}

	for inpos < size {
		ch := PyUnicode_READ(kind, data, inpos)
		/* try to encode it */
		x := charmapencode_output(ts, ch, mapping, &res, &respos)
		if x == enc_EXCEPTION { /* error */
			goto onError
		}
		if x == enc_FAILED { /* unencodable character */
			if charmap_encoding_error(ts, u, &inpos, mapping,
				&exc,
				&error_handler, &error_handler_obj, errors,
				&res, &respos) != 0 {
				goto onError
			}
		} else {
			/* done with this character => adjust input position */
			inpos++
		}
	}

	/* Resize if we allocated to much */
	if respos < len(res) {
		res = res[:respos]
	}

	return bytesFromSlice(res)

onError:
	return NULL
}

// PyUnicode_AsCharmapString encodes the str unicode with the encoding map
// mapping, strictly.
func PyUnicode_AsCharmapString(ts *ThreadState, unicode Value,
	mapping Value) Value {
	if !PyUnicode_Check(unicode) || mapping.IsNULL() {
		PyErr_BadArgument(ts)
		return NULL
	}
	return _PyUnicode_EncodeCharmap(ts, unicode, mapping, cstring{})
}
