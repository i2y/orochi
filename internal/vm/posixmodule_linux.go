// The linux parts of posixmodule.go and bootstrap_hash.go: what CPython
// 3.14.6's Modules/posixmodule.c and Python/bootstrap_hash.c get from the
// configuration (pyconfig.h) and the headers of linux, and the C library
// functions they call that golang.org/x/sys/unix does not provide (or
// provides differently). The latter are written here from the documented
// behavior of the C library on linux (the man pages of section 2 and 3, and
// POSIX), so that programs see what they see with CPython there.

package vm

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The platform macros posixmodule.c tests.
const (
	__APPLE__ = false
	__linux__ = true
)

// The configuration of linux (pyconfig.h) that posixmodule.go tests.
// HAVE_LCHMOD: configure turns lchmod off on linux, which cannot change
// the mode of a symbolic link.
const (
	HAVE_LCHMOD   = false
	HAVE_DUP3     = true
	HAVE_PIPE2    = true
	HAVE_GETLOGIN = true // with HAVE_GETLOGIN_R and HAVE_UT_NAMESIZE
	// orochi: HAVE_OPENPTY only says that os.openpty exists; the pair
	// comes from /dev/ptmx, as CPython's fallback opens it (posixOpenpty
	// below), libutil's openpty being a libc call.
	HAVE_OPENPTY = true
)

// The random functions of the C library (pyconfig.h), for
// bootstrap_hash.go.
const (
	HAVE_GETRANDOM  = true
	HAVE_GETENTROPY = true
)

// GRND_NONBLOCK is <linux/random.h>'s.
const GRND_NONBLOCK = unix.GRND_NONBLOCK

// The fields of struct stat (pyconfig.h).
const (
	HAVE_STRUCT_STAT_ST_BLKSIZE   = 1
	HAVE_STRUCT_STAT_ST_BLOCKS    = 1
	HAVE_STRUCT_STAT_ST_RDEV      = 1
	HAVE_STRUCT_STAT_ST_FLAGS     = 0
	HAVE_STRUCT_STAT_ST_GEN       = 0
	HAVE_STRUCT_STAT_ST_BIRTHTIME = 0
)

// STRUCT_STAT is struct stat.
type STRUCT_STAT = unix.Stat_t

// st_gen stands for st->st_gen, which linux lacks
// (HAVE_STRUCT_STAT_ST_GEN is 0, so nothing calls it).
func st_gen(st *STRUCT_STAT) uint32 { return 0 }

// st_flags stands for st->st_flags, which linux lacks
// (HAVE_STRUCT_STAT_ST_FLAGS is 0, so nothing calls it).
func st_flags(st *STRUCT_STAT) uint32 { return 0 }

// st_birthtimespec stands for st->st_birthtimespec, which linux lacks
// (HAVE_STRUCT_STAT_ST_BIRTHTIME is 0, so nothing calls it).
func st_birthtimespec(st *STRUCT_STAT) unix.Timespec { return unix.Timespec{} }

// dev_t is <sys/types.h>'s dev_t.
type dev_t = uint64

// NODEV is <sys/param.h>'s NODEV (have_NODEV: it is defined).
const NODEV = ^dev_t(0)
const have_NODEV = true

// dev_major, dev_minor and dev_makedev are major, minor and makedev of
// <sys/sysmacros.h> (HAVE_DEVICE_MACROS, makedev(3)).
func dev_major(dev dev_t) uint32           { return unix.Major(dev) }
func dev_minor(dev dev_t) uint32           { return unix.Minor(dev) }
func dev_makedev(major, minor dev_t) dev_t { return unix.Mkdev(uint32(major), uint32(minor)) }

// posix_mknod is the C library's mknod: 0, or -1 with ts.errno set. The
// device number of the system call has 32 bits: a bigger one is an invalid
// argument.
func posix_mknod(ts *ThreadState, path string, mode uint32, dev dev_t) int {
	if dev>>32 != 0 {
		ts.errno = int(unix.EINVAL)
		return -1
	}
	return posix_result(ts, unix.Mknod(path, mode, int(dev)))
}

// posix_mkfifoat is the C library's mkfifoat: 0, or -1 with ts.errno set.
func posix_mkfifoat(ts *ThreadState, dirfd int, path string, mode uint32) int {
	return posix_result(ts, unix.Mkfifoat(dirfd, path, mode))
}

// posix_mknodat is the C library's mknodat: 0, or -1 with ts.errno set
// (EINVAL for a device number of more than 32 bits, as glibc has it).
func posix_mknodat(ts *ThreadState, dirfd int, path string, mode uint32, dev dev_t) int {
	if dev>>32 != 0 {
		ts.errno = int(unix.EINVAL)
		return -1
	}
	return posix_result(ts, unix.Mknodat(dirfd, path, mode, int(dev)))
}

// _PyLong_FromDev returns the int of the device number dev.
func _PyLong_FromDev(dev dev_t) Value {
	// NODEV
	if dev == NODEV {
		return PyLong_FromLongLong(int64(dev))
	}
	return PyLong_FromUnsignedLongLong(uint64(dev))
}

// UT_NAMESIZE is <utmp.h>'s.
const UT_NAMESIZE = 32

// getlogin_name_size is the size of os.getlogin's buffer: UT_NAMESIZE + 1
// (HAVE_UT_NAMESIZE).
const getlogin_name_size = UT_NAMESIZE + 1

// The files that getlogin_r reads.
const (
	loginuid_path = "/proc/self/loginuid" // proc(5)
	utmp_path     = "/var/run/utmp"       // <utmp.h>'s _PATH_UTMP
)

// getlogin_r is getlogin_r(3): 0 with the login name and a NUL in name, or
// an error number (ERANGE when it does not fit). The name is that of the
// user whose login the kernel recorded for the process (loginuid,
// credentials(7)), ENOENT when the user database lacks it; without such a
// record, that of the login on the terminal of the standard input, and of no
// other descriptor (observed). orochi: a standard input that was closed when
// the program started is ENOTTY, not EBADF: Go's runtime has opened
// /dev/null there, which looks the same as a /dev/null from the parent.
func getlogin_r(name []byte) int {
	var login string
	if uid, ok := loginuid(loginuid_path); ok {
		pw, found := posix_getpwuid_r(uid)
		if !found {
			return ENOENT
		}
		login = pw.pwName
	} else {
		var e int
		if login, e = tty_login(0, utmp_path); e != 0 {
			return e
		}
	}
	if len(login) >= len(name) {
		return int(unix.ERANGE)
	}
	name[copy(name, login)] = 0
	return 0
}

// tty_login returns the user logged in on the terminal fd, from the utmp file
// path (utmp(5)), or an error number: EBADF when fd is closed, ENOTTY when it
// is no terminal, ENOENT when nobody is logged in there.
func tty_login(fd int, path string) (string, int) {
	tty, e := ttyname_r(fd)
	if e != 0 {
		return "", e
	}
	data, _ := os.ReadFile(path)
	login, ok := utmp_user(data, strings.TrimPrefix(tty, "/dev/"))
	if !ok {
		return "", ENOENT
	}
	return login, 0
}

// loginuid reads the login uid of the process from path, or returns false
// when it has none: the file is missing, or holds 4294967295 (-1).
func loginuid(path string) (uint32, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	uid, err := strconv.ParseUint(string(data), 10, 32)
	return uint32(uid), err == nil && uint32(uid) != ^uint32(0)
}

// utmp_user returns the user logged in on the terminal line, from the
// records of a utmp file (utmp(5)): the first of the type USER_PROCESS, or
// LOGIN_PROCESS, on line. The fields used have the same places on every
// architecture; the size of a record depends on those of ut_session and
// ut_tv, which are 32-bit where the C library shares the file with 32-bit
// programs.
func utmp_user(data []byte, line string) (string, bool) {
	const (
		LOGIN_PROCESS = 6
		USER_PROCESS  = 7
	)
	size := 384
	switch runtime.GOARCH {
	case "arm64", "riscv64", "loong64":
		size = 400
	}
	for ; len(data) >= size; data = data[size:] {
		ut_type := int16(binary.NativeEndian.Uint16(data))
		ut_line, ut_user := charbuf_str(data[8:40]), charbuf_str(data[44:76])
		if (ut_type == USER_PROCESS || ut_type == LOGIN_PROCESS) && ut_line == line {
			return ut_user, true
		}
	}
	return "", false
}

// getloadavg is getloadavg(3): the number of samples stored in loadavg, at
// most nelem and 3, or -1. They are those of sysinfo(2), fixed-point numbers
// with SI_LOAD_SHIFT (16) bits after the point (<linux/sysinfo.h>).
func getloadavg(loadavg []float64, nelem int) int {
	const SI_LOAD_SHIFT = 16
	var info unix.Sysinfo_t
	if err := unix.Sysinfo(&info); err != nil {
		return -1
	}
	nelem = max(0, min(nelem, len(info.Loads)))
	for i := range nelem {
		loadavg[i] = float64(info.Loads[i]) / (1 << SI_LOAD_SHIFT)
	}
	return nelem
}

// sysconf_SC_NPROCESSORS_ONLN is sysconf(_SC_NPROCESSORS_ONLN), the number
// of processors online whatever the affinity of the process: from sysfs
// (the kernel's cputopology.rst), else from the "cpuN" lines of /proc/stat
// (proc(5)), else, without both file systems, the number of processors that
// the process may run on (sched_getaffinity(2)). It is at least 1.
func sysconf_SC_NPROCESSORS_ONLN() int {
	if data, err := os.ReadFile("/sys/devices/system/cpu/online"); err == nil {
		if n := count_cpulist(string(data)); n > 0 {
			return n
		}
	}
	if data, err := os.ReadFile("/proc/stat"); err == nil {
		if n := count_stat_cpus(string(data)); n > 0 {
			return n
		}
	}
	var set unix.CPUSet
	if err := unix.SchedGetaffinity(0, &set); err != nil {
		return max(runtime.NumCPU(), 1)
	}
	return max(set.Count(), 1)
}

// count_cpulist returns the number of processors of a list such as
// "0-3,5\n" (cpuset(7), "List format"), or 0 when it is not one.
func count_cpulist(list string) int {
	n := 0
	for _, r := range strings.Split(strings.TrimSpace(list), ",") {
		first, last, isRange := strings.Cut(r, "-")
		if !isRange {
			last = first
		}
		a, err1 := strconv.ParseUint(first, 10, 31)
		b, err2 := strconv.ParseUint(last, 10, 31)
		if err1 != nil || err2 != nil || b < a {
			return 0
		}
		n += int(b-a) + 1
	}
	return n
}

// count_stat_cpus returns the number of the "cpuN" lines of /proc/stat; the
// line "cpu" is their sum.
func count_stat_cpus(stat string) int {
	n := 0
	for _, line := range strings.Split(stat, "\n") {
		if num, ok := strings.CutPrefix(line, "cpu"); ok && num != "" && num[0] >= '0' && num[0] <= '9' {
			n++
		}
	}
	return n
}

// posix_DIRBLKSIZ is the size of the buffer of a directory stream (the C
// library sizes it from the directory's st_blksize, within limits).
// orochi: the size does not change the entries read.
const posix_DIRBLKSIZ = 32768

// lchmod stands for the C library's lchmod, which configure turns off on
// linux (HAVE_LCHMOD is false, so nothing calls it): -1 with ts.errno
// ENOSYS.
func lchmod(ts *ThreadState, path string, mode uint32) int {
	ts.errno = int(unix.ENOSYS)
	return -1
}

// fcopyfile stands for the C library's fcopyfile, which only macOS has
// (__APPLE__ is false, so nothing calls it): -1 with ts.errno ENOSYS.
func fcopyfile(ts *ThreadState, in_fd int, out_fd int, flags int) int {
	ts.errno = int(unix.ENOSYS)
	return -1
}

// fchmodat behaves as the C function fchmodat: 0, or -1 with ts.errno set.
// Without flags it is the system call. With flags, the system call
// fchmodat2 takes them; on a kernel that has no fchmodat2 (ENOSYS) the
// only flag that can be honored is AT_SYMLINK_NOFOLLOW, through
// fchmodat_fallback.
func fchmodat(ts *ThreadState, fd int, file string, mode uint32, flag int) int {
	if flag == 0 {
		return posix_result(ts, unix.Fchmodat(fd, file, mode, 0))
	}

	p, err := unix.BytePtrFromString(file)
	if err != nil {
		ts.errno = posix_errno(err)
		return -1
	}
	_, _, e1 := unix.Syscall6(unix.SYS_FCHMODAT2, uintptr(fd), uintptr(unsafe.Pointer(p)), uintptr(mode), uintptr(flag), 0, 0)
	if e1 == 0 {
		return 0
	}
	if e1 != unix.ENOSYS {
		ts.errno = int(e1)
		return -1
	}
	return fchmodat_fallback(ts, fd, file, mode, flag)
}

// fchmodat_fallback is fchmodat with flags on a kernel without fchmodat2: 0,
// or -1 with ts.errno set. As observed there, a flag other than
// AT_SYMLINK_NOFOLLOW is EINVAL.
func fchmodat_fallback(ts *ThreadState, fd int, file string, mode uint32, flag int) int {
	if flag != unix.AT_SYMLINK_NOFOLLOW {
		ts.errno = int(unix.EINVAL)
		return -1
	}
	return posix_result(ts, chmod_nofollow(fd, file, mode))
}

// chmod_nofollow changes the mode of file, relative to dirfd, and fails with
// EOPNOTSUPP when it is a symbolic link (fchmodat(2)). It needs no system
// call newer than O_PATH: the descriptor, which open(2) gives for a link
// itself with O_NOFOLLOW, holds the file that was checked, and its link in
// /proc/self/fd leads to that file whatever the name is by then (proc(5)),
// so no link is followed at any moment. Without /proc the mode cannot be
// changed so: EOPNOTSUPP too.
func chmod_nofollow(dirfd int, file string, mode uint32) error {
	fd, err := unix.Openat(dirfd, file, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT == unix.S_IFLNK {
		return unix.EOPNOTSUPP
	}
	err = unix.Chmod(sandbox_proc_fd_path(fd), mode)
	if err == unix.ENOENT || err == unix.ENOTDIR {
		return unix.EOPNOTSUPP
	}
	return err
}

// futimens behaves as the C function futimens (times nil is now): the
// utimensat system call without a path. 0, or -1 with ts.errno set.
func futimens(ts *ThreadState, fd int, times *[2]unix.Timespec) int {
	_, _, e1 := unix.Syscall6(unix.SYS_UTIMENSAT, uintptr(fd), 0, uintptr(unsafe.Pointer(times)), 0, 0, 0)
	if e1 != 0 {
		ts.errno = int(e1)
		return -1
	}
	return 0
}

// getcwd behaves as the C function getcwd: the current working directory in
// buf, as a C string without its NUL, or nil with ts.errno set (ERANGE when
// buf is too small). orochi: where the system call fails with ENAMETOOLONG
// or returns a path that does not start with '/' (a directory outside the
// process's root), the C library climbs the parent directories to build the
// path; this fails with ENAMETOOLONG, or ENOENT.
func getcwd(ts *ThreadState, buf []byte) []byte {
	n, err := unix.Getcwd(buf)
	if err != nil {
		ts.errno = posix_errno(err)
		return nil
	}
	if n <= 0 || buf[0] != '/' {
		ts.errno = ENOENT
		return nil
	}
	return []byte(charbuf_str(buf))
}

// fdopendir_check is what fdopendir does with fd besides requiring a
// directory: it refuses (-1 with ts.errno EINVAL) a descriptor that cannot
// be read, one opened O_WRONLY, and gives the error of fcntl F_GETFL for a
// descriptor that is not open. 0 when fd is usable.
func fdopendir_check(ts *ThreadState, fd int) int {
	flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0)
	if err != nil {
		ts.errno = posix_errno(err)
		return -1
	}
	if flags&unix.O_ACCMODE == unix.O_WRONLY {
		ts.errno = int(unix.EINVAL)
		return -1
	}
	return 0
}

// posix_getdents reads the next entries of the directory fd into buf with
// getdents64, as readdir does: the number of bytes read, 0 at the end, or
// -1 with ts.errno set. basep is darwin's.
func posix_getdents(ts *ThreadState, fd int, buf []byte, basep *uintptr) int {
	n, err := unix.Getdents(fd, buf)
	if err != nil {
		// On some file systems the kernel answers ENOENT for a directory
		// that has been removed while it was open; POSIX counts that as
		// an ordinary end of the directory, not as an error.
		if err == unix.ENOENT {
			return 0
		}
		ts.errno = posix_errno(err)
		return -1
	}
	return n
}

// posix_parse_dirent returns the length of the struct dirent64 at the
// start of b and its fields, or 0 for a record that does not fit in b.
func posix_parse_dirent(b []byte) (int, posix_dirent) {
	// struct linux_dirent64: d_ino (8 bytes), d_off (8), d_reclen (2),
	// d_type (1), d_name (NUL-terminated).
	if len(b) < 19 {
		return 0, posix_dirent{}
	}
	reclen := int(*(*uint16)(unsafe.Pointer(&b[16])))
	if reclen <= 19 || reclen > len(b) {
		return 0, posix_dirent{}
	}
	name := b[19:reclen]
	if i := bytes.IndexByte(name, 0); i >= 0 {
		name = name[:i]
	}
	return reclen, posix_dirent{
		d_ino:  *(*uint64)(unsafe.Pointer(&b[0])),
		d_type: b[18],
		d_name: string(name),
	}
}

// posix_readdir_skip reports whether readdir skips ep: it does not, every
// entry is returned (including one whose inode number is 0).
func posix_readdir_skip(ep *posix_dirent) bool {
	return false
}

// uname is the C library's uname: 0, or -1 with ts.errno set.
func uname(ts *ThreadState, name *unix.Utsname) int {
	return posix_result(ts, unix.Uname(name))
}

// getgroups is the C library's getgroups: the number of groups (stored in
// grouplist when gidsetsize is not 0), or -1 with ts.errno set.
func getgroups(ts *ThreadState, gidsetsize int, grouplist []uint32) int {
	var p unsafe.Pointer
	if len(grouplist) > 0 {
		p = unsafe.Pointer(&grouplist[0])
	}
	r1, _, e1 := unix.RawSyscall(unix.SYS_GETGROUPS, uintptr(gidsetsize), uintptr(p), 0)
	if e1 != 0 {
		ts.errno = int(e1)
		return -1
	}
	return int(r1)
}

// ttyname_r is ttyname_r(3) for a descriptor: the path of its terminal, or
// an error number: EBADF, ENOTTY for a file that is not a terminal, and
// ENODEV for a terminal without a path here, such as a pseudo-terminal of
// another mount namespace. orochi: the candidates are the name with which the
// file was opened (/proc/self/fd, proc(5)) and the name that the kernel gives
// the device: /dev/pts/N for the slave N of a pseudo-terminal (pts(4), with
// the device numbers of the kernel's devices.txt), else the DEVNAME that
// /sys/dev/char has for its number. One is taken when it is the file of fd.
func ttyname_r(fd int) (string, int) {
	if _, err := unix.IoctlGetTermios(fd, unix.TCGETS); err != nil {
		return "", posix_errno(err)
	}
	var tty unix.Stat_t
	if err := unix.Fstat(fd, &tty); err != nil {
		return "", posix_errno(err)
	}

	var names []string
	if name, err := os.Readlink("/proc/self/fd/" + strconv.Itoa(fd)); err == nil {
		names = append(names, name)
	}
	major, minor := unix.Major(tty.Rdev), unix.Minor(tty.Rdev)
	const slave_major, slave_majors = 136, 8 // "Unix98 PTY slaves"
	if major-slave_major < slave_majors {
		names = append(names, fmt.Sprintf("/dev/pts/%d", (major-slave_major)<<8+minor))
	} else if data, err := os.ReadFile(fmt.Sprintf("/sys/dev/char/%d:%d/uevent", major, minor)); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if name, ok := strings.CutPrefix(line, "DEVNAME="); ok {
				names = append(names, "/dev/"+name)
			}
		}
	}

	for _, name := range names {
		var st unix.Stat_t
		if strings.HasPrefix(name, "/dev/") && unix.Stat(name, &st) == nil &&
			st.Dev == tty.Dev && st.Ino == tty.Ino {
			return name, 0
		}
	}
	return "", int(unix.ENODEV)
}

// charbuf_bytes returns the bytes of a char array up to its first NUL.
func charbuf_bytes(b []byte) []byte {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		return b[:i]
	}
	return b
}

// dup2 behaves as the C function dup2: fd2, or -1 with ts.errno set. The
// system call dup3 refuses fd == fd2, where dup2 must succeed with fd2 if
// fd is open, so that case only checks that fd is open (EBADF if not).
func dup2(ts *ThreadState, fd int, fd2 int) int {
	if fd == fd2 {
		if _, err := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0); err != nil {
			ts.errno = posix_errno(err)
			return -1
		}
		return fd
	}

	if err := unix.Dup3(fd, fd2, 0); err != nil {
		ts.errno = posix_errno(err)
		return -1
	}
	return fd2
}

// dup3 is the C library's dup3: fd2, or -1 with ts.errno set.
func dup3(ts *ThreadState, fd int, fd2 int, flags int) int {
	if err := unix.Dup3(fd, fd2, flags); err != nil {
		ts.errno = posix_errno(err)
		return -1
	}
	return fd2
}

// pipe2 is the C library's pipe2: 0 with the descriptors in fds, or -1
// with ts.errno set.
func pipe2(ts *ThreadState, fds []int, flags int) int {
	return posix_result(ts, unix.Pipe2(fds, flags))
}

// getrandom is the C library's getrandom (the system call): the number
// of bytes stored in buf, or -1 with ts.errno set.
func getrandom(ts *ThreadState, buf []byte, flags int) int {
	n, err := unix.Getrandom(buf, flags)
	if err != nil {
		ts.errno = posix_errno(err)
		return -1
	}
	return n
}

// getentropy stands for the C library's getentropy, which
// bootstrap_hash.go does not use where getrandom is there (PY_GETENTROPY
// is false, so nothing calls it): -1 with ts.errno ENOSYS.
func getentropy(ts *ThreadState, buffer []byte) int {
	ts.errno = int(unix.ENOSYS)
	return -1
}

// The wait status macros of <sys/wait.h> (the layout of the status that
// wait(2) describes: for an exit, the exit code in bits 8-15; for a
// signal, the signal in bits 0-6 and the core dump flag in bit 7; for a
// stop, 0x7f in bits 0-7 and the signal in bits 8-15).

// WEXITSTATUS is the exit code of a child that exited.
func WEXITSTATUS(status int) int { return (status >> 8) & 0xff }

// WTERMSIG is the signal that terminated a child.
func WTERMSIG(status int) int { return status & 0x7f }

// WSTOPSIG is the signal that stopped a child.
func WSTOPSIG(status int) int { return WEXITSTATUS(status) }

// WIFEXITED is nonzero when the child exited normally.
func WIFEXITED(status int) int { return b2i(WTERMSIG(status) == 0) }

// WIFSIGNALED is nonzero when the child was terminated by a signal: the
// signal bits are neither 0 (exit) nor 0x7f (stop).
func WIFSIGNALED(status int) int {
	sig := status & 0x7f
	return b2i(sig != 0 && sig != 0x7f)
}

// WIFSTOPPED is nonzero when the child is stopped.
func WIFSTOPPED(status int) int { return b2i(status&0xff == 0x7f) }

// WIFCONTINUED is nonzero when the child continued after a stop: the status
// is the single value 0xffff.
func WIFCONTINUED(status int) int { return b2i(status == __W_CONTINUED) }

// WCOREDUMP is nonzero (the flag bit) when the child dumped core.
func WCOREDUMP(status int) int { return status & __WCOREFLAG }

const (
	__W_CONTINUED = 0xffff
	__WCOREFLAG   = 0x80
)

// all_ins_constants are the constants all_ins adds on linux, with the
// values of the headers of linux (those of golang.org/x/sys/unix where it
// has them), in C's order.
var all_ins_constants = []posix_int_constant{
	{"F_OK", unix.F_OK},
	{"R_OK", unix.R_OK},
	{"W_OK", unix.W_OK},
	{"X_OK", unix.X_OK},
	{"NGROUPS_MAX", 65536},
	{"TMP_MAX", 238328},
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
	{"O_RSYNC", unix.O_RSYNC},
	{"O_SYNC", unix.O_SYNC},
	{"O_NOCTTY", unix.O_NOCTTY},
	{"O_CREAT", unix.O_CREAT},
	{"O_EXCL", unix.O_EXCL},
	{"O_TRUNC", unix.O_TRUNC},
	{"O_LARGEFILE", unix.O_LARGEFILE},
	{"O_PATH", unix.O_PATH},
	{"O_TMPFILE", unix.O_TMPFILE},
	{"PRIO_PROCESS", unix.PRIO_PROCESS},
	{"PRIO_PGRP", unix.PRIO_PGRP},
	{"PRIO_USER", unix.PRIO_USER},
	{"O_CLOEXEC", unix.O_CLOEXEC},
	{"O_ACCMODE", unix.O_ACCMODE},
	{"O_FSYNC", unix.O_FSYNC},
	{"SEEK_HOLE", unix.SEEK_HOLE},
	{"SEEK_DATA", unix.SEEK_DATA},
	{"O_ASYNC", unix.O_ASYNC},
	{"O_DIRECT", unix.O_DIRECT},
	{"O_DIRECTORY", unix.O_DIRECTORY},
	{"O_NOFOLLOW", unix.O_NOFOLLOW},
	{"O_NOATIME", unix.O_NOATIME},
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
	{"ST_NODEV", 4},
	{"ST_NOEXEC", 8},
	{"ST_SYNCHRONOUS", 16},
	{"ST_MANDLOCK", 64},
	{"ST_WRITE", 128},
	{"ST_APPEND", 256},
	{"ST_NOATIME", 1024},
	{"ST_NODIRATIME", 2048},
	{"ST_RELATIME", 4096},
	{"TFD_NONBLOCK", unix.TFD_NONBLOCK},
	{"TFD_CLOEXEC", unix.TFD_CLOEXEC},
	{"TFD_TIMER_ABSTIME", unix.TFD_TIMER_ABSTIME},
	{"TFD_TIMER_CANCEL_ON_SET", unix.TFD_TIMER_CANCEL_ON_SET},
	{"POSIX_FADV_NORMAL", 0},
	{"POSIX_FADV_SEQUENTIAL", 2},
	{"POSIX_FADV_RANDOM", 1},
	{"POSIX_FADV_NOREUSE", 5},
	{"POSIX_FADV_WILLNEED", 3},
	{"POSIX_FADV_DONTNEED", 4},
	{"P_PID", unix.P_PID},
	{"P_PGID", unix.P_PGID},
	{"P_ALL", unix.P_ALL},
	{"P_PIDFD", unix.P_PIDFD},
	{"PIDFD_NONBLOCK", 2048},
	{"WEXITED", unix.WEXITED},
	{"WNOWAIT", unix.WNOWAIT},
	{"WSTOPPED", unix.WSTOPPED},
	{"CLD_EXITED", 1},
	{"CLD_KILLED", 2},
	{"CLD_DUMPED", 3},
	{"CLD_TRAPPED", 4},
	{"CLD_STOPPED", 5},
	{"CLD_CONTINUED", 6},
	{"F_LOCK", unix.F_LOCK},
	{"F_TLOCK", unix.F_TLOCK},
	{"F_ULOCK", unix.F_ULOCK},
	{"F_TEST", unix.F_TEST},
	{"RWF_DSYNC", unix.RWF_DSYNC},
	{"RWF_HIPRI", unix.RWF_HIPRI},
	{"RWF_SYNC", unix.RWF_SYNC},
	{"RWF_NOWAIT", unix.RWF_NOWAIT},
	{"RWF_APPEND", unix.RWF_APPEND},
	{"SPLICE_F_MOVE", unix.SPLICE_F_MOVE},
	{"SPLICE_F_NONBLOCK", unix.SPLICE_F_NONBLOCK},
	{"SPLICE_F_MORE", unix.SPLICE_F_MORE},
	{"POSIX_SPAWN_OPEN", 0},
	{"POSIX_SPAWN_CLOSE", 1},
	{"POSIX_SPAWN_DUP2", 2},
	{"POSIX_SPAWN_CLOSEFROM", 3},
	{"SCHED_OTHER", 0},
	{"SCHED_DEADLINE", unix.SCHED_DEADLINE},
	{"SCHED_FIFO", unix.SCHED_FIFO},
	{"SCHED_NORMAL", unix.SCHED_NORMAL},
	{"SCHED_RR", unix.SCHED_RR},
	{"SCHED_BATCH", unix.SCHED_BATCH},
	{"SCHED_IDLE", unix.SCHED_IDLE},
	{"SCHED_RESET_ON_FORK", unix.SCHED_RESET_ON_FORK},
	{"CLONE_FS", unix.CLONE_FS},
	{"CLONE_FILES", unix.CLONE_FILES},
	{"CLONE_NEWNS", unix.CLONE_NEWNS},
	{"CLONE_NEWCGROUP", unix.CLONE_NEWCGROUP},
	{"CLONE_NEWUTS", unix.CLONE_NEWUTS},
	{"CLONE_NEWIPC", unix.CLONE_NEWIPC},
	{"CLONE_NEWUSER", unix.CLONE_NEWUSER},
	{"CLONE_NEWPID", unix.CLONE_NEWPID},
	{"CLONE_NEWNET", unix.CLONE_NEWNET},
	{"CLONE_NEWTIME", unix.CLONE_NEWTIME},
	{"CLONE_SYSVSEM", unix.CLONE_SYSVSEM},
	{"CLONE_THREAD", unix.CLONE_THREAD},
	{"CLONE_SIGHAND", unix.CLONE_SIGHAND},
	{"CLONE_VM", unix.CLONE_VM},
	{"XATTR_CREATE", unix.XATTR_CREATE},
	{"XATTR_REPLACE", unix.XATTR_REPLACE},
	{"XATTR_SIZE_MAX", 65536},
	{"RTLD_LAZY", 1},
	{"RTLD_NOW", 2},
	{"RTLD_GLOBAL", 256},
	{"RTLD_LOCAL", 0},
	{"RTLD_NODELETE", 4096},
	{"RTLD_NOLOAD", 4},
	{"RTLD_DEEPBIND", 8},
	{"GRND_RANDOM", unix.GRND_RANDOM},
	{"GRND_NONBLOCK", unix.GRND_NONBLOCK},
	{"MFD_CLOEXEC", unix.MFD_CLOEXEC},
	{"MFD_ALLOW_SEALING", unix.MFD_ALLOW_SEALING},
	{"MFD_HUGETLB", unix.MFD_HUGETLB},
	{"MFD_HUGE_SHIFT", unix.MFD_HUGE_SHIFT},
	{"MFD_HUGE_MASK", unix.MFD_HUGE_MASK},
	{"MFD_HUGE_64KB", unix.MFD_HUGE_64KB},
	{"MFD_HUGE_512KB", unix.MFD_HUGE_512KB},
	{"MFD_HUGE_1MB", unix.MFD_HUGE_1MB},
	{"MFD_HUGE_2MB", unix.MFD_HUGE_2MB},
	{"MFD_HUGE_8MB", unix.MFD_HUGE_8MB},
	{"MFD_HUGE_16MB", unix.MFD_HUGE_16MB},
	{"MFD_HUGE_32MB", unix.MFD_HUGE_32MB},
	{"MFD_HUGE_256MB", unix.MFD_HUGE_256MB},
	{"MFD_HUGE_512MB", unix.MFD_HUGE_512MB},
	{"MFD_HUGE_1GB", unix.MFD_HUGE_1GB},
	{"MFD_HUGE_2GB", unix.MFD_HUGE_2GB},
	{"MFD_HUGE_16GB", unix.MFD_HUGE_16GB},
	{"EFD_CLOEXEC", unix.EFD_CLOEXEC},
	{"EFD_NONBLOCK", unix.EFD_NONBLOCK},
	{"EFD_SEMAPHORE", unix.EFD_SEMAPHORE},
}

// have_functions are the HAVE_* names of linux that _have_functions
// lists. orochi: CPython also lists HAVE_EVENTFD, HAVE_TIMERFD_CREATE,
// HAVE_FPATHCONF, HAVE_FSTATVFS, HAVE_MEMFD_CREATE
// and HAVE_PTSNAME_R, whose functions are left
// out (see the header). HAVE_FUTIMES, HAVE_FUTIMESAT and HAVE_LUTIMES
// stand for os.utime with a file descriptor, with dir_fd and with
// follow_symlinks=False, which futimens and utimensat provide.
var have_functions = []have_function{
	{"HAVE_FACCESSAT"},
	{"HAVE_FCHDIR"},
	{"HAVE_FCHMOD"},
	{"HAVE_FCHMODAT"},
	{"HAVE_FCHOWN"},
	{"HAVE_FCHOWNAT"},
	{"HAVE_FEXECVE"},
	{"HAVE_FDOPENDIR"},
	{"HAVE_FSTATAT"},
	{"HAVE_FTRUNCATE"},
	{"HAVE_FUTIMENS"},
	{"HAVE_FUTIMES"},
	{"HAVE_FUTIMESAT"},
	{"HAVE_LINKAT"},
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
}

// posixOpenpty opens a pseudo-terminal pair as CPython's os.openpty does
// without openpty (HAVE_DEV_PTMX): the master /dev/ptmx, unlocked, and
// its slave of /dev/pts. orochi: the C library's grantpt is a no-op where
// devpts mounts the slaves with the user's ids, and the streams modules
// of the streams branch are not linux's.
func posixOpenpty() (master, slave int, errno int) {
	masterFd, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		return -1, -1, int(err.(unix.Errno))
	}

	// unlock the slave: TIOCSPTLCK with 0
	if err := unix.IoctlSetPointerInt(masterFd, unix.TIOCSPTLCK, 0); err != nil {
		unix.Close(masterFd)
		return -1, -1, int(err.(unix.Errno))
	}

	// the number of the slave, which names it under /dev/pts
	n, err := unix.IoctlGetInt(masterFd, unix.TIOCGPTN)
	if err != nil {
		unix.Close(masterFd)
		return -1, -1, int(err.(unix.Errno))
	}
	slaveName := "/dev/pts/" + strconv.Itoa(n)

	slaveFd, err := unix.Open(slaveName, unix.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		unix.Close(masterFd)
		return -1, -1, int(err.(unix.Errno))
	}
	return masterFd, slaveFd, 0
}

// The waitid of waitpid_intr (posixmodule.go): the idtype_t values of
// <sys/wait.h>, and the options of waitpid that waitid takes as they are
// (the clone options; waitid takes WSTOPPED where waitpid takes
// WUNTRACED, of the same value).
const (
	waitid_P_ALL  = unix.P_ALL
	waitid_P_PID  = unix.P_PID
	waitid_P_PGID = unix.P_PGID

	waitid_passed_options = unix.WALL | unix.WCLONE | unix.WNOTHREAD
)

// waitid is the system call waitid for waitpid_intr: it returns 0 or an
// errno value. The siginfo_t that it fills is not read.
func waitid(idtype int, id int, options int) int {
	var info unix.Siginfo
	if err := unix.Waitid(idtype, id, &info, options, nil); err != nil {
		return posix_errno(err)
	}
	return 0
}
