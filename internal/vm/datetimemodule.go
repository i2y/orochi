// Translates Modules/_datetimemodule.c of CPython 3.15.3 with
// Modules/clinic/_datetimemodule.c.h: the built-in module _datetime (the
// types date, time, datetime, timedelta, tzinfo and timezone, the
// IsoCalendarDate struct sequence, the constants MINYEAR, MAXYEAR, UTC and
// datetime_CAPI) that Lib/datetime.py imports with "from _datetime import *".
//
// orochi: how this differs from CPython:
//   - The types are static types shared by all interpreters
//     (registerStaticType), with the names, flags, docstrings and slots of
//     the C types. IsoCalendarDate is a heap type per module in C
//     (PyType_FromModuleAndSpec); here it is made once, by the first module
//     exec, and kept in the package's state (datetime_st). The module state
//     is that one state for every module object, as in randommodule.go, so
//     CPython's current-module lookup (GET_CURRENT_STATE and the weak
//     reference in the interpreter's dict) is a plain read of the state, and
//     the epoch datetime and the attributes that C's module exec puts in the
//     dicts of the types (min, max, resolution) are made once
//     (datetime_st_init).
//   - The objects are Go structs whose first fields are those of the C
//     structs (the data bytes are kept as C has them, as the pickles state
//     is those bytes). tp_alloc's "aware" trick (a smaller struct without
//     tzinfo for naive times and datetimes) is not made: every instance has
//     the tzinfo field, and tp_alloc is PyType_GenericAlloc. There is no
//     reference counting, so Py_NewRef, Py_DECREF, Py_SETREF and the error
//     paths that only release references disappear.
//   - C's int is Go's int here; the values that C keeps in an int (at most
//     32 bits wide) fit.
//   - Strings that C parses as NUL-terminated char arrays are Go strings
//     read with dt_at, which gives NUL past the end.
//   - PyOS_snprintf and sprintf are fmt.Sprintf; Py_BuildValue and
//     PyObject_CallFunction with "i" and "O" units are PyObject_Call with
//     a tuple of the values. The locks (critical sections) are no-ops; the
//     hash caches are read and written with sync/atomic, as C does with
//     FT_ATOMIC_LOAD_SSIZE_RELAXED and FT_ATOMIC_STORE_SSIZE_RELAXED, since
//     the objects in the dicts of the types, utc_timezone and the epoch are
//     shared by the interpreters.
//   - normalize_century asks the C library's strftime whether %Y pads the
//     year 99 to four digits: macOS's does, glibc's does not. Here the
//     system decides, as time.strftime pads on every platform.

package vm

import (
	"bytes"
	"fmt"
	"math"
	"runtime"
	"strings"
	"sync/atomic"
	gtime "time"
	"unicode/utf8"
)

// datetime_state is the module state (C's datetime_state).
type datetime_state struct {
	/* Module heap types. */
	isocalendar_date_type *TypeObject

	/* Conversion factors. */
	us_per_ms       Value // 1_000
	us_per_second   Value // 1_000_000
	us_per_minute   Value // 1e6 * 60 as Python int
	us_per_hour     Value // 1e6 * 3600 as Python int
	us_per_day      Value // 1e6 * 3600 * 24 as Python int
	us_per_week     Value // 1e6 * 3600 * 24 * 7 as Python int
	seconds_per_day Value // 3600 * 24 as Python int

	/* The interned Unix epoch datetime instance */
	epoch Value
}

// datetime_st is the one module state (see the header), which
// datetime_init_types makes with the attributes of the types.
var datetime_st datetime_state

// PyDateTime_Date is a date (C's PyDateTime_Date). A datetime starts with
// the same fields, and so does a time up to data, so a Go pointer to a date
// is a pointer to the first fields of either.
type PyDateTime_Date struct {
	Object
	hashcode  Py_hash_t
	hastzinfo bool
	data      [4]byte
}

// PyDateTime_DateTime is a datetime (C's PyDateTime_DateTime).
type PyDateTime_DateTime struct {
	Object
	hashcode  Py_hash_t
	hastzinfo bool
	data      [10]byte
	fold      byte
	tzinfo    Value
}

// PyDateTime_Time is a time (C's PyDateTime_Time).
type PyDateTime_Time struct {
	Object
	hashcode  Py_hash_t
	hastzinfo bool
	data      [6]byte
	fold      byte
	tzinfo    Value
}

// PyDateTime_Delta is a timedelta (C's PyDateTime_Delta).
type PyDateTime_Delta struct {
	Object
	hashcode     Py_hash_t
	days         int
	seconds      int
	microseconds int
}

// PyDateTime_TZInfo is a tzinfo (C's PyDateTime_TZInfo).
type PyDateTime_TZInfo struct {
	Object
}

// PyDateTime_TimeZone is a timezone (C's PyDateTime_TimeZone).
type PyDateTime_TimeZone struct {
	Object
	offset Value
	name   Value
}

// PyDateTime_IsoCalendarDate is an IsoCalendarDate (C's
// PyDateTime_IsoCalendarDate, a tuple subclass).
type PyDateTime_IsoCalendarDate struct {
	TupleObject
}

func PyDate_CAST(op Value) *PyDateTime_Date         { return cast[PyDateTime_Date](op.O) }
func PyDateTime_CAST(op Value) *PyDateTime_DateTime { return cast[PyDateTime_DateTime](op.O) }
func PyTime_CAST(op Value) *PyDateTime_Time         { return cast[PyDateTime_Time](op.O) }
func PyDelta_CAST(op Value) *PyDateTime_Delta       { return cast[PyDateTime_Delta](op.O) }
func PyTimeZone_CAST(op Value) *PyDateTime_TimeZone { return cast[PyDateTime_TimeZone](op.O) }

func PyDate_Check(op Value) bool      { return PyObject_TypeCheck(op, &PyDateTime_DateType) }
func PyDate_CheckExact(op Value) bool { return Py_IS_TYPE(op, &PyDateTime_DateType) }

func PyDateTime_Check(op Value) bool      { return PyObject_TypeCheck(op, &PyDateTime_DateTimeType) }
func PyDateTime_CheckExact(op Value) bool { return Py_IS_TYPE(op, &PyDateTime_DateTimeType) }

func PyTime_Check(op Value) bool      { return PyObject_TypeCheck(op, &PyDateTime_TimeType) }
func PyTime_CheckExact(op Value) bool { return Py_IS_TYPE(op, &PyDateTime_TimeType) }

func PyDelta_Check(op Value) bool      { return PyObject_TypeCheck(op, &PyDateTime_DeltaType) }
func PyDelta_CheckExact(op Value) bool { return Py_IS_TYPE(op, &PyDateTime_DeltaType) }

func PyTZInfo_Check(op Value) bool      { return PyObject_TypeCheck(op, &PyDateTime_TZInfoType) }
func PyTZInfo_CheckExact(op Value) bool { return Py_IS_TYPE(op, &PyDateTime_TZInfoType) }

func PyTimezone_Check(op Value) bool { return PyObject_TypeCheck(op, &PyDateTime_TimeZoneType) }

// CONST_UTC is the UTC singleton (a static object, as in C).
func CONST_UTC() Value { return Value{O: &utc_timezone.Object} }

var utc_timezone PyDateTime_TimeZone

const (
	MINYEAR    = 1
	MAXYEAR    = 9999
	MAXORDINAL = 3652059 /* date(9999,12,31).toordinal() */

	/* Nine decimal digits is easy to communicate, and leaves enough room
	 * so that two delta days can be added w/o fear of overflowing a signed
	 * 32-bit int, and with plenty of room left over to absorb any possible
	 * carries from adding seconds.
	 */
	MAX_DELTA_DAYS = 999999999
)

/* The accessors of datetime.h, on the object (a date, a datetime or a
 * time as the name says). */

func GET_YEAR(o Value) int {
	d := PyDate_CAST(o)
	return int(d.data[0])<<8 | int(d.data[1])
}
func GET_MONTH(o Value) int       { return int(PyDate_CAST(o).data[2]) }
func GET_DAY(o Value) int         { return int(PyDate_CAST(o).data[3]) }
func DATE_GET_HOUR(o Value) int   { return int(PyDateTime_CAST(o).data[4]) }
func DATE_GET_MINUTE(o Value) int { return int(PyDateTime_CAST(o).data[5]) }
func DATE_GET_SECOND(o Value) int { return int(PyDateTime_CAST(o).data[6]) }
func DATE_GET_FOLD(o Value) int   { return int(PyDateTime_CAST(o).fold) }
func DATE_GET_MICROSECOND(o Value) int {
	d := PyDateTime_CAST(o)
	return int(d.data[7])<<16 | int(d.data[8])<<8 | int(d.data[9])
}

func SET_YEAR(o *PyDateTime_Date, v int) {
	o.data[0] = byte((v & 0xff00) >> 8)
	o.data[1] = byte(v & 0x00ff)
}
func SET_MONTH(o *PyDateTime_Date, v int) { o.data[2] = byte(v) }
func SET_DAY(o *PyDateTime_Date, v int)   { o.data[3] = byte(v) }

func DATE_SET_HOUR(o *PyDateTime_DateTime, v int)   { o.data[4] = byte(v) }
func DATE_SET_MINUTE(o *PyDateTime_DateTime, v int) { o.data[5] = byte(v) }
func DATE_SET_SECOND(o *PyDateTime_DateTime, v int) { o.data[6] = byte(v) }
func DATE_SET_MICROSECOND(o *PyDateTime_DateTime, v int) {
	o.data[7] = byte((v & 0xff0000) >> 16)
	o.data[8] = byte((v & 0x00ff00) >> 8)
	o.data[9] = byte(v & 0x0000ff)
}
func DATE_SET_FOLD(o *PyDateTime_DateTime, v int) { o.fold = byte(v) }

func TIME_GET_HOUR(o Value) int   { return int(PyTime_CAST(o).data[0]) }
func TIME_GET_MINUTE(o Value) int { return int(PyTime_CAST(o).data[1]) }
func TIME_GET_SECOND(o Value) int { return int(PyTime_CAST(o).data[2]) }
func TIME_GET_MICROSECOND(o Value) int {
	d := PyTime_CAST(o)
	return int(d.data[3])<<16 | int(d.data[4])<<8 | int(d.data[5])
}
func TIME_GET_FOLD(o Value) int { return int(PyTime_CAST(o).fold) }

func TIME_SET_HOUR(o *PyDateTime_Time, v int)   { o.data[0] = byte(v) }
func TIME_SET_MINUTE(o *PyDateTime_Time, v int) { o.data[1] = byte(v) }
func TIME_SET_SECOND(o *PyDateTime_Time, v int) { o.data[2] = byte(v) }
func TIME_SET_MICROSECOND(o *PyDateTime_Time, v int) {
	o.data[3] = byte((v & 0xff0000) >> 16)
	o.data[4] = byte((v & 0x00ff00) >> 8)
	o.data[5] = byte(v & 0x0000ff)
}
func TIME_SET_FOLD(o *PyDateTime_Time, v int) { o.fold = byte(v) }

func GET_TD_DAYS(o Value) int         { return PyDelta_CAST(o).days }
func GET_TD_SECONDS(o Value) int      { return PyDelta_CAST(o).seconds }
func GET_TD_MICROSECONDS(o Value) int { return PyDelta_CAST(o).microseconds }

func HASTZINFO(o Value) bool { return PyDate_CAST(o).hastzinfo }

func GET_TIME_TZINFO(o Value) Value {
	if HASTZINFO(o) {
		return PyTime_CAST(o).tzinfo
	}
	return Py_None
}
func GET_DT_TZINFO(o Value) Value {
	if HASTZINFO(o) {
		return PyDateTime_CAST(o).tzinfo
	}
	return Py_None
}

// MONTH_IS_SANE: M is a char or int claiming to be a valid month.
func MONTH_IS_SANE(M int) bool { return uint32(M)-1 < 12 }

/* ---------------------------------------------------------------------------
 * Math utilities.
 */

/* Compute Python divmod(x, y), returning the quotient and storing the
 * remainder into *r.  The quotient is the floor of x/y, and that's
 * the real point of this.  Simplification:  we *require* that y > 0 here.
 */
func divmod(x, y int, r *int) int {
	quo := x / y
	*r = x - quo*y
	if *r < 0 {
		quo--
		*r += y
	}
	return quo
}

/* Nearest integer to m / n for integers m and n. Half-integer results
 * are rounded to even.
 */
func divide_nearest(ts *ThreadState, m, n Value) Value {
	temp := _PyLong_DivmodNear(ts, m, n)
	if temp.IsNULL() {
		return NULL
	}
	return PyTuple_GET_ITEM(asTuple(temp), 0)
}

/* ---------------------------------------------------------------------------
 * General calendrical helper functions
 */

/* For each month ordinal in 1..12, the number of days in that month,
 * and the number of days before that month in the same year.  These
 * are correct for non-leap years only.
 */
var _days_in_month = [...]int{
	0, /* unused; this vector uses 1-based indexing */
	31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31,
}

var _days_before_month = [...]int{
	0, /* unused; this vector uses 1-based indexing */
	0, 31, 59, 90, 120, 151, 181, 212, 243, 273, 304, 334,
}

/* year -> 1 if leap year, else 0. */
func is_leap(year int) bool {
	ayear := uint32(year)
	return ayear%4 == 0 && (ayear%100 != 0 || ayear%400 == 0)
}

/* year, month -> number of days in that month in that year */
func days_in_month(year, month int) int {
	if month == 2 && is_leap(year) {
		return 29
	}
	return _days_in_month[month]
}

/* year, month -> number of days in year preceding first day of month */
func days_before_month(year, month int) int {
	days := _days_before_month[month]
	if month > 2 && is_leap(year) {
		days++
	}
	return days
}

/* year -> number of days before January 1st of year.  Remember that we
 * start with year 1, so days_before_year(1) == 0.
 */
func days_before_year(year int) int {
	y := year - 1
	/* This is incorrect if year <= 0; we really want the floor
	 * here.  But so long as MINYEAR is 1, the smallest year this
	 * can see is 1.
	 */
	return y*365 + y/4 - y/100 + y/400
}

/* Number of days in 4, 100, and 400 year cycles. */
const (
	DI4Y   = 1461   /* days_before_year(5); days in 4 years */
	DI100Y = 36524  /* days_before_year(101); days in 100 years */
	DI400Y = 146097 /* days_before_year(401); days in 400 years  */
)

/* ordinal -> year, month, day, considering 01-Jan-0001 as day 1. */
func ord_to_ymd(ordinal int, year, month, day *int) {
	/* ordinal is a 1-based index, starting at 1-Jan-1.  The pattern of
	 * leap years repeats exactly every 400 years.  The basic strategy is
	 * to find the closest 400-year boundary at or before ordinal, then
	 * work with the offset from that boundary to ordinal.  Life is much
	 * clearer if we subtract 1 from ordinal first -- then the values
	 * of ordinal at 400-year boundaries are exactly those divisible
	 * by DI400Y.
	 */
	ordinal--
	n400 := ordinal / DI400Y
	n := ordinal % DI400Y
	*year = n400*400 + 1

	/* Now n is the (non-negative) offset, in days, from January 1 of
	 * year, to the desired date.  Now compute how many 100-year cycles
	 * precede n.
	 * Note that it's possible for n100 to equal 4!  In that case 4 full
	 * 100-year cycles precede the desired day, which implies the
	 * desired day is December 31 at the end of a 400-year cycle.
	 */
	n100 := n / DI100Y
	n = n % DI100Y

	/* Now compute how many 4-year cycles precede it. */
	n4 := n / DI4Y
	n = n % DI4Y

	/* And now how many single years.  Again n1 can be 4, and again
	 * meaning that the desired day is December 31 at the end of the
	 * 4-year cycle.
	 */
	n1 := n / 365
	n = n % 365

	*year += n100*100 + n4*4 + n1
	if n1 == 4 || n100 == 4 {
		*year -= 1
		*month = 12
		*day = 31
		return
	}

	/* Now the year is correct, and n is the offset from January 1.  We
	 * find the month via an estimate that's either exact or one too
	 * large.
	 */
	leapyear := n1 == 3 && (n4 != 24 || n100 == 3)
	*month = (n + 50) >> 5
	preceding := _days_before_month[*month]
	if *month > 2 && leapyear {
		preceding++
	}
	if preceding > n {
		/* estimate is too large */
		*month -= 1
		preceding -= days_in_month(*year, *month)
	}
	n -= preceding

	*day = n + 1
}

/* year, month, day -> ordinal, considering 01-Jan-0001 as day 1. */
func ymd_to_ord(year, month, day int) int {
	return days_before_year(year) + days_before_month(year, month) + day
}

/* Day of week, where Monday==0, ..., Sunday==6.  1/1/1 was a Monday. */
func weekday(year, month, day int) int {
	return (ymd_to_ord(year, month, day) + 6) % 7
}

/* Ordinal of the Monday starting week 1 of the ISO year.  Week 1 is the
 * first calendar week containing a Thursday.
 */
func iso_week1_monday(year int) int {
	first_day := ymd_to_ord(year, 1, 1) /* ord of 1/1 */
	/* 0 if 1/1 is a Monday, 1 if a Tue, etc. */
	first_weekday := (first_day + 6) % 7
	/* ordinal of closest Monday at or before 1/1 */
	week1_monday := first_day - first_weekday

	if first_weekday > 3 { /* if 1/1 was Fri, Sat, Sun */
		week1_monday += 7
	}
	return week1_monday
}

func iso_to_ymd(iso_year, iso_week, iso_day int, year, month, day *int) int {
	// Year is bounded to 0 < year < 10000 because 9999-12-31 is (9999, 52, 5)
	if iso_year < MINYEAR || iso_year > MAXYEAR {
		return -4
	}
	if iso_week <= 0 || iso_week >= 53 {
		out_of_range := true
		if iso_week == 53 {
			// ISO years have 53 weeks in it on years starting with a Thursday
			// and on leap years starting on Wednesday
			first_weekday := weekday(iso_year, 1, 1)
			if first_weekday == 3 || (first_weekday == 2 && is_leap(iso_year)) {
				out_of_range = false
			}
		}

		if out_of_range {
			return -2
		}
	}

	if iso_day <= 0 || iso_day >= 8 {
		return -3
	}

	// Convert (Y, W, D) to (Y, M, D) in-place
	day_1 := iso_week1_monday(iso_year)

	day_offset := (iso_week-1)*7 + iso_day - 1

	ord_to_ymd(day_1+day_offset, year, month, day)
	return 0
}

/* ---------------------------------------------------------------------------
 * Range checkers.
 */

/* Check that -MAX_DELTA_DAYS <= days <= MAX_DELTA_DAYS.  If so, return 0.
 * If not, raise OverflowError and return -1.
 */
func check_delta_day_range(ts *ThreadState, days int) int {
	if -MAX_DELTA_DAYS <= days && days <= MAX_DELTA_DAYS {
		return 0
	}
	PyErr_Format(ts, PyExc_OverflowError,
		"days=%d; must have magnitude <= %d",
		days, MAX_DELTA_DAYS)
	return -1
}

/* Check that date arguments are in range.  Return 0 if they are.  If they
 * aren't, raise ValueError and return -1.
 */
func check_date_args(ts *ThreadState, year, month, day int) int {
	if year < MINYEAR || year > MAXYEAR {
		PyErr_Format(ts, PyExc_ValueError,
			"year must be in %d..%d, not %d", MINYEAR, MAXYEAR, year)
		return -1
	}
	if month < 1 || month > 12 {
		PyErr_Format(ts, PyExc_ValueError,
			"month must be in 1..12, not %d", month)
		return -1
	}
	dim := days_in_month(year, month)
	if day < 1 || day > dim {
		PyErr_Format(ts, PyExc_ValueError,
			"day %i must be in range 1..%d for month %i in year %i",
			day, dim, month, year)
		return -1
	}
	return 0
}

/* Check that time arguments are in range.  Return 0 if they are.  If they
 * aren't, raise ValueError and return -1.
 */
func check_time_args(ts *ThreadState, h, m, s, us, fold int) int {
	if h < 0 || h > 23 {
		PyErr_Format(ts, PyExc_ValueError, "hour must be in 0..23, not %i", h)
		return -1
	}
	if m < 0 || m > 59 {
		PyErr_Format(ts, PyExc_ValueError, "minute must be in 0..59, not %i", m)
		return -1
	}
	if s < 0 || s > 59 {
		PyErr_Format(ts, PyExc_ValueError, "second must be in 0..59, not %i", s)
		return -1
	}
	if us < 0 || us > 999999 {
		PyErr_Format(ts, PyExc_ValueError,
			"microsecond must be in 0..999999, not %i", us)
		return -1
	}
	if fold != 0 && fold != 1 {
		PyErr_Format(ts, PyExc_ValueError,
			"fold must be either 0 or 1, not %i", fold)
		return -1
	}
	return 0
}

/* ---------------------------------------------------------------------------
 * Normalization utilities.
 */

/* One step of a mixed-radix conversion.  A "hi" unit is equivalent to
 * factor "lo" units.  factor must be > 0.  If *lo is less than 0, or
 * at least factor, enough of *lo is converted into "hi" units so that
 * 0 <= *lo < factor.  The input values must be such that int overflow
 * is impossible.
 */
func normalize_pair(hi, lo *int, factor int) {
	if *lo < 0 || *lo >= factor {
		num_hi := divmod(*lo, factor, lo)
		new_hi := *hi + num_hi
		*hi = new_hi
	}
}

/* Fiddle days (d), seconds (s), and microseconds (us) so that
 *      0 <= *s < 24*3600
 *      0 <= *us < 1000000
 * The input values must be such that the internals don't overflow.
 */
func normalize_d_s_us(d, s, us *int) {
	if *us < 0 || *us >= 1000000 {
		normalize_pair(s, us, 1000000)
	}
	if *s < 0 || *s >= 24*3600 {
		normalize_pair(d, s, 24*3600)
	}
}

/* Fiddle years (y), months (m), and days (d) so that
 *      1 <= *m <= 12
 *      1 <= *d <= days_in_month(*y, *m)
 * The input values must be such that the internals don't overflow.
 */
func normalize_y_m_d(ts *ThreadState, y, m, d *int) int {
	/* In actual use, m is always the month component extracted from a
	 * date/datetime object.  Therefore it is always in [1, 12] range.
	 */

	/* Now only day can be out of bounds (year may also be out of bounds
	 * for a datetime object, but we don't care about that here).
	 * If day is out of bounds, what to do is arguable, but at least the
	 * method here is principled and explainable.
	 */
	dim := days_in_month(*y, *m)
	if *d < 1 || *d > dim {
		/* Move day-1 days from the first of the month.  First try to
		 * get off cheap if we're only one day out of range
		 * (adjustments for timezone alone can't be worse than that).
		 */
		if *d == 0 {
			*m--
			if *m > 0 {
				*d = days_in_month(*y, *m)
			} else {
				*y--
				*m = 12
				*d = 31
			}
		} else if *d == dim+1 {
			/* move forward a day */
			*m++
			*d = 1
			if *m > 12 {
				*m = 1
				*y++
			}
		} else {
			ordinal := ymd_to_ord(*y, *m, 1) + *d - 1
			if ordinal < 1 || ordinal > MAXORDINAL {
				goto error
			} else {
				ord_to_ymd(ordinal, y, m, d)
				return 0
			}
		}
	}
	if MINYEAR <= *y && *y <= MAXYEAR {
		return 0
	}
error:
	PyErr_SetString(ts, PyExc_OverflowError,
		"date value out of range")
	return -1
}

/* Fiddle out-of-bounds months and days so that the result makes some kind
 * of sense.  The parameters are both inputs and outputs.  Returns < 0 on
 * failure, where failure means the adjusted year is out of bounds.
 */
func normalize_date(ts *ThreadState, year, month, day *int) int {
	return normalize_y_m_d(ts, year, month, day)
}

/* Force all the datetime fields into range.  The parameters are both
 * inputs and outputs.  Returns < 0 on error.
 */
func normalize_datetime(ts *ThreadState, year, month, day, hour, minute, second, microsecond *int) int {
	normalize_pair(second, microsecond, 1000000)
	normalize_pair(minute, second, 60)
	normalize_pair(hour, minute, 60)
	normalize_pair(day, hour, 24)
	return normalize_date(ts, year, month, day)
}

/* ---------------------------------------------------------------------------
 * Helpers for setting object fields.  These work on pointers to the
 * appropriate base class.
 */

/* For date and datetime. */
func set_date_fields(self *PyDateTime_Date, y, m, d int) {
	self.hashcode = -1
	SET_YEAR(self, y)
	SET_MONTH(self, m)
	SET_DAY(self, d)
}

/* ---------------------------------------------------------------------------
 * String parsing utilities and helper functions
 */

// dt_at returns the byte of s at i, or NUL past its end (C reads the
// terminator of its char arrays).
func dt_at(s string, i int) byte {
	if i < len(s) {
		return s[i]
	}
	return 0
}

func dt_is_digit(c byte) bool { return uint32(c-'0') < 10 }

// parse_digits parses num_digits digits of s at p into *v, and returns the
// position after them, or -1 (C's NULL) when a character is not a digit.
func parse_digits(s string, p int, v *int, num_digits int) int {
	for i := 0; i < num_digits; i++ {
		tmp := uint32(dt_at(s, p) - '0')
		p++
		if tmp > 9 {
			return -1
		}
		*v *= 10
		*v += int(tmp)
	}
	return p
}

func parse_isoformat_date(dtstr string, length int, year, month, day *int) int {
	/* Parse the date components of the result of date.isoformat()
	 *
	 *  Return codes:
	 *       0:  Success
	 *      -1:  Failed to parse date component
	 *      -2:  Inconsistent date separator usage
	 *      -3:  Failed to parse ISO week.
	 *      -4:  Failed to parse ISO day.
	 *      -5, -6, -7: Failure in iso_to_ymd
	 */
	p := 0
	p = parse_digits(dtstr, p, year, 4)
	if p < 0 {
		return -1
	}

	uses_separator := dt_at(dtstr, p) == '-'
	if uses_separator {
		p++
	}

	if dt_at(dtstr, p) == 'W' {
		// This is an isocalendar-style date string
		p++
		iso_week := 0
		iso_day := 0

		p = parse_digits(dtstr, p, &iso_week, 2)
		if p < 0 {
			return -3
		}

		if p < length {
			if uses_separator {
				c := dt_at(dtstr, p)
				p++
				if c != '-' {
					return -2
				}
			}

			p = parse_digits(dtstr, p, &iso_day, 1)
			if p < 0 {
				return -4
			}
		} else {
			iso_day = 1
		}

		if p != length {
			return -1
		}

		rv := iso_to_ymd(*year, iso_week, iso_day, year, month, day)
		if rv != 0 {
			return -3 + rv
		}
		return 0
	}

	p = parse_digits(dtstr, p, month, 2)
	if p < 0 {
		return -1
	}

	if uses_separator {
		c := dt_at(dtstr, p)
		p++
		if c != '-' {
			return -2
		}
	}
	p = parse_digits(dtstr, p, day, 2)
	if p < 0 {
		return -1
	}
	if p != length {
		return -1
	}
	return 0
}

// parse_hh_mm_ss_ff parses s[tstr:tstr_end] (s is NUL-terminated as C's).
func parse_hh_mm_ss_ff(s string, tstr, tstr_end int, hour, minute, second, microsecond *int) int {
	*hour, *minute, *second, *microsecond = 0, 0, 0, 0
	p := tstr
	p_end := tstr_end
	vals := [3]*int{hour, minute, second}
	// This is initialized to satisfy an erroneous compiler warning.
	has_separator := true

	// Parse [HH[:?MM[:?SS]]]
	for i := 0; i < 3; i++ {
		p = parse_digits(s, p, vals[i], 2)
		if p < 0 {
			return -3
		}

		c := dt_at(s, p)
		p++
		if i == 0 {
			has_separator = c == ':'
		}

		if c == '.' || c == ',' {
			if i < 2 {
				return -3 // Decimal mark on hour or minute
			}
			if p >= p_end {
				return -3 // Decimal mark not followed by any digit
			}
			break
		} else if p >= p_end {
			if c != 0 {
				return 1
			}
			return 0
		} else if has_separator && c == ':' {
			if i == 2 {
				return -4 // Malformed microsecond separator
			}
			continue
		} else if !has_separator {
			p--
		} else {
			return -4 // Malformed time separator
		}
	}

	// Parse fractional components
	len_remains := p_end - p
	to_parse := len_remains
	if len_remains >= 6 {
		to_parse = 6
	}

	p = parse_digits(s, p, microsecond, to_parse)
	if p < 0 {
		return -3
	}

	correction := [...]int{100000, 10000, 1000, 100, 10}

	if to_parse < 6 {
		*microsecond *= correction[to_parse-1]
	}

	for dt_is_digit(dt_at(s, p)) {
		p++ // skip truncated digits
	}

	// Return 1 if it's not the end of the string
	if dt_at(s, p) != 0 {
		return 1
	}
	return 0
}

func parse_isoformat_time(ts *ThreadState, dtstr string, dtlen int, hour, minute, second, microsecond, tzoffset, tzmicrosecond *int) int {
	// Parse the time portion of a datetime.isoformat() string
	//
	// Return codes:
	//      0:  Success (no tzoffset)
	//      1:  Success (with tzoffset)
	//     -3:  Failed to parse time component
	//     -4:  Failed to parse time separator
	//     -5:  Malformed timezone string
	//     -6:  Timezone fields are not in range

	p_end := dtlen

	tzinfo_pos := 0
	for {
		c := dt_at(dtstr, tzinfo_pos)
		if c == 'Z' || c == '+' || c == '-' {
			break
		}
		tzinfo_pos++
		if tzinfo_pos >= p_end {
			break
		}
	}

	rv := parse_hh_mm_ss_ff(dtstr, 0, tzinfo_pos, hour, minute, second, microsecond)

	if rv < 0 {
		return rv
	} else if tzinfo_pos == p_end {
		// We know that there's no time zone, so if there's stuff at the
		// end of the string it's an error.
		if rv == 1 {
			return -5
		}
		return 0
	}

	// Special case UTC / Zulu time.
	if dt_at(dtstr, tzinfo_pos) == 'Z' {
		*tzoffset = 0
		*tzmicrosecond = 0

		if dt_at(dtstr, tzinfo_pos+1) != 0 {
			return -5
		}
		return 1
	}

	tzsign := 1
	if dt_at(dtstr, tzinfo_pos) == '-' {
		tzsign = -1
	}
	tzinfo_pos++
	tzhour, tzminute, tzsecond := 0, 0, 0
	rv = parse_hh_mm_ss_ff(dtstr, tzinfo_pos, p_end, &tzhour, &tzminute, &tzsecond, tzmicrosecond)

	// Check if timezone fields are in range
	if check_time_args(ts, tzhour, tzminute, tzsecond, *tzmicrosecond, 0) < 0 {
		return -6
	}

	*tzoffset = tzsign * ((tzhour * 3600) + (tzminute * 60) + tzsecond)
	*tzmicrosecond *= tzsign

	if rv != 0 {
		return -5
	}
	return 1
}

/* ---------------------------------------------------------------------------
 * Create various objects, mostly without range checking.
 */

/* Create a date instance with no range checking. */
func new_date_ex(ts *ThreadState, year, month, day int, typ *TypeObject) Value {
	if check_date_args(ts, year, month, day) < 0 {
		return NULL
	}

	self := PyType_GenericAlloc(ts, typ, 0)
	if !self.IsNULL() {
		set_date_fields(PyDate_CAST(self), year, month, day)
	}
	return self
}

func new_date(ts *ThreadState, year, month, day int) Value {
	return new_date_ex(ts, year, month, day, &PyDateTime_DateType)
}

/* Create date instance with no range checking, or call subclass constructor */
func new_date_subclass_ex(ts *ThreadState, year, month, day int, cls Value) Value {
	var result Value
	// We have "fast path" constructors for two subclasses: date and datetime
	if asType(cls) == &PyDateTime_DateType {
		result = new_date_ex(ts, year, month, day, asType(cls))
	} else if asType(cls) == &PyDateTime_DateTimeType {
		result = new_datetime_ex(ts, year, month, day, 0, 0, 0, 0, Py_None, asType(cls))
	} else {
		result = PyObject_CallFunctionObjArgs(ts, cls, MakeInt(int64(year)),
			MakeInt(int64(month)), MakeInt(int64(day)))
	}

	return result
}

/* Create a datetime instance with no range checking. */
func new_datetime_ex2(ts *ThreadState, year, month, day, hour, minute, second, usecond int,
	tzinfo Value, fold int, typ *TypeObject) Value {
	aware := !Is(tzinfo, Py_None)

	if check_date_args(ts, year, month, day) < 0 {
		return NULL
	}
	if check_time_args(ts, hour, minute, second, usecond, fold) < 0 {
		return NULL
	}
	if check_tzinfo_subclass(ts, tzinfo) < 0 {
		return NULL
	}

	selfv := PyType_GenericAlloc(ts, typ, boolToInt(aware))
	if !selfv.IsNULL() {
		self := PyDateTime_CAST(selfv)
		self.hastzinfo = aware
		set_date_fields(PyDate_CAST(selfv), year, month, day)
		DATE_SET_HOUR(self, hour)
		DATE_SET_MINUTE(self, minute)
		DATE_SET_SECOND(self, second)
		DATE_SET_MICROSECOND(self, usecond)
		if aware {
			self.tzinfo = tzinfo
		}
		DATE_SET_FOLD(self, fold)
	}
	return selfv
}

func new_datetime_ex(ts *ThreadState, year, month, day, hour, minute, second, usecond int,
	tzinfo Value, typ *TypeObject) Value {
	return new_datetime_ex2(ts, year, month, day, hour, minute, second, usecond,
		tzinfo, 0, typ)
}

func new_datetime(ts *ThreadState, y, m, d, hh, mm, ss, us int, tzinfo Value, fold int) Value {
	return new_datetime_ex2(ts, y, m, d, hh, mm, ss, us, tzinfo, fold, &PyDateTime_DateTimeType)
}

// call_subclass_fold calls cls with the integers and objects of args (C's
// Py_VaBuildValue of the format) and fold=fold when fold is not 0.
func call_subclass_fold(ts *ThreadState, cls Value, fold int, args ...Value) Value {
	tup := PyTuple_New(len(args))
	copy(tup.ObItem, args)
	var kwargs *DictObject
	if fold != 0 {
		kw := PyDict_New()
		obj := PyLong_FromLong(int64(fold))
		if PyDict_SetItemString(ts, kw, "fold", obj) < 0 {
			return NULL
		}
		kwargs = asDict(kw)
	}
	return PyObject_Call(ts, cls, tup, kwargs)
}

// dt_args pads the arguments that _PyArg_UnpackKeywords returns, which are
// the positional arguments themselves when it can (the fast path), to the
// parameters of buf (C's code tests the number of optional arguments).
func dt_args(args []Value, buf []Value) []Value {
	if len(args) < len(buf) {
		copy(buf, args)
		return buf
	}
	return args
}

func dt_ints(vals ...int) []Value {
	r := make([]Value, len(vals))
	for i, v := range vals {
		r[i] = MakeInt(int64(v))
	}
	return r
}

func new_datetime_subclass_fold_ex(ts *ThreadState, year, month, day, hour, minute, second, usecond int,
	tzinfo Value, fold int, cls Value) Value {
	var dt Value
	if asType(cls) == &PyDateTime_DateTimeType {
		// Use the fast path constructor
		dt = new_datetime(ts, year, month, day, hour, minute, second, usecond,
			tzinfo, fold)
	} else {
		// Subclass
		dt = call_subclass_fold(ts, cls, fold,
			append(dt_ints(year, month, day, hour, minute, second, usecond), tzinfo)...)
	}

	return dt
}

func new_datetime_subclass_ex(ts *ThreadState, year, month, day, hour, minute, second, usecond int,
	tzinfo Value, cls Value) Value {
	return new_datetime_subclass_fold_ex(ts, year, month, day, hour, minute,
		second, usecond, tzinfo, 0, cls)
}

/* Create a time instance with no range checking. */
func new_time_ex2(ts *ThreadState, hour, minute, second, usecond int, tzinfo Value, fold int, typ *TypeObject) Value {
	aware := !Is(tzinfo, Py_None)

	if check_time_args(ts, hour, minute, second, usecond, fold) < 0 {
		return NULL
	}
	if check_tzinfo_subclass(ts, tzinfo) < 0 {
		return NULL
	}

	selfv := PyType_GenericAlloc(ts, typ, boolToInt(aware))
	if !selfv.IsNULL() {
		self := PyTime_CAST(selfv)
		self.hastzinfo = aware
		self.hashcode = -1
		TIME_SET_HOUR(self, hour)
		TIME_SET_MINUTE(self, minute)
		TIME_SET_SECOND(self, second)
		TIME_SET_MICROSECOND(self, usecond)
		if aware {
			self.tzinfo = tzinfo
		}
		TIME_SET_FOLD(self, fold)
	}
	return selfv
}

func new_time_ex(ts *ThreadState, hour, minute, second, usecond int, tzinfo Value, typ *TypeObject) Value {
	return new_time_ex2(ts, hour, minute, second, usecond, tzinfo, 0, typ)
}

func new_time(ts *ThreadState, hh, mm, ss, us int, tzinfo Value, fold int) Value {
	return new_time_ex2(ts, hh, mm, ss, us, tzinfo, fold, &PyDateTime_TimeType)
}

func new_time_subclass_fold_ex(ts *ThreadState, hour, minute, second, usecond int, tzinfo Value, fold int, cls Value) Value {
	var t Value
	if asType(cls) == &PyDateTime_TimeType {
		// Use the fast path constructor
		t = new_time(ts, hour, minute, second, usecond, tzinfo, fold)
	} else {
		// Subclass
		t = call_subclass_fold(ts, cls, fold,
			append(dt_ints(hour, minute, second, usecond), tzinfo)...)
	}

	return t
}

/* Create a timedelta instance.  Normalize the members iff normalize is
 * true.  Passing false is a speed optimization, if you know for sure
 * that seconds and microseconds are already in their proper ranges.  In any
 * case, raises OverflowError and returns NULL if the normalized days is out
 * of range.
 */
func new_delta_ex(ts *ThreadState, days, seconds, microseconds int, normalize bool, typ *TypeObject) Value {
	if normalize {
		normalize_d_s_us(&days, &seconds, &microseconds)
	}

	if check_delta_day_range(ts, days) < 0 {
		return NULL
	}

	if self, ok := look_up_delta(days, seconds, microseconds, typ); ok {
		return self
	}

	selfv := PyType_GenericAlloc(ts, typ, 0)
	if !selfv.IsNULL() {
		self := PyDelta_CAST(selfv)
		self.hashcode = -1
		self.days = days
		self.seconds = seconds
		self.microseconds = microseconds
	}
	return selfv
}

func new_delta(ts *ThreadState, d, s, us int, normalize bool) Value {
	return new_delta_ex(ts, d, s, us, normalize, &PyDateTime_DeltaType)
}

/*
Create new timezone instance checking offset range.  This

	function does not check the name argument.  Caller must assure
	that offset is a timedelta instance and name is either NULL
	or a unicode object.
*/
func create_timezone(ts *ThreadState, offset, name Value) Value {
	typ := &PyDateTime_TimeZoneType

	if self, ok := look_up_timezone(offset, name); ok {
		return self
	}

	selfv := PyType_GenericAlloc(ts, typ, 0)
	if selfv.IsNULL() {
		return NULL
	}
	self := PyTimeZone_CAST(selfv)
	self.offset = offset
	self.name = name
	return selfv
}

func new_timezone(ts *ThreadState, offset, name Value) Value {
	if name.IsNULL() && delta_bool(ts, offset) == 0 {
		return CONST_UTC()
	}
	if (GET_TD_DAYS(offset) == -1 &&
		GET_TD_SECONDS(offset) == 0 &&
		GET_TD_MICROSECONDS(offset) < 1) ||
		GET_TD_DAYS(offset) < -1 || GET_TD_DAYS(offset) >= 1 {
		PyErr_Format(ts, PyExc_ValueError, "offset must be a timedelta"+
			" strictly between -timedelta(hours=24) and"+
			" timedelta(hours=24), not %R", offset)
		return NULL
	}

	return create_timezone(ts, offset, name)
}

/* ---------------------------------------------------------------------------
 * tzinfo helpers.
 */

/* Ensure that p is None or of a tzinfo subclass.  Return 0 if OK; if not
 * raise TypeError and return -1.
 */
func check_tzinfo_subclass(ts *ThreadState, p Value) int {
	if Is(p, Py_None) || PyTZInfo_Check(p) {
		return 0
	}
	PyErr_Format(ts, PyExc_TypeError,
		"tzinfo argument must be None or of a tzinfo subclass, "+
			"not type '%s'",
		Py_TYPE(p).TpName)
	return -1
}

/* If self has a tzinfo member, return it.  Else return NULL, which is NOT
 * AN ERROR.
 */
func get_tzinfo_member(self Value) Value {
	var tzinfo Value

	if PyDateTime_Check(self) && HASTZINFO(self) {
		tzinfo = PyDateTime_CAST(self).tzinfo
	} else if PyTime_Check(self) && HASTZINFO(self) {
		tzinfo = PyTime_CAST(self).tzinfo
	}

	return tzinfo
}

// dt_method calls the method name of obj with the one argument arg.
func dt_method(ts *ThreadState, obj Value, name string, arg Value) Value {
	return PyObject_CallMethodOneArg(ts, obj, PyUnicode_InternFromString(ts, name).value(), arg)
}

/* Call getattr(tzinfo, name)(tzinfoarg), and check the result.  tzinfo must
 * be an instance of the tzinfo class.  If the method returns None, this
 * returns None.  If the method doesn't return None or timedelta, TypeError is
 * raised and this returns NULL.  If it returns a timedelta and the value is
 * out of range or isn't a whole number of minutes, ValueError is raised and
 * this returns NULL.  Else result is returned.
 */
func call_tzinfo_method(ts *ThreadState, tzinfo Value, name string, tzinfoarg Value) Value {
	if Is(tzinfo, Py_None) {
		return Py_None
	}
	offset := dt_method(ts, tzinfo, name, tzinfoarg)
	if offset.IsNULL() || Is(offset, Py_None) {
		return offset
	}
	if PyDelta_Check(offset) {
		if (GET_TD_DAYS(offset) == -1 &&
			GET_TD_SECONDS(offset) == 0 &&
			GET_TD_MICROSECONDS(offset) < 1) ||
			GET_TD_DAYS(offset) < -1 || GET_TD_DAYS(offset) >= 1 {
			PyErr_Format(ts, PyExc_ValueError, "offset must be a timedelta"+
				" strictly between -timedelta(hours=24) and"+
				" timedelta(hours=24), not %R", offset)
			return NULL
		}
	} else {
		PyErr_Format(ts, PyExc_TypeError,
			"tzinfo.%s() must return None or "+
				"timedelta, not '%.200s'",
			name, Py_TYPE(offset).TpName)
		return NULL
	}

	return offset
}

func call_utcoffset(ts *ThreadState, tzinfo, tzinfoarg Value) Value {
	return call_tzinfo_method(ts, tzinfo, "utcoffset", tzinfoarg)
}

func call_dst(ts *ThreadState, tzinfo, tzinfoarg Value) Value {
	return call_tzinfo_method(ts, tzinfo, "dst", tzinfoarg)
}

/* Call tzinfo.tzname(tzinfoarg), and return the result.  tzinfo must be
 * an instance of the tzinfo class or None.  If tzinfo isn't None, and
 * tzname() doesn't return None or a string, TypeError is raised and this
 * returns NULL.  If the result is a string, we ensure it is a Unicode
 * string.
 */
func call_tzname(ts *ThreadState, tzinfo, tzinfoarg Value) Value {
	if Is(tzinfo, Py_None) {
		return Py_None
	}

	result := dt_method(ts, tzinfo, "tzname", tzinfoarg)

	if result.IsNULL() || Is(result, Py_None) {
		return result
	}

	if !PyUnicode_Check(result) {
		PyErr_Format(ts, PyExc_TypeError, "tzinfo.tzname() must "+
			"return None or a string, not '%s'",
			Py_TYPE(result).TpName)
		return NULL
	}

	return result
}

/* repr is like "someclass(arg1, arg2)".  If tzinfo isn't None,
 * stuff
 *     ", tzinfo=" + repr(tzinfo)
 * before the closing ")".
 */
func append_keyword_tzinfo(ts *ThreadState, repr Value, tzinfo Value) Value {
	if Is(tzinfo, Py_None) {
		return repr
	}
	/* Get rid of the trailing ')'. */
	temp := PyUnicode_Substring(asStr(repr), 0, PyUnicode_GET_LENGTH(asStr(repr))-1)
	return PyUnicode_FromFormat(ts, "%U, tzinfo=%R)", temp.value(), tzinfo)
}

/* repr is like "someclass(arg1, arg2)".  If fold isn't 0,
 * stuff
 *     ", fold=" + repr(tzinfo)
 * before the closing ")".
 */
func append_keyword_fold(ts *ThreadState, repr Value, fold int) Value {
	if fold == 0 {
		return repr
	}
	/* Get rid of the trailing ')'. */
	temp := PyUnicode_Substring(asStr(repr), 0, PyUnicode_GET_LENGTH(asStr(repr))-1)
	return PyUnicode_FromFormat(ts, "%U, fold=%d)", temp.value(), fold)
}

func tzinfo_from_isoformat_results(ts *ThreadState, rv, tzoffset, tz_useconds int) Value {
	var tzinfo Value
	if rv == 1 {
		// Create a timezone from the offset (a zero offset returns UTC)
		if tzoffset == 0 && tz_useconds == 0 {
			return CONST_UTC()
		}

		delta := new_delta(ts, 0, tzoffset, tz_useconds, true)
		if delta.IsNULL() {
			return NULL
		}
		tzinfo = new_timezone(ts, delta, NULL)
	} else {
		tzinfo = Py_None
	}

	return tzinfo
}

/* ---------------------------------------------------------------------------
 * String format helpers.
 */

func format_ctime(ts *ThreadState, date Value, hours, minutes, seconds int) Value {
	DayNames := [...]string{
		"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun",
	}
	MonthNames := [...]string{
		"Jan", "Feb", "Mar", "Apr", "May", "Jun",
		"Jul", "Aug", "Sep", "Oct", "Nov", "Dec",
	}

	wday := weekday(GET_YEAR(date), GET_MONTH(date), GET_DAY(date))
	if wday < 0 {
		// orochi: only the state of a pickle can have the year 0, and there
		// C reads before the start of DayNames.
		PyErr_Format(ts, PyExc_ValueError,
			"year must be in %d..%d, not %d", MINYEAR, MAXYEAR, GET_YEAR(date))
		return NULL
	}

	return PyUnicode_FromString(fmt.Sprintf("%s %s %2d %02d:%02d:%02d %04d",
		DayNames[wday], MonthNames[GET_MONTH(date)-1],
		GET_DAY(date), hours, minutes, seconds,
		GET_YEAR(date)))
}

/* Add formatted UTC offset string to buf.  The UTC offset is gotten by
 * calling tzinfo.uctoffset(tzinfoarg).  If that returns None, the empty
 * string is returned.  Else the returned value is checked for sanity (an
 * integer in range), and if that's OK it's converted to an hours & minutes
 * string of the form
 *   sign HH sep MM [sep SS [. UUUUUU]]
 * Returns the string and true if everything is OK.  If the return value from
 * utcoffset() is bogus, an appropriate exception is set and false is returned.
 */
func format_utcoffset(ts *ThreadState, sep string, tzinfo, tzinfoarg Value) (string, bool) {
	var sign byte

	offset := call_utcoffset(ts, tzinfo, tzinfoarg)
	if offset.IsNULL() {
		return "", false
	}
	if Is(offset, Py_None) {
		return "", true
	}
	/* Offset is normalized, so it is negative if days < 0 */
	if GET_TD_DAYS(offset) < 0 {
		sign = '-'
		offset = delta_negative(ts, offset)
		if offset.IsNULL() {
			return "", false
		}
	} else {
		sign = '+'
	}
	/* Offset is not negative here. */
	microseconds := GET_TD_MICROSECONDS(offset)
	seconds := GET_TD_SECONDS(offset)
	minutes := divmod(seconds, 60, &seconds)
	hours := divmod(minutes, 60, &minutes)
	if microseconds != 0 {
		return fmt.Sprintf("%c%02d%s%02d%s%02d.%06d", sign,
			hours, sep, minutes, sep, seconds, microseconds), true
	}
	if seconds != 0 {
		return fmt.Sprintf("%c%02d%s%02d%s%02d", sign, hours,
			sep, minutes, sep, seconds), true
	}
	return fmt.Sprintf("%c%02d%s%02d", sign, hours, sep, minutes), true
}

/* Check whether year with century should be normalized for strftime. */
func normalize_century() bool {
	return runtime.GOOS != "darwin" // orochi: see the header
}

func make_somezreplacement(ts *ThreadState, object Value, sep string, tzinfoarg Value) Value {
	tzinfo := get_tzinfo_member(object)

	if tzinfo.IsNULL() || Is(tzinfo, Py_None) {
		return PyUnicode_FromString("")
	}

	buf, ok := format_utcoffset(ts, sep, tzinfo, tzinfoarg)
	if !ok {
		return NULL
	}

	return PyUnicode_FromString(buf)
}

func make_Zreplacement(ts *ThreadState, object, tzinfoarg Value) Value {
	tzinfo := get_tzinfo_member(object)
	Zreplacement := PyUnicode_FromString("")

	if tzinfo.IsNULL() || Is(tzinfo, Py_None) {
		return Zreplacement
	}

	temp := call_tzname(ts, tzinfo, tzinfoarg)
	if temp.IsNULL() {
		return NULL
	}
	if Is(temp, Py_None) {
		return Zreplacement
	}

	/* Since the tzname is getting stuffed into the
	 * format, we have to double any % signs so that
	 * strftime doesn't treat them as format codes.
	 */
	Zreplacement = PyObject_CallMethodObjArgs(ts, temp, _Py_ID.replace.value(),
		PyUnicode_FromString("%"), PyUnicode_FromString("%%"))
	if Zreplacement.IsNULL() {
		return NULL
	}
	if !PyUnicode_Check(Zreplacement) {
		PyErr_SetString(ts, PyExc_TypeError,
			"tzname.replace() did not return a string")
		return NULL
	}
	return Zreplacement
}

func make_freplacement(object Value) Value {
	var freplacement string
	if PyTime_Check(object) {
		freplacement = fmt.Sprintf("%06d", TIME_GET_MICROSECOND(object))
	} else if PyDateTime_Check(object) {
		freplacement = fmt.Sprintf("%06d", DATE_GET_MICROSECOND(object))
	} else {
		freplacement = fmt.Sprintf("%06d", 0)
	}

	return PyUnicode_FromString(freplacement)
}

/* I sure don't want to reproduce the strftime code from the time module,
 * so this imports the module and calls it.  All the hair is due to
 * giving special meanings to the %z, %:z, %Z and %f format codes via a
 * preprocessing step on the format string.
 * tzinfoarg is the argument to pass to the object's tzinfo method, if
 * needed.
 */
func wrap_strftime(ts *ThreadState, object, format, timetuple, tzinfoarg Value) Value {
	var zreplacement Value      /* py string, replacement for %z */
	var colonzreplacement Value /* py string, replacement for %:z */
	var Zreplacement Value      /* py string, replacement for %Z */
	var freplacement Value      /* py string, replacement for %f */

	strftime := PyImport_ImportModuleAttrString(ts, "time", "strftime")
	if strftime.IsNULL() {
		return NULL
	}

	/* Scan the input format, looking for %z/%Z/%f escapes, building
	 * a new format.  Since computing the replacements for those codes
	 * is expensive, don't unless they're actually used.
	 */

	writer := PyUnicodeWriter_Create(ts, 0)
	if writer == nil {
		return NULL
	}
	fstr := asStr(format)

	flen := PyUnicode_GET_LENGTH(fstr)
	i := 0
	start := 0
	end := 0
	for i != flen {
		i = PyUnicode_FindChar(fstr, '%', i, flen, 1)
		if i < 0 {
			break
		}
		end = i
		i++
		if i == flen {
			break
		}
		ch := PyUnicode_READ_CHAR(fstr, i)
		i++
		/* A % has been seen and ch is the character after it. */
		var replacement Value
		if ch == 'z' {
			/* %z -> +HHMM */
			if zreplacement.IsNULL() {
				zreplacement = make_somezreplacement(ts, object, "", tzinfoarg)
				if zreplacement.IsNULL() {
					goto Error
				}
			}
			replacement = zreplacement
		} else if ch == ':' && i < flen && PyUnicode_READ_CHAR(fstr, i) == 'z' {
			/* %:z -> +HH:MM */
			i++
			if colonzreplacement.IsNULL() {
				colonzreplacement = make_somezreplacement(ts, object, ":", tzinfoarg)
				if colonzreplacement.IsNULL() {
					goto Error
				}
			}
			replacement = colonzreplacement
		} else if ch == 'Z' {
			/* format tzname */
			if Zreplacement.IsNULL() {
				Zreplacement = make_Zreplacement(ts, object, tzinfoarg)
				if Zreplacement.IsNULL() {
					goto Error
				}
			}
			replacement = Zreplacement
		} else if ch == 'f' {
			/* format microseconds */
			if freplacement.IsNULL() {
				freplacement = make_freplacement(object)
				if freplacement.IsNULL() {
					goto Error
				}
			}
			replacement = freplacement
		} else if normalize_century() &&
			(ch == 'Y' || ch == 'G' || ch == 'F' || ch == 'C') {
			/* 0-pad year with century as necessary */
			item := PySequence_GetItem(ts, timetuple, 0)
			if item.IsNULL() {
				goto Error
			}
			year_long := PyLong_AsLong(ts, item)
			if year_long == -1 && PyErr_Occurred(ts) != nil {
				goto Error
			}
			/* Note that datetime(1000, 1, 1).strftime('%G') == '1000' so year
			   1000 for %G can go on the fast path. */
			if year_long >= 1000 {
				continue
			}
			if ch == 'G' {
				year_str := PyObject_CallFunctionObjArgs(ts, strftime,
					PyUnicode_FromString("%G"), timetuple)
				if year_str.IsNULL() {
					goto Error
				}
				year := PyNumber_Long(ts, year_str)
				if year.IsNULL() {
					goto Error
				}
				year_long = PyLong_AsLong(ts, year)
				if year_long == -1 && PyErr_Occurred(ts) != nil {
					goto Error
				}
			}
			/* Buffer of maximum size of formatted year permitted by long.
			 * +6 to accommodate dashes, 2-digit month and day for %F. */
			var buf string
			if ch == 'F' {
				buf = fmt.Sprintf("%04d-%%m-%%d", year_long)
			} else {
				buf = fmt.Sprintf("%04d", year_long)
			}
			if ch == 'C' {
				buf = buf[:len(buf)-2]
			}
			if PyUnicodeWriter_WriteSubstring(ts, writer, format, start, end) < 0 {
				goto Error
			}
			start = i
			if PyUnicodeWriter_WriteUTF8(ts, writer, buf) < 0 {
				goto Error
			}
			continue
		} else {
			/* percent followed by something else */
			continue
		}
		if PyUnicodeWriter_WriteSubstring(ts, writer, format, start, end) < 0 {
			goto Error
		}
		start = i
		if PyUnicodeWriter_WriteStr(ts, writer, replacement) < 0 {
			goto Error
		}
	} /* end while() */

	{
		var newformat Value
		if start == 0 {
			PyUnicodeWriter_Discard(writer)
			newformat = format
		} else {
			if PyUnicodeWriter_WriteSubstring(ts, writer, format, start, flen) < 0 {
				goto Error
			}
			newformat = PyUnicodeWriter_Finish(ts, writer)
			if newformat.IsNULL() {
				return NULL
			}
		}
		return PyObject_CallFunctionObjArgs(ts, strftime, newformat, timetuple)
	}

Error:
	PyUnicodeWriter_Discard(writer)
	return NULL
}

/* ---------------------------------------------------------------------------
 * Wrap functions from the time module.  These aren't directly available
 * from C.  Perhaps they should be.
 */

/* Call time.time() and return its result (a Python float). */
func dt_time_time(ts *ThreadState) Value {
	time := PyImport_ImportModuleAttrString(ts, "time", "time")
	if time.IsNULL() {
		return NULL
	}
	return PyObject_CallNoArgs(ts, time)
}

/* Build a time.struct_time.  The weekday and day number are automatically
 * computed from the y,m,d args.
 */
func build_struct_time(ts *ThreadState, y, m, d, hh, mm, ss, dstflag int) Value {
	struct_time := PyImport_ImportModuleAttrString(ts, "time", "struct_time")
	if struct_time.IsNULL() {
		return NULL
	}

	return PyObject_CallOneArg(ts, struct_time, PyTuple_Pack(dt_ints(
		y, m, d,
		hh, mm, ss,
		weekday(y, m, d),
		days_before_month(y, m)+d,
		dstflag)...))
}

/* ---------------------------------------------------------------------------
 * Miscellaneous helpers.
 */

/* The comparisons here all most naturally compute a cmp()-like result.
 * This little helper turns that into a bool result for rich comparisons.
 */
func diff_to_bool(diff, op int) Value {
	return Py_RETURN_RICHCOMPARE(diff, 0, op)
}

/* ---------------------------------------------------------------------------
 * Class implementations.
 */

/*
 * PyDateTime_Delta implementation.
 */

/* Convert a timedelta to a number of us,
 *      (24*3600*self.days + self.seconds)*1000000 + self.microseconds
 * as a Python int.
 * Doing mixed-radix arithmetic by hand instead is excruciating in C,
 * due to ubiquitous overflow possibilities.
 */
func delta_to_microseconds(ts *ThreadState, self Value) Value {
	st := datetime_get_state(ts)

	x1 := PyLong_FromLong(int64(GET_TD_DAYS(self)))
	x2 := PyNumber_Multiply(ts, x1, st.seconds_per_day) /* days in seconds */
	if x2.IsNULL() {
		return NULL
	}

	/* x2 has days in seconds */
	x1 = PyLong_FromLong(int64(GET_TD_SECONDS(self))) /* seconds */
	x3 := PyNumber_Add(ts, x1, x2)                    /* days and seconds in seconds */
	if x3.IsNULL() {
		return NULL
	}

	/* x3 has days+seconds in seconds */
	x1 = PyNumber_Multiply(ts, x3, st.us_per_second) /* us */
	if x1.IsNULL() {
		return NULL
	}

	/* x1 has days+seconds in us */
	x2 = PyLong_FromLong(int64(GET_TD_MICROSECONDS(self)))
	return PyNumber_Add(ts, x1, x2)
}

func checked_divmod(ts *ThreadState, a, b Value) Value {
	result := PyNumber_Divmod(ts, a, b)
	if !result.IsNULL() {
		if !PyTuple_Check(result) {
			PyErr_Format(ts, PyExc_TypeError,
				"divmod() returned non-tuple (type %.200s)",
				Py_TYPE(result).TpName)
			return NULL
		}
		if len(asTuple(result).ObItem) != 2 {
			PyErr_Format(ts, PyExc_TypeError,
				"divmod() returned a tuple of size %zd",
				len(asTuple(result).ObItem))
			return NULL
		}
	}
	return result
}

/* Convert a number of us (as a Python int) to a timedelta.
 */
func microseconds_to_delta_ex(ts *ThreadState, pyus Value, typ *TypeObject) Value {
	st := datetime_get_state(ts)

	tuple := checked_divmod(ts, pyus, st.us_per_second)
	if tuple.IsNULL() {
		return NULL
	}

	num := PyTuple_GET_ITEM(asTuple(tuple), 1) /* us */
	us := PyLong_AsInt(ts, num)
	if us == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	if !(0 <= us && us < 1000000) {
		goto BadDivmod
	}

	num = PyTuple_GET_ITEM(asTuple(tuple), 0) /* leftover seconds */

	tuple = checked_divmod(ts, num, st.seconds_per_day)
	if tuple.IsNULL() {
		return NULL
	}

	{
		num = PyTuple_GET_ITEM(asTuple(tuple), 1) /* seconds */
		s := PyLong_AsInt(ts, num)
		if s == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		if !(0 <= s && s < 24*3600) {
			goto BadDivmod
		}

		num = PyTuple_GET_ITEM(asTuple(tuple), 0) /* leftover days */
		d := PyLong_AsInt(ts, num)
		if d == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		return new_delta_ex(ts, d, s, us, false, typ)
	}

BadDivmod:
	PyErr_SetString(ts, PyExc_TypeError,
		"divmod() returned a value out of range")
	return NULL
}

func microseconds_to_delta(ts *ThreadState, pymicros Value) Value {
	return microseconds_to_delta_ex(ts, pymicros, &PyDateTime_DeltaType)
}

func multiply_int_timedelta(ts *ThreadState, intobj, delta Value) Value {
	pyus_in := delta_to_microseconds(ts, delta)
	if pyus_in.IsNULL() {
		return NULL
	}

	pyus_out := PyNumber_Multiply(ts, intobj, pyus_in)
	if pyus_out.IsNULL() {
		return NULL
	}

	return microseconds_to_delta(ts, pyus_out)
}

func get_float_as_integer_ratio(ts *ThreadState, floatobj Value) Value {
	ratio := PyObject_CallMethodNoArgs(ts, floatobj, PyUnicode_InternFromString(ts, "as_integer_ratio").value())
	if ratio.IsNULL() {
		return NULL
	}
	if !PyTuple_Check(ratio) {
		PyErr_Format(ts, PyExc_TypeError,
			"unexpected return type from as_integer_ratio(): "+
				"expected tuple, not '%.200s'",
			Py_TYPE(ratio).TpName)
		return NULL
	}
	if PyTuple_Size(ts, ratio) != 2 {
		PyErr_SetString(ts, PyExc_ValueError,
			"as_integer_ratio() must return a 2-tuple")
		return NULL
	}
	return ratio
}

/* op is 0 for multiplication, 1 for division */
func multiply_truedivide_timedelta_float(ts *ThreadState, delta, floatobj Value, op int) Value {
	pyus_in := delta_to_microseconds(ts, delta)
	if pyus_in.IsNULL() {
		return NULL
	}
	ratio := get_float_as_integer_ratio(ts, floatobj)
	if ratio.IsNULL() {
		return NULL
	}
	temp := PyNumber_Multiply(ts, pyus_in, PyTuple_GET_ITEM(asTuple(ratio), op))
	if temp.IsNULL() {
		return NULL
	}
	pyus_out := divide_nearest(ts, temp, PyTuple_GET_ITEM(asTuple(ratio), 1-op))
	if pyus_out.IsNULL() {
		return NULL
	}
	return microseconds_to_delta(ts, pyus_out)
}

func divide_timedelta_int(ts *ThreadState, delta, intobj Value) Value {
	pyus_in := delta_to_microseconds(ts, delta)
	if pyus_in.IsNULL() {
		return NULL
	}

	pyus_out := PyNumber_FloorDivide(ts, pyus_in, intobj)
	if pyus_out.IsNULL() {
		return NULL
	}

	return microseconds_to_delta(ts, pyus_out)
}

func divide_timedelta_timedelta(ts *ThreadState, left, right Value) Value {
	pyus_left := delta_to_microseconds(ts, left)
	if pyus_left.IsNULL() {
		return NULL
	}

	pyus_right := delta_to_microseconds(ts, right)
	if pyus_right.IsNULL() {
		return NULL
	}

	return PyNumber_FloorDivide(ts, pyus_left, pyus_right)
}

func truedivide_timedelta_timedelta(ts *ThreadState, left, right Value) Value {
	pyus_left := delta_to_microseconds(ts, left)
	if pyus_left.IsNULL() {
		return NULL
	}

	pyus_right := delta_to_microseconds(ts, right)
	if pyus_right.IsNULL() {
		return NULL
	}

	return PyNumber_TrueDivide(ts, pyus_left, pyus_right)
}

func truedivide_timedelta_int(ts *ThreadState, delta, i Value) Value {
	pyus_in := delta_to_microseconds(ts, delta)
	if pyus_in.IsNULL() {
		return NULL
	}
	pyus_out := divide_nearest(ts, pyus_in, i)
	if pyus_out.IsNULL() {
		return NULL
	}
	return microseconds_to_delta(ts, pyus_out)
}

func delta_add(ts *ThreadState, left, right Value) Value {
	if PyDelta_Check(left) && PyDelta_Check(right) {
		/* delta + delta */
		/* The C-level additions can't overflow because of the
		 * invariant bounds.
		 */
		days := GET_TD_DAYS(left) + GET_TD_DAYS(right)
		seconds := GET_TD_SECONDS(left) + GET_TD_SECONDS(right)
		microseconds := GET_TD_MICROSECONDS(left) +
			GET_TD_MICROSECONDS(right)
		return new_delta(ts, days, seconds, microseconds, true)
	}

	return Py_NotImplemented
}

func delta_negative(ts *ThreadState, self Value) Value {
	return new_delta(ts, -GET_TD_DAYS(self),
		-GET_TD_SECONDS(self),
		-GET_TD_MICROSECONDS(self),
		true)
}

func delta_positive(ts *ThreadState, self Value) Value {
	/* Could optimize this (by returning self) if this isn't a
	 * subclass -- but who uses unary + ?  Approximately nobody.
	 */
	return new_delta(ts, GET_TD_DAYS(self),
		GET_TD_SECONDS(self),
		GET_TD_MICROSECONDS(self),
		false)
}

func delta_abs(ts *ThreadState, self Value) Value {
	if GET_TD_DAYS(self) < 0 {
		return delta_negative(ts, self)
	}
	return delta_positive(ts, self)
}

func delta_subtract(ts *ThreadState, left, right Value) Value {
	if PyDelta_Check(left) && PyDelta_Check(right) {
		/* delta - delta */
		/* The C-level additions can't overflow because of the
		 * invariant bounds.
		 */
		days := GET_TD_DAYS(left) - GET_TD_DAYS(right)
		seconds := GET_TD_SECONDS(left) - GET_TD_SECONDS(right)
		microseconds := GET_TD_MICROSECONDS(left) -
			GET_TD_MICROSECONDS(right)
		return new_delta(ts, days, seconds, microseconds, true)
	}

	return Py_NotImplemented
}

func delta_cmp(self, other Value) int {
	diff := GET_TD_DAYS(self) - GET_TD_DAYS(other)
	if diff == 0 {
		diff = GET_TD_SECONDS(self) - GET_TD_SECONDS(other)
		if diff == 0 {
			diff = GET_TD_MICROSECONDS(self) -
				GET_TD_MICROSECONDS(other)
		}
	}
	return diff
}

func delta_richcompare(ts *ThreadState, self, other Value, op int) Value {
	if PyDelta_Check(other) {
		diff := delta_cmp(self, other)
		return diff_to_bool(diff, op)
	}
	return Py_NotImplemented
}

func delta_hash(ts *ThreadState, op Value) Py_hash_t {
	self := PyDelta_CAST(op)
	hash := atomic.LoadInt64(&self.hashcode)
	if hash == -1 {
		temp := delta_getstate(self)
		hash = PyObject_Hash(ts, temp)
		atomic.StoreInt64(&self.hashcode, hash)
	}
	return hash
}

func delta_multiply(ts *ThreadState, left, right Value) Value {
	result := Py_NotImplemented

	if PyDelta_Check(left) {
		/* delta * ??? */
		if PyLong_Check(right) {
			result = multiply_int_timedelta(ts, right, left)
		} else if PyFloat_Check(right) {
			result = multiply_truedivide_timedelta_float(ts, left, right, 0)
		}
	} else if PyLong_Check(left) {
		result = multiply_int_timedelta(ts, left, right)
	} else if PyFloat_Check(left) {
		result = multiply_truedivide_timedelta_float(ts, right, left, 0)
	}

	return result
}

func delta_divide(ts *ThreadState, left, right Value) Value {
	result := Py_NotImplemented

	if PyDelta_Check(left) {
		/* delta * ??? */
		if PyLong_Check(right) {
			result = divide_timedelta_int(ts, left, right)
		} else if PyDelta_Check(right) {
			result = divide_timedelta_timedelta(ts, left, right)
		}
	}

	return result
}

func delta_truedivide(ts *ThreadState, left, right Value) Value {
	result := Py_NotImplemented

	if PyDelta_Check(left) {
		if PyDelta_Check(right) {
			result = truedivide_timedelta_timedelta(ts, left, right)
		} else if PyFloat_Check(right) {
			result = multiply_truedivide_timedelta_float(ts, left, right, 1)
		} else if PyLong_Check(right) {
			result = truedivide_timedelta_int(ts, left, right)
		}
	}

	return result
}

func delta_remainder(ts *ThreadState, left, right Value) Value {
	if !PyDelta_Check(left) || !PyDelta_Check(right) {
		return Py_NotImplemented
	}

	pyus_left := delta_to_microseconds(ts, left)
	if pyus_left.IsNULL() {
		return NULL
	}

	pyus_right := delta_to_microseconds(ts, right)
	if pyus_right.IsNULL() {
		return NULL
	}

	pyus_remainder := PyNumber_Remainder(ts, pyus_left, pyus_right)
	if pyus_remainder.IsNULL() {
		return NULL
	}

	return microseconds_to_delta(ts, pyus_remainder)
}

func delta_divmod(ts *ThreadState, left, right Value) Value {
	if !PyDelta_Check(left) || !PyDelta_Check(right) {
		return Py_NotImplemented
	}

	pyus_left := delta_to_microseconds(ts, left)
	if pyus_left.IsNULL() {
		return NULL
	}

	pyus_right := delta_to_microseconds(ts, right)
	if pyus_right.IsNULL() {
		return NULL
	}

	divmod := checked_divmod(ts, pyus_left, pyus_right)
	if divmod.IsNULL() {
		return NULL
	}

	delta := microseconds_to_delta(ts, PyTuple_GET_ITEM(asTuple(divmod), 1))
	if delta.IsNULL() {
		return NULL
	}
	return PyTuple_Pack(PyTuple_GET_ITEM(asTuple(divmod), 0), delta)
}

/* Fold in the value of the tag ("seconds", "weeks", etc) component of a
 * timedelta constructor.  sofar is the # of microseconds accounted for
 * so far, and there are factor microseconds per current unit, the number
 * of which is given by num.  num * factor is added to sofar in a
 * numerically careful way, and that's the result.  Any fractional
 * microseconds left over (this can happen if num is a float type) are
 * added into *leftover.
 * Note that there are many ways this can give an error (NULL) return.
 */
func accum(ts *ThreadState, tag string, sofar, num, factor Value, leftover *float64) Value {
	if PyLong_Check(num) {
		prod := PyNumber_Multiply(ts, num, factor)
		if prod.IsNULL() {
			return NULL
		}
		return PyNumber_Add(ts, sofar, prod)
	}

	if PyFloat_Check(num) {
		/* The Plan:  decompose num into an integer part and a
		 * fractional part, num = intpart + fracpart.
		 * Then num * factor ==
		 *      intpart * factor + fracpart * factor
		 * and the LHS can be computed exactly in long arithmetic.
		 * The RHS is again broken into an int part and frac part.
		 * and the frac part is added into *leftover.
		 */
		dnum := PyFloat_AsDouble(ts, num)
		if dnum == -1.0 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		intpart, fracpart := math.Modf(dnum)
		x := PyLong_FromDouble(ts, intpart)
		if x.IsNULL() {
			return NULL
		}

		prod := PyNumber_Multiply(ts, x, factor)
		if prod.IsNULL() {
			return NULL
		}

		sum := PyNumber_Add(ts, sofar, prod)
		if sum.IsNULL() {
			return NULL
		}

		if fracpart == 0.0 {
			return sum
		}
		/* So far we've lost no information.  Dealing with the
		 * fractional part requires float arithmetic, and may
		 * lose a little info.
		 */
		dnum = PyLong_AsDouble(ts, factor)

		// orochi: the conversion keeps Go from fusing the product with the
		// subtraction in Modf, which arm64 does.
		dnum = float64(dnum * fracpart)
		intpart, fracpart = math.Modf(dnum)
		x = PyLong_FromDouble(ts, intpart)
		if x.IsNULL() {
			return NULL
		}

		y := PyNumber_Add(ts, sum, x)
		*leftover += fracpart
		return y
	}

	PyErr_Format(ts, PyExc_TypeError,
		"unsupported type for timedelta %s component: %s",
		tag, Py_TYPE(num).TpName)
	return NULL
}

/*[clinic input]
@classmethod
datetime.timedelta.__new__ as delta_new

    days: object(c_default="NULL") = 0
    seconds: object(c_default="NULL") = 0
    microseconds: object(c_default="NULL") = 0
    milliseconds: object(c_default="NULL") = 0
    minutes: object(c_default="NULL") = 0
    hours: object(c_default="NULL") = 0
    weeks: object(c_default="NULL") = 0

Difference between two datetime values.

All arguments are optional and default to 0.
Arguments may be integers or floats, and may be positive or negative.
[clinic start generated code]*/

const delta_new__doc__ = "timedelta(days=0, seconds=0, microseconds=0, milliseconds=0, minutes=0,\n" +
	"          hours=0, weeks=0)\n" +
	"--\n" +
	"\n" +
	"Difference between two datetime values.\n" +
	"\n" +
	"All arguments are optional and default to 0.\n" +
	"Arguments may be integers or floats, and may be positive or negative."

// delta_new_parser is the parser of timedelta.__new__'s arguments that
// Argument Clinic generates.
var delta_new_parser = _PyArg_Parser{
	keywords: []string{"days", "seconds", "microseconds", "milliseconds", "minutes", "hours", "weeks"},
	fname:    "timedelta",
}

func delta_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kw *DictObject) Value {
	st := datetime_get_state(ts)

	/* Argument objects. */
	var argsbuf [7]Value
	var day, second, us, ms, minute, hour, week Value

	var x Value /* running sum of microseconds */
	var y Value /* temp sum of microseconds */
	leftover_us := 0.0

	fastargs := _PyArg_UnpackKeywords(ts, args.ObItem, len(args.ObItem), kw, nil, &delta_new_parser,
		/*minpos*/ 0 /*maxpos*/, 7 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if fastargs == nil {
		return NULL
	}
	fastargs = dt_args(fastargs, argsbuf[:])
	day = fastargs[0]
	second = fastargs[1]
	us = fastargs[2]
	ms = fastargs[3]
	minute = fastargs[4]
	hour = fastargs[5]
	week = fastargs[6]

	x = PyLong_FromLong(0)

	if !us.IsNULL() {
		y = accum(ts, "microseconds", x, us, _PyLong_GetOne(), &leftover_us)
		x = y
		if x.IsNULL() {
			return NULL
		}
	}
	if !ms.IsNULL() {
		y = accum(ts, "milliseconds", x, ms, st.us_per_ms, &leftover_us)
		x = y
		if x.IsNULL() {
			return NULL
		}
	}
	if !second.IsNULL() {
		y = accum(ts, "seconds", x, second, st.us_per_second, &leftover_us)
		x = y
		if x.IsNULL() {
			return NULL
		}
	}
	if !minute.IsNULL() {
		y = accum(ts, "minutes", x, minute, st.us_per_minute, &leftover_us)
		x = y
		if x.IsNULL() {
			return NULL
		}
	}
	if !hour.IsNULL() {
		y = accum(ts, "hours", x, hour, st.us_per_hour, &leftover_us)
		x = y
		if x.IsNULL() {
			return NULL
		}
	}
	if !day.IsNULL() {
		y = accum(ts, "days", x, day, st.us_per_day, &leftover_us)
		x = y
		if x.IsNULL() {
			return NULL
		}
	}
	if !week.IsNULL() {
		y = accum(ts, "weeks", x, week, st.us_per_week, &leftover_us)
		x = y
		if x.IsNULL() {
			return NULL
		}
	}
	if leftover_us != 0 {
		/* Round to nearest whole # of us, and add into x. */
		whole_us := math.Round(leftover_us)

		if math.Abs(whole_us-leftover_us) == 0.5 {
			/* We're exactly halfway between two integers.  In order
			 * to do round-half-to-even, we must determine whether x
			 * is odd. Note that x is odd when it's last bit is 1. The
			 * code below uses bitwise and operation to check the last
			 * bit. */
			temp := PyNumber_And(ts, x, _PyLong_GetOne()) /* temp <- x & 1 */
			if temp.IsNULL() {
				return NULL
			}
			x_is_odd := PyObject_IsTrue(ts, temp)
			if x_is_odd == -1 {
				return NULL
			}
			whole_us = 2.0*math.Round((leftover_us+float64(x_is_odd))*0.5) - float64(x_is_odd)
		}

		temp := PyLong_FromLong(int64(whole_us))
		y = PyNumber_Add(ts, x, temp)
		x = y
		if x.IsNULL() {
			return NULL
		}
	}

	return microseconds_to_delta_ex(ts, x, typ)
}

func delta_bool(ts *ThreadState, self Value) int {
	return boolToInt(GET_TD_DAYS(self) != 0 ||
		GET_TD_SECONDS(self) != 0 ||
		GET_TD_MICROSECONDS(self) != 0)
}

func delta_repr(ts *ThreadState, self Value) Value {
	args := PyUnicode_FromString("")

	sep := ""

	if GET_TD_DAYS(self) != 0 {
		args = PyUnicode_FromFormat(ts, "days=%d", GET_TD_DAYS(self))
		if args.IsNULL() {
			return NULL
		}
		sep = ", "
	}

	if GET_TD_SECONDS(self) != 0 {
		args = PyUnicode_FromFormat(ts, "%U%sseconds=%d", args, sep,
			GET_TD_SECONDS(self))
		if args.IsNULL() {
			return NULL
		}
		sep = ", "
	}

	if GET_TD_MICROSECONDS(self) != 0 {
		args = PyUnicode_FromFormat(ts, "%U%smicroseconds=%d", args, sep,
			GET_TD_MICROSECONDS(self))
		if args.IsNULL() {
			return NULL
		}
	}

	if PyUnicode_GET_LENGTH(asStr(args)) == 0 {
		args = PyUnicode_FromString("0")
	}

	return PyUnicode_FromFormat(ts, "%s(%S)", Py_TYPE(self).TpName, args)
}

func delta_str(ts *ThreadState, self Value) Value {
	us := GET_TD_MICROSECONDS(self)
	seconds := GET_TD_SECONDS(self)
	minutes := divmod(seconds, 60, &seconds)
	hours := divmod(minutes, 60, &minutes)
	days := GET_TD_DAYS(self)

	if days != 0 {
		plural := "s"
		if days == 1 || days == -1 {
			plural = ""
		}
		if us != 0 {
			return PyUnicode_FromString(fmt.Sprintf("%d day%s, %d:%02d:%02d.%06d",
				days, plural, hours, minutes, seconds, us))
		}
		return PyUnicode_FromString(fmt.Sprintf("%d day%s, %d:%02d:%02d",
			days, plural, hours, minutes, seconds))
	}
	if us != 0 {
		return PyUnicode_FromString(fmt.Sprintf("%d:%02d:%02d.%06d",
			hours, minutes, seconds, us))
	}
	return PyUnicode_FromString(fmt.Sprintf("%d:%02d:%02d",
		hours, minutes, seconds))
}

/* Pickle support, a simple use of __reduce__. */

/* __getstate__ isn't exposed */
func delta_getstate(self *PyDateTime_Delta) Value {
	return PyTuple_Pack(MakeInt(int64(self.days)),
		MakeInt(int64(self.seconds)),
		MakeInt(int64(self.microseconds)))
}

func delta_total_seconds(ts *ThreadState, op Value) Value {
	total_microseconds := delta_to_microseconds(ts, op)
	if total_microseconds.IsNULL() {
		return NULL
	}

	return PyNumber_TrueDivide(ts, total_microseconds, datetime_get_state(ts).us_per_second)
}

func delta_reduce(ts *ThreadState, op Value) Value {
	self := PyDelta_CAST(op)
	return PyTuple_Pack(typeValue(Py_TYPE(op)), delta_getstate(self))
}

func delta_member(get func(*PyDateTime_Delta) int, name, doc string) PyMemberDef {
	return PyMemberDef{
		Name: name,
		Get: func(ts *ThreadState, obj Value) Value {
			return PyLong_FromLong(int64(get(PyDelta_CAST(obj))))
		},
		ReadOnly: true,
		Doc:      doc,
	}
}

var delta_members = []PyMemberDef{
	delta_member(func(d *PyDateTime_Delta) int { return d.days }, "days", "Number of days."),
	delta_member(func(d *PyDateTime_Delta) int { return d.seconds }, "seconds",
		"Number of seconds (>= 0 and less than 1 day)."),
	delta_member(func(d *PyDateTime_Delta) int { return d.microseconds }, "microseconds",
		"Number of microseconds (>= 0 and less than 1 second)."),
}

var delta_methods = []PyMethodDef{
	{MlName: "total_seconds", MlMeth: delta_total_seconds, MlFlags: METH_NOARGS,
		MlDoc: "Total seconds in the duration."},

	{MlName: "__reduce__", MlMeth: delta_reduce, MlFlags: METH_NOARGS,
		MlDoc: "__reduce__() -> (cls, state)"},
}

var delta_as_number = PyNumberMethods{
	NbAdd:         delta_add,
	NbSubtract:    delta_subtract,
	NbMultiply:    delta_multiply,
	NbRemainder:   delta_remainder,
	NbDivmod:      delta_divmod,
	NbNegative:    delta_negative,
	NbPositive:    delta_positive,
	NbAbsolute:    delta_abs,
	NbBool:        delta_bool,
	NbFloorDivide: delta_divide,
	NbTrueDivide:  delta_truedivide,
}

var PyDateTime_DeltaType TypeObject

var zero_delta PyDateTime_Delta

func look_up_delta(days, seconds, microseconds int, typ *TypeObject) (Value, bool) {
	if days == 0 && seconds == 0 && microseconds == 0 &&
		typ == Py_TYPE(valueOf(&zero_delta)) {
		return valueOf(&zero_delta), true
	}
	return NULL, false
}

/*
 * PyDateTime_Date implementation.
 */

/* Accessor properties. */

func date_year(ts *ThreadState, op Value, closure any) Value {
	return PyLong_FromLong(int64(GET_YEAR(op)))
}

func date_month(ts *ThreadState, op Value, closure any) Value {
	return PyLong_FromLong(int64(GET_MONTH(op)))
}

func date_day(ts *ThreadState, op Value, closure any) Value {
	return PyLong_FromLong(int64(GET_DAY(op)))
}

var date_getset = []PyGetSetDef{
	{Name: "year", Get: date_year},
	{Name: "month", Get: date_month},
	{Name: "day", Get: date_day},
}

/* Constructors. */

func date_from_pickle(ts *ThreadState, typ *TypeObject, state Value) Value {
	me := PyType_GenericAlloc(ts, typ, 0)
	if !me.IsNULL() {
		pdata := PyBytes_AS_STRING(state)
		d := PyDate_CAST(me)
		copy(d.data[:], pdata)
		d.hashcode = -1
	}
	return me
}

const _PyDateTime_DATE_DATASIZE = 4

func date_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kw *DictObject) Value {
	var year, month, day int

	/* Check for invocation from pickle with __getstate__ state */
	if len(args.ObItem) == 1 {
		state := PyTuple_GET_ITEM(args, 0)
		if PyBytes_Check(state) {
			if PyBytes_GET_SIZE(state) == _PyDateTime_DATE_DATASIZE &&
				MONTH_IS_SANE(int(PyBytes_AS_STRING(state)[2])) {
				return date_from_pickle(ts, typ, state)
			}
		} else if PyUnicode_Check(state) {
			if PyUnicode_GET_LENGTH(asStr(state)) == _PyDateTime_DATE_DATASIZE &&
				MONTH_IS_SANE(int(PyUnicode_READ_CHAR(asStr(state), 2))) {
				state = PyUnicode_AsLatin1String(ts, state)
				if state.IsNULL() {
					if PyErr_ExceptionMatches(ts, PyExc_UnicodeEncodeError) {
						/* More informative error message. */
						PyErr_SetString(ts, PyExc_ValueError,
							"Failed to encode latin1 string when unpickling "+
								"a date object. "+
								"pickle.load(data, encoding='latin1') is assumed.")
					}
					return NULL
				}
				return date_from_pickle(ts, typ, state)
			}
		}
	}

	var argsbuf [3]Value
	fastargs := _PyArg_UnpackKeywords(ts, args.ObItem, len(args.ObItem), kw, nil, &datetime_date_parser,
		/*minpos*/ 3 /*maxpos*/, 3 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if fastargs == nil {
		return NULL
	}
	year = PyLong_AsInt(ts, fastargs[0])
	if year == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	month = PyLong_AsInt(ts, fastargs[1])
	if month == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	day = PyLong_AsInt(ts, fastargs[2])
	if day == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return new_date_ex(ts, year, month, day, typ)
}

// datetime_date_parser is the parser of date.__new__'s arguments that
// Argument Clinic generates (datetime.date.__new__).
var datetime_date_parser = _PyArg_Parser{
	keywords: []string{"year", "month", "day"},
	fname:    "date",
}

func date_fromtimestamp(ts *ThreadState, cls, obj Value) Value {
	var tm tm
	var t time_t

	if _PyTime_ObjectToTime_t(ts, obj, &t, _PyTime_ROUND_FLOOR) == -1 {
		return NULL
	}

	if _PyTime_localtime(ts, t, &tm) != 0 {
		return NULL
	}

	return new_date_subclass_ex(ts, tm.tm_year+1900,
		tm.tm_mon+1,
		tm.tm_mday,
		cls)
}

/*[clinic input]
@classmethod
datetime.date.today

Current date or datetime.

Equivalent to fromtimestamp(time.time()).
[clinic start generated code]*/

const datetime_date_today__doc__ = "today($type, /)\n" +
	"--\n" +
	"\n" +
	"Current date or datetime.\n" +
	"\n" +
	"Equivalent to fromtimestamp(time.time())."

// datetime_date_today_impl is date.today()'s implementation
// (datetime_date_today_impl).
func datetime_date_today_impl(ts *ThreadState, typ Value) Value {
	/* Use C implementation to boost performance for date type */
	if asType(typ) == &PyDateTime_DateType {
		var tm tm
		t := time_t(gtime.Now().Unix())

		if _PyTime_localtime(ts, t, &tm) != 0 {
			return NULL
		}

		return new_date_ex(ts, tm.tm_year+1900,
			tm.tm_mon+1,
			tm.tm_mday,
			asType(typ))
	}

	time := dt_time_time(ts)
	if time.IsNULL() {
		return NULL
	}

	/* Note well: since today() is a class method, it may not call
	 * date.fromtimestamp, e.g., it may call datetime.fromtimestamp.
	 */
	return dt_method(ts, typ, "fromtimestamp", time)
}

const datetime_date_fromtimestamp__doc__ = "fromtimestamp($type, timestamp, /)\n" +
	"--\n" +
	"\n" +
	"Create a date from a POSIX timestamp.\n" +
	"\n" +
	"The timestamp is a number, e.g. created via time.time(), that is\n" +
	"interpreted as local time."

func datetime_date_fromtimestamp(ts *ThreadState, typ, timestamp Value) Value {
	return date_fromtimestamp(ts, typ, timestamp)
}

/* bpo-36025: This is a wrapper for API compatibility with the public C API,
 * which expects a function that takes an *args tuple, whereas the argument
 * clinic generates code that takes METH_O.
 */
func datetime_date_fromtimestamp_capi(ts *ThreadState, cls Value, args *TupleObject) Value {
	var timestamp Value

	if PyArg_UnpackTuple(ts, args, "fromtimestamp", 1, 1, &timestamp) {
		return date_fromtimestamp(ts, cls, timestamp)
	}

	return NULL
}

/*[clinic input]
@classmethod
datetime.date.fromordinal

    ordinal: int
    /

Construct a date from a proleptic Gregorian ordinal.

January 1 of year 1 is day 1.  Only the year, month and day are
non-zero in the result.
[clinic start generated code]*/

const datetime_date_fromordinal__doc__ = "fromordinal($type, ordinal, /)\n" +
	"--\n" +
	"\n" +
	"Construct a date from a proleptic Gregorian ordinal.\n" +
	"\n" +
	"January 1 of year 1 is day 1.  Only the year, month and day are\n" +
	"non-zero in the result."

// datetime_date_fromordinal is the parsing of date.fromordinal's argument
// that Argument Clinic generates.
func datetime_date_fromordinal(ts *ThreadState, typ Value, arg Value) Value {
	return_value := NULL
	ordinal := PyLong_AsInt(ts, arg)
	if ordinal == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = datetime_date_fromordinal_impl(ts, typ, ordinal)

exit:
	return return_value
}

// datetime_date_fromordinal_impl is date.fromordinal's implementation.
func datetime_date_fromordinal_impl(ts *ThreadState, typ Value, ordinal int) Value {
	var year, month, day int

	if ordinal < 1 {
		PyErr_SetString(ts, PyExc_ValueError, "ordinal must be >= 1")
		return NULL
	}
	ord_to_ymd(ordinal, &year, &month, &day)
	return new_date_subclass_ex(ts, year, month, day, typ)
}

/* Return the new date from a string as generated by date.isoformat() */
/*[clinic input]
@classmethod
datetime.date.fromisoformat

    string: unicode
    /

Construct a date from a string in ISO 8601 format.
[clinic start generated code]*/

const datetime_date_fromisoformat__doc__ = "fromisoformat($type, string, /)\n" +
	"--\n" +
	"\n" +
	"Construct a date from a string in ISO 8601 format."

func date_fromisoformat(ts *ThreadState, cls, dtstr Value) Value {
	if !PyUnicode_Check(dtstr) {
		_PyArg_BadArgument(ts, "fromisoformat", "argument", "str", dtstr)
		return NULL
	}

	dt_ptr, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(dtstr))
	if !ok {
		goto invalid_string_error
	}

	{
		year, month, day := 0, 0, 0
		length := len(dt_ptr)

		var rv int
		if length == 7 || length == 8 || length == 10 {
			rv = parse_isoformat_date(dt_ptr, length, &year, &month, &day)
		} else {
			rv = -1
		}

		if rv < 0 {
			goto invalid_string_error
		}

		return new_date_subclass_ex(ts, year, month, day, cls)
	}

invalid_string_error:
	PyErr_Format(ts, PyExc_ValueError, "Invalid isoformat string: %R", dtstr)
	return NULL
}

/*[clinic input]
@classmethod
datetime.date.fromisocalendar

    /
    year: int
    week: int
    day: int

Construct a date from the ISO year, week number and weekday.

This is the inverse of the date.isocalendar() function.
[clinic start generated code]*/

const datetime_date_fromisocalendar__doc__ = "fromisocalendar($type, /, year, week, day)\n" +
	"--\n" +
	"\n" +
	"Construct a date from the ISO year, week number and weekday.\n" +
	"\n" +
	"This is the inverse of the date.isocalendar() function."

// datetime_date_fromisocalendar_parser is the parser of
// date.fromisocalendar's arguments that Argument Clinic generates.
var datetime_date_fromisocalendar_parser = _PyArg_Parser{
	keywords: []string{"year", "week", "day"},
	fname:    "fromisocalendar",
}

// datetime_date_fromisocalendar is the parsing of date.fromisocalendar's
// arguments that Argument Clinic generates.
func datetime_date_fromisocalendar(ts *ThreadState, typ Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [3]Value
	var year, week, day int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &datetime_date_fromisocalendar_parser,
		/*minpos*/ 3 /*maxpos*/, 3 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	year = PyLong_AsInt(ts, args[0])
	if year == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	week = PyLong_AsInt(ts, args[1])
	if week == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	day = PyLong_AsInt(ts, args[2])
	if day == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = datetime_date_fromisocalendar_impl(ts, typ, year, week, day)

exit:
	return return_value
}

// datetime_date_fromisocalendar_impl is date.fromisocalendar's
// implementation.
func datetime_date_fromisocalendar_impl(ts *ThreadState, typ Value, year, week, day int) Value {
	var month int
	rv := iso_to_ymd(year, week, day, &year, &month, &day)

	if rv == -4 {
		PyErr_Format(ts, PyExc_ValueError,
			"year must be in %d..%d, not %d", MINYEAR, MAXYEAR, year)
		return NULL
	}

	if rv == -2 {
		PyErr_Format(ts, PyExc_ValueError, "Invalid week: %d", week)
		return NULL
	}

	if rv == -3 {
		PyErr_Format(ts, PyExc_ValueError, "Invalid weekday: %d (range is [1, 7])",
			day)
		return NULL
	}

	return new_date_subclass_ex(ts, year, month, day, typ)
}

/*[clinic input]
@permit_long_summary
@classmethod
datetime.date.strptime

    string: unicode
    format: unicode
    /

Parse string according to the given date format (like time.strptime()).

For a list of supported format codes, see the documentation:
    https://docs.python.org/3/library/datetime.html#format-codes
[clinic start generated code]*/

const datetime_date_strptime__doc__ = "strptime($type, string, format, /)\n" +
	"--\n" +
	"\n" +
	"Parse string according to the given date format (like time.strptime()).\n" +
	"\n" +
	"For a list of supported format codes, see the documentation:\n" +
	"    https://docs.python.org/3/library/datetime.html#format-codes"

// datetime_date_strptime is the parsing of date.strptime's arguments that
// Argument Clinic generates.
func datetime_date_strptime(ts *ThreadState, typ Value, args []Value) Value {
	return_value := NULL
	var str, format Value

	if !_PyArg_CheckPositional(ts, "strptime", len(args), 2, 2) {
		goto exit
	}
	if !PyUnicode_Check(args[0]) {
		_PyArg_BadArgument(ts, "strptime", "argument 1", "str", args[0])
		goto exit
	}
	str = args[0]
	if !PyUnicode_Check(args[1]) {
		_PyArg_BadArgument(ts, "strptime", "argument 2", "str", args[1])
		goto exit
	}
	format = args[1]
	return_value = datetime_date_strptime_impl(ts, typ, str, format)

exit:
	return return_value
}

// datetime_date_strptime_impl is date.strptime's implementation.
func datetime_date_strptime_impl(ts *ThreadState, typ, str, format Value) Value {
	module := PyImport_Import(ts, PyUnicode_InternFromString(ts, "_strptime").value())
	if module.IsNULL() {
		return NULL
	}
	return PyObject_CallMethodObjArgs(ts, module,
		PyUnicode_InternFromString(ts, "_strptime_datetime_date").value(), typ,
		str, format)
}

/*
 * Date arithmetic.
 */

/* date + timedelta -> date.  If arg negate is true, subtract the timedelta
 * instead.
 */
func add_date_timedelta(ts *ThreadState, date, delta Value, negate bool) Value {
	year := GET_YEAR(date)
	month := GET_MONTH(date)
	deltadays := GET_TD_DAYS(delta)
	/* C-level overflow is impossible because |deltadays| < 1e9. */
	day := GET_DAY(date)
	if negate {
		day += -deltadays
	} else {
		day += deltadays
	}

	if normalize_date(ts, &year, &month, &day) >= 0 {
		return new_date_subclass_ex(ts, year, month, day, typeValue(Py_TYPE(date)))
	}
	return NULL
}

func date_add(ts *ThreadState, left, right Value) Value {
	if PyDateTime_Check(left) || PyDateTime_Check(right) {
		return Py_NotImplemented
	}

	if PyDate_Check(left) {
		/* date + ??? */
		if PyDelta_Check(right) {
			/* date + delta */
			return add_date_timedelta(ts, left, right, false)
		}
	} else {
		/* ??? + date
		 * 'right' must be one of us, or we wouldn't have been called
		 */
		if PyDelta_Check(left) {
			/* delta + date */
			return add_date_timedelta(ts, right, left, false)
		}
	}
	return Py_NotImplemented
}

func date_subtract(ts *ThreadState, left, right Value) Value {
	if PyDateTime_Check(left) || PyDateTime_Check(right) {
		return Py_NotImplemented
	}

	if PyDate_Check(left) {
		if PyDate_Check(right) {
			/* date - date */
			left_ord := ymd_to_ord(GET_YEAR(left),
				GET_MONTH(left),
				GET_DAY(left))
			right_ord := ymd_to_ord(GET_YEAR(right),
				GET_MONTH(right),
				GET_DAY(right))
			return new_delta(ts, left_ord-right_ord, 0, 0, false)
		}
		if PyDelta_Check(right) {
			/* date - delta */
			return add_date_timedelta(ts, left, right, true)
		}
	}
	return Py_NotImplemented
}

/* Various ways to turn a date into a string. */

func date_repr(ts *ThreadState, self Value) Value {
	return PyUnicode_FromString(fmt.Sprintf("%s(%d, %d, %d)",
		Py_TYPE(self).TpName,
		GET_YEAR(self), GET_MONTH(self), GET_DAY(self)))
}

func date_isoformat(ts *ThreadState, self Value) Value {
	return PyUnicode_FromString(fmt.Sprintf("%04d-%02d-%02d",
		GET_YEAR(self), GET_MONTH(self), GET_DAY(self)))
}

/* str() calls the appropriate isoformat() method. */
func date_str(ts *ThreadState, self Value) Value {
	return PyObject_CallMethodNoArgs(ts, self, PyUnicode_InternFromString(ts, "isoformat").value())
}

func date_ctime(ts *ThreadState, self Value) Value {
	return format_ctime(ts, self, 0, 0, 0)
}

/*[clinic input]
datetime.date.strftime

    format: unicode

Format using strftime().

Example: "%d/%m/%Y, %H:%M:%S".

For a list of supported format codes, see the documentation:
    https://docs.python.org/3/library/datetime.html#format-codes
[clinic start generated code]*/

const datetime_date_strftime__doc__ = "strftime($self, /, format)\n" +
	"--\n" +
	"\n" +
	"Format using strftime().\n" +
	"\n" +
	"Example: \"%d/%m/%Y, %H:%M:%S\".\n" +
	"\n" +
	"For a list of supported format codes, see the documentation:\n" +
	"    https://docs.python.org/3/library/datetime.html#format-codes"

// datetime_date_strftime_parser is the parser of date.strftime's argument
// that Argument Clinic generates.
var datetime_date_strftime_parser = _PyArg_Parser{
	keywords: []string{"format"},
	fname:    "strftime",
}

// datetime_date_strftime is the parsing of date.strftime's argument that
// Argument Clinic generates.
func datetime_date_strftime(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	var format Value

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &datetime_date_strftime_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if !PyUnicode_Check(args[0]) {
		_PyArg_BadArgument(ts, "strftime", "argument 'format'", "str", args[0])
		goto exit
	}
	format = args[0]
	return_value = datetime_date_strftime_impl(ts, self, format)

exit:
	return return_value
}

// datetime_date_strftime_impl is date.strftime's implementation.
func datetime_date_strftime_impl(ts *ThreadState, self, format Value) Value {
	/* This method can be inherited, and needs to call the
	 * timetuple() method appropriate to self's class.
	 */
	tuple := PyObject_CallMethodNoArgs(ts, self, PyUnicode_InternFromString(ts, "timetuple").value())
	if tuple.IsNULL() {
		return NULL
	}
	return wrap_strftime(ts, self, format, tuple, self)
}

/*[clinic input]
datetime.date.__format__

    format: unicode
    /

Formats self with strftime.
[clinic start generated code]*/

const datetime_date___format____doc__ = "__format__($self, format, /)\n" +
	"--\n" +
	"\n" +
	"Formats self with strftime."

// datetime_date___format__ is the parsing of date.__format__'s argument
// that Argument Clinic generates.
func datetime_date___format__(ts *ThreadState, self, arg Value) Value {
	return_value := NULL
	var format Value

	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, "__format__", "argument", "str", arg)
		goto exit
	}
	format = arg
	return_value = datetime_date___format___impl(ts, self, format)

exit:
	return return_value
}

// datetime_date___format___impl is date.__format__'s implementation.
func datetime_date___format___impl(ts *ThreadState, self, format Value) Value {
	/* if the format is zero length, return str(self) */
	if PyUnicode_GET_LENGTH(asStr(format)) == 0 {
		return PyObject_Str(ts, self)
	}

	return dt_method(ts, self, "strftime", format)
}

/* ISO methods. */

func date_isoweekday(ts *ThreadState, self Value) Value {
	dow := weekday(GET_YEAR(self), GET_MONTH(self), GET_DAY(self))

	return PyLong_FromLong(int64(dow + 1))
}

const iso_calendar_date__doc__ = "The result of date.isocalendar() or datetime.isocalendar()\n\n" +
	"This object may be accessed either as a tuple of\n" +
	"  ((year, week, weekday)\n" +
	"or via the object attributes as named in the above tuple."

func iso_calendar_date_repr(ts *ThreadState, self Value) Value {
	year := PyTuple_GetItem(ts, self, 0)
	if year.IsNULL() {
		return NULL
	}
	week := PyTuple_GetItem(ts, self, 1)
	if week.IsNULL() {
		return NULL
	}
	weekday := PyTuple_GetItem(ts, self, 2)
	if weekday.IsNULL() {
		return NULL
	}

	return PyUnicode_FromFormat(ts, "%.200s(year=%S, week=%S, weekday=%S)",
		Py_TYPE(self).TpName, year, week, weekday)
}

func iso_calendar_date_reduce(ts *ThreadState, self Value) Value {
	// Construct the tuple that this reduces to
	return PyTuple_Pack(typeValue(&PyTuple_Type), PyTuple_Pack(PyTuple_Pack(
		PyTuple_GET_ITEM(asTuple(self), 0),
		PyTuple_GET_ITEM(asTuple(self), 1),
		PyTuple_GET_ITEM(asTuple(self), 2))))
}

func iso_calendar_date_year(ts *ThreadState, self Value, closure any) Value {
	return PyTuple_GetItem(ts, self, 0)
}

func iso_calendar_date_week(ts *ThreadState, self Value, closure any) Value {
	return PyTuple_GetItem(ts, self, 1)
}

func iso_calendar_date_weekday(ts *ThreadState, self Value, closure any) Value {
	return PyTuple_GetItem(ts, self, 2)
}

var iso_calendar_date_getset = []PyGetSetDef{
	{Name: "year", Get: iso_calendar_date_year},
	{Name: "week", Get: iso_calendar_date_week},
	{Name: "weekday", Get: iso_calendar_date_weekday},
}

var iso_calendar_date_methods = []PyMethodDef{
	{MlName: "__reduce__", MlMeth: iso_calendar_date_reduce, MlFlags: METH_NOARGS,
		MlDoc: "__reduce__() -> (cls, state)"},
}

var iso_calendar_date_new_parser = _PyArg_Parser{
	keywords: []string{"year", "week", "weekday"},
	fname:    "IsoCalendarDate",
}

func iso_calendar_date_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	var year, week, weekday int
	var argsbuf [3]Value

	fastargs := _PyArg_UnpackKeywords(ts, args.ObItem, len(args.ObItem), kwargs, nil,
		&iso_calendar_date_new_parser, 3, 3, 0, false, argsbuf[:])
	if fastargs == nil {
		return NULL
	}
	year = PyLong_AsInt(ts, fastargs[0])
	if year == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	week = PyLong_AsInt(ts, fastargs[1])
	if week == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	weekday = PyLong_AsInt(ts, fastargs[2])
	if weekday == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return iso_calendar_date_new_impl(ts, typ, year, week, weekday)
}

func iso_calendar_date_new_impl(ts *ThreadState, typ *TypeObject, year, week, weekday int) Value {
	selfv := PyType_GenericAlloc(ts, typ, 3)
	if selfv.IsNULL() {
		return NULL
	}
	// orochi: tp_alloc's nitems is the length of the tuple.
	self := asTuple(selfv)
	self.obHash = -1
	self.ObItem = []Value{PyLong_FromLong(int64(year)), PyLong_FromLong(int64(week)),
		PyLong_FromLong(int64(weekday))}

	return selfv
}

func date_isocalendar(ts *ThreadState, self Value) Value {
	year := GET_YEAR(self)
	week1_monday := iso_week1_monday(year)
	today := ymd_to_ord(year, GET_MONTH(self), GET_DAY(self))
	var week, day int

	week = divmod(today-week1_monday, 7, &day)
	if week < 0 {
		year--
		week1_monday = iso_week1_monday(year)
		week = divmod(today-week1_monday, 7, &day)
	} else if week >= 52 && today >= iso_week1_monday(year+1) {
		year++
		week = 0
	}

	st := datetime_get_state(ts)
	return iso_calendar_date_new_impl(ts, st.isocalendar_date_type,
		year, week+1, day+1)
}

/* Miscellaneous methods. */

func date_richcompare(ts *ThreadState, self, other Value, op int) Value {
	/* Since DateTime is a subclass of Date, if the other object is
	 * a DateTime, it would compute an equality testing or an ordering
	 * based on the date part alone, and we don't want that.
	 * So return NotImplemented here in that case.
	 * If a subclass wants to change this, it's up to the subclass to do so.
	 * The behavior is the same as if Date and DateTime were independent
	 * classes.
	 */
	if PyDate_Check(other) && !PyDateTime_Check(other) {
		diff := bytes.Compare(PyDate_CAST(self).data[:], PyDate_CAST(other).data[:])
		return diff_to_bool(diff, op)
	}
	return Py_NotImplemented
}

func date_timetuple(ts *ThreadState, self Value) Value {
	return build_struct_time(ts, GET_YEAR(self),
		GET_MONTH(self),
		GET_DAY(self),
		0, 0, 0, -1)
}

const datetime_date_replace__doc__ = "replace($self, /, year=unchanged, month=unchanged, day=unchanged)\n" +
	"--\n" +
	"\n" +
	"Return date with new specified fields."

var datetime_date_replace_parser = _PyArg_Parser{
	keywords: []string{"year", "month", "day"},
	fname:    "replace",
}

func datetime_date_replace(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	var argsbuf [3]Value
	nargs := builtinNargs(args, kwnames)
	year := GET_YEAR(self)
	month := GET_MONTH(self)
	day := GET_DAY(self)

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &datetime_date_replace_parser,
		0, 3, 0, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	args = dt_args(args, argsbuf[:])
	if !args[0].IsNULL() {
		year = PyLong_AsInt(ts, args[0])
		if year == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
	}
	if !args[1].IsNULL() {
		month = PyLong_AsInt(ts, args[1])
		if month == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
	}
	if !args[2].IsNULL() {
		day = PyLong_AsInt(ts, args[2])
		if day == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
	}
	return new_date_subclass_ex(ts, year, month, day, typeValue(Py_TYPE(self)))
}

func generic_hash(data []byte) Py_hash_t {
	return Py_HashBuffer(&_Py_HashSecret, string(data))
}

func date_hash(ts *ThreadState, op Value) Py_hash_t {
	self := PyDate_CAST(op)
	hash := atomic.LoadInt64(&self.hashcode)
	if hash == -1 {
		hash = generic_hash(self.data[:_PyDateTime_DATE_DATASIZE])
		atomic.StoreInt64(&self.hashcode, hash)
	}

	return hash
}

func date_toordinal(ts *ThreadState, self Value) Value {
	return PyLong_FromLong(int64(ymd_to_ord(GET_YEAR(self), GET_MONTH(self),
		GET_DAY(self))))
}

func date_weekday(ts *ThreadState, self Value) Value {
	dow := weekday(GET_YEAR(self), GET_MONTH(self), GET_DAY(self))
	return PyLong_FromLong(int64(dow))
}

/* Pickle support, a simple use of __reduce__. */

/* __getstate__ isn't exposed */
func date_getstate(self *PyDateTime_Date) Value {
	field := PyBytes_FromStringAndSize(string(self.data[:_PyDateTime_DATE_DATASIZE]))
	return PyTuple_Pack(field)
}

func date_reduce(ts *ThreadState, op Value) Value {
	self := PyDate_CAST(op)
	return PyTuple_Pack(typeValue(Py_TYPE(op)), date_getstate(self))
}

var date_methods = []PyMethodDef{
	/* Class methods: */
	{MlName: "fromtimestamp", MlMeth: datetime_date_fromtimestamp, MlFlags: METH_O | METH_CLASS,
		MlDoc: datetime_date_fromtimestamp__doc__},

	{MlName: "fromordinal", MlMeth: datetime_date_fromordinal, MlFlags: METH_O | METH_CLASS,
		MlDoc: datetime_date_fromordinal__doc__},

	{MlName: "fromisoformat", MlMeth: date_fromisoformat, MlFlags: METH_O | METH_CLASS,
		MlDoc: datetime_date_fromisoformat__doc__},

	{MlName: "fromisocalendar", MlMeth: methFastcallKw(datetime_date_fromisocalendar),
		MlFlags: METH_FASTCALL | METH_KEYWORDS | METH_CLASS,
		MlDoc:   datetime_date_fromisocalendar__doc__},

	{MlName: "strptime", MlMeth: methFastcall(datetime_date_strptime), MlFlags: METH_FASTCALL | METH_CLASS,
		MlDoc: datetime_date_strptime__doc__},

	{MlName: "today", MlMeth: methNoargs(datetime_date_today_impl), MlFlags: METH_NOARGS | METH_CLASS,
		MlDoc: datetime_date_today__doc__},

	/* Instance methods: */

	{MlName: "ctime", MlMeth: date_ctime, MlFlags: METH_NOARGS,
		MlDoc: "Return ctime() style string."},

	{MlName: "strftime", MlMeth: methFastcallKw(datetime_date_strftime), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: datetime_date_strftime__doc__},

	{MlName: "__format__", MlMeth: methO(datetime_date___format__), MlFlags: METH_O,
		MlDoc: datetime_date___format____doc__},

	{MlName: "timetuple", MlMeth: date_timetuple, MlFlags: METH_NOARGS,
		MlDoc: "Return time tuple, compatible with time.localtime()."},

	{MlName: "isocalendar", MlMeth: date_isocalendar, MlFlags: METH_NOARGS,
		MlDoc: "Return a named tuple containing ISO year, week number, and " +
			"weekday."},

	{MlName: "isoformat", MlMeth: date_isoformat, MlFlags: METH_NOARGS,
		MlDoc: "Return string in ISO 8601 format, YYYY-MM-DD."},

	{MlName: "isoweekday", MlMeth: date_isoweekday, MlFlags: METH_NOARGS,
		MlDoc: "Return the day of the week represented by the date.\n" +
			"Monday == 1 ... Sunday == 7"},

	{MlName: "toordinal", MlMeth: date_toordinal, MlFlags: METH_NOARGS,
		MlDoc: "Return proleptic Gregorian ordinal.  January 1 of year " +
			"1 is day 1."},

	{MlName: "weekday", MlMeth: date_weekday, MlFlags: METH_NOARGS,
		MlDoc: "Return the day of the week represented by the date.\n" +
			"Monday == 0 ... Sunday == 6"},

	{MlName: "replace", MlMeth: datetime_date_replace, MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: datetime_date_replace__doc__},

	{MlName: "__replace__", MlMeth: datetime_date_replace, MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: "__replace__($self, /, **changes)\n--\n\nThe same as replace()."},

	{MlName: "__reduce__", MlMeth: date_reduce, MlFlags: METH_NOARGS,
		MlDoc: "__reduce__() -> (cls, state)"},
}

const date_doc = "date(year, month, day)\n" +
	"--\n" +
	"\n" +
	"Concrete date type."

var date_as_number = PyNumberMethods{
	NbAdd:      date_add,
	NbSubtract: date_subtract,
}

var PyDateTime_DateType TypeObject

/*
 * PyDateTime_TZInfo implementation.
 */

/* This is a pure abstract base class, so doesn't do anything beyond
 * raising NotImplemented exceptions.  Real tzinfo classes need
 * to derive from this.  This is mostly for clarity, and for efficiency in
 * datetime and time constructors (their tzinfo arguments need to
 * be subclasses of this tzinfo class, which is easy and quick to check).
 *
 * Note:  For reasons having to do with pickling of subclasses, we have
 * to allow tzinfo objects to be instantiated.  This wasn't an issue
 * in the Python implementation (__init__() could raise NotImplementedError
 * there without ill effect), but doing so in the C implementation hit a
 * brick wall.
 */

func tzinfo_nogo(ts *ThreadState, methodname string) Value {
	PyErr_Format(ts, PyExc_NotImplementedError,
		"a tzinfo subclass must implement %s()",
		methodname)
	return NULL
}

/* Methods.  A subclass must implement these. */

func tzinfo_tzname(ts *ThreadState, self, dt Value) Value {
	return tzinfo_nogo(ts, "tzname")
}

func tzinfo_utcoffset(ts *ThreadState, self, dt Value) Value {
	return tzinfo_nogo(ts, "utcoffset")
}

func tzinfo_dst(ts *ThreadState, self, dt Value) Value {
	return tzinfo_nogo(ts, "dst")
}

func tzinfo_fromutc(ts *ThreadState, self, dt Value) Value {
	if !PyDateTime_Check(dt) {
		PyErr_SetString(ts, PyExc_TypeError,
			"fromutc: argument must be a datetime")
		return NULL
	}
	if !Is(GET_DT_TZINFO(dt), self) {
		PyErr_SetString(ts, PyExc_ValueError, "fromutc: dt.tzinfo "+
			"is not self")
		return NULL
	}

	off := datetime_utcoffset(ts, dt)
	if off.IsNULL() {
		return NULL
	}
	if Is(off, Py_None) {
		PyErr_SetString(ts, PyExc_ValueError, "fromutc: non-None "+
			"utcoffset() result required")
		return NULL
	}

	dst := datetime_dst(ts, dt)
	if dst.IsNULL() {
		return NULL
	}
	if Is(dst, Py_None) {
		PyErr_SetString(ts, PyExc_ValueError, "fromutc: non-None "+
			"dst() result required")
		return NULL
	}

	delta := delta_subtract(ts, off, dst)
	if delta.IsNULL() {
		return NULL
	}
	result := add_datetime_timedelta(ts, dt, delta, 1)
	if result.IsNULL() {
		return NULL
	}

	dst = call_dst(ts, GET_DT_TZINFO(dt), result)
	if dst.IsNULL() {
		return NULL
	}
	if Is(dst, Py_None) {
		goto Inconsistent
	}
	if delta_bool(ts, dst) != 0 {
		result = add_datetime_timedelta(ts, result, dst, 1)
		if result.IsNULL() {
			return NULL
		}
	}
	return result

Inconsistent:
	PyErr_SetString(ts, PyExc_ValueError, "fromutc: tz.dst() gave "+
		"inconsistent results; cannot convert")
	return NULL
}

/*
 * Pickle support.  This is solely so that tzinfo subclasses can use
 * pickling -- tzinfo itself is supposed to be uninstantiable.
 */

func tzinfo_reduce(ts *ThreadState, self Value) Value {
	var args Value
	var getinitargs Value

	if PyObject_GetOptionalAttr(ts, self, _Py_ID.__getinitargs__.value(), &getinitargs) < 0 {
		return NULL
	}
	if !getinitargs.IsNULL() {
		args = PyObject_CallNoArgs(ts, getinitargs)
	} else {
		args = valueOf(PyTuple_New(0))
	}
	if args.IsNULL() {
		return NULL
	}

	state := _PyObject_GetState(ts, self)
	if state.IsNULL() {
		return NULL
	}

	return PyTuple_Pack(typeValue(Py_TYPE(self)), args, state)
}

var tzinfo_methods = []PyMethodDef{
	{MlName: "tzname", MlMeth: tzinfo_tzname, MlFlags: METH_O,
		MlDoc: "datetime -> string name of time zone."},

	{MlName: "utcoffset", MlMeth: tzinfo_utcoffset, MlFlags: METH_O,
		MlDoc: "datetime -> timedelta showing offset from UTC, negative " +
			"values indicating West of UTC"},

	{MlName: "dst", MlMeth: tzinfo_dst, MlFlags: METH_O,
		MlDoc: "datetime -> DST offset as timedelta positive east of UTC."},

	{MlName: "fromutc", MlMeth: tzinfo_fromutc, MlFlags: METH_O,
		MlDoc: "datetime in UTC -> datetime in local time."},

	{MlName: "__reduce__", MlMeth: tzinfo_reduce, MlFlags: METH_NOARGS,
		MlDoc: "-> (cls, state)"},
}

const tzinfo_doc = "Abstract base class for time zone info objects.\n" +
	"\n" +
	"Subclasses must override the tzname(), utcoffset() and dst() methods."

var PyDateTime_TZInfoType TypeObject

/*[clinic input]
@classmethod
datetime.timezone.__new__ as timezone_new

    offset: object(subclass_of="&PyDateTime_DeltaType")
    name: unicode(c_default="NULL") = None

Fixed offset from UTC implementation of tzinfo.
[clinic start generated code]*/

const timezone_new__doc__ = "timezone(offset, name=<unrepresentable>)\n" +
	"--\n" +
	"\n" +
	"Fixed offset from UTC implementation of tzinfo."

// timezone_new_parser is the parser of timezone.__new__'s arguments that
// Argument Clinic generates.
var timezone_new_parser = _PyArg_Parser{
	keywords: []string{"offset", "name"},
	fname:    "timezone",
}

// timezone_new is the parsing of timezone.__new__'s arguments that
// Argument Clinic generates.
func timezone_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kw *DictObject) Value {
	return_value := NULL
	var argsbuf [2]Value
	var offset Value
	name := NULL

	fastargs := _PyArg_UnpackKeywords(ts, args.ObItem, len(args.ObItem), kw, nil, &timezone_new_parser,
		/*minpos*/ 1 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	if !PyObject_TypeCheck(fastargs[0], &PyDateTime_DeltaType) {
		_PyArg_BadArgument(ts, "timezone", "argument 'offset'", PyDateTime_DeltaType.TpName, fastargs[0])
		goto exit
	}
	offset = fastargs[0]
	fastargs = dt_args(fastargs, argsbuf[:])
	if !fastargs[1].IsNULL() {
		if !PyUnicode_Check(fastargs[1]) {
			_PyArg_BadArgument(ts, "timezone", "argument 'name'", "str", fastargs[1])
			goto exit
		}
		name = fastargs[1]
	}
	return_value = timezone_new_impl(ts, typ, offset, name)

exit:
	return return_value
}

// timezone_new_impl is timezone.__new__'s implementation.
func timezone_new_impl(ts *ThreadState, typ *TypeObject, offset, name Value) Value {
	return new_timezone(ts, offset, name)
}

func timezone_richcompare(ts *ThreadState, self, other Value, op int) Value {
	if op != Py_EQ && op != Py_NE {
		return Py_NotImplemented
	}
	if !PyTimezone_Check(other) {
		return Py_NotImplemented
	}
	lhs := PyTimeZone_CAST(self)
	rhs := PyTimeZone_CAST(other)
	return delta_richcompare(ts, lhs.offset, rhs.offset, op)
}

func timezone_hash(ts *ThreadState, op Value) Py_hash_t {
	self := PyTimeZone_CAST(op)
	return delta_hash(ts, self.offset)
}

/*
Check argument type passed to tzname, utcoffset, or dst methods.

	Returns 0 for good argument.  Returns -1 and sets exception info
	otherwise.
*/
func _timezone_check_argument(ts *ThreadState, dt Value, meth string) int {
	if Is(dt, Py_None) || PyDateTime_Check(dt) {
		return 0
	}
	PyErr_Format(ts, PyExc_TypeError, "%s(dt) argument must be a datetime instance"+
		" or None, not %.200s", meth, Py_TYPE(dt).TpName)
	return -1
}

func timezone_repr(ts *ThreadState, op Value) Value {
	/* Note that although timezone is not subclassable, it is convenient
	   to use Py_TYPE(self)->tp_name here. */
	self := PyTimeZone_CAST(op)
	type_name := Py_TYPE(op).TpName

	if Is(op, CONST_UTC()) {
		return PyUnicode_FromString(type_name + ".utc")
	}

	if self.name.IsNULL() {
		return PyUnicode_FromFormat(ts, "%s(%R)", type_name, self.offset)
	}

	return PyUnicode_FromFormat(ts, "%s(%R, %R)", type_name, self.offset,
		self.name)
}

func timezone_str(ts *ThreadState, op Value) Value {
	self := PyTimeZone_CAST(op)
	var sign byte
	var offset Value

	if !self.name.IsNULL() {
		return self.name
	}
	if Is(op, CONST_UTC()) ||
		(GET_TD_DAYS(self.offset) == 0 &&
			GET_TD_SECONDS(self.offset) == 0 &&
			GET_TD_MICROSECONDS(self.offset) == 0) {
		return PyUnicode_FromString("UTC")
	}
	/* Offset is normalized, so it is negative if days < 0 */
	if GET_TD_DAYS(self.offset) < 0 {
		sign = '-'
		offset = delta_negative(ts, self.offset)
		if offset.IsNULL() {
			return NULL
		}
	} else {
		sign = '+'
		offset = self.offset
	}
	/* Offset is not negative here. */
	microseconds := GET_TD_MICROSECONDS(offset)
	seconds := GET_TD_SECONDS(offset)
	minutes := divmod(seconds, 60, &seconds)
	hours := divmod(minutes, 60, &minutes)
	if microseconds != 0 {
		return PyUnicode_FromString(fmt.Sprintf("UTC%c%02d:%02d:%02d.%06d",
			sign, hours, minutes,
			seconds, microseconds))
	}
	if seconds != 0 {
		return PyUnicode_FromString(fmt.Sprintf("UTC%c%02d:%02d:%02d",
			sign, hours, minutes, seconds))
	}
	return PyUnicode_FromString(fmt.Sprintf("UTC%c%02d:%02d", sign, hours, minutes))
}

func timezone_tzname(ts *ThreadState, op, dt Value) Value {
	if _timezone_check_argument(ts, dt, "tzname") == -1 {
		return NULL
	}

	return timezone_str(ts, op)
}

func timezone_utcoffset(ts *ThreadState, op, dt Value) Value {
	if _timezone_check_argument(ts, dt, "utcoffset") == -1 {
		return NULL
	}

	return PyTimeZone_CAST(op).offset
}

func timezone_dst(ts *ThreadState, op, dt Value) Value {
	if _timezone_check_argument(ts, dt, "dst") == -1 {
		return NULL
	}

	return Py_None
}

func timezone_fromutc(ts *ThreadState, op, arg Value) Value {
	if !PyDateTime_Check(arg) {
		PyErr_SetString(ts, PyExc_TypeError,
			"fromutc: argument must be a datetime")
		return NULL
	}

	dt := PyDateTime_CAST(arg)
	if !dt.hastzinfo || !Is(dt.tzinfo, op) {
		PyErr_SetString(ts, PyExc_ValueError, "fromutc: dt.tzinfo is not self")
		return NULL
	}

	self := PyTimeZone_CAST(op)
	return add_datetime_timedelta(ts, arg, self.offset, 1)
}

func timezone_getinitargs(ts *ThreadState, op Value) Value {
	self := PyTimeZone_CAST(op)
	if self.name.IsNULL() {
		return PyTuple_Pack(self.offset)
	}
	return PyTuple_Pack(self.offset, self.name)
}

var timezone_methods = []PyMethodDef{
	{MlName: "tzname", MlMeth: timezone_tzname, MlFlags: METH_O,
		MlDoc: "If name is specified when timezone is created, returns the name." +
			"  Otherwise returns offset as 'UTC(+|-)HH:MM'."},

	{MlName: "utcoffset", MlMeth: timezone_utcoffset, MlFlags: METH_O,
		MlDoc: "Return fixed offset."},

	{MlName: "dst", MlMeth: timezone_dst, MlFlags: METH_O,
		MlDoc: "Return None."},

	{MlName: "fromutc", MlMeth: timezone_fromutc, MlFlags: METH_O,
		MlDoc: "datetime in UTC -> datetime in local time."},

	{MlName: "__getinitargs__", MlMeth: timezone_getinitargs, MlFlags: METH_NOARGS,
		MlDoc: "pickle support"},
}

var PyDateTime_TimeZoneType TypeObject

func look_up_timezone(offset, name Value) (Value, bool) {
	if Is(offset, utc_timezone.offset) && name.IsNULL() {
		return CONST_UTC(), true
	}
	return NULL, false
}

/*
 * PyDateTime_Time implementation.
 */

/* Accessor properties.
 */

func time_hour(ts *ThreadState, op Value, closure any) Value {
	return PyLong_FromLong(int64(TIME_GET_HOUR(op)))
}

func time_minute(ts *ThreadState, op Value, closure any) Value {
	return PyLong_FromLong(int64(TIME_GET_MINUTE(op)))
}

/* The name time_second conflicted with some platform header file. */
func py_time_second(ts *ThreadState, op Value, closure any) Value {
	return PyLong_FromLong(int64(TIME_GET_SECOND(op)))
}

func time_microsecond(ts *ThreadState, op Value, closure any) Value {
	return PyLong_FromLong(int64(TIME_GET_MICROSECOND(op)))
}

func time_tzinfo(ts *ThreadState, op Value, closure any) Value {
	return GET_TIME_TZINFO(op)
}

func time_fold(ts *ThreadState, op Value, closure any) Value {
	return PyLong_FromLong(int64(TIME_GET_FOLD(op)))
}

var time_getset = []PyGetSetDef{
	{Name: "hour", Get: time_hour},
	{Name: "minute", Get: time_minute},
	{Name: "second", Get: py_time_second},
	{Name: "microsecond", Get: time_microsecond},
	{Name: "tzinfo", Get: time_tzinfo},
	{Name: "fold", Get: time_fold},
}

/*
 * Constructors.
 */

const _PyDateTime_TIME_DATASIZE = 6

func time_from_pickle(ts *ThreadState, typ *TypeObject, state, tzinfo Value) Value {
	aware := !Is(tzinfo, Py_None)

	if aware && check_tzinfo_subclass(ts, tzinfo) < 0 {
		PyErr_SetString(ts, PyExc_TypeError, "bad tzinfo state arg")
		return NULL
	}

	mev := PyType_GenericAlloc(ts, typ, boolToInt(aware))
	if !mev.IsNULL() {
		me := PyTime_CAST(mev)
		pdata := PyBytes_AS_STRING(state)

		copy(me.data[:], pdata[:_PyDateTime_TIME_DATASIZE])
		me.hashcode = -1
		me.hastzinfo = aware
		if aware {
			me.tzinfo = tzinfo
		}
		if pdata[0]&(1<<7) != 0 {
			me.data[0] -= 128
			me.fold = 1
		} else {
			me.fold = 0
		}
	}
	return mev
}

func time_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kw *DictObject) Value {
	/* Check for invocation from pickle with __getstate__ state */
	if len(args.ObItem) >= 1 && len(args.ObItem) <= 2 {
		state := PyTuple_GET_ITEM(args, 0)
		tzinfo := Py_None
		if len(args.ObItem) == 2 {
			tzinfo = PyTuple_GET_ITEM(args, 1)
		}
		if PyBytes_Check(state) {
			if PyBytes_GET_SIZE(state) == _PyDateTime_TIME_DATASIZE &&
				(0x7F&PyBytes_AS_STRING(state)[0]) < 24 {
				return time_from_pickle(ts, typ, state, tzinfo)
			}
		} else if PyUnicode_Check(state) {
			if PyUnicode_GET_LENGTH(asStr(state)) == _PyDateTime_TIME_DATASIZE &&
				(0x7F&PyUnicode_READ_CHAR(asStr(state), 0)) < 24 {
				state = PyUnicode_AsLatin1String(ts, state)
				if state.IsNULL() {
					if PyErr_ExceptionMatches(ts, PyExc_UnicodeEncodeError) {
						/* More informative error message. */
						PyErr_SetString(ts, PyExc_ValueError,
							"Failed to encode latin1 string when unpickling "+
								"a time object. "+
								"pickle.load(data, encoding='latin1') is assumed.")
					}
					return NULL
				}
				return time_from_pickle(ts, typ, state, tzinfo)
			}
		}
	}

	return datetime_time(ts, typ, args, kw)
}

// datetime_time_parser is the parser of time.__new__'s arguments that
// Argument Clinic generates (datetime.time.__new__).
var datetime_time_parser = _PyArg_Parser{
	keywords: []string{"hour", "minute", "second", "microsecond", "tzinfo", "fold"},
	fname:    "time",
}

/*[clinic input]
@classmethod
datetime.time.__new__

    hour: int = 0
    minute: int = 0
    second: int = 0
    microsecond: int = 0
    tzinfo: object = None
    *
    fold: int = 0

Time with time zone.

All arguments are optional. tzinfo may be None, or an instance of
a tzinfo subclass. The remaining arguments may be ints.
[clinic start generated code]*/

// datetime_time is the parsing of time.__new__'s arguments that Argument
// Clinic generates.
func datetime_time(ts *ThreadState, typ *TypeObject, args *TupleObject, kw *DictObject) Value {
	return_value := NULL
	var argsbuf [6]Value
	hour := 0
	minute := 0
	second := 0
	microsecond := 0
	tzinfo := Py_None
	fold := 0

	fastargs := _PyArg_UnpackKeywords(ts, args.ObItem, len(args.ObItem), kw, nil, &datetime_time_parser,
		/*minpos*/ 0 /*maxpos*/, 5 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	fastargs = dt_args(fastargs, argsbuf[:])
	if !fastargs[0].IsNULL() {
		hour = PyLong_AsInt(ts, fastargs[0])
		if hour == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
	}
	if !fastargs[1].IsNULL() {
		minute = PyLong_AsInt(ts, fastargs[1])
		if minute == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
	}
	if !fastargs[2].IsNULL() {
		second = PyLong_AsInt(ts, fastargs[2])
		if second == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
	}
	if !fastargs[3].IsNULL() {
		microsecond = PyLong_AsInt(ts, fastargs[3])
		if microsecond == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
	}
	if !fastargs[4].IsNULL() {
		tzinfo = fastargs[4]
	}
	if !fastargs[5].IsNULL() {
		fold = PyLong_AsInt(ts, fastargs[5])
		if fold == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
	}
	return_value = datetime_time_impl(ts, typ, hour, minute, second, microsecond, tzinfo, fold)

exit:
	return return_value
}

// datetime_time_impl is time.__new__'s implementation
// (datetime_time_impl).
func datetime_time_impl(ts *ThreadState, typ *TypeObject, hour, minute, second, microsecond int, tzinfo Value, fold int) Value {
	return new_time_ex2(ts, hour, minute, second, microsecond, tzinfo, fold,
		typ)
}

/*[clinic input]
@permit_long_summary
@classmethod
datetime.time.strptime

    string: unicode
    format: unicode
    /

Parse string according to the given time format (like time.strptime()).

For a list of supported format codes, see the documentation:
    https://docs.python.org/3/library/datetime.html#format-codes
[clinic start generated code]*/

const datetime_time_strptime__doc__ = "strptime($type, string, format, /)\n" +
	"--\n" +
	"\n" +
	"Parse string according to the given time format (like time.strptime()).\n" +
	"\n" +
	"For a list of supported format codes, see the documentation:\n" +
	"    https://docs.python.org/3/library/datetime.html#format-codes"

// datetime_time_strptime is the parsing of time.strptime's arguments that
// Argument Clinic generates.
func datetime_time_strptime(ts *ThreadState, typ Value, args []Value) Value {
	return_value := NULL
	var str, format Value

	if !_PyArg_CheckPositional(ts, "strptime", len(args), 2, 2) {
		goto exit
	}
	if !PyUnicode_Check(args[0]) {
		_PyArg_BadArgument(ts, "strptime", "argument 1", "str", args[0])
		goto exit
	}
	str = args[0]
	if !PyUnicode_Check(args[1]) {
		_PyArg_BadArgument(ts, "strptime", "argument 2", "str", args[1])
		goto exit
	}
	format = args[1]
	return_value = datetime_time_strptime_impl(ts, typ, str, format)

exit:
	return return_value
}

// datetime_time_strptime_impl is time.strptime's implementation.
func datetime_time_strptime_impl(ts *ThreadState, typ, str, format Value) Value {
	module := PyImport_Import(ts, PyUnicode_InternFromString(ts, "_strptime").value())
	if module.IsNULL() {
		return NULL
	}
	return PyObject_CallMethodObjArgs(ts, module,
		PyUnicode_InternFromString(ts, "_strptime_datetime_time").value(), typ,
		str, format)
}

/*
 * Indirect access to tzinfo methods.
 */

/* These are all METH_NOARGS, so don't need to check the arglist. */
func time_utcoffset(ts *ThreadState, self Value) Value {
	return call_utcoffset(ts, GET_TIME_TZINFO(self), Py_None)
}

func time_dst(ts *ThreadState, self Value) Value {
	return call_dst(ts, GET_TIME_TZINFO(self), Py_None)
}

func time_tzname(ts *ThreadState, self Value) Value {
	return call_tzname(ts, GET_TIME_TZINFO(self), Py_None)
}

/*
 * Various ways to turn a time into a string.
 */

func time_repr(ts *ThreadState, op Value) Value {
	type_name := Py_TYPE(op).TpName
	h := TIME_GET_HOUR(op)
	m := TIME_GET_MINUTE(op)
	s := TIME_GET_SECOND(op)
	us := TIME_GET_MICROSECOND(op)
	fold := TIME_GET_FOLD(op)
	var result Value

	if us != 0 {
		result = PyUnicode_FromString(fmt.Sprintf("%s(%d, %d, %d, %d)",
			type_name, h, m, s, us))
	} else if s != 0 {
		result = PyUnicode_FromString(fmt.Sprintf("%s(%d, %d, %d)",
			type_name, h, m, s))
	} else {
		result = PyUnicode_FromString(fmt.Sprintf("%s(%d, %d)", type_name, h, m))
	}
	if !result.IsNULL() && HASTZINFO(op) {
		result = append_keyword_tzinfo(ts, result, PyTime_CAST(op).tzinfo)
	}
	if !result.IsNULL() && fold != 0 {
		result = append_keyword_fold(ts, result, fold)
	}
	return result
}

func time_str(ts *ThreadState, op Value) Value {
	return PyObject_CallMethodNoArgs(ts, op, PyUnicode_InternFromString(ts, "isoformat").value())
}

/*[clinic input]
datetime.time.isoformat

    timespec: str(c_default="NULL") = "auto"

Return the time formatted according to ISO.

The full format is 'HH:MM:SS.mmmmmm+zz:zz'. By default, the
fractional part is omitted if self.microsecond == 0.

The optional argument timespec specifies the number of additional
terms of the time to include. Valid options are 'auto', 'hours',
'minutes', 'seconds', 'milliseconds' and 'microseconds'.
[clinic start generated code]*/

const datetime_time_isoformat__doc__ = "isoformat($self, /, timespec='auto')\n" +
	"--\n" +
	"\n" +
	"Return the time formatted according to ISO.\n" +
	"\n" +
	"The full format is 'HH:MM:SS.mmmmmm+zz:zz'. By default, the\n" +
	"fractional part is omitted if self.microsecond == 0.\n" +
	"\n" +
	"The optional argument timespec specifies the number of additional\n" +
	"terms of the time to include. Valid options are 'auto', 'hours',\n" +
	"'minutes', 'seconds', 'milliseconds' and 'microseconds'."

// datetime_time_isoformat_parser is the parser of time.isoformat's
// argument that Argument Clinic generates.
var datetime_time_isoformat_parser = _PyArg_Parser{
	keywords: []string{"timespec"},
	fname:    "isoformat",
}

// datetime_time_isoformat is the parsing of time.isoformat's argument
// that Argument Clinic generates.
func datetime_time_isoformat(ts *ThreadState, op Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	timespec := "auto" // orochi: C's NULL, which means "auto" too

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &datetime_time_isoformat_parser,
		/*minpos*/ 0 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	args = dt_args(args, argsbuf[:])
	if !args[0].IsNULL() {
		if !PyUnicode_Check(args[0]) {
			_PyArg_BadArgument(ts, "isoformat", "argument 'timespec'", "str", args[0])
			goto exit
		}
		var ok bool
		timespec, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[0]))
		if !ok {
			goto exit
		}
		if strings.IndexByte(timespec, 0) != -1 {
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			goto exit
		}
	}
	return_value = datetime_time_isoformat_impl(ts, op, timespec)

exit:
	return return_value
}

// datetime_time_isoformat_impl is time.isoformat's implementation.
func datetime_time_isoformat_impl(ts *ThreadState, op Value, timespec string) Value {
	self := PyTime_CAST(op)

	var result Value
	us := TIME_GET_MICROSECOND(op)
	specs := [...]string{
		"hours", "minutes", "seconds", "milliseconds", "microseconds",
	}
	var given_spec int

	if timespec == "auto" {
		if us == 0 {
			/* seconds */
			given_spec = 2
		} else {
			/* microseconds */
			given_spec = 4
		}
	} else {
		for given_spec = 0; given_spec < len(specs); given_spec++ {
			if timespec == specs[given_spec] {
				if given_spec == 3 {
					/* milliseconds */
					us = us / 1000
				}
				break
			}
		}
	}

	if given_spec == len(specs) {
		PyErr_Format(ts, PyExc_ValueError, "Unknown timespec value")
		return NULL
	}
	h, m, s := TIME_GET_HOUR(op), TIME_GET_MINUTE(op), TIME_GET_SECOND(op)
	switch given_spec {
	case 0:
		result = PyUnicode_FromString(fmt.Sprintf("%02d", h))
	case 1:
		result = PyUnicode_FromString(fmt.Sprintf("%02d:%02d", h, m))
	case 2:
		result = PyUnicode_FromString(fmt.Sprintf("%02d:%02d:%02d", h, m, s))
	case 3:
		result = PyUnicode_FromString(fmt.Sprintf("%02d:%02d:%02d.%03d", h, m, s, us))
	default:
		result = PyUnicode_FromString(fmt.Sprintf("%02d:%02d:%02d.%06d", h, m, s, us))
	}

	if result.IsNULL() || !self.hastzinfo || Is(self.tzinfo, Py_None) {
		return result
	}

	/* We need to append the UTC offset. */
	buf, ok := format_utcoffset(ts, ":", self.tzinfo, Py_None)
	if !ok {
		return NULL
	}
	return PyUnicode_Concat(ts, result, PyUnicode_FromString(buf))
}

/*[clinic input]
datetime.time.strftime

    format: unicode

Format using strftime().

The date part of the timestamp passed to underlying strftime should
not be used.

For a list of supported format codes, see the documentation:
    https://docs.python.org/3/library/datetime.html#format-codes
[clinic start generated code]*/

const datetime_time_strftime__doc__ = "strftime($self, /, format)\n" +
	"--\n" +
	"\n" +
	"Format using strftime().\n" +
	"\n" +
	"The date part of the timestamp passed to underlying strftime should\n" +
	"not be used.\n" +
	"\n" +
	"For a list of supported format codes, see the documentation:\n" +
	"    https://docs.python.org/3/library/datetime.html#format-codes"

// datetime_time_strftime is the parsing of time.strftime's argument that
// Argument Clinic generates.
func datetime_time_strftime(ts *ThreadState, op Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	var format Value

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &datetime_date_strftime_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if !PyUnicode_Check(args[0]) {
		_PyArg_BadArgument(ts, "strftime", "argument 'format'", "str", args[0])
		goto exit
	}
	format = args[0]
	return_value = datetime_time_strftime_impl(ts, op, format)

exit:
	return return_value
}

// datetime_time_strftime_impl is time.strftime's implementation.
func datetime_time_strftime_impl(ts *ThreadState, op, format Value) Value {
	/* Python's strftime does insane things with the year part of the
	 * timetuple.  The year is forced to (the otherwise nonsensical)
	 * 1900 to work around that.
	 */
	tuple := PyTuple_Pack(dt_ints(1900, 1, 1, /* year, month, day */
		TIME_GET_HOUR(op),
		TIME_GET_MINUTE(op),
		TIME_GET_SECOND(op),
		0, 1, -1)...) /* weekday, daynum, dst */
	return wrap_strftime(ts, op, format, tuple, Py_None)
}

/*
 * Miscellaneous methods.
 */

func time_richcompare(ts *ThreadState, self, other Value, op int) Value {
	var result Value
	var offset1, offset2 Value
	var diff int

	if !PyTime_Check(other) {
		return Py_NotImplemented
	}

	if Is(GET_TIME_TZINFO(self), GET_TIME_TZINFO(other)) {
		diff = bytes.Compare(PyTime_CAST(self).data[:], PyTime_CAST(other).data[:])
		return diff_to_bool(diff, op)
	}
	offset1 = time_utcoffset(ts, self)
	if offset1.IsNULL() {
		return NULL
	}
	offset2 = time_utcoffset(ts, other)
	if offset2.IsNULL() {
		return NULL
	}
	/* If they're both naive, or both aware and have the same offsets,
	 * we get off cheap.  Note that if they're both naive, offset1 ==
	 * offset2 == Py_None at this point.
	 */
	if Is(offset1, offset2) ||
		(PyDelta_Check(offset1) && PyDelta_Check(offset2) &&
			delta_cmp(offset1, offset2) == 0) {
		diff = bytes.Compare(PyTime_CAST(self).data[:], PyTime_CAST(other).data[:])
		result = diff_to_bool(diff, op)
	} else if !Is(offset1, Py_None) && !Is(offset2, Py_None) {
		/* The hard case: both aware with different UTC offsets */
		offsecs1 := TIME_GET_HOUR(self)*3600 +
			TIME_GET_MINUTE(self)*60 +
			TIME_GET_SECOND(self) -
			GET_TD_DAYS(offset1)*86400 -
			GET_TD_SECONDS(offset1)
		offsecs2 := TIME_GET_HOUR(other)*3600 +
			TIME_GET_MINUTE(other)*60 +
			TIME_GET_SECOND(other) -
			GET_TD_DAYS(offset2)*86400 -
			GET_TD_SECONDS(offset2)
		diff = offsecs1 - offsecs2
		if diff == 0 {
			diff = TIME_GET_MICROSECOND(self) -
				TIME_GET_MICROSECOND(other)
		}
		result = diff_to_bool(diff, op)
	} else if op == Py_EQ {
		result = Py_False
	} else if op == Py_NE {
		result = Py_True
	} else {
		PyErr_SetString(ts, PyExc_TypeError,
			"can't compare offset-naive and "+
				"offset-aware times")
	}
	return result
}

func time_hash(ts *ThreadState, op Value) Py_hash_t {
	self := PyTime_CAST(op)
	hash := atomic.LoadInt64(&self.hashcode)
	if hash == -1 {
		var offset, self0 Value
		if TIME_GET_FOLD(op) != 0 {
			tz := Py_None
			if HASTZINFO(op) {
				tz = self.tzinfo
			}
			self0 = new_time_ex2(ts, TIME_GET_HOUR(op),
				TIME_GET_MINUTE(op),
				TIME_GET_SECOND(op),
				TIME_GET_MICROSECOND(op),
				tz,
				0, Py_TYPE(op))
			if self0.IsNULL() {
				return -1
			}
		} else {
			self0 = op
		}
		offset = time_utcoffset(ts, self0)

		if offset.IsNULL() {
			return -1
		}

		/* Reduce this to a hash of another object. */
		if Is(offset, Py_None) {
			hash = generic_hash(self.data[:_PyDateTime_TIME_DATASIZE])
			atomic.StoreInt64(&self.hashcode, hash)
		} else {
			seconds := TIME_GET_HOUR(op)*3600 +
				TIME_GET_MINUTE(op)*60 +
				TIME_GET_SECOND(op)
			microseconds := TIME_GET_MICROSECOND(op)
			temp1 := new_delta(ts, 0, seconds, microseconds, true)
			if temp1.IsNULL() {
				return -1
			}
			temp2 := delta_subtract(ts, temp1, offset)
			if temp2.IsNULL() {
				return -1
			}
			hash = PyObject_Hash(ts, temp2)
			atomic.StoreInt64(&self.hashcode, hash)
		}
	}
	return hash
}

const datetime_time_replace__doc__ = "replace($self, /, hour=unchanged, minute=unchanged, second=unchanged,\n" +
	"        microsecond=unchanged, tzinfo=unchanged, *, fold=unchanged)\n" +
	"--\n" +
	"\n" +
	"Return time with new specified fields."

var datetime_time_replace_parser = _PyArg_Parser{
	keywords: []string{"hour", "minute", "second", "microsecond", "tzinfo", "fold"},
	fname:    "replace",
}

func datetime_time_replace(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	var argsbuf [6]Value
	nargs := builtinNargs(args, kwnames)
	hour := TIME_GET_HOUR(self)
	minute := TIME_GET_MINUTE(self)
	second := TIME_GET_SECOND(self)
	microsecond := TIME_GET_MICROSECOND(self)
	tzinfo := GET_TIME_TZINFO(self)
	fold := TIME_GET_FOLD(self)

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &datetime_time_replace_parser,
		0, 5, 0, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	args = dt_args(args, argsbuf[:])
	if !args[0].IsNULL() {
		hour = PyLong_AsInt(ts, args[0])
		if hour == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
	}
	if !args[1].IsNULL() {
		minute = PyLong_AsInt(ts, args[1])
		if minute == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
	}
	if !args[2].IsNULL() {
		second = PyLong_AsInt(ts, args[2])
		if second == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
	}
	if !args[3].IsNULL() {
		microsecond = PyLong_AsInt(ts, args[3])
		if microsecond == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
	}
	if !args[4].IsNULL() {
		tzinfo = args[4]
	}
	if !args[5].IsNULL() {
		fold = PyLong_AsInt(ts, args[5])
		if fold == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
	}
	return new_time_subclass_fold_ex(ts, hour, minute, second, microsecond, tzinfo,
		fold, typeValue(Py_TYPE(self)))
}

/*[clinic input]
@classmethod
datetime.time.fromisoformat

    string: unicode
    /

Construct a time from a string in ISO 8601 format.
[clinic start generated code]*/

const datetime_time_fromisoformat__doc__ = "fromisoformat($type, string, /)\n" +
	"--\n" +
	"\n" +
	"Construct a time from a string in ISO 8601 format."

func time_fromisoformat(ts *ThreadState, cls, tstr Value) Value {
	if !PyUnicode_Check(tstr) {
		_PyArg_BadArgument(ts, "fromisoformat", "argument", "str", tstr)
		return NULL
	}

	p, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(tstr))
	if !ok {
		goto invalid_string_error
	}

	{
		// The spec actually requires that time-only ISO 8601 strings start with
		// T, but the extended format allows this to be omitted as long as there
		// is no ambiguity with date strings.
		if dt_at(p, 0) == 'T' {
			p = p[1:]
		}

		hour, minute, second, microsecond := 0, 0, 0, 0
		tzoffset, tzimicrosecond := 0, 0
		rv := parse_isoformat_time(ts, p, len(p),
			&hour, &minute, &second, &microsecond,
			&tzoffset, &tzimicrosecond)

		if rv < 0 {
			if rv == -6 {
				return NULL
			}
			goto invalid_string_error
		}

		if hour == 24 {
			if minute == 0 && second == 0 && microsecond == 0 {
				hour = 0
			} else {
				goto invalid_iso_midnight
			}
		}

		tzinfo := tzinfo_from_isoformat_results(ts, rv, tzoffset,
			tzimicrosecond)

		if tzinfo.IsNULL() {
			return NULL
		}

		if asType(cls) == &PyDateTime_TimeType {
			return new_time(ts, hour, minute, second, microsecond, tzinfo, 0)
		}
		return PyObject_CallFunctionObjArgs(ts, cls,
			append(dt_ints(hour, minute, second, microsecond), tzinfo)...)
	}

invalid_iso_midnight:
	PyErr_SetString(ts, PyExc_ValueError, "minute, second, and microsecond must be 0 when hour is 24")
	return NULL

invalid_string_error:
	PyErr_Format(ts, PyExc_ValueError, "Invalid isoformat string: %R", tstr)
	return NULL
}

/* Pickle support, a simple use of __reduce__. */

/* Let basestate be the non-tzinfo data string.
 * If tzinfo is None, this returns (basestate,), else (basestate, tzinfo).
 * So it's a tuple in any (non-error) case.
 * __getstate__ isn't exposed.
 */
func time_getstate(self *PyDateTime_Time, proto int) Value {
	basestate := bytes.Clone(self.data[:_PyDateTime_TIME_DATASIZE])
	if proto > 3 && self.fold != 0 {
		/* Set the first bit of the first byte */
		basestate[0] |= 1 << 7
	}
	bs := PyBytes_FromStringAndSize(string(basestate))
	if !self.hastzinfo || Is(self.tzinfo, Py_None) {
		return PyTuple_Pack(bs)
	}
	return PyTuple_Pack(bs, self.tzinfo)
}

/*[clinic input]
datetime.time.__format__

    format: unicode
    /

Formats self with strftime.
[clinic start generated code]*/

const datetime_time___format____doc__ = "__format__($self, format, /)\n" +
	"--\n" +
	"\n" +
	"Formats self with strftime."

// datetime_time___format__ is the parsing of time.__format__'s argument
// that Argument Clinic generates.
func datetime_time___format__(ts *ThreadState, self, arg Value) Value {
	return_value := NULL
	var format Value

	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, "__format__", "argument", "str", arg)
		goto exit
	}
	format = arg
	return_value = datetime_time___format___impl(ts, self, format)

exit:
	return return_value
}

// datetime_time___format___impl is time.__format__'s implementation.
func datetime_time___format___impl(ts *ThreadState, self, format Value) Value {
	/* if the format is zero length, return str(self) */
	if PyUnicode_GET_LENGTH(asStr(format)) == 0 {
		return PyObject_Str(ts, self)
	}

	return dt_method(ts, self, "strftime", format)
}

/*[clinic input]
datetime.time.__reduce_ex__

    proto: int
    /
[clinic start generated code]*/

const datetime_time___reduce_ex____doc__ = "__reduce_ex__($self, proto, /)\n" +
	"--\n" +
	"\n"

// datetime_time___reduce_ex__ is the parsing of time.__reduce_ex__'s
// argument that Argument Clinic generates.
func datetime_time___reduce_ex__(ts *ThreadState, op, arg Value) Value {
	return_value := NULL
	var proto int

	proto = PyLong_AsInt(ts, arg)
	if proto == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = datetime_time___reduce_ex___impl(ts, op, proto)

exit:
	return return_value
}

// datetime_time___reduce_ex___impl is time.__reduce_ex__'s implementation.
func datetime_time___reduce_ex___impl(ts *ThreadState, op Value, proto int) Value {
	self := PyTime_CAST(op)
	return PyTuple_Pack(typeValue(Py_TYPE(op)), time_getstate(self, proto))
}

/*[clinic input]
datetime.time.__reduce__
[clinic start generated code]*/

const datetime_time___reduce____doc__ = "__reduce__($self, /)\n" +
	"--\n" +
	"\n"

// datetime_time___reduce___impl is time.__reduce__'s implementation.
func datetime_time___reduce___impl(ts *ThreadState, op Value) Value {
	self := PyTime_CAST(op)
	return PyTuple_Pack(typeValue(Py_TYPE(op)), time_getstate(self, 2))
}

var dt_time_methods = []PyMethodDef{
	/* Class methods: */

	{MlName: "fromisoformat", MlMeth: time_fromisoformat, MlFlags: METH_O | METH_CLASS,
		MlDoc: datetime_time_fromisoformat__doc__},

	{MlName: "strptime", MlMeth: methFastcall(datetime_time_strptime),
		MlFlags: METH_FASTCALL | METH_CLASS,
		MlDoc:   datetime_time_strptime__doc__},

	/* Instance methods: */

	{MlName: "isoformat", MlMeth: methFastcallKw(datetime_time_isoformat), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: datetime_time_isoformat__doc__},

	{MlName: "strftime", MlMeth: methFastcallKw(datetime_time_strftime), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: datetime_time_strftime__doc__},

	{MlName: "__format__", MlMeth: methO(datetime_time___format__), MlFlags: METH_O,
		MlDoc: datetime_time___format____doc__},

	{MlName: "utcoffset", MlMeth: time_utcoffset, MlFlags: METH_NOARGS,
		MlDoc: "Return self.tzinfo.utcoffset(self)."},

	{MlName: "tzname", MlMeth: time_tzname, MlFlags: METH_NOARGS,
		MlDoc: "Return self.tzinfo.tzname(self)."},

	{MlName: "dst", MlMeth: time_dst, MlFlags: METH_NOARGS,
		MlDoc: "Return self.tzinfo.dst(self)."},

	{MlName: "replace", MlMeth: datetime_time_replace, MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: datetime_time_replace__doc__},

	{MlName: "__replace__", MlMeth: datetime_time_replace, MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: "__replace__($self, /, **changes)\n--\n\nThe same as replace()."},

	{MlName: "__reduce_ex__", MlMeth: methO(datetime_time___reduce_ex__), MlFlags: METH_O,
		MlDoc: datetime_time___reduce_ex____doc__},

	{MlName: "__reduce__", MlMeth: methNoargs(datetime_time___reduce___impl), MlFlags: METH_NOARGS,
		MlDoc: datetime_time___reduce____doc__},
}

const dt_time_doc = "time(hour=0, minute=0, second=0, microsecond=0, tzinfo=None, *, fold=0)\n" +
	"--\n" +
	"\n" +
	"Time with time zone.\n" +
	"\n" +
	"All arguments are optional. tzinfo may be None, or an instance of\n" +
	"a tzinfo subclass. The remaining arguments may be ints."

var PyDateTime_TimeType TypeObject

/*
 * PyDateTime_DateTime implementation.
 */

/* Accessor properties.  Properties for day, month, and year are inherited
 * from date.
 */

func datetime_hour(ts *ThreadState, op Value, closure any) Value {
	return PyLong_FromLong(int64(DATE_GET_HOUR(op)))
}

func datetime_minute(ts *ThreadState, op Value, closure any) Value {
	return PyLong_FromLong(int64(DATE_GET_MINUTE(op)))
}

func datetime_second(ts *ThreadState, op Value, closure any) Value {
	return PyLong_FromLong(int64(DATE_GET_SECOND(op)))
}

func datetime_microsecond(ts *ThreadState, op Value, closure any) Value {
	return PyLong_FromLong(int64(DATE_GET_MICROSECOND(op)))
}

func datetime_tzinfo(ts *ThreadState, op Value, closure any) Value {
	return GET_DT_TZINFO(op)
}

func datetime_fold(ts *ThreadState, op Value, closure any) Value {
	return PyLong_FromLong(int64(DATE_GET_FOLD(op)))
}

var datetime_getset = []PyGetSetDef{
	{Name: "hour", Get: datetime_hour},
	{Name: "minute", Get: datetime_minute},
	{Name: "second", Get: datetime_second},
	{Name: "microsecond", Get: datetime_microsecond},
	{Name: "tzinfo", Get: datetime_tzinfo},
	{Name: "fold", Get: datetime_fold},
}

/*
 * Constructors.
 */

const _PyDateTime_DATETIME_DATASIZE = 10

func datetime_from_pickle(ts *ThreadState, typ *TypeObject, state, tzinfo Value) Value {
	aware := !Is(tzinfo, Py_None)

	if aware && check_tzinfo_subclass(ts, tzinfo) < 0 {
		PyErr_SetString(ts, PyExc_TypeError, "bad tzinfo state arg")
		return NULL
	}

	mev := PyType_GenericAlloc(ts, typ, boolToInt(aware))
	if !mev.IsNULL() {
		me := PyDateTime_CAST(mev)
		pdata := PyBytes_AS_STRING(state)

		copy(me.data[:], pdata[:_PyDateTime_DATETIME_DATASIZE])
		me.hashcode = -1
		me.hastzinfo = aware
		if aware {
			me.tzinfo = tzinfo
		}
		if pdata[2]&(1<<7) != 0 {
			me.data[2] -= 128
			me.fold = 1
		} else {
			me.fold = 0
		}
	}
	return mev
}

func datetime_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kw *DictObject) Value {
	/* Check for invocation from pickle with __getstate__ state */
	if len(args.ObItem) >= 1 && len(args.ObItem) <= 2 {
		state := PyTuple_GET_ITEM(args, 0)
		tzinfo := Py_None
		if len(args.ObItem) == 2 {
			tzinfo = PyTuple_GET_ITEM(args, 1)
		}
		if PyBytes_Check(state) {
			if PyBytes_GET_SIZE(state) == _PyDateTime_DATETIME_DATASIZE &&
				MONTH_IS_SANE(int(PyBytes_AS_STRING(state)[2]&0x7F)) {
				return datetime_from_pickle(ts, typ, state, tzinfo)
			}
		} else if PyUnicode_Check(state) {
			if PyUnicode_GET_LENGTH(asStr(state)) == _PyDateTime_DATETIME_DATASIZE &&
				MONTH_IS_SANE(int(PyUnicode_READ_CHAR(asStr(state), 2)&0x7F)) {
				state = PyUnicode_AsLatin1String(ts, state)
				if state.IsNULL() {
					if PyErr_ExceptionMatches(ts, PyExc_UnicodeEncodeError) {
						/* More informative error message. */
						PyErr_SetString(ts, PyExc_ValueError,
							"Failed to encode latin1 string when unpickling "+
								"a datetime object. "+
								"pickle.load(data, encoding='latin1') is assumed.")
					}
					return NULL
				}
				return datetime_from_pickle(ts, typ, state, tzinfo)
			}
		}
	}

	return datetime_datetime(ts, typ, args, kw)
}

// datetime_datetime_parser is the parser of datetime.__new__'s arguments
// that Argument Clinic generates (datetime.datetime.__new__).
var datetime_datetime_parser = _PyArg_Parser{
	keywords: []string{"year", "month", "day", "hour", "minute", "second", "microsecond", "tzinfo", "fold"},
	fname:    "datetime",
}

/*[clinic input]
@classmethod
datetime.datetime.__new__

    year: int
    month: int
    day: int
    hour: int = 0
    minute: int = 0
    second: int = 0
    microsecond: int = 0
    tzinfo: object = None
    *
    fold: int = 0

A combination of a date and a time.

The year, month and day arguments are required. tzinfo may be None, or
an instance of a tzinfo subclass. The remaining arguments may be ints.
[clinic start generated code]*/

// datetime_datetime is the parsing of datetime.__new__'s arguments that
// Argument Clinic generates.
func datetime_datetime(ts *ThreadState, typ *TypeObject, args *TupleObject, kw *DictObject) Value {
	return_value := NULL
	var argsbuf [9]Value
	var year, month, day int
	hour := 0
	minute := 0
	second := 0
	microsecond := 0
	tzinfo := Py_None
	fold := 0

	fastargs := _PyArg_UnpackKeywords(ts, args.ObItem, len(args.ObItem), kw, nil, &datetime_datetime_parser,
		/*minpos*/ 3 /*maxpos*/, 8 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	year = PyLong_AsInt(ts, fastargs[0])
	if year == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	month = PyLong_AsInt(ts, fastargs[1])
	if month == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	day = PyLong_AsInt(ts, fastargs[2])
	if day == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	fastargs = dt_args(fastargs, argsbuf[:])
	if !fastargs[3].IsNULL() {
		hour = PyLong_AsInt(ts, fastargs[3])
		if hour == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
	}
	if !fastargs[4].IsNULL() {
		minute = PyLong_AsInt(ts, fastargs[4])
		if minute == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
	}
	if !fastargs[5].IsNULL() {
		second = PyLong_AsInt(ts, fastargs[5])
		if second == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
	}
	if !fastargs[6].IsNULL() {
		microsecond = PyLong_AsInt(ts, fastargs[6])
		if microsecond == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
	}
	if !fastargs[7].IsNULL() {
		tzinfo = fastargs[7]
	}
	if !fastargs[8].IsNULL() {
		fold = PyLong_AsInt(ts, fastargs[8])
		if fold == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
	}
	return_value = datetime_datetime_impl(ts, typ, year, month, day, hour, minute, second, microsecond, tzinfo, fold)

exit:
	return return_value
}

// datetime_datetime_impl is datetime.__new__'s implementation
// (datetime_datetime_impl).
func datetime_datetime_impl(ts *ThreadState, typ *TypeObject, year, month, day, hour, minute, second, microsecond int, tzinfo Value, fold int) Value {
	return new_datetime_ex2(ts, year, month, day,
		hour, minute, second, microsecond,
		tzinfo, fold, typ)
}

/* TM_FUNC is the shared type of _PyTime_localtime() and
 * _PyTime_gmtime(). */
type TM_FUNC func(ts *ThreadState, timer time_t, p *tm) int

/* As of version 2015f max fold in IANA database is
 * 23 hours at 1969-09-30 13:00:00 in Kwajalein. */
const max_fold_seconds int64 = 24 * 3600

/* NB: date(1970,1,1).toordinal() == 719163 */
const dt_epoch int64 = 719163 * 24 * 60 * 60

func utc_to_seconds(ts *ThreadState, year, month, day, hour, minute, second int) int64 {
	/* ymd_to_ord() doesn't support year <= 0 */
	if year < MINYEAR || year > MAXYEAR {
		PyErr_Format(ts, PyExc_ValueError,
			"year must be in %d..%d, not %d", MINYEAR, MAXYEAR, year)
		return -1
	}

	ordinal := int64(ymd_to_ord(year, month, day))
	return ((ordinal*24+int64(hour))*60+int64(minute))*60 + int64(second)
}

func local(ts *ThreadState, u int64) int64 {
	var local_time tm
	u -= dt_epoch
	t := time_t(u)
	if int64(t) != u {
		PyErr_SetString(ts, PyExc_OverflowError,
			"timestamp out of range for platform time_t")
		return -1
	}
	if _PyTime_localtime(ts, t, &local_time) != 0 {
		return -1
	}
	return utc_to_seconds(ts, local_time.tm_year+1900,
		local_time.tm_mon+1,
		local_time.tm_mday,
		local_time.tm_hour,
		local_time.tm_min,
		local_time.tm_sec)
}

/* Internal helper.
 * Build datetime from a time_t and a distinct count of microseconds.
 * Pass localtime or gmtime for f, to control the interpretation of timet.
 */
func datetime_from_timet_and_us(ts *ThreadState, cls Value, islocal bool, timet time_t, us int, tzinfo Value) Value {
	var tm tm
	fold := 0

	f := _PyTime_gmtime
	if islocal {
		f = _PyTime_localtime
	}
	if f(ts, timet, &tm) != 0 {
		return NULL
	}

	year := tm.tm_year + 1900
	month := tm.tm_mon + 1
	day := tm.tm_mday
	hour := tm.tm_hour
	minute := tm.tm_min
	/* The platform localtime/gmtime may insert leap seconds,
	 * indicated by tm.tm_sec > 59.  We don't care about them,
	 * except to the extent that passing them on to the datetime
	 * constructor would raise ValueError for a reason that
	 * made no sense to the user.
	 */
	second := tm.tm_sec
	if second > 59 {
		second = 59
	}

	/* local timezone requires to compute fold */
	if Is(tzinfo, Py_None) && islocal &&
		/* On Windows, passing a negative value to local results
		 * in an OSError because localtime_s on Windows does
		 * not support negative timestamps. Unfortunately this
		 * means that fold detection for time values between
		 * 0 and max_fold_seconds will result in an identical
		 * error since we subtract max_fold_seconds to detect a
		 * fold. However, since we know there haven't been any
		 * folds in the interval [0, max_fold_seconds) in any
		 * timezone, we can hackily just forego fold detection
		 * for this time range.
		 */
		(runtime.GOOS != "windows" || int64(timet)-max_fold_seconds > 0) {
		var probe_seconds, result_seconds, transition int64

		result_seconds = utc_to_seconds(ts, year, month, day,
			hour, minute, second)
		if result_seconds == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}

		/* Probe max_fold_seconds to detect a fold. */
		probe_seconds = local(ts, dt_epoch+int64(timet)-max_fold_seconds)
		if probe_seconds == -1 {
			return NULL
		}
		transition = result_seconds - probe_seconds - max_fold_seconds
		if transition < 0 {
			probe_seconds = local(ts, dt_epoch+int64(timet)+transition)
			if probe_seconds == -1 {
				return NULL
			}
			if probe_seconds == result_seconds {
				fold = 1
			}
		}
	}
	return new_datetime_subclass_fold_ex(ts, year, month, day, hour, minute,
		second, us, tzinfo, fold, cls)
}

/* Internal helper.
 * Build datetime from a Python timestamp.  Pass localtime or gmtime for f,
 * to control the interpretation of the timestamp.  Since a double doesn't
 * have enough bits to cover a datetime's full range of precision, it's
 * better to call datetime_from_timet_and_us provided you have a way
 * to get that much precision (e.g., C time() isn't good enough).
 */
func datetime_from_timestamp(ts *ThreadState, cls Value, islocal bool, timestamp, tzinfo Value) Value {
	var timet time_t
	var us int64

	if _PyTime_ObjectToTimeval(ts, timestamp,
		&timet, &us, _PyTime_ROUND_HALF_EVEN) == -1 {
		return NULL
	}

	return datetime_from_timet_and_us(ts, cls, islocal, timet, int(us), tzinfo)
}

/* Internal helper.
 * Build most accurate possible datetime for current time.  Pass localtime or
 * gmtime for f as appropriate.
 */
func datetime_best_possible(ts *ThreadState, cls Value, islocal bool, tzinfo Value) Value {
	var t PyTime_t
	if PyTime_Time(ts, &t) < 0 {
		return NULL
	}

	var secs time_t
	var us int

	if _PyTime_AsTimevalTime_t(ts, t, &secs, &us, _PyTime_ROUND_HALF_EVEN) < 0 {
		return NULL
	}

	return datetime_from_timet_and_us(ts, cls, islocal, secs, us, tzinfo)
}

const datetime_datetime_now__doc__ = "now($type, /, tz=None)\n" +
	"--\n" +
	"\n" +
	"Returns new datetime object representing current time local to tz.\n" +
	"\n" +
	"  tz\n" +
	"    Timezone object.\n" +
	"\n" +
	"If no tz is specified, uses local timezone."

var datetime_datetime_now_parser = _PyArg_Parser{
	keywords: []string{"tz"},
	fname:    "now",
}

func datetime_datetime_now(ts *ThreadState, typ Value, args []Value, kwnames *TupleObject) Value {
	var argsbuf [1]Value
	nargs := builtinNargs(args, kwnames)
	tz := Py_None

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &datetime_datetime_now_parser,
		0, 1, 0, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	args = dt_args(args, argsbuf[:])
	if !args[0].IsNULL() {
		tz = args[0]
	}
	return datetime_datetime_now_impl(ts, typ, tz)
}

func datetime_datetime_now_impl(ts *ThreadState, typ Value, tz Value) Value {
	/* Return best possible local time -- this isn't constrained by the
	 * precision of a timestamp.
	 */
	if check_tzinfo_subclass(ts, tz) < 0 {
		return NULL
	}

	self := datetime_best_possible(ts, typ, Is(tz, Py_None), tz)
	if !self.IsNULL() && !Is(tz, Py_None) {
		/* Convert UTC to tzinfo's zone. */
		return dt_method(ts, tz, "fromutc", self)
	}
	return self
}

/*[clinic input]
@classmethod
datetime.datetime.utcnow

Return a new datetime representing UTC day and time.
[clinic start generated code]*/

const datetime_datetime_utcnow__doc__ = "utcnow($type, /)\n" +
	"--\n" +
	"\n" +
	"Return a new datetime representing UTC day and time."

/* Return best possible UTC time -- this isn't constrained by the
 * precision of a timestamp. datetime.datetime.utcnow's implementation
 * (datetime_datetime_utcnow_impl).
 */
func datetime_utcnow(ts *ThreadState, cls Value) Value {
	if PyErr_WarnEx(ts, PyExc_DeprecationWarning,
		"datetime.datetime.utcnow() is deprecated and scheduled for removal in a "+
			"future version. Use timezone-aware objects to represent datetimes "+
			"in UTC: datetime.datetime.now(datetime.UTC).", 1) != 0 {
		return NULL
	}
	return datetime_best_possible(ts, cls, false, Py_None)
}

/*[clinic input]
@classmethod
datetime.datetime.fromtimestamp

    timestamp: object
    tz: object = None

Create a datetime from a POSIX timestamp.

The timestamp is a number, e.g. created via time.time(), that is
interpreted as local time.
[clinic start generated code]*/

const datetime_datetime_fromtimestamp__doc__ = "fromtimestamp($type, /, timestamp, tz=None)\n" +
	"--\n" +
	"\n" +
	"Create a datetime from a POSIX timestamp.\n" +
	"\n" +
	"The timestamp is a number, e.g. created via time.time(), that is\n" +
	"interpreted as local time."

// datetime_datetime_fromtimestamp_parser is the parser of
// datetime.fromtimestamp's arguments that Argument Clinic generates.
var datetime_datetime_fromtimestamp_parser = _PyArg_Parser{
	keywords: []string{"timestamp", "tz"},
	fname:    "fromtimestamp",
}

// datetime_datetime_fromtimestamp is the parsing of
// datetime.fromtimestamp's arguments that Argument Clinic generates.
func datetime_datetime_fromtimestamp(ts *ThreadState, typ Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [2]Value
	var timestamp Value
	tzinfo := Py_None

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &datetime_datetime_fromtimestamp_parser,
		/*minpos*/ 1 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	timestamp = args[0]
	args = dt_args(args, argsbuf[:])
	if !args[1].IsNULL() {
		tzinfo = args[1]
	}
	return_value = datetime_datetime_fromtimestamp_impl(ts, typ, timestamp, tzinfo)

exit:
	return return_value
}

// datetime_datetime_fromtimestamp_impl is datetime.fromtimestamp's
// implementation.  It returns a new local datetime from a timestamp (a
// Python timestamp -- a double).
func datetime_datetime_fromtimestamp_impl(ts *ThreadState, typ, timestamp, tzinfo Value) Value {
	if check_tzinfo_subclass(ts, tzinfo) < 0 {
		return NULL
	}

	self := datetime_from_timestamp(ts, typ, Is(tzinfo, Py_None), timestamp, tzinfo)
	if !self.IsNULL() && !Is(tzinfo, Py_None) {
		/* Convert UTC to tzinfo's zone. */
		return dt_method(ts, tzinfo, "fromutc", self)
	}
	return self
}

/*[clinic input]
@classmethod
datetime.datetime.utcfromtimestamp

    timestamp: object
    /

Create a naive UTC datetime from a POSIX timestamp.
[clinic start generated code]*/

const datetime_datetime_utcfromtimestamp__doc__ = "utcfromtimestamp($type, timestamp, /)\n" +
	"--\n" +
	"\n" +
	"Create a naive UTC datetime from a POSIX timestamp."

// datetime_datetime_utcfromtimestamp_impl is
// datetime.utcfromtimestamp's implementation.  It returns a new UTC
// datetime from a timestamp (a Python timestamp -- a double).
func datetime_datetime_utcfromtimestamp_impl(ts *ThreadState, typ, timestamp Value) Value {
	if PyErr_WarnEx(ts, PyExc_DeprecationWarning,
		"datetime.datetime.utcfromtimestamp() is deprecated and scheduled for removal "+
			"in a future version. Use timezone-aware objects to represent "+
			"datetimes in UTC: datetime.datetime.fromtimestamp(timestamp, datetime.UTC).", 1) != 0 {
		return NULL
	}
	return datetime_from_timestamp(ts, typ, false, timestamp, Py_None)
}

/*[clinic input]
@permit_long_summary
@classmethod
datetime.datetime.strptime

    string: unicode
    format: unicode
    /

Parse string according to the given date and time format (like time.strptime()).

For a list of supported format codes, see the documentation:
    https://docs.python.org/3/library/datetime.html#format-codes
[clinic start generated code]*/

const datetime_datetime_strptime__doc__ = "strptime($type, string, format, /)\n" +
	"--\n" +
	"\n" +
	"Parse string according to the given date and time format (like time.strptime()).\n" +
	"\n" +
	"For a list of supported format codes, see the documentation:\n" +
	"    https://docs.python.org/3/library/datetime.html#format-codes"

// datetime_datetime_strptime is the parsing of datetime.strptime's
// arguments that Argument Clinic generates.
func datetime_datetime_strptime(ts *ThreadState, typ Value, args []Value) Value {
	return_value := NULL
	var str, format Value

	if !_PyArg_CheckPositional(ts, "strptime", len(args), 2, 2) {
		goto exit
	}
	if !PyUnicode_Check(args[0]) {
		_PyArg_BadArgument(ts, "strptime", "argument 1", "str", args[0])
		goto exit
	}
	str = args[0]
	if !PyUnicode_Check(args[1]) {
		_PyArg_BadArgument(ts, "strptime", "argument 2", "str", args[1])
		goto exit
	}
	format = args[1]
	return_value = datetime_datetime_strptime_impl(ts, typ, str, format)

exit:
	return return_value
}

// datetime_datetime_strptime_impl is datetime.strptime's implementation.
// It returns a new datetime from _strptime.strptime_datetime_datetime().
func datetime_datetime_strptime_impl(ts *ThreadState, typ, str, format Value) Value {
	module := PyImport_Import(ts, PyUnicode_InternFromString(ts, "_strptime").value())
	if module.IsNULL() {
		return NULL
	}
	return PyObject_CallMethodObjArgs(ts, module,
		PyUnicode_InternFromString(ts, "_strptime_datetime_datetime").value(),
		typ, str, format)
}

/*[clinic input]
@classmethod
datetime.datetime.combine

    date: object(subclass_of="&PyDateTime_DateType")
    time: object(subclass_of="&PyDateTime_TimeType")
    tzinfo: object = NULL

Construct a datetime from a given date and a given time.
[clinic start generated code]*/

const datetime_datetime_combine__doc__ = "combine($type, /, date, time, tzinfo=<unrepresentable>)\n" +
	"--\n" +
	"\n" +
	"Construct a datetime from a given date and a given time."

// datetime_datetime_combine_parser is the parser of datetime.combine's
// arguments that Argument Clinic generates.
var datetime_datetime_combine_parser = _PyArg_Parser{
	keywords: []string{"date", "time", "tzinfo"},
	fname:    "combine",
}

// datetime_datetime_combine is the parsing of datetime.combine's
// arguments that Argument Clinic generates.
func datetime_datetime_combine(ts *ThreadState, typ Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [3]Value
	var date, time Value
	tzinfo := NULL

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &datetime_datetime_combine_parser,
		/*minpos*/ 2 /*maxpos*/, 3 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if !PyObject_TypeCheck(args[0], &PyDateTime_DateType) {
		_PyArg_BadArgument(ts, "combine", "argument 'date'", PyDateTime_DateType.TpName, args[0])
		goto exit
	}
	date = args[0]
	if !PyObject_TypeCheck(args[1], &PyDateTime_TimeType) {
		_PyArg_BadArgument(ts, "combine", "argument 'time'", PyDateTime_TimeType.TpName, args[1])
		goto exit
	}
	time = args[1]
	args = dt_args(args, argsbuf[:])
	if !args[2].IsNULL() {
		tzinfo = args[2]
	}
	return_value = datetime_datetime_combine_impl(ts, typ, date, time, tzinfo)

exit:
	return return_value
}

// datetime_datetime_combine_impl is datetime.combine's implementation.
// It returns a new datetime from date/datetime and time arguments.
func datetime_datetime_combine_impl(ts *ThreadState, typ, date, time, tzinfo Value) Value {
	if tzinfo.IsNULL() {
		if HASTZINFO(time) {
			tzinfo = PyTime_CAST(time).tzinfo
		} else {
			tzinfo = Py_None
		}
	}
	return new_datetime_subclass_fold_ex(ts, GET_YEAR(date),
		GET_MONTH(date),
		GET_DAY(date),
		TIME_GET_HOUR(time),
		TIME_GET_MINUTE(time),
		TIME_GET_SECOND(time),
		TIME_GET_MICROSECOND(time),
		tzinfo,
		TIME_GET_FOLD(time),
		typ)
}

// _sanitize_isoformat_str returns the UTF-8 of dtstr, with a surrogate
// separator at the position sep_pos replaced by 'T' (C replaces it in a
// copy of the str, whose UTF-8 C then takes), or false when dtstr is too
// short or is not encodable. orochi: the copy is not made.
func _sanitize_isoformat_str(dtstr Value) (string, bool) {
	s := asStr(dtstr)
	length := PyUnicode_GET_LENGTH(s)
	if length < 7 { // All valid ISO 8601 strings are at least 7 characters long
		return "", false
	}

	// `fromisoformat` allows surrogate characters in exactly one position,
	// the separator; to allow datetime_fromisoformat to make the simplifying
	// assumption that all valid strings can be encoded in UTF-8, this function
	// replaces any surrogate character separators with `T`.
	//
	// Depending on the format of the string, the separator can only ever be
	// in positions 7, 8 or 10. We'll check each of these for a surrogate and
	// if we find one, replace it with `T`. If there is more than one surrogate,
	// we don't have to bother sanitizing it, because the function will later
	// fail when we try to encode the string as ASCII.
	potential_separators := [3]int{7, 8, 10}
	surrogate_separator := 0
	for _, pos := range potential_separators {
		if pos > length {
			break
		}

		if pos < length {
			if c := PyUnicode_READ_CHAR(s, pos); c >= 0xD800 && c <= 0xDFFF {
				surrogate_separator = pos
				break
			}
		}
	}

	if s.ascii {
		return s.data, true
	}
	b := make([]byte, 0, length*2)
	for i := 0; i < length; i++ {
		c := PyUnicode_READ_CHAR(s, i)
		if i == surrogate_separator && surrogate_separator != 0 {
			c = 'T'
		} else if c >= 0xD800 && c <= 0xDFFF {
			return "", false // UnicodeEncodeError: invalid string
		}
		b = utf8.AppendRune(b, c)
	}
	return string(b), true
}

func _find_isoformat_datetime_separator(dtstr string, length int) int {
	// The valid date formats can all be distinguished by characters 4 and 5
	// and further narrowed down by character
	// which tells us where to look for the separator character.
	// Format    |  As-rendered |   Position
	// ---------------------------------------
	// %Y-%m-%d  |  YYYY-MM-DD  |    10
	// %Y%m%d    |  YYYYMMDD    |     8
	// %Y-W%V    |  YYYY-Www    |     8
	// %YW%V     |  YYYYWww     |     7
	// %Y-W%V-%u |  YYYY-Www-d  |    10
	// %YW%V%u   |  YYYYWwwd    |     8
	// %Y-%j     |  YYYY-DDD    |     8
	// %Y%j      |  YYYYDDD     |     7
	//
	// Note that because we allow *any* character for the separator, in the
	// case where character 4 is W, it's not straightforward to determine where
	// the separator is - in the case of YYYY-Www-d, you have actual ambiguity,
	// e.g. 2020-W01-0000 could be YYYY-Www-D0HH or YYYY-Www-HHMM, when the
	// separator character is a number in the former case or a hyphen in the
	// latter case.
	//
	// The case of YYYYWww can be distinguished from YYYYWwwd by tracking ahead
	// to either the end of the string or the first non-numeric character -
	// since the time components all come in pairs YYYYWww#HH can be
	// distinguished from YYYYWwwd#HH by the fact that there will always be an
	// odd number of digits before the first non-digit character in the former
	// case.
	const date_separator = '-'
	const week_indicator = 'W'

	if length == 7 {
		return 7
	}

	if dt_at(dtstr, 4) == date_separator {
		// YYYY-???

		if dt_at(dtstr, 5) == week_indicator {
			// YYYY-W??

			if length < 8 {
				return -1
			}

			if length > 8 && dt_at(dtstr, 8) == date_separator {
				// YYYY-Www-D (10) or YYYY-Www-HH (8)
				if length == 9 {
					return -1
				}
				if length > 10 && dt_is_digit(dt_at(dtstr, 10)) {
					// This is as far as we'll try to go to resolve the
					// ambiguity for the moment - if we have YYYY-Www-##, the
					// separator is either a hyphen at 8 or a number at 10.
					//
					// We'll assume it's a hyphen at 8 because it's way more
					// likely that someone will use a hyphen as a separator
					// than a number, but at this point it's really best effort
					// because this is an extension of the spec anyway.
					return 8
				}

				return 10
			}
			// YYYY-Www (8)
			return 8
		}
		// YYYY-MM-DD (10)
		return 10
	}
	// YYYY???
	if dt_at(dtstr, 4) == week_indicator {
		// YYYYWww (7) or YYYYWwwd (8)
		idx := 7
		for ; idx < length; idx++ {
			// Keep going until we run out of digits.
			if !dt_is_digit(dt_at(dtstr, idx)) {
				break
			}
		}

		if idx < 9 {
			return idx
		}

		if idx%2 == 0 {
			// If the index of the last number is even, it's YYYYWww
			return 7
		}
		return 8
	}
	// YYYYMMDD (8)
	return 8
}

/*[clinic input]
@classmethod
datetime.datetime.fromisoformat

    string: unicode
    /

Construct a date from a string in ISO 8601 format.
[clinic start generated code]*/

const datetime_datetime_fromisoformat__doc__ = "fromisoformat($type, string, /)\n" +
	"--\n" +
	"\n" +
	"Construct a date from a string in ISO 8601 format."

func datetime_fromisoformat(ts *ThreadState, cls, dtstr Value) Value {
	if !PyUnicode_Check(dtstr) {
		_PyArg_BadArgument(ts, "fromisoformat", "argument", "str", dtstr)
		return NULL
	}

	// We only need to sanitize this string if the separator is a surrogate
	// character. In the situation where the separator location is ambiguous,
	// we don't have to sanitize it anything because that can only happen when
	// the separator is either '-' or a number. This should mostly be a noop
	// but it makes the reference counting easier if we still sanitize.
	dt_ptr, ok := _sanitize_isoformat_str(dtstr)
	if !ok {
		goto invalid_string_error
	}

	{
		length := len(dt_ptr)

		separator_location := _find_isoformat_datetime_separator(dt_ptr, length)

		p := 0

		year, month, day := 0, 0, 0
		hour, minute, second, microsecond := 0, 0, 0, 0
		tzoffset, tzusec := 0, 0

		// date runs up to separator_location
		rv := parse_isoformat_date(dt_ptr, separator_location, &year, &month, &day)

		if rv == 0 && length > separator_location {
			// In UTF-8, the length of multi-byte characters is encoded in the MSB
			p += separator_location
			if dt_at(dt_ptr, p)&0x80 == 0 {
				p += 1
			} else {
				switch dt_at(dt_ptr, p) & 0xf0 {
				case 0xe0:
					p += 3
				case 0xf0:
					p += 4
				default:
					p += 2
				}
			}

			length -= p
			rv = parse_isoformat_time(ts, dt_ptr[min(p, len(dt_ptr)):], length, &hour, &minute, &second,
				&microsecond, &tzoffset, &tzusec)
			if rv == -6 {
				return NULL
			}
		}
		if rv < 0 {
			goto invalid_string_error
		}

		tzinfo := tzinfo_from_isoformat_results(ts, rv, tzoffset, tzusec)
		if tzinfo.IsNULL() {
			return NULL
		}

		if hour == 24 && (month >= 1 && month <= 12) {
			d_in_month := days_in_month(year, month)
			if day >= 1 && day <= d_in_month {
				if minute == 0 && second == 0 && microsecond == 0 {
					// Calculate midnight of the next day
					hour = 0
					day += 1
					if day > d_in_month {
						day = 1
						month += 1
						if month > 12 {
							month = 1
							year += 1
						}
					}
				} else {
					PyErr_SetString(ts, PyExc_ValueError, "minute, second, and microsecond must be 0 when hour is 24")
					return NULL
				}
			}
		}
		return new_datetime_subclass_ex(ts, year, month, day, hour, minute,
			second, microsecond, tzinfo, cls)
	}

invalid_string_error:
	PyErr_Format(ts, PyExc_ValueError, "Invalid isoformat string: %R", dtstr)
	return NULL
}

/*
 * Indirect access to tzinfo methods.
 */

/* These are all METH_NOARGS, so don't need to check the arglist. */
func datetime_utcoffset(ts *ThreadState, op Value) Value {
	return call_utcoffset(ts, GET_DT_TZINFO(op), op)
}

func datetime_dst(ts *ThreadState, op Value) Value {
	return call_dst(ts, GET_DT_TZINFO(op), op)
}

func datetime_tzname(ts *ThreadState, op Value) Value {
	return call_tzname(ts, GET_DT_TZINFO(op), op)
}

/*
 * datetime arithmetic.
 */

/* factor must be 1 (to add) or -1 (to subtract).  The result inherits
 * the tzinfo state of date.
 */
func add_datetime_timedelta(ts *ThreadState, date, delta Value, factor int) Value {
	/* Note that the C-level additions can't overflow, because of
	 * invariant bounds on the member values.
	 */
	year := GET_YEAR(date)
	month := GET_MONTH(date)
	day := GET_DAY(date) + GET_TD_DAYS(delta)*factor
	hour := DATE_GET_HOUR(date)
	minute := DATE_GET_MINUTE(date)
	second := DATE_GET_SECOND(date) + GET_TD_SECONDS(delta)*factor
	microsecond := DATE_GET_MICROSECOND(date) +
		GET_TD_MICROSECONDS(delta)*factor

	if normalize_datetime(ts, &year, &month, &day,
		&hour, &minute, &second, &microsecond) < 0 {
		return NULL
	}

	return new_datetime_subclass_ex(ts, year, month, day,
		hour, minute, second, microsecond,
		GET_DT_TZINFO(date),
		typeValue(Py_TYPE(date)))
}

func datetime_add(ts *ThreadState, left, right Value) Value {
	if PyDateTime_Check(left) {
		/* datetime + ??? */
		if PyDelta_Check(right) {
			/* datetime + delta */
			return add_datetime_timedelta(ts, left, right, 1)
		}
	} else if PyDelta_Check(left) {
		/* delta + datetime */
		return add_datetime_timedelta(ts, right, left, 1)
	}
	return Py_NotImplemented
}

func datetime_subtract(ts *ThreadState, left, right Value) Value {
	result := Py_NotImplemented

	if PyDateTime_Check(left) {
		/* datetime - ??? */
		if PyDateTime_Check(right) {
			/* datetime - datetime */
			var offset1, offset2, offdiff Value

			if Is(GET_DT_TZINFO(left), GET_DT_TZINFO(right)) {
				offset1 = Py_None
				offset2 = Py_None
			} else {
				offset1 = datetime_utcoffset(ts, left)
				if offset1.IsNULL() {
					return NULL
				}
				offset2 = datetime_utcoffset(ts, right)
				if offset2.IsNULL() {
					return NULL
				}
				if !Is(offset1, Py_None) != !Is(offset2, Py_None) {
					PyErr_SetString(ts, PyExc_TypeError,
						"can't subtract offset-naive and "+
							"offset-aware datetimes")
					return NULL
				}
			}
			if !Is(offset1, offset2) &&
				delta_cmp(offset1, offset2) != 0 {
				offdiff = delta_subtract(ts, offset1, offset2)
				if offdiff.IsNULL() {
					return NULL
				}
			}
			delta_d := ymd_to_ord(GET_YEAR(left),
				GET_MONTH(left),
				GET_DAY(left)) -
				ymd_to_ord(GET_YEAR(right),
					GET_MONTH(right),
					GET_DAY(right))
			/* These can't overflow, since the values are
			 * normalized.  At most this gives the number of
			 * seconds in one day.
			 */
			delta_s := (DATE_GET_HOUR(left)-
				DATE_GET_HOUR(right))*3600 +
				(DATE_GET_MINUTE(left)-
					DATE_GET_MINUTE(right))*60 +
				(DATE_GET_SECOND(left) -
					DATE_GET_SECOND(right))
			delta_us := DATE_GET_MICROSECOND(left) -
				DATE_GET_MICROSECOND(right)
			result = new_delta(ts, delta_d, delta_s, delta_us, true)
			if result.IsNULL() {
				return NULL
			}

			if !offdiff.IsNULL() {
				result = delta_subtract(ts, result, offdiff)
			}
		} else if PyDelta_Check(right) {
			/* datetime - delta */
			result = add_datetime_timedelta(ts, left, right, -1)
		}
	}

	return result
}

/* Various ways to turn a datetime into a string. */

func datetime_repr(ts *ThreadState, op Value) Value {
	type_name := Py_TYPE(op).TpName
	var baserepr Value

	if DATE_GET_MICROSECOND(op) != 0 {
		baserepr = PyUnicode_FromString(fmt.Sprintf(
			"%s(%d, %d, %d, %d, %d, %d, %d)",
			type_name,
			GET_YEAR(op), GET_MONTH(op), GET_DAY(op),
			DATE_GET_HOUR(op), DATE_GET_MINUTE(op),
			DATE_GET_SECOND(op),
			DATE_GET_MICROSECOND(op)))
	} else if DATE_GET_SECOND(op) != 0 {
		baserepr = PyUnicode_FromString(fmt.Sprintf(
			"%s(%d, %d, %d, %d, %d, %d)",
			type_name,
			GET_YEAR(op), GET_MONTH(op), GET_DAY(op),
			DATE_GET_HOUR(op), DATE_GET_MINUTE(op),
			DATE_GET_SECOND(op)))
	} else {
		baserepr = PyUnicode_FromString(fmt.Sprintf(
			"%s(%d, %d, %d, %d, %d)",
			type_name,
			GET_YEAR(op), GET_MONTH(op), GET_DAY(op),
			DATE_GET_HOUR(op), DATE_GET_MINUTE(op)))
	}
	if !baserepr.IsNULL() && DATE_GET_FOLD(op) != 0 {
		baserepr = append_keyword_fold(ts, baserepr, DATE_GET_FOLD(op))
	}
	if baserepr.IsNULL() || !HASTZINFO(op) {
		return baserepr
	}
	return append_keyword_tzinfo(ts, baserepr, PyDateTime_CAST(op).tzinfo)
}

func datetime_str(ts *ThreadState, op Value) Value {
	return dt_method(ts, op, "isoformat", PyUnicode_FromString(" "))
}

/*[clinic input]
datetime.datetime.isoformat

    sep: unicode_char = 'T'
    timespec: str(c_default="NULL") = "auto"

Return the time formatted according to ISO.

The full format looks like 'YYYY-MM-DD HH:MM:SS.mmmmmm'.
By default, the fractional part is omitted if self.microsecond == 0.

If self.tzinfo is not None, the UTC offset is also attached, giving
a full format of 'YYYY-MM-DD HH:MM:SS.mmmmmm+HH:MM'.

Optional argument sep specifies the separator between date and
time, default 'T'.

The optional argument timespec specifies the number of additional
terms of the time to include. Valid options are 'auto', 'hours',
'minutes', 'seconds', 'milliseconds' and 'microseconds'.
[clinic start generated code]*/

const datetime_datetime_isoformat__doc__ = "isoformat($self, /, sep='T', timespec='auto')\n" +
	"--\n" +
	"\n" +
	"Return the time formatted according to ISO.\n" +
	"\n" +
	"The full format looks like 'YYYY-MM-DD HH:MM:SS.mmmmmm'.\n" +
	"By default, the fractional part is omitted if self.microsecond == 0.\n" +
	"\n" +
	"If self.tzinfo is not None, the UTC offset is also attached, giving\n" +
	"a full format of 'YYYY-MM-DD HH:MM:SS.mmmmmm+HH:MM'.\n" +
	"\n" +
	"Optional argument sep specifies the separator between date and\n" +
	"time, default 'T'.\n" +
	"\n" +
	"The optional argument timespec specifies the number of additional\n" +
	"terms of the time to include. Valid options are 'auto', 'hours',\n" +
	"'minutes', 'seconds', 'milliseconds' and 'microseconds'."

// datetime_datetime_isoformat_parser is the parser of
// datetime.isoformat's arguments that Argument Clinic generates.
var datetime_datetime_isoformat_parser = _PyArg_Parser{
	keywords: []string{"sep", "timespec"},
	fname:    "isoformat",
}

// datetime_datetime_isoformat is the parsing of datetime.isoformat's
// arguments that Argument Clinic generates.
func datetime_datetime_isoformat(ts *ThreadState, op Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [2]Value
	sep := int('T')
	timespec := "auto" // orochi: C's NULL, which means "auto" too

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &datetime_datetime_isoformat_parser,
		/*minpos*/ 0 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	args = dt_args(args, argsbuf[:])
	if !args[0].IsNULL() {
		if !PyUnicode_Check(args[0]) {
			_PyArg_BadArgument(ts, "isoformat", "argument 'sep'", "a unicode character", args[0])
			goto exit
		}
		if PyUnicode_GET_LENGTH(asStr(args[0])) != 1 {
			PyErr_Format(ts, PyExc_TypeError,
				"isoformat(): argument 'sep' must be a unicode character, "+
					"not a string of length %zd",
				PyUnicode_GET_LENGTH(asStr(args[0])))
			goto exit
		}
		sep = int(PyUnicode_READ_CHAR(asStr(args[0]), 0))
	}
	if !args[1].IsNULL() {
		if !PyUnicode_Check(args[1]) {
			_PyArg_BadArgument(ts, "isoformat", "argument 'timespec'", "str", args[1])
			goto exit
		}
		var ok bool
		timespec, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[1]))
		if !ok {
			goto exit
		}
		if strings.IndexByte(timespec, 0) != -1 {
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			goto exit
		}
	}
	return_value = datetime_datetime_isoformat_impl(ts, op, sep, timespec)

exit:
	return return_value
}

// datetime_datetime_isoformat_impl is datetime.isoformat's
// implementation.
func datetime_datetime_isoformat_impl(ts *ThreadState, op Value, sep int, timespec string) Value {
	self := PyDateTime_CAST(op)

	var result Value
	us := DATE_GET_MICROSECOND(op)
	specs := [...]struct{ name, format string }{
		{"hours", "%04d-%02d-%02d%c%02d"},
		{"minutes", "%04d-%02d-%02d%c%02d:%02d"},
		{"seconds", "%04d-%02d-%02d%c%02d:%02d:%02d"},
		{"milliseconds", "%04d-%02d-%02d%c%02d:%02d:%02d.%03d"},
		{"microseconds", "%04d-%02d-%02d%c%02d:%02d:%02d.%06d"},
	}
	var given_spec int

	if timespec == "auto" {
		if us == 0 {
			/* seconds */
			given_spec = 2
		} else {
			/* microseconds */
			given_spec = 4
		}
	} else {
		for given_spec = 0; given_spec < len(specs); given_spec++ {
			if timespec == specs[given_spec].name {
				if given_spec == 3 {
					us = us / 1000
				}
				break
			}
		}
	}

	if given_spec == len(specs) {
		PyErr_Format(ts, PyExc_ValueError, "Unknown timespec value")
		return NULL
	}
	fargs := []any{GET_YEAR(op), GET_MONTH(op), GET_DAY(op), sep, DATE_GET_HOUR(op)}
	if given_spec >= 1 {
		fargs = append(fargs, DATE_GET_MINUTE(op))
	}
	if given_spec >= 2 {
		fargs = append(fargs, DATE_GET_SECOND(op))
	}
	if given_spec >= 3 {
		fargs = append(fargs, us)
	}
	result = PyUnicode_FromFormat(ts, specs[given_spec].format, fargs...)

	if result.IsNULL() || !self.hastzinfo {
		return result
	}

	/* We need to append the UTC offset. */
	buffer, ok := format_utcoffset(ts, ":", self.tzinfo, op)
	if !ok {
		return NULL
	}
	return PyUnicode_Concat(ts, result, PyUnicode_FromString(buffer))
}

func datetime_ctime(ts *ThreadState, op Value) Value {
	return format_ctime(ts, op,
		DATE_GET_HOUR(op),
		DATE_GET_MINUTE(op),
		DATE_GET_SECOND(op))
}

/* Miscellaneous methods. */

func flip_fold(ts *ThreadState, dt Value) Value {
	return new_datetime_ex2(ts, GET_YEAR(dt),
		GET_MONTH(dt),
		GET_DAY(dt),
		DATE_GET_HOUR(dt),
		DATE_GET_MINUTE(dt),
		DATE_GET_SECOND(dt),
		DATE_GET_MICROSECOND(dt),
		GET_DT_TZINFO(dt),
		1-DATE_GET_FOLD(dt),
		Py_TYPE(dt))
}

func get_flip_fold_offset(ts *ThreadState, dt Value) Value {
	flip_dt := flip_fold(ts, dt)
	if flip_dt.IsNULL() {
		return NULL
	}
	return datetime_utcoffset(ts, flip_dt)
}

/* PEP 495 exception: Whenever one or both of the operands in
 * inter-zone comparison is such that its utcoffset() depends
 * on the value of its fold attribute, the result is False.
 *
 * Return 1 if exception applies, 0 if not,  and -1 on error.
 */
func pep495_eq_exception(ts *ThreadState, self, other, offset_self, offset_other Value) int {
	flip_offset := get_flip_fold_offset(ts, self)
	if flip_offset.IsNULL() {
		return -1
	}
	if !Is(flip_offset, offset_self) &&
		delta_cmp(flip_offset, offset_self) != 0 {
		return 1
	}

	flip_offset = get_flip_fold_offset(ts, other)
	if flip_offset.IsNULL() {
		return -1
	}
	if !Is(flip_offset, offset_other) &&
		delta_cmp(flip_offset, offset_other) != 0 {
		return 1
	}
	return 0
}

func datetime_richcompare(ts *ThreadState, self, other Value, op int) Value {
	var result Value
	var offset1, offset2 Value
	var diff int

	if !PyDateTime_Check(other) {
		return Py_NotImplemented
	}

	if Is(GET_DT_TZINFO(self), GET_DT_TZINFO(other)) {
		diff = bytes.Compare(PyDateTime_CAST(self).data[:], PyDateTime_CAST(other).data[:])
		return diff_to_bool(diff, op)
	}
	offset1 = datetime_utcoffset(ts, self)
	if offset1.IsNULL() {
		return NULL
	}
	offset2 = datetime_utcoffset(ts, other)
	if offset2.IsNULL() {
		return NULL
	}
	/* If they're both naive, or both aware and have the same offsets,
	 * we get off cheap.  Note that if they're both naive, offset1 ==
	 * offset2 == Py_None at this point.
	 */
	if Is(offset1, offset2) ||
		(PyDelta_Check(offset1) && PyDelta_Check(offset2) &&
			delta_cmp(offset1, offset2) == 0) {
		diff = bytes.Compare(PyDateTime_CAST(self).data[:], PyDateTime_CAST(other).data[:])
		if (op == Py_EQ || op == Py_NE) && diff == 0 {
			ex := pep495_eq_exception(ts, self, other, offset1, offset2)
			if ex == -1 {
				return NULL
			}
			if ex != 0 {
				diff = 1
			}
		}
		result = diff_to_bool(diff, op)
	} else if !Is(offset1, Py_None) && !Is(offset2, Py_None) {
		delta := datetime_subtract(ts, self, other)
		if delta.IsNULL() {
			return NULL
		}
		diff = GET_TD_DAYS(delta)
		if diff == 0 {
			diff = GET_TD_SECONDS(delta) |
				GET_TD_MICROSECONDS(delta)
		}
		if (op == Py_EQ || op == Py_NE) && diff == 0 {
			ex := pep495_eq_exception(ts, self, other, offset1, offset2)
			if ex == -1 {
				return NULL
			}
			if ex != 0 {
				diff = 1
			}
		}
		result = diff_to_bool(diff, op)
	} else if op == Py_EQ {
		result = Py_False
	} else if op == Py_NE {
		result = Py_True
	} else {
		PyErr_SetString(ts, PyExc_TypeError,
			"can't compare offset-naive and "+
				"offset-aware datetimes")
	}
	return result
}

func datetime_hash(ts *ThreadState, op Value) Py_hash_t {
	self := PyDateTime_CAST(op)
	hash := atomic.LoadInt64(&self.hashcode)
	if hash == -1 {
		var offset, self0 Value
		if DATE_GET_FOLD(op) != 0 {
			self0 = new_datetime_ex2(ts, GET_YEAR(op),
				GET_MONTH(op),
				GET_DAY(op),
				DATE_GET_HOUR(op),
				DATE_GET_MINUTE(op),
				DATE_GET_SECOND(op),
				DATE_GET_MICROSECOND(op),
				GET_DT_TZINFO(op),
				0, Py_TYPE(op))
			if self0.IsNULL() {
				return -1
			}
		} else {
			self0 = op
		}
		offset = datetime_utcoffset(ts, self0)

		if offset.IsNULL() {
			return -1
		}

		/* Reduce this to a hash of another object. */
		if Is(offset, Py_None) {
			hash = generic_hash(self.data[:_PyDateTime_DATETIME_DATASIZE])
			atomic.StoreInt64(&self.hashcode, hash)
		} else {
			days := ymd_to_ord(GET_YEAR(op),
				GET_MONTH(op),
				GET_DAY(op))
			seconds := DATE_GET_HOUR(op)*3600 +
				DATE_GET_MINUTE(op)*60 +
				DATE_GET_SECOND(op)
			temp1 := new_delta(ts, days, seconds,
				DATE_GET_MICROSECOND(op),
				true)
			if temp1.IsNULL() {
				return -1
			}
			temp2 := delta_subtract(ts, temp1, offset)
			if temp2.IsNULL() {
				return -1
			}
			hash = PyObject_Hash(ts, temp2)
			atomic.StoreInt64(&self.hashcode, hash)
		}
	}
	return hash
}

const datetime_datetime_replace__doc__ = "replace($self, /, year=unchanged, month=unchanged, day=unchanged,\n" +
	"        hour=unchanged, minute=unchanged, second=unchanged,\n" +
	"        microsecond=unchanged, tzinfo=unchanged, *, fold=unchanged)\n" +
	"--\n" +
	"\n" +
	"Return datetime with new specified fields."

var datetime_datetime_replace_parser = _PyArg_Parser{
	keywords: []string{"year", "month", "day", "hour", "minute", "second", "microsecond", "tzinfo", "fold"},
	fname:    "replace",
}

func datetime_datetime_replace(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	var argsbuf [9]Value
	nargs := builtinNargs(args, kwnames)
	year := GET_YEAR(self)
	month := GET_MONTH(self)
	day := GET_DAY(self)
	hour := DATE_GET_HOUR(self)
	minute := DATE_GET_MINUTE(self)
	second := DATE_GET_SECOND(self)
	microsecond := DATE_GET_MICROSECOND(self)
	tzinfo := GET_DT_TZINFO(self)
	fold := DATE_GET_FOLD(self)

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &datetime_datetime_replace_parser,
		0, 8, 0, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	args = dt_args(args, argsbuf[:])
	ints := [...]*int{&year, &month, &day, &hour, &minute, &second, &microsecond}
	for i, p := range ints {
		if !args[i].IsNULL() {
			*p = PyLong_AsInt(ts, args[i])
			if *p == -1 && PyErr_Occurred(ts) != nil {
				return NULL
			}
		}
	}
	if !args[7].IsNULL() {
		tzinfo = args[7]
	}
	if !args[8].IsNULL() {
		fold = PyLong_AsInt(ts, args[8])
		if fold == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
	}
	return new_datetime_subclass_fold_ex(ts, year, month, day, hour, minute,
		second, microsecond, tzinfo, fold, typeValue(Py_TYPE(self)))
}

func local_timezone_from_timestamp(ts *ThreadState, timestamp time_t) Value {
	var local_time_tm tm
	var nameo Value

	if _PyTime_localtime(ts, timestamp, &local_time_tm) != 0 {
		return NULL
	}
	zone := local_time_tm.tm_zone
	hasZone := true
	delta := new_delta(ts, 0, int(local_time_tm.tm_gmtoff), 0, true)
	if runtime.GOOS == "windows" {
		// orochi: HAVE_STRUCT_TM_TM_ZONE is not defined on Windows, where C
		// takes the offset from the difference of local and UTC time and
		// the name from strftime("%Z").
		var utc_time_tm tm
		local_time := new_datetime(ts, local_time_tm.tm_year+1900,
			local_time_tm.tm_mon+1,
			local_time_tm.tm_mday,
			local_time_tm.tm_hour,
			local_time_tm.tm_min,
			local_time_tm.tm_sec, 0, Py_None, 0)
		if local_time.IsNULL() {
			return NULL
		}
		if _PyTime_gmtime(ts, timestamp, &utc_time_tm) != 0 {
			return NULL
		}
		utc_time := new_datetime(ts, utc_time_tm.tm_year+1900,
			utc_time_tm.tm_mon+1,
			utc_time_tm.tm_mday,
			utc_time_tm.tm_hour,
			utc_time_tm.tm_min,
			utc_time_tm.tm_sec, 0, Py_None, 0)
		if utc_time.IsNULL() {
			return NULL
		}
		delta = datetime_subtract(ts, local_time, utc_time)
	}
	if delta.IsNULL() {
		return NULL
	}
	if hasZone {
		nameo = time_decode_locale(ts, zone)
		if nameo.IsNULL() {
			return NULL
		}
	}
	return new_timezone(ts, delta, nameo)
}

func local_timezone(ts *ThreadState, utc_time Value) Value {
	st := datetime_get_state(ts)

	delta := datetime_subtract(ts, utc_time, st.epoch)
	if delta.IsNULL() {
		return NULL
	}

	one_second := new_delta(ts, 0, 1, 0, false)
	if one_second.IsNULL() {
		return NULL
	}
	seconds := divide_timedelta_timedelta(ts, delta, one_second)
	if seconds.IsNULL() {
		return NULL
	}
	timestamp := _PyLong_AsTime_t(ts, seconds)
	if timestamp == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return local_timezone_from_timestamp(ts, timestamp)
}

func local_timezone_from_local(ts *ThreadState, local_dt Value) Value {
	fold := DATE_GET_FOLD(local_dt)
	seconds := local_to_seconds(ts, GET_YEAR(local_dt),
		GET_MONTH(local_dt),
		GET_DAY(local_dt),
		DATE_GET_HOUR(local_dt),
		DATE_GET_MINUTE(local_dt),
		DATE_GET_SECOND(local_dt),
		fold)
	if seconds == -1 {
		return NULL
	}
	seconds2 := local_to_seconds(ts, GET_YEAR(local_dt),
		GET_MONTH(local_dt),
		GET_DAY(local_dt),
		DATE_GET_HOUR(local_dt),
		DATE_GET_MINUTE(local_dt),
		DATE_GET_SECOND(local_dt),
		1-fold)
	if seconds2 == -1 {
		return NULL
	}
	/* Detect gap */
	if seconds2 != seconds && (seconds2 > seconds) == (fold != 0) {
		seconds = seconds2
	}

	/* XXX: add bounds check */
	timestamp := time_t(seconds - dt_epoch)
	return local_timezone_from_timestamp(ts, timestamp)
}

/*[clinic input]
datetime.datetime.astimezone

    tz: object = None

Convert to local time in new timezone tz.
[clinic start generated code]*/

const datetime_datetime_astimezone__doc__ = "astimezone($self, /, tz=None)\n" +
	"--\n" +
	"\n" +
	"Convert to local time in new timezone tz."

// datetime_datetime_astimezone_parser is the parser of
// datetime.astimezone's argument that Argument Clinic generates.
var datetime_datetime_astimezone_parser = _PyArg_Parser{
	keywords: []string{"tz"},
	fname:    "astimezone",
}

// datetime_datetime_astimezone is the parsing of datetime.astimezone's
// argument that Argument Clinic generates.
func datetime_datetime_astimezone(ts *ThreadState, op Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	tzinfo := Py_None

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &datetime_datetime_astimezone_parser,
		/*minpos*/ 0 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	args = dt_args(args, argsbuf[:])
	if !args[0].IsNULL() {
		tzinfo = args[0]
	}
	return_value = datetime_datetime_astimezone_impl(ts, op, tzinfo)

exit:
	return return_value
}

// datetime_datetime_astimezone_impl is datetime.astimezone's
// implementation.
func datetime_datetime_astimezone_impl(ts *ThreadState, op, tzinfo Value) Value {
	self := PyDateTime_CAST(op)
	var offset Value
	var self_tzinfo Value

	if check_tzinfo_subclass(ts, tzinfo) == -1 {
		return NULL
	}

	naive := !self.hastzinfo || Is(self.tzinfo, Py_None)
	for {
		if naive {
			// C's label "naive": local_timezone_from_local, then the checks again.
			self_tzinfo = local_timezone_from_local(ts, op)
			if self_tzinfo.IsNULL() {
				return NULL
			}
		} else {
			self_tzinfo = self.tzinfo
		}

		/* Conversion to self's own time zone is a NOP. */
		if Is(self_tzinfo, tzinfo) {
			return op
		}

		/* Convert self to UTC. */
		offset = call_utcoffset(ts, self_tzinfo, op)
		if offset.IsNULL() {
			return NULL
		} else if Is(offset, Py_None) {
			naive = true
			continue
		}
		break
	}
	if !PyDelta_Check(offset) {
		PyErr_Format(ts, PyExc_TypeError, "utcoffset() returned %T,"+
			" expected timedelta or None", offset)
		return NULL
	}
	/* result = self - offset */
	resultv := add_datetime_timedelta(ts, op, offset, -1)
	if resultv.IsNULL() {
		return NULL
	}
	result := PyDateTime_CAST(resultv)

	/* Make sure result is aware and UTC. */
	if !result.hastzinfo {
		resultv = new_datetime_ex2(ts, GET_YEAR(resultv),
			GET_MONTH(resultv),
			GET_DAY(resultv),
			DATE_GET_HOUR(resultv),
			DATE_GET_MINUTE(resultv),
			DATE_GET_SECOND(resultv),
			DATE_GET_MICROSECOND(resultv),
			CONST_UTC(),
			DATE_GET_FOLD(resultv),
			Py_TYPE(resultv))
		if resultv.IsNULL() {
			return NULL
		}
		result = PyDateTime_CAST(resultv)
	} else {
		/* Result is already aware - just replace tzinfo. */
		result.tzinfo = CONST_UTC()
	}

	/* Attach new tzinfo and let fromutc() do the rest. */
	if Is(tzinfo, Py_None) {
		tzinfo = local_timezone(ts, resultv)
		if tzinfo.IsNULL() {
			return NULL
		}
	}
	result.tzinfo = tzinfo

	return dt_method(ts, tzinfo, "fromutc", resultv)
}

func datetime_timetuple(ts *ThreadState, op Value) Value {
	self := PyDateTime_CAST(op)
	dstflag := -1

	if self.hastzinfo && !Is(self.tzinfo, Py_None) {
		dst := call_dst(ts, self.tzinfo, op)
		if dst.IsNULL() {
			return NULL
		}

		if !Is(dst, Py_None) {
			dstflag = delta_bool(ts, dst)
		}
	}
	return build_struct_time(ts, GET_YEAR(op),
		GET_MONTH(op),
		GET_DAY(op),
		DATE_GET_HOUR(op),
		DATE_GET_MINUTE(op),
		DATE_GET_SECOND(op),
		dstflag)
}

func local_to_seconds(ts *ThreadState, year, month, day, hour, minute, second, fold int) int64 {
	var a, b, u1, u2, t1, t2, lt int64
	t := utc_to_seconds(ts, year, month, day, hour, minute, second)
	/* Our goal is to solve t = local(u) for u. */
	lt = local(ts, t)
	if lt == -1 {
		return -1
	}
	a = lt - t
	u1 = t - a
	t1 = local(ts, u1)
	if t1 == -1 {
		return -1
	}
	if t1 == t {
		/* We found one solution, but it may not be the one we need.
		 * Look for an earlier solution (if `fold` is 0), or a
		 * later one (if `fold` is 1). */
		if fold != 0 {
			u2 = u1 + max_fold_seconds
		} else {
			u2 = u1 - max_fold_seconds
		}
		lt = local(ts, u2)
		if lt == -1 {
			return -1
		}
		b = lt - u2
		if a == b {
			return u1
		}
	} else {
		b = t1 - u1
	}
	u2 = t - b
	t2 = local(ts, u2)
	if t2 == -1 {
		return -1
	}
	if t2 == t {
		return u2
	}
	if t1 == t {
		return u1
	}
	/* We have found both offsets a and b, but neither t - a nor t - b is
	 * a solution.  This means t is in the gap. */
	if fold != 0 {
		return min(u1, u2)
	}
	return max(u1, u2)
}

/* date(1970,1,1).toordinal() == 719163 */
const EPOCH_SECONDS = 719163 * 24 * 60 * 60

func datetime_timestamp(ts *ThreadState, op Value) Value {
	self := PyDateTime_CAST(op)

	if self.hastzinfo && !Is(self.tzinfo, Py_None) {
		st := datetime_get_state(ts)

		delta := datetime_subtract(ts, op, st.epoch)
		if delta.IsNULL() {
			return NULL
		}
		return delta_total_seconds(ts, delta)
	}
	seconds := local_to_seconds(ts, GET_YEAR(op),
		GET_MONTH(op),
		GET_DAY(op),
		DATE_GET_HOUR(op),
		DATE_GET_MINUTE(op),
		DATE_GET_SECOND(op),
		DATE_GET_FOLD(op))
	if seconds == -1 {
		return NULL
	}
	return PyFloat_FromDouble(float64(seconds-EPOCH_SECONDS) +
		float64(DATE_GET_MICROSECOND(op))/1e6)
}

func datetime_getdate(ts *ThreadState, op Value) Value {
	return new_date(ts, GET_YEAR(op),
		GET_MONTH(op),
		GET_DAY(op))
}

func datetime_gettime(ts *ThreadState, op Value) Value {
	return new_time(ts, DATE_GET_HOUR(op),
		DATE_GET_MINUTE(op),
		DATE_GET_SECOND(op),
		DATE_GET_MICROSECOND(op),
		Py_None,
		DATE_GET_FOLD(op))
}

func datetime_gettimetz(ts *ThreadState, op Value) Value {
	return new_time(ts, DATE_GET_HOUR(op),
		DATE_GET_MINUTE(op),
		DATE_GET_SECOND(op),
		DATE_GET_MICROSECOND(op),
		GET_DT_TZINFO(op),
		DATE_GET_FOLD(op))
}

func datetime_utctimetuple(ts *ThreadState, op Value) Value {
	var utcself Value

	tzinfo := GET_DT_TZINFO(op)
	if Is(tzinfo, Py_None) {
		utcself = op
	} else {
		offset := call_utcoffset(ts, tzinfo, op)
		if offset.IsNULL() {
			return NULL
		}
		if Is(offset, Py_None) {
			utcself = op
		} else {
			utcself = add_datetime_timedelta(ts, op, offset, -1)
			if utcself.IsNULL() {
				return NULL
			}
		}
	}
	y := GET_YEAR(utcself)
	m := GET_MONTH(utcself)
	d := GET_DAY(utcself)
	hh := DATE_GET_HOUR(utcself)
	mm := DATE_GET_MINUTE(utcself)
	ss := DATE_GET_SECOND(utcself)

	return build_struct_time(ts, y, m, d, hh, mm, ss, 0)
}

/* Pickle support, a simple use of __reduce__. */

/* Let basestate be the non-tzinfo data string.
 * If tzinfo is None, this returns (basestate,), else (basestate, tzinfo).
 * So it's a tuple in any (non-error) case.
 * __getstate__ isn't exposed.
 */
func datetime_getstate(self *PyDateTime_DateTime, proto int) Value {
	basestate := bytes.Clone(self.data[:_PyDateTime_DATETIME_DATASIZE])
	if proto > 3 && self.fold != 0 {
		/* Set the first bit of the third byte */
		basestate[2] |= 1 << 7
	}
	bs := PyBytes_FromStringAndSize(string(basestate))
	if !self.hastzinfo || Is(self.tzinfo, Py_None) {
		return PyTuple_Pack(bs)
	}
	return PyTuple_Pack(bs, self.tzinfo)
}

/*[clinic input]
datetime.datetime.__reduce_ex__

    proto: int
    /
[clinic start generated code]*/

const datetime_datetime___reduce_ex____doc__ = "__reduce_ex__($self, proto, /)\n" +
	"--\n" +
	"\n"

// datetime_datetime___reduce_ex__ is the parsing of
// datetime.__reduce_ex__'s argument that Argument Clinic generates.
func datetime_datetime___reduce_ex__(ts *ThreadState, op, arg Value) Value {
	return_value := NULL
	var proto int

	proto = PyLong_AsInt(ts, arg)
	if proto == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = datetime_datetime___reduce_ex___impl(ts, op, proto)

exit:
	return return_value
}

// datetime_datetime___reduce_ex___impl is datetime.__reduce_ex__'s
// implementation.
func datetime_datetime___reduce_ex___impl(ts *ThreadState, op Value, proto int) Value {
	self := PyDateTime_CAST(op)
	return PyTuple_Pack(typeValue(Py_TYPE(op)), datetime_getstate(self, proto))
}

/*[clinic input]
datetime.datetime.__reduce__
[clinic start generated code]*/

const datetime_datetime___reduce____doc__ = "__reduce__($self, /)\n" +
	"--\n" +
	"\n"

// datetime_datetime___reduce___impl is datetime.__reduce__'s
// implementation.
func datetime_datetime___reduce___impl(ts *ThreadState, op Value) Value {
	self := PyDateTime_CAST(op)
	return PyTuple_Pack(typeValue(Py_TYPE(op)), datetime_getstate(self, 2))
}

var datetime_methods = []PyMethodDef{
	/* Class methods: */

	{MlName: "now", MlMeth: datetime_datetime_now, MlFlags: METH_FASTCALL | METH_KEYWORDS | METH_CLASS,
		MlDoc: datetime_datetime_now__doc__},

	{MlName: "utcnow", MlMeth: datetime_utcnow,
		MlFlags: METH_NOARGS | METH_CLASS,
		MlDoc:   datetime_datetime_utcnow__doc__},

	{MlName: "fromtimestamp", MlMeth: methFastcallKw(datetime_datetime_fromtimestamp),
		MlFlags: METH_FASTCALL | METH_KEYWORDS | METH_CLASS,
		MlDoc:   datetime_datetime_fromtimestamp__doc__},

	{MlName: "utcfromtimestamp", MlMeth: methO(datetime_datetime_utcfromtimestamp_impl),
		MlFlags: METH_O | METH_CLASS,
		MlDoc:   datetime_datetime_utcfromtimestamp__doc__},

	{MlName: "strptime", MlMeth: methFastcall(datetime_datetime_strptime),
		MlFlags: METH_FASTCALL | METH_CLASS,
		MlDoc:   datetime_datetime_strptime__doc__},

	{MlName: "combine", MlMeth: methFastcallKw(datetime_datetime_combine),
		MlFlags: METH_FASTCALL | METH_KEYWORDS | METH_CLASS,
		MlDoc:   datetime_datetime_combine__doc__},

	{MlName: "fromisoformat", MlMeth: datetime_fromisoformat,
		MlFlags: METH_O | METH_CLASS,
		MlDoc:   datetime_datetime_fromisoformat__doc__},

	/* Instance methods: */

	{MlName: "date", MlMeth: datetime_getdate, MlFlags: METH_NOARGS,
		MlDoc: "Return date object with same year, month and day."},

	{MlName: "time", MlMeth: datetime_gettime, MlFlags: METH_NOARGS,
		MlDoc: "Return time object with same time but with tzinfo=None."},

	{MlName: "timetz", MlMeth: datetime_gettimetz, MlFlags: METH_NOARGS,
		MlDoc: "Return time object with same time and tzinfo."},

	{MlName: "ctime", MlMeth: datetime_ctime, MlFlags: METH_NOARGS,
		MlDoc: "Return ctime() style string."},

	{MlName: "timetuple", MlMeth: datetime_timetuple, MlFlags: METH_NOARGS,
		MlDoc: "Return time tuple, compatible with time.localtime()."},

	{MlName: "timestamp", MlMeth: datetime_timestamp, MlFlags: METH_NOARGS,
		MlDoc: "Return POSIX timestamp as float."},

	{MlName: "utctimetuple", MlMeth: datetime_utctimetuple, MlFlags: METH_NOARGS,
		MlDoc: "Return UTC time tuple, compatible with time.localtime()."},

	{MlName: "isoformat", MlMeth: methFastcallKw(datetime_datetime_isoformat), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: datetime_datetime_isoformat__doc__},

	{MlName: "utcoffset", MlMeth: datetime_utcoffset, MlFlags: METH_NOARGS,
		MlDoc: "Return self.tzinfo.utcoffset(self)."},

	{MlName: "tzname", MlMeth: datetime_tzname, MlFlags: METH_NOARGS,
		MlDoc: "Return self.tzinfo.tzname(self)."},

	{MlName: "dst", MlMeth: datetime_dst, MlFlags: METH_NOARGS,
		MlDoc: "Return self.tzinfo.dst(self)."},

	{MlName: "replace", MlMeth: datetime_datetime_replace, MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: datetime_datetime_replace__doc__},

	{MlName: "__replace__", MlMeth: datetime_datetime_replace, MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: "__replace__($self, /, **changes)\n--\n\nThe same as replace()."},

	{MlName: "astimezone", MlMeth: methFastcallKw(datetime_datetime_astimezone), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: datetime_datetime_astimezone__doc__},

	{MlName: "__reduce_ex__", MlMeth: methO(datetime_datetime___reduce_ex__), MlFlags: METH_O,
		MlDoc: datetime_datetime___reduce_ex____doc__},

	{MlName: "__reduce__", MlMeth: methNoargs(datetime_datetime___reduce___impl), MlFlags: METH_NOARGS,
		MlDoc: datetime_datetime___reduce____doc__},
}

const datetime_doc = "datetime(year, month, day, hour=0, minute=0, second=0, microsecond=0,\n" +
	"         tzinfo=None, *, fold=0)\n" +
	"--\n" +
	"\n" +
	"A combination of a date and a time.\n" +
	"\n" +
	"The year, month and day arguments are required. tzinfo may be None, or\n" +
	"an instance of a tzinfo subclass. The remaining arguments may be ints."

var datetime_as_number = PyNumberMethods{
	NbAdd:      datetime_add,
	NbSubtract: datetime_subtract,
}

var PyDateTime_DateTimeType TypeObject

/* ---------------------------------------------------------------------------
 * datetime C-API.
 */

// PyDateTime_CAPSULE_NAME is the name of the capsule of the C API.
const PyDateTime_CAPSULE_NAME = "datetime.datetime_CAPI"

// PyDateTime_CAPI is the C API of the module (C's PyDateTime_CAPI of
// datetime.h; orochi: the function pointers are Go functions).
type PyDateTime_CAPI struct {
	/* type objects */
	DateType     *TypeObject
	DateTimeType *TypeObject
	TimeType     *TypeObject
	DeltaType    *TypeObject
	TZInfoType   *TypeObject

	/* singletons */
	TimeZone_UTC Value

	/* constructors */
	Date_FromDate                   func(ts *ThreadState, year, month, day int, typ *TypeObject) Value
	DateTime_FromDateAndTime        func(ts *ThreadState, year, month, day, hour, minute, second, usecond int, tzinfo Value, typ *TypeObject) Value
	Time_FromTime                   func(ts *ThreadState, hour, minute, second, usecond int, tzinfo Value, typ *TypeObject) Value
	Delta_FromDelta                 func(ts *ThreadState, days, seconds, microseconds int, normalize bool, typ *TypeObject) Value
	TimeZone_FromTimeZone           func(ts *ThreadState, offset, name Value) Value
	DateTime_FromTimestamp          func(ts *ThreadState, cls Value, args *TupleObject, kw *DictObject) Value
	Date_FromTimestamp              func(ts *ThreadState, cls Value, args *TupleObject) Value
	DateTime_FromDateAndTimeAndFold func(ts *ThreadState, year, month, day, hour, minute, second, usecond int, tzinfo Value, fold int, typ *TypeObject) Value
	Time_FromTimeAndFold            func(ts *ThreadState, hour, minute, second, usecond int, tzinfo Value, fold int, typ *TypeObject) Value
}

var capi PyDateTime_CAPI

func create_timezone_from_delta(ts *ThreadState, days, sec, ms int, normalize bool) Value {
	delta := new_delta(ts, days, sec, ms, normalize)
	if delta.IsNULL() {
		return NULL
	}
	return create_timezone(ts, delta, NULL)
}

/* ---------------------------------------------------------------------------
 * Module state lifecycle.
 */

// datetime_get_state returns the module state.
func datetime_get_state(ts *ThreadState) *datetime_state {
	return &datetime_st
}

// datetime_init_state is C's init_state without an old module.
func datetime_init_state(ts *ThreadState) int {
	st := &datetime_st

	/* Each module gets its own heap types. */
	st.isocalendar_date_type = &isocal_type

	st.us_per_ms = PyLong_FromLong(1000)
	st.us_per_second = PyLong_FromLong(1000000)
	st.us_per_minute = PyLong_FromLong(60000000)
	st.seconds_per_day = PyLong_FromLong(24 * 3600)

	/* The rest are too big for 32-bit ints, but even
	 * us_per_week fits in 40 bits, so doubles should be exact.
	 */
	st.us_per_hour = PyLong_FromDouble(ts, 3600000000.0)
	st.us_per_day = PyLong_FromDouble(ts, 86400000000.0)
	st.us_per_week = PyLong_FromDouble(ts, 604800000000.0)

	/* Init Unix epoch */
	st.epoch = new_datetime(ts, 1970, 1, 1, 0, 0, 0, 0, CONST_UTC(), 0)
	if st.epoch.IsNULL() {
		return -1
	}

	return 0
}

// datetime_init_types is _PyDateTime_InitTypes: the values in the dicts of
// the types (the types themselves are readied with the other static types).
// CPython runs it for every interpreter when it starts; orochi runs it once,
// when the static types are ready (registerStaticTypeInit), before any
// interpreter copies the templates, so that every interpreter has the
// values before any import and no one writes a template later.
func datetime_init_types(ts *ThreadState) int {
	if datetime_init_state(ts) < 0 {
		return -1
	}

	set := func(typ *TypeObject, name string, value Value) bool {
		if value.IsNULL() {
			return false
		}
		if PyDict_SetItemString(ts, valueOf(typ.TpDict), name, value) < 0 {
			return false
		}
		PyType_Modified(ts, typ)
		return true
	}

	/* timedelta values */
	d := &PyDateTime_DeltaType
	if !set(d, "resolution", new_delta(ts, 0, 0, 1, false)) ||
		!set(d, "min", new_delta(ts, -MAX_DELTA_DAYS, 0, 0, false)) ||
		!set(d, "max", new_delta(ts, MAX_DELTA_DAYS, 24*3600-1, 1000000-1, false)) {
		return -1
	}

	/* date values */
	d = &PyDateTime_DateType
	if !set(d, "min", new_date(ts, 1, 1, 1)) ||
		!set(d, "max", new_date(ts, MAXYEAR, 12, 31)) ||
		!set(d, "resolution", new_delta(ts, 1, 0, 0, false)) {
		return -1
	}

	/* time values */
	d = &PyDateTime_TimeType
	if !set(d, "min", new_time(ts, 0, 0, 0, 0, Py_None, 0)) ||
		!set(d, "max", new_time(ts, 23, 59, 59, 999999, Py_None, 0)) ||
		!set(d, "resolution", new_delta(ts, 0, 0, 1, false)) {
		return -1
	}

	/* datetime values */
	d = &PyDateTime_DateTimeType
	if !set(d, "min", new_datetime(ts, 1, 1, 1, 0, 0, 0, 0, Py_None, 0)) ||
		!set(d, "max", new_datetime(ts, MAXYEAR, 12, 31, 23, 59, 59,
			999999, Py_None, 0)) ||
		!set(d, "resolution", new_delta(ts, 0, 0, 1, false)) {
		return -1
	}

	/* timezone values */
	d = &PyDateTime_TimeZoneType
	if !set(d, "utc", CONST_UTC()) {
		return -1
	}

	/* bpo-37642: These attributes are rounded to the nearest minute for backwards
	 * compatibility, even though the constructor will accept a wider range of
	 * values. This may change in the future.*/

	/* -23:59 */
	if !set(d, "min", create_timezone_from_delta(ts, -1, 60, 0, true)) {
		return -1
	}

	/* +23:59 */
	if !set(d, "max", create_timezone_from_delta(ts, 0, (23*60+59)*60, 0, false)) {
		return -1
	}

	return 0
}

/* ---------------------------------------------------------------------------
 * Module methods and initialization.
 */

func _datetime_exec(ts *ThreadState, module Value) int {
	capi_types := [...]*TypeObject{
		&PyDateTime_DateType,
		&PyDateTime_DateTimeType,
		&PyDateTime_TimeType,
		&PyDateTime_DeltaType,
		&PyDateTime_TZInfoType,
		/* Indirectly, via the utc object. */
		&PyDateTime_TimeZoneType,
	}
	capi_names := [...]string{"date", "datetime", "time", "timedelta", "tzinfo", "timezone"}

	for i, typ := range capi_types {
		if PyModule_AddObjectRef(ts, module, capi_names[i], typeValue(typ)) < 0 {
			return -1
		}
	}

	datetime_get_state(ts)

	/* Add module level attributes */
	if PyModule_AddIntConstant(ts, module, "MINYEAR", MINYEAR) < 0 {
		return -1
	}
	if PyModule_AddIntConstant(ts, module, "MAXYEAR", MAXYEAR) < 0 {
		return -1
	}
	if PyModule_AddObjectRef(ts, module, "UTC", CONST_UTC()) < 0 {
		return -1
	}

	/* At last, set up and add the encapsulated C API */
	capsule := PyCapsule_New(ts, &capi, cstr(PyDateTime_CAPSULE_NAME), nil)
	// (capsule == NULL) is handled by PyModule_Add
	if PyModule_Add(ts, module, "datetime_CAPI", capsule) < 0 {
		return -1
	}

	return 0
}

// datetimemodule is the definition of the _datetime module.
var datetimemodule = PyModuleDef{
	MName:  "_datetime",
	MDoc:   "Fast implementation of the datetime module.",
	MExec:  _datetime_exec,
	MSlots: perInterpreterGILModuleSlots,
}

// PyInit__datetime makes the _datetime module.
func PyInit__datetime(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &datetimemodule)
}

// isocal_type is datetime.IsoCalendarDate (C's isocal_spec; orochi: a
// static type, see the header).
var isocal_type TypeObject

var dateTime_Delta_slots = TypeSlots{
	PyNumberMethods: delta_as_number,
}

var dateTime_Date_slots = TypeSlots{
	PyNumberMethods: date_as_number,
}

var dateTime_DateTime_slots = TypeSlots{
	PyNumberMethods: datetime_as_number,
}

func init() {
	capi = PyDateTime_CAPI{
		DateType:     &PyDateTime_DateType,
		DateTimeType: &PyDateTime_DateTimeType,
		TimeType:     &PyDateTime_TimeType,
		DeltaType:    &PyDateTime_DeltaType,
		TZInfoType:   &PyDateTime_TZInfoType,

		TimeZone_UTC: CONST_UTC(),

		Date_FromDate: func(ts *ThreadState, year, month, day int, typ *TypeObject) Value {
			return new_date_ex(ts, year, month, day, typ)
		},
		DateTime_FromDateAndTime:        new_datetime_ex,
		Time_FromTime:                   new_time_ex,
		Delta_FromDelta:                 new_delta_ex,
		TimeZone_FromTimeZone:           new_timezone,
		DateTime_FromTimestamp:          datetime_fromtimestamp_capi,
		Date_FromTimestamp:              datetime_date_fromtimestamp_capi,
		DateTime_FromDateAndTimeAndFold: new_datetime_ex2,
		Time_FromTimeAndFold:            new_time_ex2,
	}

	PyDateTime_DeltaType = TypeObject{
		TpName:        "datetime.timedelta",
		TpBasicsize:   40, // sizeof(PyDateTime_Delta)
		TpRepr:        delta_repr,
		TypeSlots:     &dateTime_Delta_slots,
		TpHash:        delta_hash,
		TpStr:         delta_str,
		TpGetattro:    PyObject_GenericGetAttr,
		TpFlags:       Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE,
		TpDoc:         delta_new__doc__,
		TpRichcompare: delta_richcompare,
		TpMethods:     delta_methods,
		TpMembers:     delta_members,
		TpNew:         delta_new,
		layout:        layoutOf[PyDateTime_Delta](0),
	}

	PyDateTime_DateType = TypeObject{
		TpName:        "datetime.date",
		TpBasicsize:   32, // sizeof(PyDateTime_Date)
		TpRepr:        date_repr,
		TypeSlots:     &dateTime_Date_slots,
		TpHash:        date_hash,
		TpStr:         date_str,
		TpGetattro:    PyObject_GenericGetAttr,
		TpFlags:       Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE,
		TpDoc:         date_doc,
		TpRichcompare: date_richcompare,
		TpMethods:     date_methods,
		TpGetset:      date_getset,
		TpNew:         date_new,
		layout:        layoutOf[PyDateTime_Date](0),
	}

	PyDateTime_TZInfoType = TypeObject{
		TpName:      "datetime.tzinfo",
		TpBasicsize: 16, // sizeof(PyDateTime_TZInfo)
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE,
		TpDoc:       tzinfo_doc,
		TpMethods:   tzinfo_methods,
		TpNew:       PyType_GenericNew,
		layout:      layoutOf[PyDateTime_TZInfo](0),
	}

	PyDateTime_TimeZoneType = TypeObject{
		TpName:        "datetime.timezone",
		TpBasicsize:   32, // sizeof(PyDateTime_TimeZone)
		TpRepr:        timezone_repr,
		TpHash:        timezone_hash,
		TpStr:         timezone_str,
		TpFlags:       Py_TPFLAGS_DEFAULT,
		TpDoc:         timezone_new__doc__,
		TpRichcompare: timezone_richcompare,
		TpMethods:     timezone_methods,
		TpBase:        &PyDateTime_TZInfoType,
		TpNew:         timezone_new,
		layout:        layoutOf[PyDateTime_TimeZone](0),
	}

	PyDateTime_TimeType = TypeObject{
		TpName:        "datetime.time",
		TpBasicsize:   40, // sizeof(PyDateTime_Time)
		TpRepr:        time_repr,
		TpHash:        time_hash,
		TpStr:         time_str,
		TpGetattro:    PyObject_GenericGetAttr,
		TpFlags:       Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE,
		TpDoc:         dt_time_doc,
		TpRichcompare: time_richcompare,
		TpMethods:     dt_time_methods,
		TpGetset:      time_getset,
		TpNew:         time_new,
		layout:        layoutOf[PyDateTime_Time](0),
	}

	PyDateTime_DateTimeType = TypeObject{
		TpName:        "datetime.datetime",
		TpBasicsize:   48, // sizeof(PyDateTime_DateTime)
		TpRepr:        datetime_repr,
		TypeSlots:     &dateTime_DateTime_slots,
		TpHash:        datetime_hash,
		TpStr:         datetime_str,
		TpGetattro:    PyObject_GenericGetAttr,
		TpFlags:       Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE,
		TpDoc:         datetime_doc,
		TpRichcompare: datetime_richcompare,
		TpMethods:     datetime_methods,
		TpGetset:      datetime_getset,
		TpBase:        &PyDateTime_DateType,
		TpNew:         datetime_new,
		layout:        layoutOf[PyDateTime_DateTime](0),
	}

	isocal_type = TypeObject{
		TpName:      "datetime.IsoCalendarDate",
		specSlots:   true,
		TpBasicsize: 40, // sizeof(PyDateTime_IsoCalendarDate)
		TpRepr:      iso_calendar_date_repr,
		TpDoc:       iso_calendar_date__doc__,
		TpMethods:   iso_calendar_date_methods,
		TpGetset:    iso_calendar_date_getset,
		TpBase:      &PyTuple_Type,
		TpNew:       iso_calendar_date_new,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_IMMUTABLETYPE,
		layout: layoutOf[PyDateTime_IsoCalendarDate](0),
	}

	// The static objects of C (zero_delta, utc_timezone).
	zero_delta = PyDateTime_Delta{Object: Object{ObType: &PyDateTime_DeltaType}, hashcode: -1}
	utc_timezone = PyDateTime_TimeZone{Object: Object{ObType: &PyDateTime_TimeZoneType},
		offset: valueOf(&zero_delta)}

	// Bases classes must be readied before subclasses.
	registerStaticType(&PyDateTime_DateType)
	registerStaticType(&PyDateTime_DateTimeType)
	registerStaticType(&PyDateTime_TimeType)
	registerStaticType(&PyDateTime_DeltaType)
	registerStaticType(&PyDateTime_TZInfoType)
	registerStaticType(&PyDateTime_TimeZoneType)
	registerStaticType(&isocal_type)
	registerStaticTypeInit(datetime_init_types)

	PyImport_AppendInittab("_datetime", PyInit__datetime)
}

var datetime_fromtimestamp_capi_keywords = []string{"timestamp", "tz"}

// datetime_fromtimestamp_capi is a wrapper for API compatibility with the
// public C API (C's datetime_datetime_fromtimestamp_capi).
func datetime_fromtimestamp_capi(ts *ThreadState, cls Value, args *TupleObject, kw *DictObject) Value {
	var timestamp Value
	tzinfo := Py_None

	if !PyArg_ParseTupleAndKeywords(ts, args, kw, "O|O:fromtimestamp",
		datetime_fromtimestamp_capi_keywords, &timestamp, &tzinfo) {
		return NULL
	}
	return datetime_datetime_fromtimestamp_impl(ts, cls, timestamp, tzinfo)
}
