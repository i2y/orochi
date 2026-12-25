//go:build darwin || linux

// Translates Modules/signalmodule.c and Modules/clinic/signalmodule.c.h of
// CPython 3.15.3, with the state of Include/internal/pycore_signal.h and
// _Py_Sigset_Converter of Modules/posixmodule.c: the _signal module, the
// table of Python handlers, the tripping of signals and their handling in
// the main thread (PyErr_CheckSignals), PyErr_SetInterruptEx and the
// initialization and finalization of signals.
//
// orochi: how this differs from CPython:
//   - The module is built on darwin and linux, as the posix module is; on
//     other systems (Windows) signalmodule_windows.go keeps the functions
//     that the rest of the interpreter calls, without signals.
//   - The state that CPython keeps for the process (_PyRuntime.signals) is
//     the run's: each run has its own table of Python handlers, made of
//     its own objects, and its main thread runs them
//     (_PyErr_CheckSignalsTstate). The hub keeps it for the run, keyed by
//     the run's _PyRuntimeState (pylifecycle.go), as
//     posixmodule.go keeps its states: _PySignal_Init makes it with C's
//     initial values, and _PySignal_Fini drops it (as does the collection
//     of a run that is never finalized, though the Python handlers that it
//     holds may keep the run alive until then); before _PySignal_Init a
//     run has none, and the functions here find no handlers.
//     unhandled_keyboard_interrupt is _PyRuntimeState's
//     unhandledKeyboardInterrupt.
//   - What the C library and the kernel do with the process's signals
//     (sigaction, the signal mask, raise, pause, sigwait and the others) is
//     the hub's, over Go's os/signal (signalmodule_unix.go, whose header
//     says what Go's runtime keeps and what the hub emulates): C's
//     signal_handler is the hub's catching of a signal (the action
//     signal_handler of PyOS_setsig), and the functions that take a thread
//     state where C reads the current one take the caller's.
//   - Functions take the thread state they act for: PyErr_SetInterruptEx
//     and PyErr_SetInterrupt take the interpreter whose run they act on,
//     _PySignal_Init and _PySignal_Fini the thread state of the run's
//     initialization and finalization. C's errno is the thread state's
//     (ts.errno); trip_signal, which the hub's goroutines call, writes the
//     wakeup fd with a thread state of its own for _Py_write_noraise's
//     errno.
//   - Objects have no reference counts: the module's traverse, clear and
//     free functions are left out, as are the Py_NewRef and Py_DECREF of
//     the handlers; a handler is kept as a pointer to its Value, which
//     loads and stores atomically as C's pointer does.
//   - compare_handler compares two exact ints by their Values, which are
//     the same exactly when the ints are equal (value.go): C's
//     PyObject_RichCompareBool, which it assumes never fails.
//   - _Py_RestoreSignals, which a child process calls between fork and
//     exec, and _PySignal_AfterFork are left out: orochi runs no Go code
//     in a forked child. The emscripten checks and the remote debugger of
//     PyErr_CheckSignals are left out.
//   - The branches of Windows (set_wakeup_fd's sockets, the SIGINT event,
//     the signals of the C runtime) are left out.

package vm

import (
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"weak"

	"golang.org/x/sys/unix"
)

/* Signal module -- many thanks to Lance Ellinghaus */

/* XXX Signals should be recorded per thread, now we have thread state. */

/* --- Include/internal/pycore_signal.h ---------------------------------- */

const INVALID_FD = -1

// orochi: the bits of the tripped flag of a signal: it waits for its handler,
// and it interrupts the calls of the thread that runs the handlers, those that
// C never restarts, and those that C restarts when the action of the signal has
// SA_RESTART (signal_handler_trip).
const (
	sigTripped = 1 << iota
	sigEndsWait
	sigEndsRestartable
)

// _signals_runtime_state is the state of the signals of a run (CPython's
// of the process, _PyRuntime.signals).
type _signals_runtime_state struct {
	handlers [Py_NSIG]struct {
		// tripped and func should be accessed using atomic ops.
		// orochi: tripped holds sigTripped and which calls the signal
		// interrupts.
		tripped atomic.Int32
		func_   atomic.Pointer[Value]
	}
	wakeup struct {
		fd                  atomic.Int32 // sig_atomic_t
		warn_on_full_buffer atomic.Int32
	}
	/* Speed up sigcheck() when none tripped.
	   is_tripped should be accessed using atomic ops. */
	is_tripped atomic.Int32
	/* These objects necessarily belong to the main interpreter. */
	default_handler Value
	ignore_handler  Value

	// orochi: the run in the hub (signalmodule_unix.go): its interpreter
	// (C's _PyInterpreterState_Main(), weak so that the hub does not keep
	// the run alive), the signals that are pending for the process and the
	// masks and the pending signals of its threads (signalmodule_mask.go),
	// the count of its trips and the event that wakes its waits. The hub's
	// mutex guards pend and threads. eintrs counts the trips of the signals
	// whose action has no SA_RESTART (sighub.restart), which interrupt the
	// calls that C restarts under SA_RESTART (signalmodule_eintr.go). wakes
	// counts the times that finalizers woke the main thread's wait
	// (signal_wake).
	interp  weak.Pointer[Interpreter]
	pend    sigpend
	threads sigthreads
	trips   atomic.Uint64
	eintrs  atomic.Uint64
	wakes   atomic.Uint64
	// lateSeen is the count of the trips at which a signal that had come
	// before a wait has interrupted one last (late).
	lateSeen uint64
	eventMu  sync.Mutex
	event    atomic.Pointer[chan struct{}]
	// raised gets a token with each trip, for PyThread_WaitChan: also with one
	// that interrupts no wait, as the thread that raised the signal took it
	// (signal.raise_signal, _thread.interrupt_main).
	raised chan struct{}

	// orochi: the run's interrupt fd (signalmodule_eintr.go).
	intr intrPipe
}

// interp_signals is what an interpreter keeps of the signals of its run:
// the run's signal state, while the run is a run of the hub, for the
// interpreter that initialized them (sighub_register), so that
// sighub_state finds it without looking it up, and the state that
// _PySignal_Fini has finished (signal_state_or_finished).
type interp_signals struct {
	state    atomic.Pointer[_signals_runtime_state]
	finished atomic.Pointer[_signals_runtime_state]
}

// _signals_RUNTIME_INIT gives state its initial values (C's static
// initializer _signals_RUNTIME_INIT). orochi: the hub calls it when it
// makes the state of a run, which has no interrupt fd yet.
func _signals_RUNTIME_INIT(state *_signals_runtime_state) {
	state.wakeup.fd.Store(INVALID_FD)
	state.wakeup.warn_on_full_buffer.Store(1)
	state.intr.fd = [2]int{-1, -1}
	state.raised = make(chan struct{}, 1)
}

/* --- Modules/signalmodule.c ---------------------------------------------- */

/*
   NOTES ON THE INTERACTION BETWEEN SIGNALS AND THREADS

   We want the following semantics:

   - only the main thread can set a signal handler
   - only the main thread runs the signal handler
   - signals can be delivered to any thread
   - any thread can get a signal handler

   I.e. we don't support "synchronous signals" like SIGFPE (catching
   this doesn't make much sense in Python anyway) nor do we support
   signals as a means of inter-thread communication, since not all
   thread implementations support that (at least our thread library
   doesn't).

   We still have the problem that in some implementations signals
   generated by the keyboard (e.g. SIGINT) are delivered to all
   threads (e.g. SGI), while in others (e.g. Solaris) such signals are
   delivered to one random thread. On Linux, signals are delivered to
   the main thread (unless the main thread is blocking the signal, for
   example because it's already handling the same signal).  Since we
   allow signals to be delivered to any thread, this works fine. The
   only oddity is that the thread executing the Python signal handler
   may not be the thread that received the signal.
*/

// signal_global_state returns the signal state of the run of ts, or nil
// when ts belongs to no run (C's _PyRuntime.signals).
func signal_global_state(ts *ThreadState) *_signals_runtime_state {
	return sighub_state(ts.interp)
}

// _signal_module_state is the state of the _signal module.
type _signal_module_state struct {
	default_handler Value // borrowed ref (signal_global_state)
	ignore_handler  Value // borrowed ref (signal_global_state)
	itimer_error    Value // PYHAVE_ITIMER_ERROR
	siginfo_type    *TypeObject
}

// get_handler returns the Python handler of signal i in state (NULL for
// none).
func get_handler(state *_signals_runtime_state, i int) Value {
	p := state.handlers[i].func_.Load()
	if p == nil {
		return NULL
	}
	return *p
}

// set_handler sets the Python handler of signal i in state.
func set_handler(state *_signals_runtime_state, i int, func_ Value) {
	/* Store func with atomic operation to ensure
	   that PyErr_SetInterrupt is async-signal-safe. */
	if func_.IsNULL() {
		state.handlers[i].func_.Store(nil)
		return
	}
	state.handlers[i].func_.Store(&func_)
}

// get_signal_state returns the state of the _signal module module.
func get_signal_state(module Value) *_signal_module_state {
	state := asModule(module).mdState
	return state.(*_signal_module_state)
}

// compare_handler reports whether func is the int dfl_ign_handler (SIG_DFL
// or SIG_IGN).
func compare_handler(func_, dfl_ign_handler Value) bool {
	// See https://github.com/python/cpython/pull/102399
	if func_.IsNULL() || dfl_ign_handler.IsNULL() {
		return false
	}
	if !PyLong_CheckExact(func_) {
		return false
	}
	// Assume that comparison of two PyLong objects will never fail.
	// orochi: see the top of the file.
	return Is(func_, dfl_ign_handler)
}

/* auxiliary function for setitimer */
func timeval_from_double(ts *ThreadState, obj Value, tv *timeval) int {
	if obj.IsNULL() {
		tv.tv_sec = 0
		tv.tv_usec = 0
		return 0
	}

	var t PyTime_t
	if _PyTime_FromSecondsObject(ts, &t, obj, _PyTime_ROUND_CEILING) < 0 {
		return -1
	}
	return _PyTime_AsTimeval(ts, t, tv, _PyTime_ROUND_CEILING)
}

/* auxiliary functions for get/setitimer */
func double_from_timeval(tv *timeval) float64 {
	return float64(tv.tv_sec) + float64(tv.tv_usec)/1000000.0
}

func itimer_retval(iv *itimerval) Value {
	return PyTuple_Pack(
		PyFloat_FromDouble(double_from_timeval(&iv.it_value)),
		PyFloat_FromDouble(double_from_timeval(&iv.it_interval)))
}

func signal_default_int_handler_impl(ts *ThreadState, module Value, signalnum int, frame Value) Value {
	PyErr_SetNone(ts, PyExc_KeyboardInterrupt)
	return NULL
}

// report_wakeup_write_error reports, in the main thread, that trip_signal
// could not write to the wakeup fd: data is the errno.
func report_wakeup_write_error(ts *ThreadState, data any) int {
	save_errno := ts.errno
	ts.errno = data.(int)
	exc := PyErr_GetRaisedException(ts)
	PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
	PyErr_FormatUnraisable(ts, "Exception ignored while "+
		"trying to write to the signal wakeup fd")
	PyErr_SetRaisedException(ts, exc)
	ts.errno = save_errno
	return 0
}

// trip_signal records that sig_num arrived for the run of state. orochi: ends
// are the bits of the calls that it interrupts.
func trip_signal(state *_signals_runtime_state, sig_num int, ends int32) {
	state.handlers[sig_num].tripped.Or(sigTripped | ends)

	/* Set is_tripped after setting .tripped, as it gets
	   cleared in PyErr_CheckSignals() before .tripped. */
	state.is_tripped.Store(1)
	select {
	case state.raised <- struct{}{}: // orochi
	default:
	}

	// orochi: _PyInterpreterState_Main() is the run's interpreter, which
	// _PySignal_Init records.
	interp := state.interp.Value()
	if interp != nil {
		_PyEval_SignalReceived(interp)
	}

	/* And then write to the wakeup fd *after* setting all the globals and
	   doing the _PyEval_SignalReceived. We used to write to the wakeup fd
	   and then set the flag, but this allowed the following sequence of events
	   (especially on windows, where trip_signal may run in a new thread):

	   - main thread blocks on select([wakeup.fd], ...)
	   - signal arrives
	   - trip_signal writes to the wakeup fd
	   - the main thread wakes up
	   - the main thread checks the signal flags, sees that they're unset
	   - the main thread empties the wakeup fd
	   - the main thread goes back to sleep
	   - trip_signal sets the flags to request the Python-level signal handler
	     be run
	   - the main thread doesn't notice, because it's asleep

	   See bpo-30038 for more details.
	*/

	fd := int(state.wakeup.fd.Load())
	if fd != INVALID_FD && interp != nil {
		byte_ := []byte{byte(sig_num)}
		{
			/* _Py_write_noraise() retries write() if write() is interrupted by
			   a signal (fails with EINTR). */
			// orochi: a thread state for its errno (see the top of the file).
			errts := new(ThreadState)
			var rc int
			if sb := interp.sandbox; sb != nil && !sb.fds.use(fd) {
				// orochi: in a sandbox, a descriptor that the code no
				// longer has is, for it, not open (sandbox_fds.go).
				rc = -1
				errts.errno = int(unix.EBADF) | sandboxErrnoFlag
			} else {
				rc = _Py_write_noraise(errts, fd, byte_)
				if sb != nil {
					sb.fds.done(fd)
				}
			}

			if rc < 0 {
				errno := errts.errno
				if state.wakeup.warn_on_full_buffer.Load() != 0 ||
					(errno != int(unix.EWOULDBLOCK) && errno != int(unix.EAGAIN)) {
					/* _PyEval_AddPendingCall() isn't signal-safe, but we
					   still use it for this exceptional case. */
					_PyEval_AddPendingCall(interp,
						report_wakeup_write_error,
						errno,
						_Py_PENDING_MAINTHREADONLY)
				}
			}
		}
	}
}

// signal_alarm_impl arranges for SIGALRM to arrive after the given number
// of seconds.
func signal_alarm_impl(ts *ThreadState, module Value, seconds int) int64 {
	if ts.interp.sandbox != nil {
		// orochi: the alarm is the whole process's (sandbox.go).
		sandboxForbid(ts)
		return -1
	}
	/* alarm() returns the number of seconds remaining */
	var left itimerval
	var r uint32
	sighub_set_alarm(ts, itimerval{it_value: timeval{tv_sec: time_t(uint32(seconds))}}, &left, func() int {
		return sighub_set_timer(signal_global_state(ts), ITIMER_REAL, seconds != 0, func() int {
			var errno int
			getitimer(ITIMER_REAL, &left, &errno)
			r = alarm(uint32(seconds))
			return 0
		})
	})
	return int64(r)
}

// signal_pause_impl waits until a signal arrives.
func signal_pause_impl(ts *ThreadState, module Value) Value {
	e := eintr_start(ts)
	_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
	pause(ts, signal_global_state(ts), e)
	PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS
	/* make sure that any exceptions that got raised are propagated
	 * back into Python
	 */
	if PyErr_CheckSignals(ts) != 0 {
		return NULL
	}

	return Py_None
}

// signal_raise_signal_impl sends a signal to the executing process.
func signal_raise_signal_impl(ts *ThreadState, module Value, signalnum int) Value {
	var err int
	if ts.interp.sandbox != nil {
		// orochi: a signal may take its default action, which ends the
		// whole process (sandbox.go).
		return sandboxForbid(ts)
	}
	settleAllFiles(ts)             // orochi: dropped_files.go
	_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
	err = raise(ts, signalnum)
	PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS

	if err != 0 {
		return PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
	}

	// If the current thread can handle signals, handle immediately
	// the raised signal.
	if PyErr_CheckSignals(ts) != 0 {
		return NULL
	}

	return Py_None
}

// signal_signal_impl sets the action for the given signal.
func signal_signal_impl(ts *ThreadState, module Value, signalnum int, handler Value) Value {
	modstate := get_signal_state(module)
	var old_handler Value
	var func_ PyOS_sighandler_t

	tstate := ts
	if !_Py_ThreadCanHandleSignals(tstate, tstate.interp) {
		PyErr_SetString(tstate, PyExc_ValueError,
			"signal only works in main thread "+
				"of the main interpreter")
		return NULL
	}
	if signalnum < 1 || signalnum >= Py_NSIG {
		PyErr_SetString(tstate, PyExc_ValueError,
			"signal number out of range")
		return NULL
	}
	if ts.interp.sandbox != nil {
		// orochi: the action of a signal is the whole process's
		// (signalmodule_unix.go, sandbox.go).
		return sandboxForbid(ts)
	}
	if PyCallable_Check(handler) {
		func_ = signal_handler
	} else if compare_handler(handler, modstate.ignore_handler) {
		func_ = SIG_IGN
	} else if compare_handler(handler, modstate.default_handler) {
		func_ = SIG_DFL
	} else {
		PyErr_SetString(tstate, PyExc_TypeError,
			"signal handler must be signal.SIG_IGN, "+
				"signal.SIG_DFL, or a callable object")
		return NULL
	}

	/* Check for pending signals before changing signal handler */
	if _PyErr_CheckSignalsTstate(tstate) != 0 {
		return NULL
	}
	if PyOS_setsig(ts, signalnum, func_) == SIG_ERR {
		PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
		return NULL
	}

	state := signal_global_state(ts)
	old_handler = get_handler(state, signalnum)
	set_handler(state, signalnum, handler)

	if !old_handler.IsNULL() {
		return old_handler
	} else {
		return Py_None
	}
}

// signal_getsignal_impl returns the current action for the given signal.
func signal_getsignal_impl(ts *ThreadState, module Value, signalnum int) Value {
	var old_handler Value
	if signalnum < 1 || signalnum >= Py_NSIG {
		PyErr_SetString(ts, PyExc_ValueError,
			"signal number out of range")
		return NULL
	}
	old_handler = get_handler(signal_global_state(ts), signalnum)
	if !old_handler.IsNULL() {
		return old_handler
	} else {
		return Py_None
	}
}

// signal_strsignal_impl returns the system description of the given
// signal.
func signal_strsignal_impl(ts *ThreadState, module Value, signalnum int) Value {
	var res string

	if signalnum < 1 || signalnum >= Py_NSIG {
		PyErr_SetString(ts, PyExc_ValueError,
			"signal number out of range")
		return NULL
	}

	// orochi: strsignal returns a string and sets no errno here.
	res = strsignal(signalnum)

	if strings.Contains(res, "Unknown signal") {
		return Py_None
	}

	return PyUnicode_FromString(res)
}

// signal_siginterrupt_impl changes system call restart behaviour.
func signal_siginterrupt_impl(ts *ThreadState, module Value, signalnum int, flag int) Value {
	if signalnum < 1 || signalnum >= Py_NSIG {
		PyErr_SetString(ts, PyExc_ValueError,
			"signal number out of range")
		return NULL
	}
	if ts.interp.sandbox != nil {
		// orochi: the action of a signal is the whole process's
		// (sandbox.go).
		return sandboxForbid(ts)
	}
	// HAVE_SIGACTION
	var act sigaction_t
	var errno int
	_ = sigaction(signalnum, nil, &act, &errno)
	if flag != 0 {
		sigaction_restart(&act, false) // act.sa_flags &= ~SA_RESTART
	} else {
		sigaction_restart(&act, true) // act.sa_flags |= SA_RESTART
	}
	if sigaction(signalnum, &act, nil, &ts.errno) < 0 {
		PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
		return NULL
	}
	// orochi: the hub's SA_RESTART of the signal's action (see
	// sighub_setrestart).
	sighub_setrestart(signalnum, flag == 0)
	return Py_None
}

// signal_set_wakeup_fd_impl sets the fd to be written to (with the signal
// number) when a signal comes in.
func signal_set_wakeup_fd_impl(ts *ThreadState, module Value, fdobj Value, warn_on_full_buffer int) Value {
	var status _Py_stat_struct
	fd := PyLong_AsInt(ts, fdobj)
	if fd == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}

	tstate := ts
	if !_Py_ThreadCanHandleSignals(tstate, tstate.interp) {
		PyErr_SetString(tstate, PyExc_ValueError,
			"set_wakeup_fd only works in main thread "+
				"of the main interpreter")
		return NULL
	}

	if fd != -1 {
		var blocking int

		// orochi: in a sandbox, a descriptor of the code (sandbox_fds.go),
		// and trip_signal writes only while it is one.
		if !sandboxFdUse(ts, fd) {
			return NULL
		}
		defer sandboxFdDone(ts, fd)
		if _Py_fstat(ts, fd, &status) != 0 {
			return NULL
		}

		blocking = _Py_get_blocking(ts, fd)
		if blocking < 0 {
			return NULL
		}
		if blocking != 0 {
			PyErr_Format(tstate, PyExc_ValueError,
				"the fd %i must be in non-blocking mode",
				fd)
			return NULL
		}
	}

	state := signal_global_state(ts)
	old_fd := state.wakeup.fd.Load()
	state.wakeup.fd.Store(int32(fd))
	state.wakeup.warn_on_full_buffer.Store(int32(warn_on_full_buffer))

	return PyLong_FromLong(int64(old_fd))
}

/* C API for the same, without all the error checking */
func PySignal_SetWakeupFd(ts *ThreadState, fd int) int {
	if fd < 0 {
		fd = -1
	}

	state := signal_global_state(ts)
	old_fd := state.wakeup.fd.Load()
	state.wakeup.fd.Store(int32(fd))
	state.wakeup.warn_on_full_buffer.Store(1)
	return int(old_fd)
}

// signal_setitimer_impl sets the given itimer.
func signal_setitimer_impl(ts *ThreadState, module Value, which int, seconds Value, interval Value) Value {
	modstate := get_signal_state(module)

	var new_ itimerval
	if timeval_from_double(ts, seconds, &new_.it_value) < 0 {
		return NULL
	}
	if timeval_from_double(ts, interval, &new_.it_interval) < 0 {
		return NULL
	}

	if ts.interp.sandbox != nil {
		// orochi: the interval timers are the whole process's
		// (sandbox.go).
		return sandboxForbid(ts)
	}

	/* Let OS check "which" value */
	var old itimerval
	set := func() int {
		return sighub_set_timer(signal_global_state(ts), which, new_.it_value != timeval{}, func() int {
			return setitimer(which, &new_, &old, &ts.errno)
		})
	}
	r := 0
	if which == ITIMER_REAL {
		r = sighub_set_alarm(ts, new_, &old, set) // orochi: waits for a signal on its way
	} else {
		r = set()
	}
	if r != 0 {
		PyErr_SetFromErrno(ts, asType(modstate.itimer_error), ts.errno)
		return NULL
	}

	return itimer_retval(&old)
}

// signal_getitimer_impl returns the current value of the given itimer.
func signal_getitimer_impl(ts *ThreadState, module Value, which int) Value {
	modstate := get_signal_state(module)

	var old itimerval
	if getitimer(which, &old, &ts.errno) != 0 {
		PyErr_SetFromErrno(ts, asType(modstate.itimer_error), ts.errno)
		return NULL
	}

	return itimer_retval(&old)
}

func sigset_to_set(ts *ThreadState, mask sigset_t) Value {
	var signum, result Value
	result = PySet_New(ts, NULL)
	if result.IsNULL() {
		return NULL
	}
	for sig := 1; sig < Py_NSIG; sig++ {
		if !mask.has(sig) {
			continue
		}
		/* Handle the case where it is a member by adding the signal to
		   the result list.  Ignore the other cases because they mean the
		   signal isn't a member of the mask or the signal was invalid,
		   and an invalid signal must have been our fault in constructing
		   the loop boundaries. */
		signum = PyLong_FromLong(int64(sig))
		if PySet_Add(ts, result, signum) == -1 {
			return NULL
		}
	}
	return result
}

// signal_pthread_sigmask_impl fetches and/or changes the signal mask of
// the calling thread.
func signal_pthread_sigmask_impl(ts *ThreadState, module Value, how int, mask sigset_t) Value {
	var previous sigset_t
	var err int

	err = pthread_sigmask(ts, how, mask, &previous)
	if err != 0 {
		ts.errno = err
		PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
		return NULL
	}

	/* if signals was unblocked, signal handlers have been called */
	if PyErr_CheckSignals(ts) != 0 {
		return NULL
	}

	return sigset_to_set(ts, previous)
}

// signal_sigpending_impl examines pending signals.
func signal_sigpending_impl(ts *ThreadState, module Value) Value {
	// orochi: the hub's sigpending does not fail.
	mask := sigpending(ts)
	return sigset_to_set(ts, mask)
}

// signal_sigwait_impl waits for a signal.
func signal_sigwait_impl(ts *ThreadState, module Value, sigset sigset_t) Value {
	var err, signum int
	var si siginfo_t

	// orochi: sigtimedwait releases the GIL while it waits
	// (Py_BEGIN_ALLOW_THREADS).
	for {
		signum = sigtimedwait(ts, sigset, &si, -1, false)
		if signum < 0 && ts.errno == int(unix.EINTR) {
			// orochi: the cancellation of the Run interrupted the wait
			// (cancel.go).
			if PyErr_CheckSignals(ts) != 0 {
				return NULL
			}
			continue
		}
		break
	}
	if signum < 0 {
		err = ts.errno
	}
	if err != 0 {
		ts.errno = err
		return PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
	}

	return PyLong_FromLong(int64(signum))
}

// signal_valid_signals_impl returns a set of valid signal numbers on this
// platform.
func signal_valid_signals_impl(ts *ThreadState, module Value) Value {
	// orochi: sigemptyset and sigfillset do not fail.
	mask := sigfillset_mask()
	return sigset_to_set(ts, mask)
}

// HAVE_SIGWAITINFO || HAVE_SIGTIMEDWAIT
var struct_siginfo_fields = []PyStructSequence_Field{
	{"si_signo", "signal number"},
	{"si_code", "signal code"},
	{"si_errno", "errno associated with this signal"},
	{"si_pid", "sending process ID"},
	{"si_uid", "real user ID of sending process"},
	{"si_status", "exit value or signal"},
	{"si_band", "band event for SIGPOLL"},
}

const struct_siginfo__doc__ = "struct_siginfo: Result from sigwaitinfo or sigtimedwait.\n\n" +
	"This object may be accessed either as a tuple of\n" +
	"(si_signo, si_code, si_errno, si_pid, si_uid, si_status, si_band),\n" +
	"or via the attributes si_signo, si_code, and so on."

var struct_siginfo_desc = PyStructSequence_Desc{
	"signal.struct_siginfo", /* name */
	struct_siginfo__doc__,   /* doc */
	struct_siginfo_fields,   /* fields */
	7,                       /* n_in_sequence */
}

func fill_siginfo(ts *ThreadState, state *_signal_module_state, si *siginfo_t) Value {
	result := PyStructSequence_New(ts, state.siginfo_type)
	if result.IsNULL() {
		return NULL
	}

	PyStructSequence_SET_ITEM(result, 0, PyLong_FromLong(int64(si.si_signo)))
	PyStructSequence_SET_ITEM(result, 1, PyLong_FromLong(int64(si.si_code)))
	PyStructSequence_SET_ITEM(result, 2, PyLong_FromLong(int64(si.si_errno)))
	PyStructSequence_SET_ITEM(result, 3, PyLong_FromLong(int64(si.si_pid))) // PyLong_FromPid
	PyStructSequence_SET_ITEM(result, 4, _PyLong_FromUid(si.si_uid))
	PyStructSequence_SET_ITEM(result, 5,
		PyLong_FromLong(int64(si.si_status)))
	// HAVE_SIGINFO_T_SI_BAND
	PyStructSequence_SET_ITEM(result, 6, PyLong_FromLong(si.si_band))
	if PyErr_Occurred(ts) != nil {
		return NULL
	}

	return result
}

// signal_sigwaitinfo_impl waits synchronously until one of the signals in
// sigset is delivered.
func signal_sigwaitinfo_impl(ts *ThreadState, module Value, sigset sigset_t) Value {
	var si siginfo_t
	var err int
	async_err := 0

	for {
		// orochi: sigtimedwait releases the GIL while it waits.
		err = sigtimedwait(ts, sigset, &si, -1, true) // sigwaitinfo
		if !(err == -1 && ts.errno == int(unix.EINTR)) {
			break
		}
		async_err = PyErr_CheckSignals(ts)
		if async_err != 0 {
			break
		}
	}
	if err == -1 {
		if async_err == 0 {
			return PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
		}
		return NULL
	}

	state := get_signal_state(module)
	return fill_siginfo(ts, state, &si)
}

// signal_sigtimedwait_impl is like sigwaitinfo(), but with a timeout.
func signal_sigtimedwait_impl(ts *ThreadState, module Value, sigset sigset_t, timeout_obj Value) Value {
	var timeout PyTime_t
	if _PyTime_FromSecondsObject(ts, &timeout,
		timeout_obj, _PyTime_ROUND_CEILING) < 0 {
		return NULL
	}

	if timeout < 0 {
		PyErr_SetString(ts, PyExc_ValueError, "timeout must be non-negative")
		return NULL
	}

	deadline := _PyDeadline_Init(timeout)
	var si siginfo_t

	for {
		var tsp timespec
		if _PyTime_AsTimespec(ts, timeout, &tsp) < 0 {
			return NULL
		}

		var res int
		// orochi: sigtimedwait releases the GIL while it waits.
		res = sigtimedwait(ts, sigset, &si,
			time.Duration(tsp.tv_sec)*time.Second+time.Duration(tsp.tv_nsec), true)

		if res != -1 {
			break
		}

		if ts.errno != int(unix.EINTR) {
			if ts.errno == int(unix.EAGAIN) {
				return Py_None
			} else {
				return PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
			}
		}

		/* sigtimedwait() was interrupted by a signal (EINTR) */
		if PyErr_CheckSignals(ts) != 0 {
			return NULL
		}

		timeout = _PyDeadline_Get(deadline)
		if timeout < 0 {
			break
		}
	}

	state := get_signal_state(module)
	return fill_siginfo(ts, state, &si)
}

// signal_pthread_kill_impl sends a signal to a thread.
func signal_pthread_kill_impl(ts *ThreadState, module Value, thread_id uint64, signalnum int) Value {
	var err int

	if PySys_Audit(ts, "signal.pthread_kill", PyLong_FromUnsignedLong(thread_id), signalnum) < 0 {
		return NULL
	}
	if ts.interp.sandbox != nil {
		// orochi: a signal may take its default action, which ends the
		// whole process (sandbox.go).
		return sandboxForbid(ts)
	}

	err = pthread_kill(ts, thread_id, signalnum)
	if err != 0 {
		ts.errno = err
		PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
		return NULL
	}

	/* the signal may have been send to the current thread */
	if PyErr_CheckSignals(ts) != 0 {
		return NULL
	}

	return Py_None
}

// List of functions defined in the module -- some of the methoddefs are
// defined to nothing if the corresponding C function is not available.
var signal_methods = concatMethodDefs(
	[]PyMethodDef{
		SIGNAL_DEFAULT_INT_HANDLER_METHODDEF,
		SIGNAL_ALARM_METHODDEF,
		SIGNAL_SETITIMER_METHODDEF,
		SIGNAL_GETITIMER_METHODDEF,
		SIGNAL_SIGNAL_METHODDEF,
		SIGNAL_RAISE_SIGNAL_METHODDEF,
		SIGNAL_STRSIGNAL_METHODDEF,
		SIGNAL_GETSIGNAL_METHODDEF,
		SIGNAL_SET_WAKEUP_FD_METHODDEF,
		SIGNAL_SIGINTERRUPT_METHODDEF,
		SIGNAL_PAUSE_METHODDEF,
	},
	SIGNAL_PIDFD_SEND_SIGNAL_METHODDEF,
	[]PyMethodDef{
		SIGNAL_PTHREAD_KILL_METHODDEF,
		SIGNAL_PTHREAD_SIGMASK_METHODDEF,
		SIGNAL_SIGPENDING_METHODDEF,
		SIGNAL_SIGWAIT_METHODDEF,
	},
	SIGNAL_SIGWAITINFO_METHODDEF,
	SIGNAL_SIGTIMEDWAIT_METHODDEF,
	[]PyMethodDef{
		SIGNAL_VALID_SIGNALS_METHODDEF,
	},
)

// concatMethodDefs returns the method definitions of lists, in order.
// orochi: C's table has a methoddef macro for each function, which
// expands to nothing when the function is not available.
func concatMethodDefs(lists ...[]PyMethodDef) []PyMethodDef {
	var methods []PyMethodDef
	for _, l := range lists {
		methods = append(methods, l...)
	}
	return methods
}

// signal_module_doc is C's module_doc. orochi: renamed, as Go has no
// file-static names (timemodule.go has its module_doc).
const signal_module_doc = "This module provides mechanisms to use signal handlers in Python.\n" +
	"\n" +
	"Functions:\n" +
	"\n" +
	"alarm() -- cause SIGALRM after a specified time [Unix only]\n" +
	"setitimer() -- cause a signal (described below) after a specified\n" +
	"               float time and the timer may restart then [Unix only]\n" +
	"getitimer() -- get current value of timer [Unix only]\n" +
	"signal() -- set the action for a given signal\n" +
	"getsignal() -- get the signal action for a given signal\n" +
	"pause() -- wait until a signal arrives [Unix only]\n" +
	"default_int_handler() -- default SIGINT handler\n" +
	"\n" +
	"signal constants:\n" +
	"SIG_DFL -- used to refer to the system default handler\n" +
	"SIG_IGN -- used to ignore the signal\n" +
	"NSIG -- number of defined signals\n" +
	"SIGINT, SIGTERM, etc. -- signal numbers\n" +
	"\n" +
	"itimer constants:\n" +
	"ITIMER_REAL -- decrements in real time, and delivers SIGALRM upon\n" +
	"               expiration\n" +
	"ITIMER_VIRTUAL -- decrements only when the process is executing,\n" +
	"               and delivers SIGVTALRM upon expiration\n" +
	"ITIMER_PROF -- decrements both when the process is executing and\n" +
	"               when the system is executing on behalf of the process.\n" +
	"               Coupled with ITIMER_VIRTUAL, this timer is usually\n" +
	"               used to profile the time spent by the application\n" +
	"               in user and kernel space. SIGPROF is delivered upon\n" +
	"               expiration.\n" +
	"\n\n" +
	"*** IMPORTANT NOTICE ***\n" +
	"A signal handler function is called with two arguments:\n" +
	"the first is the signal number, the second is the interrupted stack frame."

func signal_add_constants(ts *ThreadState, module Value) int {
	if PyModule_AddIntConstant(ts, module, "NSIG", Py_NSIG) < 0 {
		return -1
	}

	ADD_INT_MACRO := func(name string, value int) int {
		return PyModule_AddIntConstant(ts, module, name, int64(value))
	}

	// SIG_xxx pthread_sigmask() constants
	if ADD_INT_MACRO("SIG_BLOCK", SIG_BLOCK) < 0 ||
		ADD_INT_MACRO("SIG_UNBLOCK", SIG_UNBLOCK) < 0 ||
		ADD_INT_MACRO("SIG_SETMASK", SIG_SETMASK) < 0 {
		return -1
	}

	// SIGxxx signal number constants
	for _, c := range signal_constants {
		if ADD_INT_MACRO(c.name, c.value) < 0 {
			return -1
		}
	}

	// ITIMER_xxx constants
	if ADD_INT_MACRO("ITIMER_REAL", ITIMER_REAL) < 0 ||
		ADD_INT_MACRO("ITIMER_VIRTUAL", ITIMER_VIRTUAL) < 0 ||
		ADD_INT_MACRO("ITIMER_PROF", ITIMER_PROF) < 0 {
		return -1
	}

	// CTRL_xxx Windows signals: orochi: not defined here.

	return 0
}

func signal_get_set_handlers(ts *ThreadState, state *_signals_runtime_state, mod_dict Value) int {
	// Get signal handlers
	for signum := 1; signum < Py_NSIG; signum++ {
		c_handler := PyOS_getsig(signum)
		var func_ Value
		if c_handler == SIG_DFL {
			func_ = state.default_handler
		} else if c_handler == SIG_IGN {
			func_ = state.ignore_handler
		} else {
			func_ = Py_None // None of our business
		}
		if signum == int(unix.SIGINT) && c_handler == SIG_DFL && ts.interp.config.InstallSignalHandlers == 0 {
			// orochi: None of our business either. The host is a Go
			// program, whose os/signal does not show in the action, and
			// its threads that run Python code are mostly not the main
			// one, which alone would get the KeyboardInterrupt.
			func_ = Py_None
		}
		// If signal_module_exec() is called more than one, we must
		// clear the strong reference to the previous function.
		set_handler(state, signum, func_)
	}

	// Install Python SIGINT handler which raises KeyboardInterrupt
	sigint_func := get_handler(state, int(unix.SIGINT))
	if Is(sigint_func, state.default_handler) {
		int_handler := PyMapping_GetItemString(ts, mod_dict,
			"default_int_handler")
		if int_handler.IsNULL() {
			return -1
		}

		set_handler(state, int(unix.SIGINT), int_handler)
		PyOS_setsig(ts, int(unix.SIGINT), signal_handler)
	}
	return 0
}

func signal_module_exec(ts *ThreadState, m Value) int {
	state := signal_global_state(ts)
	// orochi: the signals of the run must be initialized
	// (_PySignal_Init), which C takes for granted.
	if state == nil || state.default_handler.IsNULL() {
		PyErr_SetString(ts, PyExc_SystemError,
			"the signals of the run are not initialized")
		return -1
	}
	// orochi: the module's state is a Go value (C's m_size bytes).
	modstate := &_signal_module_state{}
	PyModule_SetState(m, modstate)

	// XXX For proper isolation, these values must be guaranteed
	// to be effectively const (e.g. immortal).
	modstate.default_handler = state.default_handler // borrowed ref
	modstate.ignore_handler = state.ignore_handler   // borrowed ref

	// PYHAVE_ITIMER_ERROR
	modstate.itimer_error = PyErr_NewException(ts, "signal.ItimerError",
		typeValue(PyExc_OSError), nil)
	if modstate.itimer_error.IsNULL() {
		return -1
	}

	if signal_add_constants(ts, m) < 0 {
		return -1
	}

	/* Add some symbolic constants to the module */
	d := PyModule_GetDict(ts, m)
	if PyDict_SetItemString(ts, d, "SIG_DFL", state.default_handler) < 0 {
		return -1
	}
	if PyDict_SetItemString(ts, d, "SIG_IGN", state.ignore_handler) < 0 {
		return -1
	}
	// PYHAVE_ITIMER_ERROR
	if PyDict_SetItemString(ts, d, "ItimerError", modstate.itimer_error) < 0 {
		return -1
	}

	if HAVE_SIGWAITINFO { // || HAVE_SIGTIMEDWAIT
		modstate.siginfo_type = PyStructSequence_NewType(ts, &struct_siginfo_desc)
		if modstate.siginfo_type == nil {
			return -1
		}
	}
	if HAVE_SIGWAITINFO { // || HAVE_SIGTIMEDWAIT
		if PyModule_AddType(ts, m, modstate.siginfo_type) < 0 {
			return -1
		}
	}

	tstate := ts
	if _Py_IsMainInterpreter(tstate.interp) {
		if signal_get_set_handlers(ts, state, d) < 0 {
			return -1
		}
	}

	return 0
}

// signal_module is the definition of the _signal module.
var signal_module = PyModuleDef{
	MName:    "_signal",
	MDoc:     signal_module_doc,
	MMethods: signal_methods,
	MExec:    signal_module_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit__signal makes the _signal module.
func PyInit__signal(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &signal_module)
}

func init() {
	PyImport_AppendInittab("_signal", PyInit__signal)
}

// _PySignal_Fini restores the default actions of the signals that have
// Python handlers and clears the handlers of the run of tstate.
// orochi: it takes the finalizing thread state; the run leaves the hub
// first, and a signal keeps its action when another run of the process
// has a Python handler of it.
func _PySignal_Fini(tstate *ThreadState) {
	state := signal_global_state(tstate)
	if state == nil {
		return
	}
	idle_stop(tstate)
	// orochi: also after a panic of sighub_unregister, as nobody finds the state later.
	defer signal_fini_state(tstate, state)
	sighub_unregister(state)
}

// signal_fini_state is what _PySignal_Fini does with state, the state of the run of
// tstate, when the run has left the hub.
func signal_fini_state(tstate *ThreadState, state *_signals_runtime_state) {
	// orochi: the run's interrupt fd (signalmodule_eintr.go).
	state.intr_close()

	// Restore default signals and clear handlers
	for signum := 1; signum < Py_NSIG; signum++ {
		func_ := get_handler(state, signum)
		state.handlers[signum].tripped.Store(0)
		set_handler(state, signum, NULL)
		if !func_.IsNULL() &&
			!Is(func_, Py_None) &&
			!compare_handler(func_, state.default_handler) &&
			!compare_handler(func_, state.ignore_handler) &&
			sighub_is_command() && // orochi: else sighub_unregister released it
			!sighub_handled(signum) {
			PyOS_setsig(tstate, signum, SIG_DFL)
		}
	}

	state.default_handler = NULL
	state.ignore_handler = NULL
	// orochi: what PyErr_SetInterruptEx trips from now on
	// (signal_state_or_finished).
	tstate.interp.signals.finished.Store(state)
}

// signal_state_or_finished returns the signal state of the run of interp,
// as sighub_state does, or the one that _PySignal_Fini has finished:
// orochi's run has left the hub then, where C's _PyRuntime.signals is still
// there. A finalizer that calls _thread.interrupt_main() trips a signal
// that has no handler any more, which is reported.
func signal_state_or_finished(interp *Interpreter) *_signals_runtime_state {
	if state := sighub_state(interp); state != nil {
		return state
	}
	return interp.signals.finished.Load()
}

/* Declared in pyerrors.h */
func PyErr_CheckSignals(ts *ThreadState) int {
	tstate := ts
	/* Opportunistically check if the GC is scheduled to run and run it
	   if we have a request. This is done here because native code needs
	   to call this API if is going to run for some time without executing
	   Python code to ensure signals are handled. Checking for the GC here
	   allows long running native code to clean cycles created using the C-API
	   even if it doesn't run the evaluation loop */
	// orochi: a memory fault has ended the run (runtime_end.go).
	if _Py_eval_breaker_bit_is_set(tstate, _PY_EVAL_PLEASE_STOP_BIT) {
		PyThreadState_ExitEnded(tstate)
	}
	if _Py_eval_breaker_bit_is_set(tstate, _PY_GC_SCHEDULED_BIT) && !tstate.unwinds {
		_Py_unset_eval_breaker_bit(tstate, _PY_GC_SCHEDULED_BIT)
		_Py_RunGC(tstate)
	}
	// orochi: a greenlet that is unwound (greenletobject.go), out of what ran above
	// too, waits for nothing any more. The handlers of signals and the asynchronous
	// exception are left for the next one.
	if tstate.unwinds {
		greenlet_unwind(tstate)
		return -1
	}
	if _Py_eval_breaker_bit_is_set(tstate, _PY_ASYNC_EXCEPTION_BIT) {
		// _PyEval_RaiseAsyncExc: the asynchronous exception that
		// PyThreadState_SetAsyncExc set is raised here too.
		_Py_unset_eval_breaker_bit(tstate, _PY_ASYNC_EXCEPTION_BIT)
		if exc := tstate.asyncExc.Swap(nil); exc != nil {
			_PyErr_SetNoneValue(tstate, *exc)
			return -1
		}
	}

	// orochi: the memory limit (memlimit.go), a step of the budget of the
	// Run of tstate (steps.go) and its cancellation (cancel.go), which the
	// code that runs long checks with the signals.
	_PyThreadState_HandleGILRequest(tstate)
	if _PyMem_HandleBit(tstate) != 0 {
		return -1
	}
	if _PyThreadState_HandleSteps(tstate, 1) != 0 {
		return -1
	}
	if tstate.cancel != nil && _PyThreadState_CheckCancel(tstate) != 0 {
		return -1
	}

	if !_Py_ThreadCanHandleSignals(tstate, tstate.interp) {
		return 0
	}

	return _PyErr_CheckSignalsTstate(tstate)
}

/* Declared in cpython/pyerrors.h */
func _PyErr_CheckSignalsTstate(tstate *ThreadState) int {
	state := signal_state_or_finished(tstate.interp)
	if state == nil {
		return 0
	}
	if state.is_tripped.Load() == 0 {
		return 0
	}

	/*
	 * The is_tripped variable is meant to speed up the calls to
	 * PyErr_CheckSignals (both directly or via pending calls) when no
	 * signal has arrived. This variable is set to 1 when a signal arrives
	 * and it is set to 0 here, when we know some signals arrived. This way
	 * we can run the registered handlers with no signals blocked.
	 *
	 * NOTE: with this approach we can have a situation where is_tripped is
	 *       1 but we have no more signals to handle (Handlers[i].tripped
	 *       is 0 for every signal i). This won't do us any harm (except
	 *       we're gonna spent some cycles for nothing). This happens when
	 *       we receive a signal i after we zero is_tripped and before we
	 *       check Handlers[i].tripped.
	 */
	state.is_tripped.Store(0)

	frame := _PyThreadState_GetFrame(tstate)
	for i := 1; i < Py_NSIG; i++ {
		if state.handlers[i].tripped.Load() == 0 {
			continue
		}
		state.handlers[i].tripped.Store(0)

		/* Signal handlers can be modified while a signal is received,
		 * and therefore the fact that trip_signal() or PyErr_SetInterrupt()
		 * was called doesn't guarantee that there is still a Python
		 * signal handler for it by the time PyErr_CheckSignals() is called
		 * (see bpo-43406).
		 */
		func_ := get_handler(state, i)
		if func_.IsNULL() || Is(func_, Py_None) ||
			compare_handler(func_, state.ignore_handler) ||
			compare_handler(func_, state.default_handler) {
			/* No Python signal handler due to aforementioned race condition.
			 * We can't call raise() as it would break the assumption
			 * that PyErr_SetInterrupt() only *simulates* an incoming
			 * signal (i.e. it will never kill the process).
			 * We also don't want to interrupt user code with a cryptic
			 * asynchronous exception, so instead just write out an
			 * unraisable error.
			 */
			PyErr_Format(tstate, PyExc_OSError,
				"Signal %i ignored due to race condition",
				i)
			PyErr_FormatUnraisable(tstate, "Exception ignored while "+
				"calling signal handler")
			continue
		}

		var arglist Value
		if frame == nil {
			arglist = PyTuple_Pack(PyLong_FromLong(int64(i)), Py_None) // Py_BuildValue("(iO)", i, Py_None)
		} else {
			f := _PyFrame_GetFrameObject(frame)
			if f != nil {
				arglist = PyTuple_Pack(PyLong_FromLong(int64(i)), valueOf(f)) // Py_BuildValue("(iO)", i, f)
			}
		}

		var result Value
		if !arglist.IsNULL() {
			result = _PyObject_Call(tstate, func_, asTuple(arglist), nil)
		} else {
			result = NULL
		}

		if result.IsNULL() {
			/* On error, re-schedule a call to _PyErr_CheckSignalsTstate() */
			state.is_tripped.Store(1)
			// orochi: the start of the handler has cleared the bit of the signals
			// that came with this one (handle_signals). CPython looks at them
			// with the next str() or repr(), at the latest.
			if state.handler_waits() {
				_Py_set_eval_breaker_bit(tstate, _PY_SIGNALS_PENDING_BIT)
			}
			return -1
		}
	}

	return 0
}

// _PyErr_CheckSignals runs the Python handlers of the signals that
// arrived, in the thread of ts.
func _PyErr_CheckSignals(ts *ThreadState) int {
	tstate := ts
	return _PyErr_CheckSignalsTstate(tstate)
}

// signalHandlersPending reports whether a signal has arrived whose Python
// handler the thread of tstate is to run and has not run yet: the
// thread handles the signals (_Py_ThreadCanHandleSignals) and a signal
// is tripped. orochi's: _Py_RunGC asks it (gcmodule.go).
func signalHandlersPending(tstate *ThreadState) bool {
	if !_Py_ThreadCanHandleSignals(tstate, tstate.interp) {
		return false
	}
	state := signal_global_state(tstate)
	return state != nil && state.handler_waits()
}

// handler_waits reports whether a signal has arrived whose Python handler has
// not run yet. The flags are those that _PyErr_CheckSignalsTstate reads;
// is_tripped alone may stay set with no signal tripped (after a handler raised
// an exception, or the NOTE there).
func (state *_signals_runtime_state) handler_waits() bool {
	if state.is_tripped.Load() == 0 {
		return false
	}
	for i := 1; i < Py_NSIG; i++ {
		if state.handlers[i].tripped.Load() != 0 {
			return true
		}
	}
	return false
}

// Simulate the effect of a signal arriving. The next time PyErr_CheckSignals
// is called,  the corresponding Python signal handler will be raised.
//
// Missing signal handler for the given signal number is silently ignored.
func PyErr_SetInterruptEx(interp *Interpreter, signum int) int {
	if signum < 1 || signum >= Py_NSIG {
		return -1
	}

	state := signal_state_or_finished(interp)
	if state == nil {
		return 0
	}
	func_ := get_handler(state, signum)
	if !compare_handler(func_, state.ignore_handler) &&
		!compare_handler(func_, state.default_handler) {
		trip_signal(state, signum, 0)
	}
	return 0
}

// PyErr_SetInterrupt simulates the arrival of SIGINT in the run of interp.
func PyErr_SetInterrupt(interp *Interpreter) {
	_ = PyErr_SetInterruptEx(interp, int(unix.SIGINT))
}

func signal_install_handlers(ts *ThreadState) int {
	// SIGPIPE
	PyOS_setsig(ts, int(unix.SIGPIPE), SIG_IGN)
	// SIGXFZ: not defined here.
	// SIGXFSZ
	PyOS_setsig(ts, int(unix.SIGXFSZ), SIG_IGN)

	// Import _signal to install the Python SIGINT handler
	module := PyImport_ImportModule(ts, "_signal")
	if module.IsNULL() {
		return -1
	}

	return 0
}

// _PySignal_Init initializes the signals of the run of tstate, and
// installs the handlers of Python when install_signal_handlers is not 0.
// orochi: it takes the thread state of the run's initialization, and
// makes the run a run of the hub, which makes its state (see the top of
// the file); a thread state of no run has no signals.
func _PySignal_Init(tstate *ThreadState, install_signal_handlers int) int {
	state := sighub_register(tstate)
	if state == nil {
		return 0
	}
	cancel_handles_signals(tstate) // orochi

	state.default_handler = PyLong_FromUnsignedLong(uint64(SIG_DFL)) // PyLong_FromVoidPtr((void *)SIG_DFL)
	state.ignore_handler = PyLong_FromUnsignedLong(uint64(SIG_IGN))  // PyLong_FromVoidPtr((void *)SIG_IGN)

	for signum := 1; signum < Py_NSIG; signum++ {
		state.handlers[signum].tripped.Store(0)
	}

	if install_signal_handlers != 0 {
		if signal_install_handlers(tstate) < 0 {
			return -1
		}
		// orochi: what the program drops is finalized while it waits.
		idle_start(tstate, state)
	}

	return 0
}

// The caller doesn't have to hold the GIL
func _PyOS_InterruptOccurred(tstate *ThreadState) int {
	if !_Py_ThreadCanHandleSignals(tstate, tstate.interp) {
		return 0
	}

	state := signal_global_state(tstate)
	if state == nil {
		return 0
	}
	if state.handlers[unix.SIGINT].tripped.Load() == 0 {
		return 0
	}

	state.handlers[unix.SIGINT].tripped.Store(0)
	return 1
}

// The caller must to hold the GIL
func PyOS_InterruptOccurred(ts *ThreadState) int {
	tstate := ts
	return _PyOS_InterruptOccurred(tstate)
}

// _PyOS_IsMainThread reports (1) whether ts is the main thread of the main
// interpreter.
func _PyOS_IsMainThread(ts *ThreadState) int {
	interp := ts.interp
	if _Py_ThreadCanHandleSignals(ts, interp) {
		return 1
	}
	return 0
}

/* --- Modules/posixmodule.c --------------------------------------------- */

// _Py_Sigset_Converter converts obj, an iterable of signal numbers, to
// *mask: it returns 1, or 0 with an exception set. orochi: Modules/
// posixmodule.c's, which only the signal module uses.
func _Py_Sigset_Converter(ts *ThreadState, obj Value, mask *sigset_t) int {
	var iterator, item Value
	var signum int64
	var overflow int

	*mask = 0 // sigemptyset(mask): it does not fail

	iterator = PyObject_GetIter(ts, obj)
	if iterator.IsNULL() {
		return 0
	}

	for {
		item = PyIter_Next(ts, iterator)
		if item.IsNULL() {
			break
		}
		// orochi: PyLong_AsLongAndOverflow takes an int: the item is
		// converted with __index__ first, as C's does.
		iobj := _PyNumber_Index(ts, item)
		if iobj.IsNULL() {
			signum, overflow = -1, 0
		} else {
			signum, overflow = PyLong_AsLongAndOverflow(iobj)
		}
		if signum <= 0 || signum >= Py_NSIG {
			if overflow != 0 || signum != -1 || PyErr_Occurred(ts) == nil {
				PyErr_Format(ts, PyExc_ValueError,
					"signal number %ld out of range [1; %i]",
					signum, Py_NSIG-1)
			}
			return 0
		}
		if !sigaddset_valid(int(signum)) {
			// orochi: sigaddset fails with EINVAL.
			/* For backwards compatibility, allow idioms such as
			 * `range(1, NSIG)` but warn about invalid signal numbers
			 */
			const msg = "invalid signal number %ld, please use valid_signals()"
			if PyErr_WarnFormat(ts, PyExc_RuntimeWarning, 1, msg, signum) != 0 {
				return 0
			}
			continue
		}
		mask.add(int(signum))
	}
	if PyErr_Occurred(ts) == nil {
		return 1
	}

	return 0
}

/* --- Modules/clinic/signalmodule.c.h ----------------------------------- */

const signal_default_int_handler__doc__ = "default_int_handler($module, signalnum, frame, /)\n" +
	"--\n" +
	"\n" +
	"The default handler for SIGINT installed by Python.\n" +
	"\n" +
	"It raises KeyboardInterrupt."

var SIGNAL_DEFAULT_INT_HANDLER_METHODDEF = PyMethodDef{MlName: "default_int_handler", MlMeth: methFastcall(signal_default_int_handler), MlFlags: METH_FASTCALL, MlDoc: signal_default_int_handler__doc__}

func signal_default_int_handler(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	var return_value Value
	var signalnum int
	var frame Value

	if !_PyArg_CheckPositional(ts, "default_int_handler", nargs, 2, 2) {
		goto exit
	}
	signalnum = PyLong_AsInt(ts, args[0])
	if signalnum == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	frame = args[1]
	return_value = signal_default_int_handler_impl(ts, module, signalnum, frame)

exit:
	return return_value
}

const signal_alarm__doc__ = "alarm($module, seconds, /)\n" +
	"--\n" +
	"\n" +
	"Arrange for SIGALRM to arrive after the given number of seconds."

var SIGNAL_ALARM_METHODDEF = PyMethodDef{MlName: "alarm", MlMeth: methO(signal_alarm), MlFlags: METH_O, MlDoc: signal_alarm__doc__}

func signal_alarm(ts *ThreadState, module Value, arg Value) Value {
	var return_value Value
	var seconds int
	var _return_value int64

	seconds = PyLong_AsInt(ts, arg)
	if seconds == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	_return_value = signal_alarm_impl(ts, module, seconds)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyLong_FromLong(_return_value)

exit:
	return return_value
}

const signal_pause__doc__ = "pause($module, /)\n" +
	"--\n" +
	"\n" +
	"Wait until a signal arrives."

var SIGNAL_PAUSE_METHODDEF = PyMethodDef{MlName: "pause", MlMeth: methNoargs(signal_pause), MlFlags: METH_NOARGS, MlDoc: signal_pause__doc__}

func signal_pause(ts *ThreadState, module Value) Value {
	return signal_pause_impl(ts, module)
}

const signal_raise_signal__doc__ = "raise_signal($module, signalnum, /)\n" +
	"--\n" +
	"\n" +
	"Send a signal to the executing process."

var SIGNAL_RAISE_SIGNAL_METHODDEF = PyMethodDef{MlName: "raise_signal", MlMeth: methO(signal_raise_signal), MlFlags: METH_O, MlDoc: signal_raise_signal__doc__}

func signal_raise_signal(ts *ThreadState, module Value, arg Value) Value {
	var return_value Value
	var signalnum int

	signalnum = PyLong_AsInt(ts, arg)
	if signalnum == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = signal_raise_signal_impl(ts, module, signalnum)

exit:
	return return_value
}

const signal_signal__doc__ = "signal($module, signalnum, handler, /)\n" +
	"--\n" +
	"\n" +
	"Set the action for the given signal.\n" +
	"\n" +
	"The action can be SIG_DFL, SIG_IGN, or a callable Python object.\n" +
	"The previous action is returned.  See getsignal() for possible return\n" +
	"values.\n" +
	"\n" +
	"*** IMPORTANT NOTICE ***\n" +
	"A signal handler function is called with two arguments: the first is\n" +
	"the signal number, the second is the interrupted stack frame."

var SIGNAL_SIGNAL_METHODDEF = PyMethodDef{MlName: "signal", MlMeth: methFastcall(signal_signal), MlFlags: METH_FASTCALL, MlDoc: signal_signal__doc__}

func signal_signal(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	var return_value Value
	var signalnum int
	var handler Value

	if !_PyArg_CheckPositional(ts, "signal", nargs, 2, 2) {
		goto exit
	}
	signalnum = PyLong_AsInt(ts, args[0])
	if signalnum == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	handler = args[1]
	return_value = signal_signal_impl(ts, module, signalnum, handler)

exit:
	return return_value
}

const signal_getsignal__doc__ = "getsignal($module, signalnum, /)\n" +
	"--\n" +
	"\n" +
	"Return the current action for the given signal.\n" +
	"\n" +
	"The return value can be:\n" +
	"  SIG_IGN -- if the signal is being ignored\n" +
	"  SIG_DFL -- if the default action for the signal is in effect\n" +
	"  None    -- if an unknown handler is in effect\n" +
	"  anything else -- the callable Python object used as a handler"

var SIGNAL_GETSIGNAL_METHODDEF = PyMethodDef{MlName: "getsignal", MlMeth: methO(signal_getsignal), MlFlags: METH_O, MlDoc: signal_getsignal__doc__}

func signal_getsignal(ts *ThreadState, module Value, arg Value) Value {
	var return_value Value
	var signalnum int

	signalnum = PyLong_AsInt(ts, arg)
	if signalnum == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = signal_getsignal_impl(ts, module, signalnum)

exit:
	return return_value
}

const signal_strsignal__doc__ = "strsignal($module, signalnum, /)\n" +
	"--\n" +
	"\n" +
	"Return the system description of the given signal.\n" +
	"\n" +
	"Returns the description of signal *signalnum*, such as \"Interrupt\"\n" +
	"for :const:`SIGINT`. Returns :const:`None` if *signalnum* has no\n" +
	"description. Raises :exc:`ValueError` if *signalnum* is invalid."

var SIGNAL_STRSIGNAL_METHODDEF = PyMethodDef{MlName: "strsignal", MlMeth: methO(signal_strsignal), MlFlags: METH_O, MlDoc: signal_strsignal__doc__}

func signal_strsignal(ts *ThreadState, module Value, arg Value) Value {
	var return_value Value
	var signalnum int

	signalnum = PyLong_AsInt(ts, arg)
	if signalnum == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = signal_strsignal_impl(ts, module, signalnum)

exit:
	return return_value
}

const signal_siginterrupt__doc__ = "siginterrupt($module, signalnum, flag, /)\n" +
	"--\n" +
	"\n" +
	"Change system call restart behaviour.\n" +
	"\n" +
	"If flag is False, system calls will be restarted when interrupted by\n" +
	"signal sig, else system calls will be interrupted."

var SIGNAL_SIGINTERRUPT_METHODDEF = PyMethodDef{MlName: "siginterrupt", MlMeth: methFastcall(signal_siginterrupt), MlFlags: METH_FASTCALL, MlDoc: signal_siginterrupt__doc__}

func signal_siginterrupt(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	var return_value Value
	var signalnum int
	var flag int

	if !_PyArg_CheckPositional(ts, "siginterrupt", nargs, 2, 2) {
		goto exit
	}
	signalnum = PyLong_AsInt(ts, args[0])
	if signalnum == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	flag = PyLong_AsInt(ts, args[1])
	if flag == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = signal_siginterrupt_impl(ts, module, signalnum, flag)

exit:
	return return_value
}

const signal_set_wakeup_fd__doc__ = "set_wakeup_fd($module, fd, /, *, warn_on_full_buffer=True)\n" +
	"--\n" +
	"\n" +
	"Sets the fd to be written to (with the signal number) when a signal comes in.\n" +
	"\n" +
	"A library can use this to wakeup select or poll.\n" +
	"The previous fd or -1 is returned.\n" +
	"\n" +
	"The fd must be non-blocking."

var SIGNAL_SET_WAKEUP_FD_METHODDEF = PyMethodDef{MlName: "set_wakeup_fd", MlMeth: methFastcallKw(signal_set_wakeup_fd), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: signal_set_wakeup_fd__doc__}

var signal_set_wakeup_fd_parser = _PyArg_Parser{keywords: []string{"", "warn_on_full_buffer"}, fname: "set_wakeup_fd"}

func signal_set_wakeup_fd(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var return_value Value
	var argsbuf [2]Value
	noptargs := len(args) - 1 // nargs + len(kwnames) - 1
	var fdobj Value
	warn_on_full_buffer := 1

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &signal_set_wakeup_fd_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	fdobj = args[0]
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	warn_on_full_buffer = PyObject_IsTrue(ts, args[1])
	if warn_on_full_buffer < 0 {
		goto exit
	}
skip_optional_kwonly:
	return_value = signal_set_wakeup_fd_impl(ts, module, fdobj, warn_on_full_buffer)

exit:
	return return_value
}

const signal_setitimer__doc__ = "setitimer($module, which, seconds, interval=0.0, /)\n" +
	"--\n" +
	"\n" +
	"Sets given itimer (one of ITIMER_REAL, ITIMER_VIRTUAL or ITIMER_PROF).\n" +
	"\n" +
	"The timer will fire after value seconds and after that every interval\n" +
	"seconds.  The itimer can be cleared by setting seconds to zero.\n" +
	"\n" +
	"Returns old values as a tuple: (delay, interval)."

var SIGNAL_SETITIMER_METHODDEF = PyMethodDef{MlName: "setitimer", MlMeth: methFastcall(signal_setitimer), MlFlags: METH_FASTCALL, MlDoc: signal_setitimer__doc__}

func signal_setitimer(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	var return_value Value
	var which int
	var seconds Value
	interval := NULL

	if !_PyArg_CheckPositional(ts, "setitimer", nargs, 2, 3) {
		goto exit
	}
	which = PyLong_AsInt(ts, args[0])
	if which == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	seconds = args[1]
	if nargs < 3 {
		goto skip_optional
	}
	interval = args[2]
skip_optional:
	return_value = signal_setitimer_impl(ts, module, which, seconds, interval)

exit:
	return return_value
}

const signal_getitimer__doc__ = "getitimer($module, which, /)\n" +
	"--\n" +
	"\n" +
	"Returns current value of given itimer."

var SIGNAL_GETITIMER_METHODDEF = PyMethodDef{MlName: "getitimer", MlMeth: methO(signal_getitimer), MlFlags: METH_O, MlDoc: signal_getitimer__doc__}

func signal_getitimer(ts *ThreadState, module Value, arg Value) Value {
	var return_value Value
	var which int

	which = PyLong_AsInt(ts, arg)
	if which == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = signal_getitimer_impl(ts, module, which)

exit:
	return return_value
}

const signal_pthread_sigmask__doc__ = "pthread_sigmask($module, how, mask, /)\n" +
	"--\n" +
	"\n" +
	"Fetch and/or change the signal mask of the calling thread."

var SIGNAL_PTHREAD_SIGMASK_METHODDEF = PyMethodDef{MlName: "pthread_sigmask", MlMeth: methFastcall(signal_pthread_sigmask), MlFlags: METH_FASTCALL, MlDoc: signal_pthread_sigmask__doc__}

func signal_pthread_sigmask(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	var return_value Value
	var how int
	var mask sigset_t

	if !_PyArg_CheckPositional(ts, "pthread_sigmask", nargs, 2, 2) {
		goto exit
	}
	how = PyLong_AsInt(ts, args[0])
	if how == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	if _Py_Sigset_Converter(ts, args[1], &mask) == 0 {
		goto exit
	}
	return_value = signal_pthread_sigmask_impl(ts, module, how, mask)

exit:
	return return_value
}

const signal_sigpending__doc__ = "sigpending($module, /)\n" +
	"--\n" +
	"\n" +
	"Examine pending signals.\n" +
	"\n" +
	"Returns a set of signal numbers that are pending for delivery to\n" +
	"the calling thread."

var SIGNAL_SIGPENDING_METHODDEF = PyMethodDef{MlName: "sigpending", MlMeth: methNoargs(signal_sigpending), MlFlags: METH_NOARGS, MlDoc: signal_sigpending__doc__}

func signal_sigpending(ts *ThreadState, module Value) Value {
	return signal_sigpending_impl(ts, module)
}

const signal_sigwait__doc__ = "sigwait($module, sigset, /)\n" +
	"--\n" +
	"\n" +
	"Wait for a signal.\n" +
	"\n" +
	"Suspend execution of the calling thread until the delivery of one of the\n" +
	"signals specified in the signal set sigset.  The function accepts the\n" +
	"signal and returns the signal number."

var SIGNAL_SIGWAIT_METHODDEF = PyMethodDef{MlName: "sigwait", MlMeth: methO(signal_sigwait), MlFlags: METH_O, MlDoc: signal_sigwait__doc__}

func signal_sigwait(ts *ThreadState, module Value, arg Value) Value {
	var return_value Value
	var sigset sigset_t

	if _Py_Sigset_Converter(ts, arg, &sigset) == 0 {
		goto exit
	}
	return_value = signal_sigwait_impl(ts, module, sigset)

exit:
	return return_value
}

const signal_valid_signals__doc__ = "valid_signals($module, /)\n" +
	"--\n" +
	"\n" +
	"Return a set of valid signal numbers on this platform.\n" +
	"\n" +
	"The signal numbers returned by this function can be safely passed to\n" +
	"functions like `pthread_sigmask`."

var SIGNAL_VALID_SIGNALS_METHODDEF = PyMethodDef{MlName: "valid_signals", MlMeth: methNoargs(signal_valid_signals), MlFlags: METH_NOARGS, MlDoc: signal_valid_signals__doc__}

func signal_valid_signals(ts *ThreadState, module Value) Value {
	return signal_valid_signals_impl(ts, module)
}

const signal_sigwaitinfo__doc__ = "sigwaitinfo($module, sigset, /)\n" +
	"--\n" +
	"\n" +
	"Wait synchronously until one of the signals in *sigset* is delivered.\n" +
	"\n" +
	"Returns a struct_siginfo containing information about the signal."

// SIGNAL_SIGWAITINFO_METHODDEF is empty where there is no sigwaitinfo
// (HAVE_SIGWAITINFO).
var SIGNAL_SIGWAITINFO_METHODDEF = methodDefIf(HAVE_SIGWAITINFO, PyMethodDef{MlName: "sigwaitinfo", MlMeth: methO(signal_sigwaitinfo), MlFlags: METH_O, MlDoc: signal_sigwaitinfo__doc__})

func signal_sigwaitinfo(ts *ThreadState, module Value, arg Value) Value {
	var return_value Value
	var sigset sigset_t

	if _Py_Sigset_Converter(ts, arg, &sigset) == 0 {
		goto exit
	}
	return_value = signal_sigwaitinfo_impl(ts, module, sigset)

exit:
	return return_value
}

const signal_sigtimedwait__doc__ = "sigtimedwait($module, sigset, timeout, /)\n" +
	"--\n" +
	"\n" +
	"Like sigwaitinfo(), but with a timeout.\n" +
	"\n" +
	"The timeout is specified in seconds, rounded up to nanoseconds."

// SIGNAL_SIGTIMEDWAIT_METHODDEF is empty where there is no sigtimedwait
// (HAVE_SIGTIMEDWAIT, which is HAVE_SIGWAITINFO here).
var SIGNAL_SIGTIMEDWAIT_METHODDEF = methodDefIf(HAVE_SIGWAITINFO, PyMethodDef{MlName: "sigtimedwait", MlMeth: methFastcall(signal_sigtimedwait), MlFlags: METH_FASTCALL, MlDoc: signal_sigtimedwait__doc__})

func signal_sigtimedwait(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	var return_value Value
	var sigset sigset_t
	var timeout_obj Value

	if !_PyArg_CheckPositional(ts, "sigtimedwait", nargs, 2, 2) {
		goto exit
	}
	if _Py_Sigset_Converter(ts, args[0], &sigset) == 0 {
		goto exit
	}
	timeout_obj = args[1]
	return_value = signal_sigtimedwait_impl(ts, module, sigset, timeout_obj)

exit:
	return return_value
}

const signal_pthread_kill__doc__ = "pthread_kill($module, thread_id, signalnum, /)\n" +
	"--\n" +
	"\n" +
	"Send a signal to a thread."

var SIGNAL_PTHREAD_KILL_METHODDEF = PyMethodDef{MlName: "pthread_kill", MlMeth: methFastcall(signal_pthread_kill), MlFlags: METH_FASTCALL, MlDoc: signal_pthread_kill__doc__}

func signal_pthread_kill(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	var return_value Value
	var thread_id uint64
	var signalnum int

	if !_PyArg_CheckPositional(ts, "pthread_kill", nargs, 2, 2) {
		goto exit
	}
	if !PyIndex_Check(args[0]) {
		_PyArg_BadArgument(ts, "pthread_kill", "argument 1", "int", args[0])
		goto exit
	}
	{
		var buf [8]byte // sizeof(unsigned long)
		_bytes := PyLong_AsNativeBytes(ts, args[0], buf[:],
			Py_ASNATIVEBYTES_NATIVE_ENDIAN|
				Py_ASNATIVEBYTES_ALLOW_INDEX|
				Py_ASNATIVEBYTES_UNSIGNED_BUFFER)
		if _bytes < 0 {
			goto exit
		}
		thread_id = nativeUint(buf[:])
		if _bytes > len(buf) {
			if PyErr_WarnEx(ts, PyExc_DeprecationWarning,
				"integer value out of range", 1) < 0 {
				goto exit
			}
		}
	}
	signalnum = PyLong_AsInt(ts, args[1])
	if signalnum == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = signal_pthread_kill_impl(ts, module, thread_id, signalnum)

exit:
	return return_value
}

// methodDefIf returns a list of def when have is true, else an empty one
// (a methoddef macro defined to nothing).
func methodDefIf(have bool, def PyMethodDef) []PyMethodDef {
	if !have {
		return nil
	}
	return []PyMethodDef{def}
}
