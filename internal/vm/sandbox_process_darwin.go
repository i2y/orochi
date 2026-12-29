package vm

import "os"

var libsandbox_check_trampoline_addr uintptr

//go:cgo_import_dynamic libsandbox_sandbox_check sandbox_check "/usr/lib/libSystem.B.dylib"

// ProcessIsSandboxed reports whether a Seatbelt profile already confines this
// process: sandbox_check(3) without an operation. A process that has one can
// add no other.
func ProcessIsSandboxed() bool {
	r, _, _ := posixsubprocess_rawSyscall(libsandbox_check_trampoline_addr, uintptr(os.Getpid()), 0, 0)
	return int32(r) == 1
}
