//go:build darwin

// The darwin parts of posixmodule_exec_unix.go: the calling thread's mask
// and signals for posix_exec, the mask of the child of posix_system,
// and waitid's siginfo_t. The C library
// functions are called through trampolines (posixmodule_exec_darwin.s).

package vm

import (
	"unsafe"

	"golang.org/x/sys/unix"
)

// PATH_HAVE_FEXECVE: darwin has no fexecve, so execve takes a path only.
const PATH_HAVE_FEXECVE = false

var posix_exec_pthread_sigmask_trampoline_addr uintptr

//go:cgo_import_dynamic posix_exec_libc_pthread_sigmask pthread_sigmask "/usr/lib/libSystem.B.dylib"

var posix_exec_pthread_self_trampoline_addr uintptr

//go:cgo_import_dynamic posix_exec_libc_pthread_self pthread_self "/usr/lib/libSystem.B.dylib"

var posix_exec_pthread_kill_trampoline_addr uintptr

//go:cgo_import_dynamic posix_exec_libc_pthread_kill pthread_kill "/usr/lib/libSystem.B.dylib"

var posix_exec_sigprocmask_trampoline_addr uintptr

//go:cgo_import_dynamic posix_exec_libc_sigprocmask sigprocmask "/usr/lib/libSystem.B.dylib"

// exec_thread_sigset is darwin's sigset_t.
type exec_thread_sigset uint32

// exec_thread_setmask sets the mask of the calling thread to mask, saving
// the previous one in *old. It returns 0 or an errno value
// (pthread_sigmask returns it).
func exec_thread_setmask(mask sigset_t, old *exec_thread_sigset) int {
	set := uint32(mask)
	r1, _, _ := posixsubprocess_rawSyscall(posix_exec_pthread_sigmask_trampoline_addr, uintptr(SIG_SETMASK),
		uintptr(unsafe.Pointer(&set)), uintptr(unsafe.Pointer(old)))
	return int(int32(r1))
}

// exec_thread_getmask returns the mask of the calling thread.
func exec_thread_getmask() sigset_t {
	var old exec_thread_sigset
	posixsubprocess_rawSyscall(posix_exec_pthread_sigmask_trampoline_addr, uintptr(SIG_SETMASK), 0,
		uintptr(unsafe.Pointer(&old)))
	return sigset_t(old)
}

// exec_thread_setmask_back gives the calling thread the mask old.
func exec_thread_setmask_back(old *exec_thread_sigset) {
	posixsubprocess_rawSyscall(posix_exec_pthread_sigmask_trampoline_addr, uintptr(SIG_SETMASK),
		uintptr(unsafe.Pointer(old)), 0)
}

// exec_thread_kill sends sig to the calling thread.
func exec_thread_kill(sig int) {
	self, _, _ := posix_syscall(posix_exec_pthread_self_trampoline_addr, 0, 0, 0)
	posix_syscall(posix_exec_pthread_kill_trampoline_addr, self, uintptr(sig), 0)
}

// exec_fexecve is never called on darwin (PATH_HAVE_FEXECVE).
func exec_fexecve(fd int, argv, envp []string) int {
	return int(unix.ENOSYS)
}

// posix_system_argv are the arguments of the shell of posix_system before
// the command; observed: no "--", so a command that starts with "-" is an
// option of the shell.
var posix_system_argv = []string{"sh", "-c"}

// system_drops_SIGCHLD says that a program whose main thread calls system does
// not see the SIGCHLD of the shell when it has no other child: system blocks
// the signal, and the wait4 that takes the last child of a process discards
// its pending SIGCHLD (observed with sigpending).
const system_drops_SIGCHLD = true

// exec_child_mask is darwin's sigset_t, which the child of posix_system
// gives itself.
type exec_child_mask uint32

// exec_child_sigset returns darwin's sigset_t of mask, whose signals are
// below Py_NSIG (32).
func exec_child_sigset(mask sigset_t) exec_child_mask {
	return exec_child_mask(uint32(mask))
}

// exec_child_setmask sets the mask of the child after fork, through
// syscall.rawSyscall as posixsubprocess_darwin.go calls the C library
// there.
//
//go:nosplit
func exec_child_setmask(mask *exec_child_mask) {
	posixsubprocess_rawSyscall(posix_exec_sigprocmask_trampoline_addr, uintptr(SIG_SETMASK),
		uintptr(unsafe.Pointer(mask)), 0)
}

// waitid_darwin_siginfo is darwin's siginfo_t (<sys/signal.h>).
type waitid_darwin_siginfo struct {
	si_signo  int32
	si_errno  int32
	si_code   int32
	si_pid    int32
	si_uid    uint32
	si_status int32
	si_addr   uintptr
	si_value  uintptr
	si_band   int64
	__pad     [7]uint64
}

// waitid_fill is the C library's waitid for os.waitid: it fills *si and
// returns 0, or returns an errno value.
func waitid_fill(idtype int, id uint32, si *waitid_siginfo, options int) int {
	var info waitid_darwin_siginfo
	_, _, e := posix_syscall6(posix_waitid_trampoline_addr, uintptr(idtype), uintptr(id),
		uintptr(unsafe.Pointer(&info)), uintptr(options), 0, 0)
	if e != 0 {
		return int(e)
	}
	si.si_signo = info.si_signo
	si.si_code = info.si_code
	si.si_pid = info.si_pid
	si.si_uid = info.si_uid
	si.si_status = info.si_status
	return 0
}
