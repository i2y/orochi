//go:build darwin || linux

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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

// The command starts with the signal mask that it inherits, as python3
// does: a blocked signal stays pending, whoever sends it, and takes its
// action when it is unblocked. Its own children get the mask too. (The
// signals that Go's runtime unblocks when it starts, SIGTERM among them, are
// not inherited.)
func TestCommandInheritsSignalMask(t *testing.T) {
	child := `import os, signal, subprocess, sys
mask = {signal.SIGUSR1, signal.SIGUSR2}
assert signal.pthread_sigmask(signal.SIG_BLOCK, []) == mask
if sys.argv[1] == 'outer':
    subprocess.run([sys.executable, '-I', '-c', sys.argv[2], 'inner'], check=True)
signal.raise_signal(signal.SIGUSR1)
os.kill(os.getpid(), signal.SIGUSR2)
assert signal.sigwait([signal.SIGUSR2]) == signal.SIGUSR2
assert signal.sigpending() == {signal.SIGUSR1}, signal.sigpending()
got = []
signal.signal(signal.SIGUSR1, lambda s, f: got.append(s))
signal.pthread_sigmask(signal.SIG_UNBLOCK, mask)
assert got == [signal.SIGUSR1], got
os.kill(os.getpid(), signal.SIGUSR1)
assert got == [signal.SIGUSR1] * 2, got
if sys.argv[1] == 'outer':
    os.kill(os.getpid(), signal.SIGUSR2)
    signal.pause()
`
	src := `import os, signal, subprocess, sys
child = sys.argv[1]
args = [sys.executable, '-I', '-c', child, 'outer', child]
pid = os.posix_spawn(sys.executable, args, os.environ, setsigmask=[signal.SIGUSR1, signal.SIGUSR2])
print(os.waitstatus_to_exitcode(os.waitpid(pid, 0)[1]), flush=True)
signal.pthread_sigmask(signal.SIG_BLOCK, [signal.SIGUSR1, signal.SIGUSR2])
print(subprocess.run(args, start_new_session=True).returncode, flush=True)
`
	cmd := exec.Command(os.Args[0], "-I", "-c", src, child)
	cmd.Env = append(os.Environ(), "OROCHI_TEST_MAIN=1")
	out, err := cmd.CombinedOutput()
	if want := fmt.Sprintf("-%d\n-%[1]d\n", int(syscall.SIGUSR2)); err != nil || string(out) != want {
		t.Errorf("%v, output:\n%s\nwant:\n%s", err, out, want)
	}
}

// orochi -m venv DIR makes an environment with pip, as CPython's does: venv
// starts DIR/bin/orochi-main -m ensurepip, which installs the pip wheel that
// the embedded standard library carries. The environment's python is a
// symlink to the test binary, so the children run as the command through
// OROCHI_TEST_MAIN, which they inherit.
func TestVenvInstallsPip(t *testing.T) {
	if testing.Short() {
		t.Skip("venv runs ensurepip, which takes seconds")
	}
	dir := filepath.Join(t.TempDir(), "env")
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(os.Args[0], args...)
		cmd.Env = append(os.Environ(), "OROCHI_TEST_MAIN=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("orochi %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	run("-m", "venv", dir)
	python := filepath.Join(dir, "bin", "python")
	runPython := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(python, args...)
		cmd.Env = append(os.Environ(), "OROCHI_TEST_MAIN=1")
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("python %v: %v", args, err)
		}
		return string(out)
	}
	if got := runPython("-m", "pip", "--version"); !strings.HasPrefix(got, "pip 26.3 from ") {
		t.Errorf("python -m pip --version printed %q, want pip 26.3", got)
	}
	if got := runPython("-m", "pip", "list", "--format=freeze"); !strings.Contains(got, "pip==26.3\n") {
		t.Errorf("python -m pip list printed %q, want pip==26.3", got)
	}
}
