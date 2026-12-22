//go:build testcapi

// Translates Modules/_testcapi/import.c of CPython 3.15.3.

package vm

func testcapi_pyimport_importmoduleattr(ts *ThreadState, module Value, args *TupleObject) Value {
	var mod_name, attr_name Value
	if !PyArg_ParseTuple(ts, args, "OO", &mod_name, &attr_name) {
		return NULL
	}
	testcapi_NULLABLE(&mod_name)
	testcapi_NULLABLE(&attr_name)

	return PyImport_ImportModuleAttr(ts, mod_name, attr_name)
}

func testcapi_pyimport_importmoduleattrstring(ts *ThreadState, module Value, args *TupleObject) Value {
	var mod_name, attr_name cstring
	var size int
	if !PyArg_ParseTuple(ts, args, "z#z#", &mod_name, &size, &attr_name, &size) {
		return NULL
	}

	pmodname, ok := testcapi_utf8(ts, mod_name)
	if !ok {
		return NULL
	}
	pattrname, ok := testcapi_utf8(ts, attr_name)
	if !ok {
		return NULL
	}
	return PyImport_ImportModuleAttrString(ts, pmodname, pattrname)
}

func testcapi_pyimport_setlazyimportsmode(ts *ThreadState, module Value, args *TupleObject) Value {
	var mode Value
	if !PyArg_ParseTuple(ts, args, "U", &mode) {
		return NULL
	}
	if PyUnicode_AsUTF8(asStr(mode)) == "normal" {
		PyImport_SetLazyImportsMode(ts, PyImport_LAZY_NORMAL)
	} else if PyUnicode_AsUTF8(asStr(mode)) == "all" {
		PyImport_SetLazyImportsMode(ts, PyImport_LAZY_ALL)
	} else {
		PyErr_SetString(ts, PyExc_ValueError, "invalid mode")
		return NULL
	}
	return Py_None
}

func testcapi_pyimport_getlazyimportsmode(ts *ThreadState, module Value) Value {
	switch PyImport_GetLazyImportsMode(ts) {
	case PyImport_LAZY_NORMAL:
		return PyUnicode_FromString("normal")
	case PyImport_LAZY_ALL:
		return PyUnicode_FromString("all")
	default:
		PyErr_SetString(ts, PyExc_ValueError, "unknown mode")
		return NULL
	}
}

func testcapi_pyimport_setlazyimportsfilter(ts *ThreadState, module Value, args *TupleObject) Value {
	var filter Value
	if !PyArg_ParseTuple(ts, args, "O", &filter) {
		return NULL
	}

	if PyImport_SetLazyImportsFilter(ts, filter) < 0 {
		return NULL
	}

	return Py_None
}

func testcapi_pyimport_getlazyimportsfilter(ts *ThreadState, module Value) Value {
	res := PyImport_GetLazyImportsFilter(ts)
	if res.IsNULL() {
		return Py_None
	}
	return res
}

func testcapi_pyimport_lazyimportwithoutframe(ts *ThreadState, module, arg Value) Value {
	lazy_import := PyImport_ImportModuleAttrString(ts, "builtins",
		"__lazy_import__")
	if lazy_import.IsNULL() {
		return NULL
	}
	saved := ts.currentFrame
	ts.currentFrame = nil
	res := PyObject_CallOneArg(ts, lazy_import, arg)
	ts.currentFrame = saved
	return res
}

var testcapi_import_methods = []PyMethodDef{
	{MlName: "PyImport_ImportModuleAttr", MlMeth: methVarargs(testcapi_pyimport_importmoduleattr), MlFlags: METH_VARARGS},
	{MlName: "PyImport_ImportModuleAttrString", MlMeth: methVarargs(testcapi_pyimport_importmoduleattrstring), MlFlags: METH_VARARGS},
	{MlName: "PyImport_SetLazyImportsMode", MlMeth: methVarargs(testcapi_pyimport_setlazyimportsmode), MlFlags: METH_VARARGS},
	{MlName: "PyImport_GetLazyImportsMode", MlMeth: methNoargs(testcapi_pyimport_getlazyimportsmode), MlFlags: METH_NOARGS},
	{MlName: "PyImport_SetLazyImportsFilter", MlMeth: methVarargs(testcapi_pyimport_setlazyimportsfilter), MlFlags: METH_VARARGS},
	{MlName: "PyImport_GetLazyImportsFilter", MlMeth: methNoargs(testcapi_pyimport_getlazyimportsfilter), MlFlags: METH_NOARGS},
	{MlName: "lazy_import_without_frame", MlMeth: methO(testcapi_pyimport_lazyimportwithoutframe), MlFlags: METH_O},
}

func init() { testcapi_module.add(testcapi_import_methods, nil) }
