//go:build testcapi

// Translates Modules/_testlimitedcapi/run.c of CPython 3.15.3.

package vm

func testlimitedcapi_run_compilestring(ts *ThreadState, module Value, args *TupleObject) Value {
	var str, filename string
	var start int
	if !PyArg_ParseTuple(ts, args, "yyi", &str, &filename, &start) {
		return NULL
	}

	// Py_CompileString: the file name is in the encoding of the file system.
	filename_obj := PyUnicode_DecodeFSDefault(ts, filename)
	if filename_obj.IsNULL() {
		return NULL
	}
	return Py_CompileStringObject(ts, []byte(str), filename_obj, start, nil, -1)
}

var testlimitedcapi_run_methods = []PyMethodDef{
	{MlName: "run_compilestring", MlMeth: methVarargs(testlimitedcapi_run_compilestring), MlFlags: METH_VARARGS},
}

func init() { testlimitedcapi_module.add(testlimitedcapi_run_methods, nil) }
