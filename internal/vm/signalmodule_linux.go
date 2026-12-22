//go:build linux

// The linux parts of Modules/signalmodule.c of CPython 3.15.3 (see
// signalmodule.go): the constants of <signal.h> and <sys/time.h> of linux,
// the system calls the module makes, and the descriptions of strsignal.
//
// orochi: how this differs from CPython:
//   - There is no C library: sigaction is the system call rt_sigaction,
//     with the checks that the C library of linux makes (the signals 32 and
//     33, which it keeps for its threads, are refused with EINVAL, as are
//     numbers out of range); setitimer and getitimer are the system calls;
//     alarm behaves as the C function (a timer set with setitimer, the
//     seconds left of the old one returned, rounded); strsignal returns
//     what the C library returns, the English descriptions of the signals
//     and its texts for the real-time signals and the others.
//   - sigwaitinfo and sigtimedwait wait in the emulation of the hub
//     (signalmodule_unix.go): the signal information they return for a
//     signal that the run sent itself (raise_signal, pthread_kill) has
//     SI_USER, into which the C library folds the SI_TKILL of tgkill
//     (sigwait_code), the si_pid and si_uid of the run's process, the
//     si_band that linux's siginfo_t keeps in their place (si_band_kill),
//     and si_errno and si_status of zero; os/signal does not say who sent
//     the others, whose si_code is SI_USER and si_pid, si_uid and si_band
//     0.

package vm

import (
	"encoding/binary"
	"math"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Py_NSIG is NSIG of <signal.h>: the number of signals, plus one.
const Py_NSIG = 65

// The constants of linux's signal ABI (sigprocmask, sigaction and siginfo).
const (
	SIG_BLOCK   = 0
	SIG_UNBLOCK = 1
	SIG_SETMASK = 2

	SA_ONSTACK  = 0x08000000
	SA_RESTART  = 0x10000000
	SA_RESTORER = 0x04000000

	// SIGRTMIN and SIGRTMAX are those of the C library, which keeps 32
	// and 33 for itself (the kernel's first real-time signal is 32).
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
// order: the macros that <signal.h> defines on linux.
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

// HAVE_SIGWAITINFO and HAVE_SIGTIMEDWAIT: linux has both.
const HAVE_SIGWAITINFO = true

// sigaction_t is the kernel's struct sigaction (the system call's, not the
// C library's).
type sigaction_t struct {
	sa_handler  uintptr
	sa_flags    uint64
	sa_restorer uintptr
	sa_mask     uint64
}

// is_internal_signal reports whether the C library keeps sig for itself:
// the first two real-time signals, 32 and 33, which its threads use for
// cancellation and for changing the ids of all threads (nptl(7)).
func is_internal_signal(sig int) bool {
	return sig == 32 || sig == 33
}

// sighub_drain delivers to Go's handler the instances of sig that the
// kernel generated for the process before the hub takes that handler
// away, but has not delivered yet: linux queues a signal sent to the
// process (by kill or the timer of setitimer) and wakes one thread to
// take it, preferably the main thread, which Go's runtime may not run for
// a while. The action in effect when a signal is delivered is what
// counts, so a SIG_DFL set meanwhile would end the process by a signal
// that came under a handler; CPython's main thread is the one that sets
// the action, and takes the signal before it can. When a change of the mask
// unblocks a pending signal, that is delivered before the call returns
// (POSIX, pthread_sigmask): here, by blocking sig on this thread and
// unblocking it. The caller holds sighub.mu.
func sighub_drain(sig int) {
	if sig <= 0 || sig > 64 {
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var set, old unix.Sigset_t
	set.Val[0] = 1 << (sig - 1)
	if unix.PthreadSigmask(unix.SIG_BLOCK, &set, &old) != nil {
		return
	}
	unix.PthreadSigmask(unix.SIG_SETMASK, &old, nil)
}

// sigaction behaves as the C function sigaction: it returns 0, or -1 with
// *errno set (EINVAL for a signal out of range or kept by the C library,
// else the error of the system call).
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

// sigaddset_valid reports whether the C function sigaddset accepts sig,
// which is in [1; Py_NSIG - 1]: it does not for the signals it keeps.
func sigaddset_valid(sig int) bool { return !is_internal_signal(sig) }

// sigfillset_mask is the set of sigfillset: every signal but the ones the
// C library keeps.
func sigfillset_mask() sigset_t {
	var mask sigset_t
	for sig := 1; sig < Py_NSIG; sig++ {
		if !is_internal_signal(sig) {
			mask.add(sig)
		}
	}
	return mask
}

// raise_valid reports whether raise and pthread_kill accept sig: they
// refuse the signals that the C library keeps, and the kernel refuses the
// numbers out of range.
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

// sig_runtime_ignores reports whether Go's runtime ignores sig when
// os/signal does not catch it, where the default action of a C program
// ends the process: runtime/sigtab_linux_generic.go gives these _SigNotify
// alone, the real-time signals from 35 on among them.
func sig_runtime_ignores(sig int) bool {
	switch syscall.Signal(sig) {
	case unix.SIGUSR1, unix.SIGUSR2, unix.SIGPIPE, unix.SIGALRM, unix.SIGXCPU,
		unix.SIGXFSZ, unix.SIGVTALRM, unix.SIGIO, unix.SIGPWR:
		return true
	}
	return sig >= 35 && sig < Py_NSIG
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

// alarm is alarm(2), with the timer of setitimer(2), which it shares: not
// every architecture has a system call alarm. The seconds left of the timer
// before are rounded to the nearest, but for less than one second, which is
// 1 as 0 says that there was none (observed).
func alarm(seconds uint32) uint32 {
	old, err := unix.Setitimer(unix.ITIMER_REAL, unix.Itimerval{Value: unix.Timeval{Sec: int64(seconds)}})
	if err != nil {
		return 0
	}
	left := uint32(old.Value.Sec)
	if old.Value.Usec >= 500000 || left == 0 && old.Value.Usec > 0 {
		left++
	}
	return left
}

// sigdescr returns the description of a signal that has one ("" for the
// others). The strings are those that the C library of linux returns from
// strsignal, which Python exposes in signal.strsignal; they must not be
// changed.
func sigdescr(sig int) string {
	switch syscall.Signal(sig) {
	case unix.SIGHUP:
		return "Hangup"
	case unix.SIGINT:
		return "Interrupt"
	case unix.SIGQUIT:
		return "Quit"
	case unix.SIGILL:
		return "Illegal instruction"
	case unix.SIGTRAP:
		return "Trace/breakpoint trap"
	case unix.SIGABRT:
		return "Aborted"
	case unix.SIGBUS:
		return "Bus error"
	case unix.SIGFPE:
		return "Floating point exception"
	case unix.SIGKILL:
		return "Killed"
	case unix.SIGUSR1:
		return "User defined signal 1"
	case unix.SIGSEGV:
		return "Segmentation fault"
	case unix.SIGUSR2:
		return "User defined signal 2"
	case unix.SIGPIPE:
		return "Broken pipe"
	case unix.SIGALRM:
		return "Alarm clock"
	case unix.SIGTERM:
		return "Terminated"
	case unix.SIGSTKFLT:
		return "Stack fault"
	case unix.SIGCHLD:
		return "Child exited"
	case unix.SIGCONT:
		return "Continued"
	case unix.SIGSTOP:
		return "Stopped (signal)"
	case unix.SIGTSTP:
		return "Stopped"
	case unix.SIGTTIN:
		return "Stopped (tty input)"
	case unix.SIGTTOU:
		return "Stopped (tty output)"
	case unix.SIGURG:
		return "Urgent I/O condition"
	case unix.SIGXCPU:
		return "CPU time limit exceeded"
	case unix.SIGXFSZ:
		return "File size limit exceeded"
	case unix.SIGVTALRM:
		return "Virtual timer expired"
	case unix.SIGPROF:
		return "Profiling timer expired"
	case unix.SIGWINCH:
		return "Window changed"
	case unix.SIGIO:
		return "I/O possible"
	case unix.SIGPWR:
		return "Power failure"
	case unix.SIGSYS:
		return "Bad system call"
	}
	return ""
}

// strsignal behaves as the C function strsignal: the description of the
// signal, "Real-time signal N" for the real-time signals (N counted from
// SIGRTMIN), and "Unknown signal N" for anything else.
func strsignal(signum int) string {
	if d := sigdescr(signum); d != "" {
		return d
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

// sigwait_code is the si_code that the C library's sigtimedwait and
// sigwaitinfo return for a signal of code: glibc folds SI_TKILL, the code
// of the signals that raise sends with tgkill, into SI_USER
// (sysdeps/unix/sysv/linux/sigtimedwait.c).
func sigwait_code(code int) int {
	if code == SI_TKILL {
		return SI_USER
	}
	return code
}

// si_band_kill is the si_band that fill_siginfo reads from the information
// of a signal that kill, tkill or tgkill sent from the process pid of the
// user uid: linux's siginfo_t keeps si_band (a long) in the union where
// those signals keep si_pid and si_uid (two ints), so si_band is their
// bytes.
func si_band_kill(pid int, uid uint32) int64 {
	var b [8]byte
	binary.NativeEndian.PutUint32(b[0:], uint32(int32(pid)))
	binary.NativeEndian.PutUint32(b[4:], uid)
	return int64(binary.NativeEndian.Uint64(b[:]))
}

// signal_pidfd_send_signal_impl sends a signal to a process referred to
// by a pid file descriptor.
func signal_pidfd_send_signal_impl(ts *ThreadState, module Value, pidfd int, signalnum int, siginfo Value, flags int) Value {
	if !Is(siginfo, Py_None) {
		PyErr_SetString(ts, PyExc_TypeError, "siginfo must be None")
		return NULL
	}
	if ts.interp.sandbox != nil {
		// orochi: as os.kill, never in a sandbox (sandbox.go).
		return sandboxForbid(ts)
	}
	// orochi: a signal that the process sends itself counts as received
	// before the call returns, as with os.kill (sighub_kill).
	if err := sighub_kill(signalnum, pidfd_self(pidfd, flags), func() error {
		if pidfd_send_signal(pidfd, signalnum, flags, &ts.errno) < 0 {
			return syscall.Errno(ts.errno)
		}
		return nil
	}); err != nil {
		PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
		return NULL
	}
	return Py_None
}

// pidfd_self reports whether pidfd_send_signal sends a signal with flags
// to this process through pidfd as os.kill sends it to the pids that
// _PyOS_Kill waits for: the process of pidfd (pidfd_pid) is this one, or
// with PIDFD_SIGNAL_PROCESS_GROUP is in its process group; and the kernel
// takes the call, as a send of the null signal tells (the flags: a kernel
// before 6.9 takes none), so that sighub_kill gives a fault signal to its
// Go function only where the kernel would send it.
func pidfd_self(pidfd, flags int) bool {
	pid := pidfd_pid(pidfd)
	if pid <= 0 {
		return false
	}
	if flags&unix.PIDFD_SIGNAL_PROCESS_GROUP != 0 {
		pgid, err := unix.Getpgid(pid)
		if err != nil || pgid != unix.Getpgrp() {
			return false
		}
	} else if pid != unix.Getpid() {
		return false
	}
	var errno int
	return pidfd_send_signal(pidfd, 0, flags, &errno) == 0
}

// pidfd_pid returns the pid of the process (or thread) that fd refers to,
// as pidfd_send_signal takes it: the Pid line of the fdinfo of a pid file
// descriptor (pidfd_open), or the Tgid line of the status of a /proc/<pid>
// directory (a directory of procfs); -1 when fd is neither or they cannot
// be read.
func pidfd_pid(fd int) int {
	if fd < 0 {
		return -1
	}
	if pid, ok := proc_status_field(func() (int, error) {
		return unix.Open("/proc/self/fdinfo/"+strconv.Itoa(fd), unix.O_RDONLY|unix.O_CLOEXEC, 0)
	}, "Pid:"); ok {
		return pid
	}
	var fs unix.Statfs_t
	if unix.Fstatfs(fd, &fs) != nil || fs.Type != unix.PROC_SUPER_MAGIC {
		return -1
	}
	if pid, ok := proc_status_field(func() (int, error) {
		return unix.Openat(fd, "status", unix.O_RDONLY|unix.O_CLOEXEC, 0)
	}, "Tgid:"); ok {
		return pid
	}
	return -1
}

// proc_status_field reads the file that open opens, a file of /proc of
// "Key:\tvalue" lines, and returns the number of the line of key.
func proc_status_field(open func() (int, error), key string) (int, bool) {
	fd, err := open()
	if err != nil {
		return 0, false
	}
	defer unix.Close(fd)
	var data []byte
	buf := make([]byte, 4096)
	for {
		n, err := unix.Read(fd, buf)
		if err == unix.EINTR {
			continue
		}
		if err != nil || n <= 0 {
			break
		}
		data = append(data, buf[:n]...)
	}
	for _, line := range strings.Split(string(data), "\n") {
		if v, ok := strings.CutPrefix(line, key); ok {
			n, err := strconv.Atoi(strings.TrimSpace(v))
			return n, err == nil
		}
	}
	return 0, false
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
// it is generated blocked, its action being disp: Linux never does, a
// blocked signal stays pending even when it is ignored, since the action
// can change before it is unblocked.
func sig_discarded_when_blocked(sig int, disp PyOS_sighandler_t) bool {
	return false
}

// intr_pipe makes the pipe of a run's interrupt fd (signalmodule_eintr.go):
// its ends do not block and are closed on exec.
func intr_pipe(p *[2]int) bool {
	return unix.Pipe2(p[:], unix.O_NONBLOCK|unix.O_CLOEXEC) == nil
}

// intr_marked reports whether fd has the mark of the ends of a run's
// interrupt fd (fd_identity.is): linux needs none, as a new pipe does not
// take the inode numbers of one just closed (pipefs numbers its inodes
// with get_next_ino).
func intr_marked(fd int) bool {
	return true
}

// poll_handles_devices says that poll watches every kind of descriptor, so
// that the waits of signalmodule_eintr.go use it (fd_poll).
const poll_handles_devices = true

// intr_signal is the signal that interrupts a system call of a thread
// (intr_call in signalmodule_eintr.go): SIGSTKFLT, which signal(7) lists as
// unused.
const intr_signal = int(unix.SIGSTKFLT)

// signal_intr_handler_addr is the handler of intr_signal, which does
// nothing (signalmodule_linux.s).
var signal_intr_handler_addr uintptr

// intr_thread_self returns the thread that runs the calling goroutine,
// which is locked to it, for intr_thread_kill.
func intr_thread_self() uintptr { return uintptr(unix.Gettid()) }

// intr_thread_kill sends sig to thread, which has not ended.
func intr_thread_kill(thread uintptr, sig int) {
	unix.Tgkill(unix.Getpid(), int(thread), syscall.Signal(sig))
}

// signal_prof_count counts the SIGPROFs that signal_prof_handler took; the
// handler wakes the futex(2) that it is.
var signal_prof_count uint32

// signal_prof_handler_addr is the handler of SIGPROF while the hub watches
// it (signalmodule_linux_amd64.s, signalmodule_linux_arm64.s), 0 on other
// machines.
var signal_prof_handler_addr uintptr

// The operations of futex(2) (linux/futex.h).
const (
	futex_wait_private = 0 | 128
	futex_wake_private = 1 | 128
)

// sighub_watch_sigprof gives the hub the process's SIGPROFs until the
// function that it returns is called; it returns nil when it cannot. Go's
// handler keeps the signal for the profiler, and linux has no way to watch
// a signal that is not blocked, so a handler of the hub takes its place:
// it counts the signal and wakes the goroutine that waits for the count,
// which are things that a signal handler may do. The rest of its action is
// that of Go's handler of SIGURG (see sighub_intr_begin). The caller holds
// sighub.mu.
func sighub_watch_sigprof() func() {
	var act, old sigaction_t
	var errno int
	if signal_prof_handler_addr == 0 || sigaction(int(unix.SIGURG), nil, &act, &errno) < 0 {
		return nil
	}
	act.sa_handler = signal_prof_handler_addr
	n := atomic.LoadUint32(&signal_prof_count)
	if sigaction(int(unix.SIGPROF), &act, &old, &errno) < 0 {
		return nil
	}
	var ended atomic.Bool
	go func() {
		for {
			unix.Syscall6(unix.SYS_FUTEX, uintptr(unsafe.Pointer(&signal_prof_count)),
				futex_wait_private, uintptr(n), 0, 0, 0)
			if ended.Load() {
				return
			}
			if m := atomic.LoadUint32(&signal_prof_count); m != n {
				n = m
				sighub_deliver(int(unix.SIGPROF), nil, false, siginfo_t{si_signo: int(unix.SIGPROF), si_code: SI_USER})
			}
		}
	}()
	return func() {
		sigaction(int(unix.SIGPROF), &old, nil, &errno)
		ended.Store(true)
		atomic.AddUint32(&signal_prof_count, 1)
		unix.Syscall6(unix.SYS_FUTEX, uintptr(unsafe.Pointer(&signal_prof_count)),
			futex_wake_private, math.MaxInt32, 0, 0, 0)
	}
}

// open_restarts says whether an open that waits for the other end of a FIFO
// is restarted after a signal whose action has SA_RESTART
// (eintr_start_open), as signal(7) says of an open that can block.
const open_restarts = true

// sigpend_process says where a signal that is sent to the process waits when
// all threads block it: here for the process, whose pending signals every
// thread has in its sigpending(2), and takes when it unblocks them or waits
// for them (signal(7)).
const sigpend_process = true

// signal_main_pending returns the blocked signals that no thread but the
// main one can take: those that were sent to it alone, as raise(3) does
// (the line SigPnd of proc_pid_status(5)).
func signal_main_pending() sigset_t {
	status, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return 0
	}
	_, line, _ := strings.Cut(string(status), "\nSigPnd:")
	line, _, _ = strings.Cut(line, "\n")
	set, err := strconv.ParseUint(strings.TrimSpace(line), 16, 64)
	if err != nil {
		return 0
	}
	return sigset_t(set)
}
