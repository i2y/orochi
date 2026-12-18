//go:build unix

package orochi

import (
	"os/exec"
	"syscall"
)

// setChildAttrs puts the child in a process group of its own, which killChild
// kills with the subprocesses of the code.
func setChildAttrs(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func killChild(cmd *exec.Cmd) {
	if cmd.Process != nil {
		syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		cmd.Process.Kill()
	}
}
