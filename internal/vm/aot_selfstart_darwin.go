package vm

import (
	"encoding/binary"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

var libproc_pidpath_trampoline_addr uintptr

//go:cgo_import_dynamic libproc_proc_pidpath proc_pidpath "/usr/lib/libSystem.B.dylib"

// readProcessInfo returns the process pid, or false when there is none or
// the system does not tell its executable. The command line and the
// environment of another user's process are missing.
func readProcessInfo(pid int) (processInfo, bool) {
	if pid <= 0 {
		return processInfo{}, false
	}
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return processInfo{}, false
	}
	p := processInfo{pid: pid, ppid: int(kp.Eproc.Ppid)}
	buf := make([]byte, 4*unix.PathMax) // PROC_PIDPATHINFO_MAXSIZE
	n, _, _ := posixsubprocess_rawSyscall(libproc_pidpath_trampoline_addr,
		uintptr(pid), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	runtime.KeepAlive(buf)
	if int32(n) > 0 {
		p.exe = string(buf[:int32(n)])
	}
	if data, err := unix.SysctlRaw("kern.procargs2", pid); err == nil {
		p.args, p.env = parseProcargs(data)
	}
	return p, true
}

// parseProcargs returns the command line and the environment in data, the
// value of the sysctl kern.procargs2: the number of arguments, the path of
// the executable, NUL bytes, the arguments and the environment, and then an
// empty string before strings that the kernel adds.
func parseProcargs(data []byte) (args, env []string) {
	if len(data) < 4 {
		return nil, nil
	}
	argc := int(int32(binary.NativeEndian.Uint32(data)))
	_, rest, _ := strings.Cut(string(data[4:]), "\x00")
	rest = strings.TrimLeft(rest, "\x00")
	for len(args) < argc {
		arg, tail, ok := strings.Cut(rest, "\x00")
		if !ok {
			return args, nil
		}
		args, rest = append(args, arg), tail
	}
	for {
		entry, tail, ok := strings.Cut(rest, "\x00")
		if !ok || entry == "" {
			return args, env
		}
		env, rest = append(env, entry), tail
	}
}
