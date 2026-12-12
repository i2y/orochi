// The linux parts of posixmodule.go and bootstrap_hash.go: what CPython
// 3.14.6's Modules/posixmodule.c and Python/bootstrap_hash.c get from the
// configuration (pyconfig.h) and the headers of linux (glibc 2.42), and
// the C library functions they call that golang.org/x/sys/unix does not
// provide (or provides differently), translated from glibc.

package vm

import (
	"bytes"
	"os"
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

// _PyLong_FromDev returns the int of the device number dev (glibc has no
// NODEV).
func _PyLong_FromDev(dev dev_t) Value {
	return PyLong_FromUnsignedLongLong(uint64(dev))
}

// UT_NAMESIZE is <utmp.h>'s.
const UT_NAMESIZE = 32

// getlogin_name_size is the size of os.getlogin's buffer: UT_NAMESIZE + 1
// (HAVE_UT_NAMESIZE).
const getlogin_name_size = UT_NAMESIZE + 1

// posix_DIRBLKSIZ is the size of the buffer of a directory stream: glibc's
// allocation_size, which it raises to the directory's st_blksize (up to
// 1 MiB). orochi: the size does not change the entries read.
const posix_DIRBLKSIZ = 32768

// lchmod stands for the C library's lchmod, which configure turns off on
// linux (HAVE_LCHMOD is false, so nothing calls it): -1 with ts.errno
// ENOSYS.
func lchmod(ts *ThreadState, path string, mode uint32) int {
	ts.errno = int(unix.ENOSYS)
	return -1
}

// fchmodat is glibc's fchmodat: 0, or -1 with ts.errno set. Linux's
// fchmodat2 takes the flags; where the kernel lacks it, glibc changes the
// mode of a file that is not a symbolic link through /proc.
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

// fchmodat_fallback is glibc's fchmodat without fchmodat2.
func fchmodat_fallback(ts *ThreadState, fd int, file string, mode uint32, flag int) int {
	if flag != unix.AT_SYMLINK_NOFOLLOW {
		ts.errno = int(unix.EINVAL)
		return -1
	}

	/* Open the file without following symbolic links.  */
	pathfd, err := unix.Openat(fd, file, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		/* This may report errors such as ENFILE and EMFILE.  The caller
		   can treat them as temporary if necessary.  */
		ts.errno = posix_errno(err)
		return -1
	}

	/* Use fstatat because fstat does not work on O_PATH descriptors
	   before Linux 3.6.  */
	var st unix.Stat_t
	if err := unix.Fstatat(pathfd, "", &st, unix.AT_EMPTY_PATH); err != nil {
		unix.Close(pathfd)
		ts.errno = posix_errno(err)
		return -1
	}

	/* Some Linux versions with some file systems can actually
	   change symbolic link permissions via /proc, but this is not
	   intentional, and it gives inconsistent results (e.g., error
	   return despite mode change).  The expected behavior is that
	   symbolic link modes cannot be changed at all, and this check
	   enforces that.  */
	if st.Mode&unix.S_IFMT == unix.S_IFLNK {
		unix.Close(pathfd)
		ts.errno = int(unix.EOPNOTSUPP)
		return -1
	}

	/* Fall back to chmod on /proc.  */
	ret := 0
	if err := unix.Chmod("/proc/self/fd/"+strconv.Itoa(pathfd), mode); err != nil {
		ret = -1
		ts.errno = posix_errno(err)
		if ts.errno == ENOENT {
			/* /proc has not been mounted.  Without /proc, there is no
			   way to upgrade the O_PATH descriptor to a full
			   descriptor.  */
			ts.errno = int(unix.EOPNOTSUPP)
		}
	}
	unix.Close(pathfd)
	return ret
}

// futimens is glibc's futimens (times nil is now): the utimensat system
// call without a path. 0, or -1 with ts.errno set.
func futimens(ts *ThreadState, fd int, times *[2]unix.Timespec) int {
	_, _, e1 := unix.Syscall6(unix.SYS_UTIMENSAT, uintptr(fd), 0, uintptr(unsafe.Pointer(times)), 0, 0, 0)
	if e1 != 0 {
		ts.errno = int(e1)
		return -1
	}
	return 0
}

// getcwd is glibc's getcwd: the current working directory in buf, as a C
// string without its NUL, or nil with ts.errno set (ERANGE when buf is
// too small). orochi: where the system call fails with ENAMETOOLONG or
// returns a path that does not start with '/' (a directory outside the
// process's root), glibc falls back to a getcwd that walks up the parent
// directories; this fails with ENAMETOOLONG, or ENOENT.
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

// fdopendir_check is what glibc's fdopendir checks of fd besides being a
// directory: that it can be read (0, else -1 with ts.errno EINVAL).
func fdopendir_check(ts *ThreadState, fd int) int {
	/* Make sure the descriptor allows for reading.  */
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
// getdents64, as glibc's readdir does: the number of bytes read, 0 at the
// end, or -1 with ts.errno set. basep is darwin's.
func posix_getdents(ts *ThreadState, fd int, buf []byte, basep *uintptr) int {
	n, err := unix.Getdents(fd, buf)
	if err != nil {
		/* Linux may fail with ENOENT on some file systems if the
		   directory inode is marked as dead (deleted).  POSIX
		   treats this as a regular end-of-directory condition, so
		   do not set errno in that case, to indicate success.  */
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

// posix_readdir_skip reports whether readdir skips ep: glibc's skips no
// entry (since 2.37, it returns those whose inode is 0).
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

// getlogin_r is glibc's getlogin_r: 0 with the login name in name, or an
// error number. The name of the login uid of the process, else the user
// that utmp gives for the terminal of standard input.
func getlogin_r(name []byte) int {
	res := getlogin_r_loginuid(name)
	if res >= 0 {
		return res
	}

	return getlogin_r_fd0(name)
}

// Try to determine login name from /proc/self/loginuid and return 0
// if successful.  If /proc/self/loginuid cannot be read return -1.
// Otherwise return the error number.
// orochi: the passwd entry of the uid is the first with that uid in
// /etc/passwd (the "files" source of NSS); the other sources of
// nsswitch.conf are left out.
func getlogin_r_loginuid(name []byte) int {
	data, err := os.ReadFile("/proc/self/loginuid")
	if err != nil {
		return -1
	}

	/* We are reading a 32-bit number.  12 bytes are enough for the text
	   representation.  If not, something is wrong.  */
	n := len(data)
	if n <= 0 || n >= 12 {
		return -1
	}
	uid, err := strconv.ParseUint(string(data), 10, 64) // strtoul
	if err != nil {
		return -1
	}

	/* If there is no login uid, linux sets /proc/self/loginid to the sentinel
	   value of, (uid_t) -1, so check if that value is set and return early to
	   avoid making unneeded nss lookups. */
	if uint32(uid) == ^uint32(0) {
		return int(unix.ENXIO)
	}

	pw_name, ok := getpwuid_files(uint32(uid))
	if !ok {
		return -1
	}

	needed := len(pw_name) + 1
	if needed > len(name) {
		return int(unix.ERANGE)
	}

	copy(name, pw_name)
	name[needed-1] = 0
	return 0
}

// getpwuid_files returns the name of the first entry of /etc/passwd whose
// uid is uid, as glibc's files source of NSS reads it.
func getpwuid_files(uid uint32) (string, bool) {
	data, err := os.ReadFile("/etc/passwd")
	if err != nil {
		return "", false
	}
	for _, line := range strings.Split(string(data), "\n") {
		/* Ignore empty and comment lines.  */
		line = strings.TrimLeft(line, " \t\v\f\r")
		if line == "" || line[0] == '#' {
			continue
		}
		fields := strings.SplitN(line, ":", 4)
		if len(fields) < 4 {
			continue
		}
		u, err := strconv.ParseUint(fields[2], 10, 32)
		if err != nil || uint32(u) != uid {
			continue
		}
		return fields[0], true
	}
	return "", false
}

// The utmp records of glibc (<bits/utmp.h>): struct utmp is 384 bytes,
// ut_type at 0, ut_line (UT_LINESIZE bytes) at 8, ut_user (UT_NAMESIZE
// bytes) at 44.
const (
	UT_LINESIZE    = 32
	LOGIN_PROCESS  = 6
	USER_PROCESS   = 7
	sizeof_utmp    = 384
	utmp_ut_line   = 8
	utmp_ut_user   = 44
	_PATH_UTMP     = "/var/run/utmp"
	ttyname_prefix = "/dev/"
)

// getlogin_r_fd0 is glibc's getlogin_r of sysdeps/unix: the user of the
// record of utmp for the terminal of standard input.
func getlogin_r_fd0(name []byte) int {
	/* Get name of tty connected to fd 0.  Return if not a tty or
	   if fd 0 isn't open.  Note that a lot of documentation says that
	   getlogin() is based on the controlling terminal---what they
	   really mean is "the terminal connected to standard input".  The
	   getlogin() implementation of DEC Unix, SunOS, Solaris, HP-UX all
	   return NULL if fd 0 has been closed, so this is the compatible
	   thing to do.  Note that ttyname(open("/dev/tty")) on those
	   systems returns /dev/tty, so that is not a possible solution for
	   getlogin().  */
	real_tty_path, result := ttyname_r(0)
	if result != 0 {
		return result
	}

	real_tty_path = real_tty_path[len(ttyname_prefix):] /* Remove "/dev/".  */
	var line [UT_LINESIZE]byte
	copy(line[:], real_tty_path) // strncpy

	data, err := os.ReadFile(_PATH_UTMP)
	if err != nil {
		return posix_errno(err)
	}
	for off := 0; off+sizeof_utmp <= len(data); off += sizeof_utmp {
		rec := data[off : off+sizeof_utmp]
		ut_type := int16(uint16(rec[0]) | uint16(rec[1])<<8)
		/* Stop if we found a user or login entry.  */
		if (ut_type == USER_PROCESS || ut_type == LOGIN_PROCESS) &&
			bytes.Equal(charbuf_bytes(line[:]), charbuf_bytes(rec[utmp_ut_line:utmp_ut_line+UT_LINESIZE])) {
			ut_user := charbuf_bytes(rec[utmp_ut_user : utmp_ut_user+UT_NAMESIZE])
			needed := len(ut_user) + 1
			if needed > len(name) {
				return int(unix.ERANGE)
			}
			copy(name, ut_user)
			name[needed-1] = 0
			return 0
		}
	}
	/* The caller expects ENOENT if nothing is found.  */
	return ENOENT
}

// charbuf_bytes returns the bytes of a char array up to its first NUL.
func charbuf_bytes(b []byte) []byte {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		return b[:i]
	}
	return b
}

// ttyname_r is glibc's ttyname_r for a descriptor: its terminal's path,
// or an error number (ENOTTY, EBADF). orochi: the path is the link of
// /proc/self/fd, checked to be the same terminal; glibc's search of
// /dev/pts and /dev when that fails is left out (ENODEV).
func ttyname_r(fd int) (string, int) {
	/* isatty check, tcgetattr is used because it sets the correct
	   errno (EBADF resp. ENOTTY) on error.  */
	if _, err := unix.IoctlGetTermios(fd, unix.TCGETS); err != nil {
		return "", posix_errno(err)
	}

	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return "", posix_errno(err)
	}

	/* We try using the /proc filesystem.  */
	buf, err := os.Readlink("/proc/self/fd/" + strconv.Itoa(fd))
	if err == nil && strings.HasPrefix(buf, ttyname_prefix) {
		var st1 unix.Stat_t
		if unix.Stat(buf, &st1) == nil &&
			st1.Ino == st.Ino && st1.Dev == st.Dev &&
			st1.Mode&unix.S_IFMT == unix.S_IFCHR && st1.Rdev == st.Rdev {
			return buf, 0
		}
	}
	return "", int(unix.ENODEV)
}

// getloadavg is glibc's getloadavg, which reads /proc/loadavg: the number
// of samples stored in loadavg (at most nelem and 3), or -1.
func getloadavg(loadavg []float64, nelem int) int {
	f, err := os.Open("/proc/loadavg")
	if err != nil {
		return -1
	}
	var buf [65]byte
	nread, _ := f.Read(buf[:len(buf)-1])
	f.Close()
	if nread <= 0 {
		return -1
	}
	p := string(buf[:nread-1])

	if nelem > 3 {
		nelem = 3
	}
	var i int
	for i = 0; i < nelem; i++ {
		// strtod: leading white space, then the number.
		p = strings.TrimLeft(p, " \t\n\v\f\r")
		end := strings.IndexAny(p, " \t\n\v\f\r")
		if end < 0 {
			end = len(p)
		}
		v, err := strconv.ParseFloat(p[:end], 64)
		if end == 0 || err != nil {
			/* This should not happen.  The format of /proc/loadavg
			   must have changed.  Don't return with what we have,
			   signal an error.  */
			return -1
		}
		loadavg[i] = v
		p = p[end:]
	}

	return i
}

// sysconf_SC_NPROCESSORS_ONLN is glibc's sysconf(_SC_NPROCESSORS_ONLN),
// get_nprocs: the processors online of /sys/devices/system/cpu/online,
// else the cpu lines of /proc/stat, else those of the process's affinity
// mask.
func sysconf_SC_NPROCESSORS_ONLN() int {
	result := read_sysfs_file("/sys/devices/system/cpu/online")
	if result != 0 {
		return result
	}

	/* Fall back to /proc/stat.  */
	result = get_nproc_stat()
	if result != 0 {
		return result
	}

	/* Fall back to sched_getaffinity.  */
	return get_nprocs_sched()
}

// read_sysfs_file counts the processors of the comma-separated ranges of
// the first line of fname (0 when it cannot be read).
func read_sysfs_file(fname string) int {
	data, err := os.ReadFile(fname)
	if err != nil {
		return 0
	}
	l := string(data)
	if i := strings.IndexByte(l, '\n'); i >= 0 {
		l = l[:i+1]
	}
	result := 0
	for {
		n, rest, ok := strtoul(l)
		if !ok {
			result = 0
			break
		}

		m := n
		if strings.HasPrefix(rest, "-") {
			l = rest[1:]
			m, rest, ok = strtoul(l)
			if !ok {
				result = 0
				break
			}
		}

		if m >= n {
			result += int(m - n + 1)
		}

		l = rest
		if strings.HasPrefix(l, ",") {
			l = l[1:]
		}
		if !(l != "" && l[0] != '\n') {
			break
		}
	}
	return result
}

// strtoul parses the decimal number at the start of s, after white space
// (strtoul(s, &endp, 10)): the number, the rest of s, and whether there
// was one.
func strtoul(s string) (uint64, string, bool) {
	t := strings.TrimLeft(s, " \t\n\v\f\r")
	i := 0
	for i < len(t) && '0' <= t[i] && t[i] <= '9' {
		i++
	}
	if i == 0 {
		return 0, s, false
	}
	n, err := strconv.ParseUint(t[:i], 10, 64)
	if err != nil {
		n = ^uint64(0) // ULONG_MAX
	}
	return n, t[i:], true
}

// get_nproc_stat counts the lines cpu<N> of /proc/stat.
func get_nproc_stat() int {
	data, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0
	}
	result := 0
	for _, l := range strings.Split(string(data), "\n") {
		/* The current format of /proc/stat has all the cpu* entries
		   at the front.  We assume here that stays this way.  */
		if !strings.HasPrefix(l, "cpu") {
			break
		} else if len(l) > 3 && '0' <= l[3] && l[3] <= '9' {
			result++
		}
	}
	return result
}

// get_nprocs_sched counts the processors of the process's affinity mask.
func get_nprocs_sched() int {
	const max_num_cpus = 32768
	var cpu_bits [max_num_cpus / 64]uint64
	r, _, e1 := unix.RawSyscall(unix.SYS_SCHED_GETAFFINITY, 0, unsafe.Sizeof(cpu_bits), uintptr(unsafe.Pointer(&cpu_bits[0])))
	if e1 == 0 && r > 0 {
		count := 0
		for _, w := range cpu_bits[:(r+7)/8] {
			for ; w != 0; w &= w - 1 {
				count++
			}
		}
		return count
	} else if e1 == unix.EINVAL {
		/* The input buffer is still not enough to store the number of cpus.  This
		   is an arbitrary values assuming such systems should be rare and there
		   is no offline cpus.  */
		return max_num_cpus
	}
	/* Some other error.  */
	return 0
}

// dup2 is glibc's dup2: fd2, or -1 with ts.errno set.
func dup2(ts *ThreadState, fd int, fd2 int) int {
	/* For the degenerate case, check if the fd is valid (by trying to
	   get the file status flags) and return it, or else return EBADF.  */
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

/* The wait status macros of <bits/waitstatus.h>. */

// If WIFEXITED(STATUS), the low-order 8 bits of the status.
func WEXITSTATUS(status int) int { return (status & 0xff00) >> 8 }

// If WIFSIGNALED(STATUS), the terminating signal.
func WTERMSIG(status int) int { return status & 0x7f }

// If WIFSTOPPED(STATUS), the signal that stopped the child.
func WSTOPSIG(status int) int { return WEXITSTATUS(status) }

// Nonzero if STATUS indicates normal termination.
func WIFEXITED(status int) int { return b2i(WTERMSIG(status) == 0) }

// Nonzero if STATUS indicates termination by a signal.
func WIFSIGNALED(status int) int {
	return b2i(int8(byte((status&0x7f)+1))>>1 > 0)
}

// Nonzero if STATUS indicates the child is stopped.
func WIFSTOPPED(status int) int { return b2i(status&0xff == 0x7f) }

// Nonzero if STATUS indicates the child continued after a stop.  We only
// define this if <bits/waitflags.h> provides the WCONTINUED flag bit.
func WIFCONTINUED(status int) int { return b2i(status == __W_CONTINUED) }

// Nonzero if STATUS indicates the child dumped core.
func WCOREDUMP(status int) int { return status & __WCOREFLAG }

const (
	__W_CONTINUED = 0xffff
	__WCOREFLAG   = 0x80
)

// all_ins_constants are the constants all_ins adds on linux, with the
// values of glibc's headers (those of golang.org/x/sys/unix where it has
// them), in C's order.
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
// HAVE_FEXECVE, HAVE_FPATHCONF, HAVE_FSTATVFS, HAVE_MEMFD_CREATE,
// HAVE_MKFIFOAT, HAVE_MKNODAT and HAVE_PTSNAME_R, whose functions are left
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
	{"HAVE_OPENAT"},
	{"HAVE_READLINKAT"},
	{"HAVE_RENAMEAT"},
	{"HAVE_SYMLINKAT"},
	{"HAVE_UNLINKAT"},
	{"HAVE_UTIMENSAT"},
}

// posixOpenpty opens a pseudo-terminal pair as CPython's os.openpty does
// without openpty (HAVE_DEV_PTMX): the master /dev/ptmx, unlocked, and
// its slave of /dev/pts. orochi: glibc's grantpt is a no-op where
// devpts mounts the slaves with the user's ids, and the streams modules
// of the streams branch are not linux's.
func posixOpenpty() (master, slave int, errno int) {
	masterFd, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		return -1, -1, int(err.(unix.Errno))
	}

	/* unlock slave: TIOCSPTLCK with 0 */
	if err := unix.IoctlSetPointerInt(masterFd, unix.TIOCSPTLCK, 0); err != nil {
		unix.Close(masterFd)
		return -1, -1, int(err.(unix.Errno))
	}

	/* get name of slave */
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
