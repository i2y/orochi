// Translates Python/errors.c of CPython 3.15.3: setting, testing and
// clearing the exception of the thread state.

package vm

import (
	"bufio"
	"bytes"
	"io"
	"os"

	"github.com/i2y/orochi/internal/tokenizer"
)

// _PyErr_Restore makes exc the current exception (CPython's takes type,
// value and traceback; since 3.12 only the value is kept).
func _PyErr_Restore(ts *ThreadState, exc Value) {
	ts.excFresh = false
	ts.currentException = exc
}

// PyErr_SetRaisedException makes exc, an exception instance or NULL, the
// current exception.
func PyErr_SetRaisedException(ts *ThreadState, exc Value) {
	ts.excFresh = false
	ts.currentException = exc
}

// PyErr_GetRaisedException returns the current exception and clears it.
func PyErr_GetRaisedException(ts *ThreadState) Value {
	exc := ts.currentException
	ts.currentException = NULL
	return exc
}

// _PyErr_CreateException calls exceptionType with value as its arguments.
func _PyErr_CreateException(ts *ThreadState, exceptionType Value, value Value) Value {
	var exc Value
	none := value.IsNULL() || Is(value, Py_None)
	t := asType(exceptionType)
	if (t == PyExc_AttributeError || t.TpVectorcall != nil && isFunc(t.TpVectorcall, BaseException_vectorcall)) && (none || !PyTuple_Check(value)) {
		// orochi: what the calls below come to for most built-in exceptions.
		// AttributeError has an __init__ only for its keywords.
		if none {
			return BaseException_vectorcall(ts, exceptionType, nil, nil)
		}
		return BaseException_vectorcall(ts, exceptionType, []Value{value}, nil)
	}
	if none && t == PyExc_StopIteration {
		exc = BaseException_vectorcall(ts, exceptionType, nil, nil)
		cast[PyStopIterationObject](exc.O).value = Py_None
		return exc
	}
	if none {
		exc = _PyObject_CallNoArgs(ts, exceptionType)
	} else if PyTuple_Check(value) {
		exc = PyObject_Call(ts, exceptionType, asTuple(value), nil)
	} else {
		exc = PyObject_CallOneArg(ts, exceptionType, value)
	}
	if !exc.IsNULL() && !PyExceptionInstance_Check(exc) {
		PyErr_Format(ts, PyExc_TypeError,
			"calling %R should have returned an instance of BaseException, not %s",
			exceptionType, Py_TYPE(exc).TpName)
		exc = NULL
	}
	return exc
}

// _PyErr_SetObject raises the exception of type exception with value value:
// an instance of it, or the arguments to make one with. The exception being
// handled becomes its __context__.
func _PyErr_SetObject(ts *ThreadState, exception *TypeObject, value Value) {
	exceptionValue := typeValue(exception)
	if !PyExceptionClass_Check(exceptionValue) {
		PyErr_Format(ts, PyExc_SystemError,
			"_PyErr_SetObject: exception %R is not a BaseException subclass", exceptionValue)
		return
	}
	// Normalize the exception.
	isSubclass, fresh := 0, false
	if !value.IsNULL() && PyExceptionInstance_Check(value) {
		isSubclass = PyObject_IsSubclass(ts, typeValue(Py_TYPE(value)), exceptionValue)
		if isSubclass < 0 {
			return
		}
	}
	if isSubclass == 0 {
		// We must normalize the value right now. Issue #23571: functions
		// must not be called with an exception set.
		ts.currentException = NULL
		fixedValue := _PyErr_CreateException(ts, exceptionValue, value)
		if fixedValue.IsNULL() {
			exc := PyErr_GetRaisedException(ts)
			note := getNormalizationFailureNote(ts, exceptionValue, value)
			if !note.IsNULL() {
				// Ignore errors in _PyException_AddNote: they will be
				// overwritten below.
				_PyException_AddNote(ts, exc, note)
			}
			PyErr_SetRaisedException(ts, exc)
			return
		}
		value = fixedValue
		fresh = Py_TYPE(value).TpFlags&Py_TPFLAGS_HEAPTYPE == 0
	}

	excValue := _PyErr_GetTopmostException(ts)
	if !excValue.IsNULL() && !Is(excValue, Py_None) {
		// Implicit exception chaining. Avoid creating new reference cycles
		// through the context chain, while taking care not to hang on
		// pre-existing ones (Floyd's cycle detection).
		if !Is(excValue, value) {
			o := excValue
			slowO := o
			slowUpdateToggle := false
			for {
				context := PyException_GetContext(o)
				if context.IsNULL() {
					break
				}
				if Is(context, value) {
					PyException_SetContext(o, NULL)
					break
				}
				o = context
				if Is(o, slowO) {
					// A pre-existing cycle: all exceptions on the path
					// were visited and checked.
					break
				}
				if slowUpdateToggle {
					slowO = PyException_GetContext(slowO)
				}
				slowUpdateToggle = !slowUpdateToggle
			}
			PyException_SetContext(value, excValue)
		}
	}
	_PyErr_Restore(ts, value)
	ts.excFresh = fresh
}

// getNormalizationFailureNote returns the note CPython adds when making an
// exception failed.
func getNormalizationFailureNote(ts *ThreadState, exception, value Value) Value {
	args := PyObject_Repr(ts, value)
	if args.IsNULL() {
		ts.currentException = NULL
		args = PyUnicode_FromString("<unknown>")
	}
	return PyUnicode_FromFormat(ts, "Normalization failed: type=%s args=%S",
		PyExceptionClass_Name(exception), args)
}

// _PyErr_GetTopmostException returns the exception being handled, or NULL.
// orochi: CPython returns the stack item, whose exc_value its callers
// read; here the value itself.
func _PyErr_GetTopmostException(ts *ThreadState) Value {
	if ts.heldFrame != nil {
		settleHeldTraceback(ts)
	}
	excInfo := ts.excInfo

	for excInfo.excValue == nil && excInfo.previous != nil {
		excInfo = excInfo.previous
	}
	return objectValue(excInfo.excValue)
}

// PyErr_SetObject raises an exception of type exception with value value.
func PyErr_SetObject(ts *ThreadState, exception *TypeObject, value Value) {
	_PyErr_SetObject(ts, exception, value)
}

// PyErr_SetNone raises an exception of type exception without arguments.
func PyErr_SetNone(ts *ThreadState, exception *TypeObject) {
	_PyErr_SetObject(ts, exception, NULL)
}

// PyErr_SetString raises an exception of type exception with the message s.
func PyErr_SetString(ts *ThreadState, exception *TypeObject, s string) {
	_PyErr_SetObject(ts, exception, PyUnicode_FromString(s))
}

// PyErr_Format raises an exception of type exception with a message
// formatted as PyUnicode_FromFormat formats. It returns NULL, for
// "return PyErr_Format(...)".
func PyErr_Format(ts *ThreadState, exception *TypeObject, format string, args ...any) Value {
	// Issue #23571: PyUnicode_FromFormatV() must not be called with an
	// exception set.
	ts.currentException = NULL
	s := PyUnicode_FromFormat(ts, format, args...)
	if !s.IsNULL() {
		_PyErr_SetObject(ts, exception, s)
	}
	return NULL
}

// PyErr_Occurred returns the type of the current exception, or nil.
func PyErr_Occurred(ts *ThreadState) *TypeObject {
	if ts.currentException.IsNULL() {
		return nil
	}
	return Py_TYPE(ts.currentException)
}

// PyErr_Clear clears the current exception.
func PyErr_Clear(ts *ThreadState) {
	ts.currentException = NULL
}

// PyErr_GivenExceptionMatches reports whether err, an exception type or
// instance, matches exc, an exception type or a tuple of them.
func PyErr_GivenExceptionMatches(ts *ThreadState, err, exc Value) bool {
	if err.IsNULL() || exc.IsNULL() {
		// maybe caused by "import exceptions" that failed early on
		return false
	}
	if PyTuple_Check(exc) {
		// orochi: _Py_ReachedRecursionLimitWithMargin(tstate, 2); the
		// count stands in for the C stack depth (see
		// _Py_EnterRecursiveCallTstate), so it goes down with each tuple.
		if ts.cRecursionRemaining <= 2 {
			excValue := PyErr_GetRaisedException(ts)
			PyErr_SetString(ts, PyExc_RecursionError,
				"maximum recursion depth exceeded while "+
					"checking exception tuple")
			PyErr_FormatUnraisable(ts, "Exception ignored while "+
				"checking exception tuple")
			PyErr_SetRaisedException(ts, excValue)
			return false
		}
		res := false
		ts.cRecursionRemaining--
		for _, item := range asTuple(exc).ObItem {
			// Note that this function is recursive.
			if PyErr_GivenExceptionMatches(ts, err, item) {
				res = true
				break
			}
		}
		ts.cRecursionRemaining++
		return res
	}
	// err might be an instance, so check its class.
	if PyExceptionInstance_Check(err) {
		err = typeValue(Py_TYPE(err))
	}
	if PyExceptionClass_Check(err) && PyExceptionClass_Check(exc) {
		// PyObject_IsSubclass() can recurse and therefore is not safe (see
		// test_bad_getattr in test.pickletester).
		return PyType_IsSubtype(asType(err), asType(exc))
	}
	return Is(err, exc)
}

// PyErr_ExceptionMatches reports whether the current exception matches exc.
func PyErr_ExceptionMatches(ts *ThreadState, exc *TypeObject) bool {
	return PyErr_GivenExceptionMatches(ts, ts.currentException, typeValue(exc))
}

// PyErr_BadArgument raises "bad argument type for built-in operation".
func PyErr_BadArgument(ts *ThreadState) int {
	PyErr_SetString(ts, PyExc_TypeError, "bad argument type for built-in operation")
	return 0
}

// PyErr_BadInternalCall raises SystemError for a call of a runtime function
// with arguments it does not take.
func PyErr_BadInternalCall(ts *ThreadState) {
	PyErr_SetString(ts, PyExc_SystemError, "bad argument to internal function")
}

// _PyErr_ChainExceptions1 makes exc the __context__ of the current
// exception, or the current exception if there is none.
func _PyErr_ChainExceptions1(ts *ThreadState, exc Value) {
	if exc.IsNULL() {
		return
	}
	if !ts.currentException.IsNULL() {
		exc2 := PyErr_GetRaisedException(ts)
		// orochi: the interrupt of a cancelled Run is one object, which can be
		// raised again while it is saved in exc (cancel_raise).
		if !Is(exc2, exc) {
			PyException_SetContext(exc2, exc)
		}
		PyErr_SetRaisedException(ts, exc2)
	} else {
		PyErr_SetRaisedException(ts, exc)
	}
}

// _PyErr_SetKeyError raises KeyError(arg), avoiding the interpretation of a
// tuple as the arguments.
func _PyErr_SetKeyError(ts *ThreadState, arg Value) {
	// PyObject_CallOneArg() must not be called with an exception set,
	// otherwise _Py_CheckFunctionResult() can fail if the function returned
	// a result with an exception set.
	PyErr_Clear(ts)

	exc := BaseException_vectorcall(ts, typeValue(PyExc_KeyError), []Value{arg}, nil)
	if exc.IsNULL() {
		// caller will expect error to be set anyway
		return
	}
	_PyErr_SetObject(ts, PyExc_KeyError, exc)
	ts.excFresh = true
}

// _PyErr_FormatFromCauseTstate raises an exception of type exception with
// the formatted message, with the current exception as its __cause__ and
// __context__. It returns NULL.
func _PyErr_FormatFromCauseTstate(ts *ThreadState, exception *TypeObject, format string, args ...any) Value {
	exc := PyErr_GetRaisedException(ts)
	PyErr_Format(ts, exception, format, args...)
	exc2 := PyErr_GetRaisedException(ts)
	PyException_SetCause(exc2, exc)
	PyException_SetContext(exc2, exc)
	PyErr_SetRaisedException(ts, exc2)
	return NULL
}

// _PyErr_FormatFromCause is _PyErr_FormatFromCauseTstate.
func _PyErr_FormatFromCause(ts *ThreadState, exception *TypeObject, format string, args ...any) Value {
	return _PyErr_FormatFromCauseTstate(ts, exception, format, args...)
}

// _PyErr_FormatNote adds a note to the current exception (if any).
func _PyErr_FormatNote(ts *ThreadState, format string, args ...any) {
	exc := PyErr_GetRaisedException(ts)
	if exc.IsNULL() {
		return
	}
	note := PyUnicode_FromFormat(ts, format, args...)
	if note.IsNULL() {
		_PyErr_ChainExceptions1(ts, exc)
		return
	}
	if _PyException_AddNote(ts, exc, note) < 0 {
		_PyErr_ChainExceptions1(ts, exc)
		return
	}
	PyErr_SetRaisedException(ts, exc)
}

// PyErr_FormatUnraisable reports the current exception, which cannot be
// raised, through sys.unraisablehook, with the message that format and
// args make (format "" for none: "Exception ignored in" followed by the
// object, here none).
func PyErr_FormatUnraisable(ts *ThreadState, format string, args ...any) {
	format_unraisable_v(ts, format, args, NULL)
}

// PyErr_WriteUnraisable reports the current exception, which cannot be
// raised in obj, through sys.unraisablehook.
func PyErr_WriteUnraisable(ts *ThreadState, obj Value) {
	format_unraisable(ts, obj, "")
}

// _PyErr_Fetch takes the exception being raised, as its type, value and
// traceback (NULL for none), and clears it.
func _PyErr_Fetch(ts *ThreadState, p_type, p_value, p_traceback *Value) {
	exc := PyErr_GetRaisedException(ts)
	*p_value = exc
	if exc.IsNULL() {
		*p_type = NULL
		*p_traceback = NULL
	} else {
		*p_type = typeValue(Py_TYPE(exc))
		*p_traceback = PyException_GetTraceback(exc)
	}
}

// writeStderr writes s to the interpreter's standard error. orochi: to
// os.Stderr until sys.stderr exists.
func writeStderr(s string) { os.Stderr.WriteString(s) }

// PyErr_NoMemory raises MemoryError and returns NULL.
func PyErr_NoMemory(ts *ThreadState) Value {
	mem_refused(ts)
	PyErr_SetNone(ts, PyExc_MemoryError)
	return NULL
}

// _PyErr_GetHandledException returns the exception being handled, or NULL.
func _PyErr_GetHandledException(ts *ThreadState) Value { return _PyErr_GetTopmostException(ts) }

// PyErr_GetHandledException returns the exception being handled, or NULL.
func PyErr_GetHandledException(ts *ThreadState) Value { return _PyErr_GetHandledException(ts) }

// _PyErr_SetHandledException makes exc (None or NULL: no exception) the
// exception being handled.
func _PyErr_SetHandledException(ts *ThreadState, exc Value) {
	if Is(exc, Py_None) {
		exc = NULL
	}
	if ts.heldFrame != nil {
		settleHeldTraceback(ts)
	}
	ts.excInfo.excValue = exc.O
}

// PyErr_SetHandledException makes exc (None or NULL: no exception) the
// exception being handled.
func PyErr_SetHandledException(ts *ThreadState, exc Value) { _PyErr_SetHandledException(ts, exc) }

// _PyErr_ClearExcState clears the exception that excState handles.
func _PyErr_ClearExcState(excState *errStackItem) { excState.excValue = nil }

// _PyErr_ChainStackItem sets the currently set exception's context to the
// exception being handled.
//
// This function can only be called when _PyErr_Occurred() is true. Also,
// this function won't create any cycles in the exception context chain to
// the extent that _PyErr_SetObject ensures this.
func _PyErr_ChainStackItem(ts *ThreadState) {
	excInfo := ts.excInfo
	if excInfo.excValue == nil || excInfo.excValue == Py_None.O {
		return
	}
	exc := PyErr_GetRaisedException(ts)
	// _PyErr_SetObject sets the context from PyThreadState.
	_PyErr_SetObject(ts, Py_TYPE(exc), exc)
}

// _PyErr_NormalizeException makes *exc a class and *val an instance of it,
// calling the class when *val is not one. When that fails, the exception
// it raised takes their place (and *tb, when it has no traceback).
// orochi: the exception raised is an instance already, so the loop that
// normalizes it again ends at once.
func _PyErr_NormalizeException(ts *ThreadState, exc, val, tb *Value) {
	typ := *exc
	if typ.IsNULL() {
		// There was no exception, so nothing to do.
		return
	}
	value := *val
	// If PyErr_SetNone() was used, the value will have been actually set
	// to NULL.
	if value.IsNULL() {
		value = Py_None
	}
	// Normalize the exception so that if the type is a class, the value
	// will be an instance.
	if PyExceptionClass_Check(typ) {
		var inclass Value
		isSubclass := 0
		if PyExceptionInstance_Check(value) {
			inclass = typeValue(Py_TYPE(value))
			isSubclass = PyObject_IsSubclass(ts, inclass, typ)
			if isSubclass < 0 {
				goto error
			}
		}
		// If the value was not an instance, or is not an instance whose
		// class is (or is derived from) type, then use the value as an
		// argument to instantiation of the type class.
		if isSubclass == 0 {
			fixedValue := _PyErr_CreateException(ts, typ, value)
			if fixedValue.IsNULL() {
				goto error
			}
			value = fixedValue
		} else if !Is(inclass, typ) {
			// If the class of the instance doesn't exactly match the
			// class of the type, believe the instance.
			typ = inclass
		}
	}
	*exc = typ
	*val = value
	return

error:
	initialTb := *tb
	raised := PyErr_GetRaisedException(ts)
	*exc = typeValue(Py_TYPE(raised))
	*val = raised
	*tb = PyException_GetTraceback(raised)
	if !initialTb.IsNULL() && (*tb).IsNULL() {
		*tb = initialTb
	}
}

// PyErr_NormalizeException is _PyErr_NormalizeException.
func PyErr_NormalizeException(ts *ThreadState, exc, val, tb *Value) {
	_PyErr_NormalizeException(ts, exc, val, tb)
}

// PyErr_Restore raises the exception typ with the value val and the
// traceback tb (CPython's _PyErr_Restore of the three parts; orochi's
// _PyErr_Restore takes the exception).
func PyErr_Restore(ts *ThreadState, typ, value, traceback Value) {
	if typ.IsNULL() {
		PyErr_SetRaisedException(ts, NULL)
		return
	}
	if !value.IsNULL() && Is(typ, typeValue(Py_TYPE(value))) {
		// Already normalized
	} else {
		exc := _PyErr_CreateException(ts, typ, value)
		if exc.IsNULL() {
			return
		}
		value = exc
	}
	if !traceback.IsNULL() {
		if PyException_SetTraceback(ts, value, traceback) < 0 {
			return
		}
	}
	PyErr_SetRaisedException(ts, value)
}

// err_programtext returns line lineno of the file fp, decoded from
// encoding with the "replace" error handler, or NULL. As CPython reads
// lines into a buffer of 1000 bytes, a long line is cut to its first 999
// bytes.
func err_programtext(ts *ThreadState, fp *bufio.Reader, lineno int, encoding string) Value {
	var linebuf []byte

	for i := 0; i < lineno; {
		var ok bool
		linebuf, ok = _Py_UniversalNewlineFgetsWithSize(fp, 1000)
		if !ok {
			// Error or EOF.
			return NULL
		}
		// fgets read *something*; if it didn't fill the whole buffer, it
		// must have found a newline or hit the end of the file; if the
		// last character is \n, it obviously found a newline; else we
		// haven't yet seen a newline, so must continue
		if i+1 < lineno && len(linebuf) == 1000-1 && linebuf[1000-2] != '\n' {
			continue
		}
		i++
	}

	line := linebuf
	// Skip BOM.
	if lineno == 1 && len(line) >= 3 && string(line[:3]) == "\xef\xbb\xbf" {
		line = line[3:]
	}
	res := PyUnicode_Decode(ts, string(line), cstr(encoding), cstr("replace"))
	if res.IsNULL() {
		PyErr_Clear(ts)
	}
	return res
}

// _Py_UniversalNewlineFgetsWithSize reads a line of at most n-1 bytes
// from stream as fgets does, turning "\r" and "\r\n" into "\n"
// (Objects/fileobject.c). It returns false at the end of the stream.
func _Py_UniversalNewlineFgetsWithSize(stream *bufio.Reader, n int) ([]byte, bool) {
	var p []byte
	for n--; n > 0; n-- {
		c, err := stream.ReadByte()
		if err != nil {
			break
		}
		if c == '\r' {
			// A \r is translated into a \n, and we skip an adjacent \n,
			// if any.
			c2, err := stream.ReadByte()
			if err == nil && c2 != '\n' {
				stream.UnreadByte()
			}
			c = '\n'
		}
		p = append(p, c)
		if c == '\n' {
			break
		}
	}
	if len(p) == 0 {
		return nil, false
	}
	return p, true
}

// _PyErr_ProgramDecodedTextObject returns line lineno of the file
// filename, decoded from encoding (from the file's coding cookie when
// encoding is ""), or NULL without an exception.
func _PyErr_ProgramDecodedTextObject(ts *ThreadState, filename Value, lineno int, encoding string) Value {
	if filename.IsNULL() || !PyUnicode_Check(filename) || lineno <= 0 {
		return NULL
	}

	var fp io.ReadSeeker
	if data, ok := embeddedProgramSource(ts, asStr(filename).goString()); ok {
		// orochi: a file of the program of an orochi-compile binary.
		fp = bytes.NewReader(data)
	} else if ts.interp.sandbox != nil || ts.cancel != nil {
		// orochi: readSourceFile refuses a FIFO and a device, on which
		// Py_fopen and the reads could wait for good.
		var path Value
		if PySys_Audit(ts, "open", filename, PyUnicode_FromString("rb"), MakeInt(0)) < 0 ||
			PyUnicode_FSConverter(ts, filename, &path) == 0 {
			PyErr_Clear(ts)
			return NULL
		}
		data, err := readSourceFile(ts, PyBytes_AS_STRING(path))
		if err != nil {
			return NULL
		}
		fp = bytes.NewReader(data)
	} else {
		f, _ := Py_fopen(ts, filename, "rb")
		if f == nil {
			PyErr_Clear(ts)
			return NULL
		}
		defer f.Close()
		fp = f
	}
	if encoding == "" {
		encoding = tokenizer.FindEncodingFilename(fp, asStr(filename).goString(), newFrontEnd(ts))
		if encoding == "" {
			encoding = "utf-8"
		}
		/* Rewind */
		if _, err := fp.Seek(0, io.SeekStart); err != nil {
			return NULL
		}
	}
	return err_programtext(ts, bufio.NewReader(fp), lineno, encoding)
}

// PyErr_ProgramTextObject returns line lineno of the file filename, or
// NULL without an exception: the text of a SyntaxError that the compiler
// raises.
func PyErr_ProgramTextObject(ts *ThreadState, filename Value, lineno int) Value {
	return _PyErr_ProgramDecodedTextObject(ts, filename, lineno, "")
}

// PyErr_SyntaxLocation sets the file and line of the current exception.
func PyErr_SyntaxLocation(ts *ThreadState, filename string, lineno int) {
	PyErr_SyntaxLocationEx(ts, filename, lineno, -1)
}

/* Set file and line information for the current exception.
   If the exception is not a SyntaxError, also sets additional attributes
   to make printing of exceptions believe it is a syntax error. */

func PyErr_SyntaxLocationObjectEx(ts *ThreadState, filename Value, lineno, col_offset,
	end_lineno, end_col_offset int) {
	/* add attributes for the line number and filename for the error */
	exc := PyErr_GetRaisedException(ts)
	/* XXX check that it is, indeed, a syntax error. It might not
	 * be, though. */
	tmp := PyLong_FromLong(int64(lineno))
	if PyObject_SetAttr(ts, exc, _Py_ID.lineno.value(), tmp) != 0 {
		PyErr_Clear(ts)
	}
	tmp = NULL
	if col_offset >= 0 {
		tmp = PyLong_FromLong(int64(col_offset))
	}
	if PyObject_SetAttr(ts, exc, _Py_ID.offset.value(), orNone(tmp)) != 0 {
		PyErr_Clear(ts)
	}

	tmp = NULL
	if end_lineno >= 0 {
		tmp = PyLong_FromLong(int64(end_lineno))
	}
	if PyObject_SetAttr(ts, exc, _Py_ID.end_lineno.value(), orNone(tmp)) != 0 {
		PyErr_Clear(ts)
	}

	tmp = NULL
	if end_col_offset >= 0 {
		tmp = PyLong_FromLong(int64(end_col_offset))
	}
	if PyObject_SetAttr(ts, exc, _Py_ID.end_offset.value(), orNone(tmp)) != 0 {
		PyErr_Clear(ts)
	}

	tmp = NULL
	if !filename.IsNULL() {
		if PyObject_SetAttr(ts, exc, _Py_ID.filename.value(), filename) != 0 {
			PyErr_Clear(ts)
		}

		tmp = PyErr_ProgramTextObject(ts, filename, lineno)
		if !tmp.IsNULL() {
			if PyObject_SetAttr(ts, exc, _Py_ID.text.value(), tmp) != 0 {
				PyErr_Clear(ts)
			}
		} else {
			PyErr_Clear(ts)
		}
	}
	if Py_TYPE(exc) != PyExc_SyntaxError {
		rc := PyObject_HasAttrWithError(ts, exc, _Py_ID.msg.value())
		if rc < 0 {
			PyErr_Clear(ts)
		} else if rc == 0 {
			tmp = PyObject_Str(ts, exc)
			if !tmp.IsNULL() {
				if PyObject_SetAttr(ts, exc, _Py_ID.msg.value(), tmp) != 0 {
					PyErr_Clear(ts)
				}
			} else {
				PyErr_Clear(ts)
			}
		}

		rc = PyObject_HasAttrWithError(ts, exc, _Py_ID.print_file_and_line.value())
		if rc < 0 {
			PyErr_Clear(ts)
		} else if rc == 0 {
			if PyObject_SetAttr(ts, exc, _Py_ID.print_file_and_line.value(), Py_None) != 0 {
				PyErr_Clear(ts)
			}
		}
	}
	PyErr_SetRaisedException(ts, exc)
}

// PyErr_SyntaxLocationObject sets the location of the current exception.
func PyErr_SyntaxLocationObject(ts *ThreadState, filename Value, lineno, col_offset int) {
	PyErr_SyntaxLocationObjectEx(ts, filename, lineno, col_offset, lineno, -1)
}

// PyErr_RangedSyntaxLocationObject sets the location range of the current
// exception.
func PyErr_RangedSyntaxLocationObject(ts *ThreadState, filename Value, lineno, col_offset,
	end_lineno, end_col_offset int) {
	PyErr_SyntaxLocationObjectEx(ts, filename, lineno, col_offset, end_lineno, end_col_offset)
}

// PyErr_SyntaxLocationEx sets the location of the current exception.
// orochi: the file name is a Go string (C's NULL filename is "" here).
func PyErr_SyntaxLocationEx(ts *ThreadState, filename string, lineno, col_offset int) {
	fileobj := NULL
	if filename != "" {
		fileobj = PyUnicode_DecodeFSDefault(ts, filename)
		if fileobj.IsNULL() {
			PyErr_Clear(ts)
		}
	}
	PyErr_SyntaxLocationObject(ts, fileobj, lineno, col_offset)
}

// new_importerror returns exctype(msg, name=name, path=path,
// name_from=from_name), exctype being a subclass of ImportError.
func new_importerror(ts *ThreadState, exctype, msg, name, path, fromName Value) Value {
	var exc Value
	var kwargs Value

	issubclass := PyObject_IsSubclass(ts, exctype, typeValue(PyExc_ImportError))
	if issubclass < 0 {
		return NULL
	} else if issubclass == 0 {
		PyErr_SetString(ts, PyExc_TypeError,
			"expected a subclass of ImportError")
		return NULL
	}

	if msg.IsNULL() {
		PyErr_SetString(ts, PyExc_TypeError,
			"expected a message argument")
		return NULL
	}

	if name.IsNULL() {
		name = Py_None
	}
	if path.IsNULL() {
		path = Py_None
	}
	if fromName.IsNULL() {
		fromName = Py_None
	}

	kwargs = PyDict_New()
	if PyDict_SetItemString(ts, kwargs, "name", name) < 0 {
		return NULL
	}
	if PyDict_SetItemString(ts, kwargs, "path", path) < 0 {
		return NULL
	}
	if PyDict_SetItemString(ts, kwargs, "name_from", fromName) < 0 {
		return NULL
	}
	exc = PyObject_VectorcallDict(ts, exctype, []Value{msg}, asDict(kwargs))
	return exc
}

// _PyErr_SetImportErrorSubclassWithNameFrom raises the ImportError
// exception (a subclass of ImportError) with msg, name, path and
// name_from. It returns NULL.
func _PyErr_SetImportErrorSubclassWithNameFrom(ts *ThreadState, exception, msg, name, path, fromName Value) Value {
	errorValue := new_importerror(ts, exception, msg, name, path, fromName)
	if !errorValue.IsNULL() {
		_PyErr_SetObject(ts, Py_TYPE(errorValue), errorValue)
	}
	return NULL
}

// _PyErr_SetImportErrorWithNameFrom raises ImportError with msg, name, path
// and name_from. It returns NULL.
func _PyErr_SetImportErrorWithNameFrom(ts *ThreadState, msg, name, path, fromName Value) Value {
	return _PyErr_SetImportErrorSubclassWithNameFrom(ts, typeValue(PyExc_ImportError), msg, name, path, fromName)
}

// PyErr_SetImportErrorSubclass raises exception, a subclass of
// ImportError, with msg, name and path. It returns NULL.
func PyErr_SetImportErrorSubclass(ts *ThreadState, exception, msg, name, path Value) Value {
	return _PyErr_SetImportErrorSubclassWithNameFrom(ts, exception, msg, name, path, NULL)
}

// PyErr_SetImportError raises ImportError with msg, name and path. It
// returns NULL.
func PyErr_SetImportError(ts *ThreadState, msg, name, path Value) Value {
	return PyErr_SetImportErrorSubclass(ts, typeValue(PyExc_ImportError), msg, name, path)
}

// _PyErr_SetModuleNotFoundError raises ModuleNotFoundError for the module
// name.
func _PyErr_SetModuleNotFoundError(ts *ThreadState, name Value) int {
	if name.IsNULL() {
		PyErr_SetString(ts, PyExc_TypeError, "expected a name argument")
		return -1
	}
	msg := PyUnicode_FromFormat(ts, "%S module not found", name)
	if msg.IsNULL() {
		return -1
	}
	exctype := PyExc_ModuleNotFoundError
	exc := new_importerror(ts, typeValue(exctype), msg, name, NULL, NULL)
	if exc.IsNULL() {
		return -1
	}
	_PyErr_SetObject(ts, exctype, exc)
	return 0
}

// PyErr_SetFromErrnoWithFilenameObjects raises exc(errno, strerror(errno),
// filenameObject, 0, filenameObject2), whose __new__ picks the subclass of
// OSError for errno; filenameObject and filenameObject2 may be NULL. It
// returns NULL. orochi: C reads errno; here it is the argument errno.
func PyErr_SetFromErrnoWithFilenameObjects(ts *ThreadState, exc *TypeObject, errno int, filenameObject, filenameObject2 Value) Value {
	var message Value
	var args Value
	i := errno

	if i == EINTR && PyErr_CheckSignals(ts) != 0 {
		return NULL
	}

	if i > 0 && i&sandboxErrnoFlag != 0 {
		// orochi: the sandbox refused (sandbox.go). A negative errno
		// (glibc's getlogin sets -ENOTTY) has the bit too, and is not
		// the sandbox's.
		i &^= sandboxErrnoFlag
		message = PyUnicode_FromString(sandboxStrerror(i))
	} else if i != 0 {
		s := strerror(i)
		message = PyUnicode_FromString(s)
	} else {
		// Sometimes errno didn't get set
		message = PyUnicode_FromString("Error")
	}

	if !filenameObject.IsNULL() {
		if !filenameObject2.IsNULL() {
			args = PyTuple_Pack(MakeInt(int64(i)), message, filenameObject, MakeInt(0), filenameObject2)
		} else {
			args = PyTuple_Pack(MakeInt(int64(i)), message, filenameObject)
		}
	} else {
		args = PyTuple_Pack(MakeInt(int64(i)), message)
	}

	v := PyObject_Call(ts, typeValue(exc), asTuple(args), nil)
	if !v.IsNULL() {
		_PyErr_SetObject(ts, Py_TYPE(v), v)
	}
	return NULL
}

// PyErr_SetFromErrnoWithFilenameObject raises exc for errno with the file
// name filenameObject (may be NULL). It returns NULL.
func PyErr_SetFromErrnoWithFilenameObject(ts *ThreadState, exc *TypeObject, errno int, filenameObject Value) Value {
	return PyErr_SetFromErrnoWithFilenameObjects(ts, exc, errno, filenameObject, NULL)
}

// PyErr_SetFromErrnoWithFilename raises exc for errno with the file name
// filename ("" for none: C's NULL), which it decodes as os.fsdecode does. It
// returns NULL.
func PyErr_SetFromErrnoWithFilename(ts *ThreadState, exc *TypeObject, errno int, filename string) Value {
	var name Value
	if filename != "" {
		name = PyUnicode_DecodeFSDefault(ts, filename)
		if name.IsNULL() {
			return NULL
		}
	}
	return PyErr_SetFromErrnoWithFilenameObjects(ts, exc, errno, name, NULL)
}

// PyErr_SetFromErrno raises exc for errno. It returns NULL.
func PyErr_SetFromErrno(ts *ThreadState, exc *TypeObject, errno int) Value {
	return PyErr_SetFromErrnoWithFilenameObjects(ts, exc, errno, NULL, NULL)
}
