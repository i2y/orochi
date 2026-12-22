// The darwin parts of fcntlmodule.go: the constants that all_ins adds, from
// the headers of darwin (<sys/fcntl.h> and <sys/file.h> of the macOS SDK),
// and the C library's fcntl, ioctl and flock. fcntl and ioctl are called
// through trampolines (fcntlmodule_darwin.s), as golang.org/x/sys/unix calls
// the C library, with their third argument (an int or a pointer) where C
// passes the varargs; flock is golang.org/x/sys/unix's, which calls the C
// library's.

package vm

import (
	"unsafe"

	"golang.org/x/sys/unix"
)

// flock_t is <sys/fcntl.h>'s struct flock.
type flock_t = unix.Flock_t

// The macros of <sys/fcntl.h> and <sys/file.h> that fcntlmodule.go uses.
const (
	LOCK_SH = 0x01 /* shared file lock */
	LOCK_EX = 0x02 /* exclusive file lock */
	LOCK_NB = 0x04 /* don't block when locking */
	LOCK_UN = 0x08 /* unlock file */

	F_SETLK  = 8 /* set record locking information */
	F_SETLKW = 9 /* F_SETLK; wait if blocked */

	F_OFD_SETLK  = 90 /* Acquire or release open file description lock */
	F_OFD_SETLKW = 91 /* (as F_OFD_SETLK but blocking if conflicting lock) */

	F_RDLCK = 1 /* shared or read lock */
	F_UNLCK = 2 /* unlock */
	F_WRLCK = 3 /* exclusive or write lock */
)

// fcntl_constant is a constant that all_ins adds.
type fcntl_constant struct {
	name  string
	value int64
}

// fcntl_all_ins_constants are the macros of all_ins that darwin's headers
// define, in the order of all_ins, with their values.
var fcntl_all_ins_constants = []fcntl_constant{
	{"LOCK_SH", LOCK_SH},
	{"LOCK_EX", LOCK_EX},
	{"LOCK_NB", LOCK_NB},
	{"LOCK_UN", LOCK_UN},
	{"F_DUPFD", 0},
	{"F_DUPFD_CLOEXEC", 67},
	{"F_GETFD", 1},
	{"F_SETFD", 2},
	{"F_GETFL", 3},
	{"F_SETFL", 4},
	{"F_GETLK", 7},
	{"F_SETLK", F_SETLK},
	{"F_SETLKW", F_SETLKW},
	{"F_OFD_GETLK", 92},
	{"F_OFD_SETLK", F_OFD_SETLK},
	{"F_OFD_SETLKW", F_OFD_SETLKW},
	{"F_GETOWN", 5},
	{"F_SETOWN", 6},
	{"F_GETPATH", 50},
	{"F_RDLCK", F_RDLCK},
	{"F_WRLCK", F_WRLCK},
	{"F_UNLCK", F_UNLCK},
	/* GNU extensions, as of glibc 2.2.4. */
	{"FASYNC", 0x40}, // O_ASYNC
	{"F_SETLEASE", 106},
	{"F_GETLEASE", 107},
	/* OS X specifics */
	{"F_FULLFSYNC", 51},
	{"F_NOCACHE", 48},
	/* FreeBSD specifics */
	{"F_RDAHEAD", 45},
	/* NetBSD specifics */
	{"F_GETNOSIGPIPE", 74},
	{"F_SETNOSIGPIPE", 73},
	/* For F_{GET|SET}FL */
	{"FD_CLOEXEC", 1},
}

// The C library functions called through trampolines
// (fcntlmodule_darwin.s), with posix_syscall (posixmodule_darwin.go).

var fcntl_fcntl_trampoline_addr uintptr

//go:cgo_import_dynamic fcntl_libc_fcntl fcntl "/usr/lib/libSystem.B.dylib"

var fcntl_ioctl_trampoline_addr uintptr

//go:cgo_import_dynamic fcntl_libc_ioctl ioctl "/usr/lib/libSystem.B.dylib"

// fcntl is the C library's fcntl(fd, cmd, arg) with an int arg: its
// result, or -1 with ts.errno set. orochi: the int goes in the 8 bytes of
// its varargs slot zero-extended; fcntl reads the int of the commands that
// take one.
func fcntl(ts *ThreadState, fd int, cmd int, arg int) int {
	if sandboxRecords(ts, uint64(cmd)) {
		return -1
	}
	r1, _, errno := posix_syscall(fcntl_fcntl_trampoline_addr, uintptr(fd), uintptr(cmd), uintptr(uint32(arg)))
	if int32(r1) == -1 {
		ts.errno = int(errno)
		return -1
	}
	return int(int32(r1))
}

// fcntl_ptr is the C library's fcntl(fd, cmd, arg) with a pointer arg:
// its result, or -1 with ts.errno set.
func fcntl_ptr(ts *ThreadState, fd int, cmd int, arg unsafe.Pointer) int {
	if sandboxRecords(ts, uint64(cmd)) {
		return -1
	}
	r1, _, errno := posix_syscall(fcntl_fcntl_trampoline_addr, uintptr(fd), uintptr(cmd), uintptr(arg))
	if int32(r1) == -1 {
		ts.errno = int(errno)
		return -1
	}
	return int(int32(r1))
}

// ioctl is the C library's ioctl(fd, request, arg) with an int arg: its
// result, or -1 with ts.errno set. orochi: the int goes in the 8 bytes of
// its varargs slot zero-extended.
func ioctl(ts *ThreadState, fd int, request uint64, arg int) int {
	if sandboxRecords(ts, request) {
		return -1
	}
	r1, _, errno := posix_syscall(fcntl_ioctl_trampoline_addr, uintptr(fd), uintptr(request), uintptr(uint32(arg)))
	if int32(r1) == -1 {
		ts.errno = int(errno)
		return -1
	}
	return int(int32(r1))
}

// ioctl_ptr is the C library's ioctl(fd, request, arg) with a pointer arg:
// its result, or -1 with ts.errno set.
func ioctl_ptr(ts *ThreadState, fd int, request uint64, arg unsafe.Pointer) int {
	if sandboxRecords(ts, request) {
		return -1
	}
	r1, _, errno := posix_syscall(fcntl_ioctl_trampoline_addr, uintptr(fd), uintptr(request), uintptr(arg))
	if int32(r1) == -1 {
		ts.errno = int(errno)
		return -1
	}
	return int(int32(r1))
}

// flock is the C library's flock: 0, or -1 with ts.errno set.
func flock(ts *ThreadState, fd int, operation int) int {
	return posix_result(ts, unix.Flock(fd, operation))
}
