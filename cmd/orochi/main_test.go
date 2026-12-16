package main

import (
	"os"
	"os/exec"
	"testing"
)

// The test binary runs as the command when OROCHI_TEST_MAIN is set, so the
// tests can start the command as a child process.
func TestMain(m *testing.M) {
	if os.Getenv("OROCHI_TEST_MAIN") == "1" {
		main()
		return
	}
	os.Exit(m.Run())
}

func runCommand(t *testing.T, args ...string) error {
	t.Helper()
	cmd := exec.Command(os.Args[0], args...)
	cmd.Env = append(os.Environ(), "OROCHI_TEST_MAIN=1")
	return cmd.Run()
}
