//go:build !darwin && !linux

package vm

import (
	"os"
)

// sysRemoteExecAccess is the check of the script of sys.remote_exec().
// orochi: the error is that of opening the file.
func sysRemoteExecAccess(ts *ThreadState, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	return f.Close()
}
