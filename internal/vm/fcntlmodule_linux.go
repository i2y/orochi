// The linux parts of fcntlmodule.go: the constants that all_ins adds (the
// values of linux's <fcntl.h>, <sys/file.h> and <linux/fs.h>, the same on
// x86-64 and arm64, as the headers of glibc 2.39 and Linux 6.8 (Ubuntu
// 24.04), which orochi's linux modules follow, define them: F_DUPFD_QUERY
// came in Linux 6.10; HAVE_STROPTS_H is not defined, as the C library of
// linux has had no <stropts.h> for a long time), and fcntl, ioctl and flock as
// system calls. They behave as the functions of the C library do, which is
// what Python programs on linux see; the behavior is that documented in
// fcntl(2), ioctl(2) and flock(2).

package vm

import (
	"unsafe"

	"golang.org/x/sys/unix"
)

// flock_t is <fcntl.h>'s struct flock.
type flock_t = unix.Flock_t

// The macros of <fcntl.h> and <sys/file.h> that fcntlmodule.go uses.
const (
	LOCK_SH = 1 // flock: shared lock
	LOCK_EX = 2 // flock: exclusive lock
	LOCK_NB = 4 // flock: do not block (or'ed with one of the others)
	LOCK_UN = 8 // flock: unlock

	F_GETLK  = 5
	F_SETLK  = 6
	F_SETLKW = 7

	F_SETLKW64   = 7
	F_OFD_SETLK  = 37
	F_OFD_SETLKW = 38

	F_GETOWN    = 9
	F_GETOWN_EX = 16

	F_RDLCK = 0 // record lock types of struct flock
	F_WRLCK = 1
	F_UNLCK = 2

	F_OWNER_TID  = 0 // the kinds of owner of struct f_owner_ex
	F_OWNER_PID  = 1
	F_OWNER_PGRP = 2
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
	{"F_OFD_SETLK", F_OFD_SETLK},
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
	type_ int32 // F_OWNER_TID, F_OWNER_PID or F_OWNER_PGRP
	pid   int32
}

// fcntl_result converts the outcome of the system call fcntl, ioctl or
// flock to the result of the C function: the value the kernel returned, or
// -1 with ts.errno set to the error.
func fcntl_result(ts *ThreadState, r1 uintptr, errno unix.Errno) int {
	if errno != 0 {
		ts.errno = int(errno)
		return -1
	}
	return int(int32(r1))
}

// fcntl_getown answers F_GETOWN as fcntl(2) describes it for the C library:
// the kernel's F_GETOWN returns a negative value for a process group, which
// is indistinguishable from an error for a group ID in the top range, so the
// owner is fetched with F_GETOWN_EX and returned as the process ID, or as the
// negated group ID for a process group; or -1 with ts.errno set.
func fcntl_getown(ts *ThreadState, fd int) int {
	var owner f_owner_ex
	_, _, errno := unix.Syscall(unix.SYS_FCNTL, uintptr(fd), F_GETOWN_EX, uintptr(unsafe.Pointer(&owner)))
	if errno != 0 {
		ts.errno = int(errno)
		return -1
	}
	if owner.type_ == F_OWNER_PGRP {
		return int(-owner.pid)
	}
	return int(owner.pid)
}

// fcntl behaves as the C function fcntl with an integer argument: the
// result of the system call, or -1 with ts.errno set; F_GETOWN is made
// by fcntl_getown. orochi does not cancel threads, so the commands that may
// block (F_SETLKW and its variants) need no treatment of their own. The
// argument is passed zero-extended from 32 bits, as a C caller passing an
// int in a variadic position leaves it.
func fcntl(ts *ThreadState, fd int, cmd int, arg int) int {
	if sandboxRecords(ts, uint64(cmd)) {
		return -1
	}
	if cmd == F_GETOWN {
		return fcntl_getown(ts, fd)
	}
	r1, _, errno := unix.Syscall(unix.SYS_FCNTL, uintptr(fd), uintptr(cmd), uintptr(uint32(arg)))
	return fcntl_result(ts, r1, errno)
}

// fcntl_ptr is fcntl with a pointer argument.
func fcntl_ptr(ts *ThreadState, fd int, cmd int, arg unsafe.Pointer) int {
	if sandboxRecords(ts, uint64(cmd)) {
		return -1
	}
	if cmd == F_GETOWN {
		return fcntl_getown(ts, fd)
	}
	r1, _, errno := unix.Syscall(unix.SYS_FCNTL, uintptr(fd), uintptr(cmd), uintptr(arg))
	return fcntl_result(ts, r1, errno)
}

// ioctl behaves as the C function ioctl with an integer argument: the
// result of the system call, or -1 with ts.errno set. The argument is
// zero-extended as for fcntl.
func ioctl(ts *ThreadState, fd int, request uint64, arg int) int {
	if sandboxRecords(ts, request) {
		return -1
	}
	r1, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), uintptr(request), uintptr(uint32(arg)))
	return fcntl_result(ts, r1, errno)
}

// ioctl_ptr is ioctl with a pointer argument.
func ioctl_ptr(ts *ThreadState, fd int, request uint64, arg unsafe.Pointer) int {
	if sandboxRecords(ts, request) {
		return -1
	}
	r1, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), uintptr(request), uintptr(arg))
	return fcntl_result(ts, r1, errno)
}

// flock behaves as the C function flock, which is the system call: 0, or -1
// with ts.errno set.
func flock(ts *ThreadState, fd int, operation int) int {
	return posix_result(ts, unix.Flock(fd, operation))
}
