// The Windows parts of Modules/timemodule.c of CPython 3.15.3 (see
// timemodule.go): the process and thread clocks of GetProcessTimes() and
// GetThreadTimes(), pysleep with a waitable timer, init_timezone's names of
// GetTimeZoneInformation() (HAVE_DECL_TZNAME), and the functions of the C
// runtime (the UCRT) that the module calls: time, mktime, wcsftime,
// strftime, clock and tzset with its timezone and daylight.
// HAVE_CLOCK_GETTIME, HAVE_WORKING_TZSET, HAVE_TIMES and
// HAVE_STRUCT_TM_TM_ZONE are not defined.
//
// orochi:
//   - The UCRT's functions are called through ucrtbase.dll, as
//     pytime_windows.go calls localtime_s and gmtime_s. Around wcsftime the
//     thread's invalid parameter handler is silenced and C's errno read, as
//     _Py_BEGIN_SUPPRESS_IPH and _Py_END_SUPPRESS_IPH silence it, the
//     goroutine staying on its thread meanwhile.
//   - The UCRT reads TZ from its own copy of the environment, which
//     orochi's os.environ and os.putenv do not change (they change the
//     process's), so the UCRT's time zone is the one of the TZ that the
//     process started with.
//   - PyErr_SetFromWindowsErr is time_SetFromWindowsErr: errors.go has
//     none yet. Its message is Go's FormatMessage (in US English, where
//     CPython's is in the user's language).
//   - Only the main thread can be interrupted by SIGINT in CPython, through
//     the event of _PyOS_SigintEvent, which orochi does not have: pysleep
//     waits on the timer alone in every thread (the branch of the other
//     threads), so Ctrl+C does not cut a sleep short.
//   - PyUnicode_DecodeLocale (fileutils.go has it for darwin and linux
//     only) is MultiByteToWideChar of the ANSI code page, the encoding of the
//     user's default locale that CPython's LC_CTYPE is, without
//     surrogateescape. PyUnicode_FromWideChar is time_FromWideChar (UTF-16).
//   - The thread_time() of a goroutine measures the thread that runs it (see
//     timemodule.go).

package vm

import (
	"runtime"
	"strings"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	time_kernel32               = windows.NewLazySystemDLL("kernel32.dll")
	time_CreateWaitableTimerExW = time_kernel32.NewProc("CreateWaitableTimerExW")
	time_SetWaitableTimerEx     = time_kernel32.NewProc("SetWaitableTimerEx")
	time_GetThreadTimes         = time_kernel32.NewProc("GetThreadTimes")

	time_ucrtbase      = windows.NewLazySystemDLL("ucrtbase.dll")
	time_ucrt_time64   = time_ucrtbase.NewProc("_time64")
	time_ucrt_mktime64 = time_ucrtbase.NewProc("_mktime64")
	time_ucrt_wcsftime = time_ucrtbase.NewProc("wcsftime")
	time_ucrt_strftime = time_ucrtbase.NewProc("strftime")
	time_ucrt_clock    = time_ucrtbase.NewProc("clock")
	time_ucrt_tzset    = time_ucrtbase.NewProc("_tzset")
	time_ucrt_timezone = time_ucrtbase.NewProc("_get_timezone")
	time_ucrt_daylight = time_ucrtbase.NewProc("_get_daylight")
	time_ucrt_geterrno = time_ucrtbase.NewProc("_get_errno")
	time_ucrt_seterrno = time_ucrtbase.NewProc("_set_errno")
	time_ucrt_set_iph  = time_ucrtbase.NewProc("_set_thread_local_invalid_parameter_handler")
)

// time_silent_iph is _Py_silent_invalid_parameter_handler.
var time_silent_iph = windows.NewCallback(func(expression, function, file, line, pReserved uintptr) uintptr {
	return 0
})

// HAVE_STRUCT_TM_TM_ZONE says that struct tm has tm_zone and tm_gmtoff.
const HAVE_STRUCT_TM_TM_ZONE = false

// HAVE_DECL_TZNAME says that <time.h> declares tzname.
const HAVE_DECL_TZNAME = true

// _MSC_VER is true: the C compiler is Microsoft's.
const _MSC_VER = true

// CLOCKS_PER_SEC is the frequency of clock(), in hertz.
const CLOCKS_PER_SEC = 1000

// time_EINVAL is the errno EINVAL of the UCRT.
const time_EINVAL = 22

// sizeof_time_char is sizeof(wchar_t).
const sizeof_time_char = 2

const (
	TIMER_ALL_ACCESS                      = 0x1F0003
	CREATE_WAITABLE_TIMER_HIGH_RESOLUTION = 0x00000002
	CP_ACP                                = 0 // default to ANSI code page
)

// time_clock_methods are empty: HAVE_CLOCK_GETTIME, HAVE_CLOCK_SETTIME and
// HAVE_CLOCK_GETRES are not defined.
var time_clock_methods []PyMethodDef

// time_tzset_methods are empty: HAVE_WORKING_TZSET is not defined.
var time_tzset_methods []PyMethodDef

// time_clock_macros are empty (see time_clock_methods).
var time_clock_macros []struct {
	name  string
	value int64
}

// timer_flags is the flags of CreateWaitableTimerExW: (DWORD)-1 until
// time_exec tests them.
var timer_flags atomic.Uint32

func init() {
	timer_flags.Store(^uint32(0))
}

// time_SetFromWindowsErr is PyErr_SetFromWindowsErr(0) for the error e,
// which a call of the Windows API returned (its GetLastError()).
func time_SetFromWindowsErr(ts *ThreadState, e error) {
	var err uint32
	if en, ok := e.(windows.Errno); ok {
		err = uint32(en)
	}
	/* remove trailing cr/lf and dots */
	msg := strings.TrimRightFunc(windows.Errno(err).Error(), func(c rune) bool {
		return c <= ' ' || c == '.'
	})
	message := PyUnicode_FromString(msg)
	/* This is the constructor signature for OSError.
	   The POSIX translation will be figured out by the constructor. */
	args := PyTuple_Pack(MakeInt(0), message, Py_None, MakeInt(int64(err)), Py_None)
	v := PyObject_Call(ts, typeValue(PyExc_OSError), asTuple(args), nil)
	if !v.IsNULL() {
		PyErr_SetObject(ts, Py_TYPE(v), v)
	}
}

// time_FromWideChar is PyUnicode_FromWideChar of UTF-16 code units: a
// surrogate pair is one character, and a lone surrogate stays.
func time_FromWideChar(w []uint16) Value {
	cps := make([]rune, 0, len(w))
	for i := 0; i < len(w); i++ {
		c := rune(w[i])
		if 0xD800 <= c && c <= 0xDBFF && i+1 < len(w) && 0xDC00 <= w[i+1] && w[i+1] <= 0xDFFF {
			c = 0x10000 + (c-0xD800)<<10 + (rune(w[i+1]) - 0xDC00)
			i++
		}
		cps = append(cps, c)
	}
	return PyUnicode_FromRunes(cps)
}

// time_wcslen is the length of the NUL-terminated wide string w.
func time_wcslen(w []uint16) int {
	for i, c := range w {
		if c == 0 {
			return i
		}
	}
	return len(w)
}

// time_decode_locale is PyUnicode_DecodeLocale(s, "surrogateescape") (see
// the header).
func time_decode_locale(ts *ThreadState, s string) Value {
	if s == "" {
		return PyUnicode_FromRunes(nil)
	}
	b := []byte(s)
	n, err := windows.MultiByteToWideChar(CP_ACP, 0, &b[0], int32(len(b)), nil, 0)
	if err != nil {
		time_SetFromWindowsErr(ts, err)
		return NULL
	}
	w := make([]uint16, n)
	n, err = windows.MultiByteToWideChar(CP_ACP, 0, &b[0], int32(len(b)), &w[0], n)
	if err != nil {
		time_SetFromWindowsErr(ts, err)
		return NULL
	}
	return time_FromWideChar(w[:n])
}

// time_crt_tm returns the C runtime's struct tm of *p.
func time_crt_tm(p *tm) crt_tm {
	return crt_tm{
		tm_sec:   int32(p.tm_sec),
		tm_min:   int32(p.tm_min),
		tm_hour:  int32(p.tm_hour),
		tm_mday:  int32(p.tm_mday),
		tm_mon:   int32(p.tm_mon),
		tm_year:  int32(p.tm_year),
		tm_wday:  int32(p.tm_wday),
		tm_yday:  int32(p.tm_yday),
		tm_isdst: int32(p.tm_isdst),
	}
}

// c_time is time(NULL): the UCRT's _time64.
func c_time() time_t {
	r1, _, _ := time_ucrt_time64.Call(0)
	return time_t(r1)
}

// mktime is the UCRT's mktime (_mktime64), which normalizes *p.
func mktime(ts *ThreadState, p *tm) time_t {
	ctm := time_crt_tm(p)
	r1, _, _ := time_ucrt_mktime64.Call(uintptr(unsafe.Pointer(&ctm)))
	ctm.set(p)
	return time_t(r1)
}

// wcsftime is the UCRT's wcsftime, whose wide characters are UTF-16 code
// units: wcs receives the characters of the code units. It sets ts.errno
// to C's errno.
func wcsftime(ts *ThreadState, wcs []rune, format []rune, timeptr *tm) int {
	wformat := make([]uint16, 0, len(format)+1)
	for _, c := range format {
		wformat = append(wformat, uint16(c)) // the format is ASCII
	}
	wformat = append(wformat, 0)
	buf := make([]uint16, len(wcs))
	ctm := time_crt_tm(timeptr)

	// orochi: errno is the thread's, so the calls stay on one thread.
	runtime.LockOSThread()
	time_ucrt_seterrno.Call(0)
	old, _, _ := time_ucrt_set_iph.Call(time_silent_iph) // _Py_BEGIN_SUPPRESS_IPH
	var r1 uintptr
	if len(buf) > 0 {
		r1, _, _ = time_ucrt_wcsftime.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)),
			uintptr(unsafe.Pointer(&wformat[0])), uintptr(unsafe.Pointer(&ctm)))
	} else {
		r1, _, _ = time_ucrt_wcsftime.Call(0, 0,
			uintptr(unsafe.Pointer(&wformat[0])), uintptr(unsafe.Pointer(&ctm)))
	}
	time_ucrt_set_iph.Call(old) // _Py_END_SUPPRESS_IPH
	var errno int32
	time_ucrt_geterrno.Call(uintptr(unsafe.Pointer(&errno)))
	ts.errno = int(errno)
	runtime.UnlockOSThread()

	n := int(r1)
	if n == 0 {
		return 0
	}
	v := time_FromWideChar(buf[:n])
	s := asStr(v)
	k := PyUnicode_GET_LENGTH(s)
	for i := 0; i < k; i++ {
		wcs[i] = PyUnicode_READ_CHAR(s, i)
	}
	return k
}

// localtime_zone is the zone of time_localtime without
// HAVE_STRUCT_TM_TM_ZONE: strftime(zone, sizeof(zone), "%Z", &buf), with
// char zone[100].
func localtime_zone(ts *ThreadState, p *tm) string {
	var zone [100]byte
	format := []byte("%Z\x00")
	ctm := time_crt_tm(p)
	r1, _, _ := time_ucrt_strftime.Call(uintptr(unsafe.Pointer(&zone[0])), uintptr(len(zone)),
		uintptr(unsafe.Pointer(&format[0])), uintptr(unsafe.Pointer(&ctm)))
	return string(zone[:int(r1)])
}

// clock is the UCRT's clock: the wall time since the process started, in
// units of 1/CLOCKS_PER_SEC seconds, or -1.
func clock() int64 {
	r1, _, _ := time_ucrt_clock.Call()
	return int64(int32(r1))
}

// tzset is the UCRT's tzset.
func tzset(ts *ThreadState) {
	time_ucrt_tzset.Call()
}

// _Py_timezone is the UCRT's _timezone.
func _Py_timezone(ts *ThreadState) int64 {
	var tz int32 // long
	time_ucrt_timezone.Call(uintptr(unsafe.Pointer(&tz)))
	return int64(tz)
}

// _Py_daylight is the UCRT's _daylight.
func _Py_daylight(ts *ThreadState) int64 {
	var dl int32
	time_ucrt_daylight.Call(uintptr(unsafe.Pointer(&dl)))
	return int64(dl)
}

// time_tznames returns the items of time.tzname that init_timezone makes
// (MS_WINDOWS): the names of GetTimeZoneInformation().
func time_tznames(ts *ThreadState) (otz0, otz1 Value) {
	var tzinfo windows.Timezoneinformation
	windows.GetTimeZoneInformation(&tzinfo)
	otz0 = time_FromWideChar(tzinfo.StandardName[:time_wcslen(tzinfo.StandardName[:])])
	otz1 = time_FromWideChar(tzinfo.DaylightName[:time_wcslen(tzinfo.DaylightName[:])])
	return otz0, otz1
}

func py_process_time(ts *ThreadState, state *time_module_state, tp *PyTime_t,
	info *_Py_clock_info_t) int {
	var process windows.Handle
	var creation_time, exit_time, kernel_time, user_time windows.Filetime
	var large uint64 // ULARGE_INTEGER
	var ktime, utime PyTime_t

	process = windows.CurrentProcess()
	err := windows.GetProcessTimes(process, &creation_time, &exit_time,
		&kernel_time, &user_time)
	if err != nil {
		time_SetFromWindowsErr(ts, err)
		return -1
	}

	if info != nil {
		info.implementation = "GetProcessTimes()"
		info.resolution = 1e-7
		info.monotonic = 1
		info.adjustable = 0
	}

	large = uint64(kernel_time.HighDateTime)<<32 | uint64(kernel_time.LowDateTime)
	ktime = PyTime_t(large)

	large = uint64(user_time.HighDateTime)<<32 | uint64(user_time.LowDateTime)
	utime = PyTime_t(large)

	/* ktime and utime have a resolution of 100 nanoseconds */
	*tp = (ktime + utime) * 100
	return 0
}

func _PyTime_GetThreadTimeWithInfo(ts *ThreadState, tp *PyTime_t, info *_Py_clock_info_t) int {
	var thread windows.Handle
	var creation_time, exit_time, kernel_time, user_time windows.Filetime
	var large uint64 // ULARGE_INTEGER
	var ktime, utime PyTime_t

	thread = windows.CurrentThread()
	ok, _, err := time_GetThreadTimes.Call(uintptr(thread),
		uintptr(unsafe.Pointer(&creation_time)), uintptr(unsafe.Pointer(&exit_time)),
		uintptr(unsafe.Pointer(&kernel_time)), uintptr(unsafe.Pointer(&user_time)))
	if ok == 0 {
		time_SetFromWindowsErr(ts, err)
		return -1
	}

	if info != nil {
		info.implementation = "GetThreadTimes()"
		info.resolution = 1e-7
		info.monotonic = 1
		info.adjustable = 0
	}

	large = uint64(kernel_time.HighDateTime)<<32 | uint64(kernel_time.LowDateTime)
	ktime = PyTime_t(large)

	large = uint64(user_time.HighDateTime)<<32 | uint64(user_time.LowDateTime)
	utime = PyTime_t(large)

	/* ktime and utime have a resolution of 100 nanoseconds */
	*tp = (ktime + utime) * 100
	return 0
}

// time_exec_platform is the part of time_exec for the platform: the flags
// of the waitable timers.
func time_exec_platform(ts *ThreadState, state *time_module_state) int {
	if timer_flags.Load() == ^uint32(0) {
		test_flags := uint32(CREATE_WAITABLE_TIMER_HIGH_RESOLUTION)
		timer, _, _ := time_CreateWaitableTimerExW.Call(0, 0, uintptr(test_flags),
			TIMER_ALL_ACCESS)
		if timer == 0 {
			// CREATE_WAITABLE_TIMER_HIGH_RESOLUTION is not supported.
			timer_flags.Store(0)
		} else {
			// CREATE_WAITABLE_TIMER_HIGH_RESOLUTION is supported.
			timer_flags.Store(CREATE_WAITABLE_TIMER_HIGH_RESOLUTION)
			windows.CloseHandle(windows.Handle(timer))
		}
	}
	return 0
}

// time.sleep() implementation.
// On error, raise an exception and return -1.
// On success, return 0.
func pysleep(ts *ThreadState, timeout PyTime_t) int {
	timeout_100ns := _PyTime_As100Nanoseconds(timeout,
		_PyTime_ROUND_CEILING)

	// Maintain Windows Sleep() semantics for time.sleep(0)
	if timeout_100ns == 0 {
		_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
		// A value of zero causes the thread to relinquish the remainder of its
		// time slice to any other thread that is ready to run. If there are no
		// other threads ready to run, the function returns immediately, and
		// the thread continues execution.
		windows.SleepEx(0, false)
		PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS
		return 0
	}

	var relative_timeout int64 // LARGE_INTEGER
	// No need to check for integer overflow, both types are signed
	// SetWaitableTimer(): a negative due time indicates relative time
	relative_timeout = -timeout_100ns

	timer, _, err := time_CreateWaitableTimerExW.Call(0, 0, uintptr(timer_flags.Load()),
		TIMER_ALL_ACCESS)
	if timer == 0 {
		time_SetFromWindowsErr(ts, err)
		return -1
	}

	if ok, _, err := time_SetWaitableTimerEx.Call(timer, uintptr(unsafe.Pointer(&relative_timeout)),
		0,    // no period; the timer is signaled once
		0, 0, // no completion routine
		0, // no wake context; do not resume from suspend
		0, // no tolerable delay for timer coalescing
	); ok == 0 {
		time_SetFromWindowsErr(ts, err)
		windows.CloseHandle(windows.Handle(timer))
		return -1
	}

	// orochi: the branch of the threads other than the main thread (see
	// the header).
	{
		var rc uint32

		_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
		rc, err = windows.WaitForSingleObject(windows.Handle(timer), windows.INFINITE)
		PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS

		if rc == windows.WAIT_FAILED {
			time_SetFromWindowsErr(ts, err)
			windows.CloseHandle(windows.Handle(timer))
			return -1
		}

		// Timer signaled: we are done
	}

	windows.CloseHandle(windows.Handle(timer))
	return 0
}
