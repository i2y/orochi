//go:build darwin

// The darwin parts of Modules/signalmodule.c of CPython 3.15.3 (see
// signalmodule.go): the constants of <sys/signal.h> and <sys/time.h>, and
// the C library functions the module calls: sigaction, alarm, setitimer,
// getitimer and strsignal, which golang.org/x/sys/unix does not have, are
// libSystem's, called through trampolines (signalmodule_darwin.s) as
// posixmodule_darwin.go calls its functions.

package vm

import (
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// sighub_drain has nothing to do on darwin (see that of
// signalmodule_linux.go): XNU gives a signal sent to the process to one of
// its threads when it is sent (get_signalthread: the first that does not
// block it), and that thread alone takes it, so another thread cannot take
// it early.
func sighub_drain(sig int) {}

// Py_NSIG is NSIG of <sys/signal.h>: the number of signals, plus one.
const Py_NSIG = 32

// The constants of <sys/signal.h>.
const (
	SIG_BLOCK   = 1
	SIG_UNBLOCK = 2
	SIG_SETMASK = 3

	SA_ONSTACK = 0x0001
	SA_RESTART = 0x0002

	SI_USER = 0x10001

	// <sys/time.h>
	ITIMER_REAL    = 0
	ITIMER_VIRTUAL = 1
	ITIMER_PROF    = 2
)

// signal_constants are the signals that signal_add_constants adds, in its
// order: the macros that <signal.h> defines.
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
	{"SIGEMT", int(unix.SIGEMT)},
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
	{"SIGCHLD", int(unix.SIGCHLD)},
	{"SIGIO", int(unix.SIGIO)},
	{"SIGURG", int(unix.SIGURG)},
	{"SIGWINCH", int(unix.SIGWINCH)},
	{"SIGSTOP", int(unix.SIGSTOP)},
	{"SIGTSTP", int(unix.SIGTSTP)},
	{"SIGCONT", int(unix.SIGCONT)},
	{"SIGTTIN", int(unix.SIGTTIN)},
	{"SIGTTOU", int(unix.SIGTTOU)},
	{"SIGVTALRM", int(unix.SIGVTALRM)},
	{"SIGPROF", int(unix.SIGPROF)},
	{"SIGXCPU", int(unix.SIGXCPU)},
	{"SIGXFSZ", int(unix.SIGXFSZ)},
	{"SIGINFO", int(unix.SIGINFO)},
}

// HAVE_SIGWAITINFO and HAVE_SIGTIMEDWAIT: darwin has neither.
const HAVE_SIGWAITINFO = false

// SIGNAL_PIDFD_SEND_SIGNAL_METHODDEF is empty: pidfd_send_signal is
// linux's.
var SIGNAL_PIDFD_SEND_SIGNAL_METHODDEF []PyMethodDef

// sigaction_t is the C library's struct sigaction.
type sigaction_t struct {
	sa_handler uintptr // __sigaction_u
	sa_mask    uint32
	sa_flags   int32
}

var signal_sigaction_trampoline_addr uintptr

//go:cgo_import_dynamic signal_libc_sigaction sigaction "/usr/lib/libSystem.B.dylib"

var signal_alarm_trampoline_addr uintptr

//go:cgo_import_dynamic signal_libc_alarm alarm "/usr/lib/libSystem.B.dylib"

var signal_setitimer_trampoline_addr uintptr

//go:cgo_import_dynamic signal_libc_setitimer setitimer "/usr/lib/libSystem.B.dylib"

var signal_getitimer_trampoline_addr uintptr

//go:cgo_import_dynamic signal_libc_getitimer getitimer "/usr/lib/libSystem.B.dylib"

var signal_strsignal_trampoline_addr uintptr

//go:cgo_import_dynamic signal_libc_strsignal strsignal "/usr/lib/libSystem.B.dylib"

var signal_strlen_trampoline_addr uintptr

//go:cgo_import_dynamic signal_libc_strlen strlen "/usr/lib/libSystem.B.dylib"

var signal_memcpy_trampoline_addr uintptr

//go:cgo_import_dynamic signal_libc_memcpy memcpy "/usr/lib/libSystem.B.dylib"

// sigaction is the C library's sigaction: it returns 0, or -1 with *errno
// set.
func sigaction(sig int, act, oact *sigaction_t, errno *int) int {
	r1, _, e := posix_syscall(signal_sigaction_trampoline_addr, uintptr(sig),
		uintptr(unsafe.Pointer(act)), uintptr(unsafe.Pointer(oact)))
	if int32(r1) == -1 {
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

// sigaddset_valid reports whether sigaddset accepts sig, which is in
// [1; Py_NSIG - 1]: it accepts them all.
func sigaddset_valid(sig int) bool { return true }

// sigfillset_mask is the set of sigfillset: every signal.
func sigfillset_mask() sigset_t {
	var mask sigset_t
	for sig := 1; sig < Py_NSIG; sig++ {
		mask.add(sig)
	}
	return mask
}

// raise_valid reports whether raise and pthread_kill accept sig: they
// refuse numbers out of range (pthread_kill, then __pthread_kill).
func raise_valid(sig int) bool {
	return sig >= 0 && sig < Py_NSIG
}

// sig_default_kind is what the default action of sig does (signal(3)).
func sig_default_kind(sig int) int {
	switch syscall.Signal(sig) {
	case unix.SIGURG, unix.SIGCONT, unix.SIGCHLD, unix.SIGIO, unix.SIGWINCH,
		unix.SIGINFO:
		return sig_default_ignore
	case unix.SIGSTOP, unix.SIGTSTP, unix.SIGTTIN, unix.SIGTTOU:
		return sig_default_stop
	}
	return sig_default_terminate
}

// sighub_notifiable reports whether os/signal can catch sig: Go's
// runtime/sigtab_darwin.go gives _SigNotify to every signal but these
// (SIGPROF, which has it, the runtime keeps for its profiler).
func sighub_notifiable(sig int) bool {
	switch syscall.Signal(sig) {
	case unix.SIGILL, unix.SIGTRAP, unix.SIGEMT, unix.SIGFPE, unix.SIGKILL,
		unix.SIGBUS, unix.SIGSEGV, unix.SIGSYS, unix.SIGSTOP, unix.SIGPROF:
		return false
	}
	return true
}

// sig_runtime_ignores reports whether Go's runtime ignores sig when
// os/signal does not catch it, where the default action of a C program
// ends the process: runtime/sigtab_darwin.go gives these _SigNotify alone.
func sig_runtime_ignores(sig int) bool {
	switch syscall.Signal(sig) {
	case unix.SIGPIPE, unix.SIGALRM, unix.SIGXCPU, unix.SIGXFSZ, unix.SIGVTALRM,
		unix.SIGUSR1, unix.SIGUSR2:
		return true
	}
	return false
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

// alarm is the C library's alarm.
func alarm(seconds uint32) uint32 {
	r1, _, _ := posix_syscall(signal_alarm_trampoline_addr, uintptr(seconds), 0, 0)
	return uint32(r1)
}

// setitimer is the C library's setitimer: it returns 0, or -1 with *errno
// set.
func setitimer(which int, new_ *itimerval, old *itimerval, errno *int) int {
	n := unix.Itimerval{
		Interval: unix.Timeval{Sec: new_.it_interval.tv_sec, Usec: int32(new_.it_interval.tv_usec)},
		Value:    unix.Timeval{Sec: new_.it_value.tv_sec, Usec: int32(new_.it_value.tv_usec)},
	}
	var o unix.Itimerval
	r1, _, e := posix_syscall(signal_setitimer_trampoline_addr, uintptr(which),
		uintptr(unsafe.Pointer(&n)), uintptr(unsafe.Pointer(&o)))
	if int32(r1) == -1 {
		*errno = int(e)
		return -1
	}
	*old = itimerval{
		it_interval: timeval{o.Interval.Sec, int64(o.Interval.Usec)},
		it_value:    timeval{o.Value.Sec, int64(o.Value.Usec)},
	}
	return 0
}

// getitimer is the C library's getitimer: it returns 0, or -1 with
// *errno set.
func getitimer(which int, old *itimerval, errno *int) int {
	var o unix.Itimerval
	r1, _, e := posix_syscall(signal_getitimer_trampoline_addr, uintptr(which),
		uintptr(unsafe.Pointer(&o)), 0)
	if int32(r1) == -1 {
		*errno = int(e)
		return -1
	}
	*old = itimerval{
		it_interval: timeval{o.Interval.Sec, int64(o.Interval.Usec)},
		it_value:    timeval{o.Value.Sec, int64(o.Value.Usec)},
	}
	return 0
}

// strsignal is the C library's strsignal.
func strsignal(signum int) string {
	r1, _, _ := posix_syscall(signal_strsignal_trampoline_addr, uintptr(signum), 0, 0)
	if r1 == 0 {
		return ""
	}
	// orochi: the string is copied out of the C library's memory with
	// strlen and memcpy: a uintptr of the C library's cannot become an
	// unsafe.Pointer honestly (go vet's unsafeptr), but it can pass to
	// the C library again.
	n, _, _ := posix_syscall(signal_strlen_trampoline_addr, r1, 0, 0)
	if n == 0 {
		return ""
	}
	buf := make([]byte, n)
	posix_syscall(signal_memcpy_trampoline_addr, uintptr(unsafe.Pointer(&buf[0])), r1, n)
	return string(buf)
}

// si_code_raise is the si_code of a signal that raise or pthread_kill
// sends.
const si_code_raise = SI_USER

// sigwait_code is the si_code that the C library's sigtimedwait and
// sigwaitinfo return for a signal of code: code itself.
func sigwait_code(code int) int { return code }

// si_band_kill is the si_band that fill_siginfo reads from the information
// of a signal that kill or pthread_kill sent: darwin's siginfo_t has a
// field of its own for it, which the kernel leaves zero.
func si_band_kill(pid int, uid uint32) int64 { return 0 }

// sig_discarded_when_blocked reports whether the system discards sig when
// it is generated blocked, its action being disp: XNU discards a signal
// that its action ignores (SIG_IGN, or SIG_DFL when the default action
// ignores it), blocked or not, but SIGCONT.
func sig_discarded_when_blocked(sig int, disp PyOS_sighandler_t) bool {
	return sig != int(unix.SIGCONT) && (disp == SIG_IGN ||
		disp == SIG_DFL && sig_default_kind(sig) == sig_default_ignore)
}

// intr_pipe makes the pipe of a run's interrupt fd (signalmodule_eintr.go):
// its ends do not block, are closed on exec and have the mark of
// intr_marked. darwin has no pipe2: the ends are marked close-on-exec under
// syscall.ForkLock, as Go's os.Pipe does, so that no child started
// meanwhile inherits them.
func intr_pipe(p *[2]int) bool {
	syscall.ForkLock.RLock()
	err := unix.Pipe(p[:])
	if err == nil {
		unix.CloseOnExec(p[0])
		unix.CloseOnExec(p[1])
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		return false
	}
	if unix.SetNonblock(p[0], true) != nil || unix.SetNonblock(p[1], true) != nil ||
		!intr_mark(p[0]) || !intr_mark(p[1]) {
		unix.Close(p[0])
		unix.Close(p[1])
		return false
	}
	return true
}

// intr_mark marks fd, an end of a run's interrupt fd, with F_SETNOSIGPIPE,
// which intr_marked checks. The identity of an end (st_dev, st_ino) does
// not tell the run's pipe from one that the program made on its numbers
// after it closed them: darwin gives a new pipe the inode numbers of one
// just closed (a hash of the address of the pipe in the kernel, whose
// memory the new pipe takes). The flag does: it belongs to the open file,
// which a dup shares and a new pipe does not, and a write to the pipe
// never needs SIGPIPE (the run keeps the read end open).
func intr_mark(fd int) bool {
	_, err := unix.FcntlInt(uintptr(fd), unix.F_SETNOSIGPIPE, 1)
	return err == nil
}

// intr_marked reports whether fd has the mark of intr_mark, which the
// ends of a run's interrupt fd have (fd_identity.is).
func intr_marked(fd int) bool {
	v, err := unix.FcntlInt(uintptr(fd), unix.F_GETNOSIGPIPE, 0)
	return err == nil && v != 0
}

// poll_handles_devices says that poll watches every kind of descriptor:
// darwin's does not watch devices (poll(2): POLLNVAL), so the waits of
// signalmodule_eintr.go use select (fd_poll).
const poll_handles_devices = false

// intr_signal is the signal that interrupts a system call of a thread
// (intr_call in signalmodule_eintr.go): SIGEMT, which nothing sends on
// darwin's machines.
const intr_signal = int(unix.SIGEMT)

// signal_intr_handler_addr is the handler of intr_signal, which does
// nothing (signalmodule_darwin.s).
var signal_intr_handler_addr uintptr

// intr_thread_self returns the thread that runs the calling goroutine,
// which is locked to it, for intr_thread_kill.
func intr_thread_self() uintptr {
	self, _, _ := posix_syscall(posix_exec_pthread_self_trampoline_addr, 0, 0, 0)
	return self
}

// intr_thread_kill sends sig to thread, which has not ended.
func intr_thread_kill(thread uintptr, sig int) {
	posix_syscall(posix_exec_pthread_kill_trampoline_addr, thread, uintptr(sig), 0)
}

// sighub_watch_sigprof gives the hub the process's SIGPROFs until the
// function that it returns is called; it returns nil when it cannot. A
// kqueue tells of every signal sent to the process, whatever its action
// (EVFILT_SIGNAL in kqueue(2)), so Go's handler stays. The caller holds
// sighub.mu.
func sighub_watch_sigprof() func() {
	kq, err := unix.Kqueue()
	if err != nil {
		return nil
	}
	kq = own_fd_keep(kq)
	events := make([]unix.Kevent_t, 2)
	unix.SetKevent(&events[0], int(unix.SIGPROF), unix.EVFILT_SIGNAL, unix.EV_ADD|unix.EV_CLEAR)
	unix.SetKevent(&events[1], 0, unix.EVFILT_USER, unix.EV_ADD|unix.EV_CLEAR)
	if _, err := unix.Kevent(kq, events, nil, nil); err != nil {
		own_fd_close(kq)
		return nil
	}
	go func() {
		defer own_fd_close(kq)
		event := make([]unix.Kevent_t, 1)
		for {
			n, err := unix.Kevent(kq, nil, event, nil)
			if err == unix.EINTR {
				continue
			}
			if err != nil || n == 1 && event[0].Filter == unix.EVFILT_USER {
				return
			}
			sighub_deliver(int(unix.SIGPROF), nil, false, siginfo_t{si_signo: int(unix.SIGPROF), si_code: SI_USER})
		}
	}()
	return func() {
		end := make([]unix.Kevent_t, 1)
		unix.SetKevent(&end[0], 0, unix.EVFILT_USER, 0)
		end[0].Fflags = unix.NOTE_TRIGGER
		unix.Kevent(kq, end, nil, nil)
	}
}

// open_restarts says whether an open that waits for the other end of a FIFO
// is restarted after a signal whose action has SA_RESTART
// (eintr_start_open).
const open_restarts = false

// sigpend_process says where a signal that is sent to the process waits when
// all threads block it: here for the main thread, which alone has it in its
// sigpending and takes it when it unblocks it, though a sigwait of any
// thread takes the pending signals of every thread. That is what C programs
// see on darwin.
const sigpend_process = false

var signal_sigpending_trampoline_addr uintptr

//go:cgo_import_dynamic signal_libc_sigpending sigpending "/usr/lib/libSystem.B.dylib"

// signal_start_pending are the signals that were pending when the program
// started. The main thread alone shows them (sigpend_process), and the
// variables of a package are initialized on it.
var signal_start_pending = func() sigset_t {
	var set uint32
	posix_syscall(signal_sigpending_trampoline_addr, uintptr(unsafe.Pointer(&set)), 0, 0)
	return sigset_t(set)
}()

// signal_main_pending returns the blocked signals that no thread but the
// main one can take, when nothing has changed them since the start.
func signal_main_pending() sigset_t { return signal_start_pending }
