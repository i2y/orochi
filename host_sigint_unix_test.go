//go:build darwin || linux

package orochi

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/cpytest"
	"github.com/i2y/orochi/stdlib"
)

// hostSigint is the environment variable that makes a test of this file the
// program that it starts.
const hostSigint = "OROCHI_TEST_HOST_SIGINT"

// hostSigintModules are programs that import signal, themselves or through a
// module that many programs import.
var hostSigintModules = []string{
	"import signal\nassert signal.getsignal(signal.SIGINT) is None, signal.getsignal(signal.SIGINT)",
	"import asyncio\nasync def f(): await asyncio.sleep(0.01)\nasyncio.run(f())",
	"import subprocess\nsubprocess.run(['true'], check=True)",
}

// TestHostSigintEnds: Ctrl-C ends a Go program that has no os/signal, also
// after its Python code has imported signal.
func TestHostSigintEnds(t *testing.T) {
	if src := os.Getenv(hostSigint); src != "" {
		it := startTestInterpreter(t, func(o *Options) { o.Stdout = os.Stdout })
		err := it.Exec(context.Background(), src+"\nimport time\nprint('ready', flush=True)\ntime.sleep(20)")
		fmt.Println("the program goes on:", err)
		os.Exit(0)
	}
	for _, src := range hostSigintModules {
		cmd := cpytest.Child(t, os.Args[0], "-test.run=^TestHostSigintEnds$")
		cmd.Env = append(os.Environ(), hostSigint+"="+src)
		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		cmd.Stderr = cmd.Stdout
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		var text strings.Builder
		lines := bufio.NewScanner(out)
		for lines.Scan() {
			if lines.Text() == "ready" {
				cmd.Process.Signal(os.Interrupt)
			}
			text.WriteString(lines.Text() + "\n")
		}
		err = cmd.Wait()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGINT {
			t.Errorf("%q ended with %v, want SIGINT\n%s", src, err, text.String())
		}
	}
}

// TestHostSigintNotify: SIGINT comes to the channel that the program gave to
// signal.Notify, while interpreters run, after some of them have ended, and
// after all have, whatever their code did with signals.
func TestHostSigintNotify(t *testing.T) {
	cases := map[string]func(t *testing.T, come func(when string)){}
	for i, src := range hostSigintModules {
		cases[fmt.Sprint("two interpreters ", i)] = func(t *testing.T, come func(string)) {
			first, second := startTestInterpreter(t, nil), startTestInterpreter(t, nil)
			for _, it := range []*testInterpreter{first, second} {
				if err := it.Exec(context.Background(), src); err != nil {
					t.Fatal(tracebackOf(err))
				}
			}
			come("with two")
			closeTestInterpreter(t, first)
			come("with one of two")
			closeTestInterpreter(t, second)
			come("after both")
			third := startTestInterpreter(t, nil)
			if err := third.Exec(context.Background(), src); err != nil {
				t.Fatal(tracebackOf(err))
			}
			come("with a third")
			closeTestInterpreter(t, third)
			come("after it")
		}
		cases[fmt.Sprint("executor ", i)] = func(t *testing.T, come func(string)) {
			e := newTestExecutor(t, ExecOptions{NoSandbox: true})
			checkStop(t, execute(t, e, src), StopFinished, "")
			come("with an executor")
			e.Close()
			come("after it")
		}
	}
	// What the code of the main thread sets is over with the interpreter.
	for name, handler := range map[string]string{
		"handler": "print", "SIG_IGN": "signal.SIG_IGN", "SIG_DFL": "signal.SIG_DFL", "default_int_handler": "signal.default_int_handler",
	} {
		src := "import signal\nsignal.signal(signal.SIGINT, " + handler + ")"
		cases["executor, "+name] = func(t *testing.T, come func(string)) {
			other := startTestInterpreter(t, nil)
			if err := other.Exec(context.Background(), "import asyncio"); err != nil {
				t.Fatal(tracebackOf(err))
			}
			e := newTestExecutor(t, ExecOptions{NoSandbox: true})
			checkStop(t, execute(t, e, src), StopFinished, "")
			e.Close()
			come("after the executor")
			closeTestInterpreter(t, other)
			come("after both")
		}
		cases["dropped, "+name] = func(t *testing.T, come func(string)) {
			func() {
				// One with streams of its own stays in memory until Close.
				interp, err := New(Options{Stdlib: stdlib.FS})
				if err != nil {
					t.Fatal(err)
				}
				if err := execMain(&testInterpreter{Interpreter: interp}, src); err != nil {
					t.Fatal(err)
				}
			}()
			for range 20 {
				runtime.GC()
				time.Sleep(20 * time.Millisecond)
			}
			come("after the drop")
		}
	}
	cases["two handlers"] = func(t *testing.T, come func(string)) {
		first, second := startTestInterpreter(t, nil), startTestInterpreter(t, nil)
		for _, it := range []*testInterpreter{first, second} {
			if err := execMain(it, "import signal\nhits = []\nsignal.signal(signal.SIGINT, lambda *args: hits.append(1))"); err != nil {
				t.Fatal(err)
			}
		}
		hits := func(it *testInterpreter, want int) {
			t.Helper()
			if err := execMain(it, fmt.Sprintf("import time\nfor _ in range(500):\n    if len(hits) >= %d: break\n    time.sleep(0.01)\nassert len(hits) == %[1]d, hits", want)); err != nil {
				t.Error(err)
			}
		}
		come("with two handlers")
		hits(first, 1)
		hits(second, 1)
		closeTestInterpreter(t, first)
		come("with one of two")
		hits(second, 2)
		closeTestInterpreter(t, second)
		come("after both")
	}

	if name := os.Getenv(hostSigint); name != "" {
		order, name, _ := strings.Cut(name, ": ")
		c := make(chan os.Signal, 10)
		if order == "after" {
			it := startTestInterpreter(t, nil)
			if err := it.Exec(context.Background(), "import asyncio, subprocess"); err != nil {
				t.Fatal(tracebackOf(err))
			}
			defer closeTestInterpreter(t, it)
		}
		signal.Notify(c, os.Interrupt)
		cases[name](t, func(when string) {
			t.Helper()
			syscall.Kill(os.Getpid(), syscall.SIGINT)
			select {
			case <-c:
			case <-time.After(5 * time.Second):
				t.Errorf("%s: SIGINT did not come", when)
			}
		})
		fmt.Println("the end of", name)
		return
	}
	for name := range cases {
		for _, order := range []string{"before", "after"} {
			cmd := cpytest.Child(t, os.Args[0], "-test.run=^TestHostSigintNotify$", "-test.timeout=60s")
			cmd.Env = append(os.Environ(), hostSigint+"="+order+": "+name)
			if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), "the end of "+name) {
				t.Errorf("Notify %s New, %s: %v\n%s", order, name, err, out)
			}
		}
	}
}
