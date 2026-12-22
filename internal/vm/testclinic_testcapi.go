//go:build testcapi

// Translates Modules/_testclinic.c of CPython 3.15.3 with
// Modules/clinic/_testclinic.c.h, _testclinic_depr.c.h and
// _testclinic_kwds.c.h: the module _testclinic, whose functions parse their
// arguments with the code that Argument Clinic writes, and return them.
//
// orochi: how this differs from CPython:
//   - A function that C declares static has the prefix testclinic_.
//   - An array of arguments with its length (varpos: array) is a slice, so
//     the args_length of C is gone.
//   - pack_arguments_newref does not look for arguments that are freed
//     (_PyObject_IsFreed): there are no reference counts, and the
//     collector frees no object that is in use. The cleanups that only
//     drop references or free strings are gone.
//   - The macro RETURN_PACKED_ARGS is a function that takes the wrapped
//     values; the first NULL one ends it with the exception that the
//     wrapper has set.
//   - _PyArg_ParseStackAndKeywords and _PyArg_ParseTupleAndKeywordsFast
//     are PyArg_ParseArrayAndKeywords and PyArg_ParseTupleAndKeywords.
//   - The types are readied with the other static types, and have the flag
//     _Py_TPFLAGS_STATIC_BUILTIN as they do.
//
// No function is left out.

package vm

import (
	"math"
	"strings"
	"unsafe"
)

// Used for clone_with_conv_f1 and clone_with_conv_v2
type testclinic_custom_t struct {
	name string
}

func testclinic_custom_converter(ts *ThreadState, obj Value, val *testclinic_custom_t) int {
	return 1
}

/* Pack arguments to a tuple, implicitly increase all the arguments' refcount.
 * NULL arguments will be replaced to Py_None. */
func testclinic_pack_arguments_newref(ts *ThreadState, vargs ...Value) Value {
	testclinic_assert(PyErr_Occurred(ts) == nil)
	tuple := PyTuple_New(len(vargs))

	for i, arg := range vargs {
		if arg.IsNULL() {
			arg = Py_None
		}
		PyTuple_SET_ITEM(tuple, i, arg)
	}
	return tuple.value()
}

// testclinic_assert is C's assert, which _testclinic.c always enables.
func testclinic_assert(ok bool) {
	if !ok {
		panic("orochi: _testclinic: assertion failed")
	}
}

func testclinic_pack_arguments_2pos_varpos(ts *ThreadState, a, b Value,
	args []Value) Value {
	tuple := _PyTuple_FromArray(args)
	return testclinic_pack_arguments_newref(ts, a, b, tuple.value())
}

/* Pack arguments to a tuple.
 * `wrapper` is function which converts primitive type to PyObject.
 * `arg_type` is type that arguments should be converted to before wrapped. */
func testclinic_RETURN_PACKED_ARGS(ts *ThreadState, out ...Value) Value {
	for _, v := range out {
		testclinic_assert(!v.IsNULL() || PyErr_Occurred(ts) != nil)
		if v.IsNULL() {
			return NULL
		}
	}
	return _PyTuple_FromArray(out).value()
}

// testclinic_str_converter_result is the body of str_converter_impl and of
// str_converter_encoding_impl.
func testclinic_str_converter_result(ts *ThreadState, a, b, c string, c_length int) Value {
	testclinic_assert(PyErr_Occurred(ts) == nil)
	return testclinic_RETURN_PACKED_ARGS(ts,
		PyUnicode_DecodeUTF8(ts, a, cstring{}),
		PyUnicode_DecodeUTF8(ts, b, cstring{}),
		PyUnicode_DecodeUTF8(ts, c[:c_length], cstring{}),
	)
}

func testclinic_bytes_from_buffer(ts *ThreadState, buf *Py_buffer) Value {
	data := make([]byte, buf.Len)
	if PyBuffer_ToContiguous(ts, data, buf, buf.Len, 'C') < 0 {
		return NULL
	}
	return PyBytes_FromStringAndSize(string(data))
}

const testclinic_test_empty_function_doc = "test_empty_function($module, /)\n" +
	"--\n" +
	"\n"

func testclinic_test_empty_function(ts *ThreadState, module Value) Value {
	return testclinic_test_empty_function_impl(ts, module)
}

func testclinic_test_empty_function_impl(ts *ThreadState, module Value) Value {
	return Py_None
}

const testclinic_objects_converter_doc = "objects_converter($module, a, b=<unrepresentable>, /)\n" +
	"--\n" +
	"\n"

func testclinic_objects_converter(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var a Value
	var b Value

	if !_PyArg_CheckPositional(ts, "objects_converter", nargs, 1, 2) {
		goto exit
	}
	a = args[0]
	if nargs < 2 {
		goto skip_optional
	}
	b = args[1]
skip_optional:
	return_value = testclinic_objects_converter_impl(ts, module, a, b)

exit:
	return return_value
}

func testclinic_objects_converter_impl(ts *ThreadState, module, a, b Value) Value {
	return testclinic_pack_arguments_newref(ts, a, b)
}

const testclinic_bytes_object_converter_doc = "bytes_object_converter($module, a, /)\n" +
	"--\n" +
	"\n"

func testclinic_bytes_object_converter(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var a Value

	if !PyBytes_Check(arg) {
		_PyArg_BadArgument(ts, "bytes_object_converter", "argument", "bytes", arg)
		goto exit
	}
	a = arg
	return_value = testclinic_bytes_object_converter_impl(ts, module, a)

exit:
	return return_value
}

func testclinic_bytes_object_converter_impl(ts *ThreadState, module, a Value) Value {
	if !PyBytes_Check(a) {
		PyErr_SetString(ts, PyExc_AssertionError,
			"argument a is not a PyBytesObject")
		return NULL
	}
	return testclinic_pack_arguments_newref(ts, a)
}

const testclinic_byte_array_object_converter_doc = "byte_array_object_converter($module, a, /)\n" +
	"--\n" +
	"\n"

func testclinic_byte_array_object_converter(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var a Value

	if !PyByteArray_Check(arg) {
		_PyArg_BadArgument(ts, "byte_array_object_converter", "argument", "bytearray", arg)
		goto exit
	}
	a = arg
	return_value = testclinic_byte_array_object_converter_impl(ts, module, a)

exit:
	return return_value
}

func testclinic_byte_array_object_converter_impl(ts *ThreadState, module, a Value) Value {
	if !PyByteArray_Check(a) {
		PyErr_SetString(ts, PyExc_AssertionError,
			"argument a is not a PyByteArrayObject")
		return NULL
	}
	return testclinic_pack_arguments_newref(ts, a)
}

const testclinic_unicode_converter_doc = "unicode_converter($module, a, /)\n" +
	"--\n" +
	"\n"

func testclinic_unicode_converter(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var a Value

	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, "unicode_converter", "argument", "str", arg)
		goto exit
	}
	a = arg
	return_value = testclinic_unicode_converter_impl(ts, module, a)

exit:
	return return_value
}

func testclinic_unicode_converter_impl(ts *ThreadState, module, a Value) Value {
	if !PyUnicode_Check(a) {
		PyErr_SetString(ts, PyExc_AssertionError,
			"argument a is not a unicode object")
		return NULL
	}
	return testclinic_pack_arguments_newref(ts, a)
}

const testclinic_bool_converter_doc = "bool_converter($module, a=True, b=True, c=True, /)\n" +
	"--\n" +
	"\n"

func testclinic_bool_converter(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	a := 1
	b := 1
	c := 1

	if !_PyArg_CheckPositional(ts, "bool_converter", nargs, 0, 3) {
		goto exit
	}
	if nargs < 1 {
		goto skip_optional
	}
	a = PyObject_IsTrue(ts, args[0])
	if a < 0 {
		goto exit
	}
	if nargs < 2 {
		goto skip_optional
	}
	b = PyObject_IsTrue(ts, args[1])
	if b < 0 {
		goto exit
	}
	if nargs < 3 {
		goto skip_optional
	}
	c = PyLong_AsInt(ts, args[2])
	if c == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
skip_optional:
	return_value = testclinic_bool_converter_impl(ts, module, a, b, c)

exit:
	return return_value
}

func testclinic_bool_converter_impl(ts *ThreadState, module Value, a, b, c int) Value {
	return testclinic_pack_arguments_newref(ts, PyBool_FromLong(a != 0), PyBool_FromLong(b != 0), PyBool_FromLong(c != 0))
}

const testclinic_bool_converter_c_default_doc = "bool_converter_c_default($module, a=True, b=False, c=True, d=x, /)\n" +
	"--\n" +
	"\n"

func testclinic_bool_converter_c_default(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	a := 1
	b := 0
	c := -2
	d := -3

	if !_PyArg_CheckPositional(ts, "bool_converter_c_default", nargs, 0, 4) {
		goto exit
	}
	if nargs < 1 {
		goto skip_optional
	}
	a = PyObject_IsTrue(ts, args[0])
	if a < 0 {
		goto exit
	}
	if nargs < 2 {
		goto skip_optional
	}
	b = PyObject_IsTrue(ts, args[1])
	if b < 0 {
		goto exit
	}
	if nargs < 3 {
		goto skip_optional
	}
	c = PyObject_IsTrue(ts, args[2])
	if c < 0 {
		goto exit
	}
	if nargs < 4 {
		goto skip_optional
	}
	d = PyObject_IsTrue(ts, args[3])
	if d < 0 {
		goto exit
	}
skip_optional:
	return_value = testclinic_bool_converter_c_default_impl(ts, module, a, b, c, d)

exit:
	return return_value
}

func testclinic_bool_converter_c_default_impl(ts *ThreadState, module Value, a, b, c, d int) Value {
	return PyTuple_Pack(PyLong_FromLong(int64(a)), PyLong_FromLong(int64(b)),
		PyLong_FromLong(int64(c)), PyLong_FromLong(int64(d)))
}

const testclinic_char_converter_doc = "char_converter($module, a=b'A', b=b'\\x07', c=b'\\x08', d=b'\\t', e=b'\\n',\n" +
	"               f=b'\\x0b', g=b'\\x0c', h=b'\\r', i=b'\"', j=b\"'\", k=b'?',\n" +
	"               l=b'\\\\', m=b'\\x00', n=b'\\xff', /)\n" +
	"--\n" +
	"\n"

func testclinic_char_converter(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var a byte = 'A'
	var b byte = '\a'
	var c byte = '\b'
	var d byte = '\t'
	var e byte = '\n'
	var f byte = '\v'
	var g byte = '\f'
	var h byte = '\r'
	var i byte = '"'
	var j byte = '\''
	var k byte = '?'
	var l byte = '\\'
	var m byte = 0
	var n byte = 0xff

	if !_PyArg_CheckPositional(ts, "char_converter", nargs, 0, 14) {
		goto exit
	}
	if nargs < 1 {
		goto skip_optional
	}
	if PyBytes_Check(args[0]) {
		if PyBytes_GET_SIZE(args[0]) != 1 {
			PyErr_Format(ts, PyExc_TypeError, "char_converter(): argument 1 must be a byte string of length 1, not a bytes object of length %zd", PyBytes_GET_SIZE(args[0]))
			goto exit
		}
		a = PyBytes_AS_STRING(args[0])[0]
	} else if PyByteArray_Check(args[0]) {
		if PyByteArray_GET_SIZE(args[0]) != 1 {
			PyErr_Format(ts, PyExc_TypeError, "char_converter(): argument 1 must be a byte string of length 1, not a bytearray object of length %zd", PyByteArray_GET_SIZE(args[0]))
			goto exit
		}
		a = PyByteArray_AS_STRING(args[0])[0]
	} else {
		_PyArg_BadArgument(ts, "char_converter", "argument 1", "a byte string of length 1", args[0])
		goto exit
	}
	if nargs < 2 {
		goto skip_optional
	}
	if PyBytes_Check(args[1]) {
		if PyBytes_GET_SIZE(args[1]) != 1 {
			PyErr_Format(ts, PyExc_TypeError, "char_converter(): argument 2 must be a byte string of length 1, not a bytes object of length %zd", PyBytes_GET_SIZE(args[1]))
			goto exit
		}
		b = PyBytes_AS_STRING(args[1])[0]
	} else if PyByteArray_Check(args[1]) {
		if PyByteArray_GET_SIZE(args[1]) != 1 {
			PyErr_Format(ts, PyExc_TypeError, "char_converter(): argument 2 must be a byte string of length 1, not a bytearray object of length %zd", PyByteArray_GET_SIZE(args[1]))
			goto exit
		}
		b = PyByteArray_AS_STRING(args[1])[0]
	} else {
		_PyArg_BadArgument(ts, "char_converter", "argument 2", "a byte string of length 1", args[1])
		goto exit
	}
	if nargs < 3 {
		goto skip_optional
	}
	if PyBytes_Check(args[2]) {
		if PyBytes_GET_SIZE(args[2]) != 1 {
			PyErr_Format(ts, PyExc_TypeError, "char_converter(): argument 3 must be a byte string of length 1, not a bytes object of length %zd", PyBytes_GET_SIZE(args[2]))
			goto exit
		}
		c = PyBytes_AS_STRING(args[2])[0]
	} else if PyByteArray_Check(args[2]) {
		if PyByteArray_GET_SIZE(args[2]) != 1 {
			PyErr_Format(ts, PyExc_TypeError, "char_converter(): argument 3 must be a byte string of length 1, not a bytearray object of length %zd", PyByteArray_GET_SIZE(args[2]))
			goto exit
		}
		c = PyByteArray_AS_STRING(args[2])[0]
	} else {
		_PyArg_BadArgument(ts, "char_converter", "argument 3", "a byte string of length 1", args[2])
		goto exit
	}
	if nargs < 4 {
		goto skip_optional
	}
	if PyBytes_Check(args[3]) {
		if PyBytes_GET_SIZE(args[3]) != 1 {
			PyErr_Format(ts, PyExc_TypeError, "char_converter(): argument 4 must be a byte string of length 1, not a bytes object of length %zd", PyBytes_GET_SIZE(args[3]))
			goto exit
		}
		d = PyBytes_AS_STRING(args[3])[0]
	} else if PyByteArray_Check(args[3]) {
		if PyByteArray_GET_SIZE(args[3]) != 1 {
			PyErr_Format(ts, PyExc_TypeError, "char_converter(): argument 4 must be a byte string of length 1, not a bytearray object of length %zd", PyByteArray_GET_SIZE(args[3]))
			goto exit
		}
		d = PyByteArray_AS_STRING(args[3])[0]
	} else {
		_PyArg_BadArgument(ts, "char_converter", "argument 4", "a byte string of length 1", args[3])
		goto exit
	}
	if nargs < 5 {
		goto skip_optional
	}
	if PyBytes_Check(args[4]) {
		if PyBytes_GET_SIZE(args[4]) != 1 {
			PyErr_Format(ts, PyExc_TypeError, "char_converter(): argument 5 must be a byte string of length 1, not a bytes object of length %zd", PyBytes_GET_SIZE(args[4]))
			goto exit
		}
		e = PyBytes_AS_STRING(args[4])[0]
	} else if PyByteArray_Check(args[4]) {
		if PyByteArray_GET_SIZE(args[4]) != 1 {
			PyErr_Format(ts, PyExc_TypeError, "char_converter(): argument 5 must be a byte string of length 1, not a bytearray object of length %zd", PyByteArray_GET_SIZE(args[4]))
			goto exit
		}
		e = PyByteArray_AS_STRING(args[4])[0]
	} else {
		_PyArg_BadArgument(ts, "char_converter", "argument 5", "a byte string of length 1", args[4])
		goto exit
	}
	if nargs < 6 {
		goto skip_optional
	}
	if PyBytes_Check(args[5]) {
		if PyBytes_GET_SIZE(args[5]) != 1 {
			PyErr_Format(ts, PyExc_TypeError, "char_converter(): argument 6 must be a byte string of length 1, not a bytes object of length %zd", PyBytes_GET_SIZE(args[5]))
			goto exit
		}
		f = PyBytes_AS_STRING(args[5])[0]
	} else if PyByteArray_Check(args[5]) {
		if PyByteArray_GET_SIZE(args[5]) != 1 {
			PyErr_Format(ts, PyExc_TypeError, "char_converter(): argument 6 must be a byte string of length 1, not a bytearray object of length %zd", PyByteArray_GET_SIZE(args[5]))
			goto exit
		}
		f = PyByteArray_AS_STRING(args[5])[0]
	} else {
		_PyArg_BadArgument(ts, "char_converter", "argument 6", "a byte string of length 1", args[5])
		goto exit
	}
	if nargs < 7 {
		goto skip_optional
	}
	if PyBytes_Check(args[6]) {
		if PyBytes_GET_SIZE(args[6]) != 1 {
			PyErr_Format(ts, PyExc_TypeError, "char_converter(): argument 7 must be a byte string of length 1, not a bytes object of length %zd", PyBytes_GET_SIZE(args[6]))
			goto exit
		}
		g = PyBytes_AS_STRING(args[6])[0]
	} else if PyByteArray_Check(args[6]) {
		if PyByteArray_GET_SIZE(args[6]) != 1 {
			PyErr_Format(ts, PyExc_TypeError, "char_converter(): argument 7 must be a byte string of length 1, not a bytearray object of length %zd", PyByteArray_GET_SIZE(args[6]))
			goto exit
		}
		g = PyByteArray_AS_STRING(args[6])[0]
	} else {
		_PyArg_BadArgument(ts, "char_converter", "argument 7", "a byte string of length 1", args[6])
		goto exit
	}
	if nargs < 8 {
		goto skip_optional
	}
	if PyBytes_Check(args[7]) {
		if PyBytes_GET_SIZE(args[7]) != 1 {
			PyErr_Format(ts, PyExc_TypeError, "char_converter(): argument 8 must be a byte string of length 1, not a bytes object of length %zd", PyBytes_GET_SIZE(args[7]))
			goto exit
		}
		h = PyBytes_AS_STRING(args[7])[0]
	} else if PyByteArray_Check(args[7]) {
		if PyByteArray_GET_SIZE(args[7]) != 1 {
			PyErr_Format(ts, PyExc_TypeError, "char_converter(): argument 8 must be a byte string of length 1, not a bytearray object of length %zd", PyByteArray_GET_SIZE(args[7]))
			goto exit
		}
		h = PyByteArray_AS_STRING(args[7])[0]
	} else {
		_PyArg_BadArgument(ts, "char_converter", "argument 8", "a byte string of length 1", args[7])
		goto exit
	}
	if nargs < 9 {
		goto skip_optional
	}
	if PyBytes_Check(args[8]) {
		if PyBytes_GET_SIZE(args[8]) != 1 {
			PyErr_Format(ts, PyExc_TypeError, "char_converter(): argument 9 must be a byte string of length 1, not a bytes object of length %zd", PyBytes_GET_SIZE(args[8]))
			goto exit
		}
		i = PyBytes_AS_STRING(args[8])[0]
	} else if PyByteArray_Check(args[8]) {
		if PyByteArray_GET_SIZE(args[8]) != 1 {
			PyErr_Format(ts, PyExc_TypeError, "char_converter(): argument 9 must be a byte string of length 1, not a bytearray object of length %zd", PyByteArray_GET_SIZE(args[8]))
			goto exit
		}
		i = PyByteArray_AS_STRING(args[8])[0]
	} else {
		_PyArg_BadArgument(ts, "char_converter", "argument 9", "a byte string of length 1", args[8])
		goto exit
	}
	if nargs < 10 {
		goto skip_optional
	}
	if PyBytes_Check(args[9]) {
		if PyBytes_GET_SIZE(args[9]) != 1 {
			PyErr_Format(ts, PyExc_TypeError, "char_converter(): argument 10 must be a byte string of length 1, not a bytes object of length %zd", PyBytes_GET_SIZE(args[9]))
			goto exit
		}
		j = PyBytes_AS_STRING(args[9])[0]
	} else if PyByteArray_Check(args[9]) {
		if PyByteArray_GET_SIZE(args[9]) != 1 {
			PyErr_Format(ts, PyExc_TypeError, "char_converter(): argument 10 must be a byte string of length 1, not a bytearray object of length %zd", PyByteArray_GET_SIZE(args[9]))
			goto exit
		}
		j = PyByteArray_AS_STRING(args[9])[0]
	} else {
		_PyArg_BadArgument(ts, "char_converter", "argument 10", "a byte string of length 1", args[9])
		goto exit
	}
	if nargs < 11 {
		goto skip_optional
	}
	if PyBytes_Check(args[10]) {
		if PyBytes_GET_SIZE(args[10]) != 1 {
			PyErr_Format(ts, PyExc_TypeError, "char_converter(): argument 11 must be a byte string of length 1, not a bytes object of length %zd", PyBytes_GET_SIZE(args[10]))
			goto exit
		}
		k = PyBytes_AS_STRING(args[10])[0]
	} else if PyByteArray_Check(args[10]) {
		if PyByteArray_GET_SIZE(args[10]) != 1 {
			PyErr_Format(ts, PyExc_TypeError, "char_converter(): argument 11 must be a byte string of length 1, not a bytearray object of length %zd", PyByteArray_GET_SIZE(args[10]))
			goto exit
		}
		k = PyByteArray_AS_STRING(args[10])[0]
	} else {
		_PyArg_BadArgument(ts, "char_converter", "argument 11", "a byte string of length 1", args[10])
		goto exit
	}
	if nargs < 12 {
		goto skip_optional
	}
	if PyBytes_Check(args[11]) {
		if PyBytes_GET_SIZE(args[11]) != 1 {
			PyErr_Format(ts, PyExc_TypeError, "char_converter(): argument 12 must be a byte string of length 1, not a bytes object of length %zd", PyBytes_GET_SIZE(args[11]))
			goto exit
		}
		l = PyBytes_AS_STRING(args[11])[0]
	} else if PyByteArray_Check(args[11]) {
		if PyByteArray_GET_SIZE(args[11]) != 1 {
			PyErr_Format(ts, PyExc_TypeError, "char_converter(): argument 12 must be a byte string of length 1, not a bytearray object of length %zd", PyByteArray_GET_SIZE(args[11]))
			goto exit
		}
		l = PyByteArray_AS_STRING(args[11])[0]
	} else {
		_PyArg_BadArgument(ts, "char_converter", "argument 12", "a byte string of length 1", args[11])
		goto exit
	}
	if nargs < 13 {
		goto skip_optional
	}
	if PyBytes_Check(args[12]) {
		if PyBytes_GET_SIZE(args[12]) != 1 {
			PyErr_Format(ts, PyExc_TypeError, "char_converter(): argument 13 must be a byte string of length 1, not a bytes object of length %zd", PyBytes_GET_SIZE(args[12]))
			goto exit
		}
		m = PyBytes_AS_STRING(args[12])[0]
	} else if PyByteArray_Check(args[12]) {
		if PyByteArray_GET_SIZE(args[12]) != 1 {
			PyErr_Format(ts, PyExc_TypeError, "char_converter(): argument 13 must be a byte string of length 1, not a bytearray object of length %zd", PyByteArray_GET_SIZE(args[12]))
			goto exit
		}
		m = PyByteArray_AS_STRING(args[12])[0]
	} else {
		_PyArg_BadArgument(ts, "char_converter", "argument 13", "a byte string of length 1", args[12])
		goto exit
	}
	if nargs < 14 {
		goto skip_optional
	}
	if PyBytes_Check(args[13]) {
		if PyBytes_GET_SIZE(args[13]) != 1 {
			PyErr_Format(ts, PyExc_TypeError, "char_converter(): argument 14 must be a byte string of length 1, not a bytes object of length %zd", PyBytes_GET_SIZE(args[13]))
			goto exit
		}
		n = PyBytes_AS_STRING(args[13])[0]
	} else if PyByteArray_Check(args[13]) {
		if PyByteArray_GET_SIZE(args[13]) != 1 {
			PyErr_Format(ts, PyExc_TypeError, "char_converter(): argument 14 must be a byte string of length 1, not a bytearray object of length %zd", PyByteArray_GET_SIZE(args[13]))
			goto exit
		}
		n = PyByteArray_AS_STRING(args[13])[0]
	} else {
		_PyArg_BadArgument(ts, "char_converter", "argument 14", "a byte string of length 1", args[13])
		goto exit
	}
skip_optional:
	return_value = testclinic_char_converter_impl(ts, module, a, b, c, d, e, f, g, h, i, j, k, l, m, n)

exit:
	return return_value
}

func testclinic_char_converter_impl(ts *ThreadState, module Value, a, b, c, d, e, f, g, h, i, j, k, l, m, n byte) Value {
	return testclinic_RETURN_PACKED_ARGS(ts,
		PyLong_FromUnsignedLong(uint64(a)),
		PyLong_FromUnsignedLong(uint64(b)),
		PyLong_FromUnsignedLong(uint64(c)),
		PyLong_FromUnsignedLong(uint64(d)),
		PyLong_FromUnsignedLong(uint64(e)),
		PyLong_FromUnsignedLong(uint64(f)),
		PyLong_FromUnsignedLong(uint64(g)),
		PyLong_FromUnsignedLong(uint64(h)),
		PyLong_FromUnsignedLong(uint64(i)),
		PyLong_FromUnsignedLong(uint64(j)),
		PyLong_FromUnsignedLong(uint64(k)),
		PyLong_FromUnsignedLong(uint64(l)),
		PyLong_FromUnsignedLong(uint64(m)),
		PyLong_FromUnsignedLong(uint64(n)),
	)
}

const testclinic_unsigned_char_converter_doc = "unsigned_char_converter($module, a=12, b=34, c=56, /)\n" +
	"--\n" +
	"\n"

func testclinic_unsigned_char_converter(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var a byte = 12
	var b byte = 34
	var c byte = 56

	if !_PyArg_CheckPositional(ts, "unsigned_char_converter", nargs, 0, 3) {
		goto exit
	}
	if nargs < 1 {
		goto skip_optional
	}
	{
		ival := PyLong_AsLong(ts, args[0])
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		} else if ival < 0 {
			PyErr_SetString(ts, PyExc_OverflowError, "unsigned byte integer is less than minimum")
			goto exit
		} else if ival > math.MaxUint8 {
			PyErr_SetString(ts, PyExc_OverflowError, "unsigned byte integer is greater than maximum")
			goto exit
		} else {
			a = byte(ival)
		}
	}
	if nargs < 2 {
		goto skip_optional
	}
	{
		ival := PyLong_AsLong(ts, args[1])
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		} else if ival < 0 {
			PyErr_SetString(ts, PyExc_OverflowError, "unsigned byte integer is less than minimum")
			goto exit
		} else if ival > math.MaxUint8 {
			PyErr_SetString(ts, PyExc_OverflowError, "unsigned byte integer is greater than maximum")
			goto exit
		} else {
			b = byte(ival)
		}
	}
	if nargs < 3 {
		goto skip_optional
	}
	{
		_bytes := PyLong_AsNativeBytes(ts, args[2], memSlice(unsafe.Pointer(&c), 1),
			Py_ASNATIVEBYTES_NATIVE_ENDIAN|
				Py_ASNATIVEBYTES_ALLOW_INDEX|
				Py_ASNATIVEBYTES_UNSIGNED_BUFFER)
		if _bytes < 0 {
			goto exit
		}
		if _bytes > 1 {
			if PyErr_WarnEx(ts, PyExc_DeprecationWarning, "integer value out of range", 1) < 0 {
				goto exit
			}
		}
	}
skip_optional:
	return_value = testclinic_unsigned_char_converter_impl(ts, module, a, b, c)

exit:
	return return_value
}

func testclinic_unsigned_char_converter_impl(ts *ThreadState, module Value, a, b, c byte) Value {
	return testclinic_RETURN_PACKED_ARGS(ts,
		PyLong_FromUnsignedLong(uint64(a)),
		PyLong_FromUnsignedLong(uint64(b)),
		PyLong_FromUnsignedLong(uint64(c)),
	)
}

const testclinic_short_converter_doc = "short_converter($module, a=12, /)\n" +
	"--\n" +
	"\n"

func testclinic_short_converter(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var a int16 = 12

	if !_PyArg_CheckPositional(ts, "short_converter", nargs, 0, 1) {
		goto exit
	}
	if nargs < 1 {
		goto skip_optional
	}
	{
		ival := PyLong_AsLong(ts, args[0])
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		} else if ival < math.MinInt16 {
			PyErr_SetString(ts, PyExc_OverflowError, "signed short integer is less than minimum")
			goto exit
		} else if ival > math.MaxInt16 {
			PyErr_SetString(ts, PyExc_OverflowError, "signed short integer is greater than maximum")
			goto exit
		} else {
			a = int16(ival)
		}
	}
skip_optional:
	return_value = testclinic_short_converter_impl(ts, module, a)

exit:
	return return_value
}

func testclinic_short_converter_impl(ts *ThreadState, module Value, a int16) Value {
	return testclinic_RETURN_PACKED_ARGS(ts,
		PyLong_FromLong(int64(a)),
	)
}

const testclinic_unsigned_short_converter_doc = "unsigned_short_converter($module, a=12, b=34, c=56, /)\n" +
	"--\n" +
	"\n"

func testclinic_unsigned_short_converter(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var a uint16 = 12
	var b uint16 = 34
	var c uint16 = 56

	if !_PyArg_CheckPositional(ts, "unsigned_short_converter", nargs, 0, 3) {
		goto exit
	}
	if nargs < 1 {
		goto skip_optional
	}
	if _PyLong_UnsignedShort_Converter(ts, args[0], &a) == 0 {
		goto exit
	}
	if nargs < 2 {
		goto skip_optional
	}
	if _PyLong_UnsignedShort_Converter(ts, args[1], &b) == 0 {
		goto exit
	}
	if nargs < 3 {
		goto skip_optional
	}
	{
		_bytes := PyLong_AsNativeBytes(ts, args[2], memSlice(unsafe.Pointer(&c), 2),
			Py_ASNATIVEBYTES_NATIVE_ENDIAN|
				Py_ASNATIVEBYTES_ALLOW_INDEX|
				Py_ASNATIVEBYTES_UNSIGNED_BUFFER)
		if _bytes < 0 {
			goto exit
		}
		if _bytes > 2 {
			if PyErr_WarnEx(ts, PyExc_DeprecationWarning, "integer value out of range", 1) < 0 {
				goto exit
			}
		}
	}
skip_optional:
	return_value = testclinic_unsigned_short_converter_impl(ts, module, a, b, c)

exit:
	return return_value
}

func testclinic_unsigned_short_converter_impl(ts *ThreadState, module Value, a, b, c uint16) Value {
	return testclinic_RETURN_PACKED_ARGS(ts,
		PyLong_FromUnsignedLong(uint64(a)),
		PyLong_FromUnsignedLong(uint64(b)),
		PyLong_FromUnsignedLong(uint64(c)),
	)
}

const testclinic_int_converter_doc = "int_converter($module, a=12, b=34, c='-', /)\n" +
	"--\n" +
	"\n"

func testclinic_int_converter(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	a := 12
	b := 34
	var c int = '-'

	if !_PyArg_CheckPositional(ts, "int_converter", nargs, 0, 3) {
		goto exit
	}
	if nargs < 1 {
		goto skip_optional
	}
	a = PyLong_AsInt(ts, args[0])
	if a == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	if nargs < 2 {
		goto skip_optional
	}
	b = PyLong_AsInt(ts, args[1])
	if b == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	if nargs < 3 {
		goto skip_optional
	}
	if !PyUnicode_Check(args[2]) {
		_PyArg_BadArgument(ts, "int_converter", "argument 3", "a unicode character", args[2])
		goto exit
	}
	if PyUnicode_GET_LENGTH(asStr(args[2])) != 1 {
		PyErr_Format(ts, PyExc_TypeError, "int_converter(): argument 3 must be a unicode character, not a string of length %zd", PyUnicode_GET_LENGTH(asStr(args[2])))
		goto exit
	}
	c = int(PyUnicode_READ_CHAR(asStr(args[2]), 0))
skip_optional:
	return_value = testclinic_int_converter_impl(ts, module, a, b, c)

exit:
	return return_value
}

func testclinic_int_converter_impl(ts *ThreadState, module Value, a, b, c int) Value {
	return testclinic_RETURN_PACKED_ARGS(ts,
		PyLong_FromLong(int64(a)),
		PyLong_FromLong(int64(b)),
		PyLong_FromLong(int64(c)),
	)
}

const testclinic_unsigned_int_converter_doc = "unsigned_int_converter($module, a=12, b=34, c=56, /)\n" +
	"--\n" +
	"\n"

func testclinic_unsigned_int_converter(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var a uint32 = 12
	var b uint32 = 34
	var c uint32 = 56

	if !_PyArg_CheckPositional(ts, "unsigned_int_converter", nargs, 0, 3) {
		goto exit
	}
	if nargs < 1 {
		goto skip_optional
	}
	if _PyLong_UnsignedInt_Converter(ts, args[0], &a) == 0 {
		goto exit
	}
	if nargs < 2 {
		goto skip_optional
	}
	if _PyLong_UnsignedInt_Converter(ts, args[1], &b) == 0 {
		goto exit
	}
	if nargs < 3 {
		goto skip_optional
	}
	{
		_bytes := PyLong_AsNativeBytes(ts, args[2], memSlice(unsafe.Pointer(&c), 4),
			Py_ASNATIVEBYTES_NATIVE_ENDIAN|
				Py_ASNATIVEBYTES_ALLOW_INDEX|
				Py_ASNATIVEBYTES_UNSIGNED_BUFFER)
		if _bytes < 0 {
			goto exit
		}
		if _bytes > 4 {
			if PyErr_WarnEx(ts, PyExc_DeprecationWarning, "integer value out of range", 1) < 0 {
				goto exit
			}
		}
	}
skip_optional:
	return_value = testclinic_unsigned_int_converter_impl(ts, module, a, b, c)

exit:
	return return_value
}

func testclinic_unsigned_int_converter_impl(ts *ThreadState, module Value, a, b, c uint32) Value {
	return testclinic_RETURN_PACKED_ARGS(ts,
		PyLong_FromUnsignedLong(uint64(a)),
		PyLong_FromUnsignedLong(uint64(b)),
		PyLong_FromUnsignedLong(uint64(c)),
	)
}

const testclinic_long_converter_doc = "long_converter($module, a=12, /)\n" +
	"--\n" +
	"\n"

func testclinic_long_converter(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var a int64 = 12

	if !_PyArg_CheckPositional(ts, "long_converter", nargs, 0, 1) {
		goto exit
	}
	if nargs < 1 {
		goto skip_optional
	}
	a = PyLong_AsLong(ts, args[0])
	if a == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
skip_optional:
	return_value = testclinic_long_converter_impl(ts, module, a)

exit:
	return return_value
}

func testclinic_long_converter_impl(ts *ThreadState, module Value, a int64) Value {
	return testclinic_RETURN_PACKED_ARGS(ts,
		PyLong_FromLong(a),
	)
}

const testclinic_unsigned_long_converter_doc = "unsigned_long_converter($module, a=12, b=34, c=56, /)\n" +
	"--\n" +
	"\n"

func testclinic_unsigned_long_converter(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var a uint64 = 12
	var b uint64 = 34
	var c uint64 = 56

	if !_PyArg_CheckPositional(ts, "unsigned_long_converter", nargs, 0, 3) {
		goto exit
	}
	if nargs < 1 {
		goto skip_optional
	}
	if _PyLong_UnsignedLong_Converter(ts, args[0], &a) == 0 {
		goto exit
	}
	if nargs < 2 {
		goto skip_optional
	}
	if _PyLong_UnsignedLong_Converter(ts, args[1], &b) == 0 {
		goto exit
	}
	if nargs < 3 {
		goto skip_optional
	}
	if !PyIndex_Check(args[2]) {
		_PyArg_BadArgument(ts, "unsigned_long_converter", "argument 3", "int", args[2])
		goto exit
	}
	{
		_bytes := PyLong_AsNativeBytes(ts, args[2], memSlice(unsafe.Pointer(&c), 8),
			Py_ASNATIVEBYTES_NATIVE_ENDIAN|
				Py_ASNATIVEBYTES_ALLOW_INDEX|
				Py_ASNATIVEBYTES_UNSIGNED_BUFFER)
		if _bytes < 0 {
			goto exit
		}
		if _bytes > 8 {
			if PyErr_WarnEx(ts, PyExc_DeprecationWarning, "integer value out of range", 1) < 0 {
				goto exit
			}
		}
	}
skip_optional:
	return_value = testclinic_unsigned_long_converter_impl(ts, module, a, b, c)

exit:
	return return_value
}

func testclinic_unsigned_long_converter_impl(ts *ThreadState, module Value, a, b, c uint64) Value {
	return testclinic_RETURN_PACKED_ARGS(ts,
		PyLong_FromUnsignedLong(a),
		PyLong_FromUnsignedLong(b),
		PyLong_FromUnsignedLong(c),
	)
}

const testclinic_long_long_converter_doc = "long_long_converter($module, a=12, /)\n" +
	"--\n" +
	"\n"

func testclinic_long_long_converter(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var a int64 = 12

	if !_PyArg_CheckPositional(ts, "long_long_converter", nargs, 0, 1) {
		goto exit
	}
	if nargs < 1 {
		goto skip_optional
	}
	a = PyLong_AsLongLong(ts, args[0])
	if a == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
skip_optional:
	return_value = testclinic_long_long_converter_impl(ts, module, a)

exit:
	return return_value
}

func testclinic_long_long_converter_impl(ts *ThreadState, module Value, a int64) Value {
	return testclinic_RETURN_PACKED_ARGS(ts,
		PyLong_FromLongLong(a),
	)
}

const testclinic_unsigned_long_long_converter_doc = "unsigned_long_long_converter($module, a=12, b=34, c=56, /)\n" +
	"--\n" +
	"\n"

func testclinic_unsigned_long_long_converter(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var a uint64 = 12
	var b uint64 = 34
	var c uint64 = 56

	if !_PyArg_CheckPositional(ts, "unsigned_long_long_converter", nargs, 0, 3) {
		goto exit
	}
	if nargs < 1 {
		goto skip_optional
	}
	if _PyLong_UnsignedLongLong_Converter(ts, args[0], &a) == 0 {
		goto exit
	}
	if nargs < 2 {
		goto skip_optional
	}
	if _PyLong_UnsignedLongLong_Converter(ts, args[1], &b) == 0 {
		goto exit
	}
	if nargs < 3 {
		goto skip_optional
	}
	if !PyIndex_Check(args[2]) {
		_PyArg_BadArgument(ts, "unsigned_long_long_converter", "argument 3", "int", args[2])
		goto exit
	}
	{
		_bytes := PyLong_AsNativeBytes(ts, args[2], memSlice(unsafe.Pointer(&c), 8),
			Py_ASNATIVEBYTES_NATIVE_ENDIAN|
				Py_ASNATIVEBYTES_ALLOW_INDEX|
				Py_ASNATIVEBYTES_UNSIGNED_BUFFER)
		if _bytes < 0 {
			goto exit
		}
		if _bytes > 8 {
			if PyErr_WarnEx(ts, PyExc_DeprecationWarning, "integer value out of range", 1) < 0 {
				goto exit
			}
		}
	}
skip_optional:
	return_value = testclinic_unsigned_long_long_converter_impl(ts, module, a, b, c)

exit:
	return return_value
}

func testclinic_unsigned_long_long_converter_impl(ts *ThreadState, module Value, a, b, c uint64) Value {
	return testclinic_RETURN_PACKED_ARGS(ts,
		PyLong_FromUnsignedLongLong(a),
		PyLong_FromUnsignedLongLong(b),
		PyLong_FromUnsignedLongLong(c),
	)
}

const testclinic_py_ssize_t_converter_doc = "py_ssize_t_converter($module, a=12, b=34, c=56, d=78, e=90, f=-12,\n" +
	"                     g=-34, /)\n" +
	"--\n" +
	"\n"

func testclinic_py_ssize_t_converter(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	a := 12
	b := 34
	c := 56
	d := 78
	e := 90
	f := -12
	g := -34

	if !_PyArg_CheckPositional(ts, "py_ssize_t_converter", nargs, 0, 7) {
		goto exit
	}
	if nargs < 1 {
		goto skip_optional
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args[0])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		a = ival
	}
	if nargs < 2 {
		goto skip_optional
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args[1])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		b = ival
	}
	if nargs < 3 {
		goto skip_optional
	}
	if _Py_convert_optional_to_ssize_t(ts, args[2], &c) == 0 {
		goto exit
	}
	if nargs < 4 {
		goto skip_optional
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args[3])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		d = ival
		if d < 0 {
			PyErr_SetString(ts, PyExc_ValueError, "d cannot be negative")
			goto exit
		}
	}
	if nargs < 5 {
		goto skip_optional
	}
	if _Py_convert_optional_to_non_negative_ssize_t(ts, args[4], &e) == 0 {
		goto exit
	}
	if nargs < 6 {
		goto skip_optional
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args[5])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		f = ival
		if f < 0 {
			PyErr_SetString(ts, PyExc_ValueError, "f cannot be negative")
			goto exit
		}
	}
	if nargs < 7 {
		goto skip_optional
	}
	if _Py_convert_optional_to_non_negative_ssize_t(ts, args[6], &g) == 0 {
		goto exit
	}
skip_optional:
	return_value = testclinic_py_ssize_t_converter_impl(ts, module, a, b, c, d, e, f, g)

exit:
	return return_value
}

func testclinic_py_ssize_t_converter_impl(ts *ThreadState, module Value, a, b, c, d, e, f, g int) Value {
	return testclinic_RETURN_PACKED_ARGS(ts,
		PyLong_FromSsize_t(a),
		PyLong_FromSsize_t(b),
		PyLong_FromSsize_t(c),
		PyLong_FromSsize_t(d),
		PyLong_FromSsize_t(e),
		PyLong_FromSsize_t(f),
		PyLong_FromSsize_t(g),
	)
}

const testclinic_slice_index_converter_doc = "slice_index_converter($module, a=12, b=34, c=56, /)\n" +
	"--\n" +
	"\n"

func testclinic_slice_index_converter(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	a := 12
	b := 34
	c := 56

	if !_PyArg_CheckPositional(ts, "slice_index_converter", nargs, 0, 3) {
		goto exit
	}
	if nargs < 1 {
		goto skip_optional
	}
	if !_PyEval_SliceIndex(ts, args[0], &a) {
		goto exit
	}
	if nargs < 2 {
		goto skip_optional
	}
	if !_PyEval_SliceIndexNotNone(ts, args[1], &b) {
		goto exit
	}
	if nargs < 3 {
		goto skip_optional
	}
	if !_PyEval_SliceIndex(ts, args[2], &c) {
		goto exit
	}
skip_optional:
	return_value = testclinic_slice_index_converter_impl(ts, module, a, b, c)

exit:
	return return_value
}

func testclinic_slice_index_converter_impl(ts *ThreadState, module Value, a, b, c int) Value {
	return testclinic_RETURN_PACKED_ARGS(ts,
		PyLong_FromSsize_t(a),
		PyLong_FromSsize_t(b),
		PyLong_FromSsize_t(c),
	)
}

const testclinic_size_t_converter_doc = "size_t_converter($module, a=12, /)\n" +
	"--\n" +
	"\n"

func testclinic_size_t_converter(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var a uint = 12

	if !_PyArg_CheckPositional(ts, "size_t_converter", nargs, 0, 1) {
		goto exit
	}
	if nargs < 1 {
		goto skip_optional
	}
	if _PyLong_Size_t_Converter(ts, args[0], &a) == 0 {
		goto exit
	}
skip_optional:
	return_value = testclinic_size_t_converter_impl(ts, module, a)

exit:
	return return_value
}

func testclinic_size_t_converter_impl(ts *ThreadState, module Value, a uint) Value {
	return testclinic_RETURN_PACKED_ARGS(ts,
		PyLong_FromSize_t(a),
	)
}

const testclinic_float_converter_doc = "float_converter($module, a=12.5, /)\n" +
	"--\n" +
	"\n"

func testclinic_float_converter(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var a float32 = 12.5

	if !_PyArg_CheckPositional(ts, "float_converter", nargs, 0, 1) {
		goto exit
	}
	if nargs < 1 {
		goto skip_optional
	}
	if PyFloat_CheckExact(args[0]) {
		a = float32(PyFloat_AS_DOUBLE(args[0]))
	} else {
		a = float32(PyFloat_AsDouble(ts, args[0]))
		if a == -1.0 && PyErr_Occurred(ts) != nil {
			goto exit
		}
	}
skip_optional:
	return_value = testclinic_float_converter_impl(ts, module, a)

exit:
	return return_value
}

func testclinic_float_converter_impl(ts *ThreadState, module Value, a float32) Value {
	return testclinic_RETURN_PACKED_ARGS(ts,
		PyFloat_FromDouble(float64(a)),
	)
}

const testclinic_double_converter_doc = "double_converter($module, a=12.5, /)\n" +
	"--\n" +
	"\n"

func testclinic_double_converter(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	a := 12.5

	if !_PyArg_CheckPositional(ts, "double_converter", nargs, 0, 1) {
		goto exit
	}
	if nargs < 1 {
		goto skip_optional
	}
	if PyFloat_CheckExact(args[0]) {
		a = PyFloat_AS_DOUBLE(args[0])
	} else {
		a = PyFloat_AsDouble(ts, args[0])
		if a == -1.0 && PyErr_Occurred(ts) != nil {
			goto exit
		}
	}
skip_optional:
	return_value = testclinic_double_converter_impl(ts, module, a)

exit:
	return return_value
}

func testclinic_double_converter_impl(ts *ThreadState, module Value, a float64) Value {
	return testclinic_RETURN_PACKED_ARGS(ts,
		PyFloat_FromDouble(a),
	)
}

const testclinic_py_complex_converter_doc = "py_complex_converter($module, a, /)\n" +
	"--\n" +
	"\n"

func testclinic_py_complex_converter(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var a Py_complex

	a = PyComplex_AsCComplex(ts, arg)
	if PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = testclinic_py_complex_converter_impl(ts, module, a)

exit:
	return return_value
}

func testclinic_py_complex_converter_impl(ts *ThreadState, module Value, a Py_complex) Value {
	return testclinic_RETURN_PACKED_ARGS(ts,
		PyComplex_FromCComplex(a),
	)
}

const testclinic_str_converter_doc = "str_converter($module, a='a', b='b', c='c', /)\n" +
	"--\n" +
	"\n"

func testclinic_str_converter(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	a := "a"
	b := "b"
	c := "c"
	var c_length int

	if !_PyArg_ParseStack(ts, args, "|sys#:str_converter", &a, &b, &c, &c_length) {
		goto exit
	}
	return_value = testclinic_str_converter_impl(ts, module, a, b, c, c_length)

exit:
	return return_value
}

func testclinic_str_converter_impl(ts *ThreadState, module Value, a, b, c string, c_length int) Value {
	return testclinic_str_converter_result(ts, a, b, c, c_length)
}

const testclinic_str_converter_encoding_doc = "str_converter_encoding($module, a, b, c, /)\n" +
	"--\n" +
	"\n"

func testclinic_str_converter_encoding(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	var a string
	var b string
	var c string
	var c_length int

	if !_PyArg_ParseStack(ts, args, "esetet#:str_converter_encoding", cstr("idna"), &a, cstr("idna"), &b, cstr("idna"), &c, &c_length) {
		goto exit
	}
	return_value = testclinic_str_converter_encoding_impl(ts, module, a, b, c, c_length)

exit:
	return return_value
}

func testclinic_str_converter_encoding_impl(ts *ThreadState, module Value, a, b, c string, c_length int) Value {
	return testclinic_str_converter_result(ts, a, b, c, c_length)
}

const testclinic_py_buffer_converter_doc = "py_buffer_converter($module, a, b, /)\n" +
	"--\n" +
	"\n"

func testclinic_py_buffer_converter(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	var a Py_buffer
	var b Py_buffer

	if !_PyArg_ParseStack(ts, args, "z*w*:py_buffer_converter", &a, &b) {
		goto exit
	}
	return_value = testclinic_py_buffer_converter_impl(ts, module, &a, &b)

exit:
	// Cleanup for a
	if !a.Obj.IsNULL() {
		PyBuffer_Release(ts, &a)
	}
	// Cleanup for b
	if !b.Obj.IsNULL() {
		PyBuffer_Release(ts, &b)
	}

	return return_value
}

func testclinic_py_buffer_converter_impl(ts *ThreadState, module Value, a, b *Py_buffer) Value {
	return testclinic_RETURN_PACKED_ARGS(ts,
		testclinic_bytes_from_buffer(ts, a),
		testclinic_bytes_from_buffer(ts, b),
	)
}

const testclinic_keywords_doc = "keywords($module, /, a, b)\n" +
	"--\n" +
	"\n"

var testclinic_keywords_parser = _PyArg_Parser{
	keywords: []string{"a", "b"},
	fname:    "keywords",
}

func testclinic_keywords(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [2]Value
	var a Value
	var b Value

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_keywords_parser, 2, 2, 0, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	a = args[0]
	b = args[1]
	return_value = testclinic_keywords_impl(ts, module, a, b)

exit:
	return return_value
}

func testclinic_keywords_impl(ts *ThreadState, module, a, b Value) Value {
	return testclinic_pack_arguments_newref(ts, a, b)
}

const testclinic_keywords_kwonly_doc = "keywords_kwonly($module, /, a, *, b)\n" +
	"--\n" +
	"\n"

var testclinic_keywords_kwonly_parser = _PyArg_Parser{
	keywords: []string{"a", "b"},
	fname:    "keywords_kwonly",
}

func testclinic_keywords_kwonly(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [2]Value
	var a Value
	var b Value

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_keywords_kwonly_parser, 1, 1, 1, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	a = args[0]
	b = args[1]
	return_value = testclinic_keywords_kwonly_impl(ts, module, a, b)

exit:
	return return_value
}

func testclinic_keywords_kwonly_impl(ts *ThreadState, module, a, b Value) Value {
	return testclinic_pack_arguments_newref(ts, a, b)
}

const testclinic_keywords_opt_doc = "keywords_opt($module, /, a, b=None, c=None)\n" +
	"--\n" +
	"\n"

var testclinic_keywords_opt_parser = _PyArg_Parser{
	keywords: []string{"a", "b", "c"},
	fname:    "keywords_opt",
}

func testclinic_keywords_opt(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [3]Value
	noptargs := len(args) - 1 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 1
	var a Value
	b := Py_None
	c := Py_None

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_keywords_opt_parser, 1, 3, 0, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	a = args[0]
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[1].IsNULL() {
		b = args[1]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	c = args[2]
skip_optional_pos:
	return_value = testclinic_keywords_opt_impl(ts, module, a, b, c)

exit:
	return return_value
}

func testclinic_keywords_opt_impl(ts *ThreadState, module, a, b, c Value) Value {
	return testclinic_pack_arguments_newref(ts, a, b, c)
}

const testclinic_keywords_opt_kwonly_doc = "keywords_opt_kwonly($module, /, a, b=None, *, c=None, d=None)\n" +
	"--\n" +
	"\n"

var testclinic_keywords_opt_kwonly_parser = _PyArg_Parser{
	keywords: []string{"a", "b", "c", "d"},
	fname:    "keywords_opt_kwonly",
}

func testclinic_keywords_opt_kwonly(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [4]Value
	noptargs := len(args) - 1 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 1
	var a Value
	b := Py_None
	c := Py_None
	d := Py_None

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_keywords_opt_kwonly_parser, 1, 2, 0, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	a = args[0]
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[1].IsNULL() {
		b = args[1]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
skip_optional_pos:
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if !args[2].IsNULL() {
		c = args[2]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	d = args[3]
skip_optional_kwonly:
	return_value = testclinic_keywords_opt_kwonly_impl(ts, module, a, b, c, d)

exit:
	return return_value
}

func testclinic_keywords_opt_kwonly_impl(ts *ThreadState, module, a, b, c, d Value) Value {
	return testclinic_pack_arguments_newref(ts, a, b, c, d)
}

const testclinic_keywords_kwonly_opt_doc = "keywords_kwonly_opt($module, /, a, *, b=None, c=None)\n" +
	"--\n" +
	"\n"

var testclinic_keywords_kwonly_opt_parser = _PyArg_Parser{
	keywords: []string{"a", "b", "c"},
	fname:    "keywords_kwonly_opt",
}

func testclinic_keywords_kwonly_opt(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [3]Value
	noptargs := len(args) - 1 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 1
	var a Value
	b := Py_None
	c := Py_None

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_keywords_kwonly_opt_parser, 1, 1, 0, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	a = args[0]
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if !args[1].IsNULL() {
		b = args[1]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	c = args[2]
skip_optional_kwonly:
	return_value = testclinic_keywords_kwonly_opt_impl(ts, module, a, b, c)

exit:
	return return_value
}

func testclinic_keywords_kwonly_opt_impl(ts *ThreadState, module, a, b, c Value) Value {
	return testclinic_pack_arguments_newref(ts, a, b, c)
}

const testclinic_posonly_keywords_doc = "posonly_keywords($module, a, /, b)\n" +
	"--\n" +
	"\n"

var testclinic_posonly_keywords_parser = _PyArg_Parser{
	keywords: []string{"", "b"},
	fname:    "posonly_keywords",
}

func testclinic_posonly_keywords(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [2]Value
	var a Value
	var b Value

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_posonly_keywords_parser, 2, 2, 0, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	a = args[0]
	b = args[1]
	return_value = testclinic_posonly_keywords_impl(ts, module, a, b)

exit:
	return return_value
}

func testclinic_posonly_keywords_impl(ts *ThreadState, module, a, b Value) Value {
	return testclinic_pack_arguments_newref(ts, a, b)
}

const testclinic_posonly_kwonly_doc = "posonly_kwonly($module, a, /, *, b)\n" +
	"--\n" +
	"\n"

var testclinic_posonly_kwonly_parser = _PyArg_Parser{
	keywords: []string{"", "b"},
	fname:    "posonly_kwonly",
}

func testclinic_posonly_kwonly(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [2]Value
	var a Value
	var b Value

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_posonly_kwonly_parser, 1, 1, 1, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	a = args[0]
	b = args[1]
	return_value = testclinic_posonly_kwonly_impl(ts, module, a, b)

exit:
	return return_value
}

func testclinic_posonly_kwonly_impl(ts *ThreadState, module, a, b Value) Value {
	return testclinic_pack_arguments_newref(ts, a, b)
}

const testclinic_posonly_keywords_kwonly_doc = "posonly_keywords_kwonly($module, a, /, b, *, c)\n" +
	"--\n" +
	"\n"

var testclinic_posonly_keywords_kwonly_parser = _PyArg_Parser{
	keywords: []string{"", "b", "c"},
	fname:    "posonly_keywords_kwonly",
}

func testclinic_posonly_keywords_kwonly(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [3]Value
	var a Value
	var b Value
	var c Value

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_posonly_keywords_kwonly_parser, 2, 2, 1, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	a = args[0]
	b = args[1]
	c = args[2]
	return_value = testclinic_posonly_keywords_kwonly_impl(ts, module, a, b, c)

exit:
	return return_value
}

func testclinic_posonly_keywords_kwonly_impl(ts *ThreadState, module, a, b, c Value) Value {
	return testclinic_pack_arguments_newref(ts, a, b, c)
}

const testclinic_posonly_keywords_opt_doc = "posonly_keywords_opt($module, a, /, b, c=None, d=None)\n" +
	"--\n" +
	"\n"

var testclinic_posonly_keywords_opt_parser = _PyArg_Parser{
	keywords: []string{"", "b", "c", "d"},
	fname:    "posonly_keywords_opt",
}

func testclinic_posonly_keywords_opt(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [4]Value
	noptargs := len(args) - 2 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 2
	var a Value
	var b Value
	c := Py_None
	d := Py_None

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_posonly_keywords_opt_parser, 2, 4, 0, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	a = args[0]
	b = args[1]
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[2].IsNULL() {
		c = args[2]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	d = args[3]
skip_optional_pos:
	return_value = testclinic_posonly_keywords_opt_impl(ts, module, a, b, c, d)

exit:
	return return_value
}

func testclinic_posonly_keywords_opt_impl(ts *ThreadState, module, a, b, c, d Value) Value {
	return testclinic_pack_arguments_newref(ts, a, b, c, d)
}

const testclinic_posonly_opt_keywords_opt_doc = "posonly_opt_keywords_opt($module, a, b=None, /, c=None, d=None)\n" +
	"--\n" +
	"\n"

var testclinic_posonly_opt_keywords_opt_parser = _PyArg_Parser{
	keywords: []string{"", "", "c", "d"},
	fname:    "posonly_opt_keywords_opt",
}

func testclinic_posonly_opt_keywords_opt(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [4]Value
	noptargs := len(args) - 1 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 1
	var a Value
	b := Py_None
	c := Py_None
	d := Py_None

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_posonly_opt_keywords_opt_parser, 1, 4, 0, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	a = args[0]
	if nargs < 2 {
		goto skip_optional_posonly
	}
	noptargs--
	b = args[1]
skip_optional_posonly:
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[2].IsNULL() {
		c = args[2]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	d = args[3]
skip_optional_pos:
	return_value = testclinic_posonly_opt_keywords_opt_impl(ts, module, a, b, c, d)

exit:
	return return_value
}

func testclinic_posonly_opt_keywords_opt_impl(ts *ThreadState, module, a, b, c, d Value) Value {
	return testclinic_pack_arguments_newref(ts, a, b, c, d)
}

const testclinic_posonly_kwonly_opt_doc = "posonly_kwonly_opt($module, a, /, *, b, c=None, d=None)\n" +
	"--\n" +
	"\n"

var testclinic_posonly_kwonly_opt_parser = _PyArg_Parser{
	keywords: []string{"", "b", "c", "d"},
	fname:    "posonly_kwonly_opt",
}

func testclinic_posonly_kwonly_opt(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [4]Value
	noptargs := len(args) - 2 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 2
	var a Value
	var b Value
	c := Py_None
	d := Py_None

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_posonly_kwonly_opt_parser, 1, 1, 1, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	a = args[0]
	b = args[1]
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if !args[2].IsNULL() {
		c = args[2]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	d = args[3]
skip_optional_kwonly:
	return_value = testclinic_posonly_kwonly_opt_impl(ts, module, a, b, c, d)

exit:
	return return_value
}

func testclinic_posonly_kwonly_opt_impl(ts *ThreadState, module, a, b, c, d Value) Value {
	return testclinic_pack_arguments_newref(ts, a, b, c, d)
}

const testclinic_posonly_opt_kwonly_opt_doc = "posonly_opt_kwonly_opt($module, a, b=None, /, *, c=None, d=None)\n" +
	"--\n" +
	"\n"

var testclinic_posonly_opt_kwonly_opt_parser = _PyArg_Parser{
	keywords: []string{"", "", "c", "d"},
	fname:    "posonly_opt_kwonly_opt",
}

func testclinic_posonly_opt_kwonly_opt(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [4]Value
	noptargs := len(args) - 1 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 1
	var a Value
	b := Py_None
	c := Py_None
	d := Py_None

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_posonly_opt_kwonly_opt_parser, 1, 2, 0, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	a = args[0]
	if nargs < 2 {
		goto skip_optional_posonly
	}
	noptargs--
	b = args[1]
skip_optional_posonly:
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if !args[2].IsNULL() {
		c = args[2]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	d = args[3]
skip_optional_kwonly:
	return_value = testclinic_posonly_opt_kwonly_opt_impl(ts, module, a, b, c, d)

exit:
	return return_value
}

func testclinic_posonly_opt_kwonly_opt_impl(ts *ThreadState, module, a, b, c, d Value) Value {
	return testclinic_pack_arguments_newref(ts, a, b, c, d)
}

const testclinic_posonly_keywords_kwonly_opt_doc = "posonly_keywords_kwonly_opt($module, a, /, b, *, c, d=None, e=None)\n" +
	"--\n" +
	"\n"

var testclinic_posonly_keywords_kwonly_opt_parser = _PyArg_Parser{
	keywords: []string{"", "b", "c", "d", "e"},
	fname:    "posonly_keywords_kwonly_opt",
}

func testclinic_posonly_keywords_kwonly_opt(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [5]Value
	noptargs := len(args) - 3 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 3
	var a Value
	var b Value
	var c Value
	d := Py_None
	e := Py_None

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_posonly_keywords_kwonly_opt_parser, 2, 2, 1, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	a = args[0]
	b = args[1]
	c = args[2]
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if !args[3].IsNULL() {
		d = args[3]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	e = args[4]
skip_optional_kwonly:
	return_value = testclinic_posonly_keywords_kwonly_opt_impl(ts, module, a, b, c, d, e)

exit:
	return return_value
}

func testclinic_posonly_keywords_kwonly_opt_impl(ts *ThreadState, module, a, b, c, d, e Value) Value {
	return testclinic_pack_arguments_newref(ts, a, b, c, d, e)
}

const testclinic_posonly_keywords_opt_kwonly_opt_doc = "posonly_keywords_opt_kwonly_opt($module, a, /, b, c=None, *, d=None,\n" +
	"                                e=None)\n" +
	"--\n" +
	"\n"

var testclinic_posonly_keywords_opt_kwonly_opt_parser = _PyArg_Parser{
	keywords: []string{"", "b", "c", "d", "e"},
	fname:    "posonly_keywords_opt_kwonly_opt",
}

func testclinic_posonly_keywords_opt_kwonly_opt(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [5]Value
	noptargs := len(args) - 2 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 2
	var a Value
	var b Value
	c := Py_None
	d := Py_None
	e := Py_None

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_posonly_keywords_opt_kwonly_opt_parser, 2, 3, 0, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	a = args[0]
	b = args[1]
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[2].IsNULL() {
		c = args[2]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
skip_optional_pos:
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if !args[3].IsNULL() {
		d = args[3]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	e = args[4]
skip_optional_kwonly:
	return_value = testclinic_posonly_keywords_opt_kwonly_opt_impl(ts, module, a, b, c, d, e)

exit:
	return return_value
}

func testclinic_posonly_keywords_opt_kwonly_opt_impl(ts *ThreadState, module, a, b, c, d, e Value) Value {
	return testclinic_pack_arguments_newref(ts, a, b, c, d, e)
}

const testclinic_posonly_opt_keywords_opt_kwonly_opt_doc = "posonly_opt_keywords_opt_kwonly_opt($module, a, b=None, /, c=None, *,\n" +
	"                                    d=None)\n" +
	"--\n" +
	"\n"

var testclinic_posonly_opt_keywords_opt_kwonly_opt_parser = _PyArg_Parser{
	keywords: []string{"", "", "c", "d"},
	fname:    "posonly_opt_keywords_opt_kwonly_opt",
}

func testclinic_posonly_opt_keywords_opt_kwonly_opt(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [4]Value
	noptargs := len(args) - 1 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 1
	var a Value
	b := Py_None
	c := Py_None
	d := Py_None

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_posonly_opt_keywords_opt_kwonly_opt_parser, 1, 3, 0, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	a = args[0]
	if nargs < 2 {
		goto skip_optional_posonly
	}
	noptargs--
	b = args[1]
skip_optional_posonly:
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[2].IsNULL() {
		c = args[2]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
skip_optional_pos:
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	d = args[3]
skip_optional_kwonly:
	return_value = testclinic_posonly_opt_keywords_opt_kwonly_opt_impl(ts, module, a, b, c, d)

exit:
	return return_value
}

func testclinic_posonly_opt_keywords_opt_kwonly_opt_impl(ts *ThreadState, module, a, b, c, d Value) Value {
	return testclinic_pack_arguments_newref(ts, a, b, c, d)
}

const testclinic_keyword_only_parameter_doc = "keyword_only_parameter($module, /, *, a)\n" +
	"--\n" +
	"\n"

var testclinic_keyword_only_parameter_parser = _PyArg_Parser{
	keywords: []string{"a"},
	fname:    "keyword_only_parameter",
}

func testclinic_keyword_only_parameter(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [1]Value
	var a Value

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_keyword_only_parameter_parser, 0, 0, 1, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	a = args[0]
	return_value = testclinic_keyword_only_parameter_impl(ts, module, a)

exit:
	return return_value
}

func testclinic_keyword_only_parameter_impl(ts *ThreadState, module, a Value) Value {
	return testclinic_pack_arguments_newref(ts, a)
}

const testclinic_varpos_doc = "varpos($module, /, *args)\n" +
	"--\n" +
	"\n"

func testclinic_varpos(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var __clinic_args Value

	__clinic_args = _PyTuple_FromArray(args[:nargs]).value()
	if __clinic_args.IsNULL() {
		goto exit
	}
	return_value = testclinic_varpos_impl(ts, module, __clinic_args)

exit:

	return return_value
}

func testclinic_varpos_impl(ts *ThreadState, module, args Value) Value {
	return args
}

const testclinic_posonly_varpos_doc = "posonly_varpos($module, a, b, /, *args)\n" +
	"--\n" +
	"\n"

func testclinic_posonly_varpos(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var a Value
	var b Value
	var __clinic_args Value

	if !_PyArg_CheckPositional(ts, "posonly_varpos", nargs, 2, math.MaxInt) {
		goto exit
	}
	a = args[0]
	b = args[1]
	__clinic_args = _PyTuple_FromArray(args[2:nargs]).value()
	if __clinic_args.IsNULL() {
		goto exit
	}
	return_value = testclinic_posonly_varpos_impl(ts, module, a, b, __clinic_args)

exit:

	return return_value
}

func testclinic_posonly_varpos_impl(ts *ThreadState, module, a, b, args Value) Value {
	return testclinic_pack_arguments_newref(ts, a, b, args)
}

const testclinic_posonly_req_opt_varpos_doc = "posonly_req_opt_varpos($module, a, b=False, /, *args)\n" +
	"--\n" +
	"\n"

func testclinic_posonly_req_opt_varpos(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var a Value
	b := Py_False
	var __clinic_args Value

	if !_PyArg_CheckPositional(ts, "posonly_req_opt_varpos", nargs, 1, math.MaxInt) {
		goto exit
	}
	a = args[0]
	if nargs < 2 {
		goto skip_optional
	}
	b = args[1]
skip_optional:
	if nargs > 2 {
		__clinic_args = _PyTuple_FromArray(args[2:nargs]).value()
	} else {
		__clinic_args = PyTuple_New(0).value()
	}
	if __clinic_args.IsNULL() {
		goto exit
	}
	return_value = testclinic_posonly_req_opt_varpos_impl(ts, module, a, b, __clinic_args)

exit:

	return return_value
}

func testclinic_posonly_req_opt_varpos_impl(ts *ThreadState, module, a, b, args Value) Value {
	return testclinic_pack_arguments_newref(ts, a, b, args)
}

const testclinic_posonly_poskw_varpos_doc = "posonly_poskw_varpos($module, a, /, b, *args)\n" +
	"--\n" +
	"\n"

var testclinic_posonly_poskw_varpos_parser = _PyArg_Parser{
	keywords: []string{"", "b"},
	fname:    "posonly_poskw_varpos",
}

func testclinic_posonly_poskw_varpos(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [2]Value
	var fastargs []Value
	var a Value
	var b Value
	var __clinic_args Value

	fastargs = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_posonly_poskw_varpos_parser, 2, 2, 0, true, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	a = fastargs[0]
	b = fastargs[1]
	if nargs > 2 {
		__clinic_args = _PyTuple_FromArray(args[2:nargs]).value()
	} else {
		__clinic_args = PyTuple_New(0).value()
	}
	if __clinic_args.IsNULL() {
		goto exit
	}
	return_value = testclinic_posonly_poskw_varpos_impl(ts, module, a, b, __clinic_args)

exit:

	return return_value
}

func testclinic_posonly_poskw_varpos_impl(ts *ThreadState, module, a, b, args Value) Value {
	return testclinic_pack_arguments_newref(ts, a, b, args)
}

const testclinic_poskw_varpos_doc = "poskw_varpos($module, /, a, *args)\n" +
	"--\n" +
	"\n"

var testclinic_poskw_varpos_parser = _PyArg_Parser{
	keywords: []string{"a"},
	fname:    "poskw_varpos",
}

func testclinic_poskw_varpos(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [1]Value
	var fastargs []Value
	var a Value
	var __clinic_args Value

	fastargs = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_poskw_varpos_parser, 1, 1, 0, true, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	a = fastargs[0]
	if nargs > 1 {
		__clinic_args = _PyTuple_FromArray(args[1:nargs]).value()
	} else {
		__clinic_args = PyTuple_New(0).value()
	}
	if __clinic_args.IsNULL() {
		goto exit
	}
	return_value = testclinic_poskw_varpos_impl(ts, module, a, __clinic_args)

exit:

	return return_value
}

func testclinic_poskw_varpos_impl(ts *ThreadState, module, a, args Value) Value {
	return testclinic_pack_arguments_newref(ts, a, args)
}

const testclinic_poskw_varpos_kwonly_opt_doc = "poskw_varpos_kwonly_opt($module, /, a, *args, b=False)\n" +
	"--\n" +
	"\n"

var testclinic_poskw_varpos_kwonly_opt_parser = _PyArg_Parser{
	keywords: []string{"a", "b"},
	fname:    "poskw_varpos_kwonly_opt",
}

func testclinic_poskw_varpos_kwonly_opt(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [2]Value
	var fastargs []Value
	noptargs := min(nargs, 1) + (len(args) - nargs) - 1 // min(nargs, 1) + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 1
	var a Value
	var __clinic_args Value
	b := 0

	fastargs = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_poskw_varpos_kwonly_opt_parser, 1, 1, 0, true, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	a = fastargs[0]
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	b = PyObject_IsTrue(ts, fastargs[1])
	if b < 0 {
		goto exit
	}
skip_optional_kwonly:
	if nargs > 1 {
		__clinic_args = _PyTuple_FromArray(args[1:nargs]).value()
	} else {
		__clinic_args = PyTuple_New(0).value()
	}
	if __clinic_args.IsNULL() {
		goto exit
	}
	return_value = testclinic_poskw_varpos_kwonly_opt_impl(ts, module, a, __clinic_args, b)

exit:

	return return_value
}

func testclinic_poskw_varpos_kwonly_opt_impl(ts *ThreadState, module, a, args Value, b int) Value {
	return testclinic_pack_arguments_newref(ts, a, args, PyBool_FromLong(b != 0))
}

const testclinic_poskw_varpos_kwonly_opt2_doc = "poskw_varpos_kwonly_opt2($module, /, a, *args, b=False, c=False)\n" +
	"--\n" +
	"\n"

var testclinic_poskw_varpos_kwonly_opt2_parser = _PyArg_Parser{
	keywords: []string{"a", "b", "c"},
	fname:    "poskw_varpos_kwonly_opt2",
}

func testclinic_poskw_varpos_kwonly_opt2(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [3]Value
	var fastargs []Value
	noptargs := min(nargs, 1) + (len(args) - nargs) - 1 // min(nargs, 1) + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 1
	var a Value
	var __clinic_args Value
	b := Py_False
	c := Py_False

	fastargs = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_poskw_varpos_kwonly_opt2_parser, 1, 1, 0, true, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	a = fastargs[0]
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if !fastargs[1].IsNULL() {
		b = fastargs[1]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	c = fastargs[2]
skip_optional_kwonly:
	if nargs > 1 {
		__clinic_args = _PyTuple_FromArray(args[1:nargs]).value()
	} else {
		__clinic_args = PyTuple_New(0).value()
	}
	if __clinic_args.IsNULL() {
		goto exit
	}
	return_value = testclinic_poskw_varpos_kwonly_opt2_impl(ts, module, a, __clinic_args, b, c)

exit:

	return return_value
}

func testclinic_poskw_varpos_kwonly_opt2_impl(ts *ThreadState, module, a, args, b, c Value) Value {
	return testclinic_pack_arguments_newref(ts, a, args, b, c)
}

const testclinic_varpos_kwonly_opt_doc = "varpos_kwonly_opt($module, /, *args, b=False)\n" +
	"--\n" +
	"\n"

var testclinic_varpos_kwonly_opt_parser = _PyArg_Parser{
	keywords: []string{"b"},
	fname:    "varpos_kwonly_opt",
}

func testclinic_varpos_kwonly_opt(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [1]Value
	var fastargs []Value
	noptargs := 0 + (len(args) - nargs) - 0 // 0 + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 0
	var __clinic_args Value
	b := Py_False

	fastargs = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_varpos_kwonly_opt_parser, 0, 0, 0, true, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	b = fastargs[0]
skip_optional_kwonly:
	__clinic_args = _PyTuple_FromArray(args[:nargs]).value()
	if __clinic_args.IsNULL() {
		goto exit
	}
	return_value = testclinic_varpos_kwonly_opt_impl(ts, module, __clinic_args, b)

exit:

	return return_value
}

func testclinic_varpos_kwonly_opt_impl(ts *ThreadState, module, args, b Value) Value {
	return testclinic_pack_arguments_newref(ts, args, b)
}

const testclinic_varpos_kwonly_req_opt_doc = "varpos_kwonly_req_opt($module, /, *args, a, b=False, c=False)\n" +
	"--\n" +
	"\n"

var testclinic_varpos_kwonly_req_opt_parser = _PyArg_Parser{
	keywords: []string{"a", "b", "c"},
	fname:    "varpos_kwonly_req_opt",
}

func testclinic_varpos_kwonly_req_opt(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [3]Value
	var fastargs []Value
	noptargs := 0 + (len(args) - nargs) - 1 // 0 + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 1
	var __clinic_args Value
	var a Value
	b := Py_False
	c := Py_False

	fastargs = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_varpos_kwonly_req_opt_parser, 0, 0, 1, true, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	a = fastargs[0]
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if !fastargs[1].IsNULL() {
		b = fastargs[1]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	c = fastargs[2]
skip_optional_kwonly:
	__clinic_args = _PyTuple_FromArray(args[:nargs]).value()
	if __clinic_args.IsNULL() {
		goto exit
	}
	return_value = testclinic_varpos_kwonly_req_opt_impl(ts, module, __clinic_args, a, b, c)

exit:

	return return_value
}

func testclinic_varpos_kwonly_req_opt_impl(ts *ThreadState, module, args, a, b, c Value) Value {
	return testclinic_pack_arguments_newref(ts, args, a, b, c)
}

const testclinic_varpos_array_doc = "varpos_array($module, /, *args)\n" +
	"--\n" +
	"\n"

func testclinic_varpos_array(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	var __clinic_args []Value

	__clinic_args = args
	return_value = testclinic_varpos_array_impl(ts, module, __clinic_args)

	return return_value
}

func testclinic_varpos_array_impl(ts *ThreadState, module Value, args []Value) Value {
	return _PyTuple_FromArray(args).value()
}

const testclinic_posonly_varpos_array_doc = "posonly_varpos_array($module, a, b, /, *args)\n" +
	"--\n" +
	"\n"

func testclinic_posonly_varpos_array(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var a Value
	var b Value
	var __clinic_args []Value

	if !_PyArg_CheckPositional(ts, "posonly_varpos_array", nargs, 2, math.MaxInt) {
		goto exit
	}
	a = args[0]
	b = args[1]
	__clinic_args = args[2:]
	return_value = testclinic_posonly_varpos_array_impl(ts, module, a, b, __clinic_args)

exit:
	return return_value
}

func testclinic_posonly_varpos_array_impl(ts *ThreadState, module, a, b Value, args []Value) Value {
	return testclinic_pack_arguments_2pos_varpos(ts, a, b, args)
}

const testclinic_posonly_req_opt_varpos_array_doc = "posonly_req_opt_varpos_array($module, a, b=False, /, *args)\n" +
	"--\n" +
	"\n"

func testclinic_posonly_req_opt_varpos_array(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var a Value
	b := Py_False
	var __clinic_args []Value

	if !_PyArg_CheckPositional(ts, "posonly_req_opt_varpos_array", nargs, 1, math.MaxInt) {
		goto exit
	}
	a = args[0]
	if nargs < 2 {
		goto skip_optional
	}
	b = args[1]
skip_optional:
	if nargs > 2 {
		__clinic_args = args[2:nargs]
	}
	return_value = testclinic_posonly_req_opt_varpos_array_impl(ts, module, a, b, __clinic_args)

exit:
	return return_value
}

func testclinic_posonly_req_opt_varpos_array_impl(ts *ThreadState, module, a, b Value, args []Value) Value {
	return testclinic_pack_arguments_2pos_varpos(ts, a, b, args)
}

const testclinic_posonly_poskw_varpos_array_doc = "posonly_poskw_varpos_array($module, a, /, b, *args)\n" +
	"--\n" +
	"\n"

var testclinic_posonly_poskw_varpos_array_parser = _PyArg_Parser{
	keywords: []string{"", "b"},
	fname:    "posonly_poskw_varpos_array",
}

func testclinic_posonly_poskw_varpos_array(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [2]Value
	var fastargs []Value
	var a Value
	var b Value
	var __clinic_args []Value

	fastargs = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_posonly_poskw_varpos_array_parser, 2, 2, 0, true, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	a = fastargs[0]
	b = fastargs[1]
	if nargs > 2 {
		__clinic_args = args[2:nargs]
	}
	return_value = testclinic_posonly_poskw_varpos_array_impl(ts, module, a, b, __clinic_args)

exit:
	return return_value
}

func testclinic_posonly_poskw_varpos_array_impl(ts *ThreadState, module, a, b Value, args []Value) Value {
	return testclinic_pack_arguments_2pos_varpos(ts, a, b, args)
}

const testclinic_group_and_opt_doc = "group_and_opt([a, b,] c=None)"

func testclinic_group_and_opt(ts *ThreadState, module Value, args *TupleObject) Value {
	return_value := NULL
	group_left_1 := 0
	var a Value
	var b Value
	c := Py_None

	switch PyTuple_GET_SIZE(args) {
	case 0, 1:
		if !PyArg_ParseTuple(ts, args, "|O:group_and_opt", &c) {
			goto exit
		}
	case 2, 3:
		if !PyArg_ParseTuple(ts, args, "OO|O:group_and_opt", &a, &b, &c) {
			goto exit
		}
		group_left_1 = 1
	default:
		PyErr_SetString(ts, PyExc_TypeError, "group_and_opt requires 0 to 3 arguments")
		goto exit
	}
	return_value = testclinic_group_and_opt_impl(ts, module, group_left_1, a, b, c)

exit:
	return return_value
}

func testclinic_group_and_opt_impl(ts *ThreadState, module Value, group_left_1 int, a, b, c Value) Value {
	return testclinic_pack_arguments_newref(ts, PyBool_FromLong(group_left_1 != 0), a, b, c)
}

const testclinic_group_and_two_opt_doc = "group_and_two_opt([a, b, c,] d=None, e=None)"

func testclinic_group_and_two_opt(ts *ThreadState, module Value, args *TupleObject) Value {
	return_value := NULL
	group_left_1 := 0
	var a Value
	var b Value
	var c Value
	d := Py_None
	e := Py_None

	switch PyTuple_GET_SIZE(args) {
	case 0, 1, 2:
		if !PyArg_ParseTuple(ts, args, "|OO:group_and_two_opt", &d, &e) {
			goto exit
		}
	case 3, 4, 5:
		if !PyArg_ParseTuple(ts, args, "OOO|OO:group_and_two_opt", &a, &b, &c, &d, &e) {
			goto exit
		}
		group_left_1 = 1
	default:
		PyErr_SetString(ts, PyExc_TypeError, "group_and_two_opt requires 0 to 5 arguments")
		goto exit
	}
	return_value = testclinic_group_and_two_opt_impl(ts, module, group_left_1, a, b, c, d, e)

exit:
	return return_value
}

func testclinic_group_and_two_opt_impl(ts *ThreadState, module Value, group_left_1 int, a, b, c, d, e Value) Value {
	return testclinic_pack_arguments_newref(ts, PyBool_FromLong(group_left_1 != 0), a, b, c, d, e)
}

const testclinic_gh_32092_oob_doc = "gh_32092_oob($module, /, pos1, pos2, *varargs, kw1=None, kw2=None)\n" +
	"--\n" +
	"\n" +
	"Proof-of-concept of GH-32092 OOB bug."

var testclinic_gh_32092_oob_parser = _PyArg_Parser{
	keywords: []string{"pos1", "pos2", "kw1", "kw2"},
	fname:    "gh_32092_oob",
}

func testclinic_gh_32092_oob(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [4]Value
	var fastargs []Value
	noptargs := min(nargs, 2) + (len(args) - nargs) - 2 // min(nargs, 2) + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 2
	var pos1 Value
	var pos2 Value
	var varargs Value
	kw1 := Py_None
	kw2 := Py_None

	fastargs = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_gh_32092_oob_parser, 2, 2, 0, true, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	pos1 = fastargs[0]
	pos2 = fastargs[1]
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if !fastargs[2].IsNULL() {
		kw1 = fastargs[2]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	kw2 = fastargs[3]
skip_optional_kwonly:
	if nargs > 2 {
		varargs = _PyTuple_FromArray(args[2:nargs]).value()
	} else {
		varargs = PyTuple_New(0).value()
	}
	if varargs.IsNULL() {
		goto exit
	}
	return_value = testclinic_gh_32092_oob_impl(ts, module, pos1, pos2, varargs, kw1, kw2)

exit:

	return return_value
}

func testclinic_gh_32092_oob_impl(ts *ThreadState, module, pos1, pos2, varargs, kw1, kw2 Value) Value {
	return Py_None
}

const testclinic_gh_32092_kw_pass_doc = "gh_32092_kw_pass($module, /, pos, *args, kw=None)\n" +
	"--\n" +
	"\n" +
	"Proof-of-concept of GH-32092 keyword args passing bug."

var testclinic_gh_32092_kw_pass_parser = _PyArg_Parser{
	keywords: []string{"pos", "kw"},
	fname:    "gh_32092_kw_pass",
}

func testclinic_gh_32092_kw_pass(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [2]Value
	var fastargs []Value
	noptargs := min(nargs, 1) + (len(args) - nargs) - 1 // min(nargs, 1) + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 1
	var pos Value
	var __clinic_args Value
	kw := Py_None

	fastargs = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_gh_32092_kw_pass_parser, 1, 1, 0, true, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	pos = fastargs[0]
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	kw = fastargs[1]
skip_optional_kwonly:
	if nargs > 1 {
		__clinic_args = _PyTuple_FromArray(args[1:nargs]).value()
	} else {
		__clinic_args = PyTuple_New(0).value()
	}
	if __clinic_args.IsNULL() {
		goto exit
	}
	return_value = testclinic_gh_32092_kw_pass_impl(ts, module, pos, __clinic_args, kw)

exit:

	return return_value
}

func testclinic_gh_32092_kw_pass_impl(ts *ThreadState, module, pos, args, kw Value) Value {
	return Py_None
}

const testclinic_gh_99233_refcount_doc = "gh_99233_refcount($module, /, *args)\n" +
	"--\n" +
	"\n" +
	"Proof-of-concept of GH-99233 refcount error bug."

func testclinic_gh_99233_refcount(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var __clinic_args Value

	__clinic_args = _PyTuple_FromArray(args[:nargs]).value()
	if __clinic_args.IsNULL() {
		goto exit
	}
	return_value = testclinic_gh_99233_refcount_impl(ts, module, __clinic_args)

exit:

	return return_value
}

func testclinic_gh_99233_refcount_impl(ts *ThreadState, module, args Value) Value {
	return Py_None
}

const testclinic_gh_99240_double_free_doc = "gh_99240_double_free($module, a, b, /)\n" +
	"--\n" +
	"\n" +
	"Proof-of-concept of GH-99240 double-free bug."

func testclinic_gh_99240_double_free(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	var a string
	var b string

	if !_PyArg_ParseStack(ts, args, "eses:gh_99240_double_free", cstr("idna"), &a, cstr("idna"), &b) {
		goto exit
	}
	return_value = testclinic_gh_99240_double_free_impl(ts, module, a, b)

exit:
	return return_value
}

func testclinic_gh_99240_double_free_impl(ts *ThreadState, module Value, a, b string) Value {
	return Py_None
}

const testclinic_null_or_tuple_for_varargs_doc = "null_or_tuple_for_varargs($module, /, name, *constraints,\n" +
	"                          covariant=False)\n" +
	"--\n" +
	"\n" +
	"See https://github.com/python/cpython/issues/110864"

var testclinic_null_or_tuple_for_varargs_parser = _PyArg_Parser{
	keywords: []string{"name", "covariant"},
	fname:    "null_or_tuple_for_varargs",
}

func testclinic_null_or_tuple_for_varargs(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [2]Value
	var fastargs []Value
	noptargs := min(nargs, 1) + (len(args) - nargs) - 1 // min(nargs, 1) + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 1
	var name Value
	var constraints Value
	covariant := 0

	fastargs = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_null_or_tuple_for_varargs_parser, 1, 1, 0, true, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	name = fastargs[0]
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	covariant = PyObject_IsTrue(ts, fastargs[1])
	if covariant < 0 {
		goto exit
	}
skip_optional_kwonly:
	if nargs > 1 {
		constraints = _PyTuple_FromArray(args[1:nargs]).value()
	} else {
		constraints = PyTuple_New(0).value()
	}
	if constraints.IsNULL() {
		goto exit
	}
	return_value = testclinic_null_or_tuple_for_varargs_impl(ts, module, name, constraints, covariant)

exit:

	return return_value
}

func testclinic_null_or_tuple_for_varargs_impl(ts *ThreadState, module, name, constraints Value, covariant int) Value {
	return testclinic_pack_arguments_newref(ts, name, constraints, PyBool_FromLong(covariant != 0))
}

const testclinic_clone_f1_doc = "clone_f1($module, /, path)\n" +
	"--\n" +
	"\n"

var testclinic_clone_f1_parser = _PyArg_Parser{
	keywords: []string{"path"},
	fname:    "clone_f1",
}

func testclinic_clone_f1(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [1]Value
	var path string
	var ok bool

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_clone_f1_parser, 1, 1, 0, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if !PyUnicode_Check(args[0]) {
		_PyArg_BadArgument(ts, "clone_f1", "argument 'path'", "str", args[0])
		goto exit
	}
	path, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[0])) // PyUnicode_AsUTF8AndSize
	if !ok {
		goto exit
	}
	if strings.IndexByte(path, 0) >= 0 { // strlen(path) != (size_t)path_length
		PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
		goto exit
	}
	return_value = testclinic_clone_f1_impl(ts, module, path)

exit:
	return return_value
}

func testclinic_clone_f1_impl(ts *ThreadState, module Value, path string) Value {
	return Py_None
}

const testclinic_clone_f2_doc = "clone_f2($module, /, path)\n" +
	"--\n" +
	"\n"

var testclinic_clone_f2_parser = _PyArg_Parser{
	keywords: []string{"path"},
	fname:    "clone_f2",
}

func testclinic_clone_f2(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [1]Value
	var path string
	var ok bool

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_clone_f2_parser, 1, 1, 0, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if !PyUnicode_Check(args[0]) {
		_PyArg_BadArgument(ts, "clone_f2", "argument 'path'", "str", args[0])
		goto exit
	}
	path, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[0])) // PyUnicode_AsUTF8AndSize
	if !ok {
		goto exit
	}
	if strings.IndexByte(path, 0) >= 0 { // strlen(path) != (size_t)path_length
		PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
		goto exit
	}
	return_value = testclinic_clone_f2_impl(ts, module, path)

exit:
	return return_value
}

func testclinic_clone_f2_impl(ts *ThreadState, module Value, path string) Value {
	return Py_None
}

const testclinic_clone_with_conv_f1_doc = "clone_with_conv_f1($module, /, path=None)\n" +
	"--\n" +
	"\n"

var testclinic_clone_with_conv_f1_parser = _PyArg_Parser{
	keywords: []string{"path"},
	fname:    "clone_with_conv_f1",
}

func testclinic_clone_with_conv_f1(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [1]Value
	noptargs := len(args) - 0 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 0
	path := testclinic_custom_t{
		name: "clone_with_conv_f1",
	}

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_clone_with_conv_f1_parser, 0, 1, 0, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if testclinic_custom_converter(ts, args[0], &path) == 0 {
		goto exit
	}
skip_optional_pos:
	return_value = testclinic_clone_with_conv_f1_impl(ts, module, path)

exit:
	return return_value
}

func testclinic_clone_with_conv_f1_impl(ts *ThreadState, module Value, path testclinic_custom_t) Value {
	return PyUnicode_FromString(path.name)
}

const testclinic_clone_with_conv_f2_doc = "clone_with_conv_f2($module, /, path=None)\n" +
	"--\n" +
	"\n"

var testclinic_clone_with_conv_f2_parser = _PyArg_Parser{
	keywords: []string{"path"},
	fname:    "clone_with_conv_f2",
}

func testclinic_clone_with_conv_f2(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [1]Value
	noptargs := len(args) - 0 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 0
	path := testclinic_custom_t{
		name: "clone_with_conv_f2",
	}

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_clone_with_conv_f2_parser, 0, 1, 0, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if testclinic_custom_converter(ts, args[0], &path) == 0 {
		goto exit
	}
skip_optional_pos:
	return_value = testclinic_clone_with_conv_f2_impl(ts, module, path)

exit:
	return return_value
}

func testclinic_clone_with_conv_f2_impl(ts *ThreadState, module Value, path testclinic_custom_t) Value {
	return PyUnicode_FromString(path.name)
}

const _testclinic_TestClass_get_defining_class_doc = "get_defining_class($self, /)\n" +
	"--\n" +
	"\n"

func _testclinic_TestClass_get_defining_class(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	if nargs != 0 || (kwnames != nil && PyTuple_GET_SIZE(kwnames) != 0) {
		PyErr_SetString(ts, PyExc_TypeError, "get_defining_class() takes no arguments")
		return NULL
	}
	return _testclinic_TestClass_get_defining_class_impl(ts, self, cls)
}

func _testclinic_TestClass_get_defining_class_impl(ts *ThreadState, self Value, cls *TypeObject) Value {
	return typeValue(cls)
}

const _testclinic_TestClass_get_defining_class_arg_doc = "get_defining_class_arg($self, /, arg)\n" +
	"--\n" +
	"\n"

var _testclinic_TestClass_get_defining_class_arg_parser = _PyArg_Parser{
	keywords: []string{"arg"},
	fname:    "get_defining_class_arg",
}

func _testclinic_TestClass_get_defining_class_arg(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [1]Value
	var arg Value

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_testclinic_TestClass_get_defining_class_arg_parser, 1, 1, 0, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	arg = args[0]
	return_value = _testclinic_TestClass_get_defining_class_arg_impl(ts, self, cls, arg)

exit:
	return return_value
}

func _testclinic_TestClass_get_defining_class_arg_impl(ts *ThreadState, self Value, cls *TypeObject, arg Value) Value {
	return PyTuple_Pack(typeValue(cls), arg)
}

const _testclinic_TestClass_defclass_varpos_doc = "defclass_varpos($self, /, *args)\n" +
	"--\n" +
	"\n"

var _testclinic_TestClass_defclass_varpos_parser = _PyArg_Parser{
	keywords: []string{},
	fname:    "defclass_varpos",
}

func _testclinic_TestClass_defclass_varpos(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [1]Value
	var fastargs []Value
	var __clinic_args Value

	fastargs = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_testclinic_TestClass_defclass_varpos_parser, 0, 0, 0, true, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	__clinic_args = _PyTuple_FromArray(args[:nargs]).value()
	if __clinic_args.IsNULL() {
		goto exit
	}
	return_value = _testclinic_TestClass_defclass_varpos_impl(ts, self, cls, __clinic_args)

exit:

	return return_value
}

func _testclinic_TestClass_defclass_varpos_impl(ts *ThreadState, self Value, cls *TypeObject, args Value) Value {
	return PyTuple_Pack(typeValue(cls), args)
}

const _testclinic_TestClass_defclass_posonly_varpos_doc = "defclass_posonly_varpos($self, a, b, /, *args)\n" +
	"--\n" +
	"\n"

var _testclinic_TestClass_defclass_posonly_varpos_parser = _PyArg_Parser{
	keywords: []string{"", ""},
	fname:    "defclass_posonly_varpos",
}

func _testclinic_TestClass_defclass_posonly_varpos(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [2]Value
	var fastargs []Value
	var a Value
	var b Value
	var __clinic_args Value

	fastargs = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_testclinic_TestClass_defclass_posonly_varpos_parser, 2, 2, 0, true, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	a = fastargs[0]
	b = fastargs[1]
	__clinic_args = _PyTuple_FromArray(args[2:nargs]).value()
	if __clinic_args.IsNULL() {
		goto exit
	}
	return_value = _testclinic_TestClass_defclass_posonly_varpos_impl(ts, self, cls, a, b, __clinic_args)

exit:

	return return_value
}

func _testclinic_TestClass_defclass_posonly_varpos_impl(ts *ThreadState, self Value, cls *TypeObject, a, b, args Value) Value {
	return testclinic_pack_arguments_newref(ts, typeValue(cls), a, b, args)
}

const _testclinic_TestClass_varpos_no_fastcall_doc = "varpos_no_fastcall($type, /, *args)\n" +
	"--\n" +
	"\n"

func _testclinic_TestClass_varpos_no_fastcall(ts *ThreadState, type_ Value, args *TupleObject) Value {
	return_value := NULL
	var __clinic_args Value

	__clinic_args = args.value()
	return_value = _testclinic_TestClass_varpos_no_fastcall_impl(ts, type_, __clinic_args)

	return return_value
}

func _testclinic_TestClass_varpos_no_fastcall_impl(ts *ThreadState, type_, args Value) Value {
	return args
}

const _testclinic_TestClass_posonly_varpos_no_fastcall_doc = "posonly_varpos_no_fastcall($type, a, b, /, *args)\n" +
	"--\n" +
	"\n"

func _testclinic_TestClass_posonly_varpos_no_fastcall(ts *ThreadState, type_ Value, args *TupleObject) Value {
	return_value := NULL
	var a Value
	var b Value
	var __clinic_args Value

	if !_PyArg_CheckPositional(ts, "posonly_varpos_no_fastcall", PyTuple_GET_SIZE(args), 2, math.MaxInt) {
		goto exit
	}
	a = PyTuple_GET_ITEM(args, 0)
	b = PyTuple_GET_ITEM(args, 1)
	__clinic_args = PyTuple_GetSlice(ts, args.value(), 2, math.MaxInt)
	if __clinic_args.IsNULL() {
		goto exit
	}
	return_value = _testclinic_TestClass_posonly_varpos_no_fastcall_impl(ts, type_, a, b, __clinic_args)

exit:

	return return_value
}

func _testclinic_TestClass_posonly_varpos_no_fastcall_impl(ts *ThreadState, type_, a, b, args Value) Value {
	return testclinic_pack_arguments_newref(ts, a, b, args)
}

const _testclinic_TestClass_posonly_req_opt_varpos_no_fastcall_doc = "posonly_req_opt_varpos_no_fastcall($type, a, b=False, /, *args)\n" +
	"--\n" +
	"\n"

func _testclinic_TestClass_posonly_req_opt_varpos_no_fastcall(ts *ThreadState, type_ Value, args *TupleObject) Value {
	return_value := NULL
	var a Value
	b := Py_False
	var __clinic_args Value

	if !_PyArg_CheckPositional(ts, "posonly_req_opt_varpos_no_fastcall", PyTuple_GET_SIZE(args), 1, math.MaxInt) {
		goto exit
	}
	a = PyTuple_GET_ITEM(args, 0)
	if PyTuple_GET_SIZE(args) < 2 {
		goto skip_optional
	}
	b = PyTuple_GET_ITEM(args, 1)
skip_optional:
	__clinic_args = PyTuple_GetSlice(ts, args.value(), 2, math.MaxInt)
	if __clinic_args.IsNULL() {
		goto exit
	}
	return_value = _testclinic_TestClass_posonly_req_opt_varpos_no_fastcall_impl(ts, type_, a, b, __clinic_args)

exit:

	return return_value
}

func _testclinic_TestClass_posonly_req_opt_varpos_no_fastcall_impl(ts *ThreadState, type_, a, b, args Value) Value {
	return testclinic_pack_arguments_newref(ts, a, b, args)
}

const _testclinic_TestClass_posonly_poskw_varpos_no_fastcall_doc = "posonly_poskw_varpos_no_fastcall($type, a, /, b, *args)\n" +
	"--\n" +
	"\n"

var _testclinic_TestClass_posonly_poskw_varpos_no_fastcall_parser = _PyArg_Parser{
	keywords: []string{"", "b"},
	fname:    "posonly_poskw_varpos_no_fastcall",
}

func _testclinic_TestClass_posonly_poskw_varpos_no_fastcall(ts *ThreadState, type_ Value, args *TupleObject, kwargs *DictObject) Value {
	return_value := NULL

	var argsbuf [2]Value
	var fastargs []Value
	nargs := PyTuple_GET_SIZE(args)
	var a Value
	var b Value
	var __clinic_args Value

	fastargs = _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &_testclinic_TestClass_posonly_poskw_varpos_no_fastcall_parser, 2, 2, 0, true, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	a = fastargs[0]
	b = fastargs[1]
	__clinic_args = PyTuple_GetSlice(ts, args.value(), 2, math.MaxInt)
	if __clinic_args.IsNULL() {
		goto exit
	}
	return_value = _testclinic_TestClass_posonly_poskw_varpos_no_fastcall_impl(ts, type_, a, b, __clinic_args)

exit:

	return return_value
}

func _testclinic_TestClass_posonly_poskw_varpos_no_fastcall_impl(ts *ThreadState, type_, a, b, args Value) Value {
	return testclinic_pack_arguments_newref(ts, a, b, args)
}

const _testclinic_TestClass_varpos_array_no_fastcall_doc = "varpos_array_no_fastcall($type, /, *args)\n" +
	"--\n" +
	"\n"

func _testclinic_TestClass_varpos_array_no_fastcall(ts *ThreadState, type_ Value, args *TupleObject) Value {
	return_value := NULL
	var __clinic_args []Value

	__clinic_args = args.ObItem
	return_value = _testclinic_TestClass_varpos_array_no_fastcall_impl(ts, type_, __clinic_args)

	return return_value
}

func _testclinic_TestClass_varpos_array_no_fastcall_impl(ts *ThreadState, type_ Value, args []Value) Value {
	return _PyTuple_FromArray(args).value()
}

const _testclinic_TestClass_posonly_varpos_array_no_fastcall_doc = "posonly_varpos_array_no_fastcall($type, a, b, /, *args)\n" +
	"--\n" +
	"\n"

func _testclinic_TestClass_posonly_varpos_array_no_fastcall(ts *ThreadState, type_ Value, args *TupleObject) Value {
	return_value := NULL
	var a Value
	var b Value
	var __clinic_args []Value

	if !_PyArg_CheckPositional(ts, "posonly_varpos_array_no_fastcall", PyTuple_GET_SIZE(args), 2, math.MaxInt) {
		goto exit
	}
	a = PyTuple_GET_ITEM(args, 0)
	b = PyTuple_GET_ITEM(args, 1)
	__clinic_args = args.ObItem[2:]
	return_value = _testclinic_TestClass_posonly_varpos_array_no_fastcall_impl(ts, type_, a, b, __clinic_args)

exit:
	return return_value
}

func _testclinic_TestClass_posonly_varpos_array_no_fastcall_impl(ts *ThreadState, type_, a, b Value, args []Value) Value {
	return testclinic_pack_arguments_2pos_varpos(ts, a, b, args)
}

const _testclinic_TestClass_posonly_req_opt_varpos_array_no_fastcall_doc = "posonly_req_opt_varpos_array_no_fastcall($type, a, b=False, /, *args)\n" +
	"--\n" +
	"\n"

func _testclinic_TestClass_posonly_req_opt_varpos_array_no_fastcall(ts *ThreadState, type_ Value, args *TupleObject) Value {
	return_value := NULL
	var a Value
	b := Py_False
	var __clinic_args []Value

	if !_PyArg_CheckPositional(ts, "posonly_req_opt_varpos_array_no_fastcall", PyTuple_GET_SIZE(args), 1, math.MaxInt) {
		goto exit
	}
	a = PyTuple_GET_ITEM(args, 0)
	if PyTuple_GET_SIZE(args) < 2 {
		goto skip_optional
	}
	b = PyTuple_GET_ITEM(args, 1)
skip_optional:
	if PyTuple_GET_SIZE(args) > 2 {
		__clinic_args = args.ObItem[2:]
	}
	return_value = _testclinic_TestClass_posonly_req_opt_varpos_array_no_fastcall_impl(ts, type_, a, b, __clinic_args)

exit:
	return return_value
}

func _testclinic_TestClass_posonly_req_opt_varpos_array_no_fastcall_impl(ts *ThreadState, type_, a, b Value, args []Value) Value {
	return testclinic_pack_arguments_2pos_varpos(ts, a, b, args)
}

const _testclinic_TestClass_posonly_poskw_varpos_array_no_fastcall_doc = "posonly_poskw_varpos_array_no_fastcall($type, a, /, b, *args)\n" +
	"--\n" +
	"\n"

var _testclinic_TestClass_posonly_poskw_varpos_array_no_fastcall_parser = _PyArg_Parser{
	keywords: []string{"", "b"},
	fname:    "posonly_poskw_varpos_array_no_fastcall",
}

func _testclinic_TestClass_posonly_poskw_varpos_array_no_fastcall(ts *ThreadState, type_ Value, args *TupleObject, kwargs *DictObject) Value {
	return_value := NULL

	var argsbuf [2]Value
	var fastargs []Value
	nargs := PyTuple_GET_SIZE(args)
	var a Value
	var b Value
	var __clinic_args []Value

	fastargs = _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &_testclinic_TestClass_posonly_poskw_varpos_array_no_fastcall_parser, 2, 2, 0, true, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	a = fastargs[0]
	b = fastargs[1]
	if PyTuple_GET_SIZE(args) > 2 {
		__clinic_args = args.ObItem[2:]
	}
	return_value = _testclinic_TestClass_posonly_poskw_varpos_array_no_fastcall_impl(ts, type_, a, b, __clinic_args)

exit:
	return return_value
}

func _testclinic_TestClass_posonly_poskw_varpos_array_no_fastcall_impl(ts *ThreadState, type_, a, b Value, args []Value) Value {
	return testclinic_pack_arguments_2pos_varpos(ts, a, b, args)
}

var testclinic_depr_star_new_parser = _PyArg_Parser{
	keywords: []string{"a"},
	fname:    "DeprStarNew",
}

func testclinic_depr_star_new(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	return_value := NULL

	var argsbuf [1]Value
	var fastargs []Value
	nargs := PyTuple_GET_SIZE(args)
	noptargs := nargs - 0 // nargs + (kwargs ? PyDict_GET_SIZE(kwargs) : 0) - 0
	if kwargs != nil {
		noptargs += PyDict_GET_SIZE(kwargs)
	}
	a := Py_None

	if nargs == 1 {
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning, "Passing positional arguments to _testclinic.DeprStarNew() is deprecated. Parameter 'a' will become a keyword-only parameter in Python 3.14.", 1) != 0 {
			goto exit
		}
	}
	fastargs = _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &testclinic_depr_star_new_parser, 0, 1, 0, false, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	a = fastargs[0]
skip_optional_pos:
	return_value = testclinic_depr_star_new_impl(ts, type_, a)

exit:
	return return_value
}

func testclinic_depr_star_new_impl(ts *ThreadState, type_ *TypeObject, a Value) Value {
	return PyType_GenericNew(ts, type_, nil, nil) // type->tp_alloc(type, 0)
}

const testclinic_depr_star_new_clone_doc = "cloned($self, /, a=None)\n" +
	"--\n" +
	"\n" +
	"Note: Passing positional arguments to _testclinic.DeprStarNew.cloned()\n" +
	"is deprecated. Parameter 'a' will become a keyword-only parameter in\n" +
	"Python 3.14.\n"

var testclinic_depr_star_new_clone_parser = _PyArg_Parser{
	keywords: []string{"a"},
	fname:    "cloned",
}

func testclinic_depr_star_new_clone(ts *ThreadState, type_ Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [1]Value
	noptargs := len(args) - 0 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 0
	a := Py_None

	if nargs == 1 {
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning, "Passing positional arguments to _testclinic.DeprStarNew.cloned() is deprecated. Parameter 'a' will become a keyword-only parameter in Python 3.14.", 1) != 0 {
			goto exit
		}
	}
	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_depr_star_new_clone_parser, 0, 1, 0, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	a = args[0]
skip_optional_pos:
	return_value = testclinic_depr_star_new_clone_impl(ts, type_, a)

exit:
	return return_value
}

func testclinic_depr_star_new_clone_impl(ts *ThreadState, type_, a Value) Value {
	return Py_None
}

var testclinic_depr_star_init_parser = _PyArg_Parser{
	keywords: []string{"a"},
	fname:    "DeprStarInit",
}

func testclinic_depr_star_init(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) int {
	return_value := -1

	var argsbuf [1]Value
	var fastargs []Value
	nargs := PyTuple_GET_SIZE(args)
	noptargs := nargs - 0 // nargs + (kwargs ? PyDict_GET_SIZE(kwargs) : 0) - 0
	if kwargs != nil {
		noptargs += PyDict_GET_SIZE(kwargs)
	}
	a := Py_None

	if nargs == 1 {
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning, "Passing positional arguments to _testclinic.DeprStarInit() is deprecated. Parameter 'a' will become a keyword-only parameter in Python 3.14.", 1) != 0 {
			goto exit
		}
	}
	fastargs = _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &testclinic_depr_star_init_parser, 0, 1, 0, false, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	a = fastargs[0]
skip_optional_pos:
	return_value = testclinic_depr_star_init_impl(ts, self, a)

exit:
	return return_value
}

func testclinic_depr_star_init_impl(ts *ThreadState, self, a Value) int {
	return 0
}

const testclinic_depr_star_init_clone_doc = "cloned($self, /, a=None)\n" +
	"--\n" +
	"\n" +
	"Note: Passing positional arguments to\n" +
	"_testclinic.DeprStarInit.cloned() is deprecated. Parameter 'a' will\n" +
	"become a keyword-only parameter in Python 3.14.\n"

var testclinic_depr_star_init_clone_parser = _PyArg_Parser{
	keywords: []string{"a"},
	fname:    "cloned",
}

func testclinic_depr_star_init_clone(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [1]Value
	noptargs := len(args) - 0 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 0
	a := Py_None

	if nargs == 1 {
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning, "Passing positional arguments to _testclinic.DeprStarInit.cloned() is deprecated. Parameter 'a' will become a keyword-only parameter in Python 3.14.", 1) != 0 {
			goto exit
		}
	}
	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_depr_star_init_clone_parser, 0, 1, 0, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	a = args[0]
skip_optional_pos:
	return_value = testclinic_depr_star_init_clone_impl(ts, self, a)

exit:
	return return_value
}

func testclinic_depr_star_init_clone_impl(ts *ThreadState, self, a Value) Value {
	return Py_None
}

var testclinic_depr_star_init_noinline_kwlist = []string{"a", "b", "c", "d"}

func testclinic_depr_star_init_noinline(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) int {
	return_value := -1

	nargs := PyTuple_GET_SIZE(args)
	var a Value
	var b Value
	c := Py_None
	d := ""
	var d_length int

	if nargs > 1 && nargs <= 3 {
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning, "Passing more than 1 positional argument to _testclinic.DeprStarInitNoInline() is deprecated. Parameters 'b' and 'c' will become keyword-only parameters in Python 3.14.", 1) != 0 {
			goto exit
		}
	}
	if !PyArg_ParseTupleAndKeywords(ts, args, kwargs, "OO|O$s#:DeprStarInitNoInline", testclinic_depr_star_init_noinline_kwlist,
		&a, &b, &c, &d, &d_length) { // _PyArg_ParseTupleAndKeywordsFast
		goto exit
	}
	return_value = testclinic_depr_star_init_noinline_impl(ts, self, a, b, c, d, d_length)

exit:
	return return_value
}

func testclinic_depr_star_init_noinline_impl(ts *ThreadState, self, a, b, c Value, d string, d_length int) int {
	return 0
}

var testclinic_depr_kwd_new_parser = _PyArg_Parser{
	keywords: []string{"a"},
	fname:    "DeprKwdNew",
}

func testclinic_depr_kwd_new(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	return_value := NULL

	var argsbuf [1]Value
	var fastargs []Value
	nargs := PyTuple_GET_SIZE(args)
	noptargs := nargs - 0 // nargs + (kwargs ? PyDict_GET_SIZE(kwargs) : 0) - 0
	if kwargs != nil {
		noptargs += PyDict_GET_SIZE(kwargs)
	}
	a := Py_None

	fastargs = _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &testclinic_depr_kwd_new_parser, 0, 1, 0, false, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	if kwargs != nil && PyDict_GET_SIZE(kwargs) != 0 && nargs < 1 && !fastargs[0].IsNULL() {
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning, "Passing keyword argument 'a' to _testclinic.DeprKwdNew() is deprecated. Parameter 'a' will become positional-only in Python 3.14.", 1) != 0 {
			goto exit
		}
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	a = fastargs[0]
skip_optional_pos:
	return_value = testclinic_depr_kwd_new_impl(ts, type_, a)

exit:
	return return_value
}

func testclinic_depr_kwd_new_impl(ts *ThreadState, type_ *TypeObject, a Value) Value {
	return PyType_GenericNew(ts, type_, nil, nil) // type->tp_alloc(type, 0)
}

var testclinic_depr_kwd_init_parser = _PyArg_Parser{
	keywords: []string{"a"},
	fname:    "DeprKwdInit",
}

func testclinic_depr_kwd_init(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) int {
	return_value := -1

	var argsbuf [1]Value
	var fastargs []Value
	nargs := PyTuple_GET_SIZE(args)
	noptargs := nargs - 0 // nargs + (kwargs ? PyDict_GET_SIZE(kwargs) : 0) - 0
	if kwargs != nil {
		noptargs += PyDict_GET_SIZE(kwargs)
	}
	a := Py_None

	fastargs = _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &testclinic_depr_kwd_init_parser, 0, 1, 0, false, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	if kwargs != nil && PyDict_GET_SIZE(kwargs) != 0 && nargs < 1 && !fastargs[0].IsNULL() {
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning, "Passing keyword argument 'a' to _testclinic.DeprKwdInit() is deprecated. Parameter 'a' will become positional-only in Python 3.14.", 1) != 0 {
			goto exit
		}
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	a = fastargs[0]
skip_optional_pos:
	return_value = testclinic_depr_kwd_init_impl(ts, self, a)

exit:
	return return_value
}

func testclinic_depr_kwd_init_impl(ts *ThreadState, self, a Value) int {
	return 0
}

var testclinic_depr_kwd_init_noinline_kwlist = []string{"", "b", "c", "d"}

func testclinic_depr_kwd_init_noinline(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) int {
	return_value := -1

	nargs := PyTuple_GET_SIZE(args)
	var a Value
	var b Value
	c := Py_None
	d := ""
	var d_length int

	if !PyArg_ParseTupleAndKeywords(ts, args, kwargs, "OO|Os#:DeprKwdInitNoInline", testclinic_depr_kwd_init_noinline_kwlist,
		&a, &b, &c, &d, &d_length) { // _PyArg_ParseTupleAndKeywordsFast
		goto exit
	}
	if kwargs != nil && PyDict_GET_SIZE(kwargs) != 0 && (nargs < 2 || (nargs < 3 && PyDict_Contains(ts, kwargs.value(), PyUnicode_FromString("c")) != 0)) {
		if PyErr_Occurred(ts) != nil {
			goto exit
		}
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning, "Passing keyword arguments 'b' and 'c' to _testclinic.DeprKwdInitNoInline() is deprecated. Parameters 'b' and 'c' will become positional-only in Python 3.14.", 1) != 0 {
			goto exit
		}
	}
	return_value = testclinic_depr_kwd_init_noinline_impl(ts, self, a, b, c, d, d_length)

exit:
	return return_value
}

func testclinic_depr_kwd_init_noinline_impl(ts *ThreadState, self, a, b, c Value, d string, d_length int) int {
	return 0
}

const testclinic_depr_star_pos0_len1_doc = "depr_star_pos0_len1($module, /, a)\n" +
	"--\n" +
	"\n" +
	"Note: Passing positional arguments to depr_star_pos0_len1() is\n" +
	"deprecated. Parameter 'a' will become a keyword-only parameter in\n" +
	"Python 3.14.\n"

var testclinic_depr_star_pos0_len1_parser = _PyArg_Parser{
	keywords: []string{"a"},
	fname:    "depr_star_pos0_len1",
}

func testclinic_depr_star_pos0_len1(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [1]Value
	var a Value

	if nargs == 1 {
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning, "Passing positional arguments to depr_star_pos0_len1() is deprecated. Parameter 'a' will become a keyword-only parameter in Python 3.14.", 1) != 0 {
			goto exit
		}
	}
	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_depr_star_pos0_len1_parser, 1, 1, 0, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	a = args[0]
	return_value = testclinic_depr_star_pos0_len1_impl(ts, module, a)

exit:
	return return_value
}

func testclinic_depr_star_pos0_len1_impl(ts *ThreadState, module, a Value) Value {
	return Py_None
}

const testclinic_depr_star_pos0_len2_doc = "depr_star_pos0_len2($module, /, a, b)\n" +
	"--\n" +
	"\n" +
	"Note: Passing positional arguments to depr_star_pos0_len2() is\n" +
	"deprecated. Parameters 'a' and 'b' will become keyword-only parameters\n" +
	"in Python 3.14.\n"

var testclinic_depr_star_pos0_len2_parser = _PyArg_Parser{
	keywords: []string{"a", "b"},
	fname:    "depr_star_pos0_len2",
}

func testclinic_depr_star_pos0_len2(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [2]Value
	var a Value
	var b Value

	if nargs > 0 && nargs <= 2 {
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning, "Passing positional arguments to depr_star_pos0_len2() is deprecated. Parameters 'a' and 'b' will become keyword-only parameters in Python 3.14.", 1) != 0 {
			goto exit
		}
	}
	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_depr_star_pos0_len2_parser, 2, 2, 0, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	a = args[0]
	b = args[1]
	return_value = testclinic_depr_star_pos0_len2_impl(ts, module, a, b)

exit:
	return return_value
}

func testclinic_depr_star_pos0_len2_impl(ts *ThreadState, module, a, b Value) Value {
	return Py_None
}

const testclinic_depr_star_pos0_len3_with_kwd_doc = "depr_star_pos0_len3_with_kwd($module, /, a, b, c, *, d)\n" +
	"--\n" +
	"\n" +
	"Note: Passing positional arguments to depr_star_pos0_len3_with_kwd()\n" +
	"is deprecated. Parameters 'a', 'b' and 'c' will become keyword-only\n" +
	"parameters in Python 3.14.\n"

var testclinic_depr_star_pos0_len3_with_kwd_parser = _PyArg_Parser{
	keywords: []string{"a", "b", "c", "d"},
	fname:    "depr_star_pos0_len3_with_kwd",
}

func testclinic_depr_star_pos0_len3_with_kwd(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [4]Value
	var a Value
	var b Value
	var c Value
	var d Value

	if nargs > 0 && nargs <= 3 {
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning, "Passing positional arguments to depr_star_pos0_len3_with_kwd() is deprecated. Parameters 'a', 'b' and 'c' will become keyword-only parameters in Python 3.14.", 1) != 0 {
			goto exit
		}
	}
	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_depr_star_pos0_len3_with_kwd_parser, 3, 3, 1, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	a = args[0]
	b = args[1]
	c = args[2]
	d = args[3]
	return_value = testclinic_depr_star_pos0_len3_with_kwd_impl(ts, module, a, b, c, d)

exit:
	return return_value
}

func testclinic_depr_star_pos0_len3_with_kwd_impl(ts *ThreadState, module, a, b, c, d Value) Value {
	return Py_None
}

const testclinic_depr_star_pos1_len1_opt_doc = "depr_star_pos1_len1_opt($module, /, a, b=None)\n" +
	"--\n" +
	"\n" +
	"Note: Passing 2 positional arguments to depr_star_pos1_len1_opt() is\n" +
	"deprecated. Parameter 'b' will become a keyword-only parameter in\n" +
	"Python 3.14.\n"

var testclinic_depr_star_pos1_len1_opt_parser = _PyArg_Parser{
	keywords: []string{"a", "b"},
	fname:    "depr_star_pos1_len1_opt",
}

func testclinic_depr_star_pos1_len1_opt(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [2]Value
	noptargs := len(args) - 1 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 1
	var a Value
	b := Py_None

	if nargs == 2 {
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning, "Passing 2 positional arguments to depr_star_pos1_len1_opt() is deprecated. Parameter 'b' will become a keyword-only parameter in Python 3.14.", 1) != 0 {
			goto exit
		}
	}
	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_depr_star_pos1_len1_opt_parser, 1, 2, 0, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	a = args[0]
	if noptargs == 0 {
		goto skip_optional_pos
	}
	b = args[1]
skip_optional_pos:
	return_value = testclinic_depr_star_pos1_len1_opt_impl(ts, module, a, b)

exit:
	return return_value
}

func testclinic_depr_star_pos1_len1_opt_impl(ts *ThreadState, module, a, b Value) Value {
	return Py_None
}

const testclinic_depr_star_pos1_len1_doc = "depr_star_pos1_len1($module, /, a, b)\n" +
	"--\n" +
	"\n" +
	"Note: Passing 2 positional arguments to depr_star_pos1_len1() is\n" +
	"deprecated. Parameter 'b' will become a keyword-only parameter in\n" +
	"Python 3.14.\n"

var testclinic_depr_star_pos1_len1_parser = _PyArg_Parser{
	keywords: []string{"a", "b"},
	fname:    "depr_star_pos1_len1",
}

func testclinic_depr_star_pos1_len1(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [2]Value
	var a Value
	var b Value

	if nargs == 2 {
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning, "Passing 2 positional arguments to depr_star_pos1_len1() is deprecated. Parameter 'b' will become a keyword-only parameter in Python 3.14.", 1) != 0 {
			goto exit
		}
	}
	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_depr_star_pos1_len1_parser, 2, 2, 0, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	a = args[0]
	b = args[1]
	return_value = testclinic_depr_star_pos1_len1_impl(ts, module, a, b)

exit:
	return return_value
}

func testclinic_depr_star_pos1_len1_impl(ts *ThreadState, module, a, b Value) Value {
	return Py_None
}

const testclinic_depr_star_pos1_len2_with_kwd_doc = "depr_star_pos1_len2_with_kwd($module, /, a, b, c, *, d)\n" +
	"--\n" +
	"\n" +
	"Note: Passing more than 1 positional argument to\n" +
	"depr_star_pos1_len2_with_kwd() is deprecated. Parameters 'b' and 'c'\n" +
	"will become keyword-only parameters in Python 3.14.\n"

var testclinic_depr_star_pos1_len2_with_kwd_parser = _PyArg_Parser{
	keywords: []string{"a", "b", "c", "d"},
	fname:    "depr_star_pos1_len2_with_kwd",
}

func testclinic_depr_star_pos1_len2_with_kwd(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [4]Value
	var a Value
	var b Value
	var c Value
	var d Value

	if nargs > 1 && nargs <= 3 {
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning, "Passing more than 1 positional argument to depr_star_pos1_len2_with_kwd() is deprecated. Parameters 'b' and 'c' will become keyword-only parameters in Python 3.14.", 1) != 0 {
			goto exit
		}
	}
	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_depr_star_pos1_len2_with_kwd_parser, 3, 3, 1, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	a = args[0]
	b = args[1]
	c = args[2]
	d = args[3]
	return_value = testclinic_depr_star_pos1_len2_with_kwd_impl(ts, module, a, b, c, d)

exit:
	return return_value
}

func testclinic_depr_star_pos1_len2_with_kwd_impl(ts *ThreadState, module, a, b, c, d Value) Value {
	return Py_None
}

const testclinic_depr_star_pos2_len1_doc = "depr_star_pos2_len1($module, /, a, b, c)\n" +
	"--\n" +
	"\n" +
	"Note: Passing 3 positional arguments to depr_star_pos2_len1() is\n" +
	"deprecated. Parameter 'c' will become a keyword-only parameter in\n" +
	"Python 3.14.\n"

var testclinic_depr_star_pos2_len1_parser = _PyArg_Parser{
	keywords: []string{"a", "b", "c"},
	fname:    "depr_star_pos2_len1",
}

func testclinic_depr_star_pos2_len1(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [3]Value
	var a Value
	var b Value
	var c Value

	if nargs == 3 {
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning, "Passing 3 positional arguments to depr_star_pos2_len1() is deprecated. Parameter 'c' will become a keyword-only parameter in Python 3.14.", 1) != 0 {
			goto exit
		}
	}
	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_depr_star_pos2_len1_parser, 3, 3, 0, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	a = args[0]
	b = args[1]
	c = args[2]
	return_value = testclinic_depr_star_pos2_len1_impl(ts, module, a, b, c)

exit:
	return return_value
}

func testclinic_depr_star_pos2_len1_impl(ts *ThreadState, module, a, b, c Value) Value {
	return Py_None
}

const testclinic_depr_star_pos2_len2_doc = "depr_star_pos2_len2($module, /, a, b, c, d)\n" +
	"--\n" +
	"\n" +
	"Note: Passing more than 2 positional arguments to\n" +
	"depr_star_pos2_len2() is deprecated. Parameters 'c' and 'd' will\n" +
	"become keyword-only parameters in Python 3.14.\n"

var testclinic_depr_star_pos2_len2_parser = _PyArg_Parser{
	keywords: []string{"a", "b", "c", "d"},
	fname:    "depr_star_pos2_len2",
}

func testclinic_depr_star_pos2_len2(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [4]Value
	var a Value
	var b Value
	var c Value
	var d Value

	if nargs > 2 && nargs <= 4 {
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning, "Passing more than 2 positional arguments to depr_star_pos2_len2() is deprecated. Parameters 'c' and 'd' will become keyword-only parameters in Python 3.14.", 1) != 0 {
			goto exit
		}
	}
	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_depr_star_pos2_len2_parser, 4, 4, 0, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	a = args[0]
	b = args[1]
	c = args[2]
	d = args[3]
	return_value = testclinic_depr_star_pos2_len2_impl(ts, module, a, b, c, d)

exit:
	return return_value
}

func testclinic_depr_star_pos2_len2_impl(ts *ThreadState, module, a, b, c, d Value) Value {
	return Py_None
}

const testclinic_depr_star_pos2_len2_with_kwd_doc = "depr_star_pos2_len2_with_kwd($module, /, a, b, c, d, *, e)\n" +
	"--\n" +
	"\n" +
	"Note: Passing more than 2 positional arguments to\n" +
	"depr_star_pos2_len2_with_kwd() is deprecated. Parameters 'c' and 'd'\n" +
	"will become keyword-only parameters in Python 3.14.\n"

var testclinic_depr_star_pos2_len2_with_kwd_parser = _PyArg_Parser{
	keywords: []string{"a", "b", "c", "d", "e"},
	fname:    "depr_star_pos2_len2_with_kwd",
}

func testclinic_depr_star_pos2_len2_with_kwd(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [5]Value
	var a Value
	var b Value
	var c Value
	var d Value
	var e Value

	if nargs > 2 && nargs <= 4 {
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning, "Passing more than 2 positional arguments to depr_star_pos2_len2_with_kwd() is deprecated. Parameters 'c' and 'd' will become keyword-only parameters in Python 3.14.", 1) != 0 {
			goto exit
		}
	}
	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_depr_star_pos2_len2_with_kwd_parser, 4, 4, 1, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	a = args[0]
	b = args[1]
	c = args[2]
	d = args[3]
	e = args[4]
	return_value = testclinic_depr_star_pos2_len2_with_kwd_impl(ts, module, a, b, c, d, e)

exit:
	return return_value
}

func testclinic_depr_star_pos2_len2_with_kwd_impl(ts *ThreadState, module, a, b, c, d, e Value) Value {
	return Py_None
}

const testclinic_depr_star_noinline_doc = "depr_star_noinline($module, /, a, b, c=None, *, d='')\n" +
	"--\n" +
	"\n" +
	"Note: Passing more than 1 positional argument to depr_star_noinline()\n" +
	"is deprecated. Parameters 'b' and 'c' will become keyword-only\n" +
	"parameters in Python 3.14.\n"

var testclinic_depr_star_noinline_kwlist = []string{"a", "b", "c", "d"}

func testclinic_depr_star_noinline(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var a Value
	var b Value
	c := Py_None
	d := ""
	var d_length int

	if nargs > 1 && nargs <= 3 {
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning, "Passing more than 1 positional argument to depr_star_noinline() is deprecated. Parameters 'b' and 'c' will become keyword-only parameters in Python 3.14.", 1) != 0 {
			goto exit
		}
	}
	if !PyArg_ParseArrayAndKeywords(ts, args, nargs, kwnames, "OO|O$s#:depr_star_noinline", testclinic_depr_star_noinline_kwlist,
		&a, &b, &c, &d, &d_length) { // _PyArg_ParseStackAndKeywords
		goto exit
	}
	return_value = testclinic_depr_star_noinline_impl(ts, module, a, b, c, d, d_length)

exit:
	return return_value
}

func testclinic_depr_star_noinline_impl(ts *ThreadState, module, a, b, c Value, d string, d_length int) Value {
	return Py_None
}

const testclinic_depr_star_multi_doc = "depr_star_multi($module, /, a, b, c, d, e, f, g, *, h)\n" +
	"--\n" +
	"\n" +
	"Note: Passing more than 1 positional argument to depr_star_multi() is\n" +
	"deprecated. Parameter 'b' will become a keyword-only parameter in\n" +
	"Python 3.16. Parameters 'c' and 'd' will become keyword-only\n" +
	"parameters in Python 3.15. Parameters 'e', 'f' and 'g' will become\n" +
	"keyword-only parameters in Python 3.14.\n"

var testclinic_depr_star_multi_parser = _PyArg_Parser{
	keywords: []string{"a", "b", "c", "d", "e", "f", "g", "h"},
	fname:    "depr_star_multi",
}

func testclinic_depr_star_multi(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [8]Value
	var a Value
	var b Value
	var c Value
	var d Value
	var e Value
	var f Value
	var g Value
	var h Value

	if nargs > 1 && nargs <= 7 {
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning, "Passing more than 1 positional argument to depr_star_multi() is deprecated. Parameter 'b' will become a keyword-only parameter in Python 3.16. Parameters 'c' and 'd' will become keyword-only parameters in Python 3.15. Parameters 'e', 'f' and 'g' will become keyword-only parameters in Python 3.14.", 1) != 0 {
			goto exit
		}
	}
	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_depr_star_multi_parser, 7, 7, 1, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	a = args[0]
	b = args[1]
	c = args[2]
	d = args[3]
	e = args[4]
	f = args[5]
	g = args[6]
	h = args[7]
	return_value = testclinic_depr_star_multi_impl(ts, module, a, b, c, d, e, f, g, h)

exit:
	return return_value
}

func testclinic_depr_star_multi_impl(ts *ThreadState, module, a, b, c, d, e, f, g, h Value) Value {
	return Py_None
}

const testclinic_depr_kwd_required_1_doc = "depr_kwd_required_1($module, a, /, b)\n" +
	"--\n" +
	"\n" +
	"Note: Passing keyword argument 'b' to depr_kwd_required_1() is\n" +
	"deprecated. Parameter 'b' will become positional-only in Python 3.14.\n"

var testclinic_depr_kwd_required_1_parser = _PyArg_Parser{
	keywords: []string{"", "b"},
	fname:    "depr_kwd_required_1",
}

func testclinic_depr_kwd_required_1(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [2]Value
	var a Value
	var b Value

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_depr_kwd_required_1_parser, 2, 2, 0, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if nargs < 2 {
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning, "Passing keyword argument 'b' to depr_kwd_required_1() is deprecated. Parameter 'b' will become positional-only in Python 3.14.", 1) != 0 {
			goto exit
		}
	}
	a = args[0]
	b = args[1]
	return_value = testclinic_depr_kwd_required_1_impl(ts, module, a, b)

exit:
	return return_value
}

func testclinic_depr_kwd_required_1_impl(ts *ThreadState, module, a, b Value) Value {
	return Py_None
}

const testclinic_depr_kwd_required_2_doc = "depr_kwd_required_2($module, a, /, b, c)\n" +
	"--\n" +
	"\n" +
	"Note: Passing keyword arguments 'b' and 'c' to depr_kwd_required_2()\n" +
	"is deprecated. Parameters 'b' and 'c' will become positional-only in\n" +
	"Python 3.14.\n"

var testclinic_depr_kwd_required_2_parser = _PyArg_Parser{
	keywords: []string{"", "b", "c"},
	fname:    "depr_kwd_required_2",
}

func testclinic_depr_kwd_required_2(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [3]Value
	var a Value
	var b Value
	var c Value

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_depr_kwd_required_2_parser, 3, 3, 0, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if nargs < 3 {
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning, "Passing keyword arguments 'b' and 'c' to depr_kwd_required_2() is deprecated. Parameters 'b' and 'c' will become positional-only in Python 3.14.", 1) != 0 {
			goto exit
		}
	}
	a = args[0]
	b = args[1]
	c = args[2]
	return_value = testclinic_depr_kwd_required_2_impl(ts, module, a, b, c)

exit:
	return return_value
}

func testclinic_depr_kwd_required_2_impl(ts *ThreadState, module, a, b, c Value) Value {
	return Py_None
}

const testclinic_depr_kwd_optional_1_doc = "depr_kwd_optional_1($module, a, /, b=None)\n" +
	"--\n" +
	"\n" +
	"Note: Passing keyword argument 'b' to depr_kwd_optional_1() is\n" +
	"deprecated. Parameter 'b' will become positional-only in Python 3.14.\n"

var testclinic_depr_kwd_optional_1_parser = _PyArg_Parser{
	keywords: []string{"", "b"},
	fname:    "depr_kwd_optional_1",
}

func testclinic_depr_kwd_optional_1(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [2]Value
	noptargs := len(args) - 1 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 1
	var a Value
	b := Py_None

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_depr_kwd_optional_1_parser, 1, 2, 0, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if kwnames != nil && PyTuple_GET_SIZE(kwnames) != 0 && nargs < 2 && !args[1].IsNULL() {
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning, "Passing keyword argument 'b' to depr_kwd_optional_1() is deprecated. Parameter 'b' will become positional-only in Python 3.14.", 1) != 0 {
			goto exit
		}
	}
	a = args[0]
	if noptargs == 0 {
		goto skip_optional_pos
	}
	b = args[1]
skip_optional_pos:
	return_value = testclinic_depr_kwd_optional_1_impl(ts, module, a, b)

exit:
	return return_value
}

func testclinic_depr_kwd_optional_1_impl(ts *ThreadState, module, a, b Value) Value {
	return Py_None
}

const testclinic_depr_kwd_optional_2_doc = "depr_kwd_optional_2($module, a, /, b=None, c=None)\n" +
	"--\n" +
	"\n" +
	"Note: Passing keyword arguments 'b' and 'c' to depr_kwd_optional_2()\n" +
	"is deprecated. Parameters 'b' and 'c' will become positional-only in\n" +
	"Python 3.14.\n"

var testclinic_depr_kwd_optional_2_parser = _PyArg_Parser{
	keywords: []string{"", "b", "c"},
	fname:    "depr_kwd_optional_2",
}

func testclinic_depr_kwd_optional_2(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [3]Value
	noptargs := len(args) - 1 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 1
	var a Value
	b := Py_None
	c := Py_None

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_depr_kwd_optional_2_parser, 1, 3, 0, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if kwnames != nil && PyTuple_GET_SIZE(kwnames) != 0 && ((nargs < 2 && !args[1].IsNULL()) || (nargs < 3 && !args[2].IsNULL())) {
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning, "Passing keyword arguments 'b' and 'c' to depr_kwd_optional_2() is deprecated. Parameters 'b' and 'c' will become positional-only in Python 3.14.", 1) != 0 {
			goto exit
		}
	}
	a = args[0]
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[1].IsNULL() {
		b = args[1]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	c = args[2]
skip_optional_pos:
	return_value = testclinic_depr_kwd_optional_2_impl(ts, module, a, b, c)

exit:
	return return_value
}

func testclinic_depr_kwd_optional_2_impl(ts *ThreadState, module, a, b, c Value) Value {
	return Py_None
}

const testclinic_depr_kwd_optional_3_doc = "depr_kwd_optional_3($module, /, a=None, b=None, c=None)\n" +
	"--\n" +
	"\n" +
	"Note: Passing keyword arguments 'a', 'b' and 'c' to\n" +
	"depr_kwd_optional_3() is deprecated. Parameters 'a', 'b' and 'c' will\n" +
	"become positional-only in Python 3.14.\n"

var testclinic_depr_kwd_optional_3_parser = _PyArg_Parser{
	keywords: []string{"a", "b", "c"},
	fname:    "depr_kwd_optional_3",
}

func testclinic_depr_kwd_optional_3(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [3]Value
	noptargs := len(args) - 0 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 0
	a := Py_None
	b := Py_None
	c := Py_None

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_depr_kwd_optional_3_parser, 0, 3, 0, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if kwnames != nil && PyTuple_GET_SIZE(kwnames) != 0 && ((nargs < 1 && !args[0].IsNULL()) || (nargs < 2 && !args[1].IsNULL()) || (nargs < 3 && !args[2].IsNULL())) {
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning, "Passing keyword arguments 'a', 'b' and 'c' to depr_kwd_optional_3() is deprecated. Parameters 'a', 'b' and 'c' will become positional-only in Python 3.14.", 1) != 0 {
			goto exit
		}
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[0].IsNULL() {
		a = args[0]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !args[1].IsNULL() {
		b = args[1]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	c = args[2]
skip_optional_pos:
	return_value = testclinic_depr_kwd_optional_3_impl(ts, module, a, b, c)

exit:
	return return_value
}

func testclinic_depr_kwd_optional_3_impl(ts *ThreadState, module, a, b, c Value) Value {
	return Py_None
}

const testclinic_depr_kwd_required_optional_doc = "depr_kwd_required_optional($module, a, /, b, c=None)\n" +
	"--\n" +
	"\n" +
	"Note: Passing keyword arguments 'b' and 'c' to\n" +
	"depr_kwd_required_optional() is deprecated. Parameters 'b' and 'c'\n" +
	"will become positional-only in Python 3.14.\n"

var testclinic_depr_kwd_required_optional_parser = _PyArg_Parser{
	keywords: []string{"", "b", "c"},
	fname:    "depr_kwd_required_optional",
}

func testclinic_depr_kwd_required_optional(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [3]Value
	noptargs := len(args) - 2 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 2
	var a Value
	var b Value
	c := Py_None

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_depr_kwd_required_optional_parser, 2, 3, 0, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if kwnames != nil && PyTuple_GET_SIZE(kwnames) != 0 && (nargs < 2 || (nargs < 3 && !args[2].IsNULL())) {
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning, "Passing keyword arguments 'b' and 'c' to depr_kwd_required_optional() is deprecated. Parameters 'b' and 'c' will become positional-only in Python 3.14.", 1) != 0 {
			goto exit
		}
	}
	a = args[0]
	b = args[1]
	if noptargs == 0 {
		goto skip_optional_pos
	}
	c = args[2]
skip_optional_pos:
	return_value = testclinic_depr_kwd_required_optional_impl(ts, module, a, b, c)

exit:
	return return_value
}

func testclinic_depr_kwd_required_optional_impl(ts *ThreadState, module, a, b, c Value) Value {
	return Py_None
}

const testclinic_depr_kwd_noinline_doc = "depr_kwd_noinline($module, a, /, b, c=None, d='')\n" +
	"--\n" +
	"\n" +
	"Note: Passing keyword arguments 'b' and 'c' to depr_kwd_noinline() is\n" +
	"deprecated. Parameters 'b' and 'c' will become positional-only in\n" +
	"Python 3.14.\n"

var testclinic_depr_kwd_noinline_kwlist = []string{"", "b", "c", "d"}

func testclinic_depr_kwd_noinline(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var a Value
	var b Value
	c := Py_None
	d := ""
	var d_length int

	if !PyArg_ParseArrayAndKeywords(ts, args, nargs, kwnames, "OO|Os#:depr_kwd_noinline", testclinic_depr_kwd_noinline_kwlist,
		&a, &b, &c, &d, &d_length) { // _PyArg_ParseStackAndKeywords
		goto exit
	}
	if kwnames != nil && PyTuple_GET_SIZE(kwnames) != 0 && (nargs < 2 || (nargs < 3 && PySequence_Contains(ts, kwnames.value(), PyUnicode_FromString("c")) != 0)) {
		if PyErr_Occurred(ts) != nil {
			goto exit
		}
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning, "Passing keyword arguments 'b' and 'c' to depr_kwd_noinline() is deprecated. Parameters 'b' and 'c' will become positional-only in Python 3.14.", 1) != 0 {
			goto exit
		}
	}
	return_value = testclinic_depr_kwd_noinline_impl(ts, module, a, b, c, d, d_length)

exit:
	return return_value
}

func testclinic_depr_kwd_noinline_impl(ts *ThreadState, module, a, b, c Value, d string, d_length int) Value {
	return Py_None
}

const testclinic_depr_kwd_multi_doc = "depr_kwd_multi($module, a, /, b, c, d, e, f, g, h)\n" +
	"--\n" +
	"\n" +
	"Note: Passing keyword arguments 'b', 'c', 'd', 'e', 'f' and 'g' to\n" +
	"depr_kwd_multi() is deprecated. Parameter 'b' will become positional-\n" +
	"only in Python 3.14. Parameters 'c' and 'd' will become positional-\n" +
	"only in Python 3.15. Parameters 'e', 'f' and 'g' will become\n" +
	"positional-only in Python 3.16.\n"

var testclinic_depr_kwd_multi_parser = _PyArg_Parser{
	keywords: []string{"", "b", "c", "d", "e", "f", "g", "h"},
	fname:    "depr_kwd_multi",
}

func testclinic_depr_kwd_multi(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [8]Value
	var a Value
	var b Value
	var c Value
	var d Value
	var e Value
	var f Value
	var g Value
	var h Value

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_depr_kwd_multi_parser, 8, 8, 0, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if nargs < 7 {
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning, "Passing keyword arguments 'b', 'c', 'd', 'e', 'f' and 'g' to depr_kwd_multi() is deprecated. Parameter 'b' will become positional-only in Python 3.14. Parameters 'c' and 'd' will become positional-only in Python 3.15. Parameters 'e', 'f' and 'g' will become positional-only in Python 3.16.", 1) != 0 {
			goto exit
		}
	}
	a = args[0]
	b = args[1]
	c = args[2]
	d = args[3]
	e = args[4]
	f = args[5]
	g = args[6]
	h = args[7]
	return_value = testclinic_depr_kwd_multi_impl(ts, module, a, b, c, d, e, f, g, h)

exit:
	return return_value
}

func testclinic_depr_kwd_multi_impl(ts *ThreadState, module, a, b, c, d, e, f, g, h Value) Value {
	return Py_None
}

const testclinic_depr_multi_doc = "depr_multi($module, a, /, b, c, d, e, f, *, g)\n" +
	"--\n" +
	"\n" +
	"Note: Passing keyword arguments 'b' and 'c' to depr_multi() is\n" +
	"deprecated. Parameter 'b' will become positional-only in Python 3.14.\n" +
	"Parameter 'c' will become positional-only in Python 3.15.\n" +
	"\n" +
	"\n" +
	"Note: Passing more than 4 positional arguments to depr_multi() is\n" +
	"deprecated. Parameter 'e' will become a keyword-only parameter in\n" +
	"Python 3.15. Parameter 'f' will become a keyword-only parameter in\n" +
	"Python 3.14.\n"

var testclinic_depr_multi_parser = _PyArg_Parser{
	keywords: []string{"", "b", "c", "d", "e", "f", "g"},
	fname:    "depr_multi",
}

func testclinic_depr_multi(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)

	var argsbuf [7]Value
	var a Value
	var b Value
	var c Value
	var d Value
	var e Value
	var f Value
	var g Value

	if nargs > 4 && nargs <= 6 {
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning, "Passing more than 4 positional arguments to depr_multi() is deprecated. Parameter 'e' will become a keyword-only parameter in Python 3.15. Parameter 'f' will become a keyword-only parameter in Python 3.14.", 1) != 0 {
			goto exit
		}
	}
	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testclinic_depr_multi_parser, 6, 6, 1, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if nargs < 3 {
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning, "Passing keyword arguments 'b' and 'c' to depr_multi() is deprecated. Parameter 'b' will become positional-only in Python 3.14. Parameter 'c' will become positional-only in Python 3.15.", 1) != 0 {
			goto exit
		}
	}
	a = args[0]
	b = args[1]
	c = args[2]
	d = args[3]
	e = args[4]
	f = args[5]
	g = args[6]
	return_value = testclinic_depr_multi_impl(ts, module, a, b, c, d, e, f, g)

exit:
	return return_value
}

func testclinic_depr_multi_impl(ts *ThreadState, module, a, b, c, d, e, f, g Value) Value {
	return Py_None
}

const testclinic_lone_kwds_doc = "lone_kwds($module, /, **kwds)\n" +
	"--\n" +
	"\n"

func testclinic_lone_kwds(ts *ThreadState, module Value, args *TupleObject, kwargs *DictObject) Value {
	return_value := NULL
	var __clinic_kwds Value

	if !_PyArg_NoPositional(ts, "lone_kwds", args) {
		goto exit
	}
	if kwargs == nil {
		__clinic_kwds = PyDict_New()
		if __clinic_kwds.IsNULL() {
			goto exit
		}
	} else {
		__clinic_kwds = kwargs.value()
	}
	return_value = testclinic_lone_kwds_impl(ts, module, __clinic_kwds)

exit:

	return return_value
}

func testclinic_lone_kwds_impl(ts *ThreadState, module, kwds Value) Value {
	return testclinic_pack_arguments_newref(ts, kwds)
}

const testclinic_kwds_with_pos_only_doc = "kwds_with_pos_only($module, a, b, /, **kwds)\n" +
	"--\n" +
	"\n"

func testclinic_kwds_with_pos_only(ts *ThreadState, module Value, args *TupleObject, kwargs *DictObject) Value {
	return_value := NULL
	var a Value
	var b Value
	var __clinic_kwds Value

	if !_PyArg_CheckPositional(ts, "kwds_with_pos_only", PyTuple_GET_SIZE(args), 2, 2) {
		goto exit
	}
	a = PyTuple_GET_ITEM(args, 0)
	b = PyTuple_GET_ITEM(args, 1)
	if kwargs == nil {
		__clinic_kwds = PyDict_New()
		if __clinic_kwds.IsNULL() {
			goto exit
		}
	} else {
		__clinic_kwds = kwargs.value()
	}
	return_value = testclinic_kwds_with_pos_only_impl(ts, module, a, b, __clinic_kwds)

exit:

	return return_value
}

func testclinic_kwds_with_pos_only_impl(ts *ThreadState, module, a, b, kwds Value) Value {
	return testclinic_pack_arguments_newref(ts, a, b, kwds)
}

const testclinic_kwds_with_optional_pos_only_doc = "kwds_with_optional_pos_only($module, a, b=None, /, **kwds)\n" +
	"--\n" +
	"\n"

func testclinic_kwds_with_optional_pos_only(ts *ThreadState, module Value, args *TupleObject, kwargs *DictObject) Value {
	return_value := NULL
	var a Value
	b := Py_None
	var __clinic_kwds Value

	if !_PyArg_CheckPositional(ts, "kwds_with_optional_pos_only", PyTuple_GET_SIZE(args), 1, 2) {
		goto exit
	}
	a = PyTuple_GET_ITEM(args, 0)
	if PyTuple_GET_SIZE(args) < 2 {
		goto skip_optional
	}
	b = PyTuple_GET_ITEM(args, 1)
skip_optional:
	if kwargs == nil {
		__clinic_kwds = PyDict_New()
		if __clinic_kwds.IsNULL() {
			goto exit
		}
	} else {
		__clinic_kwds = kwargs.value()
	}
	return_value = testclinic_kwds_with_optional_pos_only_impl(ts, module, a, b, __clinic_kwds)

exit:

	return return_value
}

func testclinic_kwds_with_optional_pos_only_impl(ts *ThreadState, module, a, b, kwds Value) Value {
	return testclinic_pack_arguments_newref(ts, a, b, kwds)
}

const testclinic_kwds_with_stararg_doc = "kwds_with_stararg($module, /, *args, **kwds)\n" +
	"--\n" +
	"\n"

func testclinic_kwds_with_stararg(ts *ThreadState, module Value, args *TupleObject, kwargs *DictObject) Value {
	return_value := NULL
	var __clinic_args Value
	var __clinic_kwds Value

	__clinic_args = args.value()
	if kwargs == nil {
		__clinic_kwds = PyDict_New()
		if __clinic_kwds.IsNULL() {
			goto exit
		}
	} else {
		__clinic_kwds = kwargs.value()
	}
	return_value = testclinic_kwds_with_stararg_impl(ts, module, __clinic_args, __clinic_kwds)

exit:

	return return_value
}

func testclinic_kwds_with_stararg_impl(ts *ThreadState, module, args, kwds Value) Value {
	return testclinic_pack_arguments_newref(ts, args, kwds)
}

const testclinic_kwds_with_pos_only_and_stararg_doc = "kwds_with_pos_only_and_stararg($module, a, b, /, *args, **kwds)\n" +
	"--\n" +
	"\n"

func testclinic_kwds_with_pos_only_and_stararg(ts *ThreadState, module Value, args *TupleObject, kwargs *DictObject) Value {
	return_value := NULL
	var a Value
	var b Value
	var __clinic_args Value
	var __clinic_kwds Value

	if !_PyArg_CheckPositional(ts, "kwds_with_pos_only_and_stararg", PyTuple_GET_SIZE(args), 2, math.MaxInt) {
		goto exit
	}
	a = PyTuple_GET_ITEM(args, 0)
	b = PyTuple_GET_ITEM(args, 1)
	__clinic_args = PyTuple_GetSlice(ts, args.value(), 2, math.MaxInt)
	if __clinic_args.IsNULL() {
		goto exit
	}
	if kwargs == nil {
		__clinic_kwds = PyDict_New()
		if __clinic_kwds.IsNULL() {
			goto exit
		}
	} else {
		__clinic_kwds = kwargs.value()
	}
	return_value = testclinic_kwds_with_pos_only_and_stararg_impl(ts, module, a, b, __clinic_args, __clinic_kwds)

exit:

	return return_value
}

func testclinic_kwds_with_pos_only_and_stararg_impl(ts *ThreadState, module, a, b, args, kwds Value) Value {
	return testclinic_pack_arguments_newref(ts, a, b, args, kwds)
}

var testclinic_test_class_methods = []PyMethodDef{
	{MlName: "get_defining_class", MlMeth: methMethod(_testclinic_TestClass_get_defining_class), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _testclinic_TestClass_get_defining_class_doc},
	{MlName: "get_defining_class_arg", MlMeth: methMethod(_testclinic_TestClass_get_defining_class_arg), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _testclinic_TestClass_get_defining_class_arg_doc},
	{MlName: "defclass_varpos", MlMeth: methMethod(_testclinic_TestClass_defclass_varpos), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _testclinic_TestClass_defclass_varpos_doc},
	{MlName: "defclass_posonly_varpos", MlMeth: methMethod(_testclinic_TestClass_defclass_posonly_varpos), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _testclinic_TestClass_defclass_posonly_varpos_doc},
	{MlName: "varpos_no_fastcall", MlMeth: methVarargs(_testclinic_TestClass_varpos_no_fastcall), MlFlags: METH_VARARGS | METH_CLASS, MlDoc: _testclinic_TestClass_varpos_no_fastcall_doc},
	{MlName: "posonly_varpos_no_fastcall", MlMeth: methVarargs(_testclinic_TestClass_posonly_varpos_no_fastcall), MlFlags: METH_VARARGS | METH_CLASS, MlDoc: _testclinic_TestClass_posonly_varpos_no_fastcall_doc},
	{MlName: "posonly_req_opt_varpos_no_fastcall", MlMeth: methVarargs(_testclinic_TestClass_posonly_req_opt_varpos_no_fastcall), MlFlags: METH_VARARGS | METH_CLASS, MlDoc: _testclinic_TestClass_posonly_req_opt_varpos_no_fastcall_doc},
	{MlName: "posonly_poskw_varpos_no_fastcall", MlMeth: methVarargsKw(_testclinic_TestClass_posonly_poskw_varpos_no_fastcall), MlFlags: METH_VARARGS | METH_KEYWORDS | METH_CLASS, MlDoc: _testclinic_TestClass_posonly_poskw_varpos_no_fastcall_doc},
	{MlName: "varpos_array_no_fastcall", MlMeth: methVarargs(_testclinic_TestClass_varpos_array_no_fastcall), MlFlags: METH_VARARGS | METH_CLASS, MlDoc: _testclinic_TestClass_varpos_array_no_fastcall_doc},
	{MlName: "posonly_varpos_array_no_fastcall", MlMeth: methVarargs(_testclinic_TestClass_posonly_varpos_array_no_fastcall), MlFlags: METH_VARARGS | METH_CLASS, MlDoc: _testclinic_TestClass_posonly_varpos_array_no_fastcall_doc},
	{MlName: "posonly_req_opt_varpos_array_no_fastcall", MlMeth: methVarargs(_testclinic_TestClass_posonly_req_opt_varpos_array_no_fastcall), MlFlags: METH_VARARGS | METH_CLASS, MlDoc: _testclinic_TestClass_posonly_req_opt_varpos_array_no_fastcall_doc},
	{MlName: "posonly_poskw_varpos_array_no_fastcall", MlMeth: methVarargsKw(_testclinic_TestClass_posonly_poskw_varpos_array_no_fastcall), MlFlags: METH_VARARGS | METH_KEYWORDS | METH_CLASS, MlDoc: _testclinic_TestClass_posonly_poskw_varpos_array_no_fastcall_doc},
}

var testclinic_TestClass TypeObject

var testclinic_depr_star_new_methods = []PyMethodDef{
	{MlName: "cloned", MlMeth: methFastcallKw(testclinic_depr_star_new_clone), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_depr_star_new_clone_doc},
}

var testclinic_DeprStarNew TypeObject

var testclinic_depr_star_init_methods = []PyMethodDef{
	{MlName: "cloned", MlMeth: methFastcallKw(testclinic_depr_star_init_clone), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_depr_star_init_clone_doc},
}

var (
	testclinic_DeprStarInit         TypeObject
	testclinic_DeprStarInitNoInline TypeObject
	testclinic_DeprKwdNew           TypeObject
	testclinic_DeprKwdInit          TypeObject
	testclinic_DeprKwdInitNoInline  TypeObject
)

var testclinic_tester_methods = []PyMethodDef{
	{MlName: "test_empty_function", MlMeth: methNoargs(testclinic_test_empty_function), MlFlags: METH_NOARGS, MlDoc: testclinic_test_empty_function_doc},
	{MlName: "objects_converter", MlMeth: methFastcall(testclinic_objects_converter), MlFlags: METH_FASTCALL, MlDoc: testclinic_objects_converter_doc},
	{MlName: "bytes_object_converter", MlMeth: methO(testclinic_bytes_object_converter), MlFlags: METH_O, MlDoc: testclinic_bytes_object_converter_doc},
	{MlName: "byte_array_object_converter", MlMeth: methO(testclinic_byte_array_object_converter), MlFlags: METH_O, MlDoc: testclinic_byte_array_object_converter_doc},
	{MlName: "unicode_converter", MlMeth: methO(testclinic_unicode_converter), MlFlags: METH_O, MlDoc: testclinic_unicode_converter_doc},
	{MlName: "bool_converter", MlMeth: methFastcall(testclinic_bool_converter), MlFlags: METH_FASTCALL, MlDoc: testclinic_bool_converter_doc},
	{MlName: "bool_converter_c_default", MlMeth: methFastcall(testclinic_bool_converter_c_default), MlFlags: METH_FASTCALL, MlDoc: testclinic_bool_converter_c_default_doc},
	{MlName: "char_converter", MlMeth: methFastcall(testclinic_char_converter), MlFlags: METH_FASTCALL, MlDoc: testclinic_char_converter_doc},
	{MlName: "unsigned_char_converter", MlMeth: methFastcall(testclinic_unsigned_char_converter), MlFlags: METH_FASTCALL, MlDoc: testclinic_unsigned_char_converter_doc},
	{MlName: "short_converter", MlMeth: methFastcall(testclinic_short_converter), MlFlags: METH_FASTCALL, MlDoc: testclinic_short_converter_doc},
	{MlName: "unsigned_short_converter", MlMeth: methFastcall(testclinic_unsigned_short_converter), MlFlags: METH_FASTCALL, MlDoc: testclinic_unsigned_short_converter_doc},
	{MlName: "int_converter", MlMeth: methFastcall(testclinic_int_converter), MlFlags: METH_FASTCALL, MlDoc: testclinic_int_converter_doc},
	{MlName: "unsigned_int_converter", MlMeth: methFastcall(testclinic_unsigned_int_converter), MlFlags: METH_FASTCALL, MlDoc: testclinic_unsigned_int_converter_doc},
	{MlName: "long_converter", MlMeth: methFastcall(testclinic_long_converter), MlFlags: METH_FASTCALL, MlDoc: testclinic_long_converter_doc},
	{MlName: "unsigned_long_converter", MlMeth: methFastcall(testclinic_unsigned_long_converter), MlFlags: METH_FASTCALL, MlDoc: testclinic_unsigned_long_converter_doc},
	{MlName: "long_long_converter", MlMeth: methFastcall(testclinic_long_long_converter), MlFlags: METH_FASTCALL, MlDoc: testclinic_long_long_converter_doc},
	{MlName: "unsigned_long_long_converter", MlMeth: methFastcall(testclinic_unsigned_long_long_converter), MlFlags: METH_FASTCALL, MlDoc: testclinic_unsigned_long_long_converter_doc},
	{MlName: "py_ssize_t_converter", MlMeth: methFastcall(testclinic_py_ssize_t_converter), MlFlags: METH_FASTCALL, MlDoc: testclinic_py_ssize_t_converter_doc},
	{MlName: "slice_index_converter", MlMeth: methFastcall(testclinic_slice_index_converter), MlFlags: METH_FASTCALL, MlDoc: testclinic_slice_index_converter_doc},
	{MlName: "size_t_converter", MlMeth: methFastcall(testclinic_size_t_converter), MlFlags: METH_FASTCALL, MlDoc: testclinic_size_t_converter_doc},
	{MlName: "float_converter", MlMeth: methFastcall(testclinic_float_converter), MlFlags: METH_FASTCALL, MlDoc: testclinic_float_converter_doc},
	{MlName: "double_converter", MlMeth: methFastcall(testclinic_double_converter), MlFlags: METH_FASTCALL, MlDoc: testclinic_double_converter_doc},
	{MlName: "py_complex_converter", MlMeth: methO(testclinic_py_complex_converter), MlFlags: METH_O, MlDoc: testclinic_py_complex_converter_doc},
	{MlName: "str_converter", MlMeth: methFastcall(testclinic_str_converter), MlFlags: METH_FASTCALL, MlDoc: testclinic_str_converter_doc},
	{MlName: "str_converter_encoding", MlMeth: methFastcall(testclinic_str_converter_encoding), MlFlags: METH_FASTCALL, MlDoc: testclinic_str_converter_encoding_doc},
	{MlName: "py_buffer_converter", MlMeth: methFastcall(testclinic_py_buffer_converter), MlFlags: METH_FASTCALL, MlDoc: testclinic_py_buffer_converter_doc},
	{MlName: "keywords", MlMeth: methFastcallKw(testclinic_keywords), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_keywords_doc},
	{MlName: "keywords_kwonly", MlMeth: methFastcallKw(testclinic_keywords_kwonly), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_keywords_kwonly_doc},
	{MlName: "keywords_opt", MlMeth: methFastcallKw(testclinic_keywords_opt), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_keywords_opt_doc},
	{MlName: "keywords_opt_kwonly", MlMeth: methFastcallKw(testclinic_keywords_opt_kwonly), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_keywords_opt_kwonly_doc},
	{MlName: "keywords_kwonly_opt", MlMeth: methFastcallKw(testclinic_keywords_kwonly_opt), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_keywords_kwonly_opt_doc},
	{MlName: "posonly_keywords", MlMeth: methFastcallKw(testclinic_posonly_keywords), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_posonly_keywords_doc},
	{MlName: "posonly_kwonly", MlMeth: methFastcallKw(testclinic_posonly_kwonly), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_posonly_kwonly_doc},
	{MlName: "posonly_keywords_kwonly", MlMeth: methFastcallKw(testclinic_posonly_keywords_kwonly), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_posonly_keywords_kwonly_doc},
	{MlName: "posonly_keywords_opt", MlMeth: methFastcallKw(testclinic_posonly_keywords_opt), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_posonly_keywords_opt_doc},
	{MlName: "posonly_opt_keywords_opt", MlMeth: methFastcallKw(testclinic_posonly_opt_keywords_opt), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_posonly_opt_keywords_opt_doc},
	{MlName: "posonly_kwonly_opt", MlMeth: methFastcallKw(testclinic_posonly_kwonly_opt), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_posonly_kwonly_opt_doc},
	{MlName: "posonly_opt_kwonly_opt", MlMeth: methFastcallKw(testclinic_posonly_opt_kwonly_opt), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_posonly_opt_kwonly_opt_doc},
	{MlName: "posonly_keywords_kwonly_opt", MlMeth: methFastcallKw(testclinic_posonly_keywords_kwonly_opt), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_posonly_keywords_kwonly_opt_doc},
	{MlName: "posonly_keywords_opt_kwonly_opt", MlMeth: methFastcallKw(testclinic_posonly_keywords_opt_kwonly_opt), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_posonly_keywords_opt_kwonly_opt_doc},
	{MlName: "posonly_opt_keywords_opt_kwonly_opt", MlMeth: methFastcallKw(testclinic_posonly_opt_keywords_opt_kwonly_opt), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_posonly_opt_keywords_opt_kwonly_opt_doc},
	{MlName: "keyword_only_parameter", MlMeth: methFastcallKw(testclinic_keyword_only_parameter), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_keyword_only_parameter_doc},
	{MlName: "varpos", MlMeth: methFastcall(testclinic_varpos), MlFlags: METH_FASTCALL, MlDoc: testclinic_varpos_doc},
	{MlName: "posonly_varpos", MlMeth: methFastcall(testclinic_posonly_varpos), MlFlags: METH_FASTCALL, MlDoc: testclinic_posonly_varpos_doc},
	{MlName: "posonly_req_opt_varpos", MlMeth: methFastcall(testclinic_posonly_req_opt_varpos), MlFlags: METH_FASTCALL, MlDoc: testclinic_posonly_req_opt_varpos_doc},
	{MlName: "posonly_poskw_varpos", MlMeth: methFastcallKw(testclinic_posonly_poskw_varpos), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_posonly_poskw_varpos_doc},
	{MlName: "poskw_varpos", MlMeth: methFastcallKw(testclinic_poskw_varpos), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_poskw_varpos_doc},
	{MlName: "poskw_varpos_kwonly_opt", MlMeth: methFastcallKw(testclinic_poskw_varpos_kwonly_opt), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_poskw_varpos_kwonly_opt_doc},
	{MlName: "poskw_varpos_kwonly_opt2", MlMeth: methFastcallKw(testclinic_poskw_varpos_kwonly_opt2), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_poskw_varpos_kwonly_opt2_doc},
	{MlName: "varpos_kwonly_opt", MlMeth: methFastcallKw(testclinic_varpos_kwonly_opt), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_varpos_kwonly_opt_doc},
	{MlName: "varpos_kwonly_req_opt", MlMeth: methFastcallKw(testclinic_varpos_kwonly_req_opt), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_varpos_kwonly_req_opt_doc},
	{MlName: "varpos_array", MlMeth: methFastcall(testclinic_varpos_array), MlFlags: METH_FASTCALL, MlDoc: testclinic_varpos_array_doc},
	{MlName: "posonly_varpos_array", MlMeth: methFastcall(testclinic_posonly_varpos_array), MlFlags: METH_FASTCALL, MlDoc: testclinic_posonly_varpos_array_doc},
	{MlName: "posonly_req_opt_varpos_array", MlMeth: methFastcall(testclinic_posonly_req_opt_varpos_array), MlFlags: METH_FASTCALL, MlDoc: testclinic_posonly_req_opt_varpos_array_doc},
	{MlName: "posonly_poskw_varpos_array", MlMeth: methFastcallKw(testclinic_posonly_poskw_varpos_array), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_posonly_poskw_varpos_array_doc},
	{MlName: "group_and_opt", MlMeth: methVarargs(testclinic_group_and_opt), MlFlags: METH_VARARGS, MlDoc: testclinic_group_and_opt_doc},
	{MlName: "group_and_two_opt", MlMeth: methVarargs(testclinic_group_and_two_opt), MlFlags: METH_VARARGS, MlDoc: testclinic_group_and_two_opt_doc},
	{MlName: "gh_32092_oob", MlMeth: methFastcallKw(testclinic_gh_32092_oob), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_gh_32092_oob_doc},
	{MlName: "gh_32092_kw_pass", MlMeth: methFastcallKw(testclinic_gh_32092_kw_pass), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_gh_32092_kw_pass_doc},
	{MlName: "gh_99233_refcount", MlMeth: methFastcall(testclinic_gh_99233_refcount), MlFlags: METH_FASTCALL, MlDoc: testclinic_gh_99233_refcount_doc},
	{MlName: "gh_99240_double_free", MlMeth: methFastcall(testclinic_gh_99240_double_free), MlFlags: METH_FASTCALL, MlDoc: testclinic_gh_99240_double_free_doc},
	{MlName: "null_or_tuple_for_varargs", MlMeth: methFastcallKw(testclinic_null_or_tuple_for_varargs), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_null_or_tuple_for_varargs_doc},
	{MlName: "clone_f1", MlMeth: methFastcallKw(testclinic_clone_f1), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_clone_f1_doc},
	{MlName: "clone_f2", MlMeth: methFastcallKw(testclinic_clone_f2), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_clone_f2_doc},
	{MlName: "clone_with_conv_f1", MlMeth: methFastcallKw(testclinic_clone_with_conv_f1), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_clone_with_conv_f1_doc},
	{MlName: "clone_with_conv_f2", MlMeth: methFastcallKw(testclinic_clone_with_conv_f2), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_clone_with_conv_f2_doc},
	{MlName: "depr_star_pos0_len1", MlMeth: methFastcallKw(testclinic_depr_star_pos0_len1), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_depr_star_pos0_len1_doc},
	{MlName: "depr_star_pos0_len2", MlMeth: methFastcallKw(testclinic_depr_star_pos0_len2), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_depr_star_pos0_len2_doc},
	{MlName: "depr_star_pos0_len3_with_kwd", MlMeth: methFastcallKw(testclinic_depr_star_pos0_len3_with_kwd), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_depr_star_pos0_len3_with_kwd_doc},
	{MlName: "depr_star_pos1_len1_opt", MlMeth: methFastcallKw(testclinic_depr_star_pos1_len1_opt), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_depr_star_pos1_len1_opt_doc},
	{MlName: "depr_star_pos1_len1", MlMeth: methFastcallKw(testclinic_depr_star_pos1_len1), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_depr_star_pos1_len1_doc},
	{MlName: "depr_star_pos1_len2_with_kwd", MlMeth: methFastcallKw(testclinic_depr_star_pos1_len2_with_kwd), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_depr_star_pos1_len2_with_kwd_doc},
	{MlName: "depr_star_pos2_len1", MlMeth: methFastcallKw(testclinic_depr_star_pos2_len1), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_depr_star_pos2_len1_doc},
	{MlName: "depr_star_pos2_len2", MlMeth: methFastcallKw(testclinic_depr_star_pos2_len2), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_depr_star_pos2_len2_doc},
	{MlName: "depr_star_pos2_len2_with_kwd", MlMeth: methFastcallKw(testclinic_depr_star_pos2_len2_with_kwd), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_depr_star_pos2_len2_with_kwd_doc},
	{MlName: "depr_star_noinline", MlMeth: methFastcallKw(testclinic_depr_star_noinline), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_depr_star_noinline_doc},
	{MlName: "depr_star_multi", MlMeth: methFastcallKw(testclinic_depr_star_multi), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_depr_star_multi_doc},
	{MlName: "depr_kwd_required_1", MlMeth: methFastcallKw(testclinic_depr_kwd_required_1), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_depr_kwd_required_1_doc},
	{MlName: "depr_kwd_required_2", MlMeth: methFastcallKw(testclinic_depr_kwd_required_2), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_depr_kwd_required_2_doc},
	{MlName: "depr_kwd_optional_1", MlMeth: methFastcallKw(testclinic_depr_kwd_optional_1), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_depr_kwd_optional_1_doc},
	{MlName: "depr_kwd_optional_2", MlMeth: methFastcallKw(testclinic_depr_kwd_optional_2), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_depr_kwd_optional_2_doc},
	{MlName: "depr_kwd_optional_3", MlMeth: methFastcallKw(testclinic_depr_kwd_optional_3), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_depr_kwd_optional_3_doc},
	{MlName: "depr_kwd_required_optional", MlMeth: methFastcallKw(testclinic_depr_kwd_required_optional), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_depr_kwd_required_optional_doc},
	{MlName: "depr_kwd_noinline", MlMeth: methFastcallKw(testclinic_depr_kwd_noinline), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_depr_kwd_noinline_doc},
	{MlName: "depr_kwd_multi", MlMeth: methFastcallKw(testclinic_depr_kwd_multi), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_depr_kwd_multi_doc},
	{MlName: "depr_multi", MlMeth: methFastcallKw(testclinic_depr_multi), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: testclinic_depr_multi_doc},
	{MlName: "lone_kwds", MlMeth: methVarargsKw(testclinic_lone_kwds), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: testclinic_lone_kwds_doc},
	{MlName: "kwds_with_pos_only", MlMeth: methVarargsKw(testclinic_kwds_with_pos_only), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: testclinic_kwds_with_pos_only_doc},
	{MlName: "kwds_with_optional_pos_only", MlMeth: methVarargsKw(testclinic_kwds_with_optional_pos_only), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: testclinic_kwds_with_optional_pos_only_doc},
	{MlName: "kwds_with_stararg", MlMeth: methVarargsKw(testclinic_kwds_with_stararg), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: testclinic_kwds_with_stararg_doc},
	{MlName: "kwds_with_pos_only_and_stararg", MlMeth: methVarargsKw(testclinic_kwds_with_pos_only_and_stararg), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: testclinic_kwds_with_pos_only_and_stararg_doc},
}

var _testclinic_module = PyModuleDef{
	MName:    "_testclinic",
	MSize:    0,
	MMethods: testclinic_tester_methods,
}

func PyInit__testclinic(ts *ThreadState) Value {
	m := PyModule_Create(ts, &_testclinic_module)
	if m.IsNULL() {
		return NULL
	}
	for _, t := range []*TypeObject{
		&testclinic_TestClass,
		&testclinic_DeprStarNew,
		&testclinic_DeprStarInit,
		&testclinic_DeprStarInitNoInline,
		&testclinic_DeprKwdNew,
		&testclinic_DeprKwdInit,
		&testclinic_DeprKwdInitNoInline,
	} {
		if PyModule_AddType(ts, m, t) < 0 {
			return NULL
		}
	}
	return m
}

func init() {
	testclinic_TestClass = TypeObject{
		TpName:      "_testclinic.TestClass",
		TpBasicsize: 16, // sizeof(PyObject)
		TpFlags:     Py_TPFLAGS_DEFAULT,
		TpNew:       PyType_GenericNew,
		TpMethods:   testclinic_test_class_methods,
		layout:      layoutOf[Object](0),
	}
	testclinic_DeprStarNew = TypeObject{
		TpName:      "_testclinic.DeprStarNew",
		TpBasicsize: 16, // sizeof(PyObject)
		TpNew:       testclinic_depr_star_new,
		TpFlags:     Py_TPFLAGS_DEFAULT,
		TpMethods:   testclinic_depr_star_new_methods,
		layout:      layoutOf[Object](0),
	}
	testclinic_DeprStarInit = TypeObject{
		TpName:      "_testclinic.DeprStarInit",
		TpBasicsize: 16, // sizeof(PyObject)
		TpNew:       PyType_GenericNew,
		TpInit:      testclinic_depr_star_init,
		TpFlags:     Py_TPFLAGS_DEFAULT,
		TpMethods:   testclinic_depr_star_init_methods,
		layout:      layoutOf[Object](0),
	}
	testclinic_DeprStarInitNoInline = TypeObject{
		TpName:      "_testclinic.DeprStarInitNoInline",
		TpBasicsize: 16, // sizeof(PyObject)
		TpNew:       PyType_GenericNew,
		TpInit:      testclinic_depr_star_init_noinline,
		TpFlags:     Py_TPFLAGS_DEFAULT,
		layout:      layoutOf[Object](0),
	}
	testclinic_DeprKwdNew = TypeObject{
		TpName:      "_testclinic.DeprKwdNew",
		TpBasicsize: 16, // sizeof(PyObject)
		TpNew:       testclinic_depr_kwd_new,
		TpFlags:     Py_TPFLAGS_DEFAULT,
		layout:      layoutOf[Object](0),
	}
	testclinic_DeprKwdInit = TypeObject{
		TpName:      "_testclinic.DeprKwdInit",
		TpBasicsize: 16, // sizeof(PyObject)
		TpNew:       PyType_GenericNew,
		TpInit:      testclinic_depr_kwd_init,
		TpFlags:     Py_TPFLAGS_DEFAULT,
		layout:      layoutOf[Object](0),
	}
	testclinic_DeprKwdInitNoInline = TypeObject{
		TpName:      "_testclinic.DeprKwdInitNoInline",
		TpBasicsize: 16, // sizeof(PyObject)
		TpNew:       PyType_GenericNew,
		TpInit:      testclinic_depr_kwd_init_noinline,
		TpFlags:     Py_TPFLAGS_DEFAULT,
		layout:      layoutOf[Object](0),
	}
	registerStaticType(&testclinic_TestClass)
	registerStaticType(&testclinic_DeprStarNew)
	registerStaticType(&testclinic_DeprStarInit)
	registerStaticType(&testclinic_DeprStarInitNoInline)
	registerStaticType(&testclinic_DeprKwdNew)
	registerStaticType(&testclinic_DeprKwdInit)
	registerStaticType(&testclinic_DeprKwdInitNoInline)
	testcapiLibrary("_testclinic", map[string]any{
		"PyInit__testclinic": PyInit__testclinic,
	})
}
