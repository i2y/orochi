//go:build darwin || linux

package vm

import (
	"golang.org/x/sys/unix"
)

// sysRemoteExecAccess is the access(path, F_OK | R_OK) of
// sys.remote_exec().
func sysRemoteExecAccess(ts *ThreadState, path string) error {
	if sb := ts.interp.sandbox; sb != nil {
		// orochi: a Read entry (sandbox.go).
		return sb.Access(path, unix.F_OK|unix.R_OK, true, false)
	}
	return unix.Access(path, unix.F_OK|unix.R_OK)
}
