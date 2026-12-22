// The darwin parts of posixmodule.go and bootstrap_hash.go: what CPython
// 3.15.3's Modules/posixmodule.c and Python/bootstrap_hash.c get from the
// configuration (pyconfig.h) and the headers of darwin, and the C library
// functions they call that golang.org/x/sys/unix does not provide (or
// provides differently), called through trampolines (posixmodule_darwin.s)
// as that package calls the C library.

package vm

import (
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The platform macros posixmodule.c tests.
const (
	__APPLE__ = true
	__linux__ = false
)

// The configuration of darwin (pyconfig.h) that posixmodule.go tests.
const (
	HAVE_LCHMOD   = true
	HAVE_DUP3     = false // and no F_DUP2FD_CLOEXEC
	HAVE_PIPE2    = false
	HAVE_GETLOGIN = true // with HAVE_GETLOGIN_R and HAVE_MAXLOGNAME
	HAVE_OPENPTY  = true
	HAVE_CLEARENV = false
	HAVE_STATX    = false
)

// The random functions of the C library (pyconfig.h), for
// bootstrap_hash.go.
const (
	HAVE_GETRANDOM  = false
	HAVE_GETENTROPY = true
)

// GRND_NONBLOCK is linux's (<linux/random.h>), for the getrandom stand-in.
const GRND_NONBLOCK = 0x0001

// The fields of struct stat (pyconfig.h).
const (
	HAVE_STRUCT_STAT_ST_BLKSIZE   = 1
	HAVE_STRUCT_STAT_ST_BLOCKS    = 1
	HAVE_STRUCT_STAT_ST_RDEV      = 1
	HAVE_STRUCT_STAT_ST_FLAGS     = 1
	HAVE_STRUCT_STAT_ST_GEN       = 1
	HAVE_STRUCT_STAT_ST_BIRTHTIME = 1
)

// STRUCT_STAT is struct stat (64-bit inodes).
type STRUCT_STAT = unix.Stat_t

// st_gen returns st->st_gen.
func st_gen(st *STRUCT_STAT) uint32 { return st.Gen }

// st_flags returns st->st_flags.
func st_flags(st *STRUCT_STAT) uint32 { return st.Flags }

// st_birthtimespec returns st->st_birthtimespec.
func st_birthtimespec(st *STRUCT_STAT) unix.Timespec { return st.Btim }

// dev_t is <sys/types.h>'s dev_t.
type dev_t = int32

// NODEV is <sys/param.h>'s NODEV (have_NODEV: it is defined).
const NODEV = dev_t(-1)
const have_NODEV = true

// dev_major, dev_minor and dev_makedev are <sys/types.h>'s major, minor
// and makedev (HAVE_DEVICE_MACROS).
func dev_major(dev dev_t) uint32           { return (uint32(dev) >> 24) & 0xff }
func dev_minor(dev dev_t) uint32           { return uint32(dev & 0xffffff) }
func dev_makedev(major, minor dev_t) dev_t { return major<<24 | minor }

// _PyLong_FromDev returns the int of the device number dev.
func _PyLong_FromDev(dev dev_t) Value {
	// NODEV
	if dev == NODEV {
		return PyLong_FromLongLong(int64(dev))
	}
	return PyLong_FromUnsignedLongLong(uint64(dev))
}

// getlogin_name_size is the size of os.getlogin's buffer: MAXLOGNAME + 1
// (HAVE_MAXLOGNAME; <sys/param.h>'s MAXLOGNAME is 255).
const getlogin_name_size = 255 + 1

// posix_DIRBLKSIZ is the size of the buffer of a directory stream.
// orochi: Apple's Libc sizes it from the file system; any size that
// holds an entry (struct dirent, 1048 bytes) reads the same entries.
const posix_DIRBLKSIZ = 8192

// The C library functions called through trampolines (posixmodule_darwin.s)
// with the functions of the runtime that golang.org/x/sys/unix calls them
// with: posix_syscall and posix_syscall6 return errno when the result is
// -1, posix_syscallPtr when it is NULL.

//go:linkname posix_syscall syscall.syscall
func posix_syscall(fn, a1, a2, a3 uintptr) (r1, r2 uintptr, err syscall.Errno)

//go:linkname posix_syscall6 syscall.syscall6
func posix_syscall6(fn, a1, a2, a3, a4, a5, a6 uintptr) (r1, r2 uintptr, err syscall.Errno)

//go:linkname posix_syscallPtr syscall.syscallPtr
func posix_syscallPtr(fn, a1, a2, a3 uintptr) (r1, r2 uintptr, err syscall.Errno)

var posix_getcwd_trampoline_addr uintptr

//go:cgo_import_dynamic posix_libc_getcwd getcwd "/usr/lib/libSystem.B.dylib"

var posix_lchmod_trampoline_addr uintptr

//go:cgo_import_dynamic posix_libc_lchmod lchmod "/usr/lib/libSystem.B.dylib"

var posix_mkfifoat_trampoline_addr uintptr

//go:cgo_import_dynamic posix_libc_mkfifoat mkfifoat "/usr/lib/libSystem.B.dylib"

var posix_mknodat_trampoline_addr uintptr

//go:cgo_import_dynamic posix_libc_mknodat mknodat "/usr/lib/libSystem.B.dylib"

var posix_futimens_trampoline_addr uintptr

//go:cgo_import_dynamic posix_libc_futimens futimens "/usr/lib/libSystem.B.dylib"

var posix_getdirentries64_trampoline_addr uintptr

//go:cgo_import_dynamic posix_libc___getdirentries64 __getdirentries64 "/usr/lib/libSystem.B.dylib"

var posix_uname_trampoline_addr uintptr

//go:cgo_import_dynamic posix_libc_uname uname "/usr/lib/libSystem.B.dylib"

var posix_getgroups_trampoline_addr uintptr

// orochi: CPython is built with _DARWIN_C_SOURCE, whose getgroups is
// getgroups$DARWIN_EXTSN: it returns all the groups of the user, where
// getgroups returns at most 16.
//
//go:cgo_import_dynamic posix_libc_getgroups getgroups$DARWIN_EXTSN "/usr/lib/libSystem.B.dylib"

var posix_getlogin_r_trampoline_addr uintptr

//go:cgo_import_dynamic posix_libc_getlogin_r getlogin_r "/usr/lib/libSystem.B.dylib"

var posix_getloadavg_trampoline_addr uintptr

//go:cgo_import_dynamic posix_libc_getloadavg getloadavg "/usr/lib/libSystem.B.dylib"

var posix_fcopyfile_trampoline_addr uintptr

//go:cgo_import_dynamic posix_libc_fcopyfile fcopyfile "/usr/lib/libSystem.B.dylib"

var posix_sysconf_trampoline_addr uintptr

//go:cgo_import_dynamic posix_libc_sysconf sysconf "/usr/lib/libSystem.B.dylib"

var posix_getentropy_trampoline_addr uintptr

//go:cgo_import_dynamic posix_libc_getentropy getentropy "/usr/lib/libSystem.B.dylib"

var posix_waitid_trampoline_addr uintptr

//go:cgo_import_dynamic posix_libc_waitid waitid "/usr/lib/libSystem.B.dylib"

// lchmod is the C library's lchmod: 0, or -1 with ts.errno set.
func lchmod(ts *ThreadState, path string, mode uint32) int {
	p, err := unix.BytePtrFromString(path)
	if err != nil {
		ts.errno = posix_errno(err)
		return -1
	}
	r1, _, errno := posix_syscall(posix_lchmod_trampoline_addr, uintptr(unsafe.Pointer(p)), uintptr(mode), 0)
	if int32(r1) == -1 {
		ts.errno = int(errno)
		return -1
	}
	return 0
}

// posix_mknod is the C library's mknod: 0, or -1 with ts.errno set.
func posix_mknod(ts *ThreadState, path string, mode uint32, dev dev_t) int {
	return posix_result(ts, unix.Mknod(path, mode, int(dev)))
}

// posix_mkfifoat is the C library's mkfifoat: 0, or -1 with ts.errno set.
func posix_mkfifoat(ts *ThreadState, dirfd int, path string, mode uint32) int {
	p, err := unix.BytePtrFromString(path)
	if err != nil {
		ts.errno = posix_errno(err)
		return -1
	}
	r1, _, errno := posix_syscall(posix_mkfifoat_trampoline_addr, uintptr(dirfd), uintptr(unsafe.Pointer(p)), uintptr(mode))
	if int32(r1) == -1 {
		ts.errno = int(errno)
		return -1
	}
	return 0
}

// posix_mknodat is the C library's mknodat: 0, or -1 with ts.errno set.
func posix_mknodat(ts *ThreadState, dirfd int, path string, mode uint32, dev dev_t) int {
	p, err := unix.BytePtrFromString(path)
	if err != nil {
		ts.errno = posix_errno(err)
		return -1
	}
	r1, _, errno := posix_syscall6(posix_mknodat_trampoline_addr, uintptr(dirfd), uintptr(unsafe.Pointer(p)), uintptr(mode), uintptr(dev), 0, 0)
	if int32(r1) == -1 {
		ts.errno = int(errno)
		return -1
	}
	return 0
}

// fcopyfile is the C library's fcopyfile(in_fd, out_fd, NULL, flags): 0,
// or -1 with ts.errno set.
func fcopyfile(ts *ThreadState, in_fd int, out_fd int, flags int) int {
	r1, _, errno := posix_syscall6(posix_fcopyfile_trampoline_addr, uintptr(in_fd), uintptr(out_fd), 0, uintptr(flags), 0, 0)
	if int32(r1) == -1 {
		ts.errno = int(errno)
		return -1
	}
	return 0
}

// fchmodat is the C library's fchmodat: 0, or -1 with ts.errno set.
func fchmodat(ts *ThreadState, dirfd int, path string, mode uint32, flags int) int {
	return posix_result(ts, unix.Fchmodat(dirfd, path, mode, flags))
}

// futimens is the C library's futimens (times nil is now): 0, or -1 with
// ts.errno set.
func futimens(ts *ThreadState, fd int, times *[2]unix.Timespec) int {
	r1, _, errno := posix_syscall(posix_futimens_trampoline_addr, uintptr(fd), uintptr(unsafe.Pointer(times)), 0)
	if int32(r1) == -1 {
		ts.errno = int(errno)
		return -1
	}
	return 0
}

// getcwd is the C library's getcwd: the current working directory in buf,
// as a C string without its NUL, or nil with ts.errno set (ERANGE when
// buf is too small). orochi: golang.org/x/sys/unix's Getcwd reports no
// error on darwin (it checks for -1 where getcwd returns NULL).
func getcwd(ts *ThreadState, buf []byte) []byte {
	r1, _, errno := posix_syscallPtr(posix_getcwd_trampoline_addr, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0)
	if r1 == 0 {
		ts.errno = int(errno)
		return nil
	}
	return []byte(charbuf_str(buf))
}

// libc_getwd returns the current working directory. orochi: syscall.Getwd
// reports no error on darwin, as unix.Getcwd: it returned a path for a
// directory that was removed.
func libc_getwd() (string, error) {
	var buf [unix.PathMax]byte
	r1, _, errno := posix_syscallPtr(posix_getcwd_trampoline_addr, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0)
	if r1 == 0 {
		return "", errno
	}
	return charbuf_str(buf[:]), nil
}

// fdopendir_check is what fdopendir checks of fd besides being a
// directory: nothing on darwin.
func fdopendir_check(ts *ThreadState, fd int) int {
	return 0
}

// posix_getdents reads the next entries of the directory fd into buf with
// __getdirentries64 (as Apple's readdir does), *basep holding the
// position: the number of bytes read, 0 at the end, or -1 with ts.errno
// set.
func posix_getdents(ts *ThreadState, fd int, buf []byte, basep *uintptr) int {
	r1, _, errno := posix_syscall6(posix_getdirentries64_trampoline_addr, uintptr(fd),
		uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), uintptr(unsafe.Pointer(basep)), 0, 0)
	if int64(r1) == -1 {
		ts.errno = int(errno)
		return -1
	}
	return int(r1)
}

// posix_parse_dirent returns the length of the struct dirent at the start
// of b and its fields, or 0 for a record that does not fit in b.
func posix_parse_dirent(b []byte) (int, posix_dirent) {
	// struct dirent (__DARWIN_64_BIT_INO_T): d_ino (8 bytes), d_seekoff
	// (8), d_reclen (2), d_namlen (2), d_type (1), d_name (1024).
	if len(b) < 21 {
		return 0, posix_dirent{}
	}
	reclen := int(*(*uint16)(unsafe.Pointer(&b[16])))
	namlen := int(*(*uint16)(unsafe.Pointer(&b[18])))
	if reclen <= 0 || reclen > len(b) || 21+namlen > reclen {
		return 0, posix_dirent{}
	}
	return reclen, posix_dirent{
		d_ino:  *(*uint64)(unsafe.Pointer(&b[0])),
		d_type: b[20],
		d_name: string(b[21 : 21+namlen]),
	}
}

// posix_readdir_skip reports whether readdir skips ep: an entry whose
// inode is 0, or a whiteout, as opendir and fdopendir ask with DTF_HIDEW.
func posix_readdir_skip(ep *posix_dirent) bool {
	return ep.d_ino == 0 || ep.d_type == unix.DT_WHT
}

// uname is the C library's uname: 0, or -1 with ts.errno set.
func uname(ts *ThreadState, name *unix.Utsname) int {
	r1, _, errno := posix_syscall(posix_uname_trampoline_addr, uintptr(unsafe.Pointer(name)), 0, 0)
	if int32(r1) == -1 {
		ts.errno = int(errno)
		return -1
	}
	return 0
}

// getgroups is the C library's getgroups: the number of groups (stored in
// grouplist when gidsetsize is not 0), or -1 with ts.errno set.
func getgroups(ts *ThreadState, gidsetsize int, grouplist []uint32) int {
	var p unsafe.Pointer
	if len(grouplist) > 0 {
		p = unsafe.Pointer(&grouplist[0])
	}
	r1, _, errno := posix_syscall(posix_getgroups_trampoline_addr, uintptr(gidsetsize), uintptr(p), 0)
	if int32(r1) == -1 {
		ts.errno = int(errno)
		return -1
	}
	return int(int32(r1))
}

// getlogin_r is the C library's getlogin_r: 0 with the login name in
// name, or an error number.
func getlogin_r(name []byte) int {
	r1, _, _ := posix_syscall(posix_getlogin_r_trampoline_addr, uintptr(unsafe.Pointer(&name[0])), uintptr(len(name)), 0)
	return int(int32(r1))
}

// getloadavg is the C library's getloadavg: the number of samples stored
// in loadavg (at most nelem), or -1.
func getloadavg(loadavg []float64, nelem int) int {
	r1, _, _ := posix_syscall(posix_getloadavg_trampoline_addr, uintptr(unsafe.Pointer(&loadavg[0])), uintptr(nelem), 0)
	return int(int32(r1))
}

// _SC_NPROCESSORS_ONLN is <unistd.h>'s.
const _SC_NPROCESSORS_ONLN = 58

// sysconf_SC_NPROCESSORS_ONLN is the C library's
// sysconf(_SC_NPROCESSORS_ONLN): the number of processors online, or -1.
func sysconf_SC_NPROCESSORS_ONLN() int {
	r1, _, _ := posix_syscall(posix_sysconf_trampoline_addr, _SC_NPROCESSORS_ONLN, 0, 0)
	return int(int64(r1))
}

// getentropy is the C library's getentropy (at most 256 bytes): 0, or -1
// with ts.errno set.
func getentropy(ts *ThreadState, buffer []byte) int {
	r1, _, errno := posix_syscall(posix_getentropy_trampoline_addr, uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)), 0)
	if int32(r1) == -1 {
		ts.errno = int(errno)
		return -1
	}
	return 0
}

// getrandom stands for linux's getrandom, which darwin lacks
// (HAVE_GETRANDOM is false, so nothing calls it): -1 with ts.errno ENOSYS.
func getrandom(ts *ThreadState, buf []byte, flags int) int {
	ts.errno = int(unix.ENOSYS)
	return -1
}

// dup2 is the C library's dup2: fd2, or -1 with ts.errno set.
func dup2(ts *ThreadState, fd int, fd2 int) int {
	if err := unix.Dup2(fd, fd2); err != nil {
		ts.errno = posix_errno(err)
		return -1
	}
	return fd2
}

// dup3 stands for linux's dup3, which darwin lacks (HAVE_DUP3 is false,
// so nothing calls it): -1 with ts.errno ENOSYS.
func dup3(ts *ThreadState, fd int, fd2 int, flags int) int {
	ts.errno = int(unix.ENOSYS)
	return -1
}

// pipe2 stands for linux's pipe2, which darwin lacks (HAVE_PIPE2 is
// false, so nothing calls it): -1 with ts.errno ENOSYS.
func pipe2(ts *ThreadState, fds []int, flags int) int {
	ts.errno = int(unix.ENOSYS)
	return -1
}

/* The wait status macros of <sys/wait.h>. */

func _WSTATUS(x int) int { return x & 0177 }

const _WSTOPPED = 0177 /* _WSTATUS if process is stopped */

func WEXITSTATUS(x int) int { return (x >> 8) & 0x000000ff }
func WSTOPSIG(x int) int    { return x >> 8 }
func WIFCONTINUED(x int) int {
	return b2i(_WSTATUS(x) == _WSTOPPED && WSTOPSIG(x) == 0x13)
}
func WIFSTOPPED(x int) int {
	return b2i(_WSTATUS(x) == _WSTOPPED && WSTOPSIG(x) != 0x13)
}
func WIFEXITED(x int) int   { return b2i(_WSTATUS(x) == 0) }
func WIFSIGNALED(x int) int { return b2i(_WSTATUS(x) != _WSTOPPED && _WSTATUS(x) != 0) }
func WTERMSIG(x int) int    { return _WSTATUS(x) }
func WCOREDUMP(x int) int   { return x & 0200 /* WCOREFLAG */ }

// all_ins_constants are the constants all_ins adds on darwin, with the
// values of its headers (those of golang.org/x/sys/unix where it has
// them), in C's order.
var all_ins_constants = []posix_int_constant{
	{"F_OK", unix.F_OK},
	{"R_OK", unix.R_OK},
	{"W_OK", unix.W_OK},
	{"X_OK", unix.X_OK},
	{"NGROUPS_MAX", 16},
	{"TMP_MAX", 308915776},
	{"WCONTINUED", unix.WCONTINUED},
	{"WNOHANG", unix.WNOHANG},
	{"WUNTRACED", unix.WUNTRACED},
	{"O_RDONLY", unix.O_RDONLY},
	{"O_WRONLY", unix.O_WRONLY},
	{"O_RDWR", unix.O_RDWR},
	{"O_NDELAY", unix.O_NDELAY},
	{"O_NONBLOCK", unix.O_NONBLOCK},
	{"O_APPEND", unix.O_APPEND},
	{"O_DSYNC", unix.O_DSYNC},
	{"O_SYNC", unix.O_SYNC},
	{"O_NOCTTY", unix.O_NOCTTY},
	{"O_CREAT", unix.O_CREAT},
	{"O_EXCL", unix.O_EXCL},
	{"O_TRUNC", unix.O_TRUNC},
	{"O_SHLOCK", unix.O_SHLOCK},
	{"O_EXLOCK", unix.O_EXLOCK},
	{"O_EXEC", unix.O_EXEC},
	{"O_SEARCH", unix.O_SEARCH},
	{"PRIO_PROCESS", unix.PRIO_PROCESS},
	{"PRIO_PGRP", unix.PRIO_PGRP},
	{"PRIO_USER", unix.PRIO_USER},
	{"PRIO_DARWIN_THREAD", unix.PRIO_DARWIN_THREAD},
	{"PRIO_DARWIN_PROCESS", unix.PRIO_DARWIN_PROCESS},
	{"PRIO_DARWIN_BG", unix.PRIO_DARWIN_BG},
	{"PRIO_DARWIN_NONUI", unix.PRIO_DARWIN_NONUI},
	{"O_CLOEXEC", unix.O_CLOEXEC},
	{"O_ACCMODE", unix.O_ACCMODE},
	{"O_EVTONLY", unix.O_EVTONLY},
	{"O_FSYNC", unix.O_FSYNC},
	{"O_SYMLINK", unix.O_SYMLINK},
	{"SEEK_HOLE", unix.SEEK_HOLE},
	{"SEEK_DATA", unix.SEEK_DATA},
	{"O_ASYNC", unix.O_ASYNC},
	{"O_DIRECTORY", unix.O_DIRECTORY},
	{"O_NOFOLLOW", unix.O_NOFOLLOW},
	{"O_NOFOLLOW_ANY", unix.O_NOFOLLOW_ANY},
	{"EX_OK", 0},
	{"EX_USAGE", 64},
	{"EX_DATAERR", 65},
	{"EX_NOINPUT", 66},
	{"EX_NOUSER", 67},
	{"EX_NOHOST", 68},
	{"EX_UNAVAILABLE", 69},
	{"EX_SOFTWARE", 70},
	{"EX_OSERR", 71},
	{"EX_OSFILE", 72},
	{"EX_CANTCREAT", 73},
	{"EX_IOERR", 74},
	{"EX_TEMPFAIL", 75},
	{"EX_PROTOCOL", 76},
	{"EX_NOPERM", 77},
	{"EX_CONFIG", 78},
	{"ST_RDONLY", 1},
	{"ST_NOSUID", 2},
	{"P_PID", 1},
	{"P_PGID", 2},
	{"P_ALL", 0},
	{"WEXITED", unix.WEXITED},
	{"WNOWAIT", unix.WNOWAIT},
	{"WSTOPPED", unix.WSTOPPED},
	{"CLD_EXITED", 1},
	{"CLD_KILLED", 2},
	{"CLD_DUMPED", 3},
	{"CLD_TRAPPED", 4},
	{"CLD_STOPPED", 5},
	{"CLD_CONTINUED", 6},
	{"F_LOCK", 1},
	{"F_TLOCK", 2},
	{"F_ULOCK", 0},
	{"F_TEST", 3},
	{"POSIX_SPAWN_OPEN", 0},
	{"POSIX_SPAWN_CLOSE", 1},
	{"POSIX_SPAWN_DUP2", 2},
	{"SCHED_OTHER", 1},
	{"SCHED_FIFO", 4},
	{"SCHED_RR", 2},
	{"RTLD_LAZY", 1},
	{"RTLD_NOW", 2},
	{"RTLD_GLOBAL", 8},
	{"RTLD_LOCAL", 4},
	{"RTLD_NODELETE", 128},
	{"RTLD_NOLOAD", 16},
	{"NODEV", -1},
	{"_COPYFILE_DATA", 8},
	{"_COPYFILE_STAT", 2},
	{"_COPYFILE_ACL", 1},
	{"_COPYFILE_XATTR", 4},
}

// have_functions are the HAVE_* names of darwin that _have_functions
// lists. HAVE_FUTIMES and
// HAVE_LUTIMES stand for os.utime with a file descriptor and with
// follow_symlinks=False, which futimens and utimensat provide.
var have_functions = []have_function{
	{"HAVE_FACCESSAT"},
	{"HAVE_FCHDIR"},
	{"HAVE_FCHMOD"},
	{"HAVE_FCHMODAT"},
	{"HAVE_FCHOWN"},
	{"HAVE_FCHOWNAT"},
	{"HAVE_FDOPENDIR"},
	{"HAVE_FPATHCONF"},
	{"HAVE_FSTATAT"},
	{"HAVE_FSTATVFS"},
	{"HAVE_FTRUNCATE"},
	{"HAVE_FUTIMENS"},
	{"HAVE_FUTIMES"},
	{"HAVE_LINKAT"},
	{"HAVE_LCHFLAGS"},
	{"HAVE_LCHMOD"},
	{"HAVE_LCHOWN"},
	{"HAVE_LSTAT"},
	{"HAVE_LUTIMES"},
	{"HAVE_MKDIRAT"},
	{"HAVE_MKFIFOAT"},
	{"HAVE_MKNODAT"},
	{"HAVE_OPENAT"},
	{"HAVE_READLINKAT"},
	{"HAVE_RENAMEAT"},
	{"HAVE_SYMLINKAT"},
	{"HAVE_UNLINKAT"},
	{"HAVE_UTIMENSAT"},
	{"HAVE_PTSNAME_R"},
}

var posix_openpty_trampoline_addr uintptr

//go:cgo_import_dynamic posix_libc_openpty openpty "/usr/lib/libSystem.B.dylib"

// posixOpenpty is libSystem's openpty with the default terminal
// attributes: the master and slave fds, or errno nonzero.
func posixOpenpty() (master, slave int, errno int) {
	var fds [2]int32
	r1, _, err := posix_syscall6(posix_openpty_trampoline_addr,
		uintptr(unsafe.Pointer(&fds[0])),
		uintptr(unsafe.Pointer(&fds[1])),
		0, 0, 0, 0)
	if int32(r1) != 0 {
		return -1, -1, int(err)
	}
	return int(fds[0]), int(fds[1]), 0
}

// The waitid of waitpid_intr (posixmodule.go): the idtype_t values of
// <sys/wait.h>, and the options of waitpid that waitid takes as they are
// (none: darwin's waitid takes WSTOPPED where waitpid takes WUNTRACED).
const (
	waitid_P_ALL  = 0
	waitid_P_PID  = 1
	waitid_P_PGID = 2

	waitid_passed_options = 0
)

// The options that waitpid and wait4 know, with EINVAL for others: the C
// library's waitpid checks them, wait4 and the kernel do not.
const (
	waitpid_options = unix.WNOHANG | unix.WUNTRACED | unix.WCONTINUED
	wait4_options   = -1
)

// wait_thread_options is Linux's __WNOTHREAD; darwin has no such option.
const wait_thread_options = 0

// waitid is the C library's waitid for waitpid_intr: it returns 0 or an
// errno value. orochi: the siginfo_t that it fills (104 bytes) is not
// read.
func waitid(idtype int, id int, options int) int {
	var info [128]byte
	_, _, e := posix_syscall6(posix_waitid_trampoline_addr, uintptr(idtype), uintptr(id),
		uintptr(unsafe.Pointer(&info[0])), uintptr(options), 0, 0)
	return int(e)
}

// posix_add_statx is without effect where HAVE_STATX is false.
func posix_add_statx(ts *ThreadState, m Value, state *_posixstate, newState bool) int { return 0 }

// OS_STATX_METHODDEF is empty where HAVE_STATX is false.
var OS_STATX_METHODDEF PyMethodDef

// The functions that linux has and darwin does not: their definitions are
// empty.
var (
	OS_COPY_FILE_RANGE_METHODDEF    PyMethodDef
	OS_EVENTFD_METHODDEF            PyMethodDef
	OS_EVENTFD_READ_METHODDEF       PyMethodDef
	OS_EVENTFD_WRITE_METHODDEF      PyMethodDef
	OS_FDATASYNC_METHODDEF          PyMethodDef
	OS_GETRANDOM_METHODDEF          PyMethodDef
	OS_GETXATTR_METHODDEF           PyMethodDef
	OS_LISTXATTR_METHODDEF          PyMethodDef
	OS_MEMFD_CREATE_METHODDEF       PyMethodDef
	OS_POSIX_FADVISE_METHODDEF      PyMethodDef
	OS_POSIX_FALLOCATE_METHODDEF    PyMethodDef
	OS_REMOVEXATTR_METHODDEF        PyMethodDef
	OS_SETXATTR_METHODDEF           PyMethodDef
	OS_SPLICE_METHODDEF             PyMethodDef
	OS_TIMERFD_CREATE_METHODDEF     PyMethodDef
	OS_TIMERFD_GETTIME_METHODDEF    PyMethodDef
	OS_TIMERFD_GETTIME_NS_METHODDEF PyMethodDef
	OS_TIMERFD_SETTIME_METHODDEF    PyMethodDef
	OS_TIMERFD_SETTIME_NS_METHODDEF PyMethodDef
)
