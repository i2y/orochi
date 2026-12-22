//go:build testcapi

// Translates Modules/_testclinic_limited.c of CPython 3.15.3 with
// Modules/clinic/_testclinic_limited.c.h: the module _testclinic_limited,
// whose functions parse their arguments with the code that Argument Clinic
// writes for the limited C API.
//
// orochi: a function that C declares static has the prefix
// testclinic_limited_. No function is left out.

package vm

const testclinic_limited_test_empty_function_doc = "test_empty_function($module, /)\n" +
	"--\n" +
	"\n"

func testclinic_limited_test_empty_function(ts *ThreadState, module Value) Value {
	return testclinic_limited_test_empty_function_impl(ts, module)
}

func testclinic_limited_test_empty_function_impl(ts *ThreadState, module Value) Value {
	return Py_None
}

const testclinic_limited_my_int_func_doc = "my_int_func($module, arg, /)\n" +
	"--\n" +
	"\n"

func testclinic_limited_my_int_func(ts *ThreadState, module, arg_ Value) Value {
	return_value := NULL
	var arg int
	var _return_value int

	arg = PyLong_AsInt(ts, arg_)
	if arg == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	_return_value = testclinic_limited_my_int_func_impl(ts, module, arg)
	if _return_value == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyLong_FromLong(int64(_return_value))

exit:
	return return_value
}

func testclinic_limited_my_int_func_impl(ts *ThreadState, module Value, arg int) int {
	return arg
}

const testclinic_limited_my_int_sum_doc = "my_int_sum($module, x, y, /)\n" +
	"--\n" +
	"\n"

func testclinic_limited_my_int_sum(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var x int
	var y int
	var _return_value int

	if nargs != 2 {
		PyErr_Format(ts, PyExc_TypeError, "my_int_sum expected 2 arguments, got %zd", nargs)
		goto exit
	}
	x = PyLong_AsInt(ts, args[0])
	if x == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	y = PyLong_AsInt(ts, args[1])
	if y == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	_return_value = testclinic_limited_my_int_sum_impl(ts, module, x, y)
	if _return_value == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyLong_FromLong(int64(_return_value))

exit:
	return return_value
}

func testclinic_limited_my_int_sum_impl(ts *ThreadState, module Value, x, y int) int {
	return x + y
}

const testclinic_limited_my_float_sum_doc = "my_float_sum($module, x, y, /)\n" +
	"--\n" +
	"\n"

func testclinic_limited_my_float_sum(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var x float32
	var y float32
	var _return_value float32

	if nargs != 2 {
		PyErr_Format(ts, PyExc_TypeError, "my_float_sum expected 2 arguments, got %zd", nargs)
		goto exit
	}
	x = float32(PyFloat_AsDouble(ts, args[0]))
	if x == -1.0 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	y = float32(PyFloat_AsDouble(ts, args[1]))
	if y == -1.0 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	_return_value = testclinic_limited_my_float_sum_impl(ts, module, x, y)
	if _return_value == -1.0 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyFloat_FromDouble(float64(_return_value))

exit:
	return return_value
}

func testclinic_limited_my_float_sum_impl(ts *ThreadState, module Value, x, y float32) float32 {
	return x + y
}

const testclinic_limited_my_double_sum_doc = "my_double_sum($module, x, y, /)\n" +
	"--\n" +
	"\n"

func testclinic_limited_my_double_sum(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var x float64
	var y float64
	var _return_value float64

	if nargs != 2 {
		PyErr_Format(ts, PyExc_TypeError, "my_double_sum expected 2 arguments, got %zd", nargs)
		goto exit
	}
	x = PyFloat_AsDouble(ts, args[0])
	if x == -1.0 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	y = PyFloat_AsDouble(ts, args[1])
	if y == -1.0 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	_return_value = testclinic_limited_my_double_sum_impl(ts, module, x, y)
	if _return_value == -1.0 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyFloat_FromDouble(_return_value)

exit:
	return return_value
}

func testclinic_limited_my_double_sum_impl(ts *ThreadState, module Value, x, y float64) float64 {
	return x + y
}

const testclinic_limited_get_file_descriptor_doc = "get_file_descriptor($module, file, /)\n" +
	"--\n" +
	"\n" +
	"Get a file descriptor."

func testclinic_limited_get_file_descriptor(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var fd int
	var _return_value int

	fd = PyObject_AsFileDescriptor(ts, arg)
	if fd < 0 {
		goto exit
	}
	_return_value = testclinic_limited_get_file_descriptor_impl(ts, module, fd)
	if _return_value == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyLong_FromLong(int64(_return_value))

exit:
	return return_value
}

func testclinic_limited_get_file_descriptor_impl(ts *ThreadState, module Value, fd int) int {
	return fd
}

var testclinic_limited_tester_methods = []PyMethodDef{
	{MlName: "test_empty_function", MlMeth: methNoargs(testclinic_limited_test_empty_function), MlFlags: METH_NOARGS, MlDoc: testclinic_limited_test_empty_function_doc},
	{MlName: "my_int_func", MlMeth: methO(testclinic_limited_my_int_func), MlFlags: METH_O, MlDoc: testclinic_limited_my_int_func_doc},
	{MlName: "my_int_sum", MlMeth: methFastcall(testclinic_limited_my_int_sum), MlFlags: METH_FASTCALL, MlDoc: testclinic_limited_my_int_sum_doc},
	{MlName: "my_float_sum", MlMeth: methFastcall(testclinic_limited_my_float_sum), MlFlags: METH_FASTCALL, MlDoc: testclinic_limited_my_float_sum_doc},
	{MlName: "my_double_sum", MlMeth: methFastcall(testclinic_limited_my_double_sum), MlFlags: METH_FASTCALL, MlDoc: testclinic_limited_my_double_sum_doc},
	{MlName: "get_file_descriptor", MlMeth: methO(testclinic_limited_get_file_descriptor), MlFlags: METH_O, MlDoc: testclinic_limited_get_file_descriptor_doc},
}

var _testclinic_limited_module = PyModuleDef{
	MName:    "_testclinic_limited",
	MSize:    0,
	MMethods: testclinic_limited_tester_methods,
}

func PyInit__testclinic_limited(ts *ThreadState) Value {
	return PyModule_Create(ts, &_testclinic_limited_module)
}

func init() {
	testcapiLibrary("_testclinic_limited", map[string]any{
		"PyInit__testclinic_limited": PyInit__testclinic_limited,
	})
}
