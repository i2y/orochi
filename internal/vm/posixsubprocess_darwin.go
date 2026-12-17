//go:build darwin

// The darwin system calls of _posixsubprocess (see
// posixsubprocess_unix.go). CPython calls the C library after fork; Go
// cannot enter its ordinary syscall/libc wrappers there, so these are the
// same libc functions through syscall.rawSyscall, as Go's own
// syscall.forkAndExecInChild calls them.

package vm

import (
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// NGROUPS_MAX of darwin's syslimits.h.
const posixsubprocess_MAX_GROUPS = 16

// syscall.rawSyscall invokes a libc function without entering or leaving
// the Go scheduler. It is the child-safe call of syscall_darwin.go.
//
//go:linkname posixsubprocess_rawSyscall syscall.rawSyscall
//go:nosplit
func posixsubprocess_rawSyscall(fn, a1, a2, a3 uintptr) (r1, r2 uintptr, err syscall.Errno)

//go:linkname posixsubprocess_rawSyscall6 syscall.rawSyscall6
//go:nosplit
func posixsubprocess_rawSyscall6(fn, a1, a2, a3, a4, a5, a6 uintptr) (r1, r2 uintptr, err syscall.Errno)

var posixsubprocess_fork_trampoline_addr uintptr

//go:cgo_import_dynamic posixsubprocess_libc_fork fork "/usr/lib/libSystem.B.dylib"

var posixsubprocess_execve_trampoline_addr uintptr

//go:cgo_import_dynamic posixsubprocess_libc_execve execve "/usr/lib/libSystem.B.dylib"

var posixsubprocess_exit_trampoline_addr uintptr

//go:cgo_import_dynamic posixsubprocess_libc_exit _exit "/usr/lib/libSystem.B.dylib"

var posixsubprocess_write_trampoline_addr uintptr

//go:cgo_import_dynamic posixsubprocess_libc_write write "/usr/lib/libSystem.B.dylib"

var posixsubprocess_close_trampoline_addr uintptr

//go:cgo_import_dynamic posixsubprocess_libc_close close "/usr/lib/libSystem.B.dylib"

var posixsubprocess_dup_trampoline_addr uintptr

//go:cgo_import_dynamic posixsubprocess_libc_dup dup "/usr/lib/libSystem.B.dylib"

var posixsubprocess_dup2_trampoline_addr uintptr

//go:cgo_import_dynamic posixsubprocess_libc_dup2 dup2 "/usr/lib/libSystem.B.dylib"

var posixsubprocess_fcntl_trampoline_addr uintptr

//go:cgo_import_dynamic posixsubprocess_libc_fcntl fcntl "/usr/lib/libSystem.B.dylib"

var posixsubprocess_chdir_trampoline_addr uintptr

//go:cgo_import_dynamic posixsubprocess_libc_chdir chdir "/usr/lib/libSystem.B.dylib"

var posixsubprocess_umask_trampoline_addr uintptr

//go:cgo_import_dynamic posixsubprocess_libc_umask umask "/usr/lib/libSystem.B.dylib"

var posixsubprocess_setsid_trampoline_addr uintptr

//go:cgo_import_dynamic posixsubprocess_libc_setsid setsid "/usr/lib/libSystem.B.dylib"

var posixsubprocess_setpgid_trampoline_addr uintptr

//go:cgo_import_dynamic posixsubprocess_libc_setpgid setpgid "/usr/lib/libSystem.B.dylib"

var posixsubprocess_setgroups_trampoline_addr uintptr

//go:cgo_import_dynamic posixsubprocess_libc_setgroups setgroups "/usr/lib/libSystem.B.dylib"

var posixsubprocess_setregid_trampoline_addr uintptr

//go:cgo_import_dynamic posixsubprocess_libc_setregid setregid "/usr/lib/libSystem.B.dylib"

var posixsubprocess_setreuid_trampoline_addr uintptr

//go:cgo_import_dynamic posixsubprocess_libc_setreuid setreuid "/usr/lib/libSystem.B.dylib"

var posixsubprocess_open_trampoline_addr uintptr

//go:cgo_import_dynamic posixsubprocess_libc_open open "/usr/lib/libSystem.B.dylib"

var posixsubprocess_getdirentries64_trampoline_addr uintptr

//go:cgo_import_dynamic posixsubprocess_libc___getdirentries64 __getdirentries64 "/usr/lib/libSystem.B.dylib"

var posixsubprocess_sigaction_trampoline_addr uintptr

//go:cgo_import_dynamic posixsubprocess_libc_sigaction sigaction "/usr/lib/libSystem.B.dylib"

var posixsubprocess_setrlimit_trampoline_addr uintptr

//go:cgo_import_dynamic posixsubprocess_libc_setrlimit setrlimit "/usr/lib/libSystem.B.dylib"

//go:nosplit
func posixsubprocess_child_fork() (int, int) {
	r1, _, errno := posixsubprocess_rawSyscall(posixsubprocess_fork_trampoline_addr, 0, 0, 0)
	return int(int32(r1)), int(errno)
}

//go:nosplit
func posixsubprocess_child_execve(path *byte, argv, envp **byte) int {
	_, _, errno := posixsubprocess_rawSyscall(posixsubprocess_execve_trampoline_addr,
		uintptr(unsafe.Pointer(path)), uintptr(unsafe.Pointer(argv)), uintptr(unsafe.Pointer(envp)))
	return int(errno)
}

//go:nosplit
func posixsubprocess_child_exit(status int) {
	posixsubprocess_rawSyscall(posixsubprocess_exit_trampoline_addr, uintptr(status), 0, 0)
}

//go:nosplit
func posixsubprocess_child_write_raw(fd int, buf unsafe.Pointer, count uintptr) int {
	_, _, errno := posixsubprocess_rawSyscall(posixsubprocess_write_trampoline_addr,
		uintptr(fd), uintptr(buf), count)
	return int(errno)
}

//go:nosplit
func posixsubprocess_child_close(fd int) int {
	_, _, errno := posixsubprocess_rawSyscall(posixsubprocess_close_trampoline_addr, uintptr(fd), 0, 0)
	return int(errno)
}

//go:nosplit
func posixsubprocess_child_dup(fd int) (int, int) {
	r1, _, errno := posixsubprocess_rawSyscall(posixsubprocess_dup_trampoline_addr, uintptr(fd), 0, 0)
	return int(int32(r1)), int(errno)
}

//go:nosplit
func posixsubprocess_child_dup2(oldfd, newfd int) int {
	_, _, errno := posixsubprocess_rawSyscall(posixsubprocess_dup2_trampoline_addr, uintptr(oldfd), uintptr(newfd), 0)
	return int(errno)
}

//go:nosplit
func posixsubprocess_child_fcntl(fd, cmd, arg int) (int, int) {
	r1, _, errno := posixsubprocess_rawSyscall(posixsubprocess_fcntl_trampoline_addr,
		uintptr(fd), uintptr(cmd), uintptr(arg))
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
	_, _, errno := posixsubprocess_rawSyscall(posixsubprocess_chdir_trampoline_addr, uintptr(unsafe.Pointer(path)), 0, 0)
	return int(errno)
}

//go:nosplit
func posixsubprocess_child_umask(mask int) {
	posixsubprocess_rawSyscall(posixsubprocess_umask_trampoline_addr, uintptr(mask), 0, 0)
}

//go:nosplit
func posixsubprocess_child_setsid() int {
	_, _, errno := posixsubprocess_rawSyscall(posixsubprocess_setsid_trampoline_addr, 0, 0, 0)
	return int(errno)
}

//go:nosplit
func posixsubprocess_child_setpgid(pid, pgid int) int {
	_, _, errno := posixsubprocess_rawSyscall(posixsubprocess_setpgid_trampoline_addr, uintptr(pid), uintptr(pgid), 0)
	return int(errno)
}

//go:nosplit
func posixsubprocess_child_setgroups(size int, groups *uint32) int {
	_, _, errno := posixsubprocess_rawSyscall(posixsubprocess_setgroups_trampoline_addr,
		uintptr(size), uintptr(unsafe.Pointer(groups)), 0)
	return int(errno)
}

//go:nosplit
func posixsubprocess_child_setregid(gid uint32) int {
	_, _, errno := posixsubprocess_rawSyscall(posixsubprocess_setregid_trampoline_addr, uintptr(gid), uintptr(gid), 0)
	return int(errno)
}

//go:nosplit
func posixsubprocess_child_setreuid(uid uint32) int {
	_, _, errno := posixsubprocess_rawSyscall(posixsubprocess_setreuid_trampoline_addr, uintptr(uid), uintptr(uid), 0)
	return int(errno)
}

//go:nosplit
func posixsubprocess_child_open(path *byte, flags int) (int, int) {
	r1, _, errno := posixsubprocess_rawSyscall(posixsubprocess_open_trampoline_addr,
		uintptr(unsafe.Pointer(path)), uintptr(flags), 0)
	return int(int32(r1)), int(errno)
}

//go:nosplit
func posixsubprocess_child_getdirentries64(fd int, buf []byte, basep *uintptr) (int, int) {
	r1, _, errno := posixsubprocess_rawSyscall6(posixsubprocess_getdirentries64_trampoline_addr,
		uintptr(fd), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), uintptr(unsafe.Pointer(basep)), 0, 0)
	return int(int32(r1)), int(errno)
}

// posixsubprocess_child_setrlimit_nofile sets RLIMIT_NOFILE, as
// syscall.forkAndExecInChild gives the child the limit Go found at
// start-up (fdlimit_unix.go). Errors are ignored, as there.
//
//go:nosplit
func posixsubprocess_child_setrlimit_nofile(lim *unix.Rlimit) {
	posixsubprocess_rawSyscall(posixsubprocess_setrlimit_trampoline_addr,
		uintptr(unix.RLIMIT_NOFILE), uintptr(unsafe.Pointer(lim)), 0)
}

//go:nosplit
func posixsubprocess_child_sigaction(sig int, act *sigaction_t) {
	posixsubprocess_rawSyscall(posixsubprocess_sigaction_trampoline_addr,
		uintptr(sig), uintptr(unsafe.Pointer(act)), 0)
}

// posixsubprocess_child_restore_signals is _Py_RestoreSignals: SIGPIPE,
// SIGXFZ and SIGXFSZ back to SIG_DFL. SIGXFZ is not defined on darwin.
//
//go:nosplit
func posixsubprocess_child_restore_signals() {
	act := sigaction_t{sa_handler: uintptr(SIG_DFL), sa_flags: SA_ONSTACK}
	posixsubprocess_child_sigaction(int(unix.SIGPIPE), &act)
	posixsubprocess_child_sigaction(int(unix.SIGXFSZ), &act)
}

var posixsubprocess_fd_dir = [8]byte{'/', 'd', 'e', 'v', '/', 'f', 'd', 0}

// posixsubprocess_close_open_fds closes every fd from fdstart upward
// except fdsToKeep, reading /dev/fd itself because readdir would allocate
// and lock. It falls back to closing every possible fd.
//
//go:nosplit
func posixsubprocess_close_open_fds(fdstart int, fdsToKeep []int, maxFD int, direntBuf []byte) {
	if posixsubprocess_close_open_fds_dev(fdstart, fdsToKeep, direntBuf) {
		return
	}
	for fd := fdstart; fd <= maxFD; fd++ {
		if !_is_fd_in_sorted_fd_sequence(fd, fdsToKeep) {
			posixsubprocess_child_close(fd)
		}
	}
}

// posixsubprocess_close_open_fds_dev is close_open_fds's /dev/fd path.
//
//go:nosplit
func posixsubprocess_close_open_fds_dev(fdstart int, fdsToKeep []int, buf []byte) bool {
	dirfd, errno := posixsubprocess_child_open(&posixsubprocess_fd_dir[0], unix.O_RDONLY)
	if errno != 0 {
		return false
	}
	var base uintptr
	ok := true
	for {
		n, errno := posixsubprocess_child_getdirentries64(dirfd, buf, &base)
		if errno != 0 {
			ok = false
			break
		}
		if n == 0 {
			break
		}
		for offset := 0; offset < n; {
			if offset+21 > n {
				break
			}
			reclen := int(*(*uint16)(unsafe.Pointer(&buf[offset+16])))
			namlen := int(*(*uint16)(unsafe.Pointer(&buf[offset+18])))
			if reclen <= 0 || offset+reclen > n || 21+namlen > reclen {
				break
			}
			fd := _pos_int_from_ascii(buf[offset+21 : offset+reclen])
			if fd != dirfd && fd >= fdstart && !_is_fd_in_sorted_fd_sequence(fd, fdsToKeep) {
				posixsubprocess_child_close(fd)
			}
			offset += reclen
		}
	}
	posixsubprocess_child_close(dirfd)
	return ok
}
