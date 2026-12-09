// The linux parts of Modules/timemodule.c of CPython 3.14.6 (see
// timemodule.go): the CLOCK_* constants of <time.h>, pysleep with
// clock_nanosleep() (HAVE_CLOCK_NANOSLEEP), and the C library (glibc)
// functions the module calls: clock_settime, times and clock.
//
// orochi:
//   - pthread_getcpuclockid (HAVE_PTHREAD_GETCPUCLOCKID) is left out (see
//     timemodule.go).
//   - The local time and strftime are Apple's tzcode and strftime.c
//     (timemodule_tz.go, timemodule_strftime.go) standing in for glibc's,
//     with glibc's TZDIR and FILENAME_MAX and %z from tm_gmtoff.

package vm

import (
	"golang.org/x/sys/unix"
)

// TZDIR is the directory of the time zone files.
const TZDIR = "/usr/share/zoneinfo"

// FILENAME_MAX is the size of a buffer that holds the longest file name
// (<stdio.h>).
const FILENAME_MAX = 4096

// TM_GMTOFF says whether strftime's %z takes the offset from tm_gmtoff, as
// glibc's does.
const TM_GMTOFF = true

// sizeof_time_char is sizeof(wchar_t).
const sizeof_time_char = 4

// time_clock_macros are the CLOCK_* constants of <time.h> that time_exec
// adds, in its order.
var time_clock_macros = []struct {
	name  string
	value int64
}{
	{"CLOCK_REALTIME", unix.CLOCK_REALTIME},
	{"CLOCK_MONOTONIC", unix.CLOCK_MONOTONIC},
	{"CLOCK_MONOTONIC_RAW", unix.CLOCK_MONOTONIC_RAW},
	{"CLOCK_PROCESS_CPUTIME_ID", unix.CLOCK_PROCESS_CPUTIME_ID},
	{"CLOCK_THREAD_CPUTIME_ID", unix.CLOCK_THREAD_CPUTIME_ID},
	{"CLOCK_BOOTTIME", unix.CLOCK_BOOTTIME},
	{"CLOCK_TAI", unix.CLOCK_TAI},
}

// clock_settime is the C library's clock_settime: it returns 0, or -1 with
// ts.errno (C's errno) set.
func clock_settime(ts *ThreadState, clk_id int32, tp *unix.Timespec) int {
	if err := unix.ClockSettime(clk_id, tp); err != nil {
		ts.errno = posix_errno(err)
		return -1
	}
	return 0
}

// times is the C library's times: it fills *buffer and returns the elapsed
// real time in clock ticks, or -1 ((clock_t)-1).
func times(buffer *tms) int64 {
	var t unix.Tms
	ticks, err := unix.Times(&t)
	if err != nil {
		return -1
	}
	buffer.tms_utime = int64(t.Utime)
	buffer.tms_stime = int64(t.Stime)
	buffer.tms_cutime = int64(t.Cutime)
	buffer.tms_cstime = int64(t.Cstime)
	return int64(ticks)
}

// clock is glibc's clock (sysdeps/unix/sysv/linux/clock.c): the processor
// time of the process in units of 1/CLOCKS_PER_SEC seconds, or -1
// ((clock_t)-1).
func clock() int64 {
	var ts unix.Timespec

	if unix.ClockGettime(unix.CLOCK_PROCESS_CPUTIME_ID, &ts) != nil {
		return -1
	}

	return int64(ts.Sec)*CLOCKS_PER_SEC +
		int64(ts.Nsec)/(1000000000/CLOCKS_PER_SEC)
}

// time.sleep() implementation.
// On error, raise an exception and return -1.
// On success, return 0.
func pysleep(ts *ThreadState, timeout PyTime_t) int {
	// HAVE_CLOCK_NANOSLEEP
	var timeout_abs timespec
	var deadline, monotonic PyTime_t
	var err int

	if PyTime_Monotonic(ts, &monotonic) < 0 {
		return -1
	}
	deadline = monotonic + timeout
	if _PyTime_AsTimespec(ts, deadline, &timeout_abs) < 0 {
		return -1
	}

	for {
		// use timeout_abs

		var ret int
		_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
		ret = posix_errno(unix.ClockNanosleep(unix.CLOCK_MONOTONIC, unix.TIMER_ABSTIME,
			&unix.Timespec{Sec: timeout_abs.tv_sec, Nsec: timeout_abs.tv_nsec}, nil))
		err = ret
		PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS

		if ret == 0 {
			break
		}

		if err != int(unix.EINTR) {
			ts.errno = err
			PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
			return -1
		}

		/* sleep was interrupted by SIGINT */
		if PyErr_CheckSignals(ts) != 0 {
			return -1
		}
	}

	return 0
}
