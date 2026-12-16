//go:build darwin || linux

package main

import (
	"errors"
	"fmt"
	"os/exec"
	"syscall"
	"testing"
)

// A signal that the program does not handle takes its default action, as
// in CPython's python3: SIGALRM, SIGUSR1 and the others that Go's runtime
// ignores end the process.
func TestUnhandledSignalEndsCommand(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGALRM, syscall.SIGUSR1, syscall.SIGUSR2, syscall.SIGVTALRM} {
		src := fmt.Sprintf("import os, time\nos.kill(os.getpid(), %d)\ntime.sleep(5)\nprint('alive')", int(sig))
		err := runCommand(t, "-I", "-c", src)
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Errorf("%v: the command ended with %v, want death by the signal", sig, err)
			continue
		}
		ws, ok := exitErr.Sys().(syscall.WaitStatus)
		if !ok || !ws.Signaled() || ws.Signal() != sig {
			t.Errorf("%v: the command ended with %v, want death by the signal", sig, err)
		}
	}
}

// signal.getsignal reports SIG_DFL for them, and a handler, SIG_IGN and
// SIG_DFL set again behave as in CPython.
func TestSignalActionsOfCommand(t *testing.T) {
	src := `import os, signal, time
assert signal.getsignal(signal.SIGUSR1) == signal.SIG_DFL
assert signal.getsignal(signal.SIGALRM) == signal.SIG_DFL
got = []
signal.signal(signal.SIGUSR1, lambda s, f: got.append(s))
os.kill(os.getpid(), signal.SIGUSR1)
time.sleep(0.1)
assert got == [signal.SIGUSR1], got
signal.signal(signal.SIGUSR1, signal.SIG_IGN)
os.kill(os.getpid(), signal.SIGUSR1)
time.sleep(0.1)
signal.signal(signal.SIGUSR1, signal.SIG_DFL)
os.kill(os.getpid(), signal.SIGUSR1)
time.sleep(5)
`
	err := runCommand(t, "-I", "-c", src)
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("the command ended with %v, want death by SIGUSR1", err)
	}
	ws, ok := exitErr.Sys().(syscall.WaitStatus)
	if !ok || !ws.Signaled() || ws.Signal() != syscall.SIGUSR1 {
		t.Fatalf("the command ended with %v, want death by SIGUSR1", err)
	}
}
