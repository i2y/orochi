// The constructors of the datetime module for Go packages outside internal/vm:
// the macros of datetime.h that go through the PyDateTime_CAPI capsule, without
// the capsule.

package vm

// PyDate_FromDate returns a new datetime.date.
func PyDate_FromDate(ts *ThreadState, year, month, day int) Value {
	return new_date(ts, year, month, day)
}

// PyDateTime_FromDateAndTime returns a new datetime.datetime. tzinfo is
// Py_None for a naive one (PyDateTimeAPI->DateTime_FromDateAndTime).
func PyDateTime_FromDateAndTime(ts *ThreadState, year, month, day, hour, minute, second, usecond int, tzinfo Value) Value {
	return new_datetime(ts, year, month, day, hour, minute, second, usecond, tzinfo, 0)
}

// PyTime_FromTime returns a new datetime.time. tzinfo is Py_None for a naive
// one (PyDateTimeAPI->Time_FromTime).
func PyTime_FromTime(ts *ThreadState, hour, minute, second, usecond int, tzinfo Value) Value {
	return new_time(ts, hour, minute, second, usecond, tzinfo, 0)
}

// PyDelta_FromDSU returns a new, normalized datetime.timedelta.
func PyDelta_FromDSU(ts *ThreadState, days, seconds, useconds int) Value {
	return new_delta(ts, days, seconds, useconds, true)
}
