//go:build testcapi

// Translates Modules/_testlimitedcapi/threadstate.c of CPython 3.15.3.

package vm

func testlimitedcapi_threadstate_set_async_exc(ts *ThreadState, module Value, args *TupleObject) Value {
	var id uint64
	var exc Value
	if !PyArg_ParseTuple(ts, args, "kO", &id, &exc) {
		return NULL
	}
	result := PyThreadState_SetAsyncExc(ts, id, exc)
	return PyLong_FromLong(int64(result))
}

var testlimitedcapi_threadstate_methods = []PyMethodDef{
	{MlName: "threadstate_set_async_exc", MlMeth: methVarargs(testlimitedcapi_threadstate_set_async_exc), MlFlags: METH_VARARGS},
}

func init() { testlimitedcapi_module.add(testlimitedcapi_threadstate_methods, nil) }
