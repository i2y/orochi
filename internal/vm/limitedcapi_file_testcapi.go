//go:build testcapi

// Translates Modules/_testlimitedcapi/file.c of CPython 3.15.3.
//
// orochi: PyFile_FromFd, which nothing else here uses, is translated here: it
// calls _io.open.

package vm

// testlimitedcapi_string_arg is the unit "s" of Py_BuildValue: None for NULL.
func testlimitedcapi_string_arg(ts *ThreadState, s cstring) Value {
	if s.isNULL() {
		return Py_None
	}
	return testcapi_PyUnicode_FromString(ts, s)
}

func PyFile_FromFd(ts *ThreadState, fd int, name, mode cstring, buffering int, encoding,
	errors, newline cstring, closefd int) Value {
	/* import _io in case we are being used to open io.py */
	open := PyImport_ImportModuleAttrString(ts, "_io", "open")
	if open.IsNULL() {
		return NULL
	}
	args := []Value{MakeInt(int64(fd)), testlimitedcapi_string_arg(ts, mode),
		MakeInt(int64(buffering)), testlimitedcapi_string_arg(ts, encoding), testlimitedcapi_string_arg(ts, errors),
		testlimitedcapi_string_arg(ts, newline), PyBool_FromLong(closefd != 0)}
	for _, arg := range args {
		if arg.IsNULL() {
			return NULL
		}
	}
	/* ignore name attribute because the name attribute of _BufferedIOMixin
	   and TextIOWrapper is read only */
	return PyObject_CallFunctionObjArgs(ts, open, args...)
}

func testlimitedcapi_pyfile_fromfd(ts *ThreadState, module Value, args *TupleObject) Value {
	var fd int
	var name cstring
	var size int
	var mode cstring
	var buffering int
	var encoding, errors, newline cstring
	var closefd int
	if !PyArg_ParseTuple(ts, args,
		"iz#z#"+
			"iz#z#"+
			"z#i",
		&fd, &name, &size, &mode, &size,
		&buffering, &encoding, &size, &errors, &size,
		&newline, &size, &closefd) {
		return NULL
	}

	return PyFile_FromFd(ts, fd, name, mode, buffering,
		encoding, errors, newline, closefd)
}

func testlimitedcapi_pyfile_getline(ts *ThreadState, module Value, args *TupleObject) Value {
	var file Value
	var n int
	if !PyArg_ParseTuple(ts, args, "Oi:pyfile_getline", &file, &n) {
		return NULL
	}
	return PyFile_GetLine(ts, file, n)
}

func testlimitedcapi_pyfile_writeobject(ts *ThreadState, module Value, args *TupleObject) Value {
	var obj, file Value
	var flags int
	if !PyArg_ParseTuple(ts, args, "OOi:pyfile_writeobject", &obj, &file, &flags) {
		return NULL
	}
	testcapi_NULLABLE(&obj)
	testcapi_NULLABLE(&file)
	return testcapi_RETURN_INT(ts, PyFile_WriteObject(ts, obj, file, flags))
}

func testlimitedcapi_pyfile_writestring(ts *ThreadState, module Value, args *TupleObject) Value {
	var str cstring
	var size int
	var file Value
	if !PyArg_ParseTuple(ts, args, "z#O", &str, &size, &file) {
		return NULL
	}
	testcapi_NULLABLE(&file)

	// A NULL file is refused before the string is decoded.
	s := testcapi_cstr(str)
	if !file.IsNULL() {
		var ok bool
		if s, ok = testcapi_utf8(ts, str); !ok {
			return NULL
		}
	}
	return testcapi_RETURN_INT(ts, PyFile_WriteString(ts, s, file))
}

func testlimitedcapi_pyobject_asfiledescriptor(ts *ThreadState, module, arg Value) Value {
	testcapi_NULLABLE(&arg)
	return testcapi_RETURN_INT(ts, PyObject_AsFileDescriptor(ts, arg))
}

var testlimitedcapi_file_methods = []PyMethodDef{
	{MlName: "pyfile_fromfd", MlMeth: methVarargs(testlimitedcapi_pyfile_fromfd), MlFlags: METH_VARARGS},
	{MlName: "pyfile_getline", MlMeth: methVarargs(testlimitedcapi_pyfile_getline), MlFlags: METH_VARARGS},
	{MlName: "pyfile_writeobject", MlMeth: methVarargs(testlimitedcapi_pyfile_writeobject), MlFlags: METH_VARARGS},
	{MlName: "pyfile_writestring", MlMeth: methVarargs(testlimitedcapi_pyfile_writestring), MlFlags: METH_VARARGS},
	{MlName: "pyobject_asfiledescriptor", MlMeth: methO(testlimitedcapi_pyobject_asfiledescriptor), MlFlags: METH_O},
}

func init() { testlimitedcapi_module.add(testlimitedcapi_file_methods, nil) }
