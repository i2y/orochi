// The macros of the Windows headers that Modules/_stat.c of CPython 3.15.3
// reads (see statmodule.go): the file types and permission bits of the C
// runtime's <sys/stat.h> (S_IFMT, S_IFDIR, S_IFCHR, S_IFREG, S_IREAD,
// S_IWRITE and S_IEXEC), the FILE_ATTRIBUTE_* and IO_REPARSE_TAG_*
// constants of <windows.h>, and _stat.c's defaults for the others
// (S_IFLNK is fileutils.h's).

package vm

import "math"

// mode_t is _stat.c's typedef for Windows: unsigned short.
type mode_t = uint16

// stat_ULONG_MAX is ULONG_MAX: Windows' unsigned long has 32 bits.
const stat_ULONG_MAX = math.MaxUint32

/* S_IFXXX constants (file types) */
const (
	S_IFMT   = 0xF000   // _S_IFMT: File type mask
	S_IFDIR  = 0x4000   // _S_IFDIR: Directory
	S_IFCHR  = 0x2000   // _S_IFCHR: Character special
	S_IFREG  = 0x8000   // _S_IFREG: Regular
	S_IFLNK  = 0o120000 // fileutils.h's default
	S_IFBLK  = 0o060000 // _stat.c's default
	S_IFIFO  = 0o010000 // _stat.c's default
	S_IFSOCK = 0o140000 // _stat.c's default
	S_IFDOOR = 0        // _stat.c's default
	S_IFPORT = 0        // _stat.c's default
	S_IFWHT  = 0        // _stat.c's default
)

// S_ISDOOR is _stat.c's default: Windows has no doors.
func S_ISDOOR(mode mode_t) bool { return false }

// S_ISPORT is _stat.c's default: Windows has no event ports.
func S_ISPORT(mode mode_t) bool { return false }

// S_ISWHT is _stat.c's default: Windows has no whiteouts.
func S_ISWHT(mode mode_t) bool { return false }

/* S_I* file permission */
const (
	S_IREAD  = 0x0100 // _S_IREAD: Read permission, owner
	S_IWRITE = 0x0080 // _S_IWRITE: Write permission, owner
	S_IEXEC  = 0x0040 // _S_IEXEC: Execute/search permission, owner

	// _stat.c's defaults
	S_ISUID = 0o4000
	S_ISGID = 0o2000
	S_ENFMT = S_ISGID
	S_ISVTX = 0o1000
	S_IRWXU = 0o0700
	S_IRUSR = 0o0400
	S_IWUSR = 0o0200
	S_IXUSR = 0o0100
	S_IRWXG = 0o0070
	S_IRGRP = 0o0040
	S_IWGRP = 0o0020
	S_IXGRP = 0o0010
	S_IRWXO = 0o0007
	S_IROTH = 0o0004
	S_IWOTH = 0o0002
	S_IXOTH = 0o0001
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

// stat_windows_attributes are the FILE_ATTRIBUTE_* constants that
// stat_exec adds on Windows, with the values of <winnt.h>
// (FILE_ATTRIBUTE_INTEGRITY_STREAM and FILE_ATTRIBUTE_NO_SCRUB_DATA as
// _stat.c defines them when VC2010's headers lack them).
var stat_windows_attributes = []struct {
	name  string
	value int64
}{
	{"FILE_ATTRIBUTE_ARCHIVE", 0x00000020},
	{"FILE_ATTRIBUTE_COMPRESSED", 0x00000800},
	{"FILE_ATTRIBUTE_DEVICE", 0x00000040},
	{"FILE_ATTRIBUTE_DIRECTORY", 0x00000010},
	{"FILE_ATTRIBUTE_ENCRYPTED", 0x00004000},
	{"FILE_ATTRIBUTE_HIDDEN", 0x00000002},
	{"FILE_ATTRIBUTE_INTEGRITY_STREAM", 0x8000},
	{"FILE_ATTRIBUTE_NORMAL", 0x00000080},
	{"FILE_ATTRIBUTE_NOT_CONTENT_INDEXED", 0x00002000},
	{"FILE_ATTRIBUTE_NO_SCRUB_DATA", 0x20000},
	{"FILE_ATTRIBUTE_OFFLINE", 0x00001000},
	{"FILE_ATTRIBUTE_READONLY", 0x00000001},
	{"FILE_ATTRIBUTE_REPARSE_POINT", 0x00000400},
	{"FILE_ATTRIBUTE_SPARSE_FILE", 0x00000200},
	{"FILE_ATTRIBUTE_SYSTEM", 0x00000004},
	{"FILE_ATTRIBUTE_TEMPORARY", 0x00000100},
	{"FILE_ATTRIBUTE_VIRTUAL", 0x00010000},
}

// stat_windows_reparse_tags are the IO_REPARSE_TAG_* constants that
// stat_exec adds as unsigned longs on Windows.
var stat_windows_reparse_tags = []struct {
	name  string
	value uint64
}{
	{"IO_REPARSE_TAG_SYMLINK", 0xA000000C},
	{"IO_REPARSE_TAG_MOUNT_POINT", 0xA0000003},
	{"IO_REPARSE_TAG_APPEXECLINK", 0x8000001B},
}
