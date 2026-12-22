//go:build darwin

// The darwin backend of multiprocessing_semaphore_unix.go: the POSIX
// named-semaphore functions of libSystem, called through the dynamic
// trampolines orochi uses for the rest of its macOS libc interface.
// macOS has no sem_timedwait; the acquire implementation's polling loop is
// the fallback of CPython's semaphore.c there. Its sem_getvalue is broken,
// as CPython's configure detects.

package vm

import (
	"runtime"
	"unsafe"

	"golang.org/x/sys/unix"
)

const multiprocessingBrokenSemGetvalue = true
const multiprocessingSEM_VALUE_MAX_platform = 32767

var multiprocessingConfigureFlags = []multiprocessingConfigureFlag{
	{name: "HAVE_SEM_OPEN", value: 1},
	{name: "HAVE_BROKEN_SEM_GETVALUE", value: 1},
}

var multiprocessing_sem_open_trampoline_addr uintptr

//go:cgo_import_dynamic multiprocessing_libc_sem_open sem_open "/usr/lib/libSystem.B.dylib"

var multiprocessing_sem_close_trampoline_addr uintptr

//go:cgo_import_dynamic multiprocessing_libc_sem_close sem_close "/usr/lib/libSystem.B.dylib"

var multiprocessing_sem_post_trampoline_addr uintptr

//go:cgo_import_dynamic multiprocessing_libc_sem_post sem_post "/usr/lib/libSystem.B.dylib"

var multiprocessing_sem_trywait_trampoline_addr uintptr

//go:cgo_import_dynamic multiprocessing_libc_sem_trywait sem_trywait "/usr/lib/libSystem.B.dylib"

var multiprocessing_sem_unlink_trampoline_addr uintptr

//go:cgo_import_dynamic multiprocessing_libc_sem_unlink sem_unlink "/usr/lib/libSystem.B.dylib"

func multiprocessingCString(name string) (*byte, []byte) {
	buf := append([]byte(name), 0)
	return &buf[0], buf
}

func multiprocessingSemOpen(name string, create bool, value int64) (uintptr, int) {
	if errno := multiprocessingSemValidateName(name); errno != 0 {
		return 0, errno
	}
	cname, buf := multiprocessingCString(name)
	var r1 uintptr
	var errno unix.Errno
	if create {
		r1, _, errno = posixsubprocess_rawSyscall6(multiprocessing_sem_open_trampoline_addr,
			uintptr(unsafe.Pointer(cname)), uintptr(unix.O_CREAT|unix.O_EXCL), 0o600, uintptr(value), 0, 0)
	} else {
		r1, _, errno = posixsubprocess_rawSyscall(multiprocessing_sem_open_trampoline_addr,
			uintptr(unsafe.Pointer(cname)), 0, 0)
	}
	runtime.KeepAlive(buf)
	if r1 == ^uintptr(0) { // SEM_FAILED is (sem_t *)-1 on darwin
		if errno == 0 {
			return 0, int(unix.EIO)
		}
		return 0, int(errno)
	}
	return r1, 0
}

func multiprocessingSemCloseHandle(handle uintptr) {
	posixsubprocess_rawSyscall(multiprocessing_sem_close_trampoline_addr, handle, 0, 0)
}

func multiprocessingSemTryAcquire(ts *ThreadState, handle uintptr) (bool, int) {
	r1, _, errno := posixsubprocess_rawSyscall(multiprocessing_sem_trywait_trampoline_addr, handle, 0, 0)
	if int(int32(r1)) == 0 {
		return true, 0
	}
	if errno == unix.EAGAIN {
		return false, 0
	}
	return false, int(errno)
}

func multiprocessingSemRelease(ts *ThreadState, handle uintptr, checkMax int64) int {
	r1, _, errno := posixsubprocess_rawSyscall(multiprocessing_sem_post_trampoline_addr, handle, 0, 0)
	if int(int32(r1)) == 0 {
		return 0
	}
	return int(errno)
}

func multiprocessingSemValue(ts *ThreadState, handle uintptr) (int64, int) {
	// Unreachable on darwin: _get_value raises NotImplementedError and
	// _is_zero has CPython's trywait fallback. semaphore.c's release path
	// likewise avoids sem_getvalue.
	return 0, int(unix.ENOSYS)
}

func multiprocessingSemUnlink(name string) int {
	cname, buf := multiprocessingCString(name)
	r1, _, errno := posixsubprocess_rawSyscall(multiprocessing_sem_unlink_trampoline_addr,
		uintptr(unsafe.Pointer(cname)), 0, 0)
	runtime.KeepAlive(buf)
	if int(int32(r1)) == 0 {
		return 0
	}
	return int(errno)
}

// multiprocessingSemValidateName is the PSEMNAMLEN limit of macOS's
// POSIX semaphore namespace: the terminator leaves 30 bytes including the
// leading slash, hence 29 after it.
func multiprocessingSemValidateName(name string) int {
	trimmed := name
	if len(trimmed) > 0 && trimmed[0] == '/' {
		trimmed = trimmed[1:]
	}
	if len(trimmed) > 29 {
		return 63 // ENAMETOOLONG
	}
	return 0
}
