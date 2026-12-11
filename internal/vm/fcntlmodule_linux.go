// The linux parts of fcntlmodule.go: the constants that all_ins adds, from
// the headers of linux (glibc 2.42's <fcntl.h> and <sys/file.h> with
// _GNU_SOURCE, the kernel's <linux/fs.h>; HAVE_STROPTS_H is not defined,
// glibc having no <stropts.h> since 2.30), the same on x86-64 and arm64,
// and the C library's fcntl, ioctl and flock, translated from glibc 2.42
// for 64-bit linux (sysdeps/unix/sysv/linux/fcntl64.c, fcntl_nocancel.c,
// ioctl.c) to system calls.

package vm

import (
	"unsafe"

	"golang.org/x/sys/unix"
)

// flock_t is <fcntl.h>'s struct flock.
type flock_t = unix.Flock_t

// The macros of <fcntl.h> and <sys/file.h> that fcntlmodule.go uses, and
// those of glibc's fcntl.
const (
	LOCK_SH = 1 /* Shared lock.  */
	LOCK_EX = 2 /* Exclusive lock.  */
	LOCK_NB = 4 /* Or'd with one of the above to prevent blocking.  */
	LOCK_UN = 8 /* Remove lock.  */

	F_GETLK  = 5 /* Get record locking info.  */
	F_SETLK  = 6 /* Set record locking info (non-blocking).  */
	F_SETLKW = 7 /* Set record locking info (blocking).  */

	F_SETLKW64   = 7
	F_OFD_SETLKW = 38

	F_GETOWN    = 9
	F_GETOWN_EX = 16

	F_RDLCK = 0 /* Read lock.  */
	F_WRLCK = 1 /* Write lock.  */
	F_UNLCK = 2 /* Remove lock.  */

	F_OWNER_TID  = 0 /* Kernel thread.  */
	F_OWNER_PID  = 1 /* Process.  */
	F_OWNER_PGRP = 2 /* Process group.  */
	F_OWNER_GID  = F_OWNER_PGRP
)

// fcntl_constant is a constant that all_ins adds.
type fcntl_constant struct {
	name  string
	value int64
}

// fcntl_all_ins_constants are the macros of all_ins that linux's headers
// define, in the order of all_ins, with their values.
var fcntl_all_ins_constants = []fcntl_constant{
	{"LOCK_SH", LOCK_SH},
	{"LOCK_EX", LOCK_EX},
	{"LOCK_NB", LOCK_NB},
	{"LOCK_UN", LOCK_UN},
	/* GNU extensions, as of glibc 2.2.4 */
	{"LOCK_MAND", 32},
	{"LOCK_READ", 64},
	{"LOCK_WRITE", 128},
	{"LOCK_RW", 192},
	{"F_DUPFD", 0},
	{"F_DUPFD_CLOEXEC", 1030},
	{"F_GETFD", 1},
	{"F_SETFD", 2},
	{"F_GETFL", 3},
	{"F_SETFL", 4},
	{"F_GETLK", F_GETLK},
	{"F_SETLK", F_SETLK},
	{"F_SETLKW", F_SETLKW},
	{"F_OFD_GETLK", 36},
	{"F_OFD_SETLK", 37},
	{"F_OFD_SETLKW", F_OFD_SETLKW},
	{"F_GETOWN", F_GETOWN},
	{"F_SETOWN", 8},
	{"F_GETSIG", 11},
	{"F_SETSIG", 10},
	{"F_RDLCK", F_RDLCK},
	{"F_WRLCK", F_WRLCK},
	{"F_UNLCK", F_UNLCK},
	/* LFS constants */
	{"F_GETLK64", 5},
	{"F_SETLK64", 6},
	{"F_SETLKW64", F_SETLKW64},
	/* GNU extensions, as of glibc 2.2.4. */
	{"FASYNC", 020000}, // O_ASYNC
	{"F_SETLEASE", 1024},
	{"F_GETLEASE", 1025},
	{"F_NOTIFY", 1026},
	{"F_DUPFD_QUERY", 1027},
	/* Old BSD flock(). */
	{"F_EXLCK", 4},
	{"F_SHLCK", 8},
	/* Linux specifics */
	{"F_SETPIPE_SZ", 1031},
	{"F_GETPIPE_SZ", 1032},
	{"FICLONE", 0x40049409},      // _IOW(0x94, 9, int)
	{"FICLONERANGE", 0x4020940d}, // _IOW(0x94, 13, struct file_clone_range)
	// since Linux 2.6.32
	{"F_GETOWN_EX", F_GETOWN_EX},
	{"F_SETOWN_EX", 15},
	{"F_OWNER_TID", F_OWNER_TID},
	{"F_OWNER_PID", F_OWNER_PID},
	{"F_OWNER_PGRP", F_OWNER_PGRP},
	// since Linux 4.13
	{"F_GET_RW_HINT", 1035},
	{"F_SET_RW_HINT", 1036},
	{"F_GET_FILE_RW_HINT", 1037},
	{"F_SET_FILE_RW_HINT", 1038},
	{"RWH_WRITE_LIFE_NOT_SET", 0},
	{"RWH_WRITE_LIFE_NONE", 1},
	{"RWH_WRITE_LIFE_SHORT", 2},
	{"RWH_WRITE_LIFE_MEDIUM", 3},
	{"RWH_WRITE_LIFE_LONG", 4},
	{"RWH_WRITE_LIFE_EXTREME", 5},
	/* For F_{GET|SET}FL */
	{"FD_CLOEXEC", 1},
	/* For F_NOTIFY */
	{"DN_ACCESS", 0x00000001},
	{"DN_MODIFY", 0x00000002},
	{"DN_CREATE", 0x00000004},
	{"DN_DELETE", 0x00000008},
	{"DN_RENAME", 0x00000010},
	{"DN_ATTRIB", 0x00000020},
	{"DN_MULTISHOT", 0x80000000}, // an unsigned int: positive as a long
	/* Linux: file sealing for memfd_create() */
	{"F_ADD_SEALS", 1033},
	{"F_GET_SEALS", 1034},
	{"F_SEAL_SEAL", 0x0001},
	{"F_SEAL_SHRINK", 0x0002},
	{"F_SEAL_GROW", 0x0004},
	{"F_SEAL_WRITE", 0x0008},
	{"F_SEAL_FUTURE_WRITE", 0x0010},
}

// f_owner_ex is <fcntl.h>'s struct f_owner_ex.
type f_owner_ex struct {
	type_ int32 // enum __pid_type
	pid   int32
}

// fcntl_result returns the result of the system call fcntl or ioctl:
// r1, or -1 with ts.errno set (glibc's INLINE_SYSCALL_CALL).
func fcntl_result(ts *ThreadState, r1 uintptr, errno unix.Errno) int {
	if errno != 0 {
		ts.errno = int(errno)
		return -1
	}
	return int(int32(r1))
}

// fcntl_getown is the F_GETOWN case of glibc's
// __fcntl64_nocancel_adjusted: the owner of fd, from F_GETOWN_EX, as a
// process ID, or as the negated ID of a process group; or -1 with ts.errno
// set.
func fcntl_getown(ts *ThreadState, fd int) int {
	var fex f_owner_ex
	_, _, errno := unix.Syscall(unix.SYS_FCNTL, uintptr(fd), F_GETOWN_EX, uintptr(unsafe.Pointer(&fex)))
	if errno == 0 {
		if fex.type_ == F_OWNER_GID {
			return int(-fex.pid)
		}
		return int(fex.pid)
	}
	ts.errno = int(errno)
	return -1
}

// fcntl is glibc's fcntl (__libc_fcntl64) with an int arg: the result of
// the system call, or -1 with ts.errno set. F_SETLKW, F_SETLKW64 and
// F_OFD_SETLKW are cancellation points (SYSCALL_CANCEL), the other
// commands are __fcntl64_nocancel_adjusted's, which makes F_GETOWN
// F_GETOWN_EX. orochi: orochi does not cancel threads; glibc reads its
// varargs as a pointer, whose upper bits the compilers zero when they pass
// an int, as here.
func fcntl(ts *ThreadState, fd int, cmd int, arg int) int {
	if cmd == F_SETLKW || cmd == F_SETLKW64 || cmd == F_OFD_SETLKW {
		r1, _, errno := unix.Syscall(unix.SYS_FCNTL, uintptr(fd), uintptr(cmd), uintptr(uint32(arg)))
		return fcntl_result(ts, r1, errno)
	}
	if cmd == F_GETOWN {
		return fcntl_getown(ts, fd)
	}
	r1, _, errno := unix.Syscall(unix.SYS_FCNTL, uintptr(fd), uintptr(cmd), uintptr(uint32(arg)))
	return fcntl_result(ts, r1, errno)
}

// fcntl_ptr is glibc's fcntl (__libc_fcntl64, see fcntl) with a pointer
// arg.
func fcntl_ptr(ts *ThreadState, fd int, cmd int, arg unsafe.Pointer) int {
	if cmd == F_SETLKW || cmd == F_SETLKW64 || cmd == F_OFD_SETLKW {
		r1, _, errno := unix.Syscall(unix.SYS_FCNTL, uintptr(fd), uintptr(cmd), uintptr(arg))
		return fcntl_result(ts, r1, errno)
	}
	if cmd == F_GETOWN {
		return fcntl_getown(ts, fd)
	}
	r1, _, errno := unix.Syscall(unix.SYS_FCNTL, uintptr(fd), uintptr(cmd), uintptr(arg))
	return fcntl_result(ts, r1, errno)
}

// ioctl is glibc's ioctl with an int arg: the result of the system call,
// or -1 with ts.errno set. orochi: as for fcntl, the int is zero-extended.
func ioctl(ts *ThreadState, fd int, request uint64, arg int) int {
	r1, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), uintptr(request), uintptr(uint32(arg)))
	return fcntl_result(ts, r1, errno)
}

// ioctl_ptr is glibc's ioctl with a pointer arg.
func ioctl_ptr(ts *ThreadState, fd int, request uint64, arg unsafe.Pointer) int {
	r1, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), uintptr(request), uintptr(arg))
	return fcntl_result(ts, r1, errno)
}

// flock is glibc's flock, the system call: 0, or -1 with ts.errno set.
func flock(ts *ThreadState, fd int, operation int) int {
	return posix_result(ts, unix.Flock(fd, operation))
}
