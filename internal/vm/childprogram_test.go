package vm

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"runtime/debug"
	"strconv"
	"testing"
	"time"
)

// TestChildProgram runs the program that runOrochiInChild gives it in the
// environment, in the process that runOrochiInChild started.
func TestChildProgram(t *testing.T) {
	src := os.Getenv("OROCHI_CHILD_PROGRAM")
	if src == "" {
		t.Skip("run by runOrochiInChild")
	}
	if n, err := strconv.Atoi(os.Getenv("OROCHI_CHILD_STACK")); err == nil {
		debug.SetMaxStack(n)
	}
	used, _ := strconv.Atoi(os.Getenv("OROCHI_CHILD_USED"))
	withStackUsed(used, func() {
		os.Exit(Py_BytesMain([]string{"orochi", "-P", "-s", "-B", "-c", src}, os.Stdin, os.Stdout, os.Stderr))
	})
}

// withStackUsed calls f with some n bytes of the goroutine's stack in use.
//
//go:noinline
func withStackUsed(n int, f func()) byte {
	var frame [64 << 10]byte
	if n <= 0 {
		f()
		return 0
	}
	frame[n%len(frame)] = byte(n)
	return withStackUsed(n-len(frame), f) + frame[n/2%len(frame)]
}

// runOrochiInChild is runOrochi in a process of its own, for a program that
// would end the process of the tests if what it checks were broken: with a
// panic of the interpreter, or with a stack that Go cannot let grow. When
// maxStack is not 0, Go ends the process for a stack of more bytes. The
// program runs with OROCHI_CHILD_USED bytes of the stack in use, when the
// test sets that in the environment.
func runOrochiInChild(t *testing.T, maxStack int, src string) (stdout, stderr string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestChildProgram$")
	cmd.Env = append(os.Environ(), "OROCHI_CHILD_PROGRAM="+src)
	if maxStack != 0 {
		cmd.Env = append(cmd.Env, "OROCHI_CHILD_STACK="+strconv.Itoa(maxStack))
	}
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		t.Errorf("the program ended with %v:\n%.2000s", err, errOut.String())
	}
	return out.String(), errOut.String()
}

// checkChildProgram fails the test when src, run by runOrochiInChild, prints
// something else than want, or anything to standard error.
func checkChildProgram(t *testing.T, src, want string) {
	t.Helper()
	stdout, stderr := runOrochiInChild(t, 0, src)
	if stdout != want {
		t.Errorf("stdout differs:\n%s\nsource:\n%s", lineDiff(stdout, want), src)
	}
	if stderr != "" {
		t.Errorf("stderr: %.2000s", stderr)
	}
}
