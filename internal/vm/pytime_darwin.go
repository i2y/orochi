// The darwin parts of Python/pytime.c of CPython 3.14.6 (see pytime.go):
// the monotonic clock, mach_absolute_time() with the time base of
// mach_timebase_info().
//
// orochi: the C library functions that golang.org/x/sys/unix does not
// provide (mach_absolute_time, mach_timebase_info and clock_getres) are
// called as that package calls the others: through trampolines
// (pytime_darwin.s) and the runtime's syscall.syscall.

package vm

import (
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

//go:linkname pytime_syscall syscall.syscall
func pytime_syscall(fn, a1, a2, a3 uintptr) (r1, r2 uintptr, err syscall.Errno)

var pytime_mach_absolute_time_trampoline_addr uintptr

//go:cgo_import_dynamic pytime_libc_mach_absolute_time mach_absolute_time "/usr/lib/libSystem.B.dylib"

var pytime_mach_timebase_info_trampoline_addr uintptr

//go:cgo_import_dynamic pytime_libc_mach_timebase_info mach_timebase_info "/usr/lib/libSystem.B.dylib"

var pytime_clock_getres_trampoline_addr uintptr

//go:cgo_import_dynamic pytime_libc_clock_getres clock_getres "/usr/lib/libSystem.B.dylib"

// mach_timebase_info_data_t is the time base of mach_absolute_time():
// numer/denom nanoseconds per tick.
type mach_timebase_info_data_t struct {
	numer uint32
	denom uint32
}

// mach_absolute_time returns the ticks of the monotonic clock.
func mach_absolute_time() uint64 {
	r1, _, _ := pytime_syscall(pytime_mach_absolute_time_trampoline_addr, 0, 0, 0)
	return uint64(r1)
}

// mach_timebase_info stores the time base of mach_absolute_time() in *info
// and returns a kern_return_t.
func mach_timebase_info(info *mach_timebase_info_data_t) int32 {
	r1, _, _ := pytime_syscall(pytime_mach_timebase_info_trampoline_addr, uintptr(unsafe.Pointer(info)), 0, 0)
	return int32(r1)
}

// clock_getres is the C library's clock_getres: it stores the resolution
// of the clock clk_id in *res and returns 0, or sets ts.errno (C's errno)
// and returns -1.
func clock_getres(ts *ThreadState, clk_id int32, res *unix.Timespec) int {
	r1, _, errno := pytime_syscall(pytime_clock_getres_trampoline_addr, uintptr(clk_id), uintptr(unsafe.Pointer(res)), 0)
	if int32(r1) == -1 {
		ts.errno = int(errno)
		return -1
	}
	return int(int32(r1))
}

// py_mach_timebase_info sets *base to the time base of mach_absolute_time().
func py_mach_timebase_info(base *_PyTimeFraction) PyStatus {
	var timebase mach_timebase_info_data_t
	// According to the Technical Q&A QA1398, mach_timebase_info() cannot
	// fail: https://developer.apple.com/library/mac/#qa/qa1398/
	_ = mach_timebase_info(&timebase)

	// Check that timebase.numer and timebase.denom can be casted to
	// PyTime_t. In practice, timebase uses uint32_t, so casting cannot
	// overflow. At the end, only make sure that the type is uint32_t
	// (PyTime_t is 64-bit long).
	numer := PyTime_t(timebase.numer)
	denom := PyTime_t(timebase.denom)

	// Known time bases:
	//
	// * (1, 1) on Intel: 1 ns
	// * (1000000000, 33333335) on PowerPC: ~30 ns
	// * (1000000000, 25000000) on PowerPC: 40 ns
	if _PyTimeFraction_Set(base, numer, denom) < 0 {
		return _PyStatus_ERR("invalid mach_timebase_info")
	}
	return PyStatus_Ok()
}

// gmtime_tm_zone is the tm_zone of the broken-down times of darwin's
// gmtime_r.
const gmtime_tm_zone = "UTC"

// _PyTime_Init initializes the clocks' runtime state: the time base of
// mach_absolute_time().
func _PyTime_Init(state *_Py_time_runtime_state) PyStatus {
	return py_mach_timebase_info(&state.base)
}

// N.B. If raise_exc=0, this may be called without a thread state.
func py_get_monotonic_clock(ts *ThreadState, tp *PyTime_t, info *_Py_clock_info_t, raise_exc bool) int {
	if info != nil {
		info.implementation = "mach_absolute_time()"
		info.resolution = _PyTimeFraction_Resolution(&_PyRuntime_time.base)
		info.monotonic = 1
		info.adjustable = 0
	}

	uticks := mach_absolute_time()
	// unsigned => signed
	ticks := PyTime_t(uticks)

	ns := _PyTimeFraction_Mul(ticks, &_PyRuntime_time.base)
	*tp = ns
	return 0
}
