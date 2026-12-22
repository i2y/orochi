//go:build testcapi

// Translates Modules/_testcapi/time.c of CPython 3.15.3.

package vm

func init() {
	testcapi_module.add(testcapi_time_methods, testcapi_Init_Time)
}

func testcapi_pytime_from_nanoseconds(ts *ThreadState, tp *PyTime_t, obj Value) int {
	if !PyLong_Check(obj) {
		PyErr_Format(ts, PyExc_TypeError, "expect int, got %T", obj)
		return -1
	}

	nsec := PyLong_AsLongLong(ts, obj)
	if nsec == -1 && PyErr_Occurred(ts) != nil {
		return -1
	}

	*tp = PyTime_t(nsec)
	return 0
}

func testcapi_test_pytime_assecondsdouble(ts *ThreadState, self Value, args *TupleObject) Value {
	var obj Value
	if !PyArg_ParseTuple(ts, args, "O", &obj) {
		return NULL
	}
	var t PyTime_t
	if testcapi_pytime_from_nanoseconds(ts, &t, obj) < 0 {
		return NULL
	}
	d := PyTime_AsSecondsDouble(t)
	return PyFloat_FromDouble(d)
}

func testcapi_pytime_as_float(t PyTime_t) Value {
	return PyFloat_FromDouble(PyTime_AsSecondsDouble(t))
}

func testcapi_test_pytime_monotonic(ts *ThreadState, self Value) Value {
	var t PyTime_t
	res := PyTime_Monotonic(ts, &t)
	if res < 0 {
		testcapi_assert(t == 0)
		return NULL
	}
	testcapi_assert(res == 0)
	return testcapi_pytime_as_float(t)
}

func testcapi_test_pytime_monotonic_raw(ts *ThreadState, self Value) Value {
	var t PyTime_t
	PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
	res := PyTime_MonotonicRaw(&t)
	PyEval_RestoreThread(ts) // Py_END_ALLOW_THREADS
	if res < 0 {
		testcapi_assert(t == 0)
		PyErr_SetString(ts, PyExc_RuntimeError, "PyTime_MonotonicRaw() failed")
		return NULL
	}
	testcapi_assert(res == 0)
	return testcapi_pytime_as_float(t)
}

func testcapi_test_pytime_perf_counter(ts *ThreadState, self Value) Value {
	var t PyTime_t
	res := PyTime_PerfCounter(ts, &t)
	if res < 0 {
		testcapi_assert(t == 0)
		return NULL
	}
	testcapi_assert(res == 0)
	return testcapi_pytime_as_float(t)
}

func testcapi_test_pytime_perf_counter_raw(ts *ThreadState, self Value) Value {
	var t PyTime_t
	PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
	res := PyTime_PerfCounterRaw(&t)
	PyEval_RestoreThread(ts) // Py_END_ALLOW_THREADS
	if res < 0 {
		testcapi_assert(t == 0)
		PyErr_SetString(ts, PyExc_RuntimeError, "PyTime_PerfCounterRaw() failed")
		return NULL
	}
	testcapi_assert(res == 0)
	return testcapi_pytime_as_float(t)
}

func testcapi_test_pytime_time(ts *ThreadState, self Value) Value {
	var t PyTime_t
	res := PyTime_Time(ts, &t)
	if res < 0 {
		testcapi_assert(t == 0)
		return NULL
	}
	testcapi_assert(res == 0)
	return testcapi_pytime_as_float(t)
}

func testcapi_test_pytime_time_raw(ts *ThreadState, self Value) Value {
	var t PyTime_t
	PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
	res := PyTime_TimeRaw(&t)
	PyEval_RestoreThread(ts) // Py_END_ALLOW_THREADS
	if res < 0 {
		testcapi_assert(t == 0)
		PyErr_SetString(ts, PyExc_RuntimeError, "PyTime_TimeRaw() failed")
		return NULL
	}
	testcapi_assert(res == 0)
	return testcapi_pytime_as_float(t)
}

var testcapi_time_methods = []PyMethodDef{
	{MlName: "PyTime_AsSecondsDouble", MlMeth: methVarargs(testcapi_test_pytime_assecondsdouble), MlFlags: METH_VARARGS},
	{MlName: "PyTime_Monotonic", MlMeth: methNoargs(testcapi_test_pytime_monotonic), MlFlags: METH_NOARGS},
	{MlName: "PyTime_MonotonicRaw", MlMeth: methNoargs(testcapi_test_pytime_monotonic_raw), MlFlags: METH_NOARGS},
	{MlName: "PyTime_PerfCounter", MlMeth: methNoargs(testcapi_test_pytime_perf_counter), MlFlags: METH_NOARGS},
	{MlName: "PyTime_PerfCounterRaw", MlMeth: methNoargs(testcapi_test_pytime_perf_counter_raw), MlFlags: METH_NOARGS},
	{MlName: "PyTime_Time", MlMeth: methNoargs(testcapi_test_pytime_time), MlFlags: METH_NOARGS},
	{MlName: "PyTime_TimeRaw", MlMeth: methNoargs(testcapi_test_pytime_time_raw), MlFlags: METH_NOARGS},
}

// testcapi_Init_Time is _PyTestCapi_Init_Time.
func testcapi_Init_Time(ts *ThreadState, m Value) int {
	if PyModule_Add(ts, m, "PyTime_MIN", PyLong_FromLongLong(int64(PyTime_MIN))) < 0 {
		return -1
	}
	if PyModule_Add(ts, m, "PyTime_MAX", PyLong_FromLongLong(int64(PyTime_MAX))) < 0 {
		return -1
	}
	return 0
}
