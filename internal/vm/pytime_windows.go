// The Windows parts of Python/pytime.c of CPython 3.14.6 (see pytime.go):
// the system clock, GetSystemTimePreciseAsFileTime(), the monotonic clock,
// QueryPerformanceCounter(), and the broken-down times of the C runtime's
// localtime_s and gmtime_s.
//
// orochi: the functions that golang.org/x/sys/windows does not provide
// are called through their DLLs: QueryPerformanceCounter and
// QueryPerformanceFrequency of kernel32, and _localtime64_s and
// _gmtime64_s of the C runtime (localtime_s and gmtime_s with the 64-bit
// time_t of CPython's builds).

package vm

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	pytime_kernel32                  = windows.NewLazySystemDLL("kernel32.dll")
	pytime_QueryPerformanceCounter   = pytime_kernel32.NewProc("QueryPerformanceCounter")
	pytime_QueryPerformanceFrequency = pytime_kernel32.NewProc("QueryPerformanceFrequency")
	pytime_ucrtbase                  = windows.NewLazySystemDLL("ucrtbase.dll")
	pytime_localtime64_s             = pytime_ucrtbase.NewProc("_localtime64_s")
	pytime_gmtime64_s                = pytime_ucrtbase.NewProc("_gmtime64_s")
)

// py_get_system_clock gets the time of the system clock.
// N.B. If raise_exc=0, this may be called without a thread state.
func py_get_system_clock(ts *ThreadState, tp *PyTime_t, info *_Py_clock_info_t, raise_exc bool) int {
	var system_time windows.Filetime
	var large uint64 // ULARGE_INTEGER

	windows.GetSystemTimePreciseAsFileTime(&system_time)
	large = uint64(system_time.HighDateTime)<<32 | uint64(system_time.LowDateTime)
	/* 11,644,473,600,000,000,000: number of nanoseconds between
	   the 1st january 1601 and the 1st january 1970 (369 years + 89 leap
	   days). */
	ns := PyTime_t((large - 116444736000000000) * 100)
	*tp = ns
	if info != nil {
		// GetSystemTimePreciseAsFileTime() is implemented using
		// QueryPerformanceCounter() internally.
		info.implementation = "GetSystemTimePreciseAsFileTime()"
		info.monotonic = 0
		info.resolution = _PyTimeFraction_Resolution(&_PyRuntime_time.base)
		info.adjustable = 1
	}
	return 0
}

// py_win_perf_counter_frequency sets *base to the time base of
// QueryPerformanceCounter().
func py_win_perf_counter_frequency(base *_PyTimeFraction) PyStatus {
	var freq int64 // LARGE_INTEGER
	// Since Windows XP, the function cannot fail.
	_, _, _ = pytime_QueryPerformanceFrequency.Call(uintptr(unsafe.Pointer(&freq)))
	frequency := freq

	// Since Windows XP, frequency cannot be zero.
	denom := PyTime_t(frequency)

	// Known QueryPerformanceFrequency() values:
	//
	// * 10,000,000 (10 MHz): 100 ns resolution
	// * 3,579,545 Hz (3.6 MHz): 279 ns resolution
	if _PyTimeFraction_Set(base, SEC_TO_NS, denom) < 0 {
		return _PyStatus_ERR("invalid QueryPerformanceFrequency")
	}
	return PyStatus_Ok()
}

// py_get_win_perf_counter gets the time of QueryPerformanceCounter().
// N.B. If raise_exc=0, this may be called without the GIL.
func py_get_win_perf_counter(tp *PyTime_t, info *_Py_clock_info_t, raise_exc bool) int {
	if info != nil {
		info.implementation = "QueryPerformanceCounter()"
		info.resolution = _PyTimeFraction_Resolution(&_PyRuntime_time.base)
		info.monotonic = 1
		info.adjustable = 0
	}

	var now int64 // LARGE_INTEGER
	_, _, _ = pytime_QueryPerformanceCounter.Call(uintptr(unsafe.Pointer(&now)))
	ticksll := now

	/* Make sure that casting LONGLONG to PyTime_t cannot overflow,
	   both types are signed */
	ticks := PyTime_t(ticksll)

	*tp = _PyTimeFraction_Mul(ticks, &_PyRuntime_time.base)
	return 0
}

// _PyTime_Init initializes the clocks' runtime state: the time base of
// QueryPerformanceCounter().
func _PyTime_Init(state *_Py_time_runtime_state) PyStatus {
	return py_win_perf_counter_frequency(&state.base)
}

// py_get_monotonic_clock gets the time of the monotonic clock.
// N.B. If raise_exc=0, this may be called without a thread state.
func py_get_monotonic_clock(ts *ThreadState, tp *PyTime_t, info *_Py_clock_info_t, raise_exc bool) int {
	if py_get_win_perf_counter(tp, info, raise_exc) < 0 {
		return -1
	}
	return 0
}

// crt_tm is the C runtime's struct tm.
type crt_tm struct {
	tm_sec   int32
	tm_min   int32
	tm_hour  int32
	tm_mday  int32
	tm_mon   int32
	tm_year  int32
	tm_wday  int32
	tm_yday  int32
	tm_isdst int32
}

// set stores the fields of c in *p.
func (c *crt_tm) set(p *tm) {
	*p = tm{
		tm_sec:   int(c.tm_sec),
		tm_min:   int(c.tm_min),
		tm_hour:  int(c.tm_hour),
		tm_mday:  int(c.tm_mday),
		tm_mon:   int(c.tm_mon),
		tm_year:  int(c.tm_year),
		tm_wday:  int(c.tm_wday),
		tm_yday:  int(c.tm_yday),
		tm_isdst: int(c.tm_isdst),
	}
}

// _PyTime_localtime converts a timestamp to the Gregorian time, using the
// local time zone. Return 0 on success, raise an exception and return -1
// on error.
func _PyTime_localtime(ts *ThreadState, t time_t, p *tm) int {
	var ctm crt_tm
	r1, _, _ := pytime_localtime64_s.Call(uintptr(unsafe.Pointer(&ctm)), uintptr(unsafe.Pointer(&t)))
	error := int(int32(r1))
	if error != 0 {
		PyErr_SetFromErrno(ts, PyExc_OSError, error) // errno = error
		return -1
	}
	ctm.set(p)
	return 0
}

// _PyTime_gmtime converts a timestamp to the Gregorian time, assuming UTC.
// Return 0 on success, raise an exception and return -1 on error.
func _PyTime_gmtime(ts *ThreadState, t time_t, p *tm) int {
	var ctm crt_tm
	r1, _, _ := pytime_gmtime64_s.Call(uintptr(unsafe.Pointer(&ctm)), uintptr(unsafe.Pointer(&t)))
	error := int(int32(r1))
	if error != 0 {
		PyErr_SetFromErrno(ts, PyExc_OSError, error) // errno = error
		return -1
	}
	ctm.set(p)
	return 0
}
