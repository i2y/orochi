// The darwin parts of posixmodule_pathconf_unix.go: the names of
// posix_constants_pathconf and posix_constants_confstr of posixmodule.c
// that darwin's unistd.h defines, and the C library's functions, called
// through libSystem as posixmodule.c does.

package vm

import (
	"unsafe"

	"golang.org/x/sys/unix"
)

var posix_constants_pathconf = []constdef{
	{"PC_ASYNC_IO", 17},
	{"PC_CHOWN_RESTRICTED", 7},
	{"PC_FILESIZEBITS", 18},
	{"PC_LINK_MAX", 1},
	{"PC_MAX_CANON", 2},
	{"PC_MAX_INPUT", 3},
	{"PC_NAME_MAX", 4},
	{"PC_NO_TRUNC", 8},
	{"PC_PATH_MAX", 5},
	{"PC_PIPE_BUF", 6},
	{"PC_PRIO_IO", 19},
	{"PC_SYNC_IO", 25},
	{"PC_VDISABLE", 9},
	{"PC_MIN_HOLE_SIZE", 27},
	{"PC_ALLOC_SIZE_MIN", 16},
	{"PC_REC_INCR_XFER_SIZE", 20},
	{"PC_REC_MAX_XFER_SIZE", 21},
	{"PC_REC_MIN_XFER_SIZE", 22},
	{"PC_REC_XFER_ALIGN", 23},
	{"PC_SYMLINK_MAX", 24},
}

var posix_constants_confstr = []constdef{
	{"CS_PATH", 1},
	{"CS_XBS5_ILP32_OFF32_CFLAGS", 20},
	{"CS_XBS5_ILP32_OFF32_LDFLAGS", 21},
	{"CS_XBS5_ILP32_OFF32_LIBS", 22},
	{"CS_XBS5_ILP32_OFF32_LINTFLAGS", 23},
	{"CS_XBS5_ILP32_OFFBIG_CFLAGS", 24},
	{"CS_XBS5_ILP32_OFFBIG_LDFLAGS", 25},
	{"CS_XBS5_ILP32_OFFBIG_LIBS", 26},
	{"CS_XBS5_ILP32_OFFBIG_LINTFLAGS", 27},
	{"CS_XBS5_LP64_OFF64_CFLAGS", 28},
	{"CS_XBS5_LP64_OFF64_LDFLAGS", 29},
	{"CS_XBS5_LP64_OFF64_LIBS", 30},
	{"CS_XBS5_LP64_OFF64_LINTFLAGS", 31},
	{"CS_XBS5_LPBIG_OFFBIG_CFLAGS", 32},
	{"CS_XBS5_LPBIG_OFFBIG_LDFLAGS", 33},
	{"CS_XBS5_LPBIG_OFFBIG_LIBS", 34},
	{"CS_XBS5_LPBIG_OFFBIG_LINTFLAGS", 35},
}

// The trampolines set errno to 0 before they call the function: its result
// is also -1 (or 0 for confstr) when there is no limit or no value, which
// leaves errno as it is.
var (
	posix_pathconf_trampoline_addr  uintptr
	posix_fpathconf_trampoline_addr uintptr
	posix_confstr_trampoline_addr   uintptr
)

//go:cgo_import_dynamic posix_libc_pathconf pathconf "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic posix_libc_fpathconf fpathconf "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic posix_libc_confstr confstr "/usr/lib/libSystem.B.dylib"

// posix_pathconf is pathconf(2): the limit, -1 for none.
func posix_pathconf(path string, name int) (int64, error) {
	p, err := unix.BytePtrFromString(path)
	if err != nil {
		return -1, err
	}
	r1, _, errno := posix_syscall(posix_pathconf_trampoline_addr, uintptr(unsafe.Pointer(p)), uintptr(name), 0)
	if errno != 0 {
		return -1, errno
	}
	return int64(r1), nil
}

// posix_fpathconf is fpathconf(2): the limit, -1 for none.
func posix_fpathconf(fd int, name int) (int64, error) {
	r1, _, errno := posix_syscall(posix_fpathconf_trampoline_addr, uintptr(fd), uintptr(name), 0)
	if errno != 0 {
		return -1, errno
	}
	return int64(r1), nil
}

// confstr_names are the names of confstr on this system.
func confstr_names() []constdef { return posix_constants_confstr }

// posix_confstr is confstr(3): ok is false for a name without a value.
func posix_confstr(name int) (value string, ok bool, err error) {
	buffer := make([]byte, 255)
	for {
		r1, _, errno := posix_syscallPtr(posix_confstr_trampoline_addr, uintptr(name),
			uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)))
		if r1 == 0 {
			if errno != 0 {
				return "", false, errno
			}
			return "", false, nil
		}
		if n := int(r1); n <= len(buffer) {
			return string(buffer[:n-1]), true, nil
		}
		buffer = make([]byte, r1)
	}
}
