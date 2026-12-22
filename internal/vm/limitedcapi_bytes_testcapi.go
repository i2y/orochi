//go:build testcapi

// Translates Modules/_testlimitedcapi/bytes.c of CPython 3.15.3.
//
// orochi: PyBytes_FromStringAndSize takes a Go string, which has no NULL and no
// negative size, so testlimitedcapi_PyBytes_FromStringAndSize is C's function,
// over the functions into which orochi splits it.

package vm

// testlimitedcapi_PyBytes_FromStringAndSize is PyBytes_FromStringAndSize.
func testlimitedcapi_PyBytes_FromStringAndSize(ts *ThreadState, str cstring, size int) Value {
	if size < 0 || str.isNULL() {
		return PyBytes_FromStringAndSizeNULL(ts, size)
	}
	return PyBytes_FromStringAndSize(testcapi_chars(str.s, size))
}

/* Test PyBytes_Check() */
func testlimitedcapi_bytes_check(ts *ThreadState, module, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return PyLong_FromLong(int64(b2i(PyBytes_Check(obj))))
}

/* Test PyBytes_CheckExact() */
func testlimitedcapi_bytes_checkexact(ts *ThreadState, module, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return PyLong_FromLong(int64(b2i(PyBytes_CheckExact(obj))))
}

/* Test PyBytes_FromStringAndSize() */
func testlimitedcapi_bytes_fromstringandsize(ts *ThreadState, module Value, args *TupleObject) Value {
	var s cstring
	var bsize int
	size := -100

	if !PyArg_ParseTuple(ts, args, "z#|n", &s, &bsize, &size) {
		return NULL
	}

	if size == -100 {
		size = bsize
	}
	return testlimitedcapi_PyBytes_FromStringAndSize(ts, s, size)
}

/* Test PyBytes_FromString() */
func testlimitedcapi_bytes_fromstring(ts *ThreadState, module, arg Value) Value {
	var s cstring
	var size int

	if !PyArg_Parse(ts, arg, "z#", &s, &size) {
		return NULL
	}
	// orochi: PyBytes_FromString takes the bytes of the C string, which a
	// caller with a NUL in its Go string cuts off.
	return PyBytes_FromString(s.s[:strlen(s.s)])
}

/* Test PyBytes_FromObject() */
func testlimitedcapi_bytes_fromobject(ts *ThreadState, module, arg Value) Value {
	testcapi_NULLABLE(&arg)
	return PyBytes_FromObject(ts, arg)
}

/* Test PyBytes_Size() */
func testlimitedcapi_bytes_size(ts *ThreadState, module, arg Value) Value {
	testcapi_NULLABLE(&arg)
	return testcapi_RETURN_SIZE(ts, PyBytes_Size(ts, arg))
}

/* Test PyUnicode_AsString() */
func testlimitedcapi_bytes_asstring(ts *ThreadState, module Value, args *TupleObject) Value {
	var obj Value
	var buflen int

	if !PyArg_ParseTuple(ts, args, "On", &obj, &buflen) {
		return NULL
	}

	testcapi_NULLABLE(&obj)
	s, ok := PyBytes_AsString(ts, obj)
	if !ok {
		return NULL
	}

	return testlimitedcapi_PyBytes_FromStringAndSize(ts, cstr(s), buflen)
}

/* Test PyBytes_AsStringAndSize() */
func testlimitedcapi_bytes_asstringandsize(ts *ThreadState, module Value, args *TupleObject) Value {
	var obj Value
	var buflen int
	var s string
	size := testcapi_UNINITIALIZED_SIZE

	if !PyArg_ParseTuple(ts, args, "On", &obj, &buflen) {
		return NULL
	}

	testcapi_NULLABLE(&obj)
	if PyBytes_AsStringAndSize(ts, obj, &s, &size) < 0 {
		return NULL
	}

	v := testlimitedcapi_PyBytes_FromStringAndSize(ts, cstr(s), buflen)
	if v.IsNULL() {
		return NULL
	}
	return PyTuple_Pack(v, PyLong_FromSsize_t(size))
}

func testlimitedcapi_bytes_asstringandsize_null(ts *ThreadState, module Value, args *TupleObject) Value {
	var obj Value
	var buflen int
	var s string

	if !PyArg_ParseTuple(ts, args, "On", &obj, &buflen) {
		return NULL
	}

	testcapi_NULLABLE(&obj)
	if PyBytes_AsStringAndSize(ts, obj, &s, nil) < 0 {
		return NULL
	}

	return testlimitedcapi_PyBytes_FromStringAndSize(ts, cstr(s), buflen)
}

/* Test PyBytes_Repr() */
func testlimitedcapi_bytes_repr(ts *ThreadState, module Value, args *TupleObject) Value {
	var obj Value
	var smartquotes int
	if !PyArg_ParseTuple(ts, args, "Oi", &obj, &smartquotes) {
		return NULL
	}

	testcapi_NULLABLE(&obj)
	return PyBytes_Repr(ts, obj, smartquotes)
}

// testlimitedcapi_bytes_concat_args is the code that bytes_concat and
// bytes_concatanddel share.
func testlimitedcapi_bytes_concat_args(ts *ThreadState, args *TupleObject,
	concat func(ts *ThreadState, pv *Value, w Value)) Value {
	var left, right Value
	new := 0

	if !PyArg_ParseTuple(ts, args, "OO|p", &left, &right, &new) {
		return NULL
	}

	testcapi_NULLABLE(&left)
	testcapi_NULLABLE(&right)
	if new != 0 {
		s, ok := PyBytes_AsString(ts, left)
		if !ok {
			return NULL
		}
		left = PyBytes_FromStringAndSize(s)
	}
	concat(ts, &left, right)
	if left.IsNULL() && PyErr_Occurred(ts) == nil {
		return Py_None
	}
	return left
}

/* Test PyBytes_Concat() */
func testlimitedcapi_bytes_concat(ts *ThreadState, module Value, args *TupleObject) Value {
	return testlimitedcapi_bytes_concat_args(ts, args, PyBytes_Concat)
}

/* Test PyBytes_ConcatAndDel() */
func testlimitedcapi_bytes_concatanddel(ts *ThreadState, module Value, args *TupleObject) Value {
	return testlimitedcapi_bytes_concat_args(ts, args, PyBytes_ConcatAndDel)
}

/* Test PyBytes_DecodeEscape() */
func testlimitedcapi_bytes_decodeescape(ts *ThreadState, module Value, args *TupleObject) Value {
	var s cstring
	var bsize int
	size := -100
	var errors cstring

	if !PyArg_ParseTuple(ts, args, "z#|zn", &s, &bsize, &errors, &size) {
		return NULL
	}

	if size == -100 {
		size = bsize
	}
	return PyBytes_DecodeEscape(ts, testcapi_chars(s.s, size), errors, 0, cstring{})
}

var testlimitedcapi_bytes_methods = []PyMethodDef{
	{MlName: "bytes_check", MlMeth: methO(testlimitedcapi_bytes_check), MlFlags: METH_O},
	{MlName: "bytes_checkexact", MlMeth: methO(testlimitedcapi_bytes_checkexact), MlFlags: METH_O},
	{MlName: "bytes_fromstringandsize", MlMeth: methVarargs(testlimitedcapi_bytes_fromstringandsize), MlFlags: METH_VARARGS},
	{MlName: "bytes_fromstring", MlMeth: methO(testlimitedcapi_bytes_fromstring), MlFlags: METH_O},
	{MlName: "bytes_fromobject", MlMeth: methO(testlimitedcapi_bytes_fromobject), MlFlags: METH_O},
	{MlName: "bytes_size", MlMeth: methO(testlimitedcapi_bytes_size), MlFlags: METH_O},
	{MlName: "bytes_asstring", MlMeth: methVarargs(testlimitedcapi_bytes_asstring), MlFlags: METH_VARARGS},
	{MlName: "bytes_asstringandsize", MlMeth: methVarargs(testlimitedcapi_bytes_asstringandsize), MlFlags: METH_VARARGS},
	{MlName: "bytes_asstringandsize_null", MlMeth: methVarargs(testlimitedcapi_bytes_asstringandsize_null), MlFlags: METH_VARARGS},
	{MlName: "bytes_repr", MlMeth: methVarargs(testlimitedcapi_bytes_repr), MlFlags: METH_VARARGS},
	{MlName: "bytes_concat", MlMeth: methVarargs(testlimitedcapi_bytes_concat), MlFlags: METH_VARARGS},
	{MlName: "bytes_concatanddel", MlMeth: methVarargs(testlimitedcapi_bytes_concatanddel), MlFlags: METH_VARARGS},
	{MlName: "bytes_decodeescape", MlMeth: methVarargs(testlimitedcapi_bytes_decodeescape), MlFlags: METH_VARARGS},
}

func init() { testlimitedcapi_module.add(testlimitedcapi_bytes_methods, nil) }
