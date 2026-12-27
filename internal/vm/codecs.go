// Translates Python/codecs.c of CPython 3.15.3: the codec registry (the
// search functions, the cache of what they return, the lookup of a codec,
// and encoding and decoding through it), the registry of error handlers,
// and the built-in error handlers strict, ignore, replace,
// xmlcharrefreplace, backslashreplace, namereplace, surrogatepass and
// surrogateescape.
//
// orochi: how this differs from CPython:
//   - The codec state of an interpreter is Interpreter.codecs
//     (interp->codecs, struct codecs_state). CPython makes it once, in the
//     start-up of the interpreter (_PyUnicode_InitEncodings calls
//     _PyCodec_InitRegistry), and the functions that use it assert that it
//     is made. orochi also has interpreters without the start-up
//     (newInterpreter alone, as the tests make them), so those functions
//     make the state first if nothing has (codecs_lazy_init),
//     with the built-in error handlers and without importing encodings,
//     which registers the search function of the standard codecs.
//   - The C strings that may be NULL (the encoding and errors arguments)
//     are cstring (cstring.go); the other C strings are Go strings.
//   - Py_hexdigits is bytesobject.go's; there is no free-threaded build, so
//     the search_path_mutex disappears; strings are not immortal, so
//     _PyUnicode_InternImmortal changes nothing.
//   - PyObject_CallFunction and Py_BuildValue do not exist: their calls
//     are PyObject_CallFunctionObjArgs and PyTuple_Pack of the objects
//     their formats make.

package vm

import (
	"bytes"
	"strings"
	"unsafe"
)

// codecs_state is the codec state of an interpreter (CPython's struct
// codecs_state of Include/internal/pycore_interp_structs.h).
type codecs_state struct {
	// A list of callable objects used to search for codecs.
	search_path Value

	// A dict mapping codec names to codecs returned from a callable in
	// search_path.
	search_cache Value

	// A dict mapping error handling strategies to functions to implement
	// them.
	error_registry Value

	// Whether or not the rest of the state is initialized.
	initialized int

	// encodings_imported is 1 once _PyCodec_InitRegistry has imported
	// encodings. orochi: CPython tells that the registry is ready by
	// interp->unicode.fs_codec.encoding, which _PyUnicode_InitEncodings
	// sets after _PyCodec_InitRegistry (see unicode_check_encoding_errors);
	// orochi's fs_codec is fixed, and codecs_lazy_init makes a state
	// without encodings.
	encodings_imported int
}

var codecs_builtin_error_handlers = [...]string{
	"strict", "ignore", "replace",
	"xmlcharrefreplace", "backslashreplace", "namereplace",
	"surrogatepass", "surrogateescape",
}

/* --- Codec Registry ----------------------------------------------------- */

// PyCodec_Register registers the codec search function search_function.
func PyCodec_Register(ts *ThreadState, search_function Value) int {
	interp := ts.interp
	if codecs_lazy_init(ts) < 0 { // assert(interp->codecs.initialized)
		return -1
	}
	if search_function.IsNULL() {
		PyErr_BadArgument(ts)
		goto onError
	}
	if !PyCallable_Check(search_function) {
		PyErr_SetString(ts, PyExc_TypeError, "argument must be callable")
		goto onError
	}
	return PyList_Append(ts, interp.codecs.search_path, search_function)

onError:
	return -1
}

// PyCodec_Unregister unregisters the codec search function search_function
// and clears the cache of the registry.
func PyCodec_Unregister(ts *ThreadState, search_function Value) int {
	interp := ts.interp
	if interp.codecs.initialized != 1 {
		/* Do nothing if codecs state was cleared (only possible during
		   interpreter shutdown). */
		return 0
	}

	codec_search_path := interp.codecs.search_path
	for i := 0; i < PyList_GET_SIZE(asList(codec_search_path)); i++ {
		item := PyList_GetItemRef(ts, codec_search_path, i)
		ret := 1
		if Is(item, search_function) {
			// We hold a reference to the item, so its destructor can't run
			// while we hold search_path_mutex.
			ret = PyList_SetSlice(ts, codec_search_path, i, i+1, NULL)
		}
		if ret != 1 {
			PyDict_Clear(interp.codecs.search_cache)
			return ret
		}
	}
	return 0
}

// normalizestring converts a string to a normalized Python string: all
// ASCII letters are converted to lower case, spaces are replaced with
// hyphens.
func normalizestring(ts *ThreadState, str string) Value {
	if i := strings.IndexByte(str, 0); i >= 0 { // strlen(string)
		str = str[:i]
	}
	len_ := len(str)

	if len_ > maxSsize {
		PyErr_SetString(ts, PyExc_OverflowError, "string is too large")
		return NULL
	}

	if largeRefused(ts, 2*len_) { // p and the str
		return NULL
	}
	p := make([]byte, len_)
	for i := 0; i < len_; i++ {
		ch := str[i]
		if ch == ' ' {
			ch = '-'
		} else {
			ch = Py_TOLOWER(ch)
		}
		p[i] = ch
	}
	return PyUnicode_FromString(string(p))
}

// _PyCodec_Lookup looks up the given encoding and returns a tuple
// providing the codec facilities.
//
// ASCII letters in the encoding string are looked up converted to all
// lower case. This makes encodings looked up through this mechanism
// effectively case-insensitive. Spaces are replaced with hyphens for names
// like "US ASCII" and "ISO 8859-1".
//
// If no codec is found, a LookupError is set and NULL returned.
//
// As side effect, this tries to load the encodings package, if not yet
// done. This is part of the lazy load strategy for the encodings package.
func _PyCodec_Lookup(ts *ThreadState, encoding cstring) Value {
	if encoding.isNULL() {
		PyErr_BadArgument(ts)
		return NULL
	}

	interp := ts.interp
	if codecs_lazy_init(ts) < 0 { // assert(interp->codecs.initialized)
		return NULL
	}

	/* Convert the encoding to a normalized Python string: all
	   ASCII letters are converted to lower case, spaces are
	   replaced with hyphens. */
	v := normalizestring(ts, encoding.s)
	if v.IsNULL() {
		return NULL
	}

	/* Intern the string. We'll make it immortal later if lookup succeeds. */
	v = PyUnicode_InternMortal(ts, asStr(v)).value() // _PyUnicode_InternMortal(interp, &v)

	/* First, try to lookup the name in the registry dictionary */
	var result Value
	if PyDict_GetItemRef(ts, interp.codecs.search_cache, v, &result) < 0 {
		return NULL
	}
	if !result.IsNULL() {
		return result
	}

	/* Next, scan the search functions in order of registration */
	len_ := PyList_Size(ts, interp.codecs.search_path)
	if len_ < 0 {
		return NULL
	}
	if len_ == 0 {
		PyErr_SetString(ts, PyExc_LookupError,
			"no codec search functions registered: "+
				"can't find encoding")
		return NULL
	}

	for i := 0; i < len_; i++ {
		func_ := PyList_GetItemRef(ts, interp.codecs.search_path, i)
		if func_.IsNULL() {
			return NULL
		}
		result = PyObject_CallOneArg(ts, func_, v)
		if result.IsNULL() {
			return NULL
		}
		if Is(result, Py_None) {
			result = NULL // Py_CLEAR(result)
			continue
		}
		if !PyTuple_Check(result) || PyTuple_GET_SIZE(asTuple(result)) != 4 {
			PyErr_SetString(ts, PyExc_TypeError,
				"codec search functions must return 4-tuples")
			return NULL
		}
		break
	}
	if result.IsNULL() {
		/* XXX Perhaps we should cache misses too ? */
		PyErr_Format(ts, PyExc_LookupError,
			"unknown encoding: %s", encoding.s)
		return NULL
	}

	// _PyUnicode_InternImmortal(interp, &v): see the top of the file.

	/* Cache and return the result */
	if PyDict_SetItem(ts, interp.codecs.search_cache, v, result) < 0 {
		return NULL
	}
	return result
}

/* Codec registry encoding check API. */

// PyCodec_KnownEncoding reports whether the codec registry knows
// encoding (1) or not (0).
func PyCodec_KnownEncoding(ts *ThreadState, encoding cstring) int {
	codecs := _PyCodec_Lookup(ts, encoding)
	if codecs.IsNULL() {
		PyErr_Clear(ts)
		return 0
	} else {
		return 1
	}
}

// args_tuple returns the arguments (object,) or (object, errors) of an
// encoder or a decoder.
func args_tuple(ts *ThreadState, object Value, errors cstring) *TupleObject {
	n := 1
	if !errors.isNULL() {
		n = 2
	}
	args := PyTuple_New(n)
	if args == nil {
		return nil
	}
	PyTuple_SET_ITEM(args, 0, object)
	if !errors.isNULL() {
		v := PyUnicode_FromString(errors.s)
		if v.IsNULL() {
			return nil
		}
		PyTuple_SET_ITEM(args, 1, v)
	}
	return args
}

/* Helper function to get a codec item */

func codec_getitem(ts *ThreadState, encoding cstring, index int) Value {
	codecs := _PyCodec_Lookup(ts, encoding)
	if codecs.IsNULL() {
		return NULL
	}
	v := PyTuple_GET_ITEM(asTuple(codecs), index)
	return v
}

/* Helper functions to create an incremental codec. */

func codec_makeincrementalcodec(ts *ThreadState, codec_info Value,
	errors cstring, attrname string) Value {
	var ret Value

	inccodec := PyObject_GetAttrString(ts, codec_info, attrname)
	if inccodec.IsNULL() {
		return NULL
	}
	if !errors.isNULL() {
		// PyObject_CallFunction(inccodec, "s", errors)
		ret = PyObject_CallOneArg(ts, inccodec, PyUnicode_FromString(errors.s))
	} else {
		ret = _PyObject_CallNoArgs(ts, inccodec)
	}
	return ret
}

func codec_getincrementalcodec(ts *ThreadState, encoding, errors cstring,
	attrname string) Value {
	codec_info := _PyCodec_Lookup(ts, encoding)
	if codec_info.IsNULL() {
		return NULL
	}
	ret := codec_makeincrementalcodec(ts, codec_info, errors, attrname)
	return ret
}

/* Helper function to create a stream codec. */

func codec_getstreamcodec(ts *ThreadState, encoding cstring, stream Value,
	errors cstring, index int) Value {
	var streamcodec Value

	codecs := _PyCodec_Lookup(ts, encoding)
	if codecs.IsNULL() {
		return NULL
	}

	codeccls := PyTuple_GET_ITEM(asTuple(codecs), index)
	if !errors.isNULL() {
		// PyObject_CallFunction(codeccls, "Os", stream, errors)
		streamcodec = PyObject_CallFunctionObjArgs(ts, codeccls, stream,
			PyUnicode_FromString(errors.s))
	} else {
		streamcodec = PyObject_CallOneArg(ts, codeccls, stream)
	}
	return streamcodec
}

/* Helpers to work with the result of _PyCodec_Lookup

 */

// _PyCodecInfo_GetIncrementalDecoder returns an incremental decoder of
// the codec codec_info with the error handler errors.
func _PyCodecInfo_GetIncrementalDecoder(ts *ThreadState, codec_info Value,
	errors cstring) Value {
	return codec_makeincrementalcodec(ts, codec_info, errors,
		"incrementaldecoder")
}

// _PyCodecInfo_GetIncrementalEncoder returns an incremental encoder of
// the codec codec_info with the error handler errors.
func _PyCodecInfo_GetIncrementalEncoder(ts *ThreadState, codec_info Value,
	errors cstring) Value {
	return codec_makeincrementalcodec(ts, codec_info, errors,
		"incrementalencoder")
}

/* Convenience APIs to query the Codec registry.

   All APIs return a codec object with incremented refcount.

*/

// PyCodec_Encoder returns the encoder function of encoding.
func PyCodec_Encoder(ts *ThreadState, encoding cstring) Value {
	return codec_getitem(ts, encoding, 0)
}

// PyCodec_Decoder returns the decoder function of encoding.
func PyCodec_Decoder(ts *ThreadState, encoding cstring) Value {
	return codec_getitem(ts, encoding, 1)
}

// PyCodec_IncrementalEncoder returns an incremental encoder of encoding.
func PyCodec_IncrementalEncoder(ts *ThreadState, encoding, errors cstring) Value {
	return codec_getincrementalcodec(ts, encoding, errors, "incrementalencoder")
}

// PyCodec_IncrementalDecoder returns an incremental decoder of encoding.
func PyCodec_IncrementalDecoder(ts *ThreadState, encoding, errors cstring) Value {
	return codec_getincrementalcodec(ts, encoding, errors, "incrementaldecoder")
}

// PyCodec_StreamReader returns a StreamReader of encoding over stream.
func PyCodec_StreamReader(ts *ThreadState, encoding cstring, stream Value,
	errors cstring) Value {
	return codec_getstreamcodec(ts, encoding, stream, errors, 2)
}

// PyCodec_StreamWriter returns a StreamWriter of encoding over stream.
func PyCodec_StreamWriter(ts *ThreadState, encoding cstring, stream Value,
	errors cstring) Value {
	return codec_getstreamcodec(ts, encoding, stream, errors, 3)
}

// _PyCodec_EncodeInternal encodes an object (e.g. a Unicode object) using
// the given encoding and returns the resulting encoded object (usually a
// Python string).
//
// errors is passed to the encoder factory as argument if non-NULL.
func _PyCodec_EncodeInternal(ts *ThreadState, object, encoder Value,
	encoding, errors cstring) Value {
	var result Value
	var v Value

	args := args_tuple(ts, object, errors)
	if args == nil {
		goto onError
	}

	result = PyObject_Call(ts, encoder, args, nil)
	if result.IsNULL() {
		_PyErr_FormatNote(ts, "%s with '%s' codec failed", "encoding", encoding.s)
		goto onError
	}

	if !PyTuple_Check(result) ||
		PyTuple_GET_SIZE(asTuple(result)) != 2 {
		PyErr_SetString(ts, PyExc_TypeError,
			"encoder must return a tuple (object, integer)")
		goto onError
	}
	v = PyTuple_GET_ITEM(asTuple(result), 0)
	/* We don't check or use the second (integer) entry. */

	return v

onError:
	return NULL
}

// _PyCodec_DecodeInternal decodes an object (usually a Python string)
// using the given encoding and returns an equivalent object (e.g. a
// Unicode object).
//
// errors is passed to the decoder factory as argument if non-NULL.
func _PyCodec_DecodeInternal(ts *ThreadState, object, decoder Value,
	encoding, errors cstring) Value {
	var result Value
	var v Value

	args := args_tuple(ts, object, errors)
	if args == nil {
		goto onError
	}

	result = PyObject_Call(ts, decoder, args, nil)
	if result.IsNULL() {
		_PyErr_FormatNote(ts, "%s with '%s' codec failed", "decoding", encoding.s)
		goto onError
	}
	if !PyTuple_Check(result) ||
		PyTuple_GET_SIZE(asTuple(result)) != 2 {
		PyErr_SetString(ts, PyExc_TypeError,
			"decoder must return a tuple (object,integer)")
		goto onError
	}
	v = PyTuple_GET_ITEM(asTuple(result), 0)
	/* We don't check or use the second (integer) entry. */

	return v

onError:
	return NULL
}

/* Generic encoding/decoding API */

// PyCodec_Encode encodes object with the codec encoding.
func PyCodec_Encode(ts *ThreadState, object Value, encoding, errors cstring) Value {
	encoder := PyCodec_Encoder(ts, encoding)
	if encoder.IsNULL() {
		return NULL
	}

	return _PyCodec_EncodeInternal(ts, object, encoder, encoding, errors)
}

// PyCodec_Decode decodes object with the codec encoding.
func PyCodec_Decode(ts *ThreadState, object Value, encoding, errors cstring) Value {
	decoder := PyCodec_Decoder(ts, encoding)
	if decoder.IsNULL() {
		return NULL
	}

	return _PyCodec_DecodeInternal(ts, object, decoder, encoding, errors)
}

/* Text encoding/decoding API */

// _PyCodec_LookupTextEncoding looks up encoding as _PyCodec_Lookup does,
// and raises LookupError if it is not a text encoding, naming
// alternate_command if it is not empty. orochi: alternate_command is
// never empty where it is not NULL: "" is NULL.
func _PyCodec_LookupTextEncoding(ts *ThreadState, encoding cstring,
	alternate_command string) Value {
	var attr Value
	var is_text_codec int

	codec := _PyCodec_Lookup(ts, encoding)
	if codec.IsNULL() {
		return NULL
	}

	/* Backwards compatibility: assume any raw tuple describes a text
	 * encoding, and the same for anything lacking the private
	 * attribute.
	 */
	if !PyTuple_CheckExact(codec) {
		if PyObject_GetOptionalAttr(ts, codec, _Py_ID._is_text_encoding.value(), &attr) < 0 {
			return NULL
		}
		if !attr.IsNULL() {
			is_text_codec = PyObject_IsTrue(ts, attr)
			if is_text_codec <= 0 {
				if is_text_codec == 0 {
					if alternate_command != "" {
						PyErr_Format(ts, PyExc_LookupError,
							"'%.400s' is not a text encoding; "+
								"use %s to handle arbitrary codecs",
							encoding.s, alternate_command)
					} else {
						PyErr_Format(ts, PyExc_LookupError,
							"'%.400s' is not a text encoding",
							encoding.s)
					}
				}
				return NULL
			}
		}
	}

	/* This appears to be a valid text encoding */
	return codec
}

func codec_getitem_checked(ts *ThreadState, encoding cstring,
	alternate_command string, index int) Value {
	codec := _PyCodec_LookupTextEncoding(ts, encoding, alternate_command)
	if codec.IsNULL() {
		return NULL
	}

	v := PyTuple_GET_ITEM(asTuple(codec), index)
	return v
}

func _PyCodec_TextEncoder(ts *ThreadState, encoding cstring) Value {
	return codec_getitem_checked(ts, encoding, "codecs.encode()", 0)
}

func _PyCodec_TextDecoder(ts *ThreadState, encoding cstring) Value {
	return codec_getitem_checked(ts, encoding, "codecs.decode()", 1)
}

// _PyCodec_EncodeText encodes object with the text encoding encoding.
func _PyCodec_EncodeText(ts *ThreadState, object Value, encoding, errors cstring) Value {
	encoder := _PyCodec_TextEncoder(ts, encoding)
	if encoder.IsNULL() {
		return NULL
	}

	return _PyCodec_EncodeInternal(ts, object, encoder, encoding, errors)
}

// _PyCodec_DecodeText decodes object with the text encoding encoding.
func _PyCodec_DecodeText(ts *ThreadState, object Value, encoding, errors cstring) Value {
	decoder := _PyCodec_TextDecoder(ts, encoding)
	if decoder.IsNULL() {
		return NULL
	}

	return _PyCodec_DecodeInternal(ts, object, decoder, encoding, errors)
}

// PyCodec_RegisterError registers the error handling callback function
// error under the name name. This function will be called by the codec
// when it encounters an unencodable characters/undecodable bytes and
// doesn't know the callback name, when name is specified as the error
// parameter in the call to the encode/decode function.
// Return 0 on success, -1 on error
func PyCodec_RegisterError(ts *ThreadState, name string, error Value) int {
	interp := ts.interp
	if codecs_lazy_init(ts) < 0 { // assert(interp->codecs.initialized)
		return -1
	}
	if !PyCallable_Check(error) {
		PyErr_SetString(ts, PyExc_TypeError, "handler must be callable")
		return -1
	}
	return PyDict_SetItemString(ts, interp.codecs.error_registry,
		name, error)
}

// _PyCodec_UnregisterError unregisters the error handler name, which must
// not be a built-in one: 1 if it was registered, 0 if not, -1 on error.
func _PyCodec_UnregisterError(ts *ThreadState, name string) int {
	for i := 0; i < len(codecs_builtin_error_handlers); i++ {
		if name == codecs_builtin_error_handlers[i] {
			PyErr_Format(ts, PyExc_ValueError,
				"cannot un-register built-in error handler '%s'", name)
			return -1
		}
	}
	interp := ts.interp
	if codecs_lazy_init(ts) < 0 { // assert(interp->codecs.initialized)
		return -1
	}
	return PyDict_PopString(ts, interp.codecs.error_registry, name, nil)
}

// PyCodec_LookupError looks up the error handling callback function
// registered under the name error. As a special case NULL can be passed,
// in which case the error handling callback for strict encoding will be
// returned.
func PyCodec_LookupError(ts *ThreadState, name cstring) Value {
	interp := ts.interp
	if codecs_lazy_init(ts) < 0 { // assert(interp->codecs.initialized)
		return NULL
	}

	if name.isNULL() {
		name = cstr("strict")
	}
	var handler Value
	if PyDict_GetItemStringRef(ts, interp.codecs.error_registry, name.s, &handler) < 0 {
		return NULL
	}
	if handler.IsNULL() {
		PyErr_Format(ts, PyExc_LookupError, "unknown error handler name '%.400s'", name.s)
		return NULL
	}
	return handler
}

// wrong_exception_type raises the TypeError of an error handler given an
// exception it does not handle.
func wrong_exception_type(ts *ThreadState, exc Value) {
	PyErr_Format(ts, PyExc_TypeError,
		"don't know how to handle %T in error callback", exc)
}

func _PyIsUnicodeEncodeError(exc Value) bool {
	return PyObject_TypeCheck(exc, PyExc_UnicodeEncodeError)
}

func _PyIsUnicodeDecodeError(exc Value) bool {
	return PyObject_TypeCheck(exc, PyExc_UnicodeDecodeError)
}

func _PyIsUnicodeTranslateError(exc Value) bool {
	return PyObject_TypeCheck(exc, PyExc_UnicodeTranslateError)
}

// --- codecs handlers: utilities ---------------------------------------------

// codec_handler_unicode_hex_width returns the number of characters
// (including special prefixes) needed to represent ch by
// codec_handler_write_unicode_hex().
func codec_handler_unicode_hex_width(ch rune) int {
	if ch >= 0x10000 {
		// format: '\\' + 'U' + 8 hex digits
		return 1 + 1 + 8
	} else if ch >= 0x100 {
		// format: '\\' + 'u' + 4 hex digits
		return 1 + 1 + 4
	} else {
		// format: '\\' + 'x' + 2 hex digits
		return 1 + 1 + 2
	}
}

// codec_handler_write_unicode_hex writes the hexadecimal representation of
// ch to the buffer pointed by p using 2, 4, or 8 characters prefixed by
// '\x', '\u', or '\U' respectively. orochi: it appends to p and returns
// the result.
func codec_handler_write_unicode_hex(p []byte, ch rune) []byte {
	p = append(p, '\\')
	if ch >= 0x10000 {
		p = append(p, 'U',
			Py_hexdigits[(ch>>28)&0xf],
			Py_hexdigits[(ch>>24)&0xf],
			Py_hexdigits[(ch>>20)&0xf],
			Py_hexdigits[(ch>>16)&0xf],
			Py_hexdigits[(ch>>12)&0xf],
			Py_hexdigits[(ch>>8)&0xf])
	} else if ch >= 0x100 {
		p = append(p, 'u',
			Py_hexdigits[(ch>>12)&0xf],
			Py_hexdigits[(ch>>8)&0xf])
	} else {
		p = append(p, 'x')
	}
	return append(p, Py_hexdigits[(ch>>4)&0xf], Py_hexdigits[ch&0xf])
}

// n_decimal_digits_for_codepoint determines the number of digits for a
// decimal representation of Unicode codepoint ch (by design, Unicode
// codepoints are limited to 7 digits).
func n_decimal_digits_for_codepoint(ch rune) int {
	if ch < 10 {
		return 1
	}
	if ch < 100 {
		return 2
	}
	if ch < 1000 {
		return 3
	}
	if ch < 10000 {
		return 4
	}
	if ch < 100000 {
		return 5
	}
	if ch < 1000000 {
		return 6
	}
	if ch < 10000000 {
		return 7
	}
	// Unicode codepoints are limited to 1114111 (7 decimal digits)
	panic("unreachable") // Py_UNREACHABLE()
}

// codec_handler_unicode_replacement_character creates a Unicode string
// containing count copies of the official Unicode REPLACEMENT CHARACTER
// (0xFFFD).
func codec_handler_unicode_replacement_character(ts *ThreadState, count int) Value {
	res := PyUnicode_New(ts, count, Py_UNICODE_REPLACEMENT_CHARACTER)
	if res == nil {
		return NULL
	}
	if count == 0 { // orochi: the empty str has no UCS2 data
		return res.value()
	}
	outp := PyUnicode_2BYTE_DATA(res)
	for i := 0; i < count; i++ {
		outp[i] = uint16(Py_UNICODE_REPLACEMENT_CHARACTER)
	}
	return res.value()
}

// --- handler: 'strict' ------------------------------------------------------

// PyCodec_StrictErrors raises exc.
func PyCodec_StrictErrors(ts *ThreadState, exc Value) Value {
	if PyExceptionInstance_Check(exc) {
		PyErr_SetObject(ts, Py_TYPE(exc), exc) // PyExceptionInstance_Class(exc)
	} else {
		PyErr_SetString(ts, PyExc_TypeError, "codec must pass exception instance")
	}
	return NULL
}

// --- handler: 'ignore' ------------------------------------------------------

func _PyCodec_IgnoreError(ts *ThreadState, exc Value, as_bytes bool) Value {
	var end int
	if _PyUnicodeError_GetParams(ts, exc, nil, nil, nil,
		&end, nil, as_bytes) < 0 {
		return NULL
	}
	return PyTuple_Pack(unicode_empty.value(), PyLong_FromSsize_t(end))
}

// PyCodec_IgnoreErrors skips the range of the Unicode error exc.
func PyCodec_IgnoreErrors(ts *ThreadState, exc Value) Value {
	if _PyIsUnicodeEncodeError(exc) || _PyIsUnicodeTranslateError(exc) {
		return _PyCodec_IgnoreError(ts, exc, false)
	} else if _PyIsUnicodeDecodeError(exc) {
		return _PyCodec_IgnoreError(ts, exc, true)
	} else {
		wrong_exception_type(ts, exc)
		return NULL
	}
}

// --- handler: 'replace' -----------------------------------------------------

func _PyCodec_ReplaceUnicodeEncodeError(ts *ThreadState, exc Value) Value {
	var start, end, slen int
	if _PyUnicodeError_GetParams(ts, exc, nil, nil,
		&start, &end, &slen, false) < 0 {
		return NULL
	}
	res := PyUnicode_New(ts, slen, '?')
	if res == nil {
		return NULL
	}
	outp := PyUnicode_1BYTE_DATA(res)
	for i := 0; i < slen; i++ { // memset
		outp[i] = '?'
	}
	return PyTuple_Pack(res.value(), PyLong_FromSsize_t(end))
}

func _PyCodec_ReplaceUnicodeDecodeError(ts *ThreadState, exc Value) Value {
	var end int
	if PyUnicodeDecodeError_GetEnd(ts, exc, &end) < 0 {
		return NULL
	}
	res := codec_handler_unicode_replacement_character(ts, 1)
	if res.IsNULL() {
		return NULL
	}
	return PyTuple_Pack(res, PyLong_FromSsize_t(end))
}

func _PyCodec_ReplaceUnicodeTranslateError(ts *ThreadState, exc Value) Value {
	var start, end, slen int
	if _PyUnicodeError_GetParams(ts, exc, nil, nil,
		&start, &end, &slen, false) < 0 {
		return NULL
	}
	res := codec_handler_unicode_replacement_character(ts, slen)
	if res.IsNULL() {
		return NULL
	}
	return PyTuple_Pack(res, PyLong_FromSsize_t(end))
}

// PyCodec_ReplaceErrors replaces the range of the Unicode error exc with
// question marks (encoding) or U+FFFD (decoding and translating).
func PyCodec_ReplaceErrors(ts *ThreadState, exc Value) Value {
	if _PyIsUnicodeEncodeError(exc) {
		return _PyCodec_ReplaceUnicodeEncodeError(ts, exc)
	} else if _PyIsUnicodeDecodeError(exc) {
		return _PyCodec_ReplaceUnicodeDecodeError(ts, exc)
	} else if _PyIsUnicodeTranslateError(exc) {
		return _PyCodec_ReplaceUnicodeTranslateError(ts, exc)
	} else {
		wrong_exception_type(ts, exc)
		return NULL
	}
}

// --- handler: 'xmlcharrefreplace' -------------------------------------------

// PyCodec_XMLCharRefReplaceErrors replaces the range of the
// UnicodeEncodeError exc with XML character references.
func PyCodec_XMLCharRefReplaceErrors(ts *ThreadState, exc Value) Value {
	if !_PyIsUnicodeEncodeError(exc) {
		wrong_exception_type(ts, exc)
		return NULL
	}

	var obj Value
	var objlen, start, end, slen int
	if _PyUnicodeError_GetParams(ts, exc,
		&obj, &objlen,
		&start, &end, &slen, false) < 0 {
		return NULL
	}

	// The number of characters that each character 'ch' contributes
	// in the result is 2 + k + 1, where k = min{t >= 1 | 10^t > ch}
	// and will be formatted as "&#" + DIGITS + ";". Since the Unicode
	// range is below 10^7, each "block" requires at most 2 + 7 + 1
	// characters.
	if slen > maxSsize/(2+7+1) {
		end = start + maxSsize/(2+7+1)
		end = min(end, objlen)
		slen = max(0, end-start)
	}

	ressize := 0
	for i := start; i < end; i++ {
		ch := PyUnicode_READ_CHAR(asStr(obj), i)
		k := n_decimal_digits_for_codepoint(ch)
		ressize += 2 + k + 1
	}

	/* allocate replacement */
	res := PyUnicode_New(ts, ressize, 127)
	if res == nil {
		return NULL
	}
	outp := PyUnicode_1BYTE_DATA(res)
	o := 0
	/* generate replacement */
	for i := start; i < end; i++ {
		ch := PyUnicode_READ_CHAR(asStr(obj), i)
		/*
		 * Write the decimal representation of 'ch' to the buffer pointed by 'p'
		 * using at most 7 characters prefixed by '&#' and suffixed by ';'.
		 */
		outp[o] = '&'
		outp[o+1] = '#'
		o += 2
		digit_end := o + n_decimal_digits_for_codepoint(ch)
		for p_digit := digit_end - 1; p_digit >= o; p_digit-- {
			outp[p_digit] = byte('0' + ch%10)
			ch /= 10
		}
		o = digit_end
		outp[o] = ';'
		o++
	}
	restuple := PyTuple_Pack(res.value(), PyLong_FromSsize_t(end))
	return restuple
}

// --- handler: 'backslashreplace' --------------------------------------------

func _PyCodec_BackslashReplaceUnicodeEncodeError(ts *ThreadState, exc Value) Value {
	var obj Value
	var objlen, start, end, slen int
	if _PyUnicodeError_GetParams(ts, exc,
		&obj, &objlen,
		&start, &end, &slen, false) < 0 {
		return NULL
	}

	// The number of characters that each character 'ch' contributes
	// in the result is 1 + 1 + k, where k >= min{t >= 1 | 16^t > ch}
	// and will be formatted as "\\" + ('U'|'u'|'x') + HEXDIGITS,
	// where the number of hexdigits is either 2, 4, or 8 (not 6).
	// Since the Unicode range is below 10^7, we choose k = 8 whence
	// each "block" requires at most 1 + 1 + 8 characters.
	if slen > maxSsize/(1+1+8) {
		end = start + maxSsize/(1+1+8)
		end = min(end, objlen)
		slen = max(0, end-start)
	}

	ressize := 0
	for i := start; i < end; i++ {
		c := PyUnicode_READ_CHAR(asStr(obj), i)
		ressize += codec_handler_unicode_hex_width(c)
	}
	// orochi: the replacement is built in a []byte, then made a str
	// (PyUnicode_New(ressize, 127) and its data).
	if largeRefused(ts, ressize) {
		return NULL
	}
	outp := make([]byte, 0, ressize)
	for i := start; i < end; i++ {
		c := PyUnicode_READ_CHAR(asStr(obj), i)
		outp = codec_handler_write_unicode_hex(outp, c)
	}
	res := _PyUnicode_FromASCII(unsafe.String(unsafe.SliceData(outp), len(outp)))
	return PyTuple_Pack(res.value(), PyLong_FromSsize_t(end))
}

func _PyCodec_BackslashReplaceUnicodeDecodeError(ts *ThreadState, exc Value) Value {
	var obj Value
	var objlen, start, end, slen int
	if _PyUnicodeError_GetParams(ts, exc,
		&obj, &objlen,
		&start, &end, &slen, true) < 0 {
		return NULL
	}

	// orochi: the replacement is built in a []byte, then made a str
	// (PyUnicode_New(4 * slen, 127) and its data).
	if largeRefused(ts, 4*slen) {
		return NULL
	}
	outp := make([]byte, 0, 4*slen)
	p := PyBytes_AS_STRING(obj)
	for i := start; i < end; i++ {
		ch := p[i]
		outp = append(outp, '\\', 'x', Py_hexdigits[(ch>>4)&0xf], Py_hexdigits[ch&0xf])
	}
	res := _PyUnicode_FromASCII(unsafe.String(unsafe.SliceData(outp), len(outp)))
	return PyTuple_Pack(res.value(), PyLong_FromSsize_t(end))
}

func _PyCodec_BackslashReplaceUnicodeTranslateError(ts *ThreadState, exc Value) Value {
	// Same implementation as for UnicodeEncodeError objects.
	return _PyCodec_BackslashReplaceUnicodeEncodeError(ts, exc)
}

// PyCodec_BackslashReplaceErrors replaces the range of the Unicode error
// exc with backslashed escape sequences.
func PyCodec_BackslashReplaceErrors(ts *ThreadState, exc Value) Value {
	if _PyIsUnicodeEncodeError(exc) {
		return _PyCodec_BackslashReplaceUnicodeEncodeError(ts, exc)
	} else if _PyIsUnicodeDecodeError(exc) {
		return _PyCodec_BackslashReplaceUnicodeDecodeError(ts, exc)
	} else if _PyIsUnicodeTranslateError(exc) {
		return _PyCodec_BackslashReplaceUnicodeTranslateError(ts, exc)
	} else {
		wrong_exception_type(ts, exc)
		return NULL
	}
}

// --- handler: 'namereplace' -------------------------------------------------

// PyCodec_NameReplaceErrors replaces the range of the UnicodeEncodeError
// exc with \N{...} escape sequences, with the names of the unicodedata
// module (_PyUnicode_GetNameCAPI, which imports it).
func PyCodec_NameReplaceErrors(ts *ThreadState, exc Value) Value {
	if !_PyIsUnicodeEncodeError(exc) {
		wrong_exception_type(ts, exc)
		return NULL
	}

	ucnhash_capi := _PyUnicode_GetNameCAPI(ts)
	if ucnhash_capi == nil {
		return NULL
	}

	var obj Value
	var start, end int
	if _PyUnicodeError_GetParams(ts, exc,
		&obj, nil,
		&start, &end, nil, false) < 0 {
		return NULL
	}

	var buffer [256]byte /* NAME_MAXLEN in unicodename_db.h */
	imax, ressize := start, 0
	var replsize int
	for ; imax < end; imax++ {
		c := PyUnicode_READ_CHAR(asStr(obj), imax)
		if ucnhash_capi.getname(c, buffer[:], len(buffer), 1) != 0 {
			// If 'c' is recognized by getname(), the corresponding replacement
			// is '\\' + 'N' + '{' + NAME + '}', i.e. 1 + 1 + 1 + len(NAME) + 1
			// characters. Failures of getname() are ignored by the handler.
			replsize = 1 + 1 + 1 + bytes.IndexByte(buffer[:], 0) + 1 // strlen(buffer)
		} else {
			replsize = codec_handler_unicode_hex_width(c)
		}
		if ressize > maxSsize-replsize {
			break
		}
		ressize += replsize
	}

	// orochi: the replacement is built in a []byte, then made a str
	// (PyUnicode_New(ressize, 127) and its data).
	if largeRefused(ts, ressize) {
		return NULL
	}
	outp := make([]byte, 0, ressize)
	for i := start; i < imax; i++ {
		c := PyUnicode_READ_CHAR(asStr(obj), i)
		if ucnhash_capi.getname(c, buffer[:], len(buffer), 1) != 0 {
			outp = append(outp, '\\', 'N', '{')
			outp = append(outp, buffer[:bytes.IndexByte(buffer[:], 0)]...) // strcpy
			outp = append(outp, '}')
		} else {
			outp = codec_handler_write_unicode_hex(outp, c)
		}
	}

	res := _PyUnicode_FromASCII(unsafe.String(unsafe.SliceData(outp), len(outp)))
	restuple := PyTuple_Pack(res.value(), PyLong_FromSsize_t(imax))
	return restuple
}

const (
	ENC_UNKNOWN = -1
	ENC_UTF8    = 0
	ENC_UTF16BE = 1
	ENC_UTF16LE = 2
	ENC_UTF32BE = 3
	ENC_UTF32LE = 4
)

// get_standard_encoding_impl returns the ENC_ code of the encoding name
// encoding and stores the size of its code units in *bytelength.
// orochi: C's NUL checks are the length checks of the Go string, and
// WORDS_BIGENDIAN is PY_LITTLE_ENDIAN == 0 (longobject.go).
func get_standard_encoding_impl(encoding string, bytelength *int) int {
	at := func(i int) byte { // encoding[i], 0 past the end
		if i < len(encoding) {
			return encoding[i]
		}
		return 0
	}
	if Py_TOLOWER(at(0)) == 'u' &&
		Py_TOLOWER(at(1)) == 't' &&
		Py_TOLOWER(at(2)) == 'f' {
		encoding = encoding[3:]
		if at(0) == '-' || at(0) == '_' {
			encoding = encoding[1:]
		}
		if at(0) == '8' && at(1) == 0 {
			*bytelength = 3
			return ENC_UTF8
		} else if at(0) == '1' && at(1) == '6' {
			encoding = encoding[2:]
			*bytelength = 2
			if at(0) == 0 {
				if PY_LITTLE_ENDIAN == 0 { // WORDS_BIGENDIAN
					return ENC_UTF16BE
				}
				return ENC_UTF16LE
			}
			if at(0) == '-' || at(0) == '_' {
				encoding = encoding[1:]
			}
			if Py_TOLOWER(at(1)) == 'e' && at(2) == 0 {
				if Py_TOLOWER(at(0)) == 'b' {
					return ENC_UTF16BE
				}
				if Py_TOLOWER(at(0)) == 'l' {
					return ENC_UTF16LE
				}
			}
		} else if at(0) == '3' && at(1) == '2' {
			encoding = encoding[2:]
			*bytelength = 4
			if at(0) == 0 {
				if PY_LITTLE_ENDIAN == 0 { // WORDS_BIGENDIAN
					return ENC_UTF32BE
				}
				return ENC_UTF32LE
			}
			if at(0) == '-' || at(0) == '_' {
				encoding = encoding[1:]
			}
			if Py_TOLOWER(at(1)) == 'e' && at(2) == 0 {
				if Py_TOLOWER(at(0)) == 'b' {
					return ENC_UTF32BE
				}
				if Py_TOLOWER(at(0)) == 'l' {
					return ENC_UTF32LE
				}
			}
		}
	} else if cString(encoding) == "cp65001" { // strcmp(encoding, "cp65001") == 0
		*bytelength = 3
		return ENC_UTF8
	}
	return ENC_UNKNOWN
}

// get_standard_encoding stores the ENC_ code and the code unit size of the
// encoding name encoding, a str, in *code and *bytelength.
func get_standard_encoding(ts *ThreadState, encoding Value, code, bytelength *int) int {
	encoding_cstr, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(encoding)) // PyUnicode_AsUTF8
	if !ok {
		return -1
	}
	*code = get_standard_encoding_impl(encoding_cstr, bytelength)
	return 0
}

// --- handler: 'surrogatepass' -----------------------------------------------

func _PyCodec_SurrogatePassUnicodeEncodeError(ts *ThreadState, exc Value) Value {
	encoding := PyUnicodeEncodeError_GetEncoding(ts, exc)
	if encoding.IsNULL() {
		return NULL
	}
	var code, bytelength int
	rc := get_standard_encoding(ts, encoding, &code, &bytelength)
	if rc < 0 {
		return NULL
	}
	if code == ENC_UNKNOWN {
		goto bail
	}

	{
		var obj Value
		var objlen, start, end, slen int
		if _PyUnicodeError_GetParams(ts, exc,
			&obj, &objlen,
			&start, &end, &slen, false) < 0 {
			return NULL
		}

		if slen > maxSsize/bytelength {
			end = start + maxSsize/bytelength
			end = min(end, objlen)
			slen = max(0, end-start)
		}

		// orochi: the bytes are built in a []byte, then made a bytes
		// object (PyBytes_FromStringAndSize(NULL, bytelength * slen)).
		if largeRefused(ts, bytelength*slen) {
			return NULL
		}
		outp := make([]byte, 0, bytelength*slen)
		for i := start; i < end; i++ {
			ch := PyUnicode_READ_CHAR(asStr(obj), i)
			if !Py_UNICODE_IS_SURROGATE(ch) {
				/* Not a surrogate, fail with original exception */
				goto bail
			}
			switch code {
			case ENC_UTF8:
				outp = append(outp, byte(0xe0|(ch>>12)), byte(0x80|((ch>>6)&0x3f)), byte(0x80|(ch&0x3f)))
			case ENC_UTF16LE:
				outp = append(outp, byte(ch), byte(ch>>8))
			case ENC_UTF16BE:
				outp = append(outp, byte(ch>>8), byte(ch))
			case ENC_UTF32LE:
				outp = append(outp, byte(ch), byte(ch>>8), byte(ch>>16), byte(ch>>24))
			case ENC_UTF32BE:
				outp = append(outp, byte(ch>>24), byte(ch>>16), byte(ch>>8), byte(ch))
			}
		}

		restuple := PyTuple_Pack(bytesFromSlice(outp), PyLong_FromSsize_t(end))
		return restuple
	}

bail:
	PyErr_SetObject(ts, Py_TYPE(exc), exc) // PyExceptionInstance_Class(exc)
	return NULL
}

func _PyCodec_SurrogatePassUnicodeDecodeError(ts *ThreadState, exc Value) Value {
	var ch rune
	var start int
	var res Value
	encoding := PyUnicodeDecodeError_GetEncoding(ts, exc)
	if encoding.IsNULL() {
		return NULL
	}
	var code, bytelength int
	rc := get_standard_encoding(ts, encoding, &code, &bytelength)
	if rc < 0 {
		return NULL
	}
	if code == ENC_UNKNOWN {
		goto bail
	}

	{
		var obj Value
		var objlen, end, slen int
		if _PyUnicodeError_GetParams(ts, exc,
			&obj, &objlen,
			&start, &end, &slen, true) < 0 {
			return NULL
		}

		/* Try decoding a single surrogate character. If
		   there are more, let the codec call us again. */
		p := PyBytes_AS_STRING(obj)[start:]

		if objlen-start >= bytelength {
			switch code {
			case ENC_UTF8:
				if p[0]&0xf0 == 0xe0 &&
					p[1]&0xc0 == 0x80 &&
					p[2]&0xc0 == 0x80 {
					/* it's a three-byte code */
					ch = rune(p[0]&0x0f)<<12 +
						rune(p[1]&0x3f)<<6 +
						rune(p[2]&0x3f)
				}
			case ENC_UTF16LE:
				ch = rune(p[1])<<8 | rune(p[0])
			case ENC_UTF16BE:
				ch = rune(p[0])<<8 | rune(p[1])
			case ENC_UTF32LE:
				ch = rune(p[3])<<24 | rune(p[2])<<16 | rune(p[1])<<8 | rune(p[0])
			case ENC_UTF32BE:
				ch = rune(p[0])<<24 | rune(p[1])<<16 | rune(p[2])<<8 | rune(p[3])
			}
		}
	}
	if !Py_UNICODE_IS_SURROGATE(ch) {
		goto bail
	}

	res = PyUnicode_FromOrdinal(ts, ch)
	if res.IsNULL() {
		return NULL
	}
	return PyTuple_Pack(res, PyLong_FromSsize_t(start+bytelength))

bail:
	PyErr_SetObject(ts, Py_TYPE(exc), exc) // PyExceptionInstance_Class(exc)
	return NULL
}

// PyCodec_SurrogatePassErrors encodes surrogates to, or decodes them from,
// UTF-8, UTF-16 or UTF-32.
// This handler is declared static until someone demonstrates
// a need to call it directly.
func PyCodec_SurrogatePassErrors(ts *ThreadState, exc Value) Value {
	if _PyIsUnicodeEncodeError(exc) {
		return _PyCodec_SurrogatePassUnicodeEncodeError(ts, exc)
	} else if _PyIsUnicodeDecodeError(exc) {
		return _PyCodec_SurrogatePassUnicodeDecodeError(ts, exc)
	} else {
		wrong_exception_type(ts, exc)
		return NULL
	}
}

// --- handler: 'surrogateescape' ---------------------------------------------

func _PyCodec_SurrogateEscapeUnicodeEncodeError(ts *ThreadState, exc Value) Value {
	var obj Value
	var start, end, slen int
	if _PyUnicodeError_GetParams(ts, exc,
		&obj, nil,
		&start, &end, &slen, false) < 0 {
		return NULL
	}

	// orochi: the bytes are built in a []byte, then made a bytes object
	// (PyBytes_FromStringAndSize(NULL, slen)).
	if largeRefused(ts, slen) {
		return NULL
	}
	outp := make([]byte, 0, slen)
	for i := start; i < end; i++ {
		ch := PyUnicode_READ_CHAR(asStr(obj), i)
		if ch < 0xdc80 || ch > 0xdcff {
			/* Not a UTF-8b surrogate, fail with original exception. */
			PyErr_SetObject(ts, Py_TYPE(exc), exc) // PyExceptionInstance_Class(exc)
			return NULL
		}
		outp = append(outp, byte(ch-0xdc00))
	}

	return PyTuple_Pack(bytesFromSlice(outp), PyLong_FromSsize_t(end))
}

func _PyCodec_SurrogateEscapeUnicodeDecodeError(ts *ThreadState, exc Value) Value {
	var obj Value
	var start, end, slen int
	if _PyUnicodeError_GetParams(ts, exc,
		&obj, nil,
		&start, &end, &slen, true) < 0 {
		return NULL
	}

	var ch [4]uint16 /* decode up to 4 bad bytes. */
	consumed := 0
	p := PyBytes_AS_STRING(obj)
	for consumed < 4 && consumed < slen {
		/* Refuse to escape ASCII bytes. */
		if p[start+consumed] < 128 {
			break
		}
		ch[consumed] = 0xdc00 + uint16(p[start+consumed])
		consumed++
	}

	if consumed == 0 {
		/* Codec complained about ASCII byte. */
		PyErr_SetObject(ts, Py_TYPE(exc), exc) // PyExceptionInstance_Class(exc)
		return NULL
	}

	str := PyUnicode_FromKindAndData(ts, PyUnicode_2BYTE_KIND, ch[:consumed])
	if str.IsNULL() {
		return NULL
	}
	return PyTuple_Pack(str, PyLong_FromSsize_t(start+consumed))
}

// PyCodec_SurrogateEscapeErrors encodes the surrogates U+DC80 to U+DCFF to
// the bytes 0x80 to 0xFF, or decodes those bytes to them.
func PyCodec_SurrogateEscapeErrors(ts *ThreadState, exc Value) Value {
	if _PyIsUnicodeEncodeError(exc) {
		return _PyCodec_SurrogateEscapeUnicodeEncodeError(ts, exc)
	} else if _PyIsUnicodeDecodeError(exc) {
		return _PyCodec_SurrogateEscapeUnicodeDecodeError(ts, exc)
	} else {
		wrong_exception_type(ts, exc)
		return NULL
	}
}

// --- Codecs registry handlers -----------------------------------------------

func strict_errors(ts *ThreadState, _ Value, exc Value) Value {
	return PyCodec_StrictErrors(ts, exc)
}

func ignore_errors(ts *ThreadState, _ Value, exc Value) Value {
	return PyCodec_IgnoreErrors(ts, exc)
}

func replace_errors(ts *ThreadState, _ Value, exc Value) Value {
	return PyCodec_ReplaceErrors(ts, exc)
}

func xmlcharrefreplace_errors(ts *ThreadState, _ Value, exc Value) Value {
	return PyCodec_XMLCharRefReplaceErrors(ts, exc)
}

func backslashreplace_errors(ts *ThreadState, _ Value, exc Value) Value {
	return PyCodec_BackslashReplaceErrors(ts, exc)
}

func namereplace_errors(ts *ThreadState, _ Value, exc Value) Value {
	return PyCodec_NameReplaceErrors(ts, exc)
}

func surrogatepass_errors(ts *ThreadState, _ Value, exc Value) Value {
	return PyCodec_SurrogatePassErrors(ts, exc)
}

func surrogateescape_errors(ts *ThreadState, _ Value, exc Value) Value {
	return PyCodec_SurrogateEscapeErrors(ts, exc)
}

// codecs_builtin_error_methods is the static table of the built-in error
// handlers in _PyCodec_InitRegistry: their names and functions. orochi: a
// function of the package, which makes it for each interpreter, so that
// the package's variables are not initialized from the functions it
// lists, which would make an initialization cycle.
func codecs_builtin_error_methods() []struct {
	name string
	def  PyMethodDef
} {
	return []struct {
		name string
		def  PyMethodDef
	}{
		{
			"strict",
			PyMethodDef{
				MlName:  "strict_errors",
				MlMeth:  methO(strict_errors),
				MlFlags: METH_O,
				MlDoc: "Implements the 'strict' error handling, which " +
					"raises a UnicodeError on coding errors.",
			},
		},
		{
			"ignore",
			PyMethodDef{
				MlName:  "ignore_errors",
				MlMeth:  methO(ignore_errors),
				MlFlags: METH_O,
				MlDoc: "Implements the 'ignore' error handling, which " +
					"ignores malformed data and continues.",
			},
		},
		{
			"replace",
			PyMethodDef{
				MlName:  "replace_errors",
				MlMeth:  methO(replace_errors),
				MlFlags: METH_O,
				MlDoc: "Implements the 'replace' error handling, which " +
					"replaces malformed data with a replacement marker.",
			},
		},
		{
			"xmlcharrefreplace",
			PyMethodDef{
				MlName:  "xmlcharrefreplace_errors",
				MlMeth:  methO(xmlcharrefreplace_errors),
				MlFlags: METH_O,
				MlDoc: "Implements the 'xmlcharrefreplace' error handling, " +
					"which replaces an unencodable character with the " +
					"appropriate XML character reference.",
			},
		},
		{
			"backslashreplace",
			PyMethodDef{
				MlName:  "backslashreplace_errors",
				MlMeth:  methO(backslashreplace_errors),
				MlFlags: METH_O,
				MlDoc: "Implements the 'backslashreplace' error handling, " +
					"which replaces malformed data with a backslashed " +
					"escape sequence.",
			},
		},
		{
			"namereplace",
			PyMethodDef{
				MlName:  "namereplace_errors",
				MlMeth:  methO(namereplace_errors),
				MlFlags: METH_O,
				MlDoc: "Implements the 'namereplace' error handling, " +
					"which replaces an unencodable character with a " +
					"\\N{...} escape sequence.",
			},
		},
		{
			"surrogatepass",
			PyMethodDef{
				MlName:  "surrogatepass",
				MlMeth:  methO(surrogatepass_errors),
				MlFlags: METH_O,
			},
		},
		{
			"surrogateescape",
			PyMethodDef{
				MlName:  "surrogateescape",
				MlMeth:  methO(surrogateescape_errors),
				MlFlags: METH_O,
			},
		},
	}
}

// _PyCodec_InitRegistry initializes the codec state of the interpreter of
// ts, registering the built-in error handlers, then imports encodings,
// which registers the first codec search function. It must be called
// before any other PyCodec-related functions, and while only one thread is
// active. orochi: C takes the interpreter; the steps before the import
// are codecs_make_state, which codecs_lazy_init shares.
func _PyCodec_InitRegistry(ts *ThreadState) PyStatus {
	interp := ts.interp

	status := codecs_make_state(ts)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	interp.codecs.initialized = 1

	// Importing `encodings' will call back into this module to register codec
	// search functions, so this is done after everything else is initialized.
	mod := PyImport_ImportModule(ts, "encodings")
	if mod.IsNULL() {
		return PyStatus_Error("Failed to import encodings module")
	}
	interp.codecs.encodings_imported = 1

	return PyStatus_Ok()
}

// codecs_make_state makes the codec state of the interpreter of ts with
// the built-in error handlers: the steps of _PyCodec_InitRegistry before
// it sets initialized.
func codecs_make_state(ts *ThreadState) PyStatus {
	interp := ts.interp
	methods := codecs_builtin_error_methods()
	// ensure that the built-in error handlers' names are kept in sync
	// (assert: len(methods) == len(codecs_builtin_error_handlers))

	interp.codecs.search_path = PyList_New(0).value()
	interp.codecs.search_cache = PyDict_New()
	interp.codecs.error_registry = PyDict_New()
	for i := range methods {
		func_ := PyCFunction_NewEx(&methods[i].def, NULL, NULL)
		if func_.IsNULL() {
			return PyStatus_NoMemory()
		}

		res := PyDict_SetItemString(ts, interp.codecs.error_registry,
			methods[i].name, func_)
		if res < 0 {
			return PyStatus_Error("Failed to insert into codec error registry")
		}
	}
	return PyStatus_Ok()
}

// codecs_lazy_init makes the codec state of the interpreter of ts, if
// nothing has, as _PyCodec_InitRegistry does but without importing
// encodings (see the top of the file). It returns -1 with an exception
// set on error.
func codecs_lazy_init(ts *ThreadState) int {
	interp := ts.interp
	if interp.codecs.initialized != 0 {
		return 0
	}
	status := codecs_make_state(ts)
	if _PyStatus_EXCEPTION(status) {
		if PyErr_Occurred(ts) == nil {
			PyErr_SetString(ts, PyExc_SystemError, status.ErrMsg)
		}
		return -1
	}
	interp.codecs.initialized = 1
	return 0
}

// _PyCodec_Fini finalizes the codec state of interp. No PyCodec-related
// functions other than PyCodec_Unregister() may be called after this.
func _PyCodec_Fini(interp *Interpreter) {
	interp.codecs.search_path = NULL    // Py_CLEAR
	interp.codecs.search_cache = NULL   // Py_CLEAR
	interp.codecs.error_registry = NULL // Py_CLEAR
	interp.codecs.initialized = 0
	interp.codecs.encodings_imported = 0
}
