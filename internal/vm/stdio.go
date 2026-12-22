// A stand-in for the text streams of sys.stdin, sys.stdout and sys.stderr
// until the start-up makes them with create_stdio over Modules/_io
// (iomodule.go and the other files of the io module): the io.TextIOWrapper
// over an io.BufferedReader or io.BufferedWriter over an io.FileIO that
// create_stdio of Python/pylifecycle.c makes, as one object over a Go
// io.Reader or io.Writer. Its methods translate those of
// Modules/_io/textio.c of CPython 3.14.6 that the standard streams use,
// with what the buffered and raw layers below them do folded in.
//
// orochi: how the stand-in differs from CPython's streams:
//   - Its type is named _io.TextIOWrapper, as the type of CPython's
//     streams is, so repr() and type names are CPython's; but it is not the
//     class of the io module, and its io.UnsupportedOperation is a class
//     of its own (see stdioUnsupportedOperation).
//   - There is no buffer attribute (sys.stdout.buffer) and no detach():
//     the binary layer is folded into the stream. Neither are there
//     reconfigure(), seek(), tell(), truncate(), the _CHUNK_SIZE getset and
//     the _finalizing member.
//   - Output waits in the stream until a flush: the TextIOWrapper's
//     pending bytes (8 KiB chunks) and the BufferedWriter's buffer
//     (io.DEFAULT_BUFFER_SIZE, 128 KiB) are one buffer of 128 KiB, which
//     the stream writes out whole when it is full, where CPython writes it
//     out in parts. What a reader of the stream gets is the same; only the
//     moments of the writes differ.
//   - fileno() returns the file descriptor of an *os.File, as FileIO's
//     does; a stream over another io.Reader or io.Writer has none and
//     raises io.UnsupportedOperation, as a stream over a BytesIO does.
//   - isatty() is true for an *os.File that is a character device other
//     than os.DevNull (CPython asks the terminal driver with isatty(3),
//     which other character devices answer no).
//   - Lines are read with the encodings that PyUnicode_Decode knows
//     (UTF-8, ASCII and Latin-1): the decoder of the stream's encoding is
//     not an incremental decoder of the codec registry, which is not
//     translated, but the stream decodes whole lines (or all that is
//     left), so no character is split.

package vm

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"os"
	"reflect"
	"sync"
	"syscall"
	"unsafe"
)

// stdioTextStream is a standard stream: see the header.
type stdioTextStream struct {
	Object

	// dict is the instance dict (TextIOWrapper's tp_dictoffset), which
	// holds the mode attribute that create_stdio sets.
	dict *DictObject

	// r is the stream read from, or nil when the stream is not readable
	// (CPython's decoder == NULL); w is the stream written to, or nil
	// when it is not writable (encoder == NULL).
	r *bufio.Reader
	w io.Writer

	// file is the io.Reader or io.Writer the stream was made with, which
	// fileno() and isatty() look at.
	file any

	// name is the name of the raw stream (FileIO's name attribute, which
	// create_stdio sets to "<stdin>", "<stdout>" or "<stderr>"); encoding
	// and errors are those of the TextIOWrapper.
	name     Value
	encoding Value
	errors   Value

	// encodingStr and errorsStr are encoding and errors as Go strings.
	encodingStr string
	errorsStr   string

	lineBuffering bool
	writeThrough  bool

	// writenl is the newline that "\n" becomes on writing, or "" for none
	// (CPython's writenl); readtranslate is set for universal newlines on
	// reading (newline=None), where "\r" and "\r\n" become "\n".
	writenl       string
	readtranslate bool

	// pending are the encoded bytes waiting to be written: see the header.
	pending []byte

	// decodedChars are the characters read and decoded but not yet
	// returned (CPython's decoded_chars, decoded_chars_used being 0); eof
	// is set once r has no more to give.
	decodedChars Value
	eof          bool

	closed bool
}

// DEFAULT_BUFFER_SIZE is io.DEFAULT_BUFFER_SIZE (Modules/_io/_iomodule.h).
const DEFAULT_BUFFER_SIZE = 128 * 1024

// stdioTextStream_Type is the type of the standard streams.
var stdioTextStream_Type TypeObject

// asStdio returns the stream op refers to.
func asStdio(op Value) *stdioTextStream { return cast[stdioTextStream](op.O) }

// newStdioTextStream returns a new text stream that reads from r (nil for
// a stream that is not readable) or writes to w (nil for one that is not
// writable), named name (the name attribute of CPython's raw FileIO), with
// encoding and the error handler errors. newline is the TextIOWrapper's
// newline argument, nil for None: create_stdio passes "\n" on POSIX
// (lines end with "\n", nothing is translated) and None on Windows
// (universal newlines on reading, "\n" written as "\r\n").
// orochi: the other newlines of TextIOWrapper ("", "\r" and "\r\n")
// are not supported: newStdioTextStream panics.
// lineBuffering and writeThrough are those of the TextIOWrapper:
// create_stdio sets write_through for unbuffered output (-u) and
// line_buffering for buffered output to a terminal or to stderr.
//
// It stands for the part of create_stdio of Python/pylifecycle.c that
// calls io.open() and io.TextIOWrapper(); the caller sets the mode
// attribute, as create_stdio does.
func newStdioTextStream(ts *ThreadState, r io.Reader, w io.Writer, name, encoding, errors string, newline *string, lineBuffering, writeThrough bool) Value {
	op := PyType_GenericAlloc(ts, &stdioTextStream_Type, 0)
	if op.IsNULL() {
		return NULL
	}
	self := asStdio(op)
	if r != nil {
		self.r = bufio.NewReaderSize(r, DEFAULT_BUFFER_SIZE)
		self.file = r
	}
	if w != nil {
		self.w = w
		self.file = w
	}
	self.name = PyUnicode_FromString(name)
	self.encoding = PyUnicode_FromString(encoding)
	self.errors = PyUnicode_FromString(errors)
	self.encodingStr = encoding
	self.errorsStr = errors
	self.lineBuffering = lineBuffering
	self.writeThrough = writeThrough

	// From _io_TextIOWrapper___init___impl.
	if newline != nil && *newline != "\n" {
		panic("orochi: newStdioTextStream: newline " + *newline)
	}
	self.readtranslate = newline == nil
	if newline == nil && MS_WINDOWS {
		self.writenl = "\r\n"
	}
	return op
}

// cStdioWriter returns w, the Go writer of the stdout or stderr of the
// run runtime, as the run writes to it: an *os.File as it is (the system
// orders the writes of its file descriptor), another writer behind the
// lock of its C stream (stdoutLock or stderrLock), as the C library's
// stdio functions take the lock of their FILE. A stderr that is the same
// Go writer as stdout takes stdout's lock, as the system would order the
// writes of one file descriptor. orochi: the interpreters of a run write
// to its writers, and those with GILs of their own at once.
func cStdioWriter(runtime *_PyRuntimeState, w io.Writer) io.Writer {
	if _, ok := w.(*os.File); ok || w == nil {
		return w
	}
	mu := &runtime.stdoutLock
	if !cStdioSameWriter(w, runtime.stdout) && cStdioSameWriter(w, runtime.stderr) {
		mu = &runtime.stderrLock
	}
	return &cStdioLockedWriter{w: w, mu: mu, runtime: runtime}
}

// cStdioSameWriter reports whether a and b are the same Go writer, as a
// run's stdout and stderr may be. Writers of a type that cannot be
// compared are not the same: they share stdout's lock (cStdioWriter).
func cStdioSameWriter(a, b io.Writer) bool {
	if a == nil || b == nil {
		return false
	}
	t := reflect.TypeOf(a)
	return t == reflect.TypeOf(b) && t.Comparable() && a == b
}

// cStdioReader returns r, the Go reader of the stdin of the run runtime,
// as the run reads it: cStdioWriter's for stdin, behind stdinLock.
func cStdioReader(runtime *_PyRuntimeState, r io.Reader) io.Reader {
	if _, ok := r.(*os.File); ok || r == nil {
		return r
	}
	return &cStdioLockedReader{r: r, mu: &runtime.stdinLock, runtime: runtime}
}

// cStdioLockedWriter is a Go writer of a run's stdout or stderr that takes
// the lock of its C stream (cStdioWriter).
type cStdioLockedWriter struct {
	w       io.Writer
	mu      *sync.Mutex
	runtime *_PyRuntimeState
}

func (s *cStdioLockedWriter) Write(p []byte) (int, error) {
	if s.runtime.end.ch != nil {
		// p can be memory of a mapped file: its fault, which only the
		// goroutine of the run survives, must not come in the host's code,
		// which can hold a lock (runtime_end.go).
		p = bytes.Clone(p)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}

// Flush flushes the writer when it buffers (fflush).
func (s *cStdioLockedWriter) Flush() error {
	f, ok := s.w.(interface{ Flush() error })
	if !ok {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return f.Flush()
}

// cStdioLockedReader is the Go reader of a run's stdin that takes the lock
// of the run's input stream (cStdioReader).
type cStdioLockedReader struct {
	r       io.Reader
	mu      *sync.Mutex
	runtime *_PyRuntimeState
}

func (s *cStdioLockedReader) Read(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.runtime.end.ch == nil {
		return s.r.Read(p)
	}
	// As Write: the host's code does not see p.
	buf := make([]byte, min(len(p), 64<<10))
	n, err := s.r.Read(buf)
	copy(p, buf[:n])
	return n, err
}

// stdioIsatty reports whether f, an io.Reader or io.Writer given to
// newStdioTextStream, is a terminal (see the header).
func stdioIsatty(f any) bool {
	file, ok := f.(*os.File)
	if !ok {
		return false
	}
	fi, err := file.Stat()
	if err != nil || fi.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	if devnull, err := os.Stat(os.DevNull); err == nil && os.SameFile(fi, devnull) {
		return false
	}
	return true
}

// stdioUnsupportedOperation returns io.UnsupportedOperation, which
// iomodule_exec of Modules/_io/_iomodule.c makes: an exception class
// derived from OSError and ValueError. orochi: it is made per
// interpreter when first needed, until the start-up makes the standard
// streams over the io module: then it is the class of the io module's
// state, _PyIO_GetState(ts).unsupportedOperation, so that
// io.UnsupportedOperation catches the errors of the standard streams.
func stdioUnsupportedOperation(ts *ThreadState) Value {
	st := sysStateOf(ts.interp)
	if !st.unsupportedOperation.IsNULL() {
		return st.unsupportedOperation
	}
	/* UnsupportedOperation inherits from ValueError and OSError */
	args := PyTuple_Pack(PyUnicode_FromString("UnsupportedOperation"),
		PyTuple_Pack(typeValue(PyExc_OSError), typeValue(PyExc_ValueError)),
		PyDict_New())
	unsupported_operation := PyObject_Call(ts, typeValue(&PyType_Type), asTuple(args), nil)
	if unsupported_operation.IsNULL() {
		return NULL
	}
	if PyObject_SetAttrString(ts, unsupported_operation, "__module__", _Py_ID.io.value()) < 0 {
		return NULL
	}
	st.unsupportedOperation = unsupported_operation
	return unsupported_operation
}

// _unsupported raises io.UnsupportedOperation(message).
func _unsupported(ts *ThreadState, message string) Value {
	unsupported_operation := stdioUnsupportedOperation(ts)
	if unsupported_operation.IsNULL() {
		return NULL
	}
	PyErr_SetObject(ts, asType(unsupported_operation), PyUnicode_FromString(message))
	return NULL
}

// stdioSetFromGoError raises the OSError of err, an error of the Go
// stream: the one of its errno when it has one.
func stdioSetFromGoError(ts *ThreadState, err error) {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		PyErr_SetFromErrno(ts, PyExc_OSError, int(errno))
		return
	}
	PyErr_SetString(ts, PyExc_OSError, err.Error())
}

// stdio_check_closed is CHECK_CLOSED: it raises ValueError and returns
// false when the stream is closed.
func stdio_check_closed(ts *ThreadState, self *stdioTextStream) bool {
	if self.closed {
		PyErr_SetString(ts, PyExc_ValueError, "I/O operation on closed file.")
		return false
	}
	return true
}

/* Flush the internal write buffer. This doesn't explicitly flush the
   underlying buffered object, though. */
//
// orochi: the buffered object is folded in (see the header): the bytes
// go to the Go stream.
func _stdio_writeflush(ts *ThreadState, self *stdioTextStream) int {
	if len(self.pending) == 0 {
		return 0
	}
	b := self.pending
	self.pending = nil
	// NOTE: We cleared buffer but we don't know how many bytes are actually written
	// when an error occurred.
	for len(b) > 0 {
		n, err := self.w.Write(b)
		if err != nil {
			if errors.Is(err, syscall.EINTR) {
				// _PyIO_trap_eintr
				b = b[n:]
				continue
			}
			stdioSetFromGoError(ts, err)
			return -1
		}
		b = b[n:]
	}
	return 0
}

// stdio_write is the parsing of write's argument that Argument Clinic
// generates.
func stdio_write(ts *ThreadState, self, arg Value) Value {
	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, "write", "argument", "str", arg)
		return NULL
	}
	text := arg
	return stdio_write_impl(ts, asStdio(self), text)
}

// stdio_write_impl is _io_TextIOWrapper_write_impl: write(text) writes
// the str text and returns its length.
func stdio_write_impl(ts *ThreadState, self *stdioTextStream, text Value) Value {
	var b Value
	var textlen int
	haslf := false
	needflush, text_needflush := false, false

	if !stdio_check_closed(ts, self) {
		return NULL
	}

	if self.w == nil {
		return _unsupported(ts, "not writable")
	}

	textlen = PyUnicode_GET_LENGTH(asStr(text))

	if self.writenl != "" || self.lineBuffering {
		if PyUnicode_FindChar(asStr(text), '\n', 0, PyUnicode_GET_LENGTH(asStr(text)), 1) != -1 {
			haslf = true
		}
	}

	if haslf && self.writenl != "" {
		newtext := PyUnicode_Replace(ts, text, PyUnicode_FromString("\n"), PyUnicode_FromString(self.writenl), -1)
		if newtext.IsNULL() {
			return NULL
		}
		text = newtext
	}

	if self.writeThrough {
		text_needflush = true
	}
	if self.lineBuffering &&
		(haslf ||
			PyUnicode_FindChar(asStr(text), '\r', 0, PyUnicode_GET_LENGTH(asStr(text)), 1) != -1) {
		needflush = true
	}

	b = PyUnicode_AsEncodedString(ts, text, cstr(self.encodingStr), cstr(self.errorsStr))
	if b.IsNULL() {
		return NULL
	}

	// orochi: the pending bytes and the BufferedWriter's buffer are one
	// (see the header).
	self.pending = append(self.pending, PyBytes_AS_STRING(b)...)
	if len(self.pending) >= DEFAULT_BUFFER_SIZE || needflush || text_needflush {
		if _stdio_writeflush(ts, self) < 0 {
			return NULL
		}
	}

	return PyLong_FromSsize_t(textlen)
}

// stdio_flush is _io_TextIOWrapper_flush_impl: flush() writes the
// pending output.
func stdio_flush(ts *ThreadState, op Value) Value {
	self := asStdio(op)
	if !stdio_check_closed(ts, self) {
		return NULL
	}
	if _stdio_writeflush(ts, self) < 0 {
		return NULL
	}
	// orochi: buffer.flush() flushes the BufferedWriter's buffer, which is
	// the pending bytes; a Go stream that buffers is flushed too.
	if f, ok := self.w.(interface{ Flush() error }); ok {
		if err := f.Flush(); err != nil {
			stdioSetFromGoError(ts, err)
			return NULL
		}
	}
	return Py_None
}

// stdio_read_chunk reads more characters into decodedChars. It returns 1
// when it read some, 0 at the end of the stream, and -1 with an
// exception. orochi: it stands for textiowrapper_read_chunk; it reads a
// line, or what is left before the end of the stream, so that no
// character is split between chunks.
func stdio_read_chunk(ts *ThreadState, self *stdioTextStream) int {
	if self.r == nil {
		_unsupported(ts, "not readable")
		return -1
	}
	if self.eof {
		return 0
	}
	line, err := self.r.ReadString('\n')
	if err != nil {
		if errors.Is(err, io.EOF) {
			self.eof = true
		} else {
			stdioSetFromGoError(ts, err)
			return -1
		}
	}
	if line == "" {
		return 0
	}
	decoded := PyUnicode_Decode(ts, line, cstr(self.encodingStr), cstr(self.errorsStr))
	if decoded.IsNULL() {
		return -1
	}
	if self.readtranslate {
		// orochi: what the IncrementalNewlineDecoder does: "\r\n" and "\r"
		// become "\n". A "\r" at the end of a chunk can only be at the end
		// of the stream here, since chunks end with "\n".
		decoded = PyUnicode_Replace(ts, decoded, PyUnicode_FromString("\r\n"), PyUnicode_FromString("\n"), -1)
		if decoded.IsNULL() {
			return -1
		}
		decoded = PyUnicode_Replace(ts, decoded, PyUnicode_FromString("\r"), PyUnicode_FromString("\n"), -1)
		if decoded.IsNULL() {
			return -1
		}
	}
	if self.decodedChars.IsNULL() {
		self.decodedChars = decoded
	} else {
		self.decodedChars = PyUnicode_Concat(ts, self.decodedChars, decoded)
		if self.decodedChars.IsNULL() {
			return -1
		}
	}
	return 1
}

// stdio_take returns the first n of the decoded characters and keeps the
// rest.
func stdio_take(self *stdioTextStream, n int) Value {
	if self.decodedChars.IsNULL() {
		return PyUnicode_FromString("")
	}
	chars := asStr(self.decodedChars)
	length := PyUnicode_GET_LENGTH(chars)
	if n >= length {
		result := self.decodedChars
		self.decodedChars = NULL
		return result
	}
	result := PyUnicode_Substring(chars, 0, n).value()
	self.decodedChars = PyUnicode_Substring(chars, n, length).value()
	return result
}

// stdio_read is the parsing of read's argument that Argument Clinic
// generates.
func stdio_read(ts *ThreadState, self Value, args []Value) Value {
	nargs := len(args)
	n := -1

	if !_PyArg_CheckPositional(ts, "read", nargs, 0, 1) {
		return NULL
	}
	if nargs < 1 {
		goto skip_optional
	}
	// _Py_convert_optional_to_ssize_t
	if !Is(args[0], Py_None) {
		if !_PyIndex_Check(args[0]) {
			PyErr_Format(ts, PyExc_TypeError, "argument should be integer or None, not '%.200s'",
				Py_TYPE(args[0]).TpName)
			return NULL
		}
		n = PyNumber_AsSsize_t(ts, args[0], PyExc_OverflowError)
		if n == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
	}
skip_optional:
	return stdio_read_impl(ts, asStdio(self), n)
}

// stdio_read_impl is _io_TextIOWrapper_read_impl: read(size=-1) reads at
// most size characters, or all that is left when size is negative.
func stdio_read_impl(ts *ThreadState, self *stdioTextStream, n int) Value {
	if !stdio_check_closed(ts, self) {
		return NULL
	}
	if self.r == nil {
		return _unsupported(ts, "not readable")
	}

	if _stdio_flush_for_read(ts, self) < 0 {
		return NULL
	}

	if n < 0 {
		/* Read everything */
		for {
			res := stdio_read_chunk(ts, self)
			if res < 0 {
				return NULL
			}
			if res == 0 {
				break
			}
		}
		return stdio_take(self, int(^uint(0)>>1))
	}

	/* Keep reading chunks until we have n characters to return */
	for self.decodedChars.IsNULL() || PyUnicode_GET_LENGTH(asStr(self.decodedChars)) < n {
		res := stdio_read_chunk(ts, self)
		if res < 0 {
			return NULL
		}
		if res == 0 { /* EOF */
			break
		}
	}
	return stdio_take(self, n)
}

// _stdio_flush_for_read writes the pending output before a read, as
// textiowrapper's read and readline do (_textiowrapper_writeflush).
func _stdio_flush_for_read(ts *ThreadState, self *stdioTextStream) int {
	if self.w == nil {
		return 0
	}
	return _stdio_writeflush(ts, self)
}

// _stdio_readline is _textiowrapper_readline: it returns the next line,
// at most limit characters of it when limit is not negative.
func _stdio_readline(ts *ThreadState, self *stdioTextStream, limit int) Value {
	if !stdio_check_closed(ts, self) {
		return NULL
	}

	if _stdio_flush_for_read(ts, self) < 0 {
		return NULL
	}

	for {
		if !self.decodedChars.IsNULL() {
			chars := asStr(self.decodedChars)
			length := PyUnicode_GET_LENGTH(chars)
			endpos := PyUnicode_FindChar(chars, '\n', 0, length, 1)
			if endpos >= 0 {
				endpos++
				if limit >= 0 && endpos > limit {
					endpos = limit
				}
				return stdio_take(self, endpos)
			}
			if limit >= 0 && length >= limit {
				return stdio_take(self, limit)
			}
		}
		res := stdio_read_chunk(ts, self)
		if res < 0 {
			return NULL
		}
		if res == 0 {
			break
		}
	}
	if limit >= 0 {
		return stdio_take(self, limit)
	}
	return stdio_take(self, int(^uint(0)>>1))
}

// stdio_readline is the parsing of readline's argument that Argument
// Clinic generates.
func stdio_readline(ts *ThreadState, self Value, args []Value) Value {
	nargs := len(args)
	size := -1

	if !_PyArg_CheckPositional(ts, "readline", nargs, 0, 1) {
		return NULL
	}
	if nargs < 1 {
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
	return stdio_readline_impl(ts, asStdio(self), size)
}

// stdio_readline_impl is _io_TextIOWrapper_readline_impl:
// readline(size=-1) reads until a newline or the end of the stream.
func stdio_readline_impl(ts *ThreadState, self *stdioTextStream, size int) Value {
	return _stdio_readline(ts, self, size)
}

// stdio_readlines is IOBase.readlines(hint=-1) of Modules/_io/iobase.c:
// the list of the lines, until their total length reaches hint when hint
// is positive.
func stdio_readlines(ts *ThreadState, op Value, args []Value) Value {
	nargs := len(args)
	hint := -1
	var length int

	if !_PyArg_CheckPositional(ts, "readlines", nargs, 0, 1) {
		return NULL
	}
	if nargs >= 1 && !Is(args[0], Py_None) {
		// _Py_convert_optional_to_ssize_t
		if !_PyIndex_Check(args[0]) {
			PyErr_Format(ts, PyExc_TypeError, "argument should be integer or None, not '%.200s'",
				Py_TYPE(args[0]).TpName)
			return NULL
		}
		hint = PyNumber_AsSsize_t(ts, args[0], PyExc_OverflowError)
		if hint == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
	}

	result := PyList_New(0).value()

	if hint <= 0 {
		/* XXX special-casing this made sense in the Python version in order
		   to remove the bytecode interpretation overhead, but it could
		   probably be removed here. */
		ret := PyObject_CallMethodObjArgs(ts, result, _Py_ID.extend.value(), op)
		if ret.IsNULL() {
			return NULL
		}
		return result
	}

	it := PyObject_GetIter(ts, op)
	if it.IsNULL() {
		return NULL
	}

	for {
		line := PyIter_Next(ts, it)
		if line.IsNULL() {
			if PyErr_Occurred(ts) != nil {
				return NULL
			}
			break /* StopIteration raised */
		}

		if PyList_Append(ts, result, line) < 0 {
			return NULL
		}
		line_length := PyObject_Size(ts, line)
		if line_length < 0 {
			return NULL
		}
		if line_length > hint-length {
			break
		}
		length += line_length
	}

	return result
}

// stdio_writelines is IOBase.writelines(lines) of Modules/_io/iobase.c:
// it writes each of lines.
func stdio_writelines(ts *ThreadState, op, lines Value) Value {
	var iter Value

	if !stdio_check_closed(ts, asStdio(op)) {
		return NULL
	}

	iter = PyObject_GetIter(ts, lines)
	if iter.IsNULL() {
		return NULL
	}

	for {
		var res Value
		line := PyIter_Next(ts, iter)
		if line.IsNULL() {
			if PyErr_Occurred(ts) != nil {
				return NULL
			} else {
				break /* Stop Iteration */
			}
		}

		res = PyObject_CallMethodObjArgs(ts, op, _Py_ID.write.value(), line)
		if res.IsNULL() {
			return NULL
		}
	}
	return Py_None
}

// stdio_fileno is _io_TextIOWrapper_fileno_impl: fileno() returns the
// file descriptor (see the header).
func stdio_fileno(ts *ThreadState, op Value) Value {
	self := asStdio(op)
	if file, ok := self.file.(*os.File); ok {
		// orochi: FileIO.fileno() raises ValueError once its fd is closed;
		// the standard streams do not close theirs (closefd=False).
		return PyLong_FromLong(int64(file.Fd()))
	}
	return _unsupported(ts, "fileno")
}

// stdio_seekable is _io_TextIOWrapper_seekable_impl: False, the stand-in
// does not seek.
func stdio_seekable(ts *ThreadState, op Value) Value {
	self := asStdio(op)
	if !stdio_check_closed(ts, self) {
		return NULL
	}
	return Py_False
}

// stdio_readable is _io_TextIOWrapper_readable_impl.
func stdio_readable(ts *ThreadState, op Value) Value {
	self := asStdio(op)
	if !stdio_check_closed(ts, self) {
		return NULL
	}
	return PyBool_FromLong(self.r != nil)
}

// stdio_writable is _io_TextIOWrapper_writable_impl.
func stdio_writable(ts *ThreadState, op Value) Value {
	self := asStdio(op)
	if !stdio_check_closed(ts, self) {
		return NULL
	}
	return PyBool_FromLong(self.w != nil)
}

// stdio_isatty is _io_TextIOWrapper_isatty_impl.
func stdio_isatty(ts *ThreadState, op Value) Value {
	self := asStdio(op)
	if !stdio_check_closed(ts, self) {
		return NULL
	}
	return PyBool_FromLong(stdioIsatty(self.file))
}

// stdio_close is _io_TextIOWrapper_close_impl: close() flushes the stream
// and marks it closed. The Go stream stays open, as create_stdio's FileIO
// does not close its fd (closefd=False).
func stdio_close(ts *ThreadState, op Value) Value {
	self := asStdio(op)

	if self.closed {
		return Py_None /* stream already closed */
	}
	var exc Value
	if _PyFile_Flush(ts, op) < 0 {
		exc = PyErr_GetRaisedException(ts)
	}

	self.closed = true
	if !exc.IsNULL() {
		_PyErr_ChainExceptions1(ts, exc)
		return NULL
	}
	return Py_None
}

// stdio_enter is IOBase.__enter__.
func stdio_enter(ts *ThreadState, op Value) Value {
	if !stdio_check_closed(ts, asStdio(op)) {
		return NULL
	}
	return op
}

// stdio_exit is IOBase.__exit__(*args): it closes the stream.
func stdio_exit(ts *ThreadState, op Value, args *TupleObject) Value {
	return PyObject_CallMethodNoArgs(ts, op, _Py_ID.close.value())
}

// stdio_iternext is textiowrapper_iternext: the next line, or NULL at the
// end of the stream.
func stdio_iternext(ts *ThreadState, op Value) Value {
	self := asStdio(op)
	line := _stdio_readline(ts, self, -1)
	if line.IsNULL() {
		return NULL
	}

	if PyUnicode_GET_LENGTH(asStr(line)) == 0 {
		/* Reached EOF or would have blocked */
		return NULL
	}

	return line
}

// stdio_iter is IOBase.__iter__: the stream itself, unless it is closed.
func stdio_iter(ts *ThreadState, op Value) Value {
	if !stdio_check_closed(ts, asStdio(op)) {
		return NULL
	}
	return op
}

// stdio_repr is textiowrapper_repr.
func stdio_repr(ts *ThreadState, op Value) Value {
	var nameobj, modeobj, res, s Value
	var status int
	self := asStdio(op)
	type_name := Py_TYPE(op).TpName

	res = PyUnicode_FromFormat(ts, "<%.100s", type_name)
	if res.IsNULL() {
		return NULL
	}

	status = Py_ReprEnter(ts, op)
	if status != 0 {
		if status > 0 {
			PyErr_Format(ts, PyExc_RuntimeError, "reentrant call inside %.100s.__repr__", type_name)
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
	s = PyUnicode_FromFormat(ts, "%U encoding=%R>", res, self.encoding)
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

// stdio_name_get is _io_TextIOWrapper_name_get_impl.
func stdio_name_get(ts *ThreadState, op Value, closure any) Value {
	return asStdio(op).name
}

// stdio_closed_get is _io_TextIOWrapper_closed_get_impl.
func stdio_closed_get(ts *ThreadState, op Value, closure any) Value {
	return PyBool_FromLong(asStdio(op).closed)
}

// stdio_newlines_get is _io_TextIOWrapper_newlines_get_impl: None, as
// for a stream whose decoder does not record the newlines it saw.
func stdio_newlines_get(ts *ThreadState, op Value, closure any) Value {
	return Py_None
}

// stdio_errors_get is _io_TextIOWrapper_errors_get_impl.
func stdio_errors_get(ts *ThreadState, op Value, closure any) Value {
	return asStdio(op).errors
}

func init() {
	stdioTextStream_Type = TypeObject{
		TpName:      "_io.TextIOWrapper",
		TpBasicsize: int(unsafe.Sizeof(stdioTextStream{})),
		TpRepr:      stdio_repr,
		TpGetattro:  PyObject_GenericGetAttr,
		TpSetattro:  PyObject_GenericSetAttr,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_DISALLOW_INSTANTIATION | Py_TPFLAGS_IMMUTABLETYPE,
		TpDoc:      "Character and line based layer over a BufferedIOBase object, buffer.",
		TpIter:     stdio_iter,
		TpIternext: stdio_iternext,
		TpMethods: []PyMethodDef{
			{MlName: "fileno", MlMeth: methNoargs(stdio_fileno), MlFlags: METH_NOARGS},
			{MlName: "seekable", MlMeth: methNoargs(stdio_seekable), MlFlags: METH_NOARGS},
			{MlName: "readable", MlMeth: methNoargs(stdio_readable), MlFlags: METH_NOARGS},
			{MlName: "writable", MlMeth: methNoargs(stdio_writable), MlFlags: METH_NOARGS},
			{MlName: "isatty", MlMeth: methNoargs(stdio_isatty), MlFlags: METH_NOARGS},
			{MlName: "write", MlMeth: methO(stdio_write), MlFlags: METH_O,
				MlDoc: "write($self, text, /)\n--\n\nWrite string text to stream.\n\nReturns the number of characters written (which is always equal to\nthe length of the string)."},
			{MlName: "read", MlMeth: methFastcall(stdio_read), MlFlags: METH_FASTCALL,
				MlDoc: "read($self, size=-1, /)\n--\n\nRead at most size characters from stream.\n\nRead from underlying buffer until we have size characters or we hit EOF.\nIf size is negative or omitted, read until EOF."},
			{MlName: "readline", MlMeth: methFastcall(stdio_readline), MlFlags: METH_FASTCALL,
				MlDoc: "readline($self, size=-1, /)\n--\n\nRead until newline or EOF.\n\nReturn an empty string if EOF is hit immediately.\nIf size is specified, at most size characters will be read."},
			{MlName: "readlines", MlMeth: methFastcall(stdio_readlines), MlFlags: METH_FASTCALL},
			{MlName: "writelines", MlMeth: methO(stdio_writelines), MlFlags: METH_O},
			{MlName: "flush", MlMeth: methNoargs(stdio_flush), MlFlags: METH_NOARGS},
			{MlName: "close", MlMeth: methNoargs(stdio_close), MlFlags: METH_NOARGS},
			{MlName: "__enter__", MlMeth: methNoargs(stdio_enter), MlFlags: METH_NOARGS},
			{MlName: "__exit__", MlMeth: methVarargs(stdio_exit), MlFlags: METH_VARARGS},
		},
		TpMembers: []PyMemberDef{
			readonlyValueMember("encoding", func(s *stdioTextStream) Value { return s.encoding }),
			readonlyValueMember("line_buffering", func(s *stdioTextStream) Value { return PyBool_FromLong(s.lineBuffering) }),
			readonlyValueMember("write_through", func(s *stdioTextStream) Value { return PyBool_FromLong(s.writeThrough) }),
		},
		TpGetset: []PyGetSetDef{
			{Name: "name", Get: stdio_name_get},
			{Name: "closed", Get: stdio_closed_get},
			{Name: "newlines", Get: stdio_newlines_get},
			{Name: "errors", Get: stdio_errors_get},
		},
		TpDictoffset: int(unsafe.Offsetof(stdioTextStream{}.dict)),
		layout:       layoutOf[stdioTextStream](unsafe.Offsetof(stdioTextStream{}.dict)),
	}
	registerStaticType(&stdioTextStream_Type)
}
