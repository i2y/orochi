//go:build linux

// The linux parts of Modules/signalmodule.c of CPython 3.14.6 (see
// signalmodule.go): the constants of <signal.h> and <sys/time.h> of glibc,
// the system calls the module makes, and the descriptions of strsignal.
//
// orochi: how this differs from CPython:
//   - There is no C library: sigaction is the system call rt_sigaction,
//     with glibc's checks (the signals 32 and 33, which glibc keeps for its
//     threads, are refused with EINVAL, as are numbers out of range);
//     setitimer and getitimer are the system calls; alarm is glibc's alarm
//     over setitimer (sysdeps/unix/alarm.c), whose result is the system
//     call's; strsignal is glibc's, with its descriptions
//     (__sigdescr_np, in English) and its texts for the real-time signals
//     and the others.
//   - sigwaitinfo and sigtimedwait wait in the emulation of the hub
//     (signalmodule_unix.go): the signal information they return has
//     si_errno, si_status and si_band of zero for a signal that the run
//     sent itself (raise_signal, pthread_kill) and si_pid and si_uid of the
//     run's process; os/signal does not say who sent the others, whose
//     si_code is SI_USER and si_pid and si_uid 0.

package vm

import (
	"strconv"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Py_NSIG is NSIG of glibc's <signal.h>: the number of signals, plus one.
const Py_NSIG = 65

// The constants of glibc's <bits/sigaction.h>, <bits/signum-generic.h> and
// <bits/siginfo-consts.h>.
const (
	SIG_BLOCK   = 0
	SIG_UNBLOCK = 1
	SIG_SETMASK = 2

	SA_ONSTACK  = 0x08000000
	SA_RESTART  = 0x10000000
	SA_RESTORER = 0x04000000

	// SIGRTMIN and SIGRTMAX are glibc's (__libc_current_sigrtmin and
	// __libc_current_sigrtmax): it keeps 32 and 33 for itself.
	SIGRTMIN = 34
	SIGRTMAX = 64

	SI_USER  = 0
	SI_TKILL = -6

	// <sys/time.h>
	ITIMER_REAL    = unix.ITIMER_REAL
	ITIMER_VIRTUAL = unix.ITIMER_VIRTUAL
	ITIMER_PROF    = unix.ITIMER_PROF
)

// signal_constants are the signals that signal_add_constants adds, in its
// order: the macros that glibc's <signal.h> defines.
var signal_constants = []struct {
	name  string
	value int
}{
	{"SIGHUP", int(unix.SIGHUP)},
	{"SIGINT", int(unix.SIGINT)},
	{"SIGQUIT", int(unix.SIGQUIT)},
	{"SIGILL", int(unix.SIGILL)},
	{"SIGTRAP", int(unix.SIGTRAP)},
	{"SIGIOT", int(unix.SIGIOT)},
	{"SIGABRT", int(unix.SIGABRT)},
	{"SIGFPE", int(unix.SIGFPE)},
	{"SIGKILL", int(unix.SIGKILL)},
	{"SIGBUS", int(unix.SIGBUS)},
	{"SIGSEGV", int(unix.SIGSEGV)},
	{"SIGSYS", int(unix.SIGSYS)},
	{"SIGPIPE", int(unix.SIGPIPE)},
	{"SIGALRM", int(unix.SIGALRM)},
	{"SIGTERM", int(unix.SIGTERM)},
	{"SIGUSR1", int(unix.SIGUSR1)},
	{"SIGUSR2", int(unix.SIGUSR2)},
	{"SIGCLD", int(unix.SIGCLD)},
	{"SIGCHLD", int(unix.SIGCHLD)},
	{"SIGPWR", int(unix.SIGPWR)},
	{"SIGIO", int(unix.SIGIO)},
	{"SIGURG", int(unix.SIGURG)},
	{"SIGWINCH", int(unix.SIGWINCH)},
	{"SIGPOLL", int(unix.SIGPOLL)},
	{"SIGSTOP", int(unix.SIGSTOP)},
	{"SIGTSTP", int(unix.SIGTSTP)},
	{"SIGCONT", int(unix.SIGCONT)},
	{"SIGTTIN", int(unix.SIGTTIN)},
	{"SIGTTOU", int(unix.SIGTTOU)},
	{"SIGVTALRM", int(unix.SIGVTALRM)},
	{"SIGPROF", int(unix.SIGPROF)},
	{"SIGXCPU", int(unix.SIGXCPU)},
	{"SIGXFSZ", int(unix.SIGXFSZ)},
	{"SIGRTMIN", SIGRTMIN},
	{"SIGRTMAX", SIGRTMAX},
	{"SIGSTKFLT", int(unix.SIGSTKFLT)},
}

// HAVE_SIGWAITINFO and HAVE_SIGTIMEDWAIT: glibc has both.
const HAVE_SIGWAITINFO = true

// sigaction_t is the kernel's struct sigaction (the system call's, which
// glibc's struct kernel_sigaction mirrors).
type sigaction_t struct {
	sa_handler  uintptr
	sa_flags    uint64
	sa_restorer uintptr
	sa_mask     uint64
}

// is_internal_signal reports whether glibc keeps sig for itself
// (__is_internal_signal: SIGCANCEL and SIGSETXID).
func is_internal_signal(sig int) bool {
	return sig == 32 || sig == 33
}

// sigaction is glibc's sigaction: it returns 0, or -1 with *errno set.
func sigaction(sig int, act, oact *sigaction_t, errno *int) int {
	if sig <= 0 || sig >= Py_NSIG || is_internal_signal(sig) {
		*errno = int(unix.EINVAL)
		return -1
	}
	_, _, e := unix.RawSyscall6(unix.SYS_RT_SIGACTION, uintptr(sig),
		uintptr(unsafe.Pointer(act)), uintptr(unsafe.Pointer(oact)), 8, 0, 0)
	if e != 0 {
		*errno = int(e)
		return -1
	}
	return 0
}

// sigaction_handler returns the handler of act.
func sigaction_handler(act *sigaction_t) uintptr { return act.sa_handler }

// sigaction_make returns the action of PyOS_setsig: handler, an empty mask
// and SA_ONSTACK.
func sigaction_make(handler uintptr) sigaction_t {
	return sigaction_t{sa_handler: handler, sa_flags: SA_ONSTACK}
}

// sigaction_restart sets (flag true) or clears SA_RESTART in act.
func sigaction_restart(act *sigaction_t, flag bool) {
	if flag {
		act.sa_flags |= SA_RESTART
	} else {
		act.sa_flags &^= SA_RESTART
	}
}

// sigaddset_valid reports whether glibc's sigaddset accepts sig, which is
// in [1; Py_NSIG - 1].
func sigaddset_valid(sig int) bool { return !is_internal_signal(sig) }

// sigfillset_mask is the set of sigfillset: every signal but the ones
// glibc keeps (__sigfillset clears them).
func sigfillset_mask() sigset_t {
	var mask sigset_t
	for sig := 1; sig < Py_NSIG; sig++ {
		if !is_internal_signal(sig) {
			mask.add(sig)
		}
	}
	return mask
}

// raise_valid reports whether raise and pthread_kill accept sig: glibc's
// pthread_kill refuses its own signals, the kernel the numbers out of
// range.
func raise_valid(sig int) bool {
	return sig >= 0 && sig < Py_NSIG && !is_internal_signal(sig)
}

// sig_default_kind is what the default action of sig does (signal(7)).
func sig_default_kind(sig int) int {
	switch syscall.Signal(sig) {
	case unix.SIGCHLD, unix.SIGURG, unix.SIGWINCH, unix.SIGCONT:
		return sig_default_ignore
	case unix.SIGSTOP, unix.SIGTSTP, unix.SIGTTIN, unix.SIGTTOU:
		return sig_default_stop
	}
	return sig_default_terminate
}

// sighub_notifiable reports whether os/signal can catch sig: Go's
// runtime/sigtab_linux_generic.go gives _SigNotify to every signal but
// these (SIGPROF, which has it, the runtime keeps for its profiler).
func sighub_notifiable(sig int) bool {
	switch syscall.Signal(sig) {
	case unix.SIGILL, unix.SIGTRAP, unix.SIGBUS, unix.SIGFPE, unix.SIGKILL,
		unix.SIGSEGV, unix.SIGSTKFLT, unix.SIGSTOP, unix.SIGPROF, unix.SIGSYS:
		return false
	}
	return sig != 32 && sig != 33 && sig != 34
}

// sighub_runtime_needs reports whether Go's runtime needs its handler of
// sig: the synchronous faults it turns into panics or reports, and the
// profiling signal.
func sighub_runtime_needs(sig int) bool {
	switch syscall.Signal(sig) {
	case unix.SIGILL, unix.SIGTRAP, unix.SIGBUS, unix.SIGFPE, unix.SIGSEGV,
		unix.SIGPROF:
		return true
	}
	return false
}

// alarm is glibc's alarm (sysdeps/unix/alarm.c, which the system call of
// the same name matches): it sets ITIMER_REAL to seconds and returns the
// seconds that were left, rounded to the nearest, never zero when the
// alarm was still set.
func alarm(seconds uint32) uint32 {
	old, err := unix.Setitimer(unix.ITIMER_REAL, unix.Itimerval{
		Value: unix.Timeval{Sec: int64(seconds)},
	})
	if err != nil {
		return 0
	}

	retval := uint32(old.Value.Sec)
	/* Round to the nearest second, but never report zero seconds when
	   the alarm is still set.  */
	if (old.Value.Usec >= 500000 && retval != ^uint32(0)) ||
		(retval == 0 && old.Value.Usec > 0) {
		retval++
	}
	return retval
}

// setitimer is setitimer(2): it returns 0, or -1 with *errno set.
func setitimer(which int, new_ *itimerval, old *itimerval, errno *int) int {
	o, err := unix.Setitimer(unix.ItimerWhich(which), unix.Itimerval{
		Interval: unix.Timeval{Sec: new_.it_interval.tv_sec, Usec: new_.it_interval.tv_usec},
		Value:    unix.Timeval{Sec: new_.it_value.tv_sec, Usec: new_.it_value.tv_usec},
	})
	if err != nil {
		*errno = posix_errno(err)
		return -1
	}
	*old = itimerval{
		it_interval: timeval{o.Interval.Sec, o.Interval.Usec},
		it_value:    timeval{o.Value.Sec, o.Value.Usec},
	}
	return 0
}

// getitimer is getitimer(2): it returns 0, or -1 with *errno set.
func getitimer(which int, old *itimerval, errno *int) int {
	o, err := unix.Getitimer(unix.ItimerWhich(which))
	if err != nil {
		*errno = posix_errno(err)
		return -1
	}
	*old = itimerval{
		it_interval: timeval{o.Interval.Sec, o.Interval.Usec},
		it_value:    timeval{o.Value.Sec, o.Value.Usec},
	}
	return 0
}

// sigdescr is glibc's __sigdescr_np: the descriptions of the signals that
// have one (sysdeps/unix/sysv/linux/siglist-arch.h and signal/siglist.h).
var sigdescr = [...]string{
	1:  "Hangup",
	2:  "Interrupt",
	3:  "Quit",
	4:  "Illegal instruction",
	5:  "Trace/breakpoint trap",
	6:  "Aborted",
	7:  "Bus error",
	8:  "Floating point exception",
	9:  "Killed",
	10: "User defined signal 1",
	11: "Segmentation fault",
	12: "User defined signal 2",
	13: "Broken pipe",
	14: "Alarm clock",
	15: "Terminated",
	16: "Stack fault",
	17: "Child exited",
	18: "Continued",
	19: "Stopped (signal)",
	20: "Stopped",
	21: "Stopped (tty input)",
	22: "Stopped (tty output)",
	23: "Urgent I/O condition",
	24: "CPU time limit exceeded",
	25: "File size limit exceeded",
	26: "Virtual timer expired",
	27: "Profiling timer expired",
	28: "Window changed",
	29: "I/O possible",
	30: "Power failure",
	31: "Bad system call",
}

// strsignal is glibc's strsignal (string/strsignal.c).
func strsignal(signum int) string {
	if signum >= 0 && signum < len(sigdescr) && sigdescr[signum] != "" {
		return sigdescr[signum]
	}
	if signum >= SIGRTMIN && signum <= SIGRTMAX {
		return "Real-time signal " + strconv.Itoa(signum-SIGRTMIN)
	}
	return "Unknown signal " + strconv.Itoa(signum)
}

// pidfd_send_signal is the system call pidfd_send_signal, without
// siginfo: it returns 0, or -1 with *errno set.
func pidfd_send_signal(pidfd, sig, flags int, errno *int) int {
	_, _, e := unix.Syscall6(unix.SYS_PIDFD_SEND_SIGNAL, uintptr(pidfd), uintptr(sig), 0, uintptr(flags), 0, 0)
	if e != 0 {
		*errno = int(e)
		return -1
	}
	return 0
}

// si_code_raise is the si_code of a signal that raise or pthread_kill
// sends (tgkill).
const si_code_raise = SI_TKILL

// signal_pidfd_send_signal_impl sends a signal to a process referred to
// by a pid file descriptor.
func signal_pidfd_send_signal_impl(ts *ThreadState, module Value, pidfd int, signalnum int, siginfo Value, flags int) Value {
	if !Is(siginfo, Py_None) {
		PyErr_SetString(ts, PyExc_TypeError, "siginfo must be None")
		return NULL
	}
	if pidfd_send_signal(pidfd, signalnum, flags, &ts.errno) < 0 {
		PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
		return NULL
	}
	return Py_None
}

const signal_pidfd_send_signal__doc__ = "pidfd_send_signal($module, pidfd, signalnum, siginfo=None, flags=0, /)\n" +
	"--\n" +
	"\n" +
	"Send a signal to a process referred to by a pid file descriptor."

// SIGNAL_PIDFD_SEND_SIGNAL_METHODDEF is pidfd_send_signal, which linux
// has.
var SIGNAL_PIDFD_SEND_SIGNAL_METHODDEF = []PyMethodDef{{MlName: "pidfd_send_signal", MlMeth: methFastcall(signal_pidfd_send_signal), MlFlags: METH_FASTCALL, MlDoc: signal_pidfd_send_signal__doc__}}

func signal_pidfd_send_signal(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	var return_value Value
	var pidfd int
	var signalnum int
	siginfo := Py_None
	flags := 0

	if !_PyArg_CheckPositional(ts, "pidfd_send_signal", nargs, 2, 4) {
		goto exit
	}
	pidfd = PyLong_AsInt(ts, args[0])
	if pidfd == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	signalnum = PyLong_AsInt(ts, args[1])
	if signalnum == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	if nargs < 3 {
		goto skip_optional
	}
	siginfo = args[2]
	if nargs < 4 {
		goto skip_optional
	}
	flags = PyLong_AsInt(ts, args[3])
	if flags == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
skip_optional:
	return_value = signal_pidfd_send_signal_impl(ts, module, pidfd, signalnum, siginfo, flags)

exit:
	return return_value
}

// sig_discarded_when_blocked reports whether the system discards sig when
// it is generated blocked, its action being disp: Linux never does
// (kernel/signal.c: "Blocked signals are never ignored, since the signal
// handler may change by the time it is unblocked").
func sig_discarded_when_blocked(sig int, disp PyOS_sighandler_t) bool {
	return false
}
