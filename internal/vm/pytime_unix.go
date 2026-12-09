//go:build darwin || linux

// The parts of Python/pytime.c of CPython 3.14.6 that darwin and linux
// share (see pytime.go): the system clock, clock_gettime(CLOCK_REALTIME),
// and the broken-down times of localtime_r and gmtime_r.

package vm

import (
	"math"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// N.B. If raise_exc=0, this may be called without a thread state.
//
// orochi: HAVE_CLOCK_GETTIME_RUNTIME (macOS 10.12) always holds, so the
// gettimeofday() branch, which only older macOS takes, is left out.
func py_get_system_clock(ts *ThreadState, tp *PyTime_t, info *_Py_clock_info_t, raise_exc bool) int {
	var tsp unix.Timespec

	err := unix.ClockGettime(unix.CLOCK_REALTIME, &tsp)
	if err != nil {
		if raise_exc {
			PyErr_SetFromErrno(ts, PyExc_OSError, posix_errno(err))
		}
		return -1
	}
	if pytime_fromtimespec(ts, tp, &timespec{time_t(tsp.Sec), int64(tsp.Nsec)}, raise_exc) < 0 {
		return -1
	}

	if info != nil {
		var res unix.Timespec
		info.implementation = "clock_gettime(CLOCK_REALTIME)"
		info.monotonic = 0
		info.adjustable = 1
		if clock_getres(ts, unix.CLOCK_REALTIME, &res) == 0 {
			info.resolution = float64(res.Sec) + float64(res.Nsec)*1e-9
		} else {
			info.resolution = 1e-9
		}
	}
	return 0
}

// tmFromTime fills *p with the broken-down time t, in the location of t.
func tmFromTime(t time.Time, p *tm) {
	name, offset := t.Zone()
	p.tm_sec = t.Second()
	p.tm_min = t.Minute()
	p.tm_hour = t.Hour()
	p.tm_mday = t.Day()
	p.tm_mon = int(t.Month()) - 1
	p.tm_year = t.Year() - 1900
	p.tm_wday = int(t.Weekday())
	p.tm_yday = t.YearDay() - 1
	p.tm_isdst = 0
	if t.IsDST() {
		p.tm_isdst = 1
	}
	p.tm_gmtoff = int64(offset)
	p.tm_zone = name
}

// tmYearFits reports whether the year of t fits in tm_year, an int of C:
// localtime_r and gmtime_r fail with EOVERFLOW when it does not.
func tmYearFits(t time.Time) bool {
	y := int64(t.Year()) - 1900
	return y >= math.MinInt32 && y <= math.MaxInt32
}

// _PyTime_localtime converts a timestamp to the Gregorian time, using the
// local time zone. Return 0 on success, raise an exception and return -1
// on error.
//
// orochi: the C library's localtime_r is Go's time.Local, which reads the
// same TZ variable and time zone files as the C libraries of darwin and
// linux, except that it takes no POSIX rule (such as "EST5EDT") for TZ,
// falling back to UTC, and that it reads them once, so that tzset() does
// not change it. The C library fails only with EOVERFLOW, for a year that
// does not fit in tm_year; Go's time package has no other failure.
func _PyTime_localtime(ts *ThreadState, t time_t, p *tm) int {
	lt := time.Unix(t, 0).In(time.Local)
	if !tmYearFits(lt) { // localtime_r(&t, tm) == NULL
		// orochi: errno is EOVERFLOW, never 0, so C's EINVAL is not
		// needed.
		PyErr_SetFromErrno(ts, PyExc_OSError, int(syscall.EOVERFLOW))
		return -1
	}
	tmFromTime(lt, p)
	return 0
}

// _PyTime_gmtime converts a timestamp to the Gregorian time, assuming UTC.
// Return 0 on success, raise an exception and return -1 on error.
// orochi: gmtime_r is Go's time package (see _PyTime_localtime), with
// the tm_zone of the platform's C library (gmtime_tm_zone).
func _PyTime_gmtime(ts *ThreadState, t time_t, p *tm) int {
	gt := time.Unix(t, 0).UTC()
	if !tmYearFits(gt) { // gmtime_r(&t, tm) == NULL
		// orochi: errno is EOVERFLOW (see _PyTime_localtime).
		PyErr_SetFromErrno(ts, PyExc_OSError, int(syscall.EOVERFLOW))
		return -1
	}
	tmFromTime(gt, p)
	p.tm_zone = gmtime_tm_zone
	return 0
}
