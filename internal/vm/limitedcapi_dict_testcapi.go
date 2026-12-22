//go:build testcapi

// Translates Modules/_testlimitedcapi/dict.c of CPython 3.15.3.
//
// orochi: Py_BuildValue is PyTuple_Pack. A key that is a C string becomes
// a Go string with testcapi_name.

package vm

func init() {
	testlimitedcapi_module.add(testlimitedcapi_dict_methods, nil)
}

func testlimitedcapi_dict_check(ts *ThreadState, self Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return PyLong_FromLong(int64(b2i(PyDict_Check(obj))))
}

func testlimitedcapi_dict_checkexact(ts *ThreadState, self Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return PyLong_FromLong(int64(b2i(PyDict_CheckExact(obj))))
}

func testlimitedcapi_dict_new(ts *ThreadState, self Value) Value {
	return PyDict_New()
}

func testlimitedcapi_dictproxy_new(ts *ThreadState, self Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return PyDictProxy_New(ts, obj)
}

func testlimitedcapi_dict_clear(ts *ThreadState, self Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	PyDict_Clear(obj)
	return Py_None
}

func testlimitedcapi_dict_copy(ts *ThreadState, self Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return PyDict_Copy(ts, obj)
}

func testlimitedcapi_dict_contains(ts *ThreadState, self Value, args *TupleObject) Value {
	var obj, key Value
	if !PyArg_ParseTuple(ts, args, "OO", &obj, &key) {
		return NULL
	}
	testcapi_NULLABLE(&obj)
	testcapi_NULLABLE(&key)
	return testcapi_RETURN_INT(ts, PyDict_Contains(ts, obj, key))
}

func testlimitedcapi_dict_size(ts *ThreadState, self Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return testcapi_RETURN_SIZE(ts, PyDict_Size(ts, obj))
}

func testlimitedcapi_dict_getitem(ts *ThreadState, self Value, args *TupleObject) Value {
	var mapping, key Value
	if !PyArg_ParseTuple(ts, args, "OO", &mapping, &key) {
		return NULL
	}
	testcapi_NULLABLE(&mapping)
	testcapi_NULLABLE(&key)
	value := PyDict_GetItem(ts, mapping, key)
	if value.IsNULL() {
		if PyErr_Occurred(ts) != nil {
			return NULL
		}
		return typeValue(PyExc_KeyError)
	}
	return value
}

func testlimitedcapi_dict_getitemstring(ts *ThreadState, self Value, args *TupleObject) Value {
	var mapping Value
	var key cstring
	var size int
	if !PyArg_ParseTuple(ts, args, "Oz#", &mapping, &key, &size) {
		return NULL
	}
	testcapi_NULLABLE(&mapping)
	value := PyDict_GetItemString(ts, mapping, testcapi_cstr(key))
	if value.IsNULL() {
		if PyErr_Occurred(ts) != nil {
			return NULL
		}
		return typeValue(PyExc_KeyError)
	}
	return value
}

func testlimitedcapi_dict_getitemwitherror(ts *ThreadState, self Value, args *TupleObject) Value {
	var mapping, key Value
	if !PyArg_ParseTuple(ts, args, "OO", &mapping, &key) {
		return NULL
	}
	testcapi_NULLABLE(&mapping)
	testcapi_NULLABLE(&key)
	value := PyDict_GetItemWithError(ts, mapping, key)
	if value.IsNULL() {
		if PyErr_Occurred(ts) != nil {
			return NULL
		}
		return typeValue(PyExc_KeyError)
	}
	return value
}

func testlimitedcapi_dict_setitem(ts *ThreadState, self Value, args *TupleObject) Value {
	var mapping, key, value Value
	if !PyArg_ParseTuple(ts, args, "OOO", &mapping, &key, &value) {
		return NULL
	}
	testcapi_NULLABLE(&mapping)
	testcapi_NULLABLE(&key)
	testcapi_NULLABLE(&value)
	return testcapi_RETURN_INT(ts, PyDict_SetItem(ts, mapping, key, value))
}

func testlimitedcapi_dict_setitemstring(ts *ThreadState, self Value, args *TupleObject) Value {
	var mapping, value Value
	var key cstring
	var size int
	if !PyArg_ParseTuple(ts, args, "Oz#O", &mapping, &key, &size, &value) {
		return NULL
	}
	testcapi_NULLABLE(&mapping)
	testcapi_NULLABLE(&value)
	name, ok := testcapi_name(ts, key)
	if !ok {
		return NULL
	}
	return testcapi_RETURN_INT(ts, PyDict_SetItemString(ts, mapping, name, value))
}

func testlimitedcapi_dict_delitem(ts *ThreadState, self Value, args *TupleObject) Value {
	var mapping, key Value
	if !PyArg_ParseTuple(ts, args, "OO", &mapping, &key) {
		return NULL
	}
	testcapi_NULLABLE(&mapping)
	testcapi_NULLABLE(&key)
	return testcapi_RETURN_INT(ts, PyDict_DelItem(ts, mapping, key))
}

func testlimitedcapi_dict_delitemstring(ts *ThreadState, self Value, args *TupleObject) Value {
	var mapping Value
	var key cstring
	var size int
	if !PyArg_ParseTuple(ts, args, "Oz#", &mapping, &key, &size) {
		return NULL
	}
	testcapi_NULLABLE(&mapping)
	name, ok := testcapi_name(ts, key)
	if !ok {
		return NULL
	}
	return testcapi_RETURN_INT(ts, PyDict_DelItemString(ts, mapping, name))
}

func testlimitedcapi_dict_keys(ts *ThreadState, self Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return PyDict_Keys(ts, obj)
}

func testlimitedcapi_dict_values(ts *ThreadState, self Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return PyDict_Values(ts, obj)
}

func testlimitedcapi_dict_items(ts *ThreadState, self Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return PyDict_Items(ts, obj)
}

func testlimitedcapi_dict_next(ts *ThreadState, self Value, args *TupleObject) Value {
	var mapping Value
	key := testcapi_UNINITIALIZED_PTR
	value := testcapi_UNINITIALIZED_PTR
	var pos int
	if !PyArg_ParseTuple(ts, args, "On", &mapping, &pos) {
		return NULL
	}
	testcapi_NULLABLE(&mapping)
	rc := PyDict_Next(mapping, &pos, &key, &value)
	if rc {
		// Py_BuildValue("inOO", rc, pos, key, value)
		return PyTuple_Pack(PyLong_FromLong(int64(b2i(rc))), PyLong_FromSsize_t(pos), key, value)
	}
	testcapi_assert(Is(key, testcapi_UNINITIALIZED_PTR))
	testcapi_assert(Is(value, testcapi_UNINITIALIZED_PTR))
	if PyErr_Occurred(ts) != nil {
		return NULL
	}
	return Py_None
}

func testlimitedcapi_dict_merge(ts *ThreadState, self Value, args *TupleObject) Value {
	var mapping, mapping2 Value
	var override int
	if !PyArg_ParseTuple(ts, args, "OOi", &mapping, &mapping2, &override) {
		return NULL
	}
	testcapi_NULLABLE(&mapping)
	testcapi_NULLABLE(&mapping2)
	return testcapi_RETURN_INT(ts, PyDict_Merge(ts, mapping, mapping2, override))
}

func testlimitedcapi_dict_update(ts *ThreadState, self Value, args *TupleObject) Value {
	var mapping, mapping2 Value
	if !PyArg_ParseTuple(ts, args, "OO", &mapping, &mapping2) {
		return NULL
	}
	testcapi_NULLABLE(&mapping)
	testcapi_NULLABLE(&mapping2)
	return testcapi_RETURN_INT(ts, PyDict_Update(ts, mapping, mapping2))
}

func testlimitedcapi_dict_mergefromseq2(ts *ThreadState, self Value, args *TupleObject) Value {
	var mapping, seq Value
	var override int
	if !PyArg_ParseTuple(ts, args, "OOi", &mapping, &seq, &override) {
		return NULL
	}
	testcapi_NULLABLE(&mapping)
	testcapi_NULLABLE(&seq)
	return testcapi_RETURN_INT(ts, PyDict_MergeFromSeq2(ts, mapping, seq, override))
}

var testlimitedcapi_dict_methods = []PyMethodDef{
	{MlName: "dict_check", MlMeth: methO(testlimitedcapi_dict_check), MlFlags: METH_O},
	{MlName: "dict_checkexact", MlMeth: methO(testlimitedcapi_dict_checkexact), MlFlags: METH_O},
	{MlName: "dict_new", MlMeth: methNoargs(testlimitedcapi_dict_new), MlFlags: METH_NOARGS},
	{MlName: "dictproxy_new", MlMeth: methO(testlimitedcapi_dictproxy_new), MlFlags: METH_O},
	{MlName: "dict_clear", MlMeth: methO(testlimitedcapi_dict_clear), MlFlags: METH_O},
	{MlName: "dict_copy", MlMeth: methO(testlimitedcapi_dict_copy), MlFlags: METH_O},
	{MlName: "dict_size", MlMeth: methO(testlimitedcapi_dict_size), MlFlags: METH_O},
	{MlName: "dict_getitem", MlMeth: methVarargs(testlimitedcapi_dict_getitem), MlFlags: METH_VARARGS},
	{MlName: "dict_getitemwitherror", MlMeth: methVarargs(testlimitedcapi_dict_getitemwitherror), MlFlags: METH_VARARGS},
	{MlName: "dict_getitemstring", MlMeth: methVarargs(testlimitedcapi_dict_getitemstring), MlFlags: METH_VARARGS},
	{MlName: "dict_contains", MlMeth: methVarargs(testlimitedcapi_dict_contains), MlFlags: METH_VARARGS},
	{MlName: "dict_setitem", MlMeth: methVarargs(testlimitedcapi_dict_setitem), MlFlags: METH_VARARGS},
	{MlName: "dict_setitemstring", MlMeth: methVarargs(testlimitedcapi_dict_setitemstring), MlFlags: METH_VARARGS},
	{MlName: "dict_delitem", MlMeth: methVarargs(testlimitedcapi_dict_delitem), MlFlags: METH_VARARGS},
	{MlName: "dict_delitemstring", MlMeth: methVarargs(testlimitedcapi_dict_delitemstring), MlFlags: METH_VARARGS},
	{MlName: "dict_keys", MlMeth: methO(testlimitedcapi_dict_keys), MlFlags: METH_O},
	{MlName: "dict_values", MlMeth: methO(testlimitedcapi_dict_values), MlFlags: METH_O},
	{MlName: "dict_items", MlMeth: methO(testlimitedcapi_dict_items), MlFlags: METH_O},
	{MlName: "dict_next", MlMeth: methVarargs(testlimitedcapi_dict_next), MlFlags: METH_VARARGS},
	{MlName: "dict_merge", MlMeth: methVarargs(testlimitedcapi_dict_merge), MlFlags: METH_VARARGS},
	{MlName: "dict_update", MlMeth: methVarargs(testlimitedcapi_dict_update), MlFlags: METH_VARARGS},
	{MlName: "dict_mergefromseq2", MlMeth: methVarargs(testlimitedcapi_dict_mergefromseq2), MlFlags: METH_VARARGS},
}
