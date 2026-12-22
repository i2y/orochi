//go:build testcapi

// Translates Modules/_testcapi/file.c of CPython 3.15.3.
//
// orochi: how this differs from CPython:
//   - The type of PyFile_NewStdPrinter, PyStdPrinter_Type of
//     Objects/fileobject.c, is translated here: orochi's start-up writes to
//     the standard error through another object (see sysmodule.go).
//   - A FILE is a Go file with, for py_universalnewlinefgets, a buffered
//     reader.

package vm

import (
	"bufio"
	"io"
	"syscall"
)

type PyStdPrinter_Object struct {
	Object
	fd int
}

func PyFile_NewStdPrinter(ts *ThreadState, fd int) Value {
	if fd != 1 && fd != 2 { // fileno(stdout), fileno(stderr)
		/* not enough infrastructure for PyErr_BadInternalCall() */
		return NULL
	}

	self := &PyStdPrinter_Object{Object: Object{ObType: &PyStdPrinter_Type}, fd: fd}
	return objectValue(&self.Object)
}

func stdprinter_write(ts *ThreadState, op Value, args *TupleObject) Value {
	self := cast[PyStdPrinter_Object](op.O)
	var unicode Value

	/* The function can clear the current exception */
	testcapi_assert(PyErr_Occurred(ts) == nil)

	if self.fd < 0 {
		/* fd might be invalid on Windows
		 * I can't raise an exception here. It may lead to an
		 * unlimited recursion in the case stderr is invalid.
		 */
		return Py_None
	}

	if !PyArg_ParseTuple(ts, args, "U", &unicode) {
		return NULL
	}

	/* Encode Unicode to UTF-8/backslashreplace */
	str := PyUnicode_AsUTF8AndSize(ts, unicode, nil)
	if str.isNULL() {
		PyErr_Clear(ts)
		bytes := _PyUnicode_AsUTF8String(ts, unicode, cstr("backslashreplace"))
		if bytes.IsNULL() {
			return NULL
		}
		str = cstr(PyBytes_AS_STRING(bytes))
	}

	n := _Py_write(ts, self.fd, []byte(str.s))
	/* save errno, it can be modified indirectly by Py_XDECREF() */
	err := ts.errno

	if n == -1 {
		if err == int(syscall.EAGAIN) {
			PyErr_Clear(ts)
			return Py_None
		}
		return NULL
	}

	return PyLong_FromSsize_t(n)
}

func stdprinter_fileno(ts *ThreadState, op Value) Value {
	self := cast[PyStdPrinter_Object](op.O)
	return PyLong_FromLong(int64(self.fd))
}

func stdprinter_repr(ts *ThreadState, op Value) Value {
	self := cast[PyStdPrinter_Object](op.O)
	return PyUnicode_FromFormat(ts, "<stdprinter(fd=%d) object at %p>",
		self.fd, op)
}

func stdprinter_noop(ts *ThreadState, self Value) Value {
	return Py_None
}

func stdprinter_isatty(ts *ThreadState, op Value) Value {
	self := cast[PyStdPrinter_Object](op.O)
	if self.fd < 0 {
		return Py_False
	}

	res := isatty(ts, self.fd)

	return PyBool_FromLong(res != 0)
}

// PyStdPrinter_Type is stderrprinter.
var PyStdPrinter_Type = TypeObject{
	TpName:      "stderrprinter",
	TpBasicsize: 24,
	TpRepr:      stdprinter_repr,
	TpGetattro:  PyObject_GenericGetAttr,
	TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_DISALLOW_INSTANTIATION,
	TpMethods: []PyMethodDef{
		{MlName: "close", MlMeth: methNoargs(stdprinter_noop), MlFlags: METH_NOARGS},
		{MlName: "flush", MlMeth: methNoargs(stdprinter_noop), MlFlags: METH_NOARGS},
		{MlName: "fileno", MlMeth: methNoargs(stdprinter_fileno), MlFlags: METH_NOARGS},
		{MlName: "isatty", MlMeth: methNoargs(stdprinter_isatty), MlFlags: METH_NOARGS},
		{MlName: "write", MlMeth: methVarargs(stdprinter_write), MlFlags: METH_VARARGS},
	},
	TpGetset: []PyGetSetDef{
		{Name: "closed", Doc: "True if the file is closed",
			Get: func(ts *ThreadState, self Value, closure any) Value { return Py_False }},
		{Name: "encoding", Doc: "Encoding of the file",
			Get: func(ts *ThreadState, self Value, closure any) Value { return Py_None }},
		{Name: "mode", Doc: "String giving the file mode",
			Get: func(ts *ThreadState, self Value, closure any) Value { return PyUnicode_FromString("w") }},
	},
}

func init() { registerStaticType(&PyStdPrinter_Type) }

func testcapi_pyfile_newstdprinter(ts *ThreadState, module Value, args *TupleObject) Value {
	var fd int
	if !PyArg_ParseTuple(ts, args, "i:pyfile_newstdprinter", &fd) {
		return NULL
	}
	return PyFile_NewStdPrinter(ts, fd)
}

/* Call Py_fopen(), fread(256) and Py_fclose(). Return read bytes. */
func testcapi_py_fopen(ts *ThreadState, module Value, args *TupleObject) Value {
	var path Value
	var mode cstring
	var mode_length int
	if !PyArg_ParseTuple(ts, args, "Oz#:py_fopen", &path, &mode, &mode_length) {
		return NULL
	}
	testcapi_NULLABLE(&path)
	fp, _ := Py_fopen(ts, path, testcapi_cstr(mode))
	if fp == nil {
		return NULL
	}

	var buffer [256]byte
	size, _ := io.ReadFull(fp, buffer[:])
	Py_fclose(ts, fp)

	return bytesCopy(buffer[:size])
}

/* Read a line from a file using Py_UniversalNewlineFgets. */
func testcapi_py_universalnewlinefgets(ts *ThreadState, module Value, args *TupleObject) Value {
	var file Value
	var size int
	if !PyArg_ParseTuple(ts, args, "Oi:py_universalnewlinefgets", &file, &size) {
		return NULL
	}
	fp, _ := Py_fopen(ts, file, "rb")
	if fp == nil {
		return NULL
	}

	line, ok := _Py_UniversalNewlineFgetsWithSize(bufio.NewReader(fp), size)
	Py_fclose(ts, fp)
	if !ok {
		return Py_None
	}

	return PyBytes_FromString(string(line[:strlen(string(line))]))
}

var testcapi_file_methods = []PyMethodDef{
	{MlName: "pyfile_newstdprinter", MlMeth: methVarargs(testcapi_pyfile_newstdprinter), MlFlags: METH_VARARGS},
	{MlName: "py_fopen", MlMeth: methVarargs(testcapi_py_fopen), MlFlags: METH_VARARGS},
	{MlName: "py_universalnewlinefgets", MlMeth: methVarargs(testcapi_py_universalnewlinefgets), MlFlags: METH_VARARGS},
}

func init() { testcapi_module.add(testcapi_file_methods, nil) }
