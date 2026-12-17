//go:build linux && (amd64 || arm64 || loong64 || riscv64)

package fdlimit

import "unsafe"

// RLIMIT_NOFILE of linux's asm-generic/resource.h, which these
// architectures use.
const rlimitNofile = 7

// rawSyscall6 makes a system call without entering or leaving the Go
// scheduler. syscall.RawSyscall6 is a nosplit function that the syscall
// package makes available to linkname (syscall/syscall_linux.go), and it
// reads no package state, so calling it before syscall's init is safe;
// its err result is syscall.Errno, a uintptr. fdlimit_linux.s, which is
// empty, lets this declaration have no body.
//
//go:linkname rawSyscall6 syscall.RawSyscall6
func rawSyscall6(trap, a1, a2, a3, a4, a5, a6 uintptr) (r1, r2, err uintptr)

// getrlimitNofile is prlimit64(0, RLIMIT_NOFILE, NULL, &old), the
// getrlimit of Go's syscall package and of glibc.
func getrlimitNofile() (cur, max uint64, ok bool) {
	var lim struct{ cur, max uint64 } // struct rlimit64
	_, _, errno := rawSyscall6(sysPrlimit64, 0, rlimitNofile, 0, uintptr(unsafe.Pointer(&lim)), 0, 0)
	if errno != 0 {
		return 0, 0, false
	}
	return lim.cur, lim.max, true
}
