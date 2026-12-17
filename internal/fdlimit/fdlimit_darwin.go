//go:build darwin

package fdlimit

import "unsafe"

// RLIMIT_NOFILE of darwin's sys/resource.h.
const rlimitNofile = 8

// rawSyscall calls a C library function through its trampoline, without
// entering or leaving the Go scheduler. The runtime defines it for
// syscall (runtime/sys_darwin.go pushes syscall_rawSyscall to
// syscall.rawSyscall), so it needs no package to be initialized; its
// err result is syscall.Errno, a uintptr.
//
//go:linkname rawSyscall syscall.rawSyscall
//go:nosplit
func rawSyscall(fn, a1, a2, a3 uintptr) (r1, r2, err uintptr)

var getrlimit_trampoline_addr uintptr

//go:cgo_import_dynamic fdlimit_libc_getrlimit getrlimit "/usr/lib/libSystem.B.dylib"

// getrlimitNofile is getrlimit(RLIMIT_NOFILE) of the C library.
func getrlimitNofile() (cur, max uint64, ok bool) {
	var lim struct{ cur, max uint64 } // struct rlimit: two rlim_t
	_, _, errno := rawSyscall(getrlimit_trampoline_addr, rlimitNofile, uintptr(unsafe.Pointer(&lim)), 0)
	if errno != 0 {
		return 0, 0, false
	}
	return lim.cur, lim.max, true
}
