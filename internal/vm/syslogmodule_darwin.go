// The darwin part of syslogmodule.go: the functions of libSystem. A message
// written to the socket /var/run/syslog does not reach the unified log of
// macOS, which log(1) shows; one of libSystem's syslog(3) does.

package vm

import (
	"runtime"
	"sync"
	"unsafe"
)

var syslog_platform_constants = []syslog_constant{
	{"LOG_NETINFO", 12 << 3},
	{"LOG_REMOTEAUTH", 13 << 3},
	{"LOG_INSTALL", 14 << 3},
	{"LOG_RAS", 15 << 3},
	{"LOG_LAUNCHD", 24 << 3},
}

// syslog_libc is the C library's syslog, whose state is the process's.
type syslog_libc struct{}

// syslog_process is what the runs of the process share: the lock of the
// functions of libSystem, and the ident of openlog(), which libSystem does
// not copy and later reads.
var syslog_process struct {
	sync.Mutex
	ident []byte
}

var (
	syslog_openlog_trampoline_addr    uintptr
	syslog_closelog_trampoline_addr   uintptr
	syslog_setlogmask_trampoline_addr uintptr
	syslog_vsyslog_trampoline_addr    uintptr
)

//go:cgo_import_dynamic syslog_libc_openlog openlog "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic syslog_libc_closelog closelog "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic syslog_libc_setlogmask setlogmask "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic syslog_libc_vsyslog vsyslog "/usr/lib/libSystem.B.dylib"

func (*syslog_libc) openlog(ident string, logopt, facility int32) {
	syslog_process.Lock()
	defer syslog_process.Unlock()
	cident := append([]byte(ident), 0)
	posix_syscall(syslog_openlog_trampoline_addr, uintptr(unsafe.Pointer(&cident[0])), uintptr(logopt), uintptr(facility))
	syslog_process.ident = cident
}

func (*syslog_libc) closelog() {
	syslog_process.Lock()
	defer syslog_process.Unlock()
	posix_syscall(syslog_closelog_trampoline_addr, 0, 0, 0)
}

func (*syslog_libc) setlogmask(maskpri int32) int32 {
	syslog_process.Lock()
	defer syslog_process.Unlock()
	r, _, _ := posix_syscall(syslog_setlogmask_trampoline_addr, uintptr(maskpri), 0, 0)
	return int32(r)
}

// syslog is syslog(priority, "%s", message), by vsyslog(): a va_list is a
// pointer to the arguments on arm64, and on amd64 one to a struct that says
// that the registers are used up and where the other arguments are.
func (*syslog_libc) syslog(rt *_PyRuntimeState, priority int32, message string) {
	syslog_process.Lock()
	defer syslog_process.Unlock()
	format := []byte("%s\x00")
	cmessage := append([]byte(message), 0)
	args := &[1]unsafe.Pointer{unsafe.Pointer(&cmessage[0])}
	list := unsafe.Pointer(args)
	if runtime.GOARCH == "amd64" {
		list = unsafe.Pointer(&struct {
			gp_offset, fp_offset uint32
			overflow_arg_area    unsafe.Pointer
			reg_save_area        unsafe.Pointer
		}{48, 176, list, nil})
	}
	posix_syscall(syslog_vsyslog_trampoline_addr, uintptr(priority), uintptr(unsafe.Pointer(&format[0])), uintptr(list))
	runtime.KeepAlive(list)
	runtime.KeepAlive(args)
	runtime.KeepAlive(cmessage)
	runtime.KeepAlive(format)
}
