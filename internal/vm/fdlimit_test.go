//go:build darwin || linux

package vm

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// The tests of the soft RLIMIT_NOFILE that orochi and its children have
// (fdlimit_unix.go). Go's runtime raises the limit at start-up, where
// CPython keeps the one it inherits, so each program starts under
// /bin/sh with a limit of its own, as `ulimit -S -n` gives it.

// fdlimitProgram prints the limits that a Python program sees, and those
// that its children of subprocess, os.system and os.execv see; with set,
// after resource.setrlimit(RLIMIT_NOFILE, (300, hard)).
func fdlimitProgram(set bool) string {
	return fmt.Sprintf(`
import os, resource, subprocess, sys
def show(tag):
    soft, hard = resource.getrlimit(resource.RLIMIT_NOFILE)
    print(tag, 'getrlimit', soft, hard)
    print(tag, 'sysconf', os.sysconf('SC_OPEN_MAX'))
    r = subprocess.run(['/bin/sh', '-c', 'ulimit -n'], capture_output=True, text=True)
    print(tag, 'subprocess', r.stdout.strip(), r.returncode)
    sys.stdout.flush()
    print(tag, 'system-status', os.system('echo %%s system $(ulimit -n)' %% tag), flush=True)
show('start')
if %s:
    hard = resource.getrlimit(resource.RLIMIT_NOFILE)[1]
    resource.setrlimit(resource.RLIMIT_NOFILE, (300, hard))
    show('set')
os.execv('/bin/sh', ['sh', '-c', 'echo exec $(ulimit -n)'])
`, map[bool]string{false: "False", true: "True"}[set])
}

// fdlimitSoftLimits returns the soft limits to start the programs with:
// 256, the low limit of macOS's shells, and one between the limit Go
// raises the soft one to and the hard limit when there is one (on macOS,
// where Go raises it to kern.maxfilesperproc at most), which Go lowers.
func fdlimitSoftLimits(t *testing.T) []uint64 {
	var lim syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &lim); err != nil {
		t.Fatal(err)
	}
	if lim.Max <= 400 {
		t.Skipf("the hard RLIMIT_NOFILE %d is too low for the tests", lim.Max)
	}
	limits := []uint64{256}
	// The test binary's own limit is the one Go raised its limit to.
	if between := lim.Cur + 1000; between < lim.Max-1 {
		limits = append(limits, between)
	}
	return limits
}

// fdlimitCommand runs argv under /bin/sh with a soft RLIMIT_NOFILE of
// soft.
func fdlimitCommand(t testing.TB, soft uint64, argv ...string) *exec.Cmd {
	script := fmt.Sprintf(`ulimit -S -n %d && exec "$@"`, soft)
	return cpytest.Child(t, "/bin/sh", append([]string{"-c", script, "sh"}, argv...)...)
}

// TestFileLimitCommand compares the limits of the orochi command and its
// children with CPython's: the command gives itself the limit it was
// started with, as python3 keeps it.
func TestFileLimitCommand(t *testing.T) {
	python := cpytest.Path(t)
	limits := fdlimitSoftLimits(t)
	orochi := buildOrochiExecutable(t)
	for _, soft := range limits {
		for _, set := range []bool{false, true} {
			t.Run(fmt.Sprintf("soft=%d/set=%v", soft, set), func(t *testing.T) {
				src := fdlimitProgram(set)
				cmd := fdlimitCommand(t, soft, python, "-P", "-s", "-B", "-c", src)
				cmd.Env = cpytest.Env()
				wantOut, wantErr, wantEnd := signalRun(t, cmd)
				cmd = fdlimitCommand(t, soft, orochi, "-P", "-s", "-B", "-c", src)
				cmd.Env = cpytest.Env()
				gotOut, gotErr, gotEnd := signalRun(t, cmd)
				if gotEnd != wantEnd {
					t.Errorf("%s, want %s", gotEnd, wantEnd)
				}
				if gotOut != wantOut {
					t.Errorf("stdout differs:\n%s", lineDiff(gotOut, wantOut))
				}
				if gotErr != wantErr {
					t.Errorf("stderr differs:\n%s", lineDiff(gotErr, wantErr))
				}
				if !strings.Contains(wantOut, fmt.Sprintf("start subprocess %d 0", soft)) {
					t.Errorf("CPython's child did not get the soft limit %d:\n%s", soft, wantOut)
				}
			})
		}
	}
}

// fdlimitEmbeddedChild is the child of TestFileLimitEmbedded: it prints
// the process's soft limit as Go sees it, sets it to 300 first in mode
// "nofile-go" (as an embedding Go program may), then runs the program of
// OROCHI_SIGNAL_PROGRAM in a run of this process.
func fdlimitEmbeddedChild(goSet bool) func() {
	return func() {
		var lim syscall.Rlimit
		if goSet {
			if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &lim); err != nil {
				fmt.Println("getrlimit:", err)
				os.Exit(3)
			}
			lim.Cur = 300
			if err := syscall.Setrlimit(syscall.RLIMIT_NOFILE, &lim); err != nil {
				fmt.Println("setrlimit:", err)
				os.Exit(3)
			}
		}
		if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &lim); err != nil {
			fmt.Println("getrlimit:", err)
			os.Exit(3)
		}
		fmt.Println("go", lim.Cur)
		os.Stdout.Sync()
		signalChild(os.Getenv(signalProgramEnv))
	}
}

func init() {
	signalChildModes["nofile"] = fdlimitEmbeddedChild(false)
	signalChildModes["nofile-go"] = fdlimitEmbeddedChild(true)
}

// TestFileLimitEmbedded checks the limits in a Go program that runs
// Python, here a child of the test binary started with a soft limit of
// 256: the process keeps the limit Go raised it to, which getrlimit and
// sysconf report, while the children of subprocess, os.system and
// os.execv get the limit the process started with, as the children of
// Go's os/exec do; once Python or Go set the limit, children inherit the
// process's.
func TestFileLimitEmbedded(t *testing.T) {
	signalChildCheck()
	limits := fdlimitSoftLimits(t)
	soft := limits[0]
	run := func(t *testing.T, mode string, set bool) map[string]string {
		t.Helper()
		cmd := fdlimitCommand(t, soft, os.Args[0], "-test.run=^TestFileLimitEmbedded$")
		cmd.Env = append(cpytest.Env(), signalModeEnv+"="+mode, signalProgramEnv+"="+fdlimitProgram(set))
		out, errOut, end := signalRun(t, cmd)
		if end != "exit 0" || errOut != "" {
			t.Fatalf("child: %s\nstdout:\n%s\nstderr:\n%s", end, out, errOut)
		}
		// "tag what value..." lines by "tag what".
		got := map[string]string{}
		for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
			f := strings.Fields(line)
			if len(f) < 2 {
				t.Fatalf("line %q in:\n%s", line, out)
			}
			switch f[0] {
			case "go", "exec":
				got[f[0]] = f[1]
			default:
				got[f[0]+" "+f[1]] = strings.Join(f[2:], " ")
				if f[1] == "getrlimit" && len(f) > 2 {
					got[f[0]+" getrlimit soft"] = f[2]
				}
			}
		}
		t.Logf("child:\n%s", out)
		return got
	}
	check := func(t *testing.T, got map[string]string, key, want string) {
		t.Helper()
		if got[key] != want {
			t.Errorf("%s: %q, want %q", key, got[key], want)
		}
	}
	s := strconv.FormatUint(soft, 10)

	t.Run("start", func(t *testing.T) {
		got := run(t, "nofile", false)
		raised := got["go"]
		if raised == s {
			t.Fatalf("Go did not raise the soft limit %s", s)
		}
		check(t, got, "start getrlimit soft", raised)
		check(t, got, "start sysconf", raised)
		check(t, got, "start subprocess", s+" 0")
		check(t, got, "start system", s)
		check(t, got, "exec", s)
	})
	t.Run("python-set", func(t *testing.T) {
		got := run(t, "nofile", true)
		check(t, got, "start subprocess", s+" 0")
		check(t, got, "set getrlimit soft", "300")
		check(t, got, "set sysconf", "300")
		check(t, got, "set subprocess", "300 0")
		check(t, got, "set system", "300")
		check(t, got, "exec", "300")
	})
	t.Run("go-set", func(t *testing.T) {
		got := run(t, "nofile-go", false)
		check(t, got, "go", "300")
		check(t, got, "start sysconf", "300")
		check(t, got, "start subprocess", "300 0")
		check(t, got, "start system", "300")
		check(t, got, "exec", "300")
	})
}
