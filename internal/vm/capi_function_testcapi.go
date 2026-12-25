//go:build testcapi

// Translates Modules/_testcapi/function.c of CPython 3.15.3: the tests of
// the C API of functions.
//
// orochi: function_get_module_macro is function_get_module without the check
// of the type: a function's module is the same field.

package vm

func testcapi_function_get_module_macro(ts *ThreadState, self Value, fn Value) Value {
	return asFunction(fn).funcModule.value() // PyFunction_GET_MODULE
}

// testcapi_function_get returns the METH_O function name, which returns what
// get returns: None for NULL without an exception when none is set.
func testcapi_function_get(name string, get func(ts *ThreadState, op Value) Value, none bool) PyMethodDef {
	return PyMethodDef{MlName: name, MlFlags: METH_O,
		MlMeth: methO(func(ts *ThreadState, self Value, fn Value) Value {
			value := get(ts, fn)
			if value.IsNULL() && none && PyErr_Occurred(ts) == nil {
				return Py_None // This can happen when it is set to `None`
			}
			return value
		})}
}

// testcapi_function_set returns the METH_VARARGS function name, which calls
// set with its two arguments.
func testcapi_function_set(name string, set func(ts *ThreadState, op, value Value) int) PyMethodDef {
	return PyMethodDef{MlName: name, MlFlags: METH_VARARGS,
		MlMeth: methVarargs(func(ts *ThreadState, self Value, args *TupleObject) Value {
			var fn, value Value
			if !PyArg_ParseTuple(ts, args, "OO", &fn, &value) {
				return NULL
			}
			if set(ts, fn, value) == -1 {
				return NULL
			}
			return Py_None
		})}
}

func init() {
	testcapi_module.add([]PyMethodDef{
		testcapi_function_get("function_get_code", PyFunction_GetCode, false),
		testcapi_function_get("function_get_globals", PyFunction_GetGlobals, false),
		testcapi_function_get("function_get_module", PyFunction_GetModule, false),
		{MlName: "function_get_module_macro", MlMeth: methO(testcapi_function_get_module_macro), MlFlags: METH_O},
		testcapi_function_get("function_get_defaults", PyFunction_GetDefaults, true),
		testcapi_function_set("function_set_defaults", PyFunction_SetDefaults),
		testcapi_function_get("function_get_kw_defaults", PyFunction_GetKwDefaults, true),
		testcapi_function_set("function_set_kw_defaults", PyFunction_SetKwDefaults),
		testcapi_function_get("function_get_closure", PyFunction_GetClosure, true),
		testcapi_function_set("function_set_closure", PyFunction_SetClosure),
		testcapi_function_get("function_get_annotations", PyFunction_GetAnnotations, false),
	}, nil)
}
