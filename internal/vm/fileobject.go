// Translates the parts of Objects/fileobject.c of CPython 3.15.3 that the
// builtins print() and input() and the running of programs use:
// PyFile_GetLine, PyFile_WriteObject, PyFile_WriteString,
// PyObject_AsFileDescriptor and _PyFile_Flush.
//
// The other parts of the file are elsewhere: _PyLong_FileDescriptor_Converter
// in posixmodule.go, _Py_UniversalNewlineFgetsWithSize in errors.go, the
// open_code hook (PyFile_SetOpenCodeHook, PyFile_OpenCodeObject,
// PyFile_OpenCode) in iomodule.go, and, in the build with the tag testcapi,
// PyFile_FromFd in limitedcapi_file_testcapi.go and the stdprinter type
// (PyFile_NewStdPrinter) in capi_file_testcapi.go. orochi:
// Py_UniversalNewlineFgets is left out: orochi has no FILE streams of C.

package vm

/* External C interface */

// Py_PRINT_RAW makes PyFile_WriteObject write str(v), not repr(v)
// (Include/object.h).
const Py_PRINT_RAW = 1 /* No string quotes etc. */

// PyFile_GetLine reads a line from the file-like object f with its
// readline() method; n > 0 passes n to readline. With n < 0, a line that
// ends in a newline loses it, and an empty read raises EOFError.
func PyFile_GetLine(ts *ThreadState, f Value, n int) Value {
	var result Value

	if f.IsNULL() {
		PyErr_BadInternalCall(ts)
		return NULL
	}

	if n <= 0 {
		result = PyObject_CallMethodNoArgs(ts, f, _Py_ID.readline.value())
	} else {
		// orochi: _PyObject_CallMethod(f, "readline", "i", n) builds the
		// argument from its format.
		result = PyObject_CallMethodOneArg(ts, f, _Py_ID.readline.value(), PyLong_FromLong(int64(n)))
	}
	if !result.IsNULL() && !PyBytes_Check(result) && !PyUnicode_Check(result) {
		PyErr_Format(ts, PyExc_TypeError,
			"%T.readline() must return a str, not %T", f, result)
		result = NULL
	}

	if n < 0 && !result.IsNULL() && PyBytes_Check(result) {
		s := PyBytes_AS_STRING(result)
		length := PyBytes_GET_SIZE(result)
		if length == 0 {
			result = NULL
			PyErr_SetString(ts, PyExc_EOFError, "EOF when reading a line")
		} else if s[length-1] == '\n' {
			// orochi: _PyBytes_Resize(&result, len-1) shortens the bytes
			// in place; here they are made anew.
			result = PyBytes_FromStringAndSize(s[:length-1])
		}
	}
	if n < 0 && !result.IsNULL() && PyUnicode_Check(result) {
		length := PyUnicode_GET_LENGTH(asStr(result))
		if length == 0 {
			result = NULL
			PyErr_SetString(ts, PyExc_EOFError, "EOF when reading a line")
		} else if PyUnicode_READ_CHAR(asStr(result), length-1) == '\n' {
			v := PyUnicode_Substring(asStr(result), 0, length-1)
			result = v.value()
		}
	}
	return result
}

/* Interfaces to write objects/strings to file-like objects */

// PyFile_WriteObject writes str(v) (flags has Py_PRINT_RAW) or repr(v) to
// the file-like object f with its write() method.
func PyFile_WriteObject(ts *ThreadState, v, f Value, flags int) int {
	var value Value

	if f.IsNULL() {
		PyErr_SetString(ts, PyExc_TypeError, "writeobject with NULL file")
		return -1
	}
	// orochi: the method is not bound to the file, as PyObject_VectorcallMethod
	// does without it.
	var writer Value
	unbound := getMethodForCall(ts, f, _Py_ID.write.value(), &writer)
	if writer.IsNULL() {
		return -1
	}
	if flags&Py_PRINT_RAW != 0 {
		value = PyObject_Str(ts, v)
	} else {
		value = PyObject_Repr(ts, v)
	}
	if value.IsNULL() {
		return -1
	}
	args := []Value{f, value}
	if unbound == 0 {
		args = args[1:]
	}
	if vectorcallStack(ts, writer, args, nil).IsNULL() {
		return -1
	}
	return 0
}

// PyFile_WriteString writes the string s to the file-like object f, unless
// an exception is set.
func PyFile_WriteString(ts *ThreadState, s string, f Value) int {
	if f.IsNULL() {
		/* Should be caused by a pre-existing error */
		if PyErr_Occurred(ts) == nil {
			PyErr_SetString(ts, PyExc_SystemError, "null file for PyFile_WriteString")
		}
		return -1
	} else if PyErr_Occurred(ts) == nil {
		v := PyUnicode_FromString(s)
		if v.IsNULL() {
			return -1
		}
		err := PyFile_WriteObject(ts, v, f, Py_PRINT_RAW)
		return err
	} else {
		return -1
	}
}

/* Try to get a file-descriptor from a Python object.  If the object
   is an integer, its value is returned.  If not, the
   object's fileno() method is called if it exists; the method must return
   an integer, which is returned as the file descriptor value.
   -1 is returned on failure.
*/

func PyObject_AsFileDescriptor(ts *ThreadState, o Value) int {
	var fd int
	var meth Value

	if PyLong_Check(o) {
		if PyBool_Check(o) {
			if PyErr_WarnEx(ts, PyExc_RuntimeWarning, "bool is used as a file descriptor", 1) != 0 {
				return -1
			}
		}
		fd = PyLong_AsInt(ts, o)
	} else if PyObject_GetOptionalAttr(ts, o, _Py_ID.fileno.value(), &meth) < 0 {
		return -1
	} else if !meth.IsNULL() {
		fno := _PyObject_CallNoArgs(ts, meth)
		if fno.IsNULL() {
			return -1
		}

		if PyLong_Check(fno) {
			fd = PyLong_AsInt(ts, fno)
		} else {
			PyErr_Format(ts, PyExc_TypeError,
				"%T.fileno() must return an int, not %T", o, fno)
			return -1
		}
	} else {
		PyErr_SetString(ts, PyExc_TypeError, "argument must be an int, or have a fileno() method.")
		return -1
	}

	if fd == -1 && PyErr_Occurred(ts) != nil {
		return -1
	}
	if fd < 0 {
		PyErr_Format(ts, PyExc_ValueError, "file descriptor cannot be a negative integer (%i)", fd)
		return -1
	}
	return fd
}

// _PyFile_Flush calls file.flush(), returning 0, or -1 with an exception.
func _PyFile_Flush(ts *ThreadState, file Value) int {
	tmp := PyObject_CallMethodNoArgs(ts, file, _Py_ID.flush.value())
	if tmp.IsNULL() {
		return -1
	}
	return 0
}

// PyFile_Flush calls file.flush(), returning 0, or -1 with an exception.
// It is the exported form of _PyFile_Flush for embedding APIs outside this
// package.
func PyFile_Flush(ts *ThreadState, file Value) int {
	return _PyFile_Flush(ts, file)
}
