//go:build linux && !amd64 && !arm64

package orochi

import (
	"fmt"
	"runtime"

	"github.com/i2y/orochi/internal/hostapi"
)

// The seccomp filter of the confinement is written for amd64 and arm64.

func confineHost(c *childConfig, sandbox *Sandbox, init *childInit) error {
	return fmt.Errorf("orochi: ExecOptions.Confine: the confinement of the child process is not implemented on linux/%s; set Confine to ConfineNone to rely on orochi's own checks", runtime.GOARCH)
}

func confineSelf(p confinePolicy, carry *confineCarry) (*childConfined, error) {
	return nil, fmt.Errorf("the confinement is not implemented on linux/%s", runtime.GOARCH)
}

// confineResumeCarry is the second stage of Linux's confinement, which
// this system does not have.
func confineResumeCarry() (*confineCarry, error) { return nil, nil }

func confineCommand(c hostapi.CommandConfinement) error {
	return fmt.Errorf("the confinement is not implemented on linux/%s", runtime.GOARCH)
}

func checkCommandConfined() error { return fmt.Errorf("the process is not confined") }
