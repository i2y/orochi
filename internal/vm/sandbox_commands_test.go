//go:build darwin || linux

package vm

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestSandboxCommands checks which commands of fcntl.fcntl and fcntl.ioctl,
// and which arguments, a sandbox lets through. A recorder takes the place of
// the system calls: no command of the test reaches the kernel.
func TestSandboxCommands(t *testing.T) {
	rw := t.TempDir()
	if err := os.WriteFile(filepath.Join(rw, "f"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	sb, err := NewSandbox(SandboxConfig{Read: []string{testStdlibDir, PREFIX}, Write: []string{rw}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sb.Release)
	var recorded []uint64
	sb.record = func(command uint64) { recorded = append(recorded, command) }
	out := &lockedBuffer{}
	ts := newSubinterpRunWith(t, strings.NewReader(""), out, out.String, func(config *PyConfig) { config.Sandbox = sb })
	host, err := os.Open(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	if e := subinterpExec(ts, fmt.Sprintf(`
import fcntl, os
f = os.open(%q, os.O_RDWR)
HOST = %d
def call(which, command, arg):
    try:
        getattr(fcntl, which)(f, command, arg)
    except OSError as e:
        return type(e).__name__, e.errno
`, filepath.Join(rw, "f"), host.Fd())); e != "" {
		t.Fatal(e)
	}
	const refused, passed, badFd = "('PermissionError', 1)", "('OSError', 22)", "('OSError', 9)"
	call := func(which string, command uint64, arg, want string) {
		t.Helper()
		recorded = nil
		if got := subinterpEval(t, ts, fmt.Sprintf("call(%q, %d, %s)", which, command, arg)); got != want {
			t.Errorf("%s(%#x, %s): %s, want %s", which, command, arg, got, want)
		}
		var system []uint64
		if want == passed {
			system = []uint64{command}
		}
		if !slices.Equal(recorded, system) {
			t.Errorf("%s(%#x, %s): the system calls are %#x, want %#x", which, command, arg, recorded, system)
		}
	}
	check := func(which string, command uint64, cmd sbCommand) {
		t.Helper()
		switch {
		case cmd.class == sbFdForbidden:
			for _, arg := range []string{"0", "4096", "HOST", "b''", "bytes(64)", "bytearray(64)", "bytes(1024)"} {
				call(which, command, arg, refused)
			}
		case cmd.arg == sbArgFd:
			call(which, command, "f", passed)
			call(which, command, "HOST", badFd)
			call(which, command, "-1", badFd)
			call(which, command, "bytes(64)", refused)
		case cmd.arg == sbArgNumber:
			call(which, command, "0", passed)
			call(which, command, "1", passed)
			call(which, command, "bytes(64)", refused)
			call(which, command, "bytearray(64)", refused)
		default:
			for _, arg := range []string{"0", "1", "4096", "-1", "b''"} {
				call(which, command, arg, refused)
			}
			for _, kind := range []string{"bytes", "bytearray"} {
				call(which, command, fmt.Sprintf("%s(%d)", kind, cmd.arg-1), refused)
				call(which, command, fmt.Sprintf("%s(%d)", kind, cmd.arg), passed)
			}
		}
	}
	for command := range 1100 {
		check("fcntl", uint64(command), sandboxFcntl(command))
	}
	check("fcntl", 1<<31-1, sandboxFcntl(1<<31-1))
	for req, cmd := range sbIoctlCommands {
		check("ioctl", uint64(req), cmd)
		// The same bits in a request that is not known.
		check("ioctl", uint64(req)|1<<32, sbCommand{})
		if _, ok := sbIoctlCommands[req^0x100]; !ok {
			check("ioctl", uint64(req^0x100), sbCommand{})
		}
	}
	// The names of what is refused: signals to processes, the input and the
	// owner of a terminal.
	for _, name := range []string{"F_SETOWN"} {
		call("fcntl", evalUint(t, ts, "fcntl."+name), "os.getpid()", refused)
	}
	for _, name := range []string{"TIOCSTI", "TIOCSCTTY", "TIOCNOTTY", "TIOCSPGRP", "TIOCCONS"} {
		call("ioctl", evalUint(t, ts, "__import__('termios')."+name), "bytes(4)", refused)
	}
}

func evalUint(t *testing.T, ts *ThreadState, expr string) (n uint64) {
	t.Helper()
	if _, err := fmt.Sscan(subinterpEval(t, ts, expr), &n); err != nil {
		t.Fatal(err)
	}
	return n
}
