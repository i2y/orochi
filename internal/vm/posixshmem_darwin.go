//go:build darwin

// The darwin shm_open and shm_unlink of _posixshmem. As the rest of
// orochi's macOS libc interface, they call libSystem through dynamic
// trampolines.

package vm

import (
	"runtime"
	"unsafe"
)

var posixshmem_shm_open_trampoline_addr uintptr

//go:cgo_import_dynamic posixshmem_libc_shm_open shm_open "/usr/lib/libSystem.B.dylib"

var posixshmem_shm_unlink_trampoline_addr uintptr

//go:cgo_import_dynamic posixshmem_libc_shm_unlink shm_unlink "/usr/lib/libSystem.B.dylib"

func posixshmemShmOpen(name string, flags int, mode int) (int, int) {
	cname, buf := multiprocessingCString(name)
	r1, _, errno := posixsubprocess_rawSyscall(posixshmem_shm_open_trampoline_addr,
		uintptr(unsafe.Pointer(cname)), uintptr(flags), uintptr(mode))
	runtime.KeepAlive(buf)
	return int(int32(r1)), int(errno)
}

func posixshmemShmUnlink(name string) (int, int) {
	cname, buf := multiprocessingCString(name)
	r1, _, errno := posixsubprocess_rawSyscall(posixshmem_shm_unlink_trampoline_addr,
		uintptr(unsafe.Pointer(cname)), 0, 0)
	runtime.KeepAlive(buf)
	return int(int32(r1)), int(errno)
}
