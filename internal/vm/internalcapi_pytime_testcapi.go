//go:build testcapi

// Translates Modules/_testinternalcapi/pytime.c of CPython 3.15.3.

package vm

func testinternalcapi_fromseconds(ts *ThreadState, self Value, args *TupleObject) Value {
	var seconds int
	if !PyArg_ParseTuple(ts, args, "i", &seconds) {
		return NULL
	}
	t := _PyTime_FromSeconds(int32(seconds))
	return PyLong_FromLongLong(t)
}

func testinternalcapi_check_time_rounding(ts *ThreadState, round int) int {
	if _PyTime_round_t(round) != _PyTime_ROUND_FLOOR &&
		_PyTime_round_t(round) != _PyTime_ROUND_CEILING &&
		_PyTime_round_t(round) != _PyTime_ROUND_HALF_EVEN &&
		_PyTime_round_t(round) != _PyTime_ROUND_UP {
		PyErr_SetString(ts, PyExc_ValueError, "invalid rounding")
		return -1
	}
	return 0
}

// testinternalcapi_time_pair is Py_BuildValue("Nl", sec, frac).
func testinternalcapi_time_pair(sec time_t, frac int64) Value {
	return PyTuple_Pack(_PyLong_FromTime_t(sec), PyLong_FromLong(frac))
}

func testinternalcapi_fromsecondsobject(ts *ThreadState, self Value, args *TupleObject) Value {
	var obj Value
	var round int
	if !PyArg_ParseTuple(ts, args, "Oi", &obj, &round) {
		return NULL
	}
	if testinternalcapi_check_time_rounding(ts, round) < 0 {
		return NULL
	}
	var t PyTime_t
	if _PyTime_FromSecondsObject(ts, &t, obj, _PyTime_round_t(round)) == -1 {
		return NULL
	}
	return PyLong_FromLongLong(t)
}

func testinternalcapi_AsTimeval(ts *ThreadState, self Value, args *TupleObject) Value {
	var obj Value
	var round int
	if !PyArg_ParseTuple(ts, args, "Oi", &obj, &round) {
		return NULL
	}
	if testinternalcapi_check_time_rounding(ts, round) < 0 {
		return NULL
	}
	var t PyTime_t
	if PyLong_AsInt64(ts, obj, &t) < 0 {
		return NULL
	}
	var tv timeval
	if _PyTime_AsTimeval(ts, t, &tv, _PyTime_round_t(round)) < 0 {
		return NULL
	}
	return testinternalcapi_time_pair(tv.tv_sec, tv.tv_usec)
}

func testinternalcapi_AsTimeval_clamp(ts *ThreadState, self Value, args *TupleObject) Value {
	var obj Value
	var round int
	if !PyArg_ParseTuple(ts, args, "Oi", &obj, &round) {
		return NULL
	}
	if testinternalcapi_check_time_rounding(ts, round) < 0 {
		return NULL
	}
	var t PyTime_t
	if PyLong_AsInt64(ts, obj, &t) < 0 {
		return NULL
	}
	var tv timeval
	_PyTime_AsTimeval_clamp(t, &tv, _PyTime_round_t(round))
	return testinternalcapi_time_pair(tv.tv_sec, tv.tv_usec)
}

func testinternalcapi_AsTimespec(ts *ThreadState, self Value, args *TupleObject) Value {
	var obj Value
	if !PyArg_ParseTuple(ts, args, "O", &obj) {
		return NULL
	}
	var t PyTime_t
	if PyLong_AsInt64(ts, obj, &t) < 0 {
		return NULL
	}
	var tsp timespec
	if _PyTime_AsTimespec(ts, t, &tsp) == -1 {
		return NULL
	}
	return testinternalcapi_time_pair(tsp.tv_sec, tsp.tv_nsec)
}

func testinternalcapi_AsTimespec_clamp(ts *ThreadState, self Value, args *TupleObject) Value {
	var obj Value
	if !PyArg_ParseTuple(ts, args, "O", &obj) {
		return NULL
	}
	var t PyTime_t
	if PyLong_AsInt64(ts, obj, &t) < 0 {
		return NULL
	}
	var tsp timespec
	_PyTime_AsTimespec_clamp(t, &tsp)
	return testinternalcapi_time_pair(tsp.tv_sec, tsp.tv_nsec)
}

func testinternalcapi_AsMilliseconds(ts *ThreadState, self Value, args *TupleObject) Value {
	var obj Value
	var round int
	if !PyArg_ParseTuple(ts, args, "Oi", &obj, &round) {
		return NULL
	}
	var t PyTime_t
	if PyLong_AsInt64(ts, obj, &t) < 0 {
		return NULL
	}
	if testinternalcapi_check_time_rounding(ts, round) < 0 {
		return NULL
	}
	return PyLong_FromLongLong(_PyTime_AsMilliseconds(t, _PyTime_round_t(round)))
}

func testinternalcapi_AsMicroseconds(ts *ThreadState, self Value, args *TupleObject) Value {
	var obj Value
	var round int
	if !PyArg_ParseTuple(ts, args, "Oi", &obj, &round) {
		return NULL
	}
	var t PyTime_t
	if PyLong_AsInt64(ts, obj, &t) < 0 {
		return NULL
	}
	if testinternalcapi_check_time_rounding(ts, round) < 0 {
		return NULL
	}
	return PyLong_FromLongLong(_PyTime_AsMicroseconds(t, _PyTime_round_t(round)))
}

func testinternalcapi_object_to_time_t(ts *ThreadState, self Value, args *TupleObject) Value {
	var obj Value
	var round int
	if !PyArg_ParseTuple(ts, args, "Oi", &obj, &round) {
		return NULL
	}
	if testinternalcapi_check_time_rounding(ts, round) < 0 {
		return NULL
	}
	var sec time_t
	if _PyTime_ObjectToTime_t(ts, obj, &sec, _PyTime_round_t(round)) == -1 {
		return NULL
	}
	return _PyLong_FromTime_t(sec)
}

func testinternalcapi_object_to_timeval(ts *ThreadState, self Value, args *TupleObject) Value {
	var obj Value
	var round int
	if !PyArg_ParseTuple(ts, args, "Oi", &obj, &round) {
		return NULL
	}
	if testinternalcapi_check_time_rounding(ts, round) < 0 {
		return NULL
	}
	var sec time_t
	var usec int64
	if _PyTime_ObjectToTimeval(ts, obj, &sec, &usec, _PyTime_round_t(round)) == -1 {
		return NULL
	}
	return testinternalcapi_time_pair(sec, usec)
}

func testinternalcapi_object_to_timespec(ts *ThreadState, self Value, args *TupleObject) Value {
	var obj Value
	var round int
	if !PyArg_ParseTuple(ts, args, "Oi", &obj, &round) {
		return NULL
	}
	if testinternalcapi_check_time_rounding(ts, round) < 0 {
		return NULL
	}
	var sec time_t
	var nsec int64
	if _PyTime_ObjectToTimespec(ts, obj, &sec, &nsec, _PyTime_round_t(round)) == -1 {
		return NULL
	}
	return testinternalcapi_time_pair(sec, nsec)
}

func init() {
	testinternalcapi_module.add([]PyMethodDef{
		{MlName: "_PyTime_AsMicroseconds", MlMeth: methVarargs(testinternalcapi_AsMicroseconds), MlFlags: METH_VARARGS},
		{MlName: "_PyTime_AsMilliseconds", MlMeth: methVarargs(testinternalcapi_AsMilliseconds), MlFlags: METH_VARARGS},
		{MlName: "_PyTime_AsTimespec", MlMeth: methVarargs(testinternalcapi_AsTimespec), MlFlags: METH_VARARGS},
		{MlName: "_PyTime_AsTimespec_clamp", MlMeth: methVarargs(testinternalcapi_AsTimespec_clamp), MlFlags: METH_VARARGS},
		{MlName: "_PyTime_AsTimeval", MlMeth: methVarargs(testinternalcapi_AsTimeval), MlFlags: METH_VARARGS},
		{MlName: "_PyTime_AsTimeval_clamp", MlMeth: methVarargs(testinternalcapi_AsTimeval_clamp), MlFlags: METH_VARARGS},
		{MlName: "_PyTime_FromSeconds", MlMeth: methVarargs(testinternalcapi_fromseconds), MlFlags: METH_VARARGS},
		{MlName: "_PyTime_FromSecondsObject", MlMeth: methVarargs(testinternalcapi_fromsecondsobject), MlFlags: METH_VARARGS},
		{MlName: "_PyTime_ObjectToTime_t", MlMeth: methVarargs(testinternalcapi_object_to_time_t), MlFlags: METH_VARARGS},
		{MlName: "_PyTime_ObjectToTimespec", MlMeth: methVarargs(testinternalcapi_object_to_timespec), MlFlags: METH_VARARGS},
		{MlName: "_PyTime_ObjectToTimeval", MlMeth: methVarargs(testinternalcapi_object_to_timeval), MlFlags: METH_VARARGS},
	}, nil)
}
