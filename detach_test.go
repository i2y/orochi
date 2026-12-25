package orochi

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/vm"
)

// detachTimeout bounds every wait of these tests that a correct run ends at
// once. It is long so that a loaded machine cannot trip it; a failing test
// takes this long to fail.
const detachTimeout = 30 * time.Second

// recoverMessage runs fn and returns the message of the panic it raised, or
// "" when it did not panic.
func recoverMessage(fn func()) (msg string) {
	defer func() {
		if r := recover(); r != nil {
			msg = fmt.Sprint(r)
		}
	}()
	fn()
	return ""
}

// waitDone returns when done is closed, or fails the test.
func waitDone(t *testing.T, what string, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(detachTimeout):
		t.Fatalf("%s did not finish: the GIL is probably not released or not given back", what)
	}
}

// detachHost is a host module whose functions block in Go, with and without
// Thread.Detach, around a gate that a Python thread (or a Go goroutine)
// opens.
type detachHost struct {
	gate     chan struct{}
	gateOnce sync.Once
	inside   atomic.Bool
}

func newDetachHost() *detachHost { return &detachHost{gate: make(chan struct{})} }

func (h *detachHost) open() { h.gateOnce.Do(func() { close(h.gate) }) }

// wait blocks until the gate opens or ms milliseconds pass and reports
// whether the gate opened. It runs the blocking select detached, or holding
// the GIL when detached is false (the control of the tests: the same code
// without the release).
func (h *detachHost) wait(t *Thread, ms int64, detached bool) bool {
	opened := false
	block := func() {
		h.inside.Store(true)
		select {
		case <-h.gate:
			opened = true
		case <-time.After(time.Duration(ms) * time.Millisecond):
		}
	}
	if detached {
		t.Detach(block)
	} else {
		block()
	}
	return opened
}

func (h *detachHost) module() *Module {
	waitFunc := func(name string, detached bool) *HostFunction {
		return Func(name, func(th *Thread, args Args) (Object, error) {
			var ms int64
			if err := args.Unpack(name, &ms); err != nil {
				return Object{}, err
			}
			return pyBoolObject(h.wait(th, ms, detached)), nil
		})
	}
	return NewModule("detachhost", Members{
		"wait":          waitFunc("wait", true),
		"wait_attached": waitFunc("wait_attached", false),
		"open": Func("open", func(th *Thread, args Args) (Object, error) {
			h.open()
			return None, nil
		}),
		// is_inside reports whether a wait has started blocking. The
		// waits set it after they release (or keep) the GIL, so a Python
		// thread that sees it true knows the waiter is blocked.
		"is_inside": Func("is_inside", func(th *Thread, args Args) (Object, error) {
			return pyBoolObject(h.inside.Load()), nil
		}),
	})
}

const detachWorkerProgram = `
import threading, time, detachhost
progress = []
def worker():
    while not detachhost.is_inside():
        time.sleep(0.001)
    for i in range(1000):
        progress.append(i)
    detachhost.open()
t = threading.Thread(target=worker)
t.start()
got = detachhost.%s(%d)
seen = len(progress)
t.join()
`

// runDetachHostProgram runs the program of kind (the host function that the
// main Python thread blocks in) with a fresh interpreter, and returns the
// Python error, failing the test when the run does not end.
func runDetachHostProgram(t *testing.T, kind string, ms int64, check string) error {
	t.Helper()
	host := newDetachHost()
	it := startTestInterpreter(t, func(o *Options) { o.Modules = []*Module{host.module()} })
	defer closeTestInterpreter(t, it)
	done := make(chan struct{})
	var execErr error
	go func() {
		defer close(done)
		execErr = it.Exec(context.Background(), fmt.Sprintf(detachWorkerProgram, kind, ms)+check)
	}()
	waitDone(t, "the "+kind+" run", done)
	return execErr
}

// TestDetachLetsPythonThreadsRun: a host function that blocks in Go inside
// Detach lets a Python thread make progress.
func TestDetachLetsPythonThreadsRun(t *testing.T) {
	err := runDetachHostProgram(t, "wait", detachTimeout.Milliseconds(),
		"assert got is True, got\nassert seen == 1000, seen\n")
	if err != nil {
		t.Fatal(err)
	}
}

// TestDetachControlWithoutRelease is the control of the test above: the same
// program, with a host function that blocks without Detach, keeps the GIL,
// so the Python thread cannot open the gate and the wait times out.
func TestDetachControlWithoutRelease(t *testing.T) {
	err := runDetachHostProgram(t, "wait_attached", 300,
		"assert got is False, 'the Python thread ran while the host function held the GIL'\n")
	if err != nil {
		t.Fatal(err)
	}
}

// TestDetachInRunLetsOtherRunsProceed: Go code inside Run that detaches
// lets another goroutine's Run proceed, and without Detach it cannot.
func TestDetachInRunLetsOtherRunsProceed(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	ctx := context.Background()

	scenario := func(detached bool, wait time.Duration) (opened bool, otherRanWhileBlocked bool) {
		gate := make(chan struct{})
		inside := make(chan struct{})
		var blocked atomic.Bool
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			err := it.Run(ctx, func(th *Thread) error {
				block := func() {
					blocked.Store(true)
					close(inside)
					select {
					case <-gate:
						opened = true
					case <-time.After(wait):
					}
					blocked.Store(false)
				}
				if detached {
					th.Detach(block)
				} else {
					block()
				}
				return th.Exec("after = 1")
			})
			if err != nil {
				t.Error(err)
			}
		}()
		go func() {
			defer wg.Done()
			<-inside
			err := it.Run(ctx, func(th *Thread) error {
				if err := th.Exec("other = 1"); err != nil {
					return err
				}
				// Whether the first goroutine is still blocked now.
				otherRanWhileBlocked = blocked.Load()
				close(gate)
				return nil
			})
			if err != nil {
				t.Error(err)
			}
		}()
		finished := make(chan struct{})
		go func() { wg.Wait(); close(finished) }()
		waitDone(t, "the two Runs", finished)
		return
	}

	opened, ran := scenario(true, detachTimeout)
	if !opened || !ran {
		t.Fatalf("with Detach: gate opened %v, other Run ran while blocked %v", opened, ran)
	}
	opened, ran = scenario(false, 300*time.Millisecond)
	if opened || ran {
		t.Fatalf("without Detach: gate opened %v, other Run ran while blocked %v; the control is not a control", opened, ran)
	}
}

// TestDetachPanicTakesGILBack: a panic in the function, runtime.Goexit and
// a normal return all leave the thread attached, and Run still releases the
// GIL afterwards.
func TestDetachPanicTakesGILBack(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	ctx := context.Background()

	// Recovered inside the Run callback: the Thread is usable again.
	err := it.Run(ctx, func(th *Thread) error {
		msg := recoverMessage(func() { th.Detach(func() { panic("boom in detach") }) })
		if msg != "boom in detach" {
			return fmt.Errorf("recovered %q", msg)
		}
		if !vm.PyThreadState_IsAttached(th.ts) {
			return errors.New("the thread state is detached after the panic")
		}
		if th.detached.Load() {
			return errors.New("Thread.detached stays set after the panic")
		}
		obj, err := th.Eval("6 * 7")
		if err != nil {
			return err
		}
		n, err := th.Int(obj)
		if err != nil || n != 42 {
			return fmt.Errorf("Eval after the panic = %d, %v", n, err)
		}
		// And Detach works again.
		ran := false
		th.Detach(func() { ran = true })
		if !ran {
			return errors.New("Detach after the panic did not run")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// A panic that leaves Run: Run's deferred calls release the GIL, so
	// another goroutine can run Python.
	msg := recoverMessage(func() {
		_ = it.Run(ctx, func(th *Thread) error {
			th.Detach(func() { panic("boom out of Run") })
			return nil
		})
	})
	if msg != "boom out of Run" {
		t.Fatalf("panic out of Run recovered %q", msg)
	}
	done := make(chan struct{})
	var execErr error
	go func() {
		defer close(done)
		execErr = it.Exec(ctx, "after_panic = True")
	}()
	waitDone(t, "Exec after a panic out of Detach", done)
	if execErr != nil {
		t.Fatal(execErr)
	}

	// runtime.Goexit in the function runs the deferred attach too.
	done = make(chan struct{})
	go func() {
		defer close(done)
		_ = it.Run(ctx, func(th *Thread) error {
			th.Detach(func() { runtime.Goexit() })
			return errors.New("unreachable: Goexit returned")
		})
	}()
	waitDone(t, "the goroutine that called Goexit", done)
	done = make(chan struct{})
	go func() {
		defer close(done)
		execErr = it.Exec(ctx, "after_goexit = True")
	}()
	waitDone(t, "Exec after Goexit in Detach", done)
	if execErr != nil {
		t.Fatal(execErr)
	}
}

// TestDetachPanicInHostFunction: a panic raised in the detached function of
// a host function crosses the interpreter's frames with the GIL held again.
func TestDetachPanicInHostFunction(t *testing.T) {
	boom := Func("boom", func(th *Thread, args Args) (Object, error) {
		th.Detach(func() { panic("host boom") })
		return None, nil
	})
	mod := NewModule("detachboom", Members{"boom": boom})
	it := startTestInterpreter(t, func(o *Options) { o.Modules = []*Module{mod} })
	defer closeTestInterpreter(t, it)
	ctx := context.Background()

	var attached bool
	msg := recoverMessage(func() {
		_ = it.Run(ctx, func(th *Thread) error {
			defer func() {
				// This deferred call runs while the panic unwinds Run's
				// callback, before Run's own: the thread must be attached.
				attached = vm.PyThreadState_IsAttached(th.ts)
			}()
			return th.Exec("import detachboom\ndetachboom.boom()\n")
		})
	})
	if msg != "host boom" {
		t.Fatalf("recovered %q", msg)
	}
	if !attached {
		t.Fatal("the thread was detached while the panic unwound the host function")
	}
	if err := it.Exec(ctx, "still_works = True"); err != nil {
		t.Fatalf("Exec after the panic: %v", err)
	}
}

// TestDetachMisuse: every use of the interpreter inside the function is a
// panic that names the problem.
func TestDetachMisuse(t *testing.T) {
	var outer *Thread
	var argsInside Args
	misuse := Func("misuse", func(th *Thread, args Args) (Object, error) {
		argsInside = args
		obj := args.Arg(0)
		var lines []string
		note := func(what, msg string) { lines = append(lines, what+": "+msg) }
		th.Detach(func() {
			note("Eval", recoverMessage(func() { _, _ = th.Eval("1") }))
			note("NewInt", recoverMessage(func() { th.NewInt(1) }))
			note("Int", recoverMessage(func() { _, _ = th.Int(obj) }))
			note("Exec", recoverMessage(func() { _ = th.Exec("pass") }))
			note("Args.Len", recoverMessage(func() { argsInside.Len() }))
			note("Args.Arg", recoverMessage(func() { argsInside.Arg(0) }))
			note("Detach", recoverMessage(func() { th.Detach(func() {}) }))
			// A Thread of the enclosing Run is detached too: the host
			// function was called through it.
			note("outer", recoverMessage(func() { _, _ = outer.Eval("1") }))
			// Reading no interpreter state is allowed.
			if obj.IsNone() || !obj.Is(obj) || None.Is(obj) {
				note("IsNone/Is", "wrong answers")
			}
		})
		// The host function's thread is attached again.
		n, err := th.Int(obj)
		if err != nil || n != 7 {
			return Object{}, fmt.Errorf("Int after Detach = %d, %v", n, err)
		}
		return th.NewStr(strings.Join(lines, "\n")), nil
	})
	mod := NewModule("detachmisuse", Members{"misuse": misuse})
	it := startTestInterpreter(t, func(o *Options) { o.Modules = []*Module{mod} })
	defer closeTestInterpreter(t, it)

	var report string
	err := it.Run(context.Background(), func(th *Thread) error {
		outer = th
		obj, err := th.Eval("__import__('detachmisuse').misuse(7)")
		if err != nil {
			return err
		}
		report, err = th.String(obj)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(report, "\n")
	want := map[string]string{
		"Eval":     "Detach",
		"NewInt":   "Detach",
		"Int":      "Detach",
		"Exec":     "Detach",
		"Args.Len": "Detach",
		"Args.Arg": "Detach",
		"Detach":   "already detached",
		"outer":    "does not hold the GIL",
	}
	if len(lines) != len(want) {
		t.Fatalf("misuse report has %d lines, want %d:\n%s", len(lines), len(want), report)
	}
	for _, line := range lines {
		name, msg, _ := strings.Cut(line, ": ")
		sub, ok := want[name]
		if !ok || !strings.HasPrefix(msg, "orochi: ") || !strings.Contains(msg, sub) {
			t.Errorf("misuse %s: panic %q does not mention %q", name, msg, sub)
		}
	}

	// Argument and state checks.
	err = it.Run(context.Background(), func(th *Thread) error {
		if msg := recoverMessage(func() { th.Detach(nil) }); !strings.Contains(msg, "nil") {
			return fmt.Errorf("Detach(nil) panic is %q", msg)
		}
		ran := false
		th.Detach(func() { ran = true })
		if !ran {
			return errors.New("Detach did not call its function")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var saved *Thread
	if err := it.Run(context.Background(), func(th *Thread) error { saved = th; return nil }); err != nil {
		t.Fatal(err)
	}
	if msg := recoverMessage(func() { saved.Detach(func() { t.Error("function ran outside its Run") }) }); !strings.Contains(msg, "outside its Run") {
		t.Fatalf("Detach after Run panic is %q", msg)
	}
	var nilThread *Thread
	if msg := recoverMessage(func() { nilThread.Detach(func() {}) }); !strings.Contains(msg, "outside its Run") {
		t.Fatalf("Detach on a nil Thread panic is %q", msg)
	}
}

// TestDetachNesting: Detach may be repeated; a Run may begin inside Detach
// on the same goroutine (and detach again there); a Run inside an attached
// Run still may not.
func TestDetachNesting(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	ctx := context.Background()

	err := it.Run(ctx, func(outer *Thread) error {
		for i := 0; i < 3; i++ {
			outer.Detach(func() {})
		}
		if err := outer.Exec("trace = ['outer']"); err != nil {
			return err
		}
		var innerErr error
		outer.Detach(func() {
			innerErr = it.Run(ctx, func(second *Thread) error {
				if second == outer {
					return errors.New("the nested Run reuses the outer Thread")
				}
				if err := second.Exec("trace.append('second')"); err != nil {
					return err
				}
				// Attached again, a Run on this goroutine is still refused.
				if err := it.Run(ctx, func(*Thread) error { return nil }); err == nil || !strings.Contains(err.Error(), "nested Run") {
					return fmt.Errorf("Run inside an attached nested Run returned %v", err)
				}
				// The outer Thread stays unusable while the second runs.
				if msg := recoverMessage(func() { _, _ = outer.Eval("1") }); !strings.Contains(msg, "Detach") {
					return fmt.Errorf("outer Thread used inside the nested Run: panic %q", msg)
				}
				var thirdErr error
				second.Detach(func() {
					thirdErr = it.Run(ctx, func(third *Thread) error {
						if err := third.Exec("trace.append('third')"); err != nil {
							return err
						}
						ran := false
						third.Detach(func() { ran = true })
						if !ran {
							return errors.New("the third Run's Detach did not run")
						}
						return nil
					})
				})
				if thirdErr != nil {
					return thirdErr
				}
				return second.Exec("trace.append('second again')")
			})
		})
		if innerErr != nil {
			return innerErr
		}
		// Back on the outer thread, which sees the nested Runs' work.
		obj, err := outer.Eval("trace")
		if err != nil {
			return err
		}
		got, err := outer.Repr(obj)
		if err != nil {
			return err
		}
		if want := "['outer', 'second', 'third', 'second again']"; got != want {
			return fmt.Errorf("trace is %s, want %s", got, want)
		}
		// Still refused when attached.
		if err := it.Run(ctx, func(*Thread) error { return nil }); err == nil || !strings.Contains(err.Error(), "nested Run") {
			return fmt.Errorf("Run inside an attached Run returned %v", err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// Every run of the nest has ended and been counted off.
	if err := it.Close(); err != nil {
		t.Fatalf("Close after the nested Runs: %v", err)
	}
}

// TestDetachNestedRunFromHostFunction: the nested Run begins inside the
// Detach of a host function that Python called, itself inside a Run.
func TestDetachNestedRunFromHostFunction(t *testing.T) {
	var it *testInterpreter
	call := Func("callback", func(th *Thread, args Args) (Object, error) {
		var runErr error
		th.Detach(func() {
			runErr = it.Run(context.Background(), func(inner *Thread) error {
				return inner.Exec("from_callback = 'set by a Run inside Detach'")
			})
		})
		if runErr != nil {
			return Object{}, runErr
		}
		return None, nil
	})
	mod := NewModule("detachcallback", Members{"callback": call})
	it = startTestInterpreter(t, func(o *Options) { o.Modules = []*Module{mod} })
	defer closeTestInterpreter(t, it)
	if err := it.Exec(context.Background(), "import detachcallback\ndetachcallback.callback()\nassert from_callback == 'set by a Run inside Detach'\n"); err != nil {
		t.Fatal(err)
	}
}

// asyncDetachHost is a host module for the asynchronous exception tests: a
// function that blocks detached on a gate, and one that raises an exception
// in another thread (as PyThreadState_SetAsyncExc does) and opens the gate.
type asyncDetachHost struct {
	gate   chan struct{}
	inside atomic.Bool
}

func (h *asyncDetachHost) module() *Module {
	return NewModule("asyncdetach", Members{
		"block": Func("block", func(th *Thread, args Args) (Object, error) {
			th.Detach(func() {
				h.inside.Store(true)
				select {
				case <-h.gate:
				case <-time.After(detachTimeout):
				}
			})
			return th.NewStr("returned"), nil
		}),
		"is_inside": Func("is_inside", func(th *Thread, args Args) (Object, error) {
			return pyBoolObject(h.inside.Load()), nil
		}),
		// interrupt(ident, exc) asks thread ident to raise exc, then opens
		// the gate. The target is detached in block, or in Go code of a
		// Run, when this is called.
		"interrupt": Func("interrupt", func(th *Thread, args Args) (Object, error) {
			var ident int64
			if err := args.Unpack("interrupt", &ident, new(Object)); err != nil {
				return Object{}, err
			}
			if n := vm.PyThreadState_SetAsyncExc(th.ts, uint64(ident), args.Arg(1).value); n != 1 {
				return Object{}, fmt.Errorf("PyThreadState_SetAsyncExc modified %d threads", n)
			}
			close(h.gate)
			return None, nil
		}),
	})
}

// The collection runs the callbacks of importlib for the locks of the imported
// modules here, as an exception that comes in one of them is dropped.
const asyncKickerProgram = `
import gc, threading, time, _thread, asyncdetach
gc.collect()
ident = _thread.get_ident()
def kicker():
    while not asyncdetach.is_inside():
        time.sleep(0.001)
    asyncdetach.interrupt(ident, KeyboardInterrupt)
`

// TestDetachAsyncExceptionAfterReacquire: an asynchronous exception that a
// thread receives while detached surfaces at the next eval breaker check
// after the GIL is back, as after PyEval_RestoreThread in CPython: from
// the Python call of the host function, or from the next Python code of a
// Run callback; Detach itself does not raise it.
func TestDetachAsyncExceptionAfterReacquire(t *testing.T) {
	// From a host function: the call that blocked raises, and the code
	// after it does not run.
	host := &asyncDetachHost{gate: make(chan struct{})}
	it := startTestInterpreter(t, func(o *Options) { o.Modules = []*Module{host.module()} })
	ctx := context.Background()
	done := make(chan struct{})
	var execErr error
	go func() {
		defer close(done)
		execErr = it.Exec(ctx, asyncKickerProgram+`
threading.Thread(target=kicker).start()
reached = False
interrupted = False
try:
    asyncdetach.block()
    reached = True
except KeyboardInterrupt:
    interrupted = True
assert interrupted and not reached, (interrupted, reached)
`)
	}()
	waitDone(t, "the interrupted host function", done)
	if execErr != nil {
		t.Fatal(execErr)
	}
	closeTestInterpreter(t, it)

	// From Go code in a Run: Detach returns normally, and the next Python
	// code raises.
	host = &asyncDetachHost{gate: make(chan struct{})}
	it = startTestInterpreter(t, func(o *Options) { o.Modules = []*Module{host.module()} })
	defer closeTestInterpreter(t, it)
	done = make(chan struct{})
	var runErr error
	var execAfter error
	go func() {
		defer close(done)
		runErr = it.Run(ctx, func(th *Thread) error {
			if err := th.Exec(asyncKickerProgram + "threading.Thread(target=kicker).start()\n"); err != nil {
				return err
			}
			th.Detach(func() {
				host.inside.Store(true)
				select {
				case <-host.gate:
				case <-time.After(detachTimeout):
				}
			})
			// The exception is pending in the thread; the first loop
			// back-edge of the next statement raises it.
			execAfter = th.Exec("for i in range(10):\n    pass\n")
			// It was delivered once: the thread is clean again.
			return th.Exec("clean = True")
		})
	}()
	waitDone(t, "the interrupted Run", done)
	if runErr != nil {
		t.Fatal(runErr)
	}
	var exc *Exception
	if !errors.As(execAfter, &exc) || exc.Type != "KeyboardInterrupt" {
		t.Fatalf("Exec after Detach returned %v, want KeyboardInterrupt", execAfter)
	}
}

// TestDetachPanicOnFault: the function of Detach has the host's setting of
// debug.SetPanicOnFault, also for a Run in it, and the Run around it orochi's.
func TestDetachPanicOnFault(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer it.Close()
	setting := func() bool {
		set := debug.SetPanicOnFault(true)
		debug.SetPanicOnFault(set)
		return set
	}
	for _, host := range []bool{false, true} {
		func() {
			defer debug.SetPanicOnFault(debug.SetPanicOnFault(host))
			if err := it.Run(context.Background(), func(th *Thread) error {
				for range 2 {
					th.Detach(func() {
						if setting() != host {
							t.Errorf("in Detach: %v, want %v", !host, host)
						}
						if err := it.Run(context.Background(), func(th *Thread) error {
							th.Detach(func() {
								if setting() != host {
									t.Errorf("in Detach of the Run in it: %v, want %v", !host, host)
								}
							})
							return nil
						}); err != nil {
							t.Error(err)
						}
						if setting() != host {
							t.Errorf("after the Run in it: %v, want %v", !host, host)
						}
					})
					if !setting() {
						t.Error("not set after Detach")
					}
				}
				return nil
			}); err != nil {
				t.Error(err)
			}
			if setting() != host {
				t.Errorf("after the Run: %v, want %v", !host, host)
			}
		}()
	}
}
