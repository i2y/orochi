//go:build testcapi

// Translates Modules/_testcapi/long.c of CPython 3.15.3.
//
// orochi: an int holds no digits, so PyLong_Export, PyLong_GetNativeLayout
// and the PyLongWriter functions of Objects/longobject.c, which only the
// tests need, are translated here: the digits are the ones that marshal
// makes of an int, and a PyLongWriter holds a slice of digits.
// PyLongWriter_Finish does not look for uninitialized digits, as in a
// release build.

package vm

import "encoding/binary"

func init() {
	testcapi_module.add(testcapi_long_methods, nil)
}

func testcapi_call_long_compact_api(ts *ThreadState, module Value, arg Value) Value {
	testcapi_assert(PyLong_Check(arg))
	is_compact := _PyLong_IsCompact(arg) // PyUnstable_Long_IsCompact
	value := int64(-1)
	if is_compact {
		value = PyLong_AsLong(ts, arg) // PyUnstable_Long_CompactValue
	}
	return PyTuple_Pack(PyLong_FromLong(int64(b2i(is_compact))), PyLong_FromLong(value))
}

func testcapi_pylong_fromunicodeobject(ts *ThreadState, module Value, args *TupleObject) Value {
	var unicode Value
	var base int
	if !PyArg_ParseTuple(ts, args, "Oi", &unicode, &base) {
		return NULL
	}

	testcapi_NULLABLE(&unicode)
	return PyLong_FromUnicodeObject(ts, unicode, base)
}

func testcapi_pylong_asnativebytes(ts *ThreadState, module Value, args *TupleObject) Value {
	var v Value
	var buffer Py_buffer
	var n, flags int
	if !PyArg_ParseTuple(ts, args, "Ow*nn", &v, &buffer, &n, &flags) {
		return NULL
	}
	if buffer.Readonly != 0 {
		PyErr_SetString(ts, PyExc_TypeError, "buffer must be writable")
		PyBuffer_Release(ts, &buffer)
		return NULL
	}
	if buffer.Len < n {
		PyErr_SetString(ts, PyExc_ValueError, "buffer must be at least 'n' bytes")
		PyBuffer_Release(ts, &buffer)
		return NULL
	}
	res := PyLong_AsNativeBytes(ts, v, testcapi_buffer_n(&buffer, n), int(int32(flags)))
	PyBuffer_Release(ts, &buffer)
	if res < 0 {
		return NULL
	}
	return PyLong_FromSsize_t(res)
}

func testcapi_pylong_fromnativebytes(ts *ThreadState, module Value, args *TupleObject) Value {
	var buffer Py_buffer
	var n, flags, signed_ int
	if !PyArg_ParseTuple(ts, args, "y*nnn", &buffer, &n, &flags, &signed_) {
		return NULL
	}
	if buffer.Len < n {
		PyErr_SetString(ts, PyExc_ValueError, "buffer must be at least 'n' bytes")
		PyBuffer_Release(ts, &buffer)
		return NULL
	}
	var res Value
	if signed_ != 0 {
		res = PyLong_FromNativeBytes(ts, testcapi_buffer_n(&buffer, n), int(int32(flags)))
	} else {
		res = PyLong_FromUnsignedNativeBytes(ts, testcapi_buffer_n(&buffer, n), int(int32(flags)))
	}
	PyBuffer_Release(ts, &buffer)
	return res
}

func testcapi_pylong_getsign(ts *ThreadState, module Value, arg Value) Value {
	var sign int
	testcapi_NULLABLE(&arg)
	if PyLong_GetSign(ts, arg, &sign) == -1 {
		return NULL
	}
	return PyLong_FromLong(int64(sign))
}

func testcapi_pylong_ispositive(ts *ThreadState, module Value, arg Value) Value {
	testcapi_NULLABLE(&arg)
	return testcapi_RETURN_INT(ts, PyLong_IsPositive(ts, arg))
}

func testcapi_pylong_isnegative(ts *ThreadState, module Value, arg Value) Value {
	testcapi_NULLABLE(&arg)
	return testcapi_RETURN_INT(ts, PyLong_IsNegative(ts, arg))
}

func testcapi_pylong_iszero(ts *ThreadState, module Value, arg Value) Value {
	testcapi_NULLABLE(&arg)
	return testcapi_RETURN_INT(ts, PyLong_IsZero(ts, arg))
}

func testcapi_pylong_aspid(ts *ThreadState, module Value, arg Value) Value {
	testcapi_NULLABLE(&arg)
	value := PyLong_AsInt(ts, arg) // PyLong_AsPid
	if value == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyLong_FromLong(int64(value)) // PyLong_FromPid
}

// testcapi_buffer_n is the n bytes at the start of a buffer that has at
// least n, or none for a negative n, which PyLong_AsNativeBytes takes for
// zero and PyLong_FromNativeBytes for a very large size.
func testcapi_buffer_n(buffer *Py_buffer, n int) []byte {
	return buffer.Buf[:max(n, 0)]
}

// testcapi_PyLongLayout is PyLongLayout of Include/cpython/longintrepr.h.
type testcapi_PyLongLayout struct {
	bits_per_digit   uint8
	digit_size       uint8
	digits_order     int8
	digit_endianness int8
}

// testcapi_PyLong_LAYOUT is PyLong_LAYOUT of Objects/longobject.c, the
// result of PyLong_GetNativeLayout.
var testcapi_PyLong_LAYOUT = testcapi_PyLongLayout{
	bits_per_digit:   PyLong_SHIFT,
	digit_size:       4,
	digits_order:     -1, // least significant first
	digit_endianness: testcapi_digit_endianness(),
}

func testcapi_digit_endianness() int8 {
	if binary.NativeEndian.Uint16([]byte{1, 0}) == 1 {
		return -1
	}
	return 1
}

// testcapi_PyLongExport is PyLongExport.
type testcapi_PyLongExport struct {
	value    int64
	negative uint8
	ndigits  int
	digits   []uint32
}

// testcapi_PyLong_Export is PyLong_Export.
func testcapi_PyLong_Export(ts *ThreadState, obj Value, export_long *testcapi_PyLongExport) int {
	*export_long = testcapi_PyLongExport{}
	if !PyLong_Check(obj) {
		PyErr_Format(ts, PyExc_TypeError, "expect int, got %T", obj)
		return -1
	}

	// Fast-path: try to convert to a int64_t
	value, overflow := PyLong_AsLongAndOverflow(obj)

	if overflow == 0 {
		export_long.value = value
	} else {
		_, x := longValue(obj)
		export_long.negative = uint8(b2i(_PyLong_IsNegative(obj)))
		export_long.digits = marshalLongDigits(x)
		export_long.ndigits = len(export_long.digits)
	}
	return 0
}

// testcapi_PyLongWriter is PyLongWriter.
type testcapi_PyLongWriter struct {
	negative bool
	digits   []uint32
}

// testcapi_PyLongWriter_Create is PyLongWriter_Create.
func testcapi_PyLongWriter_Create(ts *ThreadState, negative int, ndigits int, digits *[]uint32) *testcapi_PyLongWriter {
	if ndigits <= 0 {
		PyErr_SetString(ts, PyExc_ValueError, "ndigits must be positive")
		*digits = nil
		return nil
	}

	obj := &testcapi_PyLongWriter{negative: negative != 0, digits: make([]uint32, ndigits)}
	*digits = obj.digits
	return obj
}

// testcapi_PyLongWriter_Finish is PyLongWriter_Finish.
func testcapi_PyLongWriter_Finish(writer *testcapi_PyLongWriter) Value {
	return marshalLongFromDigits(writer.digits, writer.negative)
}

func testcapi_layout_to_dict(ts *ThreadState, layout *testcapi_PyLongLayout) Value {
	dict := PyDict_New()
	for _, item := range []struct {
		name  string
		value int64
	}{
		{"bits_per_digit", int64(layout.bits_per_digit)},
		{"digit_size", int64(layout.digit_size)},
		{"digits_order", int64(layout.digits_order)},
		{"digit_endianness", int64(layout.digit_endianness)},
	} {
		if PyDict_SetItemString(ts, dict, item.name, PyLong_FromLong(item.value)) < 0 {
			return NULL
		}
	}
	return dict
}

func testcapi_pylong_export(ts *ThreadState, module Value, obj Value) Value {
	var export_long testcapi_PyLongExport
	if testcapi_PyLong_Export(ts, obj, &export_long) < 0 {
		return NULL
	}

	if export_long.digits == nil {
		testcapi_assert(export_long.negative == 0)
		testcapi_assert(export_long.ndigits == 0)
		return PyLong_FromInt64(export_long.value)
	}

	digits := PyList_New(0).value()
	for i := 0; i < export_long.ndigits; i++ {
		item := PyLong_FromUnsignedLong(uint64(export_long.digits[i]))
		if PyList_Append(ts, digits, item) < 0 {
			return NULL
		}
	}

	testcapi_assert(export_long.value == 0)
	return PyTuple_Pack(PyLong_FromLong(int64(export_long.negative)), digits)
}

func testcapi_pylongwriter_create(ts *ThreadState, module Value, args *TupleObject) Value {
	var negative int
	var list Value
	// TODO(vstinner): write test for negative ndigits and digits==NULL
	if !PyArg_ParseTuple(ts, args, "iO!", &negative, &PyList_Type, &list) {
		return NULL
	}
	ndigits := PyList_GET_SIZE(asList(list))

	digits := make([]uint32, ndigits)
	for i := 0; i < ndigits; i++ {
		item := PyList_GET_ITEM(asList(list), i)

		num := PyLong_AsLong(ts, item)
		if num == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}

		if num < 0 || num >= PyLong_BASE {
			PyErr_SetString(ts, PyExc_ValueError, "digit doesn't fit into digit")
			return NULL
		}
		digits[i] = uint32(num)
	}

	var writer_digits []uint32
	writer := testcapi_PyLongWriter_Create(ts, negative, ndigits, &writer_digits)
	if writer == nil {
		return NULL
	}
	copy(writer_digits, digits)
	return testcapi_PyLongWriter_Finish(writer)
}

func testcapi_pylongwriter_finish_bug(ts *ThreadState, module Value) Value {
	var writer_digits []uint32
	writer := testcapi_PyLongWriter_Create(ts, 0, 3, &writer_digits)
	if writer == nil {
		return NULL
	}

	writer_digits[0] = 1
	writer_digits[1] = 1
	// Oops, digits[2] is left uninitialized on purpose
	// to test PyLongWriter_Finish()
	return testcapi_PyLongWriter_Finish(writer)
}

func testcapi_get_pylong_layout(ts *ThreadState, module Value) Value {
	return testcapi_layout_to_dict(ts, &testcapi_PyLong_LAYOUT)
}

var testcapi_long_methods = []PyMethodDef{
	{MlName: "call_long_compact_api", MlMeth: methO(testcapi_call_long_compact_api), MlFlags: METH_O, MlDoc: "call_long_compact_api($module, arg, /)\n" +
		"--\n" +
		"\n"},
	{MlName: "pylong_fromunicodeobject", MlMeth: methVarargs(testcapi_pylong_fromunicodeobject), MlFlags: METH_VARARGS},
	{MlName: "pylong_asnativebytes", MlMeth: methVarargs(testcapi_pylong_asnativebytes), MlFlags: METH_VARARGS},
	{MlName: "pylong_fromnativebytes", MlMeth: methVarargs(testcapi_pylong_fromnativebytes), MlFlags: METH_VARARGS},
	{MlName: "pylong_getsign", MlMeth: methO(testcapi_pylong_getsign), MlFlags: METH_O},
	{MlName: "pylong_aspid", MlMeth: methO(testcapi_pylong_aspid), MlFlags: METH_O},
	{MlName: "pylong_export", MlMeth: methO(testcapi_pylong_export), MlFlags: METH_O},
	{MlName: "pylongwriter_create", MlMeth: methVarargs(testcapi_pylongwriter_create), MlFlags: METH_VARARGS},
	{MlName: "pylongwriter_finish_bug", MlMeth: methNoargs(testcapi_pylongwriter_finish_bug), MlFlags: METH_NOARGS},
	{MlName: "get_pylong_layout", MlMeth: methNoargs(testcapi_get_pylong_layout), MlFlags: METH_NOARGS},
	{MlName: "pylong_ispositive", MlMeth: methO(testcapi_pylong_ispositive), MlFlags: METH_O},
	{MlName: "pylong_isnegative", MlMeth: methO(testcapi_pylong_isnegative), MlFlags: METH_O},
	{MlName: "pylong_iszero", MlMeth: methO(testcapi_pylong_iszero), MlFlags: METH_O},
}
