//go:build testcapi

// Translates Modules/_testcapi/list.c of CPython 3.15.3.

package vm

func init() {
	testcapi_module.add(testcapi_list_methods, nil)
}

func testcapi_list_get_size(ts *ThreadState, module Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return testcapi_RETURN_SIZE(ts, PyList_GET_SIZE(asList(obj)))
}

func testcapi_list_get_item(ts *ThreadState, module Value, args *TupleObject) Value {
	var obj Value
	var i int
	if !PyArg_ParseTuple(ts, args, "On", &obj, &i) {
		return NULL
	}
	testcapi_NULLABLE(&obj)
	return PyList_GET_ITEM(asList(obj), i)
}

func testcapi_list_set_item(ts *ThreadState, module Value, args *TupleObject) Value {
	var obj, value Value
	var i int
	if !PyArg_ParseTuple(ts, args, "OnO", &obj, &i, &value) {
		return NULL
	}
	testcapi_NULLABLE(&obj)
	testcapi_NULLABLE(&value)
	PyList_SET_ITEM(asList(obj), i, value)
	return Py_None

}

func testcapi_list_clear(ts *ThreadState, module Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return testcapi_RETURN_INT(ts, PyList_Clear(ts, obj))
}

func testcapi_list_extend(ts *ThreadState, module Value, args *TupleObject) Value {
	var obj, arg Value
	if !PyArg_ParseTuple(ts, args, "OO", &obj, &arg) {
		return NULL
	}
	testcapi_NULLABLE(&obj)
	testcapi_NULLABLE(&arg)
	return testcapi_RETURN_INT(ts, PyList_Extend(ts, obj, arg))
}

func testcapi_test_list_api(ts *ThreadState, self Value) Value {
	var list Value
	var i int

	/* SF bug 132008:  PyList_Reverse segfaults */
	const NLIST = 30
	list = PyList_New(NLIST).value()
	if list.IsNULL() {
		return NULL
	}
	/* list = range(NLIST) */
	for i = 0; i < NLIST; i++ {
		anint := PyLong_FromLong(int64(i))
		if anint.IsNULL() {
			return NULL
		}
		PyList_SET_ITEM(asList(list), i, anint)
	}
	/* list.reverse(), via PyList_Reverse() */
	i = PyList_Reverse(ts, list) /* should not blow up! */
	if i != 0 {
		return NULL
	}
	/* Check that list == range(29, -1, -1) now */
	for i = 0; i < NLIST; i++ {
		anint := PyList_GET_ITEM(asList(list), i)
		if PyLong_AsLong(ts, anint) != int64(NLIST-1-i) {
			PyErr_SetString(ts, PyExc_AssertionError, "test_list_api: reverse screwed up")
			return NULL
		}
	}

	return Py_None
}

var testcapi_list_methods = []PyMethodDef{
	{MlName: "list_get_size", MlMeth: methO(testcapi_list_get_size), MlFlags: METH_O},
	{MlName: "list_get_item", MlMeth: methVarargs(testcapi_list_get_item), MlFlags: METH_VARARGS},
	{MlName: "list_set_item", MlMeth: methVarargs(testcapi_list_set_item), MlFlags: METH_VARARGS},
	{MlName: "list_clear", MlMeth: methO(testcapi_list_clear), MlFlags: METH_O},
	{MlName: "list_extend", MlMeth: methVarargs(testcapi_list_extend), MlFlags: METH_VARARGS},
	{MlName: "test_list_api", MlMeth: methNoargs(testcapi_test_list_api), MlFlags: METH_NOARGS},
}
