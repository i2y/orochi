//go:build darwin || linux

package orochi

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"
)

// A Run ends by its context (cancel.go in internal/vm) and by the end of its
// interpreter (runtime_end.go): here both come at once, in each order, and
// Close with them.

// endedOr checks the error of a Run that a fault and the end of its context
// ended: that of either, and always ErrInterpreterEnded when fault is set,
// which says that the fault came in the Run's own code.
func endedOr(t *testing.T, err error, fault bool) {
	t.Helper()
	if errors.Is(err, ErrInterpreterEnded) || !fault && errors.Is(err, context.Canceled) {
		return
	}
	if err == context.Canceled {
		return // the ctx ended before the Run began
	}
	t.Errorf("the Run: %v", err)
}

// returnsSoon calls f and fails the test when that takes long.
func returnsSoon(t *testing.T, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); f() }()
	select {
	case <-done:
	case <-time.After(hangTime):
		buf := make([]byte, 1<<20)
		t.Fatalf("%s does not return\n%s", what, buf[:runtime.Stack(buf, true)])
	}
}

// nothingLeft runs f once, and then again with a check that it leaves no
// descriptor and no goroutine.
func nothingLeft(t *testing.T, f func(round int)) {
	t.Helper()
	f(0)
	runtime.GC()
	time.Sleep(50 * time.Millisecond)
	fds, goroutines := openFDs(), runtime.NumGoroutine()
	for round := range 3 {
		f(round + 1)
	}
	checkLeft(t, fds, goroutines)
}

// checkLeft waits until the process has no more than fds
// descriptors and goroutines goroutines. It judges by the readings of the
// wait: a reading after it can be higher again for a moment, as the runtime
// counts its goroutine of the cleanups while that calls one.
func checkLeft(t *testing.T, fds, goroutines int) {
	t.Helper()
	var nfds, n int
	if comesTrue(func() bool {
		if nfds, n = openFDs(), runtime.NumGoroutine(); nfds <= fds && n <= goroutines {
			return true
		}
		runtime.GC()
		return false
	}) {
		return
	}
	buf := make([]byte, 1<<20)
	t.Errorf("%d open descriptors, before %d, %d goroutines, before %d\n%s", nfds, fds, n, goroutines, buf[:runtime.Stack(buf, true)])
}

// TestMappedFileCutWhileCancelled has the fault while the end of the ctx
// stops the Run: in its handlers, at the end of their grace, in the text of
// its exception and in another thread.
func TestMappedFileCutWhileCancelled(t *testing.T) {
	cases := []struct {
		setup, code string
		fault       bool
	}{
		{"", "try:\n    host.begun()\n    while True: pass\nexcept KeyboardInterrupt: cut()[0]", true},
		{"", "try: host.begun(); time.sleep(3600)\nfinally: cut()[0]", true},
		{"", "try: host.begun(); threading.Event().wait()\nexcept KeyboardInterrupt:\n    time.sleep(0.005 * ROUND); cut()[0]", true},
		// about when the grace ends
		{"m = cut()", "try: host.begun(); time.sleep(3600)\nexcept KeyboardInterrupt:\n    end = time.monotonic() + 0.036 + 0.002 * ROUND\n    while time.monotonic() < end: pass\n    m[0]", false},
		// the text of the exception
		{"import traceback; m = cut()\nclass E(Exception):\n    def __str__(self): return str(m[0])", "try: host.begun(); time.sleep(3600)\nexcept KeyboardInterrupt: raise E", true},
		{"import traceback\ntraceback.TracebackException.format = lambda *a, **k: (time.sleep(0.01), cut()[0])", "host.begun()\nwhile True: pass", true},
		// Another thread, at about the time at which the ctx ends.
		{"", "threading.Thread(target=lambda: (time.sleep(0.018 + 0.001 * ROUND), cut()[0])).start()\nwhile True: pass", false},
		{"", "threading.Thread(target=lambda: (time.sleep(0.018 + 0.001 * ROUND), cut()[0])).start()\ntry: time.sleep(3600)\nfinally: time.sleep(3600)", false},
		{"import sqlite3; c = sqlite3.connect(':memory:', check_same_thread=False)", "threading.Thread(target=lambda: (time.sleep(0.02), cut()[0])).start()\n" +
			"c.execute('with recursive r(x) as (select 1 union all select x + 1 from r) select count(*) from r').fetchall()", false},
		// a subinterpreter has the cancellation
		{"from concurrent import interpreters; i = interpreters.create(); i.exec('RW = ' + repr(RW) + '\\n' + PRELUDE)",
			"i.exec('import _imp; _imp._override_multi_interp_extensions_check(-1); import host\\ntry: host.begun(); time.sleep(3600)\\nfinally: cut()[0]')", true},
	}
	for i, c := range cases {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			grace := 40 * time.Millisecond
			if c.fault {
				grace = time.Hour // the handlers get to the fault
			}
			nothingLeft(t, func(round int) {
				in := newInterruption(inWait, context.Canceled)
				if !strings.Contains(c.code, "time.sleep(3600)") {
					in.delay = 10 * time.Millisecond
				}
				it := startFaultInterpreter(t, func(o *Options) { o.CancelGrace, o.Modules = grace, []*Module{in.module()} })
				it.epilogueTime = grace // as the text of the exception takes its time too
				if err := it.Exec(context.Background(), fmt.Sprintf("import host; ROUND = %d; PRELUDE = %s\n", round, pyStr(faultPrelude))+c.setup); err != nil {
					t.Fatal(err)
				}
				defer in.stop()
				if !strings.Contains(c.code, "begun") {
					time.AfterFunc(20*time.Millisecond, in.end)
				}
				returnsSoon(t, "the Run", func() { endedOr(t, it.Exec(in.ctx, c.code), c.fault) })
				if err := closeErr(t, it); err != nil && !errors.Is(err, ErrInterpreterEnded) {
					t.Errorf("Close: %v", err)
				}
			})
		})
	}
}

// TestMappedFileCutThenCancelled ends the ctx of a Run once the interpreter
// has ended: the Run is in a function of the host, in a wait or in code that
// computes then.
func TestMappedFileCutThenCancelled(t *testing.T) {
	for i, code := range []string{
		"import host; host.hold()",
		"import host\ntry: host.hold()\nfinally: time.sleep(3600)",
		"import hashlib\nm = bytes(1 << 20)\nwhile True: hashlib.sha256(m)",
		"import socket; a, b = socket.socketpair(); a.recv(1)",
		"r, w = os.pipe(); os.read(r, 1)",
		"threading.Event().wait()",
	} {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			nothingLeft(t, func(round int) {
				ended := make(chan struct{})
				host := NewModule("host", Members{
					"hold": Func("hold", func(th *Thread, args Args) (Object, error) {
						th.Detach(func() {
							<-ended
							time.Sleep(time.Duration(round) * time.Millisecond)
						})
						return Object{}, nil
					}),
				})
				it := startFaultInterpreter(t, func(o *Options) {
					o.CancelGrace = 5 * time.Millisecond
					o.Modules = []*Module{host}
				})
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				run := make(chan error, 1)
				go func() { run <- it.Exec(ctx, code) }()
				returnsSoon(t, "the Run of the fault", func() {
					endedOr(t, it.Exec(context.Background(), "time.sleep(0.02); cut()[0]"), true)
				})
				close(ended)
				time.Sleep(time.Duration(round) * 300 * time.Microsecond)
				cancel()
				returnsSoon(t, "the Run", func() { endedOr(t, <-run, true) })
				closeSoon(t, it)
			})
		})
	}
}

// TestMappedFileCutCancelledClose has Close with both: while Runs still end,
// and with a finalization of its own that its ctx stops.
func TestMappedFileCutCancelledClose(t *testing.T) {
	t.Run("Runs", func(t *testing.T) {
		nothingLeft(t, func(round int) {
			it := startFaultInterpreter(t, func(o *Options) { o.CancelGrace = 5 * time.Millisecond })
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			runs := make(chan error, 4)
			for range 3 {
				go func() { runs <- it.Exec(ctx, "try: time.sleep(3600)\nfinally: time.sleep(3600)") }()
			}
			go func() {
				runs <- it.Exec(ctx, "threading.Thread(target=lambda: (time.sleep(0.02), cut()[0])).start()\nwhile True: pass")
			}()
			time.AfterFunc(time.Duration(18+round)*time.Millisecond, cancel)
			returnsSoon(t, "Close", func() {
				for it.Close() != nil { // a Run is active
					time.Sleep(100 * time.Microsecond)
				}
			})
			returnsSoon(t, "the Runs", func() {
				for range 4 {
					err := <-runs
					if err != nil && err.Error() == "orochi: interpreter is closed" {
						continue // it had not begun
					}
					endedOr(t, err, false)
				}
			})
		})
	})
	for i, code := range []string{
		"threading.Thread(target=lambda: (time.sleep(0.018 + 0.001 * ROUND), cut()[0])).start()",
		"import atexit\ndef f():\n    try: time.sleep(3600)\n    finally: cut()[0]\natexit.register(f)",
		// Without a fault, as the grace was over first, f sleeps on after Close.
		"def f():\n    try: time.sleep(2)\n    except KeyboardInterrupt: cut()[0]\nthreading.Thread(target=f).start()\nimport atexit; atexit.register(cut)",
	} {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			nothingLeft(t, func(round int) {
				it := startFaultInterpreter(t, nil)
				if err := it.Exec(context.Background(), fmt.Sprintf("ROUND = %d\n", round)+code); err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				time.AfterFunc(20*time.Millisecond, cancel)
				returnsSoon(t, "Close", func() { it.closeContext(ctx, 10*time.Millisecond) })
			})
		})
	}
}
