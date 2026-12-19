//go:build linux

package orochi

import "golang.org/x/sys/unix"

// The architecture that the seccomp filter allows: AArch64; the 32-bit ABI
// of arm is another architecture.
const (
	seccompAuditArch = unix.AUDIT_ARCH_AARCH64
	seccompX32       = false
)

var seccompArchDenied []uintptr
