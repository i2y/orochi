//go:build testcapi

// Translates Modules/_testlimitedcapi/import.c of CPython 3.15.3.
//
// orochi: how this differs from CPython:
//   - The names are decoded here, as orochi's functions take Go strings (see
//     testcapi_utf8).
//   - A pathname that is the empty string is NULL for the functions of
//     import.go.

package vm

/* Test PyImport_GetMagicNumber() */
func testlimitedcapi_pyimport_getmagicnumber(ts *ThreadState, module Value) Value {
	return PyLong_FromLong(PyImport_GetMagicNumber())
}

/* Test PyImport_GetMagicTag() */
func testlimitedcapi_pyimport_getmagictag(ts *ThreadState, module Value) Value {
	return PyUnicode_FromString(PyImport_GetMagicTag())
}

/* Test PyImport_GetModuleDict() */
func testlimitedcapi_pyimport_getmoduledict(ts *ThreadState, module Value) Value {
	return testlimitedcapi_dictOrNULL(PyImport_GetModuleDict(ts))
}

/* Test PyImport_GetModule() */
func testlimitedcapi_pyimport_getmodule(ts *ThreadState, module, arg Value) Value {
	testcapi_assert(PyErr_Occurred(ts) == nil)
	testcapi_NULLABLE(&arg)
	mod := PyImport_GetModule(ts, arg)
	if mod.IsNULL() && PyErr_Occurred(ts) == nil {
		return typeValue(PyExc_KeyError)
	}
	return mod
}

/* Test PyImport_AddModuleObject() */
func testlimitedcapi_pyimport_addmoduleobject(ts *ThreadState, module, arg Value) Value {
	testcapi_NULLABLE(&arg)
	return PyImport_AddModuleObject(ts, arg)
}

/* Test PyImport_AddModule() */
func testlimitedcapi_pyimport_addmodule(ts *ThreadState, module Value, args *TupleObject) Value {
	var cname cstring
	var size int
	if !PyArg_ParseTuple(ts, args, "z#", &cname, &size) {
		return NULL
	}

	name, ok := testcapi_utf8(ts, cname)
	if !ok {
		return NULL
	}
	return PyImport_AddModule(ts, name)
}

/* Test PyImport_AddModuleRef() */
func testlimitedcapi_pyimport_addmoduleref(ts *ThreadState, module Value, args *TupleObject) Value {
	var cname cstring
	var size int
	if !PyArg_ParseTuple(ts, args, "z#", &cname, &size) {
		return NULL
	}

	name, ok := testcapi_utf8(ts, cname)
	if !ok {
		return NULL
	}
	return PyImport_AddModuleRef(ts, name)
}

/* Test PyImport_Import() */
func testlimitedcapi_pyimport_import(ts *ThreadState, module, arg Value) Value {
	testcapi_NULLABLE(&arg)
	return PyImport_Import(ts, arg)
}

/* Test PyImport_ImportModule() */
func testlimitedcapi_pyimport_importmodule(ts *ThreadState, module Value, args *TupleObject) Value {
	var cname cstring
	var size int
	if !PyArg_ParseTuple(ts, args, "z#", &cname, &size) {
		return NULL
	}

	name, ok := testcapi_utf8(ts, cname)
	if !ok {
		return NULL
	}
	return PyImport_ImportModule(ts, name)
}

/* Test PyImport_ImportModuleNoBlock() */
func testlimitedcapi_pyimport_importmodulenoblock(ts *ThreadState, module Value, args *TupleObject) Value {
	var cname cstring
	var size int
	if !PyArg_ParseTuple(ts, args, "z#", &cname, &size) {
		return NULL
	}

	name, ok := testcapi_utf8(ts, cname)
	if !ok {
		return NULL
	}
	return PyImport_ImportModuleNoBlock(ts, name)
}

/* Test PyImport_ImportModuleEx() */
func testlimitedcapi_pyimport_importmoduleex(ts *ThreadState, module Value, args *TupleObject) Value {
	var cname cstring
	var size int
	var globals, locals, fromlist Value
	if !PyArg_ParseTuple(ts, args, "z#OOO", &cname, &size, &globals, &locals, &fromlist) {
		return NULL
	}
	testcapi_NULLABLE(&globals)
	testcapi_NULLABLE(&locals)
	testcapi_NULLABLE(&fromlist)

	name, ok := testcapi_utf8(ts, cname)
	if !ok {
		return NULL
	}
	// PyImport_ImportModuleEx(name, globals, locals, fromlist)
	return PyImport_ImportModuleLevel(ts, name, globals, locals, fromlist, 0)
}

/* Test PyImport_ImportModuleLevel() */
func testlimitedcapi_pyimport_importmodulelevel(ts *ThreadState, module Value, args *TupleObject) Value {
	var cname cstring
	var size int
	var globals, locals, fromlist Value
	var level int
	if !PyArg_ParseTuple(ts, args, "z#OOOi", &cname, &size, &globals, &locals, &fromlist, &level) {
		return NULL
	}
	testcapi_NULLABLE(&globals)
	testcapi_NULLABLE(&locals)
	testcapi_NULLABLE(&fromlist)

	name, ok := testcapi_utf8(ts, cname)
	if !ok {
		return NULL
	}
	return PyImport_ImportModuleLevel(ts, name, globals, locals, fromlist, level)
}

/* Test PyImport_ImportModuleLevelObject() */
func testlimitedcapi_pyimport_importmodulelevelobject(ts *ThreadState, module Value, args *TupleObject) Value {
	var name, globals, locals, fromlist Value
	var level int
	if !PyArg_ParseTuple(ts, args, "OOOOi", &name, &globals, &locals, &fromlist, &level) {
		return NULL
	}
	testcapi_NULLABLE(&name)
	testcapi_NULLABLE(&globals)
	testcapi_NULLABLE(&locals)
	testcapi_NULLABLE(&fromlist)

	return PyImport_ImportModuleLevelObject(ts, name, globals, locals, fromlist, level)
}

/* Test PyImport_ImportFrozenModule() */
func testlimitedcapi_pyimport_importfrozenmodule(ts *ThreadState, module Value, args *TupleObject) Value {
	var cname cstring
	var size int
	if !PyArg_ParseTuple(ts, args, "z#", &cname, &size) {
		return NULL
	}

	name, ok := testcapi_utf8(ts, cname)
	if !ok {
		return NULL
	}
	return testcapi_RETURN_INT(ts, PyImport_ImportFrozenModule(ts, name))
}

/* Test PyImport_ImportFrozenModuleObject() */
func testlimitedcapi_pyimport_importfrozenmoduleobject(ts *ThreadState, module, arg Value) Value {
	testcapi_NULLABLE(&arg)
	return testcapi_RETURN_INT(ts, PyImport_ImportFrozenModuleObject(ts, arg))
}

// testlimitedcapi_pathname returns the C string pathname as import.go takes it.
func testlimitedcapi_pathname(pathname cstring) string {
	if pathname.isNULL() {
		return ""
	}
	return testcapi_cstr(pathname)
}

/* Test PyImport_ExecCodeModule() */
func testlimitedcapi_pyimport_executecodemodule(ts *ThreadState, module Value, args *TupleObject) Value {
	var cname cstring
	var size int
	var code Value
	if !PyArg_ParseTuple(ts, args, "z#O", &cname, &size, &code) {
		return NULL
	}
	testcapi_NULLABLE(&code)

	name, ok := testcapi_utf8(ts, cname)
	if !ok {
		return NULL
	}
	return PyImport_ExecCodeModule(ts, name, code)
}

/* Test PyImport_ExecCodeModuleEx() */
func testlimitedcapi_pyimport_executecodemoduleex(ts *ThreadState, module Value, args *TupleObject) Value {
	var cname cstring
	var size int
	var code Value
	var pathname cstring
	if !PyArg_ParseTuple(ts, args, "z#Oz#", &cname, &size, &code, &pathname, &size) {
		return NULL
	}
	testcapi_NULLABLE(&code)

	name, ok := testcapi_utf8(ts, cname)
	if !ok {
		return NULL
	}
	return PyImport_ExecCodeModuleEx(ts, name, code, testlimitedcapi_pathname(pathname))
}

/* Test PyImport_ExecCodeModuleWithPathnames() */
func testlimitedcapi_pyimport_executecodemodulewithpathnames(ts *ThreadState, module Value, args *TupleObject) Value {
	var cname cstring
	var size int
	var code Value
	var pathname, cpathname cstring
	if !PyArg_ParseTuple(ts, args, "z#Oz#z#", &cname, &size, &code, &pathname, &size, &cpathname, &size) {
		return NULL
	}
	testcapi_NULLABLE(&code)

	name, ok := testcapi_utf8(ts, cname)
	if !ok {
		return NULL
	}
	return PyImport_ExecCodeModuleWithPathnames(ts, name, code,
		testlimitedcapi_pathname(pathname), testlimitedcapi_pathname(cpathname))
}

/* Test PyImport_ExecCodeModuleObject() */
func testlimitedcapi_pyimport_executecodemoduleobject(ts *ThreadState, module Value, args *TupleObject) Value {
	var name, code, pathname, cpathname Value
	if !PyArg_ParseTuple(ts, args, "OOOO", &name, &code, &pathname, &cpathname) {
		return NULL
	}
	testcapi_NULLABLE(&name)
	testcapi_NULLABLE(&code)
	testcapi_NULLABLE(&pathname)
	testcapi_NULLABLE(&cpathname)

	return PyImport_ExecCodeModuleObject(ts, name, code, pathname, cpathname)
}

var testlimitedcapi_import_methods = []PyMethodDef{
	{MlName: "PyImport_GetMagicNumber", MlMeth: methNoargs(testlimitedcapi_pyimport_getmagicnumber), MlFlags: METH_NOARGS},
	{MlName: "PyImport_GetMagicTag", MlMeth: methNoargs(testlimitedcapi_pyimport_getmagictag), MlFlags: METH_NOARGS},
	{MlName: "PyImport_GetModuleDict", MlMeth: methNoargs(testlimitedcapi_pyimport_getmoduledict), MlFlags: METH_NOARGS},
	{MlName: "PyImport_GetModule", MlMeth: methO(testlimitedcapi_pyimport_getmodule), MlFlags: METH_O},
	{MlName: "PyImport_AddModuleObject", MlMeth: methO(testlimitedcapi_pyimport_addmoduleobject), MlFlags: METH_O},
	{MlName: "PyImport_AddModule", MlMeth: methVarargs(testlimitedcapi_pyimport_addmodule), MlFlags: METH_VARARGS},
	{MlName: "PyImport_AddModuleRef", MlMeth: methVarargs(testlimitedcapi_pyimport_addmoduleref), MlFlags: METH_VARARGS},
	{MlName: "PyImport_Import", MlMeth: methO(testlimitedcapi_pyimport_import), MlFlags: METH_O},
	{MlName: "PyImport_ImportModule", MlMeth: methVarargs(testlimitedcapi_pyimport_importmodule), MlFlags: METH_VARARGS},
	{MlName: "PyImport_ImportModuleNoBlock", MlMeth: methVarargs(testlimitedcapi_pyimport_importmodulenoblock), MlFlags: METH_VARARGS},
	{MlName: "PyImport_ImportModuleEx", MlMeth: methVarargs(testlimitedcapi_pyimport_importmoduleex), MlFlags: METH_VARARGS},
	{MlName: "PyImport_ImportModuleLevel", MlMeth: methVarargs(testlimitedcapi_pyimport_importmodulelevel), MlFlags: METH_VARARGS},
	{MlName: "PyImport_ImportModuleLevelObject", MlMeth: methVarargs(testlimitedcapi_pyimport_importmodulelevelobject), MlFlags: METH_VARARGS},
	{MlName: "PyImport_ImportFrozenModule", MlMeth: methVarargs(testlimitedcapi_pyimport_importfrozenmodule), MlFlags: METH_VARARGS},
	{MlName: "PyImport_ImportFrozenModuleObject", MlMeth: methO(testlimitedcapi_pyimport_importfrozenmoduleobject), MlFlags: METH_O},
	{MlName: "PyImport_ExecCodeModule", MlMeth: methVarargs(testlimitedcapi_pyimport_executecodemodule), MlFlags: METH_VARARGS},
	{MlName: "PyImport_ExecCodeModuleEx", MlMeth: methVarargs(testlimitedcapi_pyimport_executecodemoduleex), MlFlags: METH_VARARGS},
	{MlName: "PyImport_ExecCodeModuleWithPathnames", MlMeth: methVarargs(testlimitedcapi_pyimport_executecodemodulewithpathnames), MlFlags: METH_VARARGS},
	{MlName: "PyImport_ExecCodeModuleObject", MlMeth: methVarargs(testlimitedcapi_pyimport_executecodemoduleobject), MlFlags: METH_VARARGS},
}

func init() { testlimitedcapi_module.add(testlimitedcapi_import_methods, nil) }
