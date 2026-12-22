//go:build testcapi

// Translates Modules/_testlimitedcapi/object.c of CPython 3.15.3.
//
// orochi: Py_GetConstant has no caller in orochi: it is here.

package vm

func init() {
	testlimitedcapi_module.add(testlimitedcapi_object_methods, nil)
}

// The constants of Include/object.h.
const (
	Py_CONSTANT_NONE            = 0
	Py_CONSTANT_FALSE           = 1
	Py_CONSTANT_TRUE            = 2
	Py_CONSTANT_ELLIPSIS        = 3
	Py_CONSTANT_NOT_IMPLEMENTED = 4
	Py_CONSTANT_ZERO            = 5
	Py_CONSTANT_ONE             = 6
	Py_CONSTANT_EMPTY_STR       = 7
	Py_CONSTANT_EMPTY_BYTES     = 8
	Py_CONSTANT_EMPTY_TUPLE     = 9
)

// testlimitedcapi_Py_GetConstant is Py_GetConstant of Objects/object.c.
func testlimitedcapi_Py_GetConstant(ts *ThreadState, constant_id uint32) Value {
	constants := [...]Value{
		Py_CONSTANT_NONE:            Py_None,
		Py_CONSTANT_FALSE:           Py_False,
		Py_CONSTANT_TRUE:            Py_True,
		Py_CONSTANT_ELLIPSIS:        Py_Ellipsis,
		Py_CONSTANT_NOT_IMPLEMENTED: Py_NotImplemented,
		Py_CONSTANT_ZERO:            MakeInt(0),
		Py_CONSTANT_ONE:             MakeInt(1),
		Py_CONSTANT_EMPTY_STR:       unicode_empty.value(),
		Py_CONSTANT_EMPTY_BYTES:     bytes_get_empty(),
		Py_CONSTANT_EMPTY_TUPLE:     tuple_get_empty().value(),
	}
	if constant_id < uint32(len(constants)) {
		return constants[constant_id]
	} else {
		PyErr_BadInternalCall(ts)
		return NULL
	}
}

// testlimitedcapi_Py_GetConstantBorrowed is Py_GetConstantBorrowed of
// Objects/object.c.
func testlimitedcapi_Py_GetConstantBorrowed(ts *ThreadState, constant_id uint32) Value {
	return testlimitedcapi_Py_GetConstant(ts, constant_id)
}

/* Test Py_GetConstant() */
func testlimitedcapi_get_constant(ts *ThreadState, module Value, args *TupleObject) Value {
	var constant_id int
	if !PyArg_ParseTuple(ts, args, "i", &constant_id) {
		return NULL
	}

	obj := testlimitedcapi_Py_GetConstant(ts, uint32(constant_id))
	if obj.IsNULL() {
		testcapi_assert(PyErr_Occurred(ts) != nil)
		return NULL
	}
	return obj
}

/* Test Py_GetConstantBorrowed() */
func testlimitedcapi_get_constant_borrowed(ts *ThreadState, module Value, args *TupleObject) Value {
	var constant_id int
	if !PyArg_ParseTuple(ts, args, "i", &constant_id) {
		return NULL
	}

	obj := testlimitedcapi_Py_GetConstantBorrowed(ts, uint32(constant_id))
	if obj.IsNULL() {
		testcapi_assert(PyErr_Occurred(ts) != nil)
		return NULL
	}
	return obj
}

/* Test constants */
func testlimitedcapi_test_constants(ts *ThreadState, module Value) Value {
	// Test that implementation of constants in the limited C API:
	// check that the C code compiles.
	//
	// Test also that constants and Py_GetConstant() return the same
	// objects.
	testcapi_assert(Is(Py_None, testlimitedcapi_Py_GetConstant(ts, Py_CONSTANT_NONE)))
	testcapi_assert(Is(Py_False, testlimitedcapi_Py_GetConstant(ts, Py_CONSTANT_FALSE)))
	testcapi_assert(Is(Py_True, testlimitedcapi_Py_GetConstant(ts, Py_CONSTANT_TRUE)))
	testcapi_assert(Is(Py_Ellipsis, testlimitedcapi_Py_GetConstant(ts, Py_CONSTANT_ELLIPSIS)))
	testcapi_assert(Is(Py_NotImplemented, testlimitedcapi_Py_GetConstant(ts, Py_CONSTANT_NOT_IMPLEMENTED)))
	// Other constants are tested in test_capi.test_object
	return Py_None
}

var testlimitedcapi_object_methods = []PyMethodDef{
	{MlName: "get_constant", MlMeth: methVarargs(testlimitedcapi_get_constant), MlFlags: METH_VARARGS},
	{MlName: "get_constant_borrowed", MlMeth: methVarargs(testlimitedcapi_get_constant_borrowed), MlFlags: METH_VARARGS},
	{MlName: "test_constants", MlMeth: methNoargs(testlimitedcapi_test_constants), MlFlags: METH_NOARGS},
}
