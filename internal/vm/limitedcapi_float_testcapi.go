//go:build testcapi

// Translates Modules/_testlimitedcapi/float.c of CPython 3.15.3.

package vm

func init() {
	testlimitedcapi_module.add(testlimitedcapi_float_methods, nil)
}

func testlimitedcapi_float_check(ts *ThreadState, module Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return PyLong_FromLong(int64(b2i(PyFloat_Check(obj))))
}

func testlimitedcapi_float_checkexact(ts *ThreadState, module Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return PyLong_FromLong(int64(b2i(PyFloat_CheckExact(obj))))
}

func testlimitedcapi_float_fromstring(ts *ThreadState, module Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return PyFloat_FromString(ts, obj)
}

func testlimitedcapi_float_fromdouble(ts *ThreadState, module Value, obj Value) Value {
	var d float64

	if !PyArg_Parse(ts, obj, "d", &d) {
		return NULL
	}

	return PyFloat_FromDouble(d)
}

func testlimitedcapi_float_asdouble(ts *ThreadState, module Value, obj Value) Value {
	var d float64

	testcapi_NULLABLE(&obj)
	d = PyFloat_AsDouble(ts, obj)
	if d == -1. && PyErr_Occurred(ts) != nil {
		return NULL
	}

	return PyFloat_FromDouble(d)
}

func testlimitedcapi_float_getinfo(ts *ThreadState, module Value) Value {
	return PyFloat_GetInfo(ts)
}

func testlimitedcapi_float_getmax(ts *ThreadState, module Value) Value {
	return PyFloat_FromDouble(PyFloat_GetMax())
}

func testlimitedcapi_float_getmin(ts *ThreadState, module Value) Value {
	return PyFloat_FromDouble(PyFloat_GetMin())
}

var testlimitedcapi_float_methods = []PyMethodDef{
	{MlName: "float_check", MlMeth: methO(testlimitedcapi_float_check), MlFlags: METH_O},
	{MlName: "float_checkexact", MlMeth: methO(testlimitedcapi_float_checkexact), MlFlags: METH_O},
	{MlName: "float_fromstring", MlMeth: methO(testlimitedcapi_float_fromstring), MlFlags: METH_O},
	{MlName: "float_fromdouble", MlMeth: methO(testlimitedcapi_float_fromdouble), MlFlags: METH_O},
	{MlName: "float_asdouble", MlMeth: methO(testlimitedcapi_float_asdouble), MlFlags: METH_O},
	{MlName: "float_getinfo", MlMeth: methNoargs(testlimitedcapi_float_getinfo), MlFlags: METH_NOARGS},
	{MlName: "float_getmax", MlMeth: methNoargs(testlimitedcapi_float_getmax), MlFlags: METH_NOARGS},
	{MlName: "float_getmin", MlMeth: methNoargs(testlimitedcapi_float_getmin), MlFlags: METH_NOARGS},
}
