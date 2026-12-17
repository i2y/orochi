//go:build linux

// The linux system calls of _posixsubprocess (see
// posixsubprocess_unix.go). As Go's syscall.forkAndExecInChild, the child
// calls the kernel directly; libc and the Go scheduler are not entered
// after fork.

package vm

import (
	"unsafe"

	"golang.org/x/sys/unix"
)

// NGROUPS_MAX of linux's limits.h.
const posixsubprocess_MAX_GROUPS = 65536

// Linux has close_range(2) since 5.9. CPython uses it when available.
const posixsubprocess_SYS_CLOSE_RANGE = 436

//go:nosplit
func posixsubprocess_child_fork() (int, int) {
	// Linux/arm64 has no fork system call; clone(SIGCHLD) is fork, as in
	// Go's syscall.forkAndExecInChild.
	r1, _, errno := unix.RawSyscall(unix.SYS_CLONE, uintptr(unix.SIGCHLD), 0, 0)
	return int(int32(r1)), int(errno)
}

//go:nosplit
func posixsubprocess_child_execve(path *byte, argv, envp **byte) int {
	_, _, errno := unix.RawSyscall(unix.SYS_EXECVE,
		uintptr(unsafe.Pointer(path)), uintptr(unsafe.Pointer(argv)), uintptr(unsafe.Pointer(envp)))
	return int(errno)
}

//go:nosplit
func posixsubprocess_child_exit(status int) {
	unix.RawSyscall(unix.SYS_EXIT, uintptr(status), 0, 0)
}

//go:nosplit
func posixsubprocess_child_write_raw(fd int, buf unsafe.Pointer, count uintptr) int {
	_, _, errno := unix.RawSyscall(unix.SYS_WRITE, uintptr(fd), uintptr(buf), count)
	return int(errno)
}

//go:nosplit
func posixsubprocess_child_close(fd int) int {
	_, _, errno := unix.RawSyscall(unix.SYS_CLOSE, uintptr(fd), 0, 0)
	return int(errno)
}

//go:nosplit
func posixsubprocess_child_dup(fd int) (int, int) {
	r1, _, errno := unix.RawSyscall(unix.SYS_DUP, uintptr(fd), 0, 0)
	return int(int32(r1)), int(errno)
}

//go:nosplit
func posixsubprocess_child_dup2(oldfd, newfd int) int {
	// child_exec never calls dup2 with oldfd == newfd, for which dup3(2)
	// with flags 0 would differ; otherwise it is dup2. Linux/arm64 has no
	// dup2 system call.
	_, _, errno := unix.RawSyscall(unix.SYS_DUP3, uintptr(oldfd), uintptr(newfd), 0)
	return int(errno)
}

//go:nosplit
func posixsubprocess_child_fcntl(fd, cmd, arg int) (int, int) {
	r1, _, errno := unix.RawSyscall(unix.SYS_FCNTL, uintptr(fd), uintptr(cmd), uintptr(arg))
	return int(int32(r1)), int(errno)
}

// posixsubprocess_child_set_inheritable is the async-signal-safe fcntl
// implementation of _Py_set_inheritable_async_safe. It returns errno.
//
//go:nosplit
func posixsubprocess_child_set_inheritable(fd int, inheritable bool) int {
	flags, errno := posixsubprocess_child_fcntl(fd, unix.F_GETFD, 0)
	if errno != 0 {
		return errno
	}
	newFlags := flags
	if inheritable {
		newFlags &^= unix.FD_CLOEXEC
	} else {
		newFlags |= unix.FD_CLOEXEC
	}
	if newFlags == flags {
		return 0
	}
	_, errno = posixsubprocess_child_fcntl(fd, unix.F_SETFD, newFlags)
	return errno
}

//go:nosplit
func posixsubprocess_child_chdir(path *byte) int {
	_, _, errno := unix.RawSyscall(unix.SYS_CHDIR, uintptr(unsafe.Pointer(path)), 0, 0)
	return int(errno)
}

//go:nosplit
func posixsubprocess_child_umask(mask int) {
	unix.RawSyscall(unix.SYS_UMASK, uintptr(mask), 0, 0)
}

//go:nosplit
func posixsubprocess_child_setsid() int {
	_, _, errno := unix.RawSyscall(unix.SYS_SETSID, 0, 0, 0)
	return int(errno)
}

//go:nosplit
func posixsubprocess_child_setpgid(pid, pgid int) int {
	_, _, errno := unix.RawSyscall(unix.SYS_SETPGID, uintptr(pid), uintptr(pgid), 0)
	return int(errno)
}

//go:nosplit
func posixsubprocess_child_setgroups(size int, groups *uint32) int {
	_, _, errno := unix.RawSyscall(unix.SYS_SETGROUPS, uintptr(size), uintptr(unsafe.Pointer(groups)), 0)
	return int(errno)
}

//go:nosplit
func posixsubprocess_child_setregid(gid uint32) int {
	_, _, errno := unix.RawSyscall(unix.SYS_SETREGID, uintptr(gid), uintptr(gid), 0)
	return int(errno)
}

//go:nosplit
func posixsubprocess_child_setreuid(uid uint32) int {
	_, _, errno := unix.RawSyscall(unix.SYS_SETREUID, uintptr(uid), uintptr(uid), 0)
	return int(errno)
}

//go:nosplit
func posixsubprocess_child_openat(path *byte, flags int) (int, int) {
	atFdcwd := int64(unix.AT_FDCWD)
	r1, _, errno := unix.RawSyscall6(unix.SYS_OPENAT, uintptr(atFdcwd),
		uintptr(unsafe.Pointer(path)), uintptr(flags), 0, 0, 0)
	return int(int32(r1)), int(errno)
}

//go:nosplit
func posixsubprocess_child_getdents64(fd int, buf []byte) (int, int) {
	r1, _, errno := unix.RawSyscall(unix.SYS_GETDENTS64,
		uintptr(fd), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return int(int32(r1)), int(errno)
}

//go:nosplit
func posixsubprocess_child_close_range(first, last int) int {
	_, _, errno := unix.RawSyscall(posixsubprocess_SYS_CLOSE_RANGE, uintptr(first), uintptr(last), 0)
	return int(errno)
}

// posixsubprocess_child_setrlimit_nofile sets RLIMIT_NOFILE with
// prlimit64, as syscall.forkAndExecInChild gives the child the limit Go
// found at start-up (fdlimit_unix.go). Errors are ignored, as there.
//
//go:nosplit
func posixsubprocess_child_setrlimit_nofile(lim *unix.Rlimit) {
	unix.RawSyscall6(unix.SYS_PRLIMIT64, 0, uintptr(unix.RLIMIT_NOFILE),
		uintptr(unsafe.Pointer(lim)), 0, 0, 0)
}

// posixsubprocess_child_sigaction is the kernel's rt_sigaction for the
// child, where the sigaction of signalmodule_linux.go is not known to be
// nosplit.
//
//go:nosplit
func posixsubprocess_child_sigaction(sig int, act *sigaction_t) {
	unix.RawSyscall6(unix.SYS_RT_SIGACTION, uintptr(sig),
		uintptr(unsafe.Pointer(act)), 0, 8, 0, 0)
}

// posixsubprocess_child_restore_signals is _Py_RestoreSignals: SIGPIPE,
// SIGXFZ and SIGXFSZ back to SIG_DFL. SIGXFZ is not defined on linux.
//
//go:nosplit
func posixsubprocess_child_restore_signals() {
	act := sigaction_t{sa_handler: uintptr(SIG_DFL), sa_flags: SA_ONSTACK}
	posixsubprocess_child_sigaction(int(unix.SIGPIPE), &act)
	posixsubprocess_child_sigaction(int(unix.SIGXFSZ), &act)
}

// _close_range_except closes fdstart through endFD except the sorted
// fdsToKeep, one contiguous close_range call at a time. It returns errno.
//
//go:nosplit
func _close_range_except(fdstart int, endFD int, fdsToKeep []int) int {
	start := fdstart
	for _, fd := range fdsToKeep {
		if fd < start {
			continue
		}
		if fd > endFD {
			break
		}
		if fd > start {
			if errno := posixsubprocess_child_close_range(start, fd-1); errno != 0 {
				return errno
			}
		}
		start = fd + 1
	}
	if start <= endFD {
		return posixsubprocess_child_close_range(start, endFD)
	}
	return 0
}

var posixsubprocess_proc_fd = [14]byte{'/', 'p', 'r', 'o', 'c', '/', 's', 'e', 'l', 'f', '/', 'f', 'd', 0}

// posixsubprocess_close_open_fds closes every fd from fdstart upward
// except fdsToKeep: close_range when the kernel has it, /proc/self/fd
// otherwise, then the brute-force fallback of close_open_fds.
//
//go:nosplit
func posixsubprocess_close_open_fds(fdstart int, fdsToKeep []int, maxFD int, direntBuf []byte) {
	if _close_range_except(fdstart, maxFD, fdsToKeep) == 0 {
		return
	}
	if posixsubprocess_close_open_fds_proc(fdstart, fdsToKeep, direntBuf) {
		return
	}
	for fd := fdstart; fd <= maxFD; fd++ {
		if !_is_fd_in_sorted_fd_sequence(fd, fdsToKeep) {
			posixsubprocess_child_close(fd)
		}
	}
}

// posixsubprocess_close_open_fds_proc is close_open_fds's /proc/self/fd
// path, reading linux_dirent64 records itself because readdir would
// allocate and lock.
//
//go:nosplit
func posixsubprocess_close_open_fds_proc(fdstart int, fdsToKeep []int, buf []byte) bool {
	dirfd, errno := posixsubprocess_child_openat(&posixsubprocess_proc_fd[0], unix.O_RDONLY|unix.O_CLOEXEC)
	if errno != 0 {
		return false
	}
	ok := true
	for {
		n, errno := posixsubprocess_child_getdents64(dirfd, buf)
		if errno != 0 {
			ok = false
			break
		}
		if n == 0 {
			break
		}
		for offset := 0; offset < n; {
			// linux_dirent64: d_ino (8), d_off (8), d_reclen (2),
			// d_type (1), d_name.
			if offset+19 > n {
				ok = false
				break
			}
			reclen := int(*(*uint16)(unsafe.Pointer(&buf[offset+16])))
			if reclen <= 0 || offset+reclen > n {
				ok = false
				break
			}
			fd := _pos_int_from_ascii(buf[offset+19 : offset+reclen])
			if fd != dirfd && fd >= fdstart && !_is_fd_in_sorted_fd_sequence(fd, fdsToKeep) {
				posixsubprocess_child_close(fd)
			}
			offset += reclen
		}
		if !ok {
			break
		}
	}
	posixsubprocess_child_close(dirfd)
	return ok
}
