// Translates Modules/_codecsmodule.c and Modules/clinic/_codecsmodule.c.h
// of CPython 3.15.3: the _codecs module, which the codecs module and the
// encodings package wrap. It gives access to the codec registry
// (register, unregister, lookup, encode, decode; codecs.go), the built-in
// codecs (the <encoding>_encode and <encoding>_decode functions and
// charmap_build; unicode_codecs.go and unicode_codecs2.go) and the error
// handler registry (register_error, _unregister_error, lookup_error).
//
// orochi: left out are the functions that C defines on Windows only
// (MS_WINDOWS): mbcs_decode, oem_decode, code_page_decode, mbcs_encode,
// oem_encode and code_page_encode, as their codecs (the MBCS and code page
// codecs of unicodeobject.c) are not translated. The module has no state
// (m_size is 0). The decoders take a Go string, so
// the bytes of the Py_buffer are copied into one (buffer_string), unless they
// are those of a bytes object or a str: the str
// objects and exceptions that a decoder makes may share the memory of its
// input, which the exporter of a buffer may change once it is released. A
// str argument of a Py_buffer(accept={str, buffer}) parameter is a
// read-only buffer over its UTF-8 string, as C's is over the UTF-8 cache.
// Py_BuildValue("Nn", ...) and Py_BuildValue("Nni", ...) are
// PyTuple_Pack.
//
// _forget_codec, which earlier versions of _codecs had, is not in CPython
// 3.15.3.

package vm

import (
	"strings"
	"unsafe"
)

/* ------------------------------------------------------------------------

   _codecs -- Provides access to the codec registry and the builtin
              codecs.

   This module should never be imported directly. The standard library
   module "codecs" wraps this builtin module for use within Python.

   The codec registry is accessible via:

     register(search_function) -> None

     lookup(encoding) -> CodecInfo object

   The builtin Unicode codecs use the following interface:

     <encoding>_encode(Unicode_object[,errors='strict']) ->
        (string object, bytes consumed)

     <encoding>_decode(char_buffer_obj[,errors='strict']) ->
        (Unicode object, bytes consumed)

   These <encoding>s are available: utf_8, unicode_escape,
   raw_unicode_escape, latin_1, ascii (7-bit), mbcs (on win32).


Written by Marc-Andre Lemburg (mal@lemburg.com).

Copyright (c) Corporation for National Research Initiatives.

   ------------------------------------------------------------------------ */

/*[clinic input]
module _codecs
[clinic start generated code]*/

/* --- Registry ----------------------------------------------------------- */

// _codecs_register__doc__ is the doc of register.
const _codecs_register__doc__ = "register($module, search_function, /)\n" +
	"--\n" +
	"\n" +
	"Register a codec search function.\n" +
	"\n" +
	"Search functions are expected to take one argument, the encoding\n" +
	"name in all lower case letters, and either return None, or a tuple\n" +
	"of functions (encoder, decoder, stream_reader, stream_writer) (or\n" +
	"a CodecInfo object)."

/*[clinic input]
_codecs.register
    search_function: object
    /

Register a codec search function.

Search functions are expected to take one argument, the encoding
name in all lower case letters, and either return None, or a tuple
of functions (encoder, decoder, stream_reader, stream_writer) (or
a CodecInfo object).
[clinic start generated code]*/

func _codecs_register(ts *ThreadState, module, search_function Value) Value {
	if PyCodec_Register(ts, search_function) != 0 {
		return NULL
	}

	return Py_None
}

// _codecs_unregister__doc__ is the doc of unregister.
const _codecs_unregister__doc__ = "unregister($module, search_function, /)\n" +
	"--\n" +
	"\n" +
	"Unregister a codec search function and clear the registry's cache.\n" +
	"\n" +
	"If the search function is not registered, do nothing."

/*[clinic input]
_codecs.unregister
    search_function: object
    /

Unregister a codec search function and clear the registry's cache.

If the search function is not registered, do nothing.
[clinic start generated code]*/

func _codecs_unregister(ts *ThreadState, module, search_function Value) Value {
	if PyCodec_Unregister(ts, search_function) < 0 {
		return NULL
	}

	return Py_None
}

// _codecs_lookup__doc__ is the doc of lookup.
const _codecs_lookup__doc__ = "lookup($module, encoding, /)\n" +
	"--\n" +
	"\n" +
	"Looks up a codec tuple in the Python codec registry and returns a CodecInfo object."

// _codecs_lookup is the parsing of lookup's argument that Argument Clinic
// generates.
func _codecs_lookup(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var encoding string
	var ok bool

	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, "lookup", "argument", "str", arg)
		goto exit
	}
	encoding, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(arg)) // PyUnicode_AsUTF8AndSize
	if !ok {
		goto exit
	}
	if strings.IndexByte(encoding, 0) >= 0 { // strlen(encoding) != (size_t)encoding_length
		PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
		goto exit
	}
	return_value = _codecs_lookup_impl(ts, module, encoding)

exit:
	return return_value
}

/*[clinic input]
_codecs.lookup
    encoding: str
    /

Looks up a codec tuple in the Python codec registry and returns a CodecInfo object.
[clinic start generated code]*/

func _codecs_lookup_impl(ts *ThreadState, module Value, encoding string) Value {
	return _PyCodec_Lookup(ts, cstr(encoding))
}

// _codecs_encode__doc__ is the doc of encode.
const _codecs_encode__doc__ = "encode($module, /, obj, encoding='utf-8', errors='strict')\n" +
	"--\n" +
	"\n" +
	"Encodes obj using the codec registered for encoding.\n" +
	"\n" +
	"The default encoding is 'utf-8'.  errors may be given to set a\n" +
	"different error handling scheme.  Default is 'strict' meaning that\n" +
	"encoding errors raise a ValueError.  Other possible values are 'ignore',\n" +
	"'replace' and 'backslashreplace' as well as any other name registered\n" +
	"with codecs.register_error that can handle ValueErrors."

// _codecs_encode_parser describes the parameters of encode.
var _codecs_encode_parser = _PyArg_Parser{
	keywords: []string{"obj", "encoding", "errors"},
	fname:    "encode",
}

// _codecs_encode is the parsing of encode's arguments that Argument Clinic generates.
func _codecs_encode(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [3]Value
	noptargs := len(args) - 1 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 1
	var obj Value
	encoding := cstring{} // NULL
	errors := cstring{}   // NULL
	var encoding_s, errors_s string
	var ok bool

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_codecs_encode_parser,
		/*minpos*/ 1 /*maxpos*/, 3 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	obj = args[0]
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[1].IsNULL() {
		if !PyUnicode_Check(args[1]) {
			_PyArg_BadArgument(ts, "encode", "argument 'encoding'", "str", args[1])
			goto exit
		}
		encoding_s, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[1])) // PyUnicode_AsUTF8AndSize
		if !ok {
			goto exit
		}
		if strings.IndexByte(encoding_s, 0) >= 0 { // strlen(encoding) != (size_t)encoding_length
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			goto exit
		}
		encoding = cstr(encoding_s)
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !PyUnicode_Check(args[2]) {
		_PyArg_BadArgument(ts, "encode", "argument 'errors'", "str", args[2])
		goto exit
	}
	errors_s, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[2])) // PyUnicode_AsUTF8AndSize
	if !ok {
		goto exit
	}
	if strings.IndexByte(errors_s, 0) >= 0 { // strlen(errors) != (size_t)errors_length
		PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
		goto exit
	}
	errors = cstr(errors_s)
skip_optional_pos:
	return_value = _codecs_encode_impl(ts, module, obj, encoding, errors)

exit:
	return return_value
}

/*[clinic input]
_codecs.encode
    obj: object
    encoding: str(c_default="NULL") = "utf-8"
    errors: str(c_default="NULL") = "strict"

Encodes obj using the codec registered for encoding.

The default encoding is 'utf-8'.  errors may be given to set a
different error handling scheme.  Default is 'strict' meaning that
encoding errors raise a ValueError.  Other possible values are 'ignore',
'replace' and 'backslashreplace' as well as any other name registered
with codecs.register_error that can handle ValueErrors.
[clinic start generated code]*/

func _codecs_encode_impl(ts *ThreadState, module, obj Value, encoding,
	errors cstring) Value {
	if encoding.isNULL() {
		encoding = cstr(PyUnicode_GetDefaultEncoding())
	}

	/* Encode via the codec registry */
	return PyCodec_Encode(ts, obj, encoding, errors)
}

// _codecs_decode__doc__ is the doc of decode.
const _codecs_decode__doc__ = "decode($module, /, obj, encoding='utf-8', errors='strict')\n" +
	"--\n" +
	"\n" +
	"Decodes obj using the codec registered for encoding.\n" +
	"\n" +
	"Default encoding is 'utf-8'.  errors may be given to set a\n" +
	"different error handling scheme.  Default is 'strict' meaning that\n" +
	"encoding errors raise a ValueError.  Other possible values are 'ignore',\n" +
	"'replace' and 'backslashreplace' as well as any other name registered\n" +
	"with codecs.register_error that can handle ValueErrors."

// _codecs_decode_parser describes the parameters of decode.
var _codecs_decode_parser = _PyArg_Parser{
	keywords: []string{"obj", "encoding", "errors"},
	fname:    "decode",
}

// _codecs_decode is the parsing of decode's arguments that Argument Clinic generates.
func _codecs_decode(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [3]Value
	noptargs := len(args) - 1 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 1
	var obj Value
	encoding := cstring{} // NULL
	errors := cstring{}   // NULL
	var encoding_s, errors_s string
	var ok bool

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_codecs_decode_parser,
		/*minpos*/ 1 /*maxpos*/, 3 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	obj = args[0]
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[1].IsNULL() {
		if !PyUnicode_Check(args[1]) {
			_PyArg_BadArgument(ts, "decode", "argument 'encoding'", "str", args[1])
			goto exit
		}
		encoding_s, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[1])) // PyUnicode_AsUTF8AndSize
		if !ok {
			goto exit
		}
		if strings.IndexByte(encoding_s, 0) >= 0 { // strlen(encoding) != (size_t)encoding_length
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			goto exit
		}
		encoding = cstr(encoding_s)
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !PyUnicode_Check(args[2]) {
		_PyArg_BadArgument(ts, "decode", "argument 'errors'", "str", args[2])
		goto exit
	}
	errors_s, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[2])) // PyUnicode_AsUTF8AndSize
	if !ok {
		goto exit
	}
	if strings.IndexByte(errors_s, 0) >= 0 { // strlen(errors) != (size_t)errors_length
		PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
		goto exit
	}
	errors = cstr(errors_s)
skip_optional_pos:
	return_value = _codecs_decode_impl(ts, module, obj, encoding, errors)

exit:
	return return_value
}

/*[clinic input]
_codecs.decode
    obj: object
    encoding: str(c_default="NULL") = "utf-8"
    errors: str(c_default="NULL") = "strict"

Decodes obj using the codec registered for encoding.

Default encoding is 'utf-8'.  errors may be given to set a
different error handling scheme.  Default is 'strict' meaning that
encoding errors raise a ValueError.  Other possible values are 'ignore',
'replace' and 'backslashreplace' as well as any other name registered
with codecs.register_error that can handle ValueErrors.
[clinic start generated code]*/

func _codecs_decode_impl(ts *ThreadState, module, obj Value, encoding,
	errors cstring) Value {
	if encoding.isNULL() {
		encoding = cstr(PyUnicode_GetDefaultEncoding())
	}

	/* Decode via the codec registry */
	return PyCodec_Decode(ts, obj, encoding, errors)
}

/* --- Helpers ------------------------------------------------------------ */

// codec_tuple returns the tuple (decoded, len) of a codec function, or
// NULL when decoded is NULL.
func codec_tuple(decoded Value,
	len_ int) Value {
	if decoded.IsNULL() {
		return NULL
	}
	return PyTuple_Pack(decoded, PyLong_FromSsize_t(len_)) // Py_BuildValue("Nn", decoded, len)
}

// final_consumed is C's final ? NULL : &consumed, the consumed argument of
// a stateful decoder: NULL when the input is final.
func final_consumed(final int, consumed *int) *int {
	if final != 0 {
		return nil
	}
	return consumed
}

// buffer_string is C's data->buf, data->len for a decoder: the bytes of
// the buffer data as a Go string (a copy when they may change; see the header).
// It returns false with MemoryError set when there is no memory for the copy.
func buffer_string(ts *ThreadState, data *Py_buffer) (string, bool) {
	if PyBytes_CheckExact(data.Obj) || PyUnicode_Check(data.Obj) {
		return unsafe.String(unsafe.SliceData(data.Buf), data.Len), true
	}
	return copiedString(ts, data.Buf[:data.Len])
}

/* --- String codecs ------------------------------------------------------ */
// _codecs_escape_decode__doc__ is the doc of escape_decode.
const _codecs_escape_decode__doc__ = "escape_decode($module, data, errors=None, /)\n" +
	"--\n" +
	"\n"

// _codecs_escape_decode is the parsing of escape_decode's arguments that
// Argument Clinic generates.
func _codecs_escape_decode(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var data Py_buffer
	errors := cstring{} // NULL
	var errors_s string
	var ptr string
	var ok bool

	if !_PyArg_CheckPositional(ts, "escape_decode", nargs, 1, 2) {
		goto exit
	}
	if PyUnicode_Check(args[0]) {
		ptr, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[0])) // PyUnicode_AsUTF8AndSize
		if !ok {
			goto exit
		}
		if PyBuffer_FillInfo(ts, &data, args[0], // (void *)ptr, len
			unsafe.Slice(unsafe.StringData(ptr), len(ptr)), 1, PyBUF_SIMPLE) < 0 {
			goto exit
		}
	} else { /* any bytes-like object */
		if getSimpleBuffer(ts, args[0], &data) != 0 {
			goto exit
		}
	}
	if nargs < 2 {
		goto skip_optional
	}
	if Is(args[1], Py_None) {
		errors = cstring{} // NULL
	} else if PyUnicode_Check(args[1]) {
		errors_s, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[1])) // PyUnicode_AsUTF8AndSize
		if !ok {
			goto exit
		}
		if strings.IndexByte(errors_s, 0) >= 0 { // strlen(errors) != (size_t)errors_length
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			goto exit
		}
		errors = cstr(errors_s)
	} else {
		_PyArg_BadArgument(ts, "escape_decode", "argument 2", "str or None", args[1])
		goto exit
	}
skip_optional:
	return_value = _codecs_escape_decode_impl(ts, module, &data, errors)

exit:
	/* Cleanup for data */
	if !data.Obj.IsNULL() {
		releaseSimpleBuffer(ts, &data)
	}

	return return_value
}

/*[clinic input]
_codecs.escape_decode
    data: Py_buffer(accept={str, buffer})
    errors: str(accept={str, NoneType}) = None
    /
[clinic start generated code]*/

func _codecs_escape_decode_impl(ts *ThreadState, module Value, data *Py_buffer,
	errors cstring) Value {
	s, ok := buffer_string(ts, data)
	if !ok {
		return NULL
	}
	decoded := PyBytes_DecodeEscape(ts, s,
		errors, 0, cstring{})
	return codec_tuple(decoded, data.Len)
}

// _codecs_escape_encode__doc__ is the doc of escape_encode.
const _codecs_escape_encode__doc__ = "escape_encode($module, data, errors=None, /)\n" +
	"--\n" +
	"\n"

// _codecs_escape_encode is the parsing of escape_encode's arguments that
// Argument Clinic generates.
func _codecs_escape_encode(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var data Value
	errors := cstring{} // NULL
	var errors_s string
	var ok bool

	if !_PyArg_CheckPositional(ts, "escape_encode", nargs, 1, 2) {
		goto exit
	}
	if !PyBytes_Check(args[0]) {
		_PyArg_BadArgument(ts, "escape_encode", "argument 1", "bytes", args[0])
		goto exit
	}
	data = args[0]
	if nargs < 2 {
		goto skip_optional
	}
	if Is(args[1], Py_None) {
		errors = cstring{} // NULL
	} else if PyUnicode_Check(args[1]) {
		errors_s, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[1])) // PyUnicode_AsUTF8AndSize
		if !ok {
			goto exit
		}
		if strings.IndexByte(errors_s, 0) >= 0 { // strlen(errors) != (size_t)errors_length
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			goto exit
		}
		errors = cstr(errors_s)
	} else {
		_PyArg_BadArgument(ts, "escape_encode", "argument 2", "str or None", args[1])
		goto exit
	}
skip_optional:
	return_value = _codecs_escape_encode_impl(ts, module, data, errors)

exit:
	return return_value
}

/*[clinic input]
_codecs.escape_encode
    data: object(subclass_of='&PyBytes_Type')
    errors: str(accept={str, NoneType}) = None
    /
[clinic start generated code]*/

func _codecs_escape_encode_impl(ts *ThreadState, module, data Value,
	errors cstring) Value {
	var size int
	var newsize int
	var v Value

	size = PyBytes_GET_SIZE(data)
	if size > maxSsize/4 {
		PyErr_SetString(ts, PyExc_OverflowError,
			"string is too large to encode")
		return NULL
	}
	newsize = 4 * size
	v = PyBytes_FromStringAndSizeNULL(ts, newsize)

	if v.IsNULL() {
		return NULL
	} else {
		var i int
		var c byte
		buf := bytesData(v) // PyBytes_AS_STRING(v)
		p := 0              // orochi: C's pointer p is buf[p:]
		s := PyBytes_AS_STRING(data)

		for i = 0; i < size; i++ {
			/* There's at least enough room for a hex escape */
			c = s[i]
			if c == '\'' || c == '\\' {
				buf[p] = '\\'
				buf[p+1] = c
				p += 2
			} else if c == '\t' {
				buf[p] = '\\'
				buf[p+1] = 't'
				p += 2
			} else if c == '\n' {
				buf[p] = '\\'
				buf[p+1] = 'n'
				p += 2
			} else if c == '\r' {
				buf[p] = '\\'
				buf[p+1] = 'r'
				p += 2
			} else if c < ' ' || c >= 0x7f {
				buf[p] = '\\'
				buf[p+1] = 'x'
				buf[p+2] = Py_hexdigits[(c&0xf0)>>4]
				buf[p+3] = Py_hexdigits[c&0xf]
				p += 4
			} else {
				buf[p] = c
				p++
			}
		}
		// orochi: *p = '\0' and _PyBytes_Resize(&v, p): the result is a
		// new bytes object of the p bytes written (a copy, which lets the
		// 4*size bytes go, as the realloc of _PyBytes_Resize does).
		if largeRefused(ts, p) {
			return NULL
		}
		v = bytesCopy(buf[:p])
	}

	return codec_tuple(v, size)
}

/* --- Decoder ------------------------------------------------------------ */
// _codecs_utf_7_decode__doc__ is the doc of utf_7_decode.
const _codecs_utf_7_decode__doc__ = "utf_7_decode($module, data, errors=None, final=False, /)\n" +
	"--\n" +
	"\n"

// _codecs_utf_7_decode is the parsing of utf_7_decode's arguments that
// Argument Clinic generates.
func _codecs_utf_7_decode(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var data Py_buffer
	errors := cstring{} // NULL
	final := 0
	var errors_s string
	var ok bool

	if !_PyArg_CheckPositional(ts, "utf_7_decode", nargs, 1, 3) {
		goto exit
	}
	if getSimpleBuffer(ts, args[0], &data) != 0 {
		goto exit
	}
	if nargs < 2 {
		goto skip_optional
	}
	if Is(args[1], Py_None) {
		errors = cstring{} // NULL
	} else if PyUnicode_Check(args[1]) {
		errors_s, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[1])) // PyUnicode_AsUTF8AndSize
		if !ok {
			goto exit
		}
		if strings.IndexByte(errors_s, 0) >= 0 { // strlen(errors) != (size_t)errors_length
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			goto exit
		}
		errors = cstr(errors_s)
	} else {
		_PyArg_BadArgument(ts, "utf_7_decode", "argument 2", "str or None", args[1])
		goto exit
	}
	if nargs < 3 {
		goto skip_optional
	}
	final = PyObject_IsTrue(ts, args[2])
	if final < 0 {
		goto exit
	}
skip_optional:
	return_value = _codecs_utf_7_decode_impl(ts, module, &data, errors, final)

exit:
	/* Cleanup for data */
	if !data.Obj.IsNULL() {
		releaseSimpleBuffer(ts, &data)
	}

	return return_value
}

/*[clinic input]
_codecs.utf_7_decode
    data: Py_buffer
    errors: str(accept={str, NoneType}) = None
    final: bool = False
    /
[clinic start generated code]*/

func _codecs_utf_7_decode_impl(ts *ThreadState, module Value, data *Py_buffer,
	errors cstring, final int) Value {
	consumed := data.Len
	s, ok := buffer_string(ts, data)
	if !ok {
		return NULL
	}
	decoded := PyUnicode_DecodeUTF7Stateful(ts, s,
		errors,
		final_consumed(final, &consumed))
	return codec_tuple(decoded, consumed)
}

// _codecs_utf_8_decode__doc__ is the doc of utf_8_decode.
const _codecs_utf_8_decode__doc__ = "utf_8_decode($module, data, errors=None, final=False, /)\n" +
	"--\n" +
	"\n"

// _codecs_utf_8_decode is the parsing of utf_8_decode's arguments that
// Argument Clinic generates.
func _codecs_utf_8_decode(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var data Py_buffer
	errors := cstring{} // NULL
	final := 0
	var errors_s string
	var ok bool

	if !_PyArg_CheckPositional(ts, "utf_8_decode", nargs, 1, 3) {
		goto exit
	}
	if getSimpleBuffer(ts, args[0], &data) != 0 {
		goto exit
	}
	if nargs < 2 {
		goto skip_optional
	}
	if Is(args[1], Py_None) {
		errors = cstring{} // NULL
	} else if PyUnicode_Check(args[1]) {
		errors_s, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[1])) // PyUnicode_AsUTF8AndSize
		if !ok {
			goto exit
		}
		if strings.IndexByte(errors_s, 0) >= 0 { // strlen(errors) != (size_t)errors_length
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			goto exit
		}
		errors = cstr(errors_s)
	} else {
		_PyArg_BadArgument(ts, "utf_8_decode", "argument 2", "str or None", args[1])
		goto exit
	}
	if nargs < 3 {
		goto skip_optional
	}
	final = PyObject_IsTrue(ts, args[2])
	if final < 0 {
		goto exit
	}
skip_optional:
	return_value = _codecs_utf_8_decode_impl(ts, module, &data, errors, final)

exit:
	/* Cleanup for data */
	if !data.Obj.IsNULL() {
		releaseSimpleBuffer(ts, &data)
	}

	return return_value
}

/*[clinic input]
_codecs.utf_8_decode
    data: Py_buffer
    errors: str(accept={str, NoneType}) = None
    final: bool = False
    /
[clinic start generated code]*/

func _codecs_utf_8_decode_impl(ts *ThreadState, module Value, data *Py_buffer,
	errors cstring, final int) Value {
	consumed := data.Len
	s, ok := buffer_string(ts, data)
	if !ok {
		return NULL
	}
	decoded := PyUnicode_DecodeUTF8Stateful(ts, s,
		errors,
		final_consumed(final, &consumed))
	return codec_tuple(decoded, consumed)
}

// _codecs_utf_16_decode__doc__ is the doc of utf_16_decode.
const _codecs_utf_16_decode__doc__ = "utf_16_decode($module, data, errors=None, final=False, /)\n" +
	"--\n" +
	"\n"

// _codecs_utf_16_decode is the parsing of utf_16_decode's arguments that
// Argument Clinic generates.
func _codecs_utf_16_decode(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var data Py_buffer
	errors := cstring{} // NULL
	final := 0
	var errors_s string
	var ok bool

	if !_PyArg_CheckPositional(ts, "utf_16_decode", nargs, 1, 3) {
		goto exit
	}
	if getSimpleBuffer(ts, args[0], &data) != 0 {
		goto exit
	}
	if nargs < 2 {
		goto skip_optional
	}
	if Is(args[1], Py_None) {
		errors = cstring{} // NULL
	} else if PyUnicode_Check(args[1]) {
		errors_s, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[1])) // PyUnicode_AsUTF8AndSize
		if !ok {
			goto exit
		}
		if strings.IndexByte(errors_s, 0) >= 0 { // strlen(errors) != (size_t)errors_length
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			goto exit
		}
		errors = cstr(errors_s)
	} else {
		_PyArg_BadArgument(ts, "utf_16_decode", "argument 2", "str or None", args[1])
		goto exit
	}
	if nargs < 3 {
		goto skip_optional
	}
	final = PyObject_IsTrue(ts, args[2])
	if final < 0 {
		goto exit
	}
skip_optional:
	return_value = _codecs_utf_16_decode_impl(ts, module, &data, errors, final)

exit:
	/* Cleanup for data */
	if !data.Obj.IsNULL() {
		releaseSimpleBuffer(ts, &data)
	}

	return return_value
}

/*[clinic input]
_codecs.utf_16_decode
    data: Py_buffer
    errors: str(accept={str, NoneType}) = None
    final: bool = False
    /
[clinic start generated code]*/

func _codecs_utf_16_decode_impl(ts *ThreadState, module Value, data *Py_buffer,
	errors cstring, final int) Value {
	byteorder := 0
	/* This is overwritten unless final is true. */
	consumed := data.Len
	s, ok := buffer_string(ts, data)
	if !ok {
		return NULL
	}
	decoded := PyUnicode_DecodeUTF16Stateful(ts, s,
		errors, &byteorder,
		final_consumed(final, &consumed))
	return codec_tuple(decoded, consumed)
}

// _codecs_utf_16_le_decode__doc__ is the doc of utf_16_le_decode.
const _codecs_utf_16_le_decode__doc__ = "utf_16_le_decode($module, data, errors=None, final=False, /)\n" +
	"--\n" +
	"\n"

// _codecs_utf_16_le_decode is the parsing of utf_16_le_decode's arguments
// that Argument Clinic generates.
func _codecs_utf_16_le_decode(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var data Py_buffer
	errors := cstring{} // NULL
	final := 0
	var errors_s string
	var ok bool

	if !_PyArg_CheckPositional(ts, "utf_16_le_decode", nargs, 1, 3) {
		goto exit
	}
	if getSimpleBuffer(ts, args[0], &data) != 0 {
		goto exit
	}
	if nargs < 2 {
		goto skip_optional
	}
	if Is(args[1], Py_None) {
		errors = cstring{} // NULL
	} else if PyUnicode_Check(args[1]) {
		errors_s, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[1])) // PyUnicode_AsUTF8AndSize
		if !ok {
			goto exit
		}
		if strings.IndexByte(errors_s, 0) >= 0 { // strlen(errors) != (size_t)errors_length
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			goto exit
		}
		errors = cstr(errors_s)
	} else {
		_PyArg_BadArgument(ts, "utf_16_le_decode", "argument 2", "str or None", args[1])
		goto exit
	}
	if nargs < 3 {
		goto skip_optional
	}
	final = PyObject_IsTrue(ts, args[2])
	if final < 0 {
		goto exit
	}
skip_optional:
	return_value = _codecs_utf_16_le_decode_impl(ts, module, &data, errors, final)

exit:
	/* Cleanup for data */
	if !data.Obj.IsNULL() {
		releaseSimpleBuffer(ts, &data)
	}

	return return_value
}

/*[clinic input]
_codecs.utf_16_le_decode
    data: Py_buffer
    errors: str(accept={str, NoneType}) = None
    final: bool = False
    /
[clinic start generated code]*/

func _codecs_utf_16_le_decode_impl(ts *ThreadState, module Value, data *Py_buffer,
	errors cstring, final int) Value {
	byteorder := -1
	/* This is overwritten unless final is true. */
	consumed := data.Len
	s, ok := buffer_string(ts, data)
	if !ok {
		return NULL
	}
	decoded := PyUnicode_DecodeUTF16Stateful(ts, s,
		errors, &byteorder,
		final_consumed(final, &consumed))
	return codec_tuple(decoded, consumed)
}

// _codecs_utf_16_be_decode__doc__ is the doc of utf_16_be_decode.
const _codecs_utf_16_be_decode__doc__ = "utf_16_be_decode($module, data, errors=None, final=False, /)\n" +
	"--\n" +
	"\n"

// _codecs_utf_16_be_decode is the parsing of utf_16_be_decode's arguments
// that Argument Clinic generates.
func _codecs_utf_16_be_decode(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var data Py_buffer
	errors := cstring{} // NULL
	final := 0
	var errors_s string
	var ok bool

	if !_PyArg_CheckPositional(ts, "utf_16_be_decode", nargs, 1, 3) {
		goto exit
	}
	if getSimpleBuffer(ts, args[0], &data) != 0 {
		goto exit
	}
	if nargs < 2 {
		goto skip_optional
	}
	if Is(args[1], Py_None) {
		errors = cstring{} // NULL
	} else if PyUnicode_Check(args[1]) {
		errors_s, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[1])) // PyUnicode_AsUTF8AndSize
		if !ok {
			goto exit
		}
		if strings.IndexByte(errors_s, 0) >= 0 { // strlen(errors) != (size_t)errors_length
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			goto exit
		}
		errors = cstr(errors_s)
	} else {
		_PyArg_BadArgument(ts, "utf_16_be_decode", "argument 2", "str or None", args[1])
		goto exit
	}
	if nargs < 3 {
		goto skip_optional
	}
	final = PyObject_IsTrue(ts, args[2])
	if final < 0 {
		goto exit
	}
skip_optional:
	return_value = _codecs_utf_16_be_decode_impl(ts, module, &data, errors, final)

exit:
	/* Cleanup for data */
	if !data.Obj.IsNULL() {
		releaseSimpleBuffer(ts, &data)
	}

	return return_value
}

/*[clinic input]
_codecs.utf_16_be_decode
    data: Py_buffer
    errors: str(accept={str, NoneType}) = None
    final: bool = False
    /
[clinic start generated code]*/

func _codecs_utf_16_be_decode_impl(ts *ThreadState, module Value, data *Py_buffer,
	errors cstring, final int) Value {
	byteorder := 1
	/* This is overwritten unless final is true. */
	consumed := data.Len
	s, ok := buffer_string(ts, data)
	if !ok {
		return NULL
	}
	decoded := PyUnicode_DecodeUTF16Stateful(ts, s,
		errors, &byteorder,
		final_consumed(final, &consumed))
	return codec_tuple(decoded, consumed)
}

// _codecs_utf_16_ex_decode__doc__ is the doc of utf_16_ex_decode.
const _codecs_utf_16_ex_decode__doc__ = "utf_16_ex_decode($module, data, errors=None, byteorder=0, final=False,\n" +
	"                 /)\n" +
	"--\n" +
	"\n"

// _codecs_utf_16_ex_decode is the parsing of utf_16_ex_decode's arguments
// that Argument Clinic generates.
func _codecs_utf_16_ex_decode(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var data Py_buffer
	errors := cstring{} // NULL
	byteorder := 0
	final := 0
	var errors_s string
	var ok bool

	if !_PyArg_CheckPositional(ts, "utf_16_ex_decode", nargs, 1, 4) {
		goto exit
	}
	if getSimpleBuffer(ts, args[0], &data) != 0 {
		goto exit
	}
	if nargs < 2 {
		goto skip_optional
	}
	if Is(args[1], Py_None) {
		errors = cstring{} // NULL
	} else if PyUnicode_Check(args[1]) {
		errors_s, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[1])) // PyUnicode_AsUTF8AndSize
		if !ok {
			goto exit
		}
		if strings.IndexByte(errors_s, 0) >= 0 { // strlen(errors) != (size_t)errors_length
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			goto exit
		}
		errors = cstr(errors_s)
	} else {
		_PyArg_BadArgument(ts, "utf_16_ex_decode", "argument 2", "str or None", args[1])
		goto exit
	}
	if nargs < 3 {
		goto skip_optional
	}
	byteorder = PyLong_AsInt(ts, args[2])
	if byteorder == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	if nargs < 4 {
		goto skip_optional
	}
	final = PyObject_IsTrue(ts, args[3])
	if final < 0 {
		goto exit
	}
skip_optional:
	return_value = _codecs_utf_16_ex_decode_impl(ts, module, &data, errors, byteorder, final)

exit:
	/* Cleanup for data */
	if !data.Obj.IsNULL() {
		releaseSimpleBuffer(ts, &data)
	}

	return return_value
}

/* This non-standard version also provides access to the byteorder
   parameter of the builtin UTF-16 codec.

   It returns a tuple (unicode, bytesread, byteorder) with byteorder
   being the value in effect at the end of data.

*/
/*[clinic input]
_codecs.utf_16_ex_decode
    data: Py_buffer
    errors: str(accept={str, NoneType}) = None
    byteorder: int = 0
    final: bool = False
    /
[clinic start generated code]*/

func _codecs_utf_16_ex_decode_impl(ts *ThreadState, module Value, data *Py_buffer,
	errors cstring, byteorder int, final int) Value {
	/* This is overwritten unless final is true. */
	consumed := data.Len

	s, ok := buffer_string(ts, data)
	if !ok {
		return NULL
	}
	decoded := PyUnicode_DecodeUTF16Stateful(ts, s,
		errors, &byteorder,
		final_consumed(final, &consumed))
	if decoded.IsNULL() {
		return NULL
	}
	return PyTuple_Pack(decoded, PyLong_FromSsize_t(consumed),
		PyLong_FromLong(int64(byteorder))) // Py_BuildValue("Nni", decoded, consumed, byteorder)
}

// _codecs_utf_32_decode__doc__ is the doc of utf_32_decode.
const _codecs_utf_32_decode__doc__ = "utf_32_decode($module, data, errors=None, final=False, /)\n" +
	"--\n" +
	"\n"

// _codecs_utf_32_decode is the parsing of utf_32_decode's arguments that
// Argument Clinic generates.
func _codecs_utf_32_decode(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var data Py_buffer
	errors := cstring{} // NULL
	final := 0
	var errors_s string
	var ok bool

	if !_PyArg_CheckPositional(ts, "utf_32_decode", nargs, 1, 3) {
		goto exit
	}
	if getSimpleBuffer(ts, args[0], &data) != 0 {
		goto exit
	}
	if nargs < 2 {
		goto skip_optional
	}
	if Is(args[1], Py_None) {
		errors = cstring{} // NULL
	} else if PyUnicode_Check(args[1]) {
		errors_s, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[1])) // PyUnicode_AsUTF8AndSize
		if !ok {
			goto exit
		}
		if strings.IndexByte(errors_s, 0) >= 0 { // strlen(errors) != (size_t)errors_length
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			goto exit
		}
		errors = cstr(errors_s)
	} else {
		_PyArg_BadArgument(ts, "utf_32_decode", "argument 2", "str or None", args[1])
		goto exit
	}
	if nargs < 3 {
		goto skip_optional
	}
	final = PyObject_IsTrue(ts, args[2])
	if final < 0 {
		goto exit
	}
skip_optional:
	return_value = _codecs_utf_32_decode_impl(ts, module, &data, errors, final)

exit:
	/* Cleanup for data */
	if !data.Obj.IsNULL() {
		releaseSimpleBuffer(ts, &data)
	}

	return return_value
}

/*[clinic input]
_codecs.utf_32_decode
    data: Py_buffer
    errors: str(accept={str, NoneType}) = None
    final: bool = False
    /
[clinic start generated code]*/

func _codecs_utf_32_decode_impl(ts *ThreadState, module Value, data *Py_buffer,
	errors cstring, final int) Value {
	byteorder := 0
	/* This is overwritten unless final is true. */
	consumed := data.Len
	s, ok := buffer_string(ts, data)
	if !ok {
		return NULL
	}
	decoded := PyUnicode_DecodeUTF32Stateful(ts, s,
		errors, &byteorder,
		final_consumed(final, &consumed))
	return codec_tuple(decoded, consumed)
}

// _codecs_utf_32_le_decode__doc__ is the doc of utf_32_le_decode.
const _codecs_utf_32_le_decode__doc__ = "utf_32_le_decode($module, data, errors=None, final=False, /)\n" +
	"--\n" +
	"\n"

// _codecs_utf_32_le_decode is the parsing of utf_32_le_decode's arguments
// that Argument Clinic generates.
func _codecs_utf_32_le_decode(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var data Py_buffer
	errors := cstring{} // NULL
	final := 0
	var errors_s string
	var ok bool

	if !_PyArg_CheckPositional(ts, "utf_32_le_decode", nargs, 1, 3) {
		goto exit
	}
	if getSimpleBuffer(ts, args[0], &data) != 0 {
		goto exit
	}
	if nargs < 2 {
		goto skip_optional
	}
	if Is(args[1], Py_None) {
		errors = cstring{} // NULL
	} else if PyUnicode_Check(args[1]) {
		errors_s, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[1])) // PyUnicode_AsUTF8AndSize
		if !ok {
			goto exit
		}
		if strings.IndexByte(errors_s, 0) >= 0 { // strlen(errors) != (size_t)errors_length
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			goto exit
		}
		errors = cstr(errors_s)
	} else {
		_PyArg_BadArgument(ts, "utf_32_le_decode", "argument 2", "str or None", args[1])
		goto exit
	}
	if nargs < 3 {
		goto skip_optional
	}
	final = PyObject_IsTrue(ts, args[2])
	if final < 0 {
		goto exit
	}
skip_optional:
	return_value = _codecs_utf_32_le_decode_impl(ts, module, &data, errors, final)

exit:
	/* Cleanup for data */
	if !data.Obj.IsNULL() {
		releaseSimpleBuffer(ts, &data)
	}

	return return_value
}

/*[clinic input]
_codecs.utf_32_le_decode
    data: Py_buffer
    errors: str(accept={str, NoneType}) = None
    final: bool = False
    /
[clinic start generated code]*/

func _codecs_utf_32_le_decode_impl(ts *ThreadState, module Value, data *Py_buffer,
	errors cstring, final int) Value {
	byteorder := -1
	/* This is overwritten unless final is true. */
	consumed := data.Len
	s, ok := buffer_string(ts, data)
	if !ok {
		return NULL
	}
	decoded := PyUnicode_DecodeUTF32Stateful(ts, s,
		errors, &byteorder,
		final_consumed(final, &consumed))
	return codec_tuple(decoded, consumed)
}

// _codecs_utf_32_be_decode__doc__ is the doc of utf_32_be_decode.
const _codecs_utf_32_be_decode__doc__ = "utf_32_be_decode($module, data, errors=None, final=False, /)\n" +
	"--\n" +
	"\n"

// _codecs_utf_32_be_decode is the parsing of utf_32_be_decode's arguments
// that Argument Clinic generates.
func _codecs_utf_32_be_decode(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var data Py_buffer
	errors := cstring{} // NULL
	final := 0
	var errors_s string
	var ok bool

	if !_PyArg_CheckPositional(ts, "utf_32_be_decode", nargs, 1, 3) {
		goto exit
	}
	if getSimpleBuffer(ts, args[0], &data) != 0 {
		goto exit
	}
	if nargs < 2 {
		goto skip_optional
	}
	if Is(args[1], Py_None) {
		errors = cstring{} // NULL
	} else if PyUnicode_Check(args[1]) {
		errors_s, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[1])) // PyUnicode_AsUTF8AndSize
		if !ok {
			goto exit
		}
		if strings.IndexByte(errors_s, 0) >= 0 { // strlen(errors) != (size_t)errors_length
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			goto exit
		}
		errors = cstr(errors_s)
	} else {
		_PyArg_BadArgument(ts, "utf_32_be_decode", "argument 2", "str or None", args[1])
		goto exit
	}
	if nargs < 3 {
		goto skip_optional
	}
	final = PyObject_IsTrue(ts, args[2])
	if final < 0 {
		goto exit
	}
skip_optional:
	return_value = _codecs_utf_32_be_decode_impl(ts, module, &data, errors, final)

exit:
	/* Cleanup for data */
	if !data.Obj.IsNULL() {
		releaseSimpleBuffer(ts, &data)
	}

	return return_value
}

/*[clinic input]
_codecs.utf_32_be_decode
    data: Py_buffer
    errors: str(accept={str, NoneType}) = None
    final: bool = False
    /
[clinic start generated code]*/

func _codecs_utf_32_be_decode_impl(ts *ThreadState, module Value, data *Py_buffer,
	errors cstring, final int) Value {
	byteorder := 1
	/* This is overwritten unless final is true. */
	consumed := data.Len
	s, ok := buffer_string(ts, data)
	if !ok {
		return NULL
	}
	decoded := PyUnicode_DecodeUTF32Stateful(ts, s,
		errors, &byteorder,
		final_consumed(final, &consumed))
	return codec_tuple(decoded, consumed)
}

// _codecs_utf_32_ex_decode__doc__ is the doc of utf_32_ex_decode.
const _codecs_utf_32_ex_decode__doc__ = "utf_32_ex_decode($module, data, errors=None, byteorder=0, final=False,\n" +
	"                 /)\n" +
	"--\n" +
	"\n"

// _codecs_utf_32_ex_decode is the parsing of utf_32_ex_decode's arguments
// that Argument Clinic generates.
func _codecs_utf_32_ex_decode(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var data Py_buffer
	errors := cstring{} // NULL
	byteorder := 0
	final := 0
	var errors_s string
	var ok bool

	if !_PyArg_CheckPositional(ts, "utf_32_ex_decode", nargs, 1, 4) {
		goto exit
	}
	if getSimpleBuffer(ts, args[0], &data) != 0 {
		goto exit
	}
	if nargs < 2 {
		goto skip_optional
	}
	if Is(args[1], Py_None) {
		errors = cstring{} // NULL
	} else if PyUnicode_Check(args[1]) {
		errors_s, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[1])) // PyUnicode_AsUTF8AndSize
		if !ok {
			goto exit
		}
		if strings.IndexByte(errors_s, 0) >= 0 { // strlen(errors) != (size_t)errors_length
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			goto exit
		}
		errors = cstr(errors_s)
	} else {
		_PyArg_BadArgument(ts, "utf_32_ex_decode", "argument 2", "str or None", args[1])
		goto exit
	}
	if nargs < 3 {
		goto skip_optional
	}
	byteorder = PyLong_AsInt(ts, args[2])
	if byteorder == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	if nargs < 4 {
		goto skip_optional
	}
	final = PyObject_IsTrue(ts, args[3])
	if final < 0 {
		goto exit
	}
skip_optional:
	return_value = _codecs_utf_32_ex_decode_impl(ts, module, &data, errors, byteorder, final)

exit:
	/* Cleanup for data */
	if !data.Obj.IsNULL() {
		releaseSimpleBuffer(ts, &data)
	}

	return return_value
}

/* This non-standard version also provides access to the byteorder
   parameter of the builtin UTF-32 codec.

   It returns a tuple (unicode, bytesread, byteorder) with byteorder
   being the value in effect at the end of data.

*/
/*[clinic input]
_codecs.utf_32_ex_decode
    data: Py_buffer
    errors: str(accept={str, NoneType}) = None
    byteorder: int = 0
    final: bool = False
    /
[clinic start generated code]*/

func _codecs_utf_32_ex_decode_impl(ts *ThreadState, module Value, data *Py_buffer,
	errors cstring, byteorder int, final int) Value {
	consumed := data.Len
	s, ok := buffer_string(ts, data)
	if !ok {
		return NULL
	}
	decoded := PyUnicode_DecodeUTF32Stateful(ts, s,
		errors, &byteorder,
		final_consumed(final, &consumed))
	if decoded.IsNULL() {
		return NULL
	}
	return PyTuple_Pack(decoded, PyLong_FromSsize_t(consumed),
		PyLong_FromLong(int64(byteorder))) // Py_BuildValue("Nni", decoded, consumed, byteorder)
}

// _codecs_unicode_escape_decode__doc__ is the doc of unicode_escape_decode.
const _codecs_unicode_escape_decode__doc__ = "unicode_escape_decode($module, data, errors=None, final=True, /)\n" +
	"--\n" +
	"\n"

// _codecs_unicode_escape_decode is the parsing of unicode_escape_decode's
// arguments that Argument Clinic generates.
func _codecs_unicode_escape_decode(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var data Py_buffer
	errors := cstring{} // NULL
	final := 1
	var errors_s string
	var ptr string
	var ok bool

	if !_PyArg_CheckPositional(ts, "unicode_escape_decode", nargs, 1, 3) {
		goto exit
	}
	if PyUnicode_Check(args[0]) {
		ptr, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[0])) // PyUnicode_AsUTF8AndSize
		if !ok {
			goto exit
		}
		if PyBuffer_FillInfo(ts, &data, args[0], // (void *)ptr, len
			unsafe.Slice(unsafe.StringData(ptr), len(ptr)), 1, PyBUF_SIMPLE) < 0 {
			goto exit
		}
	} else { /* any bytes-like object */
		if getSimpleBuffer(ts, args[0], &data) != 0 {
			goto exit
		}
	}
	if nargs < 2 {
		goto skip_optional
	}
	if Is(args[1], Py_None) {
		errors = cstring{} // NULL
	} else if PyUnicode_Check(args[1]) {
		errors_s, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[1])) // PyUnicode_AsUTF8AndSize
		if !ok {
			goto exit
		}
		if strings.IndexByte(errors_s, 0) >= 0 { // strlen(errors) != (size_t)errors_length
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			goto exit
		}
		errors = cstr(errors_s)
	} else {
		_PyArg_BadArgument(ts, "unicode_escape_decode", "argument 2", "str or None", args[1])
		goto exit
	}
	if nargs < 3 {
		goto skip_optional
	}
	final = PyObject_IsTrue(ts, args[2])
	if final < 0 {
		goto exit
	}
skip_optional:
	return_value = _codecs_unicode_escape_decode_impl(ts, module, &data, errors, final)

exit:
	/* Cleanup for data */
	if !data.Obj.IsNULL() {
		releaseSimpleBuffer(ts, &data)
	}

	return return_value
}

/*[clinic input]
_codecs.unicode_escape_decode
    data: Py_buffer(accept={str, buffer})
    errors: str(accept={str, NoneType}) = None
    final: bool = True
    /
[clinic start generated code]*/

func _codecs_unicode_escape_decode_impl(ts *ThreadState, module Value, data *Py_buffer,
	errors cstring, final int) Value {
	consumed := data.Len
	s, ok := buffer_string(ts, data)
	if !ok {
		return NULL
	}
	decoded := _PyUnicode_DecodeUnicodeEscapeStateful(ts, s,
		errors,
		final_consumed(final, &consumed))
	return codec_tuple(decoded, consumed)
}

// _codecs_raw_unicode_escape_decode__doc__ is the doc of raw_unicode_escape_decode.
const _codecs_raw_unicode_escape_decode__doc__ = "raw_unicode_escape_decode($module, data, errors=None, final=True, /)\n" +
	"--\n" +
	"\n"

// _codecs_raw_unicode_escape_decode is the parsing of
// raw_unicode_escape_decode's arguments that Argument Clinic generates.
func _codecs_raw_unicode_escape_decode(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var data Py_buffer
	errors := cstring{} // NULL
	final := 1
	var errors_s string
	var ptr string
	var ok bool

	if !_PyArg_CheckPositional(ts, "raw_unicode_escape_decode", nargs, 1, 3) {
		goto exit
	}
	if PyUnicode_Check(args[0]) {
		ptr, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[0])) // PyUnicode_AsUTF8AndSize
		if !ok {
			goto exit
		}
		if PyBuffer_FillInfo(ts, &data, args[0], // (void *)ptr, len
			unsafe.Slice(unsafe.StringData(ptr), len(ptr)), 1, PyBUF_SIMPLE) < 0 {
			goto exit
		}
	} else { /* any bytes-like object */
		if getSimpleBuffer(ts, args[0], &data) != 0 {
			goto exit
		}
	}
	if nargs < 2 {
		goto skip_optional
	}
	if Is(args[1], Py_None) {
		errors = cstring{} // NULL
	} else if PyUnicode_Check(args[1]) {
		errors_s, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[1])) // PyUnicode_AsUTF8AndSize
		if !ok {
			goto exit
		}
		if strings.IndexByte(errors_s, 0) >= 0 { // strlen(errors) != (size_t)errors_length
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			goto exit
		}
		errors = cstr(errors_s)
	} else {
		_PyArg_BadArgument(ts, "raw_unicode_escape_decode", "argument 2", "str or None", args[1])
		goto exit
	}
	if nargs < 3 {
		goto skip_optional
	}
	final = PyObject_IsTrue(ts, args[2])
	if final < 0 {
		goto exit
	}
skip_optional:
	return_value = _codecs_raw_unicode_escape_decode_impl(ts, module, &data, errors, final)

exit:
	/* Cleanup for data */
	if !data.Obj.IsNULL() {
		releaseSimpleBuffer(ts, &data)
	}

	return return_value
}

/*[clinic input]
_codecs.raw_unicode_escape_decode
    data: Py_buffer(accept={str, buffer})
    errors: str(accept={str, NoneType}) = None
    final: bool = True
    /
[clinic start generated code]*/

func _codecs_raw_unicode_escape_decode_impl(ts *ThreadState, module Value, data *Py_buffer,
	errors cstring, final int) Value {
	consumed := data.Len
	s, ok := buffer_string(ts, data)
	if !ok {
		return NULL
	}
	decoded := _PyUnicode_DecodeRawUnicodeEscapeStateful(ts, s,
		errors,
		final_consumed(final, &consumed))
	return codec_tuple(decoded, consumed)
}

// _codecs_latin_1_decode__doc__ is the doc of latin_1_decode.
const _codecs_latin_1_decode__doc__ = "latin_1_decode($module, data, errors=None, /)\n" +
	"--\n" +
	"\n"

// _codecs_latin_1_decode is the parsing of latin_1_decode's arguments that
// Argument Clinic generates.
func _codecs_latin_1_decode(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var data Py_buffer
	errors := cstring{} // NULL
	var errors_s string
	var ok bool

	if !_PyArg_CheckPositional(ts, "latin_1_decode", nargs, 1, 2) {
		goto exit
	}
	if getSimpleBuffer(ts, args[0], &data) != 0 {
		goto exit
	}
	if nargs < 2 {
		goto skip_optional
	}
	if Is(args[1], Py_None) {
		errors = cstring{} // NULL
	} else if PyUnicode_Check(args[1]) {
		errors_s, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[1])) // PyUnicode_AsUTF8AndSize
		if !ok {
			goto exit
		}
		if strings.IndexByte(errors_s, 0) >= 0 { // strlen(errors) != (size_t)errors_length
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			goto exit
		}
		errors = cstr(errors_s)
	} else {
		_PyArg_BadArgument(ts, "latin_1_decode", "argument 2", "str or None", args[1])
		goto exit
	}
skip_optional:
	return_value = _codecs_latin_1_decode_impl(ts, module, &data, errors)

exit:
	/* Cleanup for data */
	if !data.Obj.IsNULL() {
		releaseSimpleBuffer(ts, &data)
	}

	return return_value
}

/*[clinic input]
_codecs.latin_1_decode
    data: Py_buffer
    errors: str(accept={str, NoneType}) = None
    /
[clinic start generated code]*/

func _codecs_latin_1_decode_impl(ts *ThreadState, module Value, data *Py_buffer,
	errors cstring) Value {
	s, ok := buffer_string(ts, data)
	if !ok {
		return NULL
	}
	decoded := PyUnicode_DecodeLatin1(ts, s, errors)
	return codec_tuple(decoded, data.Len)
}

// _codecs_ascii_decode__doc__ is the doc of ascii_decode.
const _codecs_ascii_decode__doc__ = "ascii_decode($module, data, errors=None, /)\n" +
	"--\n" +
	"\n"

// _codecs_ascii_decode is the parsing of ascii_decode's arguments that
// Argument Clinic generates.
func _codecs_ascii_decode(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var data Py_buffer
	errors := cstring{} // NULL
	var errors_s string
	var ok bool

	if !_PyArg_CheckPositional(ts, "ascii_decode", nargs, 1, 2) {
		goto exit
	}
	if getSimpleBuffer(ts, args[0], &data) != 0 {
		goto exit
	}
	if nargs < 2 {
		goto skip_optional
	}
	if Is(args[1], Py_None) {
		errors = cstring{} // NULL
	} else if PyUnicode_Check(args[1]) {
		errors_s, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[1])) // PyUnicode_AsUTF8AndSize
		if !ok {
			goto exit
		}
		if strings.IndexByte(errors_s, 0) >= 0 { // strlen(errors) != (size_t)errors_length
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			goto exit
		}
		errors = cstr(errors_s)
	} else {
		_PyArg_BadArgument(ts, "ascii_decode", "argument 2", "str or None", args[1])
		goto exit
	}
skip_optional:
	return_value = _codecs_ascii_decode_impl(ts, module, &data, errors)

exit:
	/* Cleanup for data */
	if !data.Obj.IsNULL() {
		releaseSimpleBuffer(ts, &data)
	}

	return return_value
}

/*[clinic input]
_codecs.ascii_decode
    data: Py_buffer
    errors: str(accept={str, NoneType}) = None
    /
[clinic start generated code]*/

func _codecs_ascii_decode_impl(ts *ThreadState, module Value, data *Py_buffer,
	errors cstring) Value {
	s, ok := buffer_string(ts, data)
	if !ok {
		return NULL
	}
	decoded := PyUnicode_DecodeASCII(ts, s, errors)
	return codec_tuple(decoded, data.Len)
}

// _codecs_charmap_decode__doc__ is the doc of charmap_decode.
const _codecs_charmap_decode__doc__ = "charmap_decode($module, data, errors=None, mapping=None, /)\n" +
	"--\n" +
	"\n"

// _codecs_charmap_decode is the parsing of charmap_decode's arguments that
// Argument Clinic generates.
func _codecs_charmap_decode(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var data Py_buffer
	errors := cstring{} // NULL
	mapping := Py_None
	var errors_s string
	var ok bool

	if !_PyArg_CheckPositional(ts, "charmap_decode", nargs, 1, 3) {
		goto exit
	}
	if getSimpleBuffer(ts, args[0], &data) != 0 {
		goto exit
	}
	if nargs < 2 {
		goto skip_optional
	}
	if Is(args[1], Py_None) {
		errors = cstring{} // NULL
	} else if PyUnicode_Check(args[1]) {
		errors_s, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[1])) // PyUnicode_AsUTF8AndSize
		if !ok {
			goto exit
		}
		if strings.IndexByte(errors_s, 0) >= 0 { // strlen(errors) != (size_t)errors_length
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			goto exit
		}
		errors = cstr(errors_s)
	} else {
		_PyArg_BadArgument(ts, "charmap_decode", "argument 2", "str or None", args[1])
		goto exit
	}
	if nargs < 3 {
		goto skip_optional
	}
	mapping = args[2]
skip_optional:
	return_value = _codecs_charmap_decode_impl(ts, module, &data, errors, mapping)

exit:
	/* Cleanup for data */
	if !data.Obj.IsNULL() {
		releaseSimpleBuffer(ts, &data)
	}

	return return_value
}

/*[clinic input]
_codecs.charmap_decode
    data: Py_buffer
    errors: str(accept={str, NoneType}) = None
    mapping: object = None
    /
[clinic start generated code]*/

func _codecs_charmap_decode_impl(ts *ThreadState, module Value, data *Py_buffer,
	errors cstring, mapping Value) Value {
	var decoded Value

	if Is(mapping, Py_None) {
		mapping = NULL
	}

	s, ok := buffer_string(ts, data)
	if !ok {
		return NULL
	}
	decoded = PyUnicode_DecodeCharmap(ts, s, mapping, errors)
	return codec_tuple(decoded, data.Len)
}

// #ifdef MS_WINDOWS: mbcs_decode, oem_decode and code_page_decode are left
// out (see the header).

/* --- Encoder ------------------------------------------------------------ */
// _codecs_readbuffer_encode__doc__ is the doc of readbuffer_encode.
const _codecs_readbuffer_encode__doc__ = "readbuffer_encode($module, data, errors=None, /)\n" +
	"--\n" +
	"\n"

// _codecs_readbuffer_encode is the parsing of readbuffer_encode's arguments
// that Argument Clinic generates.
func _codecs_readbuffer_encode(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var data Py_buffer
	errors := cstring{} // NULL
	var errors_s string
	var ptr string
	var ok bool

	if !_PyArg_CheckPositional(ts, "readbuffer_encode", nargs, 1, 2) {
		goto exit
	}
	if PyUnicode_Check(args[0]) {
		ptr, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[0])) // PyUnicode_AsUTF8AndSize
		if !ok {
			goto exit
		}
		if PyBuffer_FillInfo(ts, &data, args[0], // (void *)ptr, len
			unsafe.Slice(unsafe.StringData(ptr), len(ptr)), 1, PyBUF_SIMPLE) < 0 {
			goto exit
		}
	} else { /* any bytes-like object */
		if getSimpleBuffer(ts, args[0], &data) != 0 {
			goto exit
		}
	}
	if nargs < 2 {
		goto skip_optional
	}
	if Is(args[1], Py_None) {
		errors = cstring{} // NULL
	} else if PyUnicode_Check(args[1]) {
		errors_s, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[1])) // PyUnicode_AsUTF8AndSize
		if !ok {
			goto exit
		}
		if strings.IndexByte(errors_s, 0) >= 0 { // strlen(errors) != (size_t)errors_length
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			goto exit
		}
		errors = cstr(errors_s)
	} else {
		_PyArg_BadArgument(ts, "readbuffer_encode", "argument 2", "str or None", args[1])
		goto exit
	}
skip_optional:
	return_value = _codecs_readbuffer_encode_impl(ts, module, &data, errors)

exit:
	/* Cleanup for data */
	if !data.Obj.IsNULL() {
		releaseSimpleBuffer(ts, &data)
	}

	return return_value
}

/*[clinic input]
_codecs.readbuffer_encode
    data: Py_buffer(accept={str, buffer})
    errors: str(accept={str, NoneType}) = None
    /
[clinic start generated code]*/

func _codecs_readbuffer_encode_impl(ts *ThreadState, module Value, data *Py_buffer,
	errors cstring) Value {
	if largeRefused(ts, data.Len) {
		return NULL
	}
	result := bytesCopy(data.Buf[:data.Len]) // PyBytes_FromStringAndSize(data->buf, data->len)
	return codec_tuple(result, data.Len)
}

// _codecs_utf_7_encode__doc__ is the doc of utf_7_encode.
const _codecs_utf_7_encode__doc__ = "utf_7_encode($module, str, errors=None, /)\n" +
	"--\n" +
	"\n"

// _codecs_utf_7_encode is the parsing of utf_7_encode's arguments that
// Argument Clinic generates.
func _codecs_utf_7_encode(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var str Value
	errors := cstring{} // NULL
	var errors_s string
	var ok bool

	if !_PyArg_CheckPositional(ts, "utf_7_encode", nargs, 1, 2) {
		goto exit
	}
	if !PyUnicode_Check(args[0]) {
		_PyArg_BadArgument(ts, "utf_7_encode", "argument 1", "str", args[0])
		goto exit
	}
	str = args[0]
	if nargs < 2 {
		goto skip_optional
	}
	if Is(args[1], Py_None) {
		errors = cstring{} // NULL
	} else if PyUnicode_Check(args[1]) {
		errors_s, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[1])) // PyUnicode_AsUTF8AndSize
		if !ok {
			goto exit
		}
		if strings.IndexByte(errors_s, 0) >= 0 { // strlen(errors) != (size_t)errors_length
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			goto exit
		}
		errors = cstr(errors_s)
	} else {
		_PyArg_BadArgument(ts, "utf_7_encode", "argument 2", "str or None", args[1])
		goto exit
	}
skip_optional:
	return_value = _codecs_utf_7_encode_impl(ts, module, str, errors)

exit:
	return return_value
}

/*[clinic input]
_codecs.utf_7_encode
    str: unicode
    errors: str(accept={str, NoneType}) = None
    /
[clinic start generated code]*/

func _codecs_utf_7_encode_impl(ts *ThreadState, module, str Value,
	errors cstring) Value {
	return codec_tuple(_PyUnicode_EncodeUTF7(ts, str, 0, 0, errors),
		PyUnicode_GET_LENGTH(asStr(str)))
}

// _codecs_utf_8_encode__doc__ is the doc of utf_8_encode.
const _codecs_utf_8_encode__doc__ = "utf_8_encode($module, str, errors=None, /)\n" +
	"--\n" +
	"\n"

// _codecs_utf_8_encode is the parsing of utf_8_encode's arguments that
// Argument Clinic generates.
func _codecs_utf_8_encode(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var str Value
	errors := cstring{} // NULL
	var errors_s string
	var ok bool

	if !_PyArg_CheckPositional(ts, "utf_8_encode", nargs, 1, 2) {
		goto exit
	}
	if !PyUnicode_Check(args[0]) {
		_PyArg_BadArgument(ts, "utf_8_encode", "argument 1", "str", args[0])
		goto exit
	}
	str = args[0]
	if nargs < 2 {
		goto skip_optional
	}
	if Is(args[1], Py_None) {
		errors = cstring{} // NULL
	} else if PyUnicode_Check(args[1]) {
		errors_s, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[1])) // PyUnicode_AsUTF8AndSize
		if !ok {
			goto exit
		}
		if strings.IndexByte(errors_s, 0) >= 0 { // strlen(errors) != (size_t)errors_length
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			goto exit
		}
		errors = cstr(errors_s)
	} else {
		_PyArg_BadArgument(ts, "utf_8_encode", "argument 2", "str or None", args[1])
		goto exit
	}
skip_optional:
	return_value = _codecs_utf_8_encode_impl(ts, module, str, errors)

exit:
	return return_value
}

/*[clinic input]
_codecs.utf_8_encode
    str: unicode
    errors: str(accept={str, NoneType}) = None
    /
[clinic start generated code]*/

func _codecs_utf_8_encode_impl(ts *ThreadState, module, str Value,
	errors cstring) Value {
	return codec_tuple(_PyUnicode_AsUTF8String(ts, str, errors),
		PyUnicode_GET_LENGTH(asStr(str)))
}

// _codecs_utf_16_encode__doc__ is the doc of utf_16_encode.
const _codecs_utf_16_encode__doc__ = "utf_16_encode($module, str, errors=None, byteorder=0, /)\n" +
	"--\n" +
	"\n"

// _codecs_utf_16_encode is the parsing of utf_16_encode's arguments that
// Argument Clinic generates.
func _codecs_utf_16_encode(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var str Value
	errors := cstring{} // NULL
	byteorder := 0
	var errors_s string
	var ok bool

	if !_PyArg_CheckPositional(ts, "utf_16_encode", nargs, 1, 3) {
		goto exit
	}
	if !PyUnicode_Check(args[0]) {
		_PyArg_BadArgument(ts, "utf_16_encode", "argument 1", "str", args[0])
		goto exit
	}
	str = args[0]
	if nargs < 2 {
		goto skip_optional
	}
	if Is(args[1], Py_None) {
		errors = cstring{} // NULL
	} else if PyUnicode_Check(args[1]) {
		errors_s, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[1])) // PyUnicode_AsUTF8AndSize
		if !ok {
			goto exit
		}
		if strings.IndexByte(errors_s, 0) >= 0 { // strlen(errors) != (size_t)errors_length
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			goto exit
		}
		errors = cstr(errors_s)
	} else {
		_PyArg_BadArgument(ts, "utf_16_encode", "argument 2", "str or None", args[1])
		goto exit
	}
	if nargs < 3 {
		goto skip_optional
	}
	byteorder = PyLong_AsInt(ts, args[2])
	if byteorder == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
skip_optional:
	return_value = _codecs_utf_16_encode_impl(ts, module, str, errors, byteorder)

exit:
	return return_value
}

/* This version provides access to the byteorder parameter of the
   builtin UTF-16 codecs as optional third argument. It defaults to 0
   which means: use the native byte order and prepend the data with a
   BOM mark.

*/
/*[clinic input]
_codecs.utf_16_encode
    str: unicode
    errors: str(accept={str, NoneType}) = None
    byteorder: int = 0
    /
[clinic start generated code]*/

func _codecs_utf_16_encode_impl(ts *ThreadState, module, str Value,
	errors cstring, byteorder int) Value {
	return codec_tuple(_PyUnicode_EncodeUTF16(ts, str, errors, byteorder),
		PyUnicode_GET_LENGTH(asStr(str)))
}

// _codecs_utf_16_le_encode__doc__ is the doc of utf_16_le_encode.
const _codecs_utf_16_le_encode__doc__ = "utf_16_le_encode($module, str, errors=None, /)\n" +
	"--\n" +
	"\n"

// _codecs_utf_16_le_encode is the parsing of utf_16_le_encode's arguments
// that Argument Clinic generates.
func _codecs_utf_16_le_encode(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var str Value
	errors := cstring{} // NULL
	var errors_s string
	var ok bool

	if !_PyArg_CheckPositional(ts, "utf_16_le_encode", nargs, 1, 2) {
		goto exit
	}
	if !PyUnicode_Check(args[0]) {
		_PyArg_BadArgument(ts, "utf_16_le_encode", "argument 1", "str", args[0])
		goto exit
	}
	str = args[0]
	if nargs < 2 {
		goto skip_optional
	}
	if Is(args[1], Py_None) {
		errors = cstring{} // NULL
	} else if PyUnicode_Check(args[1]) {
		errors_s, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[1])) // PyUnicode_AsUTF8AndSize
		if !ok {
			goto exit
		}
		if strings.IndexByte(errors_s, 0) >= 0 { // strlen(errors) != (size_t)errors_length
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			goto exit
		}
		errors = cstr(errors_s)
	} else {
		_PyArg_BadArgument(ts, "utf_16_le_encode", "argument 2", "str or None", args[1])
		goto exit
	}
skip_optional:
	return_value = _codecs_utf_16_le_encode_impl(ts, module, str, errors)

exit:
	return return_value
}

/*[clinic input]
_codecs.utf_16_le_encode
    str: unicode
    errors: str(accept={str, NoneType}) = None
    /
[clinic start generated code]*/

func _codecs_utf_16_le_encode_impl(ts *ThreadState, module, str Value,
	errors cstring) Value {
	return codec_tuple(_PyUnicode_EncodeUTF16(ts, str, errors, -1),
		PyUnicode_GET_LENGTH(asStr(str)))
}

// _codecs_utf_16_be_encode__doc__ is the doc of utf_16_be_encode.
const _codecs_utf_16_be_encode__doc__ = "utf_16_be_encode($module, str, errors=None, /)\n" +
	"--\n" +
	"\n"

// _codecs_utf_16_be_encode is the parsing of utf_16_be_encode's arguments
// that Argument Clinic generates.
func _codecs_utf_16_be_encode(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var str Value
	errors := cstring{} // NULL
	var errors_s string
	var ok bool

	if !_PyArg_CheckPositional(ts, "utf_16_be_encode", nargs, 1, 2) {
		goto exit
	}
	if !PyUnicode_Check(args[0]) {
		_PyArg_BadArgument(ts, "utf_16_be_encode", "argument 1", "str", args[0])
		goto exit
	}
	str = args[0]
	if nargs < 2 {
		goto skip_optional
	}
	if Is(args[1], Py_None) {
		errors = cstring{} // NULL
	} else if PyUnicode_Check(args[1]) {
		errors_s, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[1])) // PyUnicode_AsUTF8AndSize
		if !ok {
			goto exit
		}
		if strings.IndexByte(errors_s, 0) >= 0 { // strlen(errors) != (size_t)errors_length
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			goto exit
		}
		errors = cstr(errors_s)
	} else {
		_PyArg_BadArgument(ts, "utf_16_be_encode", "argument 2", "str or None", args[1])
		goto exit
	}
skip_optional:
	return_value = _codecs_utf_16_be_encode_impl(ts, module, str, errors)

exit:
	return return_value
}

/*[clinic input]
_codecs.utf_16_be_encode
    str: unicode
    errors: str(accept={str, NoneType}) = None
    /
[clinic start generated code]*/

func _codecs_utf_16_be_encode_impl(ts *ThreadState, module, str Value,
	errors cstring) Value {
	return codec_tuple(_PyUnicode_EncodeUTF16(ts, str, errors, +1),
		PyUnicode_GET_LENGTH(asStr(str)))
}

// _codecs_utf_32_encode__doc__ is the doc of utf_32_encode.
const _codecs_utf_32_encode__doc__ = "utf_32_encode($module, str, errors=None, byteorder=0, /)\n" +
	"--\n" +
	"\n"

// _codecs_utf_32_encode is the parsing of utf_32_encode's arguments that
// Argument Clinic generates.
func _codecs_utf_32_encode(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var str Value
	errors := cstring{} // NULL
	byteorder := 0
	var errors_s string
	var ok bool

	if !_PyArg_CheckPositional(ts, "utf_32_encode", nargs, 1, 3) {
		goto exit
	}
	if !PyUnicode_Check(args[0]) {
		_PyArg_BadArgument(ts, "utf_32_encode", "argument 1", "str", args[0])
		goto exit
	}
	str = args[0]
	if nargs < 2 {
		goto skip_optional
	}
	if Is(args[1], Py_None) {
		errors = cstring{} // NULL
	} else if PyUnicode_Check(args[1]) {
		errors_s, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[1])) // PyUnicode_AsUTF8AndSize
		if !ok {
			goto exit
		}
		if strings.IndexByte(errors_s, 0) >= 0 { // strlen(errors) != (size_t)errors_length
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			goto exit
		}
		errors = cstr(errors_s)
	} else {
		_PyArg_BadArgument(ts, "utf_32_encode", "argument 2", "str or None", args[1])
		goto exit
	}
	if nargs < 3 {
		goto skip_optional
	}
	byteorder = PyLong_AsInt(ts, args[2])
	if byteorder == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
skip_optional:
	return_value = _codecs_utf_32_encode_impl(ts, module, str, errors, byteorder)

exit:
	return return_value
}

/* This version provides access to the byteorder parameter of the
   builtin UTF-32 codecs as optional third argument. It defaults to 0
   which means: use the native byte order and prepend the data with a
   BOM mark.

*/
/*[clinic input]
_codecs.utf_32_encode
    str: unicode
    errors: str(accept={str, NoneType}) = None
    byteorder: int = 0
    /
[clinic start generated code]*/

func _codecs_utf_32_encode_impl(ts *ThreadState, module, str Value,
	errors cstring, byteorder int) Value {
	return codec_tuple(_PyUnicode_EncodeUTF32(ts, str, errors, byteorder),
		PyUnicode_GET_LENGTH(asStr(str)))
}

// _codecs_utf_32_le_encode__doc__ is the doc of utf_32_le_encode.
const _codecs_utf_32_le_encode__doc__ = "utf_32_le_encode($module, str, errors=None, /)\n" +
	"--\n" +
	"\n"

// _codecs_utf_32_le_encode is the parsing of utf_32_le_encode's arguments
// that Argument Clinic generates.
func _codecs_utf_32_le_encode(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var str Value
	errors := cstring{} // NULL
	var errors_s string
	var ok bool

	if !_PyArg_CheckPositional(ts, "utf_32_le_encode", nargs, 1, 2) {
		goto exit
	}
	if !PyUnicode_Check(args[0]) {
		_PyArg_BadArgument(ts, "utf_32_le_encode", "argument 1", "str", args[0])
		goto exit
	}
	str = args[0]
	if nargs < 2 {
		goto skip_optional
	}
	if Is(args[1], Py_None) {
		errors = cstring{} // NULL
	} else if PyUnicode_Check(args[1]) {
		errors_s, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[1])) // PyUnicode_AsUTF8AndSize
		if !ok {
			goto exit
		}
		if strings.IndexByte(errors_s, 0) >= 0 { // strlen(errors) != (size_t)errors_length
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			goto exit
		}
		errors = cstr(errors_s)
	} else {
		_PyArg_BadArgument(ts, "utf_32_le_encode", "argument 2", "str or None", args[1])
		goto exit
	}
skip_optional:
	return_value = _codecs_utf_32_le_encode_impl(ts, module, str, errors)

exit:
	return return_value
}

/*[clinic input]
_codecs.utf_32_le_encode
    str: unicode
    errors: str(accept={str, NoneType}) = None
    /
[clinic start generated code]*/

func _codecs_utf_32_le_encode_impl(ts *ThreadState, module, str Value,
	errors cstring) Value {
	return codec_tuple(_PyUnicode_EncodeUTF32(ts, str, errors, -1),
		PyUnicode_GET_LENGTH(asStr(str)))
}

// _codecs_utf_32_be_encode__doc__ is the doc of utf_32_be_encode.
const _codecs_utf_32_be_encode__doc__ = "utf_32_be_encode($module, str, errors=None, /)\n" +
	"--\n" +
	"\n"

// _codecs_utf_32_be_encode is the parsing of utf_32_be_encode's arguments
// that Argument Clinic generates.
func _codecs_utf_32_be_encode(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var str Value
	errors := cstring{} // NULL
	var errors_s string
	var ok bool

	if !_PyArg_CheckPositional(ts, "utf_32_be_encode", nargs, 1, 2) {
		goto exit
	}
	if !PyUnicode_Check(args[0]) {
		_PyArg_BadArgument(ts, "utf_32_be_encode", "argument 1", "str", args[0])
		goto exit
	}
	str = args[0]
	if nargs < 2 {
		goto skip_optional
	}
	if Is(args[1], Py_None) {
		errors = cstring{} // NULL
	} else if PyUnicode_Check(args[1]) {
		errors_s, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[1])) // PyUnicode_AsUTF8AndSize
		if !ok {
			goto exit
		}
		if strings.IndexByte(errors_s, 0) >= 0 { // strlen(errors) != (size_t)errors_length
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			goto exit
		}
		errors = cstr(errors_s)
	} else {
		_PyArg_BadArgument(ts, "utf_32_be_encode", "argument 2", "str or None", args[1])
		goto exit
	}
skip_optional:
	return_value = _codecs_utf_32_be_encode_impl(ts, module, str, errors)

exit:
	return return_value
}

/*[clinic input]
_codecs.utf_32_be_encode
    str: unicode
    errors: str(accept={str, NoneType}) = None
    /
[clinic start generated code]*/

func _codecs_utf_32_be_encode_impl(ts *ThreadState, module, str Value,
	errors cstring) Value {
	return codec_tuple(_PyUnicode_EncodeUTF32(ts, str, errors, +1),
		PyUnicode_GET_LENGTH(asStr(str)))
}

// _codecs_unicode_escape_encode__doc__ is the doc of unicode_escape_encode.
const _codecs_unicode_escape_encode__doc__ = "unicode_escape_encode($module, str, errors=None, /)\n" +
	"--\n" +
	"\n"

// _codecs_unicode_escape_encode is the parsing of unicode_escape_encode's
// arguments that Argument Clinic generates.
func _codecs_unicode_escape_encode(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var str Value
	errors := cstring{} // NULL
	var errors_s string
	var ok bool

	if !_PyArg_CheckPositional(ts, "unicode_escape_encode", nargs, 1, 2) {
		goto exit
	}
	if !PyUnicode_Check(args[0]) {
		_PyArg_BadArgument(ts, "unicode_escape_encode", "argument 1", "str", args[0])
		goto exit
	}
	str = args[0]
	if nargs < 2 {
		goto skip_optional
	}
	if Is(args[1], Py_None) {
		errors = cstring{} // NULL
	} else if PyUnicode_Check(args[1]) {
		errors_s, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[1])) // PyUnicode_AsUTF8AndSize
		if !ok {
			goto exit
		}
		if strings.IndexByte(errors_s, 0) >= 0 { // strlen(errors) != (size_t)errors_length
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			goto exit
		}
		errors = cstr(errors_s)
	} else {
		_PyArg_BadArgument(ts, "unicode_escape_encode", "argument 2", "str or None", args[1])
		goto exit
	}
skip_optional:
	return_value = _codecs_unicode_escape_encode_impl(ts, module, str, errors)

exit:
	return return_value
}

/*[clinic input]
_codecs.unicode_escape_encode
    str: unicode
    errors: str(accept={str, NoneType}) = None
    /
[clinic start generated code]*/

func _codecs_unicode_escape_encode_impl(ts *ThreadState, module, str Value,
	errors cstring) Value {
	return codec_tuple(PyUnicode_AsUnicodeEscapeString(ts, str),
		PyUnicode_GET_LENGTH(asStr(str)))
}

// _codecs_raw_unicode_escape_encode__doc__ is the doc of raw_unicode_escape_encode.
const _codecs_raw_unicode_escape_encode__doc__ = "raw_unicode_escape_encode($module, str, errors=None, /)\n" +
	"--\n" +
	"\n"

// _codecs_raw_unicode_escape_encode is the parsing of
// raw_unicode_escape_encode's arguments that Argument Clinic generates.
func _codecs_raw_unicode_escape_encode(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var str Value
	errors := cstring{} // NULL
	var errors_s string
	var ok bool

	if !_PyArg_CheckPositional(ts, "raw_unicode_escape_encode", nargs, 1, 2) {
		goto exit
	}
	if !PyUnicode_Check(args[0]) {
		_PyArg_BadArgument(ts, "raw_unicode_escape_encode", "argument 1", "str", args[0])
		goto exit
	}
	str = args[0]
	if nargs < 2 {
		goto skip_optional
	}
	if Is(args[1], Py_None) {
		errors = cstring{} // NULL
	} else if PyUnicode_Check(args[1]) {
		errors_s, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[1])) // PyUnicode_AsUTF8AndSize
		if !ok {
			goto exit
		}
		if strings.IndexByte(errors_s, 0) >= 0 { // strlen(errors) != (size_t)errors_length
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			goto exit
		}
		errors = cstr(errors_s)
	} else {
		_PyArg_BadArgument(ts, "raw_unicode_escape_encode", "argument 2", "str or None", args[1])
		goto exit
	}
skip_optional:
	return_value = _codecs_raw_unicode_escape_encode_impl(ts, module, str, errors)

exit:
	return return_value
}

/*[clinic input]
_codecs.raw_unicode_escape_encode
    str: unicode
    errors: str(accept={str, NoneType}) = None
    /
[clinic start generated code]*/

func _codecs_raw_unicode_escape_encode_impl(ts *ThreadState, module, str Value,
	errors cstring) Value {
	return codec_tuple(PyUnicode_AsRawUnicodeEscapeString(ts, str),
		PyUnicode_GET_LENGTH(asStr(str)))
}

// _codecs_latin_1_encode__doc__ is the doc of latin_1_encode.
const _codecs_latin_1_encode__doc__ = "latin_1_encode($module, str, errors=None, /)\n" +
	"--\n" +
	"\n"

// _codecs_latin_1_encode is the parsing of latin_1_encode's arguments that
// Argument Clinic generates.
func _codecs_latin_1_encode(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var str Value
	errors := cstring{} // NULL
	var errors_s string
	var ok bool

	if !_PyArg_CheckPositional(ts, "latin_1_encode", nargs, 1, 2) {
		goto exit
	}
	if !PyUnicode_Check(args[0]) {
		_PyArg_BadArgument(ts, "latin_1_encode", "argument 1", "str", args[0])
		goto exit
	}
	str = args[0]
	if nargs < 2 {
		goto skip_optional
	}
	if Is(args[1], Py_None) {
		errors = cstring{} // NULL
	} else if PyUnicode_Check(args[1]) {
		errors_s, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[1])) // PyUnicode_AsUTF8AndSize
		if !ok {
			goto exit
		}
		if strings.IndexByte(errors_s, 0) >= 0 { // strlen(errors) != (size_t)errors_length
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			goto exit
		}
		errors = cstr(errors_s)
	} else {
		_PyArg_BadArgument(ts, "latin_1_encode", "argument 2", "str or None", args[1])
		goto exit
	}
skip_optional:
	return_value = _codecs_latin_1_encode_impl(ts, module, str, errors)

exit:
	return return_value
}

/*[clinic input]
_codecs.latin_1_encode
    str: unicode
    errors: str(accept={str, NoneType}) = None
    /
[clinic start generated code]*/

func _codecs_latin_1_encode_impl(ts *ThreadState, module, str Value,
	errors cstring) Value {
	return codec_tuple(_PyUnicode_AsLatin1String(ts, str, errors),
		PyUnicode_GET_LENGTH(asStr(str)))
}

// _codecs_ascii_encode__doc__ is the doc of ascii_encode.
const _codecs_ascii_encode__doc__ = "ascii_encode($module, str, errors=None, /)\n" +
	"--\n" +
	"\n"

// _codecs_ascii_encode is the parsing of ascii_encode's arguments that
// Argument Clinic generates.
func _codecs_ascii_encode(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var str Value
	errors := cstring{} // NULL
	var errors_s string
	var ok bool

	if !_PyArg_CheckPositional(ts, "ascii_encode", nargs, 1, 2) {
		goto exit
	}
	if !PyUnicode_Check(args[0]) {
		_PyArg_BadArgument(ts, "ascii_encode", "argument 1", "str", args[0])
		goto exit
	}
	str = args[0]
	if nargs < 2 {
		goto skip_optional
	}
	if Is(args[1], Py_None) {
		errors = cstring{} // NULL
	} else if PyUnicode_Check(args[1]) {
		errors_s, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[1])) // PyUnicode_AsUTF8AndSize
		if !ok {
			goto exit
		}
		if strings.IndexByte(errors_s, 0) >= 0 { // strlen(errors) != (size_t)errors_length
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			goto exit
		}
		errors = cstr(errors_s)
	} else {
		_PyArg_BadArgument(ts, "ascii_encode", "argument 2", "str or None", args[1])
		goto exit
	}
skip_optional:
	return_value = _codecs_ascii_encode_impl(ts, module, str, errors)

exit:
	return return_value
}

/*[clinic input]
_codecs.ascii_encode
    str: unicode
    errors: str(accept={str, NoneType}) = None
    /
[clinic start generated code]*/

func _codecs_ascii_encode_impl(ts *ThreadState, module, str Value,
	errors cstring) Value {
	return codec_tuple(_PyUnicode_AsASCIIString(ts, str, errors),
		PyUnicode_GET_LENGTH(asStr(str)))
}

// _codecs_charmap_encode__doc__ is the doc of charmap_encode.
const _codecs_charmap_encode__doc__ = "charmap_encode($module, str, errors=None, mapping=None, /)\n" +
	"--\n" +
	"\n"

// _codecs_charmap_encode is the parsing of charmap_encode's arguments that
// Argument Clinic generates.
func _codecs_charmap_encode(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var str Value
	errors := cstring{} // NULL
	mapping := Py_None
	var errors_s string
	var ok bool

	if !_PyArg_CheckPositional(ts, "charmap_encode", nargs, 1, 3) {
		goto exit
	}
	if !PyUnicode_Check(args[0]) {
		_PyArg_BadArgument(ts, "charmap_encode", "argument 1", "str", args[0])
		goto exit
	}
	str = args[0]
	if nargs < 2 {
		goto skip_optional
	}
	if Is(args[1], Py_None) {
		errors = cstring{} // NULL
	} else if PyUnicode_Check(args[1]) {
		errors_s, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[1])) // PyUnicode_AsUTF8AndSize
		if !ok {
			goto exit
		}
		if strings.IndexByte(errors_s, 0) >= 0 { // strlen(errors) != (size_t)errors_length
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			goto exit
		}
		errors = cstr(errors_s)
	} else {
		_PyArg_BadArgument(ts, "charmap_encode", "argument 2", "str or None", args[1])
		goto exit
	}
	if nargs < 3 {
		goto skip_optional
	}
	mapping = args[2]
skip_optional:
	return_value = _codecs_charmap_encode_impl(ts, module, str, errors, mapping)

exit:
	return return_value
}

/*[clinic input]
_codecs.charmap_encode
    str: unicode
    errors: str(accept={str, NoneType}) = None
    mapping: object = None
    /
[clinic start generated code]*/

func _codecs_charmap_encode_impl(ts *ThreadState, module, str Value,
	errors cstring, mapping Value) Value {
	if Is(mapping, Py_None) {
		mapping = NULL
	}

	return codec_tuple(_PyUnicode_EncodeCharmap(ts, str, mapping, errors),
		PyUnicode_GET_LENGTH(asStr(str)))
}

// _codecs_charmap_build__doc__ is the doc of charmap_build.
const _codecs_charmap_build__doc__ = "charmap_build($module, map, /)\n" +
	"--\n" +
	"\n"

// _codecs_charmap_build is the parsing of charmap_build's argument that
// Argument Clinic generates.
func _codecs_charmap_build(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var map_ Value

	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, "charmap_build", "argument", "str", arg)
		goto exit
	}
	map_ = arg
	return_value = _codecs_charmap_build_impl(ts, module, map_)

exit:
	return return_value
}

/*[clinic input]
_codecs.charmap_build
    map: unicode
    /
[clinic start generated code]*/

func _codecs_charmap_build_impl(ts *ThreadState, module, map_ Value) Value {
	return PyUnicode_BuildEncodingMap(ts, map_)
}

// #ifdef MS_WINDOWS: mbcs_encode, oem_encode and code_page_encode are left
// out (see the header).

/* --- Error handler registry --------------------------------------------- */

// _codecs_register_error__doc__ is the doc of register_error.
const _codecs_register_error__doc__ = "register_error($module, errors, handler, /)\n" +
	"--\n" +
	"\n" +
	"Register the specified error handler under the name errors.\n" +
	"\n" +
	"handler must be a callable object, that will be called with an exception\n" +
	"instance containing information about the location of the\n" +
	"encoding/decoding error and must return a (replacement, new position)\n" +
	"tuple."

// _codecs_register_error is the parsing of register_error's arguments that
// Argument Clinic generates.
func _codecs_register_error(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var errors string
	var handler Value
	var ok bool

	if !_PyArg_CheckPositional(ts, "register_error", nargs, 2, 2) {
		goto exit
	}
	if !PyUnicode_Check(args[0]) {
		_PyArg_BadArgument(ts, "register_error", "argument 1", "str", args[0])
		goto exit
	}
	errors, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[0])) // PyUnicode_AsUTF8AndSize
	if !ok {
		goto exit
	}
	if strings.IndexByte(errors, 0) >= 0 { // strlen(errors) != (size_t)errors_length
		PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
		goto exit
	}
	handler = args[1]
	return_value = _codecs_register_error_impl(ts, module, errors, handler)

exit:
	return return_value
}

/*[clinic input]
_codecs.register_error
    errors: str
    handler: object
    /

Register the specified error handler under the name errors.

handler must be a callable object, that will be called with an exception
instance containing information about the location of the
encoding/decoding error and must return a (replacement, new position)
tuple.
[clinic start generated code]*/

func _codecs_register_error_impl(ts *ThreadState, module Value, errors string,
	handler Value) Value {
	if PyCodec_RegisterError(ts, errors, handler) != 0 {
		return NULL
	}
	return Py_None
}

// _codecs__unregister_error__doc__ is the doc of _unregister_error.
const _codecs__unregister_error__doc__ = "_unregister_error($module, errors, /)\n" +
	"--\n" +
	"\n" +
	"Un-register the specified error handler for the error handling `errors'.\n" +
	"\n" +
	"Only custom error handlers can be un-registered. An exception is raised\n" +
	"if the error handling is a built-in one (e.g., 'strict'), or if an error\n" +
	"occurs.\n" +
	"\n" +
	"Otherwise, this returns True if a custom handler has been successfully\n" +
	"un-registered, and False if no custom handler for the specified error\n" +
	"handling exists."

// _codecs__unregister_error is the parsing of _unregister_error's argument
// that Argument Clinic generates.
func _codecs__unregister_error(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var errors string
	var _return_value int
	var ok bool

	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, "_unregister_error", "argument", "str", arg)
		goto exit
	}
	errors, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(arg)) // PyUnicode_AsUTF8AndSize
	if !ok {
		goto exit
	}
	if strings.IndexByte(errors, 0) >= 0 { // strlen(errors) != (size_t)errors_length
		PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
		goto exit
	}
	_return_value = _codecs__unregister_error_impl(ts, module, errors)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyBool_FromLong(_return_value != 0)

exit:
	return return_value
}

/*[clinic input]
_codecs._unregister_error -> bool
    errors: str
    /

Un-register the specified error handler for the error handling `errors'.

Only custom error handlers can be un-registered. An exception is raised
if the error handling is a built-in one (e.g., 'strict'), or if an error
occurs.

Otherwise, this returns True if a custom handler has been successfully
un-registered, and False if no custom handler for the specified error
handling exists.

[clinic start generated code]*/

func _codecs__unregister_error_impl(ts *ThreadState, module Value, errors string) int {
	return _PyCodec_UnregisterError(ts, errors)
}

// _codecs_lookup_error__doc__ is the doc of lookup_error.
const _codecs_lookup_error__doc__ = "lookup_error($module, name, /)\n" +
	"--\n" +
	"\n" +
	"lookup_error(errors) -> handler\n" +
	"\n" +
	"Return the error handler for the specified error handling name or raise\n" +
	"a LookupError, if no handler exists under this name."

// _codecs_lookup_error is the parsing of lookup_error's argument that
// Argument Clinic generates.
func _codecs_lookup_error(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var name string
	var ok bool

	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, "lookup_error", "argument", "str", arg)
		goto exit
	}
	name, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(arg)) // PyUnicode_AsUTF8AndSize
	if !ok {
		goto exit
	}
	if strings.IndexByte(name, 0) >= 0 { // strlen(name) != (size_t)name_length
		PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
		goto exit
	}
	return_value = _codecs_lookup_error_impl(ts, module, name)

exit:
	return return_value
}

/*[clinic input]
_codecs.lookup_error
    name: str
    /

lookup_error(errors) -> handler

Return the error handler for the specified error handling name or raise
a LookupError, if no handler exists under this name.
[clinic start generated code]*/

func _codecs_lookup_error_impl(ts *ThreadState, module Value, name string) Value {
	return PyCodec_LookupError(ts, cstr(name))
}

// _codecs__normalize_encoding__doc__ is the docstring of _normalize_encoding.
const _codecs__normalize_encoding__doc__ = "_normalize_encoding($module, /, encoding)\n" +
	"--\n" +
	"\n" +
	"Normalize an encoding name *encoding*.\n" +
	"\n" +
	"Used for encodings.normalize_encoding. Does not convert to lower case."

// _codecs__normalize_encoding_parser describes the parameters of _normalize_encoding.
var _codecs__normalize_encoding_parser = _PyArg_Parser{
	keywords: []string{"encoding"},
	fname:    "_normalize_encoding",
}

// _codecs__normalize_encoding is the parsing of _normalize_encoding's
// arguments that Argument Clinic generates (CPython 3.15.3).
func _codecs__normalize_encoding(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_codecs__normalize_encoding_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	if !PyUnicode_Check(args[0]) {
		_PyArg_BadArgument(ts, "_normalize_encoding", "argument 'encoding'", "str", args[0])
		return NULL
	}
	return _codecs__normalize_encoding_impl(ts, module, args[0])
}

// _codecs__normalize_encoding_impl is _codecs._normalize_encoding: it
// normalizes an encoding name as encodings.normalize_encoding does, without
// converting it to lower case.
func _codecs__normalize_encoding_impl(ts *ThreadState, module Value, encoding Value) Value {
	cstr, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(encoding)) // PyUnicode_AsUTF8AndSize
	if !ok {
		return NULL
	}
	normalized, ok := _Py_normalize_encoding(cstr, len(cstr), false)
	if !ok {
		return NULL
	}
	return PyUnicode_FromString(normalized)
}

/* --- Module API --------------------------------------------------------- */

// _codecs_functions are the functions of the _codecs module.
var _codecs_functions = []PyMethodDef{
	{MlName: "register", MlMeth: methO(_codecs_register), MlFlags: METH_O,
		MlDoc: _codecs_register__doc__},
	{MlName: "unregister", MlMeth: methO(_codecs_unregister), MlFlags: METH_O,
		MlDoc: _codecs_unregister__doc__},
	{MlName: "lookup", MlMeth: methO(_codecs_lookup), MlFlags: METH_O,
		MlDoc: _codecs_lookup__doc__},
	{MlName: "encode", MlMeth: methFastcallKw(_codecs_encode), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: _codecs_encode__doc__},
	{MlName: "decode", MlMeth: methFastcallKw(_codecs_decode), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: _codecs_decode__doc__},
	{MlName: "escape_encode", MlMeth: methFastcall(_codecs_escape_encode), MlFlags: METH_FASTCALL,
		MlDoc: _codecs_escape_encode__doc__},
	{MlName: "escape_decode", MlMeth: methFastcall(_codecs_escape_decode), MlFlags: METH_FASTCALL,
		MlDoc: _codecs_escape_decode__doc__},
	{MlName: "utf_8_encode", MlMeth: methFastcall(_codecs_utf_8_encode), MlFlags: METH_FASTCALL,
		MlDoc: _codecs_utf_8_encode__doc__},
	{MlName: "utf_8_decode", MlMeth: methFastcall(_codecs_utf_8_decode), MlFlags: METH_FASTCALL,
		MlDoc: _codecs_utf_8_decode__doc__},
	{MlName: "utf_7_encode", MlMeth: methFastcall(_codecs_utf_7_encode), MlFlags: METH_FASTCALL,
		MlDoc: _codecs_utf_7_encode__doc__},
	{MlName: "utf_7_decode", MlMeth: methFastcall(_codecs_utf_7_decode), MlFlags: METH_FASTCALL,
		MlDoc: _codecs_utf_7_decode__doc__},
	{MlName: "utf_16_encode", MlMeth: methFastcall(_codecs_utf_16_encode), MlFlags: METH_FASTCALL,
		MlDoc: _codecs_utf_16_encode__doc__},
	{MlName: "utf_16_le_encode", MlMeth: methFastcall(_codecs_utf_16_le_encode), MlFlags: METH_FASTCALL,
		MlDoc: _codecs_utf_16_le_encode__doc__},
	{MlName: "utf_16_be_encode", MlMeth: methFastcall(_codecs_utf_16_be_encode), MlFlags: METH_FASTCALL,
		MlDoc: _codecs_utf_16_be_encode__doc__},
	{MlName: "utf_16_decode", MlMeth: methFastcall(_codecs_utf_16_decode), MlFlags: METH_FASTCALL,
		MlDoc: _codecs_utf_16_decode__doc__},
	{MlName: "utf_16_le_decode", MlMeth: methFastcall(_codecs_utf_16_le_decode), MlFlags: METH_FASTCALL,
		MlDoc: _codecs_utf_16_le_decode__doc__},
	{MlName: "utf_16_be_decode", MlMeth: methFastcall(_codecs_utf_16_be_decode), MlFlags: METH_FASTCALL,
		MlDoc: _codecs_utf_16_be_decode__doc__},
	{MlName: "utf_16_ex_decode", MlMeth: methFastcall(_codecs_utf_16_ex_decode), MlFlags: METH_FASTCALL,
		MlDoc: _codecs_utf_16_ex_decode__doc__},
	{MlName: "utf_32_encode", MlMeth: methFastcall(_codecs_utf_32_encode), MlFlags: METH_FASTCALL,
		MlDoc: _codecs_utf_32_encode__doc__},
	{MlName: "utf_32_le_encode", MlMeth: methFastcall(_codecs_utf_32_le_encode), MlFlags: METH_FASTCALL,
		MlDoc: _codecs_utf_32_le_encode__doc__},
	{MlName: "utf_32_be_encode", MlMeth: methFastcall(_codecs_utf_32_be_encode), MlFlags: METH_FASTCALL,
		MlDoc: _codecs_utf_32_be_encode__doc__},
	{MlName: "utf_32_decode", MlMeth: methFastcall(_codecs_utf_32_decode), MlFlags: METH_FASTCALL,
		MlDoc: _codecs_utf_32_decode__doc__},
	{MlName: "utf_32_le_decode", MlMeth: methFastcall(_codecs_utf_32_le_decode), MlFlags: METH_FASTCALL,
		MlDoc: _codecs_utf_32_le_decode__doc__},
	{MlName: "utf_32_be_decode", MlMeth: methFastcall(_codecs_utf_32_be_decode), MlFlags: METH_FASTCALL,
		MlDoc: _codecs_utf_32_be_decode__doc__},
	{MlName: "utf_32_ex_decode", MlMeth: methFastcall(_codecs_utf_32_ex_decode), MlFlags: METH_FASTCALL,
		MlDoc: _codecs_utf_32_ex_decode__doc__},
	{MlName: "unicode_escape_encode", MlMeth: methFastcall(_codecs_unicode_escape_encode), MlFlags: METH_FASTCALL,
		MlDoc: _codecs_unicode_escape_encode__doc__},
	{MlName: "unicode_escape_decode", MlMeth: methFastcall(_codecs_unicode_escape_decode), MlFlags: METH_FASTCALL,
		MlDoc: _codecs_unicode_escape_decode__doc__},
	{MlName: "raw_unicode_escape_encode", MlMeth: methFastcall(_codecs_raw_unicode_escape_encode), MlFlags: METH_FASTCALL,
		MlDoc: _codecs_raw_unicode_escape_encode__doc__},
	{MlName: "raw_unicode_escape_decode", MlMeth: methFastcall(_codecs_raw_unicode_escape_decode), MlFlags: METH_FASTCALL,
		MlDoc: _codecs_raw_unicode_escape_decode__doc__},
	{MlName: "latin_1_encode", MlMeth: methFastcall(_codecs_latin_1_encode), MlFlags: METH_FASTCALL,
		MlDoc: _codecs_latin_1_encode__doc__},
	{MlName: "latin_1_decode", MlMeth: methFastcall(_codecs_latin_1_decode), MlFlags: METH_FASTCALL,
		MlDoc: _codecs_latin_1_decode__doc__},
	{MlName: "ascii_encode", MlMeth: methFastcall(_codecs_ascii_encode), MlFlags: METH_FASTCALL,
		MlDoc: _codecs_ascii_encode__doc__},
	{MlName: "ascii_decode", MlMeth: methFastcall(_codecs_ascii_decode), MlFlags: METH_FASTCALL,
		MlDoc: _codecs_ascii_decode__doc__},
	{MlName: "charmap_encode", MlMeth: methFastcall(_codecs_charmap_encode), MlFlags: METH_FASTCALL,
		MlDoc: _codecs_charmap_encode__doc__},
	{MlName: "charmap_decode", MlMeth: methFastcall(_codecs_charmap_decode), MlFlags: METH_FASTCALL,
		MlDoc: _codecs_charmap_decode__doc__},
	{MlName: "charmap_build", MlMeth: methO(_codecs_charmap_build), MlFlags: METH_O,
		MlDoc: _codecs_charmap_build__doc__},
	{MlName: "readbuffer_encode", MlMeth: methFastcall(_codecs_readbuffer_encode), MlFlags: METH_FASTCALL,
		MlDoc: _codecs_readbuffer_encode__doc__},
	// _CODECS_MBCS_ENCODE_METHODDEF through _CODECS_CODE_PAGE_DECODE_METHODDEF
	// are empty: MS_WINDOWS only (see the header).
	{MlName: "register_error", MlMeth: methFastcall(_codecs_register_error), MlFlags: METH_FASTCALL,
		MlDoc: _codecs_register_error__doc__},
	{MlName: "_unregister_error", MlMeth: methO(_codecs__unregister_error), MlFlags: METH_O,
		MlDoc: _codecs__unregister_error__doc__},
	{MlName: "lookup_error", MlMeth: methO(_codecs_lookup_error), MlFlags: METH_O,
		MlDoc: _codecs_lookup_error__doc__},
	{MlName: "_normalize_encoding", MlMeth: methFastcallKw(_codecs__normalize_encoding),
		MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: _codecs__normalize_encoding__doc__},
}

// codecsmodule is the definition of the _codecs module. orochi: its doc
// is NULL.
var codecsmodule = PyModuleDef{
	MName:    "_codecs",
	MMethods: _codecs_functions,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit__codecs makes the _codecs module.
func PyInit__codecs(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &codecsmodule) // PyModuleDef_Init(&codecsmodule)
}

func init() {
	PyImport_AppendInittab("_codecs", PyInit__codecs)
}
