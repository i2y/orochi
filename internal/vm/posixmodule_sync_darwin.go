// The C library functions of posixmodule_sync_unix.go and
// posixmodule_chflags_darwin.go that golang.org/x/sys/unix does not have
// on darwin, called through libSystem.

package vm

import (
	"unsafe"

	"golang.org/x/sys/unix"
)

var (
	posix_lockf_trampoline_addr    uintptr
	posix_lchflags_trampoline_addr uintptr
)

//go:cgo_import_dynamic posix_libc_lockf lockf "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic posix_libc_lchflags lchflags "/usr/lib/libSystem.B.dylib"

// lockf is lockf(3).
func lockf(fd int, command int, length int64) error {
	_, _, errno := posix_syscall(posix_lockf_trampoline_addr, uintptr(fd), uintptr(command), uintptr(length))
	if errno != 0 {
		return errno
	}
	return nil
}

// lchflags is lchflags(2).
func lchflags(path string, flags uint64) error {
	p, err := unix.BytePtrFromString(path)
	if err != nil {
		return err
	}
	_, _, errno := posix_syscall(posix_lchflags_trampoline_addr, uintptr(unsafe.Pointer(p)), uintptr(flags), 0)
	if errno != 0 {
		return errno
	}
	return nil
}
