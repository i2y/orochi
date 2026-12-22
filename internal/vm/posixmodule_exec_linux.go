//go:build linux

// The linux parts of posixmodule_exec_unix.go: the calling thread's mask
// and signals for posix_exec, fexecve, the mask of the child of
// posix_system, and waitid's siginfo_t.

package vm

import (
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// PATH_HAVE_FEXECVE: linux has fexecve (HAVE_FEXECVE), so execve takes a
// file descriptor as its path.
const PATH_HAVE_FEXECVE = true

// exec_thread_sigset is the kernel's signal set of a thread, as
// pthread_sigmask reads and sets it.
type exec_thread_sigset = unix.Sigset_t

// exec_thread_setmask sets the mask of the calling thread to mask, saving
// the previous one in *old. It returns 0 or an errno value.
func exec_thread_setmask(mask sigset_t, old *exec_thread_sigset) int {
	var set unix.Sigset_t
	set.Val[0] = uint64(mask)
	if err := unix.PthreadSigmask(unix.SIG_SETMASK, &set, old); err != nil {
		return posix_errno(err)
	}
	return 0
}

// exec_thread_getmask returns the mask of the calling thread.
func exec_thread_getmask() sigset_t {
	var old unix.Sigset_t
	unix.PthreadSigmask(unix.SIG_SETMASK, nil, &old)
	return sigset_t(old.Val[0])
}

// exec_thread_setmask_back gives the calling thread the mask old.
func exec_thread_setmask_back(old *exec_thread_sigset) {
	unix.PthreadSigmask(unix.SIG_SETMASK, old, nil)
}

// exec_thread_kill sends sig to the calling thread.
func exec_thread_kill(sig int) {
	unix.Tgkill(unix.Getpid(), unix.Gettid(), syscall.Signal(sig))
}

// The Go runtime's exec protocol, as syscall.Exec calls it: no thread is
// created during the exec.

//go:linkname exec_runtime_BeforeExec syscall.runtime_BeforeExec
func exec_runtime_BeforeExec()

//go:linkname exec_runtime_AfterExec syscall.runtime_AfterExec
func exec_runtime_AfterExec()

// exec_fexecve is fexecve(3): execveat(2) of fd with an empty path and
// AT_EMPTY_PATH. It returns the errno value of the failure. posix_exec
// gave the process its RLIMIT_NOFILE before (posixmodule_exec_unix.go). A
// negative fd is EINVAL, as POSIX's fexecve checks it before the system call.
func exec_fexecve(fd int, argv, envp []string) int {
	if fd < 0 {
		return int(unix.EINVAL)
	}
	argvp, err := syscall.SlicePtrFromStrings(argv)
	if err != nil {
		return posix_errno(err)
	}
	envvp, err := syscall.SlicePtrFromStrings(envp)
	if err != nil {
		return posix_errno(err)
	}
	empty := [1]byte{0}
	exec_runtime_BeforeExec()
	_, _, errno := unix.RawSyscall6(unix.SYS_EXECVEAT, uintptr(fd),
		uintptr(unsafe.Pointer(&empty[0])),
		uintptr(unsafe.Pointer(&argvp[0])), uintptr(unsafe.Pointer(&envvp[0])),
		unix.AT_EMPTY_PATH, 0)
	exec_runtime_AfterExec()
	return int(errno)
}

// posix_system_argv are the arguments of the shell of posix_system before
// the command; observed: "--" keeps a command that starts with "-" from being
// an option.
var posix_system_argv = []string{"sh", "-c", "--"}

// system_drops_SIGCHLD is false: the SIGCHLD of the shell, which system
// blocks, is there when it returns (observed).
const system_drops_SIGCHLD = false

// exec_child_mask is the kernel's signal set that the child of
// posix_system gives itself.
type exec_child_mask uint64

// exec_child_sigset returns the kernel's signal set of mask.
func exec_child_sigset(mask sigset_t) exec_child_mask {
	return exec_child_mask(mask)
}

// exec_child_setmask sets the mask of the child after fork.
//
//go:nosplit
func exec_child_setmask(mask *exec_child_mask) {
	unix.RawSyscall6(unix.SYS_RT_SIGPROCMASK, uintptr(SIG_SETMASK),
		uintptr(unsafe.Pointer(mask)), 0, 8, 0, 0)
}

// waitid_fill is the system call waitid for os.waitid: it fills *si and
// returns 0, or returns an errno value. The fields of the SIGCHLD
// siginfo_t follow si_signo, si_errno, si_code and the padding that
// aligns its union (<asm-generic/siginfo.h>): si_pid, si_uid, si_status.
func waitid_fill(idtype int, id uint32, si *waitid_siginfo, options int) int {
	var info unix.Siginfo
	if err := unix.Waitid(idtype, int(id), &info, options, nil); err != nil {
		return posix_errno(err)
	}
	raw := (*[unsafe.Sizeof(info)]byte)(unsafe.Pointer(&info))
	si.si_signo = info.Signo
	si.si_code = info.Code
	si.si_pid = *(*int32)(unsafe.Pointer(&raw[16]))
	si.si_uid = *(*uint32)(unsafe.Pointer(&raw[20]))
	si.si_status = *(*int32)(unsafe.Pointer(&raw[24]))
	return 0
}
