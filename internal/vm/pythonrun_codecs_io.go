//go:build darwin || linux

// The part of the tokenizer's codecs that needs the _io module, which is
// built only where iomodule.go is (pythonrun_codecs_other.go is the rest).

package vm

import (
	"io"

	"github.com/i2y/orochi/internal/pyerr"
	"github.com/i2y/orochi/internal/tokenizer"
)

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
		if !fe.enter() {
			return nil, fe.standIn(PyErr_GetRaisedException(ts))
		}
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
