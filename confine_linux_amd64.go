//go:build linux

package orochi

import "golang.org/x/sys/unix"

// The architecture that the seccomp filter allows: x86-64, without its x32
// ABI (the system calls with __X32_SYSCALL_BIT); the i386 ABI is another
// architecture.
const (
	seccompAuditArch = unix.AUDIT_ARCH_X86_64
	seccompX32       = true
)

// seccompArchDenied are the system calls of the architecture that the filter
// refuses: the I/O ports.
var seccompArchDenied = []uintptr{unix.SYS_IOPL, unix.SYS_IOPERM}
