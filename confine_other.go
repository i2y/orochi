//go:build !linux && !darwin

package orochi

import (
	"fmt"
	"runtime"

	"github.com/i2y/orochi/internal/hostapi"
)

// The operating system's confinement of the child process is implemented on
// Linux and macOS.

func confineHost(c *childConfig, sandbox *Sandbox, init *childInit) error {
	return fmt.Errorf("orochi: ExecOptions.Confine: the confinement of the child process is not implemented on %s; set Confine to ConfineNone to rely on orochi's own checks", runtime.GOOS)
}

func confineSelf(p confinePolicy, carry *confineCarry) (*childConfined, error) {
	return nil, fmt.Errorf("the confinement is not implemented on %s", runtime.GOOS)
}

// confineResumeCarry is the second stage of Linux's confinement, which
// this system does not have.
func confineResumeCarry() (*confineCarry, error) { return nil, nil }

func confineCommand(c hostapi.CommandConfinement) error {
	return fmt.Errorf("the confinement is not implemented on %s", runtime.GOOS)
}

func checkCommandConfined() error { return fmt.Errorf("the process is not confined") }
