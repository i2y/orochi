//go:build testcapi

// Translates Modules/_testcapi/float.c and clinic/float.c.h of CPython
// 3.15.3.

package vm

import "bytes"

func init() {
	testcapi_module.add(testcapi_float_methods, testcapi_Init_Float)
}

func testcapi_float_pack_impl(ts *ThreadState, module Value, size int, d float64, le int) Value {
	var data [8]byte
	var res int
	switch size {
	case 2:
		res = PyFloat_Pack2(ts, d, data[:2], le)
	case 4:
		res = PyFloat_Pack4(ts, d, data[:4], le)
	case 8:
		res = PyFloat_Pack8(ts, d, data[:8], le)
	default:
		PyErr_SetString(ts, PyExc_ValueError, "size must 2, 4 or 8")
		return NULL
	}
	if res < 0 {
		return NULL
	}
	return bytesCopy(bytes.Clone(data[:size]))
}

// testcapi_float_pack is the wrapper that Argument Clinic generates.
func testcapi_float_pack(ts *ThreadState, module Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "float_pack", len(args), 3, 3) {
		return NULL
	}
	size := PyLong_AsInt(ts, args[0])
	if size == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	var d float64
	if PyFloat_CheckExact(args[1]) {
		d = PyFloat_AS_DOUBLE(args[1])
	} else {
		d = PyFloat_AsDouble(ts, args[1])
		if d == -1.0 && PyErr_Occurred(ts) != nil {
			return NULL
		}
	}
	le := PyLong_AsInt(ts, args[2])
	if le == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return testcapi_float_pack_impl(ts, module, size, d, le)
}

func testcapi_float_unpack_impl(ts *ThreadState, module Value, data []byte, le int) Value {
	testcapi_assert(PyErr_Occurred(ts) == nil)
	var d float64
	switch len(data) {
	case 2:
		d = PyFloat_Unpack2(data, le)
	case 4:
		d = PyFloat_Unpack4(data, le)
	case 8:
		d = PyFloat_Unpack8(data, le)
	default:
		PyErr_SetString(ts, PyExc_ValueError, "data length must 2, 4 or 8 bytes")
		return NULL
	}

	if d == -1.0 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyFloat_FromDouble(d)
}

// testcapi_float_unpack is the wrapper that Argument Clinic generates.
func testcapi_float_unpack(ts *ThreadState, module Value, args []Value) Value {
	var data string
	var data_length, le int

	if !_PyArg_ParseStack(ts, args, "y#i:float_unpack", &data, &data_length, &le) {
		return NULL
	}
	return testcapi_float_unpack_impl(ts, module, []byte(data), le)
}

/* Test PyOS_string_to_double. */
func testcapi_test_string_to_double(ts *ThreadState, self Value) Value {
	for _, c := range []struct { // CHECK_STRING
		STR      string
		expected float64
	}{
		{"0.1", 0.1},
		{"1.234", 1.234},
		{"-1.35", -1.35},
		{".1e01", 1.0},
		{"2.e-2", 0.02},
	} {
		result := PyOS_string_to_double(ts, c.STR, nil, nil)
		if result == -1.0 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		if result != c.expected {
			return PyErr_Format(ts, PyExc_AssertionError, "test_string_to_double: %s",
				"conversion of "+c.STR+" to float failed")
		}
	}

	for _, STR := range []string{ // CHECK_INVALID
		" 0.1",
		"\t\n-3",
		".123 ",
		"3\n",
		"123abc",
	} {
		result := PyOS_string_to_double(ts, STR, nil, nil)
		if result == -1.0 && PyErr_Occurred(ts) != nil {
			if !PyErr_ExceptionMatches(ts, PyExc_ValueError) {
				return NULL
			}
			PyErr_Clear(ts)
		} else {
			return PyErr_Format(ts, PyExc_AssertionError, "test_string_to_double: %s",
				"conversion of "+STR+" didn't raise ValueError")
		}
	}

	return Py_None
}

var testcapi_float_methods = []PyMethodDef{
	{MlName: "float_pack", MlMeth: methFastcall(testcapi_float_pack), MlFlags: METH_FASTCALL, MlDoc: "float_pack($module, size, d, le, /)\n" +
		"--\n" +
		"\n" +
		"Test PyFloat_Pack2(), PyFloat_Pack4() and PyFloat_Pack8()"},
	{MlName: "float_unpack", MlMeth: methFastcall(testcapi_float_unpack), MlFlags: METH_FASTCALL, MlDoc: "float_unpack($module, data, le, /)\n" +
		"--\n" +
		"\n" +
		"Test PyFloat_Unpack2(), PyFloat_Unpack4() and PyFloat_Unpack8()"},
	{MlName: "test_string_to_double", MlMeth: methNoargs(testcapi_test_string_to_double), MlFlags: METH_NOARGS},
}

// testcapi_Init_Float is _PyTestCapi_Init_Float. orochi: Go runs on no
// machine whose NaNs are signaling with the bit set.
func testcapi_Init_Float(ts *ThreadState, mod Value) int {
	return PyModule_Add(ts, mod, "nan_msb_is_signaling", Py_False)
}
