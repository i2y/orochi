//go:build testcapi

// Translates Modules/_testlimitedcapi/set.c of CPython 3.15.3.
//
// orochi: PySet_Add fills any frozenset, where C fills only one that
// nothing else refers to.

package vm

func init() {
	testlimitedcapi_module.add(testlimitedcapi_set_methods, nil)
}

func testlimitedcapi_set_check(ts *ThreadState, self Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return testcapi_RETURN_INT(ts, b2i(PySet_Check(obj)))
}

func testlimitedcapi_set_checkexact(ts *ThreadState, self Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return testcapi_RETURN_INT(ts, b2i(PySet_CheckExact(obj)))
}

func testlimitedcapi_frozenset_check(ts *ThreadState, self Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return testcapi_RETURN_INT(ts, b2i(PyFrozenSet_Check(obj)))
}

func testlimitedcapi_frozenset_checkexact(ts *ThreadState, self Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return testcapi_RETURN_INT(ts, b2i(PyFrozenSet_CheckExact(obj)))
}

func testlimitedcapi_anyset_check(ts *ThreadState, self Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return testcapi_RETURN_INT(ts, b2i(PyAnySet_Check(obj)))
}

func testlimitedcapi_anyset_checkexact(ts *ThreadState, self Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return testcapi_RETURN_INT(ts, b2i(PyAnySet_CheckExact(obj)))
}

func testlimitedcapi_set_new(ts *ThreadState, self Value, args *TupleObject) Value {
	var iterable Value
	if !PyArg_ParseTuple(ts, args, "|O", &iterable) {
		return NULL
	}
	return PySet_New(ts, iterable)
}

func testlimitedcapi_frozenset_new(ts *ThreadState, self Value, args *TupleObject) Value {
	var iterable Value
	if !PyArg_ParseTuple(ts, args, "|O", &iterable) {
		return NULL
	}
	return PyFrozenSet_New(ts, iterable)
}

func testlimitedcapi_set_size(ts *ThreadState, self Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return testcapi_RETURN_SIZE(ts, PySet_Size(ts, obj))
}

func testlimitedcapi_set_contains(ts *ThreadState, self Value, args *TupleObject) Value {
	var obj, item Value
	if !PyArg_ParseTuple(ts, args, "OO", &obj, &item) {
		return NULL
	}
	testcapi_NULLABLE(&obj)
	testcapi_NULLABLE(&item)
	return testcapi_RETURN_INT(ts, PySet_Contains(ts, obj, item))
}

func testlimitedcapi_set_add(ts *ThreadState, self Value, args *TupleObject) Value {
	var obj, item Value
	if !PyArg_ParseTuple(ts, args, "OO", &obj, &item) {
		return NULL
	}
	testcapi_NULLABLE(&obj)
	testcapi_NULLABLE(&item)
	return testcapi_RETURN_INT(ts, PySet_Add(ts, obj, item))
}

func testlimitedcapi_set_discard(ts *ThreadState, self Value, args *TupleObject) Value {
	var obj, item Value
	if !PyArg_ParseTuple(ts, args, "OO", &obj, &item) {
		return NULL
	}
	testcapi_NULLABLE(&obj)
	testcapi_NULLABLE(&item)
	return testcapi_RETURN_INT(ts, PySet_Discard(ts, obj, item))
}

func testlimitedcapi_set_pop(ts *ThreadState, self Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return PySet_Pop(ts, obj)
}

func testlimitedcapi_set_clear(ts *ThreadState, self Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return testcapi_RETURN_INT(ts, PySet_Clear(ts, obj))
}

func testlimitedcapi_test_frozenset_add_in_capi(ts *ThreadState, self Value) Value {
	// Test that `frozenset` can be used with `PySet_Add`,
	// when frozenset is just created in CAPI.
	var contains int
	fs := PyFrozenSet_New(ts, NULL)
	if fs.IsNULL() {
		return NULL
	}
	num := PyLong_FromLong(1)
	if num.IsNULL() {
		goto error
	}
	if PySet_Add(ts, fs, num) < 0 {
		goto error
	}
	contains = PySet_Contains(ts, fs, num)
	if contains < 0 {
		goto error
	} else if contains == 0 {
		goto unexpected
	}
	return Py_None

unexpected:
	PyErr_SetString(ts, PyExc_ValueError, "set does not contain expected value")
error:
	return NULL
}

func testlimitedcapi_raiseTestError(ts *ThreadState, test_name, msg string) Value {
	PyErr_Format(ts, PyExc_AssertionError, "%s: %s", test_name, msg)
	return NULL
}

func testlimitedcapi_test_frozenset_add_in_capi_tracking_immutable(ts *ThreadState, self Value) Value {
	// Test: GC tracking - frozenset with only immutable items should not be tracked
	frozenset := PyFrozenSet_New(ts, NULL)
	if frozenset.IsNULL() {
		return NULL
	}
	if PySet_Add(ts, frozenset, Py_True) < 0 {
		return NULL
	}
	if PyObject_GC_IsTracked(frozenset) != 0 {
		return testlimitedcapi_raiseTestError(ts, "test_frozenset_add_in_capi_tracking_immutable", "frozenset with only bool should not be GC tracked")
	}
	return Py_None
}

func testlimitedcapi_test_frozenset_add_in_capi_tracking(ts *ThreadState, self Value) Value {
	// Test: GC tracking - frozenset with tracked object should be tracked
	frozenset := PyFrozenSet_New(ts, NULL)
	if frozenset.IsNULL() {
		return NULL
	}

	tracked_obj := PyErr_NewException(ts, "_testlimitedcapi.py_set_add", NULL, nil)
	if tracked_obj.IsNULL() {
		goto error
	}
	if PyObject_GC_IsTracked(tracked_obj) == 0 {
		return testlimitedcapi_raiseTestError(ts, "test_frozenset_add_in_capi_tracking", "test object should be tracked")
	}
	if PySet_Add(ts, frozenset, tracked_obj) < 0 {
		goto error
	}
	if PyObject_GC_IsTracked(frozenset) == 0 {
		return testlimitedcapi_raiseTestError(ts, "test_frozenset_add_in_capi_tracking", "frozenset with with GC tracked object should be tracked")
	}
	return Py_None

error:
	return NULL
}

func testlimitedcapi_test_set_contains_does_not_convert_unhashable_key(ts *ThreadState, self Value) Value {
	// See https://docs.python.org/3/c-api/set.html#c.PySet_Contains
	outer_set := PySet_New(ts, NULL)

	needle := PySet_New(ts, NULL)
	if needle.IsNULL() {
		return NULL
	}

	num := PyLong_FromLong(42)
	if num.IsNULL() {
		return NULL
	}

	if PySet_Add(ts, needle, num) < 0 {
		return NULL
	}

	result := PySet_Contains(ts, outer_set, needle)

	if result < 0 {
		if PyErr_ExceptionMatches(ts, PyExc_TypeError) {
			PyErr_Clear(ts)
			return Py_None
		}
		return NULL
	}

	PyErr_SetString(ts, PyExc_AssertionError, "PySet_Contains should have raised TypeError for unhashable key")
	return NULL
}

var testlimitedcapi_set_methods = []PyMethodDef{
	{MlName: "set_check", MlMeth: methO(testlimitedcapi_set_check), MlFlags: METH_O},
	{MlName: "set_checkexact", MlMeth: methO(testlimitedcapi_set_checkexact), MlFlags: METH_O},
	{MlName: "frozenset_check", MlMeth: methO(testlimitedcapi_frozenset_check), MlFlags: METH_O},
	{MlName: "frozenset_checkexact", MlMeth: methO(testlimitedcapi_frozenset_checkexact), MlFlags: METH_O},
	{MlName: "anyset_check", MlMeth: methO(testlimitedcapi_anyset_check), MlFlags: METH_O},
	{MlName: "anyset_checkexact", MlMeth: methO(testlimitedcapi_anyset_checkexact), MlFlags: METH_O},
	{MlName: "set_new", MlMeth: methVarargs(testlimitedcapi_set_new), MlFlags: METH_VARARGS},
	{MlName: "frozenset_new", MlMeth: methVarargs(testlimitedcapi_frozenset_new), MlFlags: METH_VARARGS},
	{MlName: "set_size", MlMeth: methO(testlimitedcapi_set_size), MlFlags: METH_O},
	{MlName: "set_contains", MlMeth: methVarargs(testlimitedcapi_set_contains), MlFlags: METH_VARARGS},
	{MlName: "set_add", MlMeth: methVarargs(testlimitedcapi_set_add), MlFlags: METH_VARARGS},
	{MlName: "set_discard", MlMeth: methVarargs(testlimitedcapi_set_discard), MlFlags: METH_VARARGS},
	{MlName: "set_pop", MlMeth: methO(testlimitedcapi_set_pop), MlFlags: METH_O},
	{MlName: "set_clear", MlMeth: methO(testlimitedcapi_set_clear), MlFlags: METH_O},
	{MlName: "test_frozenset_add_in_capi", MlMeth: methNoargs(testlimitedcapi_test_frozenset_add_in_capi), MlFlags: METH_NOARGS},
	{MlName: "test_frozenset_add_in_capi_tracking", MlMeth: methNoargs(testlimitedcapi_test_frozenset_add_in_capi_tracking), MlFlags: METH_NOARGS},
	{MlName: "test_frozenset_add_in_capi_tracking_immutable", MlMeth: methNoargs(testlimitedcapi_test_frozenset_add_in_capi_tracking_immutable), MlFlags: METH_NOARGS},
	{MlName: "test_set_contains_does_not_convert_unhashable_key", MlMeth: methNoargs(testlimitedcapi_test_set_contains_does_not_convert_unhashable_key), MlFlags: METH_NOARGS},
}
