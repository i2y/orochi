//go:build testcapi

// Translates Modules/_testcapi/datetime.c of CPython 3.15.3, and the
// macros of Include/datetime.h that it uses.
//
// orochi: the macros of datetime.h (PyDate_FromDate and the others) are the
// calls through PyDateTimeAPI that C writes for a false "macro" argument
// too, so the functions with that argument only parse it.

package vm

func init() {
	testcapi_module.add(testcapi_datetime_methods, nil)
	testcapiLibraries["_testcapi"]["PyInit__testcapi_datetime"] = PyModInitFunction(func(ts *ThreadState) Value {
		return PyModuleDef_Init(ts, &testcapi_datetime_module)
	})
}

// testcapi_PyDateTimeAPI is the variable PyDateTimeAPI of datetime.h.
var testcapi_PyDateTimeAPI *PyDateTime_CAPI

var testcapi_datetime_test_run_counter = 0

func testcapi_test_datetime_capi(ts *ThreadState, self Value) Value {
	if testcapi_PyDateTimeAPI != nil {
		if testcapi_datetime_test_run_counter != 0 {
			/* Probably regrtest.py -R */
			return Py_None
		} else {
			PyErr_SetString(ts, PyExc_AssertionError,
				"PyDateTime_CAPI somehow initialized")
			return NULL
		}
	}
	testcapi_datetime_test_run_counter++
	// PyDateTime_IMPORT
	testcapi_PyDateTimeAPI, _ = PyCapsule_Import(ts, PyDateTime_CAPSULE_NAME, 0).(*PyDateTime_CAPI)

	if testcapi_PyDateTimeAPI == nil {
		return NULL
	}
	// The following C API types need to outlive interpreters, since the
	// borrowed references to them can be held by users without being updated.
	testcapi_assert(testcapi_PyDateTimeAPI.DateType.TpFlags&Py_TPFLAGS_HEAPTYPE == 0)
	testcapi_assert(testcapi_PyDateTimeAPI.TimeType.TpFlags&Py_TPFLAGS_HEAPTYPE == 0)
	testcapi_assert(testcapi_PyDateTimeAPI.DateTimeType.TpFlags&Py_TPFLAGS_HEAPTYPE == 0)
	testcapi_assert(testcapi_PyDateTimeAPI.DeltaType.TpFlags&Py_TPFLAGS_HEAPTYPE == 0)
	testcapi_assert(testcapi_PyDateTimeAPI.TZInfoType.TpFlags&Py_TPFLAGS_HEAPTYPE == 0)
	return Py_None
}

/* Functions exposing the C API type checking for testing */
// testcapi_MAKE_DATETIME_CHECK_FUNC is the macro of the same name, with the
// macros PyDate_Check and PyDate_CheckExact, and so on, for the type typ.
func testcapi_MAKE_DATETIME_CHECK_FUNC(ts *ThreadState, args *TupleObject, typ *TypeObject) Value {
	var obj Value
	var exact int
	if !PyArg_ParseTuple(ts, args, "O|p", &obj, &exact) {
		return NULL
	}
	var rv bool
	if exact != 0 {
		rv = Py_IS_TYPE(obj, typ)
	} else {
		rv = PyObject_TypeCheck(obj, typ)
	}
	return PyBool_FromLong(rv)
}

func testcapi_datetime_check_date(ts *ThreadState, self Value, args *TupleObject) Value {
	return testcapi_MAKE_DATETIME_CHECK_FUNC(ts, args, testcapi_PyDateTimeAPI.DateType)
}

func testcapi_datetime_check_time(ts *ThreadState, self Value, args *TupleObject) Value {
	return testcapi_MAKE_DATETIME_CHECK_FUNC(ts, args, testcapi_PyDateTimeAPI.TimeType)
}

func testcapi_datetime_check_datetime(ts *ThreadState, self Value, args *TupleObject) Value {
	return testcapi_MAKE_DATETIME_CHECK_FUNC(ts, args, testcapi_PyDateTimeAPI.DateTimeType)
}

func testcapi_datetime_check_delta(ts *ThreadState, self Value, args *TupleObject) Value {
	return testcapi_MAKE_DATETIME_CHECK_FUNC(ts, args, testcapi_PyDateTimeAPI.DeltaType)
}

func testcapi_datetime_check_tzinfo(ts *ThreadState, self Value, args *TupleObject) Value {
	return testcapi_MAKE_DATETIME_CHECK_FUNC(ts, args, testcapi_PyDateTimeAPI.TZInfoType)
}

// testcapi_PyDelta_FromDSU is the macro PyDelta_FromDSU.
func testcapi_PyDelta_FromDSU(ts *ThreadState, days, seconds, useconds int) Value {
	return testcapi_PyDateTimeAPI.Delta_FromDelta(ts, days, seconds, useconds, true, testcapi_PyDateTimeAPI.DeltaType)
}

/*
Makes three variations on timezone representing UTC-5:
 1. timezone with offset and name from PyDateTimeAPI
 2. timezone with offset and name from PyTimeZone_FromOffsetAndName
 3. timezone with offset (no name) from PyTimeZone_FromOffset
*/
func testcapi_make_timezones_capi(ts *ThreadState, self Value) Value {
	offset := testcapi_PyDelta_FromDSU(ts, 0, -18000, 0)
	name := PyUnicode_FromString("EST")
	if offset.IsNULL() {
		return NULL
	}

	est_zone_capi := testcapi_PyDateTimeAPI.TimeZone_FromTimeZone(ts, offset, name)
	est_zone_macro := testcapi_PyDateTimeAPI.TimeZone_FromTimeZone(ts, offset, name)
	est_zone_macro_noname := testcapi_PyDateTimeAPI.TimeZone_FromTimeZone(ts, offset, NULL)
	if est_zone_capi.IsNULL() || est_zone_macro.IsNULL() || est_zone_macro_noname.IsNULL() {
		return NULL
	}
	return PyTuple_Pack(est_zone_capi, est_zone_macro, est_zone_macro_noname)
}

func testcapi_get_timezones_offset_zero(ts *ThreadState, self Value) Value {
	offset := testcapi_PyDelta_FromDSU(ts, 0, 0, 0)
	name := PyUnicode_FromString("") // Py_GetConstant(Py_CONSTANT_EMPTY_STR)
	if offset.IsNULL() {
		return NULL
	}

	// These two should return the UTC singleton
	utc_singleton_0 := testcapi_PyDateTimeAPI.TimeZone_FromTimeZone(ts, offset, NULL)
	utc_singleton_1 := testcapi_PyDateTimeAPI.TimeZone_FromTimeZone(ts, offset, NULL)

	// This one will return +00:00 zone, but not the UTC singleton
	non_utc_zone := testcapi_PyDateTimeAPI.TimeZone_FromTimeZone(ts, offset, name)
	if utc_singleton_0.IsNULL() || utc_singleton_1.IsNULL() || non_utc_zone.IsNULL() {
		return NULL
	}
	return PyTuple_Pack(utc_singleton_0, utc_singleton_1, non_utc_zone)
}

func testcapi_get_timezone_utc_capi(ts *ThreadState, self Value, args *TupleObject) Value {
	var macro int
	if !PyArg_ParseTuple(ts, args, "|p", &macro) {
		return NULL
	}
	return testcapi_PyDateTimeAPI.TimeZone_UTC
}

func testcapi_get_date_fromdate(ts *ThreadState, self Value, args *TupleObject) Value {
	var macro int
	var year, month, day int

	if !PyArg_ParseTuple(ts, args, "piii", &macro, &year, &month, &day) {
		return NULL
	}

	return testcapi_PyDateTimeAPI.Date_FromDate(ts, year, month, day, testcapi_PyDateTimeAPI.DateType)
}

func testcapi_get_datetime_fromdateandtime(ts *ThreadState, self Value, args *TupleObject) Value {
	var macro int
	var year, month, day, hour, minute, second, microsecond int

	if !PyArg_ParseTuple(ts, args, "piiiiiii", &macro, &year, &month, &day, &hour, &minute, &second, &microsecond) {
		return NULL
	}

	return testcapi_PyDateTimeAPI.DateTime_FromDateAndTime(ts, year, month, day,
		hour, minute, second, microsecond, Py_None, testcapi_PyDateTimeAPI.DateTimeType)
}

func testcapi_get_datetime_fromdateandtimeandfold(ts *ThreadState, self Value, args *TupleObject) Value {
	var macro int
	var year, month, day, hour, minute, second, microsecond, fold int

	if !PyArg_ParseTuple(ts, args, "piiiiiiii", &macro, &year, &month, &day, &hour, &minute, &second, &microsecond, &fold) {
		return NULL
	}

	return testcapi_PyDateTimeAPI.DateTime_FromDateAndTimeAndFold(ts, year, month, day,
		hour, minute, second, microsecond, Py_None, fold, testcapi_PyDateTimeAPI.DateTimeType)
}

func testcapi_get_time_fromtime(ts *ThreadState, self Value, args *TupleObject) Value {
	var macro int
	var hour, minute, second, microsecond int

	if !PyArg_ParseTuple(ts, args, "piiii", &macro, &hour, &minute, &second, &microsecond) {
		return NULL
	}

	return testcapi_PyDateTimeAPI.Time_FromTime(ts, hour, minute, second, microsecond,
		Py_None, testcapi_PyDateTimeAPI.TimeType)
}

func testcapi_get_time_fromtimeandfold(ts *ThreadState, self Value, args *TupleObject) Value {
	var macro int
	var hour, minute, second, microsecond, fold int

	if !PyArg_ParseTuple(ts, args, "piiiii", &macro, &hour, &minute, &second, &microsecond, &fold) {
		return NULL
	}

	return testcapi_PyDateTimeAPI.Time_FromTimeAndFold(ts, hour, minute, second, microsecond,
		Py_None, fold, testcapi_PyDateTimeAPI.TimeType)
}

func testcapi_get_delta_fromdsu(ts *ThreadState, self Value, args *TupleObject) Value {
	var macro int
	var days, seconds, microseconds int

	if !PyArg_ParseTuple(ts, args, "piii", &macro, &days, &seconds, &microseconds) {
		return NULL
	}

	return testcapi_PyDateTimeAPI.Delta_FromDelta(ts, days, seconds, microseconds, true,
		testcapi_PyDateTimeAPI.DeltaType)
}

func testcapi_get_date_fromtimestamp(ts *ThreadState, self Value, args *TupleObject) Value {
	var timestamp Value
	var macro int

	if !PyArg_ParseTuple(ts, args, "O|p", &timestamp, &macro) {
		return NULL
	}

	// Construct the argument tuple
	tsargs := PyTuple_Pack(timestamp)

	// Pass along to the API function
	return testcapi_PyDateTimeAPI.Date_FromTimestamp(ts,
		typeValue(testcapi_PyDateTimeAPI.DateType), asTuple(tsargs))
}

func testcapi_get_datetime_fromtimestamp(ts *ThreadState, self Value, args *TupleObject) Value {
	var macro, usetz int
	var timestamp Value
	tzinfo := Py_None
	if !PyArg_ParseTuple(ts, args, "OO|pp", &timestamp, &tzinfo, &usetz, &macro) {
		return NULL
	}

	// Construct the argument tuple
	var tsargs Value
	if usetz != 0 {
		tsargs = PyTuple_Pack(timestamp, tzinfo)
	} else {
		tsargs = PyTuple_Pack(timestamp)
	}

	// Pass along to the API function
	return testcapi_PyDateTimeAPI.DateTime_FromTimestamp(ts,
		typeValue(testcapi_PyDateTimeAPI.DateTimeType), asTuple(tsargs), nil)
}

func testcapi_test_PyDateTime_GET(ts *ThreadState, self, obj Value) Value {
	return PyTuple_Pack(PyLong_FromLong(int64(GET_YEAR(obj))),
		PyLong_FromLong(int64(GET_MONTH(obj))),
		PyLong_FromLong(int64(GET_DAY(obj))))
}

func testcapi_test_PyDateTime_DATE_GET(ts *ThreadState, self, obj Value) Value {
	return PyTuple_Pack(PyLong_FromLong(int64(DATE_GET_HOUR(obj))),
		PyLong_FromLong(int64(DATE_GET_MINUTE(obj))),
		PyLong_FromLong(int64(DATE_GET_SECOND(obj))),
		PyLong_FromLong(int64(DATE_GET_MICROSECOND(obj))),
		GET_DT_TZINFO(obj))
}

func testcapi_test_PyDateTime_TIME_GET(ts *ThreadState, self, obj Value) Value {
	return PyTuple_Pack(PyLong_FromLong(int64(TIME_GET_HOUR(obj))),
		PyLong_FromLong(int64(TIME_GET_MINUTE(obj))),
		PyLong_FromLong(int64(TIME_GET_SECOND(obj))),
		PyLong_FromLong(int64(TIME_GET_MICROSECOND(obj))),
		GET_TIME_TZINFO(obj))
}

func testcapi_test_PyDateTime_DELTA_GET(ts *ThreadState, self, obj Value) Value {
	return PyTuple_Pack(PyLong_FromLong(int64(GET_TD_DAYS(obj))),
		PyLong_FromLong(int64(GET_TD_SECONDS(obj))),
		PyLong_FromLong(int64(GET_TD_MICROSECONDS(obj))))
}

var testcapi_datetime_methods = []PyMethodDef{
	{MlName: "PyDateTime_DATE_GET", MlMeth: methO(testcapi_test_PyDateTime_DATE_GET), MlFlags: METH_O},
	{MlName: "PyDateTime_DELTA_GET", MlMeth: methO(testcapi_test_PyDateTime_DELTA_GET), MlFlags: METH_O},
	{MlName: "PyDateTime_GET", MlMeth: methO(testcapi_test_PyDateTime_GET), MlFlags: METH_O},
	{MlName: "PyDateTime_TIME_GET", MlMeth: methO(testcapi_test_PyDateTime_TIME_GET), MlFlags: METH_O},
	{MlName: "datetime_check_date", MlMeth: methVarargs(testcapi_datetime_check_date), MlFlags: METH_VARARGS},
	{MlName: "datetime_check_datetime", MlMeth: methVarargs(testcapi_datetime_check_datetime), MlFlags: METH_VARARGS},
	{MlName: "datetime_check_delta", MlMeth: methVarargs(testcapi_datetime_check_delta), MlFlags: METH_VARARGS},
	{MlName: "datetime_check_time", MlMeth: methVarargs(testcapi_datetime_check_time), MlFlags: METH_VARARGS},
	{MlName: "datetime_check_tzinfo", MlMeth: methVarargs(testcapi_datetime_check_tzinfo), MlFlags: METH_VARARGS},
	{MlName: "get_date_fromdate", MlMeth: methVarargs(testcapi_get_date_fromdate), MlFlags: METH_VARARGS},
	{MlName: "get_date_fromtimestamp", MlMeth: methVarargs(testcapi_get_date_fromtimestamp), MlFlags: METH_VARARGS},
	{MlName: "get_datetime_fromdateandtime", MlMeth: methVarargs(testcapi_get_datetime_fromdateandtime), MlFlags: METH_VARARGS},
	{MlName: "get_datetime_fromdateandtimeandfold", MlMeth: methVarargs(testcapi_get_datetime_fromdateandtimeandfold), MlFlags: METH_VARARGS},
	{MlName: "get_datetime_fromtimestamp", MlMeth: methVarargs(testcapi_get_datetime_fromtimestamp), MlFlags: METH_VARARGS},
	{MlName: "get_delta_fromdsu", MlMeth: methVarargs(testcapi_get_delta_fromdsu), MlFlags: METH_VARARGS},
	{MlName: "get_time_fromtime", MlMeth: methVarargs(testcapi_get_time_fromtime), MlFlags: METH_VARARGS},
	{MlName: "get_time_fromtimeandfold", MlMeth: methVarargs(testcapi_get_time_fromtimeandfold), MlFlags: METH_VARARGS},
	{MlName: "get_timezone_utc_capi", MlMeth: methVarargs(testcapi_get_timezone_utc_capi), MlFlags: METH_VARARGS},
	{MlName: "get_timezones_offset_zero", MlMeth: methNoargs(testcapi_get_timezones_offset_zero), MlFlags: METH_NOARGS},
	{MlName: "make_timezones_capi", MlMeth: methNoargs(testcapi_make_timezones_capi), MlFlags: METH_NOARGS},
	{MlName: "test_datetime_capi", MlMeth: methNoargs(testcapi_test_datetime_capi), MlFlags: METH_NOARGS},
}

/* ---------------------------------------------------------------------------
 * Test module for subinterpreters.
 */

func testcapi_datetime_exec(ts *ThreadState, mod Value) int {
	if testcapi_test_datetime_capi(ts, NULL).IsNULL() {
		return -1
	}
	return 0
}

var testcapi_datetime_module = PyModuleDef{
	MName:    "_testcapi_datetime",
	MMethods: testcapi_datetime_methods,
	MSlotsAny: []PyModuleDef_SlotAny{
		{Py_mod_exec, testcapi_datetime_exec},
		{Py_mod_multiple_interpreters, Py_MOD_PER_INTERPRETER_GIL_SUPPORTED},
		{Py_mod_gil, Py_MOD_GIL_NOT_USED},
	},
}
