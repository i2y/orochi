package gentest_test

// The binary that go test builds has only the stubs of the packages of
// generated Go. Its TestMain generates the Go, builds the test binary again
// with it and runs that one in its place.

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/aot/gentest"
	"github.com/i2y/orochi/internal/aot/gentest/compiled"
)

var keepGenerated = flag.String("generated", "", "write the generated Go and the test binary to this directory, and leave them there")

// overlayEnv names the overlay file to the binary that has the generated Go.
const overlayEnv = "OROCHI_GENTEST_OVERLAY"

// isStub reports whether this binary has the stubs in place of the generated
// Go.
func isStub() bool { return len(compiled.Names()) == 0 }

// runGenerated runs the tests in a binary with the generated Go, with the
// arguments and the standard streams of this one, and returns its exit code.
func runGenerated() int {
	start := time.Now()
	if os.Getenv(overlayEnv) != "" {
		return failed(errors.New("the test binary built with the generated Go has the stubs"))
	}
	dir := *keepGenerated
	if dir == "" {
		var err error
		if dir, err = os.MkdirTemp("", "gentest-"); err != nil {
			return failed(err)
		}
		defer os.RemoveAll(dir)
	} else {
		var err error
		if dir, err = filepath.Abs(dir); err != nil {
			return failed(err)
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return failed(err)
		}
	}
	// A signal, such as the SIGQUIT that go test sends to a test that takes
	// too long, is for the process that works.
	signals := make(chan os.Signal, 4)
	signal.Notify(signals, endSignals...)
	run := func(cmd *exec.Cmd) error {
		if err := cmd.Start(); err != nil {
			return err
		}
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		for {
			select {
			case s := <-signals:
				if cmd.Process.Signal(s) != nil {
					cmd.Process.Kill()
				}
			case err := <-done:
				return err
			}
		}
	}

	overlay, err := gentest.WriteOverlay(dir)
	if err != nil {
		return failed(err)
	}
	generated := time.Since(start)
	binary := filepath.Join(dir, "gentest.test")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	// The compiler takes 1.5 to 2 GB for each of the large packages, and half
	// as much again with debug information: one is compiled at a time, without
	// it, and what the generator held is free.
	debug.FreeOSMemory()
	var out bytes.Buffer
	args := []string{"test", "-c", "-o", binary, "-overlay", overlay, "-p=1", "-gcflags=github.com/i2y/orochi/internal/aot/gentest/...=-dwarf=false", "-ldflags=-w"}
	build := exec.Command("go", append(append(args, buildFlags()...), ".")...)
	build.Stdout, build.Stderr = &out, &out
	if err := run(build); err != nil {
		return failed(fmt.Errorf("building the tests with the generated Go (-args -generated=DIR keeps it to read): %v\n%s", err, out.Bytes()))
	}
	if testing.Verbose() {
		fmt.Printf("generated the Go in %.1f s, built the tests with it in %.1f s\n", generated.Seconds(), (time.Since(start) - generated).Seconds())
	}

	child := exec.Command(binary, childArgs(os.Args[1:], time.Since(start))...)
	child.Stdin, child.Stdout, child.Stderr = os.Stdin, os.Stdout, os.Stderr
	child.Env = append(os.Environ(), overlayEnv+"="+overlay)
	err = run(child)
	var exit *exec.ExitError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &exit) && exit.ExitCode() > 0:
		return exit.ExitCode()
	}
	return failed(err)
}

func failed(err error) int {
	fmt.Fprintln(os.Stderr, "gentest:", err)
	return 2
}

// buildFlags returns the flags of the go command that this binary was built
// with and that are not in GOFLAGS, which the go command reads again.
func buildFlags() []string {
	var flags []string
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			if strings.HasPrefix(s.Key, "-") && s.Key != "-buildmode" && s.Key != "-compiler" && !strings.HasPrefix(s.Key, "-cover") {
				flags = append(flags, s.Key+"="+s.Value)
			}
		}
	}
	if mode := testing.CoverMode(); mode != "" {
		flags = append(flags, "-covermode="+mode)
	}
	return flags
}

// childArgs returns args with a -test.timeout that ends when that of this
// process would, which took so long until now.
func childArgs(args []string, took time.Duration) []string {
	timeout := flag.Lookup("test.timeout").Value.(flag.Getter).Get().(time.Duration)
	if timeout <= 0 {
		return args
	}
	// The last one counts. The flags end at the first argument that is none.
	rest := max(timeout-took, time.Second)
	n := len(args) - flag.NArg()
	if n > 0 && args[n-1] == "--" {
		n--
	}
	return append(append(append([]string{}, args[:n]...), "-test.timeout="+rest.String()), args[n:]...)
}

// TestGeneratedAgain checks that the generator gives the same Go each time:
// what this binary was built with.
func TestGeneratedAgain(t *testing.T) {
	dir := filepath.Dir(os.Getenv(overlayEnv))
	for _, p := range gentest.Packages {
		want, err := os.ReadFile(p.GeneratedFile(dir))
		if err != nil {
			t.Fatal(err)
		}
		got, err := p.Generate(gentest.RootDir, gentest.LibDir)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != string(want) {
			t.Errorf("package %s is generated in another way the second time:\n%s", p.Dir, firstDifference(string(got), string(want)))
		}
	}
}

// TestGeneratedVet runs go vet on the generated Go.
func TestGeneratedVet(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go vet")
	}
	args := []string{"vet", "-overlay", os.Getenv(overlayEnv)}
	for _, p := range gentest.Packages {
		args = append(args, "./"+p.Dir)
	}
	if out, err := exec.Command("go", args...).CombinedOutput(); err != nil {
		t.Errorf("go vet: %v\n%.4000s", err, out)
	}
}

func firstDifference(got, want string) string {
	g, w := strings.Split(got, "\n"), strings.Split(want, "\n")
	line := 0
	for line < len(g) && line < len(w) && g[line] == w[line] {
		line++
	}
	at := func(s []string) string {
		if line < len(s) {
			return s[line]
		}
		return "(the end)"
	}
	return fmt.Sprintf("line %d:\n  got:  %s\n  want: %s", line+1, at(g), at(w))
}
