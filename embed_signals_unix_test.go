//go:build darwin || linux

package orochi

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/cpytest"
	"github.com/i2y/orochi/internal/vm"
)

// TestRunKeepsSignals checks that the signals of a Go program stay its own
// while it embeds interpreters: those that signal.Notify gives it come to its
// channel, once each, before, during and after system calls that the
// cancellation of a Run interrupts, which orochi does with a signal
// (SIGEMT on darwin, SIGSTKFLT on linux); an ignored signal stays ignored,
// one with its default action still ends the program; and Python code cannot
// take them. It runs in a child, which sends the signals to itself.
func TestRunKeepsSignals(t *testing.T) {
	const env = "OROCHI_TEST_KEEPS_SIGNALS"
	dir := os.Getenv(env)
	if dir == "" {
		cmd := cpytest.Child(t, os.Args[0], "-test.run=^TestRunKeepsSignals$", "-test.timeout=5m")
		cmd.Env = append(os.Environ(), env+"="+t.TempDir())
		out, err := cmd.CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGTERM || !strings.Contains(string(out), "all kept") {
			t.Fatalf("the child ended with %v, want SIGTERM at its end\n%s", err, out)
		}
		return
	}

	interrupter := syscall.Signal(7) // SIGEMT
	if runtime.GOOS == "linux" {
		interrupter = syscall.Signal(16) // SIGSTKFLT
	}
	notified := []syscall.Signal{syscall.SIGUSR1, syscall.SIGINT, syscall.SIGALRM, interrupter}
	ch := make(chan os.Signal, 100)
	for _, sig := range notified {
		signal.Notify(ch, sig)
	}
	signal.Ignore(syscall.SIGHUP)
	come := func(when string, sigs ...syscall.Signal) {
		t.Helper()
		syscall.Kill(os.Getpid(), syscall.SIGHUP)
		for _, sig := range sigs {
			syscall.Kill(os.Getpid(), sig)
			select {
			case got := <-ch:
				if got != sig {
					t.Fatalf("%s: got %v, sent %v", when, got, sig)
				}
			case <-time.After(hangTime):
				t.Fatalf("%s: %v did not come", when, sig)
			}
		}
	}

	first := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, first)
	come("with an interpreter", notified...)
	err := first.Exec(context.Background(), "import signal\nsignal.signal(signal.SIGUSR1, lambda n, f: None)\n")
	if err == nil {
		t.Error("signal.signal succeeded")
	}
	come("after signal.signal", notified...)

	// Four interpreters wait for a lock in the kernel, and their Runs are
	// cancelled, in turn, five times.
	var wg sync.WaitGroup
	for i := range 4 {
		it := startTestInterpreter(t, nil)
		defer closeTestInterpreter(t, it)
		name := pyStr(filepath.Join(dir, string(rune('a'+i))))
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 5 {
				ctx, cancel := context.WithTimeout(context.Background(), time.Duration(100+20*i)*time.Millisecond)
				err := it.Exec(ctx, "import fcntl\nwith open("+name+", 'w') as a, open("+name+", 'w') as b:\n"+
					"    fcntl.flock(a, fcntl.LOCK_EX)\n    fcntl.flock(b, fcntl.LOCK_EX)\n")
				cancel()
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Errorf("Run: %v", err)
				}
			}
		}()
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	// orochi has the handler of interrupter only while it interrupts a call.
	for waiting := true; waiting; {
		select {
		case <-done:
			waiting = false
		default:
			come("during the calls", notified[:len(notified)-1]...)
			time.Sleep(time.Millisecond)
		}
	}
	// The handler goes a moment after the call that it interrupted.
	if !comesTrue(func() bool { return !vm.PySignal_InterruptsCalls() }) {
		t.Fatal("orochi keeps its handler")
	}
	come("after the calls", notified...)
	come("once more", notified...) // not a second one of those before
	select {
	case sig := <-ch:
		t.Errorf("one more %v", sig)
	default:
	}
	if !t.Failed() {
		os.Stdout.WriteString("all kept\n")
		syscall.Kill(os.Getpid(), syscall.SIGTERM)
		time.Sleep(hangTime)
	}
}

// TestTimersEndWithInterpreter checks that the interval timers of the process, which
// alarm() and setitimer() set, are off once the interpreter whose code set them last has
// ended: their signals would come to the others. The end of another one leaves them on.
// They are timers of an hour, so none of them sends a signal here.
func TestTimersEndWithInterpreter(t *testing.T) {
	run := func(it *testInterpreter, code string) {
		t.Helper()
		if err := it.Exec(context.Background(), "import signal\n"+code); err != nil {
			t.Fatal(tracebackOf(err))
		}
	}
	reader := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, reader)
	on := func(when, want string) {
		t.Helper()
		if err := reader.Exec(context.Background(), "import signal\non = [signal.getitimer(i)[0] > 0 for i in range(3)]\nassert on == "+want+", on"); err != nil {
			t.Errorf("%s: %s", when, tracebackOf(err))
		}
	}
	const off = "[False, False, False]"
	on("at first", off)
	for _, c := range []struct{ code, want string }{
		{"for i in range(3): signal.setitimer(i, 3600, 3600)", "[True, True, True]"},
		{"signal.setitimer(signal.ITIMER_REAL, 3600)", "[True, False, False]"},
		{"signal.alarm(3600)", "[True, False, False]"},
		{"signal.alarm(3600); signal.alarm(0); signal.setitimer(1, 3600); signal.setitimer(1, 0)", off},
	} {
		first, other := startTestInterpreter(t, nil), startTestInterpreter(t, nil)
		run(first, c.code)
		on(c.code, c.want)
		closeTestInterpreter(t, other)
		on(c.code+", after the end of another interpreter", c.want)
		closeTestInterpreter(t, first)
		on(c.code+", after the end", off)
	}

	// A timer belongs to the interpreter that set it last.
	first, second := startTestInterpreter(t, nil), startTestInterpreter(t, nil)
	run(first, "for i in range(3): signal.setitimer(i, 3600)")
	run(second, "signal.setitimer(0, 3600)")
	closeTestInterpreter(t, first)
	on("the first has ended", "[True, False, False]")
	closeTestInterpreter(t, second)
	on("both have ended", off)

	// Go's CPU profile sets ITIMER_PROF itself: it goes on.
	first = startTestInterpreter(t, nil)
	run(first, "for i in range(3): signal.setitimer(i, 3600)")
	if err := pprof.StartCPUProfile(io.Discard); err != nil {
		t.Fatal(err)
	}
	closeTestInterpreter(t, first)
	on("the host has set ITIMER_PROF since", "[False, False, True]")
	pprof.StopCPUProfile()
	on("the profile has ended", off)

	e := newTestExecutor(t, ExecOptions{NoSandbox: true})
	checkStop(t, execute(t, e, "import signal\nsignal.setitimer(0, 3600)"), StopFinished, "")
	on("in a session", "[True, False, False]")
	e.Close()
	on("after the session", off)
}
