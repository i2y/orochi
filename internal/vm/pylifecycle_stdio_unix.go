//go:build darwin || linux

// create_stdio of Python/pylifecycle.c of CPython 3.14.6 for the
// platforms whose _io module is built: the standard streams are
// _io.TextIOWrapper over _io.open (or, for an embedded Go stream, over
// the buffered _io stream of stdioRawIO).

package vm

import (
	"io"
	"os"
)

// stdioIOModule imports the _io module for init_sys_streams, as
// CPython's does: the start-up does not import the io module.
//
// orochi: when config gives a standard stream that create_stdio wraps in
// a stdioRawIO (stdioEmbedded), the io module is imported too, to
// register stdioRawIO with io.RawIOBase: like FileIO, which io.py
// registers there, it implements the binary raw stream interface but has
// no Python subclass of the ABC.
func stdioIOModule(ts *ThreadState, config *PyConfig) Value {
	ioModule := PyImport_ImportModule(ts, "_io")
	if ioModule.IsNULL() || !stdioEmbedded(config) {
		return ioModule
	}
	pyIO := PyImport_ImportModule(ts, "io")
	if pyIO.IsNULL() {
		return NULL
	}
	rawIOBase := PyObject_GetAttr(ts, pyIO, _Py_ID.RawIOBase.value())
	if rawIOBase.IsNULL() {
		return NULL
	}
	if PyObject_CallMethodObjArgs(ts, rawIOBase, _Py_ID.register.value(), typeValue(&stdioRawIO_Type)).IsNULL() {
		return NULL
	}
	return ioModule
}

// stdioEmbedded reports whether a standard stream of config is a Go
// reader or writer other than an *os.File, which create_stdio wraps in a
// stdioRawIO.
func stdioEmbedded(config *PyConfig) bool {
	for _, f := range []any{readerOrNil(config.Stdin), writerOrNil(config.Stdout), writerOrNil(config.Stderr)} {
		if _, ok := f.(*os.File); f != nil && !ok {
			return true
		}
	}
	return false
}

// create_stdio returns the standard stream name ("<stdin>", "<stdout>"
// or "<stderr>"), for writing when write_mode is set, with encoding and
// errors: CPython's create_stdio. f is the Go reader or writer of
// PyConfig's Stdin, Stdout or Stderr; an *os.File gives the file
// descriptor that CPython's fd argument has, and another reader or
// writer becomes a stdioRawIO (orochi: see stdio_rawio_unix.go). A nil
// f is CPython's invalid file descriptor.
func create_stdio(tstate *ThreadState, config *PyConfig, ioModule Value, f any, write_mode int, name string, encoding, errors string) Value {
	var buf, stream, text, raw, res Value
	var encodingStr, errorsStr, newlineStr Value
	var mode, newline string
	var lineBuffering, writeThrough Value
	var buffering, isatty, fd int
	bufferedStdio := config.BufferedStdio

	fd = -1
	if f == nil {
		return Py_None
	}

	/* stdin is always opened in buffered mode, first because it shouldn't
	   make a difference in common use cases, second because TextIOWrapper
	   depends on the presence of a read1() method which only exists on
	   buffered streams.
	*/
	if bufferedStdio == 0 && write_mode != 0 {
		buffering = 0
	} else {
		buffering = -1
	}
	if write_mode != 0 {
		mode = "wb"
	} else {
		mode = "rb"
	}

	if file, ok := f.(*os.File); ok && file != nil {
		fd = int(file.Fd())
		if _Py_IsValidFD(tstate, fd) == 0 {
			return Py_None
		}
		buf = PyObject_CallMethodObjArgs(tstate, ioModule, _Py_ID.open.value(),
			MakeInt(int64(fd)), PyUnicode_FromString(mode), MakeInt(int64(buffering)),
			Py_None, Py_None, /* encoding, errors */
			Py_None, Py_False) /* newline, closefd */
	} else {
		var r io.Reader
		var w io.Writer
		// orochi: the interpreters of the run read and write the
		// stream through the locks of the run's C streams.
		if write_mode != 0 {
			w, _ = f.(io.Writer)
			w = cStdioWriter(tstate.interp.runtime, w)
		} else {
			r, _ = f.(io.Reader)
			r = cStdioReader(tstate.interp.runtime, r)
		}
		raw = newStdioRawIO(tstate, r, w)
		if raw.IsNULL() {
			goto error
		}
		// orochi: FileIO's mode attribute comes from its constructor;
		// the embedded raw stream gets the mode that create_stdio chose.
		if PyObject_SetAttr(tstate, raw, _Py_ID.mode.value(), PyUnicode_FromString(mode)) < 0 {
			goto error
		}
		if buffering != 0 {
			state := _PyIO_GetState(tstate)
			bufferedType := state.PyBufferedReader_Type
			if write_mode != 0 {
				bufferedType = state.PyBufferedWriter_Type
			}
			buf = PyObject_CallFunctionObjArgs(tstate, typeValue(bufferedType), raw)
		} else {
			buf = raw
		}
	}
	if buf.IsNULL() {
		goto error
	}

	if buffering != 0 {
		raw = PyObject_GetAttr(tstate, buf, _Py_ID.raw.value())
		if raw.IsNULL() {
			goto error
		}
	} else {
		raw = buf
	}

	text = PyUnicode_FromString(name)
	if text.IsNULL() || PyObject_SetAttr(tstate, raw, _Py_ID.name.value(), text) < 0 {
		goto error
	}
	res = PyObject_CallMethodNoArgs(tstate, raw, _Py_ID.isatty.value())
	if res.IsNULL() {
		goto error
	}
	isatty = PyObject_IsTrue(tstate, res)
	if isatty == -1 {
		goto error
	}
	if bufferedStdio == 0 {
		writeThrough = Py_True
	} else {
		writeThrough = Py_False
	}
	// orochi: fd == fileno(stderr) is exact for an *os.File; an embedded
	// stderr stream has no file descriptor, so its name stands for it.
	if bufferedStdio != 0 && (isatty != 0 || fd == int(os.Stderr.Fd()) || name == "<stderr>") {
		lineBuffering = Py_True
	} else {
		lineBuffering = Py_False
	}

	/* sys.stdin: split lines at "\n".
	   sys.stdout and sys.stderr: don't translate newlines (use "\n"). */
	newline = "\n"

	encodingStr = PyUnicode_FromString(encoding)
	if encodingStr.IsNULL() {
		goto error
	}
	errorsStr = PyUnicode_FromString(errors)
	if errorsStr.IsNULL() {
		goto error
	}
	newlineStr = PyUnicode_FromString(newline)
	if newlineStr.IsNULL() {
		goto error
	}

	stream = PyObject_CallMethodObjArgs(tstate, ioModule, _Py_ID.TextIOWrapper.value(),
		buf, encodingStr, errorsStr, newlineStr, lineBuffering, writeThrough)
	if stream.IsNULL() {
		goto error
	}

	if write_mode != 0 {
		mode = "w"
	} else {
		mode = "r"
	}
	text = PyUnicode_FromString(mode)
	if text.IsNULL() || PyObject_SetAttr(tstate, stream, _Py_ID.mode.value(), text) < 0 {
		goto error
	}
	return stream

error:
	if fd >= 0 && PyErr_ExceptionMatches(tstate, PyExc_OSError) && _Py_IsValidFD(tstate, fd) == 0 {
		/* Issue #24891: the file descriptor was closed after the first
		   _Py_IsValidFD() check was called. Ignore the OSError and set the
		   stream to None. */
		PyErr_Clear(tstate)
		return Py_None
	}
	return NULL
}
