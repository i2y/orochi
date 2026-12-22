//go:build darwin || linux

// Translates Modules/_io/textio.c of CPython 3.14.6, with the argument
// parsing of Modules/_io/clinic/textio.c.h before each function it parses
// for: _io._TextIOBase, _io.IncrementalNewlineDecoder and
// _io.TextIOWrapper ("An implementation of Text I/O as defined by PEP 3116
// - "New I/O""), with _PyIncrementalNewlineDecoder_decode and
// _PyIO_find_line_ending, which stringio.go also uses.
//
// orochi: how this differs from CPython:
//   - The types are static types (see iomodule.go's header).
//     IncrementalNewlineDecoder names object_new as its tp_new, as
//     iobase.go's _IOBase does: CPython's heap type inherits object's, but
//     a static type whose base is object would get
//     Py_TPFLAGS_DISALLOW_INSTANTIATION (type_ready_set_new). So its
//     __dict__ has a __new__, where CPython's has none.
//   - incrementalnewlinedecoder_traverse/_clear/_dealloc and
//     textiowrapper_traverse/_clear/_dealloc are left out: there is no
//     reference counting or deallocation. textiowrapper_dealloc set
//     _finalizing and closed a collected wrapper through
//     _PyIOBase_finalize; orochi's iobase_finalize (tp_finalize, which
//     finalize.go calls, see iobase.go) sets _finalizing, as that does, and
//     closes the wrapper, so a TextIOWrapper that is dropped with pending
//     writes writes them when Go's collector next runs.
//   - Critical sections are gone (orochi runs one thread at a time).
//   - The macros CHECK_ATTACHED, CHECK_ATTACHED_INT and
//     CHECK_INITIALIZED_DECODER are functions that report false with the
//     exception set. CHECK_CLOSED and CHECK_INITIALIZED are
//     textio_CHECK_CLOSED and textio_CHECK_INITIALIZED, and _unsupported is
//     _textio_unsupported: the package is one namespace, and stringio.c
//     (and other _io files) have macros of those names, stdio.go an
//     _unsupported.
//   - Calls with format strings (_PyObject_CallMethod, Py_BuildValue) are
//     written out with the objects their formats make.
//   - A str's const char * (PyUnicode_AsUTF8) ends at the str's first NUL
//     for the C functions it is passed to: textioCString makes that string
//     where C passes one on (reconfigure()'s newline, encoding and errors,
//     and the errors of the specialized encoders).
//   - Pointers into code units (find_control_char, _PyIO_find_line_ending,
//     the scans of _PyIncrementalNewlineDecoder_decode) are indexes, and
//     the NUL that ends C's strs, where the scans stop, is read by
//     textioREAD.
//   - Where C reads outside a str or bytes object (undefined behavior),
//     orochi raises IndexError or keeps to the object instead: a cookie
//     that seek() did not get from tell() can make decoded_chars_used
//     negative (textiowrapper_get_decoded_chars, _textiowrapper_readline),
//     and tell()'s first guess, made with the bytes-to-characters ratio of
//     an earlier chunk (seek() keeps it), can lie past the end of the
//     snapshot's input, which C asserts it does not
//     (_io_TextIOWrapper_tell_impl). Where a str subclass's replace()
//     returns something else, which C goes on to read as a str, write()
//     raises TypeError (_io_TextIOWrapper_write_impl).

package vm

import (
	"encoding/binary"
	"io"
	"reflect"
	"runtime"
	"strings"
	"unsafe"
)

/* TextIOBase */

// _textio_unsupported is textio.c's _unsupported (orochi: renamed, as
// stdio.go has an _unsupported).
func _textio_unsupported(ts *ThreadState, state *_PyIO_State, message string) Value {
	PyErr_SetString(ts, asType(state.unsupportedOperation), message)
	return NULL
}

// _io__TextIOBase_detach is the argument parsing of _TextIOBase.detach().
func _io__TextIOBase_detach(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	if nargs != 0 || (kwnames != nil && PyTuple_GET_SIZE(kwnames) != 0) {
		PyErr_SetString(ts, PyExc_TypeError, "detach() takes no arguments")
		return NULL
	}
	return _io__TextIOBase_detach_impl(ts, self, cls)
}

/*[clinic input]
_io._TextIOBase.detach
    cls: defining_class
    /

Separate the underlying buffer from the TextIOBase and return it.

After the underlying buffer has been detached, the TextIO is in
an unusable state.
[clinic start generated code]*/

func _io__TextIOBase_detach_impl(ts *ThreadState, self Value, cls *TypeObject) Value {
	state := get_io_state_by_cls(ts, cls)
	return _textio_unsupported(ts, state, "detach")
}

var _io__TextIOBase_read_parser = _PyArg_Parser{keywords: []string{""}, fname: "read"}

// _io__TextIOBase_read is the argument parsing of _TextIOBase.read().
func _io__TextIOBase_read(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	size := -1

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_io__TextIOBase_read_parser,
		0 /*minpos*/, 1 /*maxpos*/, 0 /*minkw*/, false /*varpos*/, argsbuf[:])
	if args == nil {
		return NULL
	}
	if nargs < 1 {
		goto skip_optional_posonly
	}
	size = PyLong_AsInt(ts, args[0])
	if size == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
skip_optional_posonly:
	return _io__TextIOBase_read_impl(ts, self, cls, size)
}

/*[clinic input]
_io._TextIOBase.read
    cls: defining_class
    size: int(unused=True) = -1
    /

Read at most size characters from stream.

Read from underlying buffer until we have size characters or we hit
EOF.  If size is negative or omitted, read until EOF.
[clinic start generated code]*/

func _io__TextIOBase_read_impl(ts *ThreadState, self Value, cls *TypeObject, size int) Value {
	state := get_io_state_by_cls(ts, cls)
	return _textio_unsupported(ts, state, "read")
}

var _io__TextIOBase_readline_parser = _PyArg_Parser{keywords: []string{""}, fname: "readline"}

// _io__TextIOBase_readline is the argument parsing of
// _TextIOBase.readline().
func _io__TextIOBase_readline(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	size := -1

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_io__TextIOBase_readline_parser,
		0 /*minpos*/, 1 /*maxpos*/, 0 /*minkw*/, false /*varpos*/, argsbuf[:])
	if args == nil {
		return NULL
	}
	if nargs < 1 {
		goto skip_optional_posonly
	}
	size = PyLong_AsInt(ts, args[0])
	if size == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
skip_optional_posonly:
	return _io__TextIOBase_readline_impl(ts, self, cls, size)
}

/*[clinic input]
_io._TextIOBase.readline
    cls: defining_class
    size: int(unused=True) = -1
    /

Read until newline or EOF.

Return an empty string if EOF is hit immediately.
If size is specified, at most size characters will be read.
[clinic start generated code]*/

func _io__TextIOBase_readline_impl(ts *ThreadState, self Value, cls *TypeObject, size int) Value {
	state := get_io_state_by_cls(ts, cls)
	return _textio_unsupported(ts, state, "readline")
}

var _io__TextIOBase_write_parser = _PyArg_Parser{keywords: []string{""}, fname: "write"}

// _io__TextIOBase_write is the argument parsing of _TextIOBase.write().
func _io__TextIOBase_write(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	var s string

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_io__TextIOBase_write_parser,
		1 /*minpos*/, 1 /*maxpos*/, 0 /*minkw*/, false /*varpos*/, argsbuf[:])
	if args == nil {
		return NULL
	}
	if !_ioString(ts, "write", "argument 1", args[0], &s) {
		return NULL
	}
	return _io__TextIOBase_write_impl(ts, self, cls, s)
}

/*[clinic input]
_io._TextIOBase.write
    cls: defining_class
    s: str(unused=True)
    /

Write string s to stream.

Return the number of characters written
(which is always equal to the length of the string).
[clinic start generated code]*/

func _io__TextIOBase_write_impl(ts *ThreadState, self Value, cls *TypeObject, s string) Value {
	state := get_io_state_by_cls(ts, cls)
	return _textio_unsupported(ts, state, "write")
}

func _io__TextIOBase_encoding_get(ts *ThreadState, self Value, context any) Value {
	return _io__TextIOBase_encoding_get_impl(ts, self)
}

/*[clinic input]
@getter
_io._TextIOBase.encoding

Encoding of the text stream.

Subclasses should override.
[clinic start generated code]*/

func _io__TextIOBase_encoding_get_impl(ts *ThreadState, self Value) Value {
	return Py_None
}

func _io__TextIOBase_newlines_get(ts *ThreadState, self Value, context any) Value {
	return _io__TextIOBase_newlines_get_impl(ts, self)
}

/*[clinic input]
@getter
_io._TextIOBase.newlines

Line endings translated so far.

Only line endings translated during reading are considered.

Subclasses should override.
[clinic start generated code]*/

func _io__TextIOBase_newlines_get_impl(ts *ThreadState, self Value) Value {
	return Py_None
}

func _io__TextIOBase_errors_get(ts *ThreadState, self Value, context any) Value {
	return _io__TextIOBase_errors_get_impl(ts, self)
}

/*[clinic input]
@getter
_io._TextIOBase.errors

The error setting of the decoder or encoder.

Subclasses should override.
[clinic start generated code]*/

func _io__TextIOBase_errors_get_impl(ts *ThreadState, self Value) Value {
	return Py_None
}

var textiobase_methods = []PyMethodDef{
	{MlName: "detach", MlMeth: methMethod(_io__TextIOBase_detach), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _io__TextIOBase_detach__doc__},
	{MlName: "read", MlMeth: methMethod(_io__TextIOBase_read), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _io__TextIOBase_read__doc__},
	{MlName: "readline", MlMeth: methMethod(_io__TextIOBase_readline), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _io__TextIOBase_readline__doc__},
	{MlName: "write", MlMeth: methMethod(_io__TextIOBase_write), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _io__TextIOBase_write__doc__},
}

var textiobase_getset = []PyGetSetDef{
	{Name: "encoding", Get: _io__TextIOBase_encoding_get, Doc: _io__TextIOBase_encoding__doc__},
	{Name: "newlines", Get: _io__TextIOBase_newlines_get, Doc: _io__TextIOBase_newlines__doc__},
	{Name: "errors", Get: _io__TextIOBase_errors_get, Doc: _io__TextIOBase_errors__doc__},
}

/* IncrementalNewlineDecoder */

// nldecoder_object is an instance of IncrementalNewlineDecoder.
type nldecoder_object struct {
	Object
	decoder Value
	errors  Value
	// orochi: C's bit-fields pendingcr: 1, translate: 1 and seennl: 3;
	// their values fit.
	pendingcr int
	translate int
	seennl    int
}

func nldecoder_object_CAST(op Value) *nldecoder_object { return cast[nldecoder_object](op.O) }

var _io_IncrementalNewlineDecoder___init___parser = _PyArg_Parser{
	keywords: []string{"decoder", "translate", "errors"},
	fname:    "IncrementalNewlineDecoder",
}

// _io_IncrementalNewlineDecoder___init__ is the argument parsing of
// IncrementalNewlineDecoder.__init__().
func _io_IncrementalNewlineDecoder___init__(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) int {
	var argsbuf [3]Value
	nargs := PyTuple_GET_SIZE(args)
	noptargs := nargs - 2
	if kwargs != nil {
		noptargs += PyDict_GET_SIZE(kwargs)
	}
	var decoder Value
	var translate int
	var errors Value

	fastargs := _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &_io_IncrementalNewlineDecoder___init___parser,
		2 /*minpos*/, 3 /*maxpos*/, 0 /*minkw*/, false /*varpos*/, argsbuf[:])
	if fastargs == nil {
		return -1
	}
	decoder = fastargs[0]
	translate = PyObject_IsTrue(ts, fastargs[1])
	if translate < 0 {
		return -1
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	errors = fastargs[2]
skip_optional_pos:
	return _io_IncrementalNewlineDecoder___init___impl(ts, nldecoder_object_CAST(self), decoder, translate, errors)
}

/*[clinic input]
_io.IncrementalNewlineDecoder.__init__
    decoder: object
    translate: bool
    errors: object(c_default="NULL") = "strict"

Codec used when reading a file in universal newlines mode.

It wraps another incremental decoder, translating \r\n and \r into \n.
It also records the types of newlines encountered.  When used with
translate=False, it ensures that the newline sequence is returned in
one piece. When used with decoder=None, it expects unicode strings as
decode input and translates newlines without first invoking an external
decoder.
[clinic start generated code]*/

func _io_IncrementalNewlineDecoder___init___impl(ts *ThreadState, self *nldecoder_object, decoder Value, translate int, errors Value) int {
	if errors.IsNULL() {
		errors = _Py_ID.strict.value()
	}

	self.errors = errors
	self.decoder = decoder
	if translate != 0 {
		self.translate = 1
	} else {
		self.translate = 0
	}
	self.seennl = 0
	self.pendingcr = 0

	return 0
}

func check_decoded(ts *ThreadState, decoded Value) int {
	if decoded.IsNULL() {
		return -1
	}
	if !PyUnicode_Check(decoded) {
		PyErr_Format(ts, PyExc_TypeError,
			"decoder should return a string result, not '%.200s'",
			Py_TYPE(decoded).TpName)
		return -1
	}
	return 0
}

func CHECK_INITIALIZED_DECODER(ts *ThreadState, self *nldecoder_object) bool {
	if self.errors.IsNULL() {
		PyErr_SetString(ts, PyExc_ValueError,
			"IncrementalNewlineDecoder.__init__() not called")
		return false
	}
	return true
}

const (
	SEEN_CR   = 1
	SEEN_LF   = 2
	SEEN_CRLF = 4
	SEEN_ALL  = SEEN_CR | SEEN_LF | SEEN_CRLF
)

// textioREAD is PyUnicode_READ(kind, data, i) in a scan that stops at the
// NUL after the code units: C's strs end with one (and StringIO's buffer,
// where _stringio_readline writes it), and the scans of textio.c read it
// as their stop. orochi: a str's data has no NUL after it here, so index
// end, the number of code units scanned, reads as 0.
func textioREAD(kind int, data string, i, end int) rune {
	if i >= end {
		return 0
	}
	return PyUnicode_READ(kind, data, i)
}

// textioUnits returns zeroed memory for n code units of kind kind (C's
// PyMem_Malloc(kind * n)), aligned for the kind.
func textioUnits(kind, n int) []byte {
	switch kind {
	case PyUnicode_2BYTE_KIND:
		b := make([]uint16, n)
		return unsafe.Slice((*byte)(unsafe.Pointer(unsafe.SliceData(b))), 2*n)
	case PyUnicode_4BYTE_KIND:
		b := make([]uint32, n)
		return unsafe.Slice((*byte)(unsafe.Pointer(unsafe.SliceData(b))), 4*n)
	}
	return make([]byte, n)
}

// textioUCS returns the code units data of kind kind (from textioUnits)
// as the slice PyUnicode_FromKindAndData takes for the kind.
func textioUCS(kind int, data []byte) any {
	switch kind {
	case PyUnicode_2BYTE_KIND:
		return unsafe.Slice((*uint16)(unsafe.Pointer(unsafe.SliceData(data))), len(data)/2)
	case PyUnicode_4BYTE_KIND:
		return unsafe.Slice((*uint32)(unsafe.Pointer(unsafe.SliceData(data))), len(data)/4)
	}
	return data
}

func _PyIncrementalNewlineDecoder_decode(ts *ThreadState, myself, input Value, final int) Value {
	var output Value
	var output_len int
	self := nldecoder_object_CAST(myself)

	if !CHECK_INITIALIZED_DECODER(ts, self) {
		return NULL
	}

	/* decode input (with the eventual \r from a previous pass) */
	if !Is(self.decoder, Py_None) {
		output = PyObject_CallMethodObjArgs(ts, self.decoder,
			_Py_ID.decode.value(), input, PyBool_FromLong(final != 0))
	} else {
		output = input
	}

	if check_decoded(ts, output) < 0 {
		return NULL
	}

	output_len = PyUnicode_GET_LENGTH(asStr(output))
	if self.pendingcr != 0 && (final != 0 || output_len > 0) {
		/* Prefix output with CR */
		var kind int
		var modified *StrObject
		var out []byte

		modified = PyUnicode_New(ts, output_len+1,
			PyUnicode_MAX_CHAR_VALUE(asStr(output)))
		if modified == nil {
			return NULL
		}
		kind = PyUnicode_KIND(modified)
		out = PyUnicode_DATA(modified)
		PyUnicode_WRITE(kind, out, 0, '\r')
		copy(out[kind:], asStr(output).data)
		output = modified.value()
		self.pendingcr = 0
		output_len++
	}

	/* retain last \r even when not translating data:
	 * then readline() is sure to get \r\n in one pass
	 */
	if final == 0 {
		if output_len > 0 &&
			PyUnicode_READ_CHAR(asStr(output), output_len-1) == '\r' {
			modified := PyUnicode_Substring(asStr(output), 0, output_len-1)
			if modified == nil {
				return NULL
			}
			output = modified.value()
			self.pendingcr = 1
		}
	}

	/* Record which newlines are read and do newline translation if desired,
	   all in one pass. */
	{
		var in_str string
		var len int
		seennl := self.seennl
		only_lf := false
		var kind int

		in_str = asStr(output).data
		len = PyUnicode_GET_LENGTH(asStr(output))
		kind = PyUnicode_KIND(asStr(output))

		if len == 0 {
			return output
		}

		/* If, up to now, newlines are consistently \n, do a quick check
		   for the \r *byte* with the libc's optimized memchr.
		*/
		if seennl == SEEN_LF || seennl == 0 {
			only_lf = strings.IndexByte(in_str, '\r') < 0
		}

		if only_lf {
			/* If not already seen, quick scan for a possible "\n" character.
			   (there's nothing else to be done, even when in translation mode)
			*/
			if seennl == 0 &&
				strings.IndexByte(in_str, '\n') >= 0 {
				if kind == PyUnicode_1BYTE_KIND {
					seennl |= SEEN_LF
				} else {
					i := 0
					for {
						var c rune
						/* Fast loop for non-control characters */
						for textioREAD(kind, in_str, i, len) > '\n' {
							i++
						}
						c = textioREAD(kind, in_str, i, len)
						i++
						if c == '\n' {
							seennl |= SEEN_LF
							break
						}
						if i >= len {
							break
						}
					}
				}
			}
			/* Finished: we have scanned for newlines, and none of them
			   need translating */
		} else if self.translate == 0 {
			i := 0
			/* We have already seen all newline types, no need to scan again */
			if seennl != SEEN_ALL { // orochi: C's goto endscan otherwise
				for {
					var c rune
					/* Fast loop for non-control characters */
					for textioREAD(kind, in_str, i, len) > '\r' {
						i++
					}
					c = textioREAD(kind, in_str, i, len)
					i++
					if c == '\n' {
						seennl |= SEEN_LF
					} else if c == '\r' {
						if textioREAD(kind, in_str, i, len) == '\n' {
							seennl |= SEEN_CRLF
							i++
						} else {
							seennl |= SEEN_CR
						}
					}
					if i >= len {
						break
					}
					if seennl == SEEN_ALL {
						break
					}
				}
			}
		} else {
			var translated []byte
			kind := PyUnicode_KIND(asStr(output))
			in_str := asStr(output).data
			var in, out int
			/* XXX: Previous in-place translation here is disabled as
			   resizing is not possible anymore */
			/* We could try to optimize this so that we only do a copy
			   when there is something to translate. On the other hand,
			   we already know there is a \r byte, so chances are high
			   that something needs to be done. */
			translated = textioUnits(kind, len)
			in, out = 0, 0
			for {
				var c rune
				/* Fast loop for non-control characters */
				for {
					c = textioREAD(kind, in_str, in, len)
					in++
					if c <= '\r' {
						break
					}
					PyUnicode_WRITE(kind, translated, out, c)
					out++
				}
				if c == '\n' {
					PyUnicode_WRITE(kind, translated, out, c)
					out++
					seennl |= SEEN_LF
					continue
				}
				if c == '\r' {
					if textioREAD(kind, in_str, in, len) == '\n' {
						in++
						seennl |= SEEN_CRLF
					} else {
						seennl |= SEEN_CR
					}
					PyUnicode_WRITE(kind, translated, out, '\n')
					out++
					continue
				}
				if in > len {
					break
				}
				PyUnicode_WRITE(kind, translated, out, c)
				out++
			}
			output = PyUnicode_FromKindAndData(ts, kind, textioUCS(kind, translated[:kind*out]))
			if output.IsNULL() {
				return NULL
			}
		}
		self.seennl |= seennl
	}

	return output
}

var _io_IncrementalNewlineDecoder_decode_parser = _PyArg_Parser{keywords: []string{"input", "final"}, fname: "decode"}

// _io_IncrementalNewlineDecoder_decode is the argument parsing of
// IncrementalNewlineDecoder.decode().
func _io_IncrementalNewlineDecoder_decode(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [2]Value
	noptargs := len(args) - 1 // nargs + len(kwnames) - 1
	var input Value
	final := 0

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_io_IncrementalNewlineDecoder_decode_parser,
		1 /*minpos*/, 2 /*maxpos*/, 0 /*minkw*/, false /*varpos*/, argsbuf[:])
	if args == nil {
		return NULL
	}
	input = args[0]
	if noptargs == 0 {
		goto skip_optional_pos
	}
	final = PyObject_IsTrue(ts, args[1])
	if final < 0 {
		return NULL
	}
skip_optional_pos:
	return _io_IncrementalNewlineDecoder_decode_impl(ts, nldecoder_object_CAST(self), input, final)
}

/*[clinic input]
@critical_section
_io.IncrementalNewlineDecoder.decode
    input: object
    final: bool = False
[clinic start generated code]*/

func _io_IncrementalNewlineDecoder_decode_impl(ts *ThreadState, self *nldecoder_object, input Value, final int) Value {
	return _PyIncrementalNewlineDecoder_decode(ts, valueOf(self), input, final)
}

func _io_IncrementalNewlineDecoder_getstate(ts *ThreadState, self Value) Value {
	return _io_IncrementalNewlineDecoder_getstate_impl(ts, nldecoder_object_CAST(self))
}

/*[clinic input]
@critical_section
_io.IncrementalNewlineDecoder.getstate
[clinic start generated code]*/

func _io_IncrementalNewlineDecoder_getstate_impl(ts *ThreadState, self *nldecoder_object) Value {
	var buffer Value
	var flag uint64

	if !CHECK_INITIALIZED_DECODER(ts, self) {
		return NULL
	}

	if !Is(self.decoder, Py_None) {
		state := PyObject_CallMethodNoArgs(ts, self.decoder,
			_Py_ID.getstate.value())
		if state.IsNULL() {
			return NULL
		}
		if !PyTuple_Check(state) {
			PyErr_SetString(ts, PyExc_TypeError,
				"illegal decoder state")
			return NULL
		}
		if !PyArg_ParseTuple(ts, asTuple(state), "OK;illegal decoder state",
			&buffer, &flag) {
			return NULL
		}
	} else {
		buffer = valueOf(emptyBytes) // Py_GetConstant(Py_CONSTANT_EMPTY_BYTES)
		flag = 0
	}
	flag <<= 1
	if self.pendingcr != 0 {
		flag |= 1
	}
	// Py_BuildValue("NK", buffer, flag)
	return PyTuple_Pack(buffer, PyLong_FromUnsignedLongLong(flag))
}

func _io_IncrementalNewlineDecoder_setstate(ts *ThreadState, self, state Value) Value {
	return _io_IncrementalNewlineDecoder_setstate_impl(ts, nldecoder_object_CAST(self), state)
}

/*[clinic input]
@critical_section
_io.IncrementalNewlineDecoder.setstate
    state: object
    /
[clinic start generated code]*/

func _io_IncrementalNewlineDecoder_setstate_impl(ts *ThreadState, self *nldecoder_object, state Value) Value {
	var buffer Value
	var flag uint64

	if !CHECK_INITIALIZED_DECODER(ts, self) {
		return NULL
	}

	if !PyTuple_Check(state) {
		PyErr_SetString(ts, PyExc_TypeError, "state argument must be a tuple")
		return NULL
	}
	if !PyArg_ParseTuple(ts, asTuple(state), "OK;setstate(): illegal state argument",
		&buffer, &flag) {
		return NULL
	}

	self.pendingcr = int(flag & 1)
	flag >>= 1

	if !Is(self.decoder, Py_None) {
		// _PyObject_CallMethod(self->decoder, &_Py_ID(setstate), "((OK))",
		// buffer, flag)
		return PyObject_CallMethodObjArgs(ts, self.decoder, _Py_ID.setstate.value(),
			PyTuple_Pack(buffer, PyLong_FromUnsignedLongLong(flag)))
	} else {
		return Py_None
	}
}

func _io_IncrementalNewlineDecoder_reset(ts *ThreadState, self Value) Value {
	return _io_IncrementalNewlineDecoder_reset_impl(ts, nldecoder_object_CAST(self))
}

/*[clinic input]
@critical_section
_io.IncrementalNewlineDecoder.reset
[clinic start generated code]*/

func _io_IncrementalNewlineDecoder_reset_impl(ts *ThreadState, self *nldecoder_object) Value {
	if !CHECK_INITIALIZED_DECODER(ts, self) {
		return NULL
	}

	self.seennl = 0
	self.pendingcr = 0
	if !Is(self.decoder, Py_None) {
		return PyObject_CallMethodNoArgs(ts, self.decoder, _Py_ID.reset.value())
	} else {
		return Py_None
	}
}

func incrementalnewlinedecoder_newlines_get(ts *ThreadState, op Value, context any) Value {
	self := nldecoder_object_CAST(op)
	if !CHECK_INITIALIZED_DECODER(ts, self) {
		return NULL
	}

	// orochi: Py_BuildValue("ss", ...) and ("sss", ...) are tuples of the
	// strs.
	switch self.seennl {
	case SEEN_CR:
		return PyUnicode_FromString("\r")
	case SEEN_LF:
		return PyUnicode_FromString("\n")
	case SEEN_CRLF:
		return PyUnicode_FromString("\r\n")
	case SEEN_CR | SEEN_LF:
		return PyTuple_Pack(PyUnicode_FromString("\r"), PyUnicode_FromString("\n"))
	case SEEN_CR | SEEN_CRLF:
		return PyTuple_Pack(PyUnicode_FromString("\r"), PyUnicode_FromString("\r\n"))
	case SEEN_LF | SEEN_CRLF:
		return PyTuple_Pack(PyUnicode_FromString("\n"), PyUnicode_FromString("\r\n"))
	case SEEN_CR | SEEN_LF | SEEN_CRLF:
		return PyTuple_Pack(PyUnicode_FromString("\r"), PyUnicode_FromString("\n"), PyUnicode_FromString("\r\n"))
	default:
		return Py_None
	}
}

/* TextIOWrapper */

type encodefunc_t = func(ts *ThreadState, op, text Value) Value

// textio is an instance of TextIOWrapper.
type textio struct {
	Object
	ok         int /* initialized? */
	detached   int
	chunk_size int
	buffer     Value
	encoding   Value
	encoder    Value
	decoder    Value
	readnl     Value
	errors     Value
	writenl    string /* ASCII-encoded; NULL stands for \n */ // orochi: "" is NULL
	// orochi: C's char flags are bools.
	line_buffering bool
	write_through  bool
	readuniversal  bool
	readtranslate  bool
	writetranslate bool
	seekable       bool
	has_read1      bool
	telling        bool
	finalizing     bool
	/* Specialized encoding func (see below) */
	encodefunc encodefunc_t
	/* Whether or not it's the start of the stream */
	encoding_start_of_stream bool

	/* Reads and writes are internally buffered in order to speed things up.
	   However, any read will first flush the write buffer if itsn't empty.

	   Please also note that text to be written is first encoded before being
	   buffered. This is necessary so that encoding errors are immediately
	   reported to the caller, but it unfortunately means that the
	   IncrementalEncoder (whose encode() method is always written in Python)
	   becomes a bottleneck for small writes.
	*/
	decoded_chars      Value /* buffer for text returned from decoder */
	decoded_chars_used int   /* offset into _decoded_chars for read() */
	// data waiting to be written.
	// ascii unicode, bytes, or list of them.
	pending_bytes       Value
	pending_bytes_count int

	/* snapshot is either NULL, or a tuple (dec_flags, next_input) where
	 * dec_flags is the second (integer) item of the decoder state and
	 * next_input is the chunk of input bytes that comes next after the
	 * snapshot point.  We use this to reconstruct decoder states in tell().
	 */
	snapshot Value
	/* Bytes-to-characters ratio for the current chunk. Serves as input for
	   the heuristic in tell(). */
	b2cratio float64

	/* Cache raw object if it's a FileIO object */
	raw Value

	weakreflist *weakrefList
	dict        *DictObject

	state *_PyIO_State
}

func textio_CAST(op Value) *textio { return cast[textio](op.O) }

// textioCString returns s up to its first NUL: the string that a const
// char * of the UTF-8 s (PyUnicode_AsUTF8) is to the C functions it is
// passed to.
func textioCString(s string) string {
	if i := strings.IndexByte(s, 0); i >= 0 {
		return s[:i]
	}
	return s
}

// textioErrors is PyUnicode_AsUTF8(self->errors) as the specialized
// encoders pass it on, a C string that is never NULL (self->errors never
// has lone surrogates: __init__ and reconfigure() refuse them).
func textioErrors(self *textio) cstring {
	return cstr(textioCString(PyUnicode_AsUTF8(asStr(self.errors))))
}

/* A couple of specialized cases in order to bypass the slow incremental
   encoding methods for the most popular encodings. */

func ascii_encode(ts *ThreadState, op, text Value) Value {
	self := textio_CAST(op)
	return _PyUnicode_AsASCIIString(ts, text, textioErrors(self))
}

func utf16be_encode(ts *ThreadState, op, text Value) Value {
	self := textio_CAST(op)
	return _PyUnicode_EncodeUTF16(ts, text, textioErrors(self), 1)
}

func utf16le_encode(ts *ThreadState, op, text Value) Value {
	self := textio_CAST(op)
	return _PyUnicode_EncodeUTF16(ts, text, textioErrors(self), -1)
}

func utf16_encode(ts *ThreadState, op, text Value) Value {
	self := textio_CAST(op)
	if !self.encoding_start_of_stream {
		/* Skip the BOM and use native byte ordering */
		if PY_LITTLE_ENDIAN == 0 { // PY_BIG_ENDIAN
			return utf16be_encode(ts, op, text)
		}
		return utf16le_encode(ts, op, text)
	}
	return _PyUnicode_EncodeUTF16(ts, text, textioErrors(self), 0)
}

func utf32be_encode(ts *ThreadState, op, text Value) Value {
	self := textio_CAST(op)
	return _PyUnicode_EncodeUTF32(ts, text, textioErrors(self), 1)
}

func utf32le_encode(ts *ThreadState, op, text Value) Value {
	self := textio_CAST(op)
	return _PyUnicode_EncodeUTF32(ts, text, textioErrors(self), -1)
}

func utf32_encode(ts *ThreadState, op, text Value) Value {
	self := textio_CAST(op)
	if !self.encoding_start_of_stream {
		/* Skip the BOM and use native byte ordering */
		if PY_LITTLE_ENDIAN == 0 { // PY_BIG_ENDIAN
			return utf32be_encode(ts, op, text)
		}
		return utf32le_encode(ts, op, text)
	}
	return _PyUnicode_EncodeUTF32(ts, text, textioErrors(self), 0)
}

func utf8_encode(ts *ThreadState, op, text Value) Value {
	self := textio_CAST(op)
	return _PyUnicode_AsUTF8String(ts, text, textioErrors(self))
}

func latin1_encode(ts *ThreadState, op, text Value) Value {
	self := textio_CAST(op)
	return _PyUnicode_AsLatin1String(ts, text, textioErrors(self))
}

// Return true when encoding can be skipped when text is ascii.
func is_asciicompat_encoding(f encodefunc_t) bool {
	return isFunc(f, ascii_encode) || isFunc(f, latin1_encode) || isFunc(f, utf8_encode)
}

/* Map normalized encoding names onto the specialized encoding funcs */

type encodefuncentry struct {
	name       string
	encodefunc encodefunc_t
}

var encodefuncs = []encodefuncentry{
	{"ascii", ascii_encode},
	{"iso8859-1", latin1_encode},
	{"utf-8", utf8_encode},
	{"utf-16-be", utf16be_encode},
	{"utf-16-le", utf16le_encode},
	{"utf-16", utf16_encode},
	{"utf-32-be", utf32be_encode},
	{"utf-32-le", utf32le_encode},
	{"utf-32", utf32_encode},
}

// validate_newline checks newline, C's const char * (nil for NULL; it has
// no NUL).
func validate_newline(ts *ThreadState, newline *string) int {
	if newline != nil && *newline != "" &&
		*newline != "\n" &&
		*newline != "\r" &&
		*newline != "\r\n" {
		PyErr_Format(ts, PyExc_ValueError,
			"illegal newline value: %s", *newline)
		return -1
	}
	return 0
}

func set_newline(ts *ThreadState, self *textio, newline *string) int {
	old := self.readnl
	if newline == nil {
		self.readnl = NULL
	} else {
		self.readnl = PyUnicode_FromString(*newline)
		if self.readnl.IsNULL() {
			self.readnl = old
			return -1
		}
	}
	self.readuniversal = newline == nil || *newline == ""
	self.readtranslate = newline == nil
	self.writetranslate = newline == nil || *newline != ""
	if !self.readuniversal && !self.readnl.IsNULL() {
		// validate_newline() accepts only ASCII newlines.
		self.writenl = string(PyUnicode_1BYTE_DATA(asStr(self.readnl)))
		if self.writenl == "\n" {
			self.writenl = ""
		}
	} else {
		if runtime.GOOS == "windows" { // MS_WINDOWS
			self.writenl = "\r\n"
		} else {
			self.writenl = ""
		}
	}
	return 0
}

// buffer_access_safe returns self->buffer, or NULL with an exception set:
// self->buffer can be detached (set to NULL) by any user code that is
// called. It is checked directly but the errors match CHECK_ATTACHED, since
// it is called during construction and finalization where self->ok == 0.
// orochi: C 3.14 does not check, and crashes; 3.15 does.
func buffer_access_safe(ts *ThreadState, self *textio) Value {
	if self.buffer.IsNULL() {
		return buffer_access_error(ts, self)
	}
	return self.buffer
}

func buffer_access_error(ts *ThreadState, self *textio) Value {
	if self.ok <= 0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"I/O operation on uninitialized object")
	} else {
		PyErr_SetString(ts, PyExc_ValueError,
			"underlying buffer has been detached")
	}
	return NULL
}

func buffer_getattr(ts *ThreadState, self *textio, attr_name Value) Value {
	buffer := buffer_access_safe(ts, self)
	if buffer.IsNULL() {
		return NULL
	}
	return held_getattr(ts, buffer, attr_name)
}

func buffer_callmethod_noargs(ts *ThreadState, self *textio, name Value) Value {
	buffer := buffer_access_safe(ts, self)
	if buffer.IsNULL() {
		return NULL
	}
	return PyObject_CallMethodNoArgs(ts, buffer, name)
}

func buffer_callmethod_onearg(ts *ThreadState, self *textio, name, arg Value) Value {
	buffer := buffer_access_safe(ts, self)
	if buffer.IsNULL() {
		return NULL
	}
	return PyObject_CallMethodOneArg(ts, buffer, name, arg)
}

// textio_codec_access_safe returns codec, the encoder or the decoder of self,
// or NULL with an exception set when it is NULL.
//
// orochi: any Python code that runs during a call, and any other thread, can
// run __init__ or reconfigure() of self, which clear the encoder and the
// decoder before they set new ones. C calls the methods of a NULL codec then.
func textio_codec_access_safe(ts *ThreadState, self *textio, codec Value) Value {
	if codec.IsNULL() {
		if textio_CHECK_INITIALIZED(ts, self) {
			PyErr_SetString(ts, PyExc_ValueError,
				"the encoding was changed during the operation")
		}
		return NULL
	}
	return codec
}

func encoder_callmethod_noargs(ts *ThreadState, self *textio, name Value) Value {
	encoder := textio_codec_access_safe(ts, self, self.encoder)
	if encoder.IsNULL() {
		return NULL
	}
	return PyObject_CallMethodNoArgs(ts, encoder, name)
}

func encoder_callmethod_onearg(ts *ThreadState, self *textio, name, arg Value) Value {
	encoder := textio_codec_access_safe(ts, self, self.encoder)
	if encoder.IsNULL() {
		return NULL
	}
	return PyObject_CallMethodOneArg(ts, encoder, name, arg)
}

func decoder_callmethod_noargs(ts *ThreadState, self *textio, name Value) Value {
	decoder := textio_codec_access_safe(ts, self, self.decoder)
	if decoder.IsNULL() {
		return NULL
	}
	return PyObject_CallMethodNoArgs(ts, decoder, name)
}

// decoder_callmethod is for one argument, or two when arg2 is not NULL.
func decoder_callmethod(ts *ThreadState, self *textio, name, arg, arg2 Value) Value {
	decoder := textio_codec_access_safe(ts, self, self.decoder)
	if decoder.IsNULL() {
		return NULL
	}
	if arg2.IsNULL() {
		return PyObject_CallMethodOneArg(ts, decoder, name, arg)
	}
	return PyObject_CallMethodObjArgs(ts, decoder, name, arg, arg2)
}

func _textiowrapper_set_decoder(ts *ThreadState, self *textio, codec_info Value, errors string) int {
	var res Value
	var r int

	res = buffer_callmethod_noargs(ts, self, _Py_ID.readable.value())
	if res.IsNULL() {
		return -1
	}

	r = PyObject_IsTrue(ts, res)
	if r == -1 {
		return -1
	}

	if r != 1 {
		return 0
	}

	self.decoder = _PyCodecInfo_GetIncrementalDecoder(ts, codec_info, cstr(errors))
	if self.decoder.IsNULL() {
		return -1
	}

	if self.readuniversal {
		state := self.state
		incrementalDecoder := PyObject_CallFunctionObjArgs(ts,
			typeValue(state.PyIncrementalNewlineDecoder_Type),
			self.decoder, PyBool_FromLong(self.readtranslate))
		if incrementalDecoder.IsNULL() {
			return -1
		}
		self.decoder = incrementalDecoder
	}

	return 0
}

func _textiowrapper_decode(ts *ThreadState, state *_PyIO_State, decoder, bytes Value, eof int) Value {
	var chars Value

	// orochi: the read of the buffer may have run __init__ of the
	// TextIOWrapper, which leaves no decoder when the new buffer is not
	// readable; C crashes. This is the check of 3.15.
	if decoder.IsNULL() {
		return _textio_unsupported(ts, state, "not readable")
	}
	if Py_IS_TYPE(decoder, state.PyIncrementalNewlineDecoder_Type) {
		chars = _PyIncrementalNewlineDecoder_decode(ts, decoder, bytes, eof)
	} else {
		chars = PyObject_CallMethodObjArgs(ts, decoder, _Py_ID.decode.value(), bytes,
			PyBool_FromLong(eof != 0))
	}

	if check_decoded(ts, chars) < 0 {
		// check_decoded already decreases refcount
		return NULL
	}

	return chars
}

func _textiowrapper_set_encoder(ts *ThreadState, self *textio, codec_info Value, errors string) int {
	var res Value
	var r int

	res = buffer_callmethod_noargs(ts, self, _Py_ID.writable.value())
	if res.IsNULL() {
		return -1
	}

	r = PyObject_IsTrue(ts, res)
	if r == -1 {
		return -1
	}

	if r != 1 {
		return 0
	}

	self.encoder = NULL
	self.encodefunc = nil
	self.encoder = _PyCodecInfo_GetIncrementalEncoder(ts, codec_info, cstr(errors))
	if self.encoder.IsNULL() {
		return -1
	}

	/* Get the normalized named of the codec */
	if PyObject_GetOptionalAttr(ts, codec_info, _Py_ID.name.value(), &res) < 0 {
		return -1
	}
	if !res.IsNULL() && PyUnicode_Check(res) {
		for _, e := range encodefuncs {
			if _PyUnicode_EqualToASCIIString(asStr(res), e.name) {
				self.encodefunc = e.encodefunc
				break
			}
		}
	}

	return 0
}

func _textiowrapper_fix_encoder_state(ts *ThreadState, self *textio) int {
	if !self.seekable || self.encoder.IsNULL() {
		return 0
	}

	self.encoding_start_of_stream = true

	cookieObj := buffer_callmethod_noargs(ts, self, _Py_ID.tell.value())
	if cookieObj.IsNULL() {
		return -1
	}

	cmp := PyObject_RichCompareBool(ts, cookieObj, _PyLong_GetZero(), Py_EQ)
	if cmp < 0 {
		return -1
	}

	if cmp == 0 {
		self.encoding_start_of_stream = false
		res := encoder_callmethod_onearg(ts,
			self, _Py_ID.setstate.value(), _PyLong_GetZero())
		if res.IsNULL() {
			return -1
		}
	}

	return 0
}

func io_check_errors(ts *ThreadState, errors Value) int {
	interp := ts.interp
	/* In release mode, only check in development mode (-X dev) */
	if _PyInterpreterState_GetConfig(interp).DevMode == 0 {
		return 0
	}

	/* Avoid calling PyCodec_LookupError() before the codec registry is ready:
	   before_PyUnicode_InitEncodings() is called. */
	// orochi: interp->unicode.fs_codec is always set (see fs_codec in
	// unicode_codecs.go).

	// _PyUnicode_AsUTF8NoNUL
	name, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(errors))
	if !ok {
		return -1
	}
	if strings.IndexByte(name, 0) >= 0 {
		PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
		return -1
	}
	handler := PyCodec_LookupError(ts, cstr(name))
	if !handler.IsNULL() {
		return 0
	}
	return -1
}

var _io_TextIOWrapper___init___parser = _PyArg_Parser{
	keywords: []string{"buffer", "encoding", "errors", "newline", "line_buffering", "write_through"},
	fname:    "TextIOWrapper",
}

// _io_TextIOWrapper___init__ is the argument parsing of
// TextIOWrapper.__init__().
func _io_TextIOWrapper___init__(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) int {
	var argsbuf [6]Value
	nargs := PyTuple_GET_SIZE(args)
	noptargs := nargs - 1
	if kwargs != nil {
		noptargs += PyDict_GET_SIZE(kwargs)
	}
	var buffer Value
	var encoding *string
	errors := Py_None
	var newline *string
	line_buffering := 0
	write_through := 0

	fastargs := _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &_io_TextIOWrapper___init___parser,
		1 /*minpos*/, 6 /*maxpos*/, 0 /*minkw*/, false /*varpos*/, argsbuf[:])
	if fastargs == nil {
		return -1
	}
	buffer = fastargs[0]
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !fastargs[1].IsNULL() {
		if !_ioOptionalString(ts, "TextIOWrapper", "encoding", fastargs[1], &encoding) {
			return -1
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !fastargs[2].IsNULL() {
		errors = fastargs[2]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !fastargs[3].IsNULL() {
		if !_ioOptionalString(ts, "TextIOWrapper", "newline", fastargs[3], &newline) {
			return -1
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !fastargs[4].IsNULL() {
		line_buffering = PyObject_IsTrue(ts, fastargs[4])
		if line_buffering < 0 {
			return -1
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	write_through = PyObject_IsTrue(ts, fastargs[5])
	if write_through < 0 {
		return -1
	}
skip_optional_pos:
	return _io_TextIOWrapper___init___impl(ts, textio_CAST(self), buffer, encoding, errors, newline, line_buffering, write_through)
}

/*[clinic input]
@critical_section
_io.TextIOWrapper.__init__
    buffer: object
    encoding: str(accept={str, NoneType}) = None
    errors: object = None
    newline: str(accept={str, NoneType}) = None
    line_buffering: bool = False
    write_through: bool = False

Character and line based layer over a BufferedIOBase object, buffer.

encoding gives the name of the encoding that the stream will be
decoded or encoded with. It defaults to locale.getencoding().

errors determines the strictness of encoding and decoding (see
help(codecs.Codec) or the documentation for codecs.register) and
defaults to "strict".

newline controls how line endings are handled. It can be None, "",
'\n', '\r', and '\r\n'.  It works as follows:

* On input, if newline is None, universal newlines mode is
  enabled. Lines in the input can end in '\n', '\r', or '\r\n', and
  these are translated into '\n' before being returned to the
  caller. If it is "", universal newline mode is enabled, but line
  endings are returned to the caller untranslated. If it has any of
  the other legal values, input lines are only terminated by the given
  string, and the line ending is returned to the caller untranslated.

* On output, if newline is None, any '\n' characters written are
  translated to the system default line separator, os.linesep. If
  newline is "" or '\n', no translation takes place. If newline is any
  of the other legal values, any '\n' characters written are translated
  to the given string.

If line_buffering is True, a call to flush is implied when a call to
write contains a newline character.
[clinic start generated code]*/

// _io_TextIOWrapper___init___impl initializes self. encoding and newline
// are C's const char *s (nil for NULL).
func _io_TextIOWrapper___init___impl(ts *ThreadState, self *textio, buffer Value,
	encoding *string, errors Value,
	newline *string, line_buffering int,
	write_through int) int {
	var raw, codec_info Value
	var res Value
	var r int
	var errors_str string
	var ok bool
	var state *_PyIO_State

	self.ok = 0
	self.detached = 0

	if encoding == nil {
		interp := ts.interp
		if _PyInterpreterState_GetConfig(interp).WarnDefaultEncoding != 0 {
			if PyErr_WarnEx(ts, PyExc_EncodingWarning,
				"'encoding' argument not specified", 1) != 0 {
				return -1
			}
		}
	}

	if Is(errors, Py_None) {
		errors = _Py_ID.strict.value()
	} else if !PyUnicode_Check(errors) {
		// Check 'errors' argument here because Argument Clinic doesn't support
		// 'str(accept={str, NoneType})' converter.
		PyErr_Format(ts,
			PyExc_TypeError,
			"TextIOWrapper() argument 'errors' must be str or None, not %.50s",
			Py_TYPE(errors).TpName)
		return -1
	} else if io_check_errors(ts, errors) != 0 {
		return -1
	}
	// _PyUnicode_AsUTF8NoNUL
	errors_str, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(errors))
	if !ok {
		return -1
	}
	if strings.IndexByte(errors_str, 0) >= 0 {
		PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
		return -1
	}

	if validate_newline(ts, newline) < 0 {
		return -1
	}

	self.buffer = NULL
	self.encoding = NULL
	self.encoder = NULL
	self.decoder = NULL
	self.readnl = NULL
	self.decoded_chars = NULL
	self.pending_bytes = NULL
	self.snapshot = NULL
	self.errors = NULL
	self.raw = NULL
	self.decoded_chars_used = 0
	self.pending_bytes_count = 0
	self.encodefunc = nil
	self.b2cratio = 0.0

	if encoding == nil && textioUTF8Mode(ts) {
		self.encoding = _Py_STR.utf_8.value()
	} else if encoding == nil || *encoding == "locale" {
		self.encoding = _Py_GetLocaleEncodingObject(ts)
		if self.encoding.IsNULL() {
			return -1
		}
	}

	if !self.encoding.IsNULL() {
		// PyUnicode_AsUTF8
		e, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(self.encoding))
		if !ok {
			return -1
		}
		encoding = &e
	} else if encoding != nil {
		self.encoding = PyUnicode_FromString(*encoding)
		if self.encoding.IsNULL() {
			return -1
		}
	} else {
		PyErr_SetString(ts, PyExc_OSError,
			"could not determine default encoding")
		return -1
	}

	/* Check we have been asked for a real text encoding */
	codec_info = _PyCodec_LookupTextEncoding(ts, cstr(*encoding), "")
	if codec_info.IsNULL() {
		self.encoding = NULL
		return -1
	}

	/* XXX: Failures beyond this point have the potential to leak elements
	 * of the partially constructed object (like self->encoding)
	 */

	self.errors = errors
	self.chunk_size = 8192
	self.line_buffering = line_buffering != 0
	self.write_through = write_through != 0
	if set_newline(ts, self, newline) < 0 {
		return -1
	}

	self.buffer = buffer

	/* Build the decoder object */
	state = find_io_state_by_def(ts, Py_TYPE(valueOf(self)))
	self.state = state
	if _textiowrapper_set_decoder(ts, self, codec_info, errors_str) != 0 {
		return -1
	}

	/* Build the encoder object */
	if _textiowrapper_set_encoder(ts, self, codec_info, errors_str) != 0 {
		return -1
	}

	/* Finished sorting out the codec details */

	if Py_IS_TYPE(buffer, state.PyBufferedReader_Type) ||
		Py_IS_TYPE(buffer, state.PyBufferedWriter_Type) ||
		Py_IS_TYPE(buffer, state.PyBufferedRandom_Type) {
		if PyObject_GetOptionalAttr(ts, buffer, _Py_ID.raw.value(), &raw) < 0 {
			return -1
		}
		/* Cache the raw FileIO object to speed up 'closed' checks */
		if !raw.IsNULL() {
			if Py_IS_TYPE(raw, state.PyFileIO_Type) {
				self.raw = raw
			}
		}
	}

	res = PyObject_CallMethodNoArgs(ts, buffer, _Py_ID.seekable.value())
	if res.IsNULL() {
		return -1
	}
	r = PyObject_IsTrue(ts, res)
	if r < 0 {
		return -1
	}
	self.seekable = r != 0
	self.telling = self.seekable

	r = PyObject_HasAttrWithError(ts, buffer, _Py_ID.read1.value())
	if r < 0 {
		return -1
	}
	self.has_read1 = r != 0

	self.encoding_start_of_stream = false
	if _textiowrapper_fix_encoder_state(ts, self) < 0 {
		return -1
	}

	fileWriterText(self) // orochi: dropped_files.go
	self.ok = 1
	return 0
}

// textioUTF8Mode is _PyRuntime.preconfig.utf8_mode. orochi: the
// pre-configuration of the run of the interpreter, or a zero one for an
// interpreter made without a configuration (as _io_text_encoding_impl in
// iomodule.go reads it).
func textioUTF8Mode(ts *ThreadState) bool {
	preconfig := &PyPreConfig{}
	if ts.interp.config.runtime != nil {
		preconfig = &ts.interp.config.runtime.preconfig
	}
	return preconfig.Utf8Mode != 0
}

/* Return *default_value* if ob is None, 0 if ob is false, 1 if ob is true,
 * -1 on error.
 */
func convert_optional_bool(ts *ThreadState, obj Value, default_value int) int {
	var v int64
	if Is(obj, Py_None) {
		v = int64(default_value)
	} else {
		v = PyLong_AsLong(ts, obj)
		if v == -1 && PyErr_Occurred(ts) != nil {
			return -1
		}
	}
	return b2i(v != 0)
}

func textiowrapper_change_encoding(ts *ThreadState, self *textio, encoding, errors Value, newline_changed int) int {
	/* Use existing settings where new settings are not specified */
	if Is(encoding, Py_None) && Is(errors, Py_None) && newline_changed == 0 {
		return 0 // no change
	}

	if Is(encoding, Py_None) {
		encoding = self.encoding
		if Is(errors, Py_None) {
			errors = self.errors
		}
	} else {
		if _PyUnicode_EqualToASCIIString(asStr(encoding), "locale") {
			encoding = _Py_GetLocaleEncodingObject(ts)
			if encoding.IsNULL() {
				return -1
			}
		}
		if Is(errors, Py_None) {
			errors = _Py_ID.strict.value()
		}
	}

	// PyUnicode_AsUTF8
	c_encoding, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(encoding))
	if !ok {
		return -1
	}
	c_errors, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(errors))
	if !ok {
		return -1
	}
	c_encoding = textioCString(c_encoding)
	c_errors = textioCString(c_errors)

	// Create new encoder & decoder
	codec_info := _PyCodec_LookupTextEncoding(ts, cstr(c_encoding), "")
	if codec_info.IsNULL() {
		return -1
	}
	if _textiowrapper_set_decoder(ts, self, codec_info, c_errors) != 0 ||
		_textiowrapper_set_encoder(ts, self, codec_info, c_errors) != 0 {
		return -1
	}

	self.encoding = encoding
	self.errors = errors

	return _textiowrapper_fix_encoder_state(ts, self)
}

var _io_TextIOWrapper_reconfigure_parser = _PyArg_Parser{
	keywords: []string{"encoding", "errors", "newline", "line_buffering", "write_through"},
	fname:    "reconfigure",
}

// _io_TextIOWrapper_reconfigure is the argument parsing of
// TextIOWrapper.reconfigure().
func _io_TextIOWrapper_reconfigure(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [5]Value
	noptargs := len(args) - 0 // nargs + len(kwnames) - 0
	encoding := Py_None
	errors := Py_None
	newline_obj := NULL
	line_buffering_obj := Py_None
	write_through_obj := Py_None

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_io_TextIOWrapper_reconfigure_parser,
		0 /*minpos*/, 0 /*maxpos*/, 0 /*minkw*/, false /*varpos*/, argsbuf[:])
	if args == nil {
		return NULL
	}
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if !args[0].IsNULL() {
		encoding = args[0]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !args[1].IsNULL() {
		errors = args[1]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !args[2].IsNULL() {
		newline_obj = args[2]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !args[3].IsNULL() {
		line_buffering_obj = args[3]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	write_through_obj = args[4]
skip_optional_kwonly:
	return _io_TextIOWrapper_reconfigure_impl(ts, textio_CAST(self), encoding, errors, newline_obj, line_buffering_obj, write_through_obj)
}

/*[clinic input]
@critical_section
_io.TextIOWrapper.reconfigure
    *
    encoding: object = None
    errors: object = None
    newline as newline_obj: object(c_default="NULL") = None
    line_buffering as line_buffering_obj: object = None
    write_through as write_through_obj: object = None

Reconfigure the text stream with new parameters.

This also does an implicit stream flush.

[clinic start generated code]*/

func _io_TextIOWrapper_reconfigure_impl(ts *ThreadState, self *textio, encoding,
	errors, newline_obj,
	line_buffering_obj,
	write_through_obj Value) Value {
	var line_buffering int
	var write_through int
	var newline *string // NULL

	if !Is(encoding, Py_None) && !PyUnicode_Check(encoding) {
		PyErr_Format(ts, PyExc_TypeError,
			"reconfigure() argument 'encoding' must be str or None, not %s",
			Py_TYPE(encoding).TpName)
		return NULL
	}
	if !Is(errors, Py_None) && !PyUnicode_Check(errors) {
		PyErr_Format(ts, PyExc_TypeError,
			"reconfigure() argument 'errors' must be str or None, not %s",
			Py_TYPE(errors).TpName)
		return NULL
	}
	if !newline_obj.IsNULL() && !Is(newline_obj, Py_None) &&
		!PyUnicode_Check(newline_obj) {
		PyErr_Format(ts, PyExc_TypeError,
			"reconfigure() argument 'newline' must be str or None, not %s",
			Py_TYPE(newline_obj).TpName)
		return NULL
	}
	/* Check if something is in the read buffer */
	if !self.decoded_chars.IsNULL() {
		if !Is(encoding, Py_None) || !Is(errors, Py_None) || !newline_obj.IsNULL() {
			_textio_unsupported(ts, self.state,
				"It is not possible to set the encoding or newline "+
					"of stream after the first read")
			return NULL
		}
	}

	if !newline_obj.IsNULL() && !Is(newline_obj, Py_None) {
		// PyUnicode_AsUTF8
		s, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(newline_obj))
		if !ok {
			return NULL
		}
		s = textioCString(s)
		newline = &s
		if validate_newline(ts, newline) < 0 {
			return NULL
		}
	}

	line_buffering = convert_optional_bool(ts, line_buffering_obj,
		b2i(self.line_buffering))
	if line_buffering < 0 {
		return NULL
	}
	write_through = convert_optional_bool(ts, write_through_obj,
		b2i(self.write_through))
	if write_through < 0 {
		return NULL
	}

	if _PyFile_Flush(ts, valueOf(self)) < 0 {
		return NULL
	}
	if !textio_CHECK_INITIALIZED(ts, self) {
		// orochi: another thread runs __init__, which has cleared the
		// encoding that textiowrapper_change_encoding uses.
		return NULL
	}
	self.b2cratio = 0

	if !newline_obj.IsNULL() && set_newline(ts, self, newline) < 0 {
		return NULL
	}

	if textiowrapper_change_encoding(ts,
		self, encoding, errors, b2i(!newline_obj.IsNULL())) < 0 {
		return NULL
	}

	self.line_buffering = line_buffering != 0
	self.write_through = write_through != 0
	return Py_None
}

/* This macro takes some shortcuts to make the common case faster. */
func textio_CHECK_CLOSED(ts *ThreadState, self *textio) bool {
	var r int
	var _res Value
	if Py_IS_TYPE(valueOf(self), self.state.PyTextIOWrapper_Type) {
		if !self.raw.IsNULL() {
			r = _PyFileIO_closed(self.raw)
		} else if buffer := self.buffer; !buffer.IsNULL() && Py_IS_TYPE(buffer, self.state.PyBytesIO_Type) && self.ok > 0 && self.detached == 0 {
			// orochi: the closed attribute of a BytesIO, without a lookup
			// for each line that is read.
			if bytesio_CAST(buffer).buf.IsNULL() {
				r = 1
			}
		} else {
			_res = _io_TextIOWrapper_closed_get_impl(ts, self)
			if _res.IsNULL() {
				return false
			}
			r = PyObject_IsTrue(ts, _res)
			if r < 0 {
				return false
			}
		}
		if r > 0 {
			PyErr_SetString(ts, PyExc_ValueError,
				"I/O operation on closed file.")
			return false
		}
	} else if _PyIOBase_check_closed(ts, valueOf(self), Py_True).IsNULL() {
		return false
	}
	return true
}

func textio_CHECK_INITIALIZED(ts *ThreadState, self *textio) bool {
	if self.ok <= 0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"I/O operation on uninitialized object")
		return false
	}
	return true
}

func CHECK_ATTACHED(ts *ThreadState, self *textio) bool {
	if !textio_CHECK_INITIALIZED(ts, self) {
		return false
	}
	if self.detached != 0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"underlying buffer has been detached")
		return false
	}
	return true
}

func CHECK_ATTACHED_INT(ts *ThreadState, self *textio) bool {
	if self.ok <= 0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"I/O operation on uninitialized object")
		return false
	} else if self.detached != 0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"underlying buffer has been detached")
		return false
	}
	return true
}

func _io_TextIOWrapper_detach(ts *ThreadState, self Value) Value {
	return _io_TextIOWrapper_detach_impl(ts, textio_CAST(self))
}

/*[clinic input]
@critical_section
_io.TextIOWrapper.detach
[clinic start generated code]*/

func _io_TextIOWrapper_detach_impl(ts *ThreadState, self *textio) Value {
	var buffer Value
	if !CHECK_ATTACHED(ts, self) {
		return NULL
	}
	if _PyFile_Flush(ts, valueOf(self)) < 0 {
		return NULL
	}
	/* _PyFile_Flush could detach before returning; raise an exception. */
	buffer = buffer_access_safe(ts, self)
	if buffer.IsNULL() {
		return NULL
	}
	self.buffer = NULL
	self.detached = 1
	return buffer
}

/* Flush the internal write buffer. This doesn't explicitly flush the
   underlying buffered object, though. */

func _textiowrapper_writeflush(ts *ThreadState, self *textio) int {
	if self.pending_bytes.IsNULL() {
		return 0
	}

	pending := self.pending_bytes
	var b Value

	if PyBytes_Check(pending) {
		b = pending
	} else if PyUnicode_Check(pending) {
		b = PyBytes_FromStringAndSize(asStr(pending).data)
		if b.IsNULL() {
			return -1
		}
	} else {
		// orochi: PyBytes_FromStringAndSize(NULL, self->pending_bytes_count)
		// filled in, then made a bytes object.
		buf := make([]byte, self.pending_bytes_count)
		pos := 0

		list := asList(pending)
		for i := 0; i < PyList_GET_SIZE(list); i++ {
			obj := PyList_GET_ITEM(list, i)
			var src string
			if PyUnicode_Check(obj) {
				src = asStr(obj).data
			} else {
				src = PyBytes_AS_STRING(obj) // PyBytes_AsStringAndSize
			}
			copy(buf[pos:], src)
			pos += len(src)
		}
		b = bytesFromSlice(buf)
	}

	self.pending_bytes_count = 0
	self.pending_bytes = NULL

	var ret Value
	for {
		ret = buffer_callmethod_onearg(ts, self, _Py_ID.write.value(), b)
		if !(ret.IsNULL() && _PyIO_trap_eintr(ts) != 0) {
			break
		}
	}
	// NOTE: We cleared buffer but we don't know how many bytes are actually written
	// when an error occurred.
	if ret.IsNULL() {
		return -1
	}
	return 0
}

func _io_TextIOWrapper_write(ts *ThreadState, self, arg Value) Value {
	var text Value

	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, "write", "argument", "str", arg)
		return NULL
	}
	text = arg
	return _io_TextIOWrapper_write_impl(ts, textio_CAST(self), text)
}

/*[clinic input]
@critical_section
_io.TextIOWrapper.write
    text: unicode
    /
[clinic start generated code]*/

func _io_TextIOWrapper_write_impl(ts *ThreadState, self *textio, text Value) Value {
	var ret Value
	var b Value
	var textlen int
	haslf := false
	needflush, text_needflush := false, false

	if !CHECK_ATTACHED(ts, self) {
		return NULL
	}
	if !textio_CHECK_CLOSED(ts, self) {
		return NULL
	}

	if self.encoder.IsNULL() {
		return _textio_unsupported(ts, self.state, "not writable")
	}

	textlen = PyUnicode_GET_LENGTH(asStr(text))

	if (self.writetranslate && self.writenl != "") || self.line_buffering {
		if PyUnicode_FindChar(asStr(text), '\n', 0, PyUnicode_GET_LENGTH(asStr(text)), 1) != -1 {
			haslf = true
		}
	}

	if haslf && self.writetranslate && self.writenl != "" {
		// _PyObject_CallMethod(text, &_Py_ID(replace), "ss", "\n",
		// self->writenl)
		newtext := PyObject_CallMethodObjArgs(ts, text, _Py_ID.replace.value(),
			PyUnicode_FromString("\n"), PyUnicode_FromString(self.writenl))
		if newtext.IsNULL() {
			return NULL
		}
		// orochi: C goes on to read the result of a str subclass's
		// replace() as a str whatever it is (undefined behavior for one
		// that is not); here it is the TypeError of PyUnicode_FindChar's
		// check of its argument.
		if !PyUnicode_Check(newtext) {
			PyErr_Format(ts, PyExc_TypeError, "must be str, not %.100s", Py_TYPE(newtext).TpName)
			return NULL
		}
		text = newtext
	}

	if self.write_through {
		text_needflush = true
	}
	if self.line_buffering &&
		(haslf ||
			PyUnicode_FindChar(asStr(text), '\r', 0, PyUnicode_GET_LENGTH(asStr(text)), 1) != -1) {
		needflush = true
	}

	/* XXX What if we were just reading? */
	if self.encodefunc != nil {
		if PyUnicode_IS_ASCII(asStr(text)) &&
			// See bpo-43260
			PyUnicode_GET_LENGTH(asStr(text)) <= self.chunk_size &&
			is_asciicompat_encoding(self.encodefunc) {
			b = text
		} else {
			b = self.encodefunc(ts, valueOf(self), text)
		}
		self.encoding_start_of_stream = false
	} else {
		b = encoder_callmethod_onearg(ts, self, _Py_ID.encode.value(), text)
	}

	if b.IsNULL() {
		return NULL
	}
	if !Is(b, text) && !PyBytes_Check(b) {
		PyErr_Format(ts, PyExc_TypeError,
			"encoder should return a bytes object, not '%.200s'",
			Py_TYPE(b).TpName)
		return NULL
	}

	var bytes_len int
	if Is(b, text) {
		bytes_len = PyUnicode_GET_LENGTH(asStr(b))
	} else {
		bytes_len = PyBytes_GET_SIZE(b)
	}

	// We should avoid concatenating huge data.
	// Flush the buffer before adding b to the buffer if b is not small.
	// https://github.com/python/cpython/issues/87426
	if bytes_len >= self.chunk_size {
		// _textiowrapper_writeflush() calls buffer.write().
		// self->pending_bytes can be appended during buffer->write()
		// or other thread.
		// We need to loop until buffer becomes empty.
		// https://github.com/python/cpython/issues/118138
		// https://github.com/python/cpython/issues/119506
		for !self.pending_bytes.IsNULL() {
			if _textiowrapper_writeflush(ts, self) < 0 {
				return NULL
			}
		}
	}

	if self.pending_bytes.IsNULL() {
		self.pending_bytes = b
	} else if !PyList_CheckExact(self.pending_bytes) {
		list := PyList_New(2)
		if list == nil {
			return NULL
		}
		// Since Python 3.12, allocating GC object won't trigger GC and release
		// GIL. See https://github.com/python/cpython/issues/97922
		PyList_SET_ITEM(list, 0, self.pending_bytes)
		PyList_SET_ITEM(list, 1, b)
		self.pending_bytes = list.value()
	} else {
		if PyList_Append(ts, self.pending_bytes, b) < 0 {
			return NULL
		}
	}

	self.pending_bytes_count += bytes_len
	if self.pending_bytes_count >= self.chunk_size || needflush ||
		text_needflush {
		if _textiowrapper_writeflush(ts, self) < 0 {
			return NULL
		}
	}

	if needflush {
		buffer := buffer_access_safe(ts, self)
		if buffer.IsNULL() {
			return NULL
		}
		if _PyFile_Flush(ts, buffer) < 0 {
			return NULL
		}
	}

	if !self.snapshot.IsNULL() {
		textiowrapper_set_decoded_chars(self, NULL)
		self.snapshot = NULL
	}

	if !self.decoder.IsNULL() {
		ret = PyObject_CallMethodNoArgs(ts, self.decoder, _Py_ID.reset.value())
		if ret.IsNULL() {
			return NULL
		}
	}

	return PyLong_FromSsize_t(textlen)
}

/* Steal a reference to chars and store it in the decoded_char buffer;
 */
func textiowrapper_set_decoded_chars(self *textio, chars Value) {
	self.decoded_chars = chars
	self.decoded_chars_used = 0
}

func textiowrapper_get_decoded_chars(ts *ThreadState, self *textio, n int) Value {
	var chars Value
	var avail int

	if self.decoded_chars.IsNULL() {
		return unicode_empty.value() // Py_GetConstant(Py_CONSTANT_EMPTY_STR)
	}

	avail = (PyUnicode_GET_LENGTH(asStr(self.decoded_chars)) -
		self.decoded_chars_used)

	if n < 0 || n > avail {
		n = avail
	}

	if self.decoded_chars_used > 0 || n < avail {
		// orochi: PyUnicode_Substring raises IndexError for the negative
		// start that a cookie seek() did not get from tell() can make;
		// orochi's has no thread state to raise it in.
		if self.decoded_chars_used < 0 {
			PyErr_SetString(ts, PyExc_IndexError, "string index out of range")
			return NULL
		}
		s := PyUnicode_Substring(asStr(self.decoded_chars),
			self.decoded_chars_used,
			self.decoded_chars_used+n)
		if s == nil {
			return NULL
		}
		chars = s.value()
	} else {
		chars = self.decoded_chars
	}

	self.decoded_chars_used += n
	return chars
}

/* Read and decode the next chunk of data from the BufferedReader.
 */
func textiowrapper_read_chunk(ts *ThreadState, self *textio, size_hint int) int {
	var dec_buffer Value
	var dec_flags Value
	var input_chunk Value
	var input_chunk_buf Py_buffer
	var decoded_chars, chunk_size Value
	var nbytes, nchars int
	var eof bool
	var method Value

	// orochi: a read of the buffer that is a builtin function can go on
	// without end, and the loops that call this function have no other check.
	// Another thread can run in it, so it comes first.
	if _PyIter_CheckBounds(ts, 1) != 0 {
		return -1
	}

	/* The return value is True unless EOF was reached.  The decoded string is
	 * placed in self._decoded_chars (replacing its previous value).  The
	 * entire input chunk is sent to the decoder, though some of it may remain
	 * buffered in the decoder, yet to be converted.
	 */

	if self.decoder.IsNULL() {
		_textio_unsupported(ts, self.state, "not readable")
		return -1
	}

	if self.telling {
		/* To prepare for tell(), we need to snapshot a point in the file
		 * where the decoder's input buffer is empty.
		 */
		state := PyObject_CallMethodNoArgs(ts, self.decoder,
			_Py_ID.getstate.value())
		if state.IsNULL() {
			return -1
		}
		/* Given this, we know there was a valid snapshot point
		 * len(dec_buffer) bytes ago with decoder state (b'', dec_flags).
		 */
		if !PyTuple_Check(state) {
			PyErr_SetString(ts, PyExc_TypeError,
				"illegal decoder state")
			return -1
		}
		if !PyArg_ParseTuple(ts, asTuple(state),
			"OO;illegal decoder state", &dec_buffer, &dec_flags) {
			return -1
		}

		if !PyBytes_Check(dec_buffer) {
			PyErr_Format(ts, PyExc_TypeError,
				"illegal decoder state: the first item should be a "+
					"bytes object, not '%.200s'",
				Py_TYPE(dec_buffer).TpName)
			return -1
		}
	}

	/* Read a chunk, decode it, and put the result in self._decoded_chars. */
	if size_hint > 0 {
		ratio := 1.0 // Py_MAX(self->b2cratio, 1.0)
		if self.b2cratio > 1.0 {
			ratio = self.b2cratio
		}
		size_hint = int(ratio * float64(size_hint))
	}
	chunk_size = PyLong_FromSsize_t(max(self.chunk_size, size_hint))

	if self.has_read1 {
		method = _Py_ID.read1.value()
	} else {
		method = _Py_ID.read.value()
	}
	input_chunk = buffer_callmethod_onearg(ts, self, method, chunk_size)
	if input_chunk.IsNULL() {
		return -1
	}

	if PyObject_GetBuffer(ts, input_chunk, &input_chunk_buf, 0) != 0 {
		name := "read"
		if self.has_read1 {
			name = "read1"
		}
		PyErr_Format(ts, PyExc_TypeError,
			"underlying %s() should have returned a bytes-like object, "+
				"not '%.200s'", name,
			Py_TYPE(input_chunk).TpName)
		return -1
	}

	nbytes = input_chunk_buf.Len
	eof = nbytes == 0

	decoded_chars = _textiowrapper_decode(ts, self.state, self.decoder,
		input_chunk, b2i(eof))
	PyBuffer_Release(ts, &input_chunk_buf)
	if decoded_chars.IsNULL() {
		return -1
	}

	textiowrapper_set_decoded_chars(self, decoded_chars)
	nchars = PyUnicode_GET_LENGTH(asStr(decoded_chars))
	if nchars > 0 {
		self.b2cratio = float64(nbytes) / float64(nchars)
	} else {
		self.b2cratio = 0.0
	}
	if nchars > 0 {
		eof = false
	}

	if self.telling {
		/* At the snapshot point, len(dec_buffer) bytes before the read, the
		 * next input to be decoded is dec_buffer + input_chunk.
		 */
		next_input := dec_buffer
		PyBytes_Concat(ts, &next_input, input_chunk)
		dec_buffer = NULL /* Reference lost to PyBytes_Concat */
		if next_input.IsNULL() {
			return -1
		}
		snapshot := PyTuple_Pack(dec_flags, next_input) // Py_BuildValue("NN", ...)
		self.snapshot = snapshot
	}

	return b2i(!eof)
}

func _io_TextIOWrapper_read(ts *ThreadState, self Value, args []Value) Value {
	n := -1

	if !_PyArg_CheckPositional(ts, "read", len(args), 0, 1) {
		return NULL
	}
	if len(args) < 1 {
		goto skip_optional
	}
	if _Py_convert_optional_to_ssize_t(ts, args[0], &n) == 0 {
		return NULL
	}
skip_optional:
	return _io_TextIOWrapper_read_impl(ts, textio_CAST(self), n)
}

/*[clinic input]
@critical_section
_io.TextIOWrapper.read
    size as n: Py_ssize_t(accept={int, NoneType}) = -1
    /
[clinic start generated code]*/

func _io_TextIOWrapper_read_impl(ts *ThreadState, self *textio, n int) Value {
	var result Value
	var chunks *ListObject

	if !CHECK_ATTACHED(ts, self) {
		return NULL
	}
	if !textio_CHECK_CLOSED(ts, self) {
		return NULL
	}

	if self.decoder.IsNULL() {
		return _textio_unsupported(ts, self.state, "not readable")
	}

	if _textiowrapper_writeflush(ts, self) < 0 {
		return NULL
	}

	if n < 0 {
		/* Read everything */
		bytes := buffer_callmethod_noargs(ts, self, _Py_ID.read.value())
		var decoded Value
		if bytes.IsNULL() {
			return NULL
		}

		if Is(bytes, Py_None) {
			PyErr_SetString(ts, PyExc_BlockingIOError, "Read returned None.")
			return NULL
		}

		decoded = _textiowrapper_decode(ts, self.state, self.decoder, bytes, 1)
		if decoded.IsNULL() {
			return NULL
		}

		result = textiowrapper_get_decoded_chars(ts, self, -1)

		if result.IsNULL() {
			return NULL
		}

		PyUnicode_AppendAndDel(ts, &result, decoded)
		if result.IsNULL() {
			return NULL
		}

		if !self.snapshot.IsNULL() {
			textiowrapper_set_decoded_chars(self, NULL)
			self.snapshot = NULL
		}
		return result
	} else {
		res := 1
		remaining := n

		result = textiowrapper_get_decoded_chars(ts, self, n)
		if result.IsNULL() {
			return NULL
		}
		remaining -= PyUnicode_GET_LENGTH(asStr(result))

		/* Keep reading chunks until we have n characters to return */
		for remaining > 0 {
			res = textiowrapper_read_chunk(ts, self, remaining)
			if res < 0 {
				/* NOTE: PyErr_SetFromErrno() calls PyErr_CheckSignals()
				   when EINTR occurs so we needn't do it ourselves. */
				if _PyIO_trap_eintr(ts) != 0 {
					continue
				}
				return NULL
			}
			if res == 0 { /* EOF */
				break
			}
			if chunks == nil {
				chunks = PyList_New(0)
				if chunks == nil {
					return NULL
				}
			}
			if PyUnicode_GET_LENGTH(asStr(result)) > 0 &&
				PyList_Append(ts, chunks.value(), result) < 0 {
				return NULL
			}
			result = textiowrapper_get_decoded_chars(ts, self, remaining)
			if result.IsNULL() {
				return NULL
			}
			remaining -= PyUnicode_GET_LENGTH(asStr(result))
		}
		if chunks != nil {
			if !result.IsNULL() && PyList_Append(ts, chunks.value(), result) < 0 {
				return NULL
			}
			result = PyUnicode_Join(ts, unicode_empty.value(), chunks.value()) // &_Py_STR(empty)
			if result.IsNULL() {
				return NULL
			}
			chunks = nil
		}
		return result
	}
}

/* NOTE: `end` must point to the real end of the Py_UCS4 storage,
   that is to the NUL character. Otherwise the function will produce
   incorrect results. */
// orochi: s and end are indexes of code units of kind kind into data,
// and the result is one too, or -1 for NULL; textioREAD reads the NUL at
// end.
func find_control_char(kind int, data string, s, end int, ch rune) int {
	if kind == PyUnicode_1BYTE_KIND {
		// memchr
		i := strings.IndexByte(data[s:end], byte(ch))
		if i < 0 {
			return -1
		}
		return s + i
	}
	for {
		for textioREAD(kind, data, s, end) > ch {
			s++
		}
		if textioREAD(kind, data, s, end) == ch {
			return s
		}
		if s == end {
			return -1
		}
		s++
	}
}

// _PyIO_find_line_ending finds the end of the first line of the code
// units data[start:end] of kind kind: it returns the number of code units
// from start to the end of the line ending, or -1 with *consumed set to
// how many of them can be put aside without splitting a line ending.
// orochi: start and end are indexes of code units into data (C's
// pointers), and the NUL that C's buffers have at end is textioREAD's.
func _PyIO_find_line_ending(
	translated, universal bool, readnl Value,
	kind int, data string, start, end int, consumed *int) int {
	len := end - start

	if translated {
		/* Newlines are already translated, only search for \n */
		pos := find_control_char(kind, data, start, end, '\n')
		if pos != -1 {
			return pos - start + 1
		} else {
			*consumed = len
			return -1
		}
	} else if universal {
		/* Universal newline search. Find any of \r, \r\n, \n
		 * The decoder ensures that \r\n are not split in two pieces
		 */
		s := start
		for {
			var ch rune
			/* Fast path for non-control chars. The loop always ends
			   since the Unicode string is NUL-terminated. */
			for textioREAD(kind, data, s, end) > '\r' {
				s++
			}
			if s >= end {
				*consumed = len
				return -1
			}
			ch = textioREAD(kind, data, s, end)
			s++
			if ch == '\n' {
				return s - start
			}
			if ch == '\r' {
				if textioREAD(kind, data, s, end) == '\n' {
					return s - start + 1
				} else {
					return s - start
				}
			}
		}
	} else {
		/* Non-universal mode. */
		readnl_len := PyUnicode_GET_LENGTH(asStr(readnl))
		nl := PyUnicode_1BYTE_DATA(asStr(readnl))
		/* Assume that readnl is an ASCII character. */
		if readnl_len == 1 {
			pos := find_control_char(kind, data, start, end, rune(nl[0]))
			if pos != -1 {
				return pos - start + 1
			}
			*consumed = len
			return -1
		} else {
			s := start
			e := end - (readnl_len - 1)
			var pos int
			if e < s {
				e = s
			}
			for s < e {
				var i int
				pos := find_control_char(kind, data, s, end, rune(nl[0]))
				if pos == -1 || pos >= e {
					break
				}
				for i = 1; i < readnl_len; i++ {
					if textioREAD(kind, data, pos+i, end) != rune(nl[i]) {
						break
					}
				}
				if i == readnl_len {
					return pos - start + readnl_len
				}
				s = pos + 1
			}
			pos = find_control_char(kind, data, e, end, rune(nl[0]))
			if pos == -1 {
				*consumed = len
			} else {
				*consumed = pos - start
			}
			return -1
		}
	}
}

func _textiowrapper_readline(ts *ThreadState, self *textio, limit int) Value {
	var line, remaining Value
	var chunks *ListObject
	var start, endpos, chunked, offset_to_buffer int
	var res int

	if !textio_CHECK_CLOSED(ts, self) {
		return NULL
	}

	if _textiowrapper_writeflush(ts, self) < 0 {
		return NULL
	}

	chunked = 0

	for {
		var ptr string
		var line_len int
		var kind int
		consumed := 0

		/* First, get some data if necessary */
		res = 1
		for self.decoded_chars.IsNULL() ||
			PyUnicode_GET_LENGTH(asStr(self.decoded_chars)) == 0 {
			res = textiowrapper_read_chunk(ts, self, 0)
			if res < 0 {
				/* NOTE: PyErr_SetFromErrno() calls PyErr_CheckSignals()
				   when EINTR occurs so we needn't do it ourselves. */
				if _PyIO_trap_eintr(ts) != 0 {
					continue
				}
				return NULL
			}
			if res == 0 {
				break
			}
		}
		if res == 0 {
			/* end of file */
			textiowrapper_set_decoded_chars(self, NULL)
			self.snapshot = NULL
			start, endpos, offset_to_buffer = 0, 0, 0
			break
		}

		if !textio_CHECK_INITIALIZED(ts, self) {
			// orochi: another thread, or Python code that read_chunk called,
			// runs __init__, which has cleared self->readnl.
			return NULL
		}

		if remaining.IsNULL() {
			line = self.decoded_chars
			start = self.decoded_chars_used
			offset_to_buffer = 0
			// orochi: a cookie that seek() did not get from tell() can
			// make decoded_chars_used negative; C then scans before the
			// str's data (undefined behavior) and mostly fails with the
			// IndexError of PyUnicode_Substring, raised here instead.
			if start < 0 {
				PyErr_SetString(ts, PyExc_IndexError, "string index out of range")
				return NULL
			}
		} else {
			line = PyUnicode_Concat(ts, remaining, self.decoded_chars)
			start = 0
			offset_to_buffer = PyUnicode_GET_LENGTH(asStr(remaining))
			remaining = NULL
			if line.IsNULL() {
				return NULL
			}
		}

		ptr = asStr(line).data
		line_len = PyUnicode_GET_LENGTH(asStr(line))
		kind = PyUnicode_KIND(asStr(line))

		endpos = _PyIO_find_line_ending(
			self.readtranslate, self.readuniversal, self.readnl,
			kind,
			ptr, start,
			line_len,
			&consumed)
		if endpos >= 0 {
			endpos += start
			if limit >= 0 && (endpos-start)+chunked >= limit {
				endpos = start + limit - chunked
			}
			break
		}

		/* We can put aside up to `endpos` */
		endpos = consumed + start
		if limit >= 0 && (endpos-start)+chunked >= limit {
			/* Didn't find line ending, but reached length limit */
			endpos = start + limit - chunked
			break
		}

		if endpos > start {
			/* No line ending seen yet - put aside current data */
			if chunks == nil {
				chunks = PyList_New(0)
				if chunks == nil {
					return NULL
				}
			}
			s := PyUnicode_Substring(asStr(line), start, endpos)
			if s == nil {
				return NULL
			}
			if PyList_Append(ts, chunks.value(), s.value()) < 0 {
				return NULL
			}
			chunked += PyUnicode_GET_LENGTH(s)
		}
		/* There may be some remaining bytes we'll have to prepend to the
		   next chunk of data */
		if endpos < line_len {
			r := PyUnicode_Substring(asStr(line), endpos, line_len)
			if r == nil {
				return NULL
			}
			remaining = r.value()
		}
		line = NULL
		/* We have consumed the buffer */
		textiowrapper_set_decoded_chars(self, NULL)
	}

	if !line.IsNULL() {
		/* Our line ends in the current buffer */
		self.decoded_chars_used = endpos - offset_to_buffer
		if start > 0 || endpos < PyUnicode_GET_LENGTH(asStr(line)) {
			s := PyUnicode_Substring(asStr(line), start, endpos)
			line = NULL
			if s == nil {
				return NULL
			}
			line = s.value()
		}
	}
	if !remaining.IsNULL() {
		if chunks == nil {
			chunks = PyList_New(0)
			if chunks == nil {
				return NULL
			}
		}
		if PyList_Append(ts, chunks.value(), remaining) < 0 {
			return NULL
		}
		remaining = NULL
	}
	if chunks != nil {
		if !line.IsNULL() {
			if PyList_Append(ts, chunks.value(), line) < 0 {
				return NULL
			}
		}
		line = PyUnicode_Join(ts, unicode_empty.value(), chunks.value()) // &_Py_STR(empty)
		if line.IsNULL() {
			return NULL
		}
		chunks = nil
	}
	if line.IsNULL() {
		line = unicode_empty.value() // &_Py_STR(empty)
	}

	return line
}

func _io_TextIOWrapper_readline(ts *ThreadState, self Value, args []Value) Value {
	size := -1

	if !_PyArg_CheckPositional(ts, "readline", len(args), 0, 1) {
		return NULL
	}
	if len(args) < 1 {
		goto skip_optional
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
		size = ival
	}
skip_optional:
	return _io_TextIOWrapper_readline_impl(ts, textio_CAST(self), size)
}

/*[clinic input]
@critical_section
_io.TextIOWrapper.readline
    size: Py_ssize_t = -1
    /
[clinic start generated code]*/

func _io_TextIOWrapper_readline_impl(ts *ThreadState, self *textio, size int) Value {
	if !CHECK_ATTACHED(ts, self) {
		return NULL
	}
	return _textiowrapper_readline(ts, self, size)
}

/* Seek and Tell */

type cookie_type struct {
	start_pos     Py_off_t
	dec_flags     int32
	bytes_to_feed int32
	chars_to_skip int32
	need_eof      byte
}

/*
   To speed up cookie packing/unpacking, we store the fields in a temporary
   string and call _PyLong_FromByteArray() or _PyLong_AsByteArray (resp.).
   The following macros define at which offsets in the intermediary byte
   string the various CookieStruct fields will be stored.
*/

const COOKIE_BUF_LEN = 8 + 3*4 + 1 // sizeof(Py_off_t) + 3 * sizeof(int) + sizeof(char)

// orochi: C's preprocessor chooses the offsets by PY_BIG_ENDIAN; here
// they are chosen when the package is initialized.
var OFF_START_POS, OFF_DEC_FLAGS, OFF_BYTES_TO_FEED, OFF_CHARS_TO_SKIP, OFF_NEED_EOF = func() (int, int, int, int, int) {
	if PY_LITTLE_ENDIAN == 0 { // PY_BIG_ENDIAN
		/* We want the least significant byte of start_pos to also be the least
		   significant byte of the cookie, which means that in big-endian mode we
		   must copy the fields in reverse order. */
		return 1 + 3*4, 1 + 2*4, 1 + 4, 1, 0
	}
	/* Little-endian mode: the least significant byte of start_pos will
	   naturally end up the least significant byte of the cookie. */
	return 0, 8, 8 + 4, 8 + 2*4, 8 + 3*4
}()

func textiowrapper_parse_cookie(ts *ThreadState, cookie *cookie_type, cookieObj Value) int {
	var buffer [COOKIE_BUF_LEN]byte
	cookieLong := PyNumber_Long(ts, cookieObj)
	if cookieLong.IsNULL() {
		return -1
	}

	if _PyLong_AsByteArray(ts, cookieLong, buffer[:],
		PY_LITTLE_ENDIAN != 0, false, true) < 0 {
		return -1
	}

	// memcpy
	cookie.start_pos = Py_off_t(binary.NativeEndian.Uint64(buffer[OFF_START_POS:]))
	cookie.dec_flags = int32(binary.NativeEndian.Uint32(buffer[OFF_DEC_FLAGS:]))
	cookie.bytes_to_feed = int32(binary.NativeEndian.Uint32(buffer[OFF_BYTES_TO_FEED:]))
	cookie.chars_to_skip = int32(binary.NativeEndian.Uint32(buffer[OFF_CHARS_TO_SKIP:]))
	cookie.need_eof = buffer[OFF_NEED_EOF]

	return 0
}

func textiowrapper_build_cookie(ts *ThreadState, cookie *cookie_type) Value {
	var buffer [COOKIE_BUF_LEN]byte

	// memcpy
	binary.NativeEndian.PutUint64(buffer[OFF_START_POS:], uint64(cookie.start_pos))
	binary.NativeEndian.PutUint32(buffer[OFF_DEC_FLAGS:], uint32(cookie.dec_flags))
	binary.NativeEndian.PutUint32(buffer[OFF_BYTES_TO_FEED:], uint32(cookie.bytes_to_feed))
	binary.NativeEndian.PutUint32(buffer[OFF_CHARS_TO_SKIP:], uint32(cookie.chars_to_skip))
	buffer[OFF_NEED_EOF] = cookie.need_eof

	return _PyLong_FromByteArray(ts, buffer[:],
		PY_LITTLE_ENDIAN != 0, false)
}

func _textiowrapper_decoder_setstate(ts *ThreadState, self *textio, cookie *cookie_type) int {
	var res Value
	/* When seeking to the start of the stream, we call decoder.reset()
	   rather than decoder.getstate().
	   This is for a few decoders such as utf-16 for which the state value
	   at start is not (b"", 0) but e.g. (b"", 2) (meaning, in the case of
	   utf-16, that we are expecting a BOM).
	*/
	if cookie.start_pos == 0 && cookie.dec_flags == 0 {
		res = decoder_callmethod_noargs(ts, self, _Py_ID.reset.value())
	} else {
		// _PyObject_CallMethod(self->decoder, &_Py_ID(setstate), "((yi))",
		// "", cookie->dec_flags)
		res = decoder_callmethod(ts, self, _Py_ID.setstate.value(),
			PyTuple_Pack(valueOf(emptyBytes), PyLong_FromLong(int64(cookie.dec_flags))), NULL)
	}
	if res.IsNULL() {
		return -1
	}
	return 0
}

func _textiowrapper_encoder_reset(ts *ThreadState, self *textio, start_of_stream int) int {
	var res Value
	if start_of_stream != 0 {
		res = encoder_callmethod_noargs(ts, self, _Py_ID.reset.value())
		self.encoding_start_of_stream = true
	} else {
		res = encoder_callmethod_onearg(ts, self, _Py_ID.setstate.value(),
			_PyLong_GetZero())
		self.encoding_start_of_stream = false
	}
	if res.IsNULL() {
		return -1
	}
	return 0
}

func _textiowrapper_encoder_setstate(ts *ThreadState, self *textio, cookie *cookie_type) int {
	/* Same as _textiowrapper_decoder_setstate() above. */
	return _textiowrapper_encoder_reset(ts,
		self, b2i(cookie.start_pos == 0 && cookie.dec_flags == 0))
}

func _io_TextIOWrapper_seek(ts *ThreadState, self Value, args []Value) Value {
	var cookieObj Value
	whence := 0

	if !_PyArg_CheckPositional(ts, "seek", len(args), 1, 2) {
		return NULL
	}
	cookieObj = args[0]
	if len(args) < 2 {
		goto skip_optional
	}
	whence = PyLong_AsInt(ts, args[1])
	if whence == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
skip_optional:
	return _io_TextIOWrapper_seek_impl(ts, textio_CAST(self), cookieObj, whence)
}

/*[clinic input]
@critical_section
_io.TextIOWrapper.seek
    cookie as cookieObj: object
      Zero or an opaque number returned by tell().
    whence: int(c_default='0') = os.SEEK_SET
      The relative position to seek from.
    /

Set the stream position, and return the new stream position.

Four operations are supported, given by the following argument
combinations:

- seek(0, SEEK_SET): Rewind to the start of the stream.
- seek(cookie, SEEK_SET): Restore a previous position;
  'cookie' must be a number returned by tell().
- seek(0, SEEK_END): Fast-forward to the end of the stream.
- seek(0, SEEK_CUR): Leave the current stream position unchanged.

Any other argument combinations are invalid,
and may raise exceptions.
[clinic start generated code]*/

// orochi: SEEK_SET, SEEK_CUR and SEEK_END are 0, 1 and 2 everywhere: Go's
// io.SeekStart, io.SeekCurrent and io.SeekEnd.
func _io_TextIOWrapper_seek_impl(ts *ThreadState, self *textio, cookieObj Value, whence int) Value {
	if _PyIter_CheckBounds(ts, 1) != 0 {
		return NULL
	}
	var posobj Value
	var cookie cookie_type
	var res Value
	var cmp int
	var snapshot Value

	if !CHECK_ATTACHED(ts, self) {
		return NULL
	}
	if !textio_CHECK_CLOSED(ts, self) {
		return NULL
	}

	if !self.seekable {
		_textio_unsupported(ts, self.state, "underlying stream is not seekable")
		return NULL
	}

	zero := _PyLong_GetZero() // borrowed reference

	switch whence {
	case io.SeekCurrent: // SEEK_CUR
		/* seek relative to current position */
		cmp = PyObject_RichCompareBool(ts, cookieObj, zero, Py_EQ)
		if cmp < 0 {
			return NULL
		}

		if cmp == 0 {
			_textio_unsupported(ts, self.state, "can't do nonzero cur-relative seeks")
			return NULL
		}

		/* Seeking to the current position should attempt to
		 * sync the underlying buffer with the current position.
		 */
		cookieObj = PyObject_CallMethodNoArgs(ts, valueOf(self), _Py_ID.tell.value())
		if cookieObj.IsNULL() {
			return NULL
		}

	case io.SeekEnd: // SEEK_END
		/* seek relative to end of file */
		cmp = PyObject_RichCompareBool(ts, cookieObj, zero, Py_EQ)
		if cmp < 0 {
			return NULL
		}

		if cmp == 0 {
			_textio_unsupported(ts, self.state, "can't do nonzero end-relative seeks")
			return NULL
		}

		if _PyFile_Flush(ts, valueOf(self)) < 0 {
			return NULL
		}

		textiowrapper_set_decoded_chars(self, NULL)
		self.snapshot = NULL
		if !self.decoder.IsNULL() {
			res = PyObject_CallMethodNoArgs(ts, self.decoder, _Py_ID.reset.value())
			if res.IsNULL() {
				return NULL
			}
		}

		// _PyObject_CallMethod(self->buffer, &_Py_ID(seek), "ii", 0, 2)
		buf := buffer_access_safe(ts, self)
		if buf.IsNULL() {
			return NULL
		}
		res = PyObject_CallMethodObjArgs(ts, buf, _Py_ID.seek.value(),
			MakeInt(0), MakeInt(2))
		if res.IsNULL() {
			return NULL
		}
		if !self.encoder.IsNULL() {
			/* If seek() == 0, we are at the start of stream, otherwise not */
			cmp = PyObject_RichCompareBool(ts, res, zero, Py_EQ)
			if cmp < 0 || _textiowrapper_encoder_reset(ts, self, cmp) != 0 {
				return NULL
			}
		}
		return res

	case io.SeekStart: // SEEK_SET

	default:
		PyErr_Format(ts, PyExc_ValueError,
			"invalid whence (%d, should be %d, %d or %d)", whence,
			io.SeekStart, io.SeekCurrent, io.SeekEnd)
		return NULL
	}

	cmp = PyObject_RichCompareBool(ts, cookieObj, zero, Py_LT)
	if cmp < 0 {
		return NULL
	}

	if cmp == 1 {
		PyErr_Format(ts, PyExc_ValueError,
			"negative seek position %R", cookieObj)
		return NULL
	}

	if _PyFile_Flush(ts, valueOf(self)) < 0 {
		return NULL
	}

	/* The strategy of seek() is to go back to the safe start point
	 * and replay the effect of read(chars_to_skip) from there.
	 */
	if textiowrapper_parse_cookie(ts, &cookie, cookieObj) < 0 {
		return NULL
	}

	/* Seek back to the safe start point. */
	posobj = PyLong_FromOff_t(cookie.start_pos)
	if posobj.IsNULL() {
		return NULL
	}
	res = buffer_callmethod_onearg(ts, self, _Py_ID.seek.value(), posobj)
	if res.IsNULL() {
		return NULL
	}

	textiowrapper_set_decoded_chars(self, NULL)
	self.snapshot = NULL

	/* Restore the decoder to its state from the safe start point. */
	if !self.decoder.IsNULL() {
		if _textiowrapper_decoder_setstate(ts, self, &cookie) < 0 {
			return NULL
		}
	}

	if cookie.chars_to_skip != 0 {
		/* Just like _read_chunk, feed the decoder and save a snapshot. */
		// _PyObject_CallMethod(self->buffer, &_Py_ID(read), "i",
		// cookie.bytes_to_feed)
		input_chunk := buffer_callmethod_onearg(ts, self, _Py_ID.read.value(),
			MakeInt(int64(cookie.bytes_to_feed)))
		var decoded Value

		if input_chunk.IsNULL() {
			return NULL
		}

		if !PyBytes_Check(input_chunk) {
			PyErr_Format(ts, PyExc_TypeError,
				"underlying read() should have returned a bytes "+
					"object, not '%.200s'",
				Py_TYPE(input_chunk).TpName)
			return NULL
		}

		snapshot = PyTuple_Pack(MakeInt(int64(cookie.dec_flags)), input_chunk) // Py_BuildValue("iN", ...)
		self.snapshot = snapshot

		decoded = decoder_callmethod(ts, self, _Py_ID.decode.value(),
			input_chunk, PyBool_FromLong(cookie.need_eof != 0))

		if check_decoded(ts, decoded) < 0 {
			return NULL
		}

		textiowrapper_set_decoded_chars(self, decoded)

		/* Skip chars_to_skip of the decoded characters. */
		// orochi: PyUnicode_GetLength of decoded_chars, a str.
		if PyUnicode_GET_LENGTH(asStr(self.decoded_chars)) < int(cookie.chars_to_skip) {
			PyErr_SetString(ts, PyExc_OSError, "can't restore logical file position")
			return NULL
		}
		self.decoded_chars_used = int(cookie.chars_to_skip)
	} else {
		snapshot = PyTuple_Pack(MakeInt(int64(cookie.dec_flags)), valueOf(emptyBytes)) // Py_BuildValue("iy", ..., "")
		self.snapshot = snapshot
	}

	/* Finally, reset the encoder (merely useful for proper BOM handling) */
	if !self.encoder.IsNULL() {
		if _textiowrapper_encoder_setstate(ts, self, &cookie) < 0 {
			return NULL
		}
	}
	return cookieObj
}

func _io_TextIOWrapper_tell(ts *ThreadState, self Value) Value {
	return _io_TextIOWrapper_tell_impl(ts, textio_CAST(self))
}

/*[clinic input]
@critical_section
_io.TextIOWrapper.tell

Return the stream position as an opaque number.

The return value of tell() can be given as input to seek(), to
restore a previous stream position.
[clinic start generated code]*/

func _io_TextIOWrapper_tell_impl(ts *ThreadState, self *textio) Value {
	var res Value
	var posobj Value
	cookie := cookie_type{0, 0, 0, 0, 0}
	var next_input Value
	var next_input_bytes string // PyBytes_AS_STRING(next_input)
	var chars_to_skip, chars_decoded int
	var skip_bytes, skip_back int
	var saved_state, snapshot Value
	var input, input_end int // orochi: indexes into next_input_bytes
	var dec_buffer_len int
	var dec_flags int
	var snapshot_dec_flags int

	// DECODER_GETSTATE and DECODER_DECODE are C's macros; they report
	// false where C goes to fail.
	DECODER_GETSTATE := func() bool {
		var dec_buffer Value
		_state := decoder_callmethod_noargs(ts, self,
			_Py_ID.getstate.value())
		if _state.IsNULL() {
			return false
		}
		if !PyTuple_Check(_state) {
			PyErr_SetString(ts, PyExc_TypeError,
				"illegal decoder state")
			return false
		}
		if !PyArg_ParseTuple(ts, asTuple(_state), "Oi;illegal decoder state",
			&dec_buffer, &dec_flags) {
			return false
		}
		if !PyBytes_Check(dec_buffer) {
			PyErr_Format(ts, PyExc_TypeError,
				"illegal decoder state: the first item should be a "+
					"bytes object, not '%.200s'",
				Py_TYPE(dec_buffer).TpName)
			return false
		}
		dec_buffer_len = PyBytes_GET_SIZE(dec_buffer)
		return true
	}

	DECODER_DECODE := func(start, len int, res *int) bool {
		// _PyObject_CallMethod(self->decoder, &_Py_ID(decode), "y#",
		// start, len)
		_decoded := decoder_callmethod(ts,
			self, _Py_ID.decode.value(),
			PyBytes_FromStringAndSize(next_input_bytes[start:start+len]), NULL)
		if check_decoded(ts, _decoded) < 0 {
			return false
		}
		*res = PyUnicode_GET_LENGTH(asStr(_decoded))
		return true
	}

	if !CHECK_ATTACHED(ts, self) {
		return NULL
	}
	if !textio_CHECK_CLOSED(ts, self) {
		return NULL
	}

	if !self.seekable {
		_textio_unsupported(ts, self.state, "underlying stream is not seekable")
		goto fail
	}
	if !self.telling {
		PyErr_SetString(ts, PyExc_OSError,
			"telling position disabled by next() call")
		goto fail
	}

	if _textiowrapper_writeflush(ts, self) < 0 {
		return NULL
	}
	if _PyFile_Flush(ts, valueOf(self)) < 0 {
		goto fail
	}

	posobj = buffer_callmethod_noargs(ts, self, _Py_ID.tell.value())
	if posobj.IsNULL() {
		goto fail
	}

	if self.decoder.IsNULL() || self.snapshot.IsNULL() {
		return posobj
	}

	// orochi: C reads self->snapshot again after PyLong_AsLong, whose
	// __index__() can clear it.
	snapshot = self.snapshot

	// orochi: HAVE_LARGEFILE_SUPPORT is not defined where off_t and long
	// have 8 bytes: C calls PyLong_AsLong.
	cookie.start_pos = PyLong_AsLong(ts, posobj)
	if PyErr_Occurred(ts) != nil {
		goto fail
	}

	/* Skip backward to the snapshot point (see _read_chunk). */
	if !PyArg_ParseTuple(ts, asTuple(snapshot), "iO", &snapshot_dec_flags, &next_input) {
		goto fail
	}
	cookie.dec_flags = int32(snapshot_dec_flags)
	next_input_bytes = PyBytes_AS_STRING(next_input)

	cookie.start_pos -= Py_off_t(PyBytes_GET_SIZE(next_input))

	/* How many decoded characters have been used up since the snapshot? */
	if self.decoded_chars_used == 0 {
		/* We haven't moved from the snapshot point. */
		return textiowrapper_build_cookie(ts, &cookie)
	}

	chars_to_skip = self.decoded_chars_used

	/* Decoder state will be restored at the end */
	saved_state = decoder_callmethod_noargs(ts, self,
		_Py_ID.getstate.value())
	if saved_state.IsNULL() {
		goto fail
	}

	/* Fast search for an acceptable start point, close to our
	   current pos */
	skip_bytes = int(self.b2cratio * float64(chars_to_skip))
	skip_back = 1
	// orochi: C asserts that skip_bytes is at most the size of
	// next_input; a b2cratio of an earlier chunk (seek() keeps it) can
	// break that, and C then decodes bytes past next_input. Here the
	// search starts at the end of next_input instead.
	if skip_bytes > PyBytes_GET_SIZE(next_input) {
		skip_bytes = PyBytes_GET_SIZE(next_input)
	}
	input = 0
	for skip_bytes > 0 {
		/* Decode up to temptative start point */
		if _textiowrapper_decoder_setstate(ts, self, &cookie) < 0 {
			goto fail
		}
		if !DECODER_DECODE(input, skip_bytes, &chars_decoded) {
			goto fail
		}
		if chars_decoded <= chars_to_skip {
			if !DECODER_GETSTATE() {
				goto fail
			}
			if dec_buffer_len == 0 {
				/* Before pos and no bytes buffered in decoder => OK */
				cookie.dec_flags = int32(dec_flags)
				chars_to_skip -= chars_decoded
				break
			}
			/* Skip back by buffered amount and reset heuristic */
			skip_bytes -= dec_buffer_len
			skip_back = 1
		} else {
			/* We're too far ahead, skip back a bit */
			skip_bytes -= skip_back
			skip_back *= 2
		}
	}
	if skip_bytes <= 0 {
		skip_bytes = 0
		if _textiowrapper_decoder_setstate(ts, self, &cookie) < 0 {
			goto fail
		}
	}

	/* Note our initial start point. */
	cookie.start_pos += Py_off_t(skip_bytes)
	cookie.chars_to_skip = int32(chars_to_skip) // Py_SAFE_DOWNCAST
	if chars_to_skip == 0 {
		goto finally
	}

	/* We should be close to the desired position.  Now feed the decoder one
	 * byte at a time until we reach the `chars_to_skip` target.
	 * As we go, note the nearest "safe start point" before the current
	 * location (a point where the decoder has nothing buffered, so seek()
	 * can safely start from there and advance to this location).
	 */
	chars_decoded = 0
	input = 0
	input_end = input + PyBytes_GET_SIZE(next_input)
	input += skip_bytes
	for input < input_end {
		var n int

		if !DECODER_DECODE(input, 1, &n) {
			goto fail
		}
		/* We got n chars for 1 byte */
		chars_decoded += n
		cookie.bytes_to_feed += 1
		if !DECODER_GETSTATE() {
			goto fail
		}

		if dec_buffer_len == 0 && chars_decoded <= chars_to_skip {
			/* Decoder buffer is empty, so this is a safe start point. */
			cookie.start_pos += Py_off_t(cookie.bytes_to_feed)
			chars_to_skip -= chars_decoded
			cookie.dec_flags = int32(dec_flags)
			cookie.bytes_to_feed = 0
			chars_decoded = 0
		}
		if chars_decoded >= chars_to_skip {
			break
		}
		input++
	}
	if input == input_end {
		/* We didn't get enough decoded data; signal EOF to get more. */
		// _PyObject_CallMethod(self->decoder, &_Py_ID(decode), "yO", "",
		// /* final = */ Py_True)
		decoded := decoder_callmethod(ts,
			self, _Py_ID.decode.value(), valueOf(emptyBytes), Py_True)
		if check_decoded(ts, decoded) < 0 {
			goto fail
		}
		chars_decoded += PyUnicode_GET_LENGTH(asStr(decoded))
		cookie.need_eof = 1

		if chars_decoded < chars_to_skip {
			PyErr_SetString(ts, PyExc_OSError,
				"can't reconstruct logical file position")
			goto fail
		}
	}

finally:
	res = decoder_callmethod(ts,
		self, _Py_ID.setstate.value(), saved_state, NULL)
	if res.IsNULL() {
		return NULL
	}

	/* The returned cookie corresponds to the last safe start point. */
	cookie.chars_to_skip = int32(chars_to_skip) // Py_SAFE_DOWNCAST
	return textiowrapper_build_cookie(ts, &cookie)

fail:
	if !saved_state.IsNULL() {
		exc := PyErr_GetRaisedException(ts)
		res = decoder_callmethod(ts,
			self, _Py_ID.setstate.value(), saved_state, NULL)
		_PyErr_ChainExceptions1(ts, exc)
	}
	return NULL
}

func _io_TextIOWrapper_truncate(ts *ThreadState, self Value, args []Value) Value {
	pos := Py_None

	if !_PyArg_CheckPositional(ts, "truncate", len(args), 0, 1) {
		return NULL
	}
	if len(args) < 1 {
		goto skip_optional
	}
	pos = args[0]
skip_optional:
	return _io_TextIOWrapper_truncate_impl(ts, textio_CAST(self), pos)
}

/*[clinic input]
@critical_section
_io.TextIOWrapper.truncate
    pos: object = None
    /
[clinic start generated code]*/

func _io_TextIOWrapper_truncate_impl(ts *ThreadState, self *textio, pos Value) Value {
	if !CHECK_ATTACHED(ts, self) {
		return NULL
	}

	if _PyFile_Flush(ts, valueOf(self)) < 0 {
		return NULL
	}

	return buffer_callmethod_onearg(ts, self, _Py_ID.truncate.value(), pos)
}

func textiowrapper_repr(ts *ThreadState, op Value) Value {
	var nameobj, modeobj, res, s Value
	var status int
	self := textio_CAST(op)
	type_name := Py_TYPE(op).TpName

	if !textio_CHECK_INITIALIZED(ts, self) {
		return NULL
	}

	res = PyUnicode_FromFormat(ts, "<%.100s", type_name)
	if res.IsNULL() {
		return NULL
	}

	status = Py_ReprEnter(ts, op)
	if status != 0 {
		if status > 0 {
			PyErr_Format(ts, PyExc_RuntimeError,
				"reentrant call inside %.100s.__repr__",
				type_name)
		}
		goto error
	}
	if PyObject_GetOptionalAttr(ts, op, _Py_ID.name.value(), &nameobj) < 0 {
		if !PyErr_ExceptionMatches(ts, PyExc_ValueError) {
			goto error
		}
		/* Ignore ValueError raised if the underlying stream was detached */
		PyErr_Clear(ts)
	}
	if !nameobj.IsNULL() {
		s = PyUnicode_FromFormat(ts, " name=%R", nameobj)
		if s.IsNULL() {
			goto error
		}
		PyUnicode_AppendAndDel(ts, &res, s)
		if res.IsNULL() {
			goto error
		}
	}
	if PyObject_GetOptionalAttr(ts, op, _Py_ID.mode.value(), &modeobj) < 0 {
		goto error
	}
	if !modeobj.IsNULL() {
		s = PyUnicode_FromFormat(ts, " mode=%R", modeobj)
		if s.IsNULL() {
			goto error
		}
		PyUnicode_AppendAndDel(ts, &res, s)
		if res.IsNULL() {
			goto error
		}
	}
	if !textio_CHECK_INITIALIZED(ts, self) {
		goto error // orochi: __init__ has cleared self->encoding meanwhile
	}
	s = PyUnicode_FromFormat(ts, "%U encoding=%R>",
		res, self.encoding)
	if status == 0 {
		Py_ReprLeave(ts, op)
	}
	return s

error:
	if status == 0 {
		Py_ReprLeave(ts, op)
	}
	return NULL
}

/* Inquiries */

func _io_TextIOWrapper_fileno(ts *ThreadState, self Value) Value {
	return _io_TextIOWrapper_fileno_impl(ts, textio_CAST(self))
}

/*[clinic input]
@critical_section
_io.TextIOWrapper.fileno
[clinic start generated code]*/

func _io_TextIOWrapper_fileno_impl(ts *ThreadState, self *textio) Value {
	if !CHECK_ATTACHED(ts, self) {
		return NULL
	}
	return buffer_callmethod_noargs(ts, self, _Py_ID.fileno.value())
}

func _io_TextIOWrapper_seekable(ts *ThreadState, self Value) Value {
	return _io_TextIOWrapper_seekable_impl(ts, textio_CAST(self))
}

/*[clinic input]
@critical_section
_io.TextIOWrapper.seekable
[clinic start generated code]*/

func _io_TextIOWrapper_seekable_impl(ts *ThreadState, self *textio) Value {
	if !CHECK_ATTACHED(ts, self) {
		return NULL
	}
	return buffer_callmethod_noargs(ts, self, _Py_ID.seekable.value())
}

func _io_TextIOWrapper_readable(ts *ThreadState, self Value) Value {
	return _io_TextIOWrapper_readable_impl(ts, textio_CAST(self))
}

/*[clinic input]
@critical_section
_io.TextIOWrapper.readable
[clinic start generated code]*/

func _io_TextIOWrapper_readable_impl(ts *ThreadState, self *textio) Value {
	if !CHECK_ATTACHED(ts, self) {
		return NULL
	}
	return buffer_callmethod_noargs(ts, self, _Py_ID.readable.value())
}

func _io_TextIOWrapper_writable(ts *ThreadState, self Value) Value {
	return _io_TextIOWrapper_writable_impl(ts, textio_CAST(self))
}

/*[clinic input]
@critical_section
_io.TextIOWrapper.writable
[clinic start generated code]*/

func _io_TextIOWrapper_writable_impl(ts *ThreadState, self *textio) Value {
	if !CHECK_ATTACHED(ts, self) {
		return NULL
	}
	return buffer_callmethod_noargs(ts, self, _Py_ID.writable.value())
}

func _io_TextIOWrapper_isatty(ts *ThreadState, self Value) Value {
	return _io_TextIOWrapper_isatty_impl(ts, textio_CAST(self))
}

/*[clinic input]
@critical_section
_io.TextIOWrapper.isatty
[clinic start generated code]*/

func _io_TextIOWrapper_isatty_impl(ts *ThreadState, self *textio) Value {
	if !CHECK_ATTACHED(ts, self) {
		return NULL
	}
	return buffer_callmethod_noargs(ts, self, _Py_ID.isatty.value())
}

func _io_TextIOWrapper_flush(ts *ThreadState, self Value) Value {
	return _io_TextIOWrapper_flush_impl(ts, textio_CAST(self))
}

/*[clinic input]
@critical_section
_io.TextIOWrapper.flush
[clinic start generated code]*/

func _io_TextIOWrapper_flush_impl(ts *ThreadState, self *textio) Value {
	if !CHECK_ATTACHED(ts, self) {
		return NULL
	}
	if !textio_CHECK_CLOSED(ts, self) {
		return NULL
	}
	self.telling = self.seekable
	if _textiowrapper_writeflush(ts, self) < 0 {
		return NULL
	}
	return buffer_callmethod_noargs(ts, self, _Py_ID.flush.value())
}

func _io_TextIOWrapper_close(ts *ThreadState, self Value) Value {
	return _io_TextIOWrapper_close_impl(ts, textio_CAST(self))
}

/*[clinic input]
@critical_section
_io.TextIOWrapper.close
[clinic start generated code]*/

func _io_TextIOWrapper_close_impl(ts *ThreadState, self *textio) Value {
	var res Value
	var r int
	if !CHECK_ATTACHED(ts, self) {
		return NULL
	}

	res = _io_TextIOWrapper_closed_get_impl(ts, self)
	if res.IsNULL() {
		return NULL
	}
	r = PyObject_IsTrue(ts, res)
	if r < 0 {
		return NULL
	}

	if r > 0 {
		finalizerRelease(valueOf(self), iobase_finalize)
		return Py_None /* stream already closed */
	}
	if self.detached != 0 {
		return Py_None /* gh-142594 null pointer issue */
	} else {
		var exc Value
		if self.finalizing {
			res = buffer_callmethod_onearg(ts, self, _Py_ID._dealloc_warn.value(),
				valueOf(self))
			if res.IsNULL() {
				PyErr_Clear(ts)
			}
		}
		if _PyFile_Flush(ts, valueOf(self)) < 0 {
			exc = PyErr_GetRaisedException(ts)
		}

		res = buffer_callmethod_noargs(ts, self, _Py_ID.close.value())
		if !exc.IsNULL() {
			_PyErr_ChainExceptions1(ts, exc)
			res = NULL
		}
		if !res.IsNULL() {
			finalizerRelease(valueOf(self), iobase_finalize)
		}
		return res
	}
}

func textiowrapper_iternext_lock_held(ts *ThreadState, op Value) Value {
	var line Value
	self := textio_CAST(op)

	if !CHECK_ATTACHED(ts, self) {
		return NULL
	}

	self.telling = false
	if Py_IS_TYPE(op, self.state.PyTextIOWrapper_Type) {
		/* Skip method call overhead for speed */
		line = _textiowrapper_readline(ts, self, -1)
	} else {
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
		/* Reached EOF or would have blocked */
		self.snapshot = NULL
		self.telling = self.seekable
		return NULL
	}

	return line
}

func textiowrapper_iternext(ts *ThreadState, op Value) Value {
	return textiowrapper_iternext_lock_held(ts, op)
}

func _io_TextIOWrapper_name_get(ts *ThreadState, self Value, context any) Value {
	return _io_TextIOWrapper_name_get_impl(ts, textio_CAST(self))
}

/*[clinic input]
@critical_section
@getter
_io.TextIOWrapper.name
[clinic start generated code]*/

func _io_TextIOWrapper_name_get_impl(ts *ThreadState, self *textio) Value {
	if !CHECK_ATTACHED(ts, self) {
		return NULL
	}
	return buffer_getattr(ts, self, _Py_ID.name.value())
}

func _io_TextIOWrapper_closed_get(ts *ThreadState, self Value, context any) Value {
	return _io_TextIOWrapper_closed_get_impl(ts, textio_CAST(self))
}

/*[clinic input]
@critical_section
@getter
_io.TextIOWrapper.closed
[clinic start generated code]*/

func _io_TextIOWrapper_closed_get_impl(ts *ThreadState, self *textio) Value {
	if !CHECK_ATTACHED(ts, self) {
		return NULL
	}
	return buffer_getattr(ts, self, _Py_ID.closed.value())
}

func _io_TextIOWrapper_newlines_get(ts *ThreadState, self Value, context any) Value {
	return _io_TextIOWrapper_newlines_get_impl(ts, textio_CAST(self))
}

/*[clinic input]
@critical_section
@getter
_io.TextIOWrapper.newlines
[clinic start generated code]*/

func _io_TextIOWrapper_newlines_get_impl(ts *ThreadState, self *textio) Value {
	var res Value
	if !CHECK_ATTACHED(ts, self) {
		return NULL
	}
	if self.decoder.IsNULL() {
		return Py_None
	}
	// orochi: counted as held_getattr is.
	if _Py_EnterRecursiveCall(ts, "") != 0 {
		return NULL
	}
	found := PyObject_GetOptionalAttr(ts, self.decoder, _Py_ID.newlines.value(), &res)
	_Py_LeaveRecursiveCall(ts)
	if found == 0 {
		return Py_None
	}
	return res
}

func _io_TextIOWrapper_errors_get(ts *ThreadState, self Value, context any) Value {
	return _io_TextIOWrapper_errors_get_impl(ts, textio_CAST(self))
}

/*[clinic input]
@critical_section
@getter
_io.TextIOWrapper.errors
[clinic start generated code]*/

func _io_TextIOWrapper_errors_get_impl(ts *ThreadState, self *textio) Value {
	if !textio_CHECK_INITIALIZED(ts, self) {
		return NULL
	}
	if self.errors.IsNULL() {
		// orochi: a second __init__, called during the first, has failed; C
		// reads through the NULL.
		PyErr_SetString(ts, PyExc_ValueError, "I/O operation on uninitialized object")
		return NULL
	}
	return self.errors
}

func _io_TextIOWrapper__CHUNK_SIZE_get(ts *ThreadState, self Value, context any) Value {
	return _io_TextIOWrapper__CHUNK_SIZE_get_impl(ts, textio_CAST(self))
}

/*[clinic input]
@critical_section
@getter
_io.TextIOWrapper._CHUNK_SIZE
[clinic start generated code]*/

func _io_TextIOWrapper__CHUNK_SIZE_get_impl(ts *ThreadState, self *textio) Value {
	if !CHECK_ATTACHED(ts, self) {
		return NULL
	}
	return PyLong_FromSsize_t(self.chunk_size)
}

func _io_TextIOWrapper__CHUNK_SIZE_set(ts *ThreadState, self, value Value, context any) int {
	return _io_TextIOWrapper__CHUNK_SIZE_set_impl(ts, textio_CAST(self), value)
}

/*[clinic input]
@critical_section
@setter
_io.TextIOWrapper._CHUNK_SIZE
[clinic start generated code]*/

func _io_TextIOWrapper__CHUNK_SIZE_set_impl(ts *ThreadState, self *textio, value Value) int {
	var n int
	if !CHECK_ATTACHED_INT(ts, self) {
		return -1
	}
	if value.IsNULL() {
		PyErr_SetString(ts, PyExc_AttributeError, "cannot delete attribute")
		return -1
	}
	n = PyNumber_AsSsize_t(ts, value, PyExc_ValueError)
	if n == -1 && PyErr_Occurred(ts) != nil {
		return -1
	}
	if n <= 0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"a strictly positive integer is required")
		return -1
	}
	self.chunk_size = n
	return 0
}

var incrementalnewlinedecoder_methods = []PyMethodDef{
	{MlName: "decode", MlMeth: methFastcallKw(_io_IncrementalNewlineDecoder_decode), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: _io_IncrementalNewlineDecoder_decode__doc__},
	{MlName: "getstate", MlMeth: methNoargs(_io_IncrementalNewlineDecoder_getstate), MlFlags: METH_NOARGS, MlDoc: _io_IncrementalNewlineDecoder_getstate__doc__},
	{MlName: "setstate", MlMeth: methO(_io_IncrementalNewlineDecoder_setstate), MlFlags: METH_O, MlDoc: _io_IncrementalNewlineDecoder_setstate__doc__},
	{MlName: "reset", MlMeth: methNoargs(_io_IncrementalNewlineDecoder_reset), MlFlags: METH_NOARGS, MlDoc: _io_IncrementalNewlineDecoder_reset__doc__},
}

var incrementalnewlinedecoder_getset = []PyGetSetDef{
	{Name: "newlines", Get: incrementalnewlinedecoder_newlines_get},
}

var textiowrapper_methods = []PyMethodDef{
	{MlName: "detach", MlMeth: methNoargs(_io_TextIOWrapper_detach), MlFlags: METH_NOARGS, MlDoc: _io_TextIOWrapper_detach__doc__},
	{MlName: "reconfigure", MlMeth: methFastcallKw(_io_TextIOWrapper_reconfigure), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: _io_TextIOWrapper_reconfigure__doc__},
	{MlName: "write", MlMeth: methO(_io_TextIOWrapper_write), MlFlags: METH_O, MlDoc: _io_TextIOWrapper_write__doc__},
	{MlName: "read", MlMeth: methFastcall(_io_TextIOWrapper_read), MlFlags: METH_FASTCALL, MlDoc: _io_TextIOWrapper_read__doc__},
	{MlName: "readline", MlMeth: methFastcall(_io_TextIOWrapper_readline), MlFlags: METH_FASTCALL, MlDoc: _io_TextIOWrapper_readline__doc__},
	{MlName: "flush", MlMeth: methNoargs(_io_TextIOWrapper_flush), MlFlags: METH_NOARGS, MlDoc: _io_TextIOWrapper_flush__doc__},
	{MlName: "close", MlMeth: methNoargs(_io_TextIOWrapper_close), MlFlags: METH_NOARGS, MlDoc: _io_TextIOWrapper_close__doc__},

	{MlName: "fileno", MlMeth: methNoargs(_io_TextIOWrapper_fileno), MlFlags: METH_NOARGS, MlDoc: _io_TextIOWrapper_fileno__doc__},
	{MlName: "seekable", MlMeth: methNoargs(_io_TextIOWrapper_seekable), MlFlags: METH_NOARGS, MlDoc: _io_TextIOWrapper_seekable__doc__},
	{MlName: "readable", MlMeth: methNoargs(_io_TextIOWrapper_readable), MlFlags: METH_NOARGS, MlDoc: _io_TextIOWrapper_readable__doc__},
	{MlName: "writable", MlMeth: methNoargs(_io_TextIOWrapper_writable), MlFlags: METH_NOARGS, MlDoc: _io_TextIOWrapper_writable__doc__},
	{MlName: "isatty", MlMeth: methNoargs(_io_TextIOWrapper_isatty), MlFlags: METH_NOARGS, MlDoc: _io_TextIOWrapper_isatty__doc__},

	{MlName: "seek", MlMeth: methFastcall(_io_TextIOWrapper_seek), MlFlags: METH_FASTCALL, MlDoc: _io_TextIOWrapper_seek__doc__},
	{MlName: "tell", MlMeth: methNoargs(_io_TextIOWrapper_tell), MlFlags: METH_NOARGS, MlDoc: _io_TextIOWrapper_tell__doc__},
	{MlName: "truncate", MlMeth: methFastcall(_io_TextIOWrapper_truncate), MlFlags: METH_FASTCALL, MlDoc: _io_TextIOWrapper_truncate__doc__},

	{MlName: "__getstate__", MlMeth: methNoargs(_PyIOBase_cannot_pickle), MlFlags: METH_NOARGS},
}

// orochi: the members __weaklistoffset__ and __dictoffset__ of C's
// textiowrapper_members are tp_weaklistoffset and tp_dictoffset below
// (PyType_FromSpec takes them and makes no members of them).
var textiowrapper_members = []PyMemberDef{
	readonlyMember(objectMember[textio]("encoding", func(o *textio) *Value { return &o.encoding }, "")),
	readonlyMember(objectMember[textio]("buffer", func(o *textio) *Value { return &o.buffer }, "")),
	readonlyMember(boolMember[textio]("line_buffering", func(o *textio) *bool { return &o.line_buffering }, "")),
	readonlyMember(boolMember[textio]("write_through", func(o *textio) *bool { return &o.write_through }, "")),
	boolMember[textio]("_finalizing", func(o *textio) *bool { return &o.finalizing }, ""),
}

var textiowrapper_getset = []PyGetSetDef{
	{Name: "name", Get: _io_TextIOWrapper_name_get},
	{Name: "closed", Get: _io_TextIOWrapper_closed_get},
	{Name: "newlines", Get: _io_TextIOWrapper_newlines_get},
	{Name: "errors", Get: _io_TextIOWrapper_errors_get},
	{Name: "_CHUNK_SIZE", Get: _io_TextIOWrapper__CHUNK_SIZE_get, Set: _io_TextIOWrapper__CHUNK_SIZE_set},
}

var (
	PyTextIOBase_Type                TypeObject
	PyIncrementalNewlineDecoder_Type TypeObject
	PyTextIOWrapper_Type             TypeObject
)

func init() {
	gcPrivateFields[reflect.TypeOf(textio{})] = []string{"pending_bytes"}
	/* Do not set Py_TPFLAGS_HAVE_GC so that tp_traverse and tp_clear are inherited */
	PyTextIOBase_Type = TypeObject{
		TpName: "_io._TextIOBase",
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE |
			Py_TPFLAGS_IMMUTABLETYPE,
		TpDoc:     textiobase_doc,
		TpMethods: textiobase_methods,
		TpGetset:  textiobase_getset,
		TpBase:    &PyIOBase_Type,
	}
	registerStaticType(&PyTextIOBase_Type)

	PyIncrementalNewlineDecoder_Type = TypeObject{
		TpName:      "_io.IncrementalNewlineDecoder",
		TpBasicsize: 40, // sizeof(nldecoder_object)
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_IMMUTABLETYPE,
		TpDoc:     _io_IncrementalNewlineDecoder___init____doc__,
		TpMethods: incrementalnewlinedecoder_methods,
		TpGetset:  incrementalnewlinedecoder_getset,
		TpInit:    _io_IncrementalNewlineDecoder___init__,
		// orochi: a heap type made from a spec inherits object's tp_new;
		// a static type whose base is object would get
		// Py_TPFLAGS_DISALLOW_INSTANTIATION instead (type_ready_set_new),
		// so the type names object_new itself (which adds __new__ to its
		// __dict__, where CPython's has none).
		TpNew:  object_new,
		layout: layoutOf[nldecoder_object](0),
	}
	registerStaticType(&PyIncrementalNewlineDecoder_Type)

	PyTextIOWrapper_Type = TypeObject{
		TpName:      "_io.TextIOWrapper",
		TpBasicsize: 200, // sizeof(textio)
		TpRepr:      textiowrapper_repr,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_IMMUTABLETYPE,
		TpDoc:            _io_TextIOWrapper___init____doc__,
		TpIternext:       textiowrapper_iternext,
		TpMethods:        textiowrapper_methods,
		TpMembers:        textiowrapper_members,
		TpGetset:         textiowrapper_getset,
		TpBase:           &PyTextIOBase_Type,
		TpInit:           _io_TextIOWrapper___init__,
		TpDictoffset:     184, // offsetof(textio, dict)
		TpWeaklistoffset: 176, // offsetof(textio, weakreflist)
		layout:           layoutOfWeak(unsafe.Offsetof(textio{}.dict), func(o *textio) **weakrefList { return &o.weakreflist }),
	}
	registerStaticType(&PyTextIOWrapper_Type)
}

/* --- The documentation (Modules/_io/textio.c, clinic) ---------------- */

const textiobase_doc = "Base class for text I/O.\n" +
	"\n" +
	"This class provides a character and line based interface to stream\n" +
	"I/O. There is no readinto method because Python's character strings\n" +
	"are immutable.\n"

const _io__TextIOBase_detach__doc__ = "detach($self, /)\n" +
	"--\n" +
	"\n" +
	"Separate the underlying buffer from the TextIOBase and return it.\n" +
	"\n" +
	"After the underlying buffer has been detached, the TextIO is in\n" +
	"an unusable state."

const _io__TextIOBase_read__doc__ = "read($self, size=-1, /)\n" +
	"--\n" +
	"\n" +
	"Read at most size characters from stream.\n" +
	"\n" +
	"Read from underlying buffer until we have size characters or we hit\n" +
	"EOF.  If size is negative or omitted, read until EOF."

const _io__TextIOBase_readline__doc__ = "readline($self, size=-1, /)\n" +
	"--\n" +
	"\n" +
	"Read until newline or EOF.\n" +
	"\n" +
	"Return an empty string if EOF is hit immediately.\n" +
	"If size is specified, at most size characters will be read."

const _io__TextIOBase_write__doc__ = "write($self, s, /)\n" +
	"--\n" +
	"\n" +
	"Write string s to stream.\n" +
	"\n" +
	"Return the number of characters written\n" +
	"(which is always equal to the length of the string)."

const _io__TextIOBase_encoding__doc__ = "Encoding of the text stream.\n" +
	"\n" +
	"Subclasses should override."

const _io__TextIOBase_newlines__doc__ = "Line endings translated so far.\n" +
	"\n" +
	"Only line endings translated during reading are considered.\n" +
	"\n" +
	"Subclasses should override."

const _io__TextIOBase_errors__doc__ = "The error setting of the decoder or encoder.\n" +
	"\n" +
	"Subclasses should override."

const _io_IncrementalNewlineDecoder___init____doc__ = "IncrementalNewlineDecoder(decoder, translate, errors='strict')\n" +
	"--\n" +
	"\n" +
	"Codec used when reading a file in universal newlines mode.\n" +
	"\n" +
	"It wraps another incremental decoder, translating \\r\\n and \\r into \\n.\n" +
	"It also records the types of newlines encountered.  When used with\n" +
	"translate=False, it ensures that the newline sequence is returned in\n" +
	"one piece. When used with decoder=None, it expects unicode strings as\n" +
	"decode input and translates newlines without first invoking an external\n" +
	"decoder."

const _io_IncrementalNewlineDecoder_decode__doc__ = "decode($self, /, input, final=False)\n" +
	"--\n" +
	"\n"

const _io_IncrementalNewlineDecoder_getstate__doc__ = "getstate($self, /)\n" +
	"--\n" +
	"\n"

const _io_IncrementalNewlineDecoder_setstate__doc__ = "setstate($self, state, /)\n" +
	"--\n" +
	"\n"

const _io_IncrementalNewlineDecoder_reset__doc__ = "reset($self, /)\n" +
	"--\n" +
	"\n"

const _io_TextIOWrapper___init____doc__ = "TextIOWrapper(buffer, encoding=None, errors=None, newline=None,\n" +
	"              line_buffering=False, write_through=False)\n" +
	"--\n" +
	"\n" +
	"Character and line based layer over a BufferedIOBase object, buffer.\n" +
	"\n" +
	"encoding gives the name of the encoding that the stream will be\n" +
	"decoded or encoded with. It defaults to locale.getencoding().\n" +
	"\n" +
	"errors determines the strictness of encoding and decoding (see\n" +
	"help(codecs.Codec) or the documentation for codecs.register) and\n" +
	"defaults to \"strict\".\n" +
	"\n" +
	"newline controls how line endings are handled. It can be None, '',\n" +
	"'\\n', '\\r', and '\\r\\n'.  It works as follows:\n" +
	"\n" +
	"* On input, if newline is None, universal newlines mode is\n" +
	"  enabled. Lines in the input can end in '\\n', '\\r', or '\\r\\n', and\n" +
	"  these are translated into '\\n' before being returned to the\n" +
	"  caller. If it is '', universal newline mode is enabled, but line\n" +
	"  endings are returned to the caller untranslated. If it has any of\n" +
	"  the other legal values, input lines are only terminated by the given\n" +
	"  string, and the line ending is returned to the caller untranslated.\n" +
	"\n" +
	"* On output, if newline is None, any '\\n' characters written are\n" +
	"  translated to the system default line separator, os.linesep. If\n" +
	"  newline is '' or '\\n', no translation takes place. If newline is any\n" +
	"  of the other legal values, any '\\n' characters written are translated\n" +
	"  to the given string.\n" +
	"\n" +
	"If line_buffering is True, a call to flush is implied when a call to\n" +
	"write contains a newline character."

const _io_TextIOWrapper_reconfigure__doc__ = "reconfigure($self, /, *, encoding=None, errors=None, newline=None,\n" +
	"            line_buffering=None, write_through=None)\n" +
	"--\n" +
	"\n" +
	"Reconfigure the text stream with new parameters.\n" +
	"\n" +
	"This also does an implicit stream flush."

const _io_TextIOWrapper_detach__doc__ = "detach($self, /)\n" +
	"--\n" +
	"\n"

const _io_TextIOWrapper_write__doc__ = "write($self, text, /)\n" +
	"--\n" +
	"\n"

const _io_TextIOWrapper_read__doc__ = "read($self, size=-1, /)\n" +
	"--\n" +
	"\n"

const _io_TextIOWrapper_readline__doc__ = "readline($self, size=-1, /)\n" +
	"--\n" +
	"\n"

const _io_TextIOWrapper_seek__doc__ = "seek($self, cookie, whence=os.SEEK_SET, /)\n" +
	"--\n" +
	"\n" +
	"Set the stream position, and return the new stream position.\n" +
	"\n" +
	"  cookie\n" +
	"    Zero or an opaque number returned by tell().\n" +
	"  whence\n" +
	"    The relative position to seek from.\n" +
	"\n" +
	"Four operations are supported, given by the following argument\n" +
	"combinations:\n" +
	"\n" +
	"- seek(0, SEEK_SET): Rewind to the start of the stream.\n" +
	"- seek(cookie, SEEK_SET): Restore a previous position;\n" +
	"  'cookie' must be a number returned by tell().\n" +
	"- seek(0, SEEK_END): Fast-forward to the end of the stream.\n" +
	"- seek(0, SEEK_CUR): Leave the current stream position unchanged.\n" +
	"\n" +
	"Any other argument combinations are invalid,\n" +
	"and may raise exceptions."

const _io_TextIOWrapper_tell__doc__ = "tell($self, /)\n" +
	"--\n" +
	"\n" +
	"Return the stream position as an opaque number.\n" +
	"\n" +
	"The return value of tell() can be given as input to seek(), to\n" +
	"restore a previous stream position."

const _io_TextIOWrapper_truncate__doc__ = "truncate($self, pos=None, /)\n" +
	"--\n" +
	"\n"

const _io_TextIOWrapper_fileno__doc__ = "fileno($self, /)\n" +
	"--\n" +
	"\n"

const _io_TextIOWrapper_seekable__doc__ = "seekable($self, /)\n" +
	"--\n" +
	"\n"

const _io_TextIOWrapper_readable__doc__ = "readable($self, /)\n" +
	"--\n" +
	"\n"

const _io_TextIOWrapper_writable__doc__ = "writable($self, /)\n" +
	"--\n" +
	"\n"

const _io_TextIOWrapper_isatty__doc__ = "isatty($self, /)\n" +
	"--\n" +
	"\n"

const _io_TextIOWrapper_flush__doc__ = "flush($self, /)\n" +
	"--\n" +
	"\n"

const _io_TextIOWrapper_close__doc__ = "close($self, /)\n" +
	"--\n" +
	"\n"
