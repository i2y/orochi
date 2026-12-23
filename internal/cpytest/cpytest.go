// Package cpytest finds the CPython 3.15 interpreter that differential tests
// compare orochi with: $OROCHI_CPYTHON, else /opt/homebrew/bin/python3, else
// python3 on PATH.
package cpytest

import (
	"context"
	_ "embed"
	"errors"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

var (
	once    sync.Once
	path    string
	whyNone string
)

func find() {
	var cands []string
	if p := os.Getenv("OROCHI_CPYTHON"); p != "" {
		cands = append(cands, p)
	}
	cands = append(cands, "/opt/homebrew/bin/python3")
	if p, err := exec.LookPath("python3"); err == nil {
		cands = append(cands, p)
	}
	for _, c := range cands {
		out, err := exec.Command(c, "-I", "-B", "-c", "import sys; print('%d.%d' % sys.version_info[:2])").Output()
		if err != nil {
			continue
		}
		if v := strings.TrimSpace(string(out)); v != "3.15" {
			whyNone = c + " is Python " + v + ", not 3.15"
			continue
		}
		path = c
		return
	}
	if whyNone == "" {
		whyNone = "no python3 found"
	}
}

// Lookup returns the CPython 3.15 interpreter and true, or "" and false
// when there is none.
func Lookup() (string, bool) {
	once.Do(find)
	return path, path != ""
}

// Path returns the CPython 3.15 interpreter, or skips t when there is none.
func Path(t testing.TB) string {
	t.Helper()
	once.Do(find)
	if path == "" {
		t.Skip("CPython 3.15 is needed for this test: " + whyNone)
	}
	return path
}

// Needs skips t when the program src fails in CPython, whose build or
// libraries then lack what the test compares: what says it.
func Needs(t testing.TB, src, what string) {
	t.Helper()
	if err := Command(t, "-c", src).Run(); err != nil {
		t.Skipf("the reference CPython has no %s: %v", what, err)
	}
}

// Command returns a command that runs CPython isolated from the user's
// environment, with the given arguments and PYTHONHASHSEED=0 so that hashes
// and the order of sets are reproducible. It does not use -I: isolated mode
// implies -E, which ignores PYTHONHASHSEED too. Instead it passes -P -s -B
// (what -I does apart from -E) and removes every other PYTHON* variable from
// the environment.
func Command(t testing.TB, args ...string) *exec.Cmd {
	t.Helper()
	cmd := Child(t, Path(t), append([]string{"-P", "-s", "-B"}, args...)...)
	cmd.Env = Env()
	return cmd
}

// childLimit is how long a child process of a test may run. The slowest ones
// need about a minute.
const childLimit = 10 * time.Minute

// Child returns a command like that of exec.Command, for a child process of
// the test t. When the child hangs, its test fails after childLimit; without a
// limit it would keep the whole test binary waiting until its -timeout. The
// child gets SIGQUIT, at which a Go program prints its goroutines. A child that
// still runs when the test ends is killed.
func Child(t testing.TB, name string, args ...string) *exec.Cmd {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), childLimit)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Cancel = func() error {
		if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return cmd.Process.Kill()
		}
		t.Logf("still running after %v: %s", childLimit, cmd)
		return cmd.Process.Signal(syscall.SIGQUIT)
	}
	cmd.WaitDelay = time.Minute
	return cmd
}

// Env returns the environment for running CPython: os.Environ() without the
// PYTHON* variables, with PYTHONHASHSEED=0 and PYTHONDONTWRITEBYTECODE=1.
func Env() []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "PYTHON") {
			env = append(env, kv)
		}
	}
	return append(env, "PYTHONHASHSEED=0", "PYTHONDONTWRITEBYTECODE=1")
}

// ASTJSON is a script that writes CPython's syntax trees as JSON for
// ast.FromJSON; read its docstring for the protocol. Run it with
// Command(t, "-c", ASTJSON).
//
//go:embed astjson.py
var ASTJSON string
