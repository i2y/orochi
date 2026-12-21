// Translates Modules/_json.c of CPython 3.15.3: the built-in module _json,
// the accelerator of the json package: scanstring (json.decoder's
// c_scanstring), encode_basestring and encode_basestring_ascii
// (json.encoder's c_encode_basestring and c_encode_basestring_ascii), and
// the types _json.Scanner (make_scanner, json.scanner's c_make_scanner)
// and _json.Encoder (make_encoder, json.encoder's c_make_encoder). _json.c
// has no Argument Clinic file in 3.14.6: it parses its arguments with
// PyArg_ParseTuple and PyArg_ParseTupleAndKeywords.
//
// orochi: how this differs from CPython:
//   - The types of the module are static types, shared by all interpreters
//     (registerStaticType), with CPython's names, slots, flags (without
//     Py_TPFLAGS_HEAPTYPE), sizes and docstrings. CPython makes them
//     heap types per module object with PyType_FromSpec, which orochi does
//     not have yet. So their __flags__ lack Py_TPFLAGS_HEAPTYPE, __module__
//     is not in their __dict__, and every _json module object of every
//     interpreter has the same types. PyType_Ready makes a static type
//     immutable (Py_TPFLAGS_IMMUTABLETYPE), so setting or deleting an
//     attribute of _json.make_scanner or _json.make_encoder raises
//     TypeError ("cannot set 'x' attribute of immutable type
//     '_json.Scanner'"), which CPython's mutable heap types allow.
//   - encoder_new compares the C function of a builtin function encoder
//     (PyCFunction_GetFunction) with py_encode_basestring_ascii and
//     py_encode_basestring to find its fast_encode. Go functions cannot be
//     compared, so it compares the PyMethodDef of the builtin function with
//     the two entries of speedups_methods that hold them, which every
//     _json.encode_basestring_ascii and _json.encode_basestring points to
//     (PyModule_FromDef keeps a pointer to the entry) and which are the
//     only PyMethodDefs of those functions.
//   - fast_encode and encoder_write_string are those of CPython's main
//     branch, commit dec624e0afe6 (gh-135336), with the change of commit
//     b7e1d51e6b07 (gh-148241) for subclasses of str: write_escaped_ascii
//     and write_escaped_unicode write a string that needs no escape to the
//     writer between its quotes, where 3.14 makes the escaped str and then
//     writes it, which writes the same text. The text is the same in every
//     case, no Python code is called (the characters of a subclass of str
//     are read directly, as 3.14's ascii_escape_unicode and escape_unicode
//     read them), and the errors are the same.
//   - PyLong_FromVoidPtr(obj), the key of obj in markers, is
//     builtin_id_of(obj), the id() of obj, which is its address in orochi
//     as in CPython (see bltinmodule.go).
//   - raise_errmsg calls JSONDecodeError with the three objects that
//     PyObject_CallFunction's format "zOn" makes (PyObject_CallFunctionObjArgs).
//     PyErr_SetObject takes the exception as a *TypeObject in orochi, so
//     raise_errmsg raises _PyErr_SetObject's SystemError itself for a
//     JSONDecodeError that is not a type (as _PyErr_SetNoneValue does in
//     ceval_gil.go). Like C, raise_errmsg imports json.decoder: while
//     orochi cannot import Lib/json (it has no importer of source files
//     yet), the import fails unless sys.modules has json and json.decoder
//     (PyImport_Import imports the package json too), and the error of the
//     import (ModuleNotFoundError: No module named 'json') is raised in
//     place of JSONDecodeError, which is what C does when the import fails.
//   - _Py_EnterRecursiveCall counts calls (ceval.go), where CPython
//     measures the C stack: a document or an object nested too deep raises
//     RecursionError at another depth, with the message "maximum recursion
//     depth exceeded while decoding a JSON array from a unicode string"
//     where CPython says "Stack overflow (used N kB) while decoding a JSON
//     array from a unicode string".
//   - The code units of a str are read from its Go string (PyUnicode_READ),
//     and a new str is filled through the slice of its code units. The
//     macro ENCODE_OUTPUT of escape_unicode, which C expands once per kind
//     of the output, is a generic function, and the macros S_CHAR and
//     IS_WHITESPACE are functions. C's output[chars++] = c is a call of a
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
	var i int
	var chars int
	var rval *StrObject
	var output []byte

	rval = PyUnicode_New(ts, output_size, 127)
	if rval == nil {
		return NULL
	}
	output = PyUnicode_1BYTE_DATA(rval)
	chars = 0
	output[chars] = '"'
	chars++
	for i = 0; i < input_chars; i++ {
		c := PyUnicode_READ(kind, input, i)
		if S_CHAR(c) {
			output[chars] = byte(c)
			chars++
		} else {
			chars = ascii_escape_unichar(c, output, chars)
		}
	}
	output[chars] = '"'
	chars++
	return rval.value()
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

	output_size := ascii_escape_size(ts, input, kind, input_chars)
	if output_size < 0 {
		return -1
	}

	if output_size == input_chars+2 {
		/* No need to escape anything */
		if PyUnicodeWriter_WriteChar(ts, writer, '"') < 0 {
			return -1
		}
		// gh-148241: Avoid PyUnicodeWriter_WriteStr() which calls str(obj)
		// on str subclasses
		// assert(PyUnicode_IS_ASCII(pystr))
		if PyUnicodeWriter_WriteASCII(ts, writer, input) < 0 {
			return -1
		}
		return PyUnicodeWriter_WriteChar(ts, writer, '"')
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
	var i int
	var output_size int

	/* Compute the output size */
	for i, output_size = 0, 2; i < input_chars; i++ {
		c := PyUnicode_READ(kind, input, i)
		var d int
		switch c {
		case '\\', '"', '\b', '\f',
			'\n', '\r', '\t':
			d = 2
		default:
			if c <= 0x1f {
				d = 6
			} else {
				d = 1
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
		ENCODE_OUTPUT(output, kind, input, input_chars)
	} else if kind == PyUnicode_2BYTE_KIND {
		output := PyUnicode_2BYTE_DATA(rval)
		ENCODE_OUTPUT(output, kind, input, input_chars)
	} else {
		output := PyUnicode_4BYTE_DATA(rval)
		ENCODE_OUTPUT(output, kind, input, input_chars)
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

	output_size := escape_size(ts, input, kind, input_chars)
	if output_size < 0 {
		return -1
	}

	if output_size == input_chars+2 {
		/* No need to escape anything */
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
// of the input_chars code points of input, of kind kind, into output.
func ENCODE_OUTPUT[T ucs](output []T, kind int, input string, input_chars int) {
	var i, chars int
	put := func(c rune) { // output[chars++] = c
		output[chars] = T(c)
		chars++
	}
	chars = 0
	put('"')
	for i = 0; i < input_chars; i++ {
		c := PyUnicode_READ(kind, input, i)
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
	for next = end; next < len(data); next++ {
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

	writer := PyUnicodeWriter_Create(ts, 0)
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

// _parse_object_unicode returns the JSON object of pystr whose opening
// brace is at idx-1, through the hooks of s.
func _parse_object_unicode(ts *ThreadState, s *PyScannerObject, memo Value, pystr Value, idx int, next_idx_ptr *int) Value {
	/* Read a JSON object from PyUnicode pystr.
	   idx is the index of the first character after the opening curly brace.
	   *next_idx_ptr is a return-by-reference index to the first character after
	       the closing curly brace.

	   Returns a new PyObject (usually a dict, but object_hook can change that)
	*/
	var str string
	var kind int
	var end_idx int
	var val Value
	var rval Value
	var key Value
	has_pairs_hook := !Is(s.object_pairs_hook, Py_None)
	var next_idx int
	var comma_idx int

	str = asStr(pystr).data // PyUnicode_DATA(pystr)
	kind = PyUnicode_KIND(asStr(pystr))
	end_idx = PyUnicode_GET_LENGTH(asStr(pystr)) - 1

	if has_pairs_hook {
		rval = PyList_New(0).value()
	} else {
		rval = PyDict_New()
	}
	if rval.IsNULL() {
		return NULL
	}

	/* skip whitespace after { */
	for idx <= end_idx && IS_WHITESPACE(PyUnicode_READ(kind, str, idx)) {
		idx++
	}

	/* only loop if the object is non-empty */
	if idx > end_idx || PyUnicode_READ(kind, str, idx) != '}' {
		for {
			var memokey Value

			/* read key */
			if idx > end_idx || PyUnicode_READ(kind, str, idx) != '"' {
				raise_errmsg(ts, "Expecting property name enclosed in double quotes", pystr, idx)
				goto bail
			}
			key = scanstring_unicode(ts, pystr, idx+1, int(s.strict), &next_idx)
			if key.IsNULL() {
				goto bail
			}
			if PyDict_SetDefaultRef(ts, memo, key, key, &memokey) < 0 {
				goto bail
			}
			key = memokey // Py_SETREF(key, memokey)
			idx = next_idx

			/* skip whitespace between key and : delimiter, read :, skip whitespace */
			for idx <= end_idx && IS_WHITESPACE(PyUnicode_READ(kind, str, idx)) {
				idx++
			}
			if idx > end_idx || PyUnicode_READ(kind, str, idx) != ':' {
				raise_errmsg(ts, "Expecting ':' delimiter", pystr, idx)
				goto bail
			}
			idx++
			for idx <= end_idx && IS_WHITESPACE(PyUnicode_READ(kind, str, idx)) {
				idx++
			}

			/* read any JSON term */
			val = scan_once_unicode(ts, s, memo, pystr, idx, &next_idx)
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
				if PyDict_SetItem(ts, rval, key, val) < 0 {
					goto bail
				}
				key = NULL // Py_CLEAR(key)
				val = NULL // Py_CLEAR(val)
			}
			idx = next_idx

			/* skip whitespace before } or , */
			for idx <= end_idx && IS_WHITESPACE(PyUnicode_READ(kind, str, idx)) {
				idx++
			}

			/* bail if the object is closed or we didn't get the , delimiter */
			if idx <= end_idx && PyUnicode_READ(kind, str, idx) == '}' {
				break
			}
			if idx > end_idx || PyUnicode_READ(kind, str, idx) != ',' {
				raise_errmsg(ts, "Expecting ',' delimiter", pystr, idx)
				goto bail
			}
			comma_idx = idx
			idx++

			/* skip whitespace after , delimiter */
			for idx <= end_idx && IS_WHITESPACE(PyUnicode_READ(kind, str, idx)) {
				idx++
			}

			if idx <= end_idx && PyUnicode_READ(kind, str, idx) == '}' {
				raise_errmsg(ts, "Illegal trailing comma before end of object", pystr, comma_idx)
				goto bail
			}
		}
	}

	*next_idx_ptr = idx + 1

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
func _parse_array_unicode(ts *ThreadState, s *PyScannerObject, memo Value, pystr Value, idx int, next_idx_ptr *int) Value {
	/* Read a JSON array from PyUnicode pystr.
	   idx is the index of the first character after the opening brace.
	   *next_idx_ptr is a return-by-reference index to the first character after
	       the closing brace.

	   Returns a new PyList
	*/
	var str string
	var kind int
	var end_idx int
	var val Value
	var rval Value
	var next_idx int
	var comma_idx int

	rval = PyList_New(0).value()
	if rval.IsNULL() {
		return NULL
	}

	str = asStr(pystr).data // PyUnicode_DATA(pystr)
	kind = PyUnicode_KIND(asStr(pystr))
	end_idx = PyUnicode_GET_LENGTH(asStr(pystr)) - 1

	/* skip whitespace after [ */
	for idx <= end_idx && IS_WHITESPACE(PyUnicode_READ(kind, str, idx)) {
		idx++
	}

	/* only loop if the array is non-empty */
	if idx > end_idx || PyUnicode_READ(kind, str, idx) != ']' {
		for {

			/* read any JSON term  */
			val = scan_once_unicode(ts, s, memo, pystr, idx, &next_idx)
			if val.IsNULL() {
				goto bail
			}

			if PyList_Append(ts, rval, val) == -1 {
				goto bail
			}

			val = NULL // Py_CLEAR(val)
			idx = next_idx

			/* skip whitespace between term and , */
			for idx <= end_idx && IS_WHITESPACE(PyUnicode_READ(kind, str, idx)) {
				idx++
			}

			/* bail if the array is closed or we didn't get the , delimiter */
			if idx <= end_idx && PyUnicode_READ(kind, str, idx) == ']' {
				break
			}
			if idx > end_idx || PyUnicode_READ(kind, str, idx) != ',' {
				raise_errmsg(ts, "Expecting ',' delimiter", pystr, idx)
				goto bail
			}
			comma_idx = idx
			idx++

			/* skip whitespace after , */
			for idx <= end_idx && IS_WHITESPACE(PyUnicode_READ(kind, str, idx)) {
				idx++
			}

			if idx <= end_idx && PyUnicode_READ(kind, str, idx) == ']' {
				raise_errmsg(ts, "Illegal trailing comma before end of array", pystr, comma_idx)
				goto bail
			}
		}
	}

	/* verify that idx < end_idx, PyUnicode_READ(kind, str, idx) should be ']' */
	if idx > end_idx || PyUnicode_READ(kind, str, idx) != ']' {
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

// _match_number_unicode returns the JSON number of pystr at start, through
// parse_int or parse_float when they are not int and float, or raises
// StopIteration(start) when there is none.
func _match_number_unicode(ts *ThreadState, s *PyScannerObject, pystr Value, start int, next_idx_ptr *int) Value {
	/* Read a JSON number from PyUnicode pystr.
	   idx is the index of the first character of the number
	   *next_idx_ptr is a return-by-reference index to the first character after
	       the number.

	   Returns a new PyObject representation of that number:
	       PyLong, or PyFloat.
	       May return other types if parse_int or parse_float are set
	*/
	var str string
	var kind int
	var end_idx int
	idx := start
	is_float := 0
	var rval Value
	var numstr Value
	var custom_func Value

	str = asStr(pystr).data // PyUnicode_DATA(pystr)
	kind = PyUnicode_KIND(asStr(pystr))
	end_idx = PyUnicode_GET_LENGTH(asStr(pystr)) - 1

	/* read a sign if it's there, make sure it's not the end of the string */
	if PyUnicode_READ(kind, str, idx) == '-' {
		idx++
		if idx > end_idx {
			raise_stop_iteration(ts, start)
			return NULL
		}
	}

	if PyUnicode_READ(kind, str, idx) >= '1' && PyUnicode_READ(kind, str, idx) <= '9' {
		/* read as many integer digits as we find as long as it doesn't start with 0 */
		idx++
		for idx <= end_idx && PyUnicode_READ(kind, str, idx) >= '0' && PyUnicode_READ(kind, str, idx) <= '9' {
			idx++
		}
	} else if PyUnicode_READ(kind, str, idx) == '0' {
		/* if it starts with 0 we only expect one integer digit */
		idx++
	} else {
		/* no integer digits, error */
		raise_stop_iteration(ts, start)
		return NULL
	}

	/* if the next char is '.' followed by a digit then read all float digits */
	if idx < end_idx && PyUnicode_READ(kind, str, idx) == '.' && PyUnicode_READ(kind, str, idx+1) >= '0' && PyUnicode_READ(kind, str, idx+1) <= '9' {
		is_float = 1
		idx += 2
		for idx <= end_idx && PyUnicode_READ(kind, str, idx) >= '0' && PyUnicode_READ(kind, str, idx) <= '9' {
			idx++
		}
	}

	/* if the next char is 'e' or 'E' then maybe read the exponent (or backtrack) */
	if idx < end_idx && (PyUnicode_READ(kind, str, idx) == 'e' || PyUnicode_READ(kind, str, idx) == 'E') {
		e_start := idx
		idx++

		/* read an exponent sign if present */
		if idx < end_idx && (PyUnicode_READ(kind, str, idx) == '-' || PyUnicode_READ(kind, str, idx) == '+') {
			idx++
		}

		/* read all digits */
		for idx <= end_idx && PyUnicode_READ(kind, str, idx) >= '0' && PyUnicode_READ(kind, str, idx) <= '9' {
			idx++
		}

		/* if we got a digit, then parse as float. if not, backtrack */
		if PyUnicode_READ(kind, str, idx-1) >= '0' && PyUnicode_READ(kind, str, idx-1) <= '9' {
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
		var i, n int
		var buf []byte
		/* Straight conversion to ASCII, to avoid costly conversion of
		   decimal unicode digits (which cannot appear here) */
		n = idx - start
		// orochi: numstr = PyBytes_FromStringAndSize(NULL, n), whose
		// buffer buf is filled in before the bytes object is made.
		buf = make([]byte, n)
		for i = 0; i < n; i++ {
			buf[i] = byte(PyUnicode_READ(kind, str, i+start))
		}
		numstr = PyBytes_FromStringAndSize(string(buf))
		if is_float != 0 {
			rval = PyFloat_FromString(ts, numstr)
		} else {
			rval, _ = PyLong_FromString(ts, PyBytes_AS_STRING(numstr), 10)
		}
	}
	*next_idx_ptr = idx
	return rval
}

// scan_once_unicode returns the JSON term of pystr at idx, or raises
// StopIteration(idx) when there is none.
func scan_once_unicode(ts *ThreadState, s *PyScannerObject, memo Value, pystr Value, idx int, next_idx_ptr *int) Value {
	/* Read one JSON term (of any kind) from PyUnicode pystr.
	   idx is the index of the first character of the term
	   *next_idx_ptr is a return-by-reference index to the first character after
	       the number.

	   Returns a new PyObject representation of the term.
	*/
	var res Value
	var str string
	var kind int
	var length int

	str = asStr(pystr).data // PyUnicode_DATA(pystr)
	kind = PyUnicode_KIND(asStr(pystr))
	length = PyUnicode_GET_LENGTH(asStr(pystr))

	if idx < 0 {
		PyErr_SetString(ts, PyExc_ValueError, "idx cannot be negative")
		return NULL
	}
	if idx >= length {
		raise_stop_iteration(ts, idx)
		return NULL
	}

	switch PyUnicode_READ(kind, str, idx) {
	case '"':
		/* string */
		return scanstring_unicode(ts, pystr, idx+1, int(s.strict), next_idx_ptr)
	case '{':
		/* object */
		if _Py_EnterRecursiveCall(ts, " while decoding a JSON object "+
			"from a unicode string") != 0 {
			return NULL
		}
		res = _parse_object_unicode(ts, s, memo, pystr, idx+1, next_idx_ptr)
		_Py_LeaveRecursiveCall(ts)
		return res
	case '[':
		/* array */
		if _Py_EnterRecursiveCall(ts, " while decoding a JSON array "+
			"from a unicode string") != 0 {
			return NULL
		}
		res = _parse_array_unicode(ts, s, memo, pystr, idx+1, next_idx_ptr)
		_Py_LeaveRecursiveCall(ts)
		return res
	case 'n':
		/* null */
		if (idx+3 < length) && PyUnicode_READ(kind, str, idx+1) == 'u' && PyUnicode_READ(kind, str, idx+2) == 'l' && PyUnicode_READ(kind, str, idx+3) == 'l' {
			*next_idx_ptr = idx + 4
			return Py_None
		}
	case 't':
		/* true */
		if (idx+3 < length) && PyUnicode_READ(kind, str, idx+1) == 'r' && PyUnicode_READ(kind, str, idx+2) == 'u' && PyUnicode_READ(kind, str, idx+3) == 'e' {
			*next_idx_ptr = idx + 4
			return Py_True
		}
	case 'f':
		/* false */
		if (idx+4 < length) && PyUnicode_READ(kind, str, idx+1) == 'a' &&
			PyUnicode_READ(kind, str, idx+2) == 'l' &&
			PyUnicode_READ(kind, str, idx+3) == 's' &&
			PyUnicode_READ(kind, str, idx+4) == 'e' {
			*next_idx_ptr = idx + 5
			return Py_False
		}
	case 'N':
		/* NaN */
		if (idx+2 < length) && PyUnicode_READ(kind, str, idx+1) == 'a' &&
			PyUnicode_READ(kind, str, idx+2) == 'N' {
			return _parse_constant(ts, s, "NaN", idx, next_idx_ptr)
		}
	case 'I':
		/* Infinity */
		if (idx+7 < length) && PyUnicode_READ(kind, str, idx+1) == 'n' &&
			PyUnicode_READ(kind, str, idx+2) == 'f' &&
			PyUnicode_READ(kind, str, idx+3) == 'i' &&
			PyUnicode_READ(kind, str, idx+4) == 'n' &&
			PyUnicode_READ(kind, str, idx+5) == 'i' &&
			PyUnicode_READ(kind, str, idx+6) == 't' &&
			PyUnicode_READ(kind, str, idx+7) == 'y' {
			return _parse_constant(ts, s, "Infinity", idx, next_idx_ptr)
		}
	case '-':
		/* -Infinity */
		if (idx+8 < length) && PyUnicode_READ(kind, str, idx+1) == 'I' &&
			PyUnicode_READ(kind, str, idx+2) == 'n' &&
			PyUnicode_READ(kind, str, idx+3) == 'f' &&
			PyUnicode_READ(kind, str, idx+4) == 'i' &&
			PyUnicode_READ(kind, str, idx+5) == 'n' &&
			PyUnicode_READ(kind, str, idx+6) == 'i' &&
			PyUnicode_READ(kind, str, idx+7) == 't' &&
			PyUnicode_READ(kind, str, idx+8) == 'y' {
			return _parse_constant(ts, s, "-Infinity", idx, next_idx_ptr)
		}
	}
	/* Didn't find a string, object, array, or named constant. Look for a number. */
	return _match_number_unicode(ts, s, pystr, idx, next_idx_ptr)
}

// scanner_call is the tp_call of _json.Scanner: scan_once(string, idx)
// returns (term, end).
func scanner_call(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	/* Python callable interface to scan_once_{str,unicode} */
	var pystr Value
	var rval Value
	var idx int
	next_idx := -1
	kwlist := []string{"string", "idx"}
	if !PyArg_ParseTupleAndKeywords(ts, args, kwds, "On:scan_once", kwlist, &pystr, &idx) {
		return NULL
	}

	if !PyUnicode_Check(pystr) {
		PyErr_Format(ts, PyExc_TypeError,
			"first argument must be a string, not %.80s",
			Py_TYPE(pystr).TpName)
		return NULL
	}

	memo := PyDict_New()
	if memo.IsNULL() {
		return NULL
	}
	rval = scan_once_unicode(ts, PyScannerObject_CAST(self),
		memo, pystr, idx, &next_idx)
	if rval.IsNULL() {
		return NULL
	}
	return _build_rval_index_tuple(rval, next_idx)
}

// scanner_tp_call is the TpCall of _json.Scanner: scanner_call with a
// tuple and a dict (orochi: see the header).
func scanner_tp_call(ts *ThreadState, callable Value, args []Value, kwnames *TupleObject) Value {
	return callTupleDict(ts, scanner_call, callable, args, kwnames)
}

// scanner_is_314_decoder reports whether the error set is an
// AttributeError and ctx is an instance of json.decoder.JSONDecoder, the
// class of the embedded 3.14 standard library, which has no array_hook.
// It reads only the types of ctx's MRO and raises nothing.
func scanner_is_314_decoder(ts *ThreadState, ctx Value) bool {
	if !PyErr_ExceptionMatches(ts, PyExc_AttributeError) {
		return false
	}
	mro := lookup_tp_mro(Py_TYPE(ctx))
	if mro == nil {
		return false
	}
	for i := 0; i < PyTuple_GET_SIZE(mro); i++ {
		t := asType(PyTuple_GET_ITEM(mro, i))
		if t.TpFlags&Py_TPFLAGS_HEAPTYPE == 0 || t.TpName != "JSONDecoder" {
			continue
		}
		module := PyDict_GetItemString(ts, lookup_tp_dict(ts, t).value(), "__module__")
		if !module.IsNULL() && PyUnicode_Check(module) && PyUnicode_EqualToUTF8(module, "json.decoder") {
			return true
		}
	}
	return false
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
		// orochi: until the standard library is switched, the embedded
		// json.decoder is 3.14's, whose JSONDecoder does not set the
		// array_hook that 3.15's sets to None by default: a JSONDecoder
		// without the attribute has the hook that 3.15's would have.
		if !scanner_is_314_decoder(ts, ctx) {
			goto bail
		}
		PyErr_Clear(ts)
		s.array_hook = Py_None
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

// PyScannerType is _json.Scanner (C's PyScannerType_slots and
// PyScannerType_spec; orochi: a static type, see the header and init).
var PyScannerType TypeObject

// encoder_new is make_encoder(markers, default, encoder, indent,
// key_separator, item_separator, sort_keys, skipkeys, allow_nan).
func encoder_new(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	kwlist := []string{"markers", "default", "encoder", "indent", "key_separator", "item_separator", "sort_keys", "skipkeys", "allow_nan"}

	var s *PyEncoderObject
	var markers, defaultfn, encoder, indent, key_separator Value
	var item_separator Value
	var sort_keys, skipkeys, allow_nan int

	if !PyArg_ParseTupleAndKeywords(ts, args, kwds, "OOOOUUppp:make_encoder", kwlist,
		&markers, &defaultfn, &encoder, &indent,
		&key_separator, &item_separator,
		&sort_keys, &skipkeys, &allow_nan) {
		return NULL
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

	writer := PyUnicodeWriter_Create(ts, 0)
	if writer == nil {
		return NULL
	}

	var indent_cache Value
	if !Is(self.indent, Py_None) {
		indent_cache = create_indent_cache(ts, self, indent_level)
		if indent_cache.IsNULL() {
			PyUnicodeWriter_Discard(writer)
			return NULL
		}
	}
	indent_level = 0
	if encoder_listencode_obj(ts, self, writer, obj, indent_level, indent_cache) != 0 {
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
	return callTupleDict(ts, encoder_call, callable, args, kwnames)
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
func encoder_encode_float(ts *ThreadState, s *PyEncoderObject, obj Value) Value {
	/* Return the JSON representation of a PyFloat. */
	i := PyFloat_AS_DOUBLE(obj)
	if !isfinite(i) {
		if s.allow_nan == 0 {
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
func encoder_write_string(ts *ThreadState, s *PyEncoderObject, writer *PyUnicodeWriter, obj Value) int {
	/* Return the JSON representation of a string */
	var encoded Value

	if s.fast_encode != nil {
		return s.fast_encode(ts, writer, obj)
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

// encoder_listencode_obj writes the JSON text of obj.
func encoder_listencode_obj(ts *ThreadState, s *PyEncoderObject, writer *PyUnicodeWriter,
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
		return encoder_write_string(ts, s, writer, obj)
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
		encoded := encoder_encode_float(ts, s, obj)
		if encoded.IsNULL() {
			return -1
		}
		return _steal_accumulate(ts, writer, encoded)
	} else if PyList_Check(obj) || PyTuple_Check(obj) {
		if _Py_EnterRecursiveCall(ts, " while encoding a JSON object") != 0 {
			return -1
		}
		rv = encoder_listencode_list(ts, s, writer, obj, indent_level, indent_cache)
		_Py_LeaveRecursiveCall(ts)
		return rv
	} else if PyAnyDict_Check(obj) {
		if _Py_EnterRecursiveCall(ts, " while encoding a JSON object") != 0 {
			return -1
		}
		rv = encoder_listencode_dict(ts, s, writer, obj, indent_level, indent_cache)
		_Py_LeaveRecursiveCall(ts)
		return rv
	} else {
		var ident Value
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

		if _Py_EnterRecursiveCall(ts, " while encoding a JSON object") != 0 {
			return -1
		}
		rv = encoder_listencode_obj(ts, s, writer, newobj, indent_level, indent_cache)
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

// encoder_encode_key_value writes the item key: value of the dict dct,
// after the item separator or, for the first item, the indent.
func encoder_encode_key_value(ts *ThreadState, s *PyEncoderObject, writer *PyUnicodeWriter, first *bool,
	dct Value, key Value, value Value,
	indent_level int, indent_cache Value,
	item_separator Value) int {
	var keystr Value
	var rv int

	if PyUnicode_Check(key) {
		keystr = key
	} else if PyFloat_Check(key) {
		keystr = encoder_encode_float(ts, s, key)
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
		if _PyUnicodeWriter_WriteStr(ts, writer, asStr(item_separator)) < 0 {
			return -1
		}
	}

	rv = encoder_write_string(ts, s, writer, keystr)

	if rv < 0 {
		return -1
	}
	if _PyUnicodeWriter_WriteStr(ts, writer, asStr(s.key_separator)) < 0 {
		return -1
	}
	if encoder_listencode_obj(ts, s, writer, value, indent_level, indent_cache) < 0 {
		_PyErr_FormatNote(ts, "when serializing %T item %R", dct, key)
		return -1
	}
	return 0
}

// encoder_listencode_dict writes the JSON object of the dict dct.
func encoder_listencode_dict(ts *ThreadState, s *PyEncoderObject, writer *PyUnicodeWriter,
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

	if !Is(s.markers, Py_None) {
		var has_key int
		ident = builtin_id_of(dct) // PyLong_FromVoidPtr(dct)
		if ident.IsNULL() {
			goto bail
		}
		has_key = PyDict_Contains(ts, s.markers, ident)
		if has_key != 0 {
			if has_key != -1 {
				PyErr_SetString(ts, PyExc_ValueError, "Circular reference detected")
			}
			goto bail
		}
		if PyDict_SetItem(ts, s.markers, ident, dct) != 0 {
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

	if s.sort_keys != 0 || !PyAnyDict_CheckExact(dct) {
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
			if encoder_encode_key_value(ts, s, writer, &first, dct, key, value,
				indent_level, indent_cache,
				separator) < 0 {
				goto bail
			}
		}
		items = NULL // Py_CLEAR(items)

	} else {
		pos := 0
		for PyDict_Next(dct, &pos, &key, &value) {
			// gh-142831: encoder_encode_key_value() can invoke user code
			// that mutates the dict, invalidating these borrowed refs.
			if encoder_encode_key_value(ts, s, writer, &first, dct, key, value,
				indent_level, indent_cache,
				separator) < 0 {
				goto bail
			}
		}
	}

	if !ident.IsNULL() {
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
func encoder_listencode_list(ts *ThreadState, s *PyEncoderObject, writer *PyUnicodeWriter,
	seq Value,
	indent_level int, indent_cache Value) int {
	var ident Value
	var s_fast Value
	var i int
	var separator Value

	ident = NULL
	s_fast = PySequence_Fast(ts, seq, "encoder_listencode_list needs a sequence")
	if s_fast.IsNULL() {
		return -1
	}
	if len(PySequence_Fast_ITEMS(s_fast)) == 0 { // PySequence_Fast_GET_SIZE(s_fast)
		return PyUnicodeWriter_WriteASCII(ts, writer, "[]")
	}

	if !Is(s.markers, Py_None) {
		var has_key int
		ident = builtin_id_of(seq) // PyLong_FromVoidPtr(seq)
		if ident.IsNULL() {
			goto bail
		}
		has_key = PyDict_Contains(ts, s.markers, ident)
		if has_key != 0 {
			if has_key != -1 {
				PyErr_SetString(ts, PyExc_ValueError, "Circular reference detected")
			}
			goto bail
		}
		if PyDict_SetItem(ts, s.markers, ident, seq) != 0 {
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
			if _PyUnicodeWriter_WriteStr(ts, writer, asStr(separator)) < 0 {
				goto bail
			}
		}
		if encoder_listencode_obj(ts, s, writer, obj, indent_level, indent_cache) != 0 {
			_PyErr_FormatNote(ts, "when serializing %T item %zd", seq, i)
			goto bail
		}
	}
	if !ident.IsNULL() {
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

// PyEncoderType is _json.Encoder (C's PyEncoderType_slots and
// PyEncoderType_spec; orochi: a static type, see the header and init).
var PyEncoderType TypeObject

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
	// orochi: PyType_FromSpec(&PyScannerType_spec) and
	// PyType_FromSpec(&PyEncoderType_spec) are the static types (see the
	// header).
	if PyModule_Add(ts, module, "make_scanner", typeValue(&PyScannerType)) < 0 {
		return -1
	}

	if PyModule_Add(ts, module, "make_encoder", typeValue(&PyEncoderType)) < 0 {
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
	// PyScannerType_slots and PyScannerType_spec.
	PyScannerType = TypeObject{
		TpName:      "_json.Scanner",
		TpBasicsize: 72, // sizeof(PyScannerObject)
		TpDoc:       scanner_doc,
		// Py_tp_dealloc, Py_tp_traverse and Py_tp_clear: see the header.
		TpCall:    scanner_tp_call,
		TpMembers: json_scanner_members,
		TpNew:     scanner_new,
		TpFlags:   Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		layout:    layoutOf[PyScannerObject](0),
	}

	// PyEncoderType_slots and PyEncoderType_spec.
	PyEncoderType = TypeObject{
		TpName:      "_json.Encoder",
		TpBasicsize: 80, // sizeof(PyEncoderObject)
		TpDoc:       encoder_doc,
		// Py_tp_dealloc, Py_tp_traverse and Py_tp_clear: see the header.
		TpCall:    encoder_tp_call,
		TpMembers: encoder_members,
		TpNew:     encoder_new,
		TpFlags:   Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		layout:    layoutOf[PyEncoderObject](0),
	}

	registerStaticType(&PyScannerType)
	registerStaticType(&PyEncoderType)

	PyImport_AppendInittab("_json", PyInit__json)
}
