//go:build testcapi

// Translates Modules/_testcapi/hash.c of CPython 3.15.3.
//
// orochi: PyLong_AsVoidPtr of Objects/longobject.c gives a number, as the
// address need not be that of an object.

package vm

func init() {
	testcapi_module.add(testcapi_hash_methods, nil)
}

func testcapi_hash_getfuncdef(ts *ThreadState, module Value) Value {
	// bind PyHash_GetFuncDef()
	def := PyHash_GetFuncDef()

	types := PyImport_ImportModule(ts, "types")
	if types.IsNULL() {
		return NULL
	}

	result := PyObject_CallMethodNoArgs(ts, types, PyUnicode_FromString("SimpleNamespace"))
	if result.IsNULL() {
		return NULL
	}

	// ignore PyHash_FuncDef.hash

	value := PyUnicode_FromString(def.name)
	res := PyObject_SetAttrString(ts, result, "name", value)
	if res < 0 {
		return NULL
	}

	value = PyLong_FromLong(int64(def.hash_bits))
	res = PyObject_SetAttrString(ts, result, "hash_bits", value)
	if res < 0 {
		return NULL
	}

	value = PyLong_FromLong(int64(def.seed_bits))
	res = PyObject_SetAttrString(ts, result, "seed_bits", value)
	if res < 0 {
		return NULL
	}

	return result
}

func testcapi_long_from_hash(hash Py_hash_t) Value {
	return PyLong_FromLongLong(int64(hash))
}

// testcapi_PyLong_AsVoidPtr is PyLong_AsVoidPtr of Objects/longobject.c.
func testcapi_PyLong_AsVoidPtr(ts *ThreadState, vv Value) uintptr {
	var x int64

	if PyLong_Check(vv) && _PyLong_IsNegative(vv) {
		x = PyLong_AsLongLong(ts, vv)
	} else {
		x = int64(PyLong_AsUnsignedLongLong(ts, vv))
	}

	if x == -1 && PyErr_Occurred(ts) != nil {
		return 0
	}
	return uintptr(x)
}

func testcapi_hash_pointer(ts *ThreadState, module Value, arg Value) Value {
	ptr := testcapi_PyLong_AsVoidPtr(ts, arg)
	if ptr == 0 && PyErr_Occurred(ts) != nil {
		return NULL
	}

	hash := hashPointerBits(ptr)
	return testcapi_long_from_hash(hash)
}

func testcapi_hash_buffer(ts *ThreadState, module Value, args *TupleObject) Value {
	var ptr string
	var len int
	if !PyArg_ParseTuple(ts, args, "y#", &ptr, &len) {
		return NULL
	}

	hash := Py_HashBuffer(&_Py_HashSecret, ptr)
	return testcapi_long_from_hash(hash)
}

func testcapi_object_generichash(ts *ThreadState, module Value, arg Value) Value {
	testcapi_NULLABLE(&arg)
	hash := PyObject_GenericHash(ts, arg)
	return testcapi_long_from_hash(hash)
}

var testcapi_hash_methods = []PyMethodDef{
	{MlName: "hash_getfuncdef", MlMeth: methNoargs(testcapi_hash_getfuncdef), MlFlags: METH_NOARGS},
	{MlName: "hash_pointer", MlMeth: methO(testcapi_hash_pointer), MlFlags: METH_O},
	{MlName: "hash_buffer", MlMeth: methVarargs(testcapi_hash_buffer), MlFlags: METH_VARARGS},
	{MlName: "object_generichash", MlMeth: methO(testcapi_object_generichash), MlFlags: METH_O},
}
