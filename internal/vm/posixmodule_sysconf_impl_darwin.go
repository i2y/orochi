//go:build darwin

// darwin's sysconf, called through libSystem as posixmodule.c does.

package vm

var posix_zeroerrno_trampoline_addr uintptr

//go:cgo_import_dynamic posix_libc___error __error "/usr/lib/libSystem.B.dylib"

// posix_sysconf is the C library's sysconf: its value, or -1 and errno,
// which the trampoline sets to 0 before the call: sysconf may return -1
// without setting it, and only a nonzero errno is an error.
func posix_sysconf(name int) (int64, int) {
	r1, _, errno := posix_syscall(posix_sysconf_trampoline_addr, uintptr(name), 0, 0)
	return int64(r1), int(errno)
}
