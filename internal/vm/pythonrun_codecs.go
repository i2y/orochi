// The codecs that the tokenizer reaches (Parser/tokenizer: PyUnicode_Decode
// in decode_str, translate_into_utf8 and tok_readline_recode, and io.open in
// fp_setreadl) for a source in an encoding other than UTF-8, latin-1 and
// ASCII. The tokenizer package has no object model, so a frontEnd, which
// has the thread state, is its tokenizer.Codecs.

package vm

import (
	"io"

	"github.com/i2y/orochi/internal/pyerr"
	"github.com/i2y/orochi/internal/tokenizer"
)

// raisedByCodec is the Type of the exception that stands for an exception of
// a codec that none of the tokenizer's callers matches on (as the
// exception of a warning filter does, frontEnd.raised): raise puts the
// codec's own exception back.
const raisedByCodec = "orochi:raised-by-codec"

// codecError returns the exception that a codec raised, as a pyerr
// exception for the tokenizer's callers, and clears it.
//
// _PyPegen_raise_tokenizer_init_error and _Pypegen_raise_decode_error
// match what is raised by class (LookupError, ValueError, UnicodeError, and
// SyntaxError) and use only its str(): the exception becomes a SyntaxError
// with that text. Any other exception, a codec that raised an OSError, say,
// stays what it is.
func (fe *frontEnd) codecError() *pyerr.Exception {
	ts := fe.ts
	exc := PyErr_GetRaisedException(ts)
	if exc.IsNULL() {
		return pyerr.New("SystemError", "codec failed without raising an exception")
	}
	for _, name := range [...]string{
		"UnicodeDecodeError", "UnicodeEncodeError", "UnicodeError",
		"ValueError", "LookupError", "SyntaxError",
	} {
		typ := builtinExceptionByName(name)
		if typ == nil || !PyErr_GivenExceptionMatches(ts, exc, typeValue(typ)) {
			continue
		}
		if name == "SyntaxError" {
			// A codec that raises a SyntaxError is left as it is.
			break
		}
		msg := PyObject_Str(ts, exc)
		if msg.IsNULL() {
			// str() failed: that exception is what the caller sees,
			// as PyObject_Str's failure is in C.
			return fe.standIn(PyErr_GetRaisedException(ts))
		}
		return pyerr.New(name, asStr(msg).goString())
	}
	return fe.standIn(exc)
}

// standIn returns an exception that fe.raise turns back into exc.
func (fe *frontEnd) standIn(exc Value) *pyerr.Exception {
	stand := pyerr.New(raisedByCodec, "")
	if fe.raised == nil {
		fe.raised = make(map[*pyerr.Exception]Value)
	}
	fe.raised[stand] = exc
	return stand
}

// Decode is tokenizer.Codecs.Decode: PyUnicode_Decode of data from
// encoding with errors, and PyUnicode_AsUTF8String of the str.
func (fe *frontEnd) Decode(encoding, errors string, data []byte, utf8 bool) (string, *pyerr.Exception) {
	ts := fe.ts
	// A NULL errors is the strict handler (decode_str, tok_underflow_file).
	errs := cstr(errors)
	if errors == "strict" {
		errs = cstring{}
	}
	text := PyUnicode_Decode(ts, string(data), cstr(encoding), errs)
	if text.IsNULL() {
		return "", fe.codecError()
	}
	if !utf8 {
		return "", nil
	}
	encoded := PyUnicode_AsUTF8String(ts, text)
	if encoded.IsNULL() {
		return "", fe.codecError()
	}
	return PyBytes_AS_STRING(encoded), nil
}

// OpenReadline is tokenizer.Codecs.OpenReadline: the readline of the
// stream that fp_setreadl opens,
//
//	stream = io.open(fd, "r", -1, enc, None, None, False)
//	readline = stream.readline
//	if pos > 0: readline()
//
// over data. orochi has no file descriptor to seek on, so the stream is
// a TextIOWrapper over a BytesIO of the rest of the file (which reads it
// in chunks of 8192 bytes, as it does a file), and the readline that
// discards the byte that C seeks back to is made here.
func (fe *frontEnd) OpenReadline(encoding string, data []byte) (tokenizer.ReadlineFunc, *pyerr.Exception) {
	ts := fe.ts
	// orochi: the types of _io, not the module io, which needs the library.
	buffer := PyObject_CallFunctionObjArgs(ts, typeValue(&PyBytesIO_Type),
		PyBytes_FromStringAndSize(string(data)))
	if buffer.IsNULL() {
		return nil, fe.codecError()
	}
	stream := PyObject_CallFunctionObjArgs(ts, typeValue(&PyTextIOWrapper_Type),
		buffer, PyUnicode_FromString(encoding), Py_None, Py_None, Py_False)
	if stream.IsNULL() {
		return nil, fe.codecError()
	}
	readline := PyObject_GetAttr(ts, stream, _Py_ID.readline.value())
	if readline.IsNULL() {
		return nil, fe.codecError()
	}
	if PyObject_CallNoArgs(ts, readline).IsNULL() {
		return nil, fe.codecError()
	}
	return func() ([]byte, error) {
		line := PyObject_CallNoArgs(ts, readline)
		if line.IsNULL() {
			return nil, fe.codecError()
		}
		if !PyUnicode_Check(line) {
			PyErr_Format(ts, PyExc_TypeError, "readline() returned a non-string object")
			return nil, fe.codecError()
		}
		if PyUnicode_GET_LENGTH(asStr(line)) == 0 {
			return nil, io.EOF
		}
		encoded := PyUnicode_AsUTF8String(ts, line)
		if encoded.IsNULL() {
			return nil, fe.codecError()
		}
		return []byte(PyBytes_AS_STRING(encoded)), nil
	}, nil
}

// programText is parser.ParserOptions.ProgramText:
// _PyErr_ProgramDecodedTextObject(filename, lineno, encoding), which
// _PyPegen_raise_error_known_location calls to read the line of a SyntaxError
// from the file that the error names.
func (fe *frontEnd) programText(filename string, lineno int, encoding string) (string, bool) {
	text := _PyErr_ProgramDecodedTextObject(fe.ts, PyUnicode_FromString(filename), lineno, encoding)
	if text.IsNULL() {
		return "", false
	}
	return asStr(text).goString(), true
}
