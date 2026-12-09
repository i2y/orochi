// The darwin parts of Modules/timemodule.c of CPython 3.14.6 (see
// timemodule.go): the CLOCK_* constants of <time.h>, pysleep with
// nanosleep() (HAVE_NANOSLEEP; darwin has no clock_nanosleep, so
// HAVE_CLOCK_NANOSLEEP is not defined), and the C library functions the
// module calls that golang.org/x/sys/unix does not provide (nanosleep,
// clock_settime, times and clock), called as that package calls the others:
// through trampolines (timemodule_darwin.s) and the runtime's
// syscall.syscall (pytime_syscall, pytime_darwin.go).
//
// orochi: pthread_getcpuclockid (HAVE_PTHREAD_GETCPUCLOCKID) is not
// defined on darwin.

package vm

import (
	"unsafe"

	"golang.org/x/sys/unix"
)

var time_nanosleep_trampoline_addr uintptr

//go:cgo_import_dynamic time_libc_nanosleep nanosleep "/usr/lib/libSystem.B.dylib"

var time_clock_settime_trampoline_addr uintptr

//go:cgo_import_dynamic time_libc_clock_settime clock_settime "/usr/lib/libSystem.B.dylib"

var time_times_trampoline_addr uintptr

//go:cgo_import_dynamic time_libc_times times "/usr/lib/libSystem.B.dylib"

var time_clock_trampoline_addr uintptr

//go:cgo_import_dynamic time_libc_clock clock "/usr/lib/libSystem.B.dylib"

// TZDIR is the directory of the time zone files (Apple's tzfile.h).
const TZDIR = "/var/db/timezone/zoneinfo"

// FILENAME_MAX is the size of a buffer that holds the longest file name
// (<stdio.h>).
const FILENAME_MAX = 1024

// TM_GMTOFF says whether strftime's %z takes the offset from tm_gmtoff;
// Apple's strftime.c is built without it and takes timezone or altzone
// by tm_isdst.
const TM_GMTOFF = false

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
	{"CLOCK_UPTIME_RAW", unix.CLOCK_UPTIME_RAW},
	{"CLOCK_MONOTONIC_RAW_APPROX", unix.CLOCK_MONOTONIC_RAW_APPROX},
	{"CLOCK_UPTIME_RAW_APPROX", unix.CLOCK_UPTIME_RAW_APPROX},
}

// nanosleep is the C library's nanosleep: it returns 0, or -1 with
// ts.errno (C's errno) set.
func nanosleep(ts *ThreadState, rqtp *unix.Timespec, rmtp *unix.Timespec) int {
	r1, _, errno := pytime_syscall(time_nanosleep_trampoline_addr, uintptr(unsafe.Pointer(rqtp)), uintptr(unsafe.Pointer(rmtp)), 0)
	if int32(r1) == -1 {
		ts.errno = int(errno)
		return -1
	}
	return int(int32(r1))
}

// clock_settime is the C library's clock_settime: it returns 0, or -1 with
// ts.errno (C's errno) set.
func clock_settime(ts *ThreadState, clk_id int32, tp *unix.Timespec) int {
	r1, _, errno := pytime_syscall(time_clock_settime_trampoline_addr, uintptr(clk_id), uintptr(unsafe.Pointer(tp)), 0)
	if int32(r1) == -1 {
		ts.errno = int(errno)
		return -1
	}
	return int(int32(r1))
}

// times is the C library's times: it fills *buffer and returns the elapsed
// real time in clock ticks, or -1 ((clock_t)-1, clock_t being an unsigned
// long).
func times(buffer *tms) int64 {
	r1, _, _ := pytime_syscall(time_times_trampoline_addr, uintptr(unsafe.Pointer(buffer)), 0, 0)
	return int64(r1)
}

// clock is the C library's clock: the processor time of the process in
// units of 1/CLOCKS_PER_SEC seconds, or -1 ((clock_t)-1).
func clock() int64 {
	r1, _, _ := pytime_syscall(time_clock_trampoline_addr, 0, 0, 0)
	return int64(r1)
}

// time.sleep() implementation.
// On error, raise an exception and return -1.
// On success, return 0.
func pysleep(ts *ThreadState, timeout PyTime_t) int {
	// HAVE_NANOSLEEP
	var timeout_ts timespec
	var deadline, monotonic PyTime_t
	var err int

	if PyTime_Monotonic(ts, &monotonic) < 0 {
		return -1
	}
	deadline = monotonic + timeout

	for {
		if _PyTime_AsTimespec(ts, timeout, &timeout_ts) < 0 {
			return -1
		}

		var ret int
		_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
		ret = nanosleep(ts, &unix.Timespec{Sec: timeout_ts.tv_sec, Nsec: timeout_ts.tv_nsec}, nil)
		err = ts.errno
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

		if PyTime_Monotonic(ts, &monotonic) < 0 {
			return -1
		}
		timeout = deadline - monotonic
		if timeout < 0 {
			break
		}
		/* retry with the recomputed delay */
	}

	return 0
}
