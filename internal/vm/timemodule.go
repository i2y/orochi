// The time module: a translation of Modules/timemodule.c and
// Modules/clinic/timemodule.c.h of CPython 3.15.3. The parts that differ by
// platform are in timemodule_unix.go, timemodule_darwin.go,
// timemodule_linux.go and timemodule_windows.go; the C library's local time
// and strftime, which the module calls, are translated in timemodule_tz.go
// and timemodule_strftime.go (darwin, linux) and timemodule_windows.go.
//
// orochi:
//   - The module state (time_module_state) is the module's Go state
//     (PyModule_SetState), set by time_exec.
//   - C's tm_zone is a pointer, which gettmarg leaves NULL for a tuple; the
//     tm_zone of orochi's struct tm is a string, so a lone NUL, which no C
//     string holds, stands for NULL (tm_zone_NULL).
//   - The integer arithmetic of the struct tm fields wraps as C's int
//     arithmetic does (int32).
//   - pthread_getcpuclockid (HAVE_PTHREAD_GETCPUCLOCKID, which linux
//     defines and darwin does not) is left out: the identifiers of
//     orochi's threads (threading.get_ident()) are not pthread_t values,
//     and a Python thread is a goroutine, which Go runs on any thread.
//   - The clock_gettime(CLOCK_THREAD_CPUTIME_ID) of thread_time() measures
//     the thread that runs the goroutine at the time of the call, which Go
//     may change between calls.
//   - HAVE_CLOCK_GETTIME_RUNTIME (macOS 10.12) always holds, so the
//     branches for older macOS, which remove the clock functions from the
//     module, are left out.
//   - Windows' WinRT branches (MS_WINDOWS without MS_WINDOWS_DESKTOP or
//     MS_WINDOWS_SYSTEM), WASI's, AIX's, Solaris's, VxWorks's, Emscripten's
//     and musl's are left out.

package vm

import (
	"slices"
)

// SEC_TO_NS is pytime.go's: (1000 * 1000 * 1000).

// time_module_state is the state of the time module.
type time_module_state struct {
	struct_time_type *TypeObject
	// times() clock frequency in hertz
	times_base _PyTimeFraction // HAVE_TIMES
	// clock() frequency in hertz
	clock_base _PyTimeFraction // HAVE_CLOCK
}

func get_time_state(module Value) *time_module_state {
	state := asModule(module).mdState
	return state.(*time_module_state)
}

// tm_zone_NULL is the tm_zone of a struct tm whose tm_zone is NULL (see the
// header).
const tm_zone_NULL = "\x00"

// tz_cstring returns the C string at chars[i:]: up to its NUL.
func tz_cstring(chars []byte, i int) string {
	for j := i; j < len(chars); j++ {
		if chars[j] == 0 {
			return string(chars[i:j])
		}
	}
	return string(chars[i:])
}

// btoi is C's conversion of a truth value to an int.
func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

func _PyFloat_FromPyTime(t PyTime_t) Value {
	d := PyTime_AsSecondsDouble(t)
	return PyFloat_FromDouble(d)
}

func time_time(ts *ThreadState, self Value) Value {
	var t PyTime_t
	if PyTime_Time(ts, &t) < 0 {
		return NULL
	}
	return _PyFloat_FromPyTime(t)
}

const time_doc = "time() -> floating-point number\n" +
	"\n" +
	"Return the current time in seconds since the Epoch.\n" +
	"Fractions of a second may be present if the system clock provides them."

func time_time_ns(ts *ThreadState, self Value) Value {
	var t PyTime_t
	if PyTime_Time(ts, &t) < 0 {
		return NULL
	}
	return _PyTime_AsLong(t)
}

const time_ns_doc = "time_ns() -> int\n" +
	"\n" +
	"Return the current time in nanoseconds since the Epoch."

// HAVE_CLOCK

func py_clock(ts *ThreadState, state *time_module_state, tp *PyTime_t, info *_Py_clock_info_t) int {
	base := &state.clock_base

	if info != nil {
		info.implementation = "clock()"
		info.resolution = _PyTimeFraction_Resolution(base)
		info.monotonic = 1
		info.adjustable = 0
	}

	ticks := clock()
	if ticks == -1 {
		PyErr_SetString(ts, PyExc_RuntimeError,
			"the processor time used is not available "+
				"or its value cannot be represented")
		return -1
	}
	*tp = _PyTimeFraction_Mul(ticks, base)
	return 0
}

func time_sleep(ts *ThreadState, self Value, timeout_obj Value) Value {
	if PySys_Audit(ts, "time.sleep", timeout_obj) < 0 {
		return NULL
	}

	var timeout PyTime_t
	if _PyTime_FromSecondsObject(ts, &timeout, timeout_obj, _PyTime_ROUND_TIMEOUT) != 0 {
		return NULL
	}
	if timeout < 0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"sleep length must be non-negative")
		return NULL
	}
	if pysleep(ts, timeout) != 0 {
		return NULL
	}
	return Py_None
}

const sleep_doc = "sleep(seconds)\n" +
	"\n" +
	"Delay execution for a given number of seconds.  The argument may be\n" +
	"a floating-point number for subsecond precision."

var struct_time_type_fields = []PyStructSequence_Field{
	{"tm_year", "year, for example, 1993"},
	{"tm_mon", "month of year, range [1, 12]"},
	{"tm_mday", "day of month, range [1, 31]"},
	{"tm_hour", "hours, range [0, 23]"},
	{"tm_min", "minutes, range [0, 59]"},
	{"tm_sec", "seconds, range [0, 61])"},
	{"tm_wday", "day of week, range [0, 6], Monday is 0"},
	{"tm_yday", "day of year, range [1, 366]"},
	{"tm_isdst", "1 if summer time is in effect, 0 if not, and -1 if unknown"},
	{"tm_zone", "abbreviation of timezone name"},
	{"tm_gmtoff", "offset from UTC in seconds"},
}

var struct_time_type_desc = PyStructSequence_Desc{
	"time.struct_time",
	"The time value as returned by gmtime(), localtime(), and strptime(), and\n" +
		" accepted by asctime(), mktime() and strftime().  May be considered as a\n" +
		" sequence of 9 integers.\n\n" +
		" Note that several fields' values are not the same as those defined by\n" +
		" the C language standard for struct tm.  For example, the value of the\n" +
		" field tm_year is the actual year, not year - 1900.  See individual\n" +
		" fields' descriptions for details.",
	struct_time_type_fields,
	9,
}

// tmtotuple returns the struct_time of *p. orochi: HAVE_STRUCT_TM_TM_ZONE
// is defined on darwin and linux, and not on Windows, whose callers pass
// the zone and the offset (zone and gmtoff, unused elsewhere).
func tmtotuple(ts *ThreadState, state *time_module_state, p *tm, zone string, gmtoff time_t) Value {
	v := PyStructSequence_New(ts, state.struct_time_type)
	if v.IsNULL() {
		return NULL
	}

	SET_ITEM := func(INDEX int, obj Value) bool {
		if obj.IsNULL() {
			return false
		}
		PyStructSequence_SET_ITEM(v, INDEX, obj)
		return true
	}
	SET := func(INDEX int, VAL int32) bool {
		return SET_ITEM(INDEX, PyLong_FromLong(int64(VAL)))
	}

	if !SET(0, int32(p.tm_year)+1900) ||
		!SET(1, int32(p.tm_mon)+1) || /* Want January == 1 */
		!SET(2, int32(p.tm_mday)) ||
		!SET(3, int32(p.tm_hour)) ||
		!SET(4, int32(p.tm_min)) ||
		!SET(5, int32(p.tm_sec)) ||
		!SET(6, (int32(p.tm_wday)+6)%7) || /* Want Monday == 0 */
		!SET(7, int32(p.tm_yday)+1) || /* Want January, 1 == 1 */
		!SET(8, int32(p.tm_isdst)) {
		return NULL
	}
	if HAVE_STRUCT_TM_TM_ZONE {
		if !SET_ITEM(9, time_decode_locale(ts, p.tm_zone)) ||
			!SET_ITEM(10, PyLong_FromLong(p.tm_gmtoff)) {
			return NULL
		}
	} else {
		if !SET_ITEM(9, time_decode_locale(ts, zone)) ||
			!SET_ITEM(10, _PyLong_FromTime_t(gmtoff)) {
			return NULL
		}
	}

	return v
}

/*
Parse arg tuple that can contain an optional float-or-None value;

	format needs to be "|O:name".
	Returns non-zero on success (parallels PyArg_ParseTuple).
*/
func parse_time_t_args(ts *ThreadState, args *TupleObject, format string, pwhen *time_t) bool {
	var ot Value
	var whent time_t

	if !PyArg_ParseTuple(ts, args, format, &ot) {
		return false
	}
	if ot.IsNULL() || Is(ot, Py_None) {
		whent = c_time()
	} else {
		if _PyTime_ObjectToTime_t(ts, ot, &whent, _PyTime_ROUND_FLOOR) == -1 {
			return false
		}
	}
	*pwhen = whent
	return true
}

func time_gmtime(ts *ThreadState, module Value, args *TupleObject) Value {
	var when time_t
	var buf tm

	if !parse_time_t_args(ts, args, "|O:gmtime", &when) {
		return NULL
	}

	ts.errno = 0
	if _PyTime_gmtime(ts, when, &buf) != 0 {
		return NULL
	}

	state := get_time_state(module)
	return tmtotuple(ts, state, &buf, "UTC", 0)
}

const gmtime_doc = "gmtime([seconds]) -> (tm_year, tm_mon, tm_mday, tm_hour, tm_min,\n" +
	"                       tm_sec, tm_wday, tm_yday, tm_isdst)\n" +
	"\n" +
	"Convert seconds since the Epoch to a time tuple expressing UTC (a.k.a.\n" +
	"GMT).  When 'seconds' is not passed in, convert the current time instead.\n" +
	"\n" +
	"If the platform supports the tm_gmtoff and tm_zone, they are available as\n" +
	"attributes only."

func time_localtime(ts *ThreadState, module Value, args *TupleObject) Value {
	var when time_t
	var buf tm

	if !parse_time_t_args(ts, args, "|O:localtime", &when) {
		return NULL
	}
	if _PyTime_localtime(ts, when, &buf) != 0 {
		return NULL
	}

	state := get_time_state(module)
	if HAVE_STRUCT_TM_TM_ZONE {
		return tmtotuple(ts, state, &buf, "", 0)
	}
	{
		local := buf
		zone := localtime_zone(ts, &buf)
		gmtoff := timegm(&buf) - when
		return tmtotuple(ts, state, &local, zone, gmtoff)
	}
}

// timegm is timemodule.c's timegm, for the platforms without one
// (HAVE_TIMEGM undefined: Windows). orochi: its arithmetic is C's int
// arithmetic, which wraps (int32), as MSVC's code does past 2038.
func timegm(p *tm) time_t {
	/* XXX: the following implementation will not work for tm_year < 1970.
	   but it is likely that platforms that don't have timegm do not support
	   negative timestamps anyways. */
	tm_sec, tm_min, tm_hour := int32(p.tm_sec), int32(p.tm_min), int32(p.tm_hour)
	tm_yday, tm_year := int32(p.tm_yday), int32(p.tm_year)
	return time_t(tm_sec + tm_min*60 + tm_hour*3600 + tm_yday*86400 +
		(tm_year-70)*31536000 + ((tm_year-69)/4)*86400 -
		((tm_year-1)/100)*86400 + ((tm_year+299)/400)*86400)
}

const localtime_doc = "localtime([seconds]) -> (tm_year,tm_mon,tm_mday,tm_hour,tm_min,\n" +
	"                          tm_sec,tm_wday,tm_yday,tm_isdst)\n" +
	"\n" +
	"Convert seconds since the Epoch to a time tuple expressing local time.\n" +
	"When 'seconds' is not passed in, convert the current time instead."

/* Convert 9-item tuple to tm structure.  Return 1 on success, set
 * an exception and return 0 on error.
 */
func gettmarg(ts *ThreadState, state *time_module_state, args Value, p *tm, format string) bool {
	var y int

	*p = tm{tm_zone: tm_zone_NULL}

	if !PyTuple_Check(args) {
		PyErr_SetString(ts, PyExc_TypeError,
			"Tuple or struct_time argument required")
		return false
	}

	if !PyArg_ParseTuple(ts, asTuple(args), format,
		&y, &p.tm_mon, &p.tm_mday,
		&p.tm_hour, &p.tm_min, &p.tm_sec,
		&p.tm_wday, &p.tm_yday, &p.tm_isdst) {
		return false
	}

	if y < INT_MIN+1900 {
		PyErr_SetString(ts, PyExc_OverflowError, "year out of range")
		return false
	}

	p.tm_year = y - 1900
	p.tm_mon = int(int32(p.tm_mon) - 1)
	p.tm_wday = int((int32(p.tm_wday) + 1) % 7)
	p.tm_yday = int(int32(p.tm_yday) - 1)
	if HAVE_STRUCT_TM_TM_ZONE {
		if Py_IS_TYPE(args, state.struct_time_type) {
			var item Value
			item = PyStructSequence_GET_ITEM(args, 9)
			if !Is(item, Py_None) {
				// p->tm_zone = (char *)PyUnicode_AsUTF8(item)
				if !PyUnicode_Check(item) {
					PyErr_BadArgument(ts)
					return false
				}
				zone, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(item))
				if !ok {
					return false
				}
				// orochi: a C string ends at its first NUL.
				p.tm_zone = tz_cstring([]byte(zone), 0)
			}
			item = PyStructSequence_GET_ITEM(args, 10)
			if !Is(item, Py_None) {
				p.tm_gmtoff = PyLong_AsLong(ts, item)
				if PyErr_Occurred(ts) != nil {
					return false
				}
			}
		}
	}
	return true
}

/* Check values of the struct tm fields before it is passed to strftime() and
 * asctime().  Return 1 if all values are valid, otherwise set an exception
 * and returns 0.
 */
func checktm(ts *ThreadState, buf *tm) bool {
	/* Checks added to make sure strftime() and asctime() does not crash Python by
	   indexing blindly into some array for a textual representation
	   by some bad index (fixes bug #897625 and #6608).

	   Also support values of zero from Python code for arguments in which
	   that is out of range by forcing that value to the lowest value that
	   is valid (fixed bug #1520914).

	   Valid ranges based on what is allowed in struct tm:

	   - tm_year: [0, max(int)] (1)
	   - tm_mon: [0, 11] (2)
	   - tm_mday: [1, 31]
	   - tm_hour: [0, 23]
	   - tm_min: [0, 59]
	   - tm_sec: [0, 60]
	   - tm_wday: [0, 6] (1)
	   - tm_yday: [0, 365] (2)
	   - tm_isdst: [-max(int), max(int)]

	   (1) gettmarg() handles bounds-checking.
	   (2) Python's acceptable range is one greater than the range in C,
	   thus need to check against automatic decrement by gettmarg().
	*/
	if buf.tm_mon == -1 {
		buf.tm_mon = 0
	} else if buf.tm_mon < 0 || buf.tm_mon > 11 {
		PyErr_SetString(ts, PyExc_ValueError, "month out of range")
		return false
	}
	if buf.tm_mday == 0 {
		buf.tm_mday = 1
	} else if buf.tm_mday < 0 || buf.tm_mday > 31 {
		PyErr_SetString(ts, PyExc_ValueError, "day of month out of range")
		return false
	}
	if buf.tm_hour < 0 || buf.tm_hour > 23 {
		PyErr_SetString(ts, PyExc_ValueError, "hour out of range")
		return false
	}
	if buf.tm_min < 0 || buf.tm_min > 59 {
		PyErr_SetString(ts, PyExc_ValueError, "minute out of range")
		return false
	}
	if buf.tm_sec < 0 || buf.tm_sec > 61 {
		PyErr_SetString(ts, PyExc_ValueError, "seconds out of range")
		return false
	}
	/* tm_wday does not need checking of its upper-bound since taking
	``% 7`` in gettmarg() automatically restricts the range. */
	if buf.tm_wday < 0 {
		PyErr_SetString(ts, PyExc_ValueError, "day of week out of range")
		return false
	}
	if buf.tm_yday == -1 {
		buf.tm_yday = 0
	} else if buf.tm_yday < 0 || buf.tm_yday > 365 {
		PyErr_SetString(ts, PyExc_ValueError, "day of year out of range")
		return false
	}
	return true
}

const STRFTIME_FORMAT_CODES = "Commonly used format codes:\n" +
	"\n" +
	"%Y  Year with century as a decimal number.\n" +
	"%m  Month as a decimal number [01,12].\n" +
	"%d  Day of the month as a decimal number [01,31].\n" +
	"%H  Hour (24-hour clock) as a decimal number [00,23].\n" +
	"%M  Minute as a decimal number [00,59].\n" +
	"%S  Second as a decimal number [00,61].\n" +
	"%z  Time zone offset from UTC.\n" +
	"%a  Locale's abbreviated weekday name.\n" +
	"%A  Locale's full weekday name.\n" +
	"%b  Locale's abbreviated month name.\n" +
	"%B  Locale's full month name.\n" +
	"%c  Locale's appropriate date and time representation.\n" +
	"%I  Hour (12-hour clock) as a decimal number [01,12].\n" +
	"%p  Locale's equivalent of either AM or PM.\n" +
	"\n" +
	"Other codes may be available on your platform.  See documentation for\n" +
	"the C library strftime function.\n"

// HAVE_STRFTIME, HAVE_WCSFTIME: time_char is wchar_t (a rune) and
// format_time is wcsftime.

func time_strftime1(ts *ThreadState, outbuf *[]rune, bufsize *int,
	format []rune, fmtlen int,
	tm *tm) Value {
	var buflen int

	/* I hate these functions that presume you know how big the output
	 * will be ahead of time...
	 */
	for {
		if *bufsize > maxSsize/sizeof_time_char {
			PyErr_NoMemory(ts)
			return NULL
		}
		if cap(*outbuf) < *bufsize {
			*outbuf = make([]rune, *bufsize)
		}
		wcs := (*outbuf)[:*bufsize]
		if _MSC_VER {
			ts.errno = 0
		}
		buflen = wcsftime(ts, wcs, format, tm)
		if _MSC_VER {
			/* VisualStudio .NET 2005 does this properly */
			if buflen == 0 && ts.errno == time_EINVAL {
				PyErr_SetString(ts, PyExc_ValueError, "Invalid format string")
				return NULL
			}
		}
		if buflen == 0 && *bufsize < 256*fmtlen {
			*bufsize += *bufsize
			continue
		}
		/* If the buffer is 256 times as long as the format,
		   it's probably not failing for lack of room!
		   More likely, the format yields an empty result,
		   e.g. an empty format, or %Z when the timezone
		   is unknown. */
		// PyUnicode_FromWideChar(*outbuf, buflen): wcsftime's wide
		// characters are code points (orochi: Windows' UTF-16 too, see
		// timemodule_windows.go).
		return PyUnicode_FromRunes(wcs[:buflen])
	}
}

func time_strftime(ts *ThreadState, module Value, args *TupleObject) Value {
	var tup Value
	var buf tm
	var format_arg Value
	var format_size int
	var format []rune
	bufsize := 1024
	// orochi: the first buffer is on the stack.
	var firstbuf [1024]rune
	outbuf := firstbuf[:0]
	var fmtlen int
	var writer *PyUnicodeWriter
	var i int

	buf = tm{tm_zone: tm_zone_NULL}

	if !PyArg_ParseTuple(ts, args, "U|O:strftime", &format_arg, &tup) {
		return NULL
	}

	state := get_time_state(module)
	if tup.IsNULL() {
		tt := c_time()
		if _PyTime_localtime(ts, tt, &buf) != 0 {
			return NULL
		}
	} else if !gettmarg(ts, state, tup, &buf,
		"iiiiiiiii;strftime(): illegal time tuple argument") ||
		!checktm(ts, &buf) {
		return NULL
	}

	// Some platforms only support a limited range of years.
	//
	// Android works with negative years on the emulator, but fails on some
	// physical devices (#123017).
	if _MSC_VER {
		if int32(buf.tm_year)+1900 < 1 || 9999 < int32(buf.tm_year)+1900 {
			PyErr_SetString(ts, PyExc_ValueError,
				"strftime() requires year in [1; 9999]")
			return NULL
		}
	}

	/* Normalize tm_isdst just in case someone foolishly implements %Z
	   based on the assumption that tm_isdst falls within the range of
	   [-1, 1] */
	if buf.tm_isdst < -1 {
		buf.tm_isdst = -1
	} else if buf.tm_isdst > 1 {
		buf.tm_isdst = 1
	}

	format_size = PyUnicode_GET_LENGTH(asStr(format_arg))
	if format_size > maxSsize/sizeof_time_char-1 {
		PyErr_NoMemory(ts)
		return NULL
	}
	format = make([]rune, format_size+1)
	writer = PyUnicodeWriter_Create(ts, 0)
	if writer == nil {
		goto error
	}
	i = 0
	for i < format_size {
		fmtlen = 0
		for ; i < format_size; i++ {
			c := PyUnicode_READ_CHAR(asStr(format_arg), i)
			if c == 0 || c > 127 {
				break
			}
			format[fmtlen] = c
			fmtlen++
		}
		if fmtlen != 0 {
			format[fmtlen] = 0
			unicode := time_strftime1(ts, &outbuf, &bufsize,
				format[:fmtlen], fmtlen, &buf)
			if unicode.IsNULL() {
				goto error
			}
			if PyUnicodeWriter_WriteStr(ts, writer, unicode) < 0 {
				goto error
			}
		}

		start := i
		for ; i < format_size; i++ {
			c := PyUnicode_READ_CHAR(asStr(format_arg), i)
			if c == '%' {
				break
			}
		}
		if PyUnicodeWriter_WriteSubstring(ts, writer, format_arg, start, i) < 0 {
			goto error
		}
	}

	return PyUnicodeWriter_Finish(ts, writer)
error:
	if writer != nil {
		PyUnicodeWriter_Discard(writer)
	}
	return NULL
}

const strftime_doc = "strftime(format[, time_tuple]) -> string\n" +
	"\n" +
	"Convert a time tuple to a string according to a format specification.\n" +
	"See the library reference manual for formatting codes. When the time tuple\n" +
	"is not present, current time as returned by localtime() is used.\n" +
	"\n" + STRFTIME_FORMAT_CODES

func time_strptime(ts *ThreadState, self Value, args *TupleObject) Value {
	var fn, result Value

	fn = PyImport_ImportModuleAttrString(ts, "_strptime", "_strptime_time")
	if fn.IsNULL() {
		return NULL
	}

	result = PyObject_Call(ts, fn, args, nil)
	return result
}

const strptime_doc = "strptime(string[, format]) -> struct_time\n" +
	"\n" +
	"Parse a string to a time tuple according to a format specification.\n" +
	"See the library reference manual for formatting codes (same as\n" +
	"strftime()).\n" +
	"\n" + STRFTIME_FORMAT_CODES

func _asctime(ts *ThreadState, timeptr *tm) Value {
	/* Inspired by Open Group reference implementation available at
	 * http://pubs.opengroup.org/onlinepubs/009695399/functions/asctime.html */
	wday_name := [7]string{
		"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat",
	}
	mon_name := [12]string{
		"Jan", "Feb", "Mar", "Apr", "May", "Jun",
		"Jul", "Aug", "Sep", "Oct", "Nov", "Dec",
	}
	return PyUnicode_FromFormat(ts,
		"%s %s%3d %.2d:%.2d:%.2d %d",
		wday_name[timeptr.tm_wday],
		mon_name[timeptr.tm_mon],
		timeptr.tm_mday, timeptr.tm_hour,
		timeptr.tm_min, timeptr.tm_sec,
		1900+int32(timeptr.tm_year))
}

func time_asctime(ts *ThreadState, module Value, args *TupleObject) Value {
	var tup Value
	var buf tm

	if !PyArg_UnpackTuple(ts, args, "asctime", 0, 1, &tup) {
		return NULL
	}

	state := get_time_state(module)
	if tup.IsNULL() {
		tt := c_time()
		if _PyTime_localtime(ts, tt, &buf) != 0 {
			return NULL
		}
	} else if !gettmarg(ts, state, tup, &buf,
		"iiiiiiiii;asctime(): illegal time tuple argument") ||
		!checktm(ts, &buf) {
		return NULL
	}
	return _asctime(ts, &buf)
}

const asctime_doc = "asctime([time_tuple]) -> string\n" +
	"\n" +
	"Convert a time tuple to a string, e.g. 'Sat Jun 06 16:26:11 1998'.\n" +
	"When the time tuple is not present, current time as returned by localtime()\n" +
	"is used."

func time_ctime(ts *ThreadState, self Value, args *TupleObject) Value {
	var tt time_t
	var buf tm
	if !parse_time_t_args(ts, args, "|O:ctime", &tt) {
		return NULL
	}
	if _PyTime_localtime(ts, tt, &buf) != 0 {
		return NULL
	}
	return _asctime(ts, &buf)
}

const ctime_doc = "ctime([seconds]) -> string\n" +
	"\n" +
	"Convert a time in seconds since the Epoch to a string in local time.\n" +
	"This is equivalent to asctime(localtime(seconds)). When 'seconds' is not\n" +
	"passed in, convert the current time instead."

// HAVE_MKTIME

func time_mktime(ts *ThreadState, module Value, tm_tuple Value) Value {
	var tm tm
	var tt time_t

	state := get_time_state(module)
	if !gettmarg(ts, state, tm_tuple, &tm,
		"iiiiiiiii;mktime(): illegal time tuple argument") {
		return NULL
	}

	tm.tm_wday = -1 /* sentinel; original value ignored */
	tt = mktime(ts, &tm)

	/* Return value of -1 does not necessarily mean an error, but tm_wday
	 * cannot remain set to -1 if mktime succeeded. */
	if tt == -1 &&
		/* Return value of -1 does not necessarily mean an error, but
		 * tm_wday cannot remain set to -1 if mktime succeeded. */
		tm.tm_wday == -1 {
		PyErr_SetString(ts, PyExc_OverflowError,
			"mktime argument out of range")
		return NULL
	}

	return PyFloat_FromDouble(float64(tt))
}

const mktime_doc = "mktime(time_tuple) -> floating-point number\n" +
	"\n" +
	"Convert a time tuple in local time to seconds since the Epoch.\n" +
	"Note that mktime(gmtime(0)) will not generally return zero for most\n" +
	"time zones; instead the returned value will either be equal to that\n" +
	"of the timezone or altzone attributes on the time module."

// HAVE_WORKING_TZSET

func time_tzset(ts *ThreadState, self Value) Value {
	var m Value

	m = PyImport_ImportModule(ts, "time")
	if m.IsNULL() {
		return NULL
	}

	tzset(ts)

	/* Reset timezone, altzone, daylight and tzname */
	if init_timezone(ts, m) < 0 {
		return NULL
	}
	if PyErr_Occurred(ts) != nil {
		return NULL
	}

	return Py_None
}

const tzset_doc = "tzset()\n" +
	"\n" +
	"Initialize, or reinitialize, the local timezone to the value stored in\n" +
	"os.environ['TZ']. The TZ environment variable should be specified in\n" +
	"standard Unix timezone format as documented in the tzset man page\n" +
	"(eg. 'US/Eastern', 'Europe/Amsterdam'). Unknown timezones will silently\n" +
	"fall back to UTC. If the TZ environment variable is not set, the local\n" +
	"timezone is set to the systems best guess of wallclock time.\n" +
	"Changing the TZ environment variable without calling tzset *may* change\n" +
	"the local timezone used by methods such as localtime, but this behaviour\n" +
	"should not be relied on."

func time_monotonic(ts *ThreadState, self Value) Value {
	var t PyTime_t
	if PyTime_Monotonic(ts, &t) < 0 {
		return NULL
	}
	return _PyFloat_FromPyTime(t)
}

const monotonic_doc = "monotonic() -> float\n" +
	"\n" +
	"Monotonic clock, cannot go backward."

func time_monotonic_ns(ts *ThreadState, self Value) Value {
	var t PyTime_t
	if PyTime_Monotonic(ts, &t) < 0 {
		return NULL
	}
	return _PyTime_AsLong(t)
}

const monotonic_ns_doc = "monotonic_ns() -> int\n" +
	"\n" +
	"Monotonic clock, cannot go backward, as nanoseconds."

func time_perf_counter(ts *ThreadState, self Value) Value {
	var t PyTime_t
	if PyTime_PerfCounter(ts, &t) < 0 {
		return NULL
	}
	return _PyFloat_FromPyTime(t)
}

const perf_counter_doc = "perf_counter() -> float\n" +
	"\n" +
	"Performance counter for benchmarking."

func time_perf_counter_ns(ts *ThreadState, self Value) Value {
	var t PyTime_t
	if PyTime_PerfCounter(ts, &t) < 0 {
		return NULL
	}
	return _PyTime_AsLong(t)
}

const perf_counter_ns_doc = "perf_counter_ns() -> int\n" +
	"\n" +
	"Performance counter for benchmarking as nanoseconds."

func time_process_time(ts *ThreadState, module Value) Value {
	state := get_time_state(module)
	var t PyTime_t
	if py_process_time(ts, state, &t, nil) < 0 {
		return NULL
	}
	return _PyFloat_FromPyTime(t)
}

const process_time_doc = "process_time() -> float\n" +
	"\n" +
	"Process time for profiling: sum of the kernel and user-space CPU time."

func time_process_time_ns(ts *ThreadState, module Value) Value {
	state := get_time_state(module)
	var t PyTime_t
	if py_process_time(ts, state, &t, nil) < 0 {
		return NULL
	}
	return _PyTime_AsLong(t)
}

const process_time_ns_doc = "process_time() -> int\n" +
	"\n" +
	"Process time for profiling as nanoseconds:\n" +
	"sum of the kernel and user-space CPU time."

// HAVE_THREAD_TIME (defined on darwin, linux and Windows)

func time_thread_time(ts *ThreadState, self Value) Value {
	var t PyTime_t
	if _PyTime_GetThreadTimeWithInfo(ts, &t, nil) < 0 {
		return NULL
	}
	return _PyFloat_FromPyTime(t)
}

const thread_time_doc = "thread_time() -> float\n" +
	"\n" +
	"Thread time for profiling: sum of the kernel and user-space CPU time."

func time_thread_time_ns(ts *ThreadState, self Value) Value {
	var t PyTime_t
	if _PyTime_GetThreadTimeWithInfo(ts, &t, nil) < 0 {
		return NULL
	}
	return _PyTime_AsLong(t)
}

const thread_time_ns_doc = "thread_time() -> int\n" +
	"\n" +
	"Thread time for profiling as nanoseconds:\n" +
	"sum of the kernel and user-space CPU time."

func time_get_clock_info(ts *ThreadState, module Value, args *TupleObject) Value {
	var name string
	var info _Py_clock_info_t
	var obj, dict, ns Value
	var t PyTime_t

	if !PyArg_ParseTuple(ts, args, "s:get_clock_info", &name) {
		return NULL
	}

	info.implementation = ""
	info.monotonic = 0
	info.adjustable = 0
	info.resolution = 1.0

	if name == "time" {
		if _PyTime_TimeWithInfo(ts, &t, &info) < 0 {
			return NULL
		}
	} else if name == "monotonic" {
		if _PyTime_MonotonicWithInfo(ts, &t, &info) < 0 {
			return NULL
		}
	} else if name == "perf_counter" {
		if _PyTime_PerfCounterWithInfo(ts, &t, &info) < 0 {
			return NULL
		}
	} else if name == "process_time" {
		state := get_time_state(module)
		if py_process_time(ts, state, &t, &info) < 0 {
			return NULL
		}
	} else if name == "thread_time" {
		if _PyTime_GetThreadTimeWithInfo(ts, &t, &info) < 0 {
			return NULL
		}
	} else {
		PyErr_SetString(ts, PyExc_ValueError, "unknown clock")
		return NULL
	}

	dict = PyDict_New()
	if dict.IsNULL() {
		return NULL
	}

	obj = PyUnicode_FromString(info.implementation)
	if obj.IsNULL() {
		return NULL
	}
	if PyDict_SetItemString(ts, dict, "implementation", obj) == -1 {
		return NULL
	}

	obj = PyBool_FromLong(info.monotonic != 0)
	if PyDict_SetItemString(ts, dict, "monotonic", obj) == -1 {
		return NULL
	}

	obj = PyBool_FromLong(info.adjustable != 0)
	if PyDict_SetItemString(ts, dict, "adjustable", obj) == -1 {
		return NULL
	}

	obj = PyFloat_FromDouble(info.resolution)
	if PyDict_SetItemString(ts, dict, "resolution", obj) == -1 {
		return NULL
	}

	ns = _PyNamespace_New(ts, dict)
	return ns
}

const get_clock_info_doc = "get_clock_info(name: str) -> dict\n" +
	"\n" +
	"Get information of the specified clock."

// !HAVE_DECL_TZNAME (darwin)

func get_zone(zone []byte, n int, p *tm) {
	// HAVE_STRUCT_TM_TM_ZONE: strncpy(zone, p->tm_zone ? p->tm_zone : "   ", n)
	src := p.tm_zone
	if src == tm_zone_NULL {
		src = "   "
	}
	i := 0
	for ; i < n && i < len(src) && src[i] != 0; i++ {
		zone[i] = src[i]
	}
	for ; i < n; i++ {
		zone[i] = 0
	}
}

func get_gmtoff(t time_t, p *tm) time_t {
	if HAVE_STRUCT_TM_TM_ZONE {
		return p.tm_gmtoff
	}
	return timegm(p) - t
}

func init_timezone(ts *ThreadState, m Value) int {
	ADD_INT := func(NAME string, VALUE int64) bool {
		return PyModule_AddIntConstant(ts, m, NAME, VALUE) >= 0
	}

	/* This code moved from PyInit_time wholesale to allow calling it from
	time_tzset. In the future, some parts of it can be moved back
	(for platforms that don't HAVE_WORKING_TZSET, when we know what they
	are), and the extraneous calls to tzset(3) should be removed.
	I haven't done this yet, as I don't want to change this code as
	little as possible when introducing the time.tzset and time.tzsetwall
	methods. This should simply be a method of doing the following once,
	at the top of this function and removing the call to tzset() from
	time_tzset():

	    #ifdef HAVE_TZSET
	    tzset()
	    #endif

	And I'm lazy and hate C so nyer.
	*/
	if HAVE_DECL_TZNAME {
		var otz0, otz1 Value
		tzset(ts)
		if !ADD_INT("timezone", _Py_timezone(ts)) {
			return -1
		}
		// !HAVE_ALTZONE
		if !ADD_INT("altzone", _Py_timezone(ts)-3600) {
			return -1
		}
		if !ADD_INT("daylight", _Py_daylight(ts)) {
			return -1
		}
		otz0, otz1 = time_tznames(ts)
		if otz0.IsNULL() || otz1.IsNULL() {
			return -1
		}
		if PyModule_Add(ts, m, "tzname", PyTuple_Pack(otz0, otz1)) < 0 {
			return -1
		}
	} else { // !HAVE_DECL_TZNAME
		const YEAR = (365*24 + 6) * 3600
		var t time_t
		var p tm
		var janzone_t, julyzone_t time_t
		var janname, julyname [10]byte
		t = (c_time() / YEAR) * YEAR
		_PyTime_localtime(ts, t, &p)
		get_zone(janname[:], 9, &p)
		janzone_t = -get_gmtoff(t, &p)
		janname[9] = 0
		t += YEAR / 2
		_PyTime_localtime(ts, t, &p)
		get_zone(julyname[:], 9, &p)
		julyzone_t = -get_gmtoff(t, &p)
		julyname[9] = 0

		/* Sanity check, don't check for the validity of timezones.
		   In practice, it should be more in range -12 hours .. +14 hours. */
		const MAX_TIMEZONE = 48 * 3600
		if janzone_t < -MAX_TIMEZONE || janzone_t > MAX_TIMEZONE ||
			julyzone_t < -MAX_TIMEZONE || julyzone_t > MAX_TIMEZONE {
			PyErr_SetString(ts, PyExc_RuntimeError, "invalid GMT offset")
			return -1
		}
		janzone := int32(janzone_t)
		julyzone := int32(julyzone_t)

		// Py_BuildValue("(zz)", ...): str of the UTF-8 C strings.
		zz := func(a, b []byte) Value {
			x := PyUnicode_DecodeUTF8(ts, tz_cstring(a, 0), cstr("strict"))
			if x.IsNULL() {
				return NULL
			}
			y := PyUnicode_DecodeUTF8(ts, tz_cstring(b, 0), cstr("strict"))
			if y.IsNULL() {
				return NULL
			}
			return PyTuple_Pack(x, y)
		}
		var tzname_obj Value
		if janzone < julyzone {
			/* DST is reversed in the southern hemisphere */
			if !ADD_INT("timezone", int64(julyzone)) ||
				!ADD_INT("altzone", int64(janzone)) ||
				!ADD_INT("daylight", int64(btoi(janzone != julyzone))) {
				return -1
			}
			tzname_obj = zz(julyname[:], janname[:])
		} else {
			if !ADD_INT("timezone", int64(janzone)) ||
				!ADD_INT("altzone", int64(julyzone)) ||
				!ADD_INT("daylight", int64(btoi(janzone != julyzone))) {
				return -1
			}
			tzname_obj = zz(janname[:], julyname[:])
		}
		if PyModule_Add(ts, m, "tzname", tzname_obj) < 0 {
			return -1
		}
	}

	if PyErr_Occurred(ts) != nil {
		return -1
	}
	return 0
}

var time_methods = slices.Concat(
	[]PyMethodDef{
		{MlName: "time", MlMeth: methNoargs(time_time), MlFlags: METH_NOARGS, MlDoc: time_doc},
		{MlName: "time_ns", MlMeth: methNoargs(time_time_ns), MlFlags: METH_NOARGS, MlDoc: time_ns_doc},
	},
	// HAVE_CLOCK_GETTIME, HAVE_CLOCK_SETTIME, HAVE_CLOCK_GETRES
	time_clock_methods,
	[]PyMethodDef{
		{MlName: "sleep", MlMeth: methO(time_sleep), MlFlags: METH_O, MlDoc: sleep_doc},
		{MlName: "gmtime", MlMeth: methVarargs(time_gmtime), MlFlags: METH_VARARGS, MlDoc: gmtime_doc},
		{MlName: "localtime", MlMeth: methVarargs(time_localtime), MlFlags: METH_VARARGS, MlDoc: localtime_doc},
		{MlName: "asctime", MlMeth: methVarargs(time_asctime), MlFlags: METH_VARARGS, MlDoc: asctime_doc},
		{MlName: "ctime", MlMeth: methVarargs(time_ctime), MlFlags: METH_VARARGS, MlDoc: ctime_doc},
		{MlName: "mktime", MlMeth: methO(time_mktime), MlFlags: METH_O, MlDoc: mktime_doc},
		{MlName: "strftime", MlMeth: methVarargs(time_strftime), MlFlags: METH_VARARGS, MlDoc: strftime_doc},
		{MlName: "strptime", MlMeth: methVarargs(time_strptime), MlFlags: METH_VARARGS, MlDoc: strptime_doc},
	},
	// HAVE_WORKING_TZSET
	time_tzset_methods,
	[]PyMethodDef{
		{MlName: "monotonic", MlMeth: methNoargs(time_monotonic), MlFlags: METH_NOARGS, MlDoc: monotonic_doc},
		{MlName: "monotonic_ns", MlMeth: methNoargs(time_monotonic_ns), MlFlags: METH_NOARGS, MlDoc: monotonic_ns_doc},
		{MlName: "process_time", MlMeth: methNoargs(time_process_time), MlFlags: METH_NOARGS, MlDoc: process_time_doc},
		{MlName: "process_time_ns", MlMeth: methNoargs(time_process_time_ns), MlFlags: METH_NOARGS, MlDoc: process_time_ns_doc},
		{MlName: "thread_time", MlMeth: methNoargs(time_thread_time), MlFlags: METH_NOARGS, MlDoc: thread_time_doc},
		{MlName: "thread_time_ns", MlMeth: methNoargs(time_thread_time_ns), MlFlags: METH_NOARGS, MlDoc: thread_time_ns_doc},
		{MlName: "perf_counter", MlMeth: methNoargs(time_perf_counter), MlFlags: METH_NOARGS, MlDoc: perf_counter_doc},
		{MlName: "perf_counter_ns", MlMeth: methNoargs(time_perf_counter_ns), MlFlags: METH_NOARGS, MlDoc: perf_counter_ns_doc},
		{MlName: "get_clock_info", MlMeth: methVarargs(time_get_clock_info), MlFlags: METH_VARARGS, MlDoc: get_clock_info_doc},
	},
)

const module_doc = "This module provides various functions to manipulate time values.\n" +
	"\n" +
	"There are two standard representations of time.  One is the number\n" +
	"of seconds since the Epoch, in UTC (a.k.a. GMT).  It may be an integer\n" +
	"or a floating-point number (to represent fractions of seconds).\n" +
	"The epoch is the point where the time starts, the return value of time.gmtime(0).\n" +
	"It is January 1, 1970, 00:00:00 (UTC) on all platforms.\n" +
	"\n" +
	"The other representation is a tuple of 9 integers giving local time.\n" +
	"The tuple items are:\n" +
	"  year (including century, e.g. 1998)\n" +
	"  month (1-12)\n" +
	"  day (1-31)\n" +
	"  hours (0-23)\n" +
	"  minutes (0-59)\n" +
	"  seconds (0-59)\n" +
	"  weekday (0-6, Monday is 0)\n" +
	"  Julian day (day in the year, 1-366)\n" +
	"  DST (Daylight Savings Time) flag (-1, 0 or 1)\n" +
	"If the DST flag is 0, the time is given in the regular time zone;\n" +
	"if it is 1, the time is given in the DST time zone;\n" +
	"if it is -1, mktime() should guess based on the date and time.\n"

func time_exec(ts *ThreadState, module Value) int {
	// orochi: C's module state is allocated with the module; here
	// time_exec makes it.
	state := &time_module_state{}
	PyModule_SetState(module, state)

	/* Set, or reset, module variables like time.timezone */
	if init_timezone(ts, module) < 0 {
		return -1
	}

	// HAVE_CLOCK_GETTIME || HAVE_CLOCK_SETTIME || HAVE_CLOCK_GETRES
	for _, c := range time_clock_macros {
		if PyModule_AddIntConstant(ts, module, c.name, c.value) < 0 {
			return -1
		}
	}

	if PyModule_AddIntConstant(ts, module, "_STRUCT_TM_ITEMS", 11) != 0 {
		return -1
	}

	// struct_time type
	state.struct_time_type = PyStructSequence_NewType(ts, &struct_time_type_desc)
	if state.struct_time_type == nil {
		return -1
	}
	if PyModule_AddType(ts, module, state.struct_time_type) != 0 {
		return -1
	}

	// The Windows timer flags, and the times() clock frequency
	// (HAVE_TIMES).
	if time_exec_platform(ts, state) < 0 {
		return -1
	}

	// HAVE_CLOCK
	if _PyTimeFraction_Set(&state.clock_base, SEC_TO_NS,
		CLOCKS_PER_SEC) < 0 {
		PyErr_Format(ts, PyExc_OverflowError, "CLOCKS_PER_SEC is too large")
		return -1
	}

	return 0
}

var timemodule = PyModuleDef{
	MName:    "time",
	MDoc:     module_doc,
	MMethods: time_methods,
	MExec:    time_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

func PyInit_time(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &timemodule)
}

func init() {
	PyImport_AppendInittab("time", PyInit_time)
}
