//go:build testcapi

// Translates Modules/_testcapi/immortal.c of CPython 3.15.3.
//
// orochi: objects have no reference counts. _Py_IsImmortal (sysmodule.go)
// tells the objects that CPython makes immortal; so verify_immortality does
// not drop references, and _PyLong_IsSmallInt, a bit of CPython's small
// ints, is the same test.

package vm

func init() {
	testcapi_module.add(testcapi_immortal_methods, nil)
}

func testcapi_test_immortal_builtins(ts *ThreadState, self Value) Value {
	objects := []Value{Py_True, Py_False, Py_None, Py_Ellipsis}
	for _, object := range objects {
		testcapi_assert(_Py_IsImmortal(object))
	}
	return Py_None
}

func testcapi_test_immortal_small_ints(ts *ThreadState, self Value) Value {
	for i := -5; i <= 1024; i++ {
		obj := PyLong_FromLong(int64(i))
		testcapi_assert(_Py_IsImmortal(obj))
	}
	for i := 1025; i <= 1030; i++ {
		obj := PyLong_FromLong(int64(i))
		has_int_immortal_bit := _Py_IsImmortal(obj)
		testcapi_assert(!has_int_immortal_bit)
	}
	return Py_None
}

func testcapi_is_immortal(ts *ThreadState, self Value, op Value) Value {
	return PyBool_FromLong(_Py_IsImmortal(op))
}

var testcapi_immortal_methods = []PyMethodDef{
	{MlName: "test_immortal_builtins", MlMeth: methNoargs(testcapi_test_immortal_builtins), MlFlags: METH_NOARGS},
	{MlName: "test_immortal_small_ints", MlMeth: methNoargs(testcapi_test_immortal_small_ints), MlFlags: METH_NOARGS},
	{MlName: "is_immortal", MlMeth: methO(testcapi_is_immortal), MlFlags: METH_O},
}
