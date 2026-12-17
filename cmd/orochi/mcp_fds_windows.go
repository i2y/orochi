//go:build windows

package main

import (
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

// protectStandardFDs duplicates the client's standard handles for the
// protocol and changes the process's standard handles: output becomes the
// error handle and input the NUL device. Windows has no POSIX descriptors
// to dup2, so this does what the standard library and x/sys make possible:
// future GetStdHandle callers and child processes see the replacement
// handles. It cannot rewrite os.Stdin and os.Stdout, whose handles Go
// captures when the os package starts, nor a C runtime's fd table; code
// that uses handles captured before this point is not protected.
func protectStandardFDs() (stdin, stdout *os.File, err error) {
	process := windows.CurrentProcess()
	duplicate := func(handle windows.Handle, inherit bool, name string) (windows.Handle, error) {
		var duplicated windows.Handle
		err := windows.DuplicateHandle(process, handle, process, &duplicated, 0, inherit, windows.DUPLICATE_SAME_ACCESS)
		if err != nil {
			return 0, fmt.Errorf("duplicate %s: %w", name, err)
		}
		return duplicated, nil
	}

	outHandle, err := windows.GetStdHandle(windows.STD_OUTPUT_HANDLE)
	if err != nil {
		return nil, nil, fmt.Errorf("get standard output: %w", err)
	}
	errHandle, err := windows.GetStdHandle(windows.STD_ERROR_HANDLE)
	if err != nil {
		return nil, nil, fmt.Errorf("get standard error: %w", err)
	}
	inHandle, err := windows.GetStdHandle(windows.STD_INPUT_HANDLE)
	if err != nil {
		return nil, nil, fmt.Errorf("get standard input: %w", err)
	}
	duplicatedOut, err := duplicate(outHandle, false, "standard output")
	if err != nil {
		return nil, nil, err
	}
	duplicatedIn, err := duplicate(inHandle, false, "standard input")
	if err != nil {
		windows.CloseHandle(duplicatedOut)
		return nil, nil, err
	}
	nul, err := os.OpenFile("NUL", os.O_RDONLY, 0)
	if err != nil {
		windows.CloseHandle(duplicatedIn)
		windows.CloseHandle(duplicatedOut)
		return nil, nil, fmt.Errorf("open NUL: %w", err)
	}
	// SetStdHandle does not duplicate its handle. Make a raw duplicate for
	// it: a duplicate wrapped in an os.File would be closed by the file's
	// finalizer, while the process needs this one until it exits.
	nulHandle, err := duplicate(windows.Handle(nul.Fd()), true, "null device")
	nul.Close()
	if err != nil {
		windows.CloseHandle(duplicatedIn)
		windows.CloseHandle(duplicatedOut)
		return nil, nil, err
	}
	if err := windows.SetStdHandle(windows.STD_OUTPUT_HANDLE, errHandle); err != nil {
		windows.CloseHandle(nulHandle)
		windows.CloseHandle(duplicatedIn)
		windows.CloseHandle(duplicatedOut)
		return nil, nil, fmt.Errorf("point standard output at standard error: %w", err)
	}
	if err := windows.SetStdHandle(windows.STD_INPUT_HANDLE, nulHandle); err != nil {
		windows.SetStdHandle(windows.STD_OUTPUT_HANDLE, outHandle)
		windows.CloseHandle(nulHandle)
		windows.CloseHandle(duplicatedIn)
		windows.CloseHandle(duplicatedOut)
		return nil, nil, fmt.Errorf("point standard input at NUL: %w", err)
	}

	stdin = os.NewFile(uintptr(duplicatedIn), "mcp-protocol-stdin")
	stdout = os.NewFile(uintptr(duplicatedOut), "mcp-protocol-stdout")
	return stdin, stdout, nil
}
