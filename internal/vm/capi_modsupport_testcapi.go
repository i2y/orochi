//go:build testcapi

// Translates Modules/_testcapi/modsupport.c of CPython 3.15.3.

package vm

func testcapi_pyabiinfo_check(ts *ThreadState, module Value, args *TupleObject) Value {
	var modname cstring
	var maj, min, flags, buildver, abiver uint64

	if !PyArg_ParseTuple(ts, args, "zkkkkk",
		&modname, &maj, &min, &flags, &buildver, &abiver) {
		return NULL
	}
	info := PyABIInfo{
		abiinfo_major_version: uint8(maj),
		abiinfo_minor_version: uint8(min),
		flags:                 uint16(flags),
		build_version:         uint32(buildver),
		abi_version:           uint32(abiver)}
	if PyABIInfo_Check(ts, &info, modname) < 0 {
		return NULL
	}
	return Py_None
}

func testcapi_pyarg_parsearray(ts *ThreadState, self Value, args []Value) Value {
	var a, b int
	c := 0
	if !PyArg_ParseArray(ts, args, "ii|i", &a, &b, &c) {
		return NULL
	}
	return PyTuple_Pack(PyLong_FromLong(int64(a)), PyLong_FromLong(int64(b)), PyLong_FromLong(int64(c)))
}

func testcapi_pyarg_parsearrayandkeywords(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	var a, b int
	c := 0
	kwlist := []string{"a", "b", "c"}
	if !PyArg_ParseArrayAndKeywords(ts, args, nargs, kwnames,
		"ii|i", kwlist,
		&a, &b, &c) {
		return NULL
	}
	return PyTuple_Pack(PyLong_FromLong(int64(a)), PyLong_FromLong(int64(b)), PyLong_FromLong(int64(c)))
}

// testcapi_init_modsupport is _PyTestCapi_Init_Modsupport.
func testcapi_init_modsupport(ts *ThreadState, m Value) int {
	for _, c := range []struct {
		name  string
		value int64
	}{
		{"PyABIInfo_STABLE", PyABIInfo_STABLE},
		{"PyABIInfo_INTERNAL", PyABIInfo_INTERNAL},
		{"PyABIInfo_GIL", PyABIInfo_GIL},
		{"PyABIInfo_FREETHREADED", PyABIInfo_FREETHREADED},
		{"PyABIInfo_FREETHREADING_AGNOSTIC", PyABIInfo_FREETHREADING_AGNOSTIC},
	} {
		if PyModule_AddIntConstant(ts, m, c.name, c.value) < 0 {
			return -1
		}
	}
	return 0
}

var testcapi_modsupport_methods = []PyMethodDef{
	{MlName: "pyabiinfo_check", MlMeth: methVarargs(testcapi_pyabiinfo_check), MlFlags: METH_VARARGS},
	{MlName: "pyarg_parsearray", MlMeth: methFastcall(testcapi_pyarg_parsearray), MlFlags: METH_FASTCALL},
	{MlName: "pyarg_parsearrayandkeywords", MlMeth: methFastcallKw(testcapi_pyarg_parsearrayandkeywords), MlFlags: METH_FASTCALL | METH_KEYWORDS},
}

func init() { testcapi_module.add(testcapi_modsupport_methods, testcapi_init_modsupport) }
