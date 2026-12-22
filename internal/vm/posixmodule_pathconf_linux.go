// The linux parts of posixmodule_pathconf_unix.go: the names of
// posix_constants_pathconf and posix_constants_confstr of posixmodule.c
// that linux's unistd.h defines, and pathconf, fpathconf and confstr.
//
// orochi: they are functions of the C library, which orochi's linux binary
// does not link. They are written here from POSIX (<unistd.h>, pathconf,
// confstr), the manual pages (pathconf(3), confstr(3), statfs(2),
// ext4(5)), the kernel's <linux/limits.h>, and the results of calls on
// files of several kinds and file systems with glibc 2.41 on arm64.

package vm

import (
	"runtime"

	"golang.org/x/sys/unix"
)

var posix_constants_pathconf = []constdef{
	{"PC_ASYNC_IO", pcASYNC_IO},
	{"PC_CHOWN_RESTRICTED", pcCHOWN_RESTRICTED},
	{"PC_FILESIZEBITS", pcFILESIZEBITS},
	{"PC_LINK_MAX", pcLINK_MAX},
	{"PC_MAX_CANON", pcMAX_CANON},
	{"PC_MAX_INPUT", pcMAX_INPUT},
	{"PC_NAME_MAX", pcNAME_MAX},
	{"PC_NO_TRUNC", pcNO_TRUNC},
	{"PC_PATH_MAX", pcPATH_MAX},
	{"PC_PIPE_BUF", pcPIPE_BUF},
	{"PC_PRIO_IO", pcPRIO_IO},
	{"PC_SOCK_MAXBUF", pcSOCK_MAXBUF},
	{"PC_SYNC_IO", pcSYNC_IO},
	{"PC_VDISABLE", pcVDISABLE},
	{"PC_ALLOC_SIZE_MIN", pcALLOC_SIZE_MIN},
	{"PC_REC_INCR_XFER_SIZE", pcREC_INCR_XFER_SIZE},
	{"PC_REC_MAX_XFER_SIZE", pcREC_MAX_XFER_SIZE},
	{"PC_REC_MIN_XFER_SIZE", pcREC_MIN_XFER_SIZE},
	{"PC_REC_XFER_ALIGN", pcREC_XFER_ALIGN},
	{"PC_SYMLINK_MAX", pcSYMLINK_MAX},
}

// The _PC_* names of <unistd.h>.
const (
	pcLINK_MAX           = 0
	pcMAX_CANON          = 1
	pcMAX_INPUT          = 2
	pcNAME_MAX           = 3
	pcPATH_MAX           = 4
	pcPIPE_BUF           = 5
	pcCHOWN_RESTRICTED   = 6
	pcNO_TRUNC           = 7
	pcVDISABLE           = 8
	pcSYNC_IO            = 9
	pcASYNC_IO           = 10
	pcPRIO_IO            = 11
	pcSOCK_MAXBUF        = 12
	pcFILESIZEBITS       = 13
	pcREC_INCR_XFER_SIZE = 14
	pcREC_MAX_XFER_SIZE  = 15
	pcREC_MIN_XFER_SIZE  = 16
	pcREC_XFER_ALIGN     = 17
	pcALLOC_SIZE_MIN     = 18
	pcSYMLINK_MAX        = 19
	pc2_SYMLINKS         = 20
)

// posix_pathconf is pathconf(3): the limit, -1 for none.
func posix_pathconf(path string, name int) (int64, error) {
	if path == "" {
		return -1, unix.ENOENT
	}
	return posix_file_limit(name,
		func(st *unix.Stat_t) error { return unix.Stat(path, st) },
		func(fs *unix.Statfs_t) error { return unix.Statfs(path, fs) })
}

// posix_fpathconf is fpathconf(3): the limit, -1 for none.
func posix_fpathconf(fd int, name int) (int64, error) {
	if fd < 0 {
		return -1, unix.EBADF
	}
	return posix_file_limit(name,
		func(st *unix.Stat_t) error { return unix.Fstat(fd, st) },
		func(fs *unix.Statfs_t) error { return unix.Fstatfs(fd, fs) })
}

// posix_file_limit is pathconf and fpathconf of the file that stat and
// statfs look at. The file need not exist for a limit that is the same for
// each file, as with the C library.
func posix_file_limit(name int, stat func(*unix.Stat_t) error, statfs func(*unix.Statfs_t) error) (int64, error) {
	switch name {
	case pcMAX_CANON, pcMAX_INPUT:
		return 255, nil // <linux/limits.h>
	case pcPATH_MAX, pcPIPE_BUF:
		return 4096, nil // <linux/limits.h>, pipe(7)
	case pcNO_TRUNC:
		return 1, nil // path_resolution(7): a name that is too long is an error
	case pcVDISABLE:
		return 0, nil // the character that stty shows as undef
	case pcSYNC_IO, pcPRIO_IO, pcSOCK_MAXBUF, pcREC_INCR_XFER_SIZE, pcREC_MAX_XFER_SIZE, pcSYMLINK_MAX:
		return -1, nil
	case pcASYNC_IO:
		var st unix.Stat_t
		if err := stat(&st); err != nil {
			return -1, err
		}
		if st.Mode&unix.S_IFMT == unix.S_IFREG {
			return 1, nil
		}
		return -1, nil
	case pcLINK_MAX, pcNAME_MAX, pcCHOWN_RESTRICTED, pcFILESIZEBITS, pcREC_MIN_XFER_SIZE,
		pcREC_XFER_ALIGN, pcALLOC_SIZE_MIN, pc2_SYMLINKS:
	default:
		return -1, unix.EINVAL
	}

	var fs unix.Statfs_t
	if err := statfs(&fs); err != nil {
		return -1, err
	}
	switch name {
	case pcLINK_MAX:
		if fs.Type == unix.EXT4_SUPER_MAGIC {
			return 65000, nil // ext4(5)
		}
		return 127, nil // <linux/limits.h>
	case pcNAME_MAX:
		return int64(fs.Namelen), nil
	case pcFILESIZEBITS:
		switch fs.Type {
		case unix.BTRFS_SUPER_MAGIC:
			return 255, nil
		case unix.EXT4_SUPER_MAGIC, unix.XFS_SUPER_MAGIC:
			return 64, nil // the bits of off_t, which their files need
		}
		return 32, nil // overlayfs, tmpfs, proc, virtiofs and others
	case pcREC_MIN_XFER_SIZE:
		return int64(fs.Bsize), nil // statfs(2): the optimal transfer size
	case pcREC_XFER_ALIGN, pcALLOC_SIZE_MIN:
		return int64(fs.Frsize), nil
	case pc2_SYMLINKS:
		if fs.Type == unix.DEVPTS_SUPER_MAGIC {
			return 0, nil
		}
	}
	return 1, nil // pcCHOWN_RESTRICTED: chown(2)
}

var posix_constants_confstr = []constdef{
	{"CS_GNU_LIBC_VERSION", csGNU_LIBC_VERSION},
	{"CS_GNU_LIBPTHREAD_VERSION", csGNU_LIBPTHREAD_VERSION},
	{"CS_LFS64_CFLAGS", 1004},
	{"CS_LFS64_LDFLAGS", 1005},
	{"CS_LFS64_LIBS", 1006},
	{"CS_LFS64_LINTFLAGS", 1007},
	{"CS_LFS_CFLAGS", 1000},
	{"CS_LFS_LDFLAGS", 1001},
	{"CS_LFS_LIBS", 1002},
	{"CS_LFS_LINTFLAGS", 1003},
	{"CS_PATH", 0},
	{"CS_XBS5_ILP32_OFF32_CFLAGS", 1100},
	{"CS_XBS5_ILP32_OFF32_LDFLAGS", 1101},
	{"CS_XBS5_ILP32_OFF32_LIBS", 1102},
	{"CS_XBS5_ILP32_OFF32_LINTFLAGS", 1103},
	{"CS_XBS5_ILP32_OFFBIG_CFLAGS", 1104},
	{"CS_XBS5_ILP32_OFFBIG_LDFLAGS", 1105},
	{"CS_XBS5_ILP32_OFFBIG_LIBS", 1106},
	{"CS_XBS5_ILP32_OFFBIG_LINTFLAGS", 1107},
	{"CS_XBS5_LP64_OFF64_CFLAGS", 1108},
	{"CS_XBS5_LP64_OFF64_LDFLAGS", 1109},
	{"CS_XBS5_LP64_OFF64_LIBS", 1110},
	{"CS_XBS5_LP64_OFF64_LINTFLAGS", 1111},
	{"CS_XBS5_LPBIG_OFFBIG_CFLAGS", 1112},
	{"CS_XBS5_LPBIG_OFFBIG_LDFLAGS", 1113},
	{"CS_XBS5_LPBIG_OFFBIG_LIBS", 1114},
	{"CS_XBS5_LPBIG_OFFBIG_LINTFLAGS", 1115},
}

// confstr_names are the names of confstr on this system: only the GNU C
// library has CS_GNU_LIBC_VERSION and CS_GNU_LIBPTHREAD_VERSION, the first
// two.
func confstr_names() []constdef {
	if glibc_path() == "" {
		return posix_constants_confstr[2:]
	}
	return posix_constants_confstr
}

// confstr_values are the values that are not empty of the names of
// posix_constants_confstr, but the versions.
var confstr_values = map[string]string{
	"CS_PATH":            "/bin:/usr/bin",
	"CS_LFS64_CFLAGS":    "-D_LARGEFILE64_SOURCE",
	"CS_LFS64_LINTFLAGS": "-D_LARGEFILE64_SOURCE",
}

func init() {
	if runtime.GOARCH == "amd64" {
		// x86-64 has a 32-bit ABI too; arm64 has empty strings here.
		confstr_values["CS_XBS5_LP64_OFF64_CFLAGS"] = "-m64"
		confstr_values["CS_XBS5_LP64_OFF64_LDFLAGS"] = "-m64"
	}
}

// posix_confstr is confstr(3). ok is true for each name, whose value may be
// empty.
func posix_confstr(name int) (value string, ok bool, err error) {
	if name == csGNU_LIBC_VERSION || name == csGNU_LIBPTHREAD_VERSION {
		value = glibc_versions()[name-csGNU_LIBC_VERSION]
		if value == "" {
			return "", false, unix.EINVAL
		}
		return value, true, nil
	}
	for _, def := range posix_constants_confstr {
		if def.value == name {
			return confstr_values[def.name], true, nil
		}
	}
	// The numbers that have no name in Python, for programming environments
	// of POSIX.
	switch {
	case name == 1:
		return "POSIX_V6_LP64_OFF64", true, nil
	case name == 4:
		return "XBS5_LP64_OFF64", true, nil
	case name == 5:
		return "POSIX_V7_LP64_OFF64", true, nil
	case name >= 1116 && name <= 1147:
		return "", true, nil
	case name == 1148 || name == 1149:
		return "POSIXLY_CORRECT=1", true, nil
	}
	return "", false, unix.EINVAL
}
