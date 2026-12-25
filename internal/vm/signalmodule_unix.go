//go:build darwin || linux

// The hub of orochi's signals (signalmodule.go): what the C library and
// the kernel do for CPython's Modules/signalmodule.c, over Go's
// os/signal. The OS functions of Python/pylifecycle.c that only the signal
// module uses (PyOS_getsig, PyOS_setsig) are here too.
//
// orochi: Go's runtime owns the process's signals. It installs a handler
// of its own (sigtramp) for nearly every signal when the program starts,
// keeps some for itself (the synchronous faults it turns into panics, the
// profiling signal, SIGURG for preemption), runs its handler on a thread
// of its choosing and hands the signals that a program asked for
// (os/signal.Notify) to a goroutine. A goroutine has no signal mask and
// runs on threads that it shares, so a signal neither interrupts the
// system call of a given thread nor waits in a thread's mask. So:
//   - The actions of the C library are the hub's: PyOS_setsig records the
//     action it is given and makes it the process's: a handler (C's
//     signal_handler) through os/signal.Notify, SIG_IGN through
//     os/signal.Ignore (in a program that embeds orochi through sigaction,
//     as Ignore would end the Notify of the program's own code), SIG_DFL
//     through sigaction itself (Go's
//     os/signal.Reset leaves Go's handler, whose default action is not
//     C's for many signals: it ignores SIGUSR1, SIGALRM and the like, and
//     cannot undo Ignore), after keeping the runtime's action, which goes
//     back before any later call of os/signal, so the runtime's view of
//     its handlers stays true. Each signal that os/signal catches for the
//     hub has a channel and a goroutine of its own, which hands it to
//     sighub_deliver: C's signal_handler.
//   - A signal that Python has not set keeps the runtime's handler, which
//     PyOS_getsig reports as SIG_DFL, the action a C program starts with
//     (getsignal reports SIG_DFL); its action is the runtime's (Go ignores
//     SIGUSR1, SIGUSR2, SIGALRM and others whose default action
//     terminates a C program; it dies by SIGHUP, SIGINT and SIGTERM as C
//     does); while a run blocks it or waits for it, the hub catches it,
//     then gives it back to the runtime. An inherited SIG_IGN shows only
//     for SIGHUP and SIGINT, which Go leaves ignored. The command gives
//     the signals that Go ignores their default action before Python
//     starts (UseCSignalDefaults), as python3, a C program, has it; a
//     program that embeds orochi keeps its runtime's actions.
//   - What the runtime keeps is not taken over: the action of SIGILL,
//     SIGTRAP, SIGFPE, SIGBUS and SIGSEGV stays the runtime's
//     (their Python handlers are recorded and called only for raise_signal
//     and pthread_kill). It keeps SIGPROF from os/signal, for its profiler,
//     so while a run handles or blocks SIGPROF (signal.setitimer with
//     ITIMER_PROF sends it), the hub gets it in a way of its own
//     (sighub_watch_sigprof): on darwin from a kqueue, beside the runtime's
//     handler, and on linux from a handler that takes its place, so that a
//     profile of the Go program has no samples meanwhile. SIG_DFL and
//     SIG_IGN of SIGPROF are the runtime's action, which ignores it.
//     os/signal cannot catch SIGEMT, SIGSYS, SIGSTKFLT
//     and linux's 34 (SIGRTMIN, which Go keeps for musl), so their handlers
//     are called only so too, though SIG_DFL and SIG_IGN are theirs; a
//     handler of SIGURG is also called for each of Go's preemption signals,
//     and its SIG_IGN and SIG_DFL keep Go's handler, which preemption needs
//     (both actions ignore it); a run that blocks SIGURG, or waits for it,
//     keeps pending only the SIGURG that it sends itself (Go's preemption
//     signals would be pending at all times).
//   - The hub keeps the signal masks of the threads (signalmodule_mask.go).
//     It catches a signal that all threads of a run block and keeps it
//     pending (sigpending) until a thread unblocks it, when it takes its
//     action (the default action of SIG_DFL too: terminating, stopping or
//     ignoring as the C library's does); the system's rules for a blocked
//     signal that its action ignores hold (sig_discarded_when_blocked),
//     and an action that ignores a signal discards its pending instances
//     (sig_flushes_pending), as POSIX says; sigwait, sigwaitinfo and
//     sigtimedwait take the pending signals, and the hub keeps the signals
//     they wait for pending as it does the blocked ones. A signal that comes
//     from outside reaches every run (the runs of a process are its threads,
//     as it were); raise_signal and pthread_kill send a signal to the thread
//     that they name, at once: its action runs before they return.
//   - A process inherits a mask from its parent. Go's runtime unblocks the
//     signals that end a Go program (SIGINT, SIGTERM, SIGHUP and SIGQUIT
//     among them) and the ones it needs before any code of orochi runs, so
//     the program starts with them unblocked, and one that its parent sent
//     it before ends it. The others stay blocked in all of the runtime's
//     threads but the one of os/signal: the first run of the command starts
//     with them in the mask of its main thread, as in C, and a thread that
//     blocks nothing takes them once the main thread unblocks them
//     (sighub_inherit).
//   - Go's runtime takes a signal on a thread of its own and restarts the
//     system calls it interrupts, so no blocking call fails with EINTR.
//     The waits that a signal ends watch the trips of the run instead:
//     signal.pause, sigwait and the others here, and time.sleep
//     (timemodule), wait for the event of the run (_PyOS_SignalEvent); the
//     blocking calls of the main thread are interrupted as EINTR interrupts
//     them in C (signalmodule_eintr.go): the waits of the parking lot
//     (lock.go: locks, joins of threads, queues), those of the select
//     module (select, poll, epoll and kqueue objects, so the selectors and
//     asyncio's loop) and of the sockets with a timeout, which watch an
//     interrupt fd of the run, and the reads and writes of _Py_read and
//     _Py_write, the calls of the blocking sockets and os.waitpid, which
//     wait for their descriptor or child first. A call that blocks in the
//     kernel all the same (a large write, open, flock, connect) is
//     interrupted there, by a signal that the hub sends its thread
//     (intr_call). The trips that interrupt
//     them are those of the signals that reach the main thread
//     (signal_handler_trip): one sent to the process, or to the main
//     thread; PyErr_SetInterruptEx sends none. The hub keeps the SA_RESTART
//     flag of each signal's action (sighub_setrestart), and a signal whose
//     action has it does not interrupt the calls that C restarts then. A
//     Python handler runs when the main thread next checks the signals: in
//     the evaluation loop, or a function that waits.
//   - os.kill, and linux's signal.pidfd_send_signal, of a signal that the
//     hub catches, sent to this process, return once the hub has tripped
//     the signal (sighub_kill), as C's kill delivers it before returning.
//   - An action can be a Go function (sig_chandler, what a C function is
//     to sigaction): faulthandler's handlers. The hub calls it, without
//     its mutex, with the signal and the siginfo (which says which thread
//     raised it, for raise and pthread_kill) for the signals that os/signal
//     hands it, and for the ones that a run sends itself (raise,
//     pthread_kill, and os.kill of this process, which gives the faults
//     that the runtime keeps to the function as the kernel would), before
//     they return; it is the only way a SIGSEGV, SIGBUS, SIGILL or SIGFPE
//     reaches Go code. A signal that comes from outside and that the
//     runtime keeps (the four faults) is not caught.
//   - Each run whose signals are initialized (_PySignal_Init) is a run of
//     the hub, which keeps the run's signal state (C's _PyRuntime.signals)
//     until _PySignal_Fini; the process's actions are the last ones set,
//     and the hub trips the runs that have a Python handler of a signal it
//     catches. _PySignal_Fini sets SIG_DFL only for the signals that no
//     other run handles.
//   - In a program that embeds orochi the signals are the program's. A run
//     that ends, or is dropped, gives those that it has set back to the
//     runtime (sighub_release), so that they reach the channels of the
//     program's os/signal.Notify again: SIG_DFL would keep them from it.
//     And SIGINT gets no default_int_handler unless the run installs signal
//     handlers (signal_get_set_handlers).

package vm

import (
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"sync"
	"syscall"
	"time"
	"weak"

	"golang.org/x/sys/unix"
)

/* --- signal sets, itimerval and siginfo_t ------------------------------ */

// sigset_t is C's sigset_t: a set of the signals in [1; Py_NSIG - 1].
type sigset_t uint64

// add adds sig to the set (C's sigaddset).
func (s *sigset_t) add(sig int) { *s |= 1 << (sig - 1) }

// del removes sig from the set (C's sigdelset).
func (s *sigset_t) del(sig int) { *s &^= 1 << (sig - 1) }

// has reports whether sig is in the set (C's sigismember).
func (s sigset_t) has(sig int) bool { return sig >= 1 && sig < Py_NSIG && s&(1<<(sig-1)) != 0 }

// first returns the lowest signal of the set, which is not empty.
func (s sigset_t) first() int {
	for sig := 1; sig < Py_NSIG; sig++ {
		if s.has(sig) {
			return sig
		}
	}
	return 0
}

// itimerval is C's struct itimerval.
type itimerval struct {
	it_interval timeval
	it_value    timeval
}

// siginfo_t is the part of C's siginfo_t that fill_siginfo reads.
type siginfo_t struct {
	si_signo  int
	si_code   int
	si_errno  int
	si_pid    int
	si_uid    uint32
	si_status int
	si_band   int64

	// ts is the thread state of the thread that raised the signal
	// (raise, pthread_kill), nil for a signal from outside. orochi: the
	// function of a sig_chandler learns from it which thread was running
	// when a C handler would have run on it (PyGILState_GetThisThreadState).
	ts *ThreadState
}

// What the default action of a signal does (sig_default_kind).
const (
	sig_default_terminate = iota
	sig_default_ignore
	sig_default_stop
)

/* --- Include/pyport.h, Python/pylifecycle.c: PyOS_getsig, PyOS_setsig -- */

// PyOS_sighandler_t is the action of a signal: C's void (*)(int).
// orochi: a value of its own for each action rather than a function
// pointer: SIG_DFL, SIG_IGN, SIG_ERR, signal_handler (the hub catches the
// signal) and sig_other (a handler that is neither Python's nor the
// runtime's).
type PyOS_sighandler_t uintptr

const (
	SIG_DFL PyOS_sighandler_t = 0
	SIG_IGN PyOS_sighandler_t = 1
	SIG_ERR PyOS_sighandler_t = ^PyOS_sighandler_t(0) // (void (*)(int))-1
	// signal_handler is the action that hands the signal to C's
	// signal_handler (sighub_deliver).
	signal_handler PyOS_sighandler_t = 2
	sig_other      PyOS_sighandler_t = 3
	// sig_chandler is the action that calls a Go function of the run's own
	// (sighub.chandler): what a C function is to CPython's sigaction,
	// like the handlers of faulthandler.
	sig_chandler PyOS_sighandler_t = 4
)

// PyOS_getsig returns the action of sig, or SIG_ERR. orochi: the action
// PyOS_setsig last set; the runtime's handler of a signal it has not set
// is SIG_DFL (see the top of the file).
func PyOS_getsig(sig int) PyOS_sighandler_t {
	// HAVE_SIGACTION
	var context sigaction_t
	var errno int
	if sigaction(sig, nil, &context, &errno) == -1 {
		return SIG_ERR
	}
	sighub.mu.Lock()
	defer sighub.mu.Unlock()
	return sighub_c_disp(sig, &context)
}

// PyOS_setsig sets the action of sig to handler and returns its previous
// action, or SIG_ERR with ts.errno set (C's errno). orochi: the hub's
// (see the top of the file); sigaction refuses a handler of SIGKILL and
// SIGSTOP. The action has SA_ONSTACK alone in C, so no SA_RESTART.
func PyOS_setsig(ts *ThreadState, sig int, handler PyOS_sighandler_t) PyOS_sighandler_t {
	old, ok := sighub_setaction(ts, sig, sighub_sigaction{disp: handler})
	if !ok {
		return SIG_ERR
	}
	return old.disp
}

// sighub_sigaction is the action of a signal with the Go function of a
// sig_chandler (nil for the other actions) and its SA_RESTART flag: what
// C's struct sigaction holds of it.
type sighub_sigaction struct {
	disp    PyOS_sighandler_t
	fn      func(sig int, info siginfo_t)
	restart bool
	// unset says that the action was the runtime's, which no run had set.
	// Setting it again in a program that embeds orochi gives the signal
	// back to the runtime (sighub_release).
	unset bool
}

// sighub_setaction sets the action of sig to a and returns its previous
// action, or false with ts.errno set (C's errno): C's sigaction(sig, &a,
// &old).
func sighub_setaction(ts *ThreadState, sig int, a sighub_sigaction) (sighub_sigaction, bool) {
	// HAVE_SIGACTION
	/* Some code in Modules/signalmodule.c depends on sigaction() being
	 * used here if HAVE_SIGACTION is defined.  Fix that if this code
	 * changes to invalidate that assumption.
	 */
	var ocontext sigaction_t
	if sigaction(sig, nil, &ocontext, &ts.errno) == -1 {
		return sighub_sigaction{disp: SIG_ERR}, false
	}
	if sig == int(unix.SIGKILL) || sig == int(unix.SIGSTOP) {
		ts.errno = int(unix.EINVAL)
		return sighub_sigaction{disp: SIG_ERR}, false
	}

	owner := sighub_state(ts.interp)
	sighub.mu.Lock()
	defer sighub.mu.Unlock()
	old := sighub_sigaction{disp: sighub_c_disp(sig, &ocontext), restart: sighub.restart[sig], unset: !sighub.set[sig]}
	if old.disp == sig_chandler {
		old.fn = sighub.chandler[sig]
	}
	if a.unset && !sighub.command {
		sighub_release(sig)
		return old, true
	}
	sighub.disp[sig] = a.disp
	sighub.set[sig] = true
	sighub.owner[sig] = owner
	sighub.restart[sig] = a.restart
	sighub.chandler[sig] = nil
	if a.disp == sig_chandler {
		sighub.chandler[sig] = a.fn
	}
	if sig_flushes_pending(sig, a.disp) {
		for _, state := range sighub_states() {
			state.discard(sig)
		}
	}
	sighub_apply(sig)
	return old, true
}

// UseCSignalDefaults gives the signals that Go's runtime ignores when
// nothing catches them, though their default action ends a C program
// (sig_runtime_ignores: SIGALRM, SIGUSR1, SIGUSR2 and others), that
// default action, as a C program starts with it: a Python program that
// does not handle them dies by them, as it does under CPython's python3.
// It sets SIG_DFL as PyOS_setsig does, so the hub keeps that action when
// it takes a signal over and gives it back. The command calls it before
// Python starts (orochi's). An inherited SIG_IGN of these signals is not
// kept: the runtime replaced it before main.
//
// The first run then starts with the signal mask that the process
// inherited, as python3 does, but for the signals that the runtime unblocks
// in its threads before main (SIGHUP, SIGINT, SIGQUIT, SIGTERM, SIGCHLD and
// the synchronous faults), whose inherited state is lost.
func UseCSignalDefaults() {
	sighub.mu.Lock()
	defer sighub.mu.Unlock()
	sighub.command = true
	// The runtime gives each of its threads the mask that the process
	// started with, so any thread has it.
	sighub.inherited = exec_thread_getmask()
	for sig := 1; sig < Py_NSIG; sig++ {
		if !sig_runtime_ignores(sig) || sighub.set[sig] {
			continue
		}
		sighub.disp[sig] = SIG_DFL
		sighub.set[sig] = true
		sighub_apply(sig)
	}
}

// sighub_is_command reports whether the process is the command.
func sighub_is_command() bool {
	sighub.mu.Lock()
	defer sighub.mu.Unlock()
	return sighub.command
}

// ExitSigint does for the process what exit_sigint of CPython's python3
// does (Modules/main.c) when a KeyboardInterrupt ended the program, so
// that a calling process such as a shell knows about the user's ^C: it
// gives SIGINT the action SIG_DFL and sends it to the process, which dies
// by it. It returns the exit status for a process that is still alive
// (128 + SIGINT). The command calls it after its run
// (UnhandledKeyboardInterrupt), as Py_RunMain does not end the process.
func ExitSigint() int {
	// PyOS_setsig(SIGINT, SIG_DFL), with a scratch thread state for errno:
	// the run is over.
	var scratch ThreadState
	if _, ok := sighub_setaction(&scratch, int(unix.SIGINT), sighub_sigaction{disp: SIG_DFL}); !ok {
		fmt.Fprintf(os.Stderr, "signal: %s\n", strerror(scratch.errno)) /* Impossible in normal environments. */
	} else {
		_PyOS_Kill(unix.Getpid(), int(unix.SIGINT))
		// C's kill delivers the signal to the calling thread before it
		// returns; here another thread may take it, so the process has
		// time to die, as in sig_default_action.
		time.Sleep(time.Second)
	}
	/* If setting SIG_DFL failed, or kill failed to terminate us,
	 * there isn't much else we can do aside from an error code. */
	return int(unix.SIGINT) + 128
}

// sighub_c_disp returns the action of sig as C sees it: the one
// PyOS_setsig gave it, else the one it had when the hub first changed it,
// else the one that context (its sigaction) gives. The caller holds
// sighub.mu.
func sighub_c_disp(sig int, context *sigaction_t) PyOS_sighandler_t {
	switch {
	case sighub.set[sig]:
		return sighub.disp[sig]
	case sighub.touched[sig]:
		return sighub.initial[sig]
	}
	return sighub_action(sigaction_handler(context))
}

// sighub_c_disp_now returns the action of sig as C sees it (see
// sighub_c_disp), reading its sigaction when the hub has not changed it.
// The caller holds sighub.mu.
func sighub_c_disp_now(sig int) PyOS_sighandler_t {
	var context sigaction_t
	if !sighub.set[sig] && !sighub.touched[sig] {
		var errno int
		if sigaction(sig, nil, &context, &errno) < 0 {
			return SIG_DFL
		}
	}
	return sighub_c_disp(sig, &context)
}

// sig_flushes_pending reports whether giving sig the action handler
// discards its pending instances: POSIX's rule for SIG_IGN, which the
// systems apply to SIG_DFL too when its default action ignores sig.
func sig_flushes_pending(sig int, handler PyOS_sighandler_t) bool {
	return handler == SIG_IGN ||
		handler == SIG_DFL && sig_default_kind(sig) == sig_default_ignore
}

/* --- the hub ------------------------------------------------------------ */

// sighub is the state of the process's signals (see the top of the file).
var sighub struct {
	mu sync.Mutex

	// goHandler is the handler of Go's runtime, as sigaction reads it (0
	// until it is read).
	goHandler uintptr

	// disp is the action that PyOS_setsig last gave each signal, when set
	// says it gave one.
	disp [Py_NSIG]PyOS_sighandler_t
	set  [Py_NSIG]bool
	// owner is the state of the run that did, nil for none.
	owner [Py_NSIG]*_signals_runtime_state
	// restart says that the action of each signal has SA_RESTART
	// (sighub_setrestart).
	restart [Py_NSIG]bool
	// chandler is the Go function of the signals whose action is
	// sig_chandler.
	chandler [Py_NSIG]func(sig int, info siginfo_t)
	// running counts the calls of these functions for the signals that
	// os/signal hands the hub: such a signal counts as received when its
	// function has returned, and the function may give the signal another
	// action before (that of a fatal signal does).
	running [Py_NSIG]int
	// touched says that the hub changed the signal's action, which was
	// initial (as C sees it) before.
	touched [Py_NSIG]bool
	initial [Py_NSIG]PyOS_sighandler_t

	// The process's action of each signal: os/signal catches it for the
	// hub on chans (forHandler: for a Python handler rather than for a
	// run that keeps it pending), it ignores it (signal.Ignore), or raw is
	// the action sigaction gave it (rawHandler), saved the runtime's
	// action that it replaced (savedOK).
	chans      [Py_NSIG]chan os.Signal
	forHandler [Py_NSIG]bool
	ignored    [Py_NSIG]bool
	raw        [Py_NSIG]bool
	rawHandler [Py_NSIG]PyOS_sighandler_t
	saved      [Py_NSIG]sigaction_t
	savedOK    [Py_NSIG]bool

	alarm sighub_alarm
	// timers are the interval timers of the process (ITIMER_REAL, ITIMER_VIRTUAL,
	// ITIMER_PROF) as a run set them last: its state, nil for a timer that nobody
	// set or that is off, and the interval, as the system has it.
	timers [3]struct {
		state    *_signals_runtime_state
		interval timeval
	}

	// unwatchProf ends the watch of SIGPROF (sighub_watch_sigprof), when
	// there is one.
	unwatchProf func()

	// runs maps each run whose signals are initialized to its signal
	// state. Changing it takes mu, then runsMu; sighub_state reads it
	// under runsMu only, the hub under mu.
	runs   map[weak.Pointer[_PyRuntimeState]]*_signals_runtime_state
	runsMu sync.RWMutex

	// systems counts the calls of posix_system that wait: the process
	// ignores SIGINT and SIGQUIT meanwhile. systemIgnored says of which of
	// them the hub took the action away for it, which systemSaved keeps.
	systems       int
	systemIgnored [Py_NSIG]bool
	systemSaved   [Py_NSIG]sigaction_t
	// chldHold counts the calls of posix_system that keep SIGCHLD from the
	// runs until they end, and chldHeld says that one came meanwhile
	// (sighub_hold_chld).
	chldHold int
	chldHeld bool

	// sender is the information of a signal that this process is sending
	// itself with kill (sighub_kill), nil for none: os/signal does not say
	// who sent a signal. killMu lets one thread at a time do that.
	sender [Py_NSIG]*siginfo_t
	killMu [Py_NSIG]sync.Mutex

	// received counts the signals that os/signal handed to the hub;
	// receivedEvent is closed (and made again) at each.
	received      [Py_NSIG]uint64
	receivedEvent chan struct{}

	// command says that the process is the command (UseCSignalDefaults);
	// inherited is the mask that it started with, which its first
	// run takes over (UseCSignalDefaults, sighub_inherit).
	command   bool
	inherited sigset_t
	// intrCount counts the interruptions of system calls that are going on
	// (sighub_intr_begin); intrSaved is the action of intr_signal that the
	// first of them replaced.
	intrCount int
	intrSaved sigaction_t
}

// sighub_action returns the action that the handler of a sigaction is:
// the runtime's handler is SIG_DFL (see the top of the file).
func sighub_action(h uintptr) PyOS_sighandler_t {
	switch {
	case h == uintptr(SIG_DFL):
		return SIG_DFL
	case h == uintptr(SIG_IGN):
		return SIG_IGN
	case h == sighub_go_handler():
		return SIG_DFL
	}
	return sig_other
}

// sighub_go_handler returns the handler of Go's runtime: the one it keeps
// for SIGURG, which it always handles.
func sighub_go_handler() uintptr {
	if sighub.goHandler == 0 {
		var act sigaction_t
		var errno int
		if sigaction(int(unix.SIGURG), nil, &act, &errno) == 0 {
			sighub.goHandler = sigaction_handler(&act)
		}
	}
	return sighub.goHandler
}

// sighub_state returns the signal state of the run of interp, or nil
// when interp belongs to no run or its run's signals are not initialized
// (C's _PyRuntime.signals; see the top of signalmodule.go). The
// interpreter that initialized them keeps it (interp_signals); the others
// look it up.
func sighub_state(interp *Interpreter) *_signals_runtime_state {
	if interp == nil {
		return nil
	}
	if state := interp.signals.state.Load(); state != nil {
		return state
	}
	if interp.config.runtime == nil {
		return nil
	}
	key := weak.Make(interp.config.runtime)
	sighub.runsMu.RLock()
	defer sighub.runsMu.RUnlock()
	return sighub.runs[key]
}

// sighub_register makes the run of tstate a run of the hub and returns
// its signal state, which it makes (with C's initial values) unless the
// run has one, or nil when tstate belongs to no run.
func sighub_register(tstate *ThreadState) *_signals_runtime_state {
	rt := tstate.interp.config.runtime
	if rt == nil {
		return nil
	}
	key := weak.Make(rt)
	sighub.mu.Lock()
	defer sighub.mu.Unlock()
	if state := sighub.runs[key]; state != nil {
		return state
	}
	state := new(_signals_runtime_state)
	_signals_RUNTIME_INIT(state)
	state.interp = weak.Make(tstate.interp)
	state.threads.main = PyThread_get_thread_ident(tstate)
	sighub.runsMu.Lock()
	if sighub.runs == nil {
		sighub.runs = make(map[weak.Pointer[_PyRuntimeState]]*_signals_runtime_state)
	}
	sighub.runs[key] = state
	sighub.runsMu.Unlock()
	tstate.interp.signals.state.Store(state)
	sighub_inherit(state)
	// A run that is dropped without _PySignal_Fini leaves the hub when it
	// is collected.
	runtime.AddCleanup(rt, func(key weak.Pointer[_PyRuntimeState]) {
		run_guard_shared(func() {
			sighub.mu.Lock()
			defer sighub.mu.Unlock()
			if state := sighub.runs[key]; state != nil {
				sighub_unregister_locked(key, state)
			}
		}, no_run)
	}, key)
	return state
}

// sighub_inherit makes the mask that the process inherited, when the
// command asked for it, the mask of the main thread of its first run, whose
// state is state:
// the hub keeps the signals of it pending, as those that pthread_sigmask
// blocks. The threads of the process still block them in the kernel, where
// the hub would never see them, so a thread that blocks nothing is made to
// receive them, for good. That thread gets the signals that are pending for
// the process, but not those that only the main thread can take: they are
// discarded and sent again. The caller holds sighub.mu.
func sighub_inherit(state *_signals_runtime_state) {
	mask := sighub.inherited
	if mask == 0 {
		return
	}
	sighub.inherited = 0
	for sig := 1; sig < Py_NSIG; sig++ {
		if !sigaddset_valid(sig) {
			mask.del(sig)
		}
	}
	if mask == 0 {
		return
	}
	state.threads.get(state.threads.main).mask = mask
	again := signal_main_pending() & mask
	for sig := 1; sig < Py_NSIG; sig++ {
		if !again.has(sig) {
			continue
		}
		// SIG_IGN discards what is pending, blocked or not (sigaction(2)).
		act := sigaction_make(uintptr(SIG_IGN))
		var old sigaction_t
		var errno int
		if sigaction(sig, &act, &old, &errno) < 0 {
			again.del(sig)
			continue
		}
		sigaction(sig, &old, nil, &errno)
	}
	sighub_apply_set(mask)
	ready := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		var old exec_thread_sigset
		exec_thread_setmask(0, &old)
		close(ready)
		select {}
	}()
	<-ready
	for sig := 1; sig < Py_NSIG; sig++ {
		if again.has(sig) {
			unix.Kill(unix.Getpid(), syscall.Signal(sig))
		}
	}
}

// sighub_unregister removes the run of state from the hub, and gives the
// signals that it kept pending their actions again.
func sighub_unregister(state *_signals_runtime_state) {
	sighub.mu.Lock()
	defer sighub.mu.Unlock()
	for key, s := range sighub.runs {
		if s == state {
			sighub_unregister_locked(key, state)
			return
		}
	}
}

// sighub_unregister_locked removes the run of key, whose state is state,
// from the hub. The caller holds sighub.mu.
func sighub_unregister_locked(key weak.Pointer[_PyRuntimeState], state *_signals_runtime_state) {
	kept := state.threads.held()
	sighub.runsMu.Lock()
	delete(sighub.runs, key)
	sighub.runsMu.Unlock()
	if interp := state.interp.Value(); interp != nil {
		interp.signals.state.CompareAndSwap(state, nil)
	}
	var ended sigset_t
	defer sighub_each(&kept, sighub_apply, false)
	defer sighub_each(&ended, sighub_release, false)
	defer sighub_stop_timers(state)
	for sig := 1; sig < Py_NSIG; sig++ {
		mine := sighub.owner[sig] == state
		if mine {
			sighub.owner[sig] = nil
		}
		// A handler of an earlier run may have been the last one of a signal
		// whose last setter has ended. A signal of another run that has no
		// handler is left to that run: signal.signal sets the handler after
		// the action.
		if !sighub.command && sighub.set[sig] && sighub.disp[sig] != sig_chandler &&
			(mine || sighub.owner[sig] == nil && sighub.disp[sig] == signal_handler) && !sighub_handled_locked(sig) {
			ended.add(sig)
		}
	}
}

// sighub_set_timer makes the call set, which sets the interval timer which, and turns
// it off unless on, and returns what it returns: 0 when it did. The timer is then one of
// the run of state (sighub_stop_timers).
func sighub_set_timer(state *_signals_runtime_state, which int, on bool, set func() int) (r int) {
	with_lock(&sighub.mu, func() {
		if r = set(); r != 0 {
			return
		}
		t := &sighub.timers[which]
		t.state = nil
		var now itimerval
		var errno int
		if on && getitimer(which, &now, &errno) == 0 {
			t.state, t.interval = state, now.it_interval
		}
	})
	return r
}

// sighub_stop_timers turns off the interval timers that the run of state, which ends,
// set last: in a program that embeds orochi their signals would go to its other
// interpreters and to those that it makes later. In the command they go on until the
// process ends, as in C. A timer with another interval is one that the host has set
// since, as Go's CPU profile sets ITIMER_PROF, and stays on. The caller holds sighub.mu.
func sighub_stop_timers(state *_signals_runtime_state) {
	for which := range sighub.timers {
		t := &sighub.timers[which]
		if t.state != state {
			continue
		}
		t.state = nil
		if sighub.command {
			continue
		}
		if which == ITIMER_REAL {
			sighub.alarm.timer = itimerval{}
		}
		var now itimerval
		var errno int
		if getitimer(which, &now, &errno) == 0 && now.it_interval == t.interval {
			setitimer(which, &itimerval{}, &now, &errno)
		}
	}
}

// sighub_each takes the signals out of set and calls f for each. A panic of f goes on
// after the others have been done, and after a second try for its signal: nobody else
// gives the action of a signal back when a run ends, and the next interpreter would
// find it (with_lock.go). The caller holds sighub.mu.
func sighub_each(set *sigset_t, f func(sig int), again bool) {
	failed := 0
	defer func() {
		if failed == 0 {
			return
		}
		defer sighub_each(set, f, false)
		if !again {
			var one sigset_t
			one.add(failed)
			sighub_each(&one, f, true)
		}
	}()
	for sig := 1; *set != 0; sig++ {
		if set.has(sig) {
			set.del(sig)
			failed = sig
			f(sig)
			failed = 0
		}
	}
}

// sighub_release gives sig back to Go's runtime: the program that embeds
// orochi gets it on the channels of its os/signal.Notify, and without any the
// runtime takes its default action. The caller holds sighub.mu.
func sighub_release(sig int) {
	sighub.set[sig] = false
	sighub.owner[sig] = nil
	sighub.restart[sig] = false
	sighub.chandler[sig] = nil
	sighub_apply(sig)
	if !sighub_held(sig) && !sighub.systemIgnored[sig] {
		// The program may change the action from now on.
		sighub.touched[sig] = false
	}
}

// sighub_states returns the signal states of the runs of the hub. The
// caller holds sighub.mu.
func sighub_states() []*_signals_runtime_state {
	states := make([]*_signals_runtime_state, 0, len(sighub.runs))
	for _, state := range sighub.runs {
		states = append(states, state)
	}
	return states
}

// sighub_handled reports whether a run of the hub has a Python handler of
// sig.
func sighub_handled(sig int) bool {
	sighub.mu.Lock()
	defer sighub.mu.Unlock()
	return sighub_handled_locked(sig)
}

// sighub_handled_locked is sighub_handled for a caller that holds sighub.mu.
func sighub_handled_locked(sig int) bool {
	for _, state := range sighub_states() {
		if state.has_python_handler(sig) {
			return true
		}
	}
	return false
}

// sighub_held reports whether a run of the hub keeps sig, sent to the
// process, pending. The caller holds sighub.mu.
func sighub_held(sig int) bool {
	for _, state := range sighub_states() {
		if to, _ := state.threads.receiver(sig); to == sig_to_none {
			return true
		}
	}
	return false
}

// sighub_apply gives sig the process's action that its action and the
// runs call for (see the top of the file). The caller holds sighub.mu.
func sighub_apply(sig int) {
	// The action that changes is the one that posix_system gives back.
	sighub_system_restore(sig)
	defer sighub_system_ignore(sig)

	set := sighub.set[sig]
	if !set && !sighub.touched[sig] && !sighub_held(sig) {
		return // the runtime's
	}
	if !sighub.touched[sig] {
		sighub.initial[sig] = sighub_c_disp_now(sig)
		sighub.touched[sig] = true
	}
	disp := sighub_c_disp(sig, nil)
	// A run that blocks sig, or waits for it, keeps it pending: the hub
	// catches it, but for SIGURG (see the top of the file) and the signals
	// that the system discards.
	held := sighub_held(sig) && sig != int(unix.SIGURG) &&
		!sig_discarded_when_blocked(sig, disp)
	handler := set && (disp == signal_handler || disp == sig_chandler)
	if sig == int(unix.SIGPROF) {
		sighub.forHandler[sig] = handler
		if !handler && !held {
			if sighub.unwatchProf != nil {
				sighub.unwatchProf()
				sighub.unwatchProf = nil
			}
		} else if sighub.unwatchProf == nil {
			sighub.unwatchProf = sighub_watch_sigprof()
		}
		return
	}
	if sighub_runtime_needs(sig) {
		return
	}
	if handler || held {
		sighub.forHandler[sig] = handler
		if sighub.chans[sig] != nil || !sighub_notifiable(sig) {
			return
		}
		sighub_unraw(sig)
		c := make(chan os.Signal, 1)
		sighub.chans[sig] = c
		sighub.ignored[sig] = false
		signal_notify(c, syscall.Signal(sig))
		go sighub_watch(sig, c)
		return
	}
	if c := sighub.chans[sig]; c != nil {
		// A signal that came while Go's handler caught it takes that
		// action, even when the kernel has not delivered it yet.
		sighub_drain(sig)
		signal.Stop(c)
		sighub.chans[sig] = nil
		close(c)
	}
	if !set || sig == int(unix.SIGURG) {
		// The runtime's again (signal.Stop gives back an inherited
		// SIG_IGN of SIGHUP and SIGINT); SIGURG keeps Go's handler, which
		// preemption needs.
		sighub_giveback(sig)
		return
	}
	if disp == SIG_IGN && sighub_notifiable(sig) && sighub.command {
		if !sighub.ignored[sig] {
			sighub_unraw(sig)
			signal.Ignore(syscall.Signal(sig))
			sighub.ignored[sig] = true
		}
		return
	}
	sighub_setraw(sig, disp)
}

// sighub_system_ignore makes the process ignore sig while posix_system
// waits, when sig is SIGINT or SIGQUIT. A run that blocks sig gets it
// pending where the system keeps an ignored signal that is blocked. The
// caller holds sighub.mu.
func sighub_system_ignore(sig int) {
	if sighub.systems == 0 || sighub.systemIgnored[sig] ||
		sig != int(unix.SIGINT) && sig != int(unix.SIGQUIT) ||
		sighub_held(sig) && !sig_discarded_when_blocked(sig, SIG_IGN) {
		return
	}
	// One that came before takes the action it came under.
	sighub_drain(sig)
	act := sigaction_make(uintptr(SIG_IGN))
	var errno int
	sighub.systemIgnored[sig] = sigaction(sig, &act, &sighub.systemSaved[sig], &errno) == 0
}

// sighub_system_restore gives sig the action back that
// sighub_system_ignore took away. The caller holds sighub.mu.
func sighub_system_restore(sig int) {
	if sighub.systemIgnored[sig] {
		var errno int
		sigaction(sig, &sighub.systemSaved[sig], nil, &errno)
		sighub.systemIgnored[sig] = false
	}
}

// sighub_hold_chld keeps the SIGCHLD of the process from the runs, as system
// blocks it for the thread that calls it, until the function that it returns
// is called: that delivers one that came meanwhile, unless the process has no
// child left (system_drops_SIGCHLD).
func sighub_hold_chld() (release func()) {
	sighub.mu.Lock()
	sighub.chldHold++
	sighub.mu.Unlock()
	return func() {
		childless := waitid(waitid_P_ALL, 0, unix.WEXITED|unix.WNOHANG|unix.WNOWAIT) == int(unix.ECHILD)
		sighub.mu.Lock()
		sighub.chldHold--
		held := sighub.chldHeld && sighub.chldHold == 0
		if held {
			sighub.chldHeld = false
		}
		sighub.mu.Unlock()
		if held && !childless {
			sig := int(unix.SIGCHLD)
			sighub_deliver(sig, nil, false, siginfo_t{si_signo: sig, si_code: SI_USER})
		}
	}
}

// sighub_setraw gives sig the action handler (SIG_DFL or SIG_IGN) through
// sigaction, keeping the runtime's action that it replaces. The caller
// holds sighub.mu.
func sighub_setraw(sig int, handler PyOS_sighandler_t) {
	if sighub.raw[sig] && sighub.rawHandler[sig] == handler {
		return
	}
	var old sigaction_t
	var errno int
	if sigaction(sig, nil, &old, &errno) < 0 {
		return
	}
	if !sighub.raw[sig] {
		h := sigaction_handler(&old)
		sighub.savedOK[sig] = h != uintptr(SIG_DFL) && h != uintptr(SIG_IGN)
		sighub.saved[sig] = old
	}
	act := sigaction_make(uintptr(handler))
	if sigaction(sig, &act, nil, &errno) < 0 {
		return
	}
	sighub.raw[sig] = true
	sighub.rawHandler[sig] = handler
	sighub.ignored[sig] = false
}

// sighub_unraw gives sig back the runtime's action that sighub_setraw
// replaced, before os/signal changes it. The caller holds sighub.mu.
func sighub_unraw(sig int) {
	if !sighub.raw[sig] {
		return
	}
	if sighub.savedOK[sig] {
		var errno int
		sigaction(sig, &sighub.saved[sig], nil, &errno)
	}
	sighub.raw[sig] = false
	sighub.savedOK[sig] = false
}

// sighub_giveback ends an action of sighub_setraw for good, unless os/signal
// has replaced it meanwhile. The caller holds sighub.mu.
func sighub_giveback(sig int) {
	if !sighub.raw[sig] {
		return
	}
	var now sigaction_t
	var errno int
	if sigaction(sig, nil, &now, &errno) == 0 && sigaction_handler(&now) == uintptr(sighub.rawHandler[sig]) {
		sigaction(sig, &sighub.saved[sig], nil, &errno)
	}
	sighub.raw[sig] = false
	sighub.savedOK[sig] = false
}

// sighub_watch hands the signals that os/signal catches on c to the hub.
func sighub_watch(sig int, c chan os.Signal) {
	for range c {
		sighub_caught_one(sig)
	}
}

// sighub_caught_one delivers a signal that the process got. A mistake there that
// belongs to no run does not end the goroutine that watches the signal.
func sighub_caught_one(sig int) {
	run_guard_shared(func() {
		sighub_deliver(sig, nil, false, siginfo_t{si_signo: sig, si_code: SI_USER})
	}, no_run)
}

// sighub_deliver gives a signal its action: C's signal_handler, and what
// the kernel does when it delivers a signal. A signal from os/signal
// (directed false) reaches the runs of the hub; one that a run sends
// itself (directed) reaches that run, target (nil: none), in the thread of
// info.ts (nil: the main thread). A run that keeps it pending gets it so;
// for the others, the hub trips the runs that have a Python handler when its
// action is a handler, and takes the default action when its action is
// SIG_DFL.
func sighub_deliver(sig int, target *_signals_runtime_state, directed bool, info siginfo_t) {
	switch action, fn := sighub_act(sig, target, directed, &info); action {
	case sig_action_go:
		if !directed {
			// Deferred, as the waits for the signal end with it.
			defer func() {
				sighub.mu.Lock()
				defer sighub.mu.Unlock()
				sighub.running[sig]--
				sighub_received(sig)
			}()
		}
		if fn != nil {
			fn(sig, info)
		}
	case sig_action_default:
		sig_default_action(sig)
	}
}

// What is left to do for a signal without sighub.mu.
const (
	sig_action_done    = iota // nothing
	sig_action_go             // the call of the Go function
	sig_action_default        // the default action
)

// sighub_act is the part of sighub_deliver that holds sighub.mu. It returns what
// is left to do and the Go function to call, with *info changed to that of the
// sender.
func sighub_act(sig int, target *_signals_runtime_state, directed bool, info *siginfo_t) (int, func(int, siginfo_t)) {
	var runs guardedRuns // a mistake with the state of one run is that run's
	defer runs.end()
	sighub.mu.Lock()
	defer sighub.mu.Unlock()
	if directed && sighub.systemIgnored[sig] {
		// posix_system waits: raise finds the process ignoring sig.
		return sig_action_done, nil
	}
	if !directed && sig == int(unix.SIGCHLD) && sighub.chldHold > 0 {
		sighub_received(sig)
		sighub.chldHeld = true
		return sig_action_done, nil
	}
	var states []*_signals_runtime_state
	disp, set := sighub_c_disp_now(sig), sighub.set[sig]
	// A Go function runs before the signal counts as received (_PyOS_Kill
	// waits for it), so that what it does is done when os.kill returns, as
	// the handler of a C program is.
	chandler := set && disp == sig_chandler
	if directed {
		if target != nil {
			states = []*_signals_runtime_state{target}
		}
	} else {
		if !chandler {
			sighub_received(sig)
		}
		if sender := sighub.sender[sig]; sender != nil {
			*info = *sender
			sighub.sender[sig] = nil
		}
		states = sighub_states()
	}
	var acting []sighub_acting
	for _, state := range states {
		runs.do(state.interp, func() {
			// The system discards a signal that is held, or keeps it pending;
			// Go's preemption signals are not kept (see the top of the file).
			kept := !sig_discarded_when_blocked(sig, disp) &&
				(directed || sig != int(unix.SIGURG))
			if directed {
				to := state.threads.main
				if info.ts != nil {
					to = PyThread_get_thread_ident(info.ts)
				}
				if t := state.threads.peek(to); t.holds(sig) {
					if kept {
						t.pend.add(sig, *info)
						state.fire_event()
					}
					return
				}
				main := info.ts == nil || info.ts.interp == nil || _Py_ThreadCanHandleSignals(info.ts, info.ts.interp)
				acting = append(acting, sighub_acting{state, main, info.ts})
				return
			}
			to, waiter := state.threads.receiver(sig)
			if to == sig_to_none {
				if kept {
					state.hold(sig, waiter, *info)
					state.fire_event()
				}
				return
			}
			acting = append(acting, sighub_acting{state, to == sig_to_main, nil})
		})
	}
	if len(states) > 0 && len(acting) == 0 {
		if chandler && !directed {
			sighub_received(sig)
		}
		return sig_action_done, nil
	}
	if chandler {
		if !directed {
			sighub.running[sig]++
		}
		return sig_action_go, sighub.chandler[sig]
	}
	handled := set && disp == signal_handler
	if !directed && sighub.forHandler[sig] {
		// os/signal caught it for a Python handler.
		handled = true
	}
	if handled {
		for _, a := range acting {
			runs.do(a.state.interp, func() {
				if directed || a.state.has_python_handler(sig) {
					signal_handler_trip(a.state, sig, a.main, a.to)
				}
			})
		}
		return sig_action_done, nil
	}
	if disp == SIG_IGN || !directed && sig == int(unix.SIGPROF) {
		// The runtime took a SIGPROF that no run handles any more.
		return sig_action_done, nil
	}
	return sig_action_default, nil
}

// sighub_acting is a run in which a signal takes its action, and whether
// the thread that takes it is the one that handles signals.
type sighub_acting struct {
	state *_signals_runtime_state
	main  bool
	to    *ThreadState // the thread that the signal was sent to, or nil
}

// sighub_received counts a signal that os/signal handed to the hub and
// wakes the waits for it (_PyOS_Kill). The caller holds sighub.mu.
func sighub_received(sig int) {
	sighub.received[sig]++
	if sig == int(unix.SIGALRM) {
		sighub.alarm.had = time.Now()
	}
	if sighub.receivedEvent != nil {
		close(sighub.receivedEvent)
		sighub.receivedEvent = nil
	}
}

// has_python_handler reports whether the run of state has a Python
// handler of sig: a callable, rather than NULL, None, SIG_IGN or SIG_DFL.
func (state *_signals_runtime_state) has_python_handler(sig int) bool {
	fn := get_handler(state, sig)
	return !fn.IsNULL() && !Is(fn, Py_None) &&
		!compare_handler(fn, state.ignore_handler) &&
		!compare_handler(fn, state.default_handler)
}

// sig_default_action takes the default action of sig, as the kernel does
// for a signal whose action is SIG_DFL: it terminates the process by the
// signal (giving it SIG_DFL and sending it again, as Go's dieFromSignal
// does), stops it, or does nothing.
func sig_default_action(sig int) {
	switch sig_default_kind(sig) {
	case sig_default_ignore:
		return
	case sig_default_stop:
		unix.Kill(unix.Getpid(), unix.SIGSTOP)
		return
	}
	with_lock(&sighub.mu, func() {
		if c := sighub.chans[sig]; c != nil {
			signal.Stop(c)
			close(c)
			sighub.chans[sig] = nil
		}
		act := sigaction_make(uintptr(SIG_DFL))
		var errno int
		sigaction(sig, &act, nil, &errno)
	})
	// The program may have inherited sig blocked, which then every thread
	// blocks but that of os/signal: this one takes it.
	runtime.LockOSThread()
	var old exec_thread_sigset
	exec_thread_setmask(0, &old)
	unix.Kill(unix.Getpid(), syscall.Signal(sig))
	// That should have killed us; a signal that the process cannot die by
	// (SIGKILL goes through, SIGSTOP has its own case) ends it as Go's
	// dieFromSignal does.
	time.Sleep(time.Second)
	os.Exit(2)
}

// signal_handler_trip trips sig for the run of state: C's signal_handler.
// orochi: main says that the thread that takes the signal is the one that
// handles signals, the main thread. It interrupts its blocking call, as
// EINTR does in C (signalmodule_eintr.go): it counts a trip of the run
// (and one of eintrs when its action has no SA_RESTART), closes the run's
// event and writes to the interrupt fd. In C, a signal that another thread
// takes interrupts the call of that thread: orochi interrupts the
// time.sleep of the thread that the signal was sent to, to (nil: it was
// sent to the process), which watches the count of the thread (sigIntrs),
// and no other call (signalmodule_eintr.go). PyErr_SetInterruptEx calls
// trip_signal alone, which interrupts nothing. The caller holds sighub.mu.
func signal_handler_trip(state *_signals_runtime_state, sig_num int, main bool, to *ThreadState) {
	// orochi: errno is the thread state's, which a goroutine of the hub
	// does not touch.
	var ends int32
	restart := sighub.restart[sig_num]
	switch {
	case main && restart:
		ends = sigEndsWait
	case main:
		ends = sigEndsWait | sigEndsRestartable
	}
	trip_signal(state, sig_num, ends)
	if main {
		if !restart {
			state.eintrs.Add(1)
		}
		state.trips.Add(1)
		state.fire_event()
		state.intr_write()
	} else if to != nil {
		to.sigIntrs.Add(1)
		state.fire_event()
	}
}

// sighub_setrestart sets (flag true) or clears the SA_RESTART flag of the
// action of sig, as signal.siginterrupt does: a call that C restarts under
// SA_RESTART (read, write, the socket calls, waitpid) is not interrupted
// by the signal while it is set (signalmodule_eintr.go), and the calls
// that C never restarts are. Setting the action (sighub_setaction) sets
// the flag of the new action.
func sighub_setrestart(sig int, flag bool) {
	sighub.mu.Lock()
	defer sighub.mu.Unlock()
	sighub.restart[sig] = flag
}

// sighub_intr_begin gives intr_signal, the signal that interrupts the
// system calls that block (intr_call), the handler that does nothing,
// without SA_RESTART, until as many calls of sighub_intr_end. It reports
// whether it could. The rest of the action is that of Go's handler of
// SIGURG: SA_ONSTACK, as the runtime needs of every handler, and linux's
// sa_restorer.
func sighub_intr_begin() bool {
	sighub.mu.Lock()
	defer sighub.mu.Unlock()
	if sighub.intrCount == 0 {
		var act sigaction_t
		var errno int
		if sigaction(int(unix.SIGURG), nil, &act, &errno) < 0 {
			return false
		}
		act.sa_handler = signal_intr_handler_addr
		sigaction_restart(&act, false)
		if sigaction(intr_signal, &act, &sighub.intrSaved, &errno) < 0 {
			return false
		}
	}
	sighub.intrCount++
	return true
}

// sighub_intr_end ends what sighub_intr_begin began.
func sighub_intr_end() {
	sighub.mu.Lock()
	defer sighub.mu.Unlock()
	if sighub.intrCount--; sighub.intrCount == 0 {
		var errno int
		sigaction(intr_signal, &sighub.intrSaved, nil, &errno)
	}
}

// PySignal_InterruptsCalls reports whether intr_signal has the handler of
// sighub_intr_begin now (orochi's: the tests of the public package ask).
func PySignal_InterruptsCalls() bool {
	sighub.mu.Lock()
	defer sighub.mu.Unlock()
	return sighub.intrCount != 0
}

/* --- the run's event ---------------------------------------------------- */

// signal_event returns the event of the run of state: a channel that is
// closed when the hub trips a signal for the run or keeps one pending.
func (state *_signals_runtime_state) signal_event() <-chan struct{} {
	// A wait that takes the event as fire_event closes it wakes at once,
	// as it must: the event is read without the mutex.
	if p := state.event.Load(); p != nil {
		return *p
	}
	state.eventMu.Lock()
	defer state.eventMu.Unlock()
	if p := state.event.Load(); p != nil {
		return *p
	}
	ch := make(chan struct{})
	state.event.Store(&ch)
	return ch
}

// fire_event closes the event of the run of state.
func (state *_signals_runtime_state) fire_event() {
	state.eventMu.Lock()
	defer state.eventMu.Unlock()
	if p := state.event.Swap(nil); p != nil {
		close(*p)
	}
}

// _PyOS_SignalEvent returns a channel that is closed when the hub trips a
// signal for the run of ts, or nil when ts belongs to no run. orochi:
// CPython's _PyOS_SigintEvent (Windows), for every signal: a wait that a
// signal must interrupt takes the channel, then checks the signals
// (PyErr_CheckSignals), then waits on the channel too, as pysleep waits on
// the event in CPython's Windows branch.
func _PyOS_SignalEvent(ts *ThreadState) <-chan struct{} {
	state := sighub_state(ts.interp)
	if state == nil {
		return nil
	}
	return state.signal_event()
}

// signal_wait waits, with the GIL released, until the hub trips a signal
// for the run of state or keeps one pending, until the cancellation of the
// Run closes cev, or until deadline (when it is not zero). It returns false
// at the deadline.
func signal_wait(ts *ThreadState, ch, cev <-chan struct{}, deadline time.Time) bool {
	var timer <-chan time.Time
	if !deadline.IsZero() {
		d := time.Until(deadline)
		if d <= 0 {
			return false
		}
		t := time.NewTimer(d)
		defer t.Stop()
		timer = t.C
	}
	_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
	defer PyEval_RestoreThread(_save)
	select {
	case <-ch:
		return true
	case <-cev:
		return true
	case <-run_end_event(ts): // the thread ends now
		return true
	case <-timer:
		return false
	}
}

/* --- the C library's functions, for the run ---------------------------- */

// pause waits until a signal's Python handler is tripped for the run of
// ts: C's pause, which returns when a handler has run. It returns too when
// the cancellation of the Run interrupts the wait e. The caller has
// released the GIL.
func pause(ts *ThreadState, state *_signals_runtime_state, e eintr) {
	var n uint64
	if state != nil {
		n = state.trips.Load()
	}
	for {
		var ch <-chan struct{}
		if state != nil {
			ch = state.signal_event()
			if state.trips.Load() != n {
				return
			}
		}
		cev := e.cancel_event()
		if e.cancelled() {
			return
		}
		if e.finalize(ts) { // the finalizers of an idle run
			continue
		}
		select {
		case <-ch:
		case <-cev:
		case <-run_end_event(ts): // the thread ends when it wants the GIL
			return
		}
	}
}

// siginfo_self is the information of a signal sig that this process
// sends itself with kill, raise or pthread_kill, from the thread of ts (nil
// if none).
func siginfo_self(sig int, ts *ThreadState) siginfo_t {
	pid, uid := unix.Getpid(), uint32(unix.Getuid())
	return siginfo_t{
		si_signo: sig,
		si_code:  SI_USER,
		si_pid:   pid,
		si_uid:   uid,
		si_band:  si_band_kill(pid, uid),
		ts:       ts,
	}
}

// raise is the C library's raise for the run of ts: it returns 0, or -1
// with ts.errno set. The signal takes its action before raise returns.
func raise(ts *ThreadState, sig int) int {
	if !raise_valid(sig) {
		ts.errno = int(unix.EINVAL)
		return -1
	}
	if sig == 0 {
		return 0
	}
	sighub_deliver(sig, sighub_state(ts.interp), true, siginfo_self(sig, ts))
	return 0
}

// pthread_kill is the C library's pthread_kill for the threads of the run
// of ts: it returns 0 or an errno value.
func pthread_kill(ts *ThreadState, thread_id uint64, sig int) int {
	if !raise_valid(sig) {
		return int(unix.EINVAL)
	}
	found := false
	interp := ts.interp
	var target *ThreadState
	with_head_lock(interp, func() {
		for t := interp.threads.head; t != nil; t = t.next {
			if PyThread_get_thread_ident_ex(t) == thread_id {
				found = true
				target = t
				break
			}
		}
	})
	if !found {
		return int(unix.ESRCH)
	}
	if sig == 0 {
		return 0
	}
	sighub_deliver(sig, sighub_state(interp), true, siginfo_self(sig, target))
	return 0
}

// sighub_program_mask returns the mask with which a program starts that the
// thread of ts starts: the signals that the thread blocks. The main thread
// of the command has taken over the mask that the process inherited
// (sighub_inherit); in a program that embeds orochi, the signals that the
// system's thread of the caller blocks are blocked too. The caller holds
// sighub.mu.
func sighub_program_mask(ts *ThreadState) sigset_t {
	var mask sigset_t
	if !sighub.command {
		mask = exec_thread_getmask()
	}
	if state := sighub_state(ts.interp); state != nil {
		mask |= state.thread_mask(ts)
	}
	return mask
}

// sigtimedwait waits, with the GIL released, until a signal of set is
// pending for the thread of ts, takes it and returns its number with *si
// filled: C's sigtimedwait, sigwaitinfo (timeout negative) and sigwait
// (eintr false). It returns -1 with ts.errno set to EAGAIN at the end of
// timeout, or to EINTR when the hub tripped a signal for the run first
// (when eintr is true) or the cancellation of the Run interrupts the wait.
func sigtimedwait(ts *ThreadState, set sigset_t, si *siginfo_t, timeout time.Duration, eintr bool) int {
	e := eintr_start(ts)
	state := sighub_state(ts.interp)
	var deadline time.Time
	if timeout >= 0 {
		deadline = time.Now().Add(timeout)
	}
	for state == nil {
		cev := e.cancel_event()
		if e.cancelled() {
			ts.errno = int(unix.EINTR)
			return -1
		}
		if !signal_wait(ts, nil, cev, deadline) {
			ts.errno = int(unix.EAGAIN)
			return -1
		}
	}
	n := state.trips.Load()
	ident := PyThread_get_thread_ident(ts)
	defer func() {
		with_lock(&sighub.mu, func() {
			state.threads.get(ident).waiting = 0
			state.threads.tidy(ident)
			sighub_apply_set(set)
		})
		// One that came at the end of the wait, and that the thread does
		// not block.
		sighub_unhold(ts, state)
	}()
	for first := true; ; first = false {
		var sig int
		var ch <-chan struct{}
		with_lock(&sighub.mu, func() {
			if first {
				state.threads.get(ident).waiting = set
				sighub_apply_set(set)
			}
			var info siginfo_t
			if sig, info = state.sigwait_take(ts, set, first); sig != 0 {
				*si = info
				return
			}
			ch = state.signal_event()
		})
		if sig != 0 {
			return sig
		}
		cev := e.cancel_event()
		if eintr && state.trips.Load() != n || e.cancelled() {
			ts.errno = int(unix.EINTR)
			return -1
		}
		if !signal_wait(ts, ch, cev, deadline) {
			ts.errno = int(unix.EAGAIN)
			return -1
		}
	}
}

// sighub_raise gives sig to the run of interp as raise does for the
// thread that ts runs (ts may be nil): its action runs before sighub_raise
// returns.
func sighub_raise(interp *Interpreter, sig int, ts *ThreadState) {
	sighub_deliver(sig, sighub_state(interp), true, siginfo_self(sig, ts))
}

// _PyOS_Kill is kill(pid, sig) for os.kill and os.killpg. orochi: when
// it sends this process a signal that the hub catches, it returns once
// the hub has had it (see the top of the file).
func _PyOS_Kill(pid int, sig int) error {
	return sighub_kill(sig, pid == unix.Getpid() || pid == 0 || pid == -unix.Getpgrp(), func() error {
		return unix.Kill(pid, unix.Signal(int32(sig)))
	})
}

// sighub_kill sends sig with send (kill, pidfd_send_signal), and self says
// that it sends it to this process among others. A signal that the hub
// catches and that the process sends itself counts as received before
// sighub_kill returns, as C's kill delivers it before returning; a fault
// signal goes to the Go function that took its action.
//
// The first signal that comes while sighub_kill waits counts as sent by this
// process. When another process sends the same signal at that moment, the two
// may come in either order, so only their order can be wrong then.
func sighub_kill(sig int, self bool, send func() error) error {
	self = self && sig > 0 && sig < Py_NSIG
	wait := false
	var n uint64
	if self {
		sighub.mu.Lock()
		wait = sighub_caught(sig)
		sighub.mu.Unlock()
	}
	if self && !sighub_notifiable(sig) {
		// A fault signal that this process sends itself: Go's runtime
		// keeps its handler and no Go code can catch the signal, so the hub
		// gives it to the Go function that took its action (the handlers
		// of faulthandler), as the kernel gives it to a handler, before
		// kill returns.
		sighub.mu.Lock()
		chandler := sighub.set[sig] && sighub.disp[sig] == sig_chandler
		sighub.mu.Unlock()
		if chandler {
			sighub_deliver(sig, nil, true, siginfo_self(sig, nil))
			return nil
		}
	}
	if !wait {
		return send()
	}
	sighub.killMu[sig].Lock()
	defer sighub.killMu[sig].Unlock()
	info := siginfo_self(sig, nil)
	sighub.mu.Lock()
	n = sighub.received[sig]
	sighub.sender[sig] = &info
	sighub.mu.Unlock()
	defer func() {
		sighub.mu.Lock()
		sighub.sender[sig] = nil
		sighub.mu.Unlock()
	}()
	if err := send(); err != nil {
		return err
	}
	// The signal comes, however busy the machine is, unless another thread
	// changes its action meanwhile.
	sighub_wait(sig, n, 30*time.Second)
	return nil
}

// sighub_caught reports whether the hub catches sig. The caller holds
// sighub.mu.
func sighub_caught(sig int) bool {
	return sighub.chans[sig] != nil && !sighub.systemIgnored[sig] ||
		sig == int(unix.SIGPROF) && sighub.unwatchProf != nil
}

// sighub_wait waits until the hub has received sig, which it had received n
// times, for at most limit, or until it no longer catches sig and no Go
// function runs for it.
func sighub_wait(sig int, n uint64, limit time.Duration) {
	timer := time.NewTimer(limit)
	defer timer.Stop()
	for {
		sighub.mu.Lock()
		if sighub.received[sig] != n || !sighub_caught(sig) && sighub.running[sig] == 0 {
			sighub.mu.Unlock()
			return
		}
		if sighub.receivedEvent == nil {
			sighub.receivedEvent = make(chan struct{})
		}
		ch := sighub.receivedEvent
		sighub.mu.Unlock()
		select {
		case <-ch:
		case <-timer.C:
			return
		}
	}
}

// sighub_alarm is the timer of SIGALRM (setitimer with ITIMER_REAL, alarm)
// as orochi set it last, when that was, and when the hub last received the
// signal. sighub.mu guards it.
type sighub_alarm struct {
	timer itimerval
	set   time.Time
	had   time.Time
}

// late reports whether the timer has sent a signal that the hub has not
// received yet, by left, what the timer had left in a call at the time now.
func (a *sighub_alarm) late(now time.Time, left *itimerval) bool {
	duration := func(tv timeval) time.Duration {
		return time.Duration(tv.tv_sec)*time.Second + time.Duration(tv.tv_usec)*time.Microsecond
	}
	value, interval := duration(a.timer.it_value), duration(a.timer.it_interval)
	// The latest time at which it sent one: the first, or one interval
	// before the next.
	sent := a.set.Add(value)
	if value == 0 || now.Before(sent) || interval == 0 && duration(left.it_value) != 0 {
		return false
	}
	if last := now.Add(duration(left.it_value) - interval); interval != 0 && last.After(sent) {
		sent = last
	}
	return a.had.Before(sent)
}

// sighub_set_alarm makes the call set, which sets the timer of SIGALRM to
// timer, stores what it had left in left and returns 0 when it did. In C a
// signal that the timer sent before the call has run its handler when the
// call returns, so that a program that stops the timer may give SIGALRM its
// default action next. Go's runtime can take some milliseconds to hand the
// hub the signal: when one is on its way, sighub_set_alarm waits for it.
func sighub_set_alarm(ts *ThreadState, timer itimerval, left *itimerval, set func() int) int {
	const sig = int(unix.SIGALRM)
	now := time.Now()
	if r := set(); r != 0 {
		return r
	}
	sighub.mu.Lock()
	wait := sighub_caught(sig) && sighub.alarm.late(now, left)
	n := sighub.received[sig]
	sighub.alarm.timer, sighub.alarm.set = timer, now
	sighub.mu.Unlock()
	if wait {
		save := PyEval_SaveThread(ts)
		sighub_wait(sig, n, 200*time.Millisecond)
		PyEval_RestoreThread(save)
	}
	return 0
}
