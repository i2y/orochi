// The macros of darwin's <sys/stat.h> that Modules/_stat.c of CPython
// 3.15.3 reads (see statmodule.go), with _stat.c's defaults for the ones
// that the header does not define: S_IFDOOR, S_IFPORT, UF_NOUNLINK and
// SF_SNAPSHOT (commented out in the header), and S_ISDOOR and S_ISPORT.

package vm

import "math"

// mode_t is darwin's mode_t (__uint16_t).
type mode_t = uint16

// stat_ULONG_MAX is ULONG_MAX, the largest C unsigned long.
const stat_ULONG_MAX = math.MaxUint64

/* S_IFXXX constants (file types) */
const (
	S_IFMT   = 0o170000 /* [XSI] type of file mask */
	S_IFIFO  = 0o010000 /* [XSI] named pipe (fifo) */
	S_IFCHR  = 0o020000 /* [XSI] character special */
	S_IFDIR  = 0o040000 /* [XSI] directory */
	S_IFBLK  = 0o060000 /* [XSI] block special */
	S_IFREG  = 0o100000 /* [XSI] regular */
	S_IFLNK  = 0o120000 /* [XSI] symbolic link */
	S_IFSOCK = 0o140000 /* [XSI] socket */
	S_IFWHT  = 0o160000 /* OBSOLETE: whiteout */
	S_IFDOOR = 0        // _stat.c's default
	S_IFPORT = 0        // _stat.c's default
)

// S_ISDOOR is _stat.c's default: darwin has no doors.
func S_ISDOOR(mode mode_t) bool { return false }

// S_ISPORT is _stat.c's default: darwin has no event ports.
func S_ISPORT(mode mode_t) bool { return false }

// S_ISWHT reports whether mode is a whiteout's (OBSOLETE).
func S_ISWHT(mode mode_t) bool { return mode&S_IFMT == S_IFWHT }

/* S_I* file permission */
const (
	S_IRWXU = 0o000700 /* [XSI] RWX mask for owner */
	S_IRUSR = 0o000400 /* [XSI] R for owner */
	S_IWUSR = 0o000200 /* [XSI] W for owner */
	S_IXUSR = 0o000100 /* [XSI] X for owner */
	S_IRWXG = 0o000070 /* [XSI] RWX mask for group */
	S_IRGRP = 0o000040 /* [XSI] R for group */
	S_IWGRP = 0o000020 /* [XSI] W for group */
	S_IXGRP = 0o000010 /* [XSI] X for group */
	S_IRWXO = 0o000007 /* [XSI] RWX mask for other */
	S_IROTH = 0o000004 /* [XSI] R for other */
	S_IWOTH = 0o000002 /* [XSI] W for other */
	S_IXOTH = 0o000001 /* [XSI] X for other */
	S_ISUID = 0o004000 /* [XSI] set user id on execution */
	S_ISGID = 0o002000 /* [XSI] set group id on execution */
	S_ISVTX = 0o001000 /* [XSI] directory restrcted delete */

	S_IREAD  = S_IRUSR /* backward compatability */
	S_IWRITE = S_IWUSR /* backward compatability */
	S_IEXEC  = S_IXUSR /* backward compatability */

	S_ENFMT = S_ISGID // _stat.c's default
)

/* Names for file flags */
const (
	UF_SETTABLE   = 0x0000ffff /* mask of owner changeable flags */
	UF_NODUMP     = 0x00000001 /* do not dump file */
	UF_IMMUTABLE  = 0x00000002 /* file may not be changed */
	UF_APPEND     = 0x00000004 /* writes to file may only append */
	UF_OPAQUE     = 0x00000008 /* directory is opaque wrt. union */
	UF_NOUNLINK   = 0x00000010 // _stat.c's default
	UF_COMPRESSED = 0x00000020 /* file is compressed (some file-systems) */
	UF_TRACKED    = 0x00000040
	UF_DATAVAULT  = 0x00000080 /* entitlement required for reading */
	UF_HIDDEN     = 0x00008000 /* hint that this item should not be */

	SF_SUPPORTED = 0x009f0000 /* mask of superuser supported flags */
	SF_SETTABLE  = 0x3fff0000 /* mask of superuser changeable flags */
	SF_SYNTHETIC = 0xc0000000 /* mask of system read-only synthetic flags */
	SF_ARCHIVED  = 0x00010000 /* file is archived */
	SF_IMMUTABLE = 0x00020000 /* file may not be changed */
	SF_APPEND    = 0x00040000 /* writes to file may only append */
	SF_NOUNLINK  = 0x00100000 /* Item may not be removed, renamed or mounted on */
	SF_SNAPSHOT  = 0x00200000 // _stat.c's default
	SF_FIRMLINK  = 0x00800000 /* file is a firmlink */
	SF_DATALESS  = 0x40000000 /* file is dataless object */
)

// stat_sf_macros are the macros that stat_exec adds under #ifdef
// SF_SUPPORTED and #ifdef SF_SYNTHETIC.
var stat_sf_macros = []struct {
	name  string
	value int64
}{
	{"SF_SUPPORTED", SF_SUPPORTED},
	{"SF_SYNTHETIC", SF_SYNTHETIC},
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
