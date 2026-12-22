//go:build !darwin && !windows

// The macros of <sys/stat.h> (linux) that Modules/_stat.c of CPython
// 3.15.3 reads (see statmodule.go). The C library defines the file types
// and the permission bits; the others are _stat.c's defaults: S_IFDOOR,
// S_IFPORT and S_IFWHT, S_ISDOOR, S_ISPORT and S_ISWHT, S_ENFMT, and the
// UF_* and SF_* flags, which linux does not have.

package vm

import "math"

// mode_t is linux's mode_t, an unsigned int.
type mode_t = uint32

// stat_ULONG_MAX is ULONG_MAX, the largest C unsigned long.
const stat_ULONG_MAX = math.MaxUint64

// The S_IF* constants: the file type bits of st_mode.
const (
	S_IFMT   = 0o170000 // mask of the file type bits
	S_IFDIR  = 0o040000 // directory
	S_IFCHR  = 0o020000 // character device
	S_IFBLK  = 0o060000 // block device
	S_IFREG  = 0o100000 // regular file
	S_IFIFO  = 0o010000 // FIFO
	S_IFLNK  = 0o120000 // symbolic link
	S_IFSOCK = 0o140000 // socket
	S_IFDOOR = 0        // _stat.c's default
	S_IFPORT = 0        // _stat.c's default
	S_IFWHT  = 0        // _stat.c's default
)

// S_ISDOOR is _stat.c's default: linux has no doors.
func S_ISDOOR(mode mode_t) bool { return false }

// S_ISPORT is _stat.c's default: linux has no event ports.
func S_ISPORT(mode mode_t) bool { return false }

// S_ISWHT is _stat.c's default: linux's header has no whiteouts.
func S_ISWHT(mode mode_t) bool { return false }

// The S_I* constants: the permission bits of st_mode.
const (
	S_ISUID  = 0o4000 // set-user-ID on execution
	S_ISGID  = 0o2000 // set-group-ID on execution
	S_ISVTX  = 0o1000 // sticky
	S_IREAD  = 0o400  // read by the owner
	S_IWRITE = 0o200  // write by the owner
	S_IEXEC  = 0o100  // execute by the owner

	S_IRUSR = S_IREAD
	S_IWUSR = S_IWRITE
	S_IXUSR = S_IEXEC
	S_IRWXU = S_IREAD | S_IWRITE | S_IEXEC // all of the owner's

	S_IRGRP = S_IRUSR >> 3 // the group's, the owner's shifted
	S_IWGRP = S_IWUSR >> 3
	S_IXGRP = S_IXUSR >> 3
	S_IRWXG = S_IRWXU >> 3

	S_IROTH = S_IRGRP >> 3 // the others', the group's shifted
	S_IWOTH = S_IWGRP >> 3
	S_IXOTH = S_IXGRP >> 3
	S_IRWXO = S_IRWXG >> 3

	S_ENFMT = S_ISGID // _stat.c's default
)

/* Names for file flags: _stat.c's defaults */
const (
	UF_SETTABLE   = 0x0000ffff
	UF_NODUMP     = 0x00000001
	UF_IMMUTABLE  = 0x00000002
	UF_APPEND     = 0x00000004
	UF_OPAQUE     = 0x00000008
	UF_NOUNLINK   = 0x00000010
	UF_COMPRESSED = 0x00000020
	UF_TRACKED    = 0x00000040
	UF_DATAVAULT  = 0x00000080
	UF_HIDDEN     = 0x00008000
	SF_SETTABLE   = 0xffff0000
	SF_ARCHIVED   = 0x00010000
	SF_IMMUTABLE  = 0x00020000
	SF_APPEND     = 0x00040000
	SF_NOUNLINK   = 0x00100000
	SF_SNAPSHOT   = 0x00200000
	SF_FIRMLINK   = 0x00800000
	SF_DATALESS   = 0x40000000
)

// stat_sf_macros are the macros that stat_exec adds under #ifdef
// SF_SUPPORTED and #ifdef SF_SYNTHETIC: macOS's only.
var stat_sf_macros []struct {
	name  string
	value int64
}

// stat_windows_attributes and stat_windows_reparse_tags are the constants
// of Windows (#ifdef MS_WINDOWS): none here.
var (
	stat_windows_attributes []struct {
		name  string
		value int64
	}
	stat_windows_reparse_tags []struct {
		name  string
		value uint64
	}
)
