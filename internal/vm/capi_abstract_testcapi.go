//go:build testcapi

// Translates Modules/_testcapi/abstract.c of CPython 3.15.3.
//
// orochi: a name that is a C string becomes a Go string with testcapi_name.
// A Go string cannot be NULL: null_error raises the SystemError of
// PyMapping_GetOptionalItemString for it here.

package vm

func init() {
	testcapi_module.add(testcapi_abstract_methods, nil)
}

// testcapi_PyObject_HasAttrStringWithError is
// PyObject_HasAttrStringWithError of Objects/object.c.
func testcapi_PyObject_HasAttrStringWithError(ts *ThreadState, obj Value, name string) int {
	var res Value
	return PyObject_GetOptionalAttrString(ts, obj, name, &res)
}

func testcapi_object_getoptionalattr(ts *ThreadState, self Value, args *TupleObject) Value {
	var obj, attr_name Value
	value := testcapi_UNINITIALIZED_PTR
	if !PyArg_ParseTuple(ts, args, "OO", &obj, &attr_name) {
		return NULL
	}
	testcapi_NULLABLE(&obj)
	testcapi_NULLABLE(&attr_name)

	switch PyObject_GetOptionalAttr(ts, obj, attr_name, &value) {
	case -1:
		testcapi_assert(value.IsNULL())
		return NULL
	case 0:
		testcapi_assert(value.IsNULL())
		return typeValue(PyExc_AttributeError)
	case 1:
		return value
	default:
		Py_FatalError("PyObject_GetOptionalAttr() returned invalid code")
		panic("unreachable")
	}
}

func testcapi_object_getoptionalattrstring(ts *ThreadState, self Value, args *TupleObject) Value {
	var obj Value
	value := testcapi_UNINITIALIZED_PTR
	var attr_name cstring
	var size int
	if !PyArg_ParseTuple(ts, args, "Oz#", &obj, &attr_name, &size) {
		return NULL
	}
	testcapi_NULLABLE(&obj)

	name, ok := testcapi_name(ts, attr_name)
	if !ok {
		return NULL
	}
	switch PyObject_GetOptionalAttrString(ts, obj, name, &value) {
	case -1:
		testcapi_assert(value.IsNULL())
		return NULL
	case 0:
		testcapi_assert(value.IsNULL())
		return typeValue(PyExc_AttributeError)
	case 1:
		return value
	default:
		Py_FatalError("PyObject_GetOptionalAttrString() returned invalid code")
		panic("unreachable")
	}
}

func testcapi_object_hasattrwitherror(ts *ThreadState, self Value, args *TupleObject) Value {
	var obj, attr_name Value
	if !PyArg_ParseTuple(ts, args, "OO", &obj, &attr_name) {
		return NULL
	}
	testcapi_NULLABLE(&obj)
	testcapi_NULLABLE(&attr_name)
	return testcapi_RETURN_INT(ts, PyObject_HasAttrWithError(ts, obj, attr_name))
}

func testcapi_object_hasattrstringwitherror(ts *ThreadState, self Value, args *TupleObject) Value {
	var obj Value
	var attr_name cstring
	var size int
	if !PyArg_ParseTuple(ts, args, "Oz#", &obj, &attr_name, &size) {
		return NULL
	}
	testcapi_NULLABLE(&obj)
	name, ok := testcapi_name(ts, attr_name)
	if !ok {
		return NULL
	}
	return testcapi_RETURN_INT(ts, testcapi_PyObject_HasAttrStringWithError(ts, obj, name))
}

func testcapi_mapping_getoptionalitemstring(ts *ThreadState, self Value, args *TupleObject) Value {
	var obj Value
	value := testcapi_UNINITIALIZED_PTR
	var attr_name cstring
	var size int
	if !PyArg_ParseTuple(ts, args, "Oz#", &obj, &attr_name, &size) {
		return NULL
	}
	testcapi_NULLABLE(&obj)

	if attr_name.isNULL() {
		return null_error(ts) // PyMapping_GetOptionalItemString
	}
	name, ok := testcapi_name(ts, attr_name)
	if !ok {
		return NULL
	}
	switch PyMapping_GetOptionalItemString(ts, obj, name, &value) {
	case -1:
		testcapi_assert(value.IsNULL())
		return NULL
	case 0:
		testcapi_assert(value.IsNULL())
		return typeValue(PyExc_KeyError)
	case 1:
		return value
	default:
		Py_FatalError("PyMapping_GetOptionalItemString() returned invalid code")
		panic("unreachable")
	}
}

func testcapi_mapping_getoptionalitem(ts *ThreadState, self Value, args *TupleObject) Value {
	var obj, attr_name Value
	value := testcapi_UNINITIALIZED_PTR
	if !PyArg_ParseTuple(ts, args, "OO", &obj, &attr_name) {
		return NULL
	}
	testcapi_NULLABLE(&obj)
	testcapi_NULLABLE(&attr_name)

	switch PyMapping_GetOptionalItem(ts, obj, attr_name, &value) {
	case -1:
		testcapi_assert(value.IsNULL())
		return NULL
	case 0:
		testcapi_assert(value.IsNULL())
		return typeValue(PyExc_KeyError)
	case 1:
		return value
	default:
		Py_FatalError("PyMapping_GetOptionalItem() returned invalid code")
		panic("unreachable")
	}
}

func testcapi_pyiter_next(ts *ThreadState, self Value, iter Value) Value {
	item := PyIter_Next(ts, iter)
	if item.IsNULL() && PyErr_Occurred(ts) == nil {
		return Py_None
	}
	return item
}

func testcapi_pyiter_nextitem(ts *ThreadState, self Value, iter Value) Value {
	var item Value
	rc := PyIter_NextItem(ts, iter, &item)
	if rc < 0 {
		testcapi_assert(PyErr_Occurred(ts) != nil)
		testcapi_assert(item.IsNULL())
		return NULL
	}
	testcapi_assert(PyErr_Occurred(ts) == nil)
	if item.IsNULL() {
		return Py_None
	}
	return item
}

func testcapi_sequence_fast_get_size(ts *ThreadState, self Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return PyLong_FromSsize_t(len(PySequence_Fast_ITEMS(obj)))
}

func testcapi_sequence_fast_get_item(ts *ThreadState, self Value, args *TupleObject) Value {
	var obj Value
	var index int
	if !PyArg_ParseTuple(ts, args, "On", &obj, &index) {
		return NULL
	}
	testcapi_NULLABLE(&obj)
	return PySequence_Fast_ITEMS(obj)[index]
}

func testcapi_object_setattr_null_exc(ts *ThreadState, self Value, args *TupleObject) Value {
	var obj, name, exc Value
	if !PyArg_ParseTuple(ts, args, "OOO", &obj, &name, &exc) {
		return NULL
	}

	PyErr_SetObject(ts, Py_TYPE(exc), exc)
	if PyObject_SetAttr(ts, obj, name, NULL) < 0 {
		return NULL
	}
	testcapi_assert(PyErr_Occurred(ts) != nil)
	return NULL
}

func testcapi_object_setattrstring_null_exc(ts *ThreadState, self Value, args *TupleObject) Value {
	var obj, exc Value
	var name cstring
	var size int
	if !PyArg_ParseTuple(ts, args, "Oz#O", &obj, &name, &size, &exc) {
		return NULL
	}

	PyErr_SetObject(ts, Py_TYPE(exc), exc)
	// The name, which may be undecodable, is not looked at.
	if PyObject_SetAttrString(ts, obj, testcapi_cstr(name), NULL) < 0 {
		return NULL
	}
	testcapi_assert(PyErr_Occurred(ts) != nil)
	return NULL
}

var testcapi_abstract_methods = []PyMethodDef{
	{MlName: "object_getoptionalattr", MlMeth: methVarargs(testcapi_object_getoptionalattr), MlFlags: METH_VARARGS},
	{MlName: "object_getoptionalattrstring", MlMeth: methVarargs(testcapi_object_getoptionalattrstring), MlFlags: METH_VARARGS},
	{MlName: "object_hasattrwitherror", MlMeth: methVarargs(testcapi_object_hasattrwitherror), MlFlags: METH_VARARGS},
	{MlName: "object_hasattrstringwitherror", MlMeth: methVarargs(testcapi_object_hasattrstringwitherror), MlFlags: METH_VARARGS},
	{MlName: "mapping_getoptionalitem", MlMeth: methVarargs(testcapi_mapping_getoptionalitem), MlFlags: METH_VARARGS},
	{MlName: "mapping_getoptionalitemstring", MlMeth: methVarargs(testcapi_mapping_getoptionalitemstring), MlFlags: METH_VARARGS},
	{MlName: "PyIter_Next", MlMeth: methO(testcapi_pyiter_next), MlFlags: METH_O},
	{MlName: "PyIter_NextItem", MlMeth: methO(testcapi_pyiter_nextitem), MlFlags: METH_O},
	{MlName: "sequence_fast_get_size", MlMeth: methO(testcapi_sequence_fast_get_size), MlFlags: METH_O},
	{MlName: "sequence_fast_get_item", MlMeth: methVarargs(testcapi_sequence_fast_get_item), MlFlags: METH_VARARGS},
	{MlName: "object_setattr_null_exc", MlMeth: methVarargs(testcapi_object_setattr_null_exc), MlFlags: METH_VARARGS},
	{MlName: "object_setattrstring_null_exc", MlMeth: methVarargs(testcapi_object_setattrstring_null_exc), MlFlags: METH_VARARGS},
}
