//go:build darwin || linux

package orochi

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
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
