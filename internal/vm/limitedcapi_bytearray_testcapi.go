//go:build testcapi

// Translates Modules/_testlimitedcapi/bytearray.c of CPython 3.15.3.

package vm

/* Test PyByteArray_Check() */
func testlimitedcapi_bytearray_check(ts *ThreadState, module, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return PyLong_FromLong(int64(b2i(PyByteArray_Check(obj))))
}

/* Test PyByteArray_CheckExact() */
func testlimitedcapi_bytearray_checkexact(ts *ThreadState, module, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return PyLong_FromLong(int64(b2i(PyByteArray_CheckExact(obj))))
}

/* Test PyByteArray_FromStringAndSize() */
func testlimitedcapi_bytearray_fromstringandsize(ts *ThreadState, module Value, args *TupleObject) Value {
	var s cstring
	var bsize int
	size := -100

	if !PyArg_ParseTuple(ts, args, "z#|n", &s, &bsize, &size) {
		return NULL
	}

	if size == -100 {
		size = bsize
	}
	var bytes []byte // NULL
	if !s.isNULL() {
		bytes = []byte(s.s + "\x00")
	}
	return PyByteArray_FromStringAndSize(ts, bytes, size)
}

/* Test PyByteArray_FromObject() */
func testlimitedcapi_bytearray_fromobject(ts *ThreadState, module, arg Value) Value {
	testcapi_NULLABLE(&arg)
	return PyByteArray_FromObject(ts, arg)
}

/* Test PyByteArray_Size() */
func testlimitedcapi_bytearray_size(ts *ThreadState, module, arg Value) Value {
	testcapi_NULLABLE(&arg)
	return testcapi_RETURN_SIZE(ts, PyByteArray_Size(arg))
}

/* Test PyUnicode_AsString() */
func testlimitedcapi_bytearray_asstring(ts *ThreadState, module Value, args *TupleObject) Value {
	var obj Value
	var buflen int

	if !PyArg_ParseTuple(ts, args, "On", &obj, &buflen) {
		return NULL
	}

	testcapi_NULLABLE(&obj)
	s := PyByteArray_AsString(obj)

	// orochi: the slice ends before the trailing NUL, which its memory
	// holds.
	return PyByteArray_FromStringAndSize(ts, s[:len(s)+1], buflen)
}

/* Test PyByteArray_Concat() */
func testlimitedcapi_bytearray_concat(ts *ThreadState, module Value, args *TupleObject) Value {
	var left, right Value

	if !PyArg_ParseTuple(ts, args, "OO", &left, &right) {
		return NULL
	}

	testcapi_NULLABLE(&left)
	testcapi_NULLABLE(&right)
	return PyByteArray_Concat(ts, left, right)
}

/* Test PyByteArray_Resize() */
func testlimitedcapi_bytearray_resize(ts *ThreadState, module Value, args *TupleObject) Value {
	var obj Value
	var size int

	if !PyArg_ParseTuple(ts, args, "On", &obj, &size) {
		return NULL
	}

	testcapi_NULLABLE(&obj)
	return testcapi_RETURN_INT(ts, PyByteArray_Resize(ts, obj, size))
}

var testlimitedcapi_bytearray_methods = []PyMethodDef{
	{MlName: "bytearray_check", MlMeth: methO(testlimitedcapi_bytearray_check), MlFlags: METH_O},
	{MlName: "bytearray_checkexact", MlMeth: methO(testlimitedcapi_bytearray_checkexact), MlFlags: METH_O},
	{MlName: "bytearray_fromstringandsize", MlMeth: methVarargs(testlimitedcapi_bytearray_fromstringandsize), MlFlags: METH_VARARGS},
	{MlName: "bytearray_fromobject", MlMeth: methO(testlimitedcapi_bytearray_fromobject), MlFlags: METH_O},
	{MlName: "bytearray_size", MlMeth: methO(testlimitedcapi_bytearray_size), MlFlags: METH_O},
	{MlName: "bytearray_asstring", MlMeth: methVarargs(testlimitedcapi_bytearray_asstring), MlFlags: METH_VARARGS},
	{MlName: "bytearray_concat", MlMeth: methVarargs(testlimitedcapi_bytearray_concat), MlFlags: METH_VARARGS},
	{MlName: "bytearray_resize", MlMeth: methVarargs(testlimitedcapi_bytearray_resize), MlFlags: METH_VARARGS},
}

func init() { testlimitedcapi_module.add(testlimitedcapi_bytearray_methods, nil) }
