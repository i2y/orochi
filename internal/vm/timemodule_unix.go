//go:build darwin || linux

// The parts of Modules/timemodule.c and Modules/clinic/timemodule.c.h of
// CPython 3.15.3 (see timemodule.go) that darwin and linux share: the
// clock_* functions (HAVE_CLOCK_GETTIME, HAVE_CLOCK_SETTIME,
// HAVE_CLOCK_GETRES), tzset (HAVE_WORKING_TZSET), and the process and
// thread clocks of clock_gettime, getrusage and times.

package vm

import (
	"time"

	"golang.org/x/sys/unix"
)

// HAVE_STRUCT_TM_TM_ZONE says that struct tm has tm_zone and tm_gmtoff.
const HAVE_STRUCT_TM_TM_ZONE = true

// HAVE_DECL_TZNAME is not defined: configure's AC_STRUCT_TIMEZONE checks
// the declaration of tzname only when struct tm has no tm_zone, and darwin's
// and glibc's have one. So init_timezone takes the zones of January and
// July from localtime(), and the C library's timezone, daylight and tzname
// (_Py_timezone, _Py_daylight and time_tznames below) go unused.
const HAVE_DECL_TZNAME = false

// _MSC_VER is false: the C compiler is not Microsoft's.
const _MSC_VER = false

// CLOCKS_PER_SEC is the frequency of clock(), in hertz.
const CLOCKS_PER_SEC = 1000000

// time_EINVAL is the errno EINVAL.
const time_EINVAL = int(unix.EINVAL)

// c_time is time(NULL).
func c_time() time_t {
	var tsp unix.Timespec
	if unix.ClockGettime(unix.CLOCK_REALTIME, &tsp) != nil {
		return -1
	}
	return time_t(tsp.Sec)
}

// time_clockid_converter is the converter of a clockid_t argument.
func time_clockid_converter(ts *ThreadState, obj Value, p *int32) bool {
	clk_id := PyLong_AsInt(ts, obj)
	if clk_id == -1 && PyErr_Occurred(ts) != nil {
		PyErr_Format(ts, PyExc_TypeError,
			"clk_id should be integer, not %s",
			_PyType_Name(Py_TYPE(obj)))
		return false
	}

	*p = int32(clk_id)
	return true
}

// sandbox_clock_known reports whether clk_id is a clock that the module has
// a name for. On linux other numbers name the clocks of other processes and
// those of descriptors (clock_getcpuclockid(3)).
func sandbox_clock_known(clk_id int32) bool {
	for _, c := range time_clock_macros {
		if c.value == int64(clk_id) {
			return true
		}
	}
	return false
}

// sandbox_denies_clock reports whether a sandbox refuses the clock clk_id: it
// raises the PermissionError then.
func sandbox_denies_clock(ts *ThreadState, clk_id int32) bool {
	return ts.interp.sandbox != nil && sandbox_denies_the_clock(ts, clk_id)
}

// sandbox_denies_the_clock is sandbox_denies_clock in a sandbox.
func sandbox_denies_the_clock(ts *ThreadState, clk_id int32) bool {
	if !sandbox_clock_known(clk_id) {
		sandboxForbid(ts)
		return true
	}
	return sandboxRecordsValue(ts, int(clk_id))
}

func time_clock_gettime_impl(ts *ThreadState, module Value, clk_id int32) Value {
	if sandbox_denies_clock(ts, clk_id) { // orochi: sandbox.go
		return NULL
	}
	var tp unix.Timespec
	if err := unix.ClockGettime(clk_id, &tp); err != nil {
		PyErr_SetFromErrno(ts, PyExc_OSError, posix_errno(err))
		return NULL
	}
	return PyFloat_FromDouble(float64(tp.Sec) + float64(tp.Nsec)*1e-9)
}

func time_clock_gettime_ns_impl(ts *ThreadState, module Value, clk_id int32) Value {
	if sandbox_denies_clock(ts, clk_id) { // orochi: sandbox.go
		return NULL
	}
	var tsp unix.Timespec
	if err := unix.ClockGettime(clk_id, &tsp); err != nil {
		PyErr_SetFromErrno(ts, PyExc_OSError, posix_errno(err))
		return NULL
	}

	var t PyTime_t
	if _PyTime_FromTimespec(ts, &t, &timespec{time_t(tsp.Sec), int64(tsp.Nsec)}) < 0 {
		return NULL
	}
	return _PyTime_AsLong(t)
}

const time_clock_gettime__doc__ = "clock_gettime($module, clk_id, /)\n" +
	"--\n" +
	"\n" +
	"Return the time of the specified clock clk_id as a float."

func time_clock_gettime(ts *ThreadState, module Value, arg Value) Value {
	var return_value Value
	var clk_id int32

	if !time_clockid_converter(ts, arg, &clk_id) {
		goto exit
	}
	return_value = time_clock_gettime_impl(ts, module, clk_id)

exit:
	return return_value
}

const time_clock_gettime_ns__doc__ = "clock_gettime_ns($module, clk_id, /)\n" +
	"--\n" +
	"\n" +
	"Return the time of the specified clock clk_id as nanoseconds (int)."

func time_clock_gettime_ns(ts *ThreadState, module Value, arg Value) Value {
	var return_value Value
	var clk_id int32

	if !time_clockid_converter(ts, arg, &clk_id) {
		goto exit
	}
	return_value = time_clock_gettime_ns_impl(ts, module, clk_id)

exit:
	return return_value
}

func time_clock_settime(ts *ThreadState, self Value, args *TupleObject) Value {
	var clk_id int
	var obj Value
	var t PyTime_t
	var tp timespec
	var ret int

	if !PyArg_ParseTuple(ts, args, "iO:clock_settime", &clk_id, &obj) {
		return NULL
	}
	if ts.interp.sandbox != nil {
		// orochi: the clocks are the system's (sandbox.go).
		return sandboxForbid(ts)
	}

	if _PyTime_FromSecondsObject(ts, &t, obj, _PyTime_ROUND_FLOOR) < 0 {
		return NULL
	}

	if _PyTime_AsTimespec(ts, t, &tp) == -1 {
		return NULL
	}

	ret = clock_settime(ts, int32(clk_id), &unix.Timespec{Sec: tp.tv_sec, Nsec: tp.tv_nsec})
	if ret != 0 {
		PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
		return NULL
	}
	return Py_None
}

const clock_settime_doc = "clock_settime(clk_id, time)\n" +
	"\n" +
	"Set the time of the specified clock clk_id."

func time_clock_settime_ns(ts *ThreadState, self Value, args *TupleObject) Value {
	var clk_id int
	var obj Value
	var t PyTime_t
	var tsp timespec
	var ret int

	if !PyArg_ParseTuple(ts, args, "iO:clock_settime", &clk_id, &obj) {
		return NULL
	}
	if ts.interp.sandbox != nil {
		// orochi: the clocks are the system's (sandbox.go).
		return sandboxForbid(ts)
	}

	if PyLong_AsInt64(ts, obj, (*int64)(&t)) < 0 {
		return NULL
	}
	if _PyTime_AsTimespec(ts, t, &tsp) == -1 {
		return NULL
	}

	ret = clock_settime(ts, int32(clk_id), &unix.Timespec{Sec: tsp.tv_sec, Nsec: tsp.tv_nsec})
	if ret != 0 {
		PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
		return NULL
	}
	return Py_None
}

const clock_settime_ns_doc = "clock_settime_ns(clk_id, time)\n" +
	"\n" +
	"Set the time of the specified clock clk_id with nanoseconds."

func time_clock_getres(ts *ThreadState, self Value, args *TupleObject) Value {
	var ret int
	var clk_id int
	var tp unix.Timespec

	if !PyArg_ParseTuple(ts, args, "i:clock_getres", &clk_id) {
		return NULL
	}

	if sandbox_denies_clock(ts, int32(clk_id)) { // orochi: sandbox.go
		return NULL
	}
	ret = clock_getres(ts, int32(clk_id), &tp)
	if ret != 0 {
		PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
		return NULL
	}

	return PyFloat_FromDouble(float64(tp.Sec) + float64(tp.Nsec)*1e-9)
}

const clock_getres_doc = "clock_getres(clk_id) -> floating-point number\n" +
	"\n" +
	"Return the resolution (precision) of the specified clock clk_id."

// time_clock_methods are the entries of time_methods for
// HAVE_CLOCK_GETTIME, HAVE_CLOCK_SETTIME and HAVE_CLOCK_GETRES.
var time_clock_methods = []PyMethodDef{
	{MlName: "clock_gettime", MlMeth: methO(time_clock_gettime), MlFlags: METH_O, MlDoc: time_clock_gettime__doc__},
	{MlName: "clock_gettime_ns", MlMeth: methO(time_clock_gettime_ns), MlFlags: METH_O, MlDoc: time_clock_gettime_ns__doc__},
	{MlName: "clock_settime", MlMeth: methVarargs(time_clock_settime), MlFlags: METH_VARARGS, MlDoc: clock_settime_doc},
	{MlName: "clock_settime_ns", MlMeth: methVarargs(time_clock_settime_ns), MlFlags: METH_VARARGS, MlDoc: clock_settime_ns_doc},
	{MlName: "clock_getres", MlMeth: methVarargs(time_clock_getres), MlFlags: METH_VARARGS, MlDoc: clock_getres_doc},
}

// time_tzset_methods are the entries of time_methods for
// HAVE_WORKING_TZSET.
var time_tzset_methods = []PyMethodDef{
	{MlName: "tzset", MlMeth: methNoargs(time_tzset), MlFlags: METH_NOARGS, MlDoc: tzset_doc},
}

// tms is the struct tms of times(): times in clock ticks.
type tms struct {
	tms_utime  int64 /* [XSI] User CPU time */
	tms_stime  int64 /* [XSI] System CPU time */
	tms_cutime int64 /* [XSI] Terminated children user CPU time */
	tms_cstime int64 /* [XSI] Terminated children System CPU time */
}

func process_time_times(state *time_module_state, tp *PyTime_t,
	info *_Py_clock_info_t) int {
	base := &state.times_base

	var process tms
	if times(&process) == -1 {
		return 0
	}

	if info != nil {
		info.implementation = "times()"
		info.resolution = _PyTimeFraction_Resolution(base)
		info.monotonic = 1
		info.adjustable = 0
	}

	var ns PyTime_t
	ns = _PyTimeFraction_Mul(process.tms_utime, base)
	ns += _PyTimeFraction_Mul(process.tms_stime, base)
	*tp = ns
	return 1
}

func py_process_time(ts *ThreadState, state *time_module_state, tp *PyTime_t,
	info *_Py_clock_info_t) int {
	/* clock_gettime */
	var tsp unix.Timespec

	{
		const clk_id = unix.CLOCK_PROCESS_CPUTIME_ID
		const function = "clock_gettime(CLOCK_PROCESS_CPUTIME_ID)"

		if unix.ClockGettime(clk_id, &tsp) == nil {
			if info != nil {
				var res unix.Timespec
				info.implementation = function
				info.monotonic = 1
				info.adjustable = 0
				if clock_getres(ts, clk_id, &res) != 0 {
					PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
					return -1
				}
				info.resolution = float64(res.Sec) + float64(res.Nsec)*1e-9
			}

			if _PyTime_FromTimespec(ts, tp, &timespec{time_t(tsp.Sec), int64(tsp.Nsec)}) < 0 {
				return -1
			}
			return 0
		}
	}

	/* getrusage(RUSAGE_SELF) */
	var ru unix.Rusage

	if unix.Getrusage(unix.RUSAGE_SELF, &ru) == nil {
		var utime, stime PyTime_t

		if info != nil {
			info.implementation = "getrusage(RUSAGE_SELF)"
			info.monotonic = 1
			info.adjustable = 0
			info.resolution = 1e-6
		}

		if _PyTime_FromTimeval(ts, &utime, &timeval{time_t(ru.Utime.Sec), int64(ru.Utime.Usec)}) < 0 {
			return -1
		}
		if _PyTime_FromTimeval(ts, &stime, &timeval{time_t(ru.Stime.Sec), int64(ru.Stime.Usec)}) < 0 {
			return -1
		}

		total := utime + stime
		*tp = total
		return 0
	}

	/* times() */
	res := process_time_times(state, tp, info)
	if res < 0 {
		return -1
	}
	if res == 1 {
		return 0
	}
	// times() failed, ignore failure

	/* clock(). Python 3 requires clock() to build (see gh-66814) */
	return py_clock(ts, state, tp, info)
}

func _PyTime_GetThreadTimeWithInfo(ts *ThreadState, tp *PyTime_t, info *_Py_clock_info_t) int {
	var tsp unix.Timespec
	const clk_id = unix.CLOCK_THREAD_CPUTIME_ID
	const function = "clock_gettime(CLOCK_THREAD_CPUTIME_ID)"

	if err := unix.ClockGettime(clk_id, &tsp); err != nil {
		PyErr_SetFromErrno(ts, PyExc_OSError, posix_errno(err))
		return -1
	}
	if info != nil {
		var res unix.Timespec
		info.implementation = function
		info.monotonic = 1
		info.adjustable = 0
		if clock_getres(ts, clk_id, &res) != 0 {
			PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
			return -1
		}
		info.resolution = float64(res.Sec) + float64(res.Nsec)*1e-9
	}

	if _PyTime_FromTimespec(ts, tp, &timespec{time_t(tsp.Sec), int64(tsp.Nsec)}) < 0 {
		return -1
	}
	return 0
}

// _Py_timezone is the C library's timezone.
func _Py_timezone(ts *ThreadState) int64 {
	lt := get_libc_time(ts)
	lt.lcl_rwlock.Lock()
	defer lt.lcl_rwlock.Unlock()
	return lt.timezone
}

// _Py_daylight is the C library's daylight.
func _Py_daylight(ts *ThreadState) int64 {
	lt := get_libc_time(ts)
	lt.lcl_rwlock.Lock()
	defer lt.lcl_rwlock.Unlock()
	return int64(lt.daylight)
}

// time_tznames returns the items of time.tzname that init_timezone makes
// (HAVE_DECL_TZNAME): the C library's tzname, decoded from the locale's
// encoding, or NULL with an exception.
func time_tznames(ts *ThreadState) (otz0, otz1 Value) {
	lt := get_libc_time(ts)
	var tzname0, tzname1 string
	with_lock(&lt.lcl_rwlock, func() { tzname0, tzname1 = lt.get_tzname(0), lt.get_tzname(1) })
	otz0 = PyUnicode_DecodeLocale(ts, tzname0, cstr("surrogateescape"))
	if otz0.IsNULL() {
		return NULL, NULL
	}
	otz1 = PyUnicode_DecodeLocale(ts, tzname1, cstr("surrogateescape"))
	if otz1.IsNULL() {
		return NULL, NULL
	}
	return otz0, otz1
}

// localtime_zone is the zone of time_localtime without
// HAVE_STRUCT_TM_TM_ZONE (strftime "%Z"); struct tm has tm_zone here.
func localtime_zone(ts *ThreadState, p *tm) string {
	return p.tm_zone
}

// time_decode_locale is PyUnicode_DecodeLocale(s, "surrogateescape").
func time_decode_locale(ts *ThreadState, s string) Value {
	return PyUnicode_DecodeLocale(ts, s, cstr("surrogateescape"))
}

// time_exec_platform is the part of time_exec for the platform (HAVE_TIMES;
// musl's utc_string is left out).
func time_exec_platform(ts *ThreadState, state *time_module_state) int {
	// gh-115714: Don't use times() on WASI.
	var ticks_per_second int64
	if _Py_GetTicksPerSecond(&ticks_per_second) < 0 {
		PyErr_SetString(ts, PyExc_RuntimeError,
			"cannot read ticks_per_second")
		return -1
	}
	if _PyTimeFraction_Set(&state.times_base, SEC_TO_NS,
		ticks_per_second) < 0 {
		PyErr_Format(ts, PyExc_OverflowError, "ticks_per_second is too large")
		return -1
	}
	return 0
}

// time.sleep() implementation.
// On error, raise an exception and return -1.
// On success, return 0.
//
// orochi: neither nanosleep (HAVE_NANOSLEEP, darwin) nor clock_nanosleep
// (HAVE_CLOCK_NANOSLEEP, linux): Go's runtime takes the process's signals
// on threads of its own, so a signal never interrupts the system call of
// the thread that sleeps (there is no EINTR). The wait is a timer of Go's
// runtime, which ends when the hub trips a signal of the run or keeps one
// pending (the run's event of signalmodule_unix.go); that is the EINTR of
// C's nanosleep, and what follows it is CPython's: the signals are checked
// (PyErr_CheckSignals) and the sleep goes on with the delay that remains
// (PEP 475), recomputed from the monotonic clock as in C.
func pysleep(ts *ThreadState, timeout PyTime_t) int {
	var deadline, monotonic PyTime_t

	if PyTime_Monotonic(ts, &monotonic) < 0 {
		return -1
	}
	deadline = monotonic + timeout

	for {
		if pysleepWait(ts, timeout) {
			break
		}

		/* sleep was interrupted by a signal */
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

// pysleepWait sleeps for timeout nanoseconds, with the GIL released. It
// returns true when the time passed, and false when the hub tripped a
// signal of the run of ts, kept one pending, or tripped one that was sent
// to the thread of ts (signal.pthread_kill), first, or when the
// cancellation of the Run of ts interrupts the sleep (cancel.go).
func pysleepWait(ts *ThreadState, timeout PyTime_t) bool {
	var ev, cev <-chan struct{}
	var n uint64
	var state *_signals_runtime_state
	if state = sighub_state(ts.interp); state != nil {
		n = state.trips.Load()
	}
	intrs := ts.sigIntrs.Load()
	// The finalizers of an idle run wake the main thread (idlegc.go).
	e := eintr_start(ts)
	c, stage, pre := cancel_wait(ts)
	if pre {
		return false
	}
	d := time.Duration(timeout)
	if d < 0 {
		d = 0
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	for {
		if state != nil {
			ev = state.signal_event()
			if state.trips.Load() != n || ts.sigIntrs.Load() != intrs || e.interrupted() {
				return false
			}
		}
		if c != nil {
			cev = c.hub.event()
			if cancel_moved(c, stage) {
				return false
			}
		}
		_save := PyEval_SaveThreadToWait(ts) // Py_BEGIN_ALLOW_THREADS
		var done bool
		select {
		case <-timer.C:
			done = true
		case <-ev:
		case <-cev:
		case <-run_end_event(ts): // the thread ends below (runtime_end.go)
		}
		PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS
		if done {
			return true
		}
		if state == nil && c == nil {
			// No run and no cancellation: only the timer ends the wait.
			<-timer.C
			return true
		}
	}
}
