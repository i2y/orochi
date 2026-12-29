//go:build darwin || linux

package vm

import "golang.org/x/sys/unix"

// sandboxListenName is SandboxListenHost for the name host in a sandbox.
func sandboxListenName(ts *ThreadState, host string, port int) (string, bool) {
	sb := ts.interp.sandbox
	if !sb.AllowsName(host) {
		sb.note(SandboxRefusedNet, sandboxHostPort(host, port))
		sandboxRaiseHost(ts, host, port)
		return "", false
	}
	var hints addrinfo
	hints.ai_family, hints.ai_socktype = unix.AF_UNSPEC, unix.SOCK_STREAM
	res, code, ok := sock_getaddrinfo(ts, cstr(host), cstring{}, hints)
	if !ok {
		return "", false
	}
	if code != 0 {
		PyErr_Format(ts, PyExc_OSError, "%s: the name has no address", host)
		return "", false
	}
	addrs := sandbox_addrinfo_addrs(res)
	sb.Learn(host, addrs)
	at := ""
	for _, a := range addrs {
		if !sb.AllowsAddr(a, port) {
			continue
		}
		if a.Unmap().Is4() { // first, as Go's net.Listen takes them
			return a.Unmap().String(), true
		}
		if at == "" {
			at = a.String()
		}
	}
	if at == "" {
		for _, a := range addrs[:min(1, len(addrs))] {
			sb.noteAddr(a, port)
		}
		sandboxRaiseHost(ts, host, port)
		return "", false
	}
	return at, true
}
