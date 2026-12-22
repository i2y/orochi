//go:build testcapi

// Translates Modules/_testcapi/dict.c of CPython 3.15.3.
//
// orochi: Py_BuildValue is PyTuple_Pack. A key that is a C string becomes
// a Go string with testcapi_name.

package vm

func init() {
	testcapi_module.add(testcapi_dict_methods, nil)
}

func testcapi_dict_containsstring(ts *ThreadState, self Value, args *TupleObject) Value {
	var obj Value
	var key cstring
	var size int
	if !PyArg_ParseTuple(ts, args, "Oz#", &obj, &key, &size) {
		return NULL
	}
	testcapi_NULLABLE(&obj)
	name, ok := testcapi_name(ts, key)
	if !ok {
		return NULL
	}
	return testcapi_RETURN_INT(ts, PyDict_ContainsString(ts, obj, name))
}

func testcapi_dict_getitemref(ts *ThreadState, self Value, args *TupleObject) Value {
	var obj, attr_name Value
	value := testcapi_UNINITIALIZED_PTR
	if !PyArg_ParseTuple(ts, args, "OO", &obj, &attr_name) {
		return NULL
	}
	testcapi_NULLABLE(&obj)
	testcapi_NULLABLE(&attr_name)

	switch PyDict_GetItemRef(ts, obj, attr_name, &value) {
	case -1:
		testcapi_assert(value.IsNULL())
		return NULL
	case 0:
		testcapi_assert(value.IsNULL())
		return typeValue(PyExc_KeyError)
	case 1:
		return value
	default:
		Py_FatalError("PyMapping_GetItemRef() returned invalid code")
		panic("unreachable")
	}
}

func testcapi_dict_getitemstringref(ts *ThreadState, self Value, args *TupleObject) Value {
	var obj Value
	value := testcapi_UNINITIALIZED_PTR
	var attr_name cstring
	var size int
	if !PyArg_ParseTuple(ts, args, "Oz#", &obj, &attr_name, &size) {
		return NULL
	}
	testcapi_NULLABLE(&obj)

	name, ok := testcapi_name(ts, attr_name)
	if !ok {
		return NULL
	}
	switch PyDict_GetItemStringRef(ts, obj, name, &value) {
	case -1:
		testcapi_assert(value.IsNULL())
		return NULL
	case 0:
		testcapi_assert(value.IsNULL())
		return typeValue(PyExc_KeyError)
	case 1:
		return value
	default:
		Py_FatalError("PyDict_GetItemStringRef() returned invalid code")
		panic("unreachable")
	}
}

func testcapi_dict_setdefault(ts *ThreadState, self Value, args *TupleObject) Value {
	var mapping, key, defaultobj Value
	if !PyArg_ParseTuple(ts, args, "OOO", &mapping, &key, &defaultobj) {
		return NULL
	}
	testcapi_NULLABLE(&mapping)
	testcapi_NULLABLE(&key)
	testcapi_NULLABLE(&defaultobj)
	return PyDict_SetDefault(ts, mapping, key, defaultobj)
}

func testcapi_dict_setdefaultref(ts *ThreadState, self Value, args *TupleObject) Value {
	var obj, key, default_value Value
	result := testcapi_UNINITIALIZED_PTR
	if !PyArg_ParseTuple(ts, args, "OOO", &obj, &key, &default_value) {
		return NULL
	}
	testcapi_NULLABLE(&obj)
	testcapi_NULLABLE(&key)
	testcapi_NULLABLE(&default_value)
	switch PyDict_SetDefaultRef(ts, obj, key, default_value, &result) {
	case -1:
		testcapi_assert(result.IsNULL())
		return NULL
	case 0:
		testcapi_assert(Is(result, default_value))
		return result
	case 1:
		return result
	default:
		Py_FatalError("PyDict_SetDefaultRef() returned invalid code")
		panic("unreachable")
	}
}

func testcapi_dict_pop(ts *ThreadState, self Value, args *TupleObject) Value {
	// Test PyDict_Pop(dict, key, &value)
	var dict, key Value
	if !PyArg_ParseTuple(ts, args, "OO", &dict, &key) {
		return NULL
	}
	testcapi_NULLABLE(&dict)
	testcapi_NULLABLE(&key)
	result := testcapi_UNINITIALIZED_PTR
	res := PyDict_Pop(ts, dict, key, &result)
	if res < 0 {
		testcapi_assert(result.IsNULL())
		return NULL
	}
	if res == 0 {
		testcapi_assert(result.IsNULL())
		result = Py_None
	} else {
		testcapi_assert(!result.IsNULL())
	}
	// Py_BuildValue("iN", res, result)
	return PyTuple_Pack(PyLong_FromLong(int64(res)), result)
}

func testcapi_dict_pop_null(ts *ThreadState, self Value, args *TupleObject) Value {
	// Test PyDict_Pop(dict, key, NULL)
	var dict, key Value
	if !PyArg_ParseTuple(ts, args, "OO", &dict, &key) {
		return NULL
	}
	testcapi_NULLABLE(&dict)
	testcapi_NULLABLE(&key)
	return testcapi_RETURN_INT(ts, PyDict_Pop(ts, dict, key, nil))
}

func testcapi_dict_popstring(ts *ThreadState, self Value, args *TupleObject) Value {
	var dict Value
	var key cstring
	var key_size int
	if !PyArg_ParseTuple(ts, args, "Oz#", &dict, &key, &key_size) {
		return NULL
	}
	testcapi_NULLABLE(&dict)
	result := testcapi_UNINITIALIZED_PTR
	name, ok := testcapi_name(ts, key)
	if !ok {
		return NULL
	}
	res := PyDict_PopString(ts, dict, name, &result)
	if res < 0 {
		testcapi_assert(result.IsNULL())
		return NULL
	}
	if res == 0 {
		testcapi_assert(result.IsNULL())
		result = Py_None
	} else {
		testcapi_assert(!result.IsNULL())
	}
	// Py_BuildValue("iN", res, result)
	return PyTuple_Pack(PyLong_FromLong(int64(res)), result)
}

func testcapi_dict_popstring_null(ts *ThreadState, self Value, args *TupleObject) Value {
	var dict Value
	var key cstring
	var key_size int
	if !PyArg_ParseTuple(ts, args, "Oz#", &dict, &key, &key_size) {
		return NULL
	}
	testcapi_NULLABLE(&dict)
	name, ok := testcapi_name(ts, key)
	if !ok {
		return NULL
	}
	return testcapi_RETURN_INT(ts, PyDict_PopString(ts, dict, name, nil))
}

func testcapi_test_dict_inner(ts *ThreadState, self Value, count int) int {
	pos := 0
	iterations := 0
	var i int
	dict := PyDict_New()
	var v, k Value

	if dict.IsNULL() {
		return -1
	}

	for i = 0; i < count; i++ {
		v = PyLong_FromLong(int64(i))
		if v.IsNULL() {
			goto error
		}
		if PyDict_SetItem(ts, dict, v, v) < 0 {
			goto error
		}
	}

	k, v = testcapi_UNINITIALIZED_PTR, testcapi_UNINITIALIZED_PTR
	for PyDict_Next(dict, &pos, &k, &v) {
		var o Value
		iterations++

		testcapi_assert(!Is(k, testcapi_UNINITIALIZED_PTR))
		testcapi_assert(!Is(v, testcapi_UNINITIALIZED_PTR))
		i = int(PyLong_AsLong(ts, v)) + 1
		o = PyLong_FromLong(int64(i))
		if o.IsNULL() {
			goto error
		}
		if PyDict_SetItem(ts, dict, k, o) < 0 {
			goto error
		}
		k, v = testcapi_UNINITIALIZED_PTR, testcapi_UNINITIALIZED_PTR
	}
	testcapi_assert(Is(k, testcapi_UNINITIALIZED_PTR))
	testcapi_assert(Is(v, testcapi_UNINITIALIZED_PTR))

	if iterations != count {
		PyErr_SetString(ts, PyExc_AssertionError, "test_dict_iteration: dict iteration went wrong ")
		return -1
	} else {
		return 0
	}
error:
	return -1
}

func testcapi_test_dict_iteration(ts *ThreadState, self Value) Value {
	var i int

	for i = 0; i < 200; i++ {
		if testcapi_test_dict_inner(ts, self, i) < 0 {
			return NULL
		}
	}

	return Py_None
}

func testcapi_frozendict_check(ts *ThreadState, self Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return PyLong_FromLong(int64(b2i(PyFrozenDict_Check(obj))))
}

func testcapi_frozendict_checkexact(ts *ThreadState, self Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return PyLong_FromLong(int64(b2i(PyFrozenDict_CheckExact(obj))))
}

func testcapi_anydict_check(ts *ThreadState, self Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return PyLong_FromLong(int64(b2i(PyAnyDict_Check(obj))))
}

func testcapi_anydict_checkexact(ts *ThreadState, self Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return PyLong_FromLong(int64(b2i(PyAnyDict_CheckExact(obj))))
}

func testcapi_frozendict_new(ts *ThreadState, self Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return PyFrozenDict_New(ts, obj)
}

var testcapi_dict_methods = []PyMethodDef{
	{MlName: "dict_containsstring", MlMeth: methVarargs(testcapi_dict_containsstring), MlFlags: METH_VARARGS},
	{MlName: "dict_getitemref", MlMeth: methVarargs(testcapi_dict_getitemref), MlFlags: METH_VARARGS},
	{MlName: "dict_getitemstringref", MlMeth: methVarargs(testcapi_dict_getitemstringref), MlFlags: METH_VARARGS},
	{MlName: "dict_setdefault", MlMeth: methVarargs(testcapi_dict_setdefault), MlFlags: METH_VARARGS},
	{MlName: "dict_setdefaultref", MlMeth: methVarargs(testcapi_dict_setdefaultref), MlFlags: METH_VARARGS},
	{MlName: "dict_pop", MlMeth: methVarargs(testcapi_dict_pop), MlFlags: METH_VARARGS},
	{MlName: "dict_pop_null", MlMeth: methVarargs(testcapi_dict_pop_null), MlFlags: METH_VARARGS},
	{MlName: "dict_popstring", MlMeth: methVarargs(testcapi_dict_popstring), MlFlags: METH_VARARGS},
	{MlName: "dict_popstring_null", MlMeth: methVarargs(testcapi_dict_popstring_null), MlFlags: METH_VARARGS},
	{MlName: "test_dict_iteration", MlMeth: methNoargs(testcapi_test_dict_iteration), MlFlags: METH_NOARGS},
	{MlName: "frozendict_check", MlMeth: methO(testcapi_frozendict_check), MlFlags: METH_O},
	{MlName: "frozendict_checkexact", MlMeth: methO(testcapi_frozendict_checkexact), MlFlags: METH_O},
	{MlName: "anydict_check", MlMeth: methO(testcapi_anydict_check), MlFlags: METH_O},
	{MlName: "anydict_checkexact", MlMeth: methO(testcapi_anydict_checkexact), MlFlags: METH_O},
	{MlName: "frozendict_new", MlMeth: methO(testcapi_frozendict_new), MlFlags: METH_O},
}
