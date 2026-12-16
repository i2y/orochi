// The linux parts of Modules/timemodule.c of CPython 3.14.6 (see
// timemodule.go): the CLOCK_* constants of <time.h>, pysleep with
// clock_nanosleep() (HAVE_CLOCK_NANOSLEEP), and the C library functions the
// module calls: clock_settime, times and clock.
//
// orochi:
//   - pthread_getcpuclockid (HAVE_PTHREAD_GETCPUCLOCKID) is left out (see
//     timemodule.go).
//   - The local time and strftime are Apple's tzcode and strftime.c
//     (timemodule_tz.go, timemodule_strftime.go) standing in for those of
//     the C library of linux, with its TZDIR and FILENAME_MAX and %z from
//     tm_gmtoff.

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
// the C library's does.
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

// clock behaves as the C function clock (clock(3)): the processor time
// used by the process, which is its CLOCK_PROCESS_CPUTIME_ID clock, in
// units of 1/CLOCKS_PER_SEC seconds; or -1 ((clock_t)-1) when that clock
// cannot be read.
func clock() int64 {
	var cpu unix.Timespec
	if unix.ClockGettime(unix.CLOCK_PROCESS_CPUTIME_ID, &cpu) != nil {
		return -1
	}
	const nsec_per_tick = 1000000000 / CLOCKS_PER_SEC
	return int64(cpu.Sec)*CLOCKS_PER_SEC + int64(cpu.Nsec)/nsec_per_tick
}
