//go:build unix

// Package stdfds protects the standard descriptors of a process that talks a
// protocol over them, as orochi --mcp and the child process of an Executor do.
package stdfds

import (
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

// Protect duplicates the process's standard input and output
// for the protocol, then makes the process's own fd 0 and fd 1 harmless
// for Python code: fd 1 is fd 2, and fd 0 is /dev/null. The protocol
// descriptors are close-on-exec so that a subprocess does not inherit a
// second copy of them; its fd 1 is the redirected one.
func Protect() (stdin, stdout *os.File, err error) {
	outFD, err := unix.Dup(1)
	if err != nil {
		return nil, nil, fmt.Errorf("duplicate standard output: %w", err)
	}
	unix.CloseOnExec(outFD)
	if err := unix.Dup2(2, 1); err != nil {
		unix.Close(outFD)
		return nil, nil, fmt.Errorf("point standard output at standard error: %w", err)
	}

	inFD, err := unix.Dup(0)
	if err != nil {
		unix.Close(outFD)
		return nil, nil, fmt.Errorf("duplicate standard input: %w", err)
	}
	unix.CloseOnExec(inFD)
	nullFD, err := unix.Open("/dev/null", unix.O_RDONLY, 0)
	if err != nil {
		unix.Close(inFD)
		unix.Close(outFD)
		return nil, nil, fmt.Errorf("open /dev/null: %w", err)
	}
	if err := unix.Dup2(nullFD, 0); err != nil {
		unix.Close(nullFD)
		unix.Close(inFD)
		unix.Close(outFD)
		return nil, nil, fmt.Errorf("point standard input at /dev/null: %w", err)
	}
	unix.Close(nullFD)

	stdin = os.NewFile(uintptr(inFD), "mcp-protocol-stdin")
	stdout = os.NewFile(uintptr(outFD), "mcp-protocol-stdout")
	return stdin, stdout, nil
}
