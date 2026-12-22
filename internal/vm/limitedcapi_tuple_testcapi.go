//go:build testcapi

// Translates Modules/_testlimitedcapi/tuple.c of CPython 3.15.3.
//
// orochi: PyTuple_Pack takes no size, as Go's variadic arguments have one:
// testlimitedcapi_PyTuple_Pack is C's, and panics where C would read
// arguments that are not there.

package vm

func init() {
	testlimitedcapi_module.add(testlimitedcapi_tuple_methods, nil)
}

func testlimitedcapi_tuple_check(ts *ThreadState, module Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return PyLong_FromLong(int64(b2i(PyTuple_Check(obj))))
}

func testlimitedcapi_tuple_checkexact(ts *ThreadState, module Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return PyLong_FromLong(int64(b2i(PyTuple_CheckExact(obj))))
}

func testlimitedcapi_tuple_new(ts *ThreadState, module Value, len Value) Value {
	return testcapi_PyTuple_New(ts, PyLong_AsSsize_t(ts, len))
}

// testlimitedcapi_PyTuple_Pack is C's PyTuple_Pack.
func testlimitedcapi_PyTuple_Pack(ts *ThreadState, n int, args ...Value) Value {
	if n == 0 {
		return tuple_get_empty().value()
	}

	result := tuple_alloc(ts, n)
	if result == nil {
		return NULL
	}
	for i := 0; i < n; i++ {
		result.ObItem[i] = args[i]
	}
	return result.value()
}

func testlimitedcapi_tuple_pack(ts *ThreadState, module Value, args *TupleObject) Value {
	var arg1, arg2 Value
	var size int

	if !PyArg_ParseTuple(ts, args, "n|OO", &size, &arg1, &arg2) {
		return NULL
	}
	if !arg1.IsNULL() {
		testcapi_NULLABLE(&arg1)
		if !arg2.IsNULL() {
			testcapi_NULLABLE(&arg2)
			return testlimitedcapi_PyTuple_Pack(ts, size, arg1, arg2)
		}
		return testlimitedcapi_PyTuple_Pack(ts, size, arg1)
	}
	return testlimitedcapi_PyTuple_Pack(ts, size)
}

func testlimitedcapi_tuple_size(ts *ThreadState, module Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return testcapi_RETURN_SIZE(ts, PyTuple_Size(ts, obj))
}

func testlimitedcapi_tuple_getitem(ts *ThreadState, module Value, args *TupleObject) Value {
	var obj Value
	var i int
	if !PyArg_ParseTuple(ts, args, "On", &obj, &i) {
		return NULL
	}
	testcapi_NULLABLE(&obj)
	return PyTuple_GetItem(ts, obj, i)
}

func testlimitedcapi_tuple_getslice(ts *ThreadState, module Value, args *TupleObject) Value {
	var obj Value
	var ilow, ihigh int
	if !PyArg_ParseTuple(ts, args, "Onn", &obj, &ilow, &ihigh) {
		return NULL
	}
	testcapi_NULLABLE(&obj)
	return PyTuple_GetSlice(ts, obj, ilow, ihigh)
}

func testlimitedcapi_tuple_setitem(ts *ThreadState, module Value, args *TupleObject) Value {
	var obj, value, newtuple Value
	var i int
	if !PyArg_ParseTuple(ts, args, "OnO", &obj, &i, &value) {
		return NULL
	}
	testcapi_NULLABLE(&value)
	if PyTuple_CheckExact(obj) {
		size := PyTuple_Size(ts, obj)
		newtuple = testcapi_PyTuple_New(ts, size)
		if newtuple.IsNULL() {
			return NULL
		}
		for n := 0; n < size; n++ {
			if PyTuple_SetItem(ts, newtuple, n, PyTuple_GetItem(ts, obj, n)) == -1 {
				return NULL
			}
		}

		if PyTuple_SetItem(ts, newtuple, i, value) == -1 {
			return NULL
		}
		return newtuple
	} else {
		testcapi_NULLABLE(&obj)

		if PyTuple_SetItem(ts, obj, i, value) == -1 {
			return NULL
		}
		return obj
	}
}

var testlimitedcapi_tuple_methods = []PyMethodDef{
	{MlName: "tuple_check", MlMeth: methO(testlimitedcapi_tuple_check), MlFlags: METH_O},
	{MlName: "tuple_checkexact", MlMeth: methO(testlimitedcapi_tuple_checkexact), MlFlags: METH_O},
	{MlName: "tuple_new", MlMeth: methO(testlimitedcapi_tuple_new), MlFlags: METH_O},
	{MlName: "tuple_pack", MlMeth: methVarargs(testlimitedcapi_tuple_pack), MlFlags: METH_VARARGS},
	{MlName: "tuple_size", MlMeth: methO(testlimitedcapi_tuple_size), MlFlags: METH_O},
	{MlName: "tuple_getitem", MlMeth: methVarargs(testlimitedcapi_tuple_getitem), MlFlags: METH_VARARGS},
	{MlName: "tuple_getslice", MlMeth: methVarargs(testlimitedcapi_tuple_getslice), MlFlags: METH_VARARGS},
	{MlName: "tuple_setitem", MlMeth: methVarargs(testlimitedcapi_tuple_setitem), MlFlags: METH_VARARGS},
}
