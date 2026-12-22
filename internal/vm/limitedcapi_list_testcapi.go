//go:build testcapi

// Translates Modules/_testlimitedcapi/list.c of CPython 3.15.3.

package vm

func init() {
	testlimitedcapi_module.add(testlimitedcapi_list_methods, nil)
}

// Need limited C API version 3.13 for PyList_GetItemRef()

func testlimitedcapi_list_check(ts *ThreadState, module Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return PyLong_FromLong(int64(b2i(PyList_Check(obj))))
}

func testlimitedcapi_list_check_exact(ts *ThreadState, module Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return PyLong_FromLong(int64(b2i(PyList_CheckExact(obj))))
}

func testlimitedcapi_list_new(ts *ThreadState, module Value, obj Value) Value {
	return testcapi_PyList_New(ts, PyLong_AsSsize_t(ts, obj))
}

func testlimitedcapi_list_size(ts *ThreadState, module Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return testcapi_RETURN_SIZE(ts, PyList_Size(ts, obj))
}

func testlimitedcapi_list_getitem(ts *ThreadState, module Value, args *TupleObject) Value {
	var obj Value
	var i int
	if !PyArg_ParseTuple(ts, args, "On", &obj, &i) {
		return NULL
	}
	testcapi_NULLABLE(&obj)
	return PyList_GetItem(ts, obj, i)
}

func testlimitedcapi_list_get_item_ref(ts *ThreadState, module Value, args *TupleObject) Value {
	var obj Value
	var i int
	if !PyArg_ParseTuple(ts, args, "On", &obj, &i) {
		return NULL
	}
	testcapi_NULLABLE(&obj)
	return PyList_GetItemRef(ts, obj, i)
}

func testlimitedcapi_list_setitem(ts *ThreadState, module Value, args *TupleObject) Value {
	var obj, value Value
	var i int
	if !PyArg_ParseTuple(ts, args, "OnO", &obj, &i, &value) {
		return NULL
	}
	testcapi_NULLABLE(&obj)
	testcapi_NULLABLE(&value)
	return testcapi_RETURN_INT(ts, PyList_SetItem(ts, obj, i, value))

}

func testlimitedcapi_list_insert(ts *ThreadState, module Value, args *TupleObject) Value {
	var obj, value Value
	var where int
	if !PyArg_ParseTuple(ts, args, "OnO", &obj, &where, &value) {
		return NULL
	}
	testcapi_NULLABLE(&obj)
	testcapi_NULLABLE(&value)
	return testcapi_RETURN_INT(ts, PyList_Insert(ts, obj, where, value))

}

func testlimitedcapi_list_append(ts *ThreadState, module Value, args *TupleObject) Value {
	var obj, value Value
	if !PyArg_ParseTuple(ts, args, "OO", &obj, &value) {
		return NULL
	}
	testcapi_NULLABLE(&obj)
	testcapi_NULLABLE(&value)
	return testcapi_RETURN_INT(ts, PyList_Append(ts, obj, value))
}

func testlimitedcapi_list_getslice(ts *ThreadState, module Value, args *TupleObject) Value {
	var obj Value
	var ilow, ihigh int
	if !PyArg_ParseTuple(ts, args, "Onn", &obj, &ilow, &ihigh) {
		return NULL
	}
	testcapi_NULLABLE(&obj)
	return PyList_GetSlice(ts, obj, ilow, ihigh)

}

func testlimitedcapi_list_setslice(ts *ThreadState, module Value, args *TupleObject) Value {
	var obj, value Value
	var ilow, ihigh int
	if !PyArg_ParseTuple(ts, args, "OnnO", &obj, &ilow, &ihigh, &value) {
		return NULL
	}
	testcapi_NULLABLE(&obj)
	testcapi_NULLABLE(&value)
	return testcapi_RETURN_INT(ts, PyList_SetSlice(ts, obj, ilow, ihigh, value))
}

func testlimitedcapi_list_sort(ts *ThreadState, module Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return testcapi_RETURN_INT(ts, PyList_Sort(ts, obj))
}

func testlimitedcapi_list_reverse(ts *ThreadState, module Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return testcapi_RETURN_INT(ts, PyList_Reverse(ts, obj))
}

func testlimitedcapi_list_astuple(ts *ThreadState, module Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return PyList_AsTuple(ts, obj)
}

var testlimitedcapi_list_methods = []PyMethodDef{
	{MlName: "list_check", MlMeth: methO(testlimitedcapi_list_check), MlFlags: METH_O},
	{MlName: "list_check_exact", MlMeth: methO(testlimitedcapi_list_check_exact), MlFlags: METH_O},
	{MlName: "list_new", MlMeth: methO(testlimitedcapi_list_new), MlFlags: METH_O},
	{MlName: "list_size", MlMeth: methO(testlimitedcapi_list_size), MlFlags: METH_O},
	{MlName: "list_getitem", MlMeth: methVarargs(testlimitedcapi_list_getitem), MlFlags: METH_VARARGS},
	{MlName: "list_get_item_ref", MlMeth: methVarargs(testlimitedcapi_list_get_item_ref), MlFlags: METH_VARARGS},
	{MlName: "list_setitem", MlMeth: methVarargs(testlimitedcapi_list_setitem), MlFlags: METH_VARARGS},
	{MlName: "list_insert", MlMeth: methVarargs(testlimitedcapi_list_insert), MlFlags: METH_VARARGS},
	{MlName: "list_append", MlMeth: methVarargs(testlimitedcapi_list_append), MlFlags: METH_VARARGS},
	{MlName: "list_getslice", MlMeth: methVarargs(testlimitedcapi_list_getslice), MlFlags: METH_VARARGS},
	{MlName: "list_setslice", MlMeth: methVarargs(testlimitedcapi_list_setslice), MlFlags: METH_VARARGS},
	{MlName: "list_sort", MlMeth: methO(testlimitedcapi_list_sort), MlFlags: METH_O},
	{MlName: "list_reverse", MlMeth: methO(testlimitedcapi_list_reverse), MlFlags: METH_O},
	{MlName: "list_astuple", MlMeth: methO(testlimitedcapi_list_astuple), MlFlags: METH_O},
}
