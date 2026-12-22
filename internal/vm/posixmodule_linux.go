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

// NODEV is <sys/param.h>'s NODEV (have_NODEV: it is defined).
const NODEV = ^dev_t(0)
const have_NODEV = true

// dev_major, dev_minor and dev_makedev are glibc's major, minor and
// makedev (HAVE_DEVICE_MACROS).
func dev_major(dev dev_t) uint32 {
	return uint32(((dev >> 8) & 0xfff) | ((dev >> 32) &^ 0xfff))
}
func dev_minor(dev dev_t) uint32 {
	return uint32((dev & 0xff) | ((dev >> 12) &^ 0xff))
}
func dev_makedev(major, minor dev_t) dev_t {
	ma, mi := uint32(major), uint32(minor)
	return dev_t(mi&0xff) | dev_t(ma&0xfff)<<8 | dev_t(mi&^0xff)<<12 | dev_t(ma&^0xfff)<<32
}

// posix_mknod is the C library's mknod: 0, or -1 with ts.errno set. glibc
// passes the kernel a 32-bit device number and refuses (EINVAL) one that
// does not fit.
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

// fchmodat_fallback is fchmodat for AT_SYMLINK_NOFOLLOW on a kernel without
// the system call fchmodat2, as fchmodat(2) describes it: the file is
// opened with O_PATH and, unless it is a symbolic link (whose mode cannot
// be changed: EOPNOTSUPP), its mode is changed through the descriptor's
// entry in /proc/self/fd. Any other flag is EINVAL.
func fchmodat_fallback(ts *ThreadState, fd int, file string, mode uint32, flag int) int {
	if flag != unix.AT_SYMLINK_NOFOLLOW {
		ts.errno = int(unix.EINVAL)
		return -1
	}

	// An O_PATH descriptor of the file itself, not of what a link points to.
	pathfd, err := unix.Openat(fd, file, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		ts.errno = posix_errno(err)
		return -1
	}
	defer unix.Close(pathfd)

	// fstatat with an empty path: an O_PATH descriptor is not accepted by
	// fstat on older kernels.
	var st unix.Stat_t
	if err := unix.Fstatat(pathfd, "", &st, unix.AT_EMPTY_PATH); err != nil {
		ts.errno = posix_errno(err)
		return -1
	}
	if st.Mode&unix.S_IFMT == unix.S_IFLNK {
		// Some file systems would let /proc change a link's mode with odd
		// results; a link's mode is not changeable, so refuse.
		ts.errno = int(unix.EOPNOTSUPP)
		return -1
	}

	if err := unix.Chmod("/proc/self/fd/"+strconv.Itoa(pathfd), mode); err != nil {
		ts.errno = posix_errno(err)
		if ts.errno == ENOENT {
			// no /proc: the O_PATH descriptor cannot be used for the change
			ts.errno = int(unix.EOPNOTSUPP)
		}
		return -1
	}
	return 0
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

// getlogin_r behaves as the C function getlogin_r: 0 with the login name in
// name, or an error number. It is the name of the login uid of the process
// (/proc/self/loginuid) when the kernel keeps one, else the user that utmp
// gives for the terminal of standard input.
func getlogin_r(name []byte) int {
	res := getlogin_r_loginuid(name)
	if res >= 0 {
		return res
	}
	return getlogin_r_fd0(name)
}

// getlogin_r_loginuid answers getlogin_r from /proc/self/loginuid: 0 with
// the name in name; -1 when that file cannot be used (unreadable, not a
// number, the uid of a process that has no login uid, or the user not in
// the passwd file), so that the caller goes on to utmp; otherwise an error
// number (ERANGE for a name that does not fit in name).
// orochi: the passwd entry of the uid is the first with that uid in
// /etc/passwd (the "files" source of NSS); the other sources of
// nsswitch.conf are left out.
func getlogin_r_loginuid(name []byte) int {
	data, err := os.ReadFile("/proc/self/loginuid")
	if err != nil {
		return -1
	}

	// The file holds a 32-bit decimal number; anything longer is not that.
	if len(data) == 0 || len(data) >= 12 {
		return -1
	}
	uid, err := strconv.ParseUint(string(data), 10, 64)
	if err != nil {
		return -1
	}

	// A process without a login uid has the largest uid_t there; no user
	// is looked up for it, and utmp is asked instead (glibc 2.38 and
	// later, bug 30235).
	if uint32(uid) == ^uint32(0) {
		return -1
	}

	pw_name, ok := getpwuid_files(uint32(uid))
	if !ok {
		return -1
	}
	if len(pw_name)+1 > len(name) {
		return int(unix.ERANGE)
	}
	n := copy(name, pw_name)
	name[n] = 0
	return 0
}

// getpwuid_files returns the name of the first entry of /etc/passwd whose
// uid is uid, as the files source of NSS reads /etc/passwd.
func getpwuid_files(uid uint32) (string, bool) {
	data, err := os.ReadFile("/etc/passwd")
	if err != nil {
		return "", false
	}
	for _, line := range strings.Split(string(data), "\n") {
		// blank lines and comments carry no entry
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

// The utmp records (<bits/utmp.h> of linux): struct utmp is 384 bytes,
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

// getlogin_r_fd0 answers getlogin_r from utmp: the user of the first login
// or user record whose line is the terminal that standard input is
// connected to. The result is an error number when standard input is not a
// terminal (that of ttyname_r), when utmp cannot be read, when no record
// matches (ENOENT) and when the name does not fit in name (ERANGE).
// "The terminal of standard input", not the controlling terminal, is what
// getlogin has always meant.
func getlogin_r_fd0(name []byte) int {
	tty_path, result := ttyname_r(0)
	if result != 0 {
		return result
	}

	// utmp names a line without the /dev/ prefix.
	var line [UT_LINESIZE]byte
	copy(line[:], tty_path[len(ttyname_prefix):])

	data, err := os.ReadFile(_PATH_UTMP)
	if err != nil {
		return posix_errno(err)
	}
	for off := 0; off+sizeof_utmp <= len(data); off += sizeof_utmp {
		rec := data[off : off+sizeof_utmp]
		ut_type := int16(uint16(rec[0]) | uint16(rec[1])<<8)
		if ut_type != USER_PROCESS && ut_type != LOGIN_PROCESS {
			continue
		}
		if !bytes.Equal(charbuf_bytes(line[:]), charbuf_bytes(rec[utmp_ut_line:utmp_ut_line+UT_LINESIZE])) {
			continue
		}
		ut_user := charbuf_bytes(rec[utmp_ut_user : utmp_ut_user+UT_NAMESIZE])
		if len(ut_user)+1 > len(name) {
			return int(unix.ERANGE)
		}
		n := copy(name, ut_user)
		name[n] = 0
		return 0
	}
	return ENOENT
}

// charbuf_bytes returns the bytes of a char array up to its first NUL.
func charbuf_bytes(b []byte) []byte {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		return b[:i]
	}
	return b
}

// ttyname_r behaves as the C function ttyname_r for a descriptor: the path
// of its terminal, or an error number (EBADF for a descriptor that is not
// open, ENOTTY for one that is not a terminal). orochi: the path is the
// link of /proc/self/fd, accepted when it names that same terminal device;
// the C library's search of /dev/pts and /dev when that fails is left out
// (ENODEV).
func ttyname_r(fd int) (string, int) {
	// The terminal attributes are fetched to test for a terminal: that
	// call gives the right errno, EBADF or ENOTTY, where isatty is silent.
	if _, err := unix.IoctlGetTermios(fd, unix.TCGETS); err != nil {
		return "", posix_errno(err)
	}

	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return "", posix_errno(err)
	}

	target, err := os.Readlink("/proc/self/fd/" + strconv.Itoa(fd))
	if err == nil && strings.HasPrefix(target, ttyname_prefix) {
		var st1 unix.Stat_t
		if unix.Stat(target, &st1) == nil &&
			st1.Ino == st.Ino && st1.Dev == st.Dev &&
			st1.Mode&unix.S_IFMT == unix.S_IFCHR && st1.Rdev == st.Rdev {
			return target, 0
		}
	}
	return "", int(unix.ENODEV)
}

// getloadavg behaves as the C function getloadavg, which reads
// /proc/loadavg: the number of samples stored in loadavg (at most nelem and
// 3), or -1 when the file cannot be read or does not hold numbers.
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
	// The last byte read (the newline) is not part of the text.
	fields := strings.Fields(string(buf[:nread-1]))

	if nelem > 3 {
		nelem = 3
	}
	if nelem < 0 {
		nelem = 0
	}
	for i := 0; i < nelem; i++ {
		// A format other than the three leading numbers is an error: no
		// partial result is returned.
		if i >= len(fields) {
			return -1
		}
		v, err := strconv.ParseFloat(fields[i], 64)
		if err != nil {
			return -1
		}
		loadavg[i] = v
	}
	return nelem
}

// sysconf_SC_NPROCESSORS_ONLN behaves as the C function
// sysconf(_SC_NPROCESSORS_ONLN) (get_nprocs): the number of processors
// online, from /sys/devices/system/cpu/online, else from the cpu lines of
// /proc/stat, else from the process's affinity mask. 0 when none of them
// tells.
func sysconf_SC_NPROCESSORS_ONLN() int {
	if n := count_cpus_in_list_file("/sys/devices/system/cpu/online"); n != 0 {
		return n
	}
	if n := count_cpus_in_proc_stat(); n != 0 {
		return n
	}
	return count_cpus_in_affinity()
}

// count_cpus_in_list_file counts the processors in the CPU list that the
// first line of the file holds: comma-separated numbers and ranges "a-b"
// (the format of cpulist in sysfs, e.g. "0-3,5"). 0 when the file cannot
// be read or does not hold such a list.
func count_cpus_in_list_file(fname string) int {
	data, err := os.ReadFile(fname)
	if err != nil {
		return 0
	}
	line, _, _ := strings.Cut(string(data), "\n")
	line = strings.TrimSuffix(line, ",") // one comma at the end is tolerated
	total := 0
	for _, item := range strings.Split(line, ",") {
		first, last, isRange := strings.Cut(item, "-")
		lo, err := strconv.ParseUint(strings.TrimLeft(first, " \t"), 10, 64)
		if err != nil {
			return 0
		}
		hi := lo
		if isRange {
			hi, err = strconv.ParseUint(strings.TrimLeft(last, " \t"), 10, 64)
			if err != nil {
				return 0
			}
		}
		if hi >= lo {
			total += int(hi - lo + 1)
		}
	}
	return total
}

// count_cpus_in_proc_stat counts the lines "cpu<N>" at the start of
// /proc/stat (the aggregate line "cpu" is not one of them). The counting
// stops at the first line that does not start with "cpu".
func count_cpus_in_proc_stat() int {
	data, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0
	}
	total := 0
	for _, l := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(l, "cpu") {
			break
		}
		if len(l) > 3 && '0' <= l[3] && l[3] <= '9' {
			total++
		}
	}
	return total
}

// count_cpus_in_affinity counts the processors in the affinity mask of the
// process (sched_getaffinity). A mask that does not fit the buffer (EINVAL)
// is taken to be the size of the buffer, in processors, and any other
// error is 0.
func count_cpus_in_affinity() int {
	const max_num_cpus = 32768
	var mask [max_num_cpus / 64]uint64
	n, _, e1 := unix.RawSyscall(unix.SYS_SCHED_GETAFFINITY, 0, unsafe.Sizeof(mask), uintptr(unsafe.Pointer(&mask[0])))
	if e1 == unix.EINVAL {
		return max_num_cpus
	}
	if e1 != 0 || n == 0 {
		return 0
	}
	total := 0
	for _, w := range mask[:(n+7)/8] {
		for ; w != 0; w &= w - 1 {
			total++
		}
	}
	return total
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
