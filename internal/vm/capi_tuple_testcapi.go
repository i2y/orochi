//go:build testcapi

// Translates Modules/_testcapi/tuple.c of CPython 3.15.3.
//
// orochi: PyTuple_SetItem and _PyTuple_Resize change any tuple, where C
// refuses one that something else refers to.

package vm

func init() {
	testcapi_module.add(testcapi_tuple_methods, nil)
}

func testcapi_tuple_get_size(ts *ThreadState, module Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return testcapi_RETURN_SIZE(ts, PyTuple_GET_SIZE(asTuple(obj)))
}

func testcapi_tuple_get_item(ts *ThreadState, module Value, args *TupleObject) Value {
	var obj Value
	var i int
	if !PyArg_ParseTuple(ts, args, "On", &obj, &i) {
		return NULL
	}
	testcapi_NULLABLE(&obj)
	return PyTuple_GET_ITEM(asTuple(obj), i)
}

func testcapi_tuple_copy(ts *ThreadState, tuple Value) Value {
	size := PyTuple_GET_SIZE(asTuple(tuple))
	newtuple := testcapi_PyTuple_New(ts, size)
	if newtuple.IsNULL() {
		return NULL
	}
	for n := 0; n < size; n++ {
		PyTuple_SET_ITEM(asTuple(newtuple), n, PyTuple_GET_ITEM(asTuple(tuple), n))
	}
	return newtuple
}

func testcapi_tuple_set_item(ts *ThreadState, module Value, args *TupleObject) Value {
	var obj, value, newtuple Value
	var i int
	if !PyArg_ParseTuple(ts, args, "OnO", &obj, &i, &value) {
		return NULL
	}
	testcapi_NULLABLE(&value)
	if PyTuple_CheckExact(obj) {
		newtuple = testcapi_tuple_copy(ts, obj)
		if newtuple.IsNULL() {
			return NULL
		}

		PyTuple_SET_ITEM(asTuple(newtuple), i, value)
		return newtuple
	} else {
		testcapi_NULLABLE(&obj)

		PyTuple_SET_ITEM(asTuple(obj), i, value)
		return obj
	}
}

func testcapi__tuple_resize(ts *ThreadState, module Value, args *TupleObject) Value {
	var tup Value
	var newsize int
	new := 1
	if !PyArg_ParseTuple(ts, args, "On|p", &tup, &newsize, &new) {
		return NULL
	}
	if new != 0 {
		tup = testcapi_tuple_copy(ts, tup)
		if tup.IsNULL() {
			return NULL
		}
	} else {
		testcapi_NULLABLE(&tup)
	}
	r := _PyTuple_Resize(ts, &tup, newsize)
	if r == -1 {
		testcapi_assert(tup.IsNULL())
		return NULL
	}
	return tup
}

func testcapi__check_tuple_item_is_NULL(ts *ThreadState, module Value, args *TupleObject) Value {
	var obj Value
	var i int
	if !PyArg_ParseTuple(ts, args, "On", &obj, &i) {
		return NULL
	}
	return PyLong_FromLong(int64(b2i(PyTuple_GET_ITEM(asTuple(obj), i).IsNULL())))
}

// testcapi_PyTuple_FromArray is C's PyTuple_FromArray. orochi: the size is
// an argument beside src, as the tests pass sizes that src does not have.
func testcapi_PyTuple_FromArray(ts *ThreadState, src []Value, n int) Value {
	if n == 0 {
		return tuple_get_empty().value()
	}

	tuple := tuple_alloc(ts, n)
	if tuple == nil {
		return NULL
	}
	copy(tuple.ObItem, src[:n])
	return tuple.value()
}

func testcapi_tuple_fromarray(ts *ThreadState, module Value, args *TupleObject) Value {
	var src Value
	size := testcapi_UNINITIALIZED_SIZE
	if !PyArg_ParseTuple(ts, args, "O|n", &src, &size) {
		return NULL
	}
	if !Is(src, Py_None) && !PyTuple_Check(src) {
		PyErr_SetString(ts, PyExc_TypeError, "expect a tuple")
		return NULL
	}

	var items []Value
	if !Is(src, Py_None) {
		items = asTuple(src).ObItem
		if size == testcapi_UNINITIALIZED_SIZE {
			size = PyTuple_GET_SIZE(asTuple(src))
		}
	} else {
		items = nil
	}
	return testcapi_PyTuple_FromArray(ts, items, size)
}

var testcapi_tuple_methods = []PyMethodDef{
	{MlName: "tuple_get_size", MlMeth: methO(testcapi_tuple_get_size), MlFlags: METH_O},
	{MlName: "tuple_get_item", MlMeth: methVarargs(testcapi_tuple_get_item), MlFlags: METH_VARARGS},
	{MlName: "tuple_set_item", MlMeth: methVarargs(testcapi_tuple_set_item), MlFlags: METH_VARARGS},
	{MlName: "_tuple_resize", MlMeth: methVarargs(testcapi__tuple_resize), MlFlags: METH_VARARGS},
	{MlName: "_check_tuple_item_is_NULL", MlMeth: methVarargs(testcapi__check_tuple_item_is_NULL), MlFlags: METH_VARARGS},
	{MlName: "tuple_fromarray", MlMeth: methVarargs(testcapi_tuple_fromarray), MlFlags: METH_VARARGS},
}
