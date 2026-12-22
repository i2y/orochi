//go:build testcapi

// Translates Modules/_testlimitedcapi/sys.c of CPython 3.15.3.
//
// orochi: how this differs from CPython:
//   - The functions that orochi has as _PySys_GetRequiredAttr and so on, for
//     names that its callers know, are PySys_GetAttr and so on here: they
//     check that a name is UTF-8.
//   - PySys_GetXOptions, of the legacy embedding API, is translated here with
//     its get_xoptions.

package vm

// testlimitedcapi_PySys_GetObject is PySys_GetObject, which writes the exception
// of a name that is not UTF-8 as unraisable.
func testlimitedcapi_PySys_GetObject(ts *ThreadState, name cstring) Value {
	exc := PyErr_GetRaisedException(ts)
	s, ok := testcapi_utf8(ts, name)
	value := NULL
	if ok {
		value = PySys_GetObject(ts, s)
	}
	/* XXX Suppress a new exception if it was raised and restore
	 * the old one. */
	if PyErr_Occurred(ts) != nil {
		PyErr_FormatUnraisable(ts, "Exception ignored in PySys_GetObject()")
	}
	PyErr_SetRaisedException(ts, exc)
	return value
}

func PySys_GetXOptions(ts *ThreadState) Value {
	var xoptions Value
	if _PySys_GetOptionalAttrString(ts, "_xoptions", &xoptions) < 0 {
		return NULL
	}
	if xoptions.IsNULL() || !PyDict_Check(xoptions) {
		xoptions = PyDict_New()
		if PySys_SetObject(ts, "_xoptions", xoptions) != 0 {
			return NULL
		}
	}
	return xoptions
}

func testlimitedcapi_sys_getattr(ts *ThreadState, module, arg Value) Value {
	testcapi_NULLABLE(&arg)
	return _PySys_GetRequiredAttr(ts, arg)
}

func testlimitedcapi_sys_getattrstring(ts *ThreadState, module, arg Value) Value {
	var cname cstring
	var size int
	if !PyArg_Parse(ts, arg, "z#", &cname, &size) {
		return NULL
	}
	name, ok := testcapi_utf8(ts, cname)
	if !ok {
		return NULL
	}
	return _PySys_GetRequiredAttrString(ts, name)
}

func testlimitedcapi_sys_getoptionalattr(ts *ThreadState, module, arg Value) Value {
	value := testcapi_UNINITIALIZED_PTR
	testcapi_NULLABLE(&arg)
	switch _PySys_GetOptionalAttr(ts, arg, &value) {
	case -1:
		testcapi_assert(value.IsNULL())
		testcapi_assert(PyErr_Occurred(ts) != nil)
		return NULL
	case 0:
		testcapi_assert(value.IsNULL())
		return typeValue(PyExc_AttributeError)
	case 1:
		return value
	default:
		panic("orochi: PySys_GetOptionalAttr() returned invalid code")
	}
}

func testlimitedcapi_sys_getoptionalattrstring(ts *ThreadState, module, arg Value) Value {
	value := testcapi_UNINITIALIZED_PTR
	var cname cstring
	var size int
	if !PyArg_Parse(ts, arg, "z#", &cname, &size) {
		return NULL
	}
	name, ok := testcapi_utf8(ts, cname)
	if !ok {
		return NULL
	}
	switch _PySys_GetOptionalAttrString(ts, name, &value) {
	case -1:
		testcapi_assert(value.IsNULL())
		testcapi_assert(PyErr_Occurred(ts) != nil)
		return NULL
	case 0:
		testcapi_assert(value.IsNULL())
		return typeValue(PyExc_AttributeError)
	case 1:
		return value
	default:
		panic("orochi: PySys_GetOptionalAttr() returned invalid code")
	}
}

func testlimitedcapi_sys_getobject(ts *ThreadState, module, arg Value) Value {
	var cname cstring
	var size int
	if !PyArg_Parse(ts, arg, "z#", &cname, &size) {
		return NULL
	}
	result := testlimitedcapi_PySys_GetObject(ts, cname)
	if result.IsNULL() {
		return typeValue(PyExc_AttributeError)
	}
	return result
}

func testlimitedcapi_sys_setobject(ts *ThreadState, module Value, args *TupleObject) Value {
	var cname cstring
	var size int
	var value Value
	if !PyArg_ParseTuple(ts, args, "z#O", &cname, &size, &value) {
		return NULL
	}
	testcapi_NULLABLE(&value)
	name, ok := testcapi_utf8(ts, cname)
	if !ok {
		return NULL
	}
	return testcapi_RETURN_INT(ts, PySys_SetObject(ts, name, value))
}

func testlimitedcapi_sys_getxoptions(ts *ThreadState, module Value) Value {
	return PySys_GetXOptions(ts)
}

var testlimitedcapi_sys_methods = []PyMethodDef{
	{MlName: "sys_getattr", MlMeth: methO(testlimitedcapi_sys_getattr), MlFlags: METH_O},
	{MlName: "sys_getattrstring", MlMeth: methO(testlimitedcapi_sys_getattrstring), MlFlags: METH_O},
	{MlName: "sys_getoptionalattr", MlMeth: methO(testlimitedcapi_sys_getoptionalattr), MlFlags: METH_O},
	{MlName: "sys_getoptionalattrstring", MlMeth: methO(testlimitedcapi_sys_getoptionalattrstring), MlFlags: METH_O},
	{MlName: "sys_getobject", MlMeth: methO(testlimitedcapi_sys_getobject), MlFlags: METH_O},
	{MlName: "sys_setobject", MlMeth: methVarargs(testlimitedcapi_sys_setobject), MlFlags: METH_VARARGS},
	{MlName: "sys_getxoptions", MlMeth: methNoargs(testlimitedcapi_sys_getxoptions), MlFlags: METH_NOARGS},
}

func init() { testlimitedcapi_module.add(testlimitedcapi_sys_methods, nil) }
