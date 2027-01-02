// What the host's Go code asks the sandbox of an interpreter for itself, before
// it opens a file or a connection for the Python code (the root package's
// Permissions). The functions need no GIL, and any number of goroutines may
// call them at once.

package vm

import (
	"errors"
	"net/netip"
	"syscall"
)

// PyThreadState_Sandbox returns the sandbox of the interpreter of ts, or nil.
func PyThreadState_Sandbox(ts *ThreadState) *Sandbox { return ts.interp.sandbox }

// released reports whether the last interpreter with sb has ended. The entries for
// files are closed then and refuse by themselves.
func (sb *Sandbox) released() bool { return sb.refs.Load() <= 0 }

// CheckHost checks a connection to host, an address or a name, at port: nil, or
// the denial when no address of the host could be reached. Where a name leads
// is for CheckDial, as nothing is looked up here.
func (sb *Sandbox) CheckHost(host string, port int) error {
	if sb.released() {
		return errSandboxDenied
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		return sb.CheckDial("", addr, port)
	}
	if sb.AllowsName(host) && sb.net.namePort(sandboxHostName(host), port) {
		return nil
	}
	sb.note(SandboxRefusedNet, sandboxHostPort(host, port))
	return errSandboxDenied
}

// namePort reports whether an entry allows port for name, which has an entry, or
// for addresses that the name could lead to.
func (n *sandboxNet) namePort(name string, port int) bool {
	for i := range n.rules {
		r := &n.rules[i]
		if (r.port == 0 || r.port == port) && (r.prefix.IsValid() || r.matchName(name)) {
			return true
		}
	}
	return false
}

// CheckDial checks a connection to addr at port, to which the lookup of name has
// led ("" for an address that was given): nil, or the denial. It decides as
// Learn and AllowsAddr do for the code, without learning the address.
func (sb *Sandbox) CheckDial(name string, addr netip.Addr, port int) error {
	if sb.released() {
		return errSandboxDenied
	}
	if sb.AllowsAddr(addr, port) {
		return nil
	}
	if name = sandboxHostName(name); name != "" {
		for i := range sb.net.rules {
			r := &sb.net.rules[i]
			if r.matchName(name) && (r.port == 0 || r.port == port) && sb.net.leads(r, addr) {
				return nil
			}
		}
	}
	sb.noteAddr(addr, port)
	return errSandboxDenied
}

// PyErr_SetFromFileError raises the OSError of err, a refusal of a sandbox or an
// error of the system, with filename as open raises it. It returns false, and
// raises nothing, when err is neither.
func PyErr_SetFromFileError(ts *ThreadState, err error, filename string) bool {
	errno, ok := sandboxErrno(err)
	if !ok {
		var en syscall.Errno
		if !errors.As(err, &en) {
			return false
		}
		errno = int(en)
	}
	// PyErr_SetFromErrnoWithFilename takes "" for no name.
	if name := PyUnicode_DecodeFSDefault(ts, filename); !name.IsNULL() {
		PyErr_SetFromErrnoWithFilenameObject(ts, PyExc_OSError, errno, name)
	}
	return true
}
