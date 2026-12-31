//go:build darwin || linux

package bundler_test

// The tests of a build that ends early. No test waits for a time: a context
// that the test makes ends the build, or sends the signal, or panics, at a
// chosen look of the build at it.

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/i2y/orochi"
	"github.com/i2y/orochi/command"
	"github.com/i2y/orochi/internal/bundler"
	"github.com/i2y/orochi/internal/cpytest"
	"github.com/i2y/orochi/internal/embedprog"
	"github.com/i2y/orochi/internal/runtimefds"
	"github.com/i2y/orochi/internal/workers"
	"github.com/i2y/orochi/stdlib"
)

// The test binary runs as the orochi command when OROCHI_TEST_MAIN is 1, or
// when orochi.bundle has put a program into a copy of it. As the command it
// sends itself SIGINT when a build has written the first piece of its file.
func TestMain(m *testing.M) {
	if bundled, err := embedprog.Own(); bundled != nil || err != nil {
		command.Main()
	}
	if os.Getenv("OROCHI_TEST_MAIN") == "1" {
		bundler.SetBuild(func(ctx context.Context, req *bundler.Request, log io.Writer) error {
			err := bundler.Run(&signaling{Context: ctx, output: req.Output, panics: os.Getenv("BUNDLER_TEST_PANIC") != ""}, req, log)
			os.Stdout.WriteString("the build has ended\n")
			return err
		})
		command.Main()
	}
	runtimefds.Free()
	os.Exit(m.Run())
}

// signaling is a context that sends the process SIGINT at the first look at it
// after the first piece of the output has been written, and goes on when the
// signal has been handled: when the context has ended, or when the handler has
// made the file "handled".
type signaling struct {
	context.Context
	output string
	panics bool // at that look, in place of the signal
	sent   atomic.Bool
}

func (c *signaling) Err() error {
	if written(c.output) > 0 && !c.sent.Swap(true) {
		if c.panics {
			panic("of the test")
		}
		syscall.Kill(os.Getpid(), syscall.SIGINT)
		for c.Context.Err() == nil {
			if _, err := os.Stat("handled"); err == nil {
				break
			}
			time.Sleep(time.Millisecond)
		}
	}
	return c.Context.Err()
}

// written returns the size of the file that a build writes before it gets the
// name output, or -1 when there is none.
func written(output string) int64 {
	if names, _ := filepath.Glob(filepath.Join(filepath.Dir(output), ".*")); len(names) == 1 {
		if info, err := os.Stat(names[0]); err == nil {
			return info.Size()
		}
	}
	return -1
}

// writeProgram writes a program into dir: a script, a package and data, with
// files of more than one piece.
func writeProgram(t *testing.T, dir string) {
	t.Helper()
	for name, content := range map[string]string{
		"app/main.py":       "import mod\nprint(mod.X, len(open(__file__[:-7] + 'data/large').read()))\n",
		"app/other.py":      "",
		"app/data/large":    strings.Repeat("0123456789", 250_000),
		"app/data/empty":    "",
		"site/mod.py":       "X = 1\n",
		"site/pkg/large.py": strings.Repeat("# a comment\n", 200_000),
		"bin/app":           "the old file",
	} {
		file := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// checkUntouched checks that the build has left the old file as it was, and no
// other one beside it.
func checkUntouched(t *testing.T, what, dir string) {
	t.Helper()
	if data, err := os.ReadFile(filepath.Join(dir, "bin/app")); err != nil || string(data) != "the old file" {
		t.Errorf("%s: the file of -o has changed: %d bytes, %v", what, len(data), err)
	}
	entries, err := os.ReadDir(filepath.Join(dir, "bin"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() != "app" {
			t.Errorf("%s: the build has left %s", what, e.Name())
		}
	}
}

// ending is a context that calls end at the look at it that brings left to 0.
type ending struct {
	context.Context
	end    func()
	left   atomic.Int64
	output string
	sizes  []int64 // of the output, at the looks while it is written
}

func (c *ending) Err() error {
	if c.left.Add(-1) == 0 {
		c.end()
	}
	if size := written(c.output); size >= 0 {
		c.sizes = append(c.sizes, size) // only one goroutine is left by then
	}
	return c.Context.Err()
}

// runtimeRequest writes a program into dir and returns the request to put it into
// a small executable that has the place for a program.
func runtimeRequest(t *testing.T) (dir string, req *bundler.Request) {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeProgram(t, dir)
	orochi := filepath.Join(dir, "show")
	cmd := exec.Command("go", "build", "-buildvcs=false", "-o", orochi, "../embedprog/testdata/show")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return dir, &bundler.Request{Output: filepath.Join(dir, "bin/app"), Script: filepath.Join(dir, "app/main.py"), Runtime: orochi,
		Paths: []string{filepath.Join(dir, "site")}, Data: []string{filepath.Join(dir, "app/data")}}
}

// TestRunEnds ends a build at each of its looks at the context, up to the last
// one just before the executable gets its name.
func TestRunEnds(t *testing.T) {
	dir, req := runtimeRequest(t)
	var c *ending
	looks := int64(0)
	for {
		looks++
		c = &ending{output: req.Output}
		c.Context, c.end = context.WithCancel(t.Context())
		c.left.Store(looks)
		var log bytes.Buffer
		err := bundler.Run(c, req, &log)
		c.end()
		left := c.left.Load()
		if err == nil {
			if left <= 0 {
				t.Errorf("the build went on after look %d, at which the context had ended", looks)
			}
			break
		}
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("look %d: %v\n%s", looks, err, log.String())
		}
		checkUntouched(t, "the end of the context", dir)
		// Each goroutine looks once more at most.
		if most := int64(runtime.GOMAXPROCS(0) + 3); -left > most {
			t.Errorf("%d looks after the end of the context at look %d, want %d at most", -left, looks, most)
		}
		if t.Failed() {
			t.FailNow()
		}
	}
	// The complete build has looked before each MB that it writes, and at last
	// when the file was complete.
	info, err := os.Stat(req.Output)
	if err != nil {
		t.Fatal(err)
	}
	size := info.Size()
	if n := int64(len(c.sizes)); n <= size>>20 || size < 5<<20 || c.sizes[n-1] != size {
		t.Errorf("the looks while %d bytes were written came at %d", size, c.sizes)
	}
}

// TestRunPanics panics at each look of a build at the context: Run panics in the
// goroutine that has called it, whichever one of the build it was.
func TestRunPanics(t *testing.T) {
	dir, req := runtimeRequest(t)
	for looks := int64(1); ; looks++ {
		c := &ending{Context: t.Context(), output: req.Output, end: func() { panic("of the test") }}
		c.left.Store(looks)
		var err error
		r := func() (r any) {
			defer func() { r = recover() }()
			err = bundler.Run(c, req, io.Discard)
			return nil
		}()
		if r == nil {
			if err != nil || c.left.Load() <= 0 {
				t.Errorf("no panic at look %d, %v", looks, err)
			}
			break
		}
		if p, ok := r.(*workers.Panic); r != "of the test" && (!ok || p.Value != "of the test") {
			t.Fatalf("look %d: %v", looks, r)
		}
		if checkUntouched(t, "the panic", dir); t.Failed() {
			t.FailNow()
		}
	}
}

// TestPanicEndsRun checks that a panic in a build ends the interpreter that has
// called it, and not the program that has embedded the interpreter.
func TestPanicEndsRun(t *testing.T) {
	defer bundler.SetBuild(bundler.Run)
	bundler.SetBuild(func(context.Context, *bundler.Request, io.Writer) error { panic("of the test") })
	interp, err := orochi.New(orochi.Options{Stdlib: stdlib.FS})
	if err != nil {
		t.Fatal(err)
	}
	defer interp.Close()
	err = interp.Exec(t.Context(), "import _orochi_bundle\n_orochi_bundle.run('{}')\n")
	var internal *orochi.InternalError
	if !errors.As(err, &internal) || !strings.Contains(err.Error(), "of the test") {
		t.Errorf("a panic in a build gives %v", err)
	}
}

// signalScript calls main with a handler of its own for SIGINT.
const signalScript = `
import signal, sys
from orochi.bundle import main
def handler(signum, frame):
    print("signal", signum, flush=True)
    if sys.argv[1] == "raises":
        raise ValueError("of the handler")
    open("handled", "x").close()
signal.signal(signal.SIGINT, handler)
try:
    print("status", main(sys.argv[2:]))
except ValueError as e:
    print("ValueError", e)
`

// TestPanicEndsCommand checks that the command ends with Go's report of a panic
// that comes while the file is written, and leaves nothing of it.
func TestPanicEndsCommand(t *testing.T) {
	dir := t.TempDir()
	writeProgram(t, dir)
	cmd := cpytest.Child(t, os.Args[0], "-m", "orochi.bundle", "-o", filepath.Join(dir, "bin/app"), "main.py")
	cmd.Dir = filepath.Join(dir, "app")
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + dir, "PYTHONDONTWRITEBYTECODE=1", "OROCHI_TEST_MAIN=1", "BUNDLER_TEST_PANIC=1"}
	out, err := cmd.CombinedOutput()
	if cmd.ProcessState == nil {
		t.Fatal(err)
	}
	status := cmd.ProcessState.ExitCode()
	if status != 2 {
		t.Errorf("status %d, want 2", status)
	}
	for _, want := range []string{"panic: of the test\n", "in another goroutine, on the stack:\n", "bundler.writeFile"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("the command ends with %s, want %q", out, want)
		}
	}
	checkUntouched(t, "the panic", dir)
}

// TestInterrupt sends SIGINT to a build that has written the first piece of its
// file.
func TestInterrupt(t *testing.T) {
	for _, tc := range []struct {
		name           string
		python         []string
		stdout, stderr string
		status         int
		complete       bool
	}{
		{"command", []string{"-m", "orochi.bundle"}, "the build has ended\n", "orochi.bundle: interrupted\n", 130, false},
		{"handler that raises", []string{"-c", signalScript, "raises"}, "signal 2\nthe build has ended\nValueError of the handler\n", "", 0, false},
		{"handler", []string{"-c", signalScript, "returns"}, "signal 2\nthe build has ended\nstatus 0\n", "", 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeProgram(t, dir)
			cmd := cpytest.Child(t, os.Args[0], append(tc.python, "-q", "-o", filepath.Join(dir, "bin/app"), "--path", "../site", "--data", "data", "main.py")...)
			cmd.Dir = filepath.Join(dir, "app")
			cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + dir, "PYTHONDONTWRITEBYTECODE=1", "OROCHI_TEST_MAIN=1"}
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			if err := cmd.Run(); cmd.ProcessState == nil {
				t.Fatal(err)
			}
			if status := cmd.ProcessState.ExitCode(); status != tc.status || stdout.String() != tc.stdout || stderr.String() != tc.stderr {
				t.Errorf("status %d, %q, %q, want %d, %q, %q", status, stdout.String(), stderr.String(), tc.status, tc.stdout, tc.stderr)
			}
			if !tc.complete {
				checkUntouched(t, tc.name, dir)
				return
			}
			app := cpytest.Child(t, filepath.Join(dir, "bin/app"))
			app.Env = cmd.Env[:3]
			if out, err := app.CombinedOutput(); err != nil || string(out) != "1 2500000\n" {
				t.Errorf("the executable: %v, %q", err, out)
			}
		})
	}
}
