package vm

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/cpytest"
)

// childProgramEnv is the program that TestChildProgram runs.
const childProgramEnv = "OROCHI_CHILD_PROGRAM"

// TestChildProgram runs the program of childProgramEnv in the place of the
// test binary, for runOrochiChild.
func TestChildProgram(t *testing.T) {
	src, ok := os.LookupEnv(childProgramEnv)
	if !ok {
		t.Skip("run by runOrochiChild")
	}
	stdout, stderr, status := runOrochi(src)
	os.Stdout.WriteString(stdout)
	os.Stderr.WriteString(stderr)
	os.Exit(status)
}

// runOrochiChild is runOrochi in a child process, for programs that end the
// process or never end when they go wrong.
func runOrochiChild(t *testing.T, src string) (string, string, int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestChildProgram$")
	cmd.Env = append(cpytest.Env(), childProgramEnv+"="+src)
	cmd.WaitDelay = 5 * time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		t.Fatalf("the program does not end\nstdout:\n%s\nsource:\n%s", stdout.String(), src)
	}
	status := 0
	if err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("child: %v", err)
		}
		status = exitErr.ExitCode()
	}
	return stdout.String(), stderr.String(), status
}

// checkChildSameAsCPython is checkSameAsCPython with orochi in a child
// process.
func checkChildSameAsCPython(t *testing.T, src string) {
	t.Helper()
	wantOut, wantErr, wantStatus := runCPythonFull(t, src)
	checkChild(t, src, wantOut, wantErr, wantStatus)
}

// checkChild runs src with orochi in a child process and fails the test
// when its output or exit status is not the one given, for programs that
// CPython crashes or hangs with.
func checkChild(t *testing.T, src, wantOut, wantErr string, wantStatus int) {
	t.Helper()
	gotOut, gotErr, gotStatus := runOrochiChild(t, src)
	if gotStatus != wantStatus {
		t.Errorf("exit status %d, want %d\nsource:\n%s", gotStatus, wantStatus, src)
	}
	if gotOut != wantOut {
		t.Errorf("stdout differs:\n%s\nsource:\n%s", lineDiff(gotOut, wantOut), src)
	}
	if gotErr != wantErr {
		if len(gotErr) > 3000 {
			gotErr = gotErr[:3000]
		}
		t.Errorf("stderr differs:\n%s\nsource:\n%s", lineDiff(gotErr, wantErr), src)
	}
}
