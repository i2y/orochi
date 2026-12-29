// What a server that Go code runs for the Python code of an interpreter
// (orochi.serve, internal/web/serve) may do in the interpreter's sandbox: the
// server has the sockets, so it asks here what socket.bind would ask.

package vm

import (
	"net/netip"
	"os"
	"strconv"
)

// SandboxServes reports whether a server may run in the process of ts: there is
// no sandbox, or one for a process that is the code's own (the orochi command),
// whose other interpreters share it (PyConfig_Another). Otherwise it raises the
// PermissionError and returns false.
func SandboxServes(ts *ThreadState) bool {
	if sandboxOwnProcess(ts) {
		return true
	}
	sandboxForbid(ts)
	return false
}

// SandboxListenHost checks that the code of ts may serve at host, a name, an
// address or "" for every address, and port, and returns the host to listen at:
// for a name in a sandbox one of the addresses that it may lead to, so that
// nothing looks it up again. It returns false with an exception raised.
func SandboxListenHost(ts *ThreadState, host string, port int) (string, bool) {
	sb := ts.interp.sandbox
	if sb == nil {
		return host, true
	}
	at := netip.IPv6Unspecified() // takes the connections of IPv4 too
	if host != "" {
		addr, err := netip.ParseAddr(host)
		if err != nil {
			return sandboxListenName(ts, host, port)
		}
		at = addr
	}
	if !sb.AllowsAddr(at, port) {
		sb.noteAddr(at, port)
		sandboxRaiseHost(ts, host, port)
		return "", false
	}
	return host, true
}

// sandboxRaiseHost raises the PermissionError for host and port.
func sandboxRaiseHost(ts *ThreadState, host string, port int) {
	sandboxRaise(ts, errSandboxDenied, PyUnicode_FromString(host+":"+strconv.Itoa(port)))
}

// SandboxReadFile reads the file name for the code of ts, with the rights of
// its sandbox, if it has one. The code cannot see the contents of
// SandboxConfig.HostFiles, which come first.
func SandboxReadFile(ts *ThreadState, name string) ([]byte, error) {
	sb := ts.interp.sandbox
	if sb == nil {
		return os.ReadFile(name)
	}
	if data, ok := sb.hostFiles[name]; ok {
		return data, nil
	}
	return sb.readFile(name)
}

// SandboxRaise raises the PermissionError of err, when it is a refusal of a
// sandbox, with name as its file, and reports whether it is one.
func SandboxRaise(ts *ThreadState, err error, name string) bool {
	if _, ok := sandboxErrno(err); !ok {
		return false
	}
	sandboxRaise(ts, err, PyUnicode_FromString(name))
	return true
}
