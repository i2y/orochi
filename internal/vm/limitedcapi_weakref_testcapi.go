//go:build testcapi

// Translates Modules/_testlimitedcapi/weakref.c of CPython 3.15.3.

package vm

func testlimitedcapi_pyweakref_check(ts *ThreadState, module, arg Value) Value {
	testcapi_NULLABLE(&arg)
	return PyLong_FromLong(int64(b2i(PyWeakref_Check(arg))))
}

func testlimitedcapi_pyweakref_checkref(ts *ThreadState, module, arg Value) Value {
	testcapi_NULLABLE(&arg)
	return PyLong_FromLong(int64(b2i(PyWeakref_CheckRef(arg))))
}

func testlimitedcapi_pyweakref_checkrefexact(ts *ThreadState, module, arg Value) Value {
	testcapi_NULLABLE(&arg)
	return PyLong_FromLong(int64(b2i(PyWeakref_CheckRefExact(arg))))
}

func testlimitedcapi_pyweakref_checkproxy(ts *ThreadState, module, arg Value) Value {
	testcapi_NULLABLE(&arg)
	return PyLong_FromLong(int64(b2i(PyWeakref_CheckProxy(arg))))
}

func testlimitedcapi_pyweakref_newref(ts *ThreadState, module Value, args *TupleObject) Value {
	var obj, callback Value
	if !PyArg_ParseTuple(ts, args, "O|O", &obj, &callback) {
		return NULL
	}
	testcapi_NULLABLE(&obj)
	return PyWeakref_NewRef(ts, obj, callback)
}

func testlimitedcapi_pyweakref_newproxy(ts *ThreadState, module Value, args *TupleObject) Value {
	var obj, callback Value
	if !PyArg_ParseTuple(ts, args, "O|O", &obj, &callback) {
		return NULL
	}
	testcapi_NULLABLE(&obj)
	return PyWeakref_NewProxy(ts, obj, callback)
}

var testlimitedcapi_weakref_methods = []PyMethodDef{
	{MlName: "pyweakref_check", MlMeth: methO(testlimitedcapi_pyweakref_check), MlFlags: METH_O},
	{MlName: "pyweakref_checkref", MlMeth: methO(testlimitedcapi_pyweakref_checkref), MlFlags: METH_O},
	{MlName: "pyweakref_checkrefexact", MlMeth: methO(testlimitedcapi_pyweakref_checkrefexact), MlFlags: METH_O},
	{MlName: "pyweakref_checkproxy", MlMeth: methO(testlimitedcapi_pyweakref_checkproxy), MlFlags: METH_O},
	{MlName: "pyweakref_newref", MlMeth: methVarargs(testlimitedcapi_pyweakref_newref), MlFlags: METH_VARARGS},
	{MlName: "pyweakref_newproxy", MlMeth: methVarargs(testlimitedcapi_pyweakref_newproxy), MlFlags: METH_VARARGS},
}

func init() { testlimitedcapi_module.add(testlimitedcapi_weakref_methods, nil) }
