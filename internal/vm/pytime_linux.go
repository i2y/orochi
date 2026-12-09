// The linux parts of Python/pytime.c of CPython 3.14.6 (see pytime.go):
// the monotonic clock, clock_gettime(CLOCK_MONOTONIC).

package vm

import "golang.org/x/sys/unix"

// clock_getres is the C library's clock_getres: it stores the resolution
// of the clock clk_id in *res and returns 0, or sets ts.errno (C's errno)
// and returns -1.
func clock_getres(ts *ThreadState, clk_id int32, res *unix.Timespec) int {
	if err := unix.ClockGetres(clk_id, res); err != nil {
		ts.errno = posix_errno(err)
		return -1
	}
	return 0
}

// gmtime_tm_zone is the tm_zone of the broken-down times of glibc's
// gmtime_r.
const gmtime_tm_zone = "GMT"

// _PyTime_Init initializes the clocks' runtime state. There is nothing to
// do on linux.
func _PyTime_Init(state *_Py_time_runtime_state) PyStatus {
	return PyStatus_Ok()
}

// N.B. If raise_exc=0, this may be called without a thread state.
func py_get_monotonic_clock(ts *ThreadState, tp *PyTime_t, info *_Py_clock_info_t, raise_exc bool) int {
	// orochi: CLOCK_HIGHRES is Solaris's.
	const clk_id = unix.CLOCK_MONOTONIC
	const implementation = "clock_gettime(CLOCK_MONOTONIC)"

	var tsp unix.Timespec
	if err := unix.ClockGettime(clk_id, &tsp); err != nil {
		if raise_exc {
			PyErr_SetFromErrno(ts, PyExc_OSError, posix_errno(err))
			return -1
		}
		return -1
	}

	if pytime_fromtimespec(ts, tp, &timespec{time_t(tsp.Sec), int64(tsp.Nsec)}, raise_exc) < 0 {
		return -1
	}

	if info != nil {
		info.monotonic = 1
		info.implementation = implementation
		info.adjustable = 0
		var res unix.Timespec
		if clock_getres(ts, clk_id, &res) != 0 {
			PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
			return -1
		}
		info.resolution = float64(res.Sec) + float64(res.Nsec)*1e-9
	}
	return 0
}
