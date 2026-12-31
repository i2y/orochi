package main

// The tests of executables run for those of orochi.bundle too, which run a
// program in the same way: the test binary is the orochi command that makes
// them, and the one that they are a copy of.

import (
	"bytes"
	"io"
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// asCommand makes the test binary the orochi command with all its modules.
const asCommand = "OROCHI_COMPILE_TEST_AS_COMMAND"

// A builder is a command that makes one executable of a program.
type builder struct {
	name string
	dash string // what its long options begin with

	// build makes the executable app, with the options of orochi-compile and
	// the script in args, and returns what the command writes.
	build func(t *testing.T, app string, args ...string) string
}

// testBuilders runs test with each builder.
func testBuilders(t *testing.T, test func(t *testing.T, b builder)) {
	for _, b := range []builder{
		{"orochi-compile", "-", compileBinary},
		{"orochi.bundle", "--", bundleBinary},
	} {
		t.Run(b.name, func(t *testing.T) {
			if b.name == "orochi.bundle" && runtime.GOOS == "windows" {
				t.Skip("orochi.bundle does not work on Windows")
			}
			test(t, b)
		})
	}
}

func compileBinary(t *testing.T, app string, args ...string) string {
	t.Helper()
	var stderr bytes.Buffer
	if status := run(append([]string{"-o", app, "-orochi", repoRoot(t)}, args...), io.Discard, &stderr, buildEnv()); status != 0 {
		t.Fatalf("orochi-compile -o: exit status %d\n%s", status, stderr.String())
	}
	return stderr.String()
}

func bundleBinary(t *testing.T, app string, args ...string) string {
	t.Helper()
	command := []string{"-m", "orochi.bundle", "-o", app}
	for _, arg := range args {
		if strings.HasPrefix(arg, "-") {
			arg = "-" + arg
		}
		command = append(command, arg)
	}
	cmd := cpytest.Child(t, os.Args[0], command...)
	cmd.Env = append(childEnv(), asCommand+"=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("orochi.bundle: %v\n%s", err, out)
	}
	return string(out)
}
