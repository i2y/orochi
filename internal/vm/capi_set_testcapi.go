//go:build testcapi

// Translates Modules/_testcapi/set.c of CPython 3.15.3.

package vm

func init() {
	testcapi_module.add(testcapi_set_methods, nil)
}

func testcapi_set_get_size(ts *ThreadState, self Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return testcapi_RETURN_SIZE(ts, PySet_GET_SIZE(obj))
}

var testcapi_set_methods = []PyMethodDef{
	{MlName: "set_get_size", MlMeth: methO(testcapi_set_get_size), MlFlags: METH_O},
}
