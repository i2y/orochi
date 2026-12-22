//go:build testcapi

// Translates Modules/_testlimitedcapi/eval.c of CPython 3.15.3.

package vm

func testlimitedcapi_eval_get_func_name(ts *ThreadState, module, arg Value) Value {
	return PyUnicode_FromString(PyEval_GetFuncName(arg))
}

func testlimitedcapi_eval_get_func_desc(ts *ThreadState, module, arg Value) Value {
	return PyUnicode_FromString(PyEval_GetFuncDesc(arg))
}

// testlimitedcapi_dictOrNULL returns the Value of d, or NULL for nil.
func testlimitedcapi_dictOrNULL(d *DictObject) Value {
	if d == nil {
		return NULL
	}
	return d.value()
}

func testlimitedcapi_eval_getlocals(ts *ThreadState, module Value) Value {
	return PyEval_GetLocals(ts)
}

func testlimitedcapi_eval_getglobals(ts *ThreadState, module Value) Value {
	return testlimitedcapi_dictOrNULL(PyEval_GetGlobals(ts))
}

func testlimitedcapi_eval_getbuiltins(ts *ThreadState, module Value) Value {
	return PyEval_GetBuiltins(ts)
}

func testlimitedcapi_eval_getframe(ts *ThreadState, module Value) Value {
	frame := PyEval_GetFrame(ts)
	if frame == nil {
		return NULL
	}
	return objectValue(&frame.Object)
}

func testlimitedcapi_eval_getframe_builtins(ts *ThreadState, module Value) Value {
	return PyEval_GetFrameBuiltins(ts)
}

func testlimitedcapi_eval_getframe_globals(ts *ThreadState, module Value) Value {
	return PyEval_GetFrameGlobals(ts)
}

func testlimitedcapi_eval_getframe_locals(ts *ThreadState, module Value) Value {
	return PyEval_GetFrameLocals(ts)
}

func testlimitedcapi_eval_get_recursion_limit(ts *ThreadState, module Value) Value {
	limit := Py_GetRecursionLimit(ts)
	return PyLong_FromLong(int64(limit))
}

func testlimitedcapi_eval_set_recursion_limit(ts *ThreadState, module Value, args *TupleObject) Value {
	var limit int
	if !PyArg_ParseTuple(ts, args, "i", &limit) {
		return NULL
	}
	Py_SetRecursionLimit(ts, limit)
	return Py_None
}

var testlimitedcapi_eval_methods = []PyMethodDef{
	{MlName: "eval_get_func_name", MlMeth: methO(testlimitedcapi_eval_get_func_name), MlFlags: METH_O},
	{MlName: "eval_get_func_desc", MlMeth: methO(testlimitedcapi_eval_get_func_desc), MlFlags: METH_O},
	{MlName: "eval_getlocals", MlMeth: methNoargs(testlimitedcapi_eval_getlocals), MlFlags: METH_NOARGS},
	{MlName: "eval_getglobals", MlMeth: methNoargs(testlimitedcapi_eval_getglobals), MlFlags: METH_NOARGS},
	{MlName: "eval_getbuiltins", MlMeth: methNoargs(testlimitedcapi_eval_getbuiltins), MlFlags: METH_NOARGS},
	{MlName: "eval_getframe", MlMeth: methNoargs(testlimitedcapi_eval_getframe), MlFlags: METH_NOARGS},
	{MlName: "eval_getframe_builtins", MlMeth: methNoargs(testlimitedcapi_eval_getframe_builtins), MlFlags: METH_NOARGS},
	{MlName: "eval_getframe_globals", MlMeth: methNoargs(testlimitedcapi_eval_getframe_globals), MlFlags: METH_NOARGS},
	{MlName: "eval_getframe_locals", MlMeth: methNoargs(testlimitedcapi_eval_getframe_locals), MlFlags: METH_NOARGS},
	{MlName: "eval_get_recursion_limit", MlMeth: methNoargs(testlimitedcapi_eval_get_recursion_limit), MlFlags: METH_NOARGS},
	{MlName: "eval_set_recursion_limit", MlMeth: methVarargs(testlimitedcapi_eval_set_recursion_limit), MlFlags: METH_VARARGS},
}

func init() { testlimitedcapi_module.add(testlimitedcapi_eval_methods, nil) }
