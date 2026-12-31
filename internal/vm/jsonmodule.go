// Translates Modules/_json.c of CPython 3.15.3: the built-in module _json,
// the accelerator of the json package: scanstring (json.decoder's
// c_scanstring), encode_basestring and encode_basestring_ascii
// (json.encoder's c_encode_basestring and c_encode_basestring_ascii), and
// the types _json.Scanner (make_scanner, json.scanner's c_make_scanner)
// and _json.Encoder (make_encoder, json.encoder's c_make_encoder). _json.c
// has an Argument Clinic file (Modules/clinic/_json.c.h) for scanstring,
// encode_basestring_ascii and encode_basestring in 3.15.3; the other
// functions and the types parse their arguments with PyArg_ParseTuple and
// PyArg_ParseTupleAndKeywords.
//
// orochi: how this differs from CPython:
//   - The types of the module are heap types per module object, made with
//     PyType_FromModuleAndSpec from their specs, as in CPython, which makes
//     them with PyType_FromSpec: Python code can set their attributes.
//   - encoder_new compares the C function of a builtin function encoder
//     (PyCFunction_GetFunction) with py_encode_basestring_ascii and
//     py_encode_basestring to find its fast_encode. Go functions cannot be
//     compared, so it compares the PyMethodDef of the builtin function with
//     the two entries of speedups_methods that hold them, which every
//     _json.encode_basestring_ascii and _json.encode_basestring points to
//     (PyModule_FromDef keeps a pointer to the entry) and which are the
//     only PyMethodDefs of those functions.
//   - The characters of a subclass of str are read directly by
//     write_escaped_ascii, write_escaped_unicode, ascii_escape_unicode and
//     escape_unicode, as in C: no Python code is called for them.
//   - PyLong_FromVoidPtr(obj), the key of obj in markers, is
//     builtin_id_of(obj), the id() of obj, which is its address in orochi
//     as in CPython (see bltinmodule.go).
//   - The containers that an encoder is writing are in an array (jsonActive)
//     and come into markers only where something can see that.
//   - Most numbers and keys are written straight into the writer
//     (jsonWriteInt, jsonWriteFloat, jsonWritePlainKey), and most numbers read
//     without a call of float or int (jsonShortInt, jsonShortFloat).
//   - raise_errmsg calls JSONDecodeError with the three objects that
//     PyObject_CallFunction's format "zOn" makes (PyObject_CallFunctionObjArgs).
//     PyErr_SetObject takes the exception as a *TypeObject in orochi, so
//     raise_errmsg raises _PyErr_SetObject's SystemError itself for a
//     JSONDecodeError that is not a type (as _PyErr_SetNoneValue does in
//     ceval_gil.go).
//   - _Py_EnterRecursiveCall counts calls (ceval.go), where CPython
//     measures the C stack: a document or an object nested too deep raises
//     RecursionError at another depth, with the message "maximum recursion
//     depth exceeded while decoding a JSON array from a unicode string"
//     where CPython says "Stack overflow (used N kB) while decoding a JSON
//     array from a unicode string".
//   - The code units of a str are read from its Go string (PyUnicode_READ),
//     in the scanner from the slice of them, with one instance of its functions
//     for each kind of str, and a new str is filled through the slice of its
//     code units. The macro ENCODE_OUTPUT of escape_unicode, which C expands
//     once per kind of the output, is a generic function, and the macros S_CHAR
//     and IS_WHITESPACE are functions. C's output[chars++] = c is a call of a
//     closure (put) that stores c and increments chars.
//   - PySequence_Fast_GET_SIZE and PySequence_Fast_GET_ITEM are len() and
//     an index of PySequence_Fast_ITEMS, which encoder_listencode_list
//     reads again on each iteration, as C reads the size again.
//     PyUnicodeWriter_WriteASCII takes no length.
//   - Reference counting, GC traversal and clearing, and the deallocators
//     (scanner_dealloc, scanner_traverse, scanner_clear, encoder_dealloc,
//     encoder_traverse, encoder_clear) disappear, and so do the forward
//     declarations, the Py_DEBUG checks (_PyUnicode_CheckConsistency) and
//     the asserts. type->tp_alloc in scanner_new and encoder_new is
//     PyType_GenericAlloc, the types' Py_tp_alloc slot.
//   - scanner_members and module_doc are json_scanner_members and
//     json_module_doc (C's names in their doc comments): sre.go has a
//     scanner_members and timemodule.go a module_doc, and the package is
//     one namespace. The tp_call functions scanner_call and encoder_call
//     take a tuple and a dict; the TpCall slots are scanner_tp_call and
//     encoder_tp_call, which call them as _PyObject_MakeTpCall does
//     (callTupleDict).
package vm

import (
	"bytes"
	"math"
	"slices"
	"strconv"
	"sync"
	"unsafe"
)

/* JSON accelerator C extensor: _json module.
 *
 * It is built as a built-in module (Py_BUILD_CORE_BUILTIN define) on Windows
 * and as an extension module (Py_BUILD_CORE_MODULE define) on other
 * platforms. */

// PyScannerObject is a JSON scanner (_json.Scanner, json.scanner's
// c_make_scanner).
type PyScannerObject struct {
	Object
	strict            int8 // signed char
	object_hook       Value
	object_pairs_hook Value
	array_hook        Value
	parse_float       Value
	parse_int         Value
	parse_constant    Value
}

// PyScannerObject_CAST is C's macro.
func PyScannerObject_CAST(op Value) *PyScannerObject { return cast[PyScannerObject](op.O) }

// jsonCharBoolMember is a read-only Py_T_BOOL member of a char field of T,
// which PyMember_GetOne reads as PyBool_FromLong(*(char*)addr).
func jsonCharBoolMember[T any](name string, field func(*T) *int8, doc string) PyMemberDef {
	return readonlyMember(PyMemberDef{
		Name: name,
		Get: func(ts *ThreadState, obj Value) Value {
			return PyBool_FromLong(*field(cast[T](obj.O)) != 0)
		},
		Doc: doc,
	})
}

// json_scanner_members is C's scanner_members (orochi: see the header).
var json_scanner_members = []PyMemberDef{
	jsonCharBoolMember("strict", func(s *PyScannerObject) *int8 { return &s.strict }, "strict"),
	readonlyMember(objectMember("object_hook", func(s *PyScannerObject) *Value { return &s.object_hook }, "object_hook")),
	readonlyMember(objectMember("object_pairs_hook", func(s *PyScannerObject) *Value { return &s.object_pairs_hook }, "")),
	readonlyMember(objectMember("array_hook", func(s *PyScannerObject) *Value { return &s.array_hook }, "")),
	readonlyMember(objectMember("parse_float", func(s *PyScannerObject) *Value { return &s.parse_float }, "parse_float")),
	readonlyMember(objectMember("parse_int", func(s *PyScannerObject) *Value { return &s.parse_int }, "parse_int")),
	readonlyMember(objectMember("parse_constant", func(s *PyScannerObject) *Value { return &s.parse_constant }, "parse_constant")),
}

// PyEncoderObject is a JSON encoder (_json.Encoder, json.encoder's
// c_make_encoder).
type PyEncoderObject struct {
	Object
	markers        Value
	defaultfn      Value
	encoder        Value
	indent         Value
	key_separator  Value
	item_separator Value
	sort_keys      int8 // char
	skipkeys       int8 // char
	allow_nan      int
	fast_encode    func(ts *ThreadState, writer *PyUnicodeWriter, pystr Value) int // see the header
}

// PyEncoderObject_CAST is C's macro.
func PyEncoderObject_CAST(op Value) *PyEncoderObject { return cast[PyEncoderObject](op.O) }

// encoder_members are the members of _json.Encoder.
var encoder_members = []PyMemberDef{
	readonlyMember(objectMember("markers", func(s *PyEncoderObject) *Value { return &s.markers }, "markers")),
	readonlyMember(objectMember("default", func(s *PyEncoderObject) *Value { return &s.defaultfn }, "default")),
	readonlyMember(objectMember("encoder", func(s *PyEncoderObject) *Value { return &s.encoder }, "encoder")),
	readonlyMember(objectMember("indent", func(s *PyEncoderObject) *Value { return &s.indent }, "indent")),
	readonlyMember(objectMember("key_separator", func(s *PyEncoderObject) *Value { return &s.key_separator }, "key_separator")),
	readonlyMember(objectMember("item_separator", func(s *PyEncoderObject) *Value { return &s.item_separator }, "item_separator")),
	jsonCharBoolMember("sort_keys", func(s *PyEncoderObject) *int8 { return &s.sort_keys }, "sort_keys"),
	jsonCharBoolMember("skipkeys", func(s *PyEncoderObject) *int8 { return &s.skipkeys }, "skipkeys"),
}

// S_CHAR reports whether ascii_escape_unicode writes c as it is.
func S_CHAR(c rune) bool { return c >= ' ' && c <= '~' && c != '\\' && c != '"' }

// IS_WHITESPACE reports whether c is whitespace in JSON.
func IS_WHITESPACE(c rune) bool { return (c == ' ') || (c == '\t') || (c == '\n') || (c == '\r') }

// jsonPlainRun returns the index of the first of the 1-byte characters of
// input, from i on in steps of eight, where the next eight are not all
// ASCII characters that a JSON string has as they are.
//
// orochi: it is S_CHAR for eight characters at once, which the loops below
// use to skip or copy a run of them.
func jsonPlainRun(input string, i int) int {
	for ; i+8 <= len(input) && jsonPlainWord(jsonWord(input, i)); i += 8 {
	}
	return i
}

// jsonWord returns the eight characters at input[i:].
func jsonWord(input string, i int) uint64 {
	return *(*uint64)(unsafe.Add(unsafe.Pointer(unsafe.StringData(input)), i))
}

// jsonPlainWord reports whether S_CHAR is true for each of the characters of w.
func jsonPlainWord(w uint64) bool {
	const ones = 0x0101010101010101
	// The top bit of a byte of these is set for a character over 127,
	// below ' ', '"', '\\' and 127, and in no other case for the lowest
	// of them.
	return (w|(w-' '*ones)|((w^'"'*ones)-ones)|((w^'\\'*ones)-ones)|(w+ones))&(0x80*ones) == 0
}

// jsonPlain reports whether S_CHAR is true for all the one-byte characters of
// input: it looks at words that may overlap instead of the last characters one
// by one.
func jsonPlain(input string) bool {
	n := len(input)
	if n >= 8 {
		for i := 0; i < n-8; i += 8 {
			if !jsonPlainWord(jsonWord(input, i)) {
				return false
			}
		}
		return jsonPlainWord(jsonWord(input, n-8))
	}
	if n >= 4 {
		p := unsafe.Pointer(unsafe.StringData(input))
		return jsonPlainWord(uint64(*(*uint32)(p)) | uint64(*(*uint32)(unsafe.Add(p, n-4)))<<32)
	}
	for i := 0; i < n; i++ {
		if !S_CHAR(rune(input[i])) {
			return false
		}
	}
	return true
}

// jsonQuotable reports whether the JSON string of the code units input, of kind kind,
// has all of them as they are when it may have characters that are not ASCII: none
// is below ' ', '"' or '\\'. Like jsonPlain it looks at words that may overlap.
func jsonQuotable(input string, kind int) bool {
	ones, high := uint64(0x0101010101010101), uint64(0x8080808080808080)
	switch kind {
	case PyUnicode_2BYTE_KIND:
		ones, high = 0x0001000100010001, 0x8000800080008000
	case PyUnicode_4BYTE_KIND:
		ones, high = 0x0000000100000001, 0x8000000080000000
	}
	word := func(w uint64) bool {
		quote, backslash := w^'"'*ones, w^'\\'*ones
		// The top bit of a unit of these is set for a unit that is below the
		// one subtracted, and in no other case for the lowest of them.
		return ((w-' '*ones)&^w|(quote-ones)&^quote|(backslash-ones)&^backslash)&high == 0
	}
	n := len(input)
	if n < 8 {
		var w uint64
		for i := 0; i < 8; i += kind {
			from := min(i, n-kind)
			switch kind {
			case PyUnicode_1BYTE_KIND:
				w |= uint64(input[from]) << (8 * i)
			case PyUnicode_2BYTE_KIND:
				w |= uint64(*(*uint16)(unsafe.Add(unsafe.Pointer(unsafe.StringData(input)), from))) << (8 * i)
			default:
				w |= uint64(*(*uint32)(unsafe.Add(unsafe.Pointer(unsafe.StringData(input)), from))) << (8 * i)
			}
		}
		return word(w)
	}
	for i := 0; i < n-8; i += 8 {
		if !word(jsonWord(input, i)) {
			return false
		}
	}
	return word(jsonWord(input, n-8))
}

// ascii_escape_unichar writes the escape of c into output from chars on and
// returns the index after it.
func ascii_escape_unichar(c rune, output []byte, chars int) int {
	/* Escape unicode code point c to ASCII escape sequences
	   in char *output. output must have at least 12 bytes unused to
	   accommodate an escaped surrogate pair "\uXXXX\uXXXX" */
	put := func(b byte) { // output[chars++] = b
		output[chars] = b
		chars++
	}
	put('\\')
	switch c {
	case '\\':
		put(byte(c))
	case '"':
		put(byte(c))
	case '\b':
		put('b')
	case '\f':
		put('f')
	case '\n':
		put('n')
	case '\r':
		put('r')
	case '\t':
		put('t')
	default:
		if c >= 0x10000 {
			/* UTF-16 surrogate pair */
			v := Py_UNICODE_HIGH_SURROGATE(c)
			put('u')
			put(Py_hexdigits[(v>>12)&0xf])
			put(Py_hexdigits[(v>>8)&0xf])
			put(Py_hexdigits[(v>>4)&0xf])
			put(Py_hexdigits[(v)&0xf])
			c = Py_UNICODE_LOW_SURROGATE(c)
			put('\\')
		}
		put('u')
		put(Py_hexdigits[(c>>12)&0xf])
		put(Py_hexdigits[(c>>8)&0xf])
		put(Py_hexdigits[(c>>4)&0xf])
		put(Py_hexdigits[(c)&0xf])
	}
	return chars
}

// ascii_escape_size returns the length of the ASCII-only JSON string of
// the input_chars code points of input, of kind kind, in double quotes, or
// -1 with an exception set.
func ascii_escape_size(ts *ThreadState, input string, kind int, input_chars int) int {
	var i int
	var output_size int

	/* Compute the output size */
	for i, output_size = 0, 2; i < input_chars; i++ {
		if kind == PyUnicode_1BYTE_KIND && i&7 == 0 {
			run := jsonPlainRun(input, i)
			output_size += run - i
			i = run
			if i == input_chars {
				break
			}
		}
		c := PyUnicode_READ(kind, input, i)
		var d int
		if S_CHAR(c) {
			d = 1
		} else {
			switch c {
			case '\\', '"', '\b', '\f',
				'\n', '\r', '\t':
				d = 2
			default:
				if c >= 0x10000 {
					d = 12
				} else {
					d = 6
				}
			}
		}
		if output_size > maxSsize-d {
			PyErr_SetString(ts, PyExc_OverflowError, "string is too long to escape")
			return -1
		}
		output_size += d
	}

	return output_size
}

// ascii_escape_unicode_and_size returns the ASCII-only JSON string, of
// length output_size, of the input_chars code points of input, of kind
// kind.
func ascii_escape_unicode_and_size(ts *ThreadState, input string, kind int, input_chars int, output_size int) Value {
	rval := PyUnicode_New(ts, output_size, 127)
	if rval == nil {
		return NULL
	}
	ascii_escape_into(PyUnicode_1BYTE_DATA(rval), input, kind, input_chars)
	return rval.value()
}

// ascii_escape_into writes the string that ascii_escape_unicode_and_size returns
// into output, which has its length.
func ascii_escape_into(output []byte, input string, kind int, input_chars int) {
	var i int
	var chars int

	output[chars] = '"'
	chars++
	for i = 0; i < input_chars; i++ {
		if kind == PyUnicode_1BYTE_KIND && i&7 == 0 {
			run := jsonPlainRun(input, i)
			chars += copy(output[chars:], input[i:run])
			i = run
			if i == input_chars {
				break
			}
		}
		c := PyUnicode_READ(kind, input, i)
		if S_CHAR(c) {
			output[chars] = byte(c)
			chars++
		} else {
			chars = ascii_escape_unichar(c, output, chars)
		}
	}
	output[chars] = '"'
}

// ascii_escape_unicode returns the ASCII-only JSON string of the str
// pystr, in double quotes.
func ascii_escape_unicode(ts *ThreadState, pystr Value) Value {
	/* Take a PyUnicode pystr and return a new ASCII-only escaped PyUnicode */
	input_chars := PyUnicode_GET_LENGTH(asStr(pystr))
	input := asStr(pystr).data // PyUnicode_DATA(pystr)
	kind := PyUnicode_KIND(asStr(pystr))

	output_size := ascii_escape_size(ts, input, kind, input_chars)
	if output_size < 0 {
		return NULL
	}

	return ascii_escape_unicode_and_size(ts, input, kind, input_chars, output_size)
}

// write_quoted_ascii writes the ASCII characters input in double quotes.
// orochi: C writes the quotes and the characters with three calls, which look
// for room three times.
func write_quoted_ascii(ts *ThreadState, writer *PyUnicodeWriter, input string) int {
	if _PyUnicodeWriter_Prepare(ts, writer, len(input)+2, 127) < 0 {
		return -1
	}
	if writer.kind == PyUnicode_1BYTE_KIND {
		out := writer.data[writer.pos : writer.pos+len(input)+2]
		out[0] = '"'
		copy(out[1:], input)
		out[len(input)+1] = '"'
		writer.pos += len(input) + 2
		return 0
	}
	if PyUnicodeWriter_WriteChar(ts, writer, '"') < 0 || PyUnicodeWriter_WriteASCII(ts, writer, input) < 0 {
		return -1
	}
	return PyUnicodeWriter_WriteChar(ts, writer, '"')
}

// write_escaped_ascii writes the ASCII-only JSON string of the str pystr,
// in double quotes, to writer (the fast_encode of
// _json.encode_basestring_ascii; see the header).
func write_escaped_ascii(ts *ThreadState, writer *PyUnicodeWriter, pystr Value) int {
	var input_chars int
	var input string
	var kind int

	input_chars = PyUnicode_GET_LENGTH(asStr(pystr))
	input = asStr(pystr).data // PyUnicode_DATA(pystr)
	kind = PyUnicode_KIND(asStr(pystr))
	if asStr(pystr).ascii && jsonPlain(input) {
		return write_quoted_ascii(ts, writer, input)
	}

	output_size := ascii_escape_size(ts, input, kind, input_chars)
	if output_size < 0 {
		return -1
	}

	if output_size == input_chars+2 {
		/* No need to escape anything */
		// assert(PyUnicode_IS_ASCII(pystr))
		return write_quoted_ascii(ts, writer, input)
	}

	if _PyUnicodeWriter_Prepare(ts, writer, output_size, 127) < 0 {
		return -1
	}
	if writer.kind == PyUnicode_1BYTE_KIND {
		ascii_escape_into(writer.data[writer.pos:writer.pos+output_size], input, kind, input_chars)
		writer.pos += output_size
		return 0
	}
	rval := ascii_escape_unicode_and_size(ts, input, kind, input_chars, output_size)
	if rval.IsNULL() {
		return -1
	}

	return _steal_accumulate(ts, writer, rval)
}

// escape_size returns the length of the JSON string of the input_chars
// code points of input, of kind kind, in double quotes, or -1 with an
// exception set.
func escape_size(ts *ThreadState, input string, kind int, input_chars int) int {
	switch kind {
	case PyUnicode_1BYTE_KIND:
		return escape_size_ucs(ts, input, ucsSlice[uint8](input))
	case PyUnicode_2BYTE_KIND:
		return escape_size_ucs(ts, input, ucsSlice[uint16](input))
	}
	return escape_size_ucs(ts, input, ucsSlice[uint32](input))
}

// escape_size_ucs is escape_size for the code units chars of input.
func escape_size_ucs[T ucs](ts *ThreadState, input string, chars []T) int {
	var i int
	var output_size int

	/* Compute the output size */
	for i, output_size = 0, 2; i < len(chars); i++ {
		if unsafe.Sizeof(chars[0]) == 1 && i&7 == 0 {
			run := jsonPlainRun(input, i)
			output_size += run - i
			i = run
			if i == len(chars) {
				break
			}
		}
		c := rune(chars[i])
		d := 1
		if c <= '\\' {
			switch c {
			case '\\', '"', '\b', '\f',
				'\n', '\r', '\t':
				d = 2
			default:
				if c <= 0x1f {
					d = 6
				}
			}
		}
		if output_size > maxSsize-d {
			PyErr_SetString(ts, PyExc_OverflowError, "string is too long to escape")
			return -1
		}
		output_size += d
	}

	return output_size
}

// escape_unicode_and_size returns the JSON string, of length output_size,
// of the input_chars code points of input, of kind kind, whose largest
// code point is at most maxchar.
func escape_unicode_and_size(ts *ThreadState, input string, kind int, maxchar rune, input_chars int, output_size int) Value {
	var rval *StrObject

	rval = PyUnicode_New(ts, output_size, maxchar)
	if rval == nil {
		return NULL
	}

	kind = PyUnicode_KIND(rval)

	if kind == PyUnicode_1BYTE_KIND {
		output := PyUnicode_1BYTE_DATA(rval)
		ENCODE_OUTPUT(output, input)
	} else if kind == PyUnicode_2BYTE_KIND {
		output := PyUnicode_2BYTE_DATA(rval)
		ENCODE_OUTPUT(output, input)
	} else {
		output := PyUnicode_4BYTE_DATA(rval)
		ENCODE_OUTPUT(output, input)
	}

	return rval.value()
}

// escape_unicode returns the JSON string of the str pystr, in double
// quotes, with the characters that need no escape as they are.
func escape_unicode(ts *ThreadState, pystr Value) Value {
	/* Take a PyUnicode pystr and return a new escaped PyUnicode */
	input_chars := PyUnicode_GET_LENGTH(asStr(pystr))
	input := asStr(pystr).data // PyUnicode_DATA(pystr)
	kind := PyUnicode_KIND(asStr(pystr))
	maxchar := PyUnicode_MAX_CHAR_VALUE(asStr(pystr))

	output_size := escape_size(ts, input, kind, input_chars)
	if output_size < 0 {
		return NULL
	}

	return escape_unicode_and_size(ts, input, kind, maxchar, input_chars, output_size)
}

// write_escaped_unicode writes the JSON string of the str pystr, in double
// quotes, to writer (the fast_encode of _json.encode_basestring; see the
// header).
func write_escaped_unicode(ts *ThreadState, writer *PyUnicodeWriter, pystr Value) int {
	input_chars := PyUnicode_GET_LENGTH(asStr(pystr))
	input := asStr(pystr).data // PyUnicode_DATA(pystr)
	kind := PyUnicode_KIND(asStr(pystr))
	maxchar := PyUnicode_MAX_CHAR_VALUE(asStr(pystr))
	if asStr(pystr).ascii && jsonPlain(input) {
		return write_quoted_ascii(ts, writer, input)
	}

	output_size := input_chars + 2
	if asStr(pystr).ascii || !jsonQuotable(input, kind) { // an ASCII str is not jsonPlain here
		output_size = escape_size(ts, input, kind, input_chars)
	}
	if output_size < 0 {
		return -1
	}

	if output_size == input_chars+2 {
		/* No need to escape anything */
		if PyUnicode_IS_ASCII(asStr(pystr)) {
			return write_quoted_ascii(ts, writer, input)
		}
		// orochi: room for all at once.
		if _PyUnicodeWriter_Prepare(ts, writer, output_size, maxchar) < 0 {
			return -1
		}
		if PyUnicodeWriter_WriteChar(ts, writer, '"') < 0 {
			return -1
		}
		// gh-148241: Avoid PyUnicodeWriter_WriteStr() which calls str(obj)
		// on str subclasses
		if _PyUnicodeWriter_WriteStr(ts, writer, asStr(pystr)) < 0 {
			return -1
		}
		return PyUnicodeWriter_WriteChar(ts, writer, '"')
	}

	rval := escape_unicode_and_size(ts, input, kind, maxchar, input_chars, output_size)
	if rval.IsNULL() {
		return -1
	}

	return _steal_accumulate(ts, writer, rval)
}

// ENCODE_OUTPUT is the macro of escape_unicode: it writes the JSON string
// of the code points of input, which has the kind of output, into output.
func ENCODE_OUTPUT[T ucs](output []T, input string) {
	var chars int
	in := ucsSlice[T](input)
	if len(output) == len(in)+2 {
		// orochi: no character needs an escape.
		output[0] = '"'
		copy(output[1:], in)
		output[len(in)+1] = '"'
		return
	}
	put := func(c rune) { // output[chars++] = c
		output[chars] = T(c)
		chars++
	}
	chars = 0
	put('"')
	for _, u := range in {
		c := rune(u)
		if c > '\\' {
			output[chars] = u
			chars++
			continue
		}
		switch c {
		case '\\':
			put('\\')
			put(c)
		case '"':
			put('\\')
			put(c)
		case '\b':
			put('\\')
			put('b')
		case '\f':
			put('\\')
			put('f')
		case '\n':
			put('\\')
			put('n')
		case '\r':
			put('\\')
			put('r')
		case '\t':
			put('\\')
			put('t')
		default:
			if c <= 0x1f {
				put('\\')
				put('u')
				put('0')
				put('0')
				put(rune(Py_hexdigits[(c>>4)&0xf]))
				put(rune(Py_hexdigits[(c)&0xf]))
			} else {
				put(c)
			}
		}
	}
	put('"')
}

// raise_errmsg raises json.decoder.JSONDecodeError(msg, s, end), or the
// error of importing it.
func raise_errmsg(ts *ThreadState, msg string, s Value, end int) {
	/* Use JSONDecodeError exception to raise a nice looking ValueError subclass */
	// _Py_DECLARE_STR(json_decoder, "json.decoder");
	JSONDecodeError := PyImport_ImportModuleAttr(ts, PyUnicode_FromString("json.decoder"), _Py_ID.JSONDecodeError.value())
	if JSONDecodeError.IsNULL() {
		return
	}

	var exc Value
	// orochi: PyObject_CallFunction(JSONDecodeError, "zOn", msg, s, end).
	exc = PyObject_CallFunctionObjArgs(ts, JSONDecodeError, PyUnicode_FromString(msg), s, PyLong_FromSsize_t(end))
	if !exc.IsNULL() {
		// orochi: PyErr_SetObject(JSONDecodeError, exc), whose exception
		// is a *TypeObject here (see the header).
		if PyType_Check(JSONDecodeError) {
			PyErr_SetObject(ts, asType(JSONDecodeError), exc)
		} else {
			PyErr_Format(ts, PyExc_SystemError,
				"_PyErr_SetObject: exception %R is not a BaseException subclass", JSONDecodeError)
		}
	}
}

// raise_stop_iteration raises StopIteration(idx).
func raise_stop_iteration(ts *ThreadState, idx int) {
	value := PyLong_FromSsize_t(idx)
	if !value.IsNULL() {
		PyErr_SetObject(ts, PyExc_StopIteration, value)
	}
}

// _build_rval_index_tuple returns (rval, idx), or NULL when rval is NULL.
func _build_rval_index_tuple(rval Value, idx int) Value {
	/* return (rval, idx) tuple, stealing reference to rval */
	var tpl *TupleObject
	var pyidx Value
	/*
	   steal a reference to rval, returns (rval, idx)
	*/
	if rval.IsNULL() {
		return NULL
	}
	pyidx = PyLong_FromSsize_t(idx)
	if pyidx.IsNULL() {
		return NULL
	}
	tpl = PyTuple_New(2)
	if tpl == nil {
		return NULL
	}
	PyTuple_SET_ITEM(tpl, 0, rval)
	PyTuple_SET_ITEM(tpl, 1, pyidx)
	return tpl.value()
}

// _PyUnicodeWriter_IsEmpty reports whether nothing was written to writer.
func _PyUnicodeWriter_IsEmpty(writer *PyUnicodeWriter) bool {
	return (writer.pos == 0)
}

// jsonPostIncrement is C's (*p)++: it returns *p and increments it.
func jsonPostIncrement(p *int) int {
	v := *p
	*p++
	return v
}

// scanstring_chunk is the loop of scanstring_unicode that finds the end
// of the string or the next escape in data, the code units of the string,
// from end on. It returns where it stopped, the character it read last (0
// if none, as C's d), and whether it stopped at a control character that
// strict forbids. orochi: C reads the characters with PyUnicode_READ, whose
// switch on the kind a C compiler moves out of the loop, as the kind does
// not change in it; the function has an instantiation for each kind, which
// scanstring_unicode chooses.
func scanstring_chunk[T ucs](data []T, end int, strict int) (next int, d rune, ctrl bool) {
	next = end
	if len(data)-end >= 16 {
		if chars, ok := any(data).([]uint8); ok {
			// orochi: eight characters at once (jsonPlainRun). Where the
			// run ends at the end of data, C has read the last character.
			if next = jsonPlainRun(unsafe.String(&chars[0], len(chars)), end); next == len(data) {
				return next, rune(data[next-1]), false
			}
		}
	}
	for ; next < len(data); next++ {
		d = rune(data[next])
		if d == '"' || d == '\\' {
			break
		}
		if d <= 0x1f && strict != 0 {
			return next, d, true
		}
	}
	return next, d, false
}

// scanstring_unicode returns the JSON string of the str pystr whose
// opening quote is at end-1, and sets *next_end_ptr to the index after its
// closing quote (-1 on error).
func scanstring_unicode(ts *ThreadState, pystr Value, end int, strict int, next_end_ptr *int) Value {
	/* Read the JSON string from PyUnicode pystr.
	   end is the index of the first character after the quote.
	   if strict is zero then literal control characters are allowed
	   *next_end_ptr is a return-by-reference index of the character
	       after the end quote

	   Return value is a new PyUnicode
	*/
	var rval Value
	var len int
	begin := end - 1
	var next int /* = begin */
	var buf string
	var kind int
	var writer *PyUnicodeWriter

	// orochi: a string of one-byte characters without an escape is cut out of
	// pystr before there is a writer, which would be an allocation for each.
	if doc := asStr(pystr); doc.kind == PyUnicode_1BYTE_KIND && uint(end) <= uint(PyUnicode_GET_LENGTH(doc)) {
		if stop, d, ctrl := scanstring_chunk(PyUnicode_1BYTE_DATA(doc), end, strict); d == '"' && !ctrl {
			*next_end_ptr = stop + 1
			if stop-end <= strInlineMost {
				return newStrPiece(doc.data[end:stop], doc.ascii).value()
			}
			ret := PyUnicode_Substring(doc, end, stop)
			if ret == nil {
				goto bail
			}
			return ret.value()
		}
	}

	writer = PyUnicodeWriter_Create(ts, 0)
	if writer == nil {
		goto bail
	}

	len = PyUnicode_GET_LENGTH(asStr(pystr))
	buf = asStr(pystr).data // PyUnicode_DATA(pystr)
	kind = PyUnicode_KIND(asStr(pystr))

	if end < 0 || len < end {
		PyErr_SetString(ts, PyExc_ValueError, "end is out of bounds")
		goto bail
	}
	for {
		/* Find the end of the string or the next escape */
		var c rune
		{
			// Use tight scope variable to help register allocation.
			var d rune = 0
			// orochi: the loop is scanstring_chunk, one instantiation
			// per kind (see there).
			var ctrl bool
			switch kind {
			case PyUnicode_1BYTE_KIND:
				next, d, ctrl = scanstring_chunk(PyUnicode_1BYTE_DATA(asStr(pystr)), end, strict)
			case PyUnicode_2BYTE_KIND:
				next, d, ctrl = scanstring_chunk(PyUnicode_2BYTE_DATA(asStr(pystr)), end, strict)
			default:
				next, d, ctrl = scanstring_chunk(PyUnicode_4BYTE_DATA(asStr(pystr)), end, strict)
			}
			if ctrl {
				raise_errmsg(ts, "Invalid control character at", pystr, next)
				goto bail
			}
			c = d
		}

		if c == '"' {
			// Fast path for simple case.
			if _PyUnicodeWriter_IsEmpty(writer) {
				ret := PyUnicode_Substring(asStr(pystr), end, next)
				if ret == nil {
					goto bail
				}
				PyUnicodeWriter_Discard(writer)
				*next_end_ptr = next + 1
				return ret.value()
			}
		} else if c != '\\' {
			raise_errmsg(ts, "Unterminated string starting at", pystr, begin)
			goto bail
		}

		/* Pick up this chunk if it's not zero length */
		if next != end {
			if PyUnicodeWriter_WriteSubstring(ts, writer, pystr, end, next) < 0 {
				goto bail
			}
		}
		next++
		if c == '"' {
			end = next
			break
		}
		if next == len {
			raise_errmsg(ts, "Unterminated string starting at", pystr, begin)
			goto bail
		}
		c = PyUnicode_READ(kind, buf, next)
		if c != 'u' {
			/* Non-unicode backslash escapes */
			end = next + 1
			switch c {
			case '"':
			case '\\':
			case '/':
			case 'b':
				c = '\b'
			case 'f':
				c = '\f'
			case 'n':
				c = '\n'
			case 'r':
				c = '\r'
			case 't':
				c = '\t'
			default:
				c = 0
			}
			if c == 0 {
				raise_errmsg(ts, "Invalid \\escape", pystr, end-2)
				goto bail
			}
		} else {
			c = 0
			next++
			end = next + 4
			if end > len {
				raise_errmsg(ts, "Invalid \\uXXXX escape", pystr, next-1)
				goto bail
			}
			/* Decode 4 hex digits */
			for ; next < end; next++ {
				digit := PyUnicode_READ(kind, buf, next)
				c <<= 4
				switch digit {
				case '0', '1', '2', '3', '4',
					'5', '6', '7', '8', '9':
					c |= (digit - '0')
				case 'a', 'b', 'c', 'd', 'e',
					'f':
					c |= (digit - 'a' + 10)
				case 'A', 'B', 'C', 'D', 'E',
					'F':
					c |= (digit - 'A' + 10)
				default:
					raise_errmsg(ts, "Invalid \\uXXXX escape", pystr, end-5)
					goto bail
				}
			}
			/* Surrogate pair */
			if Py_UNICODE_IS_HIGH_SURROGATE(c) && end+6 < len &&
				PyUnicode_READ(kind, buf, jsonPostIncrement(&next)) == '\\' &&
				PyUnicode_READ(kind, buf, jsonPostIncrement(&next)) == 'u' {
				var c2 rune = 0
				end += 6
				/* Decode 4 hex digits */
				for ; next < end; next++ {
					digit := PyUnicode_READ(kind, buf, next)
					c2 <<= 4
					switch digit {
					case '0', '1', '2', '3', '4',
						'5', '6', '7', '8', '9':
						c2 |= (digit - '0')
					case 'a', 'b', 'c', 'd', 'e',
						'f':
						c2 |= (digit - 'a' + 10)
					case 'A', 'B', 'C', 'D', 'E',
						'F':
						c2 |= (digit - 'A' + 10)
					default:
						raise_errmsg(ts, "Invalid \\uXXXX escape", pystr, end-5)
						goto bail
					}
				}
				if Py_UNICODE_IS_LOW_SURROGATE(c2) {
					c = Py_UNICODE_JOIN_SURROGATES(c, c2)
				} else {
					end -= 6
				}
			}
		}
		if PyUnicodeWriter_WriteChar(ts, writer, c) < 0 {
			goto bail
		}
	}

	rval = PyUnicodeWriter_Finish(ts, writer)
	*next_end_ptr = end
	return rval

bail:
	*next_end_ptr = -1
	PyUnicodeWriter_Discard(writer)
	return NULL
}

/*[clinic input]
_json.scanstring as py_scanstring
    pystr: unicode
    end: Py_ssize_t
    strict: bool = True
    /
*/

const py_scanstring__doc__ = "scanstring($module, pystr, end, strict=True, /)\n" +
	"--\n" +
	"\n" +
	"Scan the string s for a JSON string.\n" +
	"\n" +
	"End is the index of the character in s after the quote that started the\n" +
	"JSON string. Unescapes all valid JSON string escape sequences and raises\n" +
	"ValueError on attempt to decode an invalid string. If strict is False\n" +
	"then literal control characters are allowed in the string.\n" +
	"\n" +
	"Returns a tuple of the decoded string and the index of the character in\n" +
	"s after the end quote."

// py_scanstring is the parsing of _json.scanstring's arguments that
// Argument Clinic generates.
func py_scanstring(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var pystr Value
	var end int
	strict := 1

	if !_PyArg_CheckPositional(ts, "scanstring", nargs, 2, 3) {
		goto exit
	}
	if !PyUnicode_Check(args[0]) {
		_PyArg_BadArgument(ts, "scanstring", "argument 1", "str", args[0])
		goto exit
	}
	pystr = args[0]
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args[1])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		end = ival
	}
	if nargs < 3 {
		goto skip_optional
	}
	strict = PyObject_IsTrue(ts, args[2])
	if strict < 0 {
		goto exit
	}
skip_optional:
	return_value = py_scanstring_impl(ts, module, pystr, end, strict)

exit:
	return return_value
}

// py_scanstring_impl is _json.scanstring's implementation.
func py_scanstring_impl(ts *ThreadState, module, pystr Value, end int, strict int) Value {
	next_end := -1
	rval := scanstring_unicode(ts, pystr, end, strict, &next_end)
	return _build_rval_index_tuple(rval, next_end)
}

const py_encode_basestring_ascii__doc__ = "encode_basestring_ascii($module, pystr, /)\n" +
	"--\n" +
	"\n" +
	"Return an ASCII-only JSON representation of a Python string"

// py_encode_basestring_ascii is the parsing of
// _json.encode_basestring_ascii's argument that Argument Clinic generates.
func py_encode_basestring_ascii(ts *ThreadState, module Value, arg Value) Value {
	return_value := NULL
	var pystr Value

	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, "encode_basestring_ascii", "argument", "str", arg)
		goto exit
	}
	pystr = arg
	return_value = py_encode_basestring_ascii_impl(ts, module, pystr)

exit:
	return return_value
}

// py_encode_basestring_ascii_impl is _json.encode_basestring_ascii's
// implementation.
func py_encode_basestring_ascii_impl(ts *ThreadState, module, pystr Value) Value {
	return ascii_escape_unicode(ts, pystr)
}

const py_encode_basestring__doc__ = "encode_basestring($module, pystr, /)\n" +
	"--\n" +
	"\n" +
	"Return a JSON representation of a Python string"

// py_encode_basestring is the parsing of _json.encode_basestring's
// argument that Argument Clinic generates.
func py_encode_basestring(ts *ThreadState, module Value, arg Value) Value {
	return_value := NULL
	var pystr Value

	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, "encode_basestring", "argument", "str", arg)
		goto exit
	}
	pystr = arg
	return_value = py_encode_basestring_impl(ts, module, pystr)

exit:
	return return_value
}

// py_encode_basestring_impl is _json.encode_basestring's implementation.
func py_encode_basestring_impl(ts *ThreadState, module, pystr Value) Value {
	return escape_unicode(ts, pystr)
}

// jsonKeyMemo holds the keys of the objects that one call of a scanner has
// read, so that equal keys are one str. orochi: C's memo is a dict. Here the
// first keys are in an array, and the dict is made for the ones after them.
//
// The objects of a document often have the same keys in the same order. seen
// has the keys in the order in which they first came, at is the place after the
// one that came last, and start the place of the first key of the object that
// ended last: a key that is the next one again is found by comparing its
// characters, without its hash.
//
// pairs has the keys and values of the objects that are not complete, the
// innermost last (jsonStorePairs).
type jsonKeyMemo struct {
	keys  [8]*StrObject
	n     int
	dict  Value
	seen  []*StrObject
	at    int
	start int
	pairs []Value
}

// jsonSeenMost is the most keys that seen has.
const jsonSeenMost = 1 << 10

// follows reports whether the key at end in the ASCII document doc is seen[i].
// No key of seen has a character that ends a string or that is an error in one.
func (m *jsonKeyMemo) follows(doc string, end, i int) bool {
	if uint(i) >= uint(len(m.seen)) {
		return false
	}
	k := m.seen[i].data
	return len(k) < len(doc)-end && doc[end+len(k)] == '"' && doc[end:end+len(k)] == k
}

// scanKey is scanstring_unicode for a key. A key without an escape in an ASCII
// document is looked up before it becomes a str.
func (m *jsonKeyMemo) scanKey(ts *ThreadState, pystr Value, end int, strict int, next_end_ptr *int) Value {
	var key *StrObject
	var data string
	var hash Py_hash_t
	plain := false
	if doc := asStr(pystr); PyUnicode_IS_ASCII(doc) {
		for _, i := range [...]int{m.at, m.start, m.at + 1} {
			if m.follows(doc.data, end, i) {
				k := m.seen[i]
				m.at = i + 1
				*next_end_ptr = end + len(k.data) + 1
				return k.value()
			}
		}
		next, d, ctrl := scanstring_chunk(PyUnicode_1BYTE_DATA(doc), end, strict)
		if d == '"' && !ctrl {
			plain = true
			data = doc.data[end:next]
			hash = Py_HashBuffer(&_Py_HashSecret, data)
			*next_end_ptr = next + 1
		}
	}
	if !plain {
		v := scanstring_unicode(ts, pystr, end, strict, next_end_ptr)
		if v.IsNULL() {
			return NULL
		}
		key = asStr(v)
		data, hash = key.data, unicodeHash(key)
	}
	for _, k := range m.keys[:m.n] {
		if k.hash == hash && (plain || k.kind == key.kind) && k.data == data && (!plain || k.ascii) {
			return k.value()
		}
	}
	if key == nil {
		key = newStrPiece(data, true) // a copy: a key does not keep the document
		if len(data) > 1 {
			key.hash = hash
		}
	}
	if m.n < len(m.keys) {
		// The hash of a shared one-character str may not be known yet.
		unicodeHash(key)
		m.keys[m.n] = key
		m.n++
		if plain {
			m.saw(key)
		}
		return key.value()
	}
	if m.dict.IsNULL() {
		m.dict = PyDict_New()
	}
	var memokey Value
	if PyDict_SetDefaultRef(ts, m.dict, key.value(), key.value(), &memokey) < 0 {
		return NULL
	}
	if plain && memokey.O == key.value().O {
		m.saw(key)
	}
	return memokey
}

// saw adds key, which came for the first time, to seen.
func (m *jsonKeyMemo) saw(key *StrObject) {
	if len(m.seen) < jsonSeenMost {
		m.seen = append(m.seen, key)
		m.at = len(m.seen)
	}
}

// jsonStorePairs puts the pairs of memo from base on, those of the innermost
// object, into its dict rval, and takes them off. orochi: C sets each pair when it
// is read, and the table of the dict grows several times. No code of the program
// sees the dict before it is complete.
func jsonStorePairs(ts *ThreadState, memo *jsonKeyMemo, base int, rval Value) int {
	pairs := memo.pairs[base:]
	if !dictFillFromStrs(asDict(rval), pairs) {
		for i := 0; i < len(pairs); i += 2 {
			if PyDict_SetItem(ts, rval, pairs[i], pairs[i+1]) < 0 {
				return -1
			}
		}
	}
	clear(pairs)
	memo.pairs = memo.pairs[:base]
	return 0
}

// _parse_object_unicode returns the JSON object of pystr whose opening
// brace is at idx-1, through the hooks of s.
func _parse_object_unicode[T ucs](ts *ThreadState, s *PyScannerObject, memo *jsonKeyMemo, pystr Value, str []T, idx int, next_idx_ptr *int) Value {
	/* Read a JSON object from PyUnicode pystr.
	   idx is the index of the first character after the opening curly brace.
	   *next_idx_ptr is a return-by-reference index to the first character after
	       the closing curly brace.

	   Returns a new PyObject (usually a dict, but object_hook can change that)
	*/
	var end_idx int
	var val Value
	var rval Value
	var key Value
	has_pairs_hook := !Is(s.object_pairs_hook, Py_None)
	var next_idx int
	var comma_idx int
	base := len(memo.pairs)
	first := 0

	end_idx = len(str) - 1

	if has_pairs_hook {
		rval = PyList_New(0).value()
	} else {
		rval = PyDict_New()
	}
	if rval.IsNULL() {
		return NULL
	}

	/* skip whitespace after { */
	for idx <= end_idx && IS_WHITESPACE(rune(str[idx])) {
		idx++
	}

	/* only loop if the object is non-empty */
	if idx > end_idx || str[idx] != '}' {
		for {
			/* read key */
			if idx > end_idx || str[idx] != '"' {
				raise_errmsg(ts, "Expecting property name enclosed in double quotes", pystr, idx)
				goto bail
			}
			key = memo.scanKey(ts, pystr, idx+1, int(s.strict), &next_idx)
			if key.IsNULL() {
				goto bail
			}
			if first == 0 {
				first = memo.at
			}
			idx = next_idx

			/* skip whitespace between key and : delimiter, read :, skip whitespace */
			for idx <= end_idx && IS_WHITESPACE(rune(str[idx])) {
				idx++
			}
			if idx > end_idx || str[idx] != ':' {
				raise_errmsg(ts, "Expecting ':' delimiter", pystr, idx)
				goto bail
			}
			idx++
			for idx <= end_idx && IS_WHITESPACE(rune(str[idx])) {
				idx++
			}

			/* read any JSON term */
			val = scan_once_unicode(ts, s, memo, pystr, str, idx, &next_idx)
			if val.IsNULL() {
				goto bail
			}

			if has_pairs_hook {
				item := PyTuple_Pack(key, val)
				if item.IsNULL() {
					goto bail
				}
				key = NULL // Py_CLEAR(key)
				val = NULL // Py_CLEAR(val)
				if PyList_Append(ts, rval, item) == -1 {
					goto bail
				}
			} else {
				memo.pairs = append(memo.pairs, key, val)
				if len(memo.pairs)-base >= 2*dictFillMost && jsonStorePairs(ts, memo, base, rval) < 0 {
					goto bail
				}
				key = NULL // Py_CLEAR(key)
				val = NULL // Py_CLEAR(val)
			}
			idx = next_idx

			/* skip whitespace before } or , */
			for idx <= end_idx && IS_WHITESPACE(rune(str[idx])) {
				idx++
			}

			/* bail if the object is closed or we didn't get the , delimiter */
			if idx <= end_idx && str[idx] == '}' {
				break
			}
			if idx > end_idx || str[idx] != ',' {
				raise_errmsg(ts, "Expecting ',' delimiter", pystr, idx)
				goto bail
			}
			comma_idx = idx
			idx++

			/* skip whitespace after , delimiter */
			for idx <= end_idx && IS_WHITESPACE(rune(str[idx])) {
				idx++
			}

			if idx <= end_idx && str[idx] == '}' {
				raise_errmsg(ts, "Illegal trailing comma before end of object", pystr, comma_idx)
				goto bail
			}
		}
	}

	*next_idx_ptr = idx + 1
	if first != 0 {
		memo.start = first - 1
	}
	if len(memo.pairs) > base && jsonStorePairs(ts, memo, base, rval) < 0 {
		goto bail
	}

	if has_pairs_hook {
		val = PyObject_CallOneArg(ts, s.object_pairs_hook, rval)
		return val
	}

	/* if object_hook is not None: rval = object_hook(rval) */
	if !Is(s.object_hook, Py_None) {
		val = PyObject_CallOneArg(ts, s.object_hook, rval)
		return val
	}
	return rval
bail:
	return NULL
}

// _parse_array_unicode returns the JSON array of pystr whose opening
// bracket is at idx-1, as a list.
func _parse_array_unicode[T ucs](ts *ThreadState, s *PyScannerObject, memo *jsonKeyMemo, pystr Value, str []T, idx int, next_idx_ptr *int) Value {
	/* Read a JSON array from PyUnicode pystr.
	   idx is the index of the first character after the opening brace.
	   *next_idx_ptr is a return-by-reference index to the first character after
	       the closing brace.

	   Returns a new PyList
	*/
	var end_idx int
	var val Value
	var rval Value
	var next_idx int
	var comma_idx int

	rval = PyList_New(0).value()
	if rval.IsNULL() {
		return NULL
	}

	end_idx = len(str) - 1

	/* skip whitespace after [ */
	for idx <= end_idx && IS_WHITESPACE(rune(str[idx])) {
		idx++
	}

	/* only loop if the array is non-empty */
	if idx > end_idx || str[idx] != ']' {
		for {

			/* read any JSON term  */
			val = scan_once_unicode(ts, s, memo, pystr, str, idx, &next_idx)
			if val.IsNULL() {
				goto bail
			}

			if PyList_Append(ts, rval, val) == -1 {
				goto bail
			}

			val = NULL // Py_CLEAR(val)
			idx = next_idx

			/* skip whitespace between term and , */
			for idx <= end_idx && IS_WHITESPACE(rune(str[idx])) {
				idx++
			}

			/* bail if the array is closed or we didn't get the , delimiter */
			if idx <= end_idx && str[idx] == ']' {
				break
			}
			if idx > end_idx || str[idx] != ',' {
				raise_errmsg(ts, "Expecting ',' delimiter", pystr, idx)
				goto bail
			}
			comma_idx = idx
			idx++

			/* skip whitespace after , */
			for idx <= end_idx && IS_WHITESPACE(rune(str[idx])) {
				idx++
			}

			if idx <= end_idx && str[idx] == ']' {
				raise_errmsg(ts, "Illegal trailing comma before end of array", pystr, comma_idx)
				goto bail
			}
		}
	}

	/* verify that idx < end_idx, PyUnicode_READ(kind, str, idx) should be ']' */
	if idx > end_idx || str[idx] != ']' {
		raise_errmsg(ts, "Expecting value", pystr, end_idx)
		goto bail
	}
	*next_idx_ptr = idx + 1
	/* if array_hook is not None: return array_hook(rval) */
	if !Is(s.array_hook, Py_None) {
		val = PyObject_CallOneArg(ts, s.array_hook, rval)
		return val
	}
	return rval
bail:
	return NULL
}

// _parse_constant returns parse_constant(constant) for the constant at idx.
func _parse_constant(ts *ThreadState, s *PyScannerObject, constant string, idx int, next_idx_ptr *int) Value {
	/* Read a JSON constant.
	   constant is the constant string that was found
	       ("NaN", "Infinity", "-Infinity").
	   idx is the index of the first character of the constant
	   *next_idx_ptr is a return-by-reference index to the first character after
	       the constant.

	   Returns the result of parse_constant
	*/
	var cstr *StrObject
	var rval Value
	/* constant is "NaN", "Infinity", or "-Infinity" */
	cstr = PyUnicode_InternFromString(ts, constant)
	if cstr == nil {
		return NULL
	}

	/* rval = parse_constant(constant) */
	rval = PyObject_CallOneArg(ts, s.parse_constant, cstr.value())
	idx += PyUnicode_GET_LENGTH(cstr)
	*next_idx_ptr = idx
	return rval
}

// jsonShortInt reads the JSON number at str[i:] when it is an int of at most 18
// digits, and returns it with the index behind it. For anything else, an error
// too, the index is 0.
func jsonShortInt(str string, i int) (int64, int) {
	negative := i < len(str) && str[i] == '-'
	if negative {
		i++
	}
	first := i
	var n int64
	for ; i < len(str) && str[i]-'0' <= 9; i++ {
		if i-first == 18 {
			return 0, 0
		}
		n = n*10 + int64(str[i]-'0')
	}
	if i == first || str[first] == '0' && i-first > 1 {
		return 0, 0
	}
	if i < len(str) && (str[i] == '.' || str[i]|0x20 == 'e') {
		return 0, 0
	}
	if negative {
		n = -n
	}
	return n, i
}

// jsonPowersOf10 are the powers of 10 that a float64 has exactly.
var jsonPowersOf10 = [...]float64{1e0, 1e1, 1e2, 1e3, 1e4, 1e5, 1e6, 1e7, 1e8, 1e9, 1e10, 1e11, 1e12, 1e13, 1e14, 1e15, 1e16, 1e17, 1e18, 1e19, 1e20, 1e21, 1e22}

// jsonShortFloat reads the JSON number at str[i:] when it has a fraction, no
// exponent and digits that make an int of at most 2**53, and returns it with the
// index behind it. That int and the power of 10 are float64s, so their quotient is
// the float64 nearest to the number. For anything else, an error too, the index is 0.
func jsonShortFloat(str string, i int) (float64, int) {
	negative := i < len(str) && str[i] == '-'
	if negative {
		i++
	}
	first, dot := i, -1
	var n uint64
	for ; i < len(str); i++ {
		if c := str[i] - '0'; c <= 9 {
			if i-first > 18 {
				return 0, 0
			}
			n = n*10 + uint64(c)
		} else if str[i] == '.' && dot < 0 {
			dot = i
		} else {
			break
		}
	}
	if dot <= first || i == dot+1 || str[first] == '0' && dot-first > 1 || n > 1<<53 || i < len(str) && str[i]|0x20 == 'e' {
		return 0, 0
	}
	x := float64(n) / jsonPowersOf10[i-dot-1]
	if negative {
		x = -x
	}
	return x, i
}

// _match_number_unicode returns the JSON number of pystr at start, through
// parse_int or parse_float when they are not int and float, or raises
// StopIteration(start) when there is none.
func _match_number_unicode[T ucs](ts *ThreadState, s *PyScannerObject, pystr Value, str []T, start int, next_idx_ptr *int) Value {
	kind := PyUnicode_KIND(asStr(pystr))
	if u := asStr(pystr); kind == PyUnicode_1BYTE_KIND {
		if Is(s.parse_int, typeValue(&PyLong_Type)) {
			if n, end := jsonShortInt(u.data, start); end != 0 {
				*next_idx_ptr = end
				return MakeInt(n)
			}
		}
		if Is(s.parse_float, typeValue(&PyFloat_Type)) {
			if x, end := jsonShortFloat(u.data, start); end != 0 {
				*next_idx_ptr = end
				return MakeFloat(x)
			}
		}
	}
	/* Read a JSON number from PyUnicode pystr.
	   idx is the index of the first character of the number
	   *next_idx_ptr is a return-by-reference index to the first character after
	       the number.

	   Returns a new PyObject representation of that number:
	       PyLong, or PyFloat.
	       May return other types if parse_int or parse_float are set
	*/
	var end_idx int
	idx := start
	is_float := 0
	var rval Value
	var numstr Value
	var custom_func Value

	end_idx = len(str) - 1

	/* read a sign if it's there, make sure it's not the end of the string */
	if str[idx] == '-' {
		idx++
		if idx > end_idx {
			raise_stop_iteration(ts, start)
			return NULL
		}
	}

	if str[idx] >= '1' && str[idx] <= '9' {
		/* read as many integer digits as we find as long as it doesn't start with 0 */
		idx++
		for idx <= end_idx && str[idx] >= '0' && str[idx] <= '9' {
			idx++
		}
	} else if str[idx] == '0' {
		/* if it starts with 0 we only expect one integer digit */
		idx++
	} else {
		/* no integer digits, error */
		raise_stop_iteration(ts, start)
		return NULL
	}

	/* if the next char is '.' followed by a digit then read all float digits */
	if idx < end_idx && str[idx] == '.' && str[idx+1] >= '0' && str[idx+1] <= '9' {
		is_float = 1
		idx += 2
		for idx <= end_idx && str[idx] >= '0' && str[idx] <= '9' {
			idx++
		}
	}

	/* if the next char is 'e' or 'E' then maybe read the exponent (or backtrack) */
	if idx < end_idx && (str[idx] == 'e' || str[idx] == 'E') {
		e_start := idx
		idx++

		/* read an exponent sign if present */
		if idx < end_idx && (str[idx] == '-' || str[idx] == '+') {
			idx++
		}

		/* read all digits */
		for idx <= end_idx && str[idx] >= '0' && str[idx] <= '9' {
			idx++
		}

		/* if we got a digit, then parse as float. if not, backtrack */
		if str[idx-1] >= '0' && str[idx-1] <= '9' {
			is_float = 1
		} else {
			idx = e_start
		}
	}

	if is_float != 0 && !Is(s.parse_float, typeValue(&PyFloat_Type)) {
		custom_func = s.parse_float
	} else if is_float == 0 && !Is(s.parse_int, typeValue(&PyLong_Type)) {
		custom_func = s.parse_int
	} else {
		custom_func = NULL
	}

	if !custom_func.IsNULL() {
		/* copy the section we determined to be a number */
		// orochi: (char*)str + kind * start, idx - start code units of
		// kind kind.
		var buffer any
		switch kind {
		case PyUnicode_1BYTE_KIND:
			buffer = PyUnicode_1BYTE_DATA(asStr(pystr))[start:idx]
		case PyUnicode_2BYTE_KIND:
			buffer = PyUnicode_2BYTE_DATA(asStr(pystr))[start:idx]
		default:
			buffer = PyUnicode_4BYTE_DATA(asStr(pystr))[start:idx]
		}
		numstr = PyUnicode_FromKindAndData(ts, kind, buffer)
		if numstr.IsNULL() {
			return NULL
		}
		rval = PyObject_CallOneArg(ts, custom_func, numstr)
	} else {
		/* Straight conversion to ASCII, to avoid costly conversion of
		   decimal unicode digits (which cannot appear here) */
		// orochi: C makes a bytes object of them. The characters of a str of
		// one-byte characters are taken as they are.
		var num string
		if kind == PyUnicode_1BYTE_KIND {
			num = asStr(pystr).data[start:idx]
		} else {
			if largeRefused(ts, idx-start) {
				return NULL
			}
			buf := make([]byte, idx-start)
			for i := range buf {
				buf[i] = byte(str[i+start])
			}
			num = ucsString(buf)
		}
		if is_float != 0 {
			// PyFloat_FromString, for a text that is a number.
			x := PyOS_string_to_double(ts, num, nil, nil)
			if x == -1.0 && PyErr_Occurred(ts) != nil {
				return NULL
			}
			rval = PyFloat_FromDouble(x)
		} else {
			rval, _ = PyLong_FromString(ts, num, 10)
		}
	}
	*next_idx_ptr = idx
	return rval
}

// scan_once_unicode returns the JSON term of pystr at idx, or raises
// StopIteration(idx) when there is none.
func scan_once_unicode[T ucs](ts *ThreadState, s *PyScannerObject, memo *jsonKeyMemo, pystr Value, str []T, idx int, next_idx_ptr *int) Value {
	/* Read one JSON term (of any kind) from PyUnicode pystr.
	   idx is the index of the first character of the term
	   *next_idx_ptr is a return-by-reference index to the first character after
	       the number.

	   Returns a new PyObject representation of the term.
	*/
	var res Value
	var length int

	length = len(str)

	if idx < 0 {
		PyErr_SetString(ts, PyExc_ValueError, "idx cannot be negative")
		return NULL
	}
	if idx >= length {
		raise_stop_iteration(ts, idx)
		return NULL
	}

	switch str[idx] {
	case '"':
		/* string */
		return scanstring_unicode(ts, pystr, idx+1, int(s.strict), next_idx_ptr)
	case '{':
		/* object */
		if _Py_EnterRecursiveVisit(ts, " while decoding a JSON object "+
			"from a unicode string") != 0 {
			return NULL
		}
		res = _parse_object_unicode(ts, s, memo, pystr, str, idx+1, next_idx_ptr)
		_Py_LeaveRecursiveCall(ts)
		return res
	case '[':
		/* array */
		if _Py_EnterRecursiveVisit(ts, " while decoding a JSON array "+
			"from a unicode string") != 0 {
			return NULL
		}
		res = _parse_array_unicode(ts, s, memo, pystr, str, idx+1, next_idx_ptr)
		_Py_LeaveRecursiveCall(ts)
		return res
	case 'n':
		/* null */
		if (idx+3 < length) && str[idx+1] == 'u' && str[idx+2] == 'l' && str[idx+3] == 'l' {
			*next_idx_ptr = idx + 4
			return Py_None
		}
	case 't':
		/* true */
		if (idx+3 < length) && str[idx+1] == 'r' && str[idx+2] == 'u' && str[idx+3] == 'e' {
			*next_idx_ptr = idx + 4
			return Py_True
		}
	case 'f':
		/* false */
		if (idx+4 < length) && str[idx+1] == 'a' &&
			str[idx+2] == 'l' &&
			str[idx+3] == 's' &&
			str[idx+4] == 'e' {
			*next_idx_ptr = idx + 5
			return Py_False
		}
	case 'N':
		/* NaN */
		if (idx+2 < length) && str[idx+1] == 'a' &&
			str[idx+2] == 'N' {
			return _parse_constant(ts, s, "NaN", idx, next_idx_ptr)
		}
	case 'I':
		/* Infinity */
		if (idx+7 < length) && str[idx+1] == 'n' &&
			str[idx+2] == 'f' &&
			str[idx+3] == 'i' &&
			str[idx+4] == 'n' &&
			str[idx+5] == 'i' &&
			str[idx+6] == 't' &&
			str[idx+7] == 'y' {
			return _parse_constant(ts, s, "Infinity", idx, next_idx_ptr)
		}
	case '-':
		/* -Infinity */
		if (idx+8 < length) && str[idx+1] == 'I' &&
			str[idx+2] == 'n' &&
			str[idx+3] == 'f' &&
			str[idx+4] == 'i' &&
			str[idx+5] == 'n' &&
			str[idx+6] == 'i' &&
			str[idx+7] == 't' &&
			str[idx+8] == 'y' {
			return _parse_constant(ts, s, "-Infinity", idx, next_idx_ptr)
		}
	}
	/* Didn't find a string, object, array, or named constant. Look for a number. */
	return _match_number_unicode(ts, s, pystr, str, idx, next_idx_ptr)
}

// scanner_call is the tp_call of _json.Scanner: scan_once(string, idx)
// returns (term, end).
func scanner_call(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	/* Python callable interface to scan_once_{str,unicode} */
	var pystr Value
	var idx int
	kwlist := []string{"string", "idx"}
	if !PyArg_ParseTupleAndKeywords(ts, args, kwds, "On:scan_once", kwlist, &pystr, &idx) {
		return NULL
	}

	return scanner_call_impl(ts, PyScannerObject_CAST(self), pystr, idx)
}

// jsonRoom is the memory of seen and pairs of a jsonKeyMemo, which the next
// document uses again. It holds no object in between.
type jsonRoom struct {
	seen  []*StrObject
	pairs []Value
}

var jsonRooms sync.Pool

// scanner_call_impl is scanner_call after its arguments are parsed.
func scanner_call_impl(ts *ThreadState, self *PyScannerObject, pystr Value, idx int) Value {
	next_idx := -1

	if !PyUnicode_Check(pystr) {
		PyErr_Format(ts, PyExc_TypeError,
			"first argument must be a string, not %.80s",
			Py_TYPE(pystr).TpName)
		return NULL
	}

	room, _ := jsonRooms.Get().(*jsonRoom)
	if room == nil {
		room = &jsonRoom{make([]*StrObject, 0, 32), make([]Value, 0, 128)}
	}
	memo := jsonKeyMemo{seen: room.seen, pairs: room.pairs}
	var rval Value
	switch u := asStr(pystr); PyUnicode_KIND(u) {
	case PyUnicode_1BYTE_KIND:
		rval = scan_once_unicode(ts, self, &memo, pystr, PyUnicode_1BYTE_DATA(u), idx, &next_idx)
	case PyUnicode_2BYTE_KIND:
		rval = scan_once_unicode(ts, self, &memo, pystr, PyUnicode_2BYTE_DATA(u), idx, &next_idx)
	default:
		rval = scan_once_unicode(ts, self, &memo, pystr, PyUnicode_4BYTE_DATA(u), idx, &next_idx)
	}
	if cap(memo.pairs) <= jsonSeenMost {
		clear(memo.seen)
		clear(memo.pairs) // what an error left; jsonStorePairs clears the rest
		room.seen, room.pairs = memo.seen[:0], memo.pairs[:0]
		jsonRooms.Put(room)
	}
	if rval.IsNULL() {
		return NULL
	}
	return _build_rval_index_tuple(rval, next_idx)
}

// scanner_tp_call is the TpCall of _json.Scanner: scanner_call with a
// tuple and a dict (orochi: see the header).
func scanner_tp_call(ts *ThreadState, callable Value, args []Value, kwnames *TupleObject) Value {
	if idx, ok := jsonPlainCall(args, kwnames); ok {
		return scanner_call_impl(ts, PyScannerObject_CAST(callable), args[0], idx)
	}
	return callTupleDict(ts, scanner_call, callable, args, kwnames)
}

// scanner_new is make_scanner(context): a scanner with the settings of the
// attributes of context.
func scanner_new(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	var s *PyScannerObject
	var ctx Value
	var strict Value
	kwlist := []string{"context"}
	var self Value

	if !PyArg_ParseTupleAndKeywords(ts, args, kwds, "O:make_scanner", kwlist, &ctx) {
		return NULL
	}

	self = PyType_GenericAlloc(ts, type_, 0) // type->tp_alloc(type, 0)
	if self.IsNULL() {
		return NULL
	}
	s = PyScannerObject_CAST(self)

	/* All of these will fail "gracefully" so we don't need to verify them */
	strict = PyObject_GetAttrString(ts, ctx, "strict")
	if strict.IsNULL() {
		goto bail
	}
	s.strict = int8(PyObject_IsTrue(ts, strict))
	if s.strict < 0 {
		goto bail
	}
	s.object_hook = PyObject_GetAttrString(ts, ctx, "object_hook")
	if s.object_hook.IsNULL() {
		goto bail
	}
	s.object_pairs_hook = PyObject_GetAttrString(ts, ctx, "object_pairs_hook")
	if s.object_pairs_hook.IsNULL() {
		goto bail
	}
	s.array_hook = PyObject_GetAttrString(ts, ctx, "array_hook")
	if s.array_hook.IsNULL() {
		goto bail
	}
	s.parse_float = PyObject_GetAttrString(ts, ctx, "parse_float")
	if s.parse_float.IsNULL() {
		goto bail
	}
	s.parse_int = PyObject_GetAttrString(ts, ctx, "parse_int")
	if s.parse_int.IsNULL() {
		goto bail
	}
	s.parse_constant = PyObject_GetAttrString(ts, ctx, "parse_constant")
	if s.parse_constant.IsNULL() {
		goto bail
	}

	return self

bail:
	return NULL
}

const scanner_doc = "JSON scanner object"

// PyScannerType_spec is the spec of _json.Scanner.
var PyScannerType_spec = PyType_Spec{
	name:      "_json.Scanner",
	basicsize: 72, // sizeof(PyScannerObject)
	flags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
	slots: func(t *TypeObject) {
		t.TpDoc = scanner_doc
		t.TpCall = scanner_tp_call
		t.TpMembers = json_scanner_members
		t.TpNew = scanner_new
	},
	layout: layoutOf[PyScannerObject](0),
}

// encoder_new_args parses the arguments of encoder_new. orochi: a function of
// its own, as the variables that the parser fills in are allocated.
func encoder_new_args(ts *ThreadState, args *TupleObject, kwds *DictObject) (objects [6]Value, flags [3]int, ok bool) {
	kwlist := []string{"markers", "default", "encoder", "indent", "key_separator", "item_separator", "sort_keys", "skipkeys", "allow_nan"}
	o, f := new([6]Value), new([3]int)
	ok = PyArg_ParseTupleAndKeywords(ts, args, kwds, "OOOOUUppp:make_encoder", kwlist,
		&o[0], &o[1], &o[2], &o[3], &o[4], &o[5], &f[0], &f[1], &f[2])
	return *o, *f, ok
}

// encoder_new is make_encoder(markers, default, encoder, indent,
// key_separator, item_separator, sort_keys, skipkeys, allow_nan).
func encoder_new(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	var s *PyEncoderObject
	var markers, defaultfn, encoder, indent, key_separator Value
	var item_separator Value
	var sort_keys, skipkeys, allow_nan int

	if items := args.ObItem; (kwds == nil || kwds.maUsed == 0) && len(items) == 9 &&
		PyUnicode_Check(items[4]) && PyUnicode_Check(items[5]) &&
		PyBool_Check(items[6]) && PyBool_Check(items[7]) && PyBool_Check(items[8]) {
		// orochi: the call of the json package, without the parser.
		markers, defaultfn, encoder, indent = items[0], items[1], items[2], items[3]
		key_separator, item_separator = items[4], items[5]
		flag := func(v Value) int {
			if Is(v, Py_True) {
				return 1
			}
			return 0
		}
		sort_keys, skipkeys, allow_nan = flag(items[6]), flag(items[7]), flag(items[8])
	} else {
		objects, flags, ok := encoder_new_args(ts, args, kwds)
		if !ok {
			return NULL
		}
		markers, defaultfn, encoder, indent = objects[0], objects[1], objects[2], objects[3]
		key_separator, item_separator = objects[4], objects[5]
		sort_keys, skipkeys, allow_nan = flags[0], flags[1], flags[2]
	}

	if !Is(markers, Py_None) && !PyDict_Check(markers) {
		PyErr_Format(ts, PyExc_TypeError,
			"make_encoder() argument 1 must be dict or None, "+
				"not %.200s", Py_TYPE(markers).TpName)
		return NULL
	}

	self := PyType_GenericAlloc(ts, type_, 0) // type->tp_alloc(type, 0)
	if self.IsNULL() {
		return NULL
	}
	s = PyEncoderObject_CAST(self)

	s.markers = markers
	s.defaultfn = defaultfn
	s.encoder = encoder
	s.indent = indent
	s.key_separator = key_separator
	s.item_separator = item_separator
	s.sort_keys = int8(sort_keys)
	s.skipkeys = int8(skipkeys)
	s.allow_nan = allow_nan
	s.fast_encode = nil

	if PyCFunction_Check(s.encoder) {
		// orochi: PyCFunction_GetFunction(s->encoder) compared with
		// py_encode_basestring_ascii and py_encode_basestring is the
		// PyMethodDef of the function compared with their entries of
		// speedups_methods (see the header).
		f := cast[PyCFunctionObject](s.encoder.O).mMl
		if f == &speedups_methods[0] { // py_encode_basestring_ascii
			s.fast_encode = write_escaped_ascii
		} else if f == &speedups_methods[1] { // py_encode_basestring
			s.fast_encode = write_escaped_unicode
		}
	}

	return self
}

/* indent_cache is a list that contains intermixed values at even and odd
 * positions:
 *
 * 2*k   : '\n' + indent * (k + initial_indent_level)
 *         strings written after opening and before closing brackets
 * 2*k-1 : item_separator + '\n' + indent * (k + initial_indent_level)
 *         strings written between items
 *
 * Its size is always an odd number.
 */

// create_indent_cache returns the indent cache of an encoding that starts
// at indent_level: ['\n' + indent * indent_level].
func create_indent_cache(ts *ThreadState, s *PyEncoderObject, indent_level int) Value {
	newline_indent := PyUnicode_FromOrdinal(ts, '\n')
	if !newline_indent.IsNULL() && indent_level != 0 {
		PyUnicode_AppendAndDel(ts, &newline_indent,
			PySequence_Repeat(ts, s.indent, indent_level))
	}
	if newline_indent.IsNULL() {
		return NULL
	}
	indent_cache := PyList_New(1)
	if indent_cache == nil {
		return NULL
	}
	PyList_SET_ITEM(indent_cache, 0, newline_indent)
	return indent_cache.value()
}

/* Extend indent_cache by adding values for the next level.
 * It should have values for the indent_level-1 level before the call.
 */
func update_indent_cache(ts *ThreadState, s *PyEncoderObject,
	indent_level int, indent_cache Value) int {
	newline_indent := PyList_GET_ITEM(asList(indent_cache), (indent_level-1)*2)
	newline_indent = PyUnicode_Concat(ts, newline_indent, s.indent)
	if newline_indent.IsNULL() {
		return -1
	}
	separator_indent := PyUnicode_Concat(ts, s.item_separator, newline_indent)
	if separator_indent.IsNULL() {
		return -1
	}

	if PyList_Append(ts, indent_cache, separator_indent) < 0 ||
		PyList_Append(ts, indent_cache, newline_indent) < 0 {
		return -1
	}
	return 0
}

// get_item_separator returns the string written between the items of a
// container at indent_level, extending indent_cache if needed.
func get_item_separator(ts *ThreadState, s *PyEncoderObject,
	indent_level int, indent_cache Value) Value {
	if indent_level*2 > PyList_GET_SIZE(asList(indent_cache)) {
		if update_indent_cache(ts, s, indent_level, indent_cache) < 0 {
			return NULL
		}
	}
	return PyList_GET_ITEM(asList(indent_cache), indent_level*2-1)
}

// write_newline_indent writes the newline and the indent of indent_level.
func write_newline_indent(ts *ThreadState, writer *PyUnicodeWriter,
	indent_level int, indent_cache Value) int {
	newline_indent := PyList_GET_ITEM(asList(indent_cache), indent_level*2)
	return PyUnicodeWriter_WriteStr(ts, writer, newline_indent)
}

// encoder_call is the tp_call of _json.Encoder: _iterencode(obj,
// _current_indent_level) returns a 1-tuple of the JSON text of obj.
func encoder_call(ts *ThreadState, op Value, args *TupleObject, kwds *DictObject) Value {
	/* Python callable interface to encode_listencode_obj */
	kwlist := []string{"obj", "_current_indent_level"}
	var obj Value
	var indent_level int
	self := PyEncoderObject_CAST(op)

	if !PyArg_ParseTupleAndKeywords(ts, args, kwds, "On:_iterencode", kwlist,
		&obj, &indent_level) {
		return NULL
	}
	return encoder_call_impl(ts, self, obj, indent_level)
}

// encoder_call_impl is encoder_call after its arguments are parsed.
func encoder_call_impl(ts *ThreadState, self *PyEncoderObject, obj Value, indent_level int) Value {
	writer := PyUnicodeWriter_Create(ts, 0)
	if writer == nil {
		return NULL
	}
	// orochi: the buffer starts with room for a small object. C's starts with
	// the first character and grows with realloc, which costs less there.
	writer.min_length = 64

	var indent_cache Value
	if !Is(self.indent, Py_None) {
		indent_cache = create_indent_cache(ts, self, indent_level)
		if indent_cache.IsNULL() {
			PyUnicodeWriter_Discard(writer)
			return NULL
		}
	}
	indent_level = 0
	st := new(jsonActive)
	if encoder_listencode_obj(ts, self, writer, st, obj, indent_level, indent_cache) != 0 {
		st.flushRaised(ts, self)
		PyUnicodeWriter_Discard(writer)
		return NULL
	}

	str := PyUnicodeWriter_Finish(ts, writer)
	if str.IsNULL() {
		return NULL
	}
	result := PyTuple_Pack(str)
	return result
}

// encoder_tp_call is the TpCall of _json.Encoder: encoder_call with a
// tuple and a dict (orochi: see the header).
func encoder_tp_call(ts *ThreadState, callable Value, args []Value, kwnames *TupleObject) Value {
	if indent_level, ok := jsonPlainCall(args, kwnames); ok {
		return encoder_call_impl(ts, PyEncoderObject_CAST(callable), args[0], indent_level)
	}
	return callTupleDict(ts, encoder_call, callable, args, kwnames)
}

// jsonPlainCall reports whether a call of a scanner or an encoder has two
// positional arguments, the second a small exact int, as the json package
// calls them, and returns the int. orochi: such a call needs no tuple and no
// PyArg_ParseTupleAndKeywords.
func jsonPlainCall(args []Value, kwnames *TupleObject) (int, bool) {
	if kwnames != nil || len(args) != 2 || !PyLong_CheckExact(args[1]) {
		return 0, false
	}
	small, b := longValue(args[1])
	return int(small), b == nil && -PyLong_MASK <= small && small <= PyLong_MASK
}

// _encoded_const returns the JSON text of None, True or False.
func _encoded_const(ts *ThreadState, obj Value) Value {
	/* Return the JSON string representation of None, True, False */
	if Is(obj, Py_None) {
		return _Py_ID.null.value()
	} else if Is(obj, Py_True) {
		return _Py_ID.true.value()
	} else if Is(obj, Py_False) {
		return _Py_ID.false.value()
	} else {
		PyErr_SetString(ts, PyExc_ValueError, "not a const")
		return NULL
	}
}

// encoder_encode_float returns the JSON text of the float obj.
func encoder_encode_float(ts *ThreadState, s *PyEncoderObject, st *jsonActive, obj Value) Value {
	/* Return the JSON representation of a PyFloat. */
	i := PyFloat_AS_DOUBLE(obj)
	if !isfinite(i) {
		if s.allow_nan == 0 {
			if st.flush(ts, s) != 0 {
				return NULL
			}
			PyErr_Format(
				ts, PyExc_ValueError,
				"Out of range float values are not JSON compliant: %R",
				obj,
			)
			return NULL
		}
		if i > 0 {
			return PyUnicode_FromString("Infinity")
		} else if i < 0 {
			return PyUnicode_FromString("-Infinity")
		} else {
			return PyUnicode_FromString("NaN")
		}
	}
	return PyFloat_Type.TpRepr(ts, obj)
}

// encoder_write_string writes the JSON text of the str obj, made by the
// encoder, to writer: C's encoder_encode_string and _steal_accumulate, as
// CPython's main branch has them in one function (see the header).
func encoder_write_string(ts *ThreadState, s *PyEncoderObject, writer *PyUnicodeWriter, st *jsonActive, obj Value) int {
	/* Return the JSON representation of a string */
	var encoded Value

	if s.fast_encode != nil {
		return s.fast_encode(ts, writer, obj)
	}
	if st.flush(ts, s) != 0 {
		return -1
	}
	encoded = PyObject_CallOneArg(ts, s.encoder, obj)
	if encoded.IsNULL() {
		return -1
	}
	if !PyUnicode_Check(encoded) {
		PyErr_Format(ts, PyExc_TypeError,
			"encoder() must return a string, not %.80s",
			Py_TYPE(encoded).TpName)
		return -1
	}
	return _steal_accumulate(ts, writer, encoded)
}

// _steal_accumulate writes stolen to writer.
func _steal_accumulate(ts *ThreadState, writer *PyUnicodeWriter, stolen Value) int {
	/* Append stolen and then decrement its reference count.
	   gh-148241: Avoid PyUnicodeWriter_WriteStr() which calls str(obj)
	   on str subclasses. */
	rval := _PyUnicodeWriter_WriteStr(ts, writer, asStr(stolen))
	return rval
}

// jsonActive holds the containers that one call of an encoder is writing, up to a
// depth of 16. orochi: C has the ids of all of them in the dict markers. Those here
// come into it only where something can see that: before code of the program runs,
// before a container below the 16, and when the call fails.
type jsonActive struct {
	objs [16]*Object
	n    int
	kept int // objs[:kept] are in markers too
}

// enter notes that the container v is being written, and raises ValueError when it
// is already. inside says that leave takes the note back; else the caller deletes
// the key ident of markers.
func (a *jsonActive) enter(ts *ThreadState, s *PyEncoderObject, v Value) (ident Value, inside, ok bool) {
	for _, o := range a.objs[a.kept:a.n] {
		if o == v.O {
			PyErr_SetString(ts, PyExc_ValueError, "Circular reference detected")
			return NULL, false, false
		}
	}
	if a.n < len(a.objs) && PyDict_CheckExact(s.markers) && asDict(s.markers).maUsed == 0 {
		a.objs[a.n] = v.O
		a.n++
		return NULL, true, true
	}
	if a.flush(ts, s) != 0 {
		return NULL, false, false
	}
	ident = builtin_id_of(v) // PyLong_FromVoidPtr(v)
	if ident.IsNULL() {
		return NULL, false, false
	}
	if has_key := PyDict_Contains(ts, s.markers, ident); has_key != 0 {
		if has_key != -1 {
			PyErr_SetString(ts, PyExc_ValueError, "Circular reference detected")
		}
		return NULL, false, false
	}
	return ident, false, PyDict_SetItem(ts, s.markers, ident, v) == 0
}

// leave takes back the note of the last enter that returned inside.
func (a *jsonActive) leave(ts *ThreadState, s *PyEncoderObject) int {
	a.n--
	o := a.objs[a.n]
	a.objs[a.n] = nil
	if a.kept > a.n {
		a.kept = a.n
		return PyDict_DelItem(ts, s.markers, builtin_id_of(valueOf(o)))
	}
	return 0
}

// flush puts the containers of a into markers, where the code of the program that
// runs next finds them.
func (a *jsonActive) flush(ts *ThreadState, s *PyEncoderObject) int {
	for ; a.kept < a.n; a.kept++ {
		v := valueOf(a.objs[a.kept])
		if PyDict_SetItem(ts, s.markers, builtin_id_of(v), v) != 0 {
			return -1
		}
	}
	return 0
}

// flushRaised is flush where an exception is set, which stays the one that is set.
func (a *jsonActive) flushRaised(ts *ThreadState, s *PyEncoderObject) {
	if a.kept < a.n {
		exc := PyErr_GetRaisedException(ts)
		if a.flush(ts, s) != 0 {
			PyErr_Clear(ts)
		}
		PyErr_SetRaisedException(ts, exc)
	}
}

// jsonWriteInt writes the decimal digits of n.
func jsonWriteInt(ts *ThreadState, writer *PyUnicodeWriter, n int64) int {
	var buf [24]byte
	return jsonWriteBytes(ts, writer, strconv.AppendInt(buf[:0], n, 10))
}

// jsonWriteFloat writes the repr of x, whose absolute value is at least 1e-4 and
// below 1e16: repr has no exponent there.
func jsonWriteFloat(ts *ThreadState, writer *PyUnicodeWriter, x float64) int {
	var buf [40]byte
	b := strconv.AppendFloat(buf[:0], x, 'f', -1, 64)
	if bytes.IndexByte(b, '.') < 0 {
		b = append(b, '.', '0')
	}
	return jsonWriteBytes(ts, writer, b)
}

// jsonWriteBytes writes the ASCII characters b.
func jsonWriteBytes(ts *ThreadState, writer *PyUnicodeWriter, b []byte) int {
	if _PyUnicodeWriter_Prepare(ts, writer, len(b), 127) < 0 {
		return -1
	}
	if writer.kind == PyUnicode_1BYTE_KIND {
		copy(writer.data[writer.pos:writer.pos+len(b)], b)
		writer.pos += len(b)
		return 0
	}
	return _PyUnicodeWriter_WriteASCIIString(ts, writer, string(b))
}

// jsonWritePlainKey writes the separator sep, unless first is set, the key in
// quotes and the separator ksep, when they are ASCII, nothing in the key has to be
// escaped and the buffer has the room. Else it writes nothing and returns false.
func jsonWritePlainKey(writer *PyUnicodeWriter, key, sep, ksep *StrObject, first bool) bool {
	k, a, b := key.data, sep.data, ksep.data
	if first {
		a = ""
	}
	n := len(a) + len(k) + len(b) + 2
	if writer.kind != PyUnicode_1BYTE_KIND || n > writer.size-writer.pos || !key.ascii || !sep.ascii || !ksep.ascii || len(a) > 2 || len(b) > 2 || !jsonPlain(k) {
		return false
	}
	out := writer.data[writer.pos : writer.pos+n]
	if len(a) != 0 {
		out[0], out[len(a)-1] = a[0], a[len(a)-1]
		out = out[len(a):]
	}
	out[0] = '"'
	copy(out[1:], k)
	out = out[1+len(k):]
	out[0] = '"'
	if len(b) != 0 {
		out[1], out[len(b)] = b[0], b[len(b)-1]
	}
	writer.pos += n
	return true
}

// encoder_listencode_obj writes the JSON text of obj.
func encoder_listencode_obj(ts *ThreadState, s *PyEncoderObject, writer *PyUnicodeWriter, st *jsonActive,
	obj Value,
	indent_level int, indent_cache Value) int {
	/* Encode Python object obj to a JSON term */
	var newobj Value
	var rv int

	if Is(obj, Py_None) {
		return PyUnicodeWriter_WriteASCII(ts, writer, "null")
	} else if Is(obj, Py_True) {
		return PyUnicodeWriter_WriteASCII(ts, writer, "true")
	} else if Is(obj, Py_False) {
		return PyUnicodeWriter_WriteASCII(ts, writer, "false")
	} else if PyUnicode_Check(obj) {
		return encoder_write_string(ts, s, writer, st, obj)
	} else if obj.isSmallInt() {
		return jsonWriteInt(ts, writer, obj.smallInt())
	} else if PyLong_Check(obj) {
		if PyLong_CheckExact(obj) {
			// Fast-path for exact integers
			return PyUnicodeWriter_WriteRepr(ts, writer, obj)
		}
		encoded := PyLong_Type.TpRepr(ts, obj)
		if encoded.IsNULL() {
			return -1
		}
		return _steal_accumulate(ts, writer, encoded)
	} else if PyFloat_Check(obj) {
		if x := math.Abs(PyFloat_AS_DOUBLE(obj)); x >= 1e-4 && x < 1e16 {
			return jsonWriteFloat(ts, writer, PyFloat_AS_DOUBLE(obj))
		}
		encoded := encoder_encode_float(ts, s, st, obj)
		if encoded.IsNULL() {
			return -1
		}
		return _steal_accumulate(ts, writer, encoded)
	} else if PyList_Check(obj) || PyTuple_Check(obj) {
		if _Py_CheckVisit(ts) || _Py_EnterRecursiveCallTstate(ts, " while encoding a JSON object") != 0 {
			return -1
		}
		rv = encoder_listencode_list(ts, s, writer, st, obj, indent_level, indent_cache)
		_Py_LeaveRecursiveCall(ts)
		return rv
	} else if PyAnyDict_Check(obj) {
		if _Py_CheckVisit(ts) || _Py_EnterRecursiveCallTstate(ts, " while encoding a JSON object") != 0 {
			return -1
		}
		rv = encoder_listencode_dict(ts, s, writer, st, obj, indent_level, indent_cache)
		_Py_LeaveRecursiveCall(ts)
		return rv
	} else {
		var ident Value
		if st.flush(ts, s) != 0 { // before the marker of obj and the call of default
			return -1
		}
		if !Is(s.markers, Py_None) {
			var has_key int
			ident = builtin_id_of(obj) // PyLong_FromVoidPtr(obj)
			if ident.IsNULL() {
				return -1
			}
			has_key = PyDict_Contains(ts, s.markers, ident)
			if has_key != 0 {
				if has_key != -1 {
					PyErr_SetString(ts, PyExc_ValueError, "Circular reference detected")
				}
				return -1
			}
			if PyDict_SetItem(ts, s.markers, ident, obj) != 0 {
				return -1
			}
		}
		newobj = PyObject_CallOneArg(ts, s.defaultfn, obj)
		if newobj.IsNULL() {
			return -1
		}

		if _Py_CheckVisit(ts) || _Py_EnterRecursiveCallTstate(ts, " while encoding a JSON object") != 0 {
			return -1
		}
		rv = encoder_listencode_obj(ts, s, writer, st, newobj, indent_level, indent_cache)
		_Py_LeaveRecursiveCall(ts)

		if rv != 0 {
			_PyErr_FormatNote(ts, "when serializing %T object", obj)
			return -1
		}
		if !ident.IsNULL() {
			if PyDict_DelItem(ts, s.markers, ident) != 0 {
				return -1
			}
		}
		return rv
	}
}

// jsonWriteSeparator is _PyUnicodeWriter_WriteStr for a separator, which mostly
// is one or two ASCII characters that fit into the buffer.
func jsonWriteSeparator(ts *ThreadState, writer *PyUnicodeWriter, sep Value) int {
	s := asStr(sep)
	n := len(s.data)
	if s.ascii && (n == 1 || n == 2) && writer.kind == PyUnicode_1BYTE_KIND && n <= writer.size-writer.pos {
		data := writer.data[writer.pos : writer.pos+n]
		data[0] = s.data[0]
		data[n-1] = s.data[n-1]
		writer.pos += n
		return 0
	}
	return _PyUnicodeWriter_WriteStr(ts, writer, s)
}

// encoder_encode_key_value writes the item key: value of the dict dct,
// after the item separator or, for the first item, the indent.
func encoder_encode_key_value(ts *ThreadState, s *PyEncoderObject, writer *PyUnicodeWriter, st *jsonActive, first *bool,
	dct Value, key Value, value Value,
	indent_level int, indent_cache Value,
	item_separator Value) int {
	var keystr Value
	var rv int

	if PyUnicode_Check(key) {
		if (!*first || Is(s.indent, Py_None)) && s.fast_encode != nil && jsonWritePlainKey(writer, asStr(key), asStr(item_separator), asStr(s.key_separator), *first) {
			*first = false
			goto value
		}
		keystr = key
	} else if PyFloat_Check(key) {
		keystr = encoder_encode_float(ts, s, st, key)
	} else if Is(key, Py_True) || Is(key, Py_False) || Is(key, Py_None) {
		/* This must come before the PyLong_Check because
		   True and False are also 1 and 0.*/
		keystr = _encoded_const(ts, key)
	} else if PyLong_Check(key) {
		keystr = PyLong_Type.TpRepr(ts, key)
	} else if s.skipkeys != 0 {
		return 0
	} else {
		PyErr_Format(ts, PyExc_TypeError,
			"keys must be str, int, float, bool or None, "+
				"not %.100s", Py_TYPE(key).TpName)
		return -1
	}

	if keystr.IsNULL() {
		return -1
	}

	if *first {
		*first = false
		if !Is(s.indent, Py_None) {
			if write_newline_indent(ts, writer, indent_level, indent_cache) < 0 {
				return -1
			}
		}
	} else {
		if jsonWriteSeparator(ts, writer, item_separator) < 0 {
			return -1
		}
	}

	rv = encoder_write_string(ts, s, writer, st, keystr)

	if rv < 0 {
		return -1
	}
	if jsonWriteSeparator(ts, writer, s.key_separator) < 0 {
		return -1
	}
value:
	if encoder_listencode_obj(ts, s, writer, st, value, indent_level, indent_cache) < 0 {
		st.flushRaised(ts, s) // the note has the repr of key
		_PyErr_FormatNote(ts, "when serializing %T item %R", dct, key)
		return -1
	}
	return 0
}

// jsonItem is a key of a dict, an exact str, and its value.
type jsonItem struct{ key, value Value }

// jsonSortsKeys reports whether encoder_encode_sorted can write dct: an exact dict
// with exact strs as keys, whose comparison runs no code of the program, and so few
// that the sort needs no look at the interrupts.
func jsonSortsKeys(dct Value) bool {
	if !PyAnyDict_CheckExact(dct) {
		return false
	}
	d := asDict(dct)
	return DK_IS_UNICODE(d.maKeys) && PyDict_GET_SIZE(d) <= 1<<12
}

// encoder_encode_sorted writes the items of dct in the order of their keys. They
// are those that dct has now, as in the list of tuples that C makes and sorts:
// what the encoder calls can change dct.
func encoder_encode_sorted(ts *ThreadState, s *PyEncoderObject, writer *PyUnicodeWriter, st *jsonActive, first *bool,
	dct Value,
	indent_level int, indent_cache Value,
	separator Value) int {
	d := asDict(dct)
	var few [8]jsonItem
	items := few[:0]
	if n := PyDict_GET_SIZE(d); n > len(few) {
		items = make([]jsonItem, 0, n)
	}
	for key, value, pos := dictNextItem(d, 0); pos >= 0; key, value, pos = dictNextItem(d, pos) {
		items = append(items, jsonItem{key, value})
	}
	slices.SortFunc(items, func(a, b jsonItem) int { return unicode_compare(asStr(a.key), asStr(b.key)) })
	for i := range items {
		if encoder_encode_key_value(ts, s, writer, st, first, dct, items[i].key, items[i].value,
			indent_level, indent_cache,
			separator) < 0 {
			return -1
		}
	}
	return 0
}

// encoder_listencode_dict writes the JSON object of the dict dct.
func encoder_listencode_dict(ts *ThreadState, s *PyEncoderObject, writer *PyUnicodeWriter, st *jsonActive,
	dct Value,
	indent_level int, indent_cache Value) int {
	/* Encode Python dict dct a JSON term */
	var ident Value
	var items Value
	var key, value Value
	first := true
	var separator Value

	// Only take the fast path for exact dicts: a subclass may keep its
	// contents outside the dict storage, so PyDict_GET_SIZE could be 0 while
	// the mapping is non-empty (gh-110941).
	if PyAnyDict_CheckExact(dct) && PyDict_GET_SIZE(asDict(dct)) == 0 {
		/* Fast path */
		return PyUnicodeWriter_WriteASCII(ts, writer, "{}")
	}

	inside := false // in st, and not in markers
	if !Is(s.markers, Py_None) {
		var ok bool
		if ident, inside, ok = st.enter(ts, s, dct); !ok {
			goto bail
		}
	}

	if PyUnicodeWriter_WriteChar(ts, writer, '{') != 0 {
		goto bail
	}

	separator = s.item_separator // borrowed reference
	if !Is(s.indent, Py_None) {
		indent_level++
		separator = get_item_separator(ts, s, indent_level, indent_cache)
		if separator.IsNULL() {
			goto bail
		}
	}

	if s.sort_keys != 0 && jsonSortsKeys(dct) {
		if encoder_encode_sorted(ts, s, writer, st, &first, dct, indent_level, indent_cache, separator) < 0 {
			goto bail
		}
	} else if s.sort_keys != 0 || !PyAnyDict_CheckExact(dct) {
		if st.flush(ts, s) != 0 {
			goto bail
		}
		items = PyMapping_Items(ts, dct)
		if items.IsNULL() || (s.sort_keys != 0 && PyList_Sort(ts, items) < 0) {
			goto bail
		}

		for i := 0; i < PyList_GET_SIZE(asList(items)); i++ {
			item := PyList_GET_ITEM(asList(items), i)
			// gh-142831: encoder_encode_key_value() can invoke user code
			// that mutates the items list, invalidating this borrowed ref.

			if !PyTuple_Check(item) || PyTuple_GET_SIZE(asTuple(item)) != 2 {
				PyErr_SetString(ts, PyExc_ValueError, "items must return 2-tuples")
				goto bail
			}

			key = PyTuple_GET_ITEM(asTuple(item), 0)
			value = PyTuple_GET_ITEM(asTuple(item), 1)
			if encoder_encode_key_value(ts, s, writer, st, &first, dct, key, value,
				indent_level, indent_cache,
				separator) < 0 {
				goto bail
			}
		}
		items = NULL // Py_CLEAR(items)

	} else {
		for key, value, pos := dictNextItem(asDict(dct), 0); pos >= 0; key, value, pos = dictNextItem(asDict(dct), pos) {
			// gh-142831: encoder_encode_key_value() can invoke user code
			// that mutates the dict, invalidating these borrowed refs.
			if encoder_encode_key_value(ts, s, writer, st, &first, dct, key, value,
				indent_level, indent_cache,
				separator) < 0 {
				goto bail
			}
		}
	}

	if inside {
		if st.leave(ts, s) != 0 {
			goto bail
		}
	} else if !ident.IsNULL() {
		if PyDict_DelItem(ts, s.markers, ident) != 0 {
			goto bail
		}
		ident = NULL // Py_CLEAR(ident)
	}
	if !Is(s.indent, Py_None) && !first {
		indent_level--
		if write_newline_indent(ts, writer, indent_level, indent_cache) < 0 {
			goto bail
		}
	}

	if PyUnicodeWriter_WriteChar(ts, writer, '}') != 0 {
		goto bail
	}
	return 0

bail:
	return -1
}

// encoder_listencode_list writes the JSON array of the list or tuple seq.
func encoder_listencode_list(ts *ThreadState, s *PyEncoderObject, writer *PyUnicodeWriter, st *jsonActive,
	seq Value,
	indent_level int, indent_cache Value) int {
	var ident Value
	var s_fast Value
	var i int
	var separator Value

	ident = NULL
	if !PyList_CheckExact(seq) && !PyTuple_CheckExact(seq) && st.flush(ts, s) != 0 { // before its __iter__
		return -1
	}
	s_fast = PySequence_Fast(ts, seq, "encoder_listencode_list needs a sequence")
	if s_fast.IsNULL() {
		return -1
	}
	if len(PySequence_Fast_ITEMS(s_fast)) == 0 { // PySequence_Fast_GET_SIZE(s_fast)
		return PyUnicodeWriter_WriteASCII(ts, writer, "[]")
	}

	inside := false // in st, and not in markers
	if !Is(s.markers, Py_None) {
		var ok bool
		if ident, inside, ok = st.enter(ts, s, seq); !ok {
			goto bail
		}
	}

	if PyUnicodeWriter_WriteChar(ts, writer, '[') != 0 {
		goto bail
	}

	separator = s.item_separator // borrowed reference
	if !Is(s.indent, Py_None) {
		indent_level++
		separator = get_item_separator(ts, s, indent_level, indent_cache)
		if separator.IsNULL() ||
			write_newline_indent(ts, writer, indent_level, indent_cache) < 0 {
			goto bail
		}
	}
	// orochi: PySequence_Fast_GET_SIZE(s_fast) and
	// PySequence_Fast_GET_ITEM(s_fast, i), read again on each iteration.
	for i = 0; i < len(PySequence_Fast_ITEMS(s_fast)); i++ {
		obj := PySequence_Fast_ITEMS(s_fast)[i]
		// gh-142831: encoder_listencode_obj() can invoke user code
		// that mutates the sequence, invalidating this borrowed ref.
		if i != 0 {
			if jsonWriteSeparator(ts, writer, separator) < 0 {
				goto bail
			}
		}
		if encoder_listencode_obj(ts, s, writer, st, obj, indent_level, indent_cache) != 0 {
			_PyErr_FormatNote(ts, "when serializing %T item %zd", seq, i)
			goto bail
		}
	}
	if inside {
		if st.leave(ts, s) != 0 {
			goto bail
		}
	} else if !ident.IsNULL() {
		if PyDict_DelItem(ts, s.markers, ident) != 0 {
			goto bail
		}
		ident = NULL // Py_CLEAR(ident)
	}

	if !Is(s.indent, Py_None) {
		indent_level--
		if write_newline_indent(ts, writer, indent_level, indent_cache) < 0 {
			goto bail
		}
	}

	if PyUnicodeWriter_WriteChar(ts, writer, ']') != 0 {
		goto bail
	}
	return 0

bail:
	return -1
}

const encoder_doc = "Encoder(markers, default, encoder, indent, key_separator, item_separator, sort_keys, skipkeys, allow_nan)"

// PyEncoderType_spec is the spec of _json.Encoder.
var PyEncoderType_spec = PyType_Spec{
	name:      "_json.Encoder",
	basicsize: 80, // sizeof(PyEncoderObject)
	flags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
	slots: func(t *TypeObject) {
		t.TpDoc = encoder_doc
		t.TpCall = encoder_tp_call
		t.TpMembers = encoder_members
		t.TpNew = encoder_new
	},
	layout: layoutOf[PyEncoderObject](0),
}

// speedups_methods are the functions of the _json module.
var speedups_methods = []PyMethodDef{
	{MlName: "encode_basestring_ascii",
		MlMeth:  methO(py_encode_basestring_ascii),
		MlFlags: METH_O,
		MlDoc:   py_encode_basestring_ascii__doc__},
	{MlName: "encode_basestring",
		MlMeth:  methO(py_encode_basestring),
		MlFlags: METH_O,
		MlDoc:   py_encode_basestring__doc__},
	{MlName: "scanstring",
		MlMeth:  methFastcall(py_scanstring),
		MlFlags: METH_FASTCALL,
		MlDoc:   py_scanstring__doc__},
}

// json_module_doc is C's module_doc (orochi: see the header).
const json_module_doc = "json speedups\n"

// _json_exec adds the types make_scanner and make_encoder to the module.
func _json_exec(ts *ThreadState, module Value) int {
	PyScannerType := PyType_FromModuleAndSpec(ts, NULL, &PyScannerType_spec, nil)
	if PyScannerType == nil || PyModule_Add(ts, module, "make_scanner", typeValue(PyScannerType)) < 0 {
		return -1
	}

	PyEncoderType := PyType_FromModuleAndSpec(ts, NULL, &PyEncoderType_spec, nil)
	if PyEncoderType == nil || PyModule_Add(ts, module, "make_encoder", typeValue(PyEncoderType)) < 0 {
		return -1
	}

	return 0
}

// jsonmodule is the definition of the _json module (C's _json_slots hold
// its exec function; orochi: see the header for the other two slots).
var jsonmodule = PyModuleDef{
	MName:    "_json",
	MDoc:     json_module_doc,
	MMethods: speedups_methods,
	MExec:    _json_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit__json makes the _json module.
func PyInit__json(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &jsonmodule)
}

func init() {

	PyImport_AppendInittab("_json", PyInit__json)
}
