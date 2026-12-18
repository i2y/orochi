//go:build !unix

package orochi

import "os/exec"

func setChildAttrs(cmd *exec.Cmd) {}

// killChild kills the process of the child only: the subprocesses of its code
// are not killed on this platform.
func killChild(cmd *exec.Cmd) {
	if cmd.Process != nil {
		cmd.Process.Kill()
	}
}
