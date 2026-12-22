//go:build testcapi

// Translates Modules/_testcapi/weakref.c of CPython 3.15.3.

package vm

func testcapi_pyweakref_getref(ts *ThreadState, module, arg Value) Value {
	testcapi_NULLABLE(&arg)
	obj := testcapi_UNINITIALIZED_PTR
	rc := PyWeakref_GetRef(ts, arg, &obj)
	if rc == -1 && PyErr_Occurred(ts) != nil {
		testcapi_assert(obj.IsNULL())
		return NULL
	}
	if obj.IsNULL() {
		return PyLong_FromLong(int64(rc))
	} else {
		testcapi_assert(!Is(obj, testcapi_UNINITIALIZED_PTR))
		return PyTuple_Pack(PyLong_FromLong(int64(rc)), obj)
	}
}

func testcapi_pyweakref_isdead(ts *ThreadState, module, arg Value) Value {
	testcapi_NULLABLE(&arg)
	rc := PyWeakref_IsDead(ts, arg)
	if rc == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyLong_FromLong(int64(rc))
}

var testcapi_weakref_methods = []PyMethodDef{
	{MlName: "pyweakref_getref", MlMeth: methO(testcapi_pyweakref_getref), MlFlags: METH_O},
	{MlName: "pyweakref_isdead", MlMeth: methO(testcapi_pyweakref_isdead), MlFlags: METH_O},
}

func init() { testcapi_module.add(testcapi_weakref_methods, nil) }
