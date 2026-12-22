package main

import (
	"os"
	"os/exec"
	"testing"

	"github.com/i2y/orochi/internal/runtimefds"
)

// The test binary runs as the command when OROCHI_TEST_MAIN is set, or when an
// Executor starts it as its child process (OROCHI_EXECUTOR_CHILD), so the tests
// can start the command as a child process.
func TestMain(m *testing.M) {
	if os.Getenv("OROCHI_TEST_MAIN") == "1" || os.Getenv("OROCHI_EXECUTOR_CHILD") == "1" {
		main()
		return
	}
	runtimefds.Free()
	os.Exit(m.Run())
}

func runCommand(t *testing.T, args ...string) error {
	t.Helper()
	cmd := exec.Command(os.Args[0], args...)
	cmd.Env = append(os.Environ(), "OROCHI_TEST_MAIN=1")
	return cmd.Run()
}
