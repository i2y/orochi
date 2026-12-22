//go:build testcapi

// Translates Modules/_testlimitedcapi/build.c of CPython 3.15.3.
//
// orochi: Go has no assert, so _Py_GetBuiltWithAssert is 0, as in a release
// build of CPython.

package vm

/* Test Py_GetVersion() */
func testlimitedcapi_py_getversion(ts *ThreadState, module Value) Value {
	return PyUnicode_FromString(Py_GetVersion())
}

/* Test Py_GetPlatform() */
func testlimitedcapi_py_getplatform(ts *ThreadState, module Value) Value {
	return PyUnicode_FromString(Py_GetPlatform())
}

/* Test Py_GetCopyright() */
func testlimitedcapi_py_getcopyright(ts *ThreadState, module Value) Value {
	return PyUnicode_FromString(Py_GetCopyright())
}

/* Test Py_GetCompiler() */
func testlimitedcapi_py_getcompiler(ts *ThreadState, module Value) Value {
	return PyUnicode_FromString(Py_GetCompiler())
}

/* Test Py_GetBuildInfo() */
func testlimitedcapi_py_getbuildinfo(ts *ThreadState, module Value) Value {
	return PyUnicode_FromString(Py_GetBuildInfo())
}

/* Test _Py_GetBuiltWithAssert() */
func testlimitedcapi__py_getbuiltwithassert(ts *ThreadState, module Value) Value {
	return PyLong_FromLong(0)
}

var testlimitedcapi_build_methods = []PyMethodDef{
	{MlName: "py_getversion", MlMeth: methNoargs(testlimitedcapi_py_getversion), MlFlags: METH_NOARGS},
	{MlName: "py_getplatform", MlMeth: methNoargs(testlimitedcapi_py_getplatform), MlFlags: METH_NOARGS},
	{MlName: "py_getcopyright", MlMeth: methNoargs(testlimitedcapi_py_getcopyright), MlFlags: METH_NOARGS},
	{MlName: "py_getcompiler", MlMeth: methNoargs(testlimitedcapi_py_getcompiler), MlFlags: METH_NOARGS},
	{MlName: "py_getbuildinfo", MlMeth: methNoargs(testlimitedcapi_py_getbuildinfo), MlFlags: METH_NOARGS},
	{MlName: "_py_getbuiltwithassert", MlMeth: methNoargs(testlimitedcapi__py_getbuiltwithassert), MlFlags: METH_NOARGS},
}

func init() { testlimitedcapi_module.add(testlimitedcapi_build_methods, nil) }
